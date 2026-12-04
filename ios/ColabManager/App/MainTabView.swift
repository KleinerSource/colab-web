import SwiftUI

struct MainTabView: View {
    private enum ActiveGlobalSheet: Int, Identifiable {
        case appUpdate
        case logCenter
        case createDevice
        case setupWizard

        var id: Int { rawValue }
    }

    @EnvironmentObject private var store: AppStore

    private var activeSheetBinding: Binding<ActiveGlobalSheet?> {
        Binding(
            get: {
                if store.showAppUpdateSheet { return .appUpdate }
                if store.showLogCenterSheet { return .logCenter }
                if store.showCreateDeviceSheet { return .createDevice }
                if store.showSetupWizard { return .setupWizard }
                return nil
            },
            set: { newValue in
                guard newValue == nil else { return }
                if store.showAppUpdateSheet {
                    store.showAppUpdateSheet = false
                } else if store.showLogCenterSheet {
                    store.showLogCenterSheet = false
                    store.logCenterInitialMode = nil
                } else if store.showCreateDeviceSheet {
                    store.showCreateDeviceSheet = false
                    store.createDeviceTargetAccountId = nil
                } else if store.showSetupWizard {
                    store.showSetupWizard = false
                    store.setupWizardAutoOpened = false
                    store.setupWizardInitialSource = nil
                }
            }
        )
    }

    private var moreTabBadgeText: String? {
        if store.unreadLogCount > 0 {
            return store.unreadLogCount > 99 ? "99+" : "\(store.unreadLogCount)"
        }
        if store.hasUnignoredUpdate {
            return "新"
        }
        return nil
    }

    private var pendingNodeBadgeText: String? {
        store.activeSessions.isEmpty ? "待接入" : nil
    }

    var body: some View {
        Group {
            TabView(selection: $store.selectedTab) {
                DashboardView()
                    .tabItem {
                        Label("总览", systemImage: "gauge.with.dots.needle.67percent")
                    }
                    .tag(AppTab.dashboard)

                DevicesView()
                    .tabItem {
                        Label("节点", systemImage: "server.rack")
                    }
                    .badge(store.activeSessions.count)
                    .tag(AppTab.devices)

                JasnaStudioView()
                    .tabItem {
                        Label("Jasna", systemImage: "film.stack")
                    }
                    .badge(pendingNodeBadgeText)
                    .tag(AppTab.jasna)

                TerminalContainerView()
                    .toolbarBackground(AppTheme.cardBackground, for: .tabBar)
                    .toolbarBackground(.visible, for: .tabBar)
                    .tabItem {
                        Label("终端", systemImage: "terminal")
                    }
                    .badge(pendingNodeBadgeText)
                    .tag(AppTab.terminal)

                MoreHubView()
                    .tabItem {
                        Label("更多", systemImage: "square.grid.2x2")
                    }
                    .badge(moreTabBadgeText)
                    .tag(AppTab.more)
            }
            .tint(.accentColor)
        }
        .sheet(item: activeSheetBinding) { sheet in
            switch sheet {
            case .createDevice:
                CreateDeviceSheet(initialAccountId: store.createDeviceTargetAccountId)
                    .environmentObject(store)
            case .setupWizard:
                SetupWizardSheet(initialSource: store.setupWizardInitialSource)
                    .environmentObject(store)
            case .logCenter:
                NavigationStack {
                    LogCenterView(isSheet: true)
                }
                .environmentObject(store)
            case .appUpdate:
                AppUpdateSheet()
                    .environmentObject(store)
            }
        }
    }
}
