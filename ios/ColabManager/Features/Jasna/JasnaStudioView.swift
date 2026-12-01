import SwiftUI

struct JasnaStudioView: View {
    @EnvironmentObject private var store: AppStore

    @State private var selectedSession: String = ""
    @State private var overview: JasnaOverview?
    @State private var cfgMeta: JasnaConfigResponse?
    @State private var loading = false
    @State private var autoPoll = true
    @State private var pollTask: Task<Void, Never>?

    @State private var showCreateTask = false
    @State private var showConfigSheet = false
    @State private var showActivateSheet = false
    @State private var inlineLicenseCode = ""
    @State private var activating = false
    @State private var deploying = false
    @State private var confirmUpdate = false
    @State private var taskPendingCancel: JasnaTaskStatus?
    @State private var cancellingTaskIds: Set<String> = []
    @State private var resumingTaskIds: Set<String> = []
    @State private var startingTaskIds: Set<String> = []
    @State private var selectedLogTarget: JasnaLogTarget?

    private var activeSessions: [SessionInfo] {
        store.activeSessions
    }

    private var sessionExists: Bool {
        !selectedSession.isEmpty && activeSessions.contains(where: { $0.name == selectedSession })
    }

    private var activeTaskCount: Int {
        overview?.activeTaskCount ?? overview?.tasks.filter { $0.isActive }.count ?? 0
    }

    private var waitingTaskCount: Int {
        overview?.waitingTaskCount ?? overview?.tasks.filter { $0.isWaiting }.count ?? 0
    }

    private var maxConcurrent: Int {
        overview?.maxConcurrent ?? cfgMeta?.config.maxConcurrent ?? 3
    }

    private var concurrencyFull: Bool {
        activeTaskCount >= (overview?.maxConcurrent ?? 3)
    }

    var body: some View {
        NavigationStack {
            Group {
                if activeSessions.isEmpty {
                    EmptyStateView(
                        icon: "film.stack",
                        title: "请先创建活跃 Colab 设备",
                        message: "Jasna LTX 视频修复需要在 GPU 设备（推荐 L4 / A100 / G4 / H100）上部署和执行。",
                        actionTitle: "新建设备",
                        action: { store.showCreateDeviceSheet = true }
                    )
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(AppTheme.canvasBackground)
                } else {
                    ScrollView {
                        LazyVStack(alignment: .leading, spacing: 14) {
                            deviceAndEnvSection
                            tasksSection
                        }
                        .padding(.horizontal, 16)
                        .padding(.vertical, 12)
                    }
                    .background(AppTheme.canvasBackground)
                    .refreshable {
                        await Task { await loadOverview(isPullRefresh: true) }.value
                    }
                }
            }
            .navigationTitle("Jasna LTX")
            .toolbar {
                ToolbarItem(placement: .navigationBarLeading) {
                    devicePickerMenu
                }
                ToolbarItemGroup(placement: .navigationBarTrailing) {
                    Button {
                        showConfigSheet = true
                    } label: {
                        Image(systemName: "gearshape")
                    }
                    Button {
                        showCreateTask = true
                    } label: {
                        Image(systemName: "plus.circle.fill")
                    }
                    .disabled(!sessionExists)
                }
            }
            .onAppear {
                syncSessionSelection()
                startPolling()
            }
            .onDisappear {
                pollTask?.cancel()
            }
            .onChange(of: store.selectedSessionForJasna) { target in
                if let target = target, !target.isEmpty, activeSessions.contains(where: { $0.name == target }) {
                    selectedSession = target
                    store.selectedSessionForJasna = nil
                    Task { await loadOverview() }
                }
            }
            .onChange(of: store.sessions) { _ in
                syncSessionSelection()
            }
            .sheet(isPresented: $showCreateTask) {
                JasnaCreateTaskSheet(
                    session: selectedSession,
                    cfgMeta: $cfgMeta,
                    envActivated: overview?.env.activated ?? false,
                    onSubmitted: { _ in
                        Task { await loadOverview() }
                    }
                )
                .environmentObject(store)
            }
            .sheet(isPresented: $showConfigSheet) {
                JasnaConfigSheet(cfgMeta: $cfgMeta)
                    .environmentObject(store)
            }
            .sheet(item: $selectedLogTarget) { target in
                JasnaTaskLogsSheet(
                    session: selectedSession,
                    target: target,
                    onTaskStateChanged: {
                        Task { await loadOverview(silent: true) }
                    }
                )
                .environmentObject(store)
            }
            .sheet(isPresented: $showActivateSheet) {
                activateLicenseSheet
            }
            .confirmationDialog(
                "确认更新 Jasna 脚本与版本？",
                isPresented: $confirmUpdate,
                titleVisibility: .visible
            ) {
                Button("立即更新") {
                    Task { await deploy(update: true) }
                }
                Button("取消", role: .cancel) {}
            } message: {
                Text("将重新同步最新管理脚本并检查更新当前设备上的 Jasna 版本，不会清除已有在线激活凭证。")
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
        }
    }

    private var devicePickerMenu: some View {
        Menu {
            ForEach(activeSessions) { sess in
                Button {
                    selectedSession = sess.name
                    Task { await loadOverview() }
                } label: {
                    HStack {
                        Text("\(sess.name) (\(sess.accelerator.isEmpty ? sess.hardware : sess.accelerator))")
                        if sess.name == selectedSession {
                            Image(systemName: "checkmark")
                        }
                    }
                }
            }
            Divider()
            Toggle("自动轮询 (5s)", isOn: $autoPoll)
        } label: {
            ToolbarPillLabel(
                icon: "cpu",
                text: selectedSession.isEmpty ? "选择设备" : selectedSession
            )
        }
        .disabled(activeSessions.isEmpty)
    }

    @ViewBuilder
    private var deviceAndEnvSection: some View {
        SectionHeaderRow(title: "运行环境与 GPU") {
            if autoPoll {
                HStack(spacing: 4) {
                    Circle()
                        .fill(Color.green)
                        .frame(width: 6, height: 6)
                    Text("5s 自动刷新")
                        .font(.caption2)
                        .foregroundColor(.secondary)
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
    private var tasksSection: some View {
        let tasks = overview?.tasks ?? []
        SectionHeaderRow(title: "视频任务列表", count: tasks.count)

        if !tasks.isEmpty {
            ForEach(tasks) { task in
                JasnaTaskCardView(
                    task: task,
                    stageColor: colorForStage(task.stage),
                    concurrencyFull: concurrencyFull,
                    isCancelling: cancellingTaskIds.contains(task.id),
                    isStarting: startingTaskIds.contains(task.id),
                    isResuming: resumingTaskIds.contains(task.id),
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
                    }
                )
            }
        } else if overview != nil {
            EmptyStateView(
                icon: "wand.and.stars",
                title: "暂无视频修复任务",
                message: "默认单槽位串行排队不占多余激活名额，可随时手动点击「并行执行」最高开启 3 并发；支持单视频/多视频队列/目录批处理、断点续传及 Google Drive 自动上传。",
                actionTitle: "新建视频任务",
                action: { showCreateTask = true }
            )
            .appCard(padding: 8)
        }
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
        if let target = store.selectedSessionForJasna, activeSessions.contains(where: { $0.name == target }) {
            selectedSession = target
            store.selectedSessionForJasna = nil
            Task { await loadOverview() }
            return
        }
        if !sessionExists, let first = activeSessions.first {
            selectedSession = first.name
            Task { await loadOverview() }
        }
    }

    private func startPolling() {
        pollTask?.cancel()
        pollTask = Task {
            await loadConfig()
            await loadOverview()
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 5_000_000_000)
                if Task.isCancelled { break }
                if autoPoll && sessionExists {
                    await loadOverview(silent: true)
                }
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
        do {
            overview = try await store.api.jasnaOverview(session: selectedSession)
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
            _ = try await store.api.jasnaDeploy(session: selectedSession, update: update)
            store.showToast(.info, title: update ? "已启动 Jasna 更新" : "已启动 Jasna 部署")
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
}
