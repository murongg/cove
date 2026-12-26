import SwiftUI

struct WorkspaceTitle: View {
    @Bindable var store: CoveStore
    let title: String
    @Environment(\.covePalette) private var pal
    @Environment(\.coveL10n) private var l10n

    var body: some View {
        HStack(spacing: 2) {
            Button {
                store.showHostSidebar = true
            } label: {
                Image(systemName: "sidebar.left")
                    .font(.system(size: 19, weight: .medium))
                    .frame(width: 44, height: 44)
            }
            .accessibilityLabel(l10n.t("host.saved"))
            Text(title)
                .font(.system(size: 28, weight: .bold))
                .tracking(-0.6)
                .lineLimit(1)
                .minimumScaleFactor(0.8)
        }
        .foregroundStyle(pal.text)
        .padding(.leading, -10)
        .layoutPriority(1)
    }
}

extension View {
    func hostSidebar(store: CoveStore) -> some View {
        modifier(HostSidebar(store: store))
    }
}

private struct HostSidebar: ViewModifier {
    @Bindable var store: CoveStore
    @Environment(\.covePalette) private var pal
    @Environment(\.coveL10n) private var l10n
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var editing: SavedHost?
    @State private var removing: SavedHost?
    @State private var alias = ""

    func body(content: Content) -> some View {
        // Keep the edge gesture on tab roots so it never replaces native back navigation.
        content
            .accessibilityHidden(store.showHostSidebar)
            .simultaneousGesture(DragGesture(minimumDistance: 20).onEnded { drag in
                if drag.startLocation.x < 24, drag.translation.width > 50,
                   drag.translation.width > abs(drag.translation.height) {
                    store.showHostSidebar = true
                }
            })
            .overlay(alignment: .leading) {
                if store.showHostSidebar {
                    Color.black.opacity(0.35)
                        .ignoresSafeArea()
                        .onTapGesture { store.showHostSidebar = false }
                        .accessibilityHidden(true)
                        .transition(.opacity)
                    GeometryReader { proxy in
                        sidebar.frame(width: min(360, proxy.size.width * 0.86))
                    }
                    .transition(.move(edge: .leading))
                }
            }
            .animation(reduceMotion ? nil : CoveMotion.panel, value: store.showHostSidebar)
            .onDisappear { store.showHostSidebar = false }
    }

    private var sidebar: some View {
        VStack(spacing: 12) {
            HStack {
                Text(l10n.t("host.saved")).font(.title2.bold())
                Spacer()
                Button { store.showHostSidebar = false } label: {
                    Image(systemName: "xmark").frame(width: 44, height: 44)
                }.accessibilityLabel(l10n.t("common.close"))
            }
            .padding(.leading, 12)
            ScrollView {
                LazyVStack(spacing: 4) {
                    if store.savedHosts.entries.isEmpty {
                        Text(l10n.t("host.unpairedTitle")).foregroundStyle(pal.textMuted).padding()
                    }
                    ForEach(store.savedHosts.entries) { entry in
                        savedHostRow(entry)
                    }
                }
            }
            if store.isLiveMode && store.connectionState != .live {
                Button(l10n.t("host.reconnectNow")) {
                    store.showHostSidebar = false
                    Task { await store.reconnectNow() }
                }.frame(minHeight: 44)
            }
            CovePrimaryButton(l10n.t("host.add"), systemImage: "plus") {
                store.showHostSidebar = false
                store.showQRPairingSheet = true
            }
        }
        .padding(14)
        .foregroundStyle(pal.text)
        .background(pal.surface)
        .accessibilityAction(.escape) { store.showHostSidebar = false }
        .simultaneousGesture(DragGesture(minimumDistance: 20).onEnded { drag in
            if drag.translation.width < -50, -drag.translation.width > abs(drag.translation.height) {
                store.showHostSidebar = false
            }
        })
        .alert(l10n.t("host.rename"), isPresented: Binding(
            get: { editing != nil }, set: { if !$0 { editing = nil } }
        ), presenting: editing) { entry in
            TextField(entry.credentials.hostName, text: $alias)
            Button(l10n.t("common.ok")) { store.renameHost(entry.id, name: alias) }
            Button(l10n.t("common.cancel"), role: .cancel) {}
        }
        .alert(l10n.tf("host.removeConfirm", ["name": removing?.name ?? ""]), isPresented: Binding(
            get: { removing != nil }, set: { if !$0 { removing = nil } }
        ), presenting: removing) { entry in
            Button(l10n.t("host.remove"), role: .destructive) { store.removeHost(entry.id) }
            Button(l10n.t("common.cancel"), role: .cancel) {}
        } message: { entry in Text(entry.credentials.baseURL) }
    }

    private func savedHostRow(_ entry: SavedHost) -> some View {
        let selected = entry.id == store.savedHosts.entries.first?.id
        return HStack {
            Button { store.selectHost(entry.id) } label: {
                HStack {
                    Image(systemName: selected ? "checkmark.circle.fill" : "desktopcomputer")
                        .foregroundStyle(pal.textSecondary)
                    VStack(alignment: .leading, spacing: 3) {
                        Text(entry.name).font(.subheadline).foregroundStyle(pal.text)
                        Text(entry.credentials.baseURL).font(.caption.monospaced()).foregroundStyle(pal.textMuted)
                            .truncationMode(.middle)
                    }.lineLimit(1)
                    Spacer()
                }.contentShape(Rectangle())
            }.buttonStyle(.plain)
                .accessibilityAddTraits(selected ? .isSelected : [])
            Menu {
                Button(l10n.t("host.rename")) {
                    alias = entry.name
                    editing = entry
                }
                Button(l10n.t("host.remove"), role: .destructive) { removing = entry }
            } label: {
                Image(systemName: "ellipsis").foregroundStyle(pal.textSecondary).frame(width: 44, height: 44)
            }.accessibilityLabel(entry.name)
        }
        .padding(.leading, 14).padding(.trailing, 4).padding(.vertical, 6)
        .background(selected ? pal.surfaceMuted : Color.clear, in: RoundedRectangle(cornerRadius: 12))
    }
}
