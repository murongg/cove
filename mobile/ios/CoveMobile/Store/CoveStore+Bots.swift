import Foundation
import SwiftUI

extension CoveStore {
    // MARK: - Computed Bot Queries

    public var allPendingBotItems: [BotPendingItemRef] {
        bots.flatMap { bot in
            bot.pendingItems.map { BotPendingItemRef(bot: bot, item: $0) }
        }
    }

    public var totalInboxPendingCount: Int {
        pendingApprovals.count + allPendingBotItems.count
    }

    public var botsWithNeedsYouCount: Int {
        bots.filter { !$0.pendingItems.isEmpty }.count
    }

    public var runningBotCount: Int {
        bots.filter { isBotRunning($0) }.count
    }

    public var filteredBots: [BotModel] {
        switch botsFilter {
        case .all:
            return bots
        case .needsYou:
            return bots.filter { !$0.pendingItems.isEmpty }
        case .running:
            return bots.filter { isBotRunning($0) }
        }
    }

    public var availableBotRepos: [String] {
        var seen = Set<String>()
        var out: [String] = []
        for r in botRepos where !r.isEmpty {
            if seen.insert(r).inserted { out.append(r) }
        }
        for r in repos where !r.name.isEmpty {
            if seen.insert(r.name).inserted { out.append(r.name) }
        }
        return out
    }

    public func bot(id: String) -> BotModel? {
        bots.first(where: { $0.id == id })
    }

    public func botGroup(id: String) -> BotGroup? {
        botGroups.first(where: { $0.id == id })
    }

    public func goalBoard(for botID: String) -> BotGoalBoard {
        botGoals[botID] ?? BotGoalBoard()
    }

    /// Returns provider-native permission modes published by the host when available,
    /// falling back to the 4 localized standard Cove Bot permission policies.
    public func permissionOptions(for bot: BotModel) -> [BotPermissionOption] {
        let key = "\(bot.id)::\(bot.provider)"
        if let native = botModes[key], !native.isEmpty {
            return native
        }
        return [
            BotPermissionOption(id: "Ask for approval", label: l10n.t("bots.perm.ask")),
            BotPermissionOption(id: "Accept edits", label: l10n.t("bots.perm.acceptEdits")),
            BotPermissionOption(id: "Approve for me", label: l10n.t("bots.perm.approveForMe")),
            BotPermissionOption(id: "Full access", label: l10n.t("bots.perm.fullAccess"), danger: true)
        ]
    }

    public func permissionDisplayLabel(for option: BotPermissionOption) -> String {
        if !option.label.isEmpty { return option.label }
        if !option.labelKey.isEmpty {
            let localized = l10n.t(option.labelKey)
            if localized != option.labelKey { return localized }
        }
        switch option.id {
        case "Ask for approval": return l10n.t("bots.perm.ask")
        case "Accept edits": return l10n.t("bots.perm.acceptEdits")
        case "Approve for me": return l10n.t("bots.perm.approveForMe")
        case "Full access": return l10n.t("bots.perm.fullAccess")
        default: return option.id
        }
    }

    public func activePermissionDisplayLabel(for bot: BotModel) -> String {
        let options = permissionOptions(for: bot)
        if let matched = options.first(where: { $0.id.caseInsensitiveCompare(bot.permissionMode) == .orderedSame }) {
            return permissionDisplayLabel(for: matched)
        }
        return permissionDisplayLabel(for: BotPermissionOption(id: bot.permissionMode))
    }

    public func connectorStatusMessage(botID: String, kind: String, connectorID: String = "") -> String? {
        if !connectorID.isEmpty {
            let byID = botConnectorStatus["\(botID):\(connectorID)"]?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            if !byID.isEmpty { return byID }
        }
        let msg = botConnectorStatus["\(botID):\(kind)"]?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return msg.isEmpty ? nil : msg
    }

    public func queuedBotMessages(for laneKey: String) -> [BotQueuedMessage] {
        botQueues[laneKey] ?? []
    }

    public func isBotRunning(_ bot: BotModel) -> Bool {
        guard !bot.paused else { return false }
        let chatPrefix = "chat:\(bot.id):"
        if botActiveRuns.contains(where: { $0.hasPrefix(chatPrefix) || $0.hasSuffix(":\(bot.id)") }) {
            return true
        }
        if bot.workers.contains(where: { $0.status == "running" || botActiveRuns.contains("wk:\($0.id)") }) {
            return true
        }
        if bot.chats.contains(where: { ch in ch.messages.contains(where: \.streaming) }) {
            return true
        }
        if let board = botGoals[bot.id], board.goals.contains(where: { !$0.runID.isEmpty }) {
            return true
        }
        return false
    }

    public func isBotChatStreaming(botID: String, chatID: String) -> Bool {
        if botActiveRuns.contains("chat:\(botID):\(chatID)") { return true }
        return bot(id: botID)?.chats.first(where: { $0.id == chatID })?.messages.contains(where: \.streaming) == true
    }

    public func isBotWorkerStreaming(botID: String, workerID: String) -> Bool {
        if botActiveRuns.contains("wk:\(workerID)") { return true }
        return bot(id: botID)?.workers.first(where: { $0.id == workerID })?.messages.contains(where: \.streaming) == true
    }

    public func isBotGroupStreaming(groupID: String) -> Bool {
        let prefix = "grp:\(groupID):"
        if botActiveRuns.contains(where: { $0.hasPrefix(prefix) }) { return true }
        return botGroup(id: groupID)?.messages.contains(where: \.streaming) == true
    }

    // MARK: - Navigation Helpers

    public func openBot(id: String, tab: BotDetailTab = .chat, chatID: String? = nil) {
        activeWorkerRoute = nil
        activeBotRoute = .bot(id: id, initialTab: tab, initialChatID: chatID)
    }

    public func openBotGroup(id: String) {
        activeWorkerRoute = nil
        activeBotRoute = .group(id: id)
    }

    public func openBotWorker(botID: String, workerID: String, tab: BotWorkerTab = .diff) {
        let route = BotRoute.worker(botID: botID, workerID: workerID, initialTab: tab)
        if activeBotRoute != nil {
            activeWorkerRoute = route
        } else {
            activeBotRoute = route
        }
    }

    // MARK: - Snapshot & SSE Sync

    public func refreshBotsSnapshot(silent: Bool = true) async {
        guard let activeClient = client else { return }
        isBotsSyncing = true
        defer { isBotsSyncing = false }

        do {
            let snap = try await activeClient.fetchBotsSnapshot()
            let previousPendingIDs = knownPendingBotItemIDs
            let wasLoadedBefore = hasLoadedBotsSnapshotOnce
            botsSupported = true
            bots = snap.bots
            botGroups = snap.groups
            botGoals = snap.goals
            botModes = snap.modes
            botConnectorStatus = snap.connectorStatus
            botActiveRuns = snap.activeRuns
            botQueues = snap.queues
            botRepos = snap.repos
            let currentPending = allPendingBotItems
            knownPendingBotItemIDs = Set(currentPending.map(\.id))
            hasLoadedBotsSnapshotOnce = true
            if wasLoadedBefore && isLiveMode && notifyApprovals {
                for ref in currentPending where !previousPendingIDs.contains(ref.id) {
                    notifications.scheduleThreadNotification(
                        id: "cove-bot-item-\(ref.item.id)",
                        threadID: nil,
                        title: "\(ref.bot.name) · #\(ref.item.num)",
                        subtitle: l10n.t("bots.filterNeedsYou"),
                        body: ref.item.title
                    )
                }
            }
            syncLiveActivity()
        } catch CoveRemoteError.botsUnsupported {
            botsSupported = false
            bots = []
            botGroups = []
            botGoals = [:]
            botModes = [:]
            botConnectorStatus = [:]
            botActiveRuns = []
            botQueues = [:]
        } catch {
            if !silent {
                showToast(title: l10n.t("bots.toastSyncFail"), subtitle: error.localizedDescription)
            }
        }
    }

    func startBotsSSELoop(_ live: LiveCoveServeClient) {
        botsSSETask?.cancel()
        botsSSETask = Task { [weak self] in
            var backoffMs: UInt64 = 600
            while !Task.isCancelled {
                guard let self else { return }
                do {
                    let stream = live.streamBotsEvents()
                    for try await frame in stream {
                        if Task.isCancelled { break }
                        backoffMs = 600
                        if frame.event == "bots.changed" || frame.event == "bots.ready" {
                            self.scheduleBotsSSESync()
                        }
                    }
                } catch CoveRemoteError.botsUnsupported {
                    self.botsSupported = false
                    return
                } catch CoveRemoteError.unauthorized {
                    return
                } catch {
                    // Transient disconnect; back off and retry while paired.
                }
                try? await Task.sleep(for: .milliseconds(backoffMs))
                backoffMs = min(backoffMs * 2, 5000)
            }
        }
    }

    private func scheduleBotsSSESync() {
        pendingBotsSSERefresh = true
        if botsSSESyncTask != nil { return }
        botsSSESyncTask = Task { [weak self] in
            guard let self else { return }
            defer { self.botsSSESyncTask = nil }
            while !Task.isCancelled && self.pendingBotsSSERefresh {
                self.pendingBotsSSERefresh = false
                await self.refreshBotsSnapshot(silent: true)
                if self.pendingBotsSSERefresh {
                    try? await Task.sleep(for: .milliseconds(120))
                }
            }
        }
    }

    // MARK: - Bot CRUD & Settings Actions

    public func createBot(_ draft: BotCreateDraft) async {
        guard let activeClient = client else { return }
        let trimmedName = draft.name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedName.isEmpty else { return }
        var clean = draft
        clean.name = trimmedName
        do {
            let created = try await activeClient.createBot(draft: clean)
            withAnimation(CoveMotion.disclosure) {
                if !bots.contains(where: { $0.id == created.id }) {
                    bots.insert(created, at: 0)
                }
            }
            showCreateBotSheet = false
            CoveHaptics.notify(.success)
            showToast(title: l10n.t("bots.toastCreated"), subtitle: created.name)
            await refreshBotsSnapshot(silent: true)
            openBot(id: created.id)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func deleteBot(id: String) async {
        guard let activeClient = client else { return }
        let name = bot(id: id)?.name ?? id
        do {
            try await activeClient.deleteBot(id: id)
            withAnimation(CoveMotion.disclosure) {
                bots.removeAll { $0.id == id }
                if case .bot(let activeID, _, _) = activeBotRoute, activeID == id {
                    activeBotRoute = nil
                }
            }
            CoveHaptics.notify(.success)
            showToast(title: l10n.t("bots.toastDeleted"), subtitle: name)
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func toggleBotPause(id: String) async {
        guard let activeClient = client else { return }
        do {
            let paused = try await activeClient.toggleBotPause(id: id)
            if let idx = bots.firstIndex(where: { $0.id == id }) {
                bots[idx].paused = paused
            }
            CoveHaptics.selection()
            let titleKey = paused ? "bots.toastPaused" : "bots.toastResumed"
            showToast(title: l10n.t(titleKey), subtitle: bot(id: id)?.name ?? "")
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func patchBot(id: String, patch: BotPatchDraft, toastTitle: String? = nil) async {
        guard let activeClient = client else { return }
        do {
            let updated = try await activeClient.patchBot(id: id, patch: patch)
            if let idx = bots.firstIndex(where: { $0.id == id }) {
                bots[idx] = updated
            }
            CoveHaptics.notify(.success)
            if let toastTitle {
                showToast(title: toastTitle, subtitle: updated.name)
            }
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    // MARK: - Bot Chats

    public func createBotChat(botID: String, title: String = "") async -> BotChat? {
        guard let activeClient = client else { return nil }
        do {
            let created = try await activeClient.createBotChat(botID: botID, title: title)
            await refreshBotsSnapshot(silent: true)
            return created
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
            return nil
        }
    }

    public func sendBotChatMessage(botID: String, chatID: String, text: String) async {
        guard let activeClient = client else { return }
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }

        let laneKey = "chat:\(botID):\(chatID)"
        if isBotChatStreaming(botID: botID, chatID: chatID) {
            // While streaming, the host enqueues follow-ups rather than appending a transcript bubble immediately.
            botQueues[laneKey, default: []].append(
                BotQueuedMessage(
                    id: "optimistic-\(UUID().uuidString)",
                    text: trimmed,
                    sender: "Owner",
                    createdAtText: l10n.t("common.justNow")
                )
            )
        } else if let bIdx = bots.firstIndex(where: { $0.id == botID }),
                  let cIdx = bots[bIdx].chats.firstIndex(where: { $0.id == chatID }) {
            // Optimistic user turn so idle mobile chat feels instantaneous.
            bots[bIdx].chats[cIdx].messages.append(
                BotMessage(kind: "user", sender: "Owner", text: trimmed, timeText: l10n.t("common.justNow"))
            )
        }
        do {
            try await activeClient.sendBotChatMessage(botID: botID, chatID: chatID, text: trimmed)
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
            await refreshBotsSnapshot(silent: true)
        }
    }

    public func cancelBotChat(botID: String, chatID: String) async {
        guard let activeClient = client else { return }
        do {
            try await activeClient.cancelBotChat(botID: botID, chatID: chatID)
            CoveHaptics.impact(.medium)
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func resetBotChat(botID: String, chatID: String) async {
        guard let activeClient = client else { return }
        do {
            try await activeClient.resetBotChat(botID: botID, chatID: chatID)
            showToast(title: l10n.t("bots.toastChatReset"), subtitle: bot(id: botID)?.name ?? "")
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func deleteBotChat(botID: String, chatID: String) async {
        guard let activeClient = client else { return }
        do {
            try await activeClient.deleteBotChat(botID: botID, chatID: chatID)
            if let bIdx = bots.firstIndex(where: { $0.id == botID }) {
                bots[bIdx].chats.removeAll { $0.id == chatID }
            }
            showToast(title: l10n.t("bots.toastChatDeleted"), subtitle: bot(id: botID)?.name ?? "")
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    // MARK: - Bot Workers & Diff

    public func dispatchBotWorker(botID: String, chatID: String, repo: String, prompt: String) async -> BotWorker? {
        guard let activeClient = client else { return nil }
        let trimmed = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        do {
            let wk = try await activeClient.dispatchBotWorker(botID: botID, chatID: chatID, repo: repo, prompt: trimmed)
            CoveHaptics.notify(.success)
            showToast(title: l10n.t("bots.toastWorkerDispatched"), subtitle: "\(wk.repoName) · \(wk.branch)")
            await refreshBotsSnapshot(silent: true)
            return wk
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
            return nil
        }
    }

    public func loadBotWorkerDiff(botID: String, workerID: String) async {
        guard let activeClient = client else { return }
        guard !loadingWorkerDiffIDs.contains(workerID) else { return }
        loadingWorkerDiffIDs.insert(workerID)
        defer { loadingWorkerDiffIDs.remove(workerID) }
        do {
            let files = try await activeClient.fetchBotWorkerDiff(botID: botID, workerID: workerID)
            workerDiffsByID[workerID] = files
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func sendBotWorkerMessage(botID: String, workerID: String, text: String) async {
        guard let activeClient = client else { return }
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        let laneKey = "wk:\(workerID)"
        if isBotWorkerStreaming(botID: botID, workerID: workerID) {
            botQueues[laneKey, default: []].append(
                BotQueuedMessage(
                    id: "optimistic-\(UUID().uuidString)",
                    text: trimmed,
                    sender: "Owner",
                    createdAtText: l10n.t("common.justNow")
                )
            )
        }
        do {
            try await activeClient.sendBotWorkerMessage(botID: botID, workerID: workerID, text: trimmed)
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
            await refreshBotsSnapshot(silent: true)
        }
    }

    public func cancelBotWorker(botID: String, workerID: String) async {
        guard let activeClient = client else { return }
        do {
            try await activeClient.cancelBotWorker(botID: botID, workerID: workerID)
            CoveHaptics.impact(.medium)
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    // MARK: - Needs You Items, Goals, Automations, Memory, Connectors

    public func resolveBotItem(botID: String, itemID: String, decision: String) async {
        guard let activeClient = client else { return }
        let targetItem = bot(id: botID)?.items.first(where: { $0.id == itemID })
        let isDenial = BotApprovalClassifier.isDenial(
            decision: decision,
            suggestions: targetItem?.suggestions ?? []
        )
        if requireFaceIDForApprovals && targetItem?.kind == "approval" && !isDenial {
            let ok = await authenticator.authenticate(reason: l10n.t("auth.reasonApproval"))
            guard ok else { return }
        }
        // Optimistic resolution
        if let bIdx = bots.firstIndex(where: { $0.id == botID }),
           let iIdx = bots[bIdx].items.firstIndex(where: { $0.id == itemID }) {
            withAnimation(CoveMotion.spring) {
                bots[bIdx].items[iIdx].resolved = decision
                bots[bIdx].items[iIdx].status = "closed"
            }
        }
        do {
            try await activeClient.resolveBotItem(botID: botID, itemID: itemID, decision: decision)
            CoveHaptics.notify(.success)
            showToast(title: l10n.t("bots.toastItemResolved"), subtitle: decision)
            syncLiveActivity()
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
            await refreshBotsSnapshot(silent: true)
        }
    }

    public func changeBotGoal(botID: String, change: BotGoalChange, toastTitle: String? = nil) async {
        guard let activeClient = client else { return }
        do {
            try await activeClient.changeBotGoal(botID: botID, change: change)
            CoveHaptics.selection()
            if let toastTitle {
                showToast(title: toastTitle, subtitle: bot(id: botID)?.name ?? "")
            }
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func addBotAutomation(botID: String, draft: BotAutomationDraft) async {
        guard let activeClient = client else { return }
        let cleanTitle = draft.title.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanTitle.isEmpty else { return }
        do {
            _ = try await activeClient.addBotAutomation(botID: botID, draft: draft)
            CoveHaptics.notify(.success)
            showToast(title: l10n.t("bots.toastAutoCreated"), subtitle: cleanTitle)
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func deleteBotAutomation(botID: String, autoID: String) async {
        guard let activeClient = client else { return }
        do {
            try await activeClient.deleteBotAutomation(botID: botID, autoID: autoID)
            if let bIdx = bots.firstIndex(where: { $0.id == botID }) {
                bots[bIdx].automations.removeAll { $0.id == autoID }
            }
            showToast(title: l10n.t("bots.toastAutoDeleted"), subtitle: bot(id: botID)?.name ?? "")
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func toggleBotAutomation(botID: String, autoID: String) async {
        guard let activeClient = client else { return }
        do {
            let enabled = try await activeClient.toggleBotAutomation(botID: botID, autoID: autoID)
            if let bIdx = bots.firstIndex(where: { $0.id == botID }),
               let aIdx = bots[bIdx].automations.firstIndex(where: { $0.id == autoID }) {
                bots[bIdx].automations[aIdx].enabled = enabled
            }
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func runBotAutomation(botID: String, autoID: String, title: String) async {
        guard let activeClient = client else { return }
        do {
            try await activeClient.runBotAutomation(botID: botID, autoID: autoID)
            CoveHaptics.notify(.success)
            showToast(title: l10n.t("bots.toastAutoTriggered"), subtitle: title)
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func addBotMemory(botID: String, fact: String) async {
        guard let activeClient = client else { return }
        let trimmed = fact.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        do {
            _ = try await activeClient.addBotMemory(botID: botID, fact: trimmed)
            CoveHaptics.notify(.success)
            showToast(title: l10n.t("bots.toastMemorySaved"), subtitle: "MEMORY.md")
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func updateBotMemory(botID: String, memID: String, fact: String) async {
        guard let activeClient = client else { return }
        let trimmed = fact.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        do {
            try await activeClient.updateBotMemory(botID: botID, memID: memID, fact: trimmed)
            if let bIdx = bots.firstIndex(where: { $0.id == botID }),
               let mIdx = bots[bIdx].memories.firstIndex(where: { $0.id == memID }) {
                bots[bIdx].memories[mIdx].fact = trimmed
            }
            CoveHaptics.notify(.success)
            showToast(title: l10n.t("bots.toastMemorySaved"), subtitle: "MEMORY.md")
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func forgetBotMemory(botID: String, memID: String) async {
        guard let activeClient = client else { return }
        do {
            try await activeClient.forgetBotMemory(botID: botID, memID: memID)
            if let bIdx = bots.firstIndex(where: { $0.id == botID }) {
                bots[bIdx].memories.removeAll { $0.id == memID }
            }
            showToast(title: l10n.t("bots.toastMemoryForgotten"), subtitle: "MEMORY.md")
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func tidyBotMemory(botID: String) async {
        guard let activeClient = client else { return }
        do {
            try await activeClient.tidyBotMemory(botID: botID)
            CoveHaptics.notify(.success)
            showToast(title: l10n.t("bots.toastMemoryTidied"), subtitle: "MEMORY.md")
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func undoBotMemoryTidy(botID: String) async {
        guard let activeClient = client else { return }
        do {
            try await activeClient.undoBotMemoryTidy(botID: botID)
            showToast(title: l10n.t("bots.toastMemoryUndone"), subtitle: "MEMORY.md")
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func toggleBotConnector(botID: String, connector: BotConnector) async {
        guard let activeClient = client else { return }
        var updated = connector
        updated.enabled.toggle()
        do {
            try await activeClient.configureBotConnector(botID: botID, connector: updated, secret: "")
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func removeBotConnector(botID: String, kind: String, connectorID: String = "") async {
        guard let activeClient = client else { return }
        do {
            try await activeClient.removeBotConnector(botID: botID, kind: kind, connectorID: connectorID)
            CoveHaptics.selection()
            showToast(title: l10n.t("bots.toastConnectorRemoved"), subtitle: connectorID.isEmpty ? kind : connectorID)
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func allowBlockedBotSender(botID: String, messageID: String) async {
        guard let activeClient = client else { return }
        do {
            try await activeClient.allowBlockedBotSender(botID: botID, messageID: messageID)
            CoveHaptics.notify(.success)
            showToast(title: l10n.t("bots.toastSenderAllowed"), subtitle: bot(id: botID)?.name ?? "")
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func addBotAllowedUser(botID: String, name: String, userID: String, channel: String = "") async {
        guard let activeClient = client else { return }
        let cleanName = name.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanID = userID.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanName.isEmpty || !cleanID.isEmpty else { return }
        let user = BotAllowedUser(
            id: cleanID.isEmpty ? cleanName.lowercased().replacingOccurrences(of: " ", with: "-") : cleanID,
            name: cleanName.isEmpty ? cleanID : cleanName,
            role: "Member",
            source: channel.isEmpty ? "Channels" : channel,
            channel: channel.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        )
        do {
            try await activeClient.addBotAllowedUser(botID: botID, user: user)
            CoveHaptics.notify(.success)
            showToast(title: l10n.t("bots.toastCallerAdded"), subtitle: user.name)
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func keepOnlyBotOwner(botID: String) async {
        guard let activeClient = client else { return }
        do {
            try await activeClient.keepOnlyBotOwner(botID: botID)
            CoveHaptics.selection()
            showToast(title: l10n.t("bots.toastOnlyOwnerKept"), subtitle: bot(id: botID)?.name ?? "")
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func acceptCreateBotOffer(_ offer: BotCreateOffer) async {
        let draft = BotCreateDraft(
            name: offer.name,
            purpose: offer.purpose,
            avatar: offer.avatar.isEmpty ? "otter" : offer.avatar,
            templateID: offer.templateID,
            provider: offer.provider.isEmpty ? .claude : AgentProvider.from(apiID: offer.provider),
            model: offer.model,
            allowedRepos: offer.allowedRepos
        )
        await createBot(draft)
    }

    // MARK: - Multi-Bot Groups

    public func createBotGroup(name: String, memberBotIDs: [String], routingMode: String) async {
        guard let activeClient = client else { return }
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, memberBotIDs.count >= 2 else { return }
        do {
            let grp = try await activeClient.createBotGroup(name: trimmed, memberBotIDs: memberBotIDs, routingMode: routingMode)
            withAnimation(CoveMotion.disclosure) {
                if !botGroups.contains(where: { $0.id == grp.id }) {
                    botGroups.insert(grp, at: 0)
                }
            }
            showCreateGroupSheet = false
            CoveHaptics.notify(.success)
            showToast(title: l10n.t("bots.toastGroupCreated"), subtitle: grp.name)
            await refreshBotsSnapshot(silent: true)
            openBotGroup(id: grp.id)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func deleteBotGroup(id: String) async {
        guard let activeClient = client else { return }
        let name = botGroup(id: id)?.name ?? id
        do {
            try await activeClient.deleteBotGroup(id: id)
            withAnimation(CoveMotion.disclosure) {
                botGroups.removeAll { $0.id == id }
                if case .group(let activeID) = activeBotRoute, activeID == id {
                    activeBotRoute = nil
                }
            }
            showToast(title: l10n.t("bots.toastGroupDeleted"), subtitle: name)
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func sendBotGroupMessage(groupID: String, text: String) async {
        guard let activeClient = client else { return }
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        let laneKey = "grp:\(groupID)"
        if isBotGroupStreaming(groupID: groupID) {
            botQueues[laneKey, default: []].append(
                BotQueuedMessage(
                    id: "optimistic-\(UUID().uuidString)",
                    text: trimmed,
                    sender: "Owner",
                    createdAtText: l10n.t("common.justNow")
                )
            )
        } else if let idx = botGroups.firstIndex(where: { $0.id == groupID }) {
            botGroups[idx].messages.append(
                BotMessage(kind: "user", sender: "Owner", text: trimmed, timeText: l10n.t("common.justNow"))
            )
        }
        do {
            try await activeClient.sendBotGroupMessage(groupID: groupID, text: trimmed)
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
            await refreshBotsSnapshot(silent: true)
        }
    }

    public func cancelBotGroup(groupID: String) async {
        guard let activeClient = client else { return }
        do {
            try await activeClient.cancelBotGroup(groupID: groupID)
            CoveHaptics.impact(.medium)
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("bots.toastActionFail"), subtitle: error.localizedDescription)
        }
    }

    public func removeQueuedBotMessage(laneKey: String, messageID: String) async {
        guard let activeClient = client else { return }
        do {
            try await activeClient.performBotQueueAction(key: laneKey, action: "remove", messageID: messageID)
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("toast.queueActionFailed"), subtitle: error.localizedDescription)
            await refreshBotsSnapshot(silent: true)
        }
    }

    public func steerQueuedBotMessage(laneKey: String, messageID: String) async {
        guard let activeClient = client else { return }
        do {
            try await activeClient.performBotQueueAction(key: laneKey, action: "steer", messageID: messageID)
            CoveHaptics.impact(.medium)
            await refreshBotsSnapshot(silent: true)
        } catch {
            showToast(title: l10n.t("toast.queueActionFailed"), subtitle: error.localizedDescription)
            await refreshBotsSnapshot(silent: true)
        }
    }
}
