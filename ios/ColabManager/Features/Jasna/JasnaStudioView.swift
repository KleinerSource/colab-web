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
}

struct JasnaStudioView: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.scenePhase) private var scenePhase

    @State private var selectedSession: String = ""
    @State private var overview: JasnaOverview?
    @State private var downloads: [DownloadBatchStatus] = []
    @State private var cfgMeta: JasnaConfigResponse?
    @State private var loading = false
    @State private var autoPoll = true
    @State private var streamTask: Task<Void, Never>?
    @State private var streamMode: JasnaStreamMode?
    @State private var streamConnected = false

    @State private var showCreateDownload = false
    @State private var showConfigSheet = false
    @State private var showBatchDeploySheet = false
    @State private var showPreflightSheet = false
    @State private var showActivateSheet = false
    @State private var inlineLicenseCode = ""
    @State private var activating = false
    @State private var deploying = false
    @State private var upgradingWorker = false
    @State private var confirmUpdate = false
    @State private var taskPendingCancel: JasnaTaskStatus?
    @State private var taskPendingDelete: JasnaTaskStatus?
    @State private var downloadPendingCancel: DownloadBatchStatus?
    @State private var downloadPendingDelete: DownloadBatchStatus?
    @State private var cancellingTaskIds: Set<String> = []
    @State private var resumingTaskIds: Set<String> = []
    @State private var startingTaskIds: Set<String> = []
    @State private var deletingTaskIds: Set<String> = []
    @State private var cancellingDownloadIds: Set<String> = []
    @State private var retryingDownloadIds: Set<String> = []
    @State private var deletingDownloadIds: Set<String> = []
    @State private var historyFilter: JasnaHistoryFilter = .all
    @State private var selectedDetailTarget: JasnaTaskDetailTarget?
    @State private var selectedDownloadDetailTarget: JasnaDownloadDetailTarget?
    @State private var selectedLogTarget: JasnaLogTarget?
    @State private var workspaceMode: Int = 0
    @State private var publishTarget: JasnaPublishSheetTarget?
    @State private var selectedManagedTask: ManagedTask?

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

    private var sessionExists: Bool {
        selectedSessionObj != nil
    }

    private var jasnaReady: Bool {
        overview?.env.jasnaInstalled ?? false
    }

    private var activeTasks: [JasnaTaskStatus] {
        (overview?.tasks ?? []).filter { $0.isActive }
    }

    private var waitingTasks: [JasnaTaskStatus] {
        (overview?.tasks ?? []).filter { $0.isWaiting }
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

    var body: some View {
        NavigationStack {
            contentWithDownloadDialogs
        }
    }

    private var mainContent: some View {
        VStack(spacing: 0) {
            Picker("工作区模式", selection: $workspaceMode) {
                Text("任务中心").tag(0)
                Text("节点管理").tag(1)
            }
            .pickerStyle(.segmented)
            .padding(.horizontal, 16)
            .padding(.top, 8)
            .padding(.bottom, 6)
            .background(AppTheme.canvasBackground)

            Group {
                if workspaceMode == 0 {
                    JasnaTaskCenterView(
                        onOpenPublish: {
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
                            selectedManagedTask = mt
                        },
                        onOpenLogs: { mt in
                            selectedLogTarget = JasnaLogTarget(managedTask: mt)
                        },
                        onEditTask: { mt in
                            publishTarget = JasnaPublishSheetTarget(cloneTask: nil, editTask: mt)
                        },
                        onCloneTask: { mt in
                            publishTarget = JasnaPublishSheetTarget(cloneTask: mt, editTask: nil)
                        }
                    )
                    .environmentObject(store)
                } else if activeSessions.isEmpty {
                    RefreshableEmptyScrollView(onRefresh: { await store.refreshAll() }) {
                        NodeRequiredEmptyStateView(
                            icon: "film.stack",
                            title: "请先配置或连接算力节点",
                            message: "Jasna LTX 支持本机 Linux GPU、私有 Ubuntu/Debian SSH 服务器与可选 Google Colab 实例，请先通过向导接入至少一台节点。"
                        )
                    }
                    .background(AppTheme.canvasBackground)
                } else {
                    ScrollView {
                        VStack(alignment: .leading, spacing: 12) {
                            deviceAndEnvSection
                            activeAndWaitingTasksSection
                            historyAndDownloadsSection
                        }
                        .padding(.horizontal, 16)
                        .padding(.vertical, 12)
                        .background(AlwaysBounceVerticalAnchor())
                    }
                    .alwaysBounceVertically()
                    .reliableRefreshable {
                        await loadOverview(isPullRefresh: true)
                    }
                    .background(AppTheme.canvasBackground)
                }
            }
        }
        .navigationTitle("Jasna LTX")
        .toolbar {
            ToolbarItem(placement: .navigationBarLeading) {
                if workspaceMode == 1 {
                    devicePickerMenu
                }
            }
            ToolbarItemGroup(placement: .navigationBarTrailing) {
                if workspaceMode == 1 {
                    Button {
                        showCreateDownload = true
                    } label: {
                        Image(systemName: "arrow.down.circle")
                    }
                    .accessibilityLabel("批量下载")
                    .disabled(!sessionExists)

                    Button {
                        showConfigSheet = true
                    } label: {
                        Image(systemName: "gearshape")
                    }
                    .disabled(!sessionExists)
                }

                if workspaceMode == 0 {
                    Button {
                        showBatchDeploySheet = true
                    } label: {
                        Image(systemName: "square.stack.3d.up")
                    }
                    .accessibilityLabel("批量部署 Jasna")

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
                            initialDispatchMode: .pinned
                        )
                    } label: {
                        Image(systemName: "plus.circle.fill")
                    }
                    .accessibilityLabel("发布到当前节点")
                    .disabled(!sessionExists || !jasnaReady)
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
                    await loadConfig()
                    await store.refreshTaskPool()
                }
            }
            .onDisappear {
                streamTask?.cancel()
                streamConnected = false
            }
            .onChange(of: selectedSession) { _ in
                overview = nil
                downloads = []
                selectedDetailTarget = nil
                selectedDownloadDetailTarget = nil
                startStreaming()
            }
            .onChange(of: autoPoll) { enabled in
                if enabled {
                    startStreaming()
                } else {
                    streamTask?.cancel()
                    streamConnected = false
                    streamMode = nil
                }
            }
            .onChange(of: scenePhase) { phase in
                if phase == .background {
                    streamTask?.cancel()
                    streamConnected = false
                } else if phase == .active && autoPoll {
                    startStreaming()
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
    }

    private var contentWithActionSheets: some View {
        contentWithLifecycle
            .sheet(isPresented: $showCreateDownload) {
                let fallbackDL = selectedSessionObj?.effectiveDownloadDir ?? "/content/jasna-inputs"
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
                    onOverviewUpdated: {
                        Task {
                            await loadOverview(silent: true)
                            await store.refreshTaskPool()
                        }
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
                    }
                )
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
                    }
                )
                .environmentObject(store)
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
    }

    private var devicePickerMenu: some View {
        Menu {
            ForEach(activeSessions) { sess in
                Button {
                    store.selectedSessionForJasna = nil
                    selectedSession = sess.apiKey
                    Task { await loadOverview() }
                } label: {
                    HStack {
                        Text(sess.selectorLabel(in: activeSessions))
                        if sess.apiKey == selectedSession {
                            Image(systemName: "checkmark")
                        }
                    }
                }
            }
            Divider()
            Toggle("实时监听 (SSE)", isOn: $autoPoll)
        } label: {
            ToolbarPillLabel(
                icon: selectedSessionObj?.isLocalNode == true ? "desktopcomputer" : (selectedSessionObj?.isSSHNode == true ? "server.rack" : "cpu"),
                iconColor: selectedSessionObj.map { AccountColorPalette.color(for: $0.accountColor) } ?? .accentColor,
                text: selectedSessionObj?.name ?? (selectedSession.isEmpty ? "节点" : selectedSession),
                subtitle: selectedSessionObj?.providerDisplayName,
                subtitleColor: selectedSessionObj.map { AccountColorPalette.color(for: $0.accountColor) } ?? .secondary
            )
        }
        .disabled(activeSessions.isEmpty)
    }

    @ViewBuilder
    private var deviceAndEnvSection: some View {
        SectionHeaderRow(title: "运行环境与 GPU") {
            if sessionExists {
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
                onActivate: { showActivateSheet = true },
                onOpenDeployLogs: { deploy in
                    selectedLogTarget = JasnaLogTarget(deploy: deploy)
                },
                onConfirmDeploy: { ans in
                    Task { await confirmTask("deploy", answer: ans) }
                },
                isLoadingOverview: loading,
                upgradingWorker: upgradingWorker,
                onUpgradeWorker: { Task { await upgradeWorker() } },
                onConfigureDrive: { showConfigSheet = true },
                onPreflight: { showPreflightSheet = true },
                nodeProvider: selectedSessionObj?.effectiveProvider ?? "colab",
                hasRuntimeLimit: selectedSessionObj?.hasRuntimeLimit ?? false,
                sessionCreatedAt: (selectedSessionObj?.hasRuntimeLimit ?? false) ? selectedSessionObj?.createdAt : nil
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

        if activeTasks.isEmpty && waitingTasks.isEmpty, let ov = overview {
            if !ov.env.jasnaInstalled {
                SectionHeaderRow(title: "前置步骤：部署 Jasna LTX 环境")
                VStack(alignment: .center, spacing: 12) {
                    Text("当前算力节点尚未部署 Jasna LTX 运行环境，请先执行环境预检并一键部署后再创建视频推理任务。")
                        .font(.subheadline.weight(.medium))
                        .foregroundColor(.secondary)
                        .multilineTextAlignment(.center)
                    HStack(spacing: 10) {
                        ActionPillButton(
                            title: "环境预检",
                            icon: "checkmark.shield",
                            tint: .teal,
                            variant: .tinted,
                            size: .compact
                        ) {
                            showPreflightSheet = true
                        }
                        ActionPillButton(
                            title: deploying ? "部署中..." : "一键部署 Jasna LTX",
                            icon: "arrow.down.circle.fill",
                            tint: .accentColor,
                            variant: .primary,
                            size: .compact,
                            isLoading: deploying
                        ) {
                            Task { await deploy(update: false) }
                        }
                        .disabled(deploying)
                    }
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 6)
                .appCard(padding: 16)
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
                            initialDispatchMode: .pinned
                        )
                    }
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 6)
                .appCard(padding: 16)
            }
        }
    }

    @ViewBuilder
    private var historyAndDownloadsSection: some View {
        SectionHeaderRow(title: "历史推理与下载记录", count: unifiedHistory.count)

        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                historyFilterPill(.all, title: "全部 (\(unifiedHistory.count))")
                historyFilterPill(.inference, title: "历史推理 (\(finishedInferenceTasks.count))")
                historyFilterPill(.download, title: "下载任务 (\(downloads.count))")
            }
        }

        if filteredHistory.isEmpty {
            HStack(spacing: 10) {
                Image(systemName: "clock.arrow.circlepath")
                    .foregroundColor(.secondary)
                Text(unifiedHistory.isEmpty ? "当前设备暂无历史推理或下载记录" : "当前筛选分类下暂无记录")
                    .font(.subheadline)
                    .foregroundColor(.secondary)
                Spacer()
            }
            .appCard(padding: 16)
        } else {
            ForEach(filteredHistory) { entry in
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
                            store.openTerminal(session: selectedSession, tabId: batch.tabId, title: "下载-\(batch.id.suffix(4))")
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
        }
    }

    private func historyFilterPill(_ filter: JasnaHistoryFilter, title: String) -> some View {
        let selected = historyFilter == filter
        return ActionPillButton(
            title: title,
            tint: .accentColor,
            variant: selected ? .primary : .neutral,
            size: .compact
        ) {
            historyFilter = filter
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
            onOpenDetail: {
                selectedDetailTarget = JasnaTaskDetailTarget(id: task.id, initialTask: task)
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
        NavigationStack {
            Form {
                Section {
                    SecureField("输入 Jasna 激活码 (--online)", text: $inlineLicenseCode)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                } header: {
                    Text("在线激活")
                } footer: {
                    Text("激活码仅用于本次远端 --online 校验，凭证保存在远端 config-online 目录，本 App 与后端均不保存激活码。")
                }
            }
            .navigationTitle("在线激活 Jasna")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { showActivateSheet = false }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        Task { await activateOnline() }
                    } label: {
                        if activating { ProgressView() } else { Text("激活") }
                    }
                    .disabled(activating || inlineLicenseCode.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
        }
        .presentationDetents([.medium])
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
            store.selectedSessionForJasna = nil
            Task { await loadOverview() }
            return
        }
        if !sessionExists, let first = activeSessions.first {
            selectedSession = first.apiKey
            Task { await loadOverview() }
        }
    }

    private func startStreaming() {
        streamTask?.cancel()
        streamConnected = false
        streamMode = nil
        let targetSession = selectedSession
        guard autoPoll && sessionExists && !targetSession.isEmpty else {
            streamTask = Task { await loadConfig() }
            return
        }

        streamTask = Task {
            await loadConfig()
            await loadOverview(silent: overview != nil)
            var retryDelaySec: UInt64 = 1
            var consecutiveFailures = 0

            while !Task.isCancelled {
                guard autoPoll && sessionExists && selectedSession == targetSession else { break }
                do {
                    let req = try store.api.jasnaStreamRequest(session: targetSession)
                    for try await evt in SSEClient.streamJasna(request: req) {
                        if Task.isCancelled { return }
                        streamConnected = true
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
                        case .mode(let mode):
                            if streamMode != mode {
                                streamMode = mode
                            }
                        case .error:
                            break
                        }
                    }
                } catch {
                    if Task.isCancelled { return }
                }

                streamConnected = false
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

    private func loadOverview(silent: Bool = false, isPullRefresh: Bool = false) async {
        guard sessionExists else { return }
        let shouldShowLoading = !silent && !isPullRefresh && overview == nil
        if shouldShowLoading { loading = true }
        defer { if shouldShowLoading { loading = false } }
        let targetSession = selectedSession
        async let ovTask: JasnaOverview = store.api.jasnaOverview(session: targetSession, force: isPullRefresh)
        async let dlTask: [DownloadBatchStatus]? = try? store.api.listDownloads(session: targetSession, force: isPullRefresh)
        do {
            let (ov, dl) = try await (ovTask, dlTask)
            if overview?.hasSameContent(as: ov) != true {
                overview = ov
            }
            if let dl = dl, downloads != dl {
                downloads = dl
            }
        } catch {
            if error.isRequestCancellation { return }
            if !silent {
                store.showToast(.error, title: "探测 Jasna 状态失败", detail: error.localizedDescription)
            }
        }
    }

    private func deploy(update: Bool) async {
        guard sessionExists else { return }
        deploying = true
        defer { deploying = false }
        do {
            let deployStatus = try await store.api.jasnaDeploy(session: selectedSession, update: update)
            if deployStatus.stage == "succeeded" {
                let title = (deployStatus.step?.isEmpty == false) ? deployStatus.step! : "Jasna 已是最新版本"
                store.showToast(.success, title: title, detail: deployStatus.progressText)
            } else {
                store.showToast(.info, title: update ? "已启动 Jasna 更新" : "已启动 Jasna 部署")
            }
            await loadOverview()
        } catch {
            store.showToast(.error, title: "部署失败", detail: error.localizedDescription)
        }
    }

    private func activateOnline() async {
        guard sessionExists else { return }
        activating = true
        defer { activating = false }
        let code = inlineLicenseCode.trimmingCharacters(in: .whitespacesAndNewlines)
        do {
            _ = try await store.api.jasnaActivate(session: selectedSession, licenseCode: code)
            inlineLicenseCode = ""
            showActivateSheet = false
            store.showToast(.success, title: "Jasna 在线激活成功")
            await loadOverview()
        } catch {
            store.showToast(.error, title: "激活失败", detail: error.localizedDescription)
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
