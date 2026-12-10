import SwiftUI

public struct CommitPushSheet: View {
    @Bindable var store: CoveStore
    public let threadID: String

    @Environment(\.dismiss) private var dismiss
    @Environment(\.covePalette) private var pal
    @Environment(\.coveL10n) private var l10n
    @State private var message = ""

    public init(store: CoveStore, threadID: String) {
        self.store = store
        self.threadID = threadID
    }

    public var body: some View {
        let thread = store.thread(id: threadID)
        VStack(alignment: .leading, spacing: 14) {
            HStack {
                Text(l10n.t("git.commitTitle"))
                    .font(.system(size: 17, weight: .bold))
                    .foregroundStyle(pal.text)
                Spacer()
                Button { dismiss() } label: {
                    Image(systemName: "xmark")
                        .font(.system(size: 13, weight: .bold))
                        .foregroundStyle(pal.textSecondary)
                        .frame(width: 30, height: 30)
                        .background(Circle().fill(pal.surfaceMuted))
                }
                .buttonStyle(.plain)
            }

            if let thread {
                Text(l10n.tf("git.commitSummary", ["branch": thread.branch, "count": "\(thread.diffs.count)", "added": "\(thread.added)", "deleted": "\(thread.deleted)"]))
                    .font(.system(size: 11.5, design: .monospaced))
                    .foregroundStyle(pal.textSecondary)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 9)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .fill(pal.codeBg)
                            .overlay(
                                RoundedRectangle(cornerRadius: 12, style: .continuous)
                                    .strokeBorder(pal.borderSubtle, lineWidth: 1)
                            )
                    )
            }

            VStack(alignment: .leading, spacing: 6) {
                Text(l10n.t("git.commitMsg"))
                    .font(.system(size: 11.5, weight: .semibold))
                    .foregroundStyle(pal.textMuted)
                TextEditor(text: $message)
                    .font(.system(size: 12, design: .monospaced))
                    .foregroundStyle(pal.text)
                    .scrollContentBackground(.hidden)
                    .padding(10)
                    .frame(height: 96)
                    .background(
                        RoundedRectangle(cornerRadius: 13, style: .continuous)
                            .fill(pal.background)
                            .overlay(
                                RoundedRectangle(cornerRadius: 13, style: .continuous)
                                    .strokeBorder(pal.border, lineWidth: 1)
                            )
                    )
            }

            Spacer(minLength: 4)

            CovePrimaryButton(l10n.t("git.commitCTA"), minHeight: 48) {
                let msg = message.trimmingCharacters(in: .whitespacesAndNewlines)
                guard !msg.isEmpty else { return }
                Task {
                    await store.commitAndPush(threadID: threadID, message: msg)
                }
            }
            .disabled(message.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            .opacity(message.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? 0.45 : 1)
        }
        .padding(.horizontal, 18)
        .padding(.top, 20)
        .padding(.bottom, 16)
        .background(pal.surface.ignoresSafeArea())
        .onAppear {
            if message.isEmpty, let thread {
                message = thread.title
            }
        }
    }
}

public struct CreatePRSheet: View {
    @Bindable var store: CoveStore
    public let threadID: String

    @Environment(\.dismiss) private var dismiss
    @Environment(\.covePalette) private var pal
    @Environment(\.coveL10n) private var l10n
    @State private var prTitle = ""

    public init(store: CoveStore, threadID: String) {
        self.store = store
        self.threadID = threadID
    }

    public var body: some View {
        let thread = store.thread(id: threadID)
        VStack(alignment: .leading, spacing: 14) {
            HStack {
                Text(l10n.t("git.prTitle"))
                    .font(.system(size: 17, weight: .bold))
                    .foregroundStyle(pal.text)
                Spacer()
                Button { dismiss() } label: {
                    Image(systemName: "xmark")
                        .font(.system(size: 13, weight: .bold))
                        .foregroundStyle(pal.textSecondary)
                        .frame(width: 30, height: 30)
                        .background(Circle().fill(pal.surfaceMuted))
                }
                .buttonStyle(.plain)
            }

            if let thread {
                Text("\(thread.branch)  →  \(thread.baseBranch)")
                    .font(.system(size: 12, design: .monospaced))
                    .foregroundStyle(pal.textSecondary)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 10)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .fill(pal.codeBg)
                            .overlay(
                                RoundedRectangle(cornerRadius: 12, style: .continuous)
                                    .strokeBorder(pal.borderSubtle, lineWidth: 1)
                            )
                    )
            }

            VStack(alignment: .leading, spacing: 6) {
                Text(l10n.t("git.prName"))
                    .font(.system(size: 11.5, weight: .semibold))
                    .foregroundStyle(pal.textMuted)
                TextField(l10n.t("git.prName"), text: $prTitle)
                    .font(.system(size: 14))
                    .foregroundStyle(pal.text)
                    .padding(.horizontal, 13)
                    .frame(height: 44)
                    .background(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .fill(pal.background)
                            .overlay(
                                RoundedRectangle(cornerRadius: 12, style: .continuous)
                                    .strokeBorder(pal.border, lineWidth: 1)
                            )
                    )
            }

            Spacer(minLength: 4)

            CovePrimaryButton(l10n.t("git.prCTA"), minHeight: 48) {
                let title = prTitle.trimmingCharacters(in: .whitespacesAndNewlines)
                guard !title.isEmpty else { return }
                Task {
                    await store.createPullRequest(threadID: threadID, title: title)
                }
            }
            .disabled(prTitle.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            .opacity(prTitle.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? 0.45 : 1)
        }
        .padding(.horizontal, 18)
        .padding(.top, 20)
        .padding(.bottom, 16)
        .background(pal.surface.ignoresSafeArea())
        .onAppear {
            if prTitle.isEmpty, let thread {
                prTitle = thread.title
            }
        }
    }
}
