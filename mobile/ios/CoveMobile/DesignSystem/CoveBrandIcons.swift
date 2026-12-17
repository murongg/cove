import SwiftUI

/// Cove "Worktree Fork" emblem rendered from the verbatim desktop SVG asset
/// (`icons.logo` in `internal/ui/icons.go`).
public struct CoveLogoMark: View {
    public var size: CGFloat = 24

    public init(size: CGFloat = 24) {
        self.size = size
    }

    public var body: some View {
        Image("cove-logo")
            .resizable()
            .renderingMode(.original)
            .scaledToFit()
            .frame(width: size, height: size)
            .accessibilityHidden(true)
    }
}

/// Official desktop vendor brand marks sourced verbatim from `internal/ui/icons.go`
/// (Claude, Codex, Antigravity, OpenCode, Hermes).
public struct ProviderBrandIcon: View {
    public let provider: AgentProvider
    public var size: CGFloat = 16

    @Environment(\.covePalette) private var pal

    public init(provider: AgentProvider, size: CGFloat = 16) {
        self.provider = provider
        self.size = size
    }

    public var body: some View {
        Group {
            if let asset = provider.assetName {
                Image(asset)
                    .resizable()
                    .renderingMode(provider.isTemplateIcon ? .template : .original)
                    .scaledToFit()
                    .foregroundStyle(pal.text)
            } else if provider == .kimi {
                KimiBrandMark(color: pal.text)
            } else if provider == .dsh {
                DSHBrandMark(color: pal.text)
            } else if provider == .droid {
                DroidBrandMark(color: pal.text)
            } else {
                Image(systemName: "terminal")
                    .resizable()
                    .scaledToFit()
                    .foregroundStyle(pal.text)
            }
        }
        .frame(width: size, height: size)
        .accessibilityHidden(true)
    }
}

/// Rounded square provider avatar with optional live status corner pip.
public struct ProviderAvatarBadge: View {
    public let provider: AgentProvider
    public var status: ThreadStatus? = nil
    public var size: CGFloat = 32

    @Environment(\.covePalette) private var pal

    public init(provider: AgentProvider, status: ThreadStatus? = nil, size: CGFloat = 32) {
        self.provider = provider
        self.status = status
        self.size = size
    }

    public var body: some View {
        ZStack(alignment: .bottomTrailing) {
            RoundedRectangle(cornerRadius: 9, style: .continuous)
                .fill(pal.surfaceMuted)
                .overlay(
                    RoundedRectangle(cornerRadius: 9, style: .continuous)
                        .strokeBorder(pal.borderSubtle, lineWidth: 1)
                )
                .overlay {
                    ProviderBrandIcon(provider: provider, size: size * 0.54)
                }
                .frame(width: size, height: size)

            if let status {
                Circle()
                    .fill(pipColor(for: status))
                    .frame(width: 9, height: 9)
                    .overlay(Circle().strokeBorder(pal.surface, lineWidth: 2))
                    .offset(x: 2, y: 2)
                    .modifier(ConditionalPulse(active: status == .running))
            }
        }
    }

    private func pipColor(for status: ThreadStatus) -> Color {
        switch status {
        case .waiting: pal.warning
        case .running: pal.text
        case .ready: pal.success
        }
    }
}

private struct KimiBrandMark: View {
    let color: Color

    var body: some View {
        Canvas { ctx, sz in
            let w = min(sz.width, sz.height)
            let stroke = StrokeStyle(lineWidth: w * 0.13, lineCap: .round, lineJoin: .round)
            var p = Path()
            p.move(to: CGPoint(x: w * 0.25, y: w * 0.18))
            p.addLine(to: CGPoint(x: w * 0.25, y: w * 0.82))
            p.move(to: CGPoint(x: w * 0.72, y: w * 0.20))
            p.addLine(to: CGPoint(x: w * 0.29, y: w * 0.52))
            p.move(to: CGPoint(x: w * 0.36, y: w * 0.47))
            p.addLine(to: CGPoint(x: w * 0.76, y: w * 0.82))
            ctx.stroke(p, with: .color(color), style: stroke)
            let r = w * 0.085
            let dot = Path(ellipseIn: CGRect(x: w * 0.77 - r, y: w * 0.24 - r, width: r * 2, height: r * 2))
            ctx.fill(dot, with: .color(color.opacity(0.45)))
        }
    }
}

private struct DSHBrandMark: View {
    let color: Color

    var body: some View {
        Canvas { ctx, sz in
            let w = min(sz.width, sz.height)
            let stroke = StrokeStyle(lineWidth: w * 0.13, lineCap: .round, lineJoin: .round)
            var d = Path()
            d.move(to: CGPoint(x: w * 0.22, y: w * 0.22))
            d.addLine(to: CGPoint(x: w * 0.50, y: w * 0.22))
            d.addCurve(
                to: CGPoint(x: w * 0.82, y: w * 0.50),
                control1: CGPoint(x: w * 0.76, y: w * 0.22),
                control2: CGPoint(x: w * 0.82, y: w * 0.36)
            )
            d.addCurve(
                to: CGPoint(x: w * 0.50, y: w * 0.78),
                control1: CGPoint(x: w * 0.82, y: w * 0.64),
                control2: CGPoint(x: w * 0.76, y: w * 0.78)
            )
            d.addLine(to: CGPoint(x: w * 0.22, y: w * 0.78))
            d.closeSubpath()
            ctx.stroke(d, with: .color(color), style: stroke)
            let inner = Path(roundedRect: CGRect(x: w * 0.40, y: w * 0.43, width: w * 0.22, height: w * 0.14), cornerRadius: w * 0.07)
            ctx.fill(inner, with: .color(color.opacity(0.42)))
        }
    }
}

private struct DroidBrandMark: View {
    let color: Color

    var body: some View {
        Canvas { ctx, sz in
            let w = min(sz.width, sz.height)
            let stroke = StrokeStyle(lineWidth: w * 0.11, lineCap: .round, lineJoin: .round)
            var stem = Path()
            stem.move(to: CGPoint(x: w * 0.50, y: w * 0.14))
            stem.addLine(to: CGPoint(x: w * 0.50, y: w * 0.28))
            ctx.stroke(stem, with: .color(color), style: stroke)

            let head = Path(roundedRect: CGRect(x: w * 0.16, y: w * 0.28, width: w * 0.68, height: w * 0.54), cornerRadius: w * 0.14)
            ctx.stroke(head, with: .color(color), style: stroke)

            let visor = Path(roundedRect: CGRect(x: w * 0.29, y: w * 0.45, width: w * 0.42, height: w * 0.19), cornerRadius: w * 0.095)
            ctx.fill(visor, with: .color(color.opacity(0.28)))

            let r = w * 0.055
            let leftEye = Path(ellipseIn: CGRect(x: w * 0.40 - r, y: w * 0.545 - r, width: r * 2, height: r * 2))
            let rightEye = Path(ellipseIn: CGRect(x: w * 0.60 - r, y: w * 0.545 - r, width: r * 2, height: r * 2))
            ctx.fill(leftEye, with: .color(color))
            ctx.fill(rightEye, with: .color(color))
        }
    }
}

private struct ConditionalPulse: ViewModifier {
    let active: Bool
    func body(content: Content) -> some View {
        if active {
            content.coveLivePulse()
        } else {
            content
        }
    }
}

/// Official rounded connector brand icon matching desktop `renderBotAppIcon` in
/// `internal/ui/bots_avatars.go` verbatim (all 25 official SVGs + tile backgrounds + inset ratios).
public struct BotConnectorIconView: View {
    public let kind: String
    public var size: CGFloat = 34

    @Environment(\.covePalette) private var pal

    public init(kind: String, size: CGFloat = 34) {
        self.kind = kind
        self.size = size
    }

    private struct Spec {
        let assetName: String
        let tileBgHex: String
        let insetRatio: CGFloat
    }

    private static let specs: [String: Spec] = [
        "github":     Spec(assetName: "connector-github",     tileBgHex: "#FFFFFF", insetRatio: 0.16),
        "vercel":     Spec(assetName: "connector-vercel",     tileBgHex: "#09090B", insetRatio: 0.22),
        "cloudflare": Spec(assetName: "connector-cloudflare", tileBgHex: "#FFFFFF", insetRatio: 0.12),
        "supabase":   Spec(assetName: "connector-supabase",   tileBgHex: "#16221C", insetRatio: 0.19),
        "neon":       Spec(assetName: "connector-neon",       tileBgHex: "#0C1714", insetRatio: 0.19),
        "netlify":    Spec(assetName: "connector-netlify",    tileBgHex: "#FFFFFF", insetRatio: 0.17),
        "gitlab":     Spec(assetName: "connector-gitlab",     tileBgHex: "#FFFFFF", insetRatio: 0.15),
        "context7":   Spec(assetName: "connector-context7",   tileBgHex: "#052E23", insetRatio: 0.18),
        "slack":      Spec(assetName: "connector-slack",      tileBgHex: "#FFFFFF", insetRatio: 0.17),
        "sentry":     Spec(assetName: "connector-sentry",     tileBgHex: "#FFFFFF", insetRatio: 0.17),
        "datadog":    Spec(assetName: "connector-datadog",    tileBgHex: "#FFFFFF", insetRatio: 0.14),
        "posthog":    Spec(assetName: "connector-posthog",    tileBgHex: "#FFFFFF", insetRatio: 0.12),
        "linear":     Spec(assetName: "connector-linear",     tileBgHex: "#FFFFFF", insetRatio: 0.17),
        "atlassian":  Spec(assetName: "connector-atlassian",  tileBgHex: "#FFFFFF", insetRatio: 0.18),
        "notion":     Spec(assetName: "connector-notion",     tileBgHex: "#FFFFFF", insetRatio: 0.16),
        "clickup":    Spec(assetName: "connector-clickup",    tileBgHex: "#FFFFFF", insetRatio: 0.17),
        "feishu":     Spec(assetName: "connector-feishu",     tileBgHex: "#FFFFFF", insetRatio: 0.15),
        "telegram":   Spec(assetName: "connector-telegram",   tileBgHex: "#FFFFFF", insetRatio: 0.12),
        "discord":    Spec(assetName: "connector-discord",    tileBgHex: "#FFFFFF", insetRatio: 0.16),
        "google":     Spec(assetName: "connector-google",     tileBgHex: "#FFFFFF", insetRatio: 0.18),
        "intercom":   Spec(assetName: "connector-intercom",   tileBgHex: "#1F8DED", insetRatio: 0.20),
        "zendesk":    Spec(assetName: "connector-zendesk",    tileBgHex: "#03363D", insetRatio: 0.21),
        "composio":   Spec(assetName: "connector-composio",   tileBgHex: "#0F172A", insetRatio: 0.18),
        "webhook":    Spec(assetName: "connector-webhook",    tileBgHex: "#1E293B", insetRatio: 0.20),
        "mcp":        Spec(assetName: "connector-mcp",        tileBgHex: "#18181B", insetRatio: 0.19)
    ]

    public var body: some View {
        let key = kind.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let spec = Self.specs[key] ?? Self.specs["mcp"]!
        let radius = size * 0.26
        let rawInner = size * (1 - 2 * spec.insetRatio)
        let inner = rawInner < 10 ? size * 0.7 : rawInner

        ZStack {
            RoundedRectangle(cornerRadius: radius, style: .continuous)
                .fill(Color(hexString: spec.tileBgHex) ?? .white)
                .overlay(
                    RoundedRectangle(cornerRadius: radius, style: .continuous)
                        .strokeBorder(pal.borderSubtle, lineWidth: 1)
                )

            Image(spec.assetName)
                .resizable()
                .renderingMode(.original)
                .scaledToFit()
                .frame(width: inner, height: inner)
        }
        .frame(width: size, height: size)
        .clipShape(RoundedRectangle(cornerRadius: radius, style: .continuous))
        .accessibilityHidden(true)
    }
}
