import CryptoKit
import Foundation
import ImageIO
import UIKit

/// Two-tier (L1 RAM + L2 host-scoped disk LRU), memory-bounded cache and request coalescer
/// for decoded chat image thumbnails. Decodes and pre-renders images off the main thread so
/// scrolling and cold launches stay fast without re-downloading thumbnails from the host.
final class ChatImageCache: @unchecked Sendable {
    static let defaultMaxBytes = 48 * 1024 * 1024
    static let defaultMaxDiskBytes = 100 * 1024 * 1024
    static let defaultMaxPixelSize = 1080

    private struct InFlightEntry {
        let id: UUID
        let task: Task<UIImage?, Never>
        var waiters: Set<UUID>
    }

    private let cache = NSCache<NSString, UIImage>()
    private let maxPixelSize: Int
    private let maxDiskBytes: Int
    private let baseDiskDirectory: URL?
    private let lock = NSLock()
    private var activeDiskDirectory: URL?
    private var inFlight: [String: InFlightEntry] = [:]

    init(
        maxBytes: Int = defaultMaxBytes,
        countLimit: Int = 80,
        maxPixelSize: Int = defaultMaxPixelSize,
        diskDirectory: URL? = ChatImageCache.defaultDiskDirectory(),
        maxDiskBytes: Int = defaultMaxDiskBytes
    ) {
        self.maxPixelSize = maxPixelSize
        self.baseDiskDirectory = diskDirectory
        self.activeDiskDirectory = diskDirectory
        self.maxDiskBytes = maxDiskBytes
        cache.totalCostLimit = maxBytes
        cache.countLimit = countLimit
    }

    static func defaultDiskDirectory() -> URL? {
        FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)
            .first?
            .appendingPathComponent("CoveChatImages", isDirectory: true)
    }

    static func cacheKey(threadID: String, messageID: String, image: ChatImage) -> String {
        if let url = image.url?.absoluteString, !url.isEmpty {
            return "url:\(url)"
        }
        return "host:\(threadID)/\(messageID)/\(image.id)"
    }

    /// Scopes L2 disk storage to a single paired host so switching hosts never mixes cached images.
    func setHostScope(_ hostIdentifier: String) {
        guard let baseDiskDirectory else { return }
        let scoped = baseDiskDirectory.appendingPathComponent(Self.sha256Hex(hostIdentifier), isDirectory: true)
        var tasksToCancel: [Task<UIImage?, Never>] = []
        lock.lock()
        if activeDiskDirectory != scoped {
            cache.removeAllObjects()
            tasksToCancel = inFlight.values.map(\.task)
            inFlight.removeAll()
            activeDiskDirectory = scoped
        }
        lock.unlock()
        tasksToCancel.forEach { $0.cancel() }
    }

    func cachedImage(forKey key: String) -> UIImage? {
        cache.object(forKey: key as NSString)
    }

    func clear(keepDisk: Bool = false) {
        let tasksToCancel: [Task<UIImage?, Never>]
        let dirToRemove: URL?
        lock.lock()
        cache.removeAllObjects()
        tasksToCancel = inFlight.values.map(\.task)
        inFlight.removeAll()
        dirToRemove = keepDisk ? nil : activeDiskDirectory
        lock.unlock()
        tasksToCancel.forEach { $0.cancel() }
        if let dirToRemove {
            try? FileManager.default.removeItem(at: dirToRemove)
        }
    }

    /// Loads, downsamples, and prepares a display-ready thumbnail off the main thread.
    /// Checks L1 RAM -> L2 disk LRU -> network loader, coalescing concurrent callers for the same key.
    func loadImage(
        forKey key: String,
        loader: @escaping @Sendable () async throws -> Data?
    ) async -> UIImage? {
        if let existing = cachedImage(forKey: key) {
            return existing
        }

        let waiterID = UUID()
        let (entryID, task) = acquireTask(forKey: key, waiterID: waiterID, loader: loader)
        return await withTaskCancellationHandler {
            let image = await task.value
            releaseWaiter(forKey: key, entryID: entryID, waiterID: waiterID, cancelIfEmpty: false)
            return image
        } onCancel: {
            releaseWaiter(forKey: key, entryID: entryID, waiterID: waiterID, cancelIfEmpty: true)
        }
    }

    nonisolated static func decodeThumbnail(data: Data, maxPixelSize: Int = defaultMaxPixelSize) -> UIImage? {
        // Avoid retaining compressed source buffers and force immediate pixel decompression
        // off the main thread so CoreAnimation does not stall during scroll commits.
        let sourceOptions = [kCGImageSourceShouldCache: false] as CFDictionary
        guard let source = CGImageSourceCreateWithData(data as CFData, sourceOptions) else {
            return nil
        }
        let thumbOptions = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: maxPixelSize,
            kCGImageSourceShouldCacheImmediately: true
        ] as CFDictionary
        guard let cgImage = CGImageSourceCreateThumbnailAtIndex(source, 0, thumbOptions) else {
            return nil
        }
        let image = UIImage(cgImage: cgImage, scale: 1, orientation: .up)
        return image.preparingForDisplay() ?? image
    }

    private func acquireTask(
        forKey key: String,
        waiterID: UUID,
        loader: @escaping @Sendable () async throws -> Data?
    ) -> (UUID, Task<UIImage?, Never>) {
        lock.lock()
        defer { lock.unlock() }

        if var existing = inFlight[key] {
            existing.waiters.insert(waiterID)
            inFlight[key] = existing
            return (existing.id, existing.task)
        }

        let entryID = UUID()
        let maxPixelSize = self.maxPixelSize
        let diskDir = self.activeDiskDirectory
        let maxDiskBytes = self.maxDiskBytes
        let task = Task.detached(priority: .userInitiated) { [weak self] () -> UIImage? in
            defer { self?.finishEntry(forKey: key, entryID: entryID) }
            if let diskDir, let diskBytes = Self.readDiskBytes(forKey: key, in: diskDir) {
                if !Task.isCancelled, let decoded = Self.decodeThumbnail(data: diskBytes, maxPixelSize: maxPixelSize) {
                    self?.store(decoded, forKey: key)
                    return decoded
                }
            }
            do {
                guard let data = try await loader(), !Task.isCancelled else {
                    return nil
                }
                guard let decoded = Self.decodeThumbnail(data: data, maxPixelSize: maxPixelSize),
                      !Task.isCancelled else {
                    return nil
                }
                if let diskDir {
                    Self.writeDiskBytes(data, forKey: key, in: diskDir, maxBytes: maxDiskBytes)
                }
                self?.store(decoded, forKey: key)
                return decoded
            } catch {
                return nil
            }
        }
        inFlight[key] = InFlightEntry(id: entryID, task: task, waiters: [waiterID])
        return (entryID, task)
    }

    private func releaseWaiter(forKey key: String, entryID: UUID, waiterID: UUID, cancelIfEmpty: Bool) {
        var taskToCancel: Task<UIImage?, Never>?
        lock.lock()
        if var entry = inFlight[key], entry.id == entryID, entry.waiters.remove(waiterID) != nil {
            if cancelIfEmpty && entry.waiters.isEmpty {
                inFlight.removeValue(forKey: key)
                taskToCancel = entry.task
            } else {
                inFlight[key] = entry
            }
        }
        lock.unlock()
        taskToCancel?.cancel()
    }

    private func finishEntry(forKey key: String, entryID: UUID) {
        lock.lock()
        if inFlight[key]?.id == entryID {
            inFlight.removeValue(forKey: key)
        }
        lock.unlock()
    }

    private func store(_ image: UIImage, forKey key: String) {
        let cost: Int
        if let cg = image.cgImage {
            cost = max(1, cg.bytesPerRow * cg.height)
        } else {
            cost = max(1, Int(image.size.width * image.size.height * 4))
        }
        cache.setObject(image, forKey: key as NSString, cost: cost)
    }

    private static func sha256Hex(_ value: String) -> String {
        let digest = SHA256.hash(data: Data(value.utf8))
        return digest.map { String(format: "%02x", $0) }.joined()
    }

    private static func diskURL(forKey key: String, in dir: URL) -> URL {
        dir.appendingPathComponent(sha256Hex(key) + ".img", isDirectory: false)
    }

    private static func readDiskBytes(forKey key: String, in dir: URL) -> Data? {
        let fileURL = diskURL(forKey: key, in: dir)
        guard let data = try? Data(contentsOf: fileURL), !data.isEmpty else {
            return nil
        }
        // Touch mtime so LRU eviction preserves frequently viewed chat thumbnails.
        try? FileManager.default.setAttributes([.modificationDate: Date()], ofItemAtPath: fileURL.path)
        return data
    }

    private static func writeDiskBytes(_ data: Data, forKey key: String, in dir: URL, maxBytes: Int) {
        guard !data.isEmpty, data.count <= maxBytes else { return }
        let fm = FileManager.default
        try? fm.createDirectory(at: dir, withIntermediateDirectories: true)
        let target = diskURL(forKey: key, in: dir)
        let tmp = dir.appendingPathComponent(UUID().uuidString + ".tmp", isDirectory: false)
        do {
            try data.write(to: tmp, options: .atomic)
            _ = try? fm.replaceItemAt(target, withItemAt: tmp)
            if fm.fileExists(atPath: tmp.path) {
                try? fm.removeItem(at: tmp)
            }
        } catch {
            try? fm.removeItem(at: tmp)
            return
        }
        pruneDiskCacheIfNeeded(in: dir, maxBytes: maxBytes)
    }

    private static func pruneDiskCacheIfNeeded(in dir: URL, maxBytes: Int) {
        let fm = FileManager.default
        guard let urls = try? fm.contentsOfDirectory(
            at: dir,
            includingPropertiesForKeys: [.fileSizeKey, .contentModificationDateKey],
            options: [.skipsHiddenFiles]
        ) else { return }

        struct FileMeta {
            let url: URL
            let size: Int
            let modified: Date
        }
        var metas: [FileMeta] = []
        var total = 0
        for url in urls where url.pathExtension == "img" {
            guard let vals = try? url.resourceValues(forKeys: [.fileSizeKey, .contentModificationDateKey]),
                  let size = vals.fileSize else { continue }
            total += size
            metas.append(FileMeta(url: url, size: size, modified: vals.contentModificationDate ?? .distantPast))
        }
        guard total > maxBytes else { return }
        metas.sort { $0.modified < $1.modified }
        for item in metas where total > maxBytes {
            try? fm.removeItem(at: item.url)
            total -= item.size
        }
    }
}
