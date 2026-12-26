package dev.cove.mobile

import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.TextFieldValue
import dev.cove.mobile.data.*
import dev.cove.mobile.i18n.CoveL10n
import dev.cove.mobile.model.*
import dev.cove.mobile.store.*
import dev.cove.mobile.ui.screens.BotComposerDraftState
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.runTest
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.*
import org.junit.Test
import java.util.Locale

private class SyntheticBotsBackend : CoveBackendClient {
    var botsSupported = true
    var snapshot = BotsSnapshot(
        bots = listOf(
            BotModel(
                id = "bot-1",
                name = "Alpha Bot",
                slug = "alpha-bot",
                avatar = "whale",
                purpose = "Monitor synthetic CI",
                paused = false,
                provider = "claude",
                allowedRepos = listOf("demo-repo"),
                connectors = listOf(BotConnector("feishu", true, "#ops")),
                automations = listOf(BotAutomation("au-1", "Schedule", "Daily summary", "", "09:00", enabled = true)),
                items = listOf(
                    BotItem(
                        id = "item-1",
                        num = 7,
                        botId = "bot-1",
                        status = "needs_you",
                        kind = "approval",
                        title = "Run synthetic release check",
                        origin = "Feishu",
                        suggestions = listOf("Approve", "Deny")
                    )
                ),
                chats = listOf(BotChat("ch-1", "Home", messages = listOf(BotMessage(id = "m1", kind = "assistant", text = "Ready.")))),
                workers = listOf(BotWorker("wk-1", "bot-1", "ch-1", "demo-repo", "bot/demo", "Synthetic task", status = "ready", added = 2, removed = 1, filesCount = 1)),
                memories = listOf(BotMemoryEntry("mem-1", "2026-12-15", "Always run unit tests"))
            ),
            BotModel(id = "bot-2", name = "Beta Bot", slug = "beta-bot", avatar = "owl", paused = true, provider = "codex")
        ),
        groups = listOf(BotGroup("grp-1", "Synthetic Crew", listOf("bot-1", "bot-2"), "mention")),
        goals = mapOf("bot-1" to BotGoalBoard("suggest", 6, "", 2, listOf(BotGoal("g-1", "Keep CI green")))),
        activeRuns = listOf("chat:bot-1:ch-1"),
        repos = listOf("demo-repo", "extra-repo")
    )
    val resolvedDecisions = mutableListOf<Triple<String, String, String>>()
    val sentChatMessages = mutableListOf<Triple<String, String, String>>()
    val sentWorkerMessages = mutableListOf<Triple<String, String, String>>()
    val sentGroupMessages = mutableListOf<Pair<String, String>>()
    val cancelledGroups = mutableListOf<String>()
    val removedConnectors = mutableListOf<Triple<String, String, String>>()
    var failNextRequests: Throwable? = null
    var failAllOffline = false

    private fun checkFail() {
        failNextRequests?.let {
            failNextRequests = null
            throw it
        }
        if (failAllOffline) throw java.io.IOException("Host offline")
    }

    override suspend fun fetchSnapshot(refreshDiffs: Boolean) = WorkspaceSnapshot(
        host = HostProfile("h1", "Synth-Host", "http://127.0.0.1:8420", 10, true, true, "v1.0.0", listOf(10.0)),
        repos = listOf(HostRepo("r1", "demo-repo", "/tmp/demo-repo", "main")),
        agents = listOf(HostAgent("claude", AgentProvider.CLAUDE, "Claude", "Claude", true, true, "Claude")),
        threads = listOf(
            AgentThread(
                id = "th-1",
                repoName = "demo-repo",
                branch = "main",
                baseBranch = "main",
                title = "Synthetic thread",
                provider = AgentProvider.CLAUDE,
                model = "Claude",
                status = ThreadStatus.READY,
                snippet = "Done",
                timeLabel = "now",
                added = 0,
                deleted = 0
            )
        ),
        approvals = listOf(ApprovalGate("ap-1", "th-1", "demo-repo", "main", ".", AgentProvider.CLAUDE, "Bash", "echo hi", "now"))
    )

    override suspend fun fetchThread(id: String, before: String?) = fetchSnapshot().threads.first { it.id == id }
    override suspend fun fetchThreadDiffs(id: String) = emptyList<DiffFile>()
    override suspend fun listDirectory(path: String) = HostDirListing("/", "/", false, emptyList())
    override suspend fun registerRepo(path: String) = HostRepo("r", "r", path)
    override suspend fun answerQuestion(threadID: String, questionID: String, answers: List<AgentQuestionAnswer>?) {}
    override suspend fun resolveApproval(id: String, decision: ApprovalDecision) {}
    override suspend fun sendMessage(threadID: String, text: String, chips: List<ComposerChip>, mode: PermissionMode) = "ok"
    override suspend fun createThread(draft: NewTaskDraft) = throw UnsupportedOperationException()
    override suspend fun updateThreadModel(threadID: String, modelID: String, modelLabel: String, effort: String) = throw UnsupportedOperationException()
    override suspend fun deleteThread(threadID: String, removeWorktree: Boolean, discardIgnored: Boolean) {}

    override suspend fun fetchBotsSnapshot(): BotsSnapshot {
        checkFail()
        if (!botsSupported) throw CoveRemoteException.BotsUnsupported()
        return snapshot
    }

    override suspend fun createBot(draft: BotCreateDraft): BotModel {
        checkFail()
        val b = BotModel("bot-new", draft.name, "bot-new", draft.avatar, draft.purpose, false, draft.provider.apiId, allowedRepos = draft.allowedRepos, chats = listOf(BotChat("ch-new", "Home")))
        snapshot = snapshot.copy(bots = listOf(b) + snapshot.bots)
        return b
    }

    override suspend fun toggleBotPause(id: String): Boolean {
        checkFail()
        var nextPaused = false
        snapshot = snapshot.copy(bots = snapshot.bots.map {
            if (it.id == id) { nextPaused = !it.paused; it.copy(paused = nextPaused) } else it
        })
        return nextPaused
    }

    override suspend fun patchBot(id: String, patch: BotPatchDraft): BotModel {
        checkFail()
        var updated = snapshot.bots.first { it.id == id }
        patch.permissionMode?.let { updated = updated.copy(permissionMode = it) }
        patch.soul?.let { updated = updated.copy(soul = it) }
        snapshot = snapshot.copy(bots = snapshot.bots.map { if (it.id == id) updated else it })
        return updated
    }

    override suspend fun sendBotChatMessage(botId: String, chatId: String, text: String) {
        checkFail()
        sentChatMessages += Triple(botId, chatId, text)
    }

    override suspend fun sendBotWorkerMessage(botId: String, workerId: String, text: String) {
        checkFail()
        sentWorkerMessages += Triple(botId, workerId, text)
    }

    override suspend fun fetchBotWorkerDiff(botId: String, workerId: String) = listOf(
        BotDiffBuilder.buildDiffFile("demo.kt", "src/demo.kt", "M", "a\nb", "a\nb2\nc")
    )

    override suspend fun resolveBotItem(botId: String, itemId: String, decision: String) {
        checkFail()
        resolvedDecisions += Triple(botId, itemId, decision)
        snapshot = snapshot.copy(bots = snapshot.bots.map { b ->
            if (b.id != botId) b else b.copy(items = b.items.map {
                if (it.id != itemId) it else it.copy(resolved = decision, status = "closed")
            })
        })
    }

    override suspend fun changeBotGoal(botId: String, change: BotGoalChange) {
        checkFail()
        val cur = snapshot.goals[botId] ?: BotGoalBoard()
        val next = when (change.action) {
            "settings" -> cur.copy(mode = change.mode ?: cur.mode)
            "create" -> cur.copy(goals = cur.goals + BotGoal("g-new", change.objective.orEmpty()))
            else -> cur
        }
        snapshot = snapshot.copy(goals = snapshot.goals + (botId to next))
    }

    override suspend fun addBotMemory(botId: String, fact: String): BotMemoryEntry {
        checkFail()
        val m = BotMemoryEntry("mem-new", "2026-12-15", fact)
        snapshot = snapshot.copy(bots = snapshot.bots.map { if (it.id == botId) it.copy(memories = listOf(m) + it.memories) else it })
        return m
    }

    override suspend fun removeBotConnector(botId: String, kind: String, connectorId: String) {
        checkFail()
        removedConnectors += Triple(botId, kind, connectorId)
    }

    override suspend fun createBotGroup(name: String, memberBotIds: List<String>, routingMode: String): BotGroup {
        checkFail()
        val g = BotGroup("grp-new", name, memberBotIds, routingMode)
        snapshot = snapshot.copy(groups = listOf(g) + snapshot.groups)
        return g
    }

    override suspend fun sendBotGroupMessage(groupId: String, text: String) {
        checkFail()
        sentGroupMessages += groupId to text
    }

    override suspend fun cancelBotGroup(groupId: String) {
        checkFail()
        cancelledGroups += groupId
    }
}

private class StubBiometrics(var approve: Boolean = true) : CoveBiometricAuthenticator {
    var calls = 0
    override suspend fun authenticate(title: String, subtitle: String): Boolean {
        calls++
        return approve
    }
}

@OptIn(ExperimentalCoroutinesApi::class)
class BotsUnitTests {
    private fun l10nFactory(lang: AppLanguage) = CoveL10n(lang) { emptyMap() }

    @Test
    fun avatarSpecParseAndEncode() {
        val plain = BotAvatarSpec.parse("owl")
        assertFalse(plain.isBadge)
        assertEquals("owl", plain.mascotId)
        assertEquals("#E0E7FF", plain.bgHex)

        assertEquals("whale", BotAvatarSpec.encodeMascot("whale", "#CCFBF1"))
        assertEquals("whale:#FDE68A", BotAvatarSpec.encodeMascot("whale", "#FDE68A"))

        val badge = BotAvatarSpec.parse("badge:QA:#1E293B")
        assertTrue(badge.isBadge)
        assertEquals("QA", badge.badgeText)
        assertEquals("#1E293B", badge.bgHex)
    }

    @Test
    fun diffBuilderComputesAdditionsDeletionsAndContext() {
        val diff = BotDiffBuilder.buildDiffFile("demo.kt", "src/demo.kt", "M", "a\nb\nc", "a\nb2\nb3\nc")
        assertEquals("demo.kt", diff.name)
        assertEquals(2, diff.added)
        assertEquals(1, diff.deleted)
        assertTrue(diff.lines.any { it.kind == DiffLine.Kind.ADDITION && it.text == "b2" })
        assertTrue(diff.lines.any { it.kind == DiffLine.Kind.DELETION && it.text == "b" })
    }

    @Test
    fun storeBotsSyncFiltersUnifiedCountsAndActions() = runTest {
        val backend = SyntheticBotsBackend()
        val bio = StubBiometrics(approve = false)
        val store = CoveStore(
            client = backend,
            authenticator = bio,
            l10nFactory = ::l10nFactory,
            scope = CoroutineScope(SupervisorJob() + UnconfinedTestDispatcher(testScheduler))
        )

        store.refreshSnapshot(silent = true)
        store.refreshBotsSnapshot(silent = true)
        assertTrue(store.state.value.botsSupported)
        assertEquals(2, store.state.value.bots.size)
        assertEquals(1, store.state.value.allPendingBotItems.size)
        assertEquals(2, store.state.value.totalInboxPendingCount) // 1 agent + 1 bot
        assertEquals(1, store.state.value.runningBotCount)

        store.setBotsFilter(BotsFilter.NEEDS_YOU)
        assertEquals(listOf("bot-1"), store.state.value.filteredBots.map { it.id })
        store.setBotsFilter(BotsFilter.ALL)

        // Biometric gating blocks approval when denied
        store.resolveBotItem("bot-1", "item-1", "Approve")
        assertEquals(1, bio.calls)
        assertTrue(backend.resolvedDecisions.isEmpty())

        bio.approve = true
        store.resolveBotItem("bot-1", "item-1", "Approve")
        assertEquals(2, bio.calls)
        assertEquals(1, backend.resolvedDecisions.size)
        assertTrue(store.state.value.allPendingBotItems.isEmpty())

        // Create bot, pause toggle, patch, chat, worker diff, goals, memory, group
        store.createBot(BotCreateDraft("Gamma Bot", "QA", "otter", "", AgentProvider.CODEX, allowedRepos = listOf("demo-repo")))
        assertTrue(store.state.value.bots.any { it.id == "bot-new" })

        store.toggleBotPause("bot-2")
        assertEquals(false, store.state.value.bot("bot-2")?.paused)

        store.patchBot("bot-1", BotPatchDraft(permissionMode = "Accept edits"))
        assertEquals("Accept edits", store.state.value.bot("bot-1")?.permissionMode)

        store.sendBotChatMessage("bot-1", "ch-1", "Check CI")
        assertEquals(1, backend.sentChatMessages.size)

        store.loadBotWorkerDiff("bot-1", "wk-1")
        assertEquals(1, store.state.value.workerDiffsById["wk-1"]?.size)

        store.changeBotGoal("bot-1", BotGoalChange("settings", mode = "auto", limit = 6))
        assertEquals("auto", store.state.value.goalBoard("bot-1").mode)

        store.addBotMemory("bot-1", "Prefer pure Go")
        assertTrue(store.state.value.bot("bot-1")?.memories?.any { it.fact == "Prefer pure Go" } == true)

        store.createBotGroup("New Crew", listOf("bot-1", "bot-2"), "bot-1")
        assertTrue(store.state.value.botGroups.any { it.id == "grp-new" })

        store.sendBotGroupMessage("grp-1", "@Alpha Bot status")
        assertEquals(1, backend.sentGroupMessages.size)
    }

    @Test
    fun storeHandlesUnsupportedBotsHostGracefully() = runTest {
        val backend = SyntheticBotsBackend().apply { botsSupported = false }
        val store = CoveStore(
            client = backend,
            authenticator = StubBiometrics(),
            l10nFactory = ::l10nFactory,
            scope = CoroutineScope(SupervisorJob() + UnconfinedTestDispatcher(testScheduler))
        )
        store.refreshSnapshot(silent = true)
        store.refreshBotsSnapshot(silent = true)
        assertFalse(store.state.value.botsSupported)
        assertTrue(store.state.value.bots.isEmpty())
        assertEquals(1, store.state.value.approvals.size)
    }

    @Test
    fun liveClientWireProtocolMatchesGoBotsApi() = runTest {
        val server = MockWebServer()
        server.start()
        try {
            val baseUrl = server.url("/").toString().trimEnd('/')
            val client = LiveCoveServeClient(
                PairedHostCredentials(baseUrl, "tok-1", "dev-1", "Synth"),
                httpClient = OkHttpClient()
            )

            // 1. GET /api/v1/bots/snapshot
            server.enqueue(
                MockResponse().setResponseCode(200).setBody(
                    """
                    {
                      "bots": [{
                        "id": "b1", "name": "Whale", "slug": "whale", "avatar": "whale",
                        "provider": "claude", "permission_mode": "Ask for approval",
                        "allowed_repos": ["cove"],
                        "items": [{"id": "i1", "num": 3, "bot_id": "b1", "status": "needs_you", "kind": "approval", "title": "Ship", "suggestions": ["Approve"]}],
                        "chats": [{"id": "c1", "title": "Home", "origin": "Home", "messages": [{"id": "m1", "kind": "assistant", "text": "Hi", "streaming": true}]}]
                      }],
                      "groups": [{"id": "g1", "name": "Crew", "member_bot_ids": ["b1"], "reply_mode": "mention"}],
                      "goals": {"b1": {"mode": "auto", "limit": 6, "used": 1, "goals": [{"id": "gl1", "objective": "Green CI", "status": "active"}]}},
                      "active_runs": ["chat:b1:c1"],
                      "repos": ["cove"]
                    }
                    """.trimIndent()
                )
            )
            val snap = client.fetchBotsSnapshot()
            assertEquals(1, snap.bots.size)
            assertTrue(snap.bots[0].items[0].isPendingNeedsYou)
            assertTrue(snap.bots[0].chats[0].messages[0].streaming)
            assertEquals("auto", snap.goals["b1"]?.mode)

            // 2. POST /api/v1/bots verifies PascalCase CreateBotInput field names
            server.enqueue(MockResponse().setResponseCode(201).setBody("""{"id":"b2","name":"Otter","slug":"otter","avatar":"otter","provider":"codex"}"""))
            val created = client.createBot(BotCreateDraft("Otter", "Test", "otter", "", AgentProvider.CODEX, allowedRepos = listOf("cove")))
            assertEquals("b2", created.id)
            val req = server.takeRequest() // snapshot
            assertEquals("/api/v1/bots/snapshot", req.path)
            val createReq = server.takeRequest()
            assertEquals("/api/v1/bots", createReq.path)
            val bodyStr = createReq.body.readUtf8()
            assertTrue(bodyStr.contains("\"Name\":\"Otter\""))
            assertTrue(bodyStr.contains("\"AllowedRepos\":[\"cove\"]"))

            // 3. GET worker diff decodes Go git.FileChange fields
            server.enqueue(MockResponse().setResponseCode(200).setBody("""{"files":[{"Name":"a.go","Path":"pkg/a.go","ChangeKind":"M","OldContent":"old","NewContent":"new"}]}"""))
            val diffs = client.fetchBotWorkerDiff("b1", "w1")
            assertEquals(1, diffs.size)
            assertEquals(1, diffs[0].added)
            assertEquals(1, diffs[0].deleted)

            // 4. 404 maps to BotsUnsupported
            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
            try {
                client.fetchBotsSnapshot()
                fail("Expected BotsUnsupported")
            } catch (_: CoveRemoteException.BotsUnsupported) {
                // expected
            }
        } finally {
            server.shutdown()
        }
    }

    @Test
    fun triggerResolutionAndBlockedSenderRulesMatchGoBackend() {
        val explicit = BotMessage(id = "m1", kind = "assistant", triggerKind = "automation", triggerLabel = "Morning digest", text = "All green")
        val r1 = explicit.resolvedTrigger()
        assertEquals("automation", r1.kind)
        assertEquals("Morning digest", r1.label)
        assertEquals("All green", r1.body)

        val legacyAuto = BotMessage(id = "auto-1", kind = "assistant", text = "**[CI Watch]**\n\nBuild passed.")
        val r2 = legacyAuto.resolvedTrigger()
        assertEquals("automation", r2.kind)
        assertEquals("CI Watch", r2.label)
        assertEquals("Build passed.", r2.body)

        val legacyLook = BotMessage(id = "look-1", kind = "assistant", text = "**[Look around]**\n\nNo new alerts.")
        val r3 = legacyLook.resolvedTrigger()
        assertEquals("look_around", r3.kind)
        assertEquals("", r3.label)
        assertEquals("No new alerts.", r3.body)

        assertTrue(BotMessage(id = "b1", kind = "blocked", senderId = "tg:42", text = "hi", connectorKind = "telegram").canApproveSender)
        assertFalse(BotMessage(id = "b2", kind = "blocked", senderId = "tg:0", text = "hi", connectorKind = "telegram").canApproveSender)
        assertFalse(BotMessage(id = "b3", kind = "blocked", senderId = "hook-1", text = "hi", connectorKind = "webhook").canApproveSender)

        val bot = BotModel(
            id = "bot-1",
            name = "Alpha",
            slug = "alpha",
            whoCanAsk = listOf(BotAllowedUser("42", "42", "Member", "Telegram", "telegram"))
        )
        assertTrue(bot.isSenderAllowed("telegram", "tg:42"))
        assertFalse(bot.isSenderAllowed("feishu", "ou_999"))
    }

    @Test
    fun liveClientDecodesV040WireFieldsAndCallsNewEndpoints() = runTest {
        val server = MockWebServer()
        server.start()
        try {
            val baseUrl = server.url("/").toString().trimEnd('/')
            val client = LiveCoveServeClient(
                PairedHostCredentials(baseUrl, "tok-1", "dev-1", "Synth"),
                httpClient = OkHttpClient()
            )
            server.enqueue(
                MockResponse().setResponseCode(200).setBody(
                    """
                    {
                      "modes": {"b1::opencode": [{"ID": "plan", "Label": "Plan Mode", "Danger": false}]},
                      "connector_status": {"b1:telegram": "connection error"},
                      "bots": [{
                        "id": "b1", "name": "Whale", "slug": "whale", "provider": "opencode",
                        "automations": [{"id": "a1", "trigger": "Schedule", "title": "Ping", "schedule": "0 9 * * *", "silent_when_ok": true, "enabled": true}],
                        "chats": [{"id": "c1", "title": "Home", "messages": [
                          {"id": "m1", "kind": "assistant", "trigger_kind": "automation", "trigger_label": "Ping", "text": "Done", "tool_calls": [{"id": "tc1", "label": "Bash", "command": "exit 1", "done": true, "failed": true}]},
                          {"id": "m2", "kind": "offer_create_bot", "text": "Create helper", "create_bot_offer": {"name": "Helper", "purpose": "QA", "avatar": "owl"}}
                        ]}]
                      }],
                      "goals": {"b1": {"mode": "suggest", "limit": 6, "goals": [{"id": "g1", "objective": "Watch", "status": "active", "skill": "Check logs first"}]}},
                      "groups": []
                    }
                    """.trimIndent()
                )
            )
            val snap = client.fetchBotsSnapshot()
            assertEquals("Plan Mode", snap.modes["b1::opencode"]?.firstOrNull()?.label)
            assertEquals("connection error", snap.connectorStatus["b1:telegram"])
            assertTrue(snap.bots[0].automations.first().silentWhenOK)
            assertTrue(snap.bots[0].chats[0].messages[0].toolCalls.first().failed)
            assertEquals("Helper", snap.bots[0].chats[0].messages[1].createBotOffer?.name)
            assertEquals("Check logs first", snap.goals["b1"]?.goals?.firstOrNull()?.skill)
            server.takeRequest()

            repeat(5) { server.enqueue(MockResponse().setResponseCode(200).setBody("""{"ok":true}""")) }
            server.enqueue(MockResponse().setResponseCode(201).setBody("""{"id":"a2","trigger":"Schedule","title":"Nightly","schedule":"0 0 * * *","silent_when_ok":true,"enabled":true}"""))

            client.allowBlockedBotSender("b1", "blk-1")
            client.addBotAllowedUser("b1", BotAllowedUser("tg:9", "SynthUser", "Member", "Telegram", "telegram"))
            client.keepOnlyBotOwner("b1")
            client.updateBotMemory("b1", "mem-1", "Updated fact")
            client.deleteBotAutomation("b1", "a2")
            client.addBotAutomation("b1", BotAutomationDraft("Nightly", "Check", schedule = "0 0 * * *", silentWhenOK = true))

            assertEquals("/api/v1/bots/b1/allow-blocked", server.takeRequest().path)
            assertEquals("/api/v1/bots/b1/allowed-users", server.takeRequest().path)
            assertEquals("/api/v1/bots/b1/keep-only-owner", server.takeRequest().path)
            assertEquals("/api/v1/bots/b1/memory/mem-1", server.takeRequest().path)
            assertEquals("/api/v1/bots/b1/automations/a2", server.takeRequest().path)
            assertEquals("/api/v1/bots/b1/automations", server.takeRequest().path)
        } finally {
            server.shutdown()
        }
    }

    @Test
    fun storeNotifiesOnNewlyArrivedBotNeedsYouItem() = runTest {
        val notified = mutableListOf<Pair<String, String>>()
        val fakeNotifier = object : CoveNotifier {
            override fun hasPermission() = true
            override fun notify(id: Int, title: String, body: String, threadId: String?, pairingId: String?) {
                notified += title to body
            }
        }
        val backend = SyntheticBotsBackend()
        val store = CoveStore(
            client = backend,
            authenticator = StubBiometrics(),
            notifier = fakeNotifier,
            l10nFactory = ::l10nFactory,
            scope = CoroutineScope(SupervisorJob() + UnconfinedTestDispatcher(testScheduler))
        )

        // Initial snapshot populates baseline without spamming notifications
        store.refreshBotsSnapshot(silent = true)
        assertTrue(notified.isEmpty())

        // Subsequent SSE refresh with a newly arrived Needs You item triggers local notification
        val newItem = BotItem(id = "item-2", num = 8, botId = "bot-1", status = "needs_you", kind = "approval", title = "Deploy staging")
        backend.snapshot = backend.snapshot.copy(
            bots = backend.snapshot.bots.map { b ->
                if (b.id != "bot-1") b else b.copy(items = b.items + newItem)
            }
        )
        store.refreshBotsSnapshot(silent = true)
        assertEquals(1, notified.size)
        assertTrue(notified[0].first.contains("Alpha Bot"))
        assertEquals("Deploy staging", notified[0].second)
    }

    @Test
    fun botComposerDraftStateClearsImeCompositionAndAdvancesResetKey() {
        val composer = BotComposerDraftState()
        assertFalse(composer.canSend)
        assertNull(composer.consumeForSend {})
        assertEquals(0, composer.resetKey)

        // Simulate active Chinese IME composing span when the user taps Send.
        composer.onValueChange(
            TextFieldValue(
                text = "你好",
                selection = TextRange(2),
                composition = TextRange(0, 2)
            )
        )
        assertTrue(composer.canSend)

        var dismissed = false
        val sent = composer.consumeForSend {
            dismissed = true
            // Simulate Android IME flushing composing text during focus clear.
            composer.onValueChange(
                TextFieldValue(
                    text = "你好世界",
                    selection = TextRange(4),
                    composition = null
                )
            )
        }

        assertTrue(dismissed)
        assertEquals("你好世界", sent)
        assertEquals("", composer.text)
        assertEquals(TextRange.Zero, composer.value.selection)
        assertNull(composer.value.composition)
        assertEquals(1, composer.resetKey)
        assertFalse(composer.canSend)

        // Immediate second send is a no-op.
        assertNull(composer.consumeForSend {})
        assertEquals(1, composer.resetKey)

        // Mention insertion appends @Name with cursor at the end.
        composer.insertMention("Alpha")
        assertEquals("@Alpha ", composer.text)
        assertEquals(TextRange(7), composer.value.selection)
        composer.onValueChange(TextFieldValue("@Alpha @", selection = TextRange(8)))
        composer.insertMention("Beta")
        assertEquals("@Alpha @Beta ", composer.text)
        assertEquals(TextRange(13), composer.value.selection)
    }

    @Test
    fun builtInBotTemplateIdsMatchGoBackend() {
        assertEquals(
            listOf("release-ready", "pr-reviewer", "oncall-triage", "custom"),
            BotTemplatePreset.all.map { it.id }
        )
    }

    @Test
    fun approvalDenialClassificationCoversAll8LocalesAnd3OptionCards() = runTest {
        // Binary [Allow, Deny] cards classify suggestions[1] as denial regardless of custom wording.
        assertTrue(isBotApprovalDenial("Skip this", listOf("Proceed", "Skip this")))
        assertFalse(isBotApprovalDenial("Proceed", listOf("Proceed", "Skip this")))

        // 3-option worker PR approval cards MUST NOT classify index 1 ("Draft PR" / "仅推送草稿 PR") as denial.
        val prSuggestionsEn = listOf("Approve & Push", "Draft PR", "Deny")
        assertFalse(isBotApprovalDenial("Approve & Push", prSuggestionsEn))
        assertFalse(isBotApprovalDenial("Draft PR", prSuggestionsEn))
        assertTrue(isBotApprovalDenial("Deny", prSuggestionsEn))

        val prSuggestionsZh = listOf("批准并推送", "仅推送草稿 PR", "拒绝")
        assertFalse(isBotApprovalDenial("批准并推送", prSuggestionsZh))
        assertFalse(isBotApprovalDenial("仅推送草稿 PR", prSuggestionsZh))
        assertTrue(isBotApprovalDenial("拒绝", prSuggestionsZh))

        // Localized denial keywords across all 8 bundled locales match even when suggestions are empty.
        val allLocaleDenials = listOf(
            "Deny", "Decline", "Reject", "Cancel",
            "拒绝", "拒絕", "暂缓", "暫緩",
            "拒否", "거부",
            "Ablehnen", "Refuser", "Denegar", "Rechazar",
            "取消", "キャンセル", "취소", "Abbrechen", "Annuler", "Cancelar"
        )
        allLocaleDenials.forEach { label ->
            assertTrue("Expected '$label' to be classified as denial", isBotApprovalDenial(label, emptyList()))
        }
        assertFalse(isBotApprovalDenial("", emptyList()))
        assertFalse(isBotApprovalDenial("Approve", emptyList()))

        // Verify store biometric gating skips prompt on localized denial and enforces it on "Draft PR".
        val backend = SyntheticBotsBackend()
        val prItem = BotItem(
            id = "item-pr",
            num = 12,
            botId = "bot-1",
            status = "needs_you",
            kind = "approval",
            title = "Push worker branch",
            suggestions = prSuggestionsEn
        )
        backend.snapshot = backend.snapshot.copy(
            bots = backend.snapshot.bots.map { b -> if (b.id == "bot-1") b.copy(items = listOf(prItem)) else b }
        )
        val bio = StubBiometrics(approve = false)
        val store = CoveStore(
            client = backend,
            authenticator = bio,
            l10nFactory = ::l10nFactory,
            scope = CoroutineScope(SupervisorJob() + UnconfinedTestDispatcher(testScheduler))
        )
        store.refreshBotsSnapshot(silent = true)

        // "Draft PR" must require biometric approval (blocked when bio returns false).
        store.resolveBotItem("bot-1", "item-pr", "Draft PR")
        assertEquals(1, bio.calls)
        assertTrue(backend.resolvedDecisions.isEmpty())

        // Localized German denial bypasses biometric prompt and resolves immediately.
        store.resolveBotItem("bot-1", "item-pr", "Ablehnen")
        assertEquals(1, bio.calls)
        assertEquals(1, backend.resolvedDecisions.size)
        assertEquals("Ablehnen", backend.resolvedDecisions.first().third)
    }

    @Test
    fun mcpMultiInstanceConnectorIdWireParsingSerializationAndDeletion() = runTest {
        val server = MockWebServer()
        server.start()
        try {
            val baseUrl = server.url("/").toString().trimEnd('/')
            val client = LiveCoveServeClient(
                PairedHostCredentials(baseUrl, "tok-1", "dev-1", "Synth"),
                httpClient = OkHttpClient()
            )
            server.enqueue(
                MockResponse().setResponseCode(200).setBody(
                    """
                    {
                      "bots": [{
                        "id": "b1", "name": "Whale", "slug": "whale", "provider": "claude",
                        "connectors": [
                          {"id": "mcp-docs", "kind": "mcp", "enabled": true, "settings": {"name": "Docs MCP"}},
                          {"id": "mcp-db", "kind": "mcp", "enabled": false, "settings": {"name": "DB MCP"}},
                          {"kind": "telegram", "enabled": true, "target": "@ops"}
                        ]
                      }],
                      "groups": []
                    }
                    """.trimIndent()
                )
            )
            val snap = client.fetchBotsSnapshot()
            val connectors = snap.bots.first().connectors
            assertEquals(3, connectors.size)
            assertEquals("mcp-docs", connectors[0].id)
            assertEquals("mcp-docs", connectors[0].stableKey)
            assertEquals("Docs MCP", connectors[0].displayName)
            assertEquals("mcp-db", connectors[1].id)
            assertEquals("mcp-db", connectors[1].stableKey)
            assertEquals("", connectors[2].id)
            assertEquals("telegram", connectors[2].stableKey)
            assertEquals(3, connectors.map { it.stableKey }.distinct().size)
            server.takeRequest()

            // configureBotConnector includes "id" when non-empty and omits when empty.
            server.enqueue(MockResponse().setResponseCode(200).setBody("""{"ok":true}"""))
            client.configureBotConnector("b1", connectors[0].copy(enabled = false), "")
            val cfgReq1 = server.takeRequest()
            val cfgBody1 = cfgReq1.body.readUtf8()
            assertTrue(cfgBody1.contains("\"id\":\"mcp-docs\""))

            server.enqueue(MockResponse().setResponseCode(200).setBody("""{"ok":true}"""))
            client.configureBotConnector("b1", connectors[2], "")
            val cfgBody2 = server.takeRequest().body.readUtf8()
            assertFalse(cfgBody2.contains("\"id\":"))

            // removeBotConnector sends ?id=... only when connectorId is non-empty.
            server.enqueue(MockResponse().setResponseCode(200).setBody("""{"ok":true}"""))
            client.removeBotConnector("b1", "mcp", "mcp-db")
            assertEquals("/api/v1/bots/b1/connectors/mcp?id=mcp-db", server.takeRequest().path)

            server.enqueue(MockResponse().setResponseCode(200).setBody("""{"ok":true}"""))
            client.removeBotConnector("b1", "telegram")
            assertEquals("/api/v1/bots/b1/connectors/telegram", server.takeRequest().path)
        } finally {
            server.shutdown()
        }
    }

    @Test
    fun urlPathSegmentsArePercentEncodedExactlyOnce() = runTest {
        val server = MockWebServer()
        server.start()
        try {
            val baseUrl = server.url("/").toString().trimEnd('/')
            val client = LiveCoveServeClient(
                PairedHostCredentials(baseUrl, "tok-1", "dev-1", "Synth"),
                httpClient = OkHttpClient()
            )
            val trickyBotId = "bot/1 100% ?#"
            val trickyMemId = "mem/a %?#"
            val trickyGroupId = "grp/x %#?"

            repeat(3) { server.enqueue(MockResponse().setResponseCode(200).setBody("""{"ok":true}""")) }
            client.forgetBotMemory(trickyBotId, trickyMemId)
            client.removeBotConnector(trickyBotId, "mcp", "inst/1 %#")
            client.cancelBotGroup(trickyGroupId)

            val memReq = server.takeRequest()
            val memPath = memReq.path.orEmpty()
            assertEquals("/api/v1/bots/bot%2F1%20100%25%20%3F%23/memory/mem%2Fa%20%25%3F%23", memPath)
            assertFalse("Must not double-encode / to %252F", memPath.contains("%252F"))
            assertFalse("Must not double-encode space to %2520", memPath.contains("%2520"))
            assertFalse("Must not double-encode % to %2525", memPath.contains("%2525"))
            assertEquals(trickyBotId, memReq.requestUrl?.pathSegments?.get(3))
            assertEquals(trickyMemId, memReq.requestUrl?.pathSegments?.get(5))

            val connReq = server.takeRequest()
            val connPath = connReq.path.orEmpty()
            assertTrue(connPath.startsWith("/api/v1/bots/bot%2F1%20100%25%20%3F%23/connectors/mcp?"))
            assertFalse(connPath.contains("%252F"))
            assertEquals("inst/1 %#", connReq.requestUrl?.queryParameter("id"))

            val grpReq = server.takeRequest()
            val grpPath = grpReq.path.orEmpty()
            assertEquals("/api/v1/bots/groups/grp%2Fx%20%25%23%3F/cancel", grpPath)
            assertEquals(trickyGroupId, grpReq.requestUrl?.pathSegments?.get(4))
        } finally {
            server.shutdown()
        }
    }

    @Test
    fun liveClientParsesQueuesAndCancelsBotGroup() = runTest {
        val server = MockWebServer()
        server.start()
        try {
            val baseUrl = server.url("/").toString().trimEnd('/')
            val client = LiveCoveServeClient(
                PairedHostCredentials(baseUrl, "tok-1", "dev-1", "Synth"),
                httpClient = OkHttpClient()
            )
            server.enqueue(
                MockResponse().setResponseCode(200).setBody(
                    """
                    {
                      "bots": [],
                      "groups": [{"id": "g1", "name": "Crew", "member_bot_ids": ["b1"], "reply_mode": "mention"}],
                      "active_runs": ["grp:g1:b1"],
                      "queues": {
                        "chat:b1:c1": [{"id": "q1", "text": "Follow up", "sender": "Owner", "created_at": "2026-12-20T10:00:00Z"}],
                        "wk:w1": [{"id": "q2", "text": "Check tests", "sender": "Owner"}],
                        "grp:g1": [{"id": "q3", "text": "@Whale status", "sender": "Owner"}]
                      }
                    }
                    """.trimIndent()
                )
            )
            val snap = client.fetchBotsSnapshot()
            assertEquals(1, snap.queues["chat:b1:c1"]?.size)
            assertEquals("Follow up", snap.queues["chat:b1:c1"]?.first()?.text)
            assertEquals("Owner", snap.queues["chat:b1:c1"]?.first()?.sender)
            assertEquals("Check tests", snap.queues["wk:w1"]?.first()?.text)
            assertEquals("@Whale status", snap.queues["grp:g1"]?.first()?.text)
            server.takeRequest()

            server.enqueue(MockResponse().setResponseCode(200).setBody("""{"ok":true}"""))
            client.cancelBotGroup("g1")
            val cancelReq = server.takeRequest()
            assertEquals("POST", cancelReq.method)
            assertEquals("/api/v1/bots/groups/g1/cancel", cancelReq.path)
        } finally {
            server.shutdown()
        }
    }

    @Test
    fun streamingSendsQueueOptimisticallyAndOfflineRollsBackCleanly() = runTest {
        val backend = SyntheticBotsBackend()
        backend.snapshot = backend.snapshot.copy(
            activeRuns = listOf("chat:bot-1:ch-1", "wk:wk-1", "grp:grp-1:bot-1")
        )
        val store = CoveStore(
            client = backend,
            authenticator = StubBiometrics(),
            l10nFactory = ::l10nFactory,
            scope = CoroutineScope(SupervisorJob() + UnconfinedTestDispatcher(testScheduler))
        )
        store.refreshBotsSnapshot(silent = true)
        assertTrue(store.state.value.isBotGroupRunning("grp-1"))

        // Offline while streaming: optimistic queued entry is rolled back cleanly with no phantom user bubble.
        backend.failAllOffline = true
        val initialChatMsgCount = store.state.value.bot("bot-1")!!.chats.first().messages.size
        store.sendBotChatMessage("bot-1", "ch-1", "Queued chat msg")
        assertEquals(initialChatMsgCount, store.state.value.bot("bot-1")!!.chats.first().messages.size)
        assertTrue(store.state.value.botQueue("chat:bot-1:ch-1").isEmpty())

        store.sendBotWorkerMessage("bot-1", "wk-1", "Queued worker msg")
        assertTrue(store.state.value.botQueue("wk:wk-1").isEmpty())

        store.sendBotGroupMessage("grp-1", "Queued group msg")
        assertTrue(store.state.value.botGroup("grp-1")!!.messages.isEmpty())
        assertTrue(store.state.value.botQueue("grp:grp-1").isEmpty())

        // Offline resolveBotItem rolls back the item to pending instead of leaving it closed locally.
        store.resolveBotItem("bot-1", "item-1", "Deny")
        assertTrue(store.state.value.bot("bot-1")!!.items.first().isPendingNeedsYou)

        // Offline idle send also rolls back optimistic user bubble.
        backend.failAllOffline = false
        backend.snapshot = backend.snapshot.copy(activeRuns = emptyList())
        store.refreshBotsSnapshot(silent = true)
        backend.failAllOffline = true
        store.sendBotChatMessage("bot-1", "ch-1", "Idle offline msg")
        assertEquals(initialChatMsgCount, store.state.value.bot("bot-1")!!.chats.first().messages.size)

        // Online cancelBotGroup routes to backend.
        backend.failAllOffline = false
        store.cancelBotGroup("grp-1")
        assertEquals(listOf("grp-1"), backend.cancelledGroups)
    }

    @Test
    fun cancellationExceptionIsRethrownWithoutActionFailedToast() = runTest {
        val backend = SyntheticBotsBackend()
        val store = CoveStore(
            client = backend,
            authenticator = StubBiometrics(),
            l10nFactory = ::l10nFactory,
            scope = CoroutineScope(SupervisorJob() + UnconfinedTestDispatcher(testScheduler))
        )
        store.refreshBotsSnapshot(silent = true)

        backend.failNextRequests = CancellationException("cancelled")
        var caughtCancel = false
        try {
            store.addBotMemory("bot-1", "Should rethrow")
        } catch (_: CancellationException) {
            caughtCancel = true
        }
        assertTrue("Expected CancellationException to propagate", caughtCancel)
        assertNull("Cancellation must not show Action Failed toast", store.state.value.toast)

        // Store-scoped launchAction completes cleanly.
        val job = store.launchAction { store.addBotMemory("bot-1", "Persisted via store scope") }
        job.join()
        assertTrue(store.state.value.bot("bot-1")?.memories?.any { it.fact == "Persisted via store scope" } == true)
    }

    @Test
    fun openThreadAndDeepLinksClearActiveBotAndWorkerRoutes() = runTest {
        val backend = SyntheticBotsBackend()
        val store = CoveStore(
            client = backend,
            authenticator = StubBiometrics(),
            l10nFactory = ::l10nFactory,
            scope = CoroutineScope(SupervisorJob() + UnconfinedTestDispatcher(testScheduler))
        )
        store.refreshSnapshot(silent = true)
        store.refreshBotsSnapshot(silent = true)

        // On Bot + Worker screen -> openThread clears both routes.
        store.openBot("bot-1")
        store.openBotWorker("bot-1", "wk-1")
        assertNotNull(store.state.value.activeBotRoute)
        assertNotNull(store.state.value.activeWorkerRoute)

        store.openThread("th-1")
        assertEquals("th-1", store.state.value.activeThreadId)
        assertNull(store.state.value.activeBotRoute)
        assertNull(store.state.value.activeWorkerRoute)

        // On Group screen -> cove://thread/ deep link clears activeBotRoute and opens target thread.
        store.openBotGroup("grp-1")
        assertNotNull(store.state.value.activeBotRoute)
        store.handleDeepLink("cove://thread/th-1?tab=diff")
        assertEquals("th-1", store.state.value.activeThreadId)
        assertEquals(DetailTab.DIFF, store.state.value.detailTab)
        assertNull(store.state.value.activeBotRoute)
        assertNull(store.state.value.activeWorkerRoute)

        // On Bot screen -> cove://tab/projects clears activeBotRoute & activeWorkerRoute.
        store.openBot("bot-1")
        store.openBotWorker("bot-1", "wk-1")
        store.handleDeepLink("cove://tab/projects")
        assertEquals(RootTab.PROJECTS, store.state.value.activeTab)
        assertNull(store.state.value.activeThreadId)
        assertNull(store.state.value.activeBotRoute)
        assertNull(store.state.value.activeWorkerRoute)

        // On Bot screen -> cove://pair clears routes and navigates to HOST tab.
        store.openBot("bot-1")
        store.handleDeepLink("cove://pair?host=&code=")
        assertEquals(RootTab.HOST, store.state.value.activeTab)
        assertNull(store.state.value.activeBotRoute)
        assertNull(store.state.value.activeWorkerRoute)
    }

    @Test
    fun disconnectHostClearsAllBotCachesAndPermissionStatusClassifiersWork() = runTest {
        val backend = SyntheticBotsBackend()
        backend.snapshot = backend.snapshot.copy(
            bots = listOf(
                BotModel(
                    id = "bot-oc",
                    name = "OpenCode Bot",
                    slug = "oc",
                    provider = "OpenCode",
                    permissionMode = "opencode:plan"
                )
            ),
            modes = mapOf(
                "bot-oc::opencode" to listOf(
                    BotPermissionOption(id = "opencode:plan", label = "Plan Mode"),
                    BotPermissionOption(id = "opencode:build", label = "Build Mode")
                )
            ),
            connectorStatus = mapOf("bot-oc:telegram" to "retrying"),
            queues = mapOf("chat:bot-oc:c1" to listOf(BotQueuedMessage("q1", "Pending")))
        )
        val store = CoveStore(
            client = backend,
            authenticator = StubBiometrics(),
            l10nFactory = ::l10nFactory,
            scope = CoroutineScope(SupervisorJob() + UnconfinedTestDispatcher(testScheduler))
        )
        store.refreshBotsSnapshot(silent = true)

        // Permission lookup resolves via providerEnum.apiId ("opencode") and displays human label "Plan Mode".
        val bot = store.state.value.bot("bot-oc")!!
        val l10n = l10nFactory(AppLanguage.EN)
        assertEquals("Plan Mode", store.state.value.currentPermissionLabel(bot, l10n))

        // Worker & connector status classifiers cover Go's actual wire values.
        assertEquals(BotWorkerStatusKind.READY, classifyWorkerStatus("ready"))
        assertEquals(BotWorkerStatusKind.ERROR, classifyWorkerStatus("error"))
        assertEquals(BotWorkerStatusKind.ERROR, classifyWorkerStatus("failed"))
        assertEquals(BotWorkerStatusKind.RUNNING, classifyWorkerStatus("running"))

        assertEquals(BotConnectorStatusTone.CONNECTED, classifyConnectorStatus("connected"))
        assertEquals(BotConnectorStatusTone.ERROR, classifyConnectorStatus("retrying"))
        assertEquals(BotConnectorStatusTone.ERROR, classifyConnectorStatus("offline"))
        assertEquals(BotConnectorStatusTone.ERROR, classifyConnectorStatus("error"))
        assertEquals(BotConnectorStatusTone.PAUSED, classifyConnectorStatus("paused"))
        assertEquals(BotConnectorStatusTone.NEUTRAL, classifyConnectorStatus(null))

        // disconnectHost clears all Bot maps and notification tracking state.
        assertTrue(store.state.value.botModes.isNotEmpty())
        assertTrue(store.state.value.botQueues.isNotEmpty())
        assertTrue(store.state.value.botConnectorStatus.isNotEmpty())
        assertTrue(store.hasLoadedBotsSnapshotOnce)

        store.disconnectHost()
        assertTrue(store.state.value.botModes.isEmpty())
        assertTrue(store.state.value.botQueues.isEmpty())
        assertTrue(store.state.value.botConnectorStatus.isEmpty())
        assertTrue(store.knownPendingBotItemIds.isEmpty())
        assertFalse(store.hasLoadedBotsSnapshotOnce)
    }

    @Test
    fun isSenderAllowedMatchesTelegramFeishuAndGenericChannels() {
        val bot = BotModel(
            id = "bot-1",
            name = "Alpha",
            slug = "alpha",
            whoCanAsk = listOf(
                BotAllowedUser("owner", "Owner", "Owner", "Host", ""),
                BotAllowedUser("42", "Alex", "Member", "Telegram", "telegram"),
                BotAllowedUser("legacy-tg", "tg:77", "Member", "Telegram", ""),
                BotAllowedUser("legacy-fs", "ou_abc123", "Member", "Feishu", ""),
                BotAllowedUser("u-slack", "Dana", "Member", "Slack", "slack")
            )
        )
        assertTrue(bot.isSenderAllowed("telegram", "tg:42"))
        assertTrue(bot.isSenderAllowed("telegram", "tg:77"))
        assertTrue(bot.isSenderAllowed("feishu", "ou_abc123"))
        assertTrue(bot.isSenderAllowed("slack", "u-slack"))
        assertTrue(bot.isSenderAllowed("slack", "unknown-id", "dana"))
        assertFalse(bot.isSenderAllowed("discord", "u-slack", "Dana"))
        assertFalse(bot.isSenderAllowed("telegram", "tg:999"))
        assertFalse(bot.isSenderAllowed("telegram", "", ""))
    }

    @Test
    fun botsSnapshotRecoveryRestoresSupportedStateAndRevivesSse() = runTest {
        val backend = SyntheticBotsBackend().apply { botsSupported = false }
        val store = CoveStore(
            client = backend,
            authenticator = StubBiometrics(),
            l10nFactory = ::l10nFactory,
            scope = CoroutineScope(SupervisorJob() + UnconfinedTestDispatcher(testScheduler))
        )
        store.refreshBotsSnapshot(silent = true)
        assertFalse(store.state.value.botsSupported)

        // Once the host becomes ready again, refreshBotsSnapshot recovers cleanly.
        backend.botsSupported = true
        store.refreshBotsSnapshot(silent = true)
        assertTrue(store.state.value.botsSupported)
        assertEquals(2, store.state.value.bots.size)
    }
}
