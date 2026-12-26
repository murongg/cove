import SwiftUI
import UIKit

@main
struct CoveMobileApp: App {
    @UIApplicationDelegateAdaptor(CoveAppDelegate.self) private var appDelegate
    @State private var store = CoveStore()

    var body: some Scene {
        WindowGroup {
            CoveRootContainer(store: store)
                .id(ObjectIdentifier(store))
                .task(id: ObjectIdentifier(store)) { [store] in
                    let initialLaunch = store.onReplace == nil
                    if initialLaunch {
                        store.restoreHosts()
                        store.onReplace = { self.store = $0 }
                    }
                    appDelegate.notificationManager = store.notifications
                    await store.bootstrap()
                    #if DEBUG
                    if initialLaunch && self.store === store { applyDebugLaunchRoute() }
                    #endif
                }
                .onOpenURL { url in
                    store.handleDeepLink(url)
                }
        }
    }

    #if DEBUG
    private func applyDebugLaunchRoute() {
        if let raw = ProcessInfo.processInfo.environment["COVE_DEBUG_URL"],
           let url = URL(string: raw) {
            store.handleDeepLink(url)
        }
    }
    #endif
}

private struct CoveRootContainer: View {
    @Bindable var store: CoveStore
    @Environment(\.colorScheme) private var systemScheme
    @Environment(\.scenePhase) private var scenePhase

    private var effectiveColorScheme: ColorScheme {
        switch store.themeMode {
        case .system: systemScheme
        case .light: .light
        case .dark: .dark
        }
    }

    var body: some View {
        RootTabView(store: store)
            .environment(\.covePalette, CovePalette(colorScheme: effectiveColorScheme))
            .environment(\.coveL10n, store.l10n)
            .preferredColorScheme(preferredScheme)
            .onChange(of: scenePhase) { _, phase in
                if phase == .active {
                    Task {
                        await store.handleSceneBecameActive()
                    }
                } else if phase == .background {
                    store.handleSceneDidEnterBackground()
                }
            }
    }

    private var preferredScheme: ColorScheme? {
        switch store.themeMode {
        case .system: nil
        case .light: .light
        case .dark: .dark
        }
    }
}

final class CoveAppDelegate: NSObject, UIApplicationDelegate {
    var notificationManager: CoveNotificationManager?

    func application(
        _ application: UIApplication,
        didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil
    ) -> Bool {
        true
    }

    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
        Task { @MainActor in
            notificationManager?.didRegisterForRemoteNotifications(deviceToken: deviceToken)
        }
    }
}
