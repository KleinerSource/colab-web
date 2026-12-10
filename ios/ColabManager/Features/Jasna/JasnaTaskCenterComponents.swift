import SwiftUI

enum TaskCenterHistoryFilter: String, CaseIterable, Identifiable {
    case all = "全部"
    case succeeded = "已完成"
    case failed = "失败"
    case cancelled = "已取消"

    var id: String { rawValue }
}

enum TaskCenterHelpers {
    static func nodeSortRank(_ node: NodeScheduleCandidate, runningCount: Int? = nil) -> Int {
        if !node.online { return 7 }
        let isDeploying = node.deployBusy || node.deployStage == "queued" || node.deployStage == "deploying"
        if isDeploying || !node.overviewReady { return 5 }
        if !node.jasnaInstalled { return 6 }
        if node.dispatchDisabled { return 3 }
        if !node.activated { return 4 }
        if !node.eligibleForRun { return 3 }
        let count = runningCount ?? max(node.runningTaskCount, node.activeSlots)
        if count > 0 { return 0 }
        return node.freeSlots > 0 ? 1 : 2
    }

    private static func clampPercentInt(_ value: Double) -> Int {
        guard value.isFinite else { return 0 }
        return Int(min(100.0, max(0.0, value)).rounded())
    }

    private static func rank3SubRank(_ node: NodeScheduleCandidate) -> Int {
        let cooldownEmpty = (node.licenseCooldownUntil ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        if node.colabDispatchBlocked && !node.dispatchDisabled && cooldownEmpty {
            return 0
        }
        if node.dispatchDisabled {
            return 1
        }
        return 2
    }

    private static func isDeploying(_ node: NodeScheduleCandidate) -> Bool {
        node.deployBusy || node.deployStage == "queued" || node.deployStage == "deploying"
    }

    private static func colabRemainingHours(_ node: NodeScheduleCandidate) -> Double? {
        guard let hours = node.colabRemainingHours, hours.isFinite else { return nil }
        return hours
    }

    static func sortedNodes(
        _ nodes: [NodeScheduleCandidate],
        runningTasks: [ManagedTask] = []
    ) -> [NodeScheduleCandidate] {
        var runningByNode: [String: Int] = [:]
        var maxProgressByNode: [String: Int] = [:]
        for task in runningTasks where (task.state == .running || task.state == .dispatching) &&
            task.effectiveStage != "waiting" &&
            !(task.effectiveStage == "uploading" || (task.effectiveStage == "retrying" && task.lastStage == "uploading")) &&
            !task.assignedNode.isEmpty {
            runningByNode[task.assignedNode, default: 0] += 1
            let pct = clampPercentInt(task.progress)
            if let prev = maxProgressByNode[task.assignedNode] {
                if pct > prev { maxProgressByNode[task.assignedNode] = pct }
            } else {
                maxProgressByNode[task.assignedNode] = pct
            }
        }
        func runningCount(for node: NodeScheduleCandidate) -> Int {
            max(node.runningTaskCount, max(node.activeSlots, runningByNode[node.nodeKey] ?? 0))
        }
        func maxProgress(for nodeKey: String) -> Int {
            guard !nodeKey.isEmpty else { return -1 }
            return maxProgressByNode[nodeKey] ?? -1
        }
        return nodes.sorted { lhs, rhs in
            let lCount = runningCount(for: lhs)
            let rCount = runningCount(for: rhs)
            let rl = nodeSortRank(lhs, runningCount: lCount)
            let rr = nodeSortRank(rhs, runningCount: rCount)
            if rl != rr { return rl < rr }
            if rl == 3 {
                let subL = rank3SubRank(lhs)
                let subR = rank3SubRank(rhs)
                if subL != subR { return subL < subR }
            }
            if rl == 5 {
                let depL = isDeploying(lhs)
                let depR = isDeploying(rhs)
                if depL != depR { return depL }
                if depL {
                    let dpL = clampPercentInt(lhs.deployProgress)
                    let dpR = clampPercentInt(rhs.deployProgress)
                    if dpL != dpR { return dpL > dpR }
                }
            }
            if rl == 0 || rl == 3 {
                let pl = maxProgress(for: lhs.nodeKey)
                let pr = maxProgress(for: rhs.nodeKey)
                if pl != pr { return pl > pr }
            }
            let lRem = colabRemainingHours(lhs)
            let rRem = colabRemainingHours(rhs)
            if (lRem != nil) != (rRem != nil) {
                return lRem != nil
            }
            if let lRem, let rRem, lRem != rRem {
                return lRem < rRem
            }
            if (rl == 0 || rl == 3) && lCount != rCount { return lCount > rCount }
            if rl == 1 && lhs.freeSlots != rhs.freeSlots { return lhs.freeSlots > rhs.freeSlots }
            let nameOrder = lhs.name.localizedStandardCompare(rhs.name)
            if nameOrder != .orderedSame { return nameOrder == .orderedAscending }
            return lhs.nodeKey < rhs.nodeKey
        }
    }

    private static func nonEmptyTimestamp(_ raw: String?) -> String? {
        let trimmed = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    private static func runningTaskSortTime(_ raw: String?) -> TimeInterval? {
        guard let clean = nonEmptyTimestamp(raw) else { return nil }
        return DateFormatters.parseISO8601(clean)?.timeIntervalSince1970
    }

    private static func compareTimestampAscending(_ lhsRaw: String?, _ rhsRaw: String?) -> ComparisonResult {
        let lhs = nonEmptyTimestamp(lhsRaw)
        let rhs = nonEmptyTimestamp(rhsRaw)
        switch (lhs, rhs) {
        case (nil, nil):
            return .orderedSame
        case (nil, _):
            return .orderedDescending
        case (_, nil):
            return .orderedAscending
        case let (l?, r?):
            if let lt = runningTaskSortTime(l), let rt = runningTaskSortTime(r) {
                if lt != rt {
                    return lt < rt ? .orderedAscending : .orderedDescending
                }
                return .orderedSame
            }
            return l.compare(r)
        }
    }

    static func sortedRunningTasks(_ tasks: [ManagedTask]) -> [ManagedTask] {
        guard tasks.count > 1 else { return tasks }
        return tasks.sorted { lhs, rhs in
            let lPrimary = nonEmptyTimestamp(lhs.dispatchedAt) ?? nonEmptyTimestamp(lhs.startedAt) ?? nonEmptyTimestamp(lhs.createdAt)
            let rPrimary = nonEmptyTimestamp(rhs.dispatchedAt) ?? nonEmptyTimestamp(rhs.startedAt) ?? nonEmptyTimestamp(rhs.createdAt)
            let primaryCmp = compareTimestampAscending(lPrimary, rPrimary)
            if primaryCmp != .orderedSame { return primaryCmp == .orderedAscending }

            let startedCmp = compareTimestampAscending(lhs.startedAt, rhs.startedAt)
            if startedCmp != .orderedSame { return startedCmp == .orderedAscending }

            let createdCmp = compareTimestampAscending(lhs.createdAt, rhs.createdAt)
            if createdCmp != .orderedSame { return createdCmp == .orderedAscending }

            return lhs.id < rhs.id
        }
    }

    static func sortedActiveStatusTasks(_ tasks: [JasnaTaskStatus]) -> [JasnaTaskStatus] {
        guard tasks.count > 1 else { return tasks }
        return tasks.sorted { lhs, rhs in
            let lPrimary = nonEmptyTimestamp(lhs.startedAt) ?? nonEmptyTimestamp(lhs.createdAt)
            let rPrimary = nonEmptyTimestamp(rhs.startedAt) ?? nonEmptyTimestamp(rhs.createdAt)
            let primaryCmp = compareTimestampAscending(lPrimary, rPrimary)
            if primaryCmp != .orderedSame { return primaryCmp == .orderedAscending }

            let createdCmp = compareTimestampAscending(lhs.createdAt, rhs.createdAt)
            if createdCmp != .orderedSame { return createdCmp == .orderedAscending }

            return lhs.id < rhs.id
        }
    }

    static func batchDeploySortRank(_ node: NodeScheduleCandidate) -> Int {
        let isDeploying = node.deployBusy || node.deployStage == "queued" || node.deployStage == "deploying"
        if node.online && !node.jasnaInstalled && !isDeploying { return 0 }
        if node.online && isDeploying { return 1 }
        if node.online && !node.overviewReady { return 2 }
        if node.online && node.jasnaInstalled && !node.activated { return 3 }
        if node.online && node.eligibleForRun { return 4 }
        if node.online { return 5 }
        return 6
    }

    static func sortedNodesForBatchDeploy(_ nodes: [NodeScheduleCandidate]) -> [NodeScheduleCandidate] {
        nodes.sorted { lhs, rhs in
            let rl = batchDeploySortRank(lhs)
            let rr = batchDeploySortRank(rhs)
            if rl != rr { return rl < rr }
            return lhs.name.localizedStandardCompare(rhs.name) == .orderedAscending
        }
    }

    static func gpuSummary(_ gpus: [JasnaGPUStatus], fallbackCount: Int) -> String {
        if let first = gpus.first {
            let trimmed = first.name.trimmingCharacters(in: .whitespacesAndNewlines)
            if gpus.count == 1 {
                return trimmed
            }
            let allSame = gpus.allSatisfy { $0.name.trimmingCharacters(in: .whitespacesAndNewlines) == trimmed }
            if allSame && !trimmed.isEmpty {
                return "\(gpus.count)x \(trimmed)"
            }
            return trimmed.isEmpty ? "\(gpus.count) 张 GPU" : "\(trimmed) + \(gpus.count - 1) 张"
        }
        if fallbackCount > 0 {
            return "\(fallbackCount) 张 GPU"
        }
        return "待探测 GPU"
    }

    static func gpuAggregateMetrics(_ gpus: [JasnaGPUStatus]) -> (utilPercent: Double, memUsedGB: Double, memTotalGB: Double, memRatio: Double)? {
        guard !gpus.isEmpty else { return nil }
        let avgUtil = gpus.map(\.utilPercent).reduce(0, +) / Double(gpus.count)
        let clampedUtil = min(100.0, max(0.0, avgUtil.isFinite ? avgUtil : 0))
        let totalUsedMB = gpus.reduce(0.0) { $0 + max(0.0, $1.memUsedMB) }
        let totalCapMB = gpus.reduce(0.0) { $0 + max(0.0, $1.memTotalMB) }
        let memRatio = totalCapMB > 0 ? min(1.0, max(0.0, totalUsedMB / totalCapMB)) : 0
        return (clampedUtil, totalUsedMB / 1024.0, totalCapMB / 1024.0, memRatio)
    }

    static func formatDuration(_ seconds: Double) -> String {
        guard seconds.isFinite, seconds > 0 else { return "" }
        let total = Int(seconds.rounded())
        if total < 60 {
            return "\(total)s"
        }
        let mins = total / 60
        let secs = total % 60
        if mins < 60 {
            return String(format: "%dm %02ds", mins, secs)
        }
        let hours = mins / 60
        let remMins = mins % 60
        return String(format: "%dh %02dm", hours, remMins)
    }

    static func filteredNodeDisplayReasons(_ reasons: [String]) -> [String] {
        reasons.compactMap { raw in
            let r = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !r.isEmpty else { return nil }
            if r.contains("冷却") ||
                r.contains("15 分钟") ||
                r.contains("15分钟") ||
                r.contains("3 设备") ||
                r.contains("3设备") ||
                r.contains("激活码") {
                return nil
            }
            return r
        }
    }

    static func readinessBadge(_ node: NodeScheduleCandidate) -> (label: String, color: Color) {
        if !node.online { return ("离线", .secondary) }
        if node.deployStage == "queued" { return ("下发部署中", .blue) }
        if node.deployBusy || node.deployStage == "deploying" { return ("部署中", .blue) }
        if node.deployStage == "failed" && !node.jasnaInstalled { return ("部署失败", .red) }
        if !node.overviewReady { return ("探测中", .blue) }
        if node.dispatchDisabled { return ("已停用", .red) }
        if !node.jasnaInstalled { return ("未部署", .red) }
        if !node.activated { return ("未激活", .orange) }
        if node.colabDispatchBlocked && (node.licenseCooldownUntil ?? "").isEmpty {
            return ("暂停", .orange)
        }
        if node.eligibleForRun { return node.freeSlots > 0 ? ("已就绪", .green) : ("满负荷", .orange) }
        return ("未就绪", .red)
    }

    static func compactModelLabel(model: String, label: String = "") -> String {
        let raw = label.trimmingCharacters(in: .whitespacesAndNewlines)
        if !raw.isEmpty {
            if raw.hasSuffix(")"), let parenRange = raw.range(of: " (", options: .backwards) {
                let prefix = raw[..<parenRange.lowerBound].trimmingCharacters(in: .whitespacesAndNewlines)
                if !prefix.isEmpty {
                    return prefix
                }
            }
            return raw
        }
        let key = model.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        switch key {
        case "ltx-undistilled": return "LTX Top Quality"
        case "ltx-8step": return "LTX High Quality"
        case "ltx-4step": return "LTX Good Quality"
        case "ltx": return "LTX Standard Quality"
        case "ltx-basic": return "LTX Basic Quality"
        case "basicvsrpp": return "BasicVSR++"
        default:
            let trimmedModel = model.trimmingCharacters(in: .whitespacesAndNewlines)
            return trimmedModel.isEmpty ? "Jasna" : trimmedModel
        }
    }

    static func filterHistoryTasks(
        _ tasks: [ManagedTask],
        stateFilter: TaskCenterHistoryFilter,
        nodeFilter: String,
        query: String
    ) -> [ManagedTask] {
        let needle = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let nodeWant = nodeFilter.trimmingCharacters(in: .whitespacesAndNewlines)

        return tasks
            .filter { mt in
                guard mt.state.isTerminal else { return false }
                switch stateFilter {
                case .all:
                    break
                case .succeeded:
                    if mt.state != .succeeded { return false }
                case .failed:
                    if mt.state != .failed { return false }
                case .cancelled:
                    if mt.state != .cancelled { return false }
                }
                if !nodeWant.isEmpty && nodeWant != "all" && mt.assignedNode != nodeWant {
                    return false
                }
                if !needle.isEmpty {
                    let fields: [String?] = [
                        mt.title,
                        mt.assignedNodeName,
                        mt.assignedNode,
                        mt.spec.model,
                        mt.spec.modelLabel,
                        mt.inputItem?.displayValue,
                        mt.inputDir,
                        mt.outputPath,
                        mt.remotePath
                    ]
                    let matched = fields.contains { raw in
                        guard let s = raw?.lowercased(), !s.isEmpty else { return false }
                        return s.contains(needle)
                    }
                    if !matched { return false }
                }
                return true
            }
            .sorted { ($0.finishedAt ?? $0.updatedAt) > ($1.finishedAt ?? $1.updatedAt) }
    }
}

struct TaskCenterKPIStrip: View {
    @Environment(\.colorScheme) private var colorScheme

    let summary: TaskPoolSummary
    var onSelectRunning: () -> Void
    var onSelectQueued: () -> Void
    var onToggleNodes: () -> Void
    var onSelectHistory: (_ failedOnly: Bool) -> Void

    private let columns = Array(repeating: GridItem(.flexible(), spacing: 8), count: 4)

    var body: some View {
        let activeCount = summary.running + summary.dispatching
        let queuedCount = summary.pending + summary.paused
        let hasFailures = summary.failed > 0

        LazyVGrid(columns: columns, spacing: 8) {
            kpiCell(
                title: "运行中",
                value: "\(activeCount)",
                sublabel: activeCount > 0 ? "执行中" : "空闲",
                tint: activeCount > 0 ? .green : .secondary,
                action: onSelectRunning
            )
            kpiCell(
                title: "待调度",
                value: "\(queuedCount)",
                sublabel: summary.paused > 0 ? "含暂停 \(summary.paused)" : "队列中",
                tint: queuedCount > 0 ? .orange : .secondary,
                action: onSelectQueued
            )
            kpiCell(
                title: "就绪节点",
                value: "\(summary.readyNodes)/\(summary.totalNodes)",
                sublabel: summary.freeSlots > 0 ? "可调度" : (summary.readyNodes > 0 ? "满负荷" : "未就绪"),
                tint: summary.freeSlots > 0 ? .green : (summary.readyNodes > 0 ? .orange : .secondary),
                action: onToggleNodes
            )
            kpiCell(
                title: hasFailures ? "完成/失败" : "已完成",
                value: hasFailures ? "\(summary.succeeded)/\(summary.failed)" : "\(summary.succeeded)",
                sublabel: hasFailures ? "点按查失败" : "查看历史",
                tint: hasFailures ? .red : .green,
                action: { onSelectHistory(hasFailures) }
            )
        }
    }

    private func kpiCell(
        title: String,
        value: String,
        sublabel: String,
        tint: Color,
        action: @escaping () -> Void
    ) -> some View {
        Button(action: action) {
            VStack(alignment: .leading, spacing: 3) {
                Text(title)
                    .font(.system(size: 10.5, weight: .semibold))
                    .foregroundColor(.secondary)
                    .lineLimit(1)
                Text(value)
                    .font(.system(size: 18, weight: .bold).monospacedDigit())
                    .foregroundColor(tint == .secondary ? .primary : tint)
                    .lineLimit(1)
                    .minimumScaleFactor(0.75)
                Text(sublabel)
                    .font(.system(size: 9.5, weight: .medium).monospacedDigit())
                    .foregroundColor(tint == .red ? .red : .secondary)
                    .lineLimit(1)
            }
            .padding(.horizontal, 9)
            .padding(.vertical, 8)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(AppTheme.insetBackground)
            .clipShape(RoundedRectangle(cornerRadius: 11, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 11, style: .continuous)
                    .strokeBorder(
                        tint == .secondary ? AppTheme.hairlineBorder(for: colorScheme) : tint.opacity(colorScheme == .dark ? 0.28 : 0.22),
                        lineWidth: 0.6
                    )
            )
        }
        .buttonStyle(ScalePillButtonStyle())
    }
}

struct ColabReclaimTimeBadge: View {
    @Environment(\.colorScheme) private var colorScheme

    let createdAt: String
    var maxRuntimeHours: Double? = nil

    var body: some View {
        TimelineView(.periodic(from: .now, by: 30)) { context in
            if let stats = SessionRuntimeStats.compute(createdAt: createdAt, maxRuntimeHours: maxRuntimeHours, now: context.date) {
                let tint: Color = (stats.inFinalCountdown || stats.level == .critical)
                    ? .red
                    : (stats.level == .warning ? .orange : .secondary)
                StatusBadge(
                    text: stats.remainingCompactText,
                    color: tint,
                    icon: "trash",
                    compact: true
                )
            }
        }
    }
}

struct TaskCenterNodeCard: View {
    @Environment(\.colorScheme) private var colorScheme
    let node: NodeScheduleCandidate
    var colabCreatedAt: String? = nil
    var colabMaxRuntimeHours: Double? = nil
    var onToggleDispatch: ((Bool) -> Void)? = nil
    var cancellingDeploy: Bool = false
    var onCancelDeploy: (() -> Void)? = nil
    let onSelect: () -> Void

    @State private var showBadgeReasonPopover = false

    private var badge: (label: String, color: Color) {
        TaskCenterHelpers.readinessBadge(node)
    }

    private var providerIcon: String {
        switch node.provider.lowercased() {
        case "local": return "desktopcomputer"
        case "ssh": return "server.rack"
        default: return "cloud.fill"
        }
    }

    private var isDeploying: Bool {
        node.deployBusy || node.deployStage == "queued" || node.deployStage == "deploying"
    }

    private var deployPct: Int {
        max(0, min(100, Int(node.deployProgress.rounded())))
    }

    private var deployFailed: Bool {
        node.deployStage == "failed"
    }

    private var runningCount: Int {
        max(node.runningTaskCount, node.activeSlots)
    }

    private var isRunningTask: Bool {
        node.online && node.overviewReady && node.jasnaInstalled && !isDeploying && runningCount > 0
    }

    private var isFullLoad: Bool {
        node.eligibleForRun && node.freeSlots <= 0
    }

    private var isPaused: Bool {
        badge.label == "暂停"
    }

    private var isDisabled: Bool {
        node.dispatchDisabled
    }

    private var displayReasons: [String] {
        TaskCenterHelpers.filteredNodeDisplayReasons(node.ineligibleReasons)
    }

    private var pauseReasonText: String? {
        if isDisabled {
            let reason = (displayReasons.first ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return reason.isEmpty ? "节点已手动停用（停止接收新任务）" : reason
        }
        let reason = (node.colabDispatchBlockReason ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !reason.isEmpty { return reason }
        let fallback = (displayReasons.first ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return fallback.isEmpty ? nil : fallback
    }

    private var cardBorderTint: Color? {
        if isDeploying { return .blue }
        if (deployFailed && !node.jasnaInstalled) || isDisabled { return .red }
        if isRunningTask { return .green }
        if isFullLoad || isPaused { return .orange }
        return nil
    }

    private var runningTaskBadgeLabel: String {
        let trimmed = node.runningTaskLabel.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty { return trimmed }
        return runningCount > 1 ? "修复中 (\(runningCount))" : "修复中"
    }

    private var uploadTargets: [StorageTargetCapacity] {
        guard !node.isUploadDisabled else { return [] }
        return StorageTargetCapacity.resolve(node.storageTargets, fallbackRclone: node.rcloneQuota)
    }

    private var fallbackStorageDisk: LocalStorageDiskSummary? {
        guard uploadTargets.isEmpty else { return nil }
        return node.resolvedStorageDisk
    }

    private func storageDiskTint(_ disk: LocalStorageDiskSummary) -> Color {
        if disk.isCritical { return .red }
        if disk.isLow { return .orange }
        return .cyan
    }

    @ViewBuilder
    private func storageBadge(text: String, tint: Color) -> some View {
        let badgeFg = AppTheme.readableTint(tint, for: colorScheme)
        Text(text)
            .font(.system(size: 9, weight: .semibold))
            .foregroundColor(badgeFg)
            .padding(.horizontal, 4)
            .padding(.vertical, 1)
            .background(tint.opacity(colorScheme == .dark ? 0.14 : 0.15))
            .clipShape(RoundedRectangle(cornerRadius: 4, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 4, style: .continuous)
                    .strokeBorder(colorScheme == .dark ? .clear : badgeFg.opacity(0.32), lineWidth: 0.6)
            )
    }

    private func storageDiskRow(_ disk: LocalStorageDiskSummary) -> some View {
        let tint = storageDiskTint(disk)
        return VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 4) {
                Image(systemName: "internaldrive.fill")
                    .font(.system(size: 9.5))
                    .foregroundColor(.cyan)
                Text(disk.displayTarget)
                    .font(.system(size: 10, weight: .semibold, design: .monospaced))
                    .foregroundColor(.secondary)
                    .lineLimit(1)
                    .truncationMode(.middle)
                storageBadge(text: "存储盘", tint: .cyan)
                Spacer(minLength: 4)
                Text(disk.compactValueText)
                    .font(.system(size: 10, weight: .semibold).monospacedDigit())
                    .foregroundColor(AppTheme.readableTint(tint, for: colorScheme))
                    .lineLimit(1)
                    .minimumScaleFactor(0.8)
            }
            LinearProgressTrack(progress: disk.usageRatio, tint: tint, height: 4)
        }
    }

    var body: some View {
        let gpuText = TaskCenterHelpers.gpuSummary(node.gpus, fallbackCount: node.gpuCount)
        let cardTint = cardBorderTint

        VStack(alignment: .leading, spacing: 7) {
            HStack(spacing: 6) {
                Image(systemName: providerIcon)
                    .font(.caption.weight(.semibold))
                    .foregroundColor(badge.color)
                Text(node.name)
                    .font(.caption.weight(.semibold))
                    .foregroundColor(.primary)
                    .lineLimit(1)
                Spacer(minLength: 4)
                if node.online && node.overviewReady && node.jasnaInstalled && !isDeploying {
                    if isRunningTask {
                        StatusBadge(
                            text: runningTaskBadgeLabel,
                            color: .green,
                            compact: true,
                            dot: true
                        )
                    } else if !isFullLoad {
                        StatusBadge(
                            text: "空闲",
                            color: .secondary,
                            compact: true,
                            dot: false
                        )
                    }
                }
                if (isPaused || isDisabled), let reason = pauseReasonText {
                    Button {
                        HapticManager.selection()
                        showBadgeReasonPopover = true
                    } label: {
                        StatusBadge(
                            text: badge.label,
                            color: badge.color,
                            compact: true,
                            dot: false
                        )
                    }
                    .buttonStyle(.plain)
                    .popover(isPresented: $showBadgeReasonPopover, attachmentAnchor: .rect(.bounds), arrowEdge: .top) {
                        PopoverTooltipCard(
                            title: isDisabled ? "节点已停用" : "暂停派发原因",
                            message: reason,
                            icon: "pause.circle.fill",
                            tint: isDisabled ? .red : .orange
                        )
                    }
                } else {
                    StatusBadge(
                        text: badge.label,
                        color: badge.color,
                        compact: true,
                        dot: node.eligibleForRun && node.freeSlots > 0
                    )
                }
            }

            HStack(spacing: 6) {
                Text(gpuText)
                    .font(.caption2)
                    .foregroundColor(.secondary)
                    .lineLimit(1)
                Spacer(minLength: 4)
                if let createdAt = colabCreatedAt, !createdAt.isEmpty {
                    ColabReclaimTimeBadge(createdAt: createdAt, maxRuntimeHours: colabMaxRuntimeHours)
                }
                HStack(spacing: 2.5) {
                    Image(systemName: "internaldrive")
                        .font(.system(size: 10))
                    Text(node.compactDiskTotalText)
                        .font(.caption2.monospacedDigit())
                }
                .foregroundColor(node.isDiskLow ? AppTheme.readableTint(.orange, for: colorScheme) : .secondary)
                .lineLimit(1)
            }

            if node.online, let gpuMetrics = TaskCenterHelpers.gpuAggregateMetrics(node.gpus) {
                let utilPct = Int(gpuMetrics.utilPercent.rounded())
                HStack(spacing: 8) {
                    VStack(alignment: .leading, spacing: 3) {
                        HStack(spacing: 4) {
                            HStack(spacing: 3) {
                                Image(systemName: "gauge.with.dots.needle.67percent")
                                    .font(.system(size: 9.5, weight: .semibold))
                                    .foregroundColor(AppTheme.readableTint(.green, for: colorScheme).opacity(0.85))
                                Text("负载")
                                    .foregroundColor(.secondary)
                            }
                            Spacer(minLength: 2)
                            Text("\(utilPct)%")
                                .foregroundColor(AppTheme.readableTint(.green, for: colorScheme))
                                .fontWeight(.semibold)
                        }
                        .font(.system(size: 10, weight: .medium).monospacedDigit())
                        LinearProgressTrack(progress: gpuMetrics.utilPercent / 100.0, tint: .green, height: 4)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)

                    VStack(alignment: .leading, spacing: 3) {
                        HStack(spacing: 4) {
                            HStack(spacing: 3) {
                                Image(systemName: "memorychip")
                                    .font(.system(size: 9.5, weight: .semibold))
                                    .foregroundColor(AppTheme.readableTint(.indigo, for: colorScheme).opacity(0.85))
                                Text("显存")
                                    .foregroundColor(.secondary)
                            }
                            Spacer(minLength: 2)
                            Text(String(format: "%.1f/%.0fG", gpuMetrics.memUsedGB, gpuMetrics.memTotalGB))
                                .foregroundColor(AppTheme.readableTint(.indigo, for: colorScheme))
                                .fontWeight(.semibold)
                                .lineLimit(1)
                                .minimumScaleFactor(0.8)
                        }
                        .font(.system(size: 10, weight: .medium).monospacedDigit())
                        LinearProgressTrack(progress: gpuMetrics.memRatio, tint: .indigo, height: 4)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
            }

            if !uploadTargets.isEmpty {
                VStack(alignment: .leading, spacing: 5) {
                    ForEach(uploadTargets) { st in
                        let baseTint: Color = st.kind == "drive_mount" ? .blue : (st.kind == "local_dir" ? .purple : .green)
                        let valTint: Color = st.isCritical ? .red : (st.isLow ? .orange : baseTint)
                        VStack(alignment: .leading, spacing: 3) {
                            HStack(spacing: 4) {
                                Image(systemName: st.isCloud ? "icloud.fill" : "externaldrive.fill")
                                    .font(.system(size: 9.5))
                                    .foregroundColor(baseTint)
                                Text(st.displayTarget)
                                    .font(.system(size: 10, weight: .semibold, design: .monospaced))
                                    .foregroundColor(.secondary)
                                    .lineLimit(1)
                                    .truncationMode(.middle)
                                storageBadge(text: st.displayBadge, tint: .green)
                                Spacer(minLength: 4)
                                Text(st.compactValueText)
                                    .font(.system(size: 10, weight: .semibold).monospacedDigit())
                                    .foregroundColor(AppTheme.readableTint(valTint, for: colorScheme))
                                    .lineLimit(1)
                                    .minimumScaleFactor(0.8)
                            }
                            LinearProgressTrack(progress: st.usageRatio, tint: valTint, height: 4)
                        }
                    }
                }
            } else if let disk = fallbackStorageDisk {
                storageDiskRow(disk)
            }

            if isDeploying {
                VStack(alignment: .leading, spacing: 4) {
                    HStack(spacing: 6) {
                        Text(
                            (node.deployStep?.isEmpty == false ? node.deployStep : nil)
                                ?? (node.deployStage == "queued" ? "正在后台下发部署" : "正在部署 Jasna")
                        )
                        .font(.caption2)
                        .foregroundColor(.blue)
                        .lineLimit(1)
                        Spacer()
                        Text(
                            deployPct > 0
                                ? "\(deployPct)%"
                                : (node.deployStage == "queued" ? "下发中" : "进行中")
                        )
                        .font(.caption2.monospacedDigit().weight(.semibold))
                        .foregroundColor(.blue)
                        if let onCancelDeploy {
                            Button {
                                onCancelDeploy()
                            } label: {
                                HStack(spacing: 3) {
                                    if cancellingDeploy {
                                        ProgressView()
                                            .controlSize(.mini)
                                    } else {
                                        Image(systemName: "stop.fill")
                                            .font(.system(size: 8))
                                    }
                                    Text("停止")
                                        .font(.caption2.weight(.semibold))
                                }
                                .padding(.horizontal, 6)
                                .padding(.vertical, 2)
                                .foregroundColor(.red)
                                .background(Color.red.opacity(0.14))
                                .clipShape(Capsule())
                            }
                            .buttonStyle(.plain)
                            .disabled(cancellingDeploy)
                        }
                    }
                    LinearProgressTrack(progress: max(0.08, Double(deployPct) / 100.0), tint: .blue, height: 5)
                    if node.deployNeedsConfirm {
                        Text("等待确认 (点按进入处理)")
                            .font(.caption2)
                            .foregroundColor(.orange)
                            .lineLimit(1)
                    }
                }
            } else if deployFailed && !node.jasnaInstalled {
                HStack(spacing: 6) {
                    Text("部署失败")
                        .font(.caption2.weight(.medium))
                        .foregroundColor(.red)
                    Spacer(minLength: 4)
                    InfoTooltipBadge(
                        label: "详情",
                        title: "部署失败原因",
                        message: (node.deployError?.isEmpty == false ? node.deployError : node.deployStep) ?? "点击卡片进入节点环境查看日志",
                        icon: "exclamationmark.triangle.fill",
                        tint: .red
                    )
                }
            } else if node.eligibleForRun || isPaused {
                let ver = node.jasnaVersion?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
                let showOverloadReason = node.eligibleForRun && isFullLoad && !isRunningTask && !displayReasons.isEmpty
                if showOverloadReason || !ver.isEmpty {
                    VStack(alignment: .leading, spacing: 4) {
                        if showOverloadReason {
                            Text(displayReasons[0])
                                .font(.caption2)
                                .foregroundColor(AppTheme.readableTint(.orange, for: colorScheme))
                                .lineLimit(2)
                        }
                        if !ver.isEmpty {
                            HStack {
                                Spacer()
                                Text(ver)
                                    .font(.caption2.monospaced())
                                    .foregroundColor(.secondary)
                                    .lineLimit(1)
                            }
                        }
                    }
                }
            } else if !isDisabled, badge.label == "未就绪", !displayReasons.isEmpty {
                InfoTooltipBadge(
                    label: "未就绪原因",
                    title: "节点暂不可调度",
                    message: displayReasons.joined(separator: "\n"),
                    icon: "info.circle",
                    tint: .secondary
                )
            }
        }
        .frame(width: 244, alignment: .topLeading)
        .frame(maxHeight: .infinity, alignment: .topLeading)
        .appCard(padding: 12, tint: cardTint)
        .contentShape(Rectangle())
        .onTapGesture(perform: onSelect)
        .contextMenu {
            if let onToggleDispatch {
                Button {
                    onToggleDispatch(!isDisabled)
                } label: {
                    Label(
                        isDisabled ? "启用节点" : "停用节点",
                        systemImage: isDisabled ? "play.circle" : "pause.circle"
                    )
                }
            }
        }
    }
}

private struct StageSegmentBar: View {
    let fraction: Double
    let fillColor: Color
    let trackColor: Color
    var height: CGFloat = 5

    private var clamped: Double {
        min(1.0, max(0.0, fraction.isFinite ? fraction : 0.0))
    }

    var body: some View {
        ZStack {
            Capsule()
                .fill(trackColor)
            if clamped > 0 {
                ProgressCapsuleFillShape(fraction: clamped, minWidth: height)
                    .fill(
                        LinearGradient(
                            colors: [fillColor.opacity(0.88), fillColor],
                            startPoint: .leading,
                            endPoint: .trailing
                        )
                    )
                    .animation(.easeInOut(duration: 0.25), value: clamped)
            }
        }
        .frame(height: height)
    }
}

struct TaskCenterStageStrip: View {
    @Environment(\.colorScheme) private var colorScheme
    let stages: [JasnaStageStep]
    let progressText: String?
    var fallbackProgress: Double = 0

    var body: some View {
        HStack(spacing: 5) {
            ForEach(stages) { step in
                let stepColor = color(for: step)
                let stepDetail = step.detail ?? ((step.status == "active" || step.status == "failed") ? progressText : nil)
                let ratio = step.key == "processing" ? JasnaHelpers.parseSubStage(stepDetail).ratio : ""
                let stepLabel = (step.key == "uploading" && step.label == "上传 GD") ? "上传影片" : step.label
                let title = ratio.isEmpty ? stepLabel : "\(stepLabel) \(ratio)"

                VStack(alignment: .leading, spacing: 4) {
                    StageSegmentBar(
                        fraction: progressFraction(for: step),
                        fillColor: stepColor,
                        trackColor: trackColor(for: step, stepColor: stepColor),
                        height: 5
                    )
                    Text(title)
                        .font(.system(size: 10, weight: step.status == "active" ? .semibold : .medium))
                        .foregroundColor(step.status == "pending" ? AppTheme.readableTint(.secondary, for: colorScheme) : AppTheme.readableTint(stepColor, for: colorScheme))
                        .lineLimit(1)
                        .minimumScaleFactor(0.72)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
    }

    private func progressFraction(for step: JasnaStageStep) -> Double {
        switch step.status {
        case "done":
            return 1.0
        case "active":
            let pct = step.progress > 0 ? step.progress : fallbackProgress
            return min(1.0, max(0.0, pct / 100.0))
        case "failed":
            let pct = step.progress > 0 ? step.progress : fallbackProgress
            return pct > 0 ? min(1.0, max(0.08, pct / 100.0)) : 0.08
        default:
            return 0.0
        }
    }

    private func trackColor(for step: JasnaStageStep, stepColor: Color) -> Color {
        switch step.status {
        case "done":
            return stepColor.opacity(0.20)
        case "active":
            return stepColor.opacity(0.22)
        case "failed":
            return Color.red.opacity(0.22)
        default:
            return Color.primary.opacity(colorScheme == .dark ? 0.10 : 0.14)
        }
    }

    private func color(for step: JasnaStageStep) -> Color {
        switch step.status {
        case "done": return step.speedTest ? .orange : .green
        case "active":
            if step.speedTest { return .orange }
            switch step.key {
            case "downloading", "scanning": return .blue
            case "encoding": return .purple
            case "upscaling": return .pink
            case "exporting": return .cyan
            case "uploading": return .indigo
            default: return .green
            }
        case "failed": return .red
        default: return .secondary
        }
    }
}

struct TaskProgressMetricsLineView: View {
    @Environment(\.colorScheme) private var colorScheme
    let metrics: TaskProgressMetrics
    var etaInfo: TaskRemainingTimeInfo? = nil
    var colabRemainingSec: TimeInterval? = nil

    private var hasDistinctRunRemaining: Bool {
        metrics.runRemainingLabel != nil
            && metrics.stageRemainingLabel != nil
            && metrics.runRemainingLabel != metrics.stageRemainingLabel
    }

    private var effectiveRunRemainingSec: Double? {
        if let r = metrics.runRemainingSec, r > 0 { return r }
        if let r = etaInfo?.runRemainingSec, r > 0 { return r }
        if let eta = etaInfo, eta.isWholeRun, eta.primarySec > 0 { return eta.primarySec }
        return nil
    }

    private static let colabReclaimWarnMarginSec: Double = 20 * 60

    private var reclaimMarginSec: Double? {
        guard let colabRem = colabRemainingSec, colabRem.isFinite,
              let runRem = effectiveRunRemainingSec else {
            return nil
        }
        return colabRem - runRem
    }

    private var exceedsColabReclaim: Bool {
        guard let margin = reclaimMarginSec else { return false }
        return margin < 0
    }

    private var nearColabReclaim: Bool {
        guard let margin = reclaimMarginSec else { return false }
        return margin >= 0 && margin < Self.colabReclaimWarnMarginSec
    }

    private var totalRemainingTint: Color {
        if exceedsColabReclaim { return .red }
        if nearColabReclaim { return .orange }
        return .cyan
    }

    private var totalRemainingWeight: Font.Weight {
        (exceedsColabReclaim || nearColabReclaim) ? .semibold : .medium
    }

    var body: some View {
        FlowLayout(horizontalSpacing: 8, verticalSpacing: 3) {
            if let stepRatio = metrics.stepRatio {
                Text("进度 \(stepRatio)")
                    .font(.caption2.monospaced())
                    .foregroundColor(.primary.opacity(0.85))
                    .fixedSize(horizontal: true, vertical: false)
            }
            if let speed = metrics.speedLabel {
                HStack(spacing: 2) {
                    Image(systemName: "bolt.fill")
                    Text(speed)
                }
                .font(.caption2.monospaced().weight(.semibold))
                .foregroundColor(AppTheme.readableTint(.green, for: colorScheme))
                .fixedSize(horizontal: true, vertical: false)
            }
            if let elapsed = metrics.stageElapsedLabel {
                Text("已用 \(elapsed)")
                    .font(.caption2.monospaced())
                    .foregroundColor(.secondary)
                    .fixedSize(horizontal: true, vertical: false)
            }
            if hasDistinctRunRemaining,
               let stageRem = metrics.stageRemainingLabel,
               let runRem = metrics.runRemainingLabel {
                Text("本阶段剩 \(stageRem)")
                    .font(.caption2.monospaced())
                    .foregroundColor(.secondary)
                    .fixedSize(horizontal: true, vertical: false)
                HStack(spacing: 2) {
                    Image(systemName: "clock")
                    Text("总剩 \(runRem)")
                }
                .font(.caption2.monospaced().weight(totalRemainingWeight))
                .foregroundColor(AppTheme.readableTint(totalRemainingTint, for: colorScheme))
                .fixedSize(horizontal: true, vertical: false)
            } else if let runRem = metrics.runRemainingLabel {
                HStack(spacing: 2) {
                    Image(systemName: "clock")
                    Text("剩余 \(runRem)")
                }
                .font(.caption2.monospaced().weight(totalRemainingWeight))
                .foregroundColor(AppTheme.readableTint(totalRemainingTint, for: colorScheme))
                .fixedSize(horizontal: true, vertical: false)
            } else if let stageRem = metrics.stageRemainingLabel {
                if let eta = etaInfo, eta.isWholeRun {
                    HStack(spacing: 2) {
                        Image(systemName: "clock")
                        Text(eta.primaryLabel)
                    }
                    .font(.caption2.monospaced().weight(totalRemainingWeight))
                    .foregroundColor(AppTheme.readableTint(totalRemainingTint, for: colorScheme))
                    .fixedSize(horizontal: true, vertical: false)
                } else {
                    Text("本阶段剩 \(stageRem)")
                        .font(.caption2.monospaced())
                        .foregroundColor(.secondary)
                        .fixedSize(horizontal: true, vertical: false)
                }
            } else if let eta = etaInfo {
                if eta.isWholeRun {
                    HStack(spacing: 2) {
                        Image(systemName: "clock")
                        Text(eta.primaryLabel)
                    }
                    .font(.caption2.monospaced().weight(totalRemainingWeight))
                    .foregroundColor(AppTheme.readableTint(totalRemainingTint, for: colorScheme))
                    .fixedSize(horizontal: true, vertical: false)
                } else {
                    Text(eta.primaryLabel)
                        .font(.caption2.monospaced())
                        .foregroundColor(.secondary)
                        .fixedSize(horizontal: true, vertical: false)
                }
            }
        }
    }
}

struct RunningManagedTaskCard: View {
    @Environment(\.colorScheme) private var colorScheme

    let task: ManagedTask
    var colabCreatedAt: String? = nil
    var colabMaxRuntimeHours: Double? = nil
    let isBusy: Bool
    let onOpenDetail: () -> Void
    let onOpenLogs: () -> Void
    let onConfirm: () -> Void
    let onRequestStop: () -> Void

    private var stageLabel: String {
        JasnaHelpers.stageLabel(task.effectiveStage, model: task.spec.model, mode: task.spec.mode)
    }

    private var modelBadgeText: String {
        TaskCenterHelpers.compactModelLabel(model: task.spec.model, label: task.spec.modelLabel)
    }

    private var activeStepDetail: String? {
        task.stages.first(where: { $0.status == "active" })?.detail
    }

    private var progressMetrics: TaskProgressMetrics? {
        JasnaHelpers.parseTaskProgressMetrics(activeStepDetail)
            ?? JasnaHelpers.parseTaskProgressMetrics(task.progressText)
    }

    private var remainingTimeInfo: TaskRemainingTimeInfo? {
        JasnaHelpers.parseTaskRemainingTime(
            activeStepDetail ?? task.progressText,
            stage: task.effectiveStage,
            model: task.spec.model
        )
    }

    private func detailText(metrics: TaskProgressMetrics?) -> String {
        if let metrics = metrics, metrics.isTqdmStyle {
            let summary = metrics.compactSummary
            if !summary.isEmpty {
                return summary
            }
        }
        let cleaned = JasnaHelpers.cleanProgressDetail(
            task.progressText,
            currentItemName: task.currentItemName,
            hasFileIndicator: task.totalItems > 0 || !(task.currentItemName ?? "").isEmpty
        )
        if !cleaned.isEmpty {
            return cleaned
        }
        if let cur = task.currentItemName, !cur.isEmpty, task.totalItems > 0 {
            return "当前处理: \(cur) (\(min(task.totalItems, task.currentItemIndex + 1))/\(task.totalItems))"
        }
        return ""
    }

    var body: some View {
        let durationText = TaskCenterHelpers.formatDuration(task.durationSec)
        let runningTint: Color = task.state == .dispatching ? .blue : .green
        let metrics = progressMetrics
        let isTqdm = metrics?.isTqdmStyle == true
        let etaInfo = isTqdm ? remainingTimeInfo : nil
        let resolvedDetail = isTqdm ? "" : detailText(metrics: metrics)

        VStack(alignment: .leading, spacing: 11) {
            VStack(alignment: .leading, spacing: 8) {
                HStack(alignment: .center, spacing: 6) {
                    if !task.assignedNode.isEmpty {
                        StatusBadge(
                            text: task.assignedNodeName.isEmpty ? task.assignedNode : task.assignedNodeName,
                            color: .green,
                            icon: "server.rack",
                            compact: true,
                            dot: true
                        )
                    } else {
                        StatusBadge(text: "派发中", color: .blue, compact: true, dot: true)
                    }
                    Text(task.title)
                        .font(.subheadline.weight(.semibold))
                        .foregroundColor(.primary)
                        .lineLimit(1)
                    Spacer(minLength: 6)
                    Text(JasnaHelpers.formatPct(task.progress))
                        .font(.subheadline.monospacedDigit().bold())
                        .foregroundColor(AppTheme.readableTint(runningTint, for: colorScheme))
                        .fixedSize(horizontal: true, vertical: false)
                }

                FlowLayout(horizontalSpacing: 6, verticalSpacing: 5) {
                    StatusBadge(
                        text: task.spec.mode == "trial" ? "试用测速" : "正式修复",
                        color: task.spec.mode == "trial" ? .orange : .green,
                        compact: true
                    )
                    StatusBadge(text: modelBadgeText, color: .indigo, compact: true)
                    if !task.assignedGPU.isEmpty {
                        StatusBadge(text: "GPU #\(task.assignedGPU)", color: .purple, compact: true)
                    }
                    if task.external {
                        StatusBadge(text: "节点独立", color: .orange, compact: true)
                    }
                    if let createdAt = colabCreatedAt, !createdAt.isEmpty {
                        ColabReclaimTimeBadge(createdAt: createdAt, maxRuntimeHours: colabMaxRuntimeHours)
                    }
                }

                if !task.stages.isEmpty {
                    TaskCenterStageStrip(
                        stages: task.stages,
                        progressText: task.progressText,
                        fallbackProgress: task.progress
                    )
                } else {
                    LinearProgressTrack(progress: task.progress / 100.0, tint: runningTint, height: 6)
                }

                HStack(alignment: .top, spacing: 6) {
                    if let metrics = metrics, metrics.isTqdmStyle {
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
                    } else {
                        Text(
                            resolvedDetail.isEmpty
                                ? stageLabel
                                : (task.stages.isEmpty ? "\(stageLabel) | \(resolvedDetail)" : resolvedDetail)
                        )
                        .font(.caption)
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    if !durationText.isEmpty {
                        Text(durationText)
                            .font(.caption2.monospacedDigit())
                            .foregroundColor(.secondary)
                    }
                }
            }
            .contentShape(Rectangle())
            .onTapGesture(perform: onOpenDetail)

            if task.needsConfirm {
                HStack(spacing: 8) {
                    Text("等待确认: \(task.confirmPrompt ?? "[y/N]")")
                        .font(.caption2.weight(.medium))
                        .foregroundColor(.orange)
                        .lineLimit(2)
                    Spacer(minLength: 6)
                    ActionPillButton(title: "发送 y", icon: "checkmark", tint: .orange, variant: .primary, size: .compact) {
                        onConfirm()
                    }
                }
                .padding(10)
                .background(Color.orange.opacity(colorScheme == .dark ? 0.14 : 0.08))
                .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
            }

            Divider().opacity(0.45)

            HStack(spacing: 8) {
                if !task.remoteTaskId.isEmpty {
                    ActionPillButton(title: "实时日志", icon: "doc.text", tint: .blue, variant: .tinted, size: .compact) {
                        onOpenLogs()
                    }
                }
                ActionPillButton(title: "详情", icon: "info.circle", tint: .secondary, variant: .neutral, size: .compact) {
                    onOpenDetail()
                }
                Spacer()
                if !task.external || !task.remoteTaskId.isEmpty {
                    ActionPillButton(title: "停止", icon: "stop.fill", variant: .destructive, size: .compact, isLoading: isBusy) {
                        onRequestStop()
                    }
                }
            }
        }
        .appCard(tint: runningTint)
        .contextMenu {
            Button(action: onOpenDetail) {
                Label("查看任务详情", systemImage: "info.circle")
            }
            if !task.remoteTaskId.isEmpty {
                Button(action: onOpenLogs) {
                    Label("查看实时日志", systemImage: "doc.text")
                }
            }
            Divider()
            Button(role: .destructive, action: onRequestStop) {
                Label("停止任务", systemImage: "stop.circle")
            }
        }
    }
}

struct QueuedManagedTaskCard: View {
    @Environment(\.colorScheme) private var colorScheme

    let task: ManagedTask
    let index: Int
    let readyNodes: [NodeScheduleCandidate]
    let resolvedTargetName: String?
    let isBusy: Bool
    let onOpenDetail: () -> Void
    let onTogglePause: () -> Void
    let onDispatchNow: (_ targetNode: String?) -> Void
    let onEdit: () -> Void
    let onClone: () -> Void
    let onRequestCancel: () -> Void
    var isDragging: Bool = false

    private var canDispatchTargeted: Bool {
        !task.usesNodeLocalInput && !readyNodes.isEmpty
    }

    private var showDispatchButton: Bool {
        if task.usesNodeLocalInput {
            return readyNodes.contains(where: { $0.nodeKey == task.dispatch.targetNode })
        }
        return !readyNodes.isEmpty
    }

    private func shortWaitReasonLabel(_ reason: String, isErrorPaused: Bool) -> String {
        if isErrorPaused {
            return "失败已暂停"
        }
        if reason.contains("激活码") || reason.contains("未满 15 分钟") {
            return "等待激活码释放"
        }
        if reason.contains("暂无") || reason.contains("无可用") || reason.contains("没有可用") {
            return "暂无可用节点"
        }
        if reason.contains("失败") || reason.contains("报错") {
            return "失败已暂停"
        }
        if reason.contains("自动重试") {
            return "自动重试中"
        }
        if reason.contains("槽位") || reason.contains("运行中") || reason.contains("并发") {
            return "等待空闲算力"
        }
        if reason.contains("暂停") {
            return task.state == .paused ? "任务已暂停" : "等待原因"
        }
        return "等待原因"
    }

    var body: some View {
        let trimmedError = (task.error ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let isErrorPaused = task.state == .paused && !trimmedError.isEmpty
        let queueTint: Color = isErrorPaused ? .red : (task.state == .paused ? .secondary : .indigo)

        VStack(alignment: .leading, spacing: 10) {
            VStack(alignment: .leading, spacing: 7) {
                HStack(spacing: 7) {
                    HStack(spacing: 7) {
                        Text("#\(index + 1)")
                            .font(.caption.monospacedDigit().bold())
                            .foregroundColor(queueTint)
                            .padding(.horizontal, 7)
                            .padding(.vertical, 2)
                            .background(queueTint.opacity(0.14))
                            .clipShape(Capsule())
                        Text(task.title)
                            .font(.subheadline.weight(.semibold))
                            .foregroundColor(.primary)
                            .lineLimit(1)
                        Spacer(minLength: 4)
                        StatusBadge(
                            text: isErrorPaused ? "失败已暂停" : task.state.label,
                            color: queueTint,
                            compact: true
                        )
                    }
                    .contentShape(Rectangle())
                    .onTapGesture(perform: onOpenDetail)

                    Menu {
                        Button(action: onEdit) {
                            Label("编辑调度策略", systemImage: "slider.horizontal.3")
                        }
                        Button(action: onClone) {
                            Label("复用参数新建", systemImage: "doc.on.doc")
                        }
                        Divider()
                        Button(role: .destructive, action: onRequestCancel) {
                            Label("取消等待", systemImage: "xmark.circle")
                        }
                    } label: {
                        Image(systemName: "ellipsis.circle")
                            .font(.subheadline.weight(.medium))
                            .foregroundColor(.secondary)
                            .frame(width: 28, height: 28)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.borderless)
                }

                VStack(alignment: .leading, spacing: 7) {
                    FlowLayout(horizontalSpacing: 6, verticalSpacing: 5) {
                        let dispatchText: String = {
                            let base = JasnaHelpers.dispatchModeLabel(task.dispatch.mode)
                            if task.dispatch.mode == "pinned", let target = resolvedTargetName, !target.isEmpty {
                                return "\(base): \(target)"
                            }
                            return base
                        }()
                        StatusBadge(text: dispatchText, color: .blue, compact: true, flexibleWidth: true)
                        StatusBadge(text: JasnaHelpers.inputSourceLabel(task.inputSource), color: .secondary, compact: true)
                        StatusBadge(
                            text: task.spec.mode == "trial" ? "试用测速" : "正式修复",
                            color: task.spec.mode == "trial" ? .orange : .green,
                            compact: true
                        )
                        StatusBadge(text: TaskCenterHelpers.compactModelLabel(model: task.spec.model, label: task.spec.modelLabel), color: .indigo, compact: true)
                    }

                    if isErrorPaused {
                        Text(trimmedError)
                            .font(.caption2)
                            .foregroundColor(.red)
                            .lineLimit(2)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
                .onTapGesture(perform: onOpenDetail)
            }

            Divider().opacity(0.45)

            HStack(spacing: 8) {
                if let reason = task.waitReason, !reason.isEmpty {
                    InfoTooltipBadge(
                        label: shortWaitReasonLabel(reason, isErrorPaused: isErrorPaused),
                        title: isErrorPaused ? "暂停原因" : "等待调度原因",
                        message: reason,
                        icon: isErrorPaused ? "exclamationmark.triangle.fill" : "info.circle",
                        tint: isErrorPaused ? .red : .secondary
                    )
                }

                Spacer(minLength: 8)

                ActionPillButton(
                    title: task.state == .paused ? "恢复" : "暂停",
                    icon: task.state == .paused ? "play.fill" : "pause.fill",
                    tint: task.state == .paused ? .green : .secondary,
                    variant: .tinted,
                    size: .compact,
                    isLoading: isBusy
                ) {
                    onTogglePause()
                }

                if showDispatchButton {
                    if canDispatchTargeted {
                        Menu {
                            Button {
                                onDispatchNow(nil)
                            } label: {
                                Label("自动选择最优节点", systemImage: "wand.and.stars")
                            }
                            Divider()
                            ForEach(readyNodes) { node in
                                let hardLimit = max(1, node.maxConcurrent)
                                let isFull = node.activeSlots >= hardLimit
                                let statusText = isFull
                                    ? "已满 \(node.activeSlots)/\(hardLimit)"
                                    : (node.freeSlots == 0
                                        ? "手动并行 \(node.activeSlots)/\(hardLimit)"
                                        : "余 \(node.freeSlots) 槽")
                                Button {
                                    onDispatchNow(node.nodeKey)
                                } label: {
                                    Text("\(node.name) (\(statusText))")
                                }
                                .disabled(isFull)
                            }
                        } label: {
                            HStack(spacing: 4) {
                                Image(systemName: "bolt.fill")
                                    .font(.caption2.weight(.semibold))
                                Text("立即派发")
                                    .lineLimit(1)
                                Image(systemName: "chevron.down")
                                    .font(.system(size: 9, weight: .bold))
                            }
                            .actionButtonChrome(tint: .green, variant: .tinted, size: .compact)
                        }
                        .buttonStyle(ScalePillButtonStyle())
                        .disabled(isBusy)
                    } else {
                        ActionPillButton(
                            title: "立即派发",
                            icon: "bolt.fill",
                            tint: .green,
                            variant: .tinted,
                            size: .compact,
                            isLoading: isBusy
                        ) {
                            onDispatchNow(nil)
                        }
                    }
                }
            }
        }
        .appCard()
        .opacity(isDragging ? 0.55 : 1.0)
        .animation(.easeOut(duration: 0.18), value: isDragging)
        .contentShape(.contextMenuPreview, RoundedRectangle(cornerRadius: AppTheme.cardRadius, style: .continuous))
        .contentShape(.dragPreview, RoundedRectangle(cornerRadius: AppTheme.cardRadius, style: .continuous))
        .contextMenu {
            Button(action: onOpenDetail) {
                Label("查看任务详情", systemImage: "info.circle")
            }
            Button(action: onTogglePause) {
                Label(
                    task.state == .paused ? "恢复排队" : "暂停排队",
                    systemImage: task.state == .paused ? "play.circle" : "pause.circle"
                )
            }
            Button(action: onEdit) {
                Label("编辑调度策略", systemImage: "slider.horizontal.3")
            }
            Button(action: onClone) {
                Label("复用参数新建", systemImage: "doc.on.doc")
            }
            Divider()
            Button(role: .destructive, action: onRequestCancel) {
                Label("取消等待", systemImage: "xmark.circle")
            }
        }
    }
}

struct HistoryManagedTaskCard: View {
    let task: ManagedTask
    var colabCreatedAt: String? = nil
    var colabMaxRuntimeHours: Double? = nil
    let isBusy: Bool
    let onOpenDetail: () -> Void
    let onResumeInPlace: () -> Void
    let onRedispatch: () -> Void
    let onClone: () -> Void
    let onRequestDelete: () -> Void

    private var stateMeta: (color: Color, icon: String) {
        switch task.state {
        case .succeeded: return (.green, "checkmark.circle.fill")
        case .failed: return (.red, "xmark.circle.fill")
        default: return (.secondary, "slash.circle")
        }
    }

    private var isLocalOnlyUpload: Bool {
        guard task.spec.mode == "run" else { return false }
        let hasRemote = !(task.remotePath ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        if hasRemote { return false }
        if task.state == .succeeded { return true }
        let effMode = (task.effectiveUploadMode ?? task.spec.uploadMode)
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased()
        return !task.spec.autoUpload || effMode == "none"
    }

    var body: some View {
        let meta = stateMeta
        let durationText = TaskCenterHelpers.formatDuration(task.durationSec)

        VStack(alignment: .leading, spacing: 9) {
            VStack(alignment: .leading, spacing: 6) {
                HStack(spacing: 7) {
                    HStack(spacing: 7) {
                        Image(systemName: meta.icon)
                            .font(.subheadline)
                            .foregroundColor(meta.color)
                        Text(task.title)
                            .font(.subheadline.weight(.semibold))
                            .foregroundColor(.primary)
                            .lineLimit(1)
                        Spacer(minLength: 4)
                        StatusBadge(text: task.state.label, color: meta.color, compact: true)
                    }
                    .contentShape(Rectangle())
                    .onTapGesture(perform: onOpenDetail)

                    Menu {
                        Button(action: onOpenDetail) {
                            Label("查看任务详情", systemImage: "info.circle")
                        }
                        Button(action: onClone) {
                            Label("复用配置新建", systemImage: "doc.on.doc")
                        }
                        Divider()
                        Button(role: .destructive, action: onRequestDelete) {
                            Label("删除历史记录", systemImage: "trash")
                        }
                    } label: {
                        Image(systemName: "ellipsis.circle")
                            .font(.subheadline.weight(.medium))
                            .foregroundColor(.secondary)
                            .frame(width: 28, height: 28)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.borderless)
                }

                VStack(alignment: .leading, spacing: 6) {
                    FlowLayout(horizontalSpacing: 6, verticalSpacing: 5) {
                        if !task.assignedNode.isEmpty {
                            StatusBadge(
                                text: task.assignedNodeName.isEmpty ? task.assignedNode : task.assignedNodeName,
                                color: .secondary,
                                icon: "server.rack",
                                compact: true,
                                flexibleWidth: true
                            )
                        }
                        if task.external {
                            StatusBadge(text: "节点独立", color: .orange, compact: true)
                        }
                        StatusBadge(
                            text: task.spec.mode == "trial" ? "试用测速" : "正式修复",
                            color: task.spec.mode == "trial" ? .orange : .green,
                            compact: true
                        )
                        StatusBadge(
                            text: TaskCenterHelpers.compactModelLabel(model: task.spec.model, label: task.spec.modelLabel),
                            color: .indigo,
                            compact: true
                        )
                        if isLocalOnlyUpload {
                            StatusBadge(
                                text: "仅保留本地",
                                color: .red,
                                icon: "exclamationmark.triangle.fill",
                                compact: true
                            )
                        }
                        if !durationText.isEmpty {
                            StatusBadge(text: durationText, color: .secondary, icon: "clock", compact: true)
                        }
                    }

                    if let err = task.error, !err.isEmpty {
                        Text(JasnaHelpers.cleanErrorMessage(err))
                            .font(.caption2)
                            .foregroundColor(.red)
                            .lineLimit(2)
                    } else if let remote = task.remotePath?.trimmingCharacters(in: .whitespacesAndNewlines), !remote.isEmpty {
                        Text("上传目录: \(remote)")
                            .font(.caption2.monospaced())
                            .foregroundColor(.indigo)
                            .lineLimit(1)
                            .truncationMode(.middle)
                    } else if let out = task.outputPath?.trimmingCharacters(in: .whitespacesAndNewlines), !out.isEmpty {
                        Text("输出路径: \(out)")
                            .font(.caption2.monospaced())
                            .foregroundColor(.secondary)
                            .lineLimit(1)
                            .truncationMode(.middle)
                    } else if isLocalOnlyUpload {
                        Text("上传目录: 仅保留本地（未上传云端）")
                            .font(.caption2.monospaced().weight(.semibold))
                            .foregroundColor(.red)
                            .lineLimit(1)
                            .truncationMode(.tail)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
                .onTapGesture(perform: onOpenDetail)
            }

            Divider().opacity(0.45)

            HStack(spacing: 8) {
                if task.canResumeInPlace {
                    ActionPillButton(title: "原节点续传", icon: "arrow.clockwise", tint: .orange, variant: .tinted, size: .compact, isLoading: isBusy) {
                        onResumeInPlace()
                    }
                }
                if !task.external {
                    ActionPillButton(
                        title: task.usesNodeLocalInput ? "原节点重跑" : "自动重派",
                        icon: "arrow.triangle.2.circlepath",
                        tint: .green,
                        variant: .tinted,
                        size: .compact,
                        isLoading: isBusy
                    ) {
                        onRedispatch()
                    }
                }
                Spacer()
                ActionPillButton(title: "复用配置", icon: "doc.on.doc", tint: .blue, variant: .neutral, size: .compact) {
                    onClone()
                }
            }
        }
        .appCard(tint: task.state == .failed ? .red : nil)
        .contextMenu {
            Button(action: onOpenDetail) {
                Label("查看任务详情", systemImage: "info.circle")
            }
            Button(action: onClone) {
                Label("复用配置新建", systemImage: "doc.on.doc")
            }
            Divider()
            Button(role: .destructive, action: onRequestDelete) {
                Label("删除历史记录", systemImage: "trash")
            }
        }
    }
}
