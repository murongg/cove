import Foundation
import SwiftUI
import Testing
import UIKit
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
    var cancelledGroupIDs: [String] = []
    var queueActions: [(String, String, String)] = []
    var removedConnectors: [(String, String, String)] = []
    var workerDiffFetchCount = 0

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
        workerDiffFetchCount += 1
        return workerDiffs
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

    func removeBotConnector(botID: String, kind: String, connectorID: String) async throws {
        removedConnectors.append((botID, kind, connectorID))
    }

    func sendBotGroupMessage(groupID: String, text: String) async throws {
        groupMessages.append((groupID, text))
    }

    func cancelBotGroup(groupID: String) async throws {
        cancelledGroupIDs.append(groupID)
    }

    func performBotQueueAction(key: String, action: String, messageID: String) async throws {
        queueActions.append((key, action, messageID))
    }
}

@MainActor
private final class SpyBackgroundTaskManager: CoveBackgroundTaskManaging {
    var beginCount = 0
    var endCount = 0

    func begin(name: String, expirationHandler: @escaping @MainActor () -> Void) -> UIBackgroundTaskIdentifier {
        beginCount += 1
        return UIBackgroundTaskIdentifier(rawValue: beginCount)
    }

    func end(_ identifier: UIBackgroundTaskIdentifier) {
        endCount += 1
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

@Suite(.serialized)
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

    @Test func diffBuilderHandlesLargeFilesPastLine400WithUnifiedHunks() {
        let baseLines = (1...550).map { "line \($0)" }
        var editedLines = baseLines
        editedLines[449] = "line 450 edited"

        let singleHunk = BotDiffBuilder.buildDiffFile(
            name: "big.swift",
            path: "Sources/big.swift",
            changeKind: "M",
            oldContent: baseLines.joined(separator: "\n"),
            newContent: editedLines.joined(separator: "\n")
        )
        #expect(singleHunk.added == 1)
        #expect(singleHunk.deleted == 1)
        #expect(singleHunk.hunkHeader == "@@ -447,7 +447,7 @@")
        #expect(singleHunk.lines.contains(where: { $0.kind == .deletion && $0.lineNumber == 450 && $0.text == "line 450" }))
        #expect(singleHunk.lines.contains(where: { $0.kind == .addition && $0.lineNumber == 450 && $0.text == "line 450 edited" }))
        #expect(singleHunk.lines.count == 8)

        // Two separated edits (line 10 and line 450) should emit two hunks separated by a hunk header line.
        editedLines[9] = "line 10 edited"
        let multiHunk = BotDiffBuilder.buildDiffFile(
            name: "big.swift",
            path: "Sources/big.swift",
            changeKind: "M",
            oldContent: baseLines.joined(separator: "\n"),
            newContent: editedLines.joined(separator: "\n")
        )
        #expect(multiHunk.added == 2)
        #expect(multiHunk.deleted == 2)
        #expect(multiHunk.lines.contains(where: { $0.kind == .addition && $0.lineNumber == 10 && $0.text == "line 10 edited" }))
        #expect(multiHunk.lines.contains(where: { $0.kind == .addition && $0.lineNumber == 450 && $0.text == "line 450 edited" }))
        #expect(multiHunk.lines.contains(where: { $0.kind == .context && $0.lineNumber == 0 && $0.text.hasPrefix("@@ -447,") }))

        // Brand-new 500-line file counts all 500 additions while capping emitted lines to 400.
        let largeNew = BotDiffBuilder.buildDiffFile(
            name: "new.swift",
            path: "Sources/new.swift",
            changeKind: "A",
            oldContent: "",
            newContent: (1...500).map { "new line \($0)" }.joined(separator: "\n")
        )
        #expect(largeNew.added == 500)
        #expect(largeNew.deleted == 0)
        #expect(largeNew.lines.count == 400)
    }

    @Test func builtInTemplatePresetIDsMatchGoBackend() {
        #expect(BotTemplatePreset.all.map(\.id) == ["release-ready", "pr-reviewer", "oncall-triage", "custom"])
    }

    @Test func approvalDenialClassifierHandlesBinaryMultiOptionAndAllLocales() {
        // Binary [Allow, Deny] cards classify index 1 as denial regardless of custom label.
        #expect(BotApprovalClassifier.isDenial(decision: "Deny", suggestions: ["Approve", "Deny"]))
        #expect(BotApprovalClassifier.isDenial(decision: "Skip", suggestions: ["Proceed", "Skip"]))
        #expect(!BotApprovalClassifier.isDenial(decision: "Approve", suggestions: ["Approve", "Deny"]))

        // 3-option Worker PR cards must NEVER classify "Draft PR" / "仅推送草稿 PR" as denial.
        let enPR = ["Approve & Push", "Draft PR", "Deny"]
        #expect(!BotApprovalClassifier.isDenial(decision: "Approve & Push", suggestions: enPR))
        #expect(!BotApprovalClassifier.isDenial(decision: "Draft PR", suggestions: enPR))
        #expect(BotApprovalClassifier.isDenial(decision: "Deny", suggestions: enPR))

        let zhPR = ["批准并推送", "仅推送草稿 PR", "拒绝"]
        #expect(!BotApprovalClassifier.isDenial(decision: "仅推送草稿 PR", suggestions: zhPR))
        #expect(BotApprovalClassifier.isDenial(decision: "拒绝", suggestions: zhPR))

        // Localized denial keywords across all 8 bundled locales.
        let localizedDenials = [
            "Deny", "Decline", "Reject", "Cancel",
            "拒绝", "拒絕", "暂缓", "暫緩", "取消",
            "拒否", "キャンセル",
            "거부", "취소",
            "Ablehnen", "Abbrechen",
            "Refuser", "Annuler",
            "Denegar", "Rechazar", "Cancelar"
        ]
        for word in localizedDenials {
            #expect(BotApprovalClassifier.isDenial(decision: word), "Expected '\(word)' to be classified as denial")
        }
    }

    @Test func urlBuilderEncodesSpecialPathSegmentsExactlyOnce() throws {
        let base = try #require(URL(string: "http://127.0.0.1:8420"))
        let url = LiveCoveServeClient.buildURL(
            baseURL: base,
            pathSegments: ["api", "v1", "bots", "bot%1/a b#c?d", "chats", "ch/2"],
            queryItems: [URLQueryItem(name: "id", value: "mcp_2")]
        )
        #expect(url.absoluteString == "http://127.0.0.1:8420/api/v1/bots/bot%251%2Fa%20b%23c%3Fd/chats/ch%2F2?id=mcp_2")
        #expect(!url.absoluteString.contains("%2525"))
        #expect(!url.absoluteString.contains("%2520"))
        #expect(!url.absoluteString.contains("%252F"))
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

    @Test func triggerResolutionAndBlockedSenderRulesMatchGoBackend() {
        let explicit = BotMessage(id: "m1", kind: "assistant", triggerKind: "automation", triggerLabel: "Morning digest", text: "All green")
        let r1 = explicit.resolvedTrigger()
        #expect(r1.kind == "automation")
        #expect(r1.label == "Morning digest")
        #expect(r1.body == "All green")

        let legacyAuto = BotMessage(id: "auto-1", kind: "assistant", text: "**[CI Watch]**\n\nBuild passed.")
        let r2 = legacyAuto.resolvedTrigger()
        #expect(r2.kind == "automation")
        #expect(r2.label == "CI Watch")
        #expect(r2.body == "Build passed.")

        let legacyLook = BotMessage(id: "look-1", kind: "assistant", text: "**[Look around]**\n\nNo new alerts.")
        let r3 = legacyLook.resolvedTrigger()
        #expect(r3.kind == "look_around")
        #expect(r3.label == "")
        #expect(r3.body == "No new alerts.")

        let blockedTg = BotMessage(id: "b1", kind: "blocked", senderID: "tg:42", text: "hi", connectorKind: "telegram")
        #expect(blockedTg.canApproveSender)
        let blockedZero = BotMessage(id: "b2", kind: "blocked", senderID: "tg:0", text: "hi", connectorKind: "telegram")
        #expect(!blockedZero.canApproveSender)
        let blockedWebhook = BotMessage(id: "b3", kind: "blocked", senderID: "hook-1", text: "hi", connectorKind: "webhook")
        #expect(!blockedWebhook.canApproveSender)

        let bot = BotModel(
            id: "bot-1",
            name: "Alpha",
            slug: "alpha",
            whoCanAsk: [BotAllowedUser(id: "42", name: "42", role: "Member", source: "Telegram", channel: "telegram")]
        )
        #expect(bot.isSenderAllowed(channel: "telegram", senderID: "tg:42"))
        #expect(!bot.isSenderAllowed(channel: "feishu", senderID: "ou_999"))
    }

    @Test func liveClientDecodesV040WireFieldsAndCallsNewEndpoints() async throws {
        let cfg = URLSessionConfiguration.ephemeral
        cfg.protocolClasses = [MockBotsURLProtocol.self]
        let session = URLSession(configuration: cfg)
        let creds = PairedHostCredentials(baseURL: "http://127.0.0.1:8420", token: "tok", deviceID: "dev1", hostName: "Synth")
        let client = try LiveCoveServeClient(credentials: creds, session: session)

        var seenPaths: [String] = []
        MockBotsURLProtocol.handler = { req in
            let path = "\(req.httpMethod ?? "GET") \(req.url?.path ?? "")"
            seenPaths.append(path)
            if path == "GET /api/v1/bots/snapshot" {
                let json = """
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
                """
                return (200, Data(json.utf8))
            }
            if path == "POST /api/v1/bots/b1/automations" {
                return (201, Data("""
                {"id":"a2","trigger":"Schedule","title":"Nightly","schedule":"0 0 * * *","silent_when_ok":true,"enabled":true}
                """.utf8))
            }
            return (200, Data("{\"ok\":true}".utf8))
        }

        let snap = try await client.fetchBotsSnapshot()
        #expect(snap.modes["b1::opencode"]?.first?.label == "Plan Mode")
        #expect(snap.connectorStatus["b1:telegram"] == "connection error")
        #expect(snap.bots[0].automations.first?.silentWhenOK == true)
        #expect(snap.bots[0].chats[0].messages[0].toolCalls.first?.failed == true)
        #expect(snap.bots[0].chats[0].messages[1].createBotOffer?.name == "Helper")
        #expect(snap.goals["b1"]?.goals.first?.skill == "Check logs first")

        try await client.allowBlockedBotSender(botID: "b1", messageID: "blk-1")
        try await client.addBotAllowedUser(botID: "b1", user: BotAllowedUser(id: "tg:9", name: "SynthUser", role: "Member", source: "Telegram", channel: "telegram"))
        try await client.keepOnlyBotOwner(botID: "b1")
        try await client.updateBotMemory(botID: "b1", memID: "mem-1", fact: "Updated fact")
        _ = try await client.addBotAutomation(botID: "b1", draft: BotAutomationDraft(title: "Nightly", prompt: "Check", schedule: "0 0 * * *", silentWhenOK: true))
        try await client.deleteBotAutomation(botID: "b1", autoID: "a2")

        #expect(seenPaths.contains("POST /api/v1/bots/b1/allow-blocked"))
        #expect(seenPaths.contains("POST /api/v1/bots/b1/allowed-users"))
        #expect(seenPaths.contains("POST /api/v1/bots/b1/keep-only-owner"))
        #expect(seenPaths.contains("PATCH /api/v1/bots/b1/memory/mem-1"))
        #expect(seenPaths.contains("POST /api/v1/bots/b1/automations"))
        #expect(seenPaths.contains("DELETE /api/v1/bots/b1/automations/a2"))
    }

    @Test func liveClientSupportsMultiInstanceMCPConnectorsQueuesGroupCancelAndTidyTimeout() async throws {
        let cfg = URLSessionConfiguration.ephemeral
        cfg.protocolClasses = [MockBotsURLProtocol.self]
        let session = URLSession(configuration: cfg)
        let creds = PairedHostCredentials(baseURL: "http://127.0.0.1:8420", token: "tok", deviceID: "dev1", hostName: "Synth")
        let client = try LiveCoveServeClient(credentials: creds, session: session)

        var recordedRequests: [(method: String, url: String, timeout: TimeInterval, body: [String: Any]?)] = []
        MockBotsURLProtocol.handler = { req in
            let bodyData: Data?
            if let direct = req.httpBody {
                bodyData = direct
            } else if let stream = req.httpBodyStream {
                stream.open()
                defer { stream.close() }
                var buf = [UInt8](repeating: 0, count: 4096)
                var out = Data()
                while stream.hasBytesAvailable {
                    let n = stream.read(&buf, maxLength: buf.count)
                    if n <= 0 { break }
                    out.append(buf, count: n)
                }
                bodyData = out
            } else {
                bodyData = nil
            }
            let parsedBody = bodyData.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] }
            recordedRequests.append((
                method: req.httpMethod ?? "GET",
                url: req.url?.absoluteString ?? "",
                timeout: req.timeoutInterval,
                body: parsedBody
            ))
            if req.url?.path == "/api/v1/bots/snapshot" {
                let json = """
                {
                  "bots": [{
                    "id": "b1", "name": "Whale", "slug": "whale", "provider": "opencode",
                    "permission_mode": "opencode:plan",
                    "connectors": [
                      {"id": "mcp_alpha", "kind": "mcp", "enabled": true, "settings": {"name": "Alpha MCP"}},
                      {"id": "mcp_beta", "kind": "mcp", "enabled": false, "settings": {"name": "Beta MCP"}}
                    ],
                    "chats": [{"id": "c1", "title": "Home", "messages": []}]
                  }],
                  "groups": [{"id": "g1", "name": "Crew", "member_bot_ids": ["b1"], "reply_mode": "mention"}],
                  "modes": {"b1::opencode": [{"ID": "opencode:plan", "Label": "Plan Mode", "Danger": false}]},
                  "active_runs": ["chat:b1:c1", "grp:g1:b1"],
                  "queues": {
                    "chat:b1:c1": [{"id": "rbqm-1", "text": "Follow up later", "sender": "Owner", "created_at": "2026-12-23T00:00:00Z"}],
                    "grp:g1": [{"id": "rbqm-2", "text": "@Whale check logs", "sender": "Owner"}]
                  }
                }
                """
                return (200, Data(json.utf8))
            }
            return (200, Data("{\"ok\":true}".utf8))
        }

        let snap = try await client.fetchBotsSnapshot()
        let connectors = snap.bots[0].connectors
        #expect(connectors.count == 2)
        #expect(connectors[0].connectorID == "mcp_alpha")
        #expect(connectors[0].id == "mcp_alpha")
        #expect(connectors[0].displayName == "Alpha MCP")
        #expect(connectors[1].connectorID == "mcp_beta")
        #expect(connectors[1].id == "mcp_beta")
        #expect(connectors[0].id != connectors[1].id)

        #expect(snap.activeRuns == ["chat:b1:c1", "grp:g1:b1"])
        #expect(snap.queues["chat:b1:c1"]?.first?.id == "rbqm-1")
        #expect(snap.queues["chat:b1:c1"]?.first?.text == "Follow up later")
        #expect(snap.queues["grp:g1"]?.first?.id == "rbqm-2")

        try await client.configureBotConnector(botID: "b1", connector: connectors[1], secret: "")
        try await client.removeBotConnector(botID: "b1", kind: "mcp", connectorID: "mcp_beta")
        try await client.removeBotConnector(botID: "b1", kind: "telegram", connectorID: "")
        try await client.cancelBotGroup(groupID: "g1")
        try await client.performBotQueueAction(key: "chat:b1:c1", action: "steer", messageID: "rbqm-1")
        try await client.tidyBotMemory(botID: "b1")
        // Verify special path characters are encoded once end-to-end.
        try await client.sendBotChatMessage(botID: "bot%1/x", chatID: "chat #1", text: "hi")

        let cfgReq = try #require(recordedRequests.first { $0.method == "POST" && $0.url.hasSuffix("/api/v1/bots/b1/connectors") })
        let cfgObj = try #require(cfgReq.body?["config"] as? [String: Any])
        #expect(cfgObj["id"] as? String == "mcp_beta")

        #expect(recordedRequests.contains { $0.method == "DELETE" && $0.url == "http://127.0.0.1:8420/api/v1/bots/b1/connectors/mcp?id=mcp_beta" })
        #expect(recordedRequests.contains { $0.method == "DELETE" && $0.url == "http://127.0.0.1:8420/api/v1/bots/b1/connectors/telegram" })
        #expect(recordedRequests.contains { $0.method == "POST" && $0.url == "http://127.0.0.1:8420/api/v1/bots/groups/g1/cancel" })
        #expect(recordedRequests.contains { $0.method == "POST" && $0.url == "http://127.0.0.1:8420/api/v1/bots/queue" && ($0.body?["action"] as? String) == "steer" })

        let tidyReq = try #require(recordedRequests.first { $0.url.hasSuffix("/api/v1/bots/b1/memory/tidy") })
        #expect(tidyReq.timeout == 120)

        #expect(recordedRequests.contains { $0.url == "http://127.0.0.1:8420/api/v1/bots/bot%251%2Fx/chats/chat%20%231/messages" })
    }

    @MainActor
    @Test func storeHandlesStreamingQueueGroupCancelPermissionLabelDisconnectAndBackgroundKeepAlive() async {
        let backend = SyntheticBotsBackend()
        let auth = StubBotAuthenticator()
        let bg = SpyBackgroundTaskManager()
        let suite = UserDefaults(suiteName: "bots.p2.\(UUID().uuidString)")!

        // Add native permission mode, multi-option PR approval, and group active run.
        backend.snapshot.modes["bot-1::claude"] = [
            BotPermissionOption(id: "opencode:plan", label: "Plan Mode")
        ]
        backend.snapshot.bots[0].permissionMode = "opencode:plan"
        backend.snapshot.bots[0].items.append(
            BotItem(
                id: "item-pr",
                num: 8,
                botID: "bot-1",
                status: "needs_you",
                kind: "approval",
                title: "Push worker PR",
                suggestions: ["Approve & Push", "Draft PR", "Deny"]
            )
        )
        backend.snapshot.activeRuns = ["chat:bot-1:ch-1", "grp:grp-1:bot-1"]
        backend.snapshot.queues = ["chat:bot-1:ch-1": [BotQueuedMessage(id: "q-1", text: "Existing queued")]]
        backend.snapshot.connectorStatus = ["bot-1:mcp_1": "connected"]

        let store = CoveStore(client: backend, authenticator: auth, defaults: suite, backgroundTasks: bg)
        store.requireFaceIDForApprovals = true
        await store.refreshSnapshot(silent: true)
        await store.refreshBotsSnapshot(silent: true)

        // Native permission pill displays matched human label, not raw internal ID.
        #expect(store.activePermissionDisplayLabel(for: store.bots[0]) == "Plan Mode")

        // "Draft PR" on 3-option card requires Face ID; Japanese "拒否" bypasses Face ID.
        auth.shouldApprove = false
        await store.resolveBotItem(botID: "bot-1", itemID: "item-pr", decision: "Draft PR")
        #expect(auth.promptCount == 1)
        #expect(backend.resolvedDecisions.isEmpty)

        await store.resolveBotItem(botID: "bot-1", itemID: "item-pr", decision: "拒否")
        #expect(auth.promptCount == 1) // no additional biometric prompt for denial
        #expect(backend.resolvedDecisions.count == 1)

        // Sending while streaming enqueues instead of appending a fake user bubble to messages.
        let initialMsgCount = store.bot(id: "bot-1")?.chats.first?.messages.count ?? 0
        await store.sendBotChatMessage(botID: "bot-1", chatID: "ch-1", text: "Queued follow-up")
        #expect(store.bot(id: "bot-1")?.chats.first?.messages.count == initialMsgCount)
        #expect(store.queuedBotMessages(for: "chat:bot-1:ch-1").first?.id == "q-1")

        // Group streaming & cancel.
        #expect(store.isBotGroupStreaming(groupID: "grp-1"))
        await store.cancelBotGroup(groupID: "grp-1")
        #expect(backend.cancelledGroupIDs == ["grp-1"])

        // Background keep-alive stays active when a Bot is running even with zero running threads.
        store.threads = []
        store.approvals = []
        store.handleSceneDidEnterBackground()
        #expect(bg.beginCount == 1)

        // disconnectHost clears all transient Bot caches.
        store.disconnectHost()
        #expect(store.botModes.isEmpty)
        #expect(store.botQueues.isEmpty)
        #expect(store.botConnectorStatus.isEmpty)
        #expect(store.knownPendingBotItemIDs.isEmpty)
        #expect(!store.hasLoadedBotsSnapshotOnce)
    }

    @MainActor
    @Test func botComposerStateResignsBeforeClearingAndResetsIdentity() async throws {
        let composer = BotComposerState()
        var events: [String] = []
        var sent: [String] = []

        // Blank drafts are ignored without touching resetID.
        composer.text = "   \n  "
        composer.submit(dismissFocus: { events.append("dismiss") }) { text in
            sent.append(text)
        }
        try await Task.sleep(for: .milliseconds(30))
        #expect(events.isEmpty)
        #expect(sent.isEmpty)
        #expect(composer.resetID == 0)

        // Simulate IME committing final characters during resignFirstResponder before clear runs.
        composer.text = "你好"
        composer.submit(dismissFocus: {
            events.append("dismiss")
            composer.text = "你好世界"
        }) { text in
            events.append("send:\(text)")
            sent.append(text)
        }
        // Rapid duplicate tap before the next MainActor turn must be ignored.
        composer.submit(dismissFocus: { events.append("duplicate-dismiss") }) { text in
            sent.append("dup:\(text)")
        }
        try await Task.sleep(for: .milliseconds(50))

        #expect(events == ["dismiss", "send:你好世界"])
        #expect(sent == ["你好世界"])
        #expect(composer.text == "")
        #expect(composer.resetID == 1)
        #expect(!composer.canSend)

        // Mention helper handles both empty input and trailing "@".
        composer.insertMention("Alpha")
        #expect(composer.text == "@Alpha ")
        composer.text += "@"
        composer.insertMention("Beta")
        #expect(composer.text == "@Alpha @Beta ")
    }

    @MainActor
    @Test func botComposerTextFieldClearsAndRebuildsOnSendWithActiveIME() async throws {
        let composer = BotComposerState()
        var triggerSend: (() -> Void)?
        var sentTexts: [String] = []

        struct BotComposerProbeView: View {
            @Bindable var composer: BotComposerState
            @FocusState private var composerFocused: Bool
            let onMount: (@escaping () -> Void) -> Void
            let onSend: (String) -> Void

            var body: some View {
                TextField("Message", text: $composer.text, axis: .vertical)
                    .id(composer.resetID)
                    .focused($composerFocused)
                    .onAppear {
                        onMount {
                            composer.submit(dismissFocus: {
                                composerFocused = false
                                BotComposerState.resignActiveResponder()
                            }) { text in
                                onSend(text)
                            }
                        }
                    }
            }
        }

        let host = UIHostingController(rootView: BotComposerProbeView(
            composer: composer,
            onMount: { triggerSend = $0 },
            onSend: { sentTexts.append($0) }
        ))
        let scene = try #require(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        window.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
        window.rootViewController = host
        window.makeKeyAndVisible()
        host.view.setNeedsLayout()
        host.view.layoutIfNeeded()
        try await Task.sleep(for: .milliseconds(150))

        let firstTextView = try #require(findFirstSubview(of: UITextView.self, in: host.view))
        #expect(firstTextView.becomeFirstResponder())
        firstTextView.insertText("你好")
        firstTextView.setMarkedText("shijie", selectedRange: NSRange(location: 6, length: 0))
        #expect(firstTextView.markedTextRange != nil)
        firstTextView.delegate?.textViewDidChange?(firstTextView)
        try await Task.sleep(for: .milliseconds(100))

        let send = try #require(triggerSend)
        send()
        try await Task.sleep(for: .milliseconds(200))

        let secondTextView = try #require(findFirstSubview(of: UITextView.self, in: host.view))
        #expect(sentTexts == ["你好shijie"])
        #expect(secondTextView !== firstTextView)
        #expect(secondTextView.text == "")
        #expect(secondTextView.markedTextRange == nil)
        #expect(!secondTextView.isFirstResponder)
        #expect(composer.text == "")
        #expect(composer.resetID == 1)

        // Confirm the freshly mounted input accepts and clears a follow-up message.
        #expect(secondTextView.becomeFirstResponder())
        secondTextView.insertText("第二条消息")
        secondTextView.delegate?.textViewDidChange?(secondTextView)
        try await Task.sleep(for: .milliseconds(100))

        let sendSecond = try #require(triggerSend)
        sendSecond()
        try await Task.sleep(for: .milliseconds(200))

        let thirdTextView = try #require(findFirstSubview(of: UITextView.self, in: host.view))
        #expect(sentTexts == ["你好shijie", "第二条消息"])
        #expect(thirdTextView !== secondTextView)
        #expect(thirdTextView.text == "")
        #expect(composer.resetID == 2)
        window.isHidden = true
    }

    @MainActor
    private func findFirstSubview<T: UIView>(of type: T.Type, in root: UIView) -> T? {
        if let match = root as? T { return match }
        for child in root.subviews {
            if let found = findFirstSubview(of: type, in: child) { return found }
        }
        return nil
    }
}
