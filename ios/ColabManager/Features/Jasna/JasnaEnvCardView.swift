import SwiftUI

struct JasnaEnvCardView: View {
    @Environment(\.colorScheme) private var colorScheme

    let overview: JasnaOverview
    let activeTaskCount: Int
    let waitingTaskCount: Int
    let maxConcurrent: Int
    let deploying: Bool
    let onDeploy: () -> Void
    let onUpdate: () -> Void
    let onActivate: () -> Void
    let onOpenDeployLogs: (JasnaDeployStatus) -> Void
    let onConfirmDeploy: (String) -> Void

    private var shouldShowDeployBanner: Bool {
        guard let deploy = overview.deploy else { return false }
        if deploy.stage == "deploying" || deploy.needsConfirm == true {
            return true
        }
        return deploy.stage == "failed" && !overview.env.jasnaInstalled
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            gpuHeaderRow

            if let gpu = overview.gpu {
                HStack(spacing: 10) {
                    telemetryTile(
                        label: "GPU 利用率",
                        valueText: String(format: "%.0f%%", gpu.utilPercent),
                        progress: gpu.utilPercent / 100.0,
                        tint: .green
                    )
                    telemetryTile(
                        label: "显存",
                        valueText: String(format: "%.1f/%.1fG", gpu.memUsedMB / 1024.0, gpu.memTotalMB / 1024.0),
                        progress: gpu.memTotalMB > 0 ? gpu.memUsedMB / gpu.memTotalMB : 0,
                        tint: .orange
                    )
                }
            }

            FlowLayout(horizontalSpacing: 6, verticalSpacing: 6) {
                StatusBadge(
                    text: overview.env.jasnaInstalled
                        ? "Jasna 已部署 \(overview.env.jasnaVersion ?? "")".trimmingCharacters(in: .whitespaces)
                        : "Jasna 未部署",
                    color: overview.env.jasnaInstalled ? .green : .orange,
                    icon: overview.env.jasnaInstalled ? "checkmark.circle.fill" : "arrow.down.circle",
                    compact: true
                )
                StatusBadge(
                    text: overview.env.activated ? "已激活" : "待激活",
                    color: overview.env.activated ? .green : .orange,
                    icon: overview.env.activated ? "key.fill" : "key",
                    compact: true
                )
                StatusBadge(
                    text: overview.env.rcloneConfigured
                        ? "rclone Drive 就绪"
                        : (overview.env.driveMounted ? "Drive 已挂载" : "Drive 待配置"),
                    color: (overview.env.rcloneConfigured || overview.env.driveMounted) ? .green : .secondary,
                    icon: (overview.env.rcloneConfigured || overview.env.driveMounted) ? "externaldrive.fill" : "externaldrive",
                    compact: true
                )
                StatusBadge(
                    text: "并发 \(activeTaskCount)/\(maxConcurrent)",
                    color: activeTaskCount >= maxConcurrent ? .orange : .secondary,
                    compact: true
                )
                if waitingTaskCount > 0 {
                    StatusBadge(
                        text: "等待 \(waitingTaskCount)",
                        color: .orange,
                        icon: "clock",
                        compact: true
                    )
                }
            }

            if let deploy = overview.deploy, shouldShowDeployBanner {
                deployBanner(deploy)
            }

            Divider().opacity(0.45)

            actionBar
        }
        .appCard(padding: 14)
    }

    private var gpuHeaderRow: some View {
        HStack(alignment: .center, spacing: 10) {
            IconBadgeTile(
                icon: overview.gpu != nil ? "cpu.fill" : "desktopcomputer",
                color: overview.gpu != nil ? .accentColor : .secondary,
                size: 36,
                cornerRadius: 10
            )

            VStack(alignment: .leading, spacing: 3) {
                Text(overview.gpu?.name ?? "CPU / 未检测到独立 GPU")
                    .font(.subheadline.weight(.semibold))
                    .foregroundColor(.primary)
                    .lineLimit(1)

                HStack(spacing: 6) {
                    Text(String(format: "剩余磁盘 %.1f GB", overview.env.diskFreeGB))
                        .foregroundColor(overview.env.diskFreeGB < 5 ? .red : .secondary)
                    if let drv = overview.gpu?.driverVersion, !drv.isEmpty {
                        Text("· Driver \(drv)")
                            .foregroundColor(.secondary)
                    }
                }
                .font(.caption2)
                .lineLimit(1)
            }

            Spacer(minLength: 6)

            if let gpu = overview.gpu {
                let hot = gpu.tempC >= 80
                Text(String(format: "%.0f°C · %.0fW", gpu.tempC, gpu.powerW))
                    .font(.caption2.monospacedDigit().weight(.semibold))
                    .foregroundColor(hot ? .red : .secondary)
                    .padding(.horizontal, 8)
                    .padding(.vertical, 4)
                    .background(hot ? Color.red.opacity(0.12) : AppTheme.insetBackground)
                    .clipShape(Capsule())
                    .overlay(
                        Capsule()
                            .strokeBorder(
                                hot ? Color.red.opacity(0.28) : AppTheme.hairlineBorder(for: colorScheme),
                                lineWidth: 0.5
                            )
                    )
                    .fixedSize(horizontal: true, vertical: false)
            }
        }
    }

    private func telemetryTile(
        label: String,
        valueText: String,
        progress: Double,
        tint: Color
    ) -> some View {
        MetricProgressBar(
            label: label,
            valueText: valueText,
            progress: progress,
            tint: tint
        )
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(AppTheme.insetBackground)
        .clipShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous)
                .strokeBorder(AppTheme.hairlineBorder(for: colorScheme), lineWidth: 0.5)
        )
    }

    private func deployBanner(_ deploy: JasnaDeployStatus) -> some View {
        let isFailed = deploy.stage == "failed"
        let accent: Color = isFailed ? .red : .accentColor

        return VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                Text("部署进度：\(deploy.step ?? deploy.stage)")
                    .font(.caption.weight(.semibold))
                    .foregroundColor(.primary)
                    .lineLimit(1)
                Spacer(minLength: 6)
                Text(JasnaHelpers.formatPct(deploy.progress))
                    .font(.caption.monospacedDigit().weight(.bold))
                    .foregroundColor(accent)
                Image(systemName: "chevron.right")
                    .font(.caption2.weight(.semibold))
                    .foregroundColor(.secondary)
            }

            LinearProgressTrack(
                progress: deploy.progress / 100.0,
                tint: accent,
                height: 6
            )

            if let pText = deploy.progressText, !pText.isEmpty {
                Text(pText)
                    .font(.caption2.monospaced())
                    .foregroundColor(.secondary)
                    .lineLimit(2)
            }

            if let err = deploy.error, !err.isEmpty {
                Text(JasnaHelpers.cleanErrorMessage(err))
                    .font(.caption2)
                    .foregroundColor(.red)
                    .lineLimit(2)
            }

            if deploy.needsConfirm == true {
                HStack(spacing: 8) {
                    Text(deploy.confirmPrompt ?? "需要交互确认 [y/N]")
                        .font(.caption2.weight(.medium))
                        .foregroundColor(.orange)
                        .lineLimit(2)
                    Spacer(minLength: 6)
                    ActionPillButton(
                        title: "发送 y 确认",
                        icon: "checkmark",
                        tint: .accentColor,
                        variant: .primary,
                        size: .compact
                    ) {
                        onConfirmDeploy("y")
                    }
                }
            }
        }
        .padding(11)
        .background(isFailed ? Color.red.opacity(0.08) : AppTheme.insetBackground)
        .clipShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous)
                .strokeBorder(
                    isFailed ? Color.red.opacity(0.28) : AppTheme.hairlineBorder(for: colorScheme),
                    lineWidth: 0.75
                )
        )
        .contentShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
        .onTapGesture {
            onOpenDeployLogs(deploy)
        }
    }

    private var actionBar: some View {
        HStack(spacing: 8) {
            if let deploy = overview.deploy, deploy.stage == "deploying" {
                ActionPillButton(
                    title: "部署中 · 查看日志",
                    tint: .accentColor,
                    variant: .tinted,
                    size: .compact,
                    isLoading: true
                ) {
                    onOpenDeployLogs(deploy)
                }
            } else if !overview.env.jasnaInstalled {
                ActionPillButton(
                    title: deploying ? "启动部署中..." : "一键部署 Jasna LTX",
                    icon: "rocket.fill",
                    tint: .accentColor,
                    variant: .primary,
                    size: .regular,
                    isLoading: deploying,
                    fullWidth: true,
                    action: onDeploy
                )
                .disabled(deploying)
            } else {
                ActionPillButton(
                    title: "更新脚本/版本",
                    icon: "arrow.triangle.2.circlepath",
                    tint: .accentColor,
                    variant: .neutral,
                    size: .compact,
                    isLoading: deploying,
                    action: onUpdate
                )
                .disabled(deploying || activeTaskCount > 0)

                if activeTaskCount > 0 {
                    Text("任务运行中暂不可更新")
                        .font(.caption2)
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                }
            }

            Spacer(minLength: 4)

            if overview.env.jasnaInstalled && !overview.env.activated {
                ActionPillButton(
                    title: "在线激活",
                    icon: "key.fill",
                    tint: .orange,
                    variant: .tinted,
                    size: .compact,
                    action: onActivate
                )
            }
        }
    }
}
