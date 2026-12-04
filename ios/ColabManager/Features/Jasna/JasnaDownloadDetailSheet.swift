import SwiftUI
import UIKit

struct JasnaDownloadDetailTarget: Identifiable {
    let id: String
    let initialBatch: DownloadBatchStatus
}

struct JasnaDownloadDetailSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss
    @Environment(\.colorScheme) private var colorScheme

    let session: String
    let batch: DownloadBatchStatus
    let isCancelling: Bool
    let isRetrying: Bool
    let isDeleting: Bool
    let onRetryFailed: () async -> Void
    let onCancel: () async -> Void
    let onDelete: () async -> Bool
    var onStateChanged: (() -> Void)? = nil
    var onRefresh: (@MainActor () async -> Void)? = nil
    var onOpenTerminalModal: ((String, String, String) -> Void)? = nil

    @State private var showLogsSheet = false
    @State private var confirmCancel = false
    @State private var confirmDelete = false

    private var stageColor: Color {
        switch batch.stage {
        case "succeeded": return .green
        case "partial": return .orange
        case "failed": return .red
        case "cancelled": return .secondary
        default: return .blue
        }
    }

    private var displayPercentText: String {
        batch.stage == "succeeded" ? "100%" : JasnaHelpers.formatPct(batch.progress)
    }

    private var displayProgressRatio: Double {
        (batch.stage == "succeeded" ? 100.0 : batch.progress) / 100.0
    }

    private var totalSizeBytes: Int64 {
        batch.items.reduce(Int64(0)) { partial, item in
            partial + max(0, item.sizeBytes ?? 0)
        }
    }

    private var hasAnyNotice: Bool {
        let hasError = !(batch.error ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        return hasError || batch.stage == "cancelled"
    }

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                Divider()
                    .opacity(0.45)

                ScrollView {
                    VStack(alignment: .leading, spacing: 12) {
                        headerCard
                        progressCard

                        if !batch.items.isEmpty {
                            itemsCard(batch.items)
                        }

                        timingAndConfigCard

                        if hasAnyNotice {
                            noticesSection
                        }
                    }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 12)
                    .background(AlwaysBounceVerticalAnchor())
                }
                .alwaysBounceVertically()
                .reliableRefreshable {
                    await onRefresh?()
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .clipped()
                .background(AppTheme.canvasBackground)

                bottomActionBar
            }
            .background(AppTheme.canvasBackground)
            .navigationTitle("下载详情")
            .navigationBarTitleDisplayMode(.inline)
            .toolbarBackground(AppTheme.cardBackground, for: .navigationBar)
            .toolbarBackground(.visible, for: .navigationBar)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
                ToolbarItem(placement: .navigationBarTrailing) {
                    Button {
                        showLogsSheet = true
                    } label: {
                        Image(systemName: "doc.text")
                    }
                    .accessibilityLabel("查看日志")
                }
            }
            .sheet(isPresented: $showLogsSheet) {
                JasnaTaskLogsSheet(
                    session: session,
                    target: JasnaLogTarget(download: batch),
                    onTaskStateChanged: onStateChanged,
                    onAttachTerminal: { dismiss() }
                )
                .environmentObject(store)
            }
            .confirmationDialog(
                "确认停止该批量下载？",
                isPresented: $confirmCancel,
                titleVisibility: .visible
            ) {
                Button("确认停止下载", role: .destructive) {
                    Task { await onCancel() }
                }
                Button("取消", role: .cancel) {}
            } message: {
                Text("停止 \(batch.id) 后，已完成的视频与 .part 临时文件将保留，后续可点击「重试失败」继续断点下载。")
            }
            .confirmationDialog(
                "确认删除该条下载记录？",
                isPresented: $confirmDelete,
                titleVisibility: .visible
            ) {
                Button("确认删除记录", role: .destructive) {
                    Task {
                        if await onDelete() {
                            dismiss()
                        }
                    }
                }
                Button("取消", role: .cancel) {}
            } message: {
                Text("仅删除 \(batch.id) 的下载记录与日志，不会删除 \(batch.targetDir) 中已下载的视频文件。")
            }
        }
    }

    private var headerCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .top, spacing: 10) {
                VStack(alignment: .leading, spacing: 6) {
                    Text("批量视频下载")
                        .font(.headline.weight(.bold))
                        .foregroundColor(.primary)
                        .fixedSize(horizontal: false, vertical: true)

                    HStack(spacing: 8) {
                        Button {
                            UIPasteboard.general.string = batch.id
                            store.showToast(.success, title: "已复制批次 ID")
                        } label: {
                            HStack(spacing: 4) {
                                Text(batch.id)
                                    .font(.caption.monospaced())
                                Image(systemName: "doc.on.doc")
                                    .font(.system(size: 10))
                            }
                            .foregroundColor(.secondary)
                        }
                        .buttonStyle(.plain)

                        StatusBadge(
                            text: JasnaHelpers.downloadStageLabel(batch.stage),
                            color: stageColor,
                            compact: true,
                            dot: batch.isRunning
                        )
                    }
                }

                Spacer(minLength: 6)

                Text(displayPercentText)
                    .font(.title3.monospacedDigit().weight(.bold))
                    .foregroundColor(stageColor)
                    .fixedSize(horizontal: true, vertical: false)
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
                if batch.running > 0 {
                    StatusBadge(text: "下载中 \(batch.running)", color: .blue, compact: true)
                }
                StatusBadge(text: "\(batch.concurrency) 线程", color: .secondary, compact: true)
                if batch.skipExisting {
                    StatusBadge(text: "跳过已存在", color: .teal, compact: true)
                }
                if batch.skipProbe {
                    StatusBadge(text: "跳过探测", color: .secondary, compact: true)
                }
            }
        }
        .appCard(padding: 14, tint: batch.isRunning ? .blue : (batch.stage == "failed" ? .red : nil))
    }

    private var progressCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Text(JasnaHelpers.downloadStageLabel(batch.stage))
                    .font(.subheadline.weight(.semibold))
                    .foregroundColor(.primary)
                Spacer(minLength: 6)
                if totalSizeBytes > 0 {
                    Text(DateFormatters.formatBytes(totalSizeBytes))
                        .font(.caption.monospacedDigit())
                        .foregroundColor(.secondary)
                }
            }

            LinearProgressTrack(
                progress: displayProgressRatio,
                tint: stageColor,
                height: 7
            )

            Text(stageSummaryText)
                .font(.caption.monospaced())
                .foregroundColor(.secondary)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
        }
        .appCard(padding: 14)
    }

    private var stageSummaryText: String {
        switch batch.stage {
        case "queued":
            return "正在准备下载环境与队列（共 \(batch.total) 项）..."
        case "downloading":
            return "并发 \(batch.concurrency) 线程下载中 · 已完成 \(batch.completed)/\(batch.total)，进行中 \(batch.running) 项"
        case "succeeded":
            return "全部 \(batch.total) 个文件已下载至 \(batch.targetDir)"
        case "partial":
            return "已完成 \(batch.completed)/\(batch.total)，其中 \(batch.failed) 项失败；可点击下方「重试失败」断点续传"
        case "failed":
            return "批量下载失败（已完成 \(batch.completed)/\(batch.total)，失败 \(batch.failed)）"
        case "cancelled":
            return "下载已中断（已完成 \(batch.completed)/\(batch.total)），保留 .part 断点缓存"
        default:
            return "已完成 \(batch.completed)/\(batch.total)"
        }
    }

    private func itemsCard(_ items: [DownloadItemStatus]) -> some View {
        let summaryText = batch.failed > 0
            ? "下载文件明细（已完成 \(batch.completed)/\(batch.total)，失败 \(batch.failed)）"
            : "下载文件明细（已完成 \(batch.completed)/\(batch.total)）"

        return VStack(alignment: .leading, spacing: 10) {
            Text(summaryText)
                .font(.caption.weight(.semibold))
                .foregroundColor(.secondary)

            VStack(spacing: 0) {
                ForEach(Array(items.enumerated()), id: \.element.id) { idx, item in
                    itemDetailRow(item)
                    if idx < items.count - 1 {
                        Divider().opacity(0.45)
                    }
                }
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 4)
            .background(AppTheme.insetBackground)
            .clipShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous)
                    .strokeBorder(AppTheme.hairlineBorder(for: colorScheme), lineWidth: 0.5)
            )
        }
        .appCard(padding: 14)
    }

    private func itemDetailRow(_ item: DownloadItemStatus) -> some View {
        let color = itemColor(item.stage)
        let pct = item.stage == "succeeded" ? 100.0 : item.progress
        let displayName = item.fileName.isEmpty
            ? (item.outputPath as NSString).lastPathComponent
            : item.fileName

        return VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                Text("#\(item.index + 1)")
                    .font(.caption2.monospacedDigit().weight(.semibold))
                    .foregroundColor(item.stage == "downloading" ? color : .secondary)
                Text(displayName)
                    .font(.caption.monospaced().weight(item.stage == "downloading" ? .bold : .medium))
                    .foregroundColor(.primary)
                    .lineLimit(1)
                    .truncationMode(.middle)
                Spacer(minLength: 4)
                if let size = item.sizeBytes, size > 0 {
                    Text(DateFormatters.formatBytes(size))
                        .font(.caption2.monospacedDigit())
                        .foregroundColor(.secondary)
                }
                StatusBadge(
                    text: JasnaHelpers.downloadItemStageLabel(item.stage),
                    color: color,
                    compact: true,
                    dot: item.stage == "downloading"
                )
                Text(JasnaHelpers.formatPct(pct))
                    .font(.caption2.monospacedDigit().weight(.semibold))
                    .foregroundColor(color)
                    .fixedSize(horizontal: true, vertical: false)
            }

            LinearProgressTrack(progress: pct / 100.0, tint: color, height: 3.5)

            if !item.outputPath.isEmpty {
                Text(item.outputPath)
                    .font(.caption2.monospaced())
                    .foregroundColor(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
            }

            if !item.url.isEmpty {
                HStack(alignment: .top, spacing: 6) {
                    Text(item.url)
                        .font(.caption2.monospaced())
                        .foregroundColor(.secondary)
                        .lineLimit(2)
                        .truncationMode(.middle)
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    Button {
                        UIPasteboard.general.string = item.url
                        store.showToast(.success, title: "已复制下载链接")
                    } label: {
                        Image(systemName: "doc.on.doc")
                            .font(.system(size: 11))
                            .foregroundColor(.secondary)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("复制下载链接")
                }
            }

            if let detail = item.detail, !detail.isEmpty {
                Text(detail)
                    .font(.caption2.monospaced())
                    .foregroundColor(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
            }

            if let err = item.error, !err.isEmpty {
                Text(JasnaHelpers.cleanErrorMessage(err))
                    .font(.caption2)
                    .foregroundColor(.red)
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
            }
        }
        .padding(.vertical, 8)
    }

    private var timingAndConfigCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("时间与路径信息")
                .font(.caption.weight(.semibold))
                .foregroundColor(.secondary)

            VStack(alignment: .leading, spacing: 6) {
                infoRow(label: "开始时间", value: DateFormatters.formatShort(batch.startedAt ?? batch.createdAt))
                let endVal: String = {
                    if let fin = batch.finishedAt {
                        return DateFormatters.formatShort(fin)
                    }
                    if !batch.isRunning {
                        return DateFormatters.formatShort(batch.updatedAt)
                    }
                    return "-"
                }()
                infoRow(label: "结束时间", value: endVal)
                infoRow(
                    label: batch.isRunning ? "已耗时" : "总耗时",
                    value: DateFormatters.formatDuration(batch.durationSec),
                    valueColor: .green
                )
            }

            Divider().opacity(0.45)

            VStack(alignment: .leading, spacing: 8) {
                HStack(alignment: .top, spacing: 8) {
                    pathRow(label: "目标目录", value: batch.targetDir)
                    Button {
                        UIPasteboard.general.string = batch.targetDir
                        store.showToast(.success, title: "已复制目标目录")
                    } label: {
                        Image(systemName: "doc.on.doc")
                            .font(.caption)
                            .foregroundColor(.secondary)
                            .padding(.top, 4)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("复制目标目录")
                }

                let policyText = "\(batch.concurrency) 线程 · \(batch.skipExisting ? "跳过已存在文件" : "覆盖已存在文件") · \(batch.skipProbe ? "跳过大小探测" : "预检文件大小")"
                pathRow(label: "下载策略", value: policyText)

                if !batch.tmuxSession.isEmpty {
                    pathRow(label: "tmux 会话", value: "\(batch.tmuxSession) (\(batch.tmuxAlive ? "运行中" : "已退出"))")
                }
            }
        }
        .appCard(padding: 14)
    }

    private func infoRow(label: String, value: String, valueColor: Color = .primary) -> some View {
        HStack(spacing: 8) {
            Text(label)
                .font(.caption)
                .foregroundColor(.secondary)
            Spacer(minLength: 8)
            Text(value)
                .font(.caption.monospaced())
                .foregroundColor(valueColor)
                .textSelection(.enabled)
        }
    }

    private func pathRow(label: String, value: String, valueColor: Color = .primary) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(label)
                .font(.caption2.weight(.medium))
                .foregroundColor(.secondary)
            Text(value)
                .font(.caption.monospaced())
                .foregroundColor(valueColor)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var noticesSection: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let rawErr = batch.error, !rawErr.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                HStack(alignment: .top, spacing: 8) {
                    Image(systemName: "exclamationmark.octagon.fill")
                        .font(.caption.weight(.semibold))
                        .foregroundColor(.red)
                        .padding(.top, 2)
                    Text(JasnaHelpers.cleanErrorMessage(rawErr))
                        .font(.caption)
                        .foregroundColor(.red)
                        .fixedSize(horizontal: false, vertical: true)
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .padding(12)
                .background(Color.red.opacity(colorScheme == .dark ? 0.14 : 0.09))
                .clipShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
                .overlay(
                    RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous)
                        .strokeBorder(Color.red.opacity(0.28), lineWidth: 0.75)
                )
            }

            if batch.stage == "cancelled" {
                HStack(alignment: .top, spacing: 8) {
                    Image(systemName: "arrow.clockwise.circle")
                        .font(.caption.weight(.semibold))
                        .foregroundColor(.orange)
                        .padding(.top, 2)
                    Text("批量下载已停止，已完成的视频与 .part 临时文件已保留，点击下方「重试失败」可继续断点下载。")
                        .font(.caption)
                        .foregroundColor(.orange)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .padding(12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Color.orange.opacity(0.10))
                .clipShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
                .overlay(
                    RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous)
                        .strokeBorder(Color.orange.opacity(0.28), lineWidth: 0.75)
                )
            }
        }
    }

    private var bottomActionBar: some View {
        VStack(spacing: 0) {
            Divider()
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    ActionPillButton(
                        title: "查看日志",
                        icon: "doc.text",
                        tint: .accentColor,
                        variant: .neutral,
                        size: .regular
                    ) {
                        showLogsSheet = true
                    }

                    if batch.tmuxAlive && !batch.tabId.isEmpty {
                        ActionPillButton(
                            title: "远程终端",
                            icon: "terminal",
                            tint: .accentColor,
                            variant: .tinted,
                            size: .regular
                        ) {
                            let tabId = batch.tabId
                            let title = "下载-\(batch.id.suffix(4))"
                            dismiss()
                            if let onOpenTerminalModal {
                                onOpenTerminalModal(session, tabId, title)
                            } else {
                                store.openTerminal(
                                    session: session,
                                    tabId: tabId,
                                    title: title
                                )
                            }
                        }
                    }

                    if batch.tmuxAlive {
                        ActionPillButton(
                            title: isCancelling ? "停止中..." : "停止下载",
                            icon: "stop.fill",
                            variant: .destructive,
                            size: .regular,
                            isLoading: isCancelling
                        ) {
                            confirmCancel = true
                        }
                        .disabled(isCancelling)
                    } else if !batch.isRunning {
                        if batch.hasFailedItems {
                            ActionPillButton(
                                title: isRetrying ? "重试中..." : "重试失败",
                                icon: "arrow.clockwise",
                                tint: .orange,
                                variant: .tinted,
                                size: .regular,
                                isLoading: isRetrying
                            ) {
                                Task { await onRetryFailed() }
                            }
                            .disabled(isRetrying)
                        }

                        ActionPillButton(
                            title: isDeleting ? "删除中..." : "删除记录",
                            icon: "trash",
                            variant: .destructive,
                            size: .regular,
                            isLoading: isDeleting
                        ) {
                            confirmDelete = true
                        }
                        .disabled(isDeleting)
                    }
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 10)
            }
        }
        .background(AppTheme.cardBackground, ignoresSafeAreaEdges: .bottom)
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
