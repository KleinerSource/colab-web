import SwiftUI
import UIKit

@main
struct ColabManagerApp: App {
    @StateObject private var store = AppStore()
    @Environment(\.scenePhase) private var scenePhase

    init() {
        let appearance = UITabBarAppearance()
        appearance.configureWithOpaqueBackground()
        appearance.backgroundColor = UIColor.secondarySystemGroupedBackground
        UITabBar.appearance().standardAppearance = appearance
        UITabBar.appearance().scrollEdgeAppearance = appearance
    }

    var body: some Scene {
        WindowGroup {
            Group {
                if store.isAuthenticated {
                    MainTabView()
                } else {
                    ServerSetupView()
                }
            }
            .environmentObject(store)
            .preferredColorScheme(store.preferences.colorScheme)
            .toastBanner($store.toast) {
                store.showLogCenterSheet = true
            }
            .onAppear {
                applyWindowAppearance(store.preferences.appearanceMode)
            }
            .onChange(of: store.preferences.appearanceMode) { mode in
                applyWindowAppearance(mode)
            }
            .task {
                await store.bootstrap()
            }
            .onChange(of: scenePhase) { phase in
                if phase == .active {
                    applyWindowAppearance(store.preferences.appearanceMode)
                    Task { await store.handleSceneDidBecomeActive() }
                }
            }
        }
    }

    private func applyWindowAppearance(_ mode: AppearanceMode) {
        let style: UIUserInterfaceStyle
        switch mode {
        case .system:
            style = .unspecified
        case .light:
            style = .light
        case .dark:
            style = .dark
        }
        for scene in UIApplication.shared.connectedScenes {
            guard let windowScene = scene as? UIWindowScene else { continue }
            for window in windowScene.windows {
                window.overrideUserInterfaceStyle = style
            }
        }
    }
}
