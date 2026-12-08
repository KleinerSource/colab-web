import SwiftUI

struct JasnaTaskCardView: View {
    @Environment(\.colorScheme) private var colorScheme

    let task: JasnaTaskStatus
    let stageColor: Color
    let concurrencyFull: Bool
    let isCancelling: Bool
    let isStarting: Bool
    let isResuming: Bool
    var showInferenceTag: Bool = false
    var isDeleting: Bool = false
    var colabCreatedAt: String? = nil
    var colabMaxRuntimeHours: Double? = nil
    let onOpenDetail: () -> Void
    let onOpenLogs: () -> Void
    let onCancel: () -> Void
    let onStartParallel: () -> Void
    let onResume: () -> Void
    let onRetryUpload: () -> Void
    let onConfirm: (String) -> Void
    var onDelete: (() -> Void)? = nil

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

    private var progressMetrics: TaskProgressMetrics? {
        guard task.isActive else { return nil }
        return JasnaHelpers.parseTaskProgressMetrics(parsedSub.cleaned)
            ?? JasnaHelpers.parseTaskProgressMetrics(task.progressText)
    }

    private var cleanedDetailText: String {
        if let metrics = progressMetrics, metrics.isTqdmStyle {
            let summary = metrics.compactSummary
            if !summary.isEmpty {
                return summary
            }
        }
        return JasnaHelpers.cleanProgressDetail(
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

    private struct HeaderBadgeItem: Identifiable {
        let id: String
        let text: String
        let color: Color
        var icon: String? = nil
    }

    private var modelTitle: String {
        TaskCenterHelpers.compactModelLabel(model: task.model, label: task.modelLabel)
    }

    private var targetPath: String? {
        task.outputPath ?? task.inputPath ?? task.outputDir ?? task.inputDir ?? task.videoURL
    }

    private var isLocalOnlyUpload: Bool {
        guard task.mode == "run" else { return false }
        let hasRemote = !(task.remotePath ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        if hasRemote { return false }
        if task.stage == "succeeded" { return true }
        let modeLow = task.uploadMode.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return !task.isActive && (!task.autoUpload || modeLow == "none")
    }

    private var secondaryBadges: [HeaderBadgeItem] {
        var result: [HeaderBadgeItem] = []
        if !task.isActive {
            result.append(
                HeaderBadgeItem(
                    id: "mode",
                    text: task.mode == "trial" ? "试用测速" : "正式修复",
                    color: task.mode == "trial" ? .orange : .green
                )
            )
        }
        if showInferenceTag {
            result.append(HeaderBadgeItem(id: "inference", text: "推理", color: .green, icon: "wand.and.stars"))
        }
        if task.localOnly == true {
            result.append(HeaderBadgeItem(id: "local", text: "本地存档", color: .secondary))
        }
        if isLocalOnlyUpload {
            result.append(HeaderBadgeItem(id: "local_only_upload", text: "仅保留本地", color: .red, icon: "exclamationmark.triangle.fill"))
        }
        if task.isBatch {
            let prefix = task.inputSource == "dir" ? "目录" : "队列"
            let countLabel = task.totalItems > 0 ? "\(prefix) \(task.completedItems)/\(task.totalItems)" : prefix
            result.append(HeaderBadgeItem(id: "batch", text: countLabel, color: .indigo, icon: "square.stack.3d.up"))
        }
        if task.isWaiting {
            result.append(HeaderBadgeItem(id: "queue", text: "排队 #\(task.queuePosition ?? 1)", color: .orange, icon: "clock"))
        }
        if task.resumeCount > 0 {
            result.append(HeaderBadgeItem(id: "resume_cnt", text: "续传 \(task.resumeCount) 次", color: .blue, icon: "arrow.clockwise"))
        } else if task.hasResumeCache && !task.isActive {
            result.append(HeaderBadgeItem(id: "resume_cache", text: "可续传缓存", color: .teal, icon: "archivebox"))
        }
        return result
    }

    private var canTriggerUploadRetry: Bool {
        guard task.localOnly != true, !task.tmuxAlive else { return false }
        if task.stage == "failed" && task.lastStage == "uploading" { return true }
        return task.isFinished && task.mode == "run" && !(task.outputPath ?? "").isEmpty
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            // Tappable body area (separate from bottom action buttons to prevent tap conflicts)
            VStack(alignment: .leading, spacing: 11) {
                headerSection

                if !visibleStages.isEmpty {
                    stageProgressStrip
                }

                if task.isActive {
                    activeProgressPanel
                }

                if let items = task.items, !items.isEmpty {
                    batchItemsStrip(items)
                }

                if let err = task.error, !err.isEmpty {
                    errorBanner(err)
                }
            }
            .contentShape(Rectangle())
            .onTapGesture(perform: onOpenDetail)

            if task.needsConfirm == true {
                confirmPromptBox
            }

            Divider().opacity(0.45)

            footerSection
        }
        .appCard(padding: 14, tint: task.stage == "failed" ? .red : (task.isActive ? .green : nil))
        .contextMenu {
            Button(action: onOpenDetail) {
                Label("查看任务详情", systemImage: "info.circle")
            }
            Button(action: onOpenLogs) {
                Label("查看实时日志", systemImage: "doc.text")
            }
            if task.isWaiting {
                if !concurrencyFull && !isStarting && task.localOnly != true {
                    Button(action: onStartParallel) {
                        Label("并行执行", systemImage: "play.circle")
                    }
                }
                Button(role: .destructive, action: onCancel) {
                    Label("取消等待", systemImage: "xmark.circle")
                }
                .disabled(isCancelling)
            } else if task.isActive {
                Button(role: .destructive, action: onCancel) {
                    Label("停止任务", systemImage: "stop.circle")
                }
                .disabled(isCancelling)
            } else {
                if task.canResume && !isResuming {
                    Button(action: onResume) {
                        Label("断点续传", systemImage: "arrow.clockwise.circle")
                    }
                }
                if canTriggerUploadRetry {
                    Button(action: onRetryUpload) {
                        Label("传 GD / 重试上传", systemImage: "icloud.and.arrow.up")
                    }
                }
                if let onDelete = onDelete {
                    Divider()
                    Button(role: .destructive, action: onDelete) {
                        Label("删除推理记录", systemImage: "trash")
                    }
                    .disabled(isDeleting)
                }
            }
        }
    }

    private var headerSection: some View {
        let badges = secondaryBadges
        let inlineBadges = Array(badges.prefix(2))
        let overflowBadges = Array(badges.dropFirst(2))

        return VStack(alignment: .leading, spacing: 7) {
            HStack(alignment: .center, spacing: 6) {
                Text(modelTitle)
                    .font(.subheadline.weight(.semibold))
                    .foregroundColor(.primary)
                    .lineLimit(1)
                    .layoutPriority(1)

                ForEach(inlineBadges) { item in
                    StatusBadge(text: item.text, color: item.color, icon: item.icon, compact: true)
                }

                if task.isActive, let createdAt = colabCreatedAt, !createdAt.isEmpty {
                    ColabReclaimTimeBadge(createdAt: createdAt, maxRuntimeHours: colabMaxRuntimeHours)
                }

                Spacer(minLength: 6)

                if task.isActive {
                    Text(JasnaHelpers.formatPct(task.progress))
                        .font(.subheadline.monospacedDigit().weight(.bold))
                        .foregroundColor(stageColor)
                        .fixedSize(horizontal: true, vertical: false)
                } else {
                    StatusBadge(
                        text: JasnaHelpers.stageLabel(task.stage, model: task.model, mode: task.mode),
                        color: stageColor,
                        compact: true,
                        dot: task.isWaiting
                    )
                }
            }

            if !overflowBadges.isEmpty {
                FlowLayout(horizontalSpacing: 6, verticalSpacing: 5) {
                    ForEach(overflowBadges) { item in
                        StatusBadge(text: item.text, color: item.color, icon: item.icon, compact: true)
                    }
                }
            }

            if !task.isActive && task.mode == "run" {
                if let remote = task.remotePath?.trimmingCharacters(in: .whitespacesAndNewlines), !remote.isEmpty {
                    HStack(spacing: 5) {
                        Image(systemName: "icloud.and.arrow.up")
                            .font(.caption2)
                            .foregroundColor(.indigo)
                        Text("上传目录: \(remote)")
                            .font(.caption2.monospaced())
                            .foregroundColor(.indigo)
                            .lineLimit(1)
                            .truncationMode(.middle)
                    }
                } else if let out = task.outputPath?.trimmingCharacters(in: .whitespacesAndNewlines), !out.isEmpty {
                    HStack(spacing: 5) {
                        Image(systemName: task.inputSource == "dir" ? "folder" : "film")
                            .font(.caption2)
                            .foregroundColor(.secondary)
                        Text("输出路径: \(out)")
                            .font(.caption2.monospaced())
                            .foregroundColor(.secondary)
                            .lineLimit(1)
                            .truncationMode(.middle)
                    }
                } else if isLocalOnlyUpload {
                    HStack(spacing: 5) {
                        Image(systemName: "exclamationmark.triangle.fill")
                            .font(.caption2)
                            .foregroundColor(.red)
                        Text("上传目录: 仅保留本地（未上传云端）")
                            .font(.caption2.monospaced().weight(.semibold))
                            .foregroundColor(.red)
                            .lineLimit(1)
                            .truncationMode(.tail)
                    }
                } else if let target = targetPath, !target.isEmpty {
                    HStack(spacing: 5) {
                        Image(systemName: task.inputSource == "dir" ? "folder" : "film")
                            .font(.caption2)
                            .foregroundColor(.secondary)
                        Text(target)
                            .font(.caption.monospaced())
                            .foregroundColor(.secondary)
                            .lineLimit(1)
                            .truncationMode(.middle)
                    }
                }
            } else if let target = targetPath, !target.isEmpty {
                HStack(spacing: 5) {
                    Image(systemName: task.inputSource == "dir" ? "folder" : "film")
                        .font(.caption2)
                        .foregroundColor(.secondary)
                    Text(target)
                        .font(.caption.monospaced())
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
            }
        }
    }

    private var stageProgressStrip: some View {
        TaskCenterStageStrip(
            stages: visibleStages,
            progressText: task.progressText,
            fallbackProgress: task.progress
        )
    }

    private var activeProgressPanel: some View {
        let sub = parsedSub
        let metrics: TaskProgressMetrics? = task.isActive
            ? (JasnaHelpers.parseTaskProgressMetrics(sub.cleaned) ?? JasnaHelpers.parseTaskProgressMetrics(task.progressText))
            : nil
        let isTqdm = metrics?.isTqdmStyle == true
        let etaInfo: TaskRemainingTimeInfo? = isTqdm ? {
            if let detail = activeStep?.detail,
               let info = JasnaHelpers.parseTaskRemainingTime(detail, stage: task.stage, model: task.model) {
                return info
            }
            return JasnaHelpers.parseTaskRemainingTime(task.progressText, stage: task.stage, model: task.model)
        }() : nil
        let cleanedDetail = isTqdm ? "" : JasnaHelpers.cleanProgressDetail(
            sub.cleaned,
            currentItemName: effectiveCurrentItemName,
            hasFileIndicator: hasFileIndicator
        )

        return VStack(alignment: .leading, spacing: 7) {
            if let curName = effectiveCurrentItemName, !curName.isEmpty {
                let totalCount = max(task.totalItems, task.items?.count ?? 0)
                let curIndex = max(1, task.currentItemIndex + 1)
                Text("第 \(curIndex)/\(max(1, totalCount)) 个 · \(curName)")
                    .font(.caption.weight(.medium))
                    .foregroundColor(.primary)
                    .lineLimit(1)
                    .truncationMode(.middle)
            } else {
                Text(activeStep?.label ?? JasnaHelpers.stageLabel(task.stage, model: task.model, mode: task.mode))
                    .font(.caption.weight(.medium))
                    .foregroundColor(.primary)
                    .lineLimit(1)
            }

            if visibleStages.isEmpty {
                LinearProgressTrack(
                    progress: task.progress / 100.0,
                    tint: stageColor,
                    height: 7
                )
            }

            if let metrics = metrics, isTqdm {
                if let createdAt = colabCreatedAt, !createdAt.isEmpty {
                    TimelineView(.periodic(from: .now, by: 30)) { context in
                        let colabRemSec = SessionRuntimeStats.compute(
                            createdAt: createdAt,
                            maxRuntimeHours: colabMaxRuntimeHours,
                            now: context.date
                        )?.remainingSec
                        TaskProgressMetricsLineView(
                            metrics: metrics,
                            etaInfo: etaInfo,
                            colabRemainingSec: colabRemSec
                        )
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                } else {
                    TaskProgressMetricsLineView(metrics: metrics, etaInfo: etaInfo)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            } else if !cleanedDetail.isEmpty {
                Text(cleanedDetail)
                    .font(.caption2.monospaced())
                    .foregroundColor(.secondary)
                    .lineLimit(3)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(AppTheme.insetBackground)
        .clipShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous)
                .strokeBorder(AppTheme.hairlineBorder(for: colorScheme), lineWidth: 0.5)
        )
    }

    private func batchItemsStrip(_ items: [JasnaTaskItemStatus]) -> some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 6) {
                ForEach(items) { item in
                    let meta = itemVisualMeta(item.stage)
                    let isCurrent = task.isActive && item.index == task.currentItemIndex
                    HStack(spacing: 4) {
                        Image(systemName: meta.icon)
                            .font(.system(size: 10, weight: .semibold))
                        Text("\(item.index + 1).\(item.name)")
                            .font(.caption2.monospaced())
                            .lineLimit(1)
                    }
                    .foregroundColor(meta.color)
                    .padding(.horizontal, 8)
                    .padding(.vertical, 4)
                    .background(meta.color.opacity(isCurrent ? 0.16 : 0.09))
                    .clipShape(Capsule())
                    .overlay(
                        Capsule()
                            .strokeBorder(
                                isCurrent ? meta.color.opacity(0.45) : meta.color.opacity(0.18),
                                lineWidth: isCurrent ? 0.9 : 0.5
                            )
                    )
                    .fixedSize(horizontal: true, vertical: false)
                }
            }
        }
    }

    private func errorBanner(_ rawError: String) -> some View {
        HStack(alignment: .top, spacing: 8) {
            Image(systemName: "exclamationmark.octagon.fill")
                .font(.caption.weight(.semibold))
                .foregroundColor(.red)
                .padding(.top, 1)
            Text(JasnaHelpers.cleanErrorMessage(rawError))
                .font(.caption)
                .foregroundColor(.red)
                .lineLimit(3)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(10)
        .background(Color.red.opacity(colorScheme == .dark ? 0.14 : 0.09))
        .clipShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous)
                .strokeBorder(Color.red.opacity(0.28), lineWidth: 0.6)
        )
    }

    private var confirmPromptBox: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(.caption)
                    .foregroundColor(.orange)
                Text("需要交互确认：\(task.confirmPrompt ?? "[y/N]")")
                    .font(.caption.weight(.medium))
                    .foregroundColor(.orange)
                    .lineLimit(2)
            }
            HStack(spacing: 8) {
                ActionPillButton(
                    title: "确认继续 (Y)",
                    icon: "checkmark",
                    tint: .accentColor,
                    variant: .primary,
                    size: .compact
                ) {
                    onConfirm("y")
                }
                ActionPillButton(
                    title: "拒绝 (N)",
                    icon: "xmark",
                    tint: .red,
                    variant: .destructive,
                    size: .compact
                ) {
                    onConfirm("n")
                }
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color.orange.opacity(0.10))
        .clipShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous)
                .strokeBorder(Color.orange.opacity(0.30), lineWidth: 0.6)
        )
    }

    private var footerSection: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 12) {
                Label("模式: \(task.mode)", systemImage: "slider.horizontal.3")
                    .lineLimit(1)
                if task.isWaiting {
                    Label("等待前序完成（不占名额）", systemImage: "hourglass")
                        .lineLimit(1)
                } else if let dur = task.durationSec {
                    Label("耗时 \(DateFormatters.formatDuration(dur))", systemImage: "clock")
                        .lineLimit(1)
                } else if let start = task.startedAt {
                    Label("开始 \(DateFormatters.formatShort(start))", systemImage: "clock")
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

            ViewThatFits(in: .horizontal) {
                HStack(spacing: 8) {
                    Spacer(minLength: 0)
                    footerActionButtons
                }
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        footerActionButtons
                    }
                }
            }
        }
    }

    @ViewBuilder
    private var footerActionButtons: some View {
        if task.isWaiting {
            if task.localOnly != true {
                ActionPillButton(
                    title: "查看日志",
                    icon: "doc.text",
                    tint: .blue,
                    variant: .tinted,
                    size: .compact,
                    action: onOpenLogs
                )
                ActionPillButton(
                    title: isStarting ? "启动中..." : "并行执行",
                    icon: "play.fill",
                    tint: .green,
                    variant: .primary,
                    size: .compact,
                    isLoading: isStarting,
                    action: onStartParallel
                )
                .disabled(isStarting || concurrencyFull)
            }
            ActionPillButton(
                title: isCancelling ? "取消中..." : "取消等待",
                icon: "xmark",
                variant: .destructive,
                size: .compact,
                isLoading: isCancelling,
                action: onCancel
            )
            .disabled(isCancelling)
        } else if task.isActive {
            if task.localOnly != true {
                ActionPillButton(
                    title: "查看日志",
                    icon: "doc.text",
                    tint: .blue,
                    variant: .tinted,
                    size: .compact,
                    action: onOpenLogs
                )
            }
            ActionPillButton(
                title: isCancelling ? "停止中..." : "停止任务",
                icon: "stop.fill",
                variant: .destructive,
                size: .compact,
                isLoading: isCancelling,
                action: onCancel
            )
            .disabled(isCancelling)
        } else {
            if task.canResume {
                ActionPillButton(
                    title: isResuming ? "恢复中..." : "断点续传",
                    icon: "arrow.clockwise",
                    tint: .blue,
                    variant: .tinted,
                    size: .compact,
                    isLoading: isResuming,
                    action: onResume
                )
                .disabled(isResuming)
            }
            if canTriggerUploadRetry {
                ActionPillButton(
                    title: task.stage == "failed" && task.lastStage == "uploading" ? "重试上传" : "传 GD",
                    icon: "icloud.and.arrow.up",
                    tint: .indigo,
                    variant: .tinted,
                    size: .compact,
                    action: onRetryUpload
                )
            }
            if task.localOnly != true {
                ActionPillButton(
                    title: "查看日志",
                    icon: "doc.text",
                    tint: .blue,
                    variant: .tinted,
                    size: .compact,
                    action: onOpenLogs
                )
            }
            if let onDelete = onDelete {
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
        }
    }

    private func itemVisualMeta(_ stage: String) -> (color: Color, icon: String) {
        switch stage {
        case "succeeded": return (.green, "checkmark.circle.fill")
        case "failed", "cancelled": return (.red, "xmark.circle.fill")
        case "scanning": return (.blue, "waveform")
        case "encoding": return (.purple, "cpu")
        case "upscaling": return (.pink, "sparkles")
        case "exporting": return (.cyan, "film")
        case "denoising", "processing": return (.green, "play.circle.fill")
        case "uploading": return (.indigo, "icloud.and.arrow.up")
        default: return (.secondary, "circle")
        }
    }
}
