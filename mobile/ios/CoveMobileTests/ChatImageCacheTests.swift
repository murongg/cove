import Foundation
import Testing
import UIKit
@testable import CoveMobile

struct ChatImageCacheTests {
    private static func makeSyntheticPNG(width: Int, height: Int) -> Data {
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        format.opaque = true
        let renderer = UIGraphicsImageRenderer(size: CGSize(width: width, height: height), format: format)
        return renderer.pngData { ctx in
            UIColor.systemBlue.setFill()
            ctx.fill(CGRect(x: 0, y: 0, width: width, height: height))
        }
    }

    @Test func cacheReusesDecodedThumbnailAndDownsamples() async throws {
        let png = Self.makeSyntheticPNG(width: 2400, height: 1200)
        let cache = ChatImageCache(maxBytes: 16 * 1024 * 1024, countLimit: 16, maxPixelSize: 1080, diskDirectory: nil)
        let counter = LockedCounter()
        let key = ChatImageCache.cacheKey(
            threadID: "t1",
            messageID: "m1",
            image: ChatImage(id: "img-1", alt: "Sample", url: nil, markdown: nil)
        )

        #expect(cache.cachedImage(forKey: key) == nil)
        let first = await cache.loadImage(forKey: key) {
            counter.increment()
            return png
        }
        let image = try #require(first)
        let cg = try #require(image.cgImage)
        #expect(max(cg.width, cg.height) <= 1080)
        #expect(counter.value == 1)

        // Synchronous cache hit simulates scrolling the same cell back into view.
        #expect(cache.cachedImage(forKey: key) != nil)
        let second = await cache.loadImage(forKey: key) {
            counter.increment()
            return png
        }
        #expect(second != nil)
        #expect(counter.value == 1)

        cache.clear()
        #expect(cache.cachedImage(forKey: key) == nil)
    }

    @Test func concurrentLoadsCoalesceIntoSingleFetch() async throws {
        let png = Self.makeSyntheticPNG(width: 640, height: 480)
        let cache = ChatImageCache(diskDirectory: nil)
        let counter = LockedCounter()
        let key = "host:t1/m1/shared"

        async let a = cache.loadImage(forKey: key) {
            counter.increment()
            try await Task.sleep(for: .milliseconds(30))
            return png
        }
        async let b = cache.loadImage(forKey: key) {
            counter.increment()
            try await Task.sleep(for: .milliseconds(30))
            return png
        }
        async let c = cache.loadImage(forKey: key) {
            counter.increment()
            try await Task.sleep(for: .milliseconds(30))
            return png
        }

        let results = await [a, b, c]
        #expect(results.allSatisfy { $0 != nil })
        #expect(counter.value == 1)
    }

    @Test func failedLoadIsNotCached() async {
        let png = Self.makeSyntheticPNG(width: 200, height: 200)
        let cache = ChatImageCache(diskDirectory: nil)
        let counter = LockedCounter()
        let key = "host:t1/m1/retry"

        let failed = await cache.loadImage(forKey: key) {
            counter.increment()
            throw URLError(.timedOut)
        }
        #expect(failed == nil)
        #expect(cache.cachedImage(forKey: key) == nil)

        let recovered = await cache.loadImage(forKey: key) {
            counter.increment()
            return png
        }
        #expect(recovered != nil)
        #expect(counter.value == 2)
    }

    @Test func httpsImageFetchReadsChunksAndEnforcesLimits() async throws {
        let png = Self.makeSyntheticPNG(width: 320, height: 240)
        HTTPSImageStub.payloadByPath = [
            "/ok.png": (200, "image/png", png),
            "/not-image.txt": (200, "text/plain", Data("hello".utf8)),
            "/too-big.png": (200, "image/png", Data(repeating: 0xAA, count: 10 * 1024 * 1024 + 64))
        ]
        defer { HTTPSImageStub.payloadByPath = [:] }

        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [HTTPSImageStub.self]
        let session = URLSession(configuration: config)
        defer { session.invalidateAndCancel() }

        let client = try LiveCoveServeClient(
            credentials: PairedHostCredentials(
                baseURL: "https://host.test",
                token: "mock-token",
                deviceID: "mock-device",
                hostName: "Mock Host"
            ),
            session: session
        )

        let okImage = ChatImage(id: "ok", alt: "ok", url: URL(string: "https://cdn.test/ok.png"), markdown: nil)
        let fetched = try await client.fetchMessageImage(threadID: "t1", messageID: "m1", image: okImage)
        #expect(fetched == png)

        let badMime = ChatImage(id: "txt", alt: "txt", url: URL(string: "https://cdn.test/not-image.txt"), markdown: nil)
        await #expect(throws: Error.self) {
            _ = try await client.fetchMessageImage(threadID: "t1", messageID: "m1", image: badMime)
        }

        let tooBig = ChatImage(id: "big", alt: "big", url: URL(string: "https://cdn.test/too-big.png"), markdown: nil)
        await #expect(throws: Error.self) {
            _ = try await client.fetchMessageImage(threadID: "t1", messageID: "m1", image: tooBig)
        }
    }

    @Test func diskCacheSurvivesColdRestartAndClearsOnDisconnect() async throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("cove-img-test-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: dir) }

        let png = Self.makeSyntheticPNG(width: 400, height: 200)
        let key = "host:t1/m1/persisted"
        let firstCounter = LockedCounter()

        let firstCache = ChatImageCache(diskDirectory: dir, maxDiskBytes: 8 * 1024 * 1024)
        firstCache.setHostScope("https://host-a.test")
        let loaded = await firstCache.loadImage(forKey: key) {
            firstCounter.increment()
            return png
        }
        #expect(loaded != nil)
        #expect(firstCounter.value == 1)

        firstCache.clear(keepDisk: true)
        #expect(firstCache.cachedImage(forKey: key) == nil)

        // Fresh cache instance simulates cold app relaunch: L1 RAM is empty, L2 disk serves without network.
        let secondCounter = LockedCounter()
        let secondCache = ChatImageCache(diskDirectory: dir, maxDiskBytes: 8 * 1024 * 1024)
        secondCache.setHostScope("https://host-a.test")
        #expect(secondCache.cachedImage(forKey: key) == nil)
        let reloaded = await secondCache.loadImage(forKey: key) {
            secondCounter.increment()
            return png
        }
        #expect(reloaded != nil)
        #expect(secondCounter.value == 0)

        // Disconnecting clears both RAM and disk cache.
        secondCache.clear()
        let thirdCounter = LockedCounter()
        let thirdCache = ChatImageCache(diskDirectory: dir, maxDiskBytes: 8 * 1024 * 1024)
        thirdCache.setHostScope("https://host-a.test")
        _ = await thirdCache.loadImage(forKey: key) {
            thirdCounter.increment()
            return png
        }
        #expect(thirdCounter.value == 1)
    }

    @Test func hostImageRequestsThumbnailAndMultipartUploadsWithLegacyFallback() async throws {
        let png = Self.makeSyntheticPNG(width: 120, height: 80)
        UploadAndThumbStub.reset(thumbnailPNG: png)
        defer { UploadAndThumbStub.reset(thumbnailPNG: Data()) }

        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [UploadAndThumbStub.self]
        let session = URLSession(configuration: config)
        defer { session.invalidateAndCancel() }

        let client = try LiveCoveServeClient(
            credentials: PairedHostCredentials(
                baseURL: "https://host.test",
                token: "mock-token",
                deviceID: "mock-device",
                hostName: "Mock Host"
            ),
            session: session
        )

        let img = ChatImage(id: "img-1", alt: "shot", width: 2400, height: 1200)
        #expect(img.clampedAspectRatio == 2.0)
        let fetched = try await client.fetchMessageImage(threadID: "t1", messageID: "m1", image: img)
        #expect(fetched == png)
        #expect(UploadAndThumbStub.lastImageQuery == "w=1080")

        let chip = ComposerChip(label: "shot.png", kind: .image, attachmentData: png, attachmentThreadID: "t1")
        _ = try await client.sendMessage(threadID: "t1", text: "Check", chips: [chip], mode: .ask)
        #expect(UploadAndThumbStub.recordedUploadContentTypes.count == 1)
        #expect(UploadAndThumbStub.recordedUploadContentTypes[0].hasPrefix("multipart/form-data; boundary="))

        UploadAndThumbStub.rejectMultipartAsLegacy = true
        UploadAndThumbStub.recordedUploadContentTypes = []
        _ = try await client.sendMessage(threadID: "t1", text: "Check", chips: [chip], mode: .ask)
        #expect(UploadAndThumbStub.recordedUploadContentTypes.count == 2)
        #expect(UploadAndThumbStub.recordedUploadContentTypes[0].hasPrefix("multipart/form-data;"))
        #expect(UploadAndThumbStub.recordedUploadContentTypes[1] == "application/json")
    }
}

private final class LockedCounter: @unchecked Sendable {
    private let lock = NSLock()
    private var count = 0

    var value: Int {
        lock.lock()
        defer { lock.unlock() }
        return count
    }

    func increment() {
        lock.lock()
        count += 1
        lock.unlock()
    }
}

private final class HTTPSImageStub: URLProtocol {
    nonisolated(unsafe) static var payloadByPath: [String: (Int, String, Data)] = [:]

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let url = request.url, let entry = Self.payloadByPath[url.path] else {
            client?.urlProtocol(self, didFailWithError: URLError(.fileDoesNotExist))
            return
        }
        let response = HTTPURLResponse(
            url: url,
            statusCode: entry.0,
            httpVersion: nil,
            headerFields: ["Content-Type": entry.1]
        )!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: entry.2)
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}

private final class UploadAndThumbStub: URLProtocol {
    nonisolated(unsafe) static var thumbnailPNG = Data()
    nonisolated(unsafe) static var lastImageQuery: String?
    nonisolated(unsafe) static var rejectMultipartAsLegacy = false
    nonisolated(unsafe) static var recordedUploadContentTypes: [String] = []

    static func reset(thumbnailPNG: Data) {
        self.thumbnailPNG = thumbnailPNG
        self.lastImageQuery = nil
        self.rejectMultipartAsLegacy = false
        self.recordedUploadContentTypes = []
    }

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let url = request.url else {
            client?.urlProtocol(self, didFailWithError: URLError(.badURL))
            return
        }
        if url.path.contains("/images/") {
            Self.lastImageQuery = url.query
            let resp = HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil, headerFields: ["Content-Type": "image/jpeg"])!
            client?.urlProtocol(self, didReceive: resp, cacheStoragePolicy: .notAllowed)
            client?.urlProtocol(self, didLoad: Self.thumbnailPNG)
            client?.urlProtocolDidFinishLoading(self)
            return
        }
        if url.path.hasSuffix("/messages/attachments") {
            let ct = request.value(forHTTPHeaderField: "Content-Type") ?? ""
            Self.recordedUploadContentTypes.append(ct)
            if Self.rejectMultipartAsLegacy && ct.hasPrefix("multipart/form-data") {
                let resp = HTTPURLResponse(url: url, statusCode: 400, httpVersion: nil, headerFields: ["Content-Type": "application/json"])!
                client?.urlProtocol(self, didReceive: resp, cacheStoragePolicy: .notAllowed)
                client?.urlProtocol(self, didLoad: Data(#"{"error":"invalid attachment message"}"#.utf8))
                client?.urlProtocolDidFinishLoading(self)
                return
            }
            let resp = HTTPURLResponse(url: url, statusCode: 202, httpVersion: nil, headerFields: ["Content-Type": "application/json"])!
            client?.urlProtocol(self, didReceive: resp, cacheStoragePolicy: .notAllowed)
            client?.urlProtocol(self, didLoad: Data(#"{"id":"m2"}"#.utf8))
            client?.urlProtocolDidFinishLoading(self)
            return
        }
        client?.urlProtocol(self, didFailWithError: URLError(.resourceUnavailable))
    }

    override func stopLoading() {}
}
