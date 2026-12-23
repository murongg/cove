import Foundation
import Observation
import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

/// Shared composer draft state for Bot, Group, and Worker chat inputs.
///
/// Resigns first responder before clearing so UIKit finishes any active IME
/// marked-text session instead of ignoring the binding reset or writing stale
/// composition text back into `TextField(..., axis: .vertical)` (`UITextView`).
/// Advancing `resetID` after focus dismissal forces a fresh empty `UITextView`.
@Observable
@MainActor
final class BotComposerState {
    var text: String = ""
    private(set) var resetID: Int = 0
    private(set) var isSubmitting: Bool = false

    var canSend: Bool {
        !isSubmitting && !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    func insertMention(_ name: String) {
        if text.hasSuffix("@") {
            text += "\(name) "
        } else {
            let prefix = text.isEmpty || text.hasSuffix(" ") ? "" : " "
            text += "\(prefix)@\(name) "
        }
    }

    func submit(
        dismissFocus: () -> Void,
        send: @escaping @MainActor (String) async -> Void
    ) {
        guard !isSubmitting else { return }
        let snapshot = text
        guard !snapshot.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return }
        isSubmitting = true
        dismissFocus()
        Task { @MainActor in
            let finalText = self.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                ? snapshot
                : self.text
            self.text = ""
            self.resetID &+= 1
            self.isSubmitting = false
            let trimmed = finalText.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty else { return }
            await send(trimmed)
        }
    }

    static func resignActiveResponder() {
        #if canImport(UIKit)
        UIApplication.shared.sendAction(#selector(UIResponder.resignFirstResponder), to: nil, from: nil, for: nil)
        #endif
    }
}

/// Compact queued-messages strip rendered above Bot, Worker, and Group composers whenever
/// follow-up prompts are queued behind an active streaming run.
struct BotQueuedMessagesStrip: View {
    let messages: [BotQueuedMessage]
    let onSteer: (BotQueuedMessage) -> Void
    let onRemove: (BotQueuedMessage) -> Void

    @Environment(\.covePalette) private var pal
    @Environment(\.coveL10n) private var l10n

    var body: some View {
        if !messages.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                HStack(spacing: 6) {
                    Image(systemName: "clock.arrow.circlepath")
                        .font(.system(size: 11, weight: .semibold))
                        .foregroundStyle(pal.textMuted)
                    Text(l10n.tf("chat.queueHeader", ["count": "\(messages.count)"]))
                        .font(.system(size: 11.5, weight: .semibold))
                        .foregroundStyle(pal.textSecondary)
                    Spacer()
                }

                ForEach(messages) { item in
                    let isOptimistic = item.id.hasPrefix("optimistic-")
                    HStack(spacing: 8) {
                        Text(item.text)
                            .font(.system(size: 12.5))
                            .foregroundStyle(pal.text)
                            .lineLimit(2)
                            .frame(maxWidth: .infinity, alignment: .leading)

                        if !isOptimistic {
                            Menu {
                                Button {
                                    onSteer(item)
                                } label: {
                                    Label(l10n.t("chat.queueSteerNow"), systemImage: "bolt.fill")
                                }
                                Button(role: .destructive) {
                                    onRemove(item)
                                } label: {
                                    Label(l10n.t("chat.queueRemove"), systemImage: "trash")
                                }
                            } label: {
                                Image(systemName: "ellipsis")
                                    .font(.system(size: 12, weight: .semibold))
                                    .foregroundStyle(pal.textSecondary)
                                    .frame(width: 28, height: 28)
                                    .contentShape(Rectangle())
                            }
                            .accessibilityLabel(l10n.t("chat.queue"))
                        }
                    }
                    .padding(.horizontal, 9)
                    .padding(.vertical, 6)
                    .background(
                        RoundedRectangle(cornerRadius: 10, style: .continuous)
                            .fill(pal.surface)
                            .overlay(
                                RoundedRectangle(cornerRadius: 10, style: .continuous)
                                    .strokeBorder(pal.borderSubtle, lineWidth: 1)
                            )
                    )
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 8)
            .background(
                RoundedRectangle(cornerRadius: 14, style: .continuous)
                    .fill(pal.surfaceMuted)
                    .overlay(
                        RoundedRectangle(cornerRadius: 14, style: .continuous)
                            .strokeBorder(pal.borderSubtle, lineWidth: 1)
                    )
            )
            .padding(.horizontal, 12)
            .padding(.top, 8)
        }
    }
}

/// Shared worker status pill distinguishing `ready`, `error`, `waiting`, and `running`.
struct BotWorkerStatusBadge: View {
    let status: String

    @Environment(\.covePalette) private var pal
    @Environment(\.coveL10n) private var l10n

    var body: some View {
        let normalized = status.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let label: String
        let fg: Color
        let bg: Color

        switch normalized {
        case "ready":
            label = l10n.t("status.ready")
            fg = pal.success
            bg = pal.successBg
        case "error", "failed":
            label = l10n.t("detail.toolFailed")
            fg = pal.danger
            bg = pal.dangerBg
        case "waiting":
            label = l10n.t("status.waiting")
            fg = pal.warning
            bg = pal.warningBg
        default:
            label = l10n.t("status.running")
            fg = pal.unread
            bg = pal.unread.opacity(pal.isDark ? 0.16 : 0.11)
        }

        return Text(label)
            .font(.system(size: 10.5, weight: .semibold))
            .foregroundStyle(fg)
            .padding(.horizontal, 8)
            .padding(.vertical, 3.5)
            .background(Capsule().fill(bg))
    }
}
