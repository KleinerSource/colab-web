import SwiftUI

struct MoreHubView: View {
    @EnvironmentObject private var store: AppStore

    var body: some View {
        NavigationStack {
            List {
                Section("核心工作工具") {
                    NavigationLink {
                        FileManagerView()
                    } label: {
                        Label("远程文件管理", systemImage: "folder.fill")
                    }
                    NavigationLink {
                        WorkbenchView()
                    } label: {
                        Label("代码 & Notebook 工作台", systemImage: "chevron.left.forwardslash.chevron.right")
                    }
                    NavigationLink {
                        EphemeralJobsView()
                    } label: {
                        HStack {
                            Label("一次性任务 (colab run)", systemImage: "play.square.fill")
                            Spacer()
                            if store.activeEphemeralJobsCount > 0 {
                                StatusBadge(text: "\(store.activeEphemeralJobsCount)", color: .blue)
                            }
                        }
                    }
                }

                Section("环境与历史") {
                    NavigationLink {
                        PackagesView()
                    } label: {
                        Label("Python 包与 Google Drive", systemImage: "shippingbox.fill")
                    }
                    NavigationLink {
                        HistoryView()
                    } label: {
                        Label("会话历史与导出", systemImage: "clock.arrow.circlepath")
                    }
                }

                Section("连接与系统设置") {
                    NavigationLink {
                        ServerProfilesView()
                    } label: {
                        HStack {
                            Label("服务器连接管理", systemImage: "network")
                            Spacer()
                            Text(store.profileStore.activeProfile?.name ?? "")
                                .font(.caption)
                                .foregroundColor(.secondary)
                        }
                    }
                    NavigationLink {
                        SettingsView()
                    } label: {
                        Label("系统设置与偏好", systemImage: "gearshape.fill")
                    }
                }
            }
            .listStyle(.insetGrouped)
            .navigationTitle("更多功能")
        }
    }
}
