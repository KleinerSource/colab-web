import SwiftUI
import UniformTypeIdentifiers

struct JasnaTaskCenterView: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.colorScheme) private var colorScheme

    var workspaceMode: Binding<Int>? = nil
    var onOpenPublish: () -> Void
    var onOpenBatchDeploy: () -> Void
    var onSelectNodeManage: (String) -> Void
    var onSelectTask: (ManagedTask) -> Void
    var onOpenLogs: (ManagedTask) -> Void
    var onEditTask: (ManagedTask) -> Void
    var onCloneTask: (ManagedTask) -> Void

    enum WorkspaceTab: String, CaseIterable, Identifiable {
        case activeQueue = "活跃队列"
        case history = "历史记录"

        var id: String { rawValue }
    }

    @State private var workspaceTab: WorkspaceTab = .activeQueue
    @State private var nodesExpanded: Bool = true
    @State private var historyFilter: TaskCenterHistoryFilter = .all
    @State private var historyNodeFilter: String = "all"
    @State private var historySearchText: String = ""
    @State private var busyTaskId = ""
    @State private var cancellingDeployNodeKey: String? = nil
    @State private var draggingQueuedTaskId: String? = nil
    @State private var hasMovedDuringDrag: Bool = false
    @State private var activeDragToken: UUID? = nil
    @State private var optimisticQueueIds: [String]? = nil

    @State private var taskPendingStop: ManagedTask?
    @State private var taskPendingCancel: ManagedTask?
    @State private var taskPendingDelete: ManagedTask?

    private struct DerivedState {
        let runningTasks: [ManagedTask]
        let sortedNodes: [NodeScheduleCandidate]
        let pendingDeployCount: Int
        let queuedTasks: [ManagedTask]
        let displayedQueuedTasks: [ManagedTask]
        let readyRunNodes: [NodeScheduleCandidate]
        let readyTrialNodes: [NodeScheduleCandidate]
        let allTerminalTasks: [ManagedTask]
        let historyNodes: [(key: String, name: String)]
        let filteredHistoryTasks: [ManagedTask]
        let nodeNamesByKey: [String: String]
        let colabRuntimeByNode: [String: (createdAt: String, maxRuntimeHours: Double?)]
    }

    private var pool: TaskPoolSnapshot {
        store.taskPool ?? TaskPoolSnapshot()
    }

    private var queuedTasks: [ManagedTask] {
        pool.tasks
            .filter { $0.state == .pending || $0.state == .paused }
            .sorted { $0.queueOrder < $1.queueOrder }
    }

    private func buildDerivedState() -> DerivedState {
        let snapshot = pool
        var running: [ManagedTask] = []
        var queued: [ManagedTask] = []
        var terminal: [ManagedTask] = []

        for mt in snapshot.tasks {
            if mt.state == .running || mt.state == .dispatching {
                running.append(mt)
            } else if mt.state == .pending || mt.state == .paused {
                queued.append(mt)
            } else if mt.state.isTerminal {
                terminal.append(mt)
            }
        }
        running = TaskCenterHelpers.sortedRunningTasks(running)
        queued.sort { $0.queueOrder < $1.queueOrder }

        let sortedNodes = TaskCenterHelpers.sortedNodes(snapshot.nodes, runningTasks: running)
        var pendingDeployCount = 0
        var readyRunNodes: [NodeScheduleCandidate] = []
        var readyTrialNodes: [NodeScheduleCandidate] = []
        var nodeNamesByKey: [String: String] = [:]
        nodeNamesByKey.reserveCapacity(sortedNodes.count)

        for node in sortedNodes {
            nodeNamesByKey[node.nodeKey] = node.name
            if node.online && node.overviewReady && !node.jasnaInstalled && !node.deployBusy && node.deployStage != "queued" && node.deployStage != "deploying" {
                pendingDeployCount += 1
            }
            if node.eligibleForRun {
                readyRunNodes.append(node)
            }
            if node.eligibleForTrial {
                readyTrialNodes.append(node)
            }
        }

        let displayedQueued: [ManagedTask]
        if workspaceTab == .activeQueue, let order = optimisticQueueIds, !order.isEmpty {
            let byId = Dictionary(uniqueKeysWithValues: queued.map { ($0.id, $0) })
            var ordered = order.compactMap { byId[$0] }
            let seen = Set(ordered.map(\.id))
            for mt in queued where !seen.contains(mt.id) {
                ordered.append(mt)
            }
            displayedQueued = ordered
        } else {
            displayedQueued = queued
        }

        var colabRuntimeByNode: [String: (createdAt: String, maxRuntimeHours: Double?)] = [:]
        let proHours = store.colabRuntimeHoursPro
        let proPlusHours = store.colabRuntimeHoursProPlus
        var accountTierById: [String: String] = [:]
        accountTierById.reserveCapacity(store.accounts.count)
        for acc in store.accounts {
            if let tier = acc.subscriptionTier {
                accountTierById[acc.id] = tier
            }
        }
        for sess in store.sessions where sess.hasRuntimeLimit {
            guard let createdAt = sess.createdAt, !createdAt.isEmpty else { continue }
            let maxHours: Double? = {
                if let h = sess.maxRuntimeHours, h > 0 { return h }
                if let tier = sess.accountSubscriptionTier, !tier.isEmpty {
                    return SessionRuntimeStats.maxRuntimeHours(
                        for: tier,
                        proHours: proHours,
                        proPlusHours: proPlusHours
                    )
                }
                if let accId = sess.accountId, let tier = accountTierById[accId] {
                    return SessionRuntimeStats.maxRuntimeHours(
                        for: tier,
                        proHours: proHours,
                        proPlusHours: proPlusHours
                    )
                }
                return proHours
            }()
            let meta = (createdAt: createdAt, maxRuntimeHours: maxHours)
            if !sess.apiKey.isEmpty {
                colabRuntimeByNode[sess.apiKey] = meta
            }
            if (sess.accountId ?? "").isEmpty && !sess.name.isEmpty && colabRuntimeByNode[sess.name] == nil {
                colabRuntimeByNode[sess.name] = meta
            }
        }

        var historyNodes: [(key: String, name: String)] = []
        var filteredHistoryTasks: [ManagedTask] = []
        if workspaceTab == .history {
            var seenHistoryNodes: [String: String] = [:]
            var historyNodeOrder: [String] = []
            for mt in terminal where !mt.assignedNode.isEmpty {
                let resolvedName = mt.assignedNodeName.isEmpty ? mt.assignedNode : mt.assignedNodeName
                if nodeNamesByKey[mt.assignedNode] == nil && !mt.assignedNodeName.isEmpty {
                    nodeNamesByKey[mt.assignedNode] = mt.assignedNodeName
                }
                if seenHistoryNodes[mt.assignedNode] == nil {
                    seenHistoryNodes[mt.assignedNode] = resolvedName
                    historyNodeOrder.append(mt.assignedNode)
                }
            }
            historyNodes = historyNodeOrder.map { ($0, seenHistoryNodes[$0] ?? $0) }
            filteredHistoryTasks = TaskCenterHelpers.filterHistoryTasks(
                terminal,
                stateFilter: historyFilter,
                nodeFilter: historyNodeFilter,
                query: historySearchText
            )
        }

        return DerivedState(
            runningTasks: running,
            sortedNodes: sortedNodes,
            pendingDeployCount: pendingDeployCount,
            queuedTasks: queued,
            displayedQueuedTasks: displayedQueued,
            readyRunNodes: readyRunNodes,
            readyTrialNodes: readyTrialNodes,
            allTerminalTasks: terminal,
            historyNodes: historyNodes,
            filteredHistoryTasks: filteredHistoryTasks,
            nodeNamesByKey: nodeNamesByKey,
            colabRuntimeByNode: colabRuntimeByNode
        )
    }

    @ViewBuilder
    private func stickySegmentedHeader<Content: View>(@ViewBuilder _ content: () -> Content) -> some View {
        content()
            .padding(.horizontal, 16)
            .padding(.top, 8)
            .padding(.bottom, 10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(AppTheme.canvasBackground)
            .zIndex(1)
    }

    private var mainScrollView: some View {
        let state = buildDerivedState()
        return ScrollView {
            LazyVStack(alignment: .leading, spacing: 0, pinnedViews: [.sectionHeaders]) {
                Section {
                    VStack(alignment: .leading, spacing: 10) {
                        overviewDashboardCard(pendingDeployCount: state.pendingDeployCount)
                        nodeReadinessSection(sortedNodes: state.sortedNodes, colabMetaByNode: state.colabRuntimeByNode)
                    }
                    .padding(.horizontal, 16)
                    .padding(.bottom, 6)
                } header: {
                    if let workspaceMode {
                        stickySegmentedHeader {
                            Picker("工作区模式", selection: workspaceMode) {
                                Text("任务中心").tag(0)
                                Text("节点管理").tag(1)
                            }
                            .pickerStyle(.segmented)
                        }
                    }
                }

                Section {
                    if workspaceTab == .activeQueue {
                        activeWorkspaceContent(state: state)
                    } else {
                        historyWorkspaceContent(state: state)
                    }
                } header: {
                    stickySegmentedHeader {
                        workspaceTabBar(
                            activeTotal: state.runningTasks.count + state.queuedTasks.count,
                            terminalCount: state.allTerminalTasks.count
                        )
                    }
                }
            }
            .padding(.bottom, 12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(AlwaysBounceVerticalAnchor())
            .onDrop(of: [UTType.plainText], isTargeted: nil) { _ in
                guard draggingQueuedTaskId != nil else { return false }
                let finalIds = optimisticQueueIds ?? state.displayedQueuedTasks.map(\.id)
                let moved = hasMovedDuringDrag
                withAnimation(.easeOut(duration: 0.2)) {
                    activeDragToken = nil
                    draggingQueuedTaskId = nil
                    hasMovedDuringDrag = false
                }
                if moved {
                    Task { @MainActor in
                        await commitQueuedReorder(finalIds)
                    }
                } else {
                    optimisticQueueIds = nil
                }
                return true
            }
        }
        .background(AppTheme.canvasBackground)
        .alwaysBounceVertically()
        .reliableRefreshable {
            await store.refreshTaskPool(refresh: true)
        }
    }

    var body: some View {
        mainScrollView
        .confirmationDialog(
            "确认停止正在运行的任务？",
            isPresented: Binding(
                get: { taskPendingStop != nil },
                set: { if !$0 { taskPendingStop = nil } }
            ),
            titleVisibility: .visible,
            presenting: taskPendingStop
        ) { mt in
            Button("确认停止任务", role: .destructive) {
                taskPendingStop = nil
                Task { await runAction(mt.id) { _ = try await store.api.cancelManagedTask(id: mt.id) } }
            }
            Button("保留运行", role: .cancel) { taskPendingStop = nil }
        } message: { mt in
            Text("将中断「\(mt.title)」，断点缓存会保留，停止后可在历史记录点击「原节点续传」。")
        }
        .confirmationDialog(
            "确认取消该排队任务？",
            isPresented: Binding(
                get: { taskPendingCancel != nil },
                set: { if !$0 { taskPendingCancel = nil } }
            ),
            titleVisibility: .visible,
            presenting: taskPendingCancel
        ) { mt in
            Button("确认取消等待", role: .destructive) {
                taskPendingCancel = nil
                Task { await runAction(mt.id) { _ = try await store.api.cancelManagedTask(id: mt.id) } }
            }
            Button("继续保留", role: .cancel) { taskPendingCancel = nil }
        } message: { mt in
            Text("将移出待调度队列并标记为已取消：\(mt.title)")
        }
        .confirmationDialog(
            "确认删除该条任务记录？",
            isPresented: Binding(
                get: { taskPendingDelete != nil },
                set: { if !$0 { taskPendingDelete = nil } }
            ),
            titleVisibility: .visible,
            presenting: taskPendingDelete
        ) { mt in
            Button("删除记录", role: .destructive) {
                taskPendingDelete = nil
                Task { await runAction(mt.id) { try await store.api.deleteManagedTask(id: mt.id) } }
            }
            Button("保留记录", role: .cancel) { taskPendingDelete = nil }
        } message: { mt in
            Text("仅移除任务池本地记录「\(mt.title)」，不会删除节点或网盘上已产出的视频文件。")
        }
    }

    private func overviewDashboardCard(pendingDeployCount: Int) -> some View {
        VStack(alignment: .leading, spacing: 11) {
            HStack(alignment: .center, spacing: 8) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("多节点中央任务池")
                        .font(.subheadline.weight(.bold))
                        .foregroundColor(.primary)
                    Text("跨设备统一排队、自动派发与断线迁移")
                        .font(.caption2)
                        .foregroundColor(.secondary)
                }
                Spacer()
                StatusBadge(
                    text: "就绪 \(pool.summary.readyNodes)/\(pool.summary.totalNodes)",
                    color: pool.summary.readyNodes > 0 ? .green : .orange,
                    compact: true,
                    dot: pool.summary.readyNodes > 0
                )
            }

            TaskCenterKPIStrip(
                summary: pool.summary,
                onSelectRunning: {
                    withAnimation(.easeInOut(duration: 0.2)) {
                        workspaceTab = .activeQueue
                    }
                },
                onSelectQueued: {
                    withAnimation(.easeInOut(duration: 0.2)) {
                        workspaceTab = .activeQueue
                    }
                },
                onToggleNodes: {
                    withAnimation(.easeInOut(duration: 0.2)) {
                        nodesExpanded = true
                    }
                },
                onSelectHistory: { failedOnly in
                    withAnimation(.easeInOut(duration: 0.2)) {
                        historyFilter = failedOnly ? .failed : .all
                        workspaceTab = .history
                    }
                }
            )

            if pendingDeployCount > 0 {
                Button(action: onOpenBatchDeploy) {
                    HStack(spacing: 8) {
                        Image(systemName: "square.stack.3d.up.fill")
                            .font(.caption.weight(.semibold))
                            .foregroundColor(.orange)
                        Text("\(pendingDeployCount) 台在线节点尚未部署 Jasna，点击批量配置部署")
                            .font(.caption.weight(.medium))
                            .foregroundColor(.primary)
                            .lineLimit(1)
                        Spacer()
                        Text("批量部署")
                            .font(.caption2.weight(.semibold))
                            .foregroundColor(.orange)
                            .padding(.horizontal, 8)
                            .padding(.vertical, 4)
                            .background(Color.orange.opacity(0.16))
                            .clipShape(RoundedRectangle(cornerRadius: 7, style: .continuous))
                    }
                    .padding(.horizontal, 10)
                    .padding(.vertical, 8)
                    .background(Color.orange.opacity(colorScheme == .dark ? 0.14 : 0.08))
                    .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                }
                .buttonStyle(ScalePillButtonStyle())
            } else if !pool.nodes.isEmpty {
                HStack(spacing: 8) {
                    Text("自动调度仅投递至「已就绪」且有可用算力的节点")
                        .font(.caption2)
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                    Spacer()
                    ActionPillButton(title: "批量部署", icon: "square.stack.3d.up", tint: .orange, variant: .neutral, size: .compact) {
                        onOpenBatchDeploy()
                    }
                }
            }
        }
        .appCard(padding: 13)
    }

    private func nodeReadinessSection(
        sortedNodes: [NodeScheduleCandidate],
        colabMetaByNode: [String: (createdAt: String, maxRuntimeHours: Double?)]
    ) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            SectionHeaderRow(title: "算力节点状态", count: sortedNodes.count) {
                if !sortedNodes.isEmpty {
                    Button {
                        withAnimation(.easeInOut(duration: 0.2)) {
                            nodesExpanded.toggle()
                        }
                    } label: {
                        HStack(spacing: 3) {
                            Text(nodesExpanded ? "收起" : "展开")
                            Image(systemName: nodesExpanded ? "chevron.up" : "chevron.down")
                                .font(.system(size: 10, weight: .semibold))
                        }
                        .font(.caption.weight(.medium))
                        .foregroundColor(.secondary)
                    }
                    .buttonStyle(.plain)
                }
            }

            if sortedNodes.isEmpty {
                HStack(spacing: 8) {
                    Image(systemName: "server.rack")
                        .font(.caption.weight(.semibold))
                        .foregroundColor(.secondary)
                    Text("暂无可用节点")
                        .font(.caption.weight(.medium))
                        .foregroundColor(.secondary)
                    Spacer(minLength: 6)
                    InfoTooltipBadge(
                        label: "查看说明",
                        title: "暂无在线算力节点",
                        message: "仍可先点右上角 + 发布任务暂存在本地队列，待接入就绪节点后自动派发。",
                        icon: "info.circle",
                        tint: .secondary
                    )
                }
                .appCard(padding: 11)
            } else if nodesExpanded {
                ScrollView(.horizontal, showsIndicators: false) {
                    EqualHeightHStack(spacing: 10) {
                        ForEach(sortedNodes) { node in
                            let colabMeta = (!node.provider.isEmpty && node.provider.lowercased() != "colab")
                                ? nil
                                : colabMetaByNode[node.nodeKey]
                            TaskCenterNodeCard(
                                node: node,
                                colabCreatedAt: colabMeta?.createdAt,
                                colabMaxRuntimeHours: colabMeta?.maxRuntimeHours,
                                onToggleDispatch: { disabled in
                                    Task {
                                        await toggleNodeDispatch(node: node, disabled: disabled)
                                    }
                                },
                                cancellingDeploy: cancellingDeployNodeKey == node.nodeKey,
                                onCancelDeploy: {
                                    Task {
                                        await cancelNodeDeploy(node: node)
                                    }
                                }
                            ) {
                                onSelectNodeManage(node.nodeKey)
                            }
                        }
                    }
                    .padding(.vertical, 1)
                }
            }
        }
    }

    private func workspaceTabBar(activeTotal: Int, terminalCount: Int) -> some View {
        Picker("任务视图", selection: $workspaceTab) {
            Text("活跃队列 (\(activeTotal))").tag(WorkspaceTab.activeQueue)
            Text("历史记录 (\(terminalCount))").tag(WorkspaceTab.history)
        }
        .pickerStyle(.segmented)
    }

    @ViewBuilder
    private func activeWorkspaceContent(state: DerivedState) -> some View {
        if state.runningTasks.isEmpty && state.queuedTasks.isEmpty {
            VStack(spacing: 12) {
                IconBadgeTile(icon: "tray.and.arrow.down", color: .accentColor, size: 42, cornerRadius: 12)
                Text("当前没有运行或排队中的任务")
                    .font(.subheadline.weight(.semibold))
                Text("提交视频、URL 或网盘路径后，系统将根据 GPU 负载与显存余量自动择优执行。")
                    .font(.caption)
                    .foregroundColor(.secondary)
                    .multilineTextAlignment(.center)
                ActionPillButton(title: "发布新任务", icon: "plus", tint: .accentColor, variant: .primary, size: .regular) {
                    onOpenPublish()
                }
            }
            .frame(maxWidth: .infinity)
            .appCard(padding: 20)
            .padding(.horizontal, 16)
            .padding(.bottom, 10)
        } else {
            if !state.runningTasks.isEmpty {
                SectionHeaderRow(title: "运行中的任务", count: state.runningTasks.count)
                    .padding(.horizontal, 16)
                    .padding(.bottom, 10)
                ForEach(state.runningTasks) { mt in
                    let colabMeta = mt.assignedNode.isEmpty ? nil : state.colabRuntimeByNode[mt.assignedNode]
                    RunningManagedTaskCard(
                        task: mt,
                        colabCreatedAt: colabMeta?.createdAt,
                        colabMaxRuntimeHours: colabMeta?.maxRuntimeHours,
                        isBusy: busyTaskId == mt.id,
                        onOpenDetail: { onSelectTask(mt) },
                        onOpenLogs: { onOpenLogs(mt) },
                        onConfirm: {
                            Task { await runAction(mt.id) { try await store.api.confirmManagedTask(id: mt.id, answer: "y") } }
                        },
                        onRequestStop: {
                            taskPendingStop = mt
                        }
                    )
                    .padding(.horizontal, 16)
                    .padding(.bottom, 10)
                }
            }

            if !state.displayedQueuedTasks.isEmpty {
                SectionHeaderRow(title: "待调度队列", count: state.displayedQueuedTasks.count) {
                    if state.displayedQueuedTasks.count > 1 {
                        Text("长按操作或拖动排序")
                            .font(.caption2)
                            .foregroundColor(.secondary)
                    }
                }
                .padding(.top, state.runningTasks.isEmpty ? 0 : 4)
                .padding(.horizontal, 16)
                .padding(.bottom, 10)
                let currentIds = state.displayedQueuedTasks.map(\.id)
                ForEach(Array(state.displayedQueuedTasks.enumerated()), id: \.element.id) { idx, mt in
                    queuedCardRow(idx: idx, mt: mt, currentIds: currentIds, state: state)
                        .padding(.horizontal, 16)
                        .padding(.bottom, 10)
                }
            }
        }
    }

    @ViewBuilder
    private func historyWorkspaceContent(state: DerivedState) -> some View {
        HStack(spacing: 8) {
            Image(systemName: "magnifyingglass")
                .font(.caption.weight(.medium))
                .foregroundColor(.secondary)
            TextField("搜索标题、模型或执行节点...", text: $historySearchText)
                .font(.subheadline)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
            if !historySearchText.isEmpty {
                Button {
                    historySearchText = ""
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(.subheadline)
                        .foregroundColor(.secondary)
                }
                .buttonStyle(.plain)
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 9)
        .background(AppTheme.cardBackground)
        .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .strokeBorder(AppTheme.hairlineBorder(for: colorScheme), lineWidth: 0.5)
        )
        .padding(.horizontal, 16)
        .padding(.bottom, 10)

        HStack(spacing: 8) {
            HStack(spacing: 6) {
                ForEach(TaskCenterHistoryFilter.allCases) { f in
                    let selected = historyFilter == f
                    ActionPillButton(
                        title: f.rawValue,
                        tint: f == .failed ? .red : .accentColor,
                        variant: selected ? .primary : .neutral,
                        size: .mini
                    ) {
                        historyFilter = f
                    }
                }
            }
            Spacer(minLength: 0)

            if state.historyNodes.count > 1 || historyNodeFilter != "all" {
                Menu {
                    Button {
                        historyNodeFilter = "all"
                    } label: {
                        HStack {
                            Text("全部节点")
                            if historyNodeFilter == "all" {
                                Image(systemName: "checkmark")
                            }
                        }
                    }
                    Divider()
                    ForEach(state.historyNodes, id: \.key) { item in
                        Button {
                            historyNodeFilter = item.key
                        } label: {
                            HStack {
                                Text(item.name)
                                if historyNodeFilter == item.key {
                                    Image(systemName: "checkmark")
                                }
                            }
                        }
                    }
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: "server.rack")
                            .font(.caption2)
                        Text(historyNodeFilter == "all" ? "节点" : (resolveNodeName(historyNodeFilter, from: state.nodeNamesByKey) ?? "节点"))
                            .font(.caption.weight(.medium))
                            .lineLimit(1)
                        Image(systemName: "chevron.down")
                            .font(.system(size: 9, weight: .semibold))
                    }
                    .foregroundColor(historyNodeFilter == "all" ? .secondary : .accentColor)
                    .padding(.horizontal, 9)
                    .padding(.vertical, 6)
                    .background(AppTheme.cardBackground)
                    .clipShape(Capsule())
                    .overlay(
                        Capsule()
                            .strokeBorder(AppTheme.hairlineBorder(for: colorScheme), lineWidth: 0.5)
                    )
                }
            }
        }
        .padding(.horizontal, 16)
        .padding(.bottom, 10)

        if state.filteredHistoryTasks.isEmpty {
            VStack(spacing: 8) {
                Image(systemName: "clock.arrow.circlepath")
                    .font(.title3)
                    .foregroundColor(.secondary)
                Text(state.allTerminalTasks.isEmpty ? "暂无历史执行记录" : "当前筛选条件下无匹配记录")
                    .font(.caption)
                    .foregroundColor(.secondary)
                if historyFilter != .all || historyNodeFilter != "all" || !historySearchText.isEmpty {
                    ActionPillButton(title: "重置筛选", tint: .accentColor, variant: .neutral, size: .compact) {
                        historyFilter = .all
                        historyNodeFilter = "all"
                        historySearchText = ""
                    }
                }
            }
            .frame(maxWidth: .infinity)
            .appCard(padding: 18)
            .padding(.horizontal, 16)
            .padding(.bottom, 10)
        } else {
            ForEach(state.filteredHistoryTasks) { mt in
                HistoryManagedTaskCard(
                    task: mt,
                    isBusy: busyTaskId == mt.id,
                    onOpenDetail: { onSelectTask(mt) },
                    onResumeInPlace: {
                        Task {
                            await runAction(mt.id) {
                                _ = try await store.api.retryManagedTask(
                                    id: mt.id,
                                    payload: RetryManagedTaskRequest(mode: "resume_in_place")
                                )
                            }
                        }
                    },
                    onRedispatch: {
                        Task {
                            await runAction(mt.id) {
                                _ = try await store.api.retryManagedTask(
                                    id: mt.id,
                                    payload: RetryManagedTaskRequest(mode: "redispatch")
                                )
                            }
                        }
                    },
                    onClone: { onCloneTask(mt) },
                    onRequestDelete: { taskPendingDelete = mt }
                )
                .padding(.horizontal, 16)
                .padding(.bottom, 10)
            }
        }
    }

    private func resolveNodeName(_ key: String, from map: [String: String]) -> String? {
        let trimmed = key.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        return map[trimmed] ?? trimmed
    }

    @ViewBuilder
    private func queuedCardRow(idx: Int, mt: ManagedTask, currentIds: [String], state: DerivedState) -> some View {
        let readyNodes = mt.spec.mode == "trial" ? state.readyTrialNodes : state.readyRunNodes
        let card = QueuedManagedTaskCard(
            task: mt,
            index: idx,
            readyNodes: readyNodes,
            resolvedTargetName: resolveNodeName(mt.dispatch.targetNode, from: state.nodeNamesByKey),
            isBusy: busyTaskId == mt.id,
            onOpenDetail: { onSelectTask(mt) },
            onTogglePause: {
                Task {
                    await runAction(mt.id) {
                        if mt.state == .paused {
                            _ = try await store.api.unpauseManagedTask(id: mt.id)
                        } else {
                            _ = try await store.api.pauseManagedTask(id: mt.id)
                        }
                    }
                }
            },
            onDispatchNow: { targetNode in
                Task {
                    await runAction(mt.id) {
                        _ = try await store.api.dispatchNowManagedTask(id: mt.id, targetNode: targetNode)
                    }
                }
            },
            onEdit: { onEditTask(mt) },
            onClone: { onCloneTask(mt) },
            onRequestCancel: { taskPendingCancel = mt },
            isDragging: draggingQueuedTaskId == mt.id && hasMovedDuringDrag
        )

        if currentIds.count > 1 {
            card
                .onDrag {
                    let token = UUID()
                    activeDragToken = token
                    draggingQueuedTaskId = mt.id
                    hasMovedDuringDrag = false
                    optimisticQueueIds = currentIds
                    return QueuedDragItemProvider(taskId: mt.id) {
                        Task { @MainActor in
                            finishDragSessionIfNeeded(token: token)
                        }
                    }
                }
                .onDrop(
                    of: [UTType.plainText],
                    delegate: QueuedTaskDropDelegate(
                        targetTaskId: mt.id,
                        draggingTaskId: $draggingQueuedTaskId,
                        hasMovedDuringDrag: $hasMovedDuringDrag,
                        activeDragToken: $activeDragToken,
                        optimisticOrderIds: $optimisticQueueIds,
                        currentIds: currentIds,
                        onCommitOrder: { finalIds in
                            Task { @MainActor in
                                await commitQueuedReorder(finalIds)
                            }
                        }
                    )
                )
        } else {
            card
        }
    }

    private func finishDragSessionIfNeeded(token: UUID) {
        guard activeDragToken == token else { return }
        let finalIds = optimisticQueueIds
        let moved = hasMovedDuringDrag
        withAnimation(.easeOut(duration: 0.2)) {
            activeDragToken = nil
            draggingQueuedTaskId = nil
            hasMovedDuringDrag = false
        }
        if moved, let finalIds, finalIds != queuedTasks.map(\.id) {
            Task { @MainActor in
                await commitQueuedReorder(finalIds)
            }
        } else {
            optimisticQueueIds = nil
        }
    }

    private func commitQueuedReorder(_ ids: [String]) async {
        let baseline = queuedTasks.map(\.id)
        guard ids != baseline, !ids.isEmpty else {
            optimisticQueueIds = nil
            return
        }
        await runAction(ids.first ?? "reorder") {
            try await store.api.reorderManagedTasks(taskIds: ids)
        }
        optimisticQueueIds = nil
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

    private func toggleNodeDispatch(node: NodeScheduleCandidate, disabled: Bool) async {
        do {
            let resp = try await store.api.setJasnaNodeDispatchState(nodeKey: node.nodeKey, disabled: disabled)
            if let snap = resp.snapshot {
                store.taskPool = snap
            } else {
                await store.refreshTaskPool()
            }
            store.showToast(
                .success,
                title: disabled ? "已停用节点「\(node.name)」" : "已启用节点「\(node.name)」",
                detail: disabled ? "已停止向该节点下发新任务，运行中任务不受影响" : "已恢复向该节点下发新任务"
            )
        } catch {
            store.showToast(.error, title: disabled ? "停用节点失败" : "启用节点失败", detail: error.localizedDescription)
        }
    }

    private func cancelNodeDeploy(node: NodeScheduleCandidate) async {
        guard cancellingDeployNodeKey == nil else { return }
        cancellingDeployNodeKey = node.nodeKey
        defer { cancellingDeployNodeKey = nil }
        do {
            let res = try await store.api.jasnaCancelDeploy(session: node.nodeKey)
            await store.refreshTaskPool()
            if res.remoteReached {
                store.showToast(.success, title: "已终止「\(node.name)」部署", detail: "可进入节点从中断阶段继续或重新部署")
            } else {
                store.showToast(.warning, title: "已强制重置「\(node.name)」部署状态", detail: "远端节点当前离线或网络断开")
            }
        } catch {
            store.showToast(.error, title: "停止部署失败", detail: error.localizedDescription)
        }
    }
}

private final class QueuedDragItemProvider: NSItemProvider {
    private let onSessionEnd: () -> Void

    init(taskId: String, onSessionEnd: @escaping () -> Void) {
        self.onSessionEnd = onSessionEnd
        super.init()
        registerObject(taskId as NSString, visibility: .all)
    }

    deinit {
        let callback = onSessionEnd
        DispatchQueue.main.async {
            callback()
        }
    }
}

private struct QueuedTaskDropDelegate: DropDelegate {
    let targetTaskId: String
    @Binding var draggingTaskId: String?
    @Binding var hasMovedDuringDrag: Bool
    @Binding var activeDragToken: UUID?
    @Binding var optimisticOrderIds: [String]?
    let currentIds: [String]
    let onCommitOrder: ([String]) -> Void

    func dropEntered(info: DropInfo) {
        guard let draggingId = draggingTaskId, draggingId != targetTaskId else { return }
        var ids = optimisticOrderIds ?? currentIds
        guard let fromIdx = ids.firstIndex(of: draggingId),
              let toIdx = ids.firstIndex(of: targetTaskId),
              fromIdx != toIdx else { return }
        hasMovedDuringDrag = true
        withAnimation(.spring(response: 0.28, dampingFraction: 0.82)) {
            let moved = ids.remove(at: fromIdx)
            ids.insert(moved, at: toIdx)
            optimisticOrderIds = ids
        }
        HapticManager.selection()
    }

    func dropUpdated(info: DropInfo) -> DropProposal? {
        DropProposal(operation: .move)
    }

    func performDrop(info: DropInfo) -> Bool {
        let finalIds = optimisticOrderIds ?? currentIds
        let moved = hasMovedDuringDrag
        withAnimation(.easeOut(duration: 0.2)) {
            activeDragToken = nil
            draggingTaskId = nil
            hasMovedDuringDrag = false
        }
        if moved {
            onCommitOrder(finalIds)
        } else {
            optimisticOrderIds = nil
        }
        return true
    }
}
