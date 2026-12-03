import SwiftUI

struct JasnaTaskCenterView: View {
    @EnvironmentObject private var store: AppStore

    var onOpenPublish: () -> Void
    var onOpenBatchDeploy: () -> Void
    var onSelectNodeManage: (String) -> Void
    var onSelectTask: (ManagedTask) -> Void
    var onOpenLogs: (ManagedTask) -> Void
    var onEditTask: (ManagedTask) -> Void
    var onCloneTask: (ManagedTask) -> Void

    enum HistoryFilter: String, CaseIterable, Identifiable {
        case all = "全部"
        case succeeded = "已完成"
        case failed = "失败"
        case cancelled = "已取消"

        var id: String { rawValue }
    }

    @State private var historyFilter: HistoryFilter = .all
    @State private var busyTaskId = ""

    private var pool: TaskPoolSnapshot {
        store.taskPool ?? TaskPoolSnapshot()
    }

    private var runningTasks: [ManagedTask] {
        pool.tasks.filter { $0.state == .running || $0.state == .dispatching }
    }

    private var queuedTasks: [ManagedTask] {
        pool.tasks
            .filter { $0.state == .pending || $0.state == .paused }
            .sorted { $0.queueOrder < $1.queueOrder }
    }

    private var historyTasks: [ManagedTask] {
        pool.tasks
            .filter {
                guard $0.state.isTerminal else { return false }
                switch historyFilter {
                case .all: return true
                case .succeeded: return $0.state == .succeeded
                case .failed: return $0.state == .failed
                case .cancelled: return $0.state == .cancelled
                }
            }
            .sorted { ($0.finishedAt ?? $0.updatedAt) > ($1.finishedAt ?? $1.updatedAt) }
    }

    var body: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 14) {
                summaryHeaderCard
                nodeReadinessSection
                runningSection
                queuedSection
                historySection
            }
            .padding()
            .background(AlwaysBounceVerticalAnchor())
        }
        .alwaysBounceVertically()
        .reliableRefreshable {
            await store.refreshTaskPool()
        }
    }

    private var summaryHeaderCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                VStack(alignment: .leading, spacing: 3) {
                    Text("本地中央任务池 · 多节点调度")
                        .font(.subheadline.weight(.bold))
                    Text("就绪节点 \(pool.summary.readyNodes)/\(pool.summary.totalNodes) · 空闲槽位 \(pool.summary.freeSlots)")
                        .font(.caption.monospacedDigit())
                        .foregroundColor(.secondary)
                }
                Spacer()
                ActionPillButton(title: "发布任务", tint: .green, variant: .primary, size: .compact) {
                    onOpenPublish()
                }
            }
            HStack(spacing: 8) {
                StatusBadge(text: "运行中 \(pool.summary.running + pool.summary.dispatching)", color: .accentColor)
                StatusBadge(text: "待调度 \(pool.summary.pending + pool.summary.paused)", color: .orange)
                StatusBadge(text: "已完成 \(pool.summary.succeeded)", color: .green)
                if pool.summary.failed > 0 {
                    StatusBadge(text: "失败 \(pool.summary.failed)", color: .red)
                }
                Spacer()
                ActionPillButton(title: "批量部署", tint: .orange, size: .compact) {
                    onOpenBatchDeploy()
                }
            }
        }
        .appCard()
    }

    private var nodeReadinessSection: some View {
        VStack(alignment: .leading, spacing: 8) {
            SectionHeaderRow(title: "算力节点就绪状态") {
                Text("点击进入节点管理")
                    .font(.caption2)
                    .foregroundColor(.secondary)
            }
            if pool.nodes.isEmpty {
                Text("暂无算力节点，仍可先发布任务保存在本地队列，待连接/创建就绪节点后自动派发。")
                    .font(.caption)
                    .foregroundColor(.secondary)
                    .appCard(padding: 12)
            } else {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 10) {
                        ForEach(pool.nodes) { node in
                            let badge = readinessBadge(node)
                            let isDeploying = node.deployBusy || node.deployStage == "queued" || node.deployStage == "deploying"
                            let deployPct = max(0, min(100, Int(node.deployProgress.rounded())))
                            let deployFailed = node.deployStage == "failed"
                            Button {
                                onSelectNodeManage(node.nodeKey)
                            } label: {
                                VStack(alignment: .leading, spacing: 6) {
                                    HStack(spacing: 6) {
                                        Text(node.name)
                                            .font(.caption.weight(.semibold))
                                            .foregroundColor(.primary)
                                            .lineLimit(1)
                                        Spacer()
                                        StatusBadge(text: badge.label, color: badge.color, dot: node.eligibleForRun)
                                    }
                                    Text(
                                        node.eligibleForRun
                                            ? "\(node.provider.uppercased()) | 槽位 \(node.activeSlots)/\(max(1, node.autoDispatchLimit))"
                                            : node.provider.uppercased()
                                    )
                                        .font(.caption2.monospacedDigit())
                                        .foregroundColor(.secondary)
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
                                                .font(.caption2.monospacedDigit())
                                                .foregroundColor(.blue)
                                            }
                                            LinearProgressTrack(progress: max(0.08, Double(deployPct) / 100.0), tint: .blue)
                                            if node.deployNeedsConfirm {
                                                Text("等待确认（点击进入节点处理）")
                                                    .font(.caption2)
                                                    .foregroundColor(.orange)
                                                    .lineLimit(1)
                                            }
                                        }
                                    } else if deployFailed {
                                        Text("部署失败: \((node.deployError?.isEmpty == false ? node.deployError : node.deployStep) ?? "点击进入查看日志")")
                                            .font(.caption2)
                                            .foregroundColor(.red)
                                            .lineLimit(1)
                                    } else if badge.label == "未就绪", let reason = node.ineligibleReasons.first, !node.eligibleForRun {
                                        Text(reason)
                                            .font(.caption2)
                                            .foregroundColor(.orange)
                                            .lineLimit(1)
                                    }
                                }
                                .frame(width: 220)
                                .appCard(padding: 12)
                            }
                            .buttonStyle(.plain)
                        }
                    }
                }
            }
        }
    }

    private var runningSection: some View {
        VStack(alignment: .leading, spacing: 8) {
            SectionHeaderRow(title: "跨节点运行中 (\(runningTasks.count))") {
                EmptyView()
            }
            if runningTasks.isEmpty {
                Text("当前无正在运行的跨节点任务")
                    .font(.caption)
                    .foregroundColor(.secondary)
                    .appCard(padding: 12)
            } else {
                ForEach(runningTasks) { mt in
                    runningTaskCard(mt)
                }
            }
        }
    }

    private func runningTaskCard(_ mt: ManagedTask) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text(mt.title)
                    .font(.subheadline.weight(.semibold))
                    .lineLimit(1)
                Spacer()
                if !mt.assignedNode.isEmpty {
                    StatusBadge(text: mt.assignedNodeName.isEmpty ? mt.assignedNode : mt.assignedNodeName, color: .green)
                }
                if !mt.assignedGPU.isEmpty {
                    StatusBadge(text: "GPU #\(mt.assignedGPU)", color: .purple)
                }
            }
            HStack {
                Text(JasnaHelpers.stageLabel(mt.effectiveStage, model: mt.spec.model, mode: mt.spec.mode))
                    .font(.caption)
                    .foregroundColor(.accentColor)
                Spacer()
                Text(JasnaHelpers.formatPct(mt.progress))
                    .font(.caption.monospacedDigit().bold())
            }
            LinearProgressTrack(progress: mt.progress / 100.0, tint: .accentColor)
            if mt.needsConfirm {
                HStack {
                    Text("需确认: \(mt.confirmPrompt ?? "[y/N]")")
                        .font(.caption2)
                        .foregroundColor(.orange)
                        .lineLimit(1)
                    Spacer()
                    ActionPillButton(title: "发送 y", tint: .orange, variant: .primary, size: .compact) {
                        Task { await runAction(mt.id) { try await store.api.confirmManagedTask(id: mt.id, answer: "y") } }
                    }
                }
            }
            HStack(spacing: 8) {
                if !mt.remoteTaskId.isEmpty {
                    ActionPillButton(title: "日志", tint: .blue) {
                        onOpenLogs(mt)
                    }
                }
                ActionPillButton(title: "详情", tint: .secondary) {
                    onSelectTask(mt)
                }
                Spacer()
                ActionPillButton(title: "停止", variant: .destructive, isLoading: busyTaskId == mt.id) {
                    Task { await runAction(mt.id) { _ = try await store.api.cancelManagedTask(id: mt.id) } }
                }
            }
        }
        .contentShape(Rectangle())
        .onTapGesture { onSelectTask(mt) }
        .appCard(tint: .accentColor)
    }

    private var queuedSection: some View {
        VStack(alignment: .leading, spacing: 8) {
            SectionHeaderRow(title: "本地待调度队列 (\(queuedTasks.count))") {
                EmptyView()
            }
            if queuedTasks.isEmpty {
                Text("待调度队列为空，点击右上角「发布任务」提交任务")
                    .font(.caption)
                    .foregroundColor(.secondary)
                    .appCard(padding: 12)
            } else {
                ForEach(Array(queuedTasks.enumerated()), id: \.element.id) { idx, mt in
                    queuedTaskCard(mt, index: idx)
                }
            }
        }
    }

    private func queuedTaskCard(_ mt: ManagedTask, index idx: Int) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text("#\(idx + 1)")
                    .font(.caption.monospacedDigit().bold())
                    .foregroundColor(.orange)
                Text(mt.title)
                    .font(.subheadline.weight(.semibold))
                    .lineLimit(1)
                Spacer()
                StatusBadge(text: mt.state.label, color: mt.state == .paused ? .secondary : .orange)
            }
            FlowLayout(horizontalSpacing: 6, verticalSpacing: 6) {
                StatusBadge(text: JasnaHelpers.dispatchModeLabel(mt.dispatch.mode), color: .blue)
                StatusBadge(text: JasnaHelpers.inputSourceLabel(mt.inputSource), color: .secondary)
                StatusBadge(text: mt.spec.model, color: .secondary)
            }
            if let reason = mt.waitReason, !reason.isEmpty {
                Text(reason)
                    .font(.caption2)
                    .foregroundColor(.orange)
                    .lineLimit(2)
            }
            HStack(spacing: 6) {
                if queuedTasks.count > 1 {
                    Button {
                        moveQueued(idx, delta: -1)
                    } label: {
                        Image(systemName: "arrow.up")
                    }
                    .disabled(idx == 0 || busyTaskId == mt.id)
                    Button {
                        moveQueued(idx, delta: 1)
                    } label: {
                        Image(systemName: "arrow.down")
                    }
                    .disabled(idx == queuedTasks.count - 1 || busyTaskId == mt.id)
                }
                if mt.state == .paused {
                    ActionPillButton(title: "恢复", tint: .green, isLoading: busyTaskId == mt.id) {
                        Task { await runAction(mt.id) { _ = try await store.api.unpauseManagedTask(id: mt.id) } }
                    }
                } else {
                    ActionPillButton(title: "暂停", tint: .orange, isLoading: busyTaskId == mt.id) {
                        Task { await runAction(mt.id) { _ = try await store.api.pauseManagedTask(id: mt.id) } }
                    }
                }
                if pool.summary.readyNodes > 0 {
                    ActionPillButton(title: "立即派发", tint: .green, isLoading: busyTaskId == mt.id) {
                        Task { await runAction(mt.id) { _ = try await store.api.dispatchNowManagedTask(id: mt.id) } }
                    }
                }
                ActionPillButton(title: "编辑", tint: .blue) {
                    onEditTask(mt)
                }
                Spacer()
                ActionPillButton(title: "取消", variant: .destructive, isLoading: busyTaskId == mt.id) {
                    Task { await runAction(mt.id) { _ = try await store.api.cancelManagedTask(id: mt.id) } }
                }
            }
        }
        .contentShape(Rectangle())
        .onTapGesture { onSelectTask(mt) }
        .appCard()
    }

    private var historySection: some View {
        VStack(alignment: .leading, spacing: 8) {
            SectionHeaderRow(title: "本地持久化历史 (\(historyTasks.count))") {
                Picker("过滤", selection: $historyFilter) {
                    ForEach(HistoryFilter.allCases) { f in
                        Text(f.rawValue).tag(f)
                    }
                }
                .pickerStyle(.menu)
            }
            if historyTasks.isEmpty {
                Text("暂无匹配的历史记录")
                    .font(.caption)
                    .foregroundColor(.secondary)
                    .appCard(padding: 12)
            } else {
                ForEach(historyTasks) { mt in
                    historyTaskCard(mt)
                }
            }
        }
    }

    private func historyTaskCard(_ mt: ManagedTask) -> some View {
        let color: Color = mt.state == .succeeded ? .green : (mt.state == .failed ? .red : .secondary)
        return VStack(alignment: .leading, spacing: 6) {
            HStack {
                StatusBadge(text: mt.state.label, color: color)
                Text(mt.title)
                    .font(.subheadline.weight(.semibold))
                    .lineLimit(1)
                Spacer()
                if !mt.assignedNode.isEmpty {
                    StatusBadge(text: mt.assignedNodeName.isEmpty ? mt.assignedNode : mt.assignedNodeName, color: .secondary)
                }
            }
            if let err = mt.error, !err.isEmpty {
                Text(err).font(.caption2).foregroundColor(.red).lineLimit(2)
            } else if let remote = mt.remotePath, !remote.isEmpty {
                Text("GD: \(remote)").font(.caption2.monospaced()).foregroundColor(.indigo).lineLimit(1)
            } else if let out = mt.outputPath, !out.isEmpty {
                Text(out).font(.caption2.monospaced()).foregroundColor(.secondary).lineLimit(1)
            }
            HStack(spacing: 8) {
                if mt.canResumeInPlace {
                    ActionPillButton(title: "原节点续传", tint: .orange, isLoading: busyTaskId == mt.id) {
                        Task {
                            await runAction(mt.id) {
                                _ = try await store.api.retryManagedTask(
                                    id: mt.id,
                                    payload: RetryManagedTaskRequest(mode: "resume_in_place")
                                )
                            }
                        }
                    }
                }
                ActionPillButton(title: mt.usesNodeLocalInput ? "原节点重跑" : "自动重派", tint: .green, isLoading: busyTaskId == mt.id) {
                    Task {
                        await runAction(mt.id) {
                            _ = try await store.api.retryManagedTask(
                                id: mt.id,
                                payload: RetryManagedTaskRequest(mode: "redispatch")
                            )
                        }
                    }
                }
                ActionPillButton(title: "复用配置", tint: .blue) {
                    onCloneTask(mt)
                }
                Spacer()
                ActionPillButton(title: "删除", variant: .destructive, isLoading: busyTaskId == mt.id) {
                    Task { await runAction(mt.id) { try await store.api.deleteManagedTask(id: mt.id) } }
                }
            }
        }
        .contentShape(Rectangle())
        .onTapGesture { onSelectTask(mt) }
        .appCard()
    }

    private func readinessBadge(_ node: NodeScheduleCandidate) -> (label: String, color: Color) {
        if !node.online { return ("离线", .secondary) }
        if node.deployStage == "queued" { return ("下发部署中", .blue) }
        if node.deployBusy || node.deployStage == "deploying" { return ("部署中", .blue) }
        if node.deployStage == "failed" && !node.jasnaInstalled { return ("部署失败", .red) }
        if !node.overviewReady { return ("探测中", .blue) }
        if !node.jasnaInstalled { return ("未部署 Jasna", .red) }
        if !node.activated { return ("未激活", .orange) }
        if node.eligibleForRun { return ("已就绪", .green) }
        return ("未就绪", .red)
    }

    private func moveQueued(_ idx: Int, delta: Int) {
        let target = idx + delta
        guard target >= 0 && target < queuedTasks.count else { return }
        var ids = queuedTasks.map(\.id)
        let moved = ids.remove(at: idx)
        ids.insert(moved, at: target)
        Task {
            await runAction(moved) {
                try await store.api.reorderManagedTasks(taskIds: ids)
            }
        }
    }

    private func runAction(_ id: String, _ work: () async throws -> Void) async {
        busyTaskId = id
        defer { busyTaskId = "" }
        do {
            try await work()
            await store.refreshTaskPool()
        } catch {
            store.showToast(.error, title: "操作失败", detail: error.localizedDescription)
        }
    }
}
