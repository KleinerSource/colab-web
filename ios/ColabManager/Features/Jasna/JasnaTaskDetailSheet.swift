import SwiftUI
import UIKit

struct JasnaTaskDetailTarget: Identifiable {
    let id: String
    let initialTask: JasnaTaskStatus
}

struct JasnaTaskDetailSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss
    @Environment(\.colorScheme) private var colorScheme

    let session: String
    let task: JasnaTaskStatus
    let stageColor: Color
    let concurrencyFull: Bool
    let activeTaskCount: Int
    let maxConcurrent: Int
    let isCancelling: Bool
    let isStarting: Bool
    let isResuming: Bool
    let isDeleting: Bool
    let onCancel: () async -> Void
    let onStartParallel: () async -> Void
    let onResume: () async -> Void
    let onRetryUpload: () async -> Void
    let onConfirm: (String) async -> Void
    let onDelete: (() async -> Bool)?
    var onTaskStateChanged: (() -> Void)? = nil
    var onRefresh: (@MainActor () async -> Void)? = nil
    var onOpenTerminalModal: ((String, String, String) -> Void)? = nil

    @State private var showLogsSheet = false
    @State private var confirmCancel = false
    @State private var confirmDelete = false

    private var visibleStages: [JasnaStageStep] {
        task.stages
    }

    private var activeStep: JasnaStageStep? {
        visibleStages.first(where: { $0.status == "active" })
            ?? visibleStages.first(where: { $0.status == "failed" })
            ?? visibleStages.last
    }

    private var parsedSub: (ratio: String, cleaned: String) {
        let rawDetail = activeStep?.detail ?? task.progressText ?? ""
        if activeStep?.key == "processing" {
            return JasnaHelpers.parseSubStage(rawDetail)
        }
        return ("", rawDetail)
    }

    private var currentItem: JasnaTaskItemStatus? {
        guard let items = task.items, !items.isEmpty else { return nil }
        if task.currentItemIndex >= 0 && task.currentItemIndex < items.count {
            return items[task.currentItemIndex]
        }
        return items.first(where: { $0.stage != "succeeded" && $0.stage != "pending" && $0.stage != "failed" && $0.stage != "cancelled" })
    }

    private var effectiveCurrentItemName: String? {
        if let name = task.currentItemName?.trimmingCharacters(in: .whitespacesAndNewlines), !name.isEmpty {
            return name
        }
        return currentItem?.name
    }

    private var hasFileIndicator: Bool {
        task.isBatch || !(task.items ?? []).isEmpty || !(effectiveCurrentItemName ?? "").isEmpty
    }

    private var cleanedDetailText: String {
        JasnaHelpers.cleanProgressDetail(
            parsedSub.cleaned,
            currentItemName: effectiveCurrentItemName,
            hasFileIndicator: hasFileIndicator
        )
    }

    private var remainingTimeInfo: TaskRemainingTimeInfo? {
        guard task.isActive else { return nil }
        if let detail = activeStep?.detail,
           let info = JasnaHelpers.parseTaskRemainingTime(detail, stage: task.stage, model: task.model) {
            return info
        }
        return JasnaHelpers.parseTaskRemainingTime(task.progressText, stage: task.stage, model: task.model)
    }

    private var modelTitle: String {
        task.modelLabel.isEmpty ? task.model : task.modelLabel
    }

    private var displayPercentText: String {
        task.stage == "succeeded" ? "100%" : JasnaHelpers.formatPct(task.progress)
    }

    private var displayProgressRatio: Double {
        (task.stage == "succeeded" ? 100.0 : task.progress) / 100.0
    }

    private var isStuckUploadRetry: Bool {
        task.localOnly != true &&
        task.stage == "retrying" &&
        task.lastStage == "uploading" &&
        task.mode == "run" &&
        !(task.outputPath ?? "").isEmpty
    }

    private var canTriggerUploadRetry: Bool {
        guard task.localOnly != true, !task.tmuxAlive, task.mode == "run", !(task.outputPath ?? "").isEmpty else { return false }
        return task.stage == "succeeded" || (task.stage == "failed" && task.lastStage == "uploading")
    }

    private var hasAnyNotice: Bool {
        let hasError = !(task.error ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        let hasCancelHint = task.stage == "cancelled" && task.localOnly != true
        return hasError || hasCancelHint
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

                        if task.needsConfirm == true {
                            confirmPromptCard
                        }

                        if let items = task.items, !items.isEmpty {
                            batchItemsCard(items)
                        }

                        timingAndPathsCard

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
            .navigationTitle("任务详情")
            .navigationBarTitleDisplayMode(.inline)
            .toolbarBackground(AppTheme.cardBackground, for: .navigationBar)
            .toolbarBackground(.visible, for: .navigationBar)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
                if task.localOnly != true {
                    ToolbarItem(placement: .navigationBarTrailing) {
                        Button {
                            showLogsSheet = true
                        } label: {
                            Image(systemName: "doc.text")
                        }
                        .accessibilityLabel("查看日志")
                    }
                }
            }
            .sheet(isPresented: $showLogsSheet) {
                JasnaTaskLogsSheet(
                    session: session,
                    target: JasnaLogTarget(task: task),
                    onTaskStateChanged: onTaskStateChanged,
                    onAttachTerminal: { dismiss() }
                )
                .environmentObject(store)
            }
            .confirmationDialog(
                task.isWaiting ? "确认取消等待任务？" : "确认停止该视频任务？",
                isPresented: $confirmCancel,
                titleVisibility: .visible
            ) {
                Button(task.isWaiting ? "确认取消等待" : "确认停止任务", role: .destructive) {
                    Task { await onCancel() }
                }
                Button("关闭", role: .cancel) {}
            } message: {
                if task.isWaiting {
                    Text("\(modelTitle) (\(task.id)) 尚在等待队列中，未启动也未占用并发槽位。")
                } else {
                    Text("将优雅中断 \(modelTitle) (\(task.id))，工作目录与 .jasna-resume 断点缓存会保留，停止后可随时点击「恢复编码」原地恢复。")
                }
            }
            .confirmationDialog(
                "确认删除该条推理记录？",
                isPresented: $confirmDelete,
                titleVisibility: .visible
            ) {
                Button("确认删除记录", role: .destructive) {
                    guard let onDelete = onDelete else { return }
                    Task {
                        if await onDelete() {
                            dismiss()
                        }
                    }
                }
                Button("取消", role: .cancel) {}
            } message: {
                Text("仅删除 \(modelTitle) (\(task.id)) 的历史记录与远端状态日志，不会删除磁盘或 Google Drive 上已生成的视频文件。")
            }
        }
    }

    private var headerCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .top, spacing: 10) {
                VStack(alignment: .leading, spacing: 6) {
                    Text(modelTitle)
                        .font(.headline.weight(.bold))
                        .foregroundColor(.primary)
                        .fixedSize(horizontal: false, vertical: true)

                    HStack(spacing: 8) {
                        Button {
                            UIPasteboard.general.string = task.id
                            store.showToast(.success, title: "已复制任务 ID")
                        } label: {
                            HStack(spacing: 4) {
                                Text(task.id)
                                    .font(.caption.monospaced())
                                Image(systemName: "doc.on.doc")
                                    .font(.system(size: 10))
                            }
                            .foregroundColor(.secondary)
                        }
                        .buttonStyle(.plain)

                        StatusBadge(
                            text: JasnaHelpers.stageLabel(task.stage, model: task.model, mode: task.mode),
                            color: stageColor,
                            compact: true,
                            dot: task.isActive || task.isWaiting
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
                StatusBadge(
                    text: task.mode == "trial" ? "试用测速" : "正式修复",
                    color: task.mode == "trial" ? .purple : .green,
                    compact: true
                )
                if let eta = remainingTimeInfo {
                    StatusBadge(text: eta.primaryLabel, color: .cyan, icon: "clock", compact: true)
                }
                if task.localOnly == true {
                    StatusBadge(text: "本地存档", color: .secondary, compact: true)
                }
                if task.isBatch {
                    let prefix = task.inputSource == "dir" ? "目录批处理" : "顺序队列"
                    let totalCount = max(task.totalItems, task.items?.count ?? 0)
                    let countText = totalCount > 0 ? "\(prefix) \(task.completedItems)/\(totalCount)" : prefix
                    StatusBadge(text: countText, color: .indigo, icon: "square.stack.3d.up", compact: true)
                }
                if task.isWaiting {
                    StatusBadge(text: "等待队列 #\(task.queuePosition ?? 1)", color: .orange, icon: "clock", compact: true)
                }
                if task.resumeCount > 0 {
                    StatusBadge(text: "已恢复 \(task.resumeCount) 次", color: .blue, icon: "arrow.clockwise", compact: true)
                } else if task.hasResumeCache && !task.isActive {
                    StatusBadge(text: "含断点缓存", color: .teal, icon: "archivebox", compact: true)
                }
            }
        }
        .appCard(padding: 14, tint: task.stage == "failed" ? .red : (task.isActive ? stageColor : nil))
    }

    private var progressCard: some View {
        VStack(alignment: .leading, spacing: 11) {
            if !visibleStages.isEmpty {
                TaskCenterStageStrip(
                    stages: visibleStages,
                    progressText: task.progressText,
                    fallbackProgress: task.progress
                )
            }

            if task.isActive, let curName = effectiveCurrentItemName, !curName.isEmpty {
                let totalCount = max(task.totalItems, task.items?.count ?? 0)
                let curIndex = max(1, task.currentItemIndex + 1)
                HStack(spacing: 6) {
                    Image(systemName: "film")
                        .font(.caption)
                        .foregroundColor(stageColor)
                    Text("第 \(curIndex)/\(max(1, totalCount)) 个 · \(curName)")
                        .font(.subheadline.weight(.semibold))
                        .foregroundColor(.primary)
                        .lineLimit(2)
                }
            }

            if visibleStages.isEmpty {
                LinearProgressTrack(
                    progress: displayProgressRatio,
                    tint: stageColor,
                    height: 7
                )
            }

            let detailSummary: String = {
                if task.isWaiting {
                    return "等待前序任务完成（不占用并发槽位），可点击下方「并行执行」立即启动。"
                }
                if !cleanedDetailText.isEmpty {
                    return cleanedDetailText
                }
                if task.stage == "succeeded" {
                    if let remote = task.remotePath, !remote.isEmpty {
                        return "已上传: \(remote)"
                    }
                    if task.mode == "run" {
                        return "全部阶段已完成 · 仅保留本地（未上传）"
                    }
                    return "全部阶段已完成"
                }
                if task.stage == "queued" {
                    return "等待后台启动..."
                }
                return ""
            }()

            if !detailSummary.isEmpty {
                Text(detailSummary)
                    .font(.caption.monospaced())
                    .foregroundColor(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .contextMenu {
                        Button {
                            UIPasteboard.general.string = detailSummary
                            store.showToast(.info, title: "已复制状态信息")
                        } label: {
                            Label("复制内容", systemImage: "doc.on.doc")
                        }
                    }
            }
        }
        .appCard(padding: 14)
    }

    private var confirmPromptCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(.caption)
                    .foregroundColor(.orange)
                Text("需要交互确认：\(task.confirmPrompt ?? "[y/N]")")
                    .font(.caption.weight(.medium))
                    .foregroundColor(.orange)
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: 8) {
                ActionPillButton(
                    title: "确认继续 (Y)",
                    icon: "checkmark",
                    tint: .accentColor,
                    variant: .primary,
                    size: .compact
                ) {
                    Task { await onConfirm("y") }
                }
                ActionPillButton(
                    title: "拒绝 (N)",
                    icon: "xmark",
                    tint: .red,
                    variant: .destructive,
                    size: .compact
                ) {
                    Task { await onConfirm("n") }
                }
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color.orange.opacity(0.10))
        .clipShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous)
                .strokeBorder(Color.orange.opacity(0.30), lineWidth: 0.75)
        )
    }

    private func batchItemsCard(_ items: [JasnaTaskItemStatus]) -> some View {
        let totalCount = max(task.totalItems, items.count)
        let summaryText = task.failedItems > 0
            ? "多部处理明细（已完成 \(task.completedItems)/\(totalCount)，失败 \(task.failedItems)）"
            : "多部处理明细（已完成 \(task.completedItems)/\(totalCount)）"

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

    private func itemDetailRow(_ item: JasnaTaskItemStatus) -> some View {
        let meta = itemVisualMeta(item.stage)
        let isCurrent = task.isActive && item.index == task.currentItemIndex
        let pct = item.stage == "succeeded" ? 100.0 : item.progress
        let stageTitle = JasnaHelpers.itemStageLabel(item.stage, model: task.model)

        return VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                Text("#\(item.index + 1)")
                    .font(.caption2.monospacedDigit().weight(.semibold))
                    .foregroundColor(isCurrent ? meta.color : .secondary)
                Text(item.name)
                    .font(.caption.monospaced().weight(isCurrent ? .bold : .medium))
                    .foregroundColor(.primary)
                    .lineLimit(1)
                    .truncationMode(.middle)
                Spacer(minLength: 4)
                StatusBadge(
                    text: stageTitle,
                    color: meta.color,
                    compact: true,
                    dot: isCurrent
                )
                Text(JasnaHelpers.formatPct(pct))
                    .font(.caption2.monospacedDigit().weight(.semibold))
                    .foregroundColor(meta.color)
                    .fixedSize(horizontal: true, vertical: false)
            }

            LinearProgressTrack(progress: pct / 100.0, tint: meta.color, height: 3.5)

            let itemMedia = JasnaHelpers.formatMediaSummary(
                sizeBytes: item.fileSizeBytes,
                durationSec: item.mediaDurationSec,
                frameCount: item.frameCount,
                fps: item.fps,
                videoWidth: item.videoWidth,
                videoHeight: item.videoHeight,
                bitrateBps: item.bitrateBps
            )
            let itemOutMedia = item.outputMedia.map { JasnaHelpers.formatOutputMediaSummary($0) } ?? ""
            if !itemMedia.isEmpty {
                Text((itemOutMedia.isEmpty ? "" : "源: ") + itemMedia)
                    .font(.caption2.monospaced())
                    .foregroundColor(AppTheme.readableTint(.cyan, for: colorScheme))
            }
            if !itemOutMedia.isEmpty {
                Text("编码后: " + itemOutMedia)
                    .font(.caption2.monospaced())
                    .foregroundColor(AppTheme.readableTint(.green, for: colorScheme))
            }

            if let err = item.error, !err.isEmpty {
                Text(JasnaHelpers.cleanErrorMessage(err))
                    .font(.caption2)
                    .foregroundColor(.red)
                    .fixedSize(horizontal: false, vertical: true)
            } else if let remote = item.remotePath, !remote.isEmpty {
                Text("GD: \(remote)")
                    .font(.caption2.monospaced())
                    .foregroundColor(.indigo)
                    .fixedSize(horizontal: false, vertical: true)
            } else if let detail = item.detail, !detail.isEmpty {
                Text(detail)
                    .font(.caption2.monospaced())
                    .foregroundColor(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(.vertical, 8)
    }

    private var uploadPathDisplay: (label: String, value: String, color: Color)? {
        if let remote = task.remotePath, !remote.isEmpty {
            return ("上传目录 (已上传)", remote, .indigo)
        }
        guard task.mode == "run" else {
            return nil
        }
        let modeLow = task.uploadMode.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard task.autoUpload && !modeLow.isEmpty && modeLow != "none" && task.stage != "succeeded" else {
            return ("上传目录", "仅保留本地（未上传云端）", .red)
        }
        let destRaw = (modeLow == "local_dir" ? (task.localCopyDir ?? "") : (task.driveDest ?? ""))
            .trimmingCharacters(in: .whitespacesAndNewlines)
        let modeLabel: String
        switch modeLow {
        case "rclone": modeLabel = "rclone"
        case "drive_mount": modeLabel = "Drive 挂载"
        case "local_dir": modeLabel = "本机归档"
        default: modeLabel = modeLow
        }
        let resolvedDest = JasnaUploadPathFormatter.resolveTargetPath(
            destDir: destRaw,
            outputPath: task.outputPath,
            outputDir: task.outputDir,
            uploadSuffix: task.uploadSuffix,
            inputSource: task.inputSource
        )
        let destText = "\(resolvedDest.isEmpty ? "未配置路径" : resolvedDest) (\(modeLabel))"
        return ("当前上传路径", destText, .blue)
    }

    private var taskOutputMediaSummary: (title: String, summary: OutputMediaInfo)? {
        guard let outMedia = JasnaHelpers.resolveOutputMediaSummary(items: task.items ?? [], fallback: task.outputMedia) else {
            return nil
        }
        let isMulti = task.inputSource == "batch" || task.inputSource == "dir"
        return (isMulti ? "编码后统计" : "编码后视频", outMedia)
    }

    private var taskMediaSummary: (title: String, summary: OutputMediaInfo, videoCount: Int)? {
        let isMulti = task.inputSource == "batch" || task.inputSource == "dir"
        let items = task.items ?? []
        let snapshots = items.map {
            OutputMediaInfo(
                fileSizeBytes: $0.fileSizeBytes,
                mediaDurationSec: $0.mediaDurationSec,
                frameCount: $0.frameCount,
                fps: $0.fps,
                videoWidth: $0.videoWidth,
                videoHeight: $0.videoHeight,
                bitrateBps: $0.bitrateBps
            )
        }
        let agg = JasnaHelpers.aggregateMediaSnapshots(
            snapshots,
            fallbackSize: task.fileSizeBytes,
            fallbackDuration: task.mediaDurationSec,
            fallbackFrames: task.frameCount,
            fallbackFPS: task.fps,
            fallbackWidth: task.videoWidth,
            fallbackHeight: task.videoHeight,
            fallbackBitrate: task.bitrateBps
        )
        guard agg.hasData else { return nil }
        let hasOutput = taskOutputMediaSummary != nil
        let count = isMulti ? max(task.totalItems, items.count) : 0
        let title = isMulti ? "\(hasOutput ? "源" : "")视频统计" : "\(hasOutput ? "源" : "")视频信息"
        return (title, agg, count)
    }

    private var timingAndPathsCard: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("时间与路径信息")
                .font(.caption.weight(.semibold))
                .foregroundColor(.secondary)

            VStack(alignment: .leading, spacing: 8) {
                if task.isWaiting {
                    infoRow(label: "入队时间", value: DateFormatters.formatShort(task.queuedAt ?? task.createdAt))
                    infoRow(label: "耗时", value: "等待中")
                } else {
                    infoRow(label: "开始时间", value: DateFormatters.formatShort(task.startedAt ?? task.createdAt))
                    let endVal: String = {
                        if let fin = task.finishedAt {
                            return DateFormatters.formatShort(fin)
                        }
                        if task.isFinished {
                            return DateFormatters.formatShort(task.updatedAt)
                        }
                        return "-"
                    }()
                    infoRow(label: "结束时间", value: endVal)
                    infoRow(
                        label: task.isActive ? "已耗时" : "总耗时",
                        value: DateFormatters.formatDuration(task.durationSec),
                        valueColor: AppTheme.readableTint(.green, for: colorScheme)
                    )
                }
            }

            if let mediaSummary = taskMediaSummary {
                Divider().opacity(0.45)
                JasnaMediaMetricPills(
                    title: mediaSummary.title,
                    icon: "film",
                    accent: .cyan,
                    summary: mediaSummary.summary,
                    videoCount: mediaSummary.videoCount
                )
            }

            if let outputSummary = taskOutputMediaSummary {
                Divider().opacity(0.45)
                JasnaMediaMetricPills(
                    title: outputSummary.title,
                    icon: "checkmark.seal",
                    accent: .green,
                    summary: outputSummary.summary,
                    videoCount: 0
                )
            }

            Divider().opacity(0.45)

            VStack(alignment: .leading, spacing: 10) {
                if let inputDir = task.inputDir, !inputDir.isEmpty {
                    pathRow(label: "输入目录", value: inputDir, copyValue: inputDir)
                }
                if let inputPath = task.inputPath, !inputPath.isEmpty, task.inputSource != "dir" {
                    pathRow(label: "输入视频", value: inputPath, copyValue: inputPath)
                }
                if let videoURL = task.videoURL, !videoURL.isEmpty {
                    pathRow(label: "视频来源", value: videoURL, copyValue: videoURL)
                }
                if let out = (task.outputPath?.isEmpty == false ? task.outputPath : task.outputDir), !out.isEmpty {
                    pathRow(label: "输出路径", value: out, copyValue: out)
                }
                if let uploadInfo = uploadPathDisplay {
                    pathRow(
                        label: uploadInfo.label,
                        value: uploadInfo.value,
                        valueColor: AppTheme.readableTint(uploadInfo.color, for: colorScheme),
                        copyValue: uploadInfo.color == .red ? nil : uploadInfo.value
                    )
                }
                if let workDir = task.workDir, !workDir.isEmpty {
                    pathRow(label: "工作目录", value: workDir, copyValue: workDir)
                }
                if task.localOnly != true && !task.tmuxSession.isEmpty {
                    pathRow(label: "tmux 会话", value: "\(task.tmuxSession) (\(task.tmuxAlive ? "运行中" : "已退出"))")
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
                .font(.caption.monospacedDigit().weight(.medium))
                .foregroundColor(valueColor)
        }
    }

    @ViewBuilder
    private func pathRow(label: String, value: String, valueColor: Color = .primary, copyValue: String? = nil) -> some View {
        let content = VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                Text(label)
                    .font(.caption2.weight(.medium))
                    .foregroundColor(.secondary)
                Spacer(minLength: 8)
                if let copyVal = copyValue, !copyVal.isEmpty {
                    Button {
                        UIPasteboard.general.string = copyVal
                        store.showToast(.info, title: "已复制路径")
                    } label: {
                        HStack(spacing: 3) {
                            Image(systemName: "doc.on.doc")
                            Text("复制")
                        }
                        .font(.caption2.weight(.medium))
                        .foregroundColor(.secondary)
                        .padding(.horizontal, 5)
                        .padding(.vertical, 2)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                }
            }
            Text(value)
                .font(.caption.monospaced())
                .foregroundColor(valueColor)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        if let copyVal = copyValue, !copyVal.isEmpty {
            content.contextMenu {
                Button {
                    UIPasteboard.general.string = copyVal
                    store.showToast(.info, title: "已复制路径")
                } label: {
                    Label("复制路径", systemImage: "doc.on.doc")
                }
            }
        } else {
            content
        }
    }

    private var noticesSection: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let rawErr = task.error, !rawErr.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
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

            if task.stage == "cancelled" && task.localOnly != true {
                HStack(alignment: .top, spacing: 8) {
                    Image(systemName: "arrow.clockwise.circle")
                        .font(.caption.weight(.semibold))
                        .foregroundColor(.orange)
                        .padding(.top, 2)
                    Text("任务已停止，工作目录与断点缓存已保留，点击下方「恢复编码」即可原地恢复。")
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
                    if task.localOnly != true {
                        ActionPillButton(
                            title: "查看日志",
                            icon: "doc.text",
                            tint: .accentColor,
                            variant: .neutral,
                            size: .regular
                        ) {
                            showLogsSheet = true
                        }
                    }

                    if task.localOnly != true && !task.isWaiting && !task.tabId.isEmpty {
                        ActionPillButton(
                            title: "远程终端",
                            icon: "terminal",
                            tint: .accentColor,
                            variant: .tinted,
                            size: .regular
                        ) {
                            let tabId = task.tabId
                            let title = "Jasna-\(task.id.suffix(4))"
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

                    if task.isWaiting {
                        if task.localOnly != true {
                            ActionPillButton(
                                title: isStarting ? "启动中..." : "并行执行",
                                icon: "play.fill",
                                tint: .green,
                                variant: .primary,
                                size: .regular,
                                isLoading: isStarting
                            ) {
                                Task { await onStartParallel() }
                            }
                            .disabled(isStarting || concurrencyFull)
                        }
                        ActionPillButton(
                            title: isCancelling ? "取消中..." : "取消等待",
                            icon: "xmark",
                            variant: .destructive,
                            size: .regular,
                            isLoading: isCancelling
                        ) {
                            confirmCancel = true
                        }
                        .disabled(isCancelling)
                    } else if task.isActive || task.tmuxAlive {
                        if isStuckUploadRetry {
                            ActionPillButton(
                                title: "重试上传",
                                icon: "icloud.and.arrow.up",
                                tint: .indigo,
                                variant: .tinted,
                                size: .regular
                            ) {
                                Task { await onRetryUpload() }
                            }
                        }
                        ActionPillButton(
                            title: isCancelling ? "停止中..." : "停止任务",
                            icon: "stop.fill",
                            variant: .destructive,
                            size: .regular,
                            isLoading: isCancelling
                        ) {
                            confirmCancel = true
                        }
                        .disabled(isCancelling)
                    } else {
                        if task.canResume {
                            ActionPillButton(
                                title: isResuming ? "恢复中..." : "恢复编码",
                                icon: "arrow.clockwise",
                                tint: .blue,
                                variant: .tinted,
                                size: .regular,
                                isLoading: isResuming
                            ) {
                                Task { await onResume() }
                            }
                            .disabled(isResuming)
                        }
                        if canTriggerUploadRetry {
                            ActionPillButton(
                                title: task.stage == "failed" && task.lastStage == "uploading" ? "重试上传" : "传 GD",
                                icon: "icloud.and.arrow.up",
                                tint: .indigo,
                                variant: .tinted,
                                size: .regular
                            ) {
                                Task { await onRetryUpload() }
                            }
                        }
                        if onDelete != nil {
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
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 10)
            }
        }
        .background(AppTheme.cardBackground, ignoresSafeAreaEdges: .bottom)
    }

    private func itemVisualMeta(_ stage: String) -> (color: Color, icon: String) {
        switch stage {
        case "succeeded": return (.green, "checkmark.circle.fill")
        case "failed", "cancelled": return (.red, "xmark.circle.fill")
        case "scanning": return (.blue, "waveform")
        case "encoding": return (.purple, "cpu")
        case "upscaling": return (.pink, "sparkles")
        case "exporting": return (.cyan, "film")
        case "denoising", "processing", "uploading": return (.accentColor, "play.circle.fill")
        default: return (.secondary, "circle")
        }
    }
}
