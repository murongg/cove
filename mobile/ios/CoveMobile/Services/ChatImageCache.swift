import Foundation
import ImageIO
import UIKit

/// Thread-safe, memory-bounded cache and request coalescer for decoded chat image thumbnails.
/// Decodes and pre-renders images off the main thread so scrolling stays smooth without
/// re-downloading or re-decoding images whenever they re-enter the viewport.
final class ChatImageCache: @unchecked Sendable {
    static let defaultMaxBytes = 48 * 1024 * 1024
    static let defaultMaxPixelSize = 1080

    private struct InFlightEntry {
        let id: UUID
        let task: Task<UIImage?, Never>
        var waiters: Set<UUID>
    }

    private let cache = NSCache<NSString, UIImage>()
    private let maxPixelSize: Int
    private let lock = NSLock()
    private var inFlight: [String: InFlightEntry] = [:]

    init(
        maxBytes: Int = defaultMaxBytes,
        countLimit: Int = 80,
        maxPixelSize: Int = defaultMaxPixelSize
    ) {
        self.maxPixelSize = maxPixelSize
        cache.totalCostLimit = maxBytes
        cache.countLimit = countLimit
    }

    static func cacheKey(threadID: String, messageID: String, image: ChatImage) -> String {
        if let url = image.url?.absoluteString, !url.isEmpty {
            return "url:\(url)"
        }
        return "host:\(threadID)/\(messageID)/\(image.id)"
    }

    func cachedImage(forKey key: String) -> UIImage? {
        cache.object(forKey: key as NSString)
    }

    func clear() {
        let tasksToCancel: [Task<UIImage?, Never>]
        lock.lock()
        cache.removeAllObjects()
        tasksToCancel = inFlight.values.map(\.task)
        inFlight.removeAll()
        lock.unlock()
        tasksToCancel.forEach { $0.cancel() }
    }

    /// Loads, downsamples, and prepares a display-ready thumbnail off the main thread.
    /// Concurrent callers for the same key share one download and decode pass.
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
        let task = Task.detached(priority: .userInitiated) { [weak self] () -> UIImage? in
            defer { self?.finishEntry(forKey: key, entryID: entryID) }
            do {
                guard let data = try await loader(), !Task.isCancelled else {
                    return nil
                }
                guard let decoded = Self.decodeThumbnail(data: data, maxPixelSize: maxPixelSize),
                      !Task.isCancelled else {
                    return nil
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
}
