import SwiftUI

struct JasnaLogTarget: Identifiable {
    let id: String
    let taskId: String
    let tabId: String
    let initialStage: String
    let title: String
    let localOnly: Bool

    init(task: JasnaTaskStatus) {
        self.id = task.id
        self.taskId = task.id
        self.tabId = task.tabId
        self.initialStage = task.stage
        self.title = task.modelLabel.isEmpty ? "任务日志" : task.modelLabel
        self.localOnly = task.localOnly == true
    }

    init(deploy: JasnaDeployStatus) {
        self.id = "deploy"
        self.taskId = "deploy"
        self.tabId = deploy.tabId.isEmpty ? "deploy" : deploy.tabId
        self.initialStage = deploy.stage
        self.title = "Jasna 部署日志"
        self.localOnly = false
    }
}

struct JasnaTaskLogsSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    let session: String
    let target: JasnaLogTarget
    var onTaskStateChanged: (() -> Void)? = nil

    @State private var logs: JasnaTaskLogs?
    @State private var viewMode = 0 // 0 = logs, 1 = tmux pane
    @State private var loading = false
    @State private var pollTask: Task<Void, Never>?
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
                    VStack(alignment: .leading, spacing: 10) {
                        HStack(spacing: 8) {
                            StatusBadge(
                                text: JasnaHelpers.stageLabel(currentStage),
                                color: logs.tmuxAlive ? .green : .secondary,
                                dot: logs.tmuxAlive
                            )
                            Text(JasnaHelpers.formatPct(logs.progress))
                                .font(.subheadline.monospacedDigit().weight(.bold))
                                .foregroundColor(.primary)
                            Spacer()
                            if logs.tmuxAlive {
                                Text("实时轮询 (3s)")
                                    .font(.caption2)
                                    .foregroundColor(.secondary)
                            }
                        }

                        LinearProgressTrack(
                            progress: logs.progress / 100.0,
                            tint: logs.tmuxAlive ? .accentColor : .secondary,
                            height: 5
                        )

                        let hasStop = target.taskId != "deploy" && logs.tmuxAlive
                        let hasResume = target.taskId != "deploy" && !logs.tmuxAlive && !target.localOnly && (currentStage == "failed" || currentStage == "cancelled")
                        let hasAttach = logs.tmuxAlive

                        if hasStop || hasResume || hasAttach {
                            ScrollView(.horizontal, showsIndicators: false) {
                                HStack(spacing: 8) {
                                    if hasStop {
                                        ActionPillButton(
                                            title: cancelling ? "停止中..." : "停止任务",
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
                                            let shortTitle = target.taskId == "deploy" ? "Jasna部署" : "Jasna-\(target.taskId.prefix(6))"
                                            store.openTerminal(session: session, tabId: target.tabId, title: shortTitle)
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

                ScrollView {
                    let content = viewMode == 0
                        ? (logs?.logText ?? (loading ? "正在加载日志..." : "暂无日志输出"))
                        : (logs?.paneText?.isEmpty == false ? logs?.paneText ?? "" : "Tmux 会话暂无快照或已结束")
                    Text(content)
                        .font(.system(size: 11.5, design: .monospaced))
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(12)
                        .textSelection(.enabled)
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

                    Button {
                        Task { await loadLogs() }
                    } label: {
                        Image(systemName: "arrow.clockwise")
                    }
                }
            }
            .onAppear { startPolling() }
            .onDisappear { pollTask?.cancel() }
            .confirmationDialog(
                "确认停止该视频任务？",
                isPresented: $confirmCancel,
                titleVisibility: .visible
            ) {
                Button("确认停止任务", role: .destructive) {
                    Task { await cancelCurrentTask() }
                }
                Button("取消", role: .cancel) {}
            } message: {
                Text("将优雅中断 \(target.title) (\(target.taskId))，工作目录与 .jasna-resume 断点缓存会保留，停止后可随时点击「断点续传」原地恢复。")
            }
        }
    }

    private func startPolling() {
        pollTask?.cancel()
        pollTask = Task {
            await loadLogs()
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 3_000_000_000)
                if Task.isCancelled { break }
                await loadLogs(silent: true)
            }
        }
    }

    private func loadLogs(silent: Bool = false) async {
        if !silent { loading = true }
        defer { if !silent { loading = false } }
        if let res = try? await store.api.jasnaTaskLogs(session: session, taskId: target.taskId, tail: 300) {
            logs = res
        }
    }

    private func sendConfirm(_ ans: String) async {
        do {
            try await store.api.jasnaConfirmTask(session: session, taskId: target.taskId, answer: ans)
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
            try await store.api.jasnaCancelTask(session: session, taskId: target.taskId)
            store.showToast(.info, title: "已停止任务", detail: "工作目录与断点缓存已保留，可随时点击「断点续传」恢复")
            await loadLogs()
            onTaskStateChanged?()
        } catch {
            store.showToast(.error, title: "停止任务失败", detail: error.localizedDescription)
        }
    }

    private func resumeCurrentTask() async {
        resuming = true
        defer { resuming = false }
        do {
            _ = try await store.api.jasnaResumeTask(session: session, taskId: target.taskId)
            store.showToast(.success, title: "已从断点恢复任务")
            await loadLogs()
            onTaskStateChanged?()
        } catch {
            store.showToast(.error, title: "断点续传失败", detail: error.localizedDescription)
        }
    }
}
