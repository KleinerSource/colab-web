import SwiftUI

struct JasnaDownloadCardView: View {
    @Environment(\.colorScheme) private var colorScheme

    let batch: DownloadBatchStatus
    var isCancelling: Bool = false
    let isRetrying: Bool
    let isDeleting: Bool
    let onOpenDetail: () -> Void
    let onOpenLogs: () -> Void
    let onOpenTerminal: () -> Void
    let onRetryFailed: () -> Void
    let onCancel: () -> Void
    let onDelete: () -> Void

    @State private var expanded: Bool

    init(
        batch: DownloadBatchStatus,
        isCancelling: Bool = false,
        isRetrying: Bool,
        isDeleting: Bool,
        onOpenDetail: @escaping () -> Void,
        onOpenLogs: @escaping () -> Void,
        onOpenTerminal: @escaping () -> Void,
        onRetryFailed: @escaping () -> Void,
        onCancel: @escaping () -> Void,
        onDelete: @escaping () -> Void
    ) {
        self.batch = batch
        self.isCancelling = isCancelling
        self.isRetrying = isRetrying
        self.isDeleting = isDeleting
        self.onOpenDetail = onOpenDetail
        self.onOpenLogs = onOpenLogs
        self.onOpenTerminal = onOpenTerminal
        self.onRetryFailed = onRetryFailed
        self.onCancel = onCancel
        self.onDelete = onDelete
        _expanded = State(initialValue: batch.isRunning)
    }

    private var stageColor: Color {
        switch batch.stage {
        case "succeeded": return .green
        case "partial": return .orange
        case "failed": return .red
        case "cancelled": return .secondary
        default: return .blue
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 11) {
            VStack(alignment: .leading, spacing: 8) {
                HStack(alignment: .center, spacing: 8) {
                    Text(batch.id)
                        .font(.subheadline.monospaced().weight(.semibold))
                        .foregroundColor(.primary)
                        .lineLimit(1)
                        .layoutPriority(1)
                    Spacer(minLength: 6)
                    Text(JasnaHelpers.formatPct(batch.stage == "succeeded" ? 100 : batch.progress))
                        .font(.caption.monospacedDigit().weight(.bold))
                        .foregroundColor(stageColor)
                    StatusBadge(
                        text: JasnaHelpers.downloadStageLabel(batch.stage),
                        color: stageColor,
                        compact: true,
                        dot: batch.isRunning
                    )
                }

                FlowLayout(horizontalSpacing: 6, verticalSpacing: 5) {
                    StatusBadge(text: "下载", color: .blue, icon: "arrow.down.circle", compact: true)
                    StatusBadge(
                        text: batch.failed > 0
                            ? "已完成 \(batch.completed)/\(batch.total) (失败 \(batch.failed))"
                            : "已完成 \(batch.completed)/\(batch.total)",
                        color: batch.failed > 0 ? .orange : .secondary,
                        compact: true
                    )
                    StatusBadge(text: "\(batch.concurrency) 线程", color: .secondary, compact: true)
                }

                HStack(spacing: 5) {
                    Image(systemName: "folder")
                        .font(.caption2)
                        .foregroundColor(.secondary)
                    Text(batch.targetDir)
                        .font(.caption.monospaced())
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }

                LinearProgressTrack(
                    progress: (batch.stage == "succeeded" ? 100 : batch.progress) / 100.0,
                    tint: stageColor,
                    height: 6
                )

                if let err = batch.error, !err.isEmpty {
                    Text(JasnaHelpers.cleanErrorMessage(err))
                        .font(.caption)
                        .foregroundColor(.red)
                        .lineLimit(2)
                }

                if expanded && !batch.items.isEmpty {
                    VStack(spacing: 0) {
                        ForEach(Array(batch.items.enumerated()), id: \.element.id) { idx, item in
                            itemRow(item)
                            if idx < batch.items.count - 1 {
                                Divider().opacity(0.45)
                            }
                        }
                    }
                    .padding(.horizontal, 10)
                    .padding(.vertical, 6)
                    .background(AppTheme.insetBackground)
                    .clipShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
                    .overlay(
                        RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous)
                            .strokeBorder(AppTheme.hairlineBorder(for: colorScheme), lineWidth: 0.5)
                    )
                }
            }
            .contentShape(Rectangle())
            .onTapGesture(perform: onOpenDetail)

            Divider().opacity(0.45)

            VStack(alignment: .leading, spacing: 9) {
                HStack(spacing: 12) {
                    Label("耗时 \(DateFormatters.formatDuration(batch.durationSec))", systemImage: "clock")
                        .lineLimit(1)
                    if let ts = batch.finishedAt ?? batch.updatedAt ?? batch.createdAt {
                        Label(DateFormatters.formatShort(ts), systemImage: "calendar")
                            .lineLimit(1)
                    }
                    Spacer(minLength: 4)
                    Button(action: onOpenDetail) {
                        HStack(spacing: 2) {
                            Text("详情")
                            Image(systemName: "chevron.right")
                                .font(.system(size: 9, weight: .semibold))
                        }
                        .foregroundColor(.secondary)
                    }
                    .buttonStyle(.plain)
                }
                .font(.caption2)
                .foregroundColor(.secondary)
                .contentShape(Rectangle())
                .onTapGesture(perform: onOpenDetail)

                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        if !batch.items.isEmpty {
                            ActionPillButton(
                                title: expanded ? "收起明细" : "明细 (\(batch.total))",
                                icon: expanded ? "chevron.up" : "chevron.down",
                                variant: .neutral,
                                size: .compact
                            ) {
                                withAnimation(.easeInOut(duration: 0.2)) {
                                    expanded.toggle()
                                }
                            }
                        }

                        if batch.tmuxAlive {
                            ActionPillButton(
                                title: "终端",
                                icon: "terminal",
                                tint: .accentColor,
                                variant: .tinted,
                                size: .compact,
                                action: onOpenTerminal
                            )
                            ActionPillButton(
                                title: isCancelling ? "停止中..." : "停止",
                                icon: "stop.fill",
                                variant: .destructive,
                                size: .compact,
                                isLoading: isCancelling,
                                action: onCancel
                            )
                            .disabled(isCancelling)
                        } else if !batch.isRunning {
                            if batch.hasFailedItems {
                                ActionPillButton(
                                    title: isRetrying ? "重试中..." : "重试失败",
                                    icon: "arrow.clockwise",
                                    tint: .orange,
                                    variant: .tinted,
                                    size: .compact,
                                    isLoading: isRetrying,
                                    action: onRetryFailed
                                )
                                .disabled(isRetrying)
                            }
                            ActionPillButton(
                                title: isDeleting ? "删除中..." : "删除",
                                icon: "trash",
                                variant: .destructive,
                                size: .compact,
                                isLoading: isDeleting,
                                action: onDelete
                            )
                            .disabled(isDeleting)
                        }

                        ActionPillButton(
                            title: "查看日志",
                            icon: "doc.text",
                            tint: .accentColor,
                            variant: .neutral,
                            size: .compact,
                            action: onOpenLogs
                        )
                    }
                }
            }
        }
        .appCard(padding: 14, tint: batch.isRunning ? .blue : (batch.stage == "failed" ? .red : nil))
        .contextMenu {
            Button(action: onOpenDetail) {
                Label("查看下载详情", systemImage: "info.circle")
            }
            Button(action: onOpenLogs) {
                Label("查看实时日志", systemImage: "doc.text")
            }
            if batch.tmuxAlive {
                if !batch.tabId.isEmpty {
                    Button(action: onOpenTerminal) {
                        Label("远程终端", systemImage: "terminal")
                    }
                }
                Button(role: .destructive, action: onCancel) {
                    Label("停止下载", systemImage: "stop.circle")
                }
                .disabled(isCancelling)
            } else if !batch.isRunning {
                if batch.hasFailedItems && !isRetrying {
                    Button(action: onRetryFailed) {
                        Label("重试失败", systemImage: "arrow.clockwise.circle")
                    }
                }
                Divider()
                Button(role: .destructive, action: onDelete) {
                    Label("删除下载记录", systemImage: "trash")
                }
                .disabled(isDeleting)
            }
        }
    }

    private func itemRow(_ item: DownloadItemStatus) -> some View {
        let color = itemColor(item.stage)
        let pct = item.stage == "succeeded" ? 100.0 : item.progress
        return VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 6) {
                Text("#\(item.index + 1)")
                    .font(.caption2.monospacedDigit())
                    .foregroundColor(.secondary)
                Text(item.fileName.isEmpty ? (item.outputPath as NSString).lastPathComponent : item.fileName)
                    .font(.caption.monospaced().weight(.medium))
                    .foregroundColor(.primary)
                    .lineLimit(1)
                    .truncationMode(.middle)
                Spacer(minLength: 4)
                if let size = item.sizeBytes, size > 0 {
                    Text(DateFormatters.formatBytes(size))
                        .font(.caption2.monospacedDigit())
                        .foregroundColor(.secondary)
                }
                Text(JasnaHelpers.formatPct(pct))
                    .font(.caption2.monospacedDigit().weight(.semibold))
                    .foregroundColor(color)
                StatusBadge(
                    text: JasnaHelpers.downloadItemStageLabel(item.stage),
                    color: color,
                    compact: true
                )
            }

            LinearProgressTrack(progress: pct / 100.0, tint: color, height: 3.5)

            if let detail = item.detail, !detail.isEmpty {
                Text(detail)
                    .font(.caption2.monospaced())
                    .foregroundColor(.secondary)
                    .lineLimit(1)
            }
            if item.stage == "failed", let err = item.error, !err.isEmpty {
                Text(err)
                    .font(.caption2)
                    .foregroundColor(.red)
                    .lineLimit(2)
            }
        }
        .padding(.vertical, 6)
    }

    private func itemColor(_ stage: String) -> Color {
        switch stage {
        case "succeeded": return .green
        case "failed": return .red
        case "cancelled": return .secondary
        case "downloading": return .blue
        default: return .secondary
        }
    }
}
