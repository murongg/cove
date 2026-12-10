import SwiftUI
import UIKit

/// Restrained desktop-aligned motion constants calibrated 1:1 with `internal/components/motion.go`.
public enum CoveMotion {
    /// Hover, color, border, and subtle press feedback (130ms easeOut).
    public static let fast = Animation.easeOut(duration: 0.13)

    /// Non-positional opacity fades (140ms easeOut).
    public static let fade = Animation.easeOut(duration: 0.14)

    /// Tactile micro-interactions: sliding segmented thumb, chevron rotation, switch thumb (220ms, 0.08 bounce).
    public static let spring = Animation.spring(duration: 0.22, bounce: 0.08)

    /// Overlays, popovers, toasts, floating pills, and bottom sheets (200ms, 0.05 bounce).
    public static let panel = Animation.spring(duration: 0.20, bounce: 0.05)

    /// Collapsible disclosure bodies (reasoning trace, tool details, plan checklist).
    public static let disclosure = Animation.easeOut(duration: 0.16)

    /// Removable chips entering/leaving composer.
    public static let chip = Animation.easeOut(duration: 0.14)
}

/// Tactile press-scale button style mirroring `components.PressScale(0.97)` + subtle iOS haptic.
public struct CovePressButtonStyle: ButtonStyle {
    public var pressedScale: CGFloat
    public var haptic: Bool

    public init(pressedScale: CGFloat = 0.97, haptic: Bool = false) {
        self.pressedScale = pressedScale
        self.haptic = haptic
    }

    public func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .scaleEffect(configuration.isPressed ? pressedScale : 1.0)
            .opacity(configuration.isPressed ? 0.92 : 1.0)
            .animation(CoveMotion.fast, value: configuration.isPressed)
            .onChange(of: configuration.isPressed) { _, pressed in
                if pressed && haptic {
                    UIImpactFeedbackGenerator(style: .light).impactOccurred()
                }
            }
    }
}

/// Crisp rotating monochrome arc matching Cove desktop's `ui.Spinner()`.
public struct CoveSpinner: View {
    public var size: CGFloat = 11
    public var lineWidth: CGFloat = 1.6
    @State private var rotating = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    public init(size: CGFloat = 11, lineWidth: CGFloat = 1.6) {
        self.size = size
        self.lineWidth = lineWidth
    }

    public var body: some View {
        Circle()
            .trim(from: 0.08, to: 0.78)
            .stroke(style: StrokeStyle(lineWidth: lineWidth, lineCap: .round))
            .frame(width: size, height: size)
            .rotationEffect(.degrees(rotating ? 360 : 0))
            .onAppear {
                guard !reduceMotion else { return }
                withAnimation(.linear(duration: 0.76).repeatForever(autoreverses: false)) {
                    rotating = true
                }
            }
    }
}

/// Continuous 1480ms cosine-wave breathing opacity (0.48...1.0) matching `components.LivePulseOpacity()`.
public struct CoveLivePulseModifier: ViewModifier {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    public func body(content: Content) -> some View {
        if reduceMotion {
            content
        } else {
            TimelineView(.animation(minimumInterval: 1.0 / 30.0)) { context in
                let t = context.date.timeIntervalSinceReferenceDate
                let phase = (t.truncatingRemainder(dividingBy: 1.48)) / 1.48
                let wave = 0.5 * (1.0 + cos(phase * 2.0 * .pi))
                content.opacity(0.48 + 0.52 * wave)
            }
        }
    }
}

/// Metallic light-sweep shimmer (1900ms, 105deg) matching `components.TextShimmer`.
public struct CoveTextShimmer: View {
    public let text: String
    public var font: Font
    public var monospaced: Bool = false

    @Environment(\.covePalette) private var pal
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    public init(_ text: String, font: Font = .system(size: 12, weight: .medium), monospaced: Bool = false) {
        self.text = text
        self.font = font
        self.monospaced = monospaced
    }

    public var body: some View {
        let baseText = Text(text)
            .font(monospaced ? font.monospaced() : font)
            .lineLimit(1)

        if reduceMotion {
            baseText.foregroundStyle(pal.textMuted)
        } else {
            TimelineView(.animation(minimumInterval: 1.0 / 30.0)) { context in
                let t = context.date.timeIntervalSinceReferenceDate
                let p = (t.truncatingRemainder(dividingBy: 1.90)) / 1.90
                let center = -0.25 + p * 1.50
                let hiColor = pal.isDark ? Color.white : pal.text

                let lo = min(1.0, max(0.0, center - 0.24))
                let mid = min(1.0, max(lo, center))
                let hi = min(1.0, max(mid, center + 0.24))

                baseText
                    .foregroundStyle(pal.textMuted)
                    .overlay {
                        baseText
                            .foregroundStyle(hiColor)
                            .mask {
                                LinearGradient(
                                    stops: [
                                        .init(color: .clear, location: lo),
                                        .init(color: .white, location: mid),
                                        .init(color: .clear, location: hi)
                                    ],
                                    startPoint: UnitPoint(x: 0, y: 0.3),
                                    endPoint: UnitPoint(x: 1, y: 0.7)
                                )
                            }
                    }
            }
        }
    }
}

/// Right-pointing chevron that springs smoothly 0° <-> 90° matching `components.AnimatedChevron`.
public struct CoveAnimatedChevron: View {
    public let isExpanded: Bool
    public var size: CGFloat = 11

    public init(isExpanded: Bool, size: CGFloat = 11) {
        self.isExpanded = isExpanded
        self.size = size
    }

    public var body: some View {
        Image(systemName: "chevron.right")
            .font(.system(size: size, weight: .semibold))
            .rotationEffect(.degrees(isExpanded ? 90 : 0))
            .animation(CoveMotion.spring, value: isExpanded)
    }
}

public extension View {
    func coveLivePulse() -> some View {
        modifier(CoveLivePulseModifier())
    }
}
