package dev.cove.mobile.data

import android.graphics.BitmapFactory
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import dev.cove.mobile.model.ChatImage
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

internal const val DEFAULT_CHAT_IMAGE_CACHE_BYTES = 48 * 1024 * 1024
internal const val DEFAULT_CHAT_IMAGE_CACHE_ENTRIES = 80
internal const val DEFAULT_CHAT_IMAGE_MAX_PIXELS = 1080

internal fun chatImageCacheKey(threadId: String, messageId: String, image: ChatImage): String {
    val remoteUrl = image.url
    if (!remoteUrl.isNullOrEmpty()) return "url:$remoteUrl"
    return "host:$threadId/$messageId/${image.id}"
}

internal fun computeImageSampleSize(width: Int, height: Int, maxPixelSize: Int = DEFAULT_CHAT_IMAGE_MAX_PIXELS): Int {
    val longestSide = maxOf(width, height)
    if (longestSide <= 0 || maxPixelSize <= 0) return 1
    var sampleSize = 1
    while (longestSide / sampleSize > maxPixelSize) {
        sampleSize *= 2
    }
    return sampleSize
}

internal fun decodeChatImageBitmap(bytes: ByteArray, maxPixelSize: Int = DEFAULT_CHAT_IMAGE_MAX_PIXELS): ImageBitmap? {
    val options = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    BitmapFactory.decodeByteArray(bytes, 0, bytes.size, options)
    if (options.outWidth <= 0 || options.outHeight <= 0) return null
    options.inSampleSize = computeImageSampleSize(options.outWidth, options.outHeight, maxPixelSize)
    options.inJustDecodeBounds = false
    val bitmap = BitmapFactory.decodeByteArray(bytes, 0, bytes.size, options) ?: return null
    // Hint HWUI on the worker thread so first-frame draw in LazyColumn avoids texture upload stutter.
    bitmap.prepareToDraw()
    return bitmap.asImageBitmap()
}

/**
 * Thread-safe, byte-bounded in-memory LRU cache with per-key request coalescing.
 * Synchronous [get] lets Compose render scrolled-back images on frame 1 without re-fetching.
 */
internal class BoundedImageCache<V : Any>(
    private val maxBytes: Int = DEFAULT_CHAT_IMAGE_CACHE_BYTES,
    private val maxEntries: Int = DEFAULT_CHAT_IMAGE_CACHE_ENTRIES,
    private val costOf: (V) -> Int
) {
    private val lock = Any()
    private val entries = LinkedHashMap<String, V>(16, 0.75f, true)
    private val costs = HashMap<String, Int>()
    private val keyLocks = HashMap<String, Mutex>()
    private var totalBytes = 0
    private var generation = 0L

    fun get(key: String): V? = synchronized(lock) { entries[key] }

    fun put(key: String, value: V) {
        val cost = costOf(value).coerceAtLeast(1)
        synchronized(lock) {
            entries.remove(key)?.let {
                totalBytes -= costs.remove(key) ?: 0
            }
            if (cost > maxBytes || maxEntries <= 0) return
            entries[key] = value
            costs[key] = cost
            totalBytes += cost
            trimLocked()
        }
    }

    fun clear() {
        synchronized(lock) {
            generation++
            entries.clear()
            costs.clear()
            totalBytes = 0
        }
    }

    suspend fun getOrLoad(key: String, loader: suspend () -> V?): V? {
        get(key)?.let { return it }
        val (mutex, loadGeneration) = synchronized(lock) {
            keyLocks.getOrPut(key) { Mutex() } to generation
        }
        try {
            return mutex.withLock {
                get(key)?.let { return@withLock it }
                val loaded = try {
                    loader()
                } catch (e: CancellationException) {
                    throw e
                } catch (_: Exception) {
                    null
                }
                if (loaded != null) {
                    putIfCurrentGeneration(key, loaded, loadGeneration)
                }
                loaded
            }
        } finally {
            synchronized(lock) {
                if (!mutex.isLocked && keyLocks[key] === mutex) {
                    keyLocks.remove(key)
                }
            }
        }
    }

    private fun putIfCurrentGeneration(key: String, value: V, expectedGeneration: Long) {
        val cost = costOf(value).coerceAtLeast(1)
        synchronized(lock) {
            // Avoid repopulating the cache with an in-flight image from a disconnected host.
            if (generation != expectedGeneration || cost > maxBytes || maxEntries <= 0) return
            entries.remove(key)?.let {
                totalBytes -= costs.remove(key) ?: 0
            }
            entries[key] = value
            costs[key] = cost
            totalBytes += cost
            trimLocked()
        }
    }

    private fun trimLocked() {
        val iterator = entries.entries.iterator()
        while ((totalBytes > maxBytes || entries.size > maxEntries) && iterator.hasNext()) {
            val eldest = iterator.next()
            iterator.remove()
            totalBytes -= costs.remove(eldest.key) ?: 0
        }
    }
}
