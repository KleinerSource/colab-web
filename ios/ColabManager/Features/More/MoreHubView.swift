import SwiftUI

struct MoreHubView: View {
    @EnvironmentObject private var store: AppStore

    @State private var requestedFileManager: FileManagerOpenRequest?
    @State private var showRequestedFileManager = false

    var body: some View {
        NavigationStack {
            List {
                if store.hasUnignoredUpdate, let rel = store.availableUpdate {
                    Section("应用更新") {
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
                }

                Section("核心工作工具") {
                    NavigationLink {
                        FileManagerView()
                    } label: {
                        HStack(spacing: 12) {
                            IconBadgeTile(icon: "folder.fill", color: .blue, size: 32, cornerRadius: 8)
                            VStack(alignment: .leading, spacing: 2) {
                                Text("远程文件管理")
                                    .font(.subheadline.weight(.medium))
                                    .foregroundColor(.primary)
                                    .lineLimit(1)
                                Text("浏览、上传与管理节点及 rclone 云盘文件")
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
                    }
                    NavigationLink {
                        LogCenterView(isSheet: false)
                    } label: {
                        HStack(spacing: 12) {
                            IconBadgeTile(
                                icon: "bell.badge.fill",
                                color: store.unreadErrorCount > 0 ? .red : .orange,
                                size: 32,
                                cornerRadius: 8
                            )
                            VStack(alignment: .leading, spacing: 2) {
                                Text("日志中心")
                                    .font(.subheadline.weight(.medium))
                                    .foregroundColor(.primary)
                                    .lineLimit(1)
                                Text("任务与节点事件追踪、系统运行日志")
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
                    }
                }

                if store.colabEnabled {
                    Section("Colab 扩展") {
                        NavigationLink {
                            AccountsView()
                        } label: {
                            HStack(spacing: 12) {
                                IconBadgeTile(icon: "person.2.fill", color: .orange, size: 32, cornerRadius: 8)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text("Colab 多账号与配额")
                                        .font(.subheadline.weight(.medium))
                                        .foregroundColor(.primary)
                                        .lineLimit(1)
                                    Text("独立 OAuth/ADC 凭据、代理与 Drive 上传")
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
                        }
                        NavigationLink {
                            WorkbenchView()
                        } label: {
                            menuRow(
                                icon: "chevron.left.forwardslash.chevron.right",
                                color: .indigo,
                                title: "代码 & Notebook 工作台",
                                subtitle: "执行 Python 片段与预览绘图产物"
                            )
                        }
                        NavigationLink {
                            PackagesView()
                        } label: {
                            menuRow(
                                icon: "shippingbox.fill",
                                color: .teal,
                                title: "Python 包与 Google Drive",
                                subtitle: "pip 依赖安装与 Drive 挂载指引"
                            )
                        }
                        NavigationLink {
                            HistoryView()
                        } label: {
                            menuRow(
                                icon: "clock.arrow.circlepath",
                                color: .purple,
                                title: "Colab 会话历史与导出",
                                subtitle: "审计记录与日志导出"
                            )
                        }
                    }
                }

                Section("连接与系统设置") {
                    NavigationLink {
                        ServerProfilesView()
                    } label: {
                        HStack(spacing: 12) {
                            IconBadgeTile(icon: "network", color: .green, size: 32, cornerRadius: 8)
                            VStack(alignment: .leading, spacing: 2) {
                                Text("服务器连接管理")
                                    .font(.subheadline.weight(.medium))
                                    .foregroundColor(.primary)
                                    .lineLimit(1)
                                Text(store.profileStore.activeProfile?.baseURL ?? "管理多个 Jasna Studio 服务实例")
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
                    }
                    NavigationLink {
                        SettingsView()
                    } label: {
                        HStack(spacing: 12) {
                            IconBadgeTile(icon: "gearshape.fill", color: .gray, size: 32, cornerRadius: 8)
                            VStack(alignment: .leading, spacing: 2) {
                                Text("系统设置与偏好")
                                    .font(.subheadline.weight(.medium))
                                    .foregroundColor(.primary)
                                    .lineLimit(1)
                                Text("算力提供方、应用更新、代理与通知")
                                    .font(.caption2)
                                    .foregroundColor(.secondary)
                                    .lineLimit(1)
                            }
                            Spacer(minLength: 6)
                            if store.hasUnignoredUpdate {
                                StatusBadge(text: "有更新", color: .orange, compact: true, dot: true)
                            }
                        }
                        .padding(.vertical, 2)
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
            .onAppear {
                consumePendingFileManagerOpen()
            }
            .onChange(of: store.pendingFileManagerOpen) { _ in
                consumePendingFileManagerOpen()
            }
        }
    }

    private func consumePendingFileManagerOpen() {
        guard let req = store.pendingFileManagerOpen else { return }
        store.pendingFileManagerOpen = nil
        requestedFileManager = req
        showRequestedFileManager = true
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
        }
        .padding(.vertical, 2)
    }
}
