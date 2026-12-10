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

    private var insetDivider: some View {
        Divider()
            .opacity(0.45)
            .padding(.leading, 14)
    }

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                Divider()
                    .opacity(0.45)

                ScrollView {
                    VStack(alignment: .leading, spacing: 18) {
                        heroCard

                        if let wait = liveTask.waitReason, !wait.isEmpty, liveTask.state.isQueued {
                            let waitTint = AppTheme.readableTint(.orange, for: colorScheme)
                            HStack(alignment: .top, spacing: 8) {
                                Image(systemName: "clock.badge.exclamationmark")
                                    .font(.caption.weight(.semibold))
                                    .foregroundColor(waitTint)
                                    .padding(.top, 1)
                                Text("调度等待原因：\(wait)")
                                    .font(.caption)
                                    .foregroundColor(waitTint)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                            .appCard(padding: 12, tint: .orange)
                        }

                        if liveTask.needsConfirm {
                            confirmCard
                        }

                        if let err = liveTask.error, !err.isEmpty {
                            let errTint = AppTheme.readableTint(.red, for: colorScheme)
                            HStack(alignment: .top, spacing: 8) {
                                Image(systemName: "exclamationmark.triangle.fill")
                                    .font(.caption.weight(.semibold))
                                    .foregroundColor(errTint)
                                    .padding(.top, 1)
                                Text(err)
                                    .font(.caption)
                                    .foregroundColor(errTint)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                            .appCard(padding: 12, tint: .red)
                        }

                        timingAndMediaSection

                        if hasAnyPath {
                            pathsSection
                        }

                        specSection

                        if !liveTask.items.isEmpty {
                            itemsSection
                        } else if !liveTask.inputItems.isEmpty {
                            queuedInputItemsSection
                        }

                        if !liveTask.attempts.isEmpty {
                            attemptsSection
                        }
                    }
                    .padding(.horizontal, 16)
                    .padding(.top, 14)
                    .padding(.bottom, 22)
                    .background(AlwaysBounceVerticalAnchor())
                }
                .alwaysBounceVertically()
                .reliableRefreshable {
                    await store.refreshTaskPool()
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .clipped()

                bottomActionBar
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

    private func sectionHeader(_ title: String, trailing: String? = nil) -> some View {
        HStack(alignment: .firstTextBaseline) {
            Text(title)
                .font(.footnote.weight(.medium))
                .foregroundColor(.secondary)
            Spacer(minLength: 8)
            if let trailing, !trailing.isEmpty {
                Text(trailing)
                    .font(.caption2.monospacedDigit())
                    .foregroundColor(.secondary)
            }
        }
        .padding(.horizontal, 4)
    }

    private var heroCard: some View {
        let eta: TaskRemainingTimeInfo? = {
            guard liveTask.state == .running || liveTask.state == .dispatching else { return nil }
            return JasnaHelpers.parseTaskRemainingTime(
                liveTask.progressText,
                stage: liveTask.effectiveStage,
                model: liveTask.spec.model
            )
        }()
        let cleanedPt = JasnaHelpers.cleanProgressDetail(liveTask.progressText)

        return VStack(alignment: .leading, spacing: 12) {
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
                    .font(.system(.title2, design: .rounded).monospacedDigit().bold())
                    .foregroundColor(AppTheme.readableTint(stateColor, for: colorScheme))
                    .fixedSize(horizontal: true, vertical: false)
            }

            VStack(alignment: .leading, spacing: 8) {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text(JasnaHelpers.stageLabel(liveTask.effectiveStage, model: liveTask.spec.model, mode: liveTask.spec.mode))
                        .font(.subheadline.weight(.semibold))
                        .foregroundColor(.primary)
                    Spacer(minLength: 8)
                    if let eta {
                        HStack(spacing: 4) {
                            Image(systemName: "clock")
                                .font(.caption2)
                            Text(eta.primaryLabel)
                                .font(.caption.monospacedDigit().weight(.medium))
                        }
                        .foregroundColor(AppTheme.readableTint(.cyan, for: colorScheme))
                    }
                }

                if !liveTask.stages.isEmpty {
                    TaskCenterStageStrip(
                        stages: liveTask.stages,
                        progressText: liveTask.progressText,
                        fallbackProgress: liveTask.progress
                    )
                } else {
                    LinearProgressTrack(
                        progress: (liveTask.state == .succeeded ? 100.0 : liveTask.progress) / 100.0,
                        tint: stateColor,
                        height: 6
                    )
                }

                if !cleanedPt.isEmpty {
                    Text(cleanedPt)
                        .font(.caption2.monospaced())
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                }
            }

            Divider().opacity(0.35)

            FlowLayout(horizontalSpacing: 6, verticalSpacing: 6) {
                metaChip(
                    text: liveTask.spec.mode == "trial" ? "试用测速" : "正式修复",
                    dotColor: liveTask.spec.mode == "trial" ? .orange : .green
                )
                metaChip(
                    icon: "arrow.triangle.branch",
                    text: JasnaHelpers.dispatchModeLabel(liveTask.dispatch.mode)
                )
                metaChip(
                    icon: "film.stack",
                    text: JasnaHelpers.inputSourceLabel(liveTask.inputSource)
                )
                if !liveTask.assignedGPU.isEmpty {
                    metaChip(icon: "cpu", text: "GPU #\(liveTask.assignedGPU)")
                }
                if liveTask.external {
                    metaChip(icon: "link", text: "节点独立")
                }
                if liveTask.resumeCount > 0 {
                    metaChip(icon: "arrow.clockwise", text: "已恢复 \(liveTask.resumeCount) 次", dotColor: .orange)
                }
            }
        }
        .appCard(padding: 14)
    }

    private func metaChip(icon: String? = nil, text: String, dotColor: Color? = nil) -> some View {
        let chipBg = colorScheme == .dark ? Color.white.opacity(0.07) : Color.black.opacity(0.05)
        return HStack(spacing: 4) {
            if let dotColor {
                Circle()
                    .fill(AppTheme.readableTint(dotColor, for: colorScheme))
                    .frame(width: 5.5, height: 5.5)
            } else if let icon {
                Image(systemName: icon)
                    .font(.system(size: 10, weight: .medium))
                    .foregroundColor(.secondary)
            }
            Text(text)
                .font(.caption2.weight(.medium))
                .foregroundColor(.secondary)
                .lineLimit(1)
        }
        .padding(.horizontal, 8)
        .padding(.vertical, 4)
        .background(chipBg)
        .clipShape(Capsule())
        .fixedSize(horizontal: true, vertical: false)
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

    private var hasAnyPath: Bool {
        liveTask.inputItem != nil ||
            !liveTask.inputDir.isEmpty ||
            !(liveTask.outputPath ?? "").isEmpty ||
            uploadPathDisplay != nil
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

    private struct TimingCellData {
        let label: String
        let value: String
        let tint: Color
    }

    private var timingAndMediaSection: some View {
        let media = managedMediaSummary
        let outputMedia = JasnaHelpers.resolveOutputMediaSummary(items: liveTask.items, fallback: liveTask.outputMedia)
        let hasOutput = outputMedia?.hasData == true
        let hasSourceMedia = media.summary.hasData
        let isQueuedState = liveTask.state == .pending || liveTask.state == .paused
        let startRaw = (liveTask.startedAt ?? "").isEmpty ? liveTask.dispatchedAt : liveTask.startedAt
        let hasStart = !(startRaw ?? "").isEmpty
        let hasFinish = !(liveTask.finishedAt ?? "").isEmpty

        var timingItems: [TimingCellData] = [
            TimingCellData(label: "创建", value: DateFormatters.formatShort(liveTask.createdAt), tint: .primary),
        ]
        if hasStart {
            timingItems.append(TimingCellData(label: "开始", value: DateFormatters.formatShort(startRaw), tint: .primary))
        }
        if hasFinish {
            timingItems.append(TimingCellData(label: "结束", value: DateFormatters.formatShort(liveTask.finishedAt), tint: .primary))
        }
        if isQueuedState {
            timingItems.append(TimingCellData(label: "状态", value: "待调度", tint: .secondary))
        } else {
            timingItems.append(
                TimingCellData(
                    label: liveTask.state.isActive ? "已耗时" : "总耗时",
                    value: DateFormatters.formatDuration(liveTask.durationSec),
                    tint: AppTheme.readableTint(.green, for: colorScheme)
                )
            )
        }

        return VStack(alignment: .leading, spacing: 8) {
            sectionHeader("时间与视频")

            VStack(alignment: .leading, spacing: 0) {
                if timingItems.count == 4 {
                    timingStripRow([timingItems[0], timingItems[1]])
                    Divider().opacity(0.45)
                    timingStripRow([timingItems[2], timingItems[3]])
                } else {
                    timingStripRow(timingItems)
                }

                if hasSourceMedia || hasOutput {
                    Divider().opacity(0.45)
                    VStack(alignment: .leading, spacing: 12) {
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
                        if hasSourceMedia && hasOutput {
                            Divider().opacity(0.35)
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
                    .padding(14)
                }
            }
            .appCard(padding: 0)
        }
    }

    private func timingStripRow(_ items: [TimingCellData]) -> some View {
        HStack(spacing: 0) {
            ForEach(Array(items.enumerated()), id: \.offset) { idx, item in
                if idx > 0 {
                    Rectangle()
                        .fill(AppTheme.hairlineBorder(for: colorScheme))
                        .frame(width: 0.5)
                        .padding(.vertical, 10)
                }
                VStack(alignment: .leading, spacing: 3) {
                    Text(item.label)
                        .font(.caption2)
                        .foregroundColor(.secondary)
                    Text(item.value)
                        .font(.caption.monospacedDigit().weight(.medium))
                        .foregroundColor(item.tint)
                        .lineLimit(1)
                        .minimumScaleFactor(0.8)
                }
                .padding(.horizontal, 14)
                .padding(.vertical, 10)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
    }

    private struct PathRowEntry {
        let icon: String
        let label: String
        let value: String
        let tint: Color?
        let isBold: Bool
        let copyValue: String?
    }

    private var pathsSection: some View {
        var entries: [PathRowEntry] = []
        if let item = liveTask.inputItem {
            entries.append(
                PathRowEntry(
                    icon: "arrow.down.doc",
                    label: "输入源",
                    value: item.displayValue,
                    tint: nil,
                    isBold: false,
                    copyValue: item.displayValue == "-" ? nil : item.displayValue
                )
            )
        } else if !liveTask.inputDir.isEmpty {
            entries.append(
                PathRowEntry(
                    icon: "folder",
                    label: "输入目录",
                    value: liveTask.inputDir,
                    tint: nil,
                    isBold: false,
                    copyValue: liveTask.inputDir
                )
            )
        }
        if let out = liveTask.outputPath, !out.isEmpty {
            entries.append(
                PathRowEntry(
                    icon: "arrow.up.doc",
                    label: "输出路径",
                    value: out,
                    tint: nil,
                    isBold: false,
                    copyValue: out
                )
            )
        }
        if let uploadInfo = uploadPathDisplay {
            entries.append(
                PathRowEntry(
                    icon: "icloud.and.arrow.up",
                    label: uploadInfo.label,
                    value: uploadInfo.value,
                    tint: uploadInfo.color,
                    isBold: uploadInfo.isBold,
                    copyValue: uploadInfo.copyValue
                )
            )
        }

        return VStack(alignment: .leading, spacing: 8) {
            sectionHeader("文件路径")

            VStack(alignment: .leading, spacing: 0) {
                ForEach(Array(entries.enumerated()), id: \.offset) { idx, entry in
                    if idx > 0 {
                        insetDivider
                    }
                    pathListRow(entry)
                }
            }
            .appCard(padding: 0)
        }
    }

    @ViewBuilder
    private func pathListRow(_ entry: PathRowEntry) -> some View {
        let resolvedTint = entry.tint.map { AppTheme.readableTint($0, for: colorScheme) } ?? .primary
        let rowBody = VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 6) {
                Image(systemName: entry.icon)
                    .font(.caption2)
                    .foregroundColor(.secondary)
                Text(entry.label)
                    .font(.caption.weight(.medium))
                    .foregroundColor(.secondary)
                Spacer(minLength: 8)
                if let copyVal = entry.copyValue, !copyVal.isEmpty {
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
                        .padding(.horizontal, 6)
                        .padding(.vertical, 3)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                }
            }
            Text(entry.value)
                .font(.caption.monospaced())
                .fontWeight(entry.isBold ? .semibold : .regular)
                .foregroundColor(resolvedTint)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 11)

        if let copyVal = entry.copyValue, !copyVal.isEmpty {
            rowBody.contextMenu {
                Button {
                    UIPasteboard.general.string = copyVal
                    store.showToast(.info, title: "已复制路径")
                } label: {
                    Label("复制路径", systemImage: "doc.on.doc")
                }
            }
        } else {
            rowBody
        }
    }

    private struct SpecRowEntry {
        let label: String
        let value: String
        let tint: Color
        let isBold: Bool
        let monospaced: Bool
    }

    private var specSection: some View {
        let s = liveTask.spec
        let fmt = (s.outputFormat.isEmpty ? "mp4" : s.outputFormat).uppercased()
        let cdc = (s.codec.isEmpty ? "hevc" : s.codec).uppercased()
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

        let entries: [SpecRowEntry] = [
            SpecRowEntry(label: "模型", value: s.model, tint: .primary, isBold: false, monospaced: true),
            SpecRowEntry(label: "编码格式", value: "\(fmt) · \(cdc) · CQ \(s.cq)", tint: .primary, isBold: false, monospaced: true),
            SpecRowEntry(label: "超分设定", value: upscaleDisplay, tint: .primary, isBold: false, monospaced: false),
            SpecRowEntry(label: "LTX 参数", value: ltxParts.joined(separator: " · "), tint: .primary, isBold: false, monospaced: true),
            SpecRowEntry(label: "VAE", value: "\(vaeEnc) / \(vaeDec)", tint: .primary, isBold: false, monospaced: true),
            SpecRowEntry(
                label: "上传与清理",
                value: localOnlyUpload ? "仅保留本地 · \(cleanupLabel)" : "\(uploadModeFriendly) · \(cleanupLabel)",
                tint: localOnlyUpload ? AppTheme.readableTint(.red, for: colorScheme) : .primary,
                isBold: localOnlyUpload,
                monospaced: false
            ),
            SpecRowEntry(
                label: "故障自动重派",
                value: liveTask.dispatch.allowAutoReassign ? "允许" : "禁止",
                tint: liveTask.dispatch.allowAutoReassign ? AppTheme.readableTint(.green, for: colorScheme) : .secondary,
                isBold: false,
                monospaced: false
            ),
            SpecRowEntry(label: "路径策略", value: "随执行节点", tint: .secondary, isBold: false, monospaced: false),
        ]

        return VStack(alignment: .leading, spacing: 8) {
            sectionHeader("任务参数")

            VStack(alignment: .leading, spacing: 0) {
                ForEach(Array(entries.enumerated()), id: \.offset) { idx, entry in
                    if idx > 0 {
                        insetDivider
                    }
                    HStack(alignment: .firstTextBaseline, spacing: 12) {
                        Text(entry.label)
                            .font(.caption)
                            .foregroundColor(.secondary)
                        Spacer(minLength: 12)
                        Text(entry.value)
                            .font(entry.monospaced ? .caption.monospaced() : .caption)
                            .fontWeight(entry.isBold ? .semibold : .medium)
                            .foregroundColor(entry.tint)
                            .multilineTextAlignment(.trailing)
                    }
                    .padding(.horizontal, 14)
                    .padding(.vertical, 10)
                }
            }
            .appCard(padding: 0)
        }
    }

    private var itemsSection: some View {
        let total = max(liveTask.totalItems, liveTask.items.count)
        return VStack(alignment: .leading, spacing: 8) {
            sectionHeader("批处理明细", trailing: "\(liveTask.completedItems)/\(total)")

            VStack(alignment: .leading, spacing: 0) {
                ForEach(Array(liveTask.items.enumerated()), id: \.element.id) { idx, it in
                    if idx > 0 {
                        insetDivider
                    }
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

                    VStack(alignment: .leading, spacing: 4) {
                        HStack(spacing: 8) {
                            Text("#\(it.index + 1)")
                                .font(.caption2.monospacedDigit().weight(.semibold))
                                .foregroundColor(.secondary)
                            Text(it.name)
                                .font(.caption.monospaced().weight(.medium))
                                .foregroundColor(.primary)
                                .lineLimit(1)
                                .truncationMode(.middle)
                            Spacer(minLength: 6)
                            Text("\(it.stage) · \(JasnaHelpers.formatPct(it.progress))")
                                .font(.caption2.monospacedDigit())
                                .foregroundColor(it.stage == "failed" ? AppTheme.readableTint(.red, for: colorScheme) : .secondary)
                        }
                        if !itemMeta.isEmpty {
                            Text((itemOutMeta.isEmpty ? "" : "源: ") + itemMeta)
                                .font(.caption2.monospaced())
                                .foregroundColor(.secondary)
                        }
                        if !itemOutMeta.isEmpty {
                            Text("编码后: " + itemOutMeta)
                                .font(.caption2.monospaced())
                                .foregroundColor(AppTheme.readableTint(.green, for: colorScheme))
                        }
                    }
                    .padding(.horizontal, 14)
                    .padding(.vertical, 10)
                }
            }
            .appCard(padding: 0)
        }
    }

    private var queuedInputItemsSection: some View {
        VStack(alignment: .leading, spacing: 8) {
            sectionHeader("队列视频明细", trailing: "共 \(liveTask.inputItems.count) 部")

            VStack(alignment: .leading, spacing: 0) {
                ForEach(Array(liveTask.inputItems.enumerated()), id: \.offset) { idx, inp in
                    if idx > 0 {
                        insetDivider
                    }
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
                    VStack(alignment: .leading, spacing: 4) {
                        HStack(spacing: 8) {
                            Text("#\(idx + 1)")
                                .font(.caption2.monospacedDigit().weight(.semibold))
                                .foregroundColor(.secondary)
                            Text(name)
                                .font(.caption.monospaced().weight(.medium))
                                .foregroundColor(.primary)
                                .lineLimit(1)
                                .truncationMode(.middle)
                            Spacer(minLength: 6)
                            Text("排队")
                                .font(.caption2)
                                .foregroundColor(.secondary)
                        }
                        if !itemMeta.isEmpty {
                            Text(itemMeta)
                                .font(.caption2.monospaced())
                                .foregroundColor(.secondary)
                        }
                    }
                    .padding(.horizontal, 14)
                    .padding(.vertical, 10)
                }
            }
            .appCard(padding: 0)
        }
    }

    private func attemptStatusDisplay(_ status: String) -> (label: String, color: Color) {
        switch status.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "running": return ("运行中", .accentColor)
        case "succeeded": return ("已完成", .green)
        case "failed": return ("失败", .red)
        case "cancelled": return ("已取消", .secondary)
        case "dispatched": return ("已派发", .blue)
        case "queued", "pending": return ("排队中", .orange)
        default: return (status, .secondary)
        }
    }

    private var attemptsSection: some View {
        VStack(alignment: .leading, spacing: 8) {
            sectionHeader("调度执行记录", trailing: "\(liveTask.attempts.count) 次")

            VStack(alignment: .leading, spacing: 0) {
                ForEach(Array(liveTask.attempts.enumerated()), id: \.element.id) { idx, att in
                    if idx > 0 {
                        insetDivider
                    }
                    let attStatus = attemptStatusDisplay(att.status)
                    let attKeyLabel = att.assignedKeyName.isEmpty ? att.assignedKeyId : att.assignedKeyName
                    VStack(alignment: .leading, spacing: 4) {
                        HStack(spacing: 6) {
                            Text("#\(att.attempt)")
                                .font(.caption2.monospacedDigit().weight(.semibold))
                                .foregroundColor(.secondary)
                            Text(att.nodeName)
                                .font(.caption.weight(.semibold))
                                .foregroundColor(.primary)
                            if !att.gpuIndex.isEmpty {
                                Text("GPU #\(att.gpuIndex)")
                                    .font(.caption2.monospaced())
                                    .foregroundColor(.secondary)
                            }
                            if !attKeyLabel.isEmpty {
                                Text("· \(attKeyLabel)")
                                    .font(.caption2.monospaced())
                                    .foregroundColor(.secondary)
                            }
                            Spacer(minLength: 6)
                            StatusBadge(
                                text: attStatus.label,
                                color: attStatus.color,
                                compact: true
                            )
                        }
                        if let err = att.error, !err.isEmpty {
                            Text(err)
                                .font(.caption2)
                                .foregroundColor(AppTheme.readableTint(.red, for: colorScheme))
                                .fixedSize(horizontal: false, vertical: true)
                        }
                    }
                    .padding(.horizontal, 14)
                    .padding(.vertical, 10)
                }
            }
            .appCard(padding: 0)
        }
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
        HStack(spacing: 8) {
            ForEach(items) { item in
                ActionPillButton(
                    title: item.title,
                    icon: item.icon,
                    tint: item.tint,
                    variant: item.variant,
                    size: .compact,
                    isLoading: item.isLoading,
                    fullWidth: true,
                    action: item.action
                )
            }
        }
    }

    private var bottomActionBar: some View {
        let items = actionItems
        return VStack(spacing: 0) {
            Divider()
                .opacity(0.45)

            VStack(spacing: 8) {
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
                        ActionPillButton(title: "立即派发", icon: "bolt.fill", tint: .green, variant: .tinted, size: .compact, isLoading: busy) {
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
                        ActionPillButton(title: "换节点重跑", icon: "arrow.triangle.2.circlepath", tint: .blue, size: .compact, isLoading: busy) {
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

                if items.count <= 4 {
                    actionRow(items)
                } else {
                    let split = (items.count + 1) / 2
                    actionRow(Array(items.prefix(split)))
                    actionRow(Array(items.dropFirst(split)))
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 10)
        }
        .background(AppTheme.cardBackground, ignoresSafeAreaEdges: .bottom)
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
        let resText = JasnaHelpers.formatResolution(width: summary.videoWidth, height: summary.videoHeight)
        let fpsText = JasnaHelpers.formatFPS(summary.fps)
        let frameText = JasnaHelpers.formatFrameCount(summary.frameCount)
        let brText = JasnaHelpers.formatBitrate(summary.bitrateBps)

        var metrics: [(label: String, value: String)] = []
        if !sizeText.isEmpty { metrics.append(("大小", sizeText)) }
        if !durText.isEmpty { metrics.append(("时长", durText)) }
        if !resText.isEmpty { metrics.append(("分辨率", resText)) }
        if !fpsText.isEmpty { metrics.append(("帧率", fpsText)) }
        if !frameText.isEmpty { metrics.append(("帧数", frameText)) }
        if !brText.isEmpty { metrics.append(("码率", brText)) }

        let rowStarts = stride(from: 0, to: metrics.count, by: 3).map { $0 }

        return VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 6) {
                Image(systemName: icon)
                    .font(.caption.weight(.semibold))
                    .foregroundColor(AppTheme.readableTint(accent, for: colorScheme))
                Text(title)
                    .font(.caption.weight(.semibold))
                    .foregroundColor(.primary)
                Spacer(minLength: 8)
                if videoCount > 0 {
                    Text("共 \(videoCount) 部")
                        .font(.caption2.monospacedDigit())
                        .foregroundColor(.secondary)
                }
            }

            VStack(alignment: .leading, spacing: 10) {
                ForEach(rowStarts, id: \.self) { start in
                    let end = min(start + 3, metrics.count)
                    let rowItems = Array(metrics[start..<end])
                    let missing = max(0, 3 - rowItems.count)
                    HStack(alignment: .top, spacing: 8) {
                        ForEach(Array(rowItems.enumerated()), id: \.offset) { _, metric in
                            VStack(alignment: .leading, spacing: 2) {
                                Text(metric.label)
                                    .font(.caption2)
                                    .foregroundColor(.secondary)
                                Text(metric.value)
                                    .font(.caption.monospaced().weight(.medium))
                                    .foregroundColor(.primary)
                                    .lineLimit(1)
                                    .minimumScaleFactor(0.82)
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                        }
                        ForEach(0..<missing, id: \.self) { _ in
                            Color.clear
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                    }
                }
            }
        }
    }
}
