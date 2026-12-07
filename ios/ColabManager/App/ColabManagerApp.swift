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
        UITabBar.appearance().compactAppearance = appearance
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
            .task {
                await store.bootstrap()
            }
            .onChange(of: scenePhase) { phase in
                if phase == .active {
                    Task { await store.handleSceneDidBecomeActive() }
                }
            }
        }
    }
}
