import SwiftUI

struct AppUpdateView: View {
    @EnvironmentObject private var store: AppStore

    var body: some View {
        Form {
            Section("版本与检查") {
                LabeledContent("当前版本", value: AppVersion.current.displayString)

                if let rel = store.availableUpdate {
                    Button {
                        store.showAppUpdateSheet = true
                    } label: {
                        HStack(spacing: 8) {
                            Label("发现新版本 \(rel.displayVersion)", systemImage: "arrow.down.app.fill")
                                .foregroundColor(.blue)
                            Spacer()
                            StatusBadge(text: "更新", color: .blue, compact: true, dot: true)
                        }
                    }
                } else if let rel = store.latestCheckedRelease {
                    Button {
                        store.showAppUpdateSheet = true
                    } label: {
                        HStack {
                            Text("最新构建")
                                .foregroundColor(.primary)
                            Spacer()
                            Text(rel.displayVersion)
                                .font(.caption.monospaced())
                                .foregroundColor(.secondary)
                        }
                    }
                }

                Button {
                    Task { await store.checkAppUpdate(manual: true) }
                } label: {
                    HStack {
                        Label("检查应用更新", systemImage: "arrow.triangle.2.circlepath")
                        if store.isCheckingAppUpdate {
                            Spacer()
                            ProgressView()
                        }
                    }
                }
                .disabled(store.isCheckingAppUpdate)

                Toggle("启动时自动检查更新", isOn: $store.preferences.autoCheckAppUpdate)
            }

            Section {
                TextField("GitHub 仓库 (owner/repo)", text: $store.preferences.updateGitHubRepo)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .keyboardType(.URL)

                TextField("IPA 下载加速前缀 (可选，留空直连)", text: $store.preferences.updateMirrorPrefix)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .keyboardType(.URL)

                if !store.preferences.ignoredUpdateTag.isEmpty {
                    Button {
                        store.clearIgnoredUpdate()
                        store.showToast(.info, title: "已恢复新版本提示")
                    } label: {
                        Label(
                            "恢复已忽略版本提示 (\(store.preferences.ignoredUpdateTag))",
                            systemImage: "bell.badge"
                        )
                    }
                }
            } header: {
                Text("更新源与加速设置")
            } footer: {
                Text("例如 https://gh-proxy.com/，留空直连 GitHub")
            }
        }
        .reliableRefreshable {
            await store.checkAppUpdate(manual: true)
        }
        .navigationTitle("应用更新")
        .navigationBarTitleDisplayMode(.inline)
    }
}
