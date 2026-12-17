package dev.cove.mobile

import dev.cove.mobile.data.BoundedImageCache
import dev.cove.mobile.data.chatImageCacheKey
import dev.cove.mobile.data.computeImageSampleSize
import dev.cove.mobile.model.ChatImage
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.delay
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import java.io.IOException
import java.util.concurrent.atomic.AtomicInteger

class ChatImageCacheTest {
    private data class FakeImage(val label: String, val byteCount: Int)

    @Test
    fun cacheReusesEntryAcrossScrollReloads() = runTest {
        val cache = BoundedImageCache<FakeImage>(maxBytes = 1024, maxEntries = 8) { it.byteCount }
        val calls = AtomicInteger(0)

        assertNull(cache.get("k1"))
        val first = cache.getOrLoad("k1") {
            calls.incrementAndGet()
            FakeImage("one", 100)
        }
        assertEquals("one", first?.label)
        assertEquals(1, calls.get())

        // Synchronous hit simulates LazyColumn recomposing a scrolled-back item.
        assertEquals("one", cache.get("k1")?.label)
        val second = cache.getOrLoad("k1") {
            calls.incrementAndGet()
            FakeImage("two", 100)
        }
        assertEquals("one", second?.label)
        assertEquals(1, calls.get())
    }

    @Test
    fun concurrentLoadsCoalesceSingleFetch() = runTest {
        val cache = BoundedImageCache<FakeImage>(maxBytes = 1024, maxEntries = 8) { it.byteCount }
        val calls = AtomicInteger(0)

        val results = listOf(1, 2, 3).map {
            async {
                cache.getOrLoad("shared") {
                    calls.incrementAndGet()
                    delay(30)
                    FakeImage("shared-img", 200)
                }
            }
        }.awaitAll()

        assertEquals(listOf("shared-img", "shared-img", "shared-img"), results.map { it?.label })
        assertEquals(1, calls.get())
    }

    @Test
    fun evictsLeastRecentlyUsedWhenByteBudgetExceeded() = runTest {
        val cache = BoundedImageCache<FakeImage>(maxBytes = 250, maxEntries = 8) { it.byteCount }

        cache.getOrLoad("a") { FakeImage("A", 100) }
        cache.getOrLoad("b") { FakeImage("B", 100) }
        // Touch "a" so "b" becomes least recently used.
        assertEquals("A", cache.get("a")?.label)

        cache.getOrLoad("c") { FakeImage("C", 100) }

        assertEquals("A", cache.get("a")?.label)
        assertNull(cache.get("b"))
        assertEquals("C", cache.get("c")?.label)
    }

    @Test
    fun failedLoadIsNotCachedAndCanRetry() = runTest {
        val cache = BoundedImageCache<FakeImage>(maxBytes = 1024, maxEntries = 8) { it.byteCount }
        val calls = AtomicInteger(0)

        val failed = cache.getOrLoad("retry") {
            calls.incrementAndGet()
            throw IOException("transient failure")
        }
        assertNull(failed)
        assertNull(cache.get("retry"))

        val recovered = cache.getOrLoad("retry") {
            calls.incrementAndGet()
            FakeImage("ok", 64)
        }
        assertEquals("ok", recovered?.label)
        assertEquals(2, calls.get())
    }

    @Test
    fun clearDropsCachedEntries() = runTest {
        val cache = BoundedImageCache<FakeImage>(maxBytes = 1024, maxEntries = 8) { it.byteCount }
        cache.getOrLoad("a") { FakeImage("A", 100) }
        cache.clear()
        assertNull(cache.get("a"))
    }

    @Test
    fun computeSampleSizeDownsamplesOversizedImages() {
        assertEquals(1, computeImageSampleSize(800, 600, maxPixelSize = 1080))
        assertEquals(1, computeImageSampleSize(1080, 1080, maxPixelSize = 1080))
        assertEquals(2, computeImageSampleSize(2160, 1080, maxPixelSize = 1080))
        assertEquals(4, computeImageSampleSize(4000, 3000, maxPixelSize = 1080))
        assertEquals(1, computeImageSampleSize(0, 0, maxPixelSize = 1080))
    }

    @Test
    fun cacheKeyDistinguishesHostAndRemoteImages() {
        val hostA = chatImageCacheKey("t1", "m1", ChatImage("img", "a"))
        val hostB = chatImageCacheKey("t1", "m2", ChatImage("img", "a"))
        val remote = chatImageCacheKey("t1", "m1", ChatImage("img", "a", url = "https://cdn.test/x.png"))
        assertEquals("host:t1/m1/img", hostA)
        assertEquals("host:t1/m2/img", hostB)
        assertEquals("url:https://cdn.test/x.png", remote)
    }
}
