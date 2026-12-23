import SwiftUI

/// Contextual "+" quick action picker: New Bot / New Multi-Bot Group / New Temporary Task.
public struct QuickCreateActionSheet: View {
    @Bindable var store: CoveStore
    @Environment(\.dismiss) private var dismiss
    @Environment(\.covePalette) private var pal
    @Environment(\.coveL10n) private var l10n

    public init(store: CoveStore) {
        self.store = store
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack {
                Text(l10n.t("bots.quickCreateTitle"))
                    .font(.system(size: 17, weight: .semibold))
                    .foregroundStyle(pal.text)
                Spacer()
                Button { dismiss() } label: {
                    Image(systemName: "xmark")
                        .font(.system(size: 14, weight: .semibold))
                        .foregroundStyle(pal.textSecondary)
                        .frame(width: 30, height: 30)
                }
                .buttonStyle(.plain)
            }

            actionTile(
                icon: "cpu",
                title: l10n.t("bots.newBot"),
                subtitle: l10n.t("bots.newBotDesc")
            ) {
                dismiss()
                store.showCreateBotSheet = true
            }

            actionTile(
                icon: "person.2.fill",
                title: l10n.t("bots.newGroup"),
                subtitle: l10n.t("bots.newGroupDesc")
            ) {
                dismiss()
                store.showCreateGroupSheet = true
            }

            actionTile(
                icon: "plus.bubble",
                title: l10n.t("tab.quickTask"),
                subtitle: l10n.t("bots.quickTaskDesc")
            ) {
                dismiss()
                store.showNewTaskSheet = true
            }

            Spacer(minLength: 0)
        }
        .padding(18)
        .background(pal.stage.ignoresSafeArea())
    }

    private func actionTile(icon: String, title: String, subtitle: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: 12) {
                Image(systemName: icon)
                    .font(.system(size: 17, weight: .medium))
                    .foregroundStyle(pal.text)
                    .frame(width: 40, height: 40)
                    .background(RoundedRectangle(cornerRadius: 11, style: .continuous).fill(pal.surfaceMuted))
                VStack(alignment: .leading, spacing: 2) {
                    Text(title)
                        .font(.system(size: 14.5, weight: .semibold))
                        .foregroundStyle(pal.text)
                    Text(subtitle)
                        .font(.system(size: 12))
                        .foregroundStyle(pal.textMuted)
                        .multilineTextAlignment(.leading)
                }
                Spacer()
                Image(systemName: "chevron.right")
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(pal.textMuted)
            }
            .padding(13)
            .background(
                RoundedRectangle(cornerRadius: 15, style: .continuous)
                    .fill(pal.surface)
                    .overlay(RoundedRectangle(cornerRadius: 15, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
            )
        }
        .buttonStyle(CovePressButtonStyle(pressedScale: 0.98))
    }
}

/// Create persistent Bot sheet: templates, 12 official Cove mascots + 10 swatches,
/// provider selector, and allowed repos chips.
public struct CreateBotSheet: View {
    @Bindable var store: CoveStore
    @Environment(\.dismiss) private var dismiss
    @Environment(\.covePalette) private var pal
    @Environment(\.coveL10n) private var l10n

    @State private var selectedTemplateID: String = "custom"
    @State private var mascotID: String = "otter"
    @State private var bgHex: String = "#FEF3C7"
    @State private var name: String = ""
    @State private var purpose: String = ""
    @State private var provider: AgentProvider = .claude
    @State private var selectedRepos: Set<String> = []
    @State private var isSubmitting: Bool = false

    public init(store: CoveStore) {
        self.store = store
    }

    public var body: some View {
        VStack(spacing: 0) {
            HStack {
                Text(l10n.t("bots.newBot"))
                    .font(.system(size: 17, weight: .semibold))
                    .foregroundStyle(pal.text)
                Spacer()
                Button { dismiss() } label: {
                    Image(systemName: "xmark")
                        .font(.system(size: 14, weight: .semibold))
                        .foregroundStyle(pal.textSecondary)
                        .frame(width: 30, height: 30)
                }
                .buttonStyle(.plain)
            }
            .padding(.horizontal, 18)
            .padding(.vertical, 14)
            .overlay(alignment: .bottom) {
                Rectangle().fill(pal.borderSubtle).frame(height: 1)
            }

            ScrollView(showsIndicators: false) {
                VStack(alignment: .leading, spacing: 16) {
                    // Templates 2x2
                    fieldLabel(l10n.t("bots.templatesLabel"))
                    LazyVGrid(columns: [GridItem(.flexible()), GridItem(.flexible())], spacing: 8) {
                        ForEach(BotTemplatePreset.all) { tpl in
                            let selected = selectedTemplateID == tpl.id
                            Button {
                                selectedTemplateID = tpl.id
                                mascotID = tpl.avatar
                                bgHex = tpl.bgHex
                                if tpl.id != "custom" {
                                    name = l10n.t(tpl.titleKey)
                                    purpose = l10n.t(tpl.purposeKey)
                                }
                            } label: {
                                HStack(spacing: 8) {
                                    BotMascotAvatarView(avatarSpec: BotAvatarSpec.encodeMascot(tpl.avatar, bgHex: tpl.bgHex), size: 30)
                                    VStack(alignment: .leading, spacing: 1.5) {
                                        Text(l10n.t(tpl.titleKey))
                                            .font(.system(size: 12.5, weight: .semibold))
                                            .foregroundStyle(pal.text)
                                            .lineLimit(1)
                                        Text(l10n.t(tpl.purposeKey))
                                            .font(.system(size: 10.5))
                                            .foregroundStyle(pal.textMuted)
                                            .lineLimit(1)
                                    }
                                    Spacer(minLength: 0)
                                }
                                .padding(10)
                                .background(
                                    RoundedRectangle(cornerRadius: 13, style: .continuous)
                                        .fill(selected ? pal.surfaceMuted : pal.surface)
                                        .overlay(
                                            RoundedRectangle(cornerRadius: 13, style: .continuous)
                                                .strokeBorder(selected ? pal.text : pal.border, lineWidth: 1)
                                        )
                                )
                            }
                            .buttonStyle(.plain)
                        }
                    }

                    // Avatar & Swatches
                    fieldLabel(l10n.t("bots.avatarLabel"))
                    HStack(spacing: 12) {
                        BotMascotAvatarView(avatarSpec: BotAvatarSpec.encodeMascot(mascotID, bgHex: bgHex), size: 52)
                        BotFlowWrap(spacing: 7) {
                            ForEach(BotAvatarSpec.swatches, id: \.self) { hex in
                                let selected = bgHex.caseInsensitiveCompare(hex) == .orderedSame
                                Button {
                                    bgHex = hex
                                } label: {
                                    Circle()
                                        .fill(BotAvatarSpec.parse("whale:\(hex)").bgColor)
                                        .frame(width: 24, height: 24)
                                        .overlay(
                                            Circle().strokeBorder(selected ? pal.text : pal.borderStrong, lineWidth: selected ? 2.5 : 1)
                                        )
                                }
                                .buttonStyle(.plain)
                            }
                        }
                    }

                    LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: 8), count: 6), spacing: 8) {
                        ForEach(BotAvatarSpec.mascotIDs, id: \.self) { mID in
                            let selected = mascotID == mID
                            Button {
                                mascotID = mID
                            } label: {
                                BotMascotAvatarView(avatarSpec: BotAvatarSpec.encodeMascot(mID, bgHex: bgHex), size: 42)
                                    .padding(2)
                                    .overlay(
                                        RoundedRectangle(cornerRadius: 14, style: .continuous)
                                            .strokeBorder(selected ? pal.text : Color.clear, lineWidth: 2)
                                    )
                            }
                            .buttonStyle(.plain)
                        }
                    }

                    // Name & Purpose
                    VStack(alignment: .leading, spacing: 6) {
                        fieldLabel(l10n.t("bots.nameLabel"))
                        TextField(l10n.t("bots.namePlaceholder"), text: $name)
                            .font(.system(size: 14))
                            .padding(.horizontal, 12)
                            .frame(height: 42)
                            .background(inputBox)
                    }

                    VStack(alignment: .leading, spacing: 6) {
                        fieldLabel(l10n.t("bots.purposeLabel"))
                        TextField(l10n.t("bots.purposePlaceholder"), text: $purpose)
                            .font(.system(size: 14))
                            .padding(.horizontal, 12)
                            .frame(height: 42)
                            .background(inputBox)
                    }

                    // Provider
                    VStack(alignment: .leading, spacing: 6) {
                        fieldLabel(l10n.t("bots.providerLabel"))
                        let providers = store.enabledAgents.map(\.provider)
                        let choices = providers.isEmpty ? [AgentProvider.claude, .codex, .antigravity] : providers
                        ScrollView(.horizontal, showsIndicators: false) {
                            HStack(spacing: 6) {
                                ForEach(choices, id: \.self) { choice in
                                    let selected = provider == choice
                                    Button {
                                        provider = choice
                                    } label: {
                                        Text(choice.displayName)
                                            .font(.system(size: 12.5, weight: selected ? .semibold : .medium))
                                            .foregroundStyle(selected ? pal.primaryText : pal.textSecondary)
                                            .padding(.horizontal, 12)
                                            .frame(height: 32)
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
                    }

                    // Allowed repos
                    if !store.availableBotRepos.isEmpty {
                        VStack(alignment: .leading, spacing: 6) {
                            fieldLabel(l10n.t("bots.allowedReposTitle"))
                            BotFlowWrap(spacing: 6) {
                                ForEach(store.availableBotRepos, id: \.self) { repo in
                                    let on = selectedRepos.contains(repo)
                                    Button {
                                        if on { selectedRepos.remove(repo) } else { selectedRepos.insert(repo) }
                                    } label: {
                                        Text("\(on ? "✓" : "+") \(repo)")
                                            .font(.system(size: 12, weight: on ? .semibold : .medium))
                                            .foregroundStyle(on ? pal.text : pal.textSecondary)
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
                    }

                    let canCreate = !name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !isSubmitting
                    Button {
                        isSubmitting = true
                        let draft = BotCreateDraft(
                            name: name,
                            purpose: purpose,
                            avatar: BotAvatarSpec.encodeMascot(mascotID, bgHex: bgHex),
                            templateID: selectedTemplateID == "custom" ? "" : selectedTemplateID,
                            provider: provider,
                            allowedRepos: Array(selectedRepos)
                        )
                        Task {
                            await store.createBot(draft)
                            isSubmitting = false
                        }
                    } label: {
                        Text(l10n.t("bots.createSubmit"))
                            .font(.system(size: 14, weight: .semibold))
                            .foregroundStyle(pal.primaryText)
                            .frame(maxWidth: .infinity)
                            .frame(height: 44)
                            .background(RoundedRectangle(cornerRadius: 12, style: .continuous).fill(pal.primaryBg.opacity(canCreate ? 1 : 0.4)))
                    }
                    .disabled(!canCreate)
                    .buttonStyle(.plain)
                    .padding(.top, 4)
                }
                .padding(18)
            }
        }
        .background(pal.stage.ignoresSafeArea())
        .onAppear {
            if let firstRepo = store.availableBotRepos.first {
                selectedRepos.insert(firstRepo)
            }
            let choices = store.enabledAgents.map(\.provider)
            if !choices.isEmpty && !choices.contains(provider) {
                provider = choices[0]
            }
        }
    }

    private func fieldLabel(_ text: String) -> some View {
        Text(text)
            .font(.system(size: 11.5, weight: .semibold))
            .foregroundStyle(pal.textMuted)
    }

    private var inputBox: some View {
        RoundedRectangle(cornerRadius: 11, style: .continuous)
            .fill(pal.surface)
            .overlay(RoundedRectangle(cornerRadius: 11, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
    }
}

/// Create Multi-Bot Group Sheet.
public struct CreateBotGroupSheet: View {
    @Bindable var store: CoveStore
    @Environment(\.dismiss) private var dismiss
    @Environment(\.covePalette) private var pal
    @Environment(\.coveL10n) private var l10n

    @State private var name: String = ""
    @State private var selectedBotIDs: [String] = []
    @State private var coordinatorMode: Bool = false
    @State private var isSubmitting: Bool = false

    public init(store: CoveStore) {
        self.store = store
    }

    public var body: some View {
        VStack(spacing: 0) {
            HStack {
                Text(l10n.t("bots.newGroup"))
                    .font(.system(size: 17, weight: .semibold))
                    .foregroundStyle(pal.text)
                Spacer()
                Button { dismiss() } label: {
                    Image(systemName: "xmark")
                        .font(.system(size: 14, weight: .semibold))
                        .foregroundStyle(pal.textSecondary)
                        .frame(width: 30, height: 30)
                }
                .buttonStyle(.plain)
            }
            .padding(.horizontal, 18)
            .padding(.vertical, 14)
            .overlay(alignment: .bottom) {
                Rectangle().fill(pal.borderSubtle).frame(height: 1)
            }

            ScrollView(showsIndicators: false) {
                VStack(alignment: .leading, spacing: 14) {
                    Text(l10n.t("bots.groupNameLabel"))
                        .font(.system(size: 11.5, weight: .semibold))
                        .foregroundStyle(pal.textMuted)
                    TextField(l10n.t("bots.groupNamePlaceholder"), text: $name)
                        .font(.system(size: 14))
                        .padding(.horizontal, 12)
                        .frame(height: 42)
                        .background(
                            RoundedRectangle(cornerRadius: 11, style: .continuous)
                                .fill(pal.surface)
                                .overlay(RoundedRectangle(cornerRadius: 11, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
                        )

                    Text(l10n.t("bots.selectMembersLabel"))
                        .font(.system(size: 11.5, weight: .semibold))
                        .foregroundStyle(pal.textMuted)
                    VStack(spacing: 0) {
                        ForEach(Array(store.bots.enumerated()), id: \.element.id) { idx, bot in
                            let on = selectedBotIDs.contains(bot.id)
                            Button {
                                if on { selectedBotIDs.removeAll { $0 == bot.id } }
                                else { selectedBotIDs.append(bot.id) }
                            } label: {
                                HStack(spacing: 10) {
                                    BotMascotAvatarView(avatarSpec: bot.avatar, size: 32)
                                    VStack(alignment: .leading, spacing: 1.5) {
                                        Text(bot.name).font(.system(size: 13.5, weight: .semibold)).foregroundStyle(pal.text)
                                        Text(bot.purpose).font(.system(size: 11.5)).foregroundStyle(pal.textMuted).lineLimit(1)
                                    }
                                    Spacer()
                                    Image(systemName: on ? "checkmark.circle.fill" : "circle")
                                        .foregroundStyle(on ? pal.primaryBg : pal.borderStrong)
                                }
                                .padding(.horizontal, 12)
                                .padding(.vertical, 10)
                            }
                            .buttonStyle(.plain)
                            if idx < store.bots.count - 1 {
                                Rectangle().fill(pal.borderSubtle).frame(height: 1).padding(.horizontal, 12)
                            }
                        }
                    }
                    .background(
                        RoundedRectangle(cornerRadius: 15, style: .continuous)
                            .fill(pal.surface)
                            .overlay(RoundedRectangle(cornerRadius: 15, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
                    )

                    Toggle(l10n.t("bots.groupCoordinatorToggle"), isOn: $coordinatorMode)
                        .font(.system(size: 13.5, weight: .medium))
                        .tint(pal.primaryBg)
                        .padding(13)
                        .background(
                            RoundedRectangle(cornerRadius: 14, style: .continuous)
                                .fill(pal.surface)
                                .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
                        )

                    let canCreate = !name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && selectedBotIDs.count >= 2 && !isSubmitting
                    Button {
                        isSubmitting = true
                        let mode = coordinatorMode ? (selectedBotIDs.first ?? "mention") : "mention"
                        let groupName = name
                        let members = selectedBotIDs
                        Task {
                            await store.createBotGroup(name: groupName, memberBotIDs: members, routingMode: mode)
                            isSubmitting = false
                        }
                    } label: {
                        Text(l10n.t("bots.createGroupSubmit"))
                            .font(.system(size: 14, weight: .semibold))
                            .foregroundStyle(pal.primaryText)
                            .frame(maxWidth: .infinity)
                            .frame(height: 44)
                            .background(RoundedRectangle(cornerRadius: 12, style: .continuous).fill(pal.primaryBg.opacity(canCreate ? 1 : 0.4)))
                    }
                    .disabled(!canCreate)
                    .buttonStyle(.plain)
                }
                .padding(18)
            }
        }
        .background(pal.stage.ignoresSafeArea())
        .onAppear {
            if selectedBotIDs.isEmpty {
                selectedBotIDs = Array(store.bots.prefix(2).map(\.id))
            }
        }
    }
}

public struct DispatchWorkerSheet: View {
    @Bindable var store: CoveStore
    public let bot: BotModel
    public let chatID: String
    @Environment(\.dismiss) private var dismiss
    @Environment(\.covePalette) private var pal
    @Environment(\.coveL10n) private var l10n

    @State private var selectedRepo: String = ""
    @State private var prompt: String = ""

    public var body: some View {
        let repoChoices = bot.allowedRepos.isEmpty ? store.availableBotRepos : bot.allowedRepos
        VStack(alignment: .leading, spacing: 14) {
            Text(l10n.t("bots.dispatchWorkerTitle"))
                .font(.system(size: 17, weight: .semibold))
                .foregroundStyle(pal.text)

            if !repoChoices.isEmpty {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        ForEach(repoChoices, id: \.self) { repo in
                            let selected = selectedRepo == repo
                            Button {
                                selectedRepo = repo
                            } label: {
                                Text(repo)
                                    .font(.system(size: 12, weight: selected ? .semibold : .medium))
                                    .foregroundStyle(selected ? pal.primaryText : pal.textSecondary)
                                    .padding(.horizontal, 11)
                                    .frame(height: 30)
                                    .background(Capsule().fill(selected ? pal.primaryBg : pal.surfaceMuted))
                            }
                            .buttonStyle(.plain)
                        }
                    }
                }
            }

            ZStack(alignment: .topLeading) {
                TextEditor(text: $prompt)
                    .font(.system(size: 14))
                    .foregroundStyle(pal.text)
                    .scrollContentBackground(.hidden)
                    .frame(minHeight: 100)
                    .padding(10)
                if prompt.isEmpty {
                    Text(l10n.t("bots.workerComposerPlaceholder"))
                        .font(.system(size: 14))
                        .foregroundStyle(pal.textMuted)
                        .padding(.horizontal, 15)
                        .padding(.vertical, 18)
                        .allowsHitTesting(false)
                }
            }
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(pal.surface)
                    .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
            )

            let canSubmit = !prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            Button {
                let p = prompt
                let r = selectedRepo
                dismiss()
                Task { _ = await store.dispatchBotWorker(botID: bot.id, chatID: chatID, repo: r, prompt: p) }
            } label: {
                Text(l10n.t("bots.dispatchWorkerSubmit"))
                    .font(.system(size: 14, weight: .semibold))
                    .foregroundStyle(pal.primaryText)
                    .frame(maxWidth: .infinity)
                    .frame(height: 44)
                    .background(RoundedRectangle(cornerRadius: 12, style: .continuous).fill(pal.primaryBg.opacity(canSubmit ? 1 : 0.4)))
            }
            .disabled(!canSubmit)
            .buttonStyle(.plain)
            Spacer(minLength: 0)
        }
        .padding(18)
        .background(pal.stage.ignoresSafeArea())
        .onAppear {
            selectedRepo = repoChoices.first ?? ""
        }
    }
}

public struct NewBotGoalSheet: View {
    @Bindable var store: CoveStore
    public let bot: BotModel
    @Environment(\.dismiss) private var dismiss
    @Environment(\.covePalette) private var pal
    @Environment(\.coveL10n) private var l10n

    @State private var objective: String = ""

    public var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(l10n.t("bots.newGoal"))
                .font(.system(size: 17, weight: .semibold))
                .foregroundStyle(pal.text)

            ZStack(alignment: .topLeading) {
                TextEditor(text: $objective)
                    .font(.system(size: 14))
                    .foregroundStyle(pal.text)
                    .scrollContentBackground(.hidden)
                    .frame(minHeight: 100)
                    .padding(10)
                if objective.isEmpty {
                    Text(l10n.t("bots.goalPlaceholder"))
                        .font(.system(size: 14))
                        .foregroundStyle(pal.textMuted)
                        .padding(.horizontal, 15)
                        .padding(.vertical, 18)
                        .allowsHitTesting(false)
                }
            }
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(pal.surface)
                    .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
            )

            let canSubmit = !objective.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            Button {
                let obj = objective
                dismiss()
                Task {
                    await store.changeBotGoal(
                        botID: bot.id,
                        change: BotGoalChange(action: "create", objective: obj),
                        toastTitle: l10n.t("bots.toastGoalCreated")
                    )
                }
            } label: {
                Text(l10n.t("bots.addGoalSubmit"))
                    .font(.system(size: 14, weight: .semibold))
                    .foregroundStyle(pal.primaryText)
                    .frame(maxWidth: .infinity)
                    .frame(height: 44)
                    .background(RoundedRectangle(cornerRadius: 12, style: .continuous).fill(pal.primaryBg.opacity(canSubmit ? 1 : 0.4)))
            }
            .disabled(!canSubmit)
            .buttonStyle(.plain)
            Spacer(minLength: 0)
        }
        .padding(18)
        .background(pal.stage.ignoresSafeArea())
    }
}

public struct AddBotMemorySheet: View {
    @Bindable var store: CoveStore
    public let bot: BotModel
    @Environment(\.dismiss) private var dismiss
    @Environment(\.covePalette) private var pal
    @Environment(\.coveL10n) private var l10n

    @State private var fact: String = ""

    public var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(l10n.t("bots.addMemory"))
                .font(.system(size: 17, weight: .semibold))
                .foregroundStyle(pal.text)

            ZStack(alignment: .topLeading) {
                TextEditor(text: $fact)
                    .font(.system(size: 14))
                    .foregroundStyle(pal.text)
                    .scrollContentBackground(.hidden)
                    .frame(minHeight: 100)
                    .padding(10)
                if fact.isEmpty {
                    Text(l10n.t("bots.memoryPlaceholder"))
                        .font(.system(size: 14))
                        .foregroundStyle(pal.textMuted)
                        .padding(.horizontal, 15)
                        .padding(.vertical, 18)
                        .allowsHitTesting(false)
                }
            }
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(pal.surface)
                    .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
            )

            let canSubmit = !fact.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            Button {
                let f = fact
                dismiss()
                Task { await store.addBotMemory(botID: bot.id, fact: f) }
            } label: {
                Text(l10n.t("bots.addMemorySubmit"))
                    .font(.system(size: 14, weight: .semibold))
                    .foregroundStyle(pal.primaryText)
                    .frame(maxWidth: .infinity)
                    .frame(height: 44)
                    .background(RoundedRectangle(cornerRadius: 12, style: .continuous).fill(pal.primaryBg.opacity(canSubmit ? 1 : 0.4)))
            }
            .disabled(!canSubmit)
            .buttonStyle(.plain)
            Spacer(minLength: 0)
        }
        .padding(18)
        .background(pal.stage.ignoresSafeArea())
    }
}

public struct EditBotMemorySheet: View {
    @Bindable var store: CoveStore
    public let bot: BotModel
    public let entry: BotMemoryEntry
    @Environment(\.dismiss) private var dismiss
    @Environment(\.covePalette) private var pal
    @Environment(\.coveL10n) private var l10n

    @State private var fact: String

    public init(store: CoveStore, bot: BotModel, entry: BotMemoryEntry) {
        self.store = store
        self.bot = bot
        self.entry = entry
        _fact = State(initialValue: entry.fact)
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(l10n.t("bots.editMemory"))
                .font(.system(size: 17, weight: .semibold))
                .foregroundStyle(pal.text)

            ZStack(alignment: .topLeading) {
                TextEditor(text: $fact)
                    .font(.system(size: 14))
                    .foregroundStyle(pal.text)
                    .scrollContentBackground(.hidden)
                    .frame(minHeight: 100)
                    .padding(10)
                if fact.isEmpty {
                    Text(l10n.t("bots.memoryPlaceholder"))
                        .font(.system(size: 14))
                        .foregroundStyle(pal.textMuted)
                        .padding(.horizontal, 15)
                        .padding(.vertical, 18)
                        .allowsHitTesting(false)
                }
            }
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(pal.surface)
                    .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
            )

            let canSubmit = !fact.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            Button {
                let f = fact
                dismiss()
                Task { await store.updateBotMemory(botID: bot.id, memID: entry.id, fact: f) }
            } label: {
                Text(l10n.t("bots.saveToHost"))
                    .font(.system(size: 14, weight: .semibold))
                    .foregroundStyle(pal.primaryText)
                    .frame(maxWidth: .infinity)
                    .frame(height: 44)
                    .background(RoundedRectangle(cornerRadius: 12, style: .continuous).fill(pal.primaryBg.opacity(canSubmit ? 1 : 0.4)))
            }
            .disabled(!canSubmit)
            .buttonStyle(.plain)
            Spacer(minLength: 0)
        }
        .padding(18)
        .background(pal.stage.ignoresSafeArea())
    }
}

public struct NewBotAutomationSheet: View {
    @Bindable var store: CoveStore
    public let bot: BotModel
    @Environment(\.dismiss) private var dismiss
    @Environment(\.covePalette) private var pal
    @Environment(\.coveL10n) private var l10n

    @State private var title: String = ""
    @State private var schedule: String = "0 9 * * 1-5"
    @State private var prompt: String = ""
    @State private var silentWhenOK: Bool = true

    public var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(l10n.t("bots.newAutomation"))
                .font(.system(size: 17, weight: .semibold))
                .foregroundStyle(pal.text)

            TextField(l10n.t("bots.autoTitlePlaceholder"), text: $title)
                .font(.system(size: 14))
                .foregroundStyle(pal.text)
                .padding(.horizontal, 12)
                .frame(height: 42)
                .background(
                    RoundedRectangle(cornerRadius: 11, style: .continuous)
                        .fill(pal.surface)
                        .overlay(RoundedRectangle(cornerRadius: 11, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
                )

            TextField(l10n.t("bots.autoSchedulePlaceholder"), text: $schedule)
                .font(.system(size: 13.5, design: .monospaced))
                .foregroundStyle(pal.text)
                .padding(.horizontal, 12)
                .frame(height: 42)
                .background(
                    RoundedRectangle(cornerRadius: 11, style: .continuous)
                        .fill(pal.surface)
                        .overlay(RoundedRectangle(cornerRadius: 11, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
                )

            ZStack(alignment: .topLeading) {
                TextEditor(text: $prompt)
                    .font(.system(size: 14))
                    .foregroundStyle(pal.text)
                    .scrollContentBackground(.hidden)
                    .frame(minHeight: 88)
                    .padding(10)
                if prompt.isEmpty {
                    Text(l10n.t("bots.autoPromptPlaceholder"))
                        .font(.system(size: 14))
                        .foregroundStyle(pal.textMuted)
                        .padding(.horizontal, 15)
                        .padding(.vertical, 18)
                        .allowsHitTesting(false)
                }
            }
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(pal.surface)
                    .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
            )

            Toggle(isOn: $silentWhenOK) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(l10n.t("bots.silentWhenOKTitle"))
                        .font(.system(size: 13.5, weight: .semibold))
                        .foregroundStyle(pal.text)
                    Text(l10n.t("bots.silentWhenOKDesc"))
                        .font(.system(size: 11.5))
                        .foregroundStyle(pal.textMuted)
                }
            }
            .tint(pal.primaryBg)
            .padding(.horizontal, 12)
            .padding(.vertical, 10)
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(pal.surface)
                    .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
            )

            let canSubmit = !title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                && !prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                && !schedule.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            Button {
                let draft = BotAutomationDraft(
                    title: title,
                    prompt: prompt,
                    trigger: "Schedule",
                    schedule: schedule,
                    cronExpr: schedule,
                    silentWhenOK: silentWhenOK
                )
                dismiss()
                Task { await store.addBotAutomation(botID: bot.id, draft: draft) }
            } label: {
                Text(l10n.t("bots.createSubmit"))
                    .font(.system(size: 14, weight: .semibold))
                    .foregroundStyle(pal.primaryText)
                    .frame(maxWidth: .infinity)
                    .frame(height: 44)
                    .background(RoundedRectangle(cornerRadius: 12, style: .continuous).fill(pal.primaryBg.opacity(canSubmit ? 1 : 0.4)))
            }
            .disabled(!canSubmit)
            .buttonStyle(.plain)
            Spacer(minLength: 0)
        }
        .padding(18)
        .background(pal.stage.ignoresSafeArea())
    }
}

public struct AddBotAllowedUserSheet: View {
    @Bindable var store: CoveStore
    public let bot: BotModel
    @Environment(\.dismiss) private var dismiss
    @Environment(\.covePalette) private var pal
    @Environment(\.coveL10n) private var l10n

    @State private var name: String = ""
    @State private var userID: String = ""
    @State private var channel: String = ""

    public var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(l10n.t("bots.addCallerTitle"))
                .font(.system(size: 17, weight: .semibold))
                .foregroundStyle(pal.text)

            TextField(l10n.t("bots.callerNamePlaceholder"), text: $name)
                .font(.system(size: 14))
                .foregroundStyle(pal.text)
                .padding(.horizontal, 12)
                .frame(height: 42)
                .background(
                    RoundedRectangle(cornerRadius: 11, style: .continuous)
                        .fill(pal.surface)
                        .overlay(RoundedRectangle(cornerRadius: 11, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
                )

            TextField(l10n.t("bots.callerIDPlaceholder"), text: $userID)
                .font(.system(size: 13.5, design: .monospaced))
                .foregroundStyle(pal.text)
                .padding(.horizontal, 12)
                .frame(height: 42)
                .background(
                    RoundedRectangle(cornerRadius: 11, style: .continuous)
                        .fill(pal.surface)
                        .overlay(RoundedRectangle(cornerRadius: 11, style: .continuous).strokeBorder(pal.border, lineWidth: 1))
                )

            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    ForEach(["", "telegram", "feishu", "slack", "discord"], id: \.self) { ch in
                        let selected = channel == ch
                        let label = ch.isEmpty ? l10n.t("bots.allChannels") : ch.capitalized
                        Button {
                            channel = ch
                        } label: {
                            Text(label)
                                .font(.system(size: 12, weight: selected ? .semibold : .medium))
                                .foregroundStyle(selected ? pal.primaryText : pal.textSecondary)
                                .padding(.horizontal, 11)
                                .frame(height: 30)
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

            let canSubmit = !name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                || !userID.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            Button {
                let n = name
                let uid = userID
                let ch = channel
                dismiss()
                Task { await store.addBotAllowedUser(botID: bot.id, name: n, userID: uid, channel: ch) }
            } label: {
                Text(l10n.t("bots.addCallerSubmit"))
                    .font(.system(size: 14, weight: .semibold))
                    .foregroundStyle(pal.primaryText)
                    .frame(maxWidth: .infinity)
                    .frame(height: 44)
                    .background(RoundedRectangle(cornerRadius: 12, style: .continuous).fill(pal.primaryBg.opacity(canSubmit ? 1 : 0.4)))
            }
            .disabled(!canSubmit)
            .buttonStyle(.plain)
            Spacer(minLength: 0)
        }
        .padding(18)
        .background(pal.stage.ignoresSafeArea())
    }
}
