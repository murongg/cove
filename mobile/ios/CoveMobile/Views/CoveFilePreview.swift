import QuickLook
import SwiftUI
import UIKit

struct PreviewedFileItem: Identifiable, Hashable {
    let url: URL
    var id: String { url.path }
}

/// Native Apple QuickLook preview supporting PDFs, Office documents, images,
/// plain text, Markdown, CSVs, and built-in Share / Save to Files actions.
struct CoveQuickLookPreview: UIViewControllerRepresentable {
    let url: URL

    func makeCoordinator() -> Coordinator {
        Coordinator(url: url)
    }

    func makeUIViewController(context: Context) -> UINavigationController {
        let controller = QLPreviewController()
        controller.dataSource = context.coordinator
        let nav = UINavigationController(rootViewController: controller)
        controller.navigationItem.leftBarButtonItem = UIBarButtonItem(
            barButtonSystemItem: .done,
            target: context.coordinator,
            action: #selector(Coordinator.dismissPreview)
        )
        context.coordinator.controller = nav
        return nav
    }

    func updateUIViewController(_ uiViewController: UINavigationController, context: Context) {
        if context.coordinator.url != url {
            context.coordinator.url = url
            (uiViewController.topViewController as? QLPreviewController)?.reloadData()
        }
    }

    final class Coordinator: NSObject, QLPreviewControllerDataSource {
        var url: URL
        weak var controller: UIViewController?

        init(url: URL) {
            self.url = url
        }

        func numberOfPreviewItems(in controller: QLPreviewController) -> Int { 1 }

        func previewController(_ controller: QLPreviewController, previewItemAt index: Int) -> any QLPreviewItem {
            url as NSURL
        }

        @objc func dismissPreview() {
            controller?.dismiss(animated: true)
        }
    }
}

/// Native iOS Share / Save to Files sheet for downloaded host attachments.
struct CoveActivityShareSheet: UIViewControllerRepresentable {
    let url: URL

    func makeUIViewController(context: Context) -> UIActivityViewController {
        UIActivityViewController(activityItems: [url], applicationActivities: nil)
    }

    func updateUIViewController(_ uiViewController: UIActivityViewController, context: Context) {}
}

/// Calm monochrome attachment/document download & preview card matching CovePalette.
struct CoveChatFileCard: View {
    let file: ChatFile
    let isDownloading: Bool
    let onPreview: () -> Void
    let onDownload: () -> Void

    @Environment(\.covePalette) private var pal
    @Environment(\.coveL10n) private var l10n

    private var subtitle: String {
        if isDownloading {
            return l10n.t("file.downloading")
        }
        var parts: [String] = []
        if let size = file.formattedSize {
            parts.append(size)
        }
        if let path = file.path, !path.isEmpty, path != file.name {
            parts.append(path)
        }
        return parts.joined(separator: " · ")
    }

    var body: some View {
        HStack(spacing: 10) {
            Button(action: onPreview) {
                HStack(spacing: 10) {
                    ZStack {
                        RoundedRectangle(cornerRadius: 8, style: .continuous)
                            .fill(pal.surfaceMuted)
                            .frame(width: 34, height: 34)
                        if isDownloading {
                            CoveSpinner(size: 14, lineWidth: 1.6)
                                .foregroundStyle(pal.textSecondary)
                        } else {
                            Image(systemName: file.symbolName)
                                .font(.system(size: 15, weight: .medium))
                                .foregroundStyle(pal.textSecondary)
                        }
                    }

                    VStack(alignment: .leading, spacing: 2) {
                        Text(file.name)
                            .font(.system(size: 13.5, weight: .medium))
                            .foregroundStyle(pal.text)
                            .lineLimit(1)
                            .truncationMode(.middle)
                        if !subtitle.isEmpty {
                            Text(subtitle)
                                .font(.system(size: 11, design: .monospaced))
                                .foregroundStyle(pal.textMuted)
                                .lineLimit(1)
                                .truncationMode(.middle)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .disabled(isDownloading)
            .accessibilityLabel("\(l10n.t("file.preview")) \(file.name)")

            Button(action: onDownload) {
                Image(systemName: "arrow.down.circle")
                    .font(.system(size: 17, weight: .regular))
                    .foregroundStyle(pal.textSecondary)
                    .frame(width: 34, height: 34)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .disabled(isDownloading)
            .accessibilityLabel("\(l10n.t("file.download")) \(file.name)")
        }
        .padding(.horizontal, 11)
        .padding(.vertical, 9)
        .background(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .fill(pal.surface)
                .overlay(
                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                        .strokeBorder(pal.border, lineWidth: 1)
                )
        )
    }
}
