import Foundation
import Testing
@testable import CoveMobile

private final class StubBotAuthenticator: CoveBiometricAuthenticator, @unchecked Sendable {
    var shouldApprove = true
    var promptCount = 0

    func authenticate(reason: String) async -> Bool {
        promptCount += 1
        return shouldApprove
    }
}

private final class SyntheticBotsBackend: CoveBackendClient, @unchecked Sendable {
    var botsSupported = true
    var snapshot: BotsSnapshot
    var workerDiffs: [DiffFile] = [
        BotDiffBuilder.buildDiffFile(
            name: "sample.go",
            path: "internal/sample.go",
            changeKind: "M",
            oldContent: "line1\noldLine\nline3",
            newContent: "line1\nnewLine\naddedLine\nline3"
        )
    ]
    var resolvedDecisions: [(String, String, String)] = []
    var sentChatMessages: [(String, String, String)] = []
    var goalChanges: [(String, BotGoalChange)] = []
    var groupMessages: [(String, String)] = []

    init() {
        let item = BotItem(
            id: "item-1",
            num: 7,
            botID: "bot-1",
            status: "needs_you",
            kind: "approval",
            title: "Run synthetic release check",
            detail: "Synthetic approval detail",
            origin: "Feishu",
            suggestions: ["Approve", "Deny"]
        )
        let worker = BotWorker(
            id: "wk-1",
            botID: "bot-1",
            chatID: "ch-1",
            repoName: "demo-repo",
            branch: "bot/demo-task",
            title: "Synthetic worker task",
            status: "ready",
            added: 2,
            removed: 1,
            filesCount: 1
        )
        let bot1 = BotModel(
            id: "bot-1",
            name: "Alpha Bot",
            slug: "alpha-bot",
            avatar: "whale",
            purpose: "Monitor synthetic CI",
            paused: false,
            provider: "claude",
            allowedRepos: ["demo-repo"],
            connectors: [BotConnector(kind: "feishu", enabled: true, target: "#ops")],
            automations: [BotAutomation(id: "au-1", trigger: "Schedule", title: "Daily summary", schedule: "09:00", enabled: true)],
            items: [item],
            chats: [BotChat(id: "ch-1", title: "Home", messages: [BotMessage(id: "m1", kind: "assistant", text: "Ready.")])],
            workers: [worker],
            memories: [BotMemoryEntry(id: "mem-1", date: "2026-12-15", fact: "Always run unit tests")]
        )
        let bot2 = BotModel(
            id: "bot-2",
            name: "Beta Bot",
            slug: "beta-bot",
            avatar: "owl",
            purpose: "Audit code",
            paused: true,
            provider: "codex",
            chats: [BotChat(id: "ch-2", title: "Home")]
        )
        let group = BotGroup(id: "grp-1", name: "Synthetic Crew", memberBotIDs: ["bot-1", "bot-2"], replyMode: "mention")
        self.snapshot = BotsSnapshot(
            bots: [bot1, bot2],
            groups: [group],
            goals: ["bot-1": BotGoalBoard(mode: "suggest", limit: 6, used: 2, goals: [BotGoal(id: "g-1", objective: "Keep CI green")])],
            activeRuns: ["chat:bot-1:ch-1"],
            repos: ["demo-repo", "extra-repo"]
        )
    }

    func fetchSnapshot(refreshDiffs: Bool) async throws -> WorkspaceSnapshot {
        WorkspaceSnapshot(
            host: HostProfile(id: "h1", name: "Synth-Host", tailscaleHost: "http://127.0.0.1:8420", latencyMs: 10, isOnline: true, sseConnected: true, version: "v1.0.0", latencyHistory: [10]),
            repos: [HostRepo(id: "r1", name: "demo-repo", path: "/tmp/demo-repo", baseBranch: "main", branches: ["main"])],
            agents: [HostAgent(id: "claude", provider: .claude, name: "Claude", label: "Claude", enabled: true, installed: true, defaultModel: "Claude")],
            threads: [],
            approvals: [
                ApprovalGate(id: "ap-1", threadID: "th-1", repoName: "demo-repo", branch: "main", worktreeRelativePath: ".", provider: .claude, toolName: "Bash", command: "echo hi", timestampText: "now")
            ]
        )
    }

    func listDirectory(path: String) async throws -> HostDirListing { HostDirListing(currentPath: "/", parentPath: "/", isGitRepo: false, entries: []) }
    func registerRepo(path: String) async throws -> HostRepo { HostRepo(id: "r", name: "r", path: path, baseBranch: "main", branches: ["main"]) }
    func answerQuestion(threadID: String, questionID: String, answers: [AgentQuestionAnswer]?) async throws {}
    func resolveApproval(id: String, decision: ApprovalDecision) async throws {}
    func sendMessage(threadID: String, text: String, chips: [ComposerChip], mode: PermissionMode) async throws -> String { "ok" }
    func createThread(draft: NewTaskDraft) async throws -> AgentThread {
        AgentThread(id: "th-new", title: "New", snippet: "", repoName: "demo", branch: "main", baseBranch: "main", provider: .claude, model: "Claude", status: .ready, timeLabel: "now", added: 0, deleted: 0, prNumber: nil, messages: [], diffs: [])
    }
    func updateThreadModel(threadID: String, modelID: String, modelLabel: String, effort: String) async throws -> AgentThread {
        try await createThread(draft: NewTaskDraft())
    }
    func deleteThread(threadID: String, removeWorktree: Bool, discardIgnored: Bool) async throws {}
    func pairHost(qrPayload: String) async throws -> HostProfile { try await fetchSnapshot(refreshDiffs: false).host }

    func fetchBotsSnapshot() async throws -> BotsSnapshot {
        if !botsSupported { throw CoveRemoteError.botsUnsupported }
        return snapshot
    }

    func createBot(draft: BotCreateDraft) async throws -> BotModel {
        let created = BotModel(
            id: "bot-new",
            name: draft.name,
            slug: "bot-new",
            avatar: draft.avatar,
            purpose: draft.purpose,
            provider: draft.provider.rawValue,
            allowedRepos: draft.allowedRepos,
            chats: [BotChat(id: "ch-new", title: "Home")]
        )
        snapshot.bots.insert(created, at: 0)
        return created
    }

    func deleteBot(id: String) async throws {
        snapshot.bots.removeAll { $0.id == id }
    }

    func toggleBotPause(id: String) async throws -> Bool {
        guard let idx = snapshot.bots.firstIndex(where: { $0.id == id }) else { return false }
        snapshot.bots[idx].paused.toggle()
        return snapshot.bots[idx].paused
    }

    func patchBot(id: String, patch: BotPatchDraft) async throws -> BotModel {
        guard let idx = snapshot.bots.firstIndex(where: { $0.id == id }) else {
            return BotModel(id: id, name: id, slug: id)
        }
        if let soul = patch.soul { snapshot.bots[idx].soul = soul }
        if let perm = patch.permissionMode { snapshot.bots[idx].permissionMode = perm }
        if let repos = patch.allowedRepos { snapshot.bots[idx].allowedRepos = repos }
        return snapshot.bots[idx]
    }

    func sendBotChatMessage(botID: String, chatID: String, text: String) async throws {
        sentChatMessages.append((botID, chatID, text))
    }

    func dispatchBotWorker(botID: String, chatID: String, repo: String, prompt: String) async throws -> BotWorker {
        let wk = BotWorker(id: "wk-new", botID: botID, chatID: chatID, repoName: repo, branch: "bot/new", title: prompt, status: "running")
        if let idx = snapshot.bots.firstIndex(where: { $0.id == botID }) {
            snapshot.bots[idx].workers.insert(wk, at: 0)
        }
        return wk
    }

    func fetchBotWorkerDiff(botID: String, workerID: String) async throws -> [DiffFile] {
        workerDiffs
    }

    func resolveBotItem(botID: String, itemID: String, decision: String) async throws {
        resolvedDecisions.append((botID, itemID, decision))
        if let bIdx = snapshot.bots.firstIndex(where: { $0.id == botID }),
           let iIdx = snapshot.bots[bIdx].items.firstIndex(where: { $0.id == itemID }) {
            snapshot.bots[bIdx].items[iIdx].resolved = decision
            snapshot.bots[bIdx].items[iIdx].status = "closed"
        }
    }

    func changeBotGoal(botID: String, change: BotGoalChange) async throws {
        goalChanges.append((botID, change))
        var board = snapshot.goals[botID] ?? BotGoalBoard()
        if change.action == "settings", let mode = change.mode {
            board.mode = mode
        } else if change.action == "create", let obj = change.objective {
            board.goals.append(BotGoal(id: "g-new", objective: obj))
        }
        snapshot.goals[botID] = board
    }

    func toggleBotAutomation(botID: String, autoID: String) async throws -> Bool {
        guard let bIdx = snapshot.bots.firstIndex(where: { $0.id == botID }),
              let aIdx = snapshot.bots[bIdx].automations.firstIndex(where: { $0.id == autoID }) else { return false }
        snapshot.bots[bIdx].automations[aIdx].enabled.toggle()
        return snapshot.bots[bIdx].automations[aIdx].enabled
    }

    func addBotMemory(botID: String, fact: String) async throws -> BotMemoryEntry {
        let entry = BotMemoryEntry(id: "mem-new", date: "2026-12-15", fact: fact)
        if let idx = snapshot.bots.firstIndex(where: { $0.id == botID }) {
            snapshot.bots[idx].memories.insert(entry, at: 0)
        }
        return entry
    }

    func forgetBotMemory(botID: String, memID: String) async throws {
        if let idx = snapshot.bots.firstIndex(where: { $0.id == botID }) {
            snapshot.bots[idx].memories.removeAll { $0.id == memID }
        }
    }

    func createBotGroup(name: String, memberBotIDs: [String], routingMode: String) async throws -> BotGroup {
        let grp = BotGroup(id: "grp-new", name: name, memberBotIDs: memberBotIDs, replyMode: routingMode)
        snapshot.groups.insert(grp, at: 0)
        return grp
    }

    func sendBotGroupMessage(groupID: String, text: String) async throws {
        groupMessages.append((groupID, text))
    }
}

/// Custom URLProtocol for hermetic LiveCoveServeClient Bots wire-format tests.
private final class MockBotsURLProtocol: URLProtocol, @unchecked Sendable {
    nonisolated(unsafe) static var handler: ((URLRequest) throws -> (Int, Data))?

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let handler = Self.handler else {
            client?.urlProtocol(self, didFailWithError: URLError(.badURL))
            return
        }
        do {
            let (status, data) = try handler(request)
            let resp = HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: ["Content-Type": "application/json"])!
            client?.urlProtocol(self, didReceive: resp, cacheStoragePolicy: .notAllowed)
            client?.urlProtocol(self, didLoad: data)
            client?.urlProtocolDidFinishLoading(self)
        } catch {
            client?.urlProtocol(self, didFailWithError: error)
        }
    }

    override func stopLoading() {}
}

struct BotsStoreTests {
    @Test func avatarSpecParseAndEncode() {
        let plain = BotAvatarSpec.parse("owl")
        #expect(plain.kind == .mascot)
        #expect(plain.mascotID == "owl")
        #expect(plain.bgHex == "#E0E7FF")

        let customBg = BotAvatarSpec.parse("whale:#FDE68A")
        #expect(customBg.mascotID == "whale")
        #expect(customBg.bgHex == "#FDE68A")
        #expect(BotAvatarSpec.encodeMascot("whale", bgHex: "#CCFBF1") == "whale")
        #expect(BotAvatarSpec.encodeMascot("whale", bgHex: "#FDE68A") == "whale:#FDE68A")

        let badge = BotAvatarSpec.parse("badge:QA:#1E293B")
        #expect(badge.kind == .badge)
        #expect(badge.badgeText == "QA")
        #expect(badge.bgHex == "#1E293B")
    }

    @Test func diffBuilderProducesAddedDeletedAndContext() {
        let diff = BotDiffBuilder.buildDiffFile(
            name: "demo.swift",
            path: "Sources/demo.swift",
            changeKind: "M",
            oldContent: "a\nb\nc",
            newContent: "a\nb2\nb3\nc"
        )
        #expect(diff.name == "demo.swift")
        #expect(diff.added == 2)
        #expect(diff.deleted == 1)
        #expect(diff.lines.contains(where: { $0.kind == .addition && $0.text == "b2" }))
        #expect(diff.lines.contains(where: { $0.kind == .deletion && $0.text == "b" }))
    }

    @MainActor
    @Test func storeBotsSyncFiltersAndUnifiedInboxCount() async {
        let backend = SyntheticBotsBackend()
        let auth = StubBotAuthenticator()
        let suite = UserDefaults(suiteName: "bots.test.\(UUID().uuidString)")!
        let store = CoveStore(client: backend, authenticator: auth, defaults: suite)

        await store.refreshSnapshot(silent: true)
        await store.refreshBotsSnapshot(silent: true)

        #expect(store.botsSupported)
        #expect(store.bots.count == 2)
        #expect(store.botGroups.count == 1)
        #expect(store.allPendingBotItems.count == 1)
        #expect(store.totalInboxPendingCount == 2) // 1 agent approval + 1 bot Needs You
        #expect(store.runningBotCount == 1)

        store.botsFilter = .needsYou
        #expect(store.filteredBots.map(\.id) == ["bot-1"])
        store.botsFilter = .running
        #expect(store.filteredBots.map(\.id) == ["bot-1"])
        store.botsFilter = .all
        #expect(store.filteredBots.count == 2)
    }

    @MainActor
    @Test func storeBotsActionsAndBiometricApprovalGating() async {
        let backend = SyntheticBotsBackend()
        let auth = StubBotAuthenticator()
        let suite = UserDefaults(suiteName: "bots.actions.\(UUID().uuidString)")!
        let store = CoveStore(client: backend, authenticator: auth, defaults: suite)
        store.requireFaceIDForApprovals = true

        await store.refreshSnapshot(silent: true)
        await store.refreshBotsSnapshot(silent: true)

        // Approving a blocking approval triggers biometric verification
        auth.shouldApprove = false
        await store.resolveBotItem(botID: "bot-1", itemID: "item-1", decision: "Approve")
        #expect(auth.promptCount == 1)
        #expect(backend.resolvedDecisions.isEmpty)

        auth.shouldApprove = true
        await store.resolveBotItem(botID: "bot-1", itemID: "item-1", decision: "Approve")
        #expect(auth.promptCount == 2)
        #expect(backend.resolvedDecisions.count == 1)
        #expect(store.allPendingBotItems.isEmpty)

        // Create bot, patch, send message, worker diff, goals, memory, group
        await store.createBot(BotCreateDraft(name: "Gamma Bot", purpose: "QA", avatar: "otter", provider: .codex, allowedRepos: ["demo-repo"]))
        #expect(store.bots.contains(where: { $0.id == "bot-new" }))

        await store.toggleBotPause(id: "bot-2")
        #expect(store.bot(id: "bot-2")?.paused == false)

        await store.patchBot(id: "bot-1", patch: BotPatchDraft(permissionMode: "Accept edits"))
        #expect(store.bot(id: "bot-1")?.permissionMode == "Accept edits")

        await store.sendBotChatMessage(botID: "bot-1", chatID: "ch-1", text: "Check build")
        #expect(backend.sentChatMessages.count == 1)

        await store.loadBotWorkerDiff(botID: "bot-1", workerID: "wk-1")
        #expect(store.workerDiffsByID["wk-1"]?.count == 1)

        await store.changeBotGoal(botID: "bot-1", change: BotGoalChange(action: "settings", mode: "auto", limit: 6))
        #expect(store.goalBoard(for: "bot-1").mode == "auto")

        await store.addBotMemory(botID: "bot-1", fact: "Prefer pure Go")
        #expect(store.bot(id: "bot-1")?.memories.contains(where: { $0.fact == "Prefer pure Go" }) == true)

        await store.createBotGroup(name: "New Crew", memberBotIDs: ["bot-1", "bot-2"], routingMode: "bot-1")
        #expect(store.botGroups.contains(where: { $0.id == "grp-new" }))

        await store.sendBotGroupMessage(groupID: "grp-1", text: "@Alpha Bot status")
        #expect(backend.groupMessages.count == 1)
    }

    @MainActor
    @Test func storeHandlesUnsupportedBotsHostGracefully() async {
        let backend = SyntheticBotsBackend()
        backend.botsSupported = false
        let suite = UserDefaults(suiteName: "bots.unsup.\(UUID().uuidString)")!
        let store = CoveStore(client: backend, defaults: suite)

        await store.refreshSnapshot(silent: true)
        await store.refreshBotsSnapshot(silent: true)
        #expect(!store.botsSupported)
        #expect(store.bots.isEmpty)
        #expect(store.approvals.count == 1) // Existing Inbox approvals unaffected
    }

    @Test func liveClientDecodesBotsSnapshotAndHandles404() async throws {
        let cfg = URLSessionConfiguration.ephemeral
        cfg.protocolClasses = [MockBotsURLProtocol.self]
        let session = URLSession(configuration: cfg)
        let creds = PairedHostCredentials(baseURL: "http://127.0.0.1:8420", token: "tok", deviceID: "dev1", hostName: "Synth")
        let client = try LiveCoveServeClient(credentials: creds, session: session)

        MockBotsURLProtocol.handler = { req in
            if req.url?.path == "/api/v1/bots/snapshot" {
                let json = """
                {
                  "bots": [{
                    "id": "b1", "name": "Whale", "slug": "whale", "avatar": "whale",
                    "provider": "claude", "permission_mode": "Ask for approval",
                    "allowed_repos": ["cove"],
                    "items": [{"id": "i1", "num": 3, "bot_id": "b1", "status": "needs_you", "kind": "approval", "title": "Ship it", "suggestions": ["Approve", "Deny"]}],
                    "chats": [{"id": "c1", "title": "Home", "origin": "Home", "messages": [{"id": "m1", "kind": "assistant", "text": "Hi", "streaming": true}]}]
                  }],
                  "groups": [{"id": "g1", "name": "Crew", "member_bot_ids": ["b1"], "reply_mode": "mention"}],
                  "goals": {"b1": {"mode": "auto", "limit": 6, "used": 1, "goals": [{"id": "gl1", "objective": "Stay green", "status": "active"}]}},
                  "active_runs": ["chat:b1:c1"],
                  "repos": ["cove"]
                }
                """
                return (200, Data(json.utf8))
            }
            if req.url?.path == "/api/v1/bots/b1/workers/w1/diff" {
                let json = """
                {"files":[{"Name":"a.go","Path":"pkg/a.go","ChangeKind":"M","OldContent":"old","NewContent":"new"}]}
                """
                return (200, Data(json.utf8))
            }
            return (404, Data("{\"error\":\"not found\"}".utf8))
        }

        let snap = try await client.fetchBotsSnapshot()
        #expect(snap.bots.count == 1)
        #expect(snap.bots[0].items.first?.isPendingNeedsYou == true)
        #expect(snap.bots[0].chats.first?.messages.first?.streaming == true)
        #expect(snap.goals["b1"]?.mode == "auto")
        #expect(snap.groups.count == 1)

        let diffs = try await client.fetchBotWorkerDiff(botID: "b1", workerID: "w1")
        #expect(diffs.count == 1)
        #expect(diffs[0].added == 1)
        #expect(diffs[0].deleted == 1)

        MockBotsURLProtocol.handler = { _ in (404, Data("{\"error\":\"not found\"}".utf8)) }
        await #expect(throws: CoveRemoteError.self) {
            _ = try await client.fetchBotsSnapshot()
        }
    }
}
