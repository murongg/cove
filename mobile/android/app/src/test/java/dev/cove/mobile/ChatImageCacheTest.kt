package dev.cove.mobile

import dev.cove.mobile.data.BoundedImageCache
import dev.cove.mobile.data.DiskImageCache
import dev.cove.mobile.data.LiveCoveServeClient
import dev.cove.mobile.data.chatImageCacheKey
import dev.cove.mobile.data.computeImageSampleSize
import dev.cove.mobile.model.ChatImage
import dev.cove.mobile.model.ComposerChip
import dev.cove.mobile.model.PairedHostCredentials
import dev.cove.mobile.model.PermissionMode
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.delay
import kotlinx.coroutines.test.runTest
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okio.Buffer
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.IOException
import java.nio.file.Files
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
        assertEquals(2.0f, ChatImage("img", "a", width = 2400, height = 1200).clampedAspectRatio)
        assertNull(ChatImage("img", "a").clampedAspectRatio)
    }

    @Test
    fun diskCachePersistsAcrossInstancesPrunesLruAndClears() {
        val dir = Files.createTempDirectory("cove-disk-img-test").toFile()
        try {
            val payloadA = ByteArray(120) { 1 }
            val payloadB = ByteArray(120) { 2 }
            val payloadC = ByteArray(120) { 3 }

            val first = DiskImageCache({ dir }, maxDiskBytes = 260)
            first.setHostScope("https://host-a.test")
            first.write("k-a", payloadA)
            Thread.sleep(15)
            first.write("k-b", payloadB)

            val second = DiskImageCache({ dir }, maxDiskBytes = 260)
            second.setHostScope("https://host-a.test")
            assertArrayEquals(payloadA, second.read("k-a"))

            val otherHost = DiskImageCache({ dir }, maxDiskBytes = 260)
            otherHost.setHostScope("https://host-b.test")
            assertNull(otherHost.read("k-a"))

            Thread.sleep(15)
            second.write("k-c", payloadC)
            assertArrayEquals(payloadC, second.read("k-c"))
            val surviving = listOfNotNull(second.read("k-a"), second.read("k-b"), second.read("k-c")).size
            assertEquals(2, surviving)

            second.clear()
            assertNull(second.read("k-c"))
        } finally {
            dir.deleteRecursively()
        }
    }

    @Test
    fun liveClientRequestsThumbnailsAndUploadsMultipartWithLegacyFallback() = runTest {
        val server = MockWebServer()
        server.start()
        try {
            val base = server.url("").toString().trimEnd('/')
            val client = LiveCoveServeClient(
                PairedHostCredentials(baseURL = base, token = "tok", deviceID = "dev", hostName = "Mock")
            )
            val sampleBytes = byteArrayOf(1, 2, 3, 4)

            server.enqueue(
                MockResponse().setResponseCode(200)
                    .setHeader("Content-Type", "image/jpeg")
                    .setBody(Buffer().write(sampleBytes))
            )
            val got = client.fetchMessageImage("t1", "m1", ChatImage("img-1", "shot"))
            assertArrayEquals(sampleBytes, got)
            val imgReq = server.takeRequest()
            assertEquals("/api/v1/threads/t1/messages/m1/images/img-1?w=1080", imgReq.path)

            server.enqueue(MockResponse().setResponseCode(202).setBody("""{"id":"u1"}"""))
            val chip = ComposerChip(label = "shot.png", kind = ComposerChip.Kind.IMAGE, attachmentData = sampleBytes, attachmentThreadId = "t1")
            client.sendMessage("t1", "Look", listOf(chip), PermissionMode.ASK)
            val multiReq = server.takeRequest()
            assertTrue(multiReq.getHeader("Content-Type").orEmpty().startsWith("multipart/form-data;"))
            val rawBody = multiReq.body.readUtf8()
            assertTrue(rawBody.contains("name=\"metadata\""))
            assertTrue(rawBody.contains("name=\"file\"; filename=\"shot.png\""))

            server.enqueue(MockResponse().setResponseCode(400).setBody("""{"error":"invalid attachment message"}"""))
            server.enqueue(MockResponse().setResponseCode(202).setBody("""{"id":"u2"}"""))
            client.sendMessage("t1", "Look", listOf(chip), PermissionMode.ASK)
            val attempt1 = server.takeRequest()
            val attempt2 = server.takeRequest()
            assertTrue(attempt1.getHeader("Content-Type").orEmpty().startsWith("multipart/form-data;"))
            assertTrue(attempt2.getHeader("Content-Type").orEmpty().startsWith("application/json"))
        } finally {
            server.shutdown()
        }
    }
}
