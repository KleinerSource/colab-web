import SwiftUI
import UIKit

struct JasnaManagedTaskDetailSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss
    @Environment(\.colorScheme) private var colorScheme

    let task: ManagedTask
    var onOpenLogs: (ManagedTask) -> Void
    var onEdit: (ManagedTask) -> Void
    var onClone: (ManagedTask) -> Void
    var onOpenTerminalModal: ((String, String, String) -> Void)? = nil

    @State private var busy = false
    @State private var reassignTargetNode = ""
    @State private var dispatchTargetNode = ""
    @State private var confirmCancel = false
    @State private var confirmStop = false
    @State private var confirmDelete = false

    private var liveTask: ManagedTask {
        store.taskPool?.tasks.first(where: { $0.id == task.id }) ?? task
    }

    private var readyNodes: [NodeScheduleCandidate] {
        (store.taskPool?.nodes ?? []).filter {
            liveTask.spec.mode == "trial" ? $0.eligibleForTrial : $0.eligibleForRun
        }
    }

    private var pctText: String {
        liveTask.state == .succeeded ? "100%" : JasnaHelpers.formatPct(liveTask.progress)
    }

    private var stateColor: Color {
        switch liveTask.state {
        case .succeeded: return .green
        case .failed: return .red
        case .cancelled, .paused: return .secondary
        case .pending: return .orange
        case .dispatching, .running: return .accentColor
        }
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    headerCard
                    if let wait = liveTask.waitReason, !wait.isEmpty, liveTask.state.isQueued {
                        let waitTint = AppTheme.readableTint(.orange, for: colorScheme)
                        HStack(spacing: 8) {
                            Image(systemName: "clock.badge.exclamationmark")
                                .foregroundColor(waitTint)
                            Text("调度等待原因：\(wait)")
                                .font(.caption)
                                .foregroundColor(waitTint)
                        }
                        .appCard(padding: 12, tint: .orange)
                    }
                    if liveTask.needsConfirm {
                        confirmCard
                    }
                    stageCard
                    pathsAndTimingCard
                    specCard
                    if !liveTask.items.isEmpty {
                        itemsCard
                    } else if !liveTask.inputItems.isEmpty {
                        queuedInputItemsCard
                    }
                    if !liveTask.attempts.isEmpty {
                        attemptsCard
                    }
                    if let err = liveTask.error, !err.isEmpty {
                        let errTint = AppTheme.readableTint(.red, for: colorScheme)
                        HStack(alignment: .top, spacing: 8) {
                            Image(systemName: "exclamationmark.triangle.fill")
                                .foregroundColor(errTint)
                            Text(err)
                                .font(.caption)
                                .foregroundColor(errTint)
                        }
                        .appCard(padding: 12, tint: .red)
                    }
                    actionsCard
                }
                .padding()
                .background(AlwaysBounceVerticalAnchor())
            }
            .alwaysBounceVertically()
            .reliableRefreshable {
                await store.refreshTaskPool()
            }
            .background(AppTheme.canvasBackground)
            .navigationTitle(liveTask.title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbarBackground(AppTheme.cardBackground, for: .navigationBar)
            .toolbarBackground(.visible, for: .navigationBar)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
            }
            .confirmationDialog("确认取消该排队任务？", isPresented: $confirmCancel, titleVisibility: .visible) {
                Button("确认取消等待", role: .destructive) {
                    Task { await perform { _ = try await store.api.cancelManagedTask(id: liveTask.id) } }
                }
                Button("继续保留", role: .cancel) {}
            } message: {
                Text("将移出待调度队列并标记为已取消：\(liveTask.title)")
            }
            .confirmationDialog("确认停止正在运行的任务？", isPresented: $confirmStop, titleVisibility: .visible) {
                Button("确认停止任务", role: .destructive) {
                    Task { await perform { _ = try await store.api.cancelManagedTask(id: liveTask.id) } }
                }
                Button("保留运行", role: .cancel) {}
            } message: {
                Text("停止后断点缓存会保留，可随时在历史记录点击「恢复编码」。")
            }
            .confirmationDialog("确认删除本地任务记录？", isPresented: $confirmDelete, titleVisibility: .visible) {
                Button("删除记录", role: .destructive) {
                    Task { await deleteTask() }
                }
                Button("取消", role: .cancel) {}
            }
        }
    }

    private var headerCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 6) {
                StatusBadge(text: liveTask.state.label, color: stateColor, dot: liveTask.state.isActive)
                if !liveTask.assignedNode.isEmpty {
                    StatusBadge(
                        text: liveTask.assignedNodeName.isEmpty ? liveTask.assignedNode : liveTask.assignedNodeName,
                        color: .green,
                        icon: "server.rack",
                        dot: liveTask.state.isActive,
                        flexibleWidth: true
                    )
                }
                Spacer(minLength: 6)
                Text(pctText)
                    .font(.title2.monospacedDigit().bold())
                    .foregroundColor(AppTheme.readableTint(stateColor, for: colorScheme))
                    .fixedSize(horizontal: true, vertical: false)
            }
            FlowLayout(horizontalSpacing: 6, verticalSpacing: 6) {
                StatusBadge(text: liveTask.spec.mode == "trial" ? "试用测速" : "正式修复", color: liveTask.spec.mode == "trial" ? .orange : .green)
                StatusBadge(text: JasnaHelpers.dispatchModeLabel(liveTask.dispatch.mode), color: .blue)
                StatusBadge(text: JasnaHelpers.inputSourceLabel(liveTask.inputSource), color: .secondary)
                if (liveTask.state == .running || liveTask.state == .dispatching),
                   let eta = JasnaHelpers.parseTaskRemainingTime(
                    liveTask.progressText,
                    stage: liveTask.effectiveStage,
                    model: liveTask.spec.model
                   ) {
                    StatusBadge(text: eta.primaryLabel, color: .cyan, icon: "clock")
                }
                if !liveTask.assignedGPU.isEmpty {
                    StatusBadge(text: "GPU #\(liveTask.assignedGPU)", color: .purple)
                }
                if liveTask.external {
                    StatusBadge(text: "节点独立", color: .orange)
                }
                if liveTask.resumeCount > 0 {
                    StatusBadge(text: "已恢复 \(liveTask.resumeCount) 次", color: .orange)
                }
            }
        }
        .appCard()
    }

    private var confirmCard: some View {
        HStack(spacing: 8) {
            Text("等待交互确认：\(liveTask.confirmPrompt ?? "[y/N]")")
                .font(.caption)
                .foregroundColor(AppTheme.readableTint(.orange, for: colorScheme))
            Spacer()
            ActionPillButton(title: "确认 (Y)", tint: .orange, variant: .primary, size: .compact) {
                Task { await sendConfirm("y") }
            }
            ActionPillButton(title: "拒绝 (N)", variant: .destructive, size: .compact) {
                Task { await sendConfirm("n") }
            }
        }
        .appCard(padding: 12, tint: .orange)
    }

    private var stageCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(JasnaHelpers.stageLabel(liveTask.effectiveStage, model: liveTask.spec.model, mode: liveTask.spec.mode))
                    .font(.subheadline.weight(.semibold))
                Spacer()
                let cleanedPt = JasnaHelpers.cleanProgressDetail(liveTask.progressText)
                if !cleanedPt.isEmpty {
                    Text(cleanedPt)
                        .font(.caption2)
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                }
            }
            if !liveTask.stages.isEmpty {
                TaskCenterStageStrip(
                    stages: liveTask.stages,
                    progressText: liveTask.progressText,
                    fallbackProgress: liveTask.progress
                )
            } else {
                LinearProgressTrack(progress: (liveTask.state == .succeeded ? 100.0 : liveTask.progress) / 100.0, tint: stateColor)
            }
        }
        .appCard()
    }

    private var uploadPathDisplay: (label: String, value: String, color: Color, isBold: Bool, copyValue: String?)? {
        if let remote = liveTask.remotePath, !remote.isEmpty {
            return ("上传目录 (已上传)", remote, .indigo, false, remote)
        }
        guard liveTask.spec.mode == "run" else {
            return nil
        }
        let effMode = (liveTask.effectiveUploadMode ?? liveTask.spec.uploadMode)
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased()
        let rawDest: String
        if let effectiveDest = liveTask.effectiveUploadDest, !effectiveDest.isEmpty {
            rawDest = effectiveDest
        } else {
            rawDest = effMode == "local_dir" ? liveTask.spec.localCopyDir : liveTask.spec.driveDest
        }
        let effDest = rawDest.trimmingCharacters(in: .whitespacesAndNewlines)
        guard liveTask.spec.autoUpload && effMode != "none" && liveTask.state != .succeeded else {
            return ("上传目录", "仅保留本地（未上传云端）", .red, true, nil)
        }
        if effMode.isEmpty && effDest.isEmpty && liveTask.assignedNode.isEmpty && liveTask.dispatch.mode != "pinned" {
            return ("上传策略", "按执行节点配置（派发后随分配设备生效）", .blue, false, nil)
        }
        let modeLabel: String
        switch effMode {
        case "rclone": modeLabel = "rclone"
        case "drive_mount": modeLabel = "Drive 挂载"
        case "local_dir": modeLabel = "本机归档"
        default: modeLabel = effMode
        }
        let effSuffix = liveTask.effectiveUploadSuffix ?? liveTask.spec.uploadSuffix
        let resolvedDest = JasnaUploadPathFormatter.resolveTargetPath(
            destDir: effDest,
            outputPath: liveTask.outputPath,
            uploadSuffix: effSuffix,
            inputSource: liveTask.inputSource
        )
        let destText = resolvedDest.isEmpty ? "未配置路径" : resolvedDest
        let suffix = modeLabel.isEmpty ? "" : " (\(modeLabel))"
        let pendingNote = (liveTask.assignedNode.isEmpty && liveTask.dispatch.mode != "pinned") ? " · 派发后按执行节点生效" : ""
        return ("当前上传路径", "\(destText)\(suffix)\(pendingNote)", .blue, false, resolvedDest.isEmpty ? nil : resolvedDest)
    }

    private var managedMediaSummary: (summary: OutputMediaInfo, videoCount: Int, isMulti: Bool) {
        let isMulti = liveTask.inputSource == "batch" || liveTask.inputSource == "dir"
        let snapshots: [OutputMediaInfo] = {
            if !liveTask.items.isEmpty {
                return liveTask.items.map {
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
            }
            if !liveTask.inputItems.isEmpty {
                return liveTask.inputItems.map {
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
            }
            return []
        }()
        let agg = JasnaHelpers.aggregateMediaSnapshots(
            snapshots,
            fallbackSize: liveTask.fileSizeBytes > 0 ? liveTask.fileSizeBytes : (liveTask.inputItem?.fileSizeBytes ?? 0),
            fallbackDuration: liveTask.mediaDurationSec > 0 ? liveTask.mediaDurationSec : (liveTask.inputItem?.mediaDurationSec ?? 0),
            fallbackFrames: liveTask.frameCount > 0 ? liveTask.frameCount : (liveTask.inputItem?.frameCount ?? 0),
            fallbackFPS: liveTask.fps > 0 ? liveTask.fps : (liveTask.inputItem?.fps ?? 0),
            fallbackWidth: liveTask.videoWidth > 0 ? liveTask.videoWidth : (liveTask.inputItem?.videoWidth ?? 0),
            fallbackHeight: liveTask.videoHeight > 0 ? liveTask.videoHeight : (liveTask.inputItem?.videoHeight ?? 0),
            fallbackBitrate: liveTask.bitrateBps > 0 ? liveTask.bitrateBps : (liveTask.inputItem?.bitrateBps ?? 0)
        )
        return (agg, max(liveTask.totalItems, snapshots.count), isMulti)
    }

    private let twoColGrid = [
        GridItem(.flexible(), spacing: 8, alignment: .top),
        GridItem(.flexible(), spacing: 8, alignment: .top),
    ]

    private var pathsAndTimingCard: some View {
        let media = managedMediaSummary
        let outputMedia = JasnaHelpers.resolveOutputMediaSummary(items: liveTask.items, fallback: liveTask.outputMedia)
        let hasOutput = outputMedia?.hasData == true
        let hasSourceMedia = media.summary.hasData
        let isQueuedState = liveTask.state == .pending || liveTask.state == .paused
        let startRaw = (liveTask.startedAt ?? "").isEmpty ? liveTask.dispatchedAt : liveTask.startedAt
        let hasStart = !(startRaw ?? "").isEmpty
        let hasFinish = !(liveTask.finishedAt ?? "").isEmpty
        let hasPaths = liveTask.inputItem != nil ||
            !liveTask.inputDir.isEmpty ||
            !(liveTask.outputPath ?? "").isEmpty ||
            uploadPathDisplay != nil

        return VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 6) {
                Image(systemName: "clock.arrow.circlepath")
                    .font(.caption.weight(.semibold))
                    .foregroundColor(.secondary)
                Text("路径与时间")
                    .font(.caption.weight(.semibold))
                    .foregroundColor(.secondary)
            }

            // Zone 1: Compact 2-column timing tiles
            LazyVGrid(columns: twoColGrid, spacing: 8) {
                timingTile(label: "创建", value: DateFormatters.formatShort(liveTask.createdAt))
                if hasStart {
                    timingTile(label: "开始", value: DateFormatters.formatShort(startRaw))
                }
                if hasFinish {
                    timingTile(label: "结束", value: DateFormatters.formatShort(liveTask.finishedAt))
                }
                if isQueuedState {
                    timingTile(label: "耗时", value: "待调度", tint: .secondary)
                } else {
                    timingTile(
                        label: liveTask.state.isActive ? "已耗时" : "总耗时",
                        value: DateFormatters.formatDuration(liveTask.durationSec),
                        tint: AppTheme.readableTint(.green, for: colorScheme)
                    )
                }
            }

            // Zone 2: Video metadata pills
            if hasSourceMedia || hasOutput {
                Divider().opacity(0.45)
                VStack(alignment: .leading, spacing: 8) {
                    if hasSourceMedia {
                        JasnaMediaMetricPills(
                            title: hasOutput
                                ? (media.isMulti ? "源视频统计" : "源视频信息")
                                : (media.isMulti ? "视频统计" : "视频信息"),
                            icon: "film",
                            accent: .cyan,
                            summary: media.summary,
                            videoCount: media.isMulti ? media.videoCount : 0
                        )
                    }
                    if let outM = outputMedia, outM.hasData {
                        JasnaMediaMetricPills(
                            title: media.isMulti ? "编码后统计" : "编码后视频",
                            icon: "checkmark.seal",
                            accent: .green,
                            summary: outM,
                            videoCount: 0
                        )
                    }
                }
            }

            // Zone 3: Structured path blocks
            if hasPaths {
                Divider().opacity(0.45)
                VStack(alignment: .leading, spacing: 8) {
                    if let item = liveTask.inputItem {
                        pathRowBlock(
                            icon: "arrow.down.doc",
                            label: "输入源",
                            value: item.displayValue,
                            copyValue: item.displayValue == "-" ? nil : item.displayValue
                        )
                    } else if !liveTask.inputDir.isEmpty {
                        pathRowBlock(
                            icon: "folder",
                            label: "输入目录",
                            value: liveTask.inputDir,
                            copyValue: liveTask.inputDir
                        )
                    }
                    if let out = liveTask.outputPath, !out.isEmpty {
                        pathRowBlock(
                            icon: "arrow.up.doc",
                            label: "输出路径",
                            value: out,
                            copyValue: out
                        )
                    }
                    if let uploadInfo = uploadPathDisplay {
                        pathRowBlock(
                            icon: "icloud.and.arrow.up",
                            label: uploadInfo.label,
                            value: uploadInfo.value,
                            tint: uploadInfo.color,
                            isBold: uploadInfo.isBold,
                            copyValue: uploadInfo.copyValue
                        )
                    }
                }
            }
        }
        .appCard(padding: 14)
    }

    private func timingTile(label: String, value: String, tint: Color = .primary) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(label)
                .font(.caption2)
                .foregroundColor(.secondary)
            Text(value)
                .font(.caption.monospaced().weight(.medium))
                .foregroundColor(tint)
                .lineLimit(1)
                .minimumScaleFactor(0.85)
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 7)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(AppTheme.insetBackground)
        .clipShape(RoundedRectangle(cornerRadius: 9, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 9, style: .continuous)
                .strokeBorder(AppTheme.hairlineBorder(for: colorScheme), lineWidth: 0.5)
        )
    }

    private func pathRowBlock(
        icon: String,
        label: String,
        value: String,
        tint: Color? = nil,
        isBold: Bool = false,
        copyValue: String? = nil
    ) -> some View {
        let resolvedTint = tint.map { AppTheme.readableTint($0, for: colorScheme) } ?? .primary
        return VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 5) {
                Image(systemName: icon)
                    .font(.caption2)
                    .foregroundColor(.secondary)
                Text(label)
                    .font(.caption2.weight(.medium))
                    .foregroundColor(.secondary)
                Spacer(minLength: 8)
                if let copyVal = copyValue, !copyVal.isEmpty {
                    Button {
                        UIPasteboard.general.string = copyVal
                        store.showToast(.info, title: "已复制路径")
                    } label: {
                        Image(systemName: "doc.on.doc")
                            .font(.caption2)
                            .foregroundColor(.secondary)
                            .padding(.horizontal, 5)
                            .padding(.vertical, 2)
                    }
                    .buttonStyle(.plain)
                }
            }
            Text(value)
                .font(.caption2.monospaced())
                .fontWeight(isBold ? .semibold : .regular)
                .foregroundColor(resolvedTint)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
                .padding(.horizontal, 9)
                .padding(.vertical, 6)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(AppTheme.insetBackground)
                .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                .overlay(
                    RoundedRectangle(cornerRadius: 8, style: .continuous)
                        .strokeBorder(AppTheme.hairlineBorder(for: colorScheme), lineWidth: 0.5)
                )
        }
    }

    private var specCard: some View {
        let s = liveTask.spec
        let fmt = s.outputFormat.isEmpty ? "mp4" : s.outputFormat
        let cdc = s.codec.isEmpty ? "hevc" : s.codec
        let upscaleMode = s.upscale.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let upscaleDisplay = (upscaleMode.isEmpty || upscaleMode == "none")
            ? "原分辨率"
            : "\(s.upscale)\(s.upscaleHeight > 0 ? " (\(s.upscaleHeight)p)" : "")"
        var ltxParts: [String] = ["ovlp=\(s.ltxOverlap)"]
        if s.ltxFast { ltxParts.append("fast") }
        if s.ltxLargeCanvas { ltxParts.append("large") }
        if s.ltxSeed > 0 { ltxParts.append("seed=\(s.ltxSeed)") }
        let vaeEnc = s.ltxVaeEncoder.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "auto" : s.ltxVaeEncoder
        let vaeDec = s.ltxVaeDecoder.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "auto" : s.ltxVaeDecoder
        let effModeLow = (liveTask.effectiveUploadMode ?? s.uploadMode).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let cleanupLabel = s.cleanupStagedInput ? "清理暂存" : "保留暂存"
        let localOnlyUpload = !s.autoUpload || effModeLow == "none"
        let uploadModeFriendly: String = {
            switch s.uploadMode.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
            case "": return "按节点配置"
            case "drive_mount": return "Drive 挂载"
            case "local_dir": return "本机归档"
            default: return s.uploadMode
            }
        }()

        return VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 6) {
                Image(systemName: "slider.horizontal.3")
                    .font(.caption.weight(.semibold))
                    .foregroundColor(.secondary)
                Text("本地持久化参数 (TaskSpec)")
                    .font(.caption.weight(.semibold))
                    .foregroundColor(.secondary)
            }

            LazyVGrid(columns: twoColGrid, spacing: 8) {
                paramTile(label: "模型", value: s.model)
                paramTile(label: "封装 / 编码 / CQ", value: "\(fmt) · \(cdc) · CQ \(s.cq)")
                paramTile(label: "超分设定", value: upscaleDisplay)
                paramTile(label: "LTX 参数", value: ltxParts.joined(separator: " · "))
                paramTile(label: "VAE (Enc / Dec)", value: "\(vaeEnc) / \(vaeDec)")
                paramTile(
                    label: "上传与清理",
                    value: localOnlyUpload ? "仅保留本地 · \(cleanupLabel)" : "\(uploadModeFriendly) · \(cleanupLabel)",
                    valueColor: localOnlyUpload ? .red : .primary,
                    isBold: localOnlyUpload
                )
            }

            Divider().opacity(0.35)

            HStack(spacing: 8) {
                HStack(spacing: 4) {
                    Text("故障重派:")
                        .foregroundColor(.secondary)
                    Text(liveTask.dispatch.allowAutoReassign ? "允许" : "禁止")
                        .fontWeight(.medium)
                        .foregroundColor(
                            liveTask.dispatch.allowAutoReassign
                                ? AppTheme.readableTint(.green, for: colorScheme)
                                : .secondary
                        )
                }
                Spacer(minLength: 8)
                Text("路径策略: 随执行节点")
                    .foregroundColor(.secondary)
            }
            .font(.caption2)
        }
        .appCard(padding: 14)
    }

    private func paramTile(
        label: String,
        value: String,
        valueColor: Color = .primary,
        isBold: Bool = false
    ) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(label)
                .font(.caption2)
                .foregroundColor(.secondary)
                .lineLimit(1)
            Text(value)
                .font(.caption2.monospaced())
                .fontWeight(isBold ? .semibold : .regular)
                .foregroundColor(valueColor)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 7)
        .frame(maxWidth: .infinity, minHeight: 46, alignment: .topLeading)
        .background(AppTheme.insetBackground)
        .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 10, style: .continuous)
                .strokeBorder(AppTheme.hairlineBorder(for: colorScheme), lineWidth: 0.5)
        )
    }

    private var itemsCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("批处理明细 (\(liveTask.completedItems)/\(max(liveTask.totalItems, liveTask.items.count)))")
                .font(.caption.weight(.semibold))
                .foregroundColor(.secondary)
            ForEach(liveTask.items) { it in
                let fallbackInp = liveTask.inputItems.first(where: { $0.path == it.inputPath })
                    ?? (it.index >= 0 && it.index < liveTask.inputItems.count ? liveTask.inputItems[it.index] : nil)
                let itemMeta = JasnaHelpers.formatMediaSummary(
                    sizeBytes: it.fileSizeBytes > 0 ? it.fileSizeBytes : (fallbackInp?.fileSizeBytes ?? 0),
                    durationSec: it.mediaDurationSec > 0 ? it.mediaDurationSec : (fallbackInp?.mediaDurationSec ?? 0),
                    frameCount: it.frameCount > 0 ? it.frameCount : (fallbackInp?.frameCount ?? 0),
                    fps: it.fps > 0 ? it.fps : (fallbackInp?.fps ?? 0),
                    videoWidth: it.videoWidth > 0 ? it.videoWidth : (fallbackInp?.videoWidth ?? 0),
                    videoHeight: it.videoHeight > 0 ? it.videoHeight : (fallbackInp?.videoHeight ?? 0),
                    bitrateBps: it.bitrateBps > 0 ? it.bitrateBps : (fallbackInp?.bitrateBps ?? 0)
                )
                let itemOutMeta = it.outputMedia.map { JasnaHelpers.formatOutputMediaSummary($0) } ?? ""
                VStack(alignment: .leading, spacing: 2) {
                    HStack {
                        Text("#\(it.index + 1) \(it.name)")
                            .font(.caption2.monospaced())
                            .lineLimit(1)
                        Spacer()
                        Text("\(it.stage) (\(JasnaHelpers.formatPct(it.progress)))")
                            .font(.caption2.monospaced())
                            .foregroundColor(it.stage == "failed" ? .red : .secondary)
                    }
                    if !itemMeta.isEmpty {
                        Text((itemOutMeta.isEmpty ? "" : "源: ") + itemMeta)
                            .font(.caption2.monospaced())
                            .foregroundColor(AppTheme.readableTint(.cyan, for: colorScheme))
                    }
                    if !itemOutMeta.isEmpty {
                        Text("编码后: " + itemOutMeta)
                            .font(.caption2.monospaced())
                            .foregroundColor(AppTheme.readableTint(.green, for: colorScheme))
                    }
                }
            }
        }
        .appCard()
    }

    private var queuedInputItemsCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("队列视频明细 (共 \(liveTask.inputItems.count) 部)")
                .font(.caption.weight(.semibold))
                .foregroundColor(.secondary)
            ForEach(Array(liveTask.inputItems.enumerated()), id: \.offset) { idx, inp in
                let raw = inp.displayValue
                let name = (inp.fileName?.isEmpty == false ? inp.fileName! : (raw as NSString).lastPathComponent)
                let itemMeta = JasnaHelpers.formatMediaSummary(
                    sizeBytes: inp.fileSizeBytes,
                    durationSec: inp.mediaDurationSec,
                    frameCount: inp.frameCount,
                    fps: inp.fps,
                    videoWidth: inp.videoWidth,
                    videoHeight: inp.videoHeight,
                    bitrateBps: inp.bitrateBps
                )
                VStack(alignment: .leading, spacing: 2) {
                    HStack {
                        Text("#\(idx + 1) \(name)")
                            .font(.caption2.monospaced())
                            .lineLimit(1)
                        Spacer()
                        Text("排队")
                            .font(.caption2.monospaced())
                            .foregroundColor(.secondary)
                    }
                    if !itemMeta.isEmpty {
                        Text(itemMeta)
                            .font(.caption2.monospaced())
                            .foregroundColor(AppTheme.readableTint(.cyan, for: colorScheme))
                    }
                }
            }
        }
        .appCard()
    }

    private var attemptsCard: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("调度执行记录 (\(liveTask.attempts.count) 次)")
                .font(.caption.weight(.semibold))
                .foregroundColor(.secondary)
            ForEach(liveTask.attempts) { att in
                VStack(alignment: .leading, spacing: 3) {
                    HStack {
                        Text("#\(att.attempt) \(att.nodeName)")
                            .font(.caption.weight(.medium))
                        if !att.gpuIndex.isEmpty {
                            Text("GPU #\(att.gpuIndex)")
                                .font(.caption2.monospaced())
                                .foregroundColor(.purple)
                        }
                        let attKeyLabel = att.assignedKeyName.isEmpty ? att.assignedKeyId : att.assignedKeyName
                        if !attKeyLabel.isEmpty {
                            Text("Key: \(attKeyLabel)")
                                .font(.caption2.monospaced())
                                .foregroundColor(AppTheme.readableTint(.orange, for: colorScheme))
                        }
                        Spacer()
                        StatusBadge(
                            text: att.status,
                            color: att.status == "succeeded" ? .green : (att.status == "failed" ? .red : .secondary)
                        )
                    }
                    if let err = att.error, !err.isEmpty {
                        Text(err).font(.caption2).foregroundColor(AppTheme.readableTint(.red, for: colorScheme))
                    }
                }
            }
        }
        .appCard()
    }

    private struct ManagedActionItem: Identifiable {
        let id: String
        let title: String
        let icon: String
        var tint: Color = .accentColor
        var variant: ActionPillButton.Variant = .tinted
        var isLoading: Bool = false
        let action: () -> Void
    }

    private var actionItems: [ManagedActionItem] {
        var items: [ManagedActionItem] = []
        if !liveTask.remoteTaskId.isEmpty {
            items.append(ManagedActionItem(id: "logs", title: "查看日志", icon: "doc.text", tint: .blue) {
                dismiss()
                onOpenLogs(liveTask)
            })
        }
        if !liveTask.assignedNode.isEmpty {
            items.append(ManagedActionItem(id: "terminal", title: "远程终端", icon: "terminal", tint: .accentColor) {
                let node = liveTask.assignedNode
                let title = "任务-\(liveTask.id.prefix(6))"
                dismiss()
                if let onOpenTerminalModal {
                    onOpenTerminalModal(node, "term-1", title)
                } else {
                    store.openTerminal(session: node, title: title)
                }
            })
        }
        items.append(ManagedActionItem(id: "clone", title: "复用配置", icon: "doc.on.doc", tint: .green) {
            dismiss()
            onClone(liveTask)
        })
        if liveTask.state.isQueued {
            if !liveTask.external {
                items.append(ManagedActionItem(id: "edit", title: "编辑策略", icon: "slider.horizontal.3", tint: .accentColor) {
                    dismiss()
                    onEdit(liveTask)
                })
            }
            if liveTask.state == .paused {
                items.append(ManagedActionItem(id: "unpause", title: "恢复调度", icon: "play.fill", tint: .green, isLoading: busy) {
                    Task { await perform { _ = try await store.api.unpauseManagedTask(id: liveTask.id) } }
                })
            } else {
                items.append(ManagedActionItem(id: "pause", title: "暂停调度", icon: "pause.fill", tint: .orange, isLoading: busy) {
                    Task { await perform { _ = try await store.api.pauseManagedTask(id: liveTask.id) } }
                })
            }
            items.append(ManagedActionItem(id: "cancel", title: "取消等待", icon: "xmark", variant: .destructive, isLoading: busy) {
                confirmCancel = true
            })
        } else if liveTask.state.isActive {
            if !liveTask.assignedNode.isEmpty &&
                !(liveTask.outputPath ?? "").isEmpty &&
                liveTask.spec.mode == "run" &&
                liveTask.stage == "retrying" &&
                liveTask.lastStage == "uploading" {
                items.append(ManagedActionItem(id: "upload", title: "重试上传", icon: "icloud.and.arrow.up", tint: .indigo, isLoading: busy) {
                    Task {
                        await perform {
                            try await store.api.retryUploadManagedTask(id: liveTask.id)
                            store.showToast(.success, title: "已重新触发上传")
                        }
                    }
                })
            }
            if !liveTask.external || !liveTask.remoteTaskId.isEmpty {
                items.append(ManagedActionItem(id: "stop", title: "停止任务", icon: "stop.fill", variant: .destructive, isLoading: busy) {
                    confirmStop = true
                })
            }
        } else {
            if liveTask.canResumeInPlace {
                items.append(ManagedActionItem(id: "resume", title: "恢复编码", icon: "arrow.clockwise", tint: .orange, isLoading: busy) {
                    Task {
                        await perform {
                            _ = try await store.api.retryManagedTask(
                                id: liveTask.id,
                                payload: RetryManagedTaskRequest(mode: "resume_in_place")
                            )
                        }
                    }
                })
            }
            if !liveTask.external {
                items.append(ManagedActionItem(
                    id: "retry",
                    title: liveTask.usesNodeLocalInput ? "原节点重跑" : "自动重派",
                    icon: "arrow.triangle.2.circlepath",
                    tint: .green,
                    isLoading: busy
                ) {
                    Task {
                        await perform {
                            _ = try await store.api.retryManagedTask(
                                id: liveTask.id,
                                payload: RetryManagedTaskRequest(mode: "redispatch")
                            )
                        }
                    }
                })
            }
            if (liveTask.state == .succeeded || (liveTask.state == .failed && liveTask.lastStage == "uploading")) &&
                !liveTask.assignedNode.isEmpty &&
                !(liveTask.outputPath ?? "").isEmpty &&
                liveTask.spec.mode == "run" {
                items.append(ManagedActionItem(id: "upload", title: "重试上传", icon: "icloud.and.arrow.up", tint: .indigo, isLoading: busy) {
                    Task {
                        await perform {
                            try await store.api.retryUploadManagedTask(id: liveTask.id)
                            store.showToast(.success, title: "已重新触发上传")
                        }
                    }
                })
            }
            items.append(ManagedActionItem(id: "delete", title: "删除记录", icon: "trash", variant: .destructive, isLoading: busy) {
                confirmDelete = true
            })
        }
        return items
    }

    private func actionRow(_ items: [ManagedActionItem]) -> some View {
        HStack(spacing: 6) {
            ForEach(items) { item in
                ActionPillButton(
                    title: item.title,
                    icon: item.icon,
                    tint: item.tint,
                    variant: item.variant,
                    size: .mini,
                    isLoading: item.isLoading,
                    fullWidth: true,
                    action: item.action
                )
            }
        }
    }

    private var actionsCard: some View {
        let items = actionItems
        return VStack(alignment: .leading, spacing: 10) {
            if items.count <= 4 {
                actionRow(items)
            } else {
                let split = (items.count + 1) / 2
                VStack(spacing: 8) {
                    actionRow(Array(items.prefix(split)))
                    actionRow(Array(items.dropFirst(split)))
                }
            }

            if liveTask.state.isQueued && !readyNodes.isEmpty && (!liveTask.usesNodeLocalInput || readyNodes.contains(where: { $0.nodeKey == liveTask.dispatch.targetNode })) {
                HStack(spacing: 8) {
                    if !liveTask.usesNodeLocalInput {
                        Picker("立即派发节点", selection: $dispatchTargetNode) {
                            Text("自动选点").tag("")
                            ForEach(readyNodes) { n in
                                Text("\(n.name) (余 \(n.freeSlots) 槽)").tag(n.nodeKey)
                            }
                        }
                        .pickerStyle(.menu)
                    }
                    Spacer(minLength: 4)
                    ActionPillButton(title: "立即派发", icon: "bolt.fill", tint: .green, variant: .tinted, isLoading: busy) {
                        let target = liveTask.usesNodeLocalInput ? nil : (dispatchTargetNode.isEmpty ? nil : dispatchTargetNode)
                        Task {
                            await perform {
                                _ = try await store.api.dispatchNowManagedTask(id: liveTask.id, targetNode: target)
                            }
                        }
                    }
                }
            }

            if liveTask.state.isTerminal && !liveTask.external && !liveTask.usesNodeLocalInput && !readyNodes.isEmpty {
                HStack(spacing: 8) {
                    Picker("换节点重跑", selection: $reassignTargetNode) {
                        Text("选择目标节点...").tag("")
                        ForEach(readyNodes) { n in
                            Text(n.name).tag(n.nodeKey)
                        }
                    }
                    .pickerStyle(.menu)
                    Spacer(minLength: 4)
                    ActionPillButton(title: "换节点重跑", icon: "arrow.triangle.2.circlepath", tint: .blue, isLoading: busy) {
                        guard !reassignTargetNode.isEmpty else { return }
                        Task {
                            await perform {
                                var p = liveTask.dispatch
                                p.mode = "pinned"
                                p.targetNode = reassignTargetNode
                                _ = try await store.api.retryManagedTask(
                                    id: liveTask.id,
                                    payload: RetryManagedTaskRequest(mode: "redispatch", dispatch: p)
                                )
                            }
                        }
                    }
                    .disabled(reassignTargetNode.isEmpty || busy)
                }
            }
        }
        .appCard(padding: 12)
    }

    private func sendConfirm(_ answer: String = "y") async {
        busy = true
        defer { busy = false }
        do {
            try await store.api.confirmManagedTask(id: liveTask.id, answer: answer)
            store.showToast(.success, title: answer.lowercased() == "n" ? "已发送拒绝 (n)" : "已发送确认 (y)")
            await store.refreshTaskPool()
        } catch {
            store.showToast(.error, title: "发送确认失败", detail: error.localizedDescription)
        }
    }

    private func perform(_ work: () async throws -> Void) async {
        busy = true
        defer { busy = false }
        do {
            try await work()
            await store.refreshTaskPool()
        } catch {
            store.showToast(.error, title: "操作失败", detail: error.localizedDescription)
        }
    }

    private func deleteTask() async {
        busy = true
        defer { busy = false }
        do {
            try await store.api.deleteManagedTask(id: liveTask.id)
            store.showToast(.success, title: "已删除任务记录")
            await store.refreshTaskPool()
            dismiss()
        } catch {
            store.showToast(.error, title: "删除失败", detail: error.localizedDescription)
        }
    }
}

struct JasnaMediaMetricPills: View {
    @Environment(\.colorScheme) private var colorScheme
    let title: String
    let icon: String
    let accent: Color
    let summary: OutputMediaInfo
    var videoCount: Int = 0

    var body: some View {
        let sizeText = JasnaHelpers.formatFileSize(summary.fileSizeBytes)
        let durText = JasnaHelpers.formatMediaDuration(summary.mediaDurationSec)
        let frameText = JasnaHelpers.formatFrameCount(summary.frameCount)
        let fpsText = JasnaHelpers.formatFPS(summary.fps)
        let resText = JasnaHelpers.formatResolution(width: summary.videoWidth, height: summary.videoHeight)
        let brText = JasnaHelpers.formatBitrate(summary.bitrateBps)

        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 5) {
                Image(systemName: icon)
                    .font(.caption2)
                    .foregroundColor(AppTheme.readableTint(accent, for: colorScheme))
                Text(title)
                    .font(.caption2.weight(.medium))
                    .foregroundColor(.secondary)
                if videoCount > 0 {
                    Text("共 \(videoCount) 部")
                        .font(.caption2.monospaced())
                        .foregroundColor(.secondary)
                        .padding(.horizontal, 6)
                        .padding(.vertical, 1.5)
                        .background(AppTheme.insetBackground)
                        .clipShape(RoundedRectangle(cornerRadius: 5, style: .continuous))
                }
            }

            FlowLayout(horizontalSpacing: 6, verticalSpacing: 6) {
                if !sizeText.isEmpty {
                    metricPill("大小 \(sizeText)", tint: .blue)
                }
                if !durText.isEmpty {
                    metricPill("时长 \(durText)", tint: .green)
                }
                if !frameText.isEmpty {
                    metricPill("帧数 \(frameText)", tint: .purple)
                }
                if !fpsText.isEmpty {
                    metricPill(fpsText, tint: .orange)
                }
                if !resText.isEmpty {
                    metricPill("分辨率 \(resText)", tint: .indigo)
                }
                if !brText.isEmpty {
                    metricPill("码率 \(brText)", tint: .teal)
                }
            }
        }
    }

    private func metricPill(_ text: String, tint: Color) -> some View {
        let readable = AppTheme.readableTint(tint, for: colorScheme)
        return Text(text)
            .font(.caption2.monospaced().weight(.medium))
            .foregroundColor(readable)
            .padding(.horizontal, 7)
            .padding(.vertical, 3)
            .background(tint.opacity(colorScheme == .dark ? 0.14 : 0.10))
            .clipShape(RoundedRectangle(cornerRadius: 6, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 6, style: .continuous)
                    .strokeBorder(tint.opacity(0.28), lineWidth: 0.6)
            )
            .fixedSize(horizontal: true, vertical: false)
    }
}
