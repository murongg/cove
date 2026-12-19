import Foundation
import Testing
@testable import CoveMobile

@Suite("Chat File Download & Matching")
struct ChatFileDownloadTests {
    @Test("ChatTurn matches relative, file://, and anchored links while ignoring web URLs")
    func chatTurnMatchesLinks() throws {
        let quoteFile = ChatFile(
            id: "f-pdf",
            name: "报价单 2026.pdf",
            path: "output/报价单 2026.pdf",
            size: 1024,
            mimeType: "application/pdf",
            links: ["file:///worktree/output/%E6%8A%A5%E4%BB%B7%E5%8D%95%202026.pdf"]
        )
        let codeFile = ChatFile(
            id: "f-code",
            name: "main.go",
            path: "internal/main.go",
            size: 256,
            mimeType: "text/plain",
            links: ["internal/main.go#L42"]
        )
        let attachedCSV = ChatFile(
            id: "f-csv",
            name: "items.csv",
            path: "items.csv",
            size: 128,
            mimeType: "text/csv",
            attached: true
        )
        let turn = ChatTurn(
            id: "turn-1",
            role: .assistant,
            text: "Done",
            files: [quoteFile, codeFile, attachedCSV]
        )

        #expect(turn.matchFile(for: "file:///worktree/output/%E6%8A%A5%E4%BB%B7%E5%8D%95%202026.pdf")?.id == "f-pdf")
        #expect(turn.matchFile(for: "./output/报价单 2026.pdf")?.id == "f-pdf")
        #expect(turn.matchFile(for: "internal/main.go:42")?.id == "f-code")
        #expect(turn.matchFile(for: "https://example.test/output/报价单%202026.pdf") == nil)

        // Deliverable docs and user-attached files appear in cardFiles; ordinary code files stay inline.
        #expect(turn.cardFiles.map(\.id) == ["f-pdf", "f-csv"])
    }

    @Test("LiveCoveServeClient decodes message files and streams download to host-scoped cache")
    func downloadMessageFileStreamsAndCaches() async throws {
        let pdfBytes = Data("%PDF-1.4\n% synthetic quote\n%%EOF\n".utf8)
        let expectedFileID = "file-abc123"
        let counter = RequestCounter()

        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [FileStubURLProtocol.self]
        FileStubURLProtocol.handler = { req in
            counter.increment()
            let auth = req.value(forHTTPHeaderField: "Authorization")
            guard auth == "Bearer test-token" else {
                let resp = HTTPURLResponse(url: req.url!, statusCode: 401, httpVersion: nil, headerFields: nil)!
                return (resp, Data())
            }
            if req.url?.path == "/api/v1/threads/th-1" {
                let json = """
                {
                  "id": "th-1",
                  "repo_name": "demo",
                  "title": "Quotation",
                  "snippet": "",
                  "branch": "main",
                  "base_branch": "main",
                  "provider": "claude",
                  "model": "sonnet",
                  "status": "ready",
                  "updated_at": "2026-12-19T00:00:00Z",
                  "added": 0,
                  "deleted": 0,
                  "queued_messages": [],
                  "messages": [
                    {
                      "id": "m-1",
                      "role": "assistant",
                      "text": "See [quote.pdf](output/quote.pdf)",
                      "files": [
                        {
                          "id": "\(expectedFileID)",
                          "name": "quote.pdf",
                          "path": "output/quote.pdf",
                          "size": \(pdfBytes.count),
                          "mime_type": "application/pdf",
                          "links": ["output/quote.pdf"]
                        }
                      ]
                    }
                  ]
                }
                """
                let resp = HTTPURLResponse(
                    url: req.url!,
                    statusCode: 200,
                    httpVersion: nil,
                    headerFields: ["Content-Type": "application/json"]
                )!
                return (resp, Data(json.utf8))
            }
            if req.url?.path == "/api/v1/threads/th-1/messages/m-1/files/\(expectedFileID)" {
                let resp = HTTPURLResponse(
                    url: req.url!,
                    statusCode: 200,
                    httpVersion: nil,
                    headerFields: [
                        "Content-Type": "application/pdf",
                        "Content-Disposition": "attachment; filename=\"quote.pdf\"",
                    ]
                )!
                return (resp, pdfBytes)
            }
            let resp = HTTPURLResponse(url: req.url!, statusCode: 404, httpVersion: nil, headerFields: nil)!
            return (resp, Data("{\"error\":\"file not found\"}".utf8))
        }
        defer { FileStubURLProtocol.handler = nil }

        let client = try LiveCoveServeClient(
            credentials: PairedHostCredentials(
                baseURL: "http://127.0.0.1:4939",
                token: "test-token",
                deviceID: "dev-1",
                hostName: "Synthetic Host"
            ),
            session: URLSession(configuration: config)
        )

        let thread = try await client.fetchThread(id: "th-1")
        #expect(thread.messages.count == 1)
        let files = try #require(thread.messages[0].files)
        #expect(files.count == 1)
        #expect(files[0].name == "quote.pdf")
        #expect(files[0].mimeType == "application/pdf")

        let cacheRoot = FileManager.default.temporaryDirectory
            .appendingPathComponent("cove-ios-file-test-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: cacheRoot) }

        let firstURL = try await client.downloadMessageFile(
            threadID: "th-1",
            messageID: "m-1",
            file: files[0],
            cacheBaseDirectory: cacheRoot
        )
        #expect(firstURL.lastPathComponent == "quote.pdf")
        #expect(try Data(contentsOf: firstURL) == pdfBytes)
        #expect(counter.count == 2)

        // Second call reuses the cached local file without hitting the network again.
        let secondURL = try await client.downloadMessageFile(
            threadID: "th-1",
            messageID: "m-1",
            file: files[0],
            cacheBaseDirectory: cacheRoot
        )
        #expect(secondURL == firstURL)
        #expect(counter.count == 2)

        // When host reports a new file version (regenerated PDF), cache must re-fetch.
        let updatedFile = ChatFile(
            id: files[0].id,
            name: files[0].name,
            path: files[0].path,
            size: files[0].size,
            version: "rev-2",
            mimeType: files[0].mimeType,
            links: files[0].links
        )
        let thirdURL = try await client.downloadMessageFile(
            threadID: "th-1",
            messageID: "m-1",
            file: updatedFile,
            cacheBaseDirectory: cacheRoot
        )
        #expect(thirdURL != firstURL)
        #expect(counter.count == 3)
    }
}

private final class RequestCounter: @unchecked Sendable {
    private let lock = NSLock()
    private var value = 0
    var count: Int {
        lock.lock()
        defer { lock.unlock() }
        return value
    }
    func increment() {
        lock.lock()
        value += 1
        lock.unlock()
    }
}

private final class FileStubURLProtocol: URLProtocol {
    nonisolated(unsafe) static var handler: ((URLRequest) throws -> (HTTPURLResponse, Data))?

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let handler = Self.handler else {
            client?.urlProtocol(self, didFailWithError: URLError(.badURL))
            return
        }
        do {
            let (resp, data) = try handler(request)
            client?.urlProtocol(self, didReceive: resp, cacheStoragePolicy: .notAllowed)
            client?.urlProtocol(self, didLoad: data)
            client?.urlProtocolDidFinishLoading(self)
        } catch {
            client?.urlProtocol(self, didFailWithError: error)
        }
    }

    override func stopLoading() {}
}
