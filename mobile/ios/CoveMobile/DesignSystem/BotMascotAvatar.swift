import SwiftUI

/// Parsed Cove Bot avatar specification compatible with desktop `internal/ui/bots_avatars.go`:
/// - `"whale"`
/// - `"whale:#CCFBF1"`
/// - `"badge:🚀:#CFEAFE"` / `"emoji:🚀:#CFEAFE"` / `"text:QA:#E0E7FF"`
public struct BotAvatarSpec: Equatable, Sendable {
    public enum Kind: String, Sendable {
        case mascot
        case badge
    }

    public let kind: Kind
    public let mascotID: String
    public let badgeText: String
    public let bgHex: String

    public static let swatches: [String] = [
        "#CFEAFE", "#CCFBF1", "#DCFCE7", "#FEF3C7", "#FFEDD5",
        "#FCE7F3", "#F3E8FF", "#E0E7FF", "#E2E8F0", "#1E293B"
    ]

    public static let mascotIDs: [String] = [
        "whale", "owl", "crab", "penguin", "otter", "seal",
        "octopus", "starfish", "fox", "cat", "bear", "robot"
    ]

    public static func defaultBgHex(for mascotID: String) -> String {
        switch mascotID {
        case "penguin": "#CFEAFE"
        case "whale": "#CCFBF1"
        case "otter": "#FEF3C7"
        case "seal": "#E2E8F0"
        case "octopus": "#F3E8FF"
        case "owl": "#E0E7FF"
        case "crab": "#FFEDD5"
        case "starfish": "#FEF9C3"
        case "fox": "#FFEDD5"
        case "cat": "#FCE7F3"
        case "bear": "#FDE68A"
        case "robot": "#DBEAFE"
        default: "#CCFBF1"
        }
    }

    public static func parse(_ raw: String) -> BotAvatarSpec {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        for prefix in ["badge:", "emoji:", "text:"] {
            if trimmed.hasPrefix(prefix) {
                let rest = String(trimmed.dropFirst(prefix.count))
                var glyph = rest
                var bg = "#CFEAFE"
                if let range = rest.range(of: ":#", options: .backwards) {
                    glyph = String(rest[..<range.lowerBound]).trimmingCharacters(in: .whitespaces)
                    bg = String(rest[range.lowerBound...]).dropFirst().trimmingCharacters(in: .whitespaces)
                }
                return BotAvatarSpec(kind: .badge, mascotID: "whale", badgeText: glyph.isEmpty ? "🤖" : glyph, bgHex: bg)
            }
        }
        var id = trimmed
        var bg = ""
        if let range = trimmed.range(of: ":#") {
            id = String(trimmed[..<range.lowerBound]).trimmingCharacters(in: .whitespaces)
            bg = String(trimmed[range.lowerBound...]).dropFirst().trimmingCharacters(in: .whitespaces)
        }
        if !mascotIDs.contains(id) { id = "whale" }
        if bg.isEmpty { bg = defaultBgHex(for: id) }
        return BotAvatarSpec(kind: .mascot, mascotID: id, badgeText: "", bgHex: bg)
    }

    public static func encodeMascot(_ mascotID: String, bgHex: String) -> String {
        let cleanBg = bgHex.trimmingCharacters(in: .whitespacesAndNewlines)
        if cleanBg.isEmpty || cleanBg.caseInsensitiveCompare(defaultBgHex(for: mascotID)) == .orderedSame {
            return mascotID
        }
        return "\(mascotID):\(cleanBg)"
    }

    public var bgColor: Color {
        Color(hexString: bgHex) ?? Color(hex: 0xCCFBF1)
    }
}

private extension Color {
    init?(hexString: String) {
        let cleaned = hexString.trimmingCharacters(in: .whitespacesAndNewlines).replacingOccurrences(of: "#", with: "")
        guard cleaned.count == 6, let value = UInt32(cleaned, radix: 16) else { return nil }
        self.init(hex: value)
    }
}

/// Official Cove Bot mascot avatar tile matching desktop `internal/ui/bots_avatars.go`.
public struct BotMascotAvatarView: View {
    public let avatarSpec: String
    public var size: CGFloat = 40
    public var statusColor: Color? = nil
    public var paused: Bool = false

    @Environment(\.covePalette) private var pal

    public init(avatarSpec: String, size: CGFloat = 40, statusColor: Color? = nil, paused: Bool = false) {
        self.avatarSpec = avatarSpec
        self.size = size
        self.statusColor = statusColor
        self.paused = paused
    }

    public var body: some View {
        let spec = BotAvatarSpec.parse(avatarSpec)
        let radius = size * 0.28

        ZStack(alignment: .bottomTrailing) {
            ZStack {
                spec.bgColor
                if spec.kind == .badge {
                    Text(spec.badgeText)
                        .font(.system(size: size * (spec.badgeText.count <= 1 ? 0.50 : 0.36), weight: .semibold))
                        .foregroundStyle(spec.bgHex.caseInsensitiveCompare("#1E293B") == .orderedSame ? Color(hex: 0xF8FAFC) : Color(hex: 0x0F172A))
                } else {
                    MascotVectorCanvas(mascotID: spec.mascotID)
                        .frame(width: size * 0.92, height: size * 0.92)
                }
            }
            .frame(width: size, height: size)
            .clipShape(RoundedRectangle(cornerRadius: radius, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: radius, style: .continuous)
                    .strokeBorder(pal.borderSubtle, lineWidth: 1)
            )
            .saturation(paused ? 0.2 : 1.0)
            .opacity(paused ? 0.72 : 1.0)

            if let statusColor {
                let dotSize = max(9, size * 0.25)
                Circle()
                    .fill(statusColor)
                    .frame(width: dotSize, height: dotSize)
                    .overlay(Circle().strokeBorder(pal.surface, lineWidth: 2))
                    .offset(x: 2, y: 2)
            }
        }
        .accessibilityHidden(true)
    }
}

/// Overlapping dual-avatar cluster for multi-bot groups.
public struct BotGroupAvatarStack: View {
    public let avatars: [String]
    public var size: CGFloat = 42

    @Environment(\.covePalette) private var pal

    public init(avatars: [String], size: CGFloat = 42) {
        self.avatars = avatars
        self.size = size
    }

    public var body: some View {
        let first = avatars.first ?? "whale"
        let second = avatars.dropFirst().first ?? first
        let tile = size * 0.67
        ZStack {
            BotMascotAvatarView(avatarSpec: second, size: tile)
                .overlay(
                    RoundedRectangle(cornerRadius: tile * 0.28, style: .continuous)
                        .strokeBorder(pal.surface, lineWidth: 2)
                )
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottomTrailing)

            BotMascotAvatarView(avatarSpec: first, size: tile)
                .overlay(
                    RoundedRectangle(cornerRadius: tile * 0.28, style: .continuous)
                        .strokeBorder(pal.surface, lineWidth: 2)
                )
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        }
        .frame(width: size, height: size)
    }
}

/// Native SwiftUI Canvas implementation of Cove's 12 unified 64x64 mascot silhouettes.
private struct MascotVectorCanvas: View {
    let mascotID: String

    var body: some View {
        Canvas { ctx, sz in
            let s = min(sz.width, sz.height) / 64.0
            func pt(_ x: CGFloat, _ y: CGFloat) -> CGPoint { CGPoint(x: x * s, y: y * s) }
            func rect(_ x: CGFloat, _ y: CGFloat, _ w: CGFloat, _ h: CGFloat) -> CGRect {
                CGRect(x: x * s, y: y * s, width: w * s, height: h * s)
            }
            func circle(_ cx: CGFloat, _ cy: CGFloat, _ r: CGFloat, _ color: Color) {
                ctx.fill(Path(ellipseIn: rect(cx - r, cy - r, r * 2, r * 2)), with: .color(color))
            }
            func ellipse(_ cx: CGFloat, _ cy: CGFloat, _ rx: CGFloat, _ ry: CGFloat, _ color: Color) {
                ctx.fill(Path(ellipseIn: rect(cx - rx, cy - ry, rx * 2, ry * 2)), with: .color(color))
            }
            func bustPath(topY: CGFloat, leftX: CGFloat = 12, rightX: CGFloat = 52, shoulderY: CGFloat = 56) -> Path {
                var p = Path()
                p.move(to: pt(leftX, shoulderY))
                p.addCurve(to: pt(32, topY), control1: pt(leftX, topY + (shoulderY - topY) * 0.36), control2: pt(leftX + 8, topY))
                p.addCurve(to: pt(rightX, shoulderY), control1: pt(rightX - 8, topY), control2: pt(rightX, topY + (shoulderY - topY) * 0.36))
                p.addLine(to: pt(rightX, 64))
                p.addLine(to: pt(leftX, 64))
                p.closeSubpath()
                return p
            }
            func drawGlossyEyes(cy: CGFloat = 35.5, dx: CGFloat = 7.5, r: CGFloat = 3.0) {
                circle(32 - dx, cy, r, Color(hex: 0x0F172A))
                circle(32 + dx, cy, r, Color(hex: 0x0F172A))
                circle(32 - dx - 1.0, cy - 1.0, 1.05, .white)
                circle(32 + dx - 1.0, cy - 1.0, 1.05, .white)
            }
            func drawCheeks(cy: CGFloat = 41.5, dx: CGFloat = 13.5, opacity: Double = 0.40) {
                ellipse(32 - dx, cy, 3.2, 1.8, Color(hex: 0xFB7185, opacity: opacity))
                ellipse(32 + dx, cy, 3.2, 1.8, Color(hex: 0xFB7185, opacity: opacity))
            }
            func drawSmile(y: CGFloat, depth: CGFloat, color: Color, width: CGFloat = 2.1) {
                var p = Path()
                p.move(to: pt(28.8, y))
                p.addQuadCurve(to: pt(35.2, y), control: pt(32, y + depth))
                ctx.stroke(p, with: .color(color), style: StrokeStyle(lineWidth: width * s, lineCap: .round))
            }

            switch mascotID {
            case "whale":
                var spout = Path()
                spout.move(to: pt(32, 16)); spout.addLine(to: pt(32, 10))
                spout.move(to: pt(29, 14)); spout.addCurve(to: pt(23, 11), control1: pt(29, 10), control2: pt(25, 9))
                spout.move(to: pt(35, 14)); spout.addCurve(to: pt(41, 11), control1: pt(35, 10), control2: pt(39, 9))
                ctx.stroke(spout, with: .color(Color(hex: 0x0EA5E9)), style: StrokeStyle(lineWidth: 2.2 * s, lineCap: .round))
                ctx.fill(bustPath(topY: 16, leftX: 11, rightX: 53, shoulderY: 54), with: .color(Color(hex: 0x0F766E)))
                ctx.fill(bustPath(topY: 37, leftX: 18, rightX: 46, shoulderY: 53), with: .color(Color(hex: 0xF0FDFA)))
                drawCheeks(cy: 41.5, dx: 14, opacity: 0.38)
                drawGlossyEyes(cy: 36)
                drawSmile(y: 43, depth: 3.5, color: Color(hex: 0x0F766E))

            case "owl":
                var earL = Path(); earL.move(to: pt(16, 14)); earL.addLine(to: pt(23, 22)); earL.addLine(to: pt(14, 22)); earL.closeSubpath()
                var earR = Path(); earR.move(to: pt(48, 14)); earR.addLine(to: pt(41, 22)); earR.addLine(to: pt(50, 22)); earR.closeSubpath()
                ctx.fill(earL, with: .color(Color(hex: 0x4338CA)))
                ctx.fill(earR, with: .color(Color(hex: 0x4338CA)))
                ctx.fill(bustPath(topY: 16), with: .color(Color(hex: 0x4F46E5)))
                ctx.fill(bustPath(topY: 39, leftX: 20, rightX: 44, shoulderY: 52), with: .color(Color(hex: 0xE0E7FF)))
                circle(24.5, 34.5, 7.5, .white)
                circle(39.5, 34.5, 7.5, .white)
                drawGlossyEyes(cy: 34.5, dx: 7.5, r: 3.2)
                var beak = Path(); beak.move(to: pt(29, 40.5)); beak.addLine(to: pt(32, 45)); beak.addLine(to: pt(35, 40.5)); beak.closeSubpath()
                ctx.fill(beak, with: .color(Color(hex: 0xF59E0B)))

            case "crab":
                circle(16, 21, 6.5, Color(hex: 0xEA580C))
                circle(48, 21, 6.5, Color(hex: 0xEA580C))
                ctx.fill(bustPath(topY: 20, leftX: 11, rightX: 53, shoulderY: 56), with: .color(Color(hex: 0xF97316)))
                ctx.fill(bustPath(topY: 41, leftX: 20, rightX: 44, shoulderY: 54), with: .color(Color(hex: 0xFED7AA)))
                drawCheeks(cy: 41.5, dx: 13.5, opacity: 0.45)
                drawGlossyEyes(cy: 36)
                drawSmile(y: 42.5, depth: 3.5, color: Color(hex: 0x7C2D12))

            case "penguin":
                ctx.fill(bustPath(topY: 15), with: .color(Color(hex: 0x1E293B)))
                ctx.fill(bustPath(topY: 27, leftX: 18, rightX: 46, shoulderY: 52), with: .color(Color(hex: 0xFFFBEB)))
                drawCheeks(cy: 41.5, dx: 13.5, opacity: 0.38)
                drawGlossyEyes(cy: 36)
                var beak = Path(); beak.move(to: pt(28.5, 40.5)); beak.addQuadCurve(to: pt(35.5, 40.5), control: pt(32, 46)); beak.closeSubpath()
                ctx.fill(beak, with: .color(Color(hex: 0xF59E0B)))

            case "otter":
                circle(16.5, 23.5, 6, Color(hex: 0x92400E)); circle(47.5, 23.5, 6, Color(hex: 0x92400E))
                circle(16.5, 23.5, 3, Color(hex: 0xD97706)); circle(47.5, 23.5, 3, Color(hex: 0xD97706))
                ctx.fill(bustPath(topY: 16), with: .color(Color(hex: 0xB45309)))
                ellipse(32, 43, 14, 11, Color(hex: 0xFEF3C7))
                drawCheeks()
                drawGlossyEyes()
                ellipse(32, 40.5, 3.6, 2.4, Color(hex: 0x1C1917))
                drawSmile(y: 44.5, depth: 2.8, color: Color(hex: 0x78350F))

            case "seal":
                ctx.fill(bustPath(topY: 16), with: .color(Color(hex: 0x64748B)))
                ellipse(32, 45, 14.5, 11, Color(hex: 0xF8FAFC))
                drawCheeks()
                drawGlossyEyes()
                ellipse(32, 40.5, 3.5, 2.3, Color(hex: 0x0F172A))
                drawSmile(y: 44.5, depth: 2.5, color: Color(hex: 0x334155))

            case "octopus":
                ctx.fill(bustPath(topY: 15, shoulderY: 54), with: .color(Color(hex: 0x9333EA)))
                circle(20, 56, 5, Color(hex: 0xC084FC, opacity: 0.55))
                circle(32, 57, 5, Color(hex: 0xC084FC, opacity: 0.55))
                circle(44, 56, 5, Color(hex: 0xC084FC, opacity: 0.55))
                drawCheeks(opacity: 0.5)
                drawGlossyEyes()
                drawSmile(y: 42, depth: 3.5, color: Color(hex: 0x1E1B4B))

            case "starfish":
                var star = Path()
                star.move(to: pt(32, 10)); star.addLine(to: pt(39, 24)); star.addLine(to: pt(54, 27))
                star.addLine(to: pt(44, 38)); star.addLine(to: pt(48, 64)); star.addLine(to: pt(16, 64))
                star.addLine(to: pt(20, 38)); star.addLine(to: pt(10, 27)); star.addLine(to: pt(25, 24)); star.closeSubpath()
                ctx.fill(star, with: .color(Color(hex: 0xF59E0B)))
                ctx.fill(bustPath(topY: 40, leftX: 22, rightX: 42, shoulderY: 52), with: .color(Color(hex: 0xFEF3C7)))
                drawCheeks(cy: 41, dx: 11.5, opacity: 0.45)
                drawGlossyEyes(cy: 35.5, dx: 6.5, r: 2.9)
                drawSmile(y: 41.5, depth: 3.5, color: Color(hex: 0x78350F))

            case "fox":
                var earL = Path(); earL.move(to: pt(14, 13)); earL.addLine(to: pt(27, 22)); earL.addLine(to: pt(14, 33)); earL.closeSubpath()
                var earR = Path(); earR.move(to: pt(50, 13)); earR.addLine(to: pt(37, 22)); earR.addLine(to: pt(50, 33)); earR.closeSubpath()
                ctx.fill(earL, with: .color(Color(hex: 0xEA580C)))
                ctx.fill(earR, with: .color(Color(hex: 0xEA580C)))
                ctx.fill(bustPath(topY: 17), with: .color(Color(hex: 0xEA580C)))
                ctx.fill(bustPath(topY: 42, leftX: 14, rightX: 50, shoulderY: 52), with: .color(Color(hex: 0xFFF7ED)))
                drawCheeks(dx: 13)
                drawGlossyEyes()
                var nose = Path(); nose.move(to: pt(29, 40.5)); nose.addLine(to: pt(32, 43.8)); nose.addLine(to: pt(35, 40.5)); nose.closeSubpath()
                ctx.fill(nose, with: .color(Color(hex: 0x1C1917)))

            case "cat":
                var earL = Path(); earL.move(to: pt(14, 14)); earL.addLine(to: pt(26, 22)); earL.addLine(to: pt(14, 32)); earL.closeSubpath()
                var earR = Path(); earR.move(to: pt(50, 14)); earR.addLine(to: pt(38, 22)); earR.addLine(to: pt(50, 32)); earR.closeSubpath()
                ctx.fill(earL, with: .color(Color(hex: 0x334155)))
                ctx.fill(earR, with: .color(Color(hex: 0x334155)))
                ctx.fill(bustPath(topY: 17), with: .color(Color(hex: 0x334155)))
                ctx.fill(bustPath(topY: 40, leftX: 22, rightX: 42, shoulderY: 52), with: .color(Color(hex: 0xF8FAFC)))
                drawCheeks(opacity: 0.45)
                drawGlossyEyes()
                var nose = Path(); nose.move(to: pt(29.5, 40.2)); nose.addLine(to: pt(32, 42.6)); nose.addLine(to: pt(34.5, 40.2)); nose.closeSubpath()
                ctx.fill(nose, with: .color(Color(hex: 0xFB7185)))

            case "bear":
                circle(17, 21, 7, Color(hex: 0x78350F)); circle(47, 21, 7, Color(hex: 0x78350F))
                circle(17, 21, 3.6, Color(hex: 0xD97706)); circle(47, 21, 3.6, Color(hex: 0xD97706))
                ctx.fill(bustPath(topY: 16), with: .color(Color(hex: 0x92400E)))
                ellipse(32, 44, 13, 10, Color(hex: 0xFEF3C7))
                drawCheeks()
                drawGlossyEyes(cy: 35)
                ellipse(32, 40, 3.6, 2.4, Color(hex: 0x1C1917))
                drawSmile(y: 44.5, depth: 2.8, color: Color(hex: 0x78350F))

            default: // "robot"
                var ant = Path(); ant.move(to: pt(32, 10)); ant.addLine(to: pt(32, 18))
                ctx.stroke(ant, with: .color(Color(hex: 0x2563EB)), style: StrokeStyle(lineWidth: 2.6 * s, lineCap: .round))
                circle(32, 9.5, 3.2, Color(hex: 0x38BDF8))
                ctx.fill(Path(roundedRect: rect(13, 18, 38, 46), cornerRadius: 14 * s), with: .color(Color(hex: 0x2563EB)))
                ctx.fill(Path(roundedRect: rect(18, 27, 28, 17), cornerRadius: 8 * s), with: .color(Color(hex: 0x0F172A)))
                circle(25.5, 35.5, 3.2, Color(hex: 0x38BDF8))
                circle(38.5, 35.5, 3.2, Color(hex: 0x38BDF8))
                circle(24.5, 34.5, 1.1, .white)
                circle(37.5, 34.5, 1.1, .white)
                ctx.fill(Path(roundedRect: rect(25, 50, 14, 3.2), cornerRadius: 1.6 * s), with: .color(Color(hex: 0x93C5FD)))
            }
        }
    }
}
