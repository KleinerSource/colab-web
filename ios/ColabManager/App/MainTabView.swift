import SwiftUI

struct MainTabView: View {
    @EnvironmentObject private var store: AppStore

    private var moreTabBadgeText: String? {
        if store.unreadLogCount > 0 {
            return store.unreadLogCount > 99 ? "99+" : "\(store.unreadLogCount)"
        }
        if store.hasUnignoredUpdate {
            return "新"
        }
        return nil
    }

    var body: some View {
        TabView(selection: $store.selectedTab) {
            DashboardView()
                .tabItem {
                    Label("总览", systemImage: "gauge.with.dots.needle.67percent")
                }
                .tag(AppTab.dashboard)

            DevicesView()
                .tabItem {
                    Label("设备", systemImage: "server.rack")
                }
                .badge(store.activeSessions.count)
                .tag(AppTab.devices)

            JasnaStudioView()
                .tabItem {
                    Label("Jasna", systemImage: "film.stack")
                }
                .tag(AppTab.jasna)

            TerminalContainerView()
                .tabItem {
                    Label("终端", systemImage: "terminal")
                }
                .tag(AppTab.terminal)

            MoreHubView()
                .tabItem {
                    Label("更多", systemImage: "square.grid.2x2")
                }
                .badge(moreTabBadgeText)
                .tag(AppTab.more)
        }
        .tint(.accentColor)
        .sheet(isPresented: $store.showCreateDeviceSheet) {
            CreateDeviceSheet()
                .environmentObject(store)
        }
        .sheet(isPresented: $store.showLogCenterSheet) {
            NavigationStack {
                LogCenterView(isSheet: true)
            }
            .environmentObject(store)
        }
        .sheet(isPresented: $store.showAppUpdateSheet) {
            AppUpdateSheet()
                .environmentObject(store)
        }
    }
}
