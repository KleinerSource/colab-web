import SwiftUI

enum NodeRequiredVariant {
    case any
    case colab
}

struct NodeRequiredEmptyStateView: View {
    @EnvironmentObject private var store: AppStore

    let icon: String
    let title: String
    let message: String
    var variant: NodeRequiredVariant = .any

    private var isColabScoped: Bool {
        variant == .colab || store.selectedAccountFilter == "provider:colab"
    }

    private var totalNodeCount: Int {
        variant == .colab ? store.colabSessionsCount : store.activeSessions.count
    }

    private var isFilterEmpty: Bool {
        store.selectedAccountFilter != "all" && totalNodeCount > 0
    }

    private var colabCliReady: Bool {
        store.health?.colabFound ?? true
    }

    private var colabReady: Bool {
        store.colabEnabled && colabCliReady && !store.readyColabAccounts.isEmpty
    }

    var body: some View {
        VStack(spacing: 16) {
            ZStack {
                Circle()
                    .fill((isFilterEmpty ? Color.orange : Color.accentColor).opacity(0.12))
                    .frame(width: 64, height: 64)
                Circle()
                    .strokeBorder((isFilterEmpty ? Color.orange : Color.accentColor).opacity(0.24), lineWidth: 0.75)
                    .frame(width: 64, height: 64)
                Image(systemName: isFilterEmpty ? "line.3.horizontal.decrease.circle" : icon)
                    .font(.system(size: 26, weight: .semibold))
                    .foregroundColor(isFilterEmpty ? .orange : .accentColor)
            }

            if isFilterEmpty {
                VStack(spacing: 6) {
                    Text("当前筛选作用域下暂无算力节点")
                        .font(.headline.weight(.semibold))
                        .foregroundColor(.primary)
                        .multilineTextAlignment(.center)
                    Text("当前共有 \(totalNodeCount) 台已接入算力节点，请切换回“全部”筛选以查看并操作可用节点。")
                        .font(.subheadline)
                        .foregroundColor(.secondary)
                        .multilineTextAlignment(.center)
                        .lineSpacing(3)
                        .frame(maxWidth: 320)
                }

                ActionPillButton(
                    title: "显示全部算力节点",
                    icon: "arrow.uturn.backward.circle",
                    tint: .accentColor,
                    variant: .primary,
                    size: .regular
                ) {
                    store.selectedAccountFilter = "all"
                }
            } else {
                VStack(spacing: 8) {
                    StatusBadge(
                        text: isColabScoped ? "需接入 Colab 实例" : "待接入算力节点",
                        color: .orange,
                        icon: "sparkles"
                    )
                    Text(title)
                        .font(.headline.weight(.semibold))
                        .foregroundColor(.primary)
                        .multilineTextAlignment(.center)
                    Text(message)
                        .font(.subheadline)
                        .foregroundColor(.secondary)
                        .multilineTextAlignment(.center)
                        .lineSpacing(3)
                        .frame(maxWidth: 320)
                }

                if isColabScoped {
                    VStack(alignment: .leading, spacing: 10) {
                        stepRow(
                            step: "1",
                            title: "开启 Colab 扩展并登录 Google 账号",
                            detail: colabReady ? "已就绪 \(store.readyColabAccounts.count) 个可用账号" : "Colab 实例需绑定可用的 Google 账号认证",
                            done: colabReady
                        )
                        Divider()
                        stepRow(
                            step: "2",
                            title: "创建 Colab 设备成为算力节点",
                            detail: "创建 GPU / TPU / CPU 实例后即可执行代码与管理包环境",
                            done: store.colabSessionsCount > 0
                        )
                    }
                    .appCard(padding: 14)

                    HStack(spacing: 10) {
                        ActionPillButton(
                            title: colabReady ? HardwarePreset.createColabDeviceLabel : "前往 Colab 向导配置",
                            icon: colabReady ? HardwarePreset.createColabDeviceIcon : "wand.and.stars",
                            tint: .accentColor,
                            variant: .primary,
                            size: .regular
                        ) {
                            if colabReady {
                                store.openCreateColabDevice()
                            } else {
                                store.openSetupWizard(source: .colab)
                            }
                        }

                        ActionPillButton(
                            title: "创建向导",
                            icon: "server.rack",
                            tint: .secondary,
                            variant: .neutral,
                            size: .regular
                        ) {
                            store.openSetupWizard()
                        }
                    }
                } else {
                    VStack(alignment: .leading, spacing: 10) {
                        stepRow(
                            step: "1",
                            title: "本机 Linux GPU / 私有 SSH 服务器",
                            detail: "启用或保存连接后直接作为算力节点使用",
                            done: store.localNodeSupported && (store.localNodeConfig?.enabled == true) || !store.sshNodes.filter({ $0.enabled }).isEmpty
                        )
                        Divider()
                        stepRow(
                            step: "2",
                            title: "Google Colab（可选扩展）",
                            detail: "先开启扩展并登录账号，再创建云端实例接入",
                            done: colabReady
                        )
                        Divider()
                        stepRow(
                            step: "3",
                            title: "进入工作台",
                            detail: "部署 Jasna LTX、远程文件传输与交互终端",
                            done: false
                        )
                    }
                    .appCard(padding: 14)

                    HStack(spacing: 10) {
                        ActionPillButton(
                            title: "打开创建向导",
                            icon: "wand.and.stars",
                            tint: .accentColor,
                            variant: .primary,
                            size: .regular
                        ) {
                            store.openSetupWizard()
                        }

                        ActionPillButton(
                            title: "前往算力节点",
                            icon: "server.rack",
                            tint: .secondary,
                            variant: .neutral,
                            size: .regular
                        ) {
                            store.selectedTab = .devices
                        }
                    }
                }
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.horizontal, 20)
        .padding(.vertical, 24)
    }

    private func stepRow(step: String, title: String, detail: String, done: Bool) -> some View {
        HStack(alignment: .top, spacing: 10) {
            ZStack {
                Circle()
                    .fill((done ? Color.green : Color.accentColor).opacity(0.14))
                    .frame(width: 24, height: 24)
                if done {
                    Image(systemName: "checkmark")
                        .font(.system(size: 11, weight: .bold))
                        .foregroundColor(.green)
                } else {
                    Text(step)
                        .font(.caption2.monospacedDigit().weight(.bold))
                        .foregroundColor(.accentColor)
                }
            }

            VStack(alignment: .leading, spacing: 2) {
                Text(title)
                    .font(.subheadline.weight(.semibold))
                    .foregroundColor(.primary)
                Text(detail)
                    .font(.caption)
                    .foregroundColor(.secondary)
            }
            Spacer(minLength: 0)
        }
    }
}
