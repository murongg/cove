package dev.cove.mobile

import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.unit.sp
import dev.cove.mobile.data.LiveCoveServeClient
import dev.cove.mobile.model.ChatFile
import dev.cove.mobile.model.ChatTurn
import dev.cove.mobile.model.PairedHostCredentials
import dev.cove.mobile.ui.components.buildInlineMarkdown
import dev.cove.mobile.ui.theme.CoveDarkPalette
import kotlinx.coroutines.test.runTest
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okio.Buffer
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Test
import java.nio.file.Files

class ChatFileDownloadTest {
    @Test
    fun chatTurnMatchesLinksAndFiltersCardFiles() {
        val quoteFile = ChatFile(
            id = "f-pdf",
            name = "报价单 2026.pdf",
            path = "output/报价单 2026.pdf",
            size = 1024L,
            mimeType = "application/pdf",
            links = listOf("file:///worktree/output/%E6%8A%A5%E4%BB%B7%E5%8D%95%202026.pdf")
        )
        val codeFile = ChatFile(
            id = "f-code",
            name = "main.go",
            path = "internal/main.go",
            size = 256L,
            mimeType = "text/plain",
            links = listOf("internal/main.go#L42")
        )
        val attachedCSV = ChatFile(
            id = "f-csv",
            name = "items.csv",
            path = "items.csv",
            size = 128L,
            mimeType = "text/csv",
            attached = true
        )
        val turn = ChatTurn(
            id = "turn-1",
            role = ChatTurn.Role.ASSISTANT,
            text = "Done",
            files = listOf(quoteFile, codeFile, attachedCSV)
        )

        assertEquals("f-pdf", turn.matchFile("file:///worktree/output/%E6%8A%A5%E4%BB%B7%E5%8D%95%202026.pdf")?.id)
        assertEquals("f-pdf", turn.matchFile("./output/报价单 2026.pdf")?.id)
        assertEquals("f-code", turn.matchFile("internal/main.go:42")?.id)
        assertNull(turn.matchFile("https://example.test/output/quote.pdf"))

        assertEquals(listOf("f-pdf", "f-csv"), turn.cardFiles.map { it.id })
    }

    @Test
    fun buildInlineMarkdownAttachesClickableLinkAnnotation() {
        val clicked = mutableListOf<String>()
        val annotated = buildInlineMarkdown(
            text = "Download [报价单.pdf](output/quote.pdf) now",
            pal = CoveDarkPalette,
            baseSize = 14.sp,
            onLinkClick = { clicked.add(it) }
        )
        val links = annotated.getLinkAnnotations(0, annotated.length)
        assertEquals(1, links.size)
        val link = links.first().item as? LinkAnnotation.Clickable
        assertNotNull(link)
        assertEquals("output/quote.pdf", link!!.tag)
        link.linkInteractionListener?.onClick(link)
        assertEquals(listOf("output/quote.pdf"), clicked)
    }

    @Test
    fun liveClientDecodesFilesAndStreamsDownloadWithCaching() = runTest {
        val pdfBytes = "%PDF-1.4\n% synthetic quote\n%%EOF\n".toByteArray()
        val server = MockWebServer()
        server.start()
        try {
            val threadJSON = """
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
                          "id": "file-abc123",
                          "name": "quote.pdf",
                          "path": "output/quote.pdf",
                          "size": ${pdfBytes.size},
                          "mime_type": "application/pdf",
                          "links": ["output/quote.pdf"]
                        }
                      ]
                    }
                  ]
                }
            """.trimIndent()
            server.enqueue(MockResponse().setResponseCode(200).setBody(threadJSON))
            server.enqueue(
                MockResponse()
                    .setResponseCode(200)
                    .addHeader("Content-Type", "application/pdf")
                    .setBody(Buffer().write(pdfBytes))
            )
            val updatedPdfBytes = "%PDF-1.4\n% revised quote!!\n%%EOF\n".toByteArray()
            server.enqueue(
                MockResponse()
                    .setResponseCode(200)
                    .addHeader("Content-Type", "application/pdf")
                    .setBody(Buffer().write(updatedPdfBytes))
            )

            val client = LiveCoveServeClient(
                PairedHostCredentials(
                    baseURL = server.url("/").toString().trimEnd('/'),
                    token = "test-token",
                    deviceID = "dev-1",
                    hostName = "Synthetic Host"
                )
            )
            val thread = client.fetchThread("th-1")
            assertEquals(1, thread.messages.size)
            val files = thread.messages.first().files
            assertEquals(1, files.size)
            assertEquals("quote.pdf", files.first().name)
            assertEquals("application/pdf", files.first().mimeType)

            val cacheDir = Files.createTempDirectory("cove-android-file-test").toFile()
            try {
                val first = client.downloadMessageFile("th-1", "m-1", files.first(), cacheDir)
                assertEquals("quote.pdf", first.name)
                assertArrayEquals(pdfBytes, first.readBytes())

                val req1 = server.takeRequest()
                assertEquals("/api/v1/threads/th-1?message_limit=30", req1.path)
                val req2 = server.takeRequest()
                assertEquals("/api/v1/threads/th-1/messages/m-1/files/file-abc123?download=1", req2.path)
                assertEquals("Bearer test-token", req2.getHeader("Authorization"))

                // Second call reuses the cached local file without issuing another request.
                val second = client.downloadMessageFile("th-1", "m-1", files.first(), cacheDir)
                assertEquals(first.absolutePath, second.absolutePath)
                assertEquals(2, server.requestCount)

                // A new host version busts the local cache and fetches the revised bytes.
                val updated = files.first().copy(version = "rev-2", size = updatedPdfBytes.size.toLong())
                val third = client.downloadMessageFile("th-1", "m-1", updated, cacheDir)
                assertArrayEquals(updatedPdfBytes, third.readBytes())
                assertEquals(3, server.requestCount)
            } finally {
                cacheDir.deleteRecursively()
            }
        } finally {
            server.shutdown()
        }
    }
}
