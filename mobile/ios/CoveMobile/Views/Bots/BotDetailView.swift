import SwiftUI

/// Bot Detail Workspace: sticky header + 3-segment switcher (`Chat | Work | Config`).
public struct BotDetailView: View {
    @Bindable var store: CoveStore
    public let botID: String

    @Environment(\.dismiss) private var dismiss
    @Environment(\.covePalette) private var pal
    @Environment(\.coveL10n) private var l10n

    @State private var activeTab: BotDetailTab
    @State private var activeChatID: String
    @State private var configSection: BotConfigSection = .connectors
    @State private var memoryFileTab: BotMemoryFileTab = .memory
    @State private var expandedWorklogIDs: Set<String> = []
    @State private var draftText: String = ""
    @State private var soulDraft: String = ""
    @State private var heartbeatDraft: String = ""
    @State private var showDispatchWorkerSheet = false
    @State private var showNewGoalSheet = false
    @State private var showAddMemorySheet = false
    @State private var confirmDeleteBot = false

    public init(store: CoveStore, botID: String, initialTab: BotDetailTab = .chat, initialChatID: String? = nil) {
        self.store = store
        self.botID = botID
        _activeTab = State(initialValue: initialTab)
        _activeChatID = State(initialValue: initialChatID ?? store.bot(id: botID)?.chats.first?.id ?? "")
    }

    private var bot: BotModel? {
        store.bot(id: botID)
    }

    public var body: some View {
        Group {
            if let bot {
                VStack(spacing: 0) {
                    headerBar(bot)

                    switch activeTab {
                    case .chat:
                        chatBody(bot)
                    case .work:
                        workBody(bot)
                    case .config:
                        configBody(bot)
                    }
                }
                .background(activeTab == .chat ? pal.background.ignoresSafeArea() : pal.stage.ignoresSafeArea())
                .onAppear {
                    if activeChatID.isEmpty, let first = bot.chats.first?.id {
                        activeChatID = first
                    }
                    soulDraft = bot.soul
                    heartbeatDraft = bot.heartbeat
                }
                .onChange(of: bot.soul) { _, newVal in
                    if soulDraft.isEmpty { soulDraft = newVal }
                }
                .onChange(of: bot.heartbeat) { _, newVal in
                    if heartbeatDraft.isEmpty { heartbeatDraft = newVal }
                }
                .sheet(isPresented: $showDispatchWorkerSheet) {
                    DispatchWorkerSheet(store: store, bot: bot, chatID: currentChat(for: bot)?.id ?? "")
                        .presentationDetents([.medium, .large])
                        .presentationDragIndicator(.visible)
                        .presentationCornerRadius(28)
                }
                .sheet(isPresented: $showNewGoalSheet) {
                    NewBotGoalSheet(store: store, bot: bot)
                        .presentationDetents([.medium])
                        .presentationDragIndicator(.visible)
                        .presentationCornerRadius(28)
                }
                .sheet(isPresented: $showAddMemorySheet) {
                    AddBotMemorySheet(store: store, bot: bot)
                        .presentationDetents([.medium])
                        .presentationDragIndicator(.visible)
                        .presentationCornerRadius(28)
                }
                .alert(l10n.tf("bots.deleteConfirmTitle", ["name": bot.name]), isPresented: $confirmDeleteBot) {
                    Button(l10n.t("common.cancel"), role: .cancel) {}
                    Button(l10n.t("bots.deleteBot"), role: .destructive) {
                        Task { await store.deleteBot(id: bot.id) }
                    }
                } message: {
                    Text(l10n.t("bots.deleteConfirmDesc"))
                }
                .navigationDestination(item: $store.activeWorkerRoute) { route in
                    if case let .worker(bID, wID, tab) = route {
                        BotWorkerDetailView(store: store, botID: bID, workerID: wID, initialTab: tab)
                    }
                }
            } else {
                ContentUnavailableView(l10n.t("bots.notFound"), systemImage: "cpu")
            }
        }
        .enableNativePopGesture()
        .toolbar(.hidden, for: .navigationBar)
    }

    private func currentChat(for bot: BotModel) -> BotChat? {
        bot.chats.first(where: { $0.id == activeChatID }) ?? bot.chats.first
    }

    // MARK: - Header

    private func headerBar(_ bot: BotModel) -> some View {
        let running = store.isBotRunning(bot)
        let pendingCount = bot.pendingItems.count
        let workCount = pendingCount + bot.workers.count
        let dotColor: Color = bot.paused ? pal.borderStrong : (pendingCount > 0 ? pal.warning : (running ? pal.success : pal.borderStrong))
        let statusText = bot.paused ? l10n.t("bots.statusPaused") : (running ? l10n.t("bots.statusRunning") : l10n.t("bots.statusIdle"))

        return VStack(spacing: 10) {
            HStack(spacing: 8) {
                Button {
                    dismiss()
                } label: {
                    Image(systemName: "chevron.left")
                        .font(.system(size: 18, weight: .semibold))
                        .foregroundStyle(pal.text)
                        .frame(width: 34, height: 34)
                }
                .buttonStyle(CovePressButtonStyle(pressedScale: 0.92))
                .accessibilityLabel(l10n.t("detail.back"))

                BotMascotAvatarView(avatarSpec: bot.avatar, size: 34, paused: bot.paused)

                VStack(alignment: .leading, spacing: 1.5) {
                    Text(bot.name)
                        .font(.system(size: 15, weight: .semibold))
                        .foregroundStyle(pal.text)
                        .lineLimit(1)
                    HStack(spacing: 5) {
                        Circle().fill(dotColor).frame(width: 6, height: 6)
                        let modelSuffix = bot.model.isEmpty ? "" : " \(bot.model)"
                        Text("\(bot.providerEnum.displayName)\(modelSuffix) · \(statusText)")
                            .font(.system(size: 11, design: .monospaced))
                            .foregroundStyle(pal.textMuted)
                            .lineLimit(1)
                    }
                }

                Spacer(minLength: 4)

                Button {
                    Task { await store.toggleBotPause(id: bot.id) }
                } label: {
                    Image(systemName: bot.paused ? "play.fill" : "pause.fill")
                        .font(.system(size: 13, weight: .semibold))
                        .foregroundStyle(pal.text)
                        .frame(width: 34, height: 34)
                        .background(
                            RoundedRectangle(cornerRadius: 10, style: .continuous)
                                .fill(pal.surface)
                                .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
                        )
                }
                .buttonStyle(CovePressButtonStyle(pressedScale: 0.94))
                .accessibilityLabel(l10n.t(bot.paused ? "bots.resume" : "bots.pause"))
            }

            CoveSegmented(
                options: BotDetailTab.allCases,
                selection: $activeTab
            ) { tab in
                switch tab {
                case .chat: l10n.t("bots.tabChat")
                case .work: workCount > 0 ? l10n.tf("bots.tabWorkCount", ["count": "\(workCount)"]) : l10n.t("bots.tabWork")
                case .config: l10n.t("bots.tabConfig")
                }
            }
        }
        .padding(.horizontal, 14)
        .padding(.top, 6)
        .padding(.bottom, 10)
        .background(pal.background)
        .overlay(alignment: .bottom) {
            Rectangle().fill(pal.borderSubtle).frame(height: 1)
        }
    }

    // MARK: - Tab 1: Chat (Multi-Channel Lanes)

    private func chatBody(_ bot: BotModel) -> some View {
        let chat = currentChat(for: bot)
        let chatID = chat?.id ?? ""
        let isStreaming = store.isBotChatStreaming(botID: bot.id, chatID: chatID)

        return VStack(spacing: 0) {
            // Horizontal channel lane strip
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    ForEach(bot.chats) { lane in
                        let selected = lane.id == chatID
                        Button {
                            activeChatID = lane.id
                        } label: {
                            Text(lane.title)
                                .font(.system(size: 11.5, weight: selected ? .semibold : .medium))
                                .foregroundStyle(selected ? pal.primaryText : pal.textSecondary)
                                .padding(.horizontal, 11)
                                .frame(height: 28)
                                .background(
                                    Capsule()
                                        .fill(selected ? pal.primaryBg : pal.surface)
                                        .overlay(Capsule().strokeBorder(selected ? Color.clear : pal.border, lineWidth: 1))
                                )
                        }
                        .buttonStyle(.plain)
                    }

                    Button {
                        Task {
                            if let created = await store.createBotChat(botID: bot.id) {
                                activeChatID = created.id
                            }
                        }
                    } label: {
                        Text("+ \(l10n.t("bots.newChat"))")
                            .font(.system(size: 11.5, weight: .medium))
                            .foregroundStyle(pal.textSecondary)
                            .padding(.horizontal, 10)
                            .frame(height: 28)
                            .background(
                                Capsule()
                                    .fill(pal.surface)
                                    .overlay(Capsule().strokeBorder(pal.border, style: StrokeStyle(lineWidth: 1, dash: [4, 3])))
                            )
                    }
                    .buttonStyle(.plain)
                }
                .padding(.horizontal, 14)
                .padding(.vertical, 8)
            }
            .background(pal.stage)
            .overlay(alignment: .bottom) {
                Rectangle().fill(pal.borderSubtle).frame(height: 1)
            }

            // Messages stream
            ScrollViewReader { proxy in
                ScrollView(showsIndicators: false) {
                    VStack(alignment: .leading, spacing: 14) {
                        if let chat, !chat.channelLabel.isEmpty {
                            HStack(spacing: 8) {
                                Text(chat.channelLabel)
                                    .font(.system(size: 11.5))
                                    .foregroundStyle(pal.textSecondary)
                                    .lineLimit(2)
                                Spacer()
                                Text(l10n.t("bots.authorized"))
                                    .font(.system(size: 10, weight: .semibold))
                                    .foregroundStyle(pal.success)
                                    .padding(.horizontal, 7)
                                    .padding(.vertical, 3)
                                    .background(Capsule().fill(pal.successBg))
                            }
                            .padding(.horizontal, 11)
                            .padding(.vertical, 8)
                            .background(
                                RoundedRectangle(cornerRadius: 11, style: .continuous)
                                    .fill(pal.surfaceMuted)
                                    .overlay(RoundedRectangle(cornerRadius: 11, style: .continuous).strokeBorder(pal.borderSubtle, lineWidth: 1))
                            )
                        }

                        if let chat, !chat.messages.isEmpty {
                            ForEach(chat.messages) { msg in
                                botMessageRow(msg, bot: bot)
                            }
                        } else {
                            VStack(spacing: 8) {
                                BotMascotAvatarView(avatarSpec: bot.avatar, size: 52, paused: bot.paused)
                                Text(bot.name)
                                    .font(.system(size: 16, weight: .semibold))
                                    .foregroundStyle(pal.text)
                                if !bot.purpose.isEmpty {
                                    Text(bot.purpose)
                                        .font(.system(size: 13))
                                        .foregroundStyle(pal.textSecondary)
                                        .multilineTextAlignment(.center)
                                }
                            }
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 44)
                            .padding(.horizontal, 20)
                        }

                        Color.clear.frame(height: 12).id("bot-chat-bottom")
                    }
                    .padding(.horizontal, 14)
                    .padding(.top, 14)
                }
                .background(pal.background)
                .onChange(of: chat?.messages.count ?? 0) { _, _ in
                    withAnimation(CoveMotion.panel) {
                        proxy.scrollTo("bot-chat-bottom", anchor: .bottom)
                    }
                }
            }

            // Composer
            botComposer(bot: bot, chatID: chatID, isStreaming: isStreaming)
        }
    }

    @ViewBuilder
    private func botMessageRow(_ msg: BotMessage, bot: BotModel) -> some View {
        if msg.kind == "user" {
            VStack(alignment: .trailing, spacing: 3) {
                if !msg.sender.isEmpty && msg.sender != "Owner" {
                    Text("\(msg.sender)\(msg.timeText.isEmpty ? "" : " · \(msg.timeText)")")
                        .font(.system(size: 10.5))
                        .foregroundStyle(pal.textMuted)
                }
                Text(msg.text)
                    .font(.system(size: 14))
                    .foregroundStyle(pal.text)
                    .padding(.horizontal, 13)
                    .padding(.vertical, 10)
                    .background(
                        RoundedRectangle(cornerRadius: 18, style: .continuous)
                            .fill(pal.surfaceMuted)
                            .overlay(RoundedRectangle(cornerRadius: 18, style: .continuous).strokeBorder(pal.borderSubtle, lineWidth: 1))
                    )
            }
            .frame(maxWidth: .infinity, alignment: .trailing)
        } else {
            VStack(alignment: .leading, spacing: 8) {
                HStack(spacing: 7) {
                    BotMascotAvatarView(avatarSpec: bot.avatar, size: 22)
                    Text(bot.name)
                        .font(.system(size: 12, weight: .semibold))
                        .foregroundStyle(pal.text)
                    if !msg.timeText.isEmpty {
                        Text(msg.timeText)
                            .font(.system(size: 10.5, design: .monospaced))
                            .foregroundStyle(pal.textMuted)
                    }
                }

                // Collapsible Thinking & Tool Call Worklog
                if !msg.thinking.isEmpty || !msg.toolCalls.isEmpty {
                    let expanded = expandedWorklogIDs.contains(msg.id)
                    Button {
                        withAnimation(CoveMotion.spring) {
                            if expanded { expandedWorklogIDs.remove(msg.id) }
                            else { expandedWorklogIDs.insert(msg.id) }
                        }
                    } label: {
                        HStack(spacing: 5) {
                            Image(systemName: expanded ? "chevron.down" : "chevron.right")
                                .font(.system(size: 10, weight: .semibold))
                            let dur = msg.durationLabel.isEmpty ? "" : "\(msg.durationLabel) · "
                            Text("\(dur)\(l10n.tf("bots.toolSteps", ["count": "\(msg.toolCalls.count)"]))")
                                .font(.system(size: 11.5, weight: .medium))
                        }
                        .foregroundStyle(pal.textSecondary)
                        .padding(.horizontal, 9)
                        .padding(.vertical, 5)
                        .background(RoundedRectangle(cornerRadius: 9, style: .continuous).fill(pal.surfaceMuted))
                    }
                    .buttonStyle(.plain)

                    if expanded {
                        VStack(alignment: .leading, spacing: 6) {
                            if !msg.thinking.isEmpty {
                                Text(msg.thinking)
                                    .font(.system(size: 12))
                                    .foregroundStyle(pal.textMuted)
                            }
                            ForEach(msg.toolCalls) { tc in
                                HStack(spacing: 7) {
                                    Image(systemName: tc.done ? "checkmark" : "ellipsis")
                                        .font(.system(size: 10, weight: .bold))
                                        .foregroundStyle(tc.done ? pal.success : pal.textMuted)
                                    VStack(alignment: .leading, spacing: 1) {
                                        Text(tc.label)
                                            .font(.system(size: 11.5, weight: .semibold))
                                            .foregroundStyle(pal.text)
                                        if !tc.command.isEmpty {
                                            Text(tc.command)
                                                .font(.system(size: 10.5, design: .monospaced))
                                                .foregroundStyle(pal.textSecondary)
                                                .lineLimit(1)
                                        }
                                    }
                                }
                                .padding(.horizontal, 9)
                                .padding(.vertical, 6)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .background(
                                    RoundedRectangle(cornerRadius: 9, style: .continuous)
                                        .fill(pal.surface)
                                        .overlay(RoundedRectangle(cornerRadius: 9, style: .continuous).strokeBorder(pal.borderSubtle, lineWidth: 1))
                                )
                            }
                        }
                        .padding(.leading, 10)
                        .overlay(alignment: .leading) {
                            Rectangle().fill(pal.borderStrong).frame(width: 2)
                        }
                    }
                }

                if msg.streaming && msg.text.isEmpty {
                    HStack(spacing: 6) {
                        CoveSpinner(size: 12, lineWidth: 1.6)
                        Text(l10n.t("detail.working"))
                            .font(.system(size: 12.5))
                            .foregroundStyle(pal.textMuted)
                    }
                } else if !msg.text.isEmpty {
                    CoveMarkdownView(msg.text, baseFontSize: 14)
                }

                // Linked Worker inline card
                if !msg.workerRef.isEmpty, let worker = bot.workers.first(where: { $0.id == msg.workerRef }) {
                    workerCard(worker, bot: bot)
                }

                // Linked Needs You inline card
                if !msg.itemRef.isEmpty, let item = bot.items.first(where: { $0.id == msg.itemRef }) {
                    if item.isPendingNeedsYou {
                        BotNeedsYouCard(bot: bot, item: item, showBotHeader: false) { choice in
                            Task { await store.resolveBotItem(botID: bot.id, itemID: item.id, decision: choice) }
                        }
                    } else if !item.resolved.isEmpty {
                        HStack(spacing: 6) {
                            Text("✓ #\(item.num)")
                                .font(.system(size: 11, weight: .semibold))
                                .foregroundStyle(pal.success)
                                .padding(.horizontal, 7)
                                .padding(.vertical, 3)
                                .background(Capsule().fill(pal.successBg))
                            Text(item.resolved)
                                .font(.system(size: 12))
                                .foregroundStyle(pal.textSecondary)
                            Spacer()
                        }
                        .padding(.horizontal, 11)
                        .padding(.vertical, 8)
                        .background(
                            RoundedRectangle(cornerRadius: 12, style: .continuous)
                                .fill(pal.surfaceMuted)
                        )
                    }
                }
            }
        }
    }

    private func botComposer(bot: BotModel, chatID: String, isStreaming: Bool) -> some View {
        VStack(spacing: 6) {
            TextField(l10n.tf("bots.composerPlaceholder", ["name": bot.name]), text: $draftText, axis: .vertical)
                .font(.system(size: 14))
                .foregroundStyle(pal.text)
                .lineLimit(1...4)
                .padding(.horizontal, 4)

            HStack(spacing: 6) {
                Button {
                    showDispatchWorkerSheet = true
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: "arrow.triangle.branch")
                            .font(.system(size: 11, weight: .semibold))
                        Text(l10n.t("bots.dispatchWorker"))
                            .font(.system(size: 11, weight: .medium))
                    }
                    .foregroundStyle(pal.textSecondary)
                    .padding(.horizontal, 8.5)
                    .frame(height: 26)
                    .background(RoundedRectangle(cornerRadius: 8, style: .continuous).fill(pal.surfaceMuted))
                }
                .buttonStyle(.plain)

                Button {
                    activeTab = .config
                    configSection = .security
                } label: {
                    Text(bot.permissionMode)
                        .font(.system(size: 11, weight: .medium))
                        .foregroundStyle(pal.textSecondary)
                        .lineLimit(1)
                        .padding(.horizontal, 8.5)
                        .frame(height: 26)
                        .background(RoundedRectangle(cornerRadius: 8, style: .continuous).fill(pal.surfaceMuted))
                }
                .buttonStyle(.plain)

                Spacer()

                if isStreaming {
                    Button {
                        Task { await store.cancelBotChat(botID: bot.id, chatID: chatID) }
                    } label: {
                        Image(systemName: "stop.fill")
                            .font(.system(size: 11, weight: .bold))
                            .foregroundStyle(.white)
                            .frame(width: 30, height: 30)
                            .background(Circle().fill(pal.danger))
                    }
                    .buttonStyle(.plain)
                } else {
                    let canSend = !draftText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !chatID.isEmpty
                    Button {
                        let text = draftText
                        draftText = ""
                        Task { await store.sendBotChatMessage(botID: bot.id, chatID: chatID, text: text) }
                    } label: {
                        Image(systemName: "arrow.up")
                            .font(.system(size: 13, weight: .bold))
                            .foregroundStyle(pal.primaryText)
                            .frame(width: 30, height: 30)
                            .background(Circle().fill(pal.primaryBg.opacity(canSend ? 1 : 0.35)))
                    }
                    .disabled(!canSend)
                    .buttonStyle(.plain)
                }
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 9)
        .background(
            RoundedRectangle(cornerRadius: 20, style: .continuous)
                .fill(pal.surface)
                .overlay(RoundedRectangle(cornerRadius: 20, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
                .shadow(color: .black.opacity(pal.isDark ? 0.22 : 0.05), radius: 8, y: 3)
        )
        .padding(.horizontal, 12)
        .padding(.vertical, 9)
        .background(pal.background)
        .overlay(alignment: .top) {
            Rectangle().fill(pal.borderSubtle).frame(height: 1)
        }
    }

    // MARK: - Tab 2: Work Hub (Needs You, Workers, Goals, Automations, Activity)

    private func workBody(_ bot: BotModel) -> some View {
        let pending = bot.pendingItems
        let board = store.goalBoard(for: bot.id)
        let pct = min(1.0, Double(board.used) / Double(max(board.limit, 1)))

        return ScrollView(showsIndicators: false) {
            VStack(alignment: .leading, spacing: 14) {
                // Needs You
                sectionHeader(l10n.tf("bots.needsYouCount", ["count": "\(pending.count)"]))
                if pending.isEmpty {
                    insetEmpty(l10n.t("bots.noNeedsYou"))
                } else {
                    ForEach(pending) { item in
                        BotNeedsYouCard(bot: bot, item: item, showBotHeader: false) { choice in
                            Task { await store.resolveBotItem(botID: bot.id, itemID: item.id, decision: choice) }
                        }
                    }
                }

                // Isolated Worktree Workers
                HStack {
                    sectionHeader(l10n.tf("bots.workersCount", ["count": "\(bot.workers.count)"]))
                    Spacer()
                    Button("+ \(l10n.t("bots.dispatchWorker"))") {
                        showDispatchWorkerSheet = true
                    }
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(pal.textSecondary)
                }
                if bot.workers.isEmpty {
                    insetEmpty(l10n.t("bots.noWorkers"))
                } else {
                    ForEach(bot.workers) { worker in
                        workerCard(worker, bot: bot)
                    }
                }

                // Autonomous Goals Board
                HStack {
                    sectionHeader(l10n.t("bots.goalsTitle"))
                    Spacer()
                    Button("+ \(l10n.t("bots.newGoal"))") {
                        showNewGoalSheet = true
                    }
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(pal.textSecondary)
                }

                VStack(alignment: .leading, spacing: 10) {
                    HStack {
                        Text(goalModeLabel(board.mode))
                            .font(.system(size: 12.5, weight: .semibold))
                            .foregroundStyle(pal.text)
                        Spacer()
                        Text(l10n.tf("bots.goalsBudget", ["used": "\(board.used)", "limit": "\(board.limit)"]))
                            .font(.system(size: 11, design: .monospaced))
                            .foregroundStyle(pal.textMuted)
                    }
                    GeometryReader { geo in
                        ZStack(alignment: .leading) {
                            Capsule().fill(pal.surfaceMuted)
                            Capsule().fill(pal.primaryBg).frame(width: geo.size.width * pct)
                        }
                    }
                    .frame(height: 5)

                    HStack(spacing: 6) {
                        ForEach(["passive", "suggest", "auto"], id: \.self) { mode in
                            let selected = board.mode == mode
                            Button {
                                Task {
                                    await store.changeBotGoal(
                                        botID: bot.id,
                                        change: BotGoalChange(action: "settings", mode: mode, limit: max(1, board.limit))
                                    )
                                }
                            } label: {
                                Text(goalModeLabel(mode))
                                    .font(.system(size: 11.5, weight: selected ? .semibold : .medium))
                                    .foregroundStyle(selected ? pal.primaryText : pal.textSecondary)
                                    .frame(maxWidth: .infinity)
                                    .frame(height: 30)
                                    .background(
                                        Capsule()
                                            .fill(selected ? pal.primaryBg : pal.surfaceMuted)
                                    )
                            }
                            .buttonStyle(.plain)
                        }
                    }
                }
                .padding(13)
                .background(surfaceCard)

                ForEach(board.goals) { goal in
                    VStack(alignment: .leading, spacing: 8) {
                        HStack(alignment: .top, spacing: 8) {
                            Text(goal.objective)
                                .font(.system(size: 13.5, weight: .semibold))
                                .foregroundStyle(pal.text)
                            Spacer()
                            Text(goalStatusLabel(goal))
                                .font(.system(size: 10.5, weight: .semibold))
                                .foregroundStyle(goal.status == "paused" ? pal.textMuted : pal.success)
                                .padding(.horizontal, 8)
                                .padding(.vertical, 3)
                                .background(Capsule().fill(goal.status == "paused" ? pal.surfaceMuted : pal.successBg))
                        }
                        if let latest = goal.journal.last, !latest.progress.isEmpty {
                            Text(latest.progress)
                                .font(.system(size: 12))
                                .foregroundStyle(pal.textSecondary)
                                .padding(9)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .background(RoundedRectangle(cornerRadius: 10, style: .continuous).fill(pal.surfaceMuted))
                        }
                        HStack {
                            Spacer()
                            Button(l10n.t(goal.status == "paused" ? "bots.resume" : "bots.pause")) {
                                let act = goal.status == "paused" ? "resume" : "pause"
                                Task { await store.changeBotGoal(botID: bot.id, change: BotGoalChange(action: act, id: goal.id)) }
                            }
                            .font(.system(size: 11.5, weight: .semibold))
                            .foregroundStyle(pal.text)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 5)
                            .background(
                                RoundedRectangle(cornerRadius: 8, style: .continuous)
                                    .fill(pal.surface)
                                    .overlay(RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
                            )
                            .buttonStyle(.plain)
                        }
                    }
                    .padding(13)
                    .background(surfaceCard)
                }

                // Automations
                sectionHeader(l10n.tf("bots.automationsCount", ["count": "\(bot.automations.count)"]))
                if bot.automations.isEmpty {
                    insetEmpty(l10n.t("bots.noAutomations"))
                } else {
                    VStack(spacing: 0) {
                        ForEach(Array(bot.automations.enumerated()), id: \.element.id) { idx, auto in
                            HStack(spacing: 10) {
                                VStack(alignment: .leading, spacing: 3) {
                                    HStack(spacing: 5) {
                                        Text(auto.trigger)
                                            .font(.system(size: 10, weight: .semibold))
                                            .foregroundStyle(pal.textSecondary)
                                            .padding(.horizontal, 6)
                                            .padding(.vertical, 2)
                                            .background(Capsule().fill(pal.surfaceMuted))
                                        Text(auto.title)
                                            .font(.system(size: 13, weight: .semibold))
                                            .foregroundStyle(pal.text)
                                            .lineLimit(1)
                                    }
                                    Text(auto.lastRun.isEmpty ? auto.schedule : "\(auto.schedule) · \(auto.lastRun)")
                                        .font(.system(size: 11, design: .monospaced))
                                        .foregroundStyle(pal.textMuted)
                                        .lineLimit(1)
                                }
                                Spacer(minLength: 4)
                                Button(l10n.t("bots.runNow")) {
                                    Task { await store.runBotAutomation(botID: bot.id, autoID: auto.id, title: auto.title) }
                                }
                                .font(.system(size: 11, weight: .semibold))
                                .foregroundStyle(pal.text)
                                .padding(.horizontal, 8)
                                .padding(.vertical, 5)
                                .background(
                                    RoundedRectangle(cornerRadius: 8, style: .continuous)
                                        .fill(pal.surface)
                                        .overlay(RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
                                )
                                .buttonStyle(.plain)

                                Toggle("", isOn: Binding(
                                    get: { auto.enabled },
                                    set: { _ in Task { await store.toggleBotAutomation(botID: bot.id, autoID: auto.id) } }
                                ))
                                .labelsHidden()
                                .tint(pal.primaryBg)
                            }
                            .padding(.horizontal, 14)
                            .padding(.vertical, 11)

                            if idx < bot.automations.count - 1 {
                                Rectangle().fill(pal.borderSubtle).frame(height: 1).padding(.horizontal, 14)
                            }
                        }
                    }
                    .background(surfaceCard)
                }

                // Recent Activity
                if !bot.activity.isEmpty {
                    sectionHeader(l10n.t("bots.activityTitle"))
                    VStack(alignment: .leading, spacing: 10) {
                        ForEach(bot.activity.prefix(8)) { entry in
                            VStack(alignment: .leading, spacing: 2) {
                                HStack(spacing: 6) {
                                    Circle()
                                        .fill(entry.status == "warn" ? pal.warning : (entry.status == "error" ? pal.danger : pal.success))
                                        .frame(width: 6, height: 6)
                                    Text(entry.trigger)
                                        .font(.system(size: 12, weight: .semibold))
                                        .foregroundStyle(pal.text)
                                    Spacer()
                                    Text(entry.timeText)
                                        .font(.system(size: 10.5, design: .monospaced))
                                        .foregroundStyle(pal.textMuted)
                                }
                                Text(entry.summary)
                                    .font(.system(size: 11.5))
                                    .foregroundStyle(pal.textSecondary)
                                    .padding(.leading, 12)
                            }
                        }
                    }
                    .padding(13)
                    .background(surfaceCard)
                }
            }
            .padding(.horizontal, 16)
            .padding(.top, 14)
            .padding(.bottom, 36)
        }
    }

    private func workerCard(_ worker: BotWorker, bot: BotModel) -> some View {
        Button {
            store.openBotWorker(botID: bot.id, workerID: worker.id, tab: .diff)
        } label: {
            VStack(alignment: .leading, spacing: 7) {
                HStack {
                    HStack(spacing: 5) {
                        Image(systemName: "arrow.triangle.branch")
                            .font(.system(size: 11))
                        Text("\(worker.repoName) · \(worker.branch)")
                            .font(.system(size: 11, design: .monospaced))
                            .lineLimit(1)
                    }
                    .foregroundStyle(pal.textSecondary)
                    Spacer()
                    let isReady = worker.status == "ready"
                    Text(isReady ? l10n.t("status.ready") : l10n.t("status.running"))
                        .font(.system(size: 10.5, weight: .semibold))
                        .foregroundStyle(isReady ? pal.success : pal.textSecondary)
                        .padding(.horizontal, 7.5)
                        .padding(.vertical, 3)
                        .background(Capsule().fill(isReady ? pal.successBg : pal.surfaceMuted))
                }

                Text(worker.title)
                    .font(.system(size: 13, weight: .semibold))
                    .foregroundStyle(pal.text)
                    .multilineTextAlignment(.leading)

                if !worker.summary.isEmpty {
                    Text(worker.summary)
                        .font(.system(size: 12))
                        .foregroundStyle(pal.textSecondary)
                        .lineLimit(2)
                        .multilineTextAlignment(.leading)
                }

                HStack {
                    CoveDiffSquares(added: worker.added, deleted: worker.removed)
                    HStack(spacing: 4) {
                        Text("+\(worker.added)").foregroundStyle(pal.success)
                        Text("-\(worker.removed)").foregroundStyle(pal.danger)
                    }
                    .font(.system(size: 11, weight: .semibold, design: .monospaced))
                    if worker.filesCount > 0 {
                        Text(l10n.tf("diff.filesCount", ["count": "\(worker.filesCount)"]))
                            .font(.system(size: 11))
                            .foregroundStyle(pal.textMuted)
                    }
                    Spacer()
                    Text(l10n.t("detail.reviewDiff"))
                        .font(.system(size: 11.5, weight: .semibold))
                        .foregroundStyle(pal.text)
                }
                .padding(.top, 2)
            }
            .padding(12)
            .background(surfaceCard)
        }
        .buttonStyle(.plain)
    }

    // MARK: - Tab 3: Config (Connectors, Memory/SOUL, Security)

    private func configBody(_ bot: BotModel) -> some View {
        VStack(spacing: 0) {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    ForEach(BotConfigSection.allCases) { sec in
                        let selected = configSection == sec
                        Button {
                            configSection = sec
                        } label: {
                            Text(configSectionLabel(sec, bot: bot))
                                .font(.system(size: 11.5, weight: selected ? .semibold : .medium))
                                .foregroundStyle(selected ? pal.primaryText : pal.textSecondary)
                                .padding(.horizontal, 12)
                                .frame(height: 28)
                                .background(
                                    Capsule()
                                        .fill(selected ? pal.primaryBg : pal.surface)
                                        .overlay(Capsule().strokeBorder(selected ? Color.clear : pal.border, lineWidth: 1))
                                )
                        }
                        .buttonStyle(.plain)
                    }
                }
                .padding(.horizontal, 14)
                .padding(.vertical, 8)
            }
            .background(pal.stage)
            .overlay(alignment: .bottom) {
                Rectangle().fill(pal.borderSubtle).frame(height: 1)
            }

            ScrollView(showsIndicators: false) {
                VStack(alignment: .leading, spacing: 14) {
                    switch configSection {
                    case .connectors:
                        connectorsConfig(bot)
                    case .memory:
                        memoryConfig(bot)
                    case .security:
                        securityConfig(bot)
                    }
                }
                .padding(.horizontal, 16)
                .padding(.top, 14)
                .padding(.bottom, 36)
            }
        }
    }

    @ViewBuilder
    private func connectorsConfig(_ bot: BotModel) -> some View {
        sectionHeader(l10n.tf("bots.connectorsCount", ["count": "\(bot.connectors.count)"]))
        if bot.connectors.isEmpty {
            insetEmpty(l10n.t("bots.noConnectors"))
        } else {
            VStack(spacing: 0) {
                ForEach(Array(bot.connectors.enumerated()), id: \.element.id) { idx, conn in
                    HStack(spacing: 11) {
                        Text(conn.shortMonogram)
                            .font(.system(size: 12, weight: .bold, design: .monospaced))
                            .foregroundStyle(pal.text)
                            .frame(width: 34, height: 34)
                            .background(
                                RoundedRectangle(cornerRadius: 10, style: .continuous)
                                    .fill(pal.surfaceMuted)
                                    .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(pal.borderSubtle, lineWidth: 1))
                            )
                        VStack(alignment: .leading, spacing: 2) {
                            Text(conn.displayName)
                                .font(.system(size: 13.5, weight: .semibold))
                                .foregroundStyle(pal.text)
                            if !conn.target.isEmpty {
                                Text(conn.target)
                                    .font(.system(size: 11, design: .monospaced))
                                    .foregroundStyle(pal.textMuted)
                                    .lineLimit(1)
                            }
                        }
                        Spacer()
                        Toggle("", isOn: Binding(
                            get: { conn.enabled },
                            set: { _ in Task { await store.toggleBotConnector(botID: bot.id, connector: conn) } }
                        ))
                        .labelsHidden()
                        .tint(pal.primaryBg)
                    }
                    .padding(.horizontal, 14)
                    .padding(.vertical, 11)

                    if idx < bot.connectors.count - 1 {
                        Rectangle().fill(pal.borderSubtle).frame(height: 1).padding(.horizontal, 14)
                    }
                }
            }
            .background(surfaceCard)
        }
        insetEmpty(l10n.t("bots.keychainHint"))
    }

    @ViewBuilder
    private func memoryConfig(_ bot: BotModel) -> some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 6) {
                ForEach(BotMemoryFileTab.allCases) { tab in
                    let selected = memoryFileTab == tab
                    Button {
                        memoryFileTab = tab
                    } label: {
                        Text(tab == .memory ? "MEMORY.md (\(bot.memories.count))" : tab.fileName)
                            .font(.system(size: 11.5, weight: selected ? .semibold : .medium, design: .monospaced))
                            .foregroundStyle(selected ? pal.primaryText : pal.textSecondary)
                            .padding(.horizontal, 10)
                            .frame(height: 28)
                            .background(
                                Capsule()
                                    .fill(selected ? pal.primaryBg : pal.surface)
                                    .overlay(Capsule().strokeBorder(selected ? Color.clear : pal.border, lineWidth: 1))
                            )
                    }
                    .buttonStyle(.plain)
                }
            }
        }

        if memoryFileTab == .memory {
            if bot.memories.isEmpty {
                insetEmpty(l10n.t("bots.noMemories"))
            } else {
                VStack(spacing: 0) {
                    ForEach(Array(bot.memories.enumerated()), id: \.element.id) { idx, entry in
                        HStack(alignment: .top, spacing: 10) {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(entry.date)
                                    .font(.system(size: 10.5, design: .monospaced))
                                    .foregroundStyle(pal.textMuted)
                                Text(entry.fact)
                                    .font(.system(size: 12.5))
                                    .foregroundStyle(pal.text)
                            }
                            Spacer()
                            Button(l10n.t("bots.forget")) {
                                Task { await store.forgetBotMemory(botID: bot.id, memID: entry.id) }
                            }
                            .font(.system(size: 11.5, weight: .medium))
                            .foregroundStyle(pal.danger)
                            .buttonStyle(.plain)
                        }
                        .padding(12)

                        if idx < bot.memories.count - 1 {
                            Rectangle().fill(pal.borderSubtle).frame(height: 1).padding(.horizontal, 12)
                        }
                    }
                }
                .background(surfaceCard)
            }

            HStack(spacing: 8) {
                CovePrimaryButton("+ \(l10n.t("bots.addMemory"))") {
                    showAddMemorySheet = true
                }
                .frame(maxWidth: .infinity)

                Button(l10n.t("bots.tidyMemory")) {
                    Task { await store.tidyBotMemory(botID: bot.id) }
                }
                .font(.system(size: 12.5, weight: .semibold))
                .foregroundStyle(pal.text)
                .padding(.horizontal, 12)
                .frame(height: 36)
                .background(
                    RoundedRectangle(cornerRadius: 10, style: .continuous)
                        .fill(pal.surface)
                        .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
                )
                .buttonStyle(.plain)
            }
        } else {
            let binding = memoryFileTab == .soul ? $soulDraft : $heartbeatDraft
            TextEditor(text: binding)
                .font(.system(size: 12, design: .monospaced))
                .foregroundStyle(pal.text)
                .scrollContentBackground(.hidden)
                .frame(minHeight: 150)
                .padding(10)
                .background(
                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                        .fill(pal.codeBg)
                        .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
                )

            HStack {
                Spacer()
                CovePrimaryButton(l10n.t("bots.saveToHost")) {
                    let patch = memoryFileTab == .soul
                        ? BotPatchDraft(soul: soulDraft)
                        : BotPatchDraft(heartbeat: heartbeatDraft)
                    Task { await store.patchBot(id: bot.id, patch: patch, toastTitle: l10n.t("bots.toastSaved")) }
                }
            }
        }

        sectionHeader(l10n.t("bots.memoryUpkeep"))
        VStack(spacing: 0) {
            upkeepRow(title: l10n.t("bots.autoMemoryTitle"), desc: l10n.t("bots.autoMemoryDesc"), isOn: bot.autoMemory) {
                Task { await store.patchBot(id: bot.id, patch: BotPatchDraft(toggleUpkeep: "auto_memory")) }
            }
            Rectangle().fill(pal.borderSubtle).frame(height: 1).padding(.horizontal, 14)
            upkeepRow(title: l10n.t("bots.tidyUpTitle"), desc: l10n.t("bots.tidyUpDesc"), isOn: bot.tidyUp) {
                Task { await store.patchBot(id: bot.id, patch: BotPatchDraft(toggleUpkeep: "tidy_up")) }
            }
        }
        .background(surfaceCard)
    }

    @ViewBuilder
    private func securityConfig(_ bot: BotModel) -> some View {
        let permModes = ["Ask for approval", "Accept edits", "Approve for me", "Full access"]

        sectionHeader(l10n.t("bots.allowedReposTitle"))
        VStack(alignment: .leading, spacing: 10) {
            Text(l10n.t("bots.allowedReposDesc"))
                .font(.system(size: 12))
                .foregroundStyle(pal.textSecondary)

            BotFlowWrap(spacing: 6) {
                ForEach(store.availableBotRepos, id: \.self) { repo in
                    let on = bot.allowedRepos.contains(repo)
                    Button {
                        var next = bot.allowedRepos
                        if on { next.removeAll { $0 == repo } }
                        else { next.append(repo) }
                        Task { await store.patchBot(id: bot.id, patch: BotPatchDraft(allowedRepos: next)) }
                    } label: {
                        HStack(spacing: 4) {
                            Image(systemName: on ? "checkmark" : "plus")
                                .font(.system(size: 10, weight: .bold))
                                .foregroundStyle(on ? pal.success : pal.textMuted)
                            Text(repo)
                                .font(.system(size: 12, weight: on ? .semibold : .medium))
                                .foregroundStyle(on ? pal.text : pal.textSecondary)
                        }
                        .padding(.horizontal, 10)
                        .padding(.vertical, 6)
                        .background(
                            Capsule()
                                .fill(on ? pal.surfaceMuted : pal.surface)
                                .overlay(Capsule().strokeBorder(on ? pal.borderStrong : pal.border, lineWidth: 1))
                        )
                    }
                    .buttonStyle(.plain)
                }
            }
        }
        .padding(13)
        .background(surfaceCard)

        sectionHeader(l10n.t("bots.permissionModeTitle"))
        LazyVGrid(columns: [GridItem(.flexible()), GridItem(.flexible())], spacing: 8) {
            ForEach(permModes, id: \.self) { mode in
                let selected = bot.permissionMode.caseInsensitiveCompare(mode) == .orderedSame
                Button {
                    Task {
                        await store.patchBot(
                            id: bot.id,
                            patch: BotPatchDraft(permissionMode: mode),
                            toastTitle: l10n.t("bots.toastPermUpdated")
                        )
                    }
                } label: {
                    Text(mode)
                        .font(.system(size: 12, weight: selected ? .semibold : .medium))
                        .foregroundStyle(selected ? pal.primaryText : (mode == "Full access" ? pal.danger : pal.text))
                        .frame(maxWidth: .infinity)
                        .frame(height: 36)
                        .background(
                            RoundedRectangle(cornerRadius: 10, style: .continuous)
                                .fill(selected ? pal.primaryBg : pal.surface)
                                .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(selected ? Color.clear : pal.border, lineWidth: 1))
                        )
                }
                .buttonStyle(.plain)
            }
        }
        .padding(13)
        .background(surfaceCard)

        if !bot.whoCanAsk.isEmpty {
            sectionHeader(l10n.t("bots.whoCanAskTitle"))
            VStack(spacing: 0) {
                ForEach(Array(bot.whoCanAsk.enumerated()), id: \.element.id) { idx, user in
                    HStack {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(user.name)
                                .font(.system(size: 13, weight: .semibold))
                                .foregroundStyle(pal.text)
                            Text(user.source)
                                .font(.system(size: 11))
                                .foregroundStyle(pal.textMuted)
                        }
                        Spacer()
                        let isOwner = user.role.caseInsensitiveCompare("owner") == .orderedSame
                        Text(user.role)
                            .font(.system(size: 10.5, weight: .semibold))
                            .foregroundStyle(isOwner ? pal.success : pal.textSecondary)
                            .padding(.horizontal, 8)
                            .padding(.vertical, 3)
                            .background(Capsule().fill(isOwner ? pal.successBg : pal.surfaceMuted))
                    }
                    .padding(.horizontal, 14)
                    .padding(.vertical, 11)

                    if idx < bot.whoCanAsk.count - 1 {
                        Rectangle().fill(pal.borderSubtle).frame(height: 1).padding(.horizontal, 14)
                    }
                }
            }
            .background(surfaceCard)
        }

        HStack(spacing: 10) {
            Button {
                Task { await store.toggleBotPause(id: bot.id) }
            } label: {
                Text(l10n.t(bot.paused ? "bots.resume" : "bots.pause"))
                    .font(.system(size: 13, weight: .semibold))
                    .foregroundStyle(pal.text)
                    .frame(maxWidth: .infinity)
                    .frame(height: 40)
                    .background(
                        RoundedRectangle(cornerRadius: 11, style: .continuous)
                            .fill(pal.surface)
                            .overlay(RoundedRectangle(cornerRadius: 11, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
                    )
            }
            .buttonStyle(.plain)

            Button {
                confirmDeleteBot = true
            } label: {
                Text(l10n.t("bots.deleteBot"))
                    .font(.system(size: 13, weight: .semibold))
                    .foregroundStyle(pal.danger)
                    .padding(.horizontal, 16)
                    .frame(height: 40)
                    .background(RoundedRectangle(cornerRadius: 11, style: .continuous).fill(pal.dangerBg))
            }
            .buttonStyle(.plain)
        }
    }

    // MARK: - Helpers

    private func configSectionLabel(_ sec: BotConfigSection, bot: BotModel) -> String {
        switch sec {
        case .connectors: l10n.tf("bots.cfgConnectors", ["count": "\(bot.connectors.count)"])
        case .memory: l10n.t("bots.cfgMemory")
        case .security: l10n.t("bots.cfgSecurity")
        }
    }

    private func goalModeLabel(_ mode: String) -> String {
        switch mode {
        case "passive": l10n.t("bots.goalPassive")
        case "auto": l10n.t("bots.goalAuto")
        default: l10n.t("bots.goalSuggest")
        }
    }

    private func goalStatusLabel(_ goal: BotGoal) -> String {
        if !goal.runID.isEmpty { return l10n.t("status.running") }
        switch goal.status {
        case "paused": return l10n.t("bots.statusPaused")
        case "done": return l10n.t("status.ready")
        default: return l10n.t("bots.goalActive")
        }
    }

    private func upkeepRow(title: String, desc: String, isOn: Bool, onToggle: @escaping () -> Void) -> some View {
        HStack(spacing: 12) {
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.system(size: 13, weight: .semibold)).foregroundStyle(pal.text)
                Text(desc).font(.system(size: 11.5)).foregroundStyle(pal.textMuted)
            }
            Spacer()
            Toggle("", isOn: Binding(get: { isOn }, set: { _ in onToggle() }))
                .labelsHidden()
                .tint(pal.primaryBg)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 11)
    }

    private func sectionHeader(_ text: String) -> some View {
        Text(text)
            .font(.system(size: 12, weight: .semibold))
            .foregroundStyle(pal.textMuted)
            .padding(.horizontal, 4)
    }

    private func insetEmpty(_ text: String) -> some View {
        Text(text)
            .font(.system(size: 12))
            .foregroundStyle(pal.textMuted)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(12)
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(pal.surfaceMuted)
                    .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).strokeBorder(pal.borderSubtle, lineWidth: 1))
            )
    }

    private var surfaceCard: some View {
        RoundedRectangle(cornerRadius: 16, style: .continuous)
            .fill(pal.surface)
            .overlay(RoundedRectangle(cornerRadius: 16, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
            .shadow(color: .black.opacity(pal.isDark ? 0.25 : 0.04), radius: 5, y: 2)
    }
}
