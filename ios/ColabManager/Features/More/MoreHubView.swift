import SwiftUI

struct MoreHubView: View {
    @EnvironmentObject private var store: AppStore

    @State private var requestedFileManager: FileManagerOpenRequest?
    @State private var showRequestedFileManager = false
    @State private var requestedMoreTab: AppTab?
    @State private var showRequestedMoreTab = false

    private var pinnedSummaryText: String {
        let names = store.pinnedBottomTabs.map(\.tabTitle) + [AppTab.more.tabTitle]
        return names.joined(separator: " · ")
    }

    var body: some View {
        NavigationStack {
            List {
                Section("应用更新") {
                    if store.hasUnignoredUpdate, let rel = store.availableUpdate {
                        Button {
                            store.showAppUpdateSheet = true
                        } label: {
                            HStack(spacing: 12) {
                                IconBadgeTile(icon: "arrow.down.app.fill", color: .blue, size: 32, cornerRadius: 8)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text("发现新版本 \(rel.displayVersion)")
                                        .font(.subheadline.weight(.semibold))
                                        .foregroundColor(.primary)
                                        .lineLimit(1)
                                    let sizePart = rel.ipaSizeBytes > 0 ? " · \(DateFormatters.formatBytes(rel.ipaSizeBytes))" : ""
                                    Text("点击查看详情并通过巨魔安装\(sizePart)")
                                        .font(.caption2)
                                        .foregroundColor(.secondary)
                                        .lineLimit(1)
                                }
                                Spacer(minLength: 6)
                                StatusBadge(text: "巨魔安装", color: .blue, compact: true, dot: true)
                            }
                            .padding(.vertical, 2)
                        }
                    }

                    NavigationLink {
                        AppUpdateView()
                    } label: {
                        HStack(spacing: 12) {
                            IconBadgeTile(
                                icon: store.hasUnignoredUpdate ? "arrow.triangle.2.circlepath" : "arrow.down.app.fill",
                                color: .blue,
                                size: 32,
                                cornerRadius: 8
                            )
                            VStack(alignment: .leading, spacing: 2) {
                                Text(store.hasUnignoredUpdate ? "更新设置与检查" : "应用更新")
                                    .font(.subheadline.weight(.medium))
                                    .foregroundColor(.primary)
                                    .lineLimit(1)
                                Text(store.hasUnignoredUpdate
                                     ? "自动检查更新、镜像加速与忽略版本管理"
                                     : "当前版本 \(AppVersion.current.displayString) · 检查更新与加速源")
                                    .font(.caption2)
                                    .foregroundColor(.secondary)
                                    .lineLimit(1)
                            }
                            Spacer(minLength: 6)
                            if !store.hasUnignoredUpdate {
                                Text(AppVersion.current.displayString)
                                    .font(.caption.monospaced())
                                    .foregroundColor(.secondary)
                                    .lineLimit(1)
                            }
                        }
                        .padding(.vertical, 2)
                    }
                }

                Section("导航栏自定义") {
                    Button {
                        store.showTabOrderEditor = true
                    } label: {
                        HStack(spacing: 12) {
                            IconBadgeTile(icon: "arrow.up.arrow.down.square.fill", color: .indigo, size: 32, cornerRadius: 8)
                            VStack(alignment: .leading, spacing: 2) {
                                Text("底部导航栏排序")
                                    .font(.subheadline.weight(.medium))
                                    .foregroundColor(.primary)
                                    .lineLimit(1)
                                Text("当前底栏：\(pinnedSummaryText)")
                                    .font(.caption2)
                                    .foregroundColor(.secondary)
                                    .lineLimit(1)
                            }
                            Spacer(minLength: 6)
                            Image(systemName: "chevron.right")
                                .font(.caption.weight(.semibold))
                                .foregroundColor(.secondary)
                        }
                        .padding(.vertical, 2)
                    }
                    .buttonStyle(.plain)
                }

                Section("全部功能") {
                    ForEach(store.moreHubTabs) { tab in
                        NavigationLink {
                            destinationView(for: tab)
                        } label: {
                            rowView(for: tab)
                        }
                    }
                }
            }
            .listStyle(.insetGrouped)
            .reliableRefreshable {
                await store.refreshAll()
            }
            .navigationTitle("更多功能")
            .navigationDestination(isPresented: $showRequestedFileManager) {
                if let req = requestedFileManager {
                    FileManagerView(initialSession: req.session, initialSource: req.source)
                }
            }
            .navigationDestination(isPresented: $showRequestedMoreTab) {
                if let tab = requestedMoreTab {
                    destinationView(for: tab)
                }
            }
            .onAppear {
                consumePendingNavigation()
            }
            .onChange(of: store.pendingFileManagerOpen) { _ in
                consumePendingNavigation()
            }
            .onChange(of: store.pendingMoreDestination) { _ in
                consumePendingNavigation()
            }
        }
    }

    private func consumePendingNavigation() {
        if let req = store.pendingFileManagerOpen, !store.isPinnedInTabBar(.files) {
            store.pendingFileManagerOpen = nil
            requestedFileManager = req
            showRequestedFileManager = true
            return
        }
        if let dest = store.pendingMoreDestination {
            store.pendingMoreDestination = nil
            if !store.isPinnedInTabBar(dest) {
                requestedMoreTab = dest
                showRequestedMoreTab = true
            }
        }
    }

    @ViewBuilder
    private func destinationView(for tab: AppTab) -> some View {
        switch tab {
        case .dashboard:
            DashboardView(embeddedInNavigationStack: true)
        case .devices:
            DevicesView(embeddedInNavigationStack: true)
        case .jasna:
            JasnaStudioView(embeddedInNavigationStack: true)
        case .terminal:
            TerminalContainerView(embeddedInNavigationStack: true)
        case .files:
            FileManagerView()
        case .logs:
            LogCenterView(isSheet: false)
        case .accounts:
            AccountsView()
        case .workbench:
            WorkbenchView()
        case .packages:
            PackagesView()
        case .history:
            HistoryView()
        case .servers:
            ServerProfilesView()
        case .settings:
            SettingsView()
        case .more:
            EmptyView()
        }
    }

    @ViewBuilder
    private func rowView(for tab: AppTab) -> some View {
        switch tab {
        case .dashboard:
            menuRow(
                icon: tab.menuIcon,
                color: tab.accentColor,
                title: tab.menuTitle,
                subtitle: tab.subtitle
            )
        case .devices:
            HStack(spacing: 12) {
                IconBadgeTile(icon: tab.menuIcon, color: tab.accentColor, size: 32, cornerRadius: 8)
                VStack(alignment: .leading, spacing: 2) {
                    Text(tab.menuTitle)
                        .font(.subheadline.weight(.medium))
                        .foregroundColor(.primary)
                        .lineLimit(1)
                    Text(tab.subtitle)
                        .font(.caption2)
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                }
                Spacer(minLength: 6)
                if store.colabProvisioningCount > 0 {
                    StatusBadge(text: "创建中 \(store.colabProvisioningCount)", color: .orange, compact: true)
                } else if !store.activeSessions.isEmpty {
                    StatusBadge(text: "\(store.activeSessions.count) 在线", color: .cyan, compact: true)
                }
            }
            .padding(.vertical, 2)
        case .jasna:
            HStack(spacing: 12) {
                IconBadgeTile(icon: tab.menuIcon, color: tab.accentColor, size: 32, cornerRadius: 8)
                VStack(alignment: .leading, spacing: 2) {
                    Text(tab.menuTitle)
                        .font(.subheadline.weight(.medium))
                        .foregroundColor(.primary)
                        .lineLimit(1)
                    Text(tab.subtitle)
                        .font(.caption2)
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                }
                Spacer(minLength: 6)
                if store.jasnaRunningTaskCount > 0 {
                    StatusBadge(text: "\(store.jasnaRunningTaskCount) 运行中", color: .purple, compact: true)
                }
            }
            .padding(.vertical, 2)
        case .terminal:
            HStack(spacing: 12) {
                IconBadgeTile(icon: tab.menuIcon, color: tab.accentColor, size: 32, cornerRadius: 8)
                VStack(alignment: .leading, spacing: 2) {
                    Text(tab.menuTitle)
                        .font(.subheadline.weight(.medium))
                        .foregroundColor(.primary)
                        .lineLimit(1)
                    Text(tab.subtitle)
                        .font(.caption2)
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                }
                Spacer(minLength: 6)
                if store.connectedTerminalCount > 0 {
                    StatusBadge(text: "\(store.connectedTerminalCount) 已连接", color: .green, compact: true)
                }
            }
            .padding(.vertical, 2)
        case .files:
            HStack(spacing: 12) {
                IconBadgeTile(icon: tab.menuIcon, color: tab.accentColor, size: 32, cornerRadius: 8)
                VStack(alignment: .leading, spacing: 2) {
                    Text(tab.menuTitle)
                        .font(.subheadline.weight(.medium))
                        .foregroundColor(.primary)
                        .lineLimit(1)
                    Text(tab.subtitle)
                        .font(.caption2)
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                }
                Spacer(minLength: 6)
                if store.activeSessions.isEmpty {
                    StatusBadge(text: "待接入", color: .orange, compact: true)
                }
            }
            .padding(.vertical, 2)
        case .logs:
            HStack(spacing: 12) {
                IconBadgeTile(
                    icon: tab.menuIcon,
                    color: store.unreadErrorCount > 0 ? .red : .orange,
                    size: 32,
                    cornerRadius: 8
                )
                VStack(alignment: .leading, spacing: 2) {
                    Text(tab.menuTitle)
                        .font(.subheadline.weight(.medium))
                        .foregroundColor(.primary)
                        .lineLimit(1)
                    Text(tab.subtitle)
                        .font(.caption2)
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                }
                Spacer(minLength: 6)
                if store.unreadLogCount > 0 {
                    StatusBadge(
                        text: store.unreadLogCount > 99 ? "99+" : "\(store.unreadLogCount)",
                        color: store.unreadErrorCount > 0 ? .red : .orange,
                        compact: true
                    )
                }
            }
            .padding(.vertical, 2)
        case .accounts:
            HStack(spacing: 12) {
                IconBadgeTile(icon: tab.menuIcon, color: tab.accentColor, size: 32, cornerRadius: 8)
                VStack(alignment: .leading, spacing: 2) {
                    Text(tab.menuTitle)
                        .font(.subheadline.weight(.medium))
                        .foregroundColor(.primary)
                        .lineLimit(1)
                    Text(tab.subtitle)
                        .font(.caption2)
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                }
                Spacer(minLength: 6)
                if !store.accounts.isEmpty {
                    StatusBadge(
                        text: "\(store.enabledAccounts.count)/\(store.accounts.count)",
                        color: .orange,
                        compact: true
                    )
                }
            }
            .padding(.vertical, 2)
        case .workbench, .packages, .history:
            menuRow(
                icon: tab.menuIcon,
                color: tab.accentColor,
                title: tab.menuTitle,
                subtitle: tab.subtitle
            )
        case .servers:
            HStack(spacing: 12) {
                IconBadgeTile(icon: tab.menuIcon, color: tab.accentColor, size: 32, cornerRadius: 8)
                VStack(alignment: .leading, spacing: 2) {
                    Text(tab.menuTitle)
                        .font(.subheadline.weight(.medium))
                        .foregroundColor(.primary)
                        .lineLimit(1)
                    Text(store.profileStore.activeProfile?.baseURL ?? tab.subtitle)
                        .font(.caption2.monospaced())
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
                Spacer(minLength: 6)
                if let name = store.profileStore.activeProfile?.name, !name.isEmpty {
                    Text(name)
                        .font(.caption.weight(.medium))
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                }
            }
            .padding(.vertical, 2)
        case .settings:
            menuRow(
                icon: tab.menuIcon,
                color: tab.accentColor,
                title: tab.menuTitle,
                subtitle: tab.subtitle
            )
        case .more:
            EmptyView()
        }
    }

    private func menuRow(icon: String, color: Color, title: String, subtitle: String) -> some View {
        HStack(spacing: 12) {
            IconBadgeTile(icon: icon, color: color, size: 32, cornerRadius: 8)
            VStack(alignment: .leading, spacing: 2) {
                Text(title)
                    .font(.subheadline.weight(.medium))
                    .foregroundColor(.primary)
                    .lineLimit(1)
                Text(subtitle)
                    .font(.caption2)
                    .foregroundColor(.secondary)
                    .lineLimit(1)
            }
            Spacer(minLength: 6)
        }
        .padding(.vertical, 2)
    }
}
