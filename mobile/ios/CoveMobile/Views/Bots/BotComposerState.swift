import Foundation
import Observation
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
