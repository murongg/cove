import Foundation

// MARK: - Bot Filters, Tabs & Navigation

public enum BotsFilter: String, CaseIterable, Identifiable, Sendable {
    case all
    case needsYou
    case running

    public var id: String { rawValue }
}

public enum BotDetailTab: String, CaseIterable, Identifiable, Sendable {
    case chat
    case work
    case config

    public var id: String { rawValue }
}

public enum BotConfigSection: String, CaseIterable, Identifiable, Sendable {
    case connectors
    case memory
    case security

    public var id: String { rawValue }
}

public enum BotMemoryFileTab: String, CaseIterable, Identifiable, Sendable {
    case memory
    case soul
    case heartbeat

    public var id: String { rawValue }

    public var fileName: String {
        switch self {
        case .memory: "MEMORY.md"
        case .soul: "SOUL.md"
        case .heartbeat: "HEARTBEAT.md"
        }
    }
}

public enum BotWorkerTab: String, CaseIterable, Identifiable, Sendable {
    case diff
    case chat

    public var id: String { rawValue }
}

/// Push navigation target for Bot, Group, and isolated Worker detail screens.
public enum BotRoute: Hashable, Sendable {
    case bot(id: String, initialTab: BotDetailTab = .chat, initialChatID: String? = nil)
    case group(id: String)
    case worker(botID: String, workerID: String, initialTab: BotWorkerTab = .diff)
}

// MARK: - Domain Models (aligned with internal/remote/bots_wire.go & internal/bots/types.go)

public struct BotAllowedUser: Identifiable, Hashable, Codable, Sendable {
    public var id: String
    public var name: String
    public var role: String
    public var source: String
    public var channel: String

    public init(id: String, name: String, role: String, source: String, channel: String = "") {
        self.id = id
        self.name = name
        self.role = role
        self.source = source
        self.channel = channel
    }
}

public struct BotMemoryEntry: Identifiable, Hashable, Codable, Sendable {
    public var id: String
    public var date: String
    public var fact: String

    public init(id: String, date: String, fact: String) {
        self.id = id
        self.date = date
        self.fact = fact
    }
}

public struct BotItem: Identifiable, Hashable, Codable, Sendable {
    public var id: String
    public var num: Int
    public var botID: String
    public var status: String // "needs_you" | "waiting" | "in_progress" | "closed"
    public var kind: String // "approval" | "decision"
    public var assignee: String
    public var title: String
    public var detail: String
    public var origin: String
    public var waitReason: String
    public var suggestions: [String]
    public var resolved: String
    public var chatID: String
    public var workerID: String
    public var createdAtText: String

    public var isPendingNeedsYou: Bool {
        status == "needs_you" && resolved.isEmpty
    }

    public init(
        id: String,
        num: Int,
        botID: String,
        status: String,
        kind: String,
        assignee: String = "",
        title: String,
        detail: String = "",
        origin: String = "",
        waitReason: String = "",
        suggestions: [String] = [],
        resolved: String = "",
        chatID: String = "",
        workerID: String = "",
        createdAtText: String = ""
    ) {
        self.id = id
        self.num = num
        self.botID = botID
        self.status = status
        self.kind = kind
        self.assignee = assignee
        self.title = title
        self.detail = detail
        self.origin = origin
        self.waitReason = waitReason
        self.suggestions = suggestions
        self.resolved = resolved
        self.chatID = chatID
        self.workerID = workerID
        self.createdAtText = createdAtText
    }
}

public struct BotPermissionOption: Identifiable, Hashable, Codable, Sendable {
    public var id: String
    public var label: String
    public var description: String
    public var labelKey: String
    public var descKey: String
    public var danger: Bool
    public var current: Bool

    public init(
        id: String,
        label: String = "",
        description: String = "",
        labelKey: String = "",
        descKey: String = "",
        danger: Bool = false,
        current: Bool = false
    ) {
        self.id = id
        self.label = label
        self.description = description
        self.labelKey = labelKey
        self.descKey = descKey
        self.danger = danger
        self.current = current
    }
}

public struct BotAutomation: Identifiable, Hashable, Codable, Sendable {
    public var id: String
    public var trigger: String
    public var title: String
    public var prompt: String
    public var schedule: String
    public var cronExpr: String
    public var precheck: String
    public var silentWhenOK: Bool
    public var enabled: Bool
    public var lastRun: String

    public init(
        id: String,
        trigger: String,
        title: String,
        prompt: String = "",
        schedule: String,
        cronExpr: String = "",
        precheck: String = "",
        silentWhenOK: Bool = false,
        enabled: Bool,
        lastRun: String = ""
    ) {
        self.id = id
        self.trigger = trigger
        self.title = title
        self.prompt = prompt
        self.schedule = schedule
        self.cronExpr = cronExpr
        self.precheck = precheck
        self.silentWhenOK = silentWhenOK
        self.enabled = enabled
        self.lastRun = lastRun
    }
}

public struct BotAutomationDraft: Sendable {
    public var title: String
    public var prompt: String
    public var trigger: String
    public var schedule: String
    public var cronExpr: String
    public var precheck: String
    public var silentWhenOK: Bool

    public init(
        title: String,
        prompt: String,
        trigger: String = "Schedule",
        schedule: String = "",
        cronExpr: String = "",
        precheck: String = "",
        silentWhenOK: Bool = false
    ) {
        self.title = title
        self.prompt = prompt
        self.trigger = trigger
        self.schedule = schedule
        self.cronExpr = cronExpr
        self.precheck = precheck
        self.silentWhenOK = silentWhenOK
    }
}

public struct BotActivityEntry: Identifiable, Hashable, Codable, Sendable {
    public var id: String
    public var timeText: String
    public var trigger: String
    public var summary: String
    public var status: String // "ok" | "warn" | "error"

    public init(id: String, timeText: String, trigger: String, summary: String, status: String) {
        self.id = id
        self.timeText = timeText
        self.trigger = trigger
        self.summary = summary
        self.status = status
    }
}

public enum BotApprovalClassifier {
    /// Localized denial keywords across all 8 bundled Cove locales (en, zh-Hans, zh-Hant, ja, ko, es, fr, de).
    public static let denialKeywords: [String] = [
        "deny", "decline", "reject", "cancel",
        "拒绝", "拒絕", "暂缓", "暫緩", "拒否", "거부",
        "ablehnen", "refuser", "denegar", "rechazar",
        "取消", "キャンセル", "취소", "abbrechen", "annuler", "cancelar"
    ]

    /// Classifies whether a Bot approval/decision choice is a denial.
    /// Binary `[Allow, Deny]` cards treat `suggestions[1]` as the denial option; multi-option cards
    /// (such as Worker PR `[Approve & Push, Draft PR, Deny]`) rely solely on localized denial keywords
    /// so intermediate actions like "Draft PR" are never misclassified as denials.
    public static func isDenial(decision: String, suggestions: [String] = []) -> Bool {
        let trimmed = decision.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return false }
        if suggestions.count == 2 {
            let second = suggestions[1].trimmingCharacters(in: .whitespacesAndNewlines)
            if !second.isEmpty, trimmed.caseInsensitiveCompare(second) == .orderedSame {
                return true
            }
        }
        let lower = trimmed.lowercased()
        return denialKeywords.contains { lower.contains($0) }
    }
}

public struct BotConnector: Identifiable, Hashable, Codable, Sendable {
    public var id: String { connectorID.isEmpty ? kind : connectorID }
    public var connectorID: String
    public var kind: String
    public var enabled: Bool
    public var target: String
    public var workspace: String
    public var hookID: String
    public var secretRef: String
    public var settings: [String: String]

    private enum CodingKeys: String, CodingKey {
        case connectorID = "id"
        case kind
        case enabled
        case target
        case workspace
        case hookID = "hook_id"
        case secretRef = "secret_ref"
        case settings
    }

    public init(
        connectorID: String = "",
        kind: String,
        enabled: Bool,
        target: String = "",
        workspace: String = "",
        hookID: String = "",
        secretRef: String = "",
        settings: [String: String] = [:]
    ) {
        self.connectorID = connectorID
        self.kind = kind
        self.enabled = enabled
        self.target = target
        self.workspace = workspace
        self.hookID = hookID
        self.secretRef = secretRef
        self.settings = settings
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        self.connectorID = try c.decodeIfPresent(String.self, forKey: .connectorID) ?? ""
        self.kind = try c.decodeIfPresent(String.self, forKey: .kind) ?? ""
        self.enabled = try c.decodeIfPresent(Bool.self, forKey: .enabled) ?? false
        self.target = try c.decodeIfPresent(String.self, forKey: .target) ?? ""
        self.workspace = try c.decodeIfPresent(String.self, forKey: .workspace) ?? ""
        self.hookID = try c.decodeIfPresent(String.self, forKey: .hookID) ?? ""
        self.secretRef = try c.decodeIfPresent(String.self, forKey: .secretRef) ?? ""
        self.settings = try c.decodeIfPresent([String: String].self, forKey: .settings) ?? [:]
    }

    public var displayName: String {
        switch kind.lowercased() {
        case "github": "GitHub"
        case "vercel": "Vercel"
        case "cloudflare": "Cloudflare"
        case "supabase": "Supabase"
        case "neon": "Neon"
        case "netlify": "Netlify"
        case "gitlab": "GitLab"
        case "context7": "Context7"
        case "deepwiki": "DeepWiki"
        case "tavily": "Tavily"
        case "microsoft-learn": "Microsoft Learn"
        case "figma": "Figma"
        case "playwright": "Playwright"
        case "feishu-docs": "Feishu Docs MCP"
        case "slack": "Slack"
        case "sentry": "Sentry"
        case "datadog": "Datadog"
        case "posthog": "PostHog"
        case "linear": "Linear"
        case "atlassian": "Atlassian"
        case "notion": "Notion"
        case "clickup": "ClickUp"
        case "feishu": "Feishu / Lark"
        case "telegram": "Telegram"
        case "discord": "Discord"
        case "google": "Google"
        case "intercom": "Intercom"
        case "zendesk": "Zendesk"
        case "composio": "Composio"
        case "webhook": "Webhook"
        case "mcp":
            settings["name"].map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.flatMap { $0.isEmpty ? nil : $0 } ?? "Custom MCP"
        default: kind.capitalized
        }
    }

    public var shortMonogram: String {
        switch kind.lowercased() {
        case "github": "GH"
        case "feishu": "FS"
        case "telegram": "TG"
        case "slack": "SL"
        case "discord": "DC"
        case "linear": "LN"
        case "sentry": "SE"
        case "webhook": "WH"
        case "mcp": "MC"
        default: String(kind.prefix(2)).uppercased()
        }
    }

    public var isChannelKind: Bool {
        ["feishu", "telegram", "slack", "discord", "webhook"].contains(kind.lowercased())
    }
}

public struct BotToolCall: Identifiable, Hashable, Codable, Sendable {
    public var id: String
    public var label: String
    public var command: String
    public var done: Bool
    public var failed: Bool

    public init(
        id: String = UUID().uuidString,
        label: String,
        command: String = "",
        done: Bool = false,
        failed: Bool = false
    ) {
        self.id = id
        self.label = label
        self.command = command
        self.done = done
        self.failed = failed
    }
}

public struct BotCreateOffer: Hashable, Codable, Sendable {
    public var name: String
    public var purpose: String
    public var templateID: String
    public var provider: String
    public var model: String
    public var avatar: String
    public var allowedRepos: [String]
    public var createdBotID: String

    public init(
        name: String,
        purpose: String,
        templateID: String = "",
        provider: String = "",
        model: String = "",
        avatar: String = "",
        allowedRepos: [String] = [],
        createdBotID: String = ""
    ) {
        self.name = name
        self.purpose = purpose
        self.templateID = templateID
        self.provider = provider
        self.model = model
        self.avatar = avatar
        self.allowedRepos = allowedRepos
        self.createdBotID = createdBotID
    }
}

public struct BotMessage: Identifiable, Hashable, Codable, Sendable {
    public var id: String
    public var kind: String // "user" | "assistant" | "origin" | "blocked" | "offer_connect" | "offer_create_bot" | "context_reset"
    public var triggerKind: String // "" | "automation" | "look_around"
    public var triggerLabel: String
    public var sender: String
    public var senderID: String
    public var botID: String
    public var channel: String
    public var authStatus: String
    public var text: String
    public var thinking: String
    public var toolCalls: [BotToolCall]
    public var durationMS: Int64
    public var streaming: Bool
    public var failed: Bool
    public var connectorID: String
    public var connectorKind: String
    public var offerStatus: String
    public var createBotOffer: BotCreateOffer?
    public var workerRef: String
    public var itemRef: String
    public var timeText: String

    public var durationLabel: String {
        guard durationMS > 0 else { return "" }
        if durationMS < 1000 { return "\(durationMS)ms" }
        return String(format: "%.1fs", Double(durationMS) / 1000.0)
    }

    /// Resolves connector kind even for imported cards that only stored `connector_id`.
    public var resolvedOfferKind: String {
        if !connectorKind.isEmpty { return connectorKind }
        return connectorID.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    }

    /// Mirrors `bots.BotMessage.CanApproveSender` in Go.
    public var canApproveSender: Bool {
        guard kind == "blocked", !senderID.isEmpty, senderID != "owner", senderID != "stranger" else {
            return false
        }
        switch connectorKind.lowercased() {
        case "feishu":
            return true
        case "telegram":
            return senderID.hasPrefix("tg:") && senderID != "tg:0"
        default:
            return false
        }
    }

    /// Mirrors `bots.BotMessage.ResolveTrigger` in Go, including legacy `**[Label]**` stripping.
    public func resolvedTrigger() -> (kind: String, label: String, body: String) {
        let trimmedLabel = triggerLabel.trimmingCharacters(in: .whitespacesAndNewlines)
        if !triggerKind.isEmpty || !trimmedLabel.isEmpty {
            var resolvedKind = triggerKind
            var resolvedLabel = trimmedLabel
            if resolvedKind.isEmpty {
                resolvedKind = id.hasPrefix("look-") ? "look_around" : "automation"
            }
            if resolvedKind == "look_around", resolvedLabel.caseInsensitiveCompare("Look around") == .orderedSame {
                resolvedLabel = ""
            }
            return (resolvedKind, resolvedLabel, text)
        }
        guard kind.isEmpty || kind == "assistant" else {
            return ("", "", text)
        }
        let isAuto = id.hasPrefix("auto-")
        let isLook = id.hasPrefix("look-")
        guard isAuto || isLook else {
            return ("", "", text)
        }
        let trimmed = text.drop(while: { $0 == "\r" || $0 == "\n" })
        guard trimmed.hasPrefix("**[") else {
            return ("", "", text)
        }
        let rest = trimmed.dropFirst(3)
        guard let endRange = rest.range(of: "]**"), endRange.lowerBound > rest.startIndex else {
            return ("", "", text)
        }
        let rawLabel = String(rest[..<endRange.lowerBound])
        guard !rawLabel.contains("\n"), !rawLabel.contains("\r") else {
            return ("", "", text)
        }
        let after = rest[endRange.upperBound...]
        if let first = after.first, first != "\n", first != "\r" {
            return ("", "", text)
        }
        let cleanLabel = rawLabel.trimmingCharacters(in: .whitespacesAndNewlines)
        let body = String(after.drop(while: { $0 == "\r" || $0 == "\n" }))
        if isLook {
            let finalLabel = cleanLabel.caseInsensitiveCompare("Look around") == .orderedSame ? "" : cleanLabel
            return ("look_around", finalLabel, body)
        }
        return ("automation", cleanLabel, body)
    }

    public init(
        id: String = UUID().uuidString,
        kind: String,
        triggerKind: String = "",
        triggerLabel: String = "",
        sender: String = "",
        senderID: String = "",
        botID: String = "",
        channel: String = "",
        authStatus: String = "",
        text: String,
        thinking: String = "",
        toolCalls: [BotToolCall] = [],
        durationMS: Int64 = 0,
        streaming: Bool = false,
        failed: Bool = false,
        connectorID: String = "",
        connectorKind: String = "",
        offerStatus: String = "",
        createBotOffer: BotCreateOffer? = nil,
        workerRef: String = "",
        itemRef: String = "",
        timeText: String = ""
    ) {
        self.id = id
        self.kind = kind
        self.triggerKind = triggerKind
        self.triggerLabel = triggerLabel
        self.sender = sender
        self.senderID = senderID
        self.botID = botID
        self.channel = channel
        self.authStatus = authStatus
        self.text = text
        self.thinking = thinking
        self.toolCalls = toolCalls
        self.durationMS = durationMS
        self.streaming = streaming
        self.failed = failed
        self.connectorID = connectorID
        self.connectorKind = connectorKind
        self.offerStatus = offerStatus
        self.createBotOffer = createBotOffer
        self.workerRef = workerRef
        self.itemRef = itemRef
        self.timeText = timeText
    }
}

public struct BotChat: Identifiable, Hashable, Codable, Sendable {
    public var id: String
    public var title: String
    public var origin: String
    public var channelLabel: String
    public var sessionID: String
    public var messages: [BotMessage]
    public var updatedAtText: String

    public init(
        id: String,
        title: String,
        origin: String = "Home",
        channelLabel: String = "",
        sessionID: String = "",
        messages: [BotMessage] = [],
        updatedAtText: String = ""
    ) {
        self.id = id
        self.title = title
        self.origin = origin
        self.channelLabel = channelLabel
        self.sessionID = sessionID
        self.messages = messages
        self.updatedAtText = updatedAtText
    }
}

public struct BotWorker: Identifiable, Hashable, Codable, Sendable {
    public var id: String
    public var botID: String
    public var chatID: String
    public var repoName: String
    public var branch: String
    public var title: String
    public var agentLabel: String
    public var status: String // "running" | "waiting" | "ready" | "error"
    public var added: Int
    public var removed: Int
    public var filesCount: Int
    public var summary: String
    public var messages: [BotMessage]
    public var updatedAtText: String

    public init(
        id: String,
        botID: String,
        chatID: String = "",
        repoName: String,
        branch: String,
        title: String,
        agentLabel: String = "",
        status: String = "running",
        added: Int = 0,
        removed: Int = 0,
        filesCount: Int = 0,
        summary: String = "",
        messages: [BotMessage] = [],
        updatedAtText: String = ""
    ) {
        self.id = id
        self.botID = botID
        self.chatID = chatID
        self.repoName = repoName
        self.branch = branch
        self.title = title
        self.agentLabel = agentLabel
        self.status = status
        self.added = added
        self.removed = removed
        self.filesCount = filesCount
        self.summary = summary
        self.messages = messages
        self.updatedAtText = updatedAtText
    }
}

public struct BotGoalEntry: Identifiable, Hashable, Codable, Sendable {
    public var id: String
    public var atText: String
    public var plan: String
    public var progress: String
    public var finding: String

    public init(id: String = UUID().uuidString, atText: String = "", plan: String = "", progress: String = "", finding: String = "") {
        self.id = id
        self.atText = atText
        self.plan = plan
        self.progress = progress
        self.finding = finding
    }
}

public struct BotGoal: Identifiable, Hashable, Codable, Sendable {
    public var id: String
    public var objective: String
    public var status: String // "active" | "paused" | "stopped" | "done"
    public var helper: String
    public var runID: String
    public var error: String
    public var skill: String
    public var ask: String
    public var answer: String
    public var journal: [BotGoalEntry]

    public init(
        id: String,
        objective: String,
        status: String = "active",
        helper: String = "",
        runID: String = "",
        error: String = "",
        skill: String = "",
        ask: String = "",
        answer: String = "",
        journal: [BotGoalEntry] = []
    ) {
        self.id = id
        self.objective = objective
        self.status = status
        self.helper = helper
        self.runID = runID
        self.error = error
        self.skill = skill
        self.ask = ask
        self.answer = answer
        self.journal = journal
    }
}

public struct BotGoalBoard: Hashable, Codable, Sendable {
    public var mode: String // "passive" | "suggest" | "auto"
    public var limit: Int
    public var day: String
    public var used: Int
    public var goals: [BotGoal]

    public init(mode: String = "suggest", limit: Int = 6, day: String = "", used: Int = 0, goals: [BotGoal] = []) {
        self.mode = mode
        self.limit = limit
        self.day = day
        self.used = used
        self.goals = goals
    }
}

public struct BotModel: Identifiable, Hashable, Codable, Sendable {
    public var id: String
    public var name: String
    public var slug: String
    public var avatar: String
    public var purpose: String
    public var paused: Bool
    public var provider: String
    public var model: String
    public var effort: String
    public var permissionMode: String
    public var allowedRepos: [String]
    public var abilities: [String]
    public var tidyUp: Bool
    public var lookAround: Bool
    public var autoMemory: Bool
    public var whoCanAsk: [BotAllowedUser]
    public var connectors: [BotConnector]
    public var automations: [BotAutomation]
    public var items: [BotItem]
    public var chats: [BotChat]
    public var workers: [BotWorker]
    public var memories: [BotMemoryEntry]
    public var activity: [BotActivityEntry]
    public var soul: String
    public var heartbeat: String
    public var updatedAtText: String

    public var pendingItems: [BotItem] {
        items.filter(\.isPendingNeedsYou)
    }

    public var enabledChannelCount: Int {
        connectors.filter { $0.enabled && $0.isChannelKind }.count
    }

    public var providerEnum: AgentProvider {
        AgentProvider.from(apiID: provider)
    }

    public var latestPreviewText: String {
        if let msg = chats.first?.messages.last(where: { ($0.kind == "assistant" || $0.kind == "user") && !$0.text.isEmpty }) {
            return msg.text
                .replacingOccurrences(of: "**", with: "")
                .replacingOccurrences(of: "`", with: "")
                .replacingOccurrences(of: "\n", with: " ")
        }
        return purpose
    }

    public var latestTimeText: String {
        chats.first?.messages.last(where: { !$0.timeText.isEmpty })?.timeText ?? updatedAtText
    }

    /// Mirrors `bots.CheckSender` for checking whether a blocked sender has already been granted access.
    public func isSenderAllowed(channel: String, senderID: String, senderName: String = "") -> Bool {
        let wantID = senderID.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let wantName = senderName.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let wantChan = channel.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !wantID.isEmpty || !wantName.isEmpty else { return false }
        for u in whoCanAsk {
            if !u.channel.isEmpty && u.channel.lowercased() != wantChan { continue }
            if wantChan == "telegram" || wantChan == "feishu" {
                let rawID = senderID.trimmingCharacters(in: .whitespacesAndNewlines)
                let legacy = u.channel.isEmpty && u.role.lowercased() != "owner" && rawID == u.name &&
                    ((wantChan == "feishu" && rawID.hasPrefix("ou_")) || (wantChan == "telegram" && rawID.hasPrefix("tg:")))
                let bareTg = wantChan == "telegram" && wantID.hasPrefix("tg:") &&
                    (u.id.lowercased() == String(wantID.dropFirst(3)) || u.name.lowercased() == String(wantID.dropFirst(3)))
                if u.id.lowercased() == wantID || legacy || bareTg { return true }
            } else {
                if (!wantID.isEmpty && u.id.lowercased() == wantID) || (!wantName.isEmpty && u.name.lowercased() == wantName) {
                    return true
                }
            }
        }
        return false
    }

    public init(
        id: String,
        name: String,
        slug: String,
        avatar: String = "whale",
        purpose: String = "",
        paused: Bool = false,
        provider: String = "claude",
        model: String = "",
        effort: String = "",
        permissionMode: String = "Ask for approval",
        allowedRepos: [String] = [],
        abilities: [String] = [],
        tidyUp: Bool = true,
        lookAround: Bool = false,
        autoMemory: Bool = true,
        whoCanAsk: [BotAllowedUser] = [],
        connectors: [BotConnector] = [],
        automations: [BotAutomation] = [],
        items: [BotItem] = [],
        chats: [BotChat] = [],
        workers: [BotWorker] = [],
        memories: [BotMemoryEntry] = [],
        activity: [BotActivityEntry] = [],
        soul: String = "",
        heartbeat: String = "",
        updatedAtText: String = ""
    ) {
        self.id = id
        self.name = name
        self.slug = slug
        self.avatar = avatar
        self.purpose = purpose
        self.paused = paused
        self.provider = provider
        self.model = model
        self.effort = effort
        self.permissionMode = permissionMode
        self.allowedRepos = allowedRepos
        self.abilities = abilities
        self.tidyUp = tidyUp
        self.lookAround = lookAround
        self.autoMemory = autoMemory
        self.whoCanAsk = whoCanAsk
        self.connectors = connectors
        self.automations = automations
        self.items = items
        self.chats = chats
        self.workers = workers
        self.memories = memories
        self.activity = activity
        self.soul = soul
        self.heartbeat = heartbeat
        self.updatedAtText = updatedAtText
    }
}

public struct BotGroup: Identifiable, Hashable, Codable, Sendable {
    public var id: String
    public var name: String
    public var memberBotIDs: [String]
    public var replyMode: String // "mention" | "<coordinator_bot_id>"
    public var messages: [BotMessage]
    public var updatedAtText: String

    public init(
        id: String,
        name: String,
        memberBotIDs: [String],
        replyMode: String = "mention",
        messages: [BotMessage] = [],
        updatedAtText: String = ""
    ) {
        self.id = id
        self.name = name
        self.memberBotIDs = memberBotIDs
        self.replyMode = replyMode
        self.messages = messages
        self.updatedAtText = updatedAtText
    }
}

public struct BotQueuedMessage: Identifiable, Hashable, Codable, Sendable {
    public var id: String
    public var text: String
    public var sender: String
    public var createdAtText: String

    public init(id: String, text: String, sender: String = "", createdAtText: String = "") {
        self.id = id
        self.text = text
        self.sender = sender
        self.createdAtText = createdAtText
    }
}

public struct BotsSnapshot: Sendable {
    public var bots: [BotModel]
    public var groups: [BotGroup]
    public var goals: [String: BotGoalBoard]
    public var modes: [String: [BotPermissionOption]]
    public var connectorStatus: [String: String]
    public var activeRuns: [String]
    public var queues: [String: [BotQueuedMessage]]
    public var repos: [String]

    public init(
        bots: [BotModel] = [],
        groups: [BotGroup] = [],
        goals: [String: BotGoalBoard] = [:],
        modes: [String: [BotPermissionOption]] = [:],
        connectorStatus: [String: String] = [:],
        activeRuns: [String] = [],
        queues: [String: [BotQueuedMessage]] = [:],
        repos: [String] = []
    ) {
        self.bots = bots
        self.groups = groups
        self.goals = goals
        self.modes = modes
        self.connectorStatus = connectorStatus
        self.activeRuns = activeRuns
        self.queues = queues
        self.repos = repos
    }
}

public struct BotCreateDraft: Sendable {
    public var name: String
    public var purpose: String
    public var avatar: String
    public var templateID: String
    public var provider: AgentProvider
    public var model: String
    public var permissionMode: String
    public var allowedRepos: [String]

    public init(
        name: String = "",
        purpose: String = "",
        avatar: String = "otter",
        templateID: String = "",
        provider: AgentProvider = .claude,
        model: String = "",
        permissionMode: String = "Ask for approval",
        allowedRepos: [String] = []
    ) {
        self.name = name
        self.purpose = purpose
        self.avatar = avatar
        self.templateID = templateID
        self.provider = provider
        self.model = model
        self.permissionMode = permissionMode
        self.allowedRepos = allowedRepos
    }
}

public struct BotPatchDraft: Sendable {
    public var soul: String?
    public var heartbeat: String?
    public var provider: String?
    public var model: String?
    public var permissionMode: String?
    public var avatar: String?
    public var allowedRepos: [String]?
    public var toggleUpkeep: String?

    public init(
        soul: String? = nil,
        heartbeat: String? = nil,
        provider: String? = nil,
        model: String? = nil,
        permissionMode: String? = nil,
        avatar: String? = nil,
        allowedRepos: [String]? = nil,
        toggleUpkeep: String? = nil
    ) {
        self.soul = soul
        self.heartbeat = heartbeat
        self.provider = provider
        self.model = model
        self.permissionMode = permissionMode
        self.avatar = avatar
        self.allowedRepos = allowedRepos
        self.toggleUpkeep = toggleUpkeep
    }
}

public struct BotGoalChange: Sendable {
    public var action: String
    public var id: String?
    public var objective: String?
    public var helper: String?
    public var mode: String?
    public var limit: Int?
    public var text: String?

    public init(
        action: String,
        id: String? = nil,
        objective: String? = nil,
        helper: String? = nil,
        mode: String? = nil,
        limit: Int? = nil,
        text: String? = nil
    ) {
        self.action = action
        self.id = id
        self.objective = objective
        self.helper = helper
        self.mode = mode
        self.limit = limit
        self.text = text
    }
}

public struct BotPendingItemRef: Identifiable, Hashable, Sendable {
    public var id: String { "\(bot.id)::\(item.id)" }
    public let bot: BotModel
    public let item: BotItem
}

public struct BotTemplatePreset: Identifiable, Hashable, Sendable {
    public let id: String
    public let titleKey: String
    public let purposeKey: String
    public let avatar: String
    public let bgHex: String

    public static let all: [BotTemplatePreset] = [
        BotTemplatePreset(id: "release-ready", titleKey: "bots.tpl.release", purposeKey: "bots.tpl.releaseDesc", avatar: "whale", bgHex: "#CCFBF1"),
        BotTemplatePreset(id: "pr-reviewer", titleKey: "bots.tpl.review", purposeKey: "bots.tpl.reviewDesc", avatar: "owl", bgHex: "#E0E7FF"),
        BotTemplatePreset(id: "oncall-triage", titleKey: "bots.tpl.oncall", purposeKey: "bots.tpl.oncallDesc", avatar: "crab", bgHex: "#FFEDD5"),
        BotTemplatePreset(id: "custom", titleKey: "bots.tpl.custom", purposeKey: "bots.tpl.customDesc", avatar: "otter", bgHex: "#FEF3C7")
    ]
}

// MARK: - Unified Diff Builder (converts Go git.FileChange old/new content to DiffFile)

public enum BotDiffBuilder {
    private struct RawDiffEntry {
        let kind: DiffLine.Kind
        let oldLine: Int
        let newLine: Int
        let text: String
    }

    public static func buildDiffFile(
        name: String,
        path: String,
        changeKind: String,
        oldContent: String,
        newContent: String
    ) -> DiffFile {
        let oldLines = oldContent.isEmpty ? [] : oldContent.components(separatedBy: "\n")
        let newLines = newContent.isEmpty ? [] : newContent.components(separatedBy: "\n")

        let diff = newLines.difference(from: oldLines)
        var removedOffsets = Set<Int>()
        var insertedOffsets = Set<Int>()
        for change in diff {
            switch change {
            case .remove(let offset, _, _):
                removedOffsets.insert(offset)
            case .insert(let offset, _, _):
                insertedOffsets.insert(offset)
            }
        }

        // Count total insertions and deletions across the entire file before hunk filtering/capping.
        let totalAdded = insertedOffsets.count
        let totalDeleted = removedOffsets.count

        // Build full flat edit stream so edits past line 400 are always discovered and emitted in hunks.
        var entries: [RawDiffEntry] = []
        entries.reserveCapacity(oldLines.count + totalAdded)
        var oi = 0
        var ni = 0
        while oi < oldLines.count || ni < newLines.count {
            if oi < oldLines.count && removedOffsets.contains(oi) {
                entries.append(RawDiffEntry(kind: .deletion, oldLine: oi + 1, newLine: ni + 1, text: oldLines[oi]))
                oi += 1
            } else if ni < newLines.count && insertedOffsets.contains(ni) {
                entries.append(RawDiffEntry(kind: .addition, oldLine: oi + 1, newLine: ni + 1, text: newLines[ni]))
                ni += 1
            } else if oi < oldLines.count && ni < newLines.count {
                entries.append(RawDiffEntry(kind: .context, oldLine: oi + 1, newLine: ni + 1, text: newLines[ni]))
                oi += 1
                ni += 1
            } else if oi < oldLines.count {
                entries.append(RawDiffEntry(kind: .deletion, oldLine: oi + 1, newLine: ni + 1, text: oldLines[oi]))
                oi += 1
            } else {
                entries.append(RawDiffEntry(kind: .addition, oldLine: oi + 1, newLine: ni + 1, text: newLines[ni]))
                ni += 1
            }
        }

        // Group changed indices into merged unified hunks with +/-3 lines of surrounding context.
        let contextRadius = 3
        var hunkRanges: [ClosedRange<Int>] = []
        for idx in entries.indices where entries[idx].kind != .context {
            let start = max(0, idx - contextRadius)
            let end = min(entries.count - 1, idx + contextRadius)
            if let last = hunkRanges.last, start <= last.upperBound + 1 {
                hunkRanges[hunkRanges.count - 1] = last.lowerBound...max(last.upperBound, end)
            } else {
                hunkRanges.append(start...end)
            }
        }

        let maxEmittedLines = 400
        var lines: [DiffLine] = []
        var firstHunkHeader = "@@ -0,0 +0,0 @@"

        for (hunkIndex, range) in hunkRanges.enumerated() {
            var oldCount = 0
            var newCount = 0
            for idx in range {
                switch entries[idx].kind {
                case .context:
                    oldCount += 1
                    newCount += 1
                case .deletion:
                    oldCount += 1
                case .addition:
                    newCount += 1
                }
            }
            let firstEntry = entries[range.lowerBound]
            let oldStart = oldCount > 0 ? firstEntry.oldLine : max(0, firstEntry.oldLine - 1)
            let newStart = newCount > 0 ? firstEntry.newLine : max(0, firstEntry.newLine - 1)
            let header = "@@ -\(oldStart),\(oldCount) +\(newStart),\(newCount) @@"
            if hunkIndex == 0 {
                firstHunkHeader = header
            } else {
                guard lines.count < maxEmittedLines else { break }
                lines.append(DiffLine(kind: .context, lineNumber: 0, text: header))
            }

            for idx in range {
                guard lines.count < maxEmittedLines else { break }
                let entry = entries[idx]
                let lineNum = entry.kind == .deletion ? entry.oldLine : entry.newLine
                lines.append(DiffLine(kind: entry.kind, lineNumber: lineNum, text: entry.text))
            }
            if lines.count >= maxEmittedLines { break }
        }

        let displayName = name.isEmpty ? URL(fileURLWithPath: path).lastPathComponent : name
        return DiffFile(
            id: path.isEmpty ? displayName : path,
            name: displayName,
            path: path.isEmpty ? displayName : path,
            changeKind: changeKind.isEmpty ? "M" : changeKind,
            added: totalAdded,
            deleted: totalDeleted,
            hunkHeader: firstHunkHeader,
            lines: lines
        )
    }
}
