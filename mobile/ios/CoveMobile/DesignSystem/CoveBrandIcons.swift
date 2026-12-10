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
