import SwiftUI

struct JasnaLogTarget: Identifiable {
    enum Kind {
        case task
        case deploy
        case download
        case managed
    }

    let id: String
    let kind: Kind
    let taskId: String
    let tabId: String
    let initialStage: String
    let title: String
    let localOnly: Bool

    init(task: JasnaTaskStatus) {
        self.id = task.id
        self.kind = .task
        self.taskId = task.id
        self.tabId = task.tabId
        self.initialStage = task.stage
        self.title = task.modelLabel.isEmpty ? "任务日志" : task.modelLabel
        self.localOnly = task.localOnly == true
    }

    init(deploy: JasnaDeployStatus) {
        self.id = "deploy"
        self.kind = .deploy
        self.taskId = "deploy"
        self.tabId = deploy.tabId.isEmpty ? "deploy" : deploy.tabId
        self.initialStage = deploy.stage
        self.title = "Jasna 部署日志"
        self.localOnly = false
    }

    init(download: DownloadBatchStatus) {
        self.id = "dl_\(download.id)"
        self.kind = .download
        self.taskId = download.id
        self.tabId = download.tabId
        self.initialStage = download.stage
        self.title = "下载日志 (\(download.id))"
        self.localOnly = false
    }

    init(managedTask: ManagedTask) {
        self.id = "pool_\(managedTask.id)"
        self.kind = .managed
        self.taskId = managedTask.id
        self.tabId = ""
        self.initialStage = managedTask.effectiveStage
        self.title = managedTask.title.isEmpty ? "任务日志" : managedTask.title
        self.localOnly = false
    }
}

struct JasnaTaskLogsSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    let session: String
    let target: JasnaLogTarget
    var onTaskStateChanged: (() -> Void)? = nil
    var onAttachTerminal: (() -> Void)? = nil

    @State private var logs: JasnaTaskLogs?
    @State private var viewMode = 0 // 0 = logs, 1 = tmux pane
    @State private var tailLines: Int = 200
    @State private var followBottom = true
    @State private var loading = false
    @State private var streamTask: Task<Void, Never>?
    @State private var streamDone = false
    @State private var confirmCancel = false
    @State private var cancelling = false
    @State private var resuming = false

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                Picker("视图", selection: $viewMode) {
                    Text("任务日志").tag(0)
                    Text("Tmux 屏幕快照").tag(1)
                }
                .pickerStyle(.segmented)
                .padding(.horizontal)
                .padding(.vertical, 8)

                if let logs = logs {
                    let currentStage = logs.stage ?? target.initialStage
                    let stageText = target.kind == .download
                        ? JasnaHelpers.downloadStageLabel(currentStage)
                        : JasnaHelpers.stageLabel(currentStage)
                    VStack(alignment: .leading, spacing: 10) {
                        HStack(spacing: 8) {
                            StatusBadge(
                                text: stageText,
                                color: logs.tmuxAlive ? .green : .secondary,
                                dot: logs.tmuxAlive
                            )
                            if target.kind != .download {
                                Text(JasnaHelpers.formatPct(logs.progress))
                                    .font(.subheadline.monospacedDigit().weight(.bold))
                                    .foregroundColor(.primary)
                            }
                            Spacer()
                            if logs.tmuxAlive {
                                Text("实时流 · 0.5s")
                                    .font(.caption2)
                                    .foregroundColor(.green)
                            }
                        }

                        if target.kind != .download {
                            LinearProgressTrack(
                                progress: logs.progress / 100.0,
                                tint: logs.tmuxAlive ? .accentColor : .secondary,
                                height: 5
                            )
                        }

                        let hasStop = target.kind != .deploy && logs.tmuxAlive
                        let hasResume = target.kind == .task && !logs.tmuxAlive && !target.localOnly && (currentStage == "failed" || currentStage == "cancelled")
                        let hasAttach = logs.tmuxAlive && (target.kind == .managed ? onAttachTerminal != nil : (!session.isEmpty && !target.tabId.isEmpty))

                        if hasStop || hasResume || hasAttach {
                            ScrollView(.horizontal, showsIndicators: false) {
                                HStack(spacing: 8) {
                                    if hasStop {
                                        ActionPillButton(
                                            title: cancelling ? "停止中..." : (target.kind == .download ? "停止下载" : "停止任务"),
                                            icon: "stop.fill",
                                            variant: .destructive,
                                            size: .compact,
                                            isLoading: cancelling
                                        ) {
                                            confirmCancel = true
                                        }
                                        .disabled(cancelling)
                                    } else if hasResume {
                                        ActionPillButton(
                                            title: resuming ? "恢复中..." : "断点续传",
                                            icon: "arrow.clockwise",
                                            tint: .blue,
                                            variant: .tinted,
                                            size: .compact,
                                            isLoading: resuming
                                        ) {
                                            Task { await resumeCurrentTask() }
                                        }
                                        .disabled(resuming)
                                    }

                                    if hasAttach {
                                        ActionPillButton(
                                            title: "附着终端",
                                            icon: "terminal",
                                            tint: .accentColor,
                                            variant: .tinted,
                                            size: .compact
                                        ) {
                                            dismiss()
                                            onAttachTerminal?()
                                            let shortTitle: String
                                            switch target.kind {
                                            case .deploy: shortTitle = "Jasna部署"
                                            case .download: shortTitle = "下载-\(target.taskId.suffix(4))"
                                            case .task: shortTitle = "Jasna-\(target.taskId.prefix(6))"
                                            case .managed: shortTitle = "任务-\(target.taskId.prefix(6))"
                                            }
                                            if target.kind != .managed && !session.isEmpty && !target.tabId.isEmpty {
                                                store.openTerminal(session: session, tabId: target.tabId, title: shortTitle)
                                            }
                                        }
                                    }
                                }
                            }
                        }

                        if logs.needsConfirm == true {
                            HStack(spacing: 8) {
                                Text("确认：\(logs.confirmPrompt ?? "[y/N]")")
                                    .font(.caption.weight(.medium))
                                    .foregroundColor(.orange)
                                    .lineLimit(2)
                                Spacer()
                                ActionPillButton(title: "确认 (Y)", tint: .accentColor, variant: .primary, size: .compact) {
                                    Task { await sendConfirm("y") }
                                }
                                ActionPillButton(title: "拒绝 (N)", variant: .destructive, size: .compact) {
                                    Task { await sendConfirm("n") }
                                }
                            }
                            .padding(8)
                            .background(Color.orange.opacity(0.10))
                            .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                        }
                    }
                    .padding(.horizontal, 16)
                    .padding(.bottom, 12)
                }

                Divider()

                ScrollViewReader { scrollProxy in
                    ScrollView {
                        VStack(alignment: .leading, spacing: 0) {
                            let content = viewMode == 0
                                ? (logs?.logText ?? (loading ? "正在加载日志..." : "暂无日志输出"))
                                : (logs?.paneText?.isEmpty == false ? logs?.paneText ?? "" : "Tmux 会话暂无快照或已结束")
                            Text(content)
                                .font(.system(size: 11.5, design: .monospaced))
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .padding(12)
                                .textSelection(.enabled)
                            Color.clear
                                .frame(height: 1)
                                .id("log_bottom")
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(AlwaysBounceVerticalAnchor())
                    }
                    .alwaysBounceVertically()
                    .reliableRefreshable {
                        await loadLogs(silent: true)
                    }
                    .simultaneousGesture(
                        DragGesture(minimumDistance: 12)
                            .onChanged { value in
                                if value.translation.height > 12 {
                                    followBottom = false
                                }
                            }
                    )
                    .overlay(alignment: .bottomTrailing) {
                        if !followBottom {
                            Button {
                                followBottom = true
                                withAnimation(.easeOut(duration: 0.2)) {
                                    scrollProxy.scrollTo("log_bottom", anchor: .bottom)
                                }
                            } label: {
                                Label("最新", systemImage: "chevron.down")
                                    .font(.caption.weight(.medium))
                                    .padding(.horizontal, 10)
                                    .padding(.vertical, 6)
                                    .background(.ultraThinMaterial, in: Capsule())
                            }
                            .padding(12)
                        }
                    }
                    .onChange(of: logs?.logText) { _ in
                        if followBottom {
                            DispatchQueue.main.async {
                                scrollProxy.scrollTo("log_bottom", anchor: .bottom)
                            }
                        }
                    }
                    .onChange(of: logs?.paneText) { _ in
                        if followBottom {
                            DispatchQueue.main.async {
                                scrollProxy.scrollTo("log_bottom", anchor: .bottom)
                            }
                        }
                    }
                    .onChange(of: viewMode) { _ in
                        followBottom = true
                        DispatchQueue.main.async {
                            scrollProxy.scrollTo("log_bottom", anchor: .bottom)
                        }
                    }
                    .onChange(of: tailLines) { _ in
                        followBottom = true
                    }
                }
                .background(Color(UIColor.secondarySystemBackground))
            }
            .navigationTitle(target.title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
                ToolbarItemGroup(placement: .navigationBarTrailing) {
                    Button {
                        let text = viewMode == 0 ? (logs?.logText ?? "") : (logs?.paneText ?? "")
                        if !text.isEmpty {
                            UIPasteboard.general.string = text
                            store.showToast(.success, title: "已复制日志内容")
                        }
                    } label: {
                        Image(systemName: "doc.on.doc")
                    }
                    .disabled((viewMode == 0 ? logs?.logText : logs?.paneText)?.isEmpty != false)

                    Menu {
                        ForEach([200, 500, 1000, -1], id: \.self) { count in
                            Button {
                                tailLines = count
                            } label: {
                                let itemLabel = count == -1 ? "全部日志" : "最近 \(count) 行"
                                if tailLines == count {
                                    Label(itemLabel, systemImage: "checkmark")
                                } else {
                                    Text(itemLabel)
                                }
                            }
                        }
                    } label: {
                        Text(tailLines == -1 ? "全部" : "\(tailLines)行")
                            .font(.caption.monospacedDigit())
                    }
                }
            }
            .onAppear { startPolling() }
            .onChange(of: tailLines) { _ in startPolling() }
            .onDisappear { streamTask?.cancel() }
            .confirmationDialog(
                target.kind == .download ? "确认停止该批量下载？" : "确认停止该视频任务？",
                isPresented: $confirmCancel,
                titleVisibility: .visible
            ) {
                Button(target.kind == .download ? "确认停止下载" : "确认停止任务", role: .destructive) {
                    Task { await cancelCurrentTask() }
                }
                Button("取消", role: .cancel) {}
            } message: {
                if target.kind == .download {
                    Text("停止后已完成的视频和未下完的 .part 临时文件会保留，后续可点击「重试失败」继续断点下载。")
                } else {
                    Text("将优雅中断 \(target.title) (\(target.taskId))，工作目录与 .jasna-resume 断点缓存会保留，停止后可随时点击「断点续传」原地恢复。")
                }
            }
        }
    }

    private func startPolling() {
        streamTask?.cancel()
        streamDone = false
        streamTask = Task {
            if logs == nil { loading = true }
            var retryDelaySec: UInt64 = 1
            while !Task.isCancelled && !streamDone {
                do {
                    let isDownload = (target.kind == .download)
                    let currentTail = tailLines
                    let req: URLRequest
                    switch target.kind {
                    case .download:
                        req = try store.api.downloadLogsStreamRequest(session: session, batchId: target.taskId, tail: currentTail)
                    case .managed:
                        req = try store.api.managedTaskLogsStreamRequest(id: target.taskId, tail: currentTail)
                    case .task, .deploy:
                        req = try store.api.jasnaTaskLogsStreamRequest(session: session, taskId: target.taskId, tail: currentTail)
                    }

                    for try await evt in SSEClient.streamJasnaLogs(request: req, isDownload: isDownload) {
                        if Task.isCancelled { return }
                        retryDelaySec = 1
                        switch evt {
                        case .taskLogs(let res):
                            logs = res
                            loading = false
                        case .downloadLogs(let res):
                            logs = JasnaTaskLogs(
                                taskId: res.batchId,
                                tmuxAlive: res.tmuxAlive,
                                stage: res.stage,
                                progress: 0,
                                progressText: nil,
                                needsConfirm: nil,
                                confirmPrompt: nil,
                                logText: res.logText,
                                paneText: res.paneText
                            )
                            loading = false
                        case .done:
                            streamDone = true
                            loading = false
                            return
                        case .error:
                            loading = false
                        }
                    }
                } catch {
                    if Task.isCancelled { return }
                }

                if streamDone { break }
                await loadLogs(silent: true)
                loading = false
                try? await Task.sleep(nanoseconds: retryDelaySec * 1_000_000_000)
                retryDelaySec = min(6, retryDelaySec * 2)
            }
        }
    }

    private func loadLogs(silent: Bool = false) async {
        if !silent { loading = true }
        defer { if !silent { loading = false } }
        let currentTail = tailLines
        switch target.kind {
        case .download:
            if let res = try? await store.api.downloadLogs(session: session, batchId: target.taskId, tail: currentTail) {
                logs = JasnaTaskLogs(
                    taskId: res.batchId,
                    tmuxAlive: res.tmuxAlive,
                    stage: res.stage,
                    progress: 0,
                    progressText: nil,
                    needsConfirm: nil,
                    confirmPrompt: nil,
                    logText: res.logText,
                    paneText: res.paneText
                )
            }
        case .managed:
            if let res = try? await store.api.managedTaskLogs(id: target.taskId, tail: currentTail) {
                logs = res
            }
        case .task, .deploy:
            if let res = try? await store.api.jasnaTaskLogs(session: session, taskId: target.taskId, tail: currentTail) {
                logs = res
            }
        }
    }

    private func sendConfirm(_ ans: String) async {
        do {
            if target.kind == .managed {
                try await store.api.confirmManagedTask(id: target.taskId, answer: ans)
            } else {
                try await store.api.jasnaConfirmTask(session: session, taskId: target.taskId, answer: ans)
            }
            store.showToast(.success, title: "已发送确认 (\(ans.uppercased()))")
            await loadLogs()
        } catch {
            store.showToast(.error, title: "确认失败", detail: error.localizedDescription)
        }
    }

    private func cancelCurrentTask() async {
        cancelling = true
        defer { cancelling = false }
        do {
            if target.kind == .download {
                try await store.api.cancelDownload(session: session, batchId: target.taskId)
                store.showToast(.info, title: "已停止批量下载", detail: "已完成的视频与 .part 临时文件已保留")
            } else if target.kind == .managed {
                _ = try await store.api.cancelManagedTask(id: target.taskId)
                store.showToast(.info, title: "已停止任务", detail: "已发送终止指令")
                await store.refreshTaskPool()
            } else {
                try await store.api.jasnaCancelTask(session: session, taskId: target.taskId)
                store.showToast(.info, title: "已停止任务", detail: "工作目录与断点缓存已保留，可随时点击「断点续传」恢复")
            }
            await loadLogs()
            onTaskStateChanged?()
        } catch {
            store.showToast(.error, title: target.kind == .download ? "停止下载失败" : "停止任务失败", detail: error.localizedDescription)
        }
    }

    private func resumeCurrentTask() async {
        resuming = true
        defer { resuming = false }
        do {
            if target.kind == .managed {
                _ = try await store.api.retryManagedTask(id: target.taskId, payload: RetryManagedTaskRequest(mode: "resume_in_place"))
                await store.refreshTaskPool()
            } else {
                _ = try await store.api.jasnaResumeTask(session: session, taskId: target.taskId)
            }
            store.showToast(.success, title: "已从断点恢复任务")
            await loadLogs()
            onTaskStateChanged?()
        } catch {
            store.showToast(.error, title: "断点续传失败", detail: error.localizedDescription)
        }
    }
}
