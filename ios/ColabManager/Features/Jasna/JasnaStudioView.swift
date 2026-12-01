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
                } else {
                    List {
                        deviceAndEnvSection
                        tasksSection
                    }
                    .listStyle(.insetGrouped)
                    .refreshable {
                        await loadOverview()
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
            HStack(spacing: 5) {
                Image(systemName: "cpu")
                    .font(.caption)
                Text(selectedSession.isEmpty ? "选择设备" : selectedSession)
                    .font(.subheadline.weight(.medium))
                    .lineLimit(1)
                Image(systemName: "chevron.down")
                    .font(.caption2)
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 5)
            .background(Color.secondary.opacity(0.12))
            .clipShape(Capsule())
        }
        .disabled(activeSessions.isEmpty)
    }

    private var deviceAndEnvSection: some View {
        Section {
            if let ov = overview {
                if let gpu = ov.gpu {
                    VStack(alignment: .leading, spacing: 8) {
                        HStack(alignment: .top) {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(gpu.name)
                                    .font(.subheadline.weight(.semibold))
                                HStack(spacing: 6) {
                                    Text(String(format: "本地剩余磁盘 %.1f GB", ov.env.diskFreeGB))
                                        .foregroundColor(ov.env.diskFreeGB < 5 ? .red : .secondary)
                                    if let drv = gpu.driverVersion, !drv.isEmpty {
                                        Text("· Driver \(drv)")
                                            .foregroundColor(.secondary)
                                    }
                                }
                                .font(.caption2)
                            }
                            Spacer()
                            Text(String(format: "%.0f°C · %.0fW", gpu.tempC, gpu.powerW))
                                .font(.caption.monospacedDigit())
                                .foregroundColor(.secondary)
                        }
                        HStack(spacing: 12) {
                            MetricProgressBar(
                                label: "GPU 利用率",
                                valueText: String(format: "%.0f%%", gpu.utilPercent),
                                progress: gpu.utilPercent / 100.0,
                                tint: .green
                            )
                            MetricProgressBar(
                                label: "显存",
                                valueText: String(format: "%.1f/%.1fG", gpu.memUsedMB / 1024.0, gpu.memTotalMB / 1024.0),
                                progress: gpu.memTotalMB > 0 ? gpu.memUsedMB / gpu.memTotalMB : 0,
                                tint: .orange
                            )
                        }
                    }
                    .padding(.vertical, 4)
                } else {
                    HStack {
                        Text("本地剩余磁盘")
                            .font(.caption)
                            .foregroundColor(.secondary)
                        Spacer()
                        Text(String(format: "%.1f GB", ov.env.diskFreeGB))
                            .font(.caption.monospacedDigit())
                            .foregroundColor(ov.env.diskFreeGB < 5 ? .red : .secondary)
                    }
                }

                // Compact status pills aligned with web UI
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        StatusBadge(
                            text: ov.env.jasnaInstalled
                                ? "Jasna 已部署 \(ov.env.jasnaVersion ?? "")".trimmingCharacters(in: .whitespaces)
                                : "Jasna 未部署",
                            color: ov.env.jasnaInstalled ? .green : .orange,
                            icon: ov.env.jasnaInstalled ? "checkmark.circle.fill" : "arrow.down.circle"
                        )
                        StatusBadge(
                            text: ov.env.activated ? "已激活" : "待激活",
                            color: ov.env.activated ? .green : .orange,
                            icon: ov.env.activated ? "key.fill" : "key"
                        )
                        StatusBadge(
                            text: ov.env.rcloneConfigured
                                ? "rclone Drive 就绪"
                                : (ov.env.driveMounted ? "Drive 已挂载" : "Drive 待配置"),
                            color: (ov.env.rcloneConfigured || ov.env.driveMounted) ? .green : .secondary
                        )
                        StatusBadge(
                            text: "并发 \(activeTaskCount)/\(maxConcurrent)",
                            color: activeTaskCount >= maxConcurrent ? .orange : .secondary
                        )
                        if waitingTaskCount > 0 {
                            StatusBadge(
                                text: "等待 \(waitingTaskCount)",
                                color: .orange,
                                icon: "clock"
                            )
                        }
                    }
                    .padding(.vertical, 2)
                }

                if let deploy = ov.deploy, shouldShowDeployBanner(deploy: deploy, env: ov.env) {
                    VStack(alignment: .leading, spacing: 6) {
                        HStack {
                            Text("部署进度：\(deploy.step ?? deploy.stage)")
                                .font(.caption.weight(.medium))
                            Spacer()
                            Text(JasnaHelpers.formatPct(deploy.progress))
                                .font(.caption.monospacedDigit())
                        }
                        ProgressView(value: min(1.0, max(0.0, deploy.progress / 100.0)))
                            .tint(deploy.stage == "failed" ? .red : .accentColor)
                        if let pText = deploy.progressText, !pText.isEmpty {
                            Text(pText)
                                .font(.caption2.monospaced())
                                .foregroundColor(.secondary)
                        }
                        if let err = deploy.error, !err.isEmpty {
                            Text(err)
                                .font(.caption2)
                                .foregroundColor(.red)
                        }
                        if deploy.needsConfirm == true {
                            HStack {
                                Text(deploy.confirmPrompt ?? "需要交互确认 [y/N]")
                                    .font(.caption2)
                                    .foregroundColor(.orange)
                                Spacer()
                                Button("发送 y 确认") {
                                    Task { await confirmTask("deploy", answer: "y") }
                                }
                                .buttonStyle(.borderedProminent)
                                .controlSize(.small)
                            }
                        }
                    }
                    .contentShape(Rectangle())
                    .onTapGesture {
                        selectedLogTarget = JasnaLogTarget(deploy: deploy)
                    }
                }

                HStack(spacing: 10) {
                    if let deploy = ov.deploy, deploy.stage == "deploying" {
                        Button {
                            selectedLogTarget = JasnaLogTarget(deploy: deploy)
                        } label: {
                            HStack(spacing: 6) {
                                ProgressView()
                                    .controlSize(.small)
                                Text("部署中 (查看日志)")
                                    .font(.caption.weight(.semibold))
                            }
                        }
                        .buttonStyle(.bordered)
                    } else if !ov.env.jasnaInstalled {
                        Button {
                            Task { await deploy(update: false) }
                        } label: {
                            HStack(spacing: 6) {
                                Image(systemName: "rocket.fill")
                                Text("一键部署 Jasna LTX")
                            }
                            .font(.caption.weight(.semibold))
                        }
                        .buttonStyle(.borderedProminent)
                        .disabled(deploying)
                    } else {
                        Button {
                            confirmUpdate = true
                        } label: {
                            HStack(spacing: 6) {
                                Image(systemName: "arrow.triangle.2.circlepath")
                                Text("更新脚本/版本")
                            }
                            .font(.caption.weight(.medium))
                        }
                        .buttonStyle(.bordered)
                        .disabled(deploying || activeTaskCount > 0)
                    }

                    if ov.env.jasnaInstalled && !ov.env.activated {
                        Button {
                            showActivateSheet = true
                        } label: {
                            HStack(spacing: 6) {
                                Image(systemName: "key.fill")
                                Text("在线激活")
                            }
                            .font(.caption.weight(.semibold))
                        }
                        .buttonStyle(.bordered)
                        .tint(.orange)
                    }
                }
                .padding(.vertical, 2)
            } else if loading {
                HStack {
                    ProgressView()
                    Text("正在探测 Jasna 环境...")
                        .font(.subheadline)
                        .foregroundColor(.secondary)
                }
            }
        } header: {
            Text("运行环境与 GPU")
        }
    }

    private func shouldShowDeployBanner(deploy: JasnaDeployStatus, env: JasnaEnvStatus) -> Bool {
        if deploy.stage == "deploying" || deploy.needsConfirm == true {
            return true
        }
        if deploy.stage == "failed" && !env.jasnaInstalled {
            return true
        }
        return false
    }

    private var tasksSection: some View {
        Section {
            if let ov = overview, !ov.tasks.isEmpty {
                ForEach(ov.tasks) { task in
                    taskRow(task)
                        .contentShape(Rectangle())
                        .onTapGesture {
                            selectedLogTarget = JasnaLogTarget(task: task)
                        }
                        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                            if task.isWaiting {
                                Button(role: .destructive) {
                                    taskPendingCancel = task
                                } label: {
                                    Label("取消等待", systemImage: "xmark.circle")
                                }
                                .disabled(cancellingTaskIds.contains(task.id))
                                if !concurrencyFull && !startingTaskIds.contains(task.id) {
                                    Button {
                                        Task { await startTask(task.id) }
                                    } label: {
                                        Label("并行执行", systemImage: "play.circle")
                                    }
                                    .tint(.green)
                                }
                            } else if task.isActive {
                                Button(role: .destructive) {
                                    taskPendingCancel = task
                                } label: {
                                    Label("停止任务", systemImage: "stop.circle")
                                }
                                .disabled(cancellingTaskIds.contains(task.id))
                            } else {
                                if task.canResume && !resumingTaskIds.contains(task.id) {
                                    Button {
                                        Task { await resumeTask(task.id) }
                                    } label: {
                                        Label("断点续传", systemImage: "arrow.clockwise.circle")
                                    }
                                    .tint(.blue)
                                }
                                if task.stage == "failed" && task.lastStage == "uploading" && task.localOnly != true {
                                    Button {
                                        Task { await retryUpload(task.id) }
                                    } label: {
                                        Label("重试上传", systemImage: "icloud.and.arrow.up")
                                    }
                                    .tint(.indigo)
                                }
                            }
                        }
                }
            } else {
                EmptyStateView(
                    icon: "wand.and.stars",
                    title: "暂无视频修复任务",
                    message: "默认单槽位串行排队不占多余激活名额，可随时手动点击「并行执行」最高开启 3 并发；支持单视频/多视频队列/目录批处理、断点续传及 Google Drive 自动上传。",
                    actionTitle: "新建视频任务",
                    action: { showCreateTask = true }
                )
            }
        } header: {
            Text("视频任务列表")
        }
    }

    private func taskRow(_ task: JasnaTaskStatus) -> some View {
        let visibleStages = task.stages.filter { $0.key != "downloading" }
        let activeStep = visibleStages.first(where: { $0.status == "active" })
            ?? visibleStages.first(where: { $0.status == "failed" })
            ?? visibleStages.last
        let rawDetail = activeStep?.detail ?? task.progressText ?? ""
        let parsedSub = activeStep?.key == "processing"
            ? JasnaHelpers.parseSubStage(rawDetail)
            : (ratio: "", cleaned: rawDetail)

        return VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .center, spacing: 6) {
                Text(task.modelLabel.isEmpty ? task.model : task.modelLabel)
                    .font(.subheadline.weight(.semibold))
                    .lineLimit(1)
                if task.isBatch {
                    let prefix = task.inputSource == "dir" ? "目录" : "队列"
                    let countLabel = task.totalItems > 0 ? "\(prefix) \(task.completedItems)/\(task.totalItems)" : prefix
                    StatusBadge(text: countLabel, color: .indigo)
                }
                if task.isWaiting {
                    StatusBadge(text: "排队 #\(task.queuePosition ?? 1)", color: .orange)
                }
                if task.resumeCount > 0 {
                    StatusBadge(text: "续传\(task.resumeCount)次", color: .blue)
                } else if task.hasResumeCache && !task.isActive {
                    StatusBadge(text: "可续传缓存", color: .teal)
                }
                Spacer()
                StatusBadge(
                    text: JasnaHelpers.stageLabel(task.stage, model: task.model, mode: task.mode),
                    color: colorForStage(task.stage)
                )
            }

            if let target = task.outputPath ?? task.inputPath ?? task.outputDir ?? task.inputDir ?? task.videoURL {
                Text(target)
                    .font(.caption.monospaced())
                    .foregroundColor(.secondary)
                    .lineLimit(1)
                    .truncationMode(.middle)
            }

            if let items = task.items, !items.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    if let curName = task.currentItemName, !curName.isEmpty, task.isActive {
                        Text("当前第 \(max(1, task.currentItemIndex + 1))/\(max(task.totalItems, items.count)) 个: \(curName)")
                            .font(.caption2)
                            .foregroundColor(.accentColor)
                            .lineLimit(1)
                    }
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 5) {
                            ForEach(items) { item in
                                let itemColor: Color = {
                                    switch item.stage {
                                    case "succeeded": return .green
                                    case "failed", "cancelled": return .red
                                    case "scanning": return .blue
                                    case "encoding": return .purple
                                    case "upscaling": return .pink
                                    case "exporting": return .cyan
                                    case "denoising", "processing", "uploading": return .accentColor
                                    default: return .secondary
                                    }
                                }()
                                Text("\(item.index + 1).\(item.name)")
                                    .font(.caption2.monospaced())
                                    .lineLimit(1)
                                    .padding(.horizontal, 6)
                                    .padding(.vertical, 2)
                                    .foregroundColor(itemColor)
                                    .background(itemColor.opacity(0.1))
                                    .clipShape(Capsule())
                            }
                        }
                    }
                }
            }

            // Stage pills (sub-stage ratio integrated into badge, matching web TaskStageProgress)
            if !visibleStages.isEmpty {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        ForEach(visibleStages) { step in
                            let stepColor: Color = {
                                switch step.status {
                                case "done": return .green
                                case "active":
                                    switch step.key {
                                    case "scanning": return .blue
                                    case "encoding": return .purple
                                    case "upscaling": return .pink
                                    case "exporting": return .cyan
                                    case "uploading": return .indigo
                                    default: return .accentColor
                                    }
                                case "failed": return .red
                                default: return .secondary
                                }
                            }()
                            let stepDetail = step.detail ?? ((step.status == "active" || step.status == "failed") ? task.progressText : nil)
                            let stepRatio = step.key == "processing" ? JasnaHelpers.parseSubStage(stepDetail).ratio : ""
                            let pillText = stepRatio.isEmpty ? step.label : "\(step.label)(\(stepRatio))"

                            Text(pillText)
                                .font(.caption2.weight(.medium))
                                .padding(.horizontal, 7)
                                .padding(.vertical, 3)
                                .foregroundColor(stepColor)
                                .background(stepColor.opacity(0.12))
                                .clipShape(Capsule())
                        }
                    }
                }
            }

            if task.isActive {
                HStack(spacing: 8) {
                    ProgressView(value: min(1.0, max(0.0, task.progress / 100.0)))
                        .tint(.accentColor)
                    Text(JasnaHelpers.formatPct(task.progress))
                        .font(.caption.monospacedDigit().weight(.semibold))
                        .frame(width: 46, alignment: .trailing)
                }
                if !parsedSub.cleaned.isEmpty {
                    Text(parsedSub.cleaned)
                        .font(.caption2.monospaced())
                        .foregroundColor(.secondary)
                        .lineLimit(2)
                }
            }

            if task.needsConfirm == true {
                VStack(alignment: .leading, spacing: 6) {
                    Text("需要交互确认：\(task.confirmPrompt ?? "[y/N]")")
                        .font(.caption.weight(.medium))
                        .foregroundColor(.orange)
                    HStack(spacing: 10) {
                        Button("确认继续 (Y)") {
                            Task { await confirmTask(task.id, answer: "y") }
                        }
                        .buttonStyle(.borderedProminent)
                        .controlSize(.small)

                        Button("拒绝 (N)", role: .destructive) {
                            Task { await confirmTask(task.id, answer: "n") }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(.small)
                    }
                }
                .padding(8)
                .background(Color.orange.opacity(0.1))
                .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
            }

            HStack(spacing: 10) {
                Text("模式: \(task.mode)")
                if task.isWaiting {
                    Text("等待前序完成（不占名额）")
                } else if let dur = task.durationSec {
                    Text("耗时: \(DateFormatters.formatDuration(dur))")
                } else if let start = task.startedAt {
                    Text("开始: \(DateFormatters.formatShort(start))")
                }
                Spacer()
                if task.isWaiting && task.localOnly != true {
                    Button {
                        Task { await startTask(task.id) }
                    } label: {
                        Label(
                            startingTaskIds.contains(task.id) ? "启动中..." : "并行执行",
                            systemImage: "play.fill"
                        )
                        .font(.caption2.weight(.semibold))
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(.green)
                    .controlSize(.mini)
                    .disabled(startingTaskIds.contains(task.id) || concurrencyFull)
                } else if task.isActive {
                    Button(role: .destructive) {
                        taskPendingCancel = task
                    } label: {
                        Label(
                            cancellingTaskIds.contains(task.id) ? "停止中..." : "停止",
                            systemImage: "stop.fill"
                        )
                        .font(.caption2.weight(.semibold))
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.mini)
                    .disabled(cancellingTaskIds.contains(task.id))
                } else if task.canResume {
                    Button {
                        Task { await resumeTask(task.id) }
                    } label: {
                        Label(
                            resumingTaskIds.contains(task.id) ? "恢复中..." : "断点续传",
                            systemImage: "arrow.clockwise.circle"
                        )
                        .font(.caption2.weight(.semibold))
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.mini)
                    .disabled(resumingTaskIds.contains(task.id))
                }
                Text("点击查看日志")
                    .foregroundColor(.accentColor)
            }
            .font(.caption2)
            .foregroundColor(.secondary)

            if let err = task.error, !err.isEmpty {
                Text(err)
                    .font(.caption2)
                    .foregroundColor(.red)
                    .lineLimit(2)
            }
        }
        .padding(.vertical, 4)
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

    private func loadOverview(silent: Bool = false) async {
        guard sessionExists else { return }
        if !silent { loading = true }
        defer { if !silent { loading = false } }
        do {
            overview = try await store.api.jasnaOverview(session: selectedSession)
        } catch {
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
