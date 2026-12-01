import SwiftUI

struct JasnaTaskLogsSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    let session: String
    let task: JasnaTaskStatus

    @State private var logs: JasnaTaskLogs?
    @State private var viewMode = 0 // 0 = logs, 1 = tmux pane
    @State private var loading = false
    @State private var pollTask: Task<Void, Never>?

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
                    HStack(spacing: 10) {
                        StatusBadge(
                            text: JasnaHelpers.stageLabel(logs.stage ?? task.stage),
                            color: logs.tmuxAlive ? .green : .secondary
                        )
                        Text(JasnaHelpers.formatPct(logs.progress))
                            .font(.caption.monospacedDigit().weight(.semibold))
                        Spacer()
                        if logs.tmuxAlive {
                            Button {
                                dismiss()
                                store.openTerminal(session: session, tabId: task.tabId, title: "Jasna-\(task.id.prefix(6))")
                            } label: {
                                Label("附着终端", systemImage: "terminal")
                                    .font(.caption.weight(.semibold))
                            }
                            .buttonStyle(.bordered)
                        }
                    }
                    .padding(.horizontal)
                    .padding(.bottom, 8)

                    if logs.needsConfirm == true {
                        HStack {
                            Text("确认：\(logs.confirmPrompt ?? "[y/N]")")
                                .font(.caption.weight(.medium))
                                .foregroundColor(.orange)
                            Spacer()
                            Button("Y") { Task { await sendConfirm("y") } }
                                .buttonStyle(.borderedProminent)
                                .controlSize(.small)
                            Button("N", role: .destructive) { Task { await sendConfirm("n") } }
                                .buttonStyle(.bordered)
                                .controlSize(.small)
                        }
                        .padding(.horizontal)
                        .padding(.bottom, 8)
                    }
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
            .navigationTitle("任务详情日志")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
                ToolbarItem(placement: .navigationBarTrailing) {
                    Button {
                        Task { await loadLogs() }
                    } label: {
                        Image(systemName: "arrow.clockwise")
                    }
                }
            }
            .onAppear { startPolling() }
            .onDisappear { pollTask?.cancel() }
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
        if let res = try? await store.api.jasnaTaskLogs(session: session, taskId: task.id, tail: 300) {
            logs = res
        }
    }

    private func sendConfirm(_ ans: String) async {
        do {
            try await store.api.jasnaConfirmTask(session: session, taskId: task.id, answer: ans)
            store.showToast(.success, title: "已发送确认 (\(ans.uppercased()))")
            await loadLogs()
        } catch {
            store.showToast(.error, title: "确认失败", detail: error.localizedDescription)
        }
    }
}
