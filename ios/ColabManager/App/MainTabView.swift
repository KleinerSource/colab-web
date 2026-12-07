import SwiftUI

struct MainTabView: View {
    private enum ActiveGlobalSheet: Int, Identifiable {
        case appUpdate
        case logCenter
        case createDevice
        case setupWizard
        case tabOrderEditor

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
                if store.showTabOrderEditor { return .tabOrderEditor }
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
                } else if store.showTabOrderEditor {
                    store.showTabOrderEditor = false
                }
            }
        )
    }

    private var moreTabBadgeText: String? {
        if store.hasUnignoredUpdate && !store.isPinnedInTabBar(.settings) {
            return "新"
        }
        return nil
    }

    private var pinnedTabBarLayoutID: String {
        store.pinnedBottomTabs.map(\.rawValue).joined(separator: ",")
    }

    var body: some View {
        Group {
            TabView(selection: $store.selectedTab) {
                ForEach(store.pinnedBottomTabs) { tab in
                    tabRootView(for: tab)
                        .toolbarBackground(AppTheme.cardBackground, for: .tabBar)
                        .toolbarBackground(.visible, for: .tabBar)
                        .tabItem {
                            Label(tab.tabTitle, systemImage: tab.systemImage)
                        }
                        .badge(badgeText(for: tab))
                        .tag(tab)
                }

                MoreHubView()
                    .toolbarBackground(AppTheme.cardBackground, for: .tabBar)
                    .toolbarBackground(.visible, for: .tabBar)
                    .tabItem {
                        Label(AppTab.more.tabTitle, systemImage: AppTab.more.systemImage)
                    }
                    .badge(moreTabBadgeText)
                    .tag(AppTab.more)
            }
            .id(pinnedTabBarLayoutID)
            .tint(.accentColor)
            .onChange(of: pinnedTabBarLayoutID) { _ in
                store.ensureSelectedTabVisible()
            }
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
            case .tabOrderEditor:
                TabOrderEditorView()
                    .environmentObject(store)
            }
        }
    }

    private func wrappedTabNavigationStack<Content: View>(@ViewBuilder _ content: () -> Content) -> some View {
        NavigationStack {
            content()
                .toolbarBackground(AppTheme.cardBackground, for: .tabBar)
                .toolbarBackground(.visible, for: .tabBar)
        }
    }

    @ViewBuilder
    private func tabRootView(for tab: AppTab) -> some View {
        switch tab {
        case .dashboard:
            DashboardView()
        case .devices:
            DevicesView()
        case .jasna:
            JasnaStudioView()
        case .terminal:
            TerminalContainerView()
        case .files:
            wrappedTabNavigationStack {
                FileManagerView()
            }
        case .logs:
            wrappedTabNavigationStack {
                LogCenterView(isSheet: false)
            }
        case .accounts:
            wrappedTabNavigationStack {
                AccountsView()
            }
        case .workbench:
            wrappedTabNavigationStack {
                WorkbenchView()
            }
        case .packages:
            wrappedTabNavigationStack {
                PackagesView()
            }
        case .history:
            wrappedTabNavigationStack {
                HistoryView()
            }
        case .servers:
            wrappedTabNavigationStack {
                ServerProfilesView()
            }
        case .settings:
            wrappedTabNavigationStack {
                SettingsView()
            }
        case .more:
            MoreHubView()
        }
    }

    private func badgeText(for tab: AppTab) -> String? {
        switch tab {
        case .devices:
            return store.colabProvisioningCount > 0 ? "\(store.colabProvisioningCount)" : nil
        case .jasna:
            return store.jasnaRunningTaskCount > 0 ? "\(store.jasnaRunningTaskCount)" : nil
        case .terminal:
            return store.connectedTerminalCount > 0 ? "\(store.connectedTerminalCount)" : nil
        case .logs:
            guard store.unreadLogCount > 0 else { return nil }
            return store.unreadLogCount > 99 ? "99+" : "\(store.unreadLogCount)"
        case .settings:
            return store.hasUnignoredUpdate ? "新" : nil
        case .dashboard, .files, .accounts, .workbench, .packages, .history, .servers, .more:
            return nil
        }
    }
}
