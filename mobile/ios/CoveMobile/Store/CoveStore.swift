import Foundation
import SwiftUI
import UIKit

@MainActor
public protocol CoveBackgroundTaskManaging: AnyObject {
    func begin(name: String, expirationHandler: @escaping @MainActor () -> Void) -> UIBackgroundTaskIdentifier
    func end(_ identifier: UIBackgroundTaskIdentifier)
}

@MainActor
public final class LiveBackgroundTaskManager: CoveBackgroundTaskManaging {
    public init() {}

    public func begin(name: String, expirationHandler: @escaping @MainActor () -> Void) -> UIBackgroundTaskIdentifier {
        UIApplication.shared.beginBackgroundTask(withName: name, expirationHandler: expirationHandler)
    }

    public func end(_ identifier: UIBackgroundTaskIdentifier) {
        UIApplication.shared.endBackgroundTask(identifier)
    }
}

public enum RootTab: Int, CaseIterable, Identifiable, Sendable {
    case inbox = 0
    case bots = 1
    case projects = 2
    case host = 3

    public var id: Int { rawValue }

    public var title: String {
        switch self {
        case .inbox: "收件箱"
        case .bots: "Bots"
        case .projects: "仓库"
        case .host: "主机"
        }
    }

    public func localizedTitle(_ l10n: CoveL10n) -> String {
        switch self {
        case .inbox: l10n.t("tab.inbox")
        case .bots: l10n.t("tab.bots")
        case .projects: l10n.t("tab.projects")
        case .host: l10n.t("tab.host")
        }
    }

    public var iconName: String {
        switch self {
        case .inbox: "tray"
        case .bots: "cpu"
        case .projects: "folder"
        case .host: "desktopcomputer"
        }
    }
}

/// Single source of truth for Cove Mobile's UI state, synced directly with `cove serve`.
@MainActor
@Observable
public final class CoveStore {
    var client: (any CoveBackendClient)?
    let imageCache = ChatImageCache()

    func fetchMessageImage(threadID: String, messageID: String, image: ChatImage) async throws -> Data? {
        try await (client as? LiveCoveServeClient)?.fetchMessageImage(threadID: threadID, messageID: messageID, image: image)
    }

    func cachedMessageImage(threadID: String, messageID: String, image: ChatImage) -> UIImage? {
        let key = ChatImageCache.cacheKey(threadID: threadID, messageID: messageID, image: image)
        return imageCache.cachedImage(forKey: key)
    }

    func loadMessageImage(threadID: String, messageID: String, image: ChatImage) async -> UIImage? {
        guard let live = client as? LiveCoveServeClient else { return nil }
        let key = ChatImageCache.cacheKey(threadID: threadID, messageID: messageID, image: image)
        return await imageCache.loadImage(forKey: key) {
            try await live.fetchMessageImage(threadID: threadID, messageID: messageID, image: image)
        }
    }

    func downloadMessageFile(threadID: String, messageID: String, file: ChatFile) async throws -> URL {
        guard let live = client as? LiveCoveServeClient else {
            throw CoveRemoteError.httpError(404, "File unavailable")
        }
        return try await live.downloadMessageFile(threadID: threadID, messageID: messageID, file: file)
    }

    var liveClient: LiveCoveServeClient?
    private let defaults: UserDefaults
    let authenticator: any CoveBiometricAuthenticator
    private let backgroundTasks: any CoveBackgroundTaskManaging
    private var backgroundSyncTaskID: UIBackgroundTaskIdentifier = .invalid
    public let notifications: CoveNotificationManager
    public let liveActivities: CoveLiveActivityManager

    var savedHosts = SavedHosts()
    var saveHosts: (SavedHosts) -> Bool = CoveKeychainStore.saveHosts
    var onReplace: ((CoveStore) -> Void)?
    private var retired = false
    private var storageAvailable = true
    private var drafts: [UUID: (String, [ComposerChip])] = [:]
    private var previousPairing: PairedHostCredentials?

    // Connection state
    public var isLiveMode: Bool = false
    public var isSyncing: Bool = false
    public var isPairingInProgress: Bool = false
    public var pairingErrorMessage: String? = nil

    // Navigation
    public var activeTab: RootTab = .inbox
    public var navigationPath: [String] = []
    public var detailTab: DetailTab = .chat
    public var inboxFilter: InboxFilter = .all

    // Workspace state (populated strictly from the connected host)
    public var host: HostProfile? = nil
    public var repos: [HostRepo] = []
    public var agents: [HostAgent] = []
    public var threads: [AgentThread] = []
    public var approvals: [ApprovalGate] = []
    public var pairedDevices: [PairedDeviceInfo] = []

    // Bots state (populated from `/api/v1/bots/snapshot` + `/api/v1/bots/events`)
    public var bots: [BotModel] = []
    public var botGroups: [BotGroup] = []
    public var botGoals: [String: BotGoalBoard] = [:]
    public var botModes: [String: [BotPermissionOption]] = [:]
    public var botConnectorStatus: [String: String] = [:]
    public var botActiveRuns: [String] = []
    public var botQueues: [String: [BotQueuedMessage]] = [:]
    public var botRepos: [String] = []
    public var botsSupported: Bool = true
    public var isBotsSyncing: Bool = false
    public var botsFilter: BotsFilter = .all
    public var activeBotRoute: BotRoute? = nil
    public var activeWorkerRoute: BotRoute? = nil
    public var workerDiffsByID: [String: [DiffFile]] = [:]
    public var loadingWorkerDiffIDs: Set<String> = []
    public var botsSSETask: Task<Void, Never>?
    var botsSSESyncTask: Task<Void, Never>?
    var pendingBotsSSERefresh: Bool = false
    var knownPendingBotItemIDs: Set<String> = []
    var hasLoadedBotsSnapshotOnce: Bool = false

    // Sheets & Overlays
    public var showQuickCreateSheet: Bool = false
    public var showCreateBotSheet: Bool = false
    public var showCreateGroupSheet: Bool = false

    // Composer & Diff state
    public var composerText: String = ""
    public var composerChips: [ComposerChip] = []
    private(set) var sendingAttachmentThreadIDs: Set<String> = []
    public var permissionMode: PermissionMode {
        didSet { defaults.set(permissionMode.rawValue, forKey: Self.permissionModeDefaultsKey) }
    }
    public var diffWrapLines: Bool = true
    public var selectedDiffFileIDByThread: [String: String] = [:]

    // Sheets & Overlays
    public var showNewTaskSheet: Bool = false
    var showHostSidebar = false
    public var showQRPairingSheet: Bool = false
    public var toast: ToastBanner? = nil

    // Settings (persisted in UserDefaults)
    public var themeMode: AppThemeMode {
        didSet { defaults.set(themeMode.rawValue, forKey: Self.themeModeDefaultsKey) }
    }
    public var language: AppLanguage {
        didSet {
            defaults.set(language.rawValue, forKey: Self.languageDefaultsKey)
            notifications.configureCategories(
                approveTitle: l10n.t("approval.allow"),
                denyTitle: l10n.t("approval.deny")
            )
        }
    }
    public var notifyApprovals: Bool {
        didSet { defaults.set(notifyApprovals, forKey: Self.notifyApprovalsDefaultsKey) }
    }
    public var enableLiveActivities: Bool {
        didSet { defaults.set(enableLiveActivities, forKey: Self.liveActivitiesDefaultsKey) }
    }
    public var requireFaceIDForApprovals: Bool {
        didSet { defaults.set(requireFaceIDForApprovals, forKey: Self.requireFaceIDDefaultsKey) }
    }

    private static let languageDefaultsKey = "cove.mobile.language"
    private static let themeModeDefaultsKey = "cove.mobile.themeMode"
    private static let notifyApprovalsDefaultsKey = "cove.mobile.notifyApprovals"
    private static let liveActivitiesDefaultsKey = "cove.mobile.liveActivities"
    private static let requireFaceIDDefaultsKey = "cove.mobile.requireFaceID"
    private var threadPermissionOverrides: [String: String] = [:]
    private var taskPermissions: [String: String]
    private static let taskPermissionsKey = "cove.mobile.taskPermissions"
    private static let permissionModeDefaultsKey = "cove.mobile.permissionMode"

    public var l10n: CoveL10n {
        CoveL10n(language: language)
    }

    private var toastDismissTask: Task<Void, Never>?
    private var sseTask: Task<Void, Never>?
    private var sseSyncTask: Task<Void, Never>?
    private var pendingSSENeedsThread = false
    private var pendingSSENeedsSnapshot = false
    private var pendingSSENeedsDiffs = false
    private var pendingSSEAckThreadIDs: Set<String> = []
    private var lastEventSeq: UInt64 = 0
    private var notifiedApprovalIDs: Set<String> = []

    public init(
        client: (any CoveBackendClient)? = nil,
        notifications: CoveNotificationManager = CoveNotificationManager(),
        liveActivities: CoveLiveActivityManager = CoveLiveActivityManager(),
        authenticator: any CoveBiometricAuthenticator = LiveBiometricAuthenticator(),
        defaults: UserDefaults = .standard,
        backgroundTasks: any CoveBackgroundTaskManaging = LiveBackgroundTaskManager()
    ) {
        self.client = client
        self.notifications = notifications
        self.liveActivities = liveActivities
        self.authenticator = authenticator
        self.defaults = defaults
        self.backgroundTasks = backgroundTasks
        self.taskPermissions = defaults.dictionary(forKey: Self.taskPermissionsKey) as? [String: String] ?? [:]

        if let savedLang = defaults.string(forKey: Self.languageDefaultsKey),
           let parsed = AppLanguage(rawValue: savedLang) {
            self.language = parsed
        } else {
            self.language = .system
        }
        if let savedTheme = defaults.string(forKey: Self.themeModeDefaultsKey),
           let parsed = AppThemeMode(rawValue: savedTheme) {
            self.themeMode = parsed
        } else {
            self.themeMode = .system
        }
        if let savedPerm = defaults.string(forKey: Self.permissionModeDefaultsKey),
           let parsed = PermissionMode(rawValue: savedPerm) {
            self.permissionMode = parsed
        } else {
            self.permissionMode = .host
        }
        self.notifyApprovals = defaults.object(forKey: Self.notifyApprovalsDefaultsKey) as? Bool ?? true
        self.enableLiveActivities = defaults.object(forKey: Self.liveActivitiesDefaultsKey) as? Bool ?? true
        self.requireFaceIDForApprovals = defaults.object(forKey: Self.requireFaceIDDefaultsKey) as? Bool ?? true

        if client != nil {
            self.isLiveMode = true
        }

        self.notifications.onApprovalAction = { [weak self] approvalID, decision in
            self?.resolveApproval(id: approvalID, decision: decision)
        }
        self.notifications.onOpenThread = { [weak self] threadID in
            self?.openThread(id: threadID)
        }
    }

    func restoreHosts() {
        do {
            savedHosts = try CoveKeychainStore.loadHosts()
        } catch {
            // Never overwrite a locked or unreadable Keychain with an empty list.
            storageAvailable = false
            showToast(title: l10n.t("host.storageError"), subtitle: "")
        }
    }

    public func bootstrap() async {
        guard !retired else { return }
        notifications.configureCategories(
            approveTitle: l10n.t("approval.allow"),
            denyTitle: l10n.t("approval.deny")
        )
        if client == nil,
           let saved = savedHosts.entries.first?.credentials,
           let live = try? LiveCoveServeClient(credentials: saved) {
            notifications.pairingID = saved.deviceID
            host = host ?? HostProfile(id: saved.deviceID, name: saved.hostName, tailscaleHost: saved.baseURL,
                                       latencyMs: 0, isOnline: false, sseConnected: false, version: "", latencyHistory: [])
            attachLiveClient(live)
            if let token = notifications.apnsDeviceTokenHex {
                Task { try? await live.registerPushTokens(apnsToken: token, liveActivityToken: nil) }
            }
        }
        if client != nil {
            let paired = host?.isOnline == true
            await refreshSnapshot(silent: true, forceDiffs: paired)
            await refreshBotsSnapshot(silent: true)
            if let live = liveClient, let previousPairing {
                pairedDevices = (try? await live.devicesAfterPairing(live.credentials, previous: previousPairing)) ?? []
                self.previousPairing = nil
            } else {
                await refreshDevices()
            }
        }
    }

    public func refreshSnapshot(silent: Bool = false, forceDiffs: Bool = false) async {
        guard let activeClient = client else { return }
        isSyncing = true
        defer { isSyncing = false }

        do {
            let snap = try await activeClient.fetchSnapshot(refreshDiffs: forceDiffs)
            var updatedHost = snap.host
            var history = host?.latencyHistory ?? []
            if history.count >= 10 { history.removeFirst() }
            history.append(Double(updatedHost.latencyMs))
            updatedHost.latencyHistory = history
            // When connected via LiveCoveServeClient, only the live SSE loop owns
            // `sseConnected`; REST snapshot refreshes must not mask a broken stream.
            if liveClient != nil {
                updatedHost.sseConnected = host?.sseConnected ?? false
            }
            host = updatedHost
            repos = snap.repos
            agents = snap.agents

            // Preserve already-fetched full message transcripts and diff lines while
            // always taking live metadata (status, added/deleted, snippet, timeLabel, prNumber).
            let existingByID = Dictionary(uniqueKeysWithValues: threads.map { ($0.id, $0) })
            threads = snap.threads.map { incoming in
                var merged = incoming
                if let prev = existingByID[incoming.id] {
                    if merged.messages.isEmpty {
                        merged.messages = prev.messages
                        merged.olderMessagesBefore = prev.olderMessagesBefore
                    }
                    if merged.queuedMessages == nil { merged.queuedMessages = prev.queuedMessages }
                    if merged.diffs.allSatisfy({ $0.lines.isEmpty }) && !prev.diffs.isEmpty {
                        merged.diffs = prev.diffs
                    }
                }
                return merged
            }
            approvals = snap.approvals

            syncLiveActivity()
            if !silent {
                CoveHaptics.notify(.success)
                showToast(title: l10n.t("toast.syncedTitle"), subtitle: "\(updatedHost.name) · \(updatedHost.latencyMs)ms")
            }
        } catch CoveRemoteError.unauthorized {
            host?.isOnline = false
            host?.sseConnected = false
            showToast(title: l10n.t("toast.authExpiredTitle"), subtitle: l10n.t("toast.authExpiredDesc"))
        } catch {
            host?.isOnline = false
            host?.sseConnected = false
            if !silent {
                showToast(title: l10n.t("toast.connectFailTitle"), subtitle: l10n.t("toast.connectFailDesc"))
            }
        }
    }

    private func attachLiveClient(_ live: LiveCoveServeClient) {
        imageCache.setHostScope(live.credentials.baseURL)
        liveClient = live
        client = live
        isLiveMode = true
        botsSupported = true
        startSSELoop(live)
        startBotsSSELoop(live)
    }

    public var connectionState: HostConnectionState {
        guard isLiveMode, let host else { return .disconnected }
        if !host.isOnline { return .offline }
        return host.sseConnected ? .live : .reconnecting
    }

    public func reconnectNow() async {
        if let live = liveClient {
            startSSELoop(live)
            startBotsSSELoop(live)
        }
        await refreshSnapshot(silent: false)
        await refreshBotsSnapshot(silent: true)
        if let openID = navigationPath.last {
            await loadThreadDetailIfLive(id: openID)
        }
    }

    private func startSSELoop(_ live: LiveCoveServeClient) {
        sseTask?.cancel()
        sseTask = Task { [weak self] in
            var backoffMs: UInt64 = 500
            while !Task.isCancelled {
                guard let self else { return }
                let since = self.lastEventSeq
                do {
                    let stream = live.streamEvents(since: since) { [weak self] in
                        Task { @MainActor [weak self] in
                            guard let self else { return }
                            self.host?.sseConnected = true
                            self.host?.isOnline = true
                        }
                    }
                    for try await frame in stream {
                        if Task.isCancelled { break }
                        backoffMs = 500
                        self.host?.sseConnected = true
                        self.host?.isOnline = true
                        if frame.seq > self.lastEventSeq {
                            self.lastEventSeq = frame.seq
                        }
                        await self.handleSSEFrame(frame)
                    }
                    self.host?.sseConnected = false
                } catch {
                    self.host?.sseConnected = false
                }
                try? await Task.sleep(for: .milliseconds(backoffMs))
                backoffMs = min(backoffMs * 2, 5000)
            }
        }
    }

    public func handleSceneBecameActive() async {
        endBackgroundSyncTask()
        guard isLiveMode else { return }
        await refreshSnapshot(silent: true)
        await refreshBotsSnapshot(silent: true)
        if let openID = navigationPath.last {
            // Returning to an already-open thread clears background-generated unread markers.
            await loadThreadDetailIfLive(id: openID, opened: true)
        }
    }

    /// Requests a short (~30s) iOS background execution grace window when leaving the app
    /// while agents are active so the live SSE stream can keep updating the Live Activity
    /// without requiring an APNs push gateway.
    public func handleSceneDidEnterBackground() {
        let hasActiveWork = runningThreadCount > 0 || runningBotCount > 0 || !pendingApprovals.isEmpty || !allPendingBotItems.isEmpty
        guard isLiveMode, enableLiveActivities, hasActiveWork else {
            endBackgroundSyncTask()
            return
        }
        beginBackgroundSyncTask()
        syncLiveActivity()
    }

    private func beginBackgroundSyncTask() {
        endBackgroundSyncTask()
        let taskID = backgroundTasks.begin(name: "dev.cove.live-activity-sync") { [weak self] in
            self?.endBackgroundSyncTask()
        }
        backgroundSyncTaskID = taskID
    }

    private func endBackgroundSyncTask() {
        let id = backgroundSyncTaskID
        guard id != .invalid else { return }
        backgroundSyncTaskID = .invalid
        backgroundTasks.end(id)
    }

    private func handleSSEFrame(_ frame: CoveSSEFrame) async {
        // Coalesce rapid streaming frames onto a single non-blocking sync worker
        // so the SSE stream never stalls and every trailing delta or completion
        // event is guaranteed to trigger a follow-up fetch.
        pendingSSENeedsThread = true
        let isLightDelta = frame.event == "message.delta"
        if !isLightDelta || navigationPath.isEmpty {
            pendingSSENeedsSnapshot = true
        }
        if frame.event == "diff.updated" || frame.event == "thread.finished" || frame.event == "resync_required" {
            pendingSSENeedsDiffs = true
        }
        let finishedThreadID: String? = (frame.event == "thread.finished")
            ? extractSSEThreadID(from: frame.data)
            : nil
        let isApprovalRequested = (frame.event == "approval.requested")
        if frame.event == "thread.finished" || frame.event == "approval.requested" || frame.event == "question.updated",
           let eventTID = extractSSEThreadID(from: frame.data),
           navigationPath.last == eventTID,
           UIApplication.shared.applicationState == .active {
            // Track foreground completion/input events explicitly so a coalesced
            // refreshSnapshot updating thread.status first cannot suppress unread clearing.
            pendingSSEAckThreadIDs.insert(eventTID)
        }

        if sseSyncTask != nil {
            return
        }
        sseSyncTask = Task { [weak self] in
            guard let self else { return }
            defer { self.sseSyncTask = nil }
            repeat {
                let needThread = self.pendingSSENeedsThread
                let needSnap = self.pendingSSENeedsSnapshot
                let needDiffs = self.pendingSSENeedsDiffs
                self.pendingSSENeedsThread = false
                self.pendingSSENeedsSnapshot = false
                self.pendingSSENeedsDiffs = false

                if needThread, let openID = self.navigationPath.last {
                    let ack = self.pendingSSEAckThreadIDs.remove(openID) != nil
                    if needDiffs {
                        await self.loadThreadDetailIfLive(id: openID, opened: ack)
                    } else {
                        await self.loadThreadMessagesOnlyIfLive(id: openID, opened: ack)
                    }
                }
                if needSnap {
                    await self.refreshSnapshot(silent: true)
                }
                if self.notifyApprovals {
                    if isApprovalRequested {
                        for gate in self.pendingApprovals where !self.notifiedApprovalIDs.contains(gate.id) {
                            self.notifiedApprovalIDs.insert(gate.id)
                            self.notifications.schedulePreviewApprovalNotification(gate: gate, delay: 0.2)
                        }
                    }
                    if let tid = finishedThreadID,
                       self.navigationPath.last != tid,
                       let th = self.thread(id: tid) {
                        self.notifications.scheduleThreadNotification(
                            id: "cove-done-\(tid)-\(self.lastEventSeq)",
                            threadID: tid,
                            title: self.l10n.tf("notif.finishedTitle", ["title": th.title]),
                            subtitle: "\(th.repoName) · \(th.branch)",
                            body: th.snippet.isEmpty ? self.l10n.t("notif.finishedBody") : th.snippet,
                            delay: 0.2
                        )
                    }
                }
                // Short coalesce window if another delta arrived while fetching.
                if self.pendingSSENeedsThread || self.pendingSSENeedsSnapshot || self.pendingSSENeedsDiffs {
                    try? await Task.sleep(for: .milliseconds(50))
                }
            } while !Task.isCancelled && (self.pendingSSENeedsThread || self.pendingSSENeedsSnapshot || self.pendingSSENeedsDiffs)
        }
    }

    private func extractSSEThreadID(from data: Data) -> String? {
        guard let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else {
            return nil
        }
        return (obj["thread_id"] as? String) ?? (obj["id"] as? String)
    }

    @discardableResult
    private func loadThreadMessagesOnlyIfLive(id: String, opened: Bool = false) async -> Bool {
        guard let live = liveClient,
              var updated = try? await live.fetchThread(id: id), liveClient === live,
              let idx = threads.firstIndex(where: { $0.id == id }) else { return false }
        let existing = threads[idx]
        // Keep loaded history only when the latest page overlaps it, so missing turns cannot become a hidden gap.
        if updated.olderMessagesBefore != nil, let first = updated.messages.first,
           let boundary = existing.messages.firstIndex(where: { $0.id == first.id }), boundary > 0 {
            updated.messages = Array(existing.messages[..<boundary]) + updated.messages
            updated.olderMessagesBefore = existing.olderMessagesBefore
        }
        if updated.diffs.allSatisfy({ $0.lines.isEmpty }) && !existing.diffs.isEmpty {
            updated.diffs = existing.diffs
        }
        await applyThreadDetail(updated, at: idx, opened: opened)
        return true
    }

    func loadOlderMessages(id: String) async {
        guard let live = liveClient, let before = thread(id: id)?.olderMessagesBefore else { return }
        do {
            let page = try await live.fetchThread(id: id, before: before)
            guard liveClient === live, !Task.isCancelled,
                  let idx = threads.firstIndex(where: { $0.id == id }),
                  threads[idx].olderMessagesBefore == before else { return }
            var current = threads[idx]
            let existingIDs = Set(current.messages.map(\.id))
            current.messages = Array(page.messages.prefix { $0.id != before }.filter { !existingIDs.contains($0.id) }) + current.messages
            current.olderMessagesBefore = page.olderMessagesBefore
            threads[idx] = current
        } catch {
            guard liveClient === live, !Task.isCancelled else { return }
            showToast(title: l10n.t("detail.loadEarlier"), subtitle: error.localizedDescription)
        }
    }

    public func loadThreadDetailIfLive(id: String, opened: Bool = false) async {
        guard let live = liveClient,
              await loadThreadMessagesOnlyIfLive(id: id, opened: opened), liveClient === live,
              let diffs = try? await live.fetchThreadDiffs(id: id), liveClient === live,
              let idx = threads.firstIndex(where: { $0.id == id }) else { return }

        // A live message update may have arrived while the Git diff was loading.
        var updated = threads[idx]
        updated.diffs = diffs
        updated.added = diffs.reduce(0) { $0 + $1.added }
        updated.deleted = diffs.reduce(0) { $0 + $1.deleted }
        threads[idx] = updated
    }

    internal func applyThreadDetail(_ updated: AgentThread, at index: Int, opened: Bool = false) async {
        let justFinished = threads[index].status != .ready && updated.status == .ready
        threads[index] = updated
        // Keep Live Activity in sync during streaming message.delta detail fetches
        // (which skip full snapshot refreshes when viewing an open thread).
        syncLiveActivity()
        if (opened || justFinished), updated.unread == true,
           navigationPath.last == updated.id, UIApplication.shared.applicationState == .active {
            await setThreadUnread(id: updated.id, unread: false)
        }
    }

    // MARK: - Host Directory & Repo Registration

    public func listDirectory(path: String = "") async throws -> HostDirListing {
        guard let activeClient = client else {
            throw CoveRemoteError.notConnected
        }
        return try await activeClient.listDirectory(path: path)
    }

    public func registerRepo(path: String) async throws -> HostRepo {
        guard let activeClient = client else {
            throw CoveRemoteError.notConnected
        }
        let repo = try await activeClient.registerRepo(path: path)
        if !repos.contains(where: { $0.path == repo.path }) {
            repos.append(repo)
        }
        return repo
    }

    // MARK: - Derived Selectors

    /// Enabled desktop agents synced from `preferences.json`, falling back to full catalog.
    public var enabledAgents: [HostAgent] {
        let enabled = agents.filter(\.enabled)
        if !enabled.isEmpty { return enabled }
        if !agents.isEmpty { return agents }
        return AgentProvider.allCases.map { prov in
            HostAgent(
                id: prov.rawValue,
                provider: prov,
                name: prov.displayName,
                label: prov.displayName,
                enabled: true,
                installed: false,
                defaultModel: prov.defaultModel
            )
        }
    }

    public func models(for provider: AgentProvider) -> [HostModelOption] {
        if let match = agents.first(where: { $0.provider == provider }), !match.models.isEmpty {
            return match.models
        }
        return [HostModelOption(id: "", label: "Default (CLI)")]
    }

    public var pendingApprovals: [ApprovalGate] {
        approvals.filter(\.isPending)
    }

    public var runningThreadCount: Int {
        threads.filter { $0.status == .running || $0.status == .waiting }.count
    }

    public var readyThreadCount: Int {
        threads.filter { $0.status == .ready }.count
    }

    public var filteredActiveThreads: [AgentThread] {
        guard inboxFilter != .ready else { return [] }
        return threads.filter { $0.status == .waiting || $0.status == .running }
    }

    public var filteredReadyThreads: [AgentThread] {
        guard inboxFilter != .active else { return [] }
        return threads.filter { $0.status == .ready }
    }

    public func thread(id: String) -> AgentThread? {
        threads.first { $0.id == id }
    }

    public func approvals(for threadID: String) -> [ApprovalGate] {
        approvals.filter { $0.threadID == threadID }
    }

    public func selectedDiffFile(for thread: AgentThread) -> DiffFile? {
        if let saved = selectedDiffFileIDByThread[thread.id],
           let match = thread.diffs.first(where: { $0.id == saved }) {
            return match
        }
        return thread.diffs.first
    }

    // MARK: - Navigation & Deep Linking

    public func setThreadUnread(id: String, unread: Bool) async {
        let previous = threads.first(where: { $0.id == id })?.unread
        await setThreadUnread(id: id, unread: unread, rollbackTo: previous)
    }

    private func setThreadUnread(id: String, unread: Bool, rollbackTo previous: Bool?) async {
        guard let live = liveClient else { return }
        if let idx = threads.firstIndex(where: { $0.id == id }) {
            threads[idx].unread = unread
        }
        do {
            try await live.setThreadUnread(threadID: id, unread: unread)
        } catch {
            if let idx = threads.firstIndex(where: { $0.id == id }) {
                threads[idx].unread = previous
            }
            showToast(title: l10n.t("inbox.readStateFailed"), subtitle: error.localizedDescription)
        }
    }

    public func openThread(id: String, tab: DetailTab = .chat) {
        detailTab = tab
        if navigationPath.last != id {
            navigationPath = [id]
        }
        if isLiveMode {
            let wasUnread = thread(id: id)?.unread == true
            if wasUnread, let idx = threads.firstIndex(where: { $0.id == id }) {
                threads[idx].unread = false
            }
            Task {
                // Clear unread before fetching detail so quickly peeking and backing out
                // still marks the thread read and the subsequent fetch sees unread=false.
                if wasUnread {
                    await setThreadUnread(id: id, unread: false, rollbackTo: true)
                }
                await loadThreadDetailIfLive(id: id, opened: true)
            }
        }
    }

    public func handleDeepLink(_ url: URL) {
        guard url.scheme == "cove" else { return }
        if url.host == "pair" {
            activeTab = .host
            Task {
                await pairHost(qrPayload: url.absoluteString)
            }
        } else if url.host == "thread" {
            let tid = url.lastPathComponent
            if thread(id: tid) != nil {
                activeTab = .inbox
                let comps = URLComponents(url: url, resolvingAgainstBaseURL: false)
                let tabParam = comps?.queryItems?.first(where: { $0.name == "tab" })?.value
                openThread(id: tid, tab: tabParam == "diff" ? .diff : .chat)
            }
        } else if url.host == "tab" {
            navigationPath = []
            switch url.lastPathComponent {
            case "projects": activeTab = .projects
            case "host": activeTab = .host
            default: activeTab = .inbox
            }
        }
    }

    // MARK: - Approvals (Desktop 3-Action Parity + Biometric Guard)

    public func resolveApprovalWithAuth(id: String, decision: ApprovalDecision) async {
        if requireFaceIDForApprovals && decision != .denied {
            let ok = await authenticator.authenticate(reason: l10n.t("auth.reasonApproval"))
            guard ok else {
                showToast(title: l10n.t("toast.authCancelledTitle"), subtitle: l10n.t("toast.authCancelledDesc"))
                return
            }
        }
        resolveApproval(id: id, decision: decision)
    }

    public func resolveApproval(id: String, decision: ApprovalDecision) {
        guard let idx = approvals.firstIndex(where: { $0.id == id }) else { return }
        withAnimation(CoveMotion.disclosure) {
            approvals[idx].decision = decision
        }

        let threadID = approvals[idx].threadID
        let allowed = decision != .denied
        if let tIdx = threads.firstIndex(where: { $0.id == threadID }) {
            withAnimation(CoveMotion.spring) {
                threads[tIdx].status = allowed ? .running : .ready
                threads[tIdx].snippet = allowed
                    ? "已批准执行，Agent 正在继续运行…"
                    : "命令已拒绝，等待你的进一步指示"
                if allowed, let lastMsgIdx = threads[tIdx].messages.indices.last,
                   let stepIdx = threads[tIdx].messages[lastMsgIdx].planSteps.firstIndex(where: { $0.status == .inProgress }) {
                    threads[tIdx].messages[lastMsgIdx].planSteps[stepIdx].status = .done
                }
            }
        }

        let title: String = switch decision {
        case .alwaysAllowed: l10n.t("toast.approvalAlways")
        case .approved: l10n.t("toast.approvalAllowed")
        case .denied: l10n.t("toast.approvalDenied")
        }
        showToast(title: title, subtitle: allowed ? l10n.t("toast.approvalResumed") : l10n.t("toast.approvalPaused"))
        syncLiveActivity()

        if let activeClient = client {
            Task {
                try? await activeClient.resolveApproval(id: id, decision: decision)
            }
        }
    }

    public func undoApproval(id: String) {
        guard let idx = approvals.firstIndex(where: { $0.id == id }) else { return }
        withAnimation(CoveMotion.disclosure) {
            approvals[idx].decision = nil
        }
        let threadID = approvals[idx].threadID
        if let tIdx = threads.firstIndex(where: { $0.id == threadID }) {
            withAnimation(CoveMotion.spring) {
                threads[tIdx].status = .waiting
                threads[tIdx].snippet = "等待批准 \(approvals[idx].command.prefix(28))…"
            }
        }
        syncLiveActivity()
    }

    // MARK: - Composer, Chips & Diff Quoting

    public func addChip(label: String, kind: ComposerChip.Kind) {
        guard !composerChips.contains(where: { $0.label == label && $0.kind == kind }) else { return }
        withAnimation(CoveMotion.chip) {
            composerChips.append(ComposerChip(label: label, kind: kind))
        }
    }

    func composerChips(for threadID: String) -> [ComposerChip] {
        composerChips.filter { $0.attachmentThreadID == nil || $0.attachmentThreadID == threadID }
    }

    func addAttachment(threadID: String, name: String, data: Data, isImage: Bool) {
        guard navigationPath.last == threadID, !sendingAttachmentThreadIDs.contains(threadID) else { return }
        let uploads = composerChips(for: threadID).compactMap(\.attachmentData)
        guard !data.isEmpty, uploads.count < 10,
              data.count + uploads.reduce(0, { $0 + $1.count }) <= ComposerChip.maxAttachmentBytes else {
            showToast(title: l10n.t("detail.attach"), subtitle: l10n.t("detail.attachmentLimit"))
            return
        }
        composerChips.append(ComposerChip(
            label: name, kind: isImage ? .image : .file, attachmentData: data, attachmentThreadID: threadID
        ))
    }

    public func removeChip(id: String) {
        withAnimation(CoveMotion.chip) {
            composerChips.removeAll { $0.id == id }
        }
    }

    public func quoteFileInChat(threadID: String, file: DiffFile) {
        addChip(label: file.path, kind: .file)
        withAnimation(CoveMotion.spring) {
            detailTab = .chat
        }
        showToast(title: l10n.t("toast.quotedTitle"), subtitle: l10n.tf("toast.quotedDesc", ["path": file.path]))
    }

    func answerQuestion(threadID: String, questionID: String, answers: [AgentQuestionAnswer]?) async {
        guard let activeClient = client else {
            showToast(title: l10n.t("toast.notConnectedTitle"), subtitle: l10n.t("toast.notConnectedDesc"))
            return
        }
        do {
            try await activeClient.answerQuestion(threadID: threadID, questionID: questionID, answers: answers)
        } catch {
            showToast(title: l10n.t("toast.sendFailTitle"), subtitle: error.localizedDescription)
        }
        await loadThreadMessagesOnlyIfLive(id: threadID)
    }

    public func sendComposerMessage(threadID: String) async {
        guard let activeClient = client else {
            showToast(title: l10n.t("toast.notConnectedTitle"), subtitle: l10n.t("toast.notConnectedDesc"))
            return
        }
        let trimmed = composerText.trimmingCharacters(in: .whitespacesAndNewlines)
        let attachedChips = composerChips(for: threadID)
        let hasUploads = attachedChips.contains { $0.attachmentData != nil }
        guard (!trimmed.isEmpty || hasUploads), let tIdx = threads.firstIndex(where: { $0.id == threadID }) else { return }
        guard !threads[tIdx].hasPendingQuestion, !sendingAttachmentThreadIDs.contains(threadID) else { return }
        if hasUploads { sendingAttachmentThreadIDs.insert(threadID) }
        defer { if hasUploads { sendingAttachmentThreadIDs.remove(threadID) } }

        let mode = composerPermission(for: threads[tIdx])
        let draftText = composerText
        let previousStatus = threads[tIdx].status
        let previousSnippet = threads[tIdx].snippet
        let waitsForHost = liveClient != nil && previousStatus != .ready
        let summary = attachedChips.isEmpty
            ? nil
            : attachedChips.map(\.summaryLabel).joined(separator: " · ")

        let userTurn = ChatTurn(role: .user, text: trimmed, attachedSummary: summary)
        withAnimation(CoveMotion.disclosure) {
            if !waitsForHost {
                threads[tIdx].messages.append(userTurn)
                threads[tIdx].status = .running
                threads[tIdx].snippet = "正在思考并应用修改…"
            }
            composerText = ""
            composerChips.removeAll { $0.attachmentThreadID == nil || $0.attachmentThreadID == threadID }
        }

        let assistantID = UUID().uuidString
        let placeholder = ChatTurn(id: assistantID, role: .assistant, text: "", isStreaming: true)
        if !waitsForHost { threads[tIdx].messages.append(placeholder) }
        syncLiveActivity()

        do {
            let immediateReply = try await activeClient.sendMessage(
                threadID: threadID,
                text: trimmed,
                chips: attachedChips,
                mode: mode
            )
            if threadPermissionOverrides[threadID] == mode.rawValue {
                threadPermissionOverrides.removeValue(forKey: threadID)
                if let index = threads.firstIndex(where: { $0.id == threadID }) {
                    threads[index].hostPermissionMode = mode.wireValue
                }
            }
            if !immediateReply.isEmpty,
               let ti = threads.firstIndex(where: { $0.id == threadID }),
               let mi = threads[ti].messages.firstIndex(where: { $0.id == assistantID }) {
                threads[ti].messages[mi].text = immediateReply
                threads[ti].messages[mi].isStreaming = false
                threads[ti].snippet = immediateReply
                syncLiveActivity()
            } else {
                await loadThreadMessagesOnlyIfLive(id: threadID)
            }
        } catch {
            let questionPending: Bool
            if case CoveRemoteError.httpError(409, _) = error { questionPending = true }
            else { questionPending = false }
            let restore = questionPending || hasUploads || waitsForHost
            if let idx = threads.firstIndex(where: { $0.id == threadID }),
               threads[idx].messages.contains(where: { $0.id == assistantID }) {
                threads[idx].messages.removeAll { $0.id == assistantID || (restore && $0.id == userTurn.id) }
                threads[idx].status = restore ? previousStatus : .ready
                if restore { threads[idx].snippet = previousSnippet }
                syncLiveActivity()
            }
            if restore, client != nil, threads.contains(where: { $0.id == threadID }) {
                let active = navigationPath.last == threadID
                if active && composerText.isEmpty { composerText = draftText }
                let existingIDs = Set(composerChips.map(\.id))
                composerChips.append(contentsOf: attachedChips.filter {
                    !existingIDs.contains($0.id) && ($0.attachmentData != nil || active)
                })
            }
            if questionPending { await loadThreadMessagesOnlyIfLive(id: threadID) }
            showToast(title: l10n.t("toast.sendFailTitle"), subtitle: error.localizedDescription)
        }
    }

    // MARK: - New Task & Host Pairing

    func permissionChoices(for provider: AgentProvider, legacy: Bool = false) -> [PermissionMode] {
        if let options = agents.first(where: { $0.provider == provider })?.permissions {
            return [.host] + options
        }
        // Older hosts only understand the legacy composer options.
        return legacy ? PermissionMode.allCases : [.host]
    }

    func permissionSelection(for provider: AgentProvider) -> PermissionMode {
        let choices = permissionChoices(for: provider)
        let stored = taskPermissions[provider.rawValue]
        return choices.first { $0.rawValue == stored } ?? .host
    }

    func rememberPermission(_ mode: PermissionMode, for provider: AgentProvider) {
        taskPermissions[provider.rawValue] = mode.rawValue
        defaults.set(taskPermissions, forKey: Self.taskPermissionsKey)
    }

    func composerChoices(for thread: AgentThread) -> [PermissionMode] {
        if let modes = thread.permissions { return [.host] + modes }
        return permissionChoices(for: thread.provider, legacy: true)
    }

    func composerPermission(for thread: AgentThread) -> PermissionMode {
        let choices = composerChoices(for: thread)
        if choices == PermissionMode.allCases { return permissionMode }
        let override = threadPermissionOverrides[thread.id]
        return choices.first { $0.rawValue == override } ?? .host
    }

    func selectComposerPermission(_ mode: PermissionMode, for thread: AgentThread) {
        if composerChoices(for: thread) == PermissionMode.allCases {
            permissionMode = mode
        } else {
            // A remembered default for new tasks must never override another existing thread.
            threadPermissionOverrides[thread.id] = mode == .host ? nil : mode.rawValue
            if thread.permissions == nil { rememberPermission(mode, for: thread.provider) }
        }
    }

    func newTaskDraft() -> NewTaskDraft {
        let savedRepo = defaults.string(forKey: "cove.mobile.lastTaskRepoPath")
        let savedAgent = defaults.string(forKey: "cove.mobile.lastTaskAgent")
        let repo = repos.first { $0.path == savedRepo } ?? repos.first
        let options = enabledAgents
        let agent = options.first { $0.provider.rawValue == savedAgent } ?? options.first
        return NewTaskDraft(
            repoName: repo?.name ?? "",
            repoPath: repo?.path ?? "",
            baseBranch: repo?.baseBranch ?? "main",
            provider: agent?.provider ?? .claude,
            permissionMode: permissionSelection(for: agent?.provider ?? .claude)
        )
    }

    func rememberTaskRepo(_ path: String) {
        defaults.set(path, forKey: "cove.mobile.lastTaskRepoPath")
    }

    func rememberTaskAgent(_ provider: AgentProvider) {
        defaults.set(provider.rawValue, forKey: "cove.mobile.lastTaskAgent")
    }

    public func createNewTask(_ draft: NewTaskDraft) async {
        guard let activeClient = client else {
            showToast(title: "尚未连接宿主机", subtitle: "请先配对电脑端 cove serve")
            return
        }
        do {
            var validated = draft
            validated.permissionMode = permissionChoices(for: draft.provider)
                .first { $0.rawValue == draft.permissionMode.rawValue } ?? .host
            let created = try await activeClient.createThread(draft: validated)
            withAnimation(CoveMotion.disclosure) {
                threads.insert(created, at: 0)
            }
            showNewTaskSheet = false
            let hasPrompt = !draft.prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            showToast(
                title: hasPrompt ? l10n.t("toast.taskStarted") : l10n.t("toast.sessionCreated"),
                subtitle: "\(created.repoName) · \(created.provider.displayName)"
            )
            syncLiveActivity()
            openThread(id: created.id)
        } catch {
            showToast(title: l10n.t("toast.createFail"), subtitle: error.localizedDescription)
        }
    }

    public func updateThreadModel(threadID: String, modelID: String, modelLabel: String, effort: String) async {
        guard let activeClient = client else { return }
        if let idx = threads.firstIndex(where: { $0.id == threadID }) {
            threads[idx].modelID = modelID
            threads[idx].model = modelLabel.isEmpty ? threads[idx].provider.defaultModel : modelLabel
            threads[idx].effort = effort
        }
        do {
            let updated = try await activeClient.updateThreadModel(
                threadID: threadID,
                modelID: modelID,
                modelLabel: modelLabel,
                effort: effort
            )
            if let idx = threads.firstIndex(where: { $0.id == threadID }) {
                var merged = updated
                if merged.messages.isEmpty {
                    merged.messages = threads[idx].messages
                    merged.olderMessagesBefore = threads[idx].olderMessagesBefore
                }
                if merged.queuedMessages == nil { merged.queuedMessages = threads[idx].queuedMessages }
                if merged.diffs.allSatisfy({ $0.lines.isEmpty }) && !threads[idx].diffs.isEmpty {
                    merged.diffs = threads[idx].diffs
                }
                threads[idx] = merged
            }
            let suffix = effort.isEmpty ? "" : " · \(effort)"
            showToast(title: l10n.t("toast.modelSwitched"), subtitle: "\(modelLabel)\(suffix)")
        } catch {
            showToast(title: l10n.t("toast.modelSwitchFail"), subtitle: error.localizedDescription)
        }
    }

    @discardableResult
    public func deleteThread(threadID: String, removeWorktree: Bool = false, discardIgnored: Bool = false) async -> Int? {
        guard let activeClient = client else { return nil }
        let title = thread(id: threadID)?.title ?? ""
        do {
            try await activeClient.deleteThread(threadID: threadID, removeWorktree: removeWorktree, discardIgnored: discardIgnored)
            withAnimation(CoveMotion.disclosure) {
                threads.removeAll { $0.id == threadID }
                threadPermissionOverrides.removeValue(forKey: threadID)
                approvals.removeAll { $0.threadID == threadID }
                composerChips.removeAll { $0.attachmentThreadID == threadID }
                if navigationPath.contains(threadID) {
                    navigationPath.removeAll { $0 == threadID }
                }
            }
            syncLiveActivity()
            CoveHaptics.notify(.success)
            showToast(title: removeWorktree ? l10n.t("toast.deletedWorktree") : l10n.t("toast.deletedSession"), subtitle: title)
        } catch CoveRemoteError.worktreeIgnored(let count, _) where removeWorktree && !discardIgnored {
            return count
        } catch {
            showToast(title: l10n.t("toast.deleteFail"), subtitle: error.localizedDescription)
        }
        return nil
    }

    func updateQueue(threadID: String, messageID: String, action: QueueAction) async {
        guard let live = liveClient else { return }
        do {
            try await live.updateQueue(threadID: threadID, messageID: messageID, action: action)
        } catch {
            showToast(title: l10n.t("toast.queueActionFailed"), subtitle: error.localizedDescription)
        }
        await loadThreadMessagesOnlyIfLive(id: threadID)
    }

    public func cancelThread(threadID: String) async {
        guard let activeClient = client else { return }
        do {
            try await activeClient.cancelThread(threadID: threadID)
            if let idx = threads.firstIndex(where: { $0.id == threadID }) {
                withAnimation(CoveMotion.spring) {
                    threads[idx].status = .ready
                    if let lastIdx = threads[idx].messages.indices.last {
                        threads[idx].messages[lastIdx].isStreaming = false
                    }
                }
            }
            syncLiveActivity()
            CoveHaptics.impact(.medium)
            showToast(title: l10n.t("toast.stoppedTitle"), subtitle: thread(id: threadID)?.title ?? "")
            await loadThreadDetailIfLive(id: threadID)
        } catch {
            showToast(title: l10n.t("toast.stopFail"), subtitle: error.localizedDescription)
        }
    }

    public func refreshDevices() async {
        guard let activeClient = client else { return }
        if let list = try? await activeClient.fetchDevices() {
            pairedDevices = list
        }
    }

    public func revokeDevice(id: String) async {
        guard let activeClient = client else { return }
        let target = pairedDevices.first(where: { $0.id == id })
        do {
            try await activeClient.revokeDevice(id: id)
            if target?.isCurrentDevice == true {
                disconnectHost()
                return
            }
            withAnimation(CoveMotion.disclosure) {
                pairedDevices.removeAll { $0.id == id }
            }
            CoveHaptics.notify(.success)
            showToast(title: l10n.t("toast.deviceRevokedTitle"), subtitle: target?.name ?? id)
        } catch {
            showToast(title: l10n.t("toast.deviceRevokeFail"), subtitle: error.localizedDescription)
        }
    }

    func selectHost(_ id: UUID) {
        var hosts = savedHosts
        guard let index = hosts.entries.firstIndex(where: { $0.id == id }) else { return }
        if index == 0 {
            showHostSidebar = false
            return
        }
        let selected = hosts.entries.remove(at: index)
        hosts.entries.insert(selected, at: 0)
        updateHosts(hosts)
    }

    func renameHost(_ id: UUID, name: String) {
        var hosts = savedHosts
        guard let index = hosts.entries.firstIndex(where: { $0.id == id }) else { return }
        hosts.entries[index].alias = name.trimmingCharacters(in: .whitespacesAndNewlines)
        updateHosts(hosts)
    }

    func removeHost(_ id: UUID) {
        var hosts = savedHosts
        guard let index = hosts.entries.firstIndex(where: { $0.id == id }) else { return }
        let removed = hosts.entries.remove(at: index)
        updateHosts(hosts, removed: removed)
    }

    private func updateHosts(_ hosts: SavedHosts, paired: HostProfile? = nil, removed: SavedHost? = nil) {
        guard !retired else { return }
        guard storageAvailable, saveHosts(hosts) else {
            pairingErrorMessage = l10n.t("host.storageError")
            showToast(title: l10n.t("host.storageError"), subtitle: "")
            return
        }
        let current = savedHosts.entries.first
        let selected = hosts.entries.first
        if let removed {
            drafts.removeValue(forKey: removed.id)
            let cache = removed.id == current?.id ? imageCache : ChatImageCache()
            cache.setHostScope(removed.credentials.baseURL)
            cache.clear()
        }
        if paired == nil && current?.id == selected?.id {
            savedHosts = hosts
            return
        }
        if let current, removed == nil {
            drafts[current.id] = (composerText, composerChips)
        }

        // Replacing the store also isolates late HTTP replies and suspended approval actions.
        retired = true
        detachHost(keepDisk: true)
        let next = CoveStore(liveActivities: liveActivities, authenticator: authenticator, defaults: defaults)
        next.savedHosts = hosts
        next.saveHosts = saveHosts
        next.onReplace = onReplace
        next.activeTab = activeTab
        next.notifications.pairingID = selected?.credentials.deviceID
        next.notifications.apnsDeviceTokenHex = notifications.apnsDeviceTokenHex
        if let paired, let selected {
            next.previousPairing = savedHosts.entries.first { $0.id == selected.id }?.credentials
            next.host = paired
            CoveHaptics.notify(.success)
            next.showToast(title: l10n.t("toast.pairedTitle"),
                           subtitle: l10n.tf("toast.pairedDesc", ["name": paired.name, "ms": "\(paired.latencyMs)"]))
        }
        if let selected, let draft = drafts.removeValue(forKey: selected.id) {
            (next.composerText, next.composerChips) = draft
        }
        next.drafts = drafts
        onReplace?(next)
        onReplace = nil
    }

    public func pairWithLANHost(rawHost: String, code: String) async {
        guard !isPairingInProgress, !retired else { return }
        guard storageAvailable else {
            pairingErrorMessage = l10n.t("host.storageError")
            return
        }
        pairingErrorMessage = nil
        isPairingInProgress = true
        defer { isPairingInProgress = false }

        do {
            let deviceName = Self.readableDeviceName()
            let (creds, pairedHost) = try await LiveCoveServeClient.pair(
                rawHost: rawHost,
                code: code,
                deviceName: deviceName
            )
            var hosts = savedHosts
            hosts.pair(creds)
            updateHosts(hosts, paired: pairedHost)
        } catch {
            pairingErrorMessage = error.localizedDescription
        }
    }

    public func pairHost(qrPayload: String) async {
        if let parsed = LiveCoveServeClient.parsePairingURI(qrPayload) {
            await pairWithLANHost(rawHost: parsed.baseURL, code: parsed.code)
            return
        }
        pairingErrorMessage = CoveRemoteError.invalidPairingInput.localizedDescription
    }

    public func disconnectHost() {
        if let current = savedHosts.entries.first {
            removeHost(current.id)
        } else {
            detachHost()
        }
    }

    private func detachHost(keepDisk: Bool = false) {
        notifications.pairingID = nil
        sseTask?.cancel()
        sseTask = nil
        sseSyncTask?.cancel()
        sseSyncTask = nil
        botsSSETask?.cancel()
        botsSSETask = nil
        botsSSESyncTask?.cancel()
        botsSSESyncTask = nil
        pendingBotsSSERefresh = false
        pendingSSENeedsThread = false
        pendingSSENeedsSnapshot = false
        pendingSSENeedsDiffs = false
        pendingSSEAckThreadIDs.removeAll()
        liveClient = nil
        client = nil
        imageCache.clear(keepDisk: keepDisk)
        isLiveMode = false
        lastEventSeq = 0
        host = nil
        repos = []
        agents = []
        threads = []
        threadPermissionOverrides = [:]
        approvals = []
        pairedDevices = []
        bots = []
        botGroups = []
        botGoals = [:]
        botModes = [:]
        botConnectorStatus = [:]
        botActiveRuns = []
        botQueues = [:]
        botRepos = []
        knownPendingBotItemIDs = []
        hasLoadedBotsSnapshotOnce = false
        botsSupported = true
        activeBotRoute = nil
        activeWorkerRoute = nil
        workerDiffsByID = [:]
        loadingWorkerDiffIDs = []
        notifiedApprovalIDs = []
        composerText = ""
        composerChips = []
        navigationPath = []
        endBackgroundSyncTask()
        liveActivities.endAll()
        if !retired {
            showToast(title: l10n.t("toast.disconnectedTitle"), subtitle: l10n.t("toast.disconnectedDesc"))
        }
    }

    // MARK: - Live Activity & Toast Helpers

    public func triggerPreviewApprovalNotification() async {
        let granted = await notifications.requestAuthorization()
        guard granted else {
            showToast(title: l10n.t("toast.notifDeniedTitle"), subtitle: l10n.t("toast.notifDeniedDesc"))
            return
        }
        if let gate = pendingApprovals.first {
            notifications.schedulePreviewApprovalNotification(gate: gate, delay: 1.5)
        } else {
            notifications.scheduleThreadNotification(
                id: "cove-test-\(UUID().uuidString)",
                threadID: threads.first?.id,
                title: l10n.t("notif.testTitle"),
                subtitle: host?.name ?? "Cove",
                body: l10n.t("notif.testBody"),
                delay: 1.5
            )
        }
        showToast(title: l10n.t("toast.testPushTitle"), subtitle: l10n.t("toast.testPushDesc"))
    }

    public func syncLiveActivity() {
        guard !retired else { return }
        guard let host else {
            endBackgroundSyncTask()
            liveActivities.endAll()
            return
        }
        let pendingGate = pendingApprovals.first
        let pendingBotRef = allPendingBotItems.first
        let gateThread = pendingGate.flatMap { gate in threads.first(where: { $0.id == gate.threadID }) }
        let activeThread = gateThread
            ?? threads.first(where: { $0.status == .waiting })
            ?? threads.first(where: { $0.status == .running })
        let focusThread = activeThread ?? threads.first
        let runningBot = bots.first(where: { isBotRunning($0) })
        let headline: String
        let activeRepo: String
        let activeBranch: String
        let activeProvider: String
        let activeThreadID: String?

        if let gate = pendingGate {
            headline = "\(gate.provider.displayName) 等待批准 \(gate.command)"
            activeRepo = gate.repoName
            activeBranch = gate.branch
            activeProvider = gate.provider.displayName
            activeThreadID = gate.threadID
        } else if let ref = pendingBotRef {
            headline = "\(ref.bot.name) · \(ref.item.title)"
            activeRepo = ref.bot.allowedRepos.first ?? "workspace"
            activeBranch = "main"
            activeProvider = ref.bot.providerEnum.displayName
            activeThreadID = nil
        } else if let t = activeThread {
            headline = "\(t.provider.displayName) · \(t.snippet)"
            activeRepo = t.repoName
            activeBranch = t.branch
            activeProvider = t.provider.displayName
            activeThreadID = t.id
        } else if let rb = runningBot {
            let preview = rb.latestPreviewText
            headline = preview.isEmpty ? "\(rb.name) · \(l10n.t("status.running"))" : "\(rb.name) · \(preview)"
            activeRepo = rb.allowedRepos.first ?? "workspace"
            activeBranch = "main"
            activeProvider = rb.providerEnum.displayName
            activeThreadID = nil
        } else if let t = focusThread {
            headline = "\(t.provider.displayName) · \(t.snippet)"
            activeRepo = t.repoName
            activeBranch = t.branch
            activeProvider = t.provider.displayName
            activeThreadID = t.id
        } else {
            headline = "所有 Agent 已空闲"
            activeRepo = "workspace"
            activeBranch = "main"
            activeProvider = "Claude"
            activeThreadID = nil
        }

        let runningCount = runningThreadCount + runningBotCount
        let pendingCount = pendingApprovals.count + allPendingBotItems.count
        if !enableLiveActivities || (runningCount == 0 && pendingCount == 0) {
            endBackgroundSyncTask()
        }

        liveActivities.sync(
            enabled: enableLiveActivities,
            host: host,
            runningCount: runningCount,
            pendingApprovalCount: pendingCount,
            headline: headline,
            activeRepo: activeRepo,
            activeBranch: activeBranch,
            activeProvider: activeProvider,
            activeThreadID: activeThreadID
        )
    }

    public func showToast(title: String, subtitle: String, targetThreadID: String? = nil) {
        let banner = ToastBanner(title: title, subtitle: subtitle, targetThreadID: targetThreadID)
        withAnimation(CoveMotion.panel) {
            toast = banner
        }
        toastDismissTask?.cancel()
        toastDismissTask = Task {
            try? await Task.sleep(for: .milliseconds(2600))
            guard !Task.isCancelled else { return }
            withAnimation(CoveMotion.fast) {
                if self.toast?.id == banner.id {
                    self.toast = nil
                }
            }
        }
    }

    private static func readableDeviceName() -> String {
        let raw = UIDevice.current.name.trimmingCharacters(in: .whitespacesAndNewlines)
        if !raw.isEmpty && raw != "iPhone" && raw != "iPad" {
            return raw
        }
        var sys = utsname()
        uname(&sys)
        let id = withUnsafePointer(to: &sys.machine) {
            $0.withMemoryRebound(to: CChar.self, capacity: 1) { String(cString: $0) }
        }
        let known: [String: String] = [
            "iPhone15,2": "iPhone 14 Pro",
            "iPhone15,3": "iPhone 14 Pro Max",
            "iPhone15,4": "iPhone 15",
            "iPhone15,5": "iPhone 15 Plus",
            "iPhone16,1": "iPhone 15 Pro",
            "iPhone16,2": "iPhone 15 Pro Max",
            "iPhone17,1": "iPhone 16 Pro",
            "iPhone17,2": "iPhone 16 Pro Max",
            "iPhone17,3": "iPhone 16",
            "iPhone17,4": "iPhone 16 Plus",
            "iPhone17,5": "iPhone 16e",
            "iPhone18,1": "iPhone 17 Pro",
            "iPhone18,2": "iPhone 17 Pro Max",
            "iPhone18,3": "iPhone 17",
            "iPhone18,4": "iPhone Air"
        ]
        if let mapped = known[id] {
            return mapped
        }
        return raw.isEmpty ? "iPhone" : raw
    }
}
