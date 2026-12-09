import SwiftUI

private enum JasnaHistoryFilter: String, CaseIterable, Identifiable {
    case all
    case inference
    case download

    var id: String { rawValue }
}

private enum JasnaHistoryEntry: Identifiable {
    case inference(JasnaTaskStatus)
    case download(DownloadBatchStatus)

    var id: String {
        switch self {
        case .inference(let task): return "inf_\(task.id)"
        case .download(let batch): return "dl_\(batch.id)"
        }
    }

    var sortTimestamp: String {
        switch self {
        case .inference(let task): return task.sortTimestamp
        case .download(let batch): return batch.sortTimestamp
        }
    }
}

private struct JasnaPublishSheetTarget: Identifiable {
    let id = UUID()
    let cloneTask: ManagedTask?
    let editTask: ManagedTask?
    var initialDispatchMode: DispatchMode? = nil
    var lockedToNode: Bool = false
}

struct JasnaStudioView: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.colorScheme) private var colorScheme

    var embeddedInNavigationStack: Bool = false

    @State private var selectedSession: String = ""
    @State private var overview: JasnaOverview?
    @State private var downloads: [DownloadBatchStatus] = []
    @State private var cfgMeta: JasnaConfigResponse?
    @State private var sessionCfgMeta: SessionJasnaConfigResponse?
    @State private var loading = false
    @State private var autoPoll = true
    @State private var streamTask: Task<Void, Never>?

    @State private var showCreateDownload = false
    @State private var showConfigSheet = false
    @State private var diskFileModalTarget: JasnaDiskFileTarget?
    @State private var rcloneQuota: RcloneQuota? = nil
    @State private var showBatchDeploySheet = false
    @State private var showPreflightSheet = false
    @State private var showKeyManagerSheet = false
    @State private var showActivateSheet = false
    @State private var activateUseManager = true
    @State private var selectedActivateKeyId = "auto"
    @State private var inlineLicenseCode = ""
    @State private var saveManualToManager = true
    @State private var manualKeyName = ""
    @State private var manualKeyMaxSlots = 3
    @State private var deploying = false
    @State private var cancellingDeploy = false

    private var isActivatingCurrentNode: Bool {
        store.activatingJasnaSessions.contains(selectedSession)
    }
    @State private var upgradingWorker = false
    @State private var togglingDispatch = false
    @State private var confirmUpdate = false
    @State private var taskPendingCancel: JasnaTaskStatus?
    @State private var taskPendingDelete: JasnaTaskStatus?
    @State private var downloadPendingCancel: DownloadBatchStatus?
    @State private var downloadPendingDelete: DownloadBatchStatus?
    @State private var tmuxPendingClose: JasnaTmuxSession?
    @State private var cancellingTaskIds: Set<String> = []
    @State private var resumingTaskIds: Set<String> = []
    @State private var startingTaskIds: Set<String> = []
    @State private var deletingTaskIds: Set<String> = []
    @State private var cancellingDownloadIds: Set<String> = []
    @State private var retryingDownloadIds: Set<String> = []
    @State private var deletingDownloadIds: Set<String> = []
    @State private var killingTmuxTabIds: Set<String> = []
    @State private var tmuxExpanded = false
    @State private var historyFilter: JasnaHistoryFilter = .all
    @State private var selectedDetailTarget: JasnaTaskDetailTarget?
    @State private var selectedDownloadDetailTarget: JasnaDownloadDetailTarget?
    @State private var selectedLogTarget: JasnaLogTarget?
    @State private var terminalModalTarget: TerminalModalTarget?
    @State private var workspaceMode: Int = 0
    @State private var publishTarget: JasnaPublishSheetTarget?
    @State private var selectedManagedTask: ManagedTask?

    private var currentNodeDispatchDisabled: Bool {
        store.taskPool?.nodes.first(where: { $0.nodeKey == selectedSession })?.dispatchDisabled ?? false
    }

    private var activeSessions: [SessionInfo] {
        var result: [SessionInfo] = []
        var seen = Set<String>()
        for sess in store.sessions where !sess.isOrphan {
            if seen.insert(sess.apiKey).inserted {
                result.append(sess)
            }
        }
        for node in store.taskPool?.nodes ?? [] {
            let k = node.nodeKey.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !k.isEmpty, seen.insert(k).inserted else { continue }
            result.append(SessionInfo(taskPoolNode: node))
        }
        return result
    }

    private var selectedSessionObj: SessionInfo? {
        activeSessions.first(where: { $0.apiKey == selectedSession })
    }

    private var resolvedSessionMaxRuntimeHours: Double? {
        guard let sess = selectedSessionObj, sess.hasRuntimeLimit else { return nil }
        if let maxHours = sess.maxRuntimeHours, maxHours > 0 {
            return maxHours
        }
        if let tier = sess.accountSubscriptionTier, !tier.isEmpty {
            return SessionRuntimeStats.maxRuntimeHours(
                for: tier,
                proHours: store.colabRuntimeHoursPro,
                proPlusHours: store.colabRuntimeHoursProPlus
            )
        }
        if let accountId = sess.accountId,
           let acc = store.accounts.first(where: { $0.id == accountId }) {
            return SessionRuntimeStats.maxRuntimeHours(
                for: acc.subscriptionTier,
                proHours: store.colabRuntimeHoursPro,
                proPlusHours: store.colabRuntimeHoursProPlus
            )
        }
        return store.colabRuntimeHoursPro
    }

    private var sessionExists: Bool {
        selectedSessionObj != nil
    }

    private var jasnaReady: Bool {
        overview?.env.jasnaInstalled ?? false
    }

    private var activeTasks: [JasnaTaskStatus] {
        TaskCenterHelpers.sortedActiveStatusTasks(
            (overview?.tasks ?? []).filter { $0.isActive }
        )
    }

    private var waitingTasks: [JasnaTaskStatus] {
        (overview?.tasks ?? []).filter { $0.isWaiting }
    }

    private var nodePendingPoolTasks: [ManagedTask] {
        let seenRemoteIds = Set((activeTasks + waitingTasks).map(\.id).filter { !$0.isEmpty })
        return (store.taskPool?.tasks ?? []).filter { mt in
            guard mt.state == .pending || mt.state == .paused else { return false }
            guard mt.dispatch.mode == "pinned", mt.dispatch.targetNode == selectedSession else { return false }
            if !mt.remoteTaskId.isEmpty && seenRemoteIds.contains(mt.remoteTaskId) { return false }
            return true
        }
    }

    private var finishedInferenceTasks: [JasnaTaskStatus] {
        (overview?.tasks ?? []).filter { $0.isFinished }
    }

    private var unifiedHistory: [JasnaHistoryEntry] {
        let inf = finishedInferenceTasks.map { JasnaHistoryEntry.inference($0) }
        let dl = downloads.map { JasnaHistoryEntry.download($0) }
        return (inf + dl).sorted { lhs, rhs in
            if lhs.sortTimestamp != rhs.sortTimestamp {
                return lhs.sortTimestamp > rhs.sortTimestamp
            }
            return lhs.id > rhs.id
        }
    }

    private var filteredHistory: [JasnaHistoryEntry] {
        switch historyFilter {
        case .all:
            return unifiedHistory
        case .inference:
            return unifiedHistory.filter {
                if case .inference = $0 { return true }
                return false
            }
        case .download:
            return unifiedHistory.filter {
                if case .download = $0 { return true }
                return false
            }
        }
    }

    private var activeTaskCount: Int {
        overview?.activeTaskCount ?? activeTasks.count
    }

    private var waitingTaskCount: Int {
        overview?.waitingTaskCount ?? waitingTasks.count
    }

    private var maxConcurrent: Int {
        overview?.maxConcurrent ?? cfgMeta?.config.maxConcurrent ?? 3
    }

    private var concurrencyFull: Bool {
        activeTaskCount >= (overview?.maxConcurrent ?? 3)
    }

    private var nextInteractiveTabId: String {
        let used = Set((overview?.tmuxSessions ?? []).map(\.tabId))
        for idx in 1...99 {
            let cand = "term-\(idx)"
            if !used.contains(cand) {
                return cand
            }
        }
        return "term-\(Int(Date().timeIntervalSince1970) % 10000)"
    }

    private func openTerminalModal(session: String, tabId: String, title: String, subtitle: String? = nil) {
        let cleanSession = session.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanSession.isEmpty else { return }
        let cleanTabId = tabId.trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedTabId = cleanTabId.isEmpty ? "term-1" : cleanTabId
        let workDir = activeSessions.first(where: { $0.apiKey == cleanSession })?.effectiveWorkDir
        terminalModalTarget = TerminalModalTarget(
            session: cleanSession,
            tabId: resolvedTabId,
            title: title.isEmpty ? resolvedTabId : title,
            subtitle: subtitle,
            defaultPath: workDir
        )
    }

    @ViewBuilder
    var body: some View {
        if embeddedInNavigationStack {
            contentWithDownloadDialogs
        } else {
            NavigationStack {
                contentWithDownloadDialogs
            }
        }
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

    private var nodeManageScrollView: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 0, pinnedViews: [.sectionHeaders]) {
                Section {
                    if activeSessions.isEmpty {
                        NodeRequiredEmptyStateView(
                            icon: "film.stack",
                            title: "请先配置或连接算力节点",
                            message: "Jasna LTX 支持本机 Linux GPU、私有 Ubuntu/Debian SSH 服务器与可选 Google Colab 实例，请先通过向导接入至少一台节点。"
                        )
                        .padding(.horizontal, 16)
                        .padding(.top, 24)
                        .padding(.bottom, 12)
                    } else {
                        VStack(alignment: .leading, spacing: 12) {
                            deviceAndEnvSection
                            activeAndWaitingTasksSection
                        }
                        .padding(.horizontal, 16)
                        .padding(.bottom, 12)

                        SectionHeaderRow(title: "历史推理与下载记录", count: unifiedHistory.count)
                            .padding(.horizontal, 16)
                            .padding(.bottom, 2)
                    }
                } header: {
                    stickySegmentedHeader {
                        Picker("工作区模式", selection: $workspaceMode) {
                            Text("任务中心").tag(0)
                            Text("节点管理").tag(1)
                        }
                        .pickerStyle(.segmented)
                    }
                }

                if !activeSessions.isEmpty {
                    Section {
                        historyAndDownloadsBody
                        tmuxSessionsSection
                            .padding(.horizontal, 16)
                            .padding(.top, 2)
                            .padding(.bottom, 12)
                    } header: {
                        stickySegmentedHeader {
                            Picker("历史记录筛选", selection: $historyFilter) {
                                Text("全部 (\(unifiedHistory.count))").tag(JasnaHistoryFilter.all)
                                Text("历史推理 (\(finishedInferenceTasks.count))").tag(JasnaHistoryFilter.inference)
                                Text("下载任务 (\(downloads.count))").tag(JasnaHistoryFilter.download)
                            }
                            .pickerStyle(.segmented)
                        }
                    }
                }
            }
            .padding(.bottom, 12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(AlwaysBounceVerticalAnchor())
        }
        .alwaysBounceVertically()
        .reliableRefreshable {
            if activeSessions.isEmpty {
                await store.refreshAll()
            } else {
                await loadOverview(isPullRefresh: true)
            }
        }
    }

    private var mainContent: some View {
        Group {
            if workspaceMode == 0 {
                JasnaTaskCenterView(
                    workspaceMode: $workspaceMode,
                    onOpenPublish: {
                        selectedManagedTask = nil
                        publishTarget = JasnaPublishSheetTarget(cloneTask: nil, editTask: nil)
                    },
                    onOpenBatchDeploy: {
                        showBatchDeploySheet = true
                    },
                    onSelectNodeManage: { nodeKey in
                        selectedSession = nodeKey
                        store.selectedSessionForJasna = nodeKey
                        workspaceMode = 1
                        Task { await loadOverview() }
                    },
                    onSelectTask: { mt in
                        publishTarget = nil
                        selectedManagedTask = mt
                    },
                    onOpenLogs: { mt in
                        selectedManagedTask = nil
                        selectedLogTarget = JasnaLogTarget(managedTask: mt)
                    },
                    onEditTask: { mt in
                        selectedManagedTask = nil
                        publishTarget = JasnaPublishSheetTarget(cloneTask: nil, editTask: mt)
                    },
                    onCloneTask: { mt in
                        selectedManagedTask = nil
                        publishTarget = JasnaPublishSheetTarget(cloneTask: mt, editTask: nil)
                    }
                )
                .environmentObject(store)
            } else {
                nodeManageScrollView
            }
        }
        .background(AppTheme.canvasBackground)
        .navigationTitle("Jasna LTX")
        .toolbar {
            if !embeddedInNavigationStack && workspaceMode == 1 {
                ToolbarItem(placement: .navigationBarLeading) {
                    devicePickerMenu
                }
            }
            ToolbarItemGroup(placement: .navigationBarTrailing) {
                if embeddedInNavigationStack && workspaceMode == 1 {
                    devicePickerMenu
                }
                Button {
                    showKeyManagerSheet = true
                } label: {
                    Image(systemName: "key.fill")
                }
                .accessibilityLabel("Jasna Key 管理")
                if workspaceMode == 0 {
                    Button {
                        publishTarget = JasnaPublishSheetTarget(cloneTask: nil, editTask: nil)
                    } label: {
                        Image(systemName: "plus.circle.fill")
                    }
                    .accessibilityLabel("发布任务")
                } else {
                    Button {
                        publishTarget = JasnaPublishSheetTarget(
                            cloneTask: nil,
                            editTask: nil,
                            initialDispatchMode: .pinned,
                            lockedToNode: true
                        )
                    } label: {
                        Image(systemName: "plus.circle.fill")
                    }
                    .accessibilityLabel("发布到当前节点")
                    .disabled(!sessionExists)

                    Menu {
                        Button {
                            showCreateDownload = true
                        } label: {
                            Label("批量下载视频", systemImage: "arrow.down.circle")
                        }
                        .disabled(!sessionExists)

                        Button {
                            showConfigSheet = true
                        } label: {
                            Label("Jasna 环境与参数设置", systemImage: "gearshape")
                        }
                        .disabled(!sessionExists)

                        Divider()

                        Button {
                            autoPoll.toggle()
                        } label: {
                            Label(
                                autoPoll ? "暂停实时监听" : "开启实时监听",
                                systemImage: autoPoll ? "pause.circle" : "dot.radiowaves.left.and.right"
                            )
                        }

                        Button {
                            Task { await loadOverview(isPullRefresh: true) }
                        } label: {
                            Label("刷新节点状态", systemImage: "arrow.clockwise")
                        }
                        .disabled(!sessionExists)
                    } label: {
                        Image(systemName: "ellipsis.circle")
                    }
                    .accessibilityLabel("更多节点操作")
                }
            }
        }
    }

    private var contentWithLifecycle: some View {
        mainContent
            .onAppear {
                syncSessionSelection()
                startStreaming()
                Task {
                    async let cfg: Void = loadConfig()
                    async let tp: Void = store.refreshTaskPool()
                    _ = await (cfg, tp)
                }
            }
            .onDisappear {
                streamTask?.cancel()
            }
            .onChange(of: workspaceMode) { nextMode in
                if nextMode == 0 {
                    streamTask?.cancel()
                    streamTask = nil
                    Task { await store.refreshTaskPool() }
                } else {
                    startStreaming()
                }
            }
            .onChange(of: selectedSession) { _ in
                overview = nil
                downloads = []
                sessionCfgMeta = nil
                rcloneQuota = nil
                selectedDetailTarget = nil
                selectedDownloadDetailTarget = nil
                if workspaceMode == 1 {
                    startStreaming()
                }
            }
            .onChange(of: overview?.env.rcloneConfigured) { configured in
                if configured == true, rcloneQuota == nil {
                    Task { await loadRcloneQuota(force: false) }
                }
            }
            .onChange(of: autoPoll) { enabled in
                if enabled {
                    if workspaceMode == 1 {
                        startStreaming()
                    }
                } else {
                    streamTask?.cancel()
                }
            }
            .onChange(of: scenePhase) { phase in
                if phase == .background {
                    streamTask?.cancel()
                } else if phase == .active {
                    if workspaceMode == 0 {
                        Task { await store.refreshTaskPool() }
                    } else if autoPoll {
                        startStreaming()
                    }
                }
            }
            .onChange(of: store.selectedSessionForJasna) { target in
                if let target = target, !target.isEmpty, activeSessions.contains(where: { $0.apiKey == target }) {
                    selectedSession = target
                    store.selectedSessionForJasna = nil
                    Task { await loadOverview() }
                }
            }
            .onChange(of: store.sessions) { _ in
                syncSessionSelection()
            }
            .onChange(of: store.jasnaActivationRevision) { _ in
                if workspaceMode == 1 && sessionExists {
                    Task { await loadOverview(silent: true, isPullRefresh: true) }
                }
            }
    }

    private var contentWithActionSheets: some View {
        contentWithLifecycle
            .sheet(isPresented: $showCreateDownload) {
                let fallbackDL = selectedSessionObj?.effectiveDownloadDir ?? "/content/inputs"
                JasnaCreateDownloadSheet(
                    session: selectedSession,
                    defaultDir: fallbackDL,
                    defaultConcurrency: cfgMeta?.config.downloadConcurrency ?? 2,
                    onSubmitted: { _ in
                        Task { await loadOverview(silent: true) }
                    }
                )
                .environmentObject(store)
            }
            .sheet(isPresented: $showConfigSheet) {
                let allowDriveMount = !selectedSession.hasPrefix("ssh::") && !selectedSession.hasPrefix("local::") && (selectedSessionObj?.supportsDriveMount ?? false)
                JasnaConfigSheet(
                    cfgMeta: $cfgMeta,
                    session: sessionExists ? selectedSession : nil,
                    connectUrl: selectedSessionObj?.connectUrl,
                    supportsDriveMount: allowDriveMount,
                    rcloneConfigured: overview?.env.rcloneConfigured ?? false,
                    driveMounted: overview?.env.driveMounted ?? false,
                    onConfigPersisted: { updated in
                        sessionCfgMeta = updated
                        Task {
                            await loadConfig()
                            await store.refreshTaskPool()
                        }
                    },
                    onOverviewUpdated: {
                        Task {
                            await loadOverview(silent: true, isPullRefresh: true)
                            await store.refreshTaskPool()
                        }
                    },
                    onUploadSynced: { mode, ok in
                        guard ok else { return }
                        if var ov = overview {
                            if mode == "rclone" {
                                ov.env.rcloneInstalled = true
                                ov.env.rcloneConfigured = true
                            } else if mode == "drive_mount" {
                                ov.env.driveMounted = true
                            }
                            overview = ov
                        }
                        if mode == "rclone" {
                            Task { await loadRcloneQuota(force: true) }
                        }
                    },
                    onOpenCloudFiles: {
                        store.openFileManager(session: selectedSession, source: .rclone)
                    }
                )
                .environmentObject(store)
            }
            .sheet(isPresented: $showBatchDeploySheet) {
                JasnaBatchDeploySheet(
                    cfgMeta: $cfgMeta,
                    onOpenNodeManage: { nodeKey in
                        selectedSession = nodeKey
                        store.selectedSessionForJasna = nodeKey
                        workspaceMode = 1
                        Task { await loadOverview() }
                    }
                )
                .environmentObject(store)
            }
            .sheet(isPresented: $showPreflightSheet) {
                JasnaPreflightSheet(
                    session: selectedSession,
                    nodeDisplayName: selectedSessionObj?.name ?? selectedSession,
                    onDeployRequested: {
                        Task { await deploy(update: false) }
                    },
                    onDownloadWeights: {
                        Task { await deploy(update: false, stage: "weights") }
                    }
                )
                .environmentObject(store)
            }
            .sheet(isPresented: $showKeyManagerSheet) {
                JasnaKeyManagerSheet()
                    .environmentObject(store)
            }
            .sheet(isPresented: $showActivateSheet) {
                activateLicenseSheet
            }
    }

    private var contentWithDetailAndLogSheets: some View {
        contentWithActionSheets
            .sheet(item: $selectedDetailTarget) { target in
                let liveTask = overview?.tasks.first(where: { $0.id == target.id }) ?? target.initialTask
                JasnaTaskDetailSheet(
                    session: selectedSession,
                    task: liveTask,
                    stageColor: colorForStage(liveTask.stage),
                    concurrencyFull: concurrencyFull,
                    activeTaskCount: activeTaskCount,
                    maxConcurrent: maxConcurrent,
                    isCancelling: cancellingTaskIds.contains(liveTask.id),
                    isStarting: startingTaskIds.contains(liveTask.id),
                    isResuming: resumingTaskIds.contains(liveTask.id),
                    isDeleting: deletingTaskIds.contains(liveTask.id),
                    onCancel: {
                        await cancelTask(liveTask.id)
                    },
                    onStartParallel: {
                        await startTask(liveTask.id)
                    },
                    onResume: {
                        await resumeTask(liveTask.id)
                    },
                    onRetryUpload: {
                        await retryUpload(liveTask.id)
                    },
                    onConfirm: { answer in
                        await confirmTask(liveTask.id, answer: answer)
                    },
                    onDelete: liveTask.isFinished ? {
                        await deleteTask(liveTask.id)
                    } : nil,
                    onTaskStateChanged: {
                        Task { await loadOverview(silent: true) }
                    },
                    onRefresh: {
                        await loadOverview(silent: true, isPullRefresh: true)
                    },
                    onOpenTerminalModal: { sess, tabId, title in
                        DispatchQueue.main.asyncAfter(deadline: .now() + 0.28) {
                            openTerminalModal(session: sess, tabId: tabId, title: title)
                        }
                    }
                )
                .environmentObject(store)
            }
            .sheet(item: $selectedDownloadDetailTarget) { target in
                let liveBatch = downloads.first(where: { $0.id == target.id }) ?? target.initialBatch
                JasnaDownloadDetailSheet(
                    session: selectedSession,
                    batch: liveBatch,
                    isCancelling: cancellingDownloadIds.contains(liveBatch.id),
                    isRetrying: retryingDownloadIds.contains(liveBatch.id),
                    isDeleting: deletingDownloadIds.contains(liveBatch.id),
                    onRetryFailed: {
                        await retryFailedDownload(liveBatch)
                    },
                    onCancel: {
                        await cancelDownload(liveBatch.id)
                    },
                    onDelete: {
                        await deleteDownload(liveBatch.id)
                    },
                    onStateChanged: {
                        Task { await loadOverview(silent: true) }
                    },
                    onRefresh: {
                        await loadOverview(silent: true, isPullRefresh: true)
                    },
                    onOpenTerminalModal: { sess, tabId, title in
                        DispatchQueue.main.asyncAfter(deadline: .now() + 0.28) {
                            openTerminalModal(session: sess, tabId: tabId, title: title, subtitle: "批量下载后台会话")
                        }
                    }
                )
                .environmentObject(store)
            }
            .sheet(item: $selectedLogTarget) { target in
                JasnaTaskLogsSheet(
                    session: selectedSession,
                    target: target,
                    onTaskStateChanged: {
                        Task {
                            await loadOverview(silent: true)
                            await store.refreshTaskPool()
                        }
                    }
                )
                .environmentObject(store)
            }
            .sheet(item: $publishTarget) { target in
                JasnaPublishTaskSheet(
                    cfgMeta: $cfgMeta,
                    initialSession: selectedSession,
                    initialDispatchMode: target.initialDispatchMode,
                    lockedToNode: target.lockedToNode,
                    initialCloneTask: target.cloneTask,
                    editTask: target.editTask,
                    onPublished: { published in
                        if published.count == 1, target.editTask == nil {
                            let first = published[0]
                            DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) {
                                selectedManagedTask = first
                            }
                        }
                    }
                )
                .environmentObject(store)
            }
            .sheet(item: $selectedManagedTask) { mt in
                JasnaManagedTaskDetailSheet(
                    task: mt,
                    onOpenLogs: { targetTask in
                        selectedManagedTask = nil
                        DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) {
                            selectedLogTarget = JasnaLogTarget(managedTask: targetTask)
                        }
                    },
                    onEdit: { targetTask in
                        selectedManagedTask = nil
                        DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) {
                            publishTarget = JasnaPublishSheetTarget(cloneTask: nil, editTask: targetTask)
                        }
                    },
                    onClone: { targetTask in
                        selectedManagedTask = nil
                        DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) {
                            publishTarget = JasnaPublishSheetTarget(cloneTask: targetTask, editTask: nil)
                        }
                    },
                    onOpenTerminalModal: { sess, tabId, title in
                        DispatchQueue.main.asyncAfter(deadline: .now() + 0.28) {
                            openTerminalModal(session: sess, tabId: tabId, title: title)
                        }
                    }
                )
                .environmentObject(store)
            }
            .sheet(item: $terminalModalTarget) { target in
                TerminalModalSheet(
                    target: target,
                    onConnected: {
                        Task { await loadOverview(silent: true) }
                    },
                    onOpenInFullTab: { sess, tabId, title in
                        DispatchQueue.main.asyncAfter(deadline: .now() + 0.25) {
                            store.openTerminal(session: sess, tabId: tabId, title: title)
                        }
                    }
                )
                .environmentObject(store)
            }
            .sheet(item: $diskFileModalTarget) { target in
                NavigationStack {
                    FileManagerView(
                        initialSession: selectedSession,
                        initialSource: target.source,
                        defaultPath: target.source == .local ? target.path : nil,
                        initialRclonePath: target.source == .rclone ? target.path : "",
                        modalTitle: target.title,
                        onCloseModal: { diskFileModalTarget = nil }
                    )
                    .environmentObject(store)
                }
            }
    }

    private var contentWithTaskDialogs: some View {
        contentWithDetailAndLogSheets
            .confirmationDialog(
                "确认更新 Jasna 版本？",
                isPresented: $confirmUpdate,
                titleVisibility: .visible
            ) {
                Button("立即更新") {
                    Task { await deploy(update: true) }
                }
                Button("取消", role: .cancel) {}
            } message: {
                Text("将先检查当前设备已安装的 Jasna 版本并与 GitHub 版本比对，若版本相同将直接跳过，不会清除已有在线激活凭证。")
            }
            .confirmationDialog(
                taskPendingCancel?.isWaiting == true ? "确认取消等待任务？" : "确认停止该视频任务？",
                isPresented: Binding(
                    get: { taskPendingCancel != nil },
                    set: { if !$0 { taskPendingCancel = nil } }
                ),
                titleVisibility: .visible,
                presenting: taskPendingCancel
            ) { task in
                Button(task.isWaiting ? "确认取消等待" : "确认停止任务", role: .destructive) {
                    taskPendingCancel = nil
                    Task { await cancelTask(task.id) }
                }
                Button("关闭", role: .cancel) {
                    taskPendingCancel = nil
                }
            } message: { task in
                let label = task.modelLabel.isEmpty ? task.model : task.modelLabel
                if task.isWaiting {
                    Text("\(label) (\(task.id)) 尚在等待队列中，未启动也未占用并发槽位。")
                } else {
                    Text("将优雅中断 \(label) (\(task.id))，工作目录与 .jasna-resume 断点缓存会保留，停止后可随时点击「断点续传」原地恢复。")
                }
            }
            .confirmationDialog(
                "确认删除该条推理记录？",
                isPresented: Binding(
                    get: { taskPendingDelete != nil },
                    set: { if !$0 { taskPendingDelete = nil } }
                ),
                titleVisibility: .visible,
                presenting: taskPendingDelete
            ) { task in
                Button("确认删除记录", role: .destructive) {
                    taskPendingDelete = nil
                    Task { await deleteTask(task.id) }
                }
                Button("取消", role: .cancel) {
                    taskPendingDelete = nil
                }
            } message: { task in
                let label = task.modelLabel.isEmpty ? task.model : task.modelLabel
                Text("仅删除 \(label) (\(task.id)) 的历史记录与远端状态日志，不会删除磁盘或 Google Drive 上已生成的视频文件。")
            }
    }

    private var contentWithDownloadDialogs: some View {
        contentWithTaskDialogs
            .confirmationDialog(
                "确认停止该批量下载？",
                isPresented: Binding(
                    get: { downloadPendingCancel != nil },
                    set: { if !$0 { downloadPendingCancel = nil } }
                ),
                titleVisibility: .visible,
                presenting: downloadPendingCancel
            ) { batch in
                Button("确认停止下载", role: .destructive) {
                    downloadPendingCancel = nil
                    Task { await cancelDownload(batch.id) }
                }
                Button("取消", role: .cancel) {
                    downloadPendingCancel = nil
                }
            } message: { batch in
                Text("停止 \(batch.id) 后，已完成的视频与 .part 临时文件将保留，后续可点击「重试失败」继续断点下载。")
            }
            .confirmationDialog(
                "确认删除该条下载记录？",
                isPresented: Binding(
                    get: { downloadPendingDelete != nil },
                    set: { if !$0 { downloadPendingDelete = nil } }
                ),
                titleVisibility: .visible,
                presenting: downloadPendingDelete
            ) { batch in
                Button("确认删除记录", role: .destructive) {
                    downloadPendingDelete = nil
                    Task { await deleteDownload(batch.id) }
                }
                Button("取消", role: .cancel) {
                    downloadPendingDelete = nil
                }
            } message: { batch in
                Text("仅删除 \(batch.id) 的下载记录与日志，不会删除 \(batch.targetDir) 中已下载的视频文件。")
            }
            .confirmationDialog(
                "确认关闭并结束终端会话？",
                isPresented: Binding(
                    get: { tmuxPendingClose != nil },
                    set: { if !$0 { tmuxPendingClose = nil } }
                ),
                titleVisibility: .visible,
                presenting: tmuxPendingClose
            ) { ts in
                Button("确认关闭会话 \(ts.tabId)", role: .destructive) {
                    tmuxPendingClose = nil
                    Task { await killTmuxSession(ts) }
                }
                Button("取消", role: .cancel) {
                    tmuxPendingClose = nil
                }
            } message: { ts in
                Text("将直接终止远端 tmux 会话 \(ts.tabId) 及其内部正在运行的进程，此操作不可恢复。")
            }
    }

    private var devicePickerMenu: some View {
        NodePickerMenu(
            sessions: activeSessions,
            allSessions: store.sessions,
            selection: $selectedSession,
            capability: .all,
            emptyPlaceholder: "节点"
        ) { _ in
            store.selectedSessionForJasna = nil
            Task { await loadOverview() }
        }
    }

    @ViewBuilder
    private var deviceAndEnvSection: some View {
        SectionHeaderRow(title: "运行环境与 GPU") {
            if sessionExists && overview == nil {
                ActionPillButton(
                    title: "环境预检",
                    icon: "checkmark.shield",
                    tint: .teal,
                    variant: .tinted,
                    size: .compact
                ) {
                    showPreflightSheet = true
                }
            }
        }

        if let ov = overview {
            JasnaEnvCardView(
                overview: ov,
                activeTaskCount: activeTaskCount,
                waitingTaskCount: waitingTaskCount,
                maxConcurrent: maxConcurrent,
                deploying: deploying,
                onDeploy: { Task { await deploy(update: false) } },
                onUpdate: { confirmUpdate = true },
                onActivate: {
                    let hasManagerKey = (store.jasnaKeys?.keys ?? []).contains { $0.enabled && $0.freeDeviceSlots > 0 }
                    activateUseManager = hasManagerKey
                    selectedActivateKeyId = "auto"
                    inlineLicenseCode = ""
                    saveManualToManager = true
                    manualKeyName = ""
                    manualKeyMaxSlots = 3
                    showActivateSheet = true
                },
                onOpenDeployLogs: { deploy in
                    selectedLogTarget = JasnaLogTarget(deploy: deploy)
                },
                onConfirmDeploy: { ans in
                    Task { await confirmTask("deploy", answer: ans) }
                },
                isLoadingOverview: loading,
                activating: isActivatingCurrentNode,
                upgradingWorker: upgradingWorker,
                onUpgradeWorker: { Task { await upgradeWorker() } },
                onConfigureDrive: { showConfigSheet = true },
                onPreflight: { showPreflightSheet = true },
                nodeProvider: selectedSessionObj?.effectiveProvider ?? "colab",
                effectiveUploadMode: sessionCfgMeta?.session == selectedSession ? sessionCfgMeta?.effective.uploadMode : cfgMeta?.config.uploadMode,
                effectiveOutputDir: (sessionCfgMeta?.session == selectedSession ? sessionCfgMeta?.effective.outputDir : nil) ?? selectedSessionObj?.outputDir,
                hasRuntimeLimit: selectedSessionObj?.hasRuntimeLimit ?? false,
                sessionCreatedAt: (selectedSessionObj?.hasRuntimeLimit ?? false) ? selectedSessionObj?.createdAt : nil,
                sessionMaxRuntimeHours: resolvedSessionMaxRuntimeHours,
                rcloneQuota: (rcloneQuota?.hasQuota == true ? rcloneQuota : nil) ?? overview?.env.rcloneQuota,
                onOpenCloudFiles: { store.openFileManager(session: selectedSession, source: .rclone) },
                onOpenDiskFiles: { target in
                    diskFileModalTarget = target
                },
                onRetryDeployStage: { stage in
                    Task { await deploy(update: false, stage: stage) }
                },
                dispatchDisabled: currentNodeDispatchDisabled,
                togglingDispatch: togglingDispatch,
                onToggleDispatch: {
                    Task { await toggleCurrentNodeDispatch() }
                },
                cancellingDeploy: cancellingDeploy,
                onCancelDeploy: {
                    Task { await cancelDeploy() }
                },
                managedKeys: store.jasnaKeys?.keys ?? [],
                onDeactivateKey: { keyId in
                    Task {
                        do {
                            let res = try await store.api.deactivateNodeJasnaKey(session: selectedSession, keyId: keyId)
                            if let snap = res.snapshot { store.jasnaKeys = snap }
                            await loadOverview(silent: true)
                            store.showToast(.info, title: "已解绑节点 Key")
                        } catch {
                            store.showToast(.error, title: "解绑失败", detail: error.localizedDescription)
                        }
                    }
                }
            )
        } else if loading {
            HStack(spacing: 10) {
                ProgressView()
                Text("正在探测 Jasna 环境...")
                    .font(.subheadline)
                    .foregroundColor(.secondary)
                Spacer()
            }
            .appCard(padding: 16)
        } else {
            HStack(spacing: 10) {
                Image(systemName: "waveform.path.ecg")
                    .foregroundColor(.secondary)
                Text("下拉刷新或切换设备以加载 Jasna 状态")
                    .font(.subheadline)
                    .foregroundColor(.secondary)
                Spacer()
            }
            .appCard(padding: 16)
        }
    }

    @ViewBuilder
    private var activeAndWaitingTasksSection: some View {
        if !activeTasks.isEmpty {
            SectionHeaderRow(title: "运行中任务", count: activeTasks.count)
            ForEach(activeTasks) { task in
                taskCard(task, showInferenceTag: false)
            }
        }

        if !waitingTasks.isEmpty {
            SectionHeaderRow(title: "等待队列", count: waitingTasks.count)
            ForEach(waitingTasks) { task in
                taskCard(task, showInferenceTag: false)
            }
        }

        if !nodePendingPoolTasks.isEmpty {
            SectionHeaderRow(title: "本节点待派发队列", count: nodePendingPoolTasks.count)
            ForEach(nodePendingPoolTasks) { mt in
                Button {
                    selectedManagedTask = mt
                } label: {
                    VStack(alignment: .leading, spacing: 6) {
                        HStack(spacing: 8) {
                            Text(mt.title.isEmpty ? mt.id : mt.title)
                                .font(.subheadline.weight(.semibold))
                                .foregroundColor(.primary)
                                .lineLimit(1)
                            Spacer()
                            StatusBadge(
                                text: mt.state.label,
                                color: mt.state == .paused ? .secondary : .orange
                            )
                        }
                        HStack(spacing: 6) {
                            Text(mt.spec.mode == "trial" ? "试用测速" : "正式修复")
                            Text("·")
                            Text(mt.spec.model)
                            Text("·")
                            Text(".\(mt.spec.outputFormat)")
                            if !mt.dispatch.targetGPU.isEmpty {
                                Text("·")
                                Text("GPU #\(mt.dispatch.targetGPU)")
                            }
                        }
                        .font(.caption2.monospaced())
                        .foregroundColor(.secondary)
                        if let reason = mt.waitReason, !reason.isEmpty {
                            Text(reason)
                                .font(.caption2)
                                .foregroundColor(.orange)
                                .lineLimit(2)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .appCard(padding: 12)
                }
                .buttonStyle(.plain)
            }
        }

        if activeTasks.isEmpty && waitingTasks.isEmpty && nodePendingPoolTasks.isEmpty, let ov = overview {
            if !ov.env.jasnaInstalled {
                SectionHeaderRow(title: "当前推理任务", count: 0)
                VStack(alignment: .leading, spacing: 12) {
                    HStack(alignment: .top, spacing: 10) {
                        let isDep = ov.deploy?.stage == "deploying" || ov.deploy?.stage == "queued"
                        Image(systemName: isDep ? "arrow.down.circle.fill" : "info.circle.fill")
                            .font(.subheadline)
                            .foregroundColor(isDep ? .accentColor : .orange)
                        Text(
                            isDep
                                ? "Jasna LTX 正在后台部署中，可提前新建任务暂存在本节点队列，部署激活完成后自动启动。"
                                : "当前节点尚未部署 Jasna LTX，可提前新建视频任务暂存在本节点队列；在上方环境卡片完成一键部署与在线激活后将自动开始执行。"
                        )
                        .font(.caption)
                        .foregroundColor(.secondary)
                    }
                    ActionPillButton(
                        title: "新建视频任务",
                        icon: "plus",
                        tint: .accentColor,
                        variant: .primary,
                        size: .compact
                    ) {
                        publishTarget = JasnaPublishSheetTarget(
                            cloneTask: nil,
                            editTask: nil,
                            initialDispatchMode: .pinned,
                            lockedToNode: true
                        )
                    }
                }
                .appCard(padding: 14)
            } else {
                SectionHeaderRow(title: "当前推理任务", count: 0)
                VStack(alignment: .center, spacing: 12) {
                    Text("当前暂无运行中或排队中的推理任务")
                        .font(.subheadline.weight(.medium))
                        .foregroundColor(.secondary)
                        .multilineTextAlignment(.center)
                    ActionPillButton(
                        title: "新建视频任务",
                        icon: "plus",
                        tint: .accentColor,
                        variant: .primary,
                        size: .compact
                    ) {
                        publishTarget = JasnaPublishSheetTarget(
                            cloneTask: nil,
                            editTask: nil,
                            initialDispatchMode: .pinned,
                            lockedToNode: true
                        )
                    }
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 6)
                .appCard(padding: 16)
            }
        }
    }

    private var historyEmptyMessage: String {
        switch historyFilter {
        case .all:
            return "当前设备暂无历史推理或下载记录"
        case .inference:
            return "当前设备暂无历史推理记录"
        case .download:
            return "当前设备暂无下载任务记录"
        }
    }

    @ViewBuilder
    private var historyAndDownloadsBody: some View {
        if filteredHistory.isEmpty {
            HStack(spacing: 10) {
                Image(systemName: "clock.arrow.circlepath")
                    .foregroundColor(.secondary)
                Text(historyEmptyMessage)
                    .font(.subheadline)
                    .foregroundColor(.secondary)
                Spacer()
            }
            .appCard(padding: 16)
            .padding(.horizontal, 16)
            .padding(.bottom, 10)
        } else {
            ForEach(filteredHistory) { entry in
                Group {
                    switch entry {
                    case .inference(let task):
                        taskCard(task, showInferenceTag: true)
                    case .download(let batch):
                        JasnaDownloadCardView(
                            batch: batch,
                            isCancelling: cancellingDownloadIds.contains(batch.id),
                            isRetrying: retryingDownloadIds.contains(batch.id),
                            isDeleting: deletingDownloadIds.contains(batch.id),
                            onOpenDetail: {
                                selectedDownloadDetailTarget = JasnaDownloadDetailTarget(id: batch.id, initialBatch: batch)
                            },
                            onOpenLogs: {
                                selectedLogTarget = JasnaLogTarget(download: batch)
                            },
                            onOpenTerminal: {
                                openTerminalModal(
                                    session: selectedSession,
                                    tabId: batch.tabId,
                                    title: "下载-\(batch.id.suffix(4))",
                                    subtitle: "批量下载后台会话"
                                )
                            },
                            onRetryFailed: {
                                Task { await retryFailedDownload(batch) }
                            },
                            onCancel: {
                                downloadPendingCancel = batch
                            },
                            onDelete: {
                                downloadPendingDelete = batch
                            }
                        )
                    }
                }
                .padding(.horizontal, 16)
                .padding(.bottom, 10)
            }
        }
    }

    @ViewBuilder
    private var tmuxSessionsSection: some View {
        if let ov = overview {
            VStack(alignment: .leading, spacing: 10) {
                HStack(spacing: 8) {
                    Button {
                        withAnimation(.easeInOut(duration: 0.2)) {
                            tmuxExpanded.toggle()
                        }
                    } label: {
                        HStack(spacing: 6) {
                            Image(systemName: tmuxExpanded ? "chevron.down" : "chevron.right")
                                .font(.caption2.weight(.semibold))
                                .foregroundColor(.secondary)
                            Text("设备并行后台会话 (tmux / \(ov.tmuxSessions.count))")
                                .font(.subheadline.weight(.semibold))
                                .foregroundColor(.primary)
                                .lineLimit(1)
                        }
                    }
                    .buttonStyle(.plain)

                    Spacer(minLength: 4)

                    ActionPillButton(
                        title: "新建终端",
                        icon: "plus",
                        tint: .green,
                        variant: .tinted,
                        size: .compact
                    ) {
                        tmuxExpanded = true
                        openTerminalModal(
                            session: selectedSession,
                            tabId: nextInteractiveTabId,
                            title: nextInteractiveTabId,
                            subtitle: selectedSessionObj?.name
                        )
                    }
                    .disabled(!sessionExists)
                }

                if tmuxExpanded {
                    if ov.tmuxSessions.isEmpty {
                        Text("当前设备没有运行中的 cw_* 持久化 tmux 会话，可点击右上角「新建终端」开启")
                            .font(.caption)
                            .foregroundColor(.secondary)
                            .padding(.vertical, 6)
                    } else {
                        ForEach(ov.tmuxSessions) { ts in
                            let matchedTask = ts.isJasna ? ov.tasks.first(where: { $0.tabId == ts.tabId }) : nil
                            let matchedDownload = !ts.isJasna ? downloads.first(where: { $0.tabId == ts.tabId }) : nil
                            VStack(alignment: .leading, spacing: 8) {
                                HStack(spacing: 8) {
                                    Text(ts.tabId)
                                        .font(.caption.monospaced().weight(.semibold))
                                        .lineLimit(1)

                                    if let task = matchedTask {
                                        StatusBadge(
                                            text: "\(task.stage) \(JasnaHelpers.formatPct(task.progress))",
                                            color: colorForStage(task.stage),
                                            compact: true
                                        )
                                    } else if let dl = matchedDownload {
                                        StatusBadge(
                                            text: "下载 \(JasnaHelpers.formatPct(dl.progress))",
                                            color: .blue,
                                            compact: true
                                        )
                                    }

                                    Spacer(minLength: 4)

                                    ActionPillButton(
                                        title: "终端",
                                        icon: "terminal",
                                        tint: .green,
                                        variant: .tinted,
                                        size: .compact
                                    ) {
                                        let title = matchedTask.map { "Jasna-\($0.id.suffix(4))" }
                                            ?? matchedDownload.map { "下载-\($0.id.suffix(4))" }
                                            ?? ts.tabId
                                        openTerminalModal(session: selectedSession, tabId: ts.tabId, title: title)
                                    }

                                    let isClosing = killingTmuxTabIds.contains(ts.tabId)
                                        || (matchedTask.map { cancellingTaskIds.contains($0.id) } ?? false)
                                        || (matchedDownload.map { cancellingDownloadIds.contains($0.id) } ?? false)
                                    Button {
                                        if let task = matchedTask {
                                            taskPendingCancel = task
                                        } else if let dl = matchedDownload {
                                            downloadPendingCancel = dl
                                        } else {
                                            tmuxPendingClose = ts
                                        }
                                    } label: {
                                        Group {
                                            if isClosing {
                                                ProgressView()
                                                    .controlSize(.mini)
                                            } else {
                                                Image(systemName: "xmark")
                                                    .font(.system(size: 11, weight: .bold))
                                            }
                                        }
                                        .foregroundColor(.red)
                                        .frame(width: 28, height: 28)
                                        .background(Color.red.opacity(colorScheme == .dark ? 0.22 : 0.12))
                                        .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                                    }
                                    .buttonStyle(.plain)
                                    .disabled(isClosing)
                                    .accessibilityLabel("关闭终端会话 \(ts.tabId)")
                                }

                                if matchedTask == nil && matchedDownload == nil, let lines = ts.lastLines, !lines.isEmpty {
                                    Text(lines)
                                        .font(.caption2.monospaced())
                                        .foregroundColor(.secondary)
                                        .lineLimit(2)
                                        .padding(8)
                                        .frame(maxWidth: .infinity, alignment: .leading)
                                        .background(AppTheme.insetBackground)
                                        .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                                }
                            }
                            .padding(10)
                            .background(AppTheme.insetBackground.opacity(0.6))
                            .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                        }
                    }
                }
            }
            .appCard(padding: 12)
        }
    }

    private func taskCard(_ task: JasnaTaskStatus, showInferenceTag: Bool) -> some View {
        JasnaTaskCardView(
            task: task,
            stageColor: colorForStage(task.stage),
            concurrencyFull: concurrencyFull,
            isCancelling: cancellingTaskIds.contains(task.id),
            isStarting: startingTaskIds.contains(task.id),
            isResuming: resumingTaskIds.contains(task.id),
            showInferenceTag: showInferenceTag,
            isDeleting: deletingTaskIds.contains(task.id),
            colabCreatedAt: (selectedSessionObj?.hasRuntimeLimit ?? false) ? selectedSessionObj?.createdAt : nil,
            colabMaxRuntimeHours: resolvedSessionMaxRuntimeHours,
            onOpenDetail: {
                if let matched = (store.taskPool?.tasks ?? []).first(where: { mt in
                    if let poolId = task.poolTaskId, !poolId.isEmpty, mt.id == poolId {
                        return true
                    }
                    return mt.remoteTaskId == task.id && (mt.assignedNode.isEmpty || mt.assignedNode == selectedSession)
                }) {
                    selectedManagedTask = matched
                } else {
                    selectedDetailTarget = JasnaTaskDetailTarget(id: task.id, initialTask: task)
                }
            },
            onOpenLogs: {
                selectedLogTarget = JasnaLogTarget(task: task)
            },
            onCancel: {
                taskPendingCancel = task
            },
            onStartParallel: {
                Task { await startTask(task.id) }
            },
            onResume: {
                Task { await resumeTask(task.id) }
            },
            onRetryUpload: {
                Task { await retryUpload(task.id) }
            },
            onConfirm: { answer in
                Task { await confirmTask(task.id, answer: answer) }
            },
            onDelete: task.isFinished ? {
                taskPendingDelete = task
            } : nil
        )
    }

    private var activateLicenseSheet: some View {
        let enabledKeys = (store.jasnaKeys?.keys ?? []).filter(\.enabled)
        return NavigationStack {
            Form {
                Section {
                    Picker("激活方式", selection: $activateUseManager) {
                        Text("从 Key 管理器选择").tag(true)
                        Text("手动输入激活码").tag(false)
                    }
                    .pickerStyle(.segmented)
                }

                if activateUseManager {
                    Section {
                        if enabledKeys.isEmpty {
                            VStack(alignment: .leading, spacing: 8) {
                                Text("Key 管理器中暂无可用 Key")
                                    .font(.caption)
                                    .foregroundColor(.secondary)
                                Button("打开 Key 管理器添加") {
                                    showActivateSheet = false
                                    showKeyManagerSheet = true
                                }
                            }
                        } else {
                            Picker("选择 Key", selection: $selectedActivateKeyId) {
                                Text("智能自动分配最优 Key (auto)").tag("auto")
                                ForEach(enabledKeys) { key in
                                    let maxSlots = max(0, key.maxSlots)
                                    let extNote = key.externalUsedSlots > 0 ? " · 外部已占\(key.externalUsedSlots)" : ""
                                    Text("\(key.name) (\(key.maskedCode) · 进程 \(key.activeProcesses)/\(maxSlots) · 设备 \(key.activeDevices)/\(maxSlots)\(extNote))")
                                        .tag(key.id)
                                }
                            }
                        }
                    } header: {
                        Text("托管 Key 池")
                    } footer: {
                        Text("每个 Key 最多同时绑定 3 台独立设备或运行 3 个进程。")
                    }
                } else {
                    Section {
                        SecureField("输入 Jasna 激活码 (--online)", text: $inlineLicenseCode)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                        Toggle("同时保存到 Key 管理器", isOn: $saveManualToManager)
                        if saveManualToManager {
                            TextField("Key 别名（可选）", text: $manualKeyName)
                            Picker("剩余可用次数", selection: $manualKeyMaxSlots) {
                                Text("3 次可用 (全新)").tag(3)
                                Text("2 次可用 (外部已用 1 次)").tag(2)
                                Text("1 次可用 (外部已用 2 次)").tag(1)
                            }
                        }
                    } header: {
                        Text("在线激活")
                    } footer: {
                        Text("若不保存到 Key 管理器，激活码仅用于本次远端 --online 校验，提交后立即清除。")
                    }
                }
            }
            .navigationTitle("在线激活 Jasna")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") {
                        inlineLicenseCode = ""
                        manualKeyName = ""
                        showActivateSheet = false
                    }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("激活") {
                        let targetSession = selectedSession
                        let targetName = selectedSessionObj?.name ?? selectedSession
                        guard sessionExists else { return }
                        if activateUseManager {
                            let kid = selectedActivateKeyId.trimmingCharacters(in: .whitespacesAndNewlines)
                            showActivateSheet = false
                            store.startJasnaOnlineActivation(
                                session: targetSession,
                                sessionName: targetName,
                                request: JasnaActivateRequest(
                                    keyId: kid.isEmpty ? "auto" : kid,
                                    licenseCode: nil,
                                    saveToManager: nil,
                                    keyName: nil
                                )
                            )
                        } else {
                            let code = inlineLicenseCode.trimmingCharacters(in: .whitespacesAndNewlines)
                            let keyName = manualKeyName.trimmingCharacters(in: .whitespacesAndNewlines)
                            let save = saveManualToManager
                            let maxSlots = manualKeyMaxSlots
                            guard !code.isEmpty else { return }
                            inlineLicenseCode = ""
                            manualKeyName = ""
                            manualKeyMaxSlots = 3
                            showActivateSheet = false
                            store.startJasnaOnlineActivation(
                                session: targetSession,
                                sessionName: targetName,
                                request: JasnaActivateRequest(
                                    keyId: nil,
                                    licenseCode: code,
                                    saveToManager: save,
                                    keyName: (save && !keyName.isEmpty) ? keyName : nil,
                                    keyMaxSlots: save ? maxSlots : nil
                                )
                            )
                        }
                    }
                    .disabled(
                        isActivatingCurrentNode ||
                        (activateUseManager
                            ? enabledKeys.isEmpty
                            : inlineLicenseCode.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    )
                }
            }
        }
        .presentationDetents([.medium, .large])
    }

    private func colorForStage(_ stage: String) -> Color {
        switch stage {
        case "waiting": return .orange
        case "queued", "downloading", "scanning": return .blue
        case "activating": return .orange
        case "encoding": return .purple
        case "denoising", "processing": return .green
        case "upscaling": return .pink
        case "exporting": return .cyan
        case "uploading": return .indigo
        case "succeeded": return .green
        case "failed": return .red
        default: return .secondary
        }
    }

    private func syncSessionSelection() {
        if let target = store.selectedSessionForJasna, activeSessions.contains(where: { $0.apiKey == target }) {
            selectedSession = target
            inlineLicenseCode = ""
            store.selectedSessionForJasna = nil
            Task { await loadOverview() }
            return
        }
        if !sessionExists, let first = activeSessions.first {
            selectedSession = first.apiKey
            inlineLicenseCode = ""
            Task { await loadOverview() }
        }
    }

    private func startStreaming() {
        streamTask?.cancel()
        streamTask = nil
        let targetSession = selectedSession
        guard workspaceMode == 1 && autoPoll && sessionExists && !targetSession.isEmpty else {
            if cfgMeta == nil {
                streamTask = Task { await loadConfig() }
            }
            return
        }

        streamTask = Task {
            await loadConfig()
            await loadSessionConfig()
            await loadOverview(silent: overview != nil)
            var retryDelaySec: UInt64 = 1
            var consecutiveFailures = 0

            while !Task.isCancelled {
                guard workspaceMode == 1 && autoPoll && sessionExists && selectedSession == targetSession else { break }
                do {
                    let req = try store.api.jasnaStreamRequest(session: targetSession)
                    for try await evt in SSEClient.streamJasna(request: req) {
                        if Task.isCancelled { return }
                        consecutiveFailures = 0
                        retryDelaySec = 1
                        switch evt {
                        case .overview(let ov):
                            if overview?.hasSameContent(as: ov) != true {
                                overview = ov
                            }
                            if loading {
                                loading = false
                            }
                        case .downloads(let dls):
                            if downloads != dls {
                                downloads = dls
                            }
                        case .mode, .error:
                            break
                        }
                    }
                } catch {
                    if Task.isCancelled { return }
                }

                consecutiveFailures += 1
                if consecutiveFailures >= 2 {
                    await loadOverview(silent: true)
                }
                try? await Task.sleep(nanoseconds: retryDelaySec * 1_000_000_000)
                retryDelaySec = min(8, retryDelaySec * 2)
            }
        }
    }

    private func loadConfig() async {
        if let cfg = try? await store.api.getJasnaConfig() {
            cfgMeta = cfg
        }
    }

    private func loadSessionConfig() async {
        guard sessionExists, !selectedSession.isEmpty else {
            sessionCfgMeta = nil
            return
        }
        let target = selectedSession
        if let res = try? await store.api.getSessionJasnaConfig(session: target),
           selectedSession == target {
            sessionCfgMeta = res
        }
    }

    private func loadRcloneQuota(force: Bool = false) async {
        guard sessionExists else {
            rcloneQuota = nil
            return
        }
        let targetSession = selectedSession
        if let q = try? await store.api.jasnaRcloneAbout(session: targetSession, force: force),
           selectedSession == targetSession {
            rcloneQuota = q
        }
    }

    private func loadOverview(silent: Bool = false, isPullRefresh: Bool = false) async {
        guard sessionExists else { return }
        let shouldShowLoading = !silent && !isPullRefresh && overview == nil
        if shouldShowLoading { loading = true }
        defer { if shouldShowLoading { loading = false } }
        let targetSession = selectedSession
        async let ovTask: JasnaOverview = store.api.jasnaOverview(session: targetSession, force: isPullRefresh)
        async let dlTask: [DownloadBatchStatus]? = try? store.api.listDownloads(session: targetSession, force: isPullRefresh)
        async let scTask: SessionJasnaConfigResponse? = try? store.api.getSessionJasnaConfig(session: targetSession)
        do {
            let (ov, dl, sc) = try await (ovTask, dlTask, scTask)
            if overview?.hasSameContent(as: ov) != true {
                overview = ov
            }
            if let dl = dl, downloads != dl {
                downloads = dl
            }
            if let sc = sc, selectedSession == targetSession {
                sessionCfgMeta = sc
            }
        } catch {
            if error.isRequestCancellation { return }
            if !silent {
                store.showToast(.error, title: "探测 Jasna 状态失败", detail: error.localizedDescription)
            }
        }
    }

    private func deploy(update: Bool, stage: String? = nil) async {
        guard sessionExists else { return }
        deploying = true
        defer { deploying = false }
        do {
            let deployStatus = try await store.api.jasnaDeploy(session: selectedSession, update: update, stage: stage)
            if deployStatus.stage == "succeeded" {
                let title = (deployStatus.step?.isEmpty == false) ? deployStatus.step! : "Jasna 已是最新版本"
                store.showToast(.success, title: title, detail: deployStatus.progressText)
            } else {
                let title: String
                switch stage {
                case "weights":
                    title = "已启动 LTX 模型权重预下载"
                case "rclone":
                    title = "已启动 rclone 组件配置"
                case "runtime":
                    title = "已启动 Jasna 运行时重试"
                case "resume":
                    title = "已从失败阶段继续部署"
                default:
                    title = update ? "已启动 Jasna 更新" : "已启动 Jasna 部署"
                }
                store.showToast(.info, title: title)
            }
            await loadOverview()
        } catch {
            store.showToast(.error, title: "部署失败", detail: error.localizedDescription)
        }
    }

    private func cancelDeploy() async {
        guard sessionExists, !cancellingDeploy else { return }
        cancellingDeploy = true
        defer { cancellingDeploy = false }
        do {
            let res = try await store.api.jasnaCancelDeploy(session: selectedSession)
            if res.remoteReached {
                store.showToast(.success, title: "已终止 Jasna 部署", detail: "已停止远端部署进程，可从中断阶段继续或重新部署")
            } else {
                store.showToast(.warning, title: "已强制重置本地部署状态", detail: "远端节点当前离线或网络断开，恢复连接后可重新部署")
            }
            await loadOverview(silent: true, isPullRefresh: true)
            await store.refreshTaskPool()
        } catch {
            store.showToast(.error, title: "停止部署失败", detail: error.localizedDescription)
        }
    }

    private func upgradeWorker() async {
        guard sessionExists else { return }
        upgradingWorker = true
        defer { upgradingWorker = false }
        do {
            let res = try await store.api.jasnaUpgradeWorker(session: selectedSession)
            store.showToast(.success, title: "远端 Worker 已更新", detail: res.message.isEmpty ? "Worker v\(res.workerVersion)" : res.message)
            await loadOverview(silent: true, isPullRefresh: true)
        } catch {
            store.showToast(.error, title: "升级 Worker 失败", detail: error.localizedDescription)
        }
    }

    private func toggleCurrentNodeDispatch() async {
        guard sessionExists, !togglingDispatch else { return }
        let nextDisabled = !currentNodeDispatchDisabled
        togglingDispatch = true
        defer { togglingDispatch = false }
        do {
            let resp = try await store.api.setJasnaNodeDispatchState(nodeKey: selectedSession, disabled: nextDisabled)
            if let snap = resp.snapshot {
                store.taskPool = snap
            } else {
                await store.refreshTaskPool()
            }
            let label = selectedSessionObj?.name ?? selectedSession
            store.showToast(
                .success,
                title: nextDisabled ? "已停用节点「\(label)」" : "已启用节点「\(label)」",
                detail: nextDisabled ? "已停止向该节点下发新任务，运行中任务不受影响" : "已恢复向该节点下发新任务"
            )
        } catch {
            store.showToast(.error, title: nextDisabled ? "停用节点失败" : "启用节点失败", detail: error.localizedDescription)
        }
    }

    private func confirmTask(_ taskId: String, answer: String) async {
        do {
            try await store.api.jasnaConfirmTask(session: selectedSession, taskId: taskId, answer: answer)
            store.showToast(.success, title: "已发送确认响应 (\(answer.uppercased()))")
            await loadOverview(silent: true)
        } catch {
            store.showToast(.error, title: "发送确认失败", detail: error.localizedDescription)
        }
    }

    private func cancelTask(_ taskId: String) async {
        cancellingTaskIds.insert(taskId)
        defer { cancellingTaskIds.remove(taskId) }
        do {
            try await store.api.jasnaCancelTask(session: selectedSession, taskId: taskId)
            store.showToast(.info, title: "已停止任务", detail: "工作目录与断点缓存已保留，可随时点击「断点续传」恢复")
            await loadOverview(silent: true)
        } catch {
            store.showToast(.error, title: "停止任务失败", detail: error.localizedDescription)
        }
    }

    private func killTmuxSession(_ ts: JasnaTmuxSession) async {
        guard sessionExists, !selectedSession.isEmpty else { return }
        killingTmuxTabIds.insert(ts.tabId)
        defer { killingTmuxTabIds.remove(ts.tabId) }
        do {
            try await store.api.jasnaKillTmuxSession(session: selectedSession, tabId: ts.tabId)
            if terminalModalTarget?.session == selectedSession && terminalModalTarget?.tabId == ts.tabId {
                terminalModalTarget = nil
            }
            store.showToast(.success, title: "已关闭终端会话 \(ts.tabId)")
            await loadOverview(silent: true, isPullRefresh: true)
        } catch {
            store.showToast(.error, title: "关闭终端会话失败", detail: error.localizedDescription)
        }
    }

    private func retryUpload(_ taskId: String) async {
        do {
            try await store.api.jasnaRetryUpload(session: selectedSession, taskId: taskId)
            store.showToast(.info, title: "已重新触发 Google Drive 上传")
            await loadOverview(silent: true)
        } catch {
            store.showToast(.error, title: "重试上传失败", detail: error.localizedDescription)
        }
    }

    private func startTask(_ taskId: String) async {
        startingTaskIds.insert(taskId)
        defer { startingTaskIds.remove(taskId) }
        do {
            _ = try await store.api.jasnaStartTask(session: selectedSession, taskId: taskId)
            store.showToast(.success, title: "已并行启动任务")
            await loadOverview(silent: true)
        } catch {
            store.showToast(.error, title: "并行启动失败", detail: error.localizedDescription)
        }
    }

    private func resumeTask(_ taskId: String) async {
        resumingTaskIds.insert(taskId)
        defer { resumingTaskIds.remove(taskId) }
        do {
            let resumed = try await store.api.jasnaResumeTask(session: selectedSession, taskId: taskId)
            if resumed.isWaiting {
                store.showToast(.info, title: "断点续传已加入等待队列", detail: "前序任务完成后自动恢复，也可手动点击「并行执行」")
            } else {
                store.showToast(.success, title: "已从断点恢复任务")
            }
            await loadOverview(silent: true)
        } catch {
            store.showToast(.error, title: "断点续传失败", detail: error.localizedDescription)
        }
    }

    @discardableResult
    private func deleteTask(_ taskId: String) async -> Bool {
        deletingTaskIds.insert(taskId)
        defer { deletingTaskIds.remove(taskId) }
        do {
            try await store.api.jasnaDeleteTask(session: selectedSession, taskId: taskId)
            if selectedDetailTarget?.id == taskId {
                selectedDetailTarget = nil
            }
            store.showToast(.info, title: "已删除推理记录", detail: "已生成的视频文件未受影响")
            await loadOverview(silent: true)
            return true
        } catch {
            store.showToast(.error, title: "删除推理记录失败", detail: error.localizedDescription)
            return false
        }
    }

    private func retryFailedDownload(_ batch: DownloadBatchStatus) async {
        let failedItems = batch.items.filter { $0.stage == "failed" || $0.stage == "cancelled" }
        guard !failedItems.isEmpty else { return }
        retryingDownloadIds.insert(batch.id)
        defer { retryingDownloadIds.remove(batch.id) }
        let req = SubmitDownloadRequest(
            items: failedItems.map { DownloadItemInput(url: $0.url, fileName: $0.fileName.isEmpty ? nil : $0.fileName) },
            targetDir: batch.targetDir,
            concurrency: max(1, min(4, batch.concurrency)),
            skipExisting: batch.skipExisting,
            skipProbe: batch.skipProbe
        )
        do {
            let res = try await store.api.submitDownload(session: selectedSession, payload: req)
            store.showToast(
                .success,
                title: res.merged == true ? "已将失败项并入下载队列 \(res.batch.id)" : "已重新发起失败项下载 (\(res.batch.total) 项)",
                detail: "支持 .part 断点续传 -> \(res.batch.targetDir)"
            )
            await loadOverview(silent: true)
        } catch {
            store.showToast(.error, title: "重试下载失败", detail: error.localizedDescription)
        }
    }

    private func cancelDownload(_ batchId: String) async {
        cancellingDownloadIds.insert(batchId)
        defer { cancellingDownloadIds.remove(batchId) }
        do {
            try await store.api.cancelDownload(session: selectedSession, batchId: batchId)
            store.showToast(.info, title: "已停止下载批次 \(batchId)")
            await loadOverview(silent: true)
        } catch {
            store.showToast(.error, title: "停止下载失败", detail: error.localizedDescription)
        }
    }

    @discardableResult
    private func deleteDownload(_ batchId: String) async -> Bool {
        deletingDownloadIds.insert(batchId)
        defer { deletingDownloadIds.remove(batchId) }
        do {
            try await store.api.deleteDownload(session: selectedSession, batchId: batchId)
            if selectedDownloadDetailTarget?.id == batchId {
                selectedDownloadDetailTarget = nil
            }
            store.showToast(.info, title: "已删除下载记录 \(batchId)", detail: "已下载的视频文件未受影响")
            await loadOverview(silent: true)
            return true
        } catch {
            store.showToast(.error, title: "删除下载记录失败", detail: error.localizedDescription)
            return false
        }
    }
}
