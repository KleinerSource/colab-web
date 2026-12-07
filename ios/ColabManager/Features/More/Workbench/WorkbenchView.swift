import SwiftUI
import UniformTypeIdentifiers

struct EnvPair: Identifiable {
    let id = UUID()
    var key: String
    var value: String
}

struct WorkbenchView: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.openURL) private var openURL

    @State private var selectedSession = ""
    @State private var code = """
    import torch
    print("CUDA available:", torch.cuda.is_available())
    if torch.cuda.is_available():
        print("Device:", torch.cuda.get_device_name(0))
    """
    @State private var timeoutSec: Double = 60
    @State private var capturePlot = true
    @State private var envPairs: [EnvPair] = []
    @State private var selectedFileURL: URL?
    @State private var showFileImporter = false

    @State private var running = false
    @State private var activeJob: Job?
    @State private var showJobLogs = false

    private var activeSessions: [SessionInfo] {
        store.filteredActiveSessions.filter { $0.isColabNode }
    }

    private var selectedSessionObj: SessionInfo? {
        activeSessions.first(where: { $0.apiKey == selectedSession })
    }

    var body: some View {
        Group {
            if activeSessions.isEmpty {
                RefreshableEmptyScrollView(onRefresh: { await store.refreshAll() }) {
                    NodeRequiredEmptyStateView(
                        icon: "chevron.left.forwardslash.chevron.right",
                        title: "没有活跃 Colab 设备",
                        message: "Jupyter 代码工作台仅用于 Google Colab 实例；请先开启 Colab 扩展并登录账号，再创建实例。",
                        variant: .colab
                    )
                }
                .background(AppTheme.canvasBackground)
            } else {
                Form {
                    Section("目标设备") {
                        NodePickerMenu(
                            sessions: activeSessions,
                            allSessions: store.sessions,
                            selection: $selectedSession,
                            capability: .workbench,
                            emptyPlaceholder: "暂无可用 Colab 设备"
                        )
                        if let colabURL = selectedSessionObj?.colabConnectURL {
                            Button {
                                openURL(colabURL)
                            } label: {
                                Label("打开 Colab 官网", systemImage: "safari")
                                    .foregroundColor(.orange)
                            }
                        }
                    }

                    Section {
                        if let fileURL = selectedFileURL {
                            HStack {
                                Label(fileURL.lastPathComponent, systemImage: "doc.fill")
                                    .font(.subheadline)
                                Spacer()
                                Button("清除", role: .destructive) {
                                    selectedFileURL = nil
                                }
                                .font(.caption)
                            }
                        } else {
                            TextEditor(text: $code)
                                .font(.system(size: 13, design: .monospaced))
                                .frame(minHeight: 200)
                                .autocorrectionDisabled()
                                .textInputAutocapitalization(.never)
                        }
                        Button {
                            showFileImporter = true
                        } label: {
                            Label("改为上传 .py / .ipynb 文件", systemImage: "doc.badge.plus")
                        }
                    } header: {
                        Text("执行代码")
                    }

                    Section("运行选项") {
                        Stepper("超时限制：\(Int(timeoutSec)) 秒", value: $timeoutSec, in: 10...3600, step: 10)
                        Toggle("自动捕获 Matplotlib 绘图", isOn: $capturePlot)
                        ForEach($envPairs) { $pair in
                            HStack {
                                TextField("KEY", text: $pair.key)
                                    .textInputAutocapitalization(.never)
                                Text("=")
                                TextField("VALUE", text: $pair.value)
                                    .textInputAutocapitalization(.never)
                            }
                        }
                        .onDelete { idx in envPairs.remove(atOffsets: idx) }
                        Button {
                            envPairs.append(EnvPair(key: "", value: ""))
                        } label: {
                            Label("添加环境变量", systemImage: "plus")
                        }
                    }

                    Section {
                        Button {
                            Task { await execute() }
                        } label: {
                            HStack {
                                Spacer()
                                if running {
                                    ProgressView().padding(.trailing, 6)
                                    Text("提交中...")
                                } else {
                                    Label("执行代码", systemImage: "play.fill")
                                        .fontWeight(.semibold)
                                }
                                Spacer()
                            }
                        }
                        .disabled(running || selectedSession.isEmpty)
                    }

                    if let job = activeJob {
                        Section("最近运行") {
                            Button {
                                showJobLogs = true
                            } label: {
                                let meta = StatusBadge.forJobStatus(job.status)
                                HStack {
                                    Text(job.title)
                                        .foregroundColor(.primary)
                                    Spacer()
                                    StatusBadge(text: meta.label, color: meta.color, icon: meta.icon)
                                }
                            }
                        }
                    }
                }
                .reliableRefreshable {
                    await store.refreshSessionsOnly()
                }
            }
        }
        .navigationTitle("代码工作台")
        .navigationBarTitleDisplayMode(.inline)
        .onAppear {
            if (selectedSession.isEmpty || !activeSessions.contains(where: { $0.apiKey == selectedSession })),
               let first = activeSessions.first {
                selectedSession = first.apiKey
            }
        }
        .fileImporter(isPresented: $showFileImporter, allowedContentTypes: [.pythonScript, .json, .data]) { res in
            if case .success(let url) = res {
                selectedFileURL = url
            }
        }
        .sheet(isPresented: $showJobLogs) {
            if let job = activeJob {
                JobLogSheet(jobId: job.id) { updated in
                    activeJob = updated
                }
                .environmentObject(store)
            }
        }
    }

    private func execute() async {
        running = true
        defer { running = false }

        var envMap: [String: String] = [:]
        for p in envPairs {
            let k = p.key.trimmingCharacters(in: .whitespacesAndNewlines)
            if !k.isEmpty { envMap[k] = p.value }
        }

        do {
            let job: Job
            if let fileURL = selectedFileURL {
                job = try await store.api.execCodeFile(
                    session: selectedSession,
                    fileURL: fileURL,
                    timeoutSec: timeoutSec,
                    capturePlot: capturePlot,
                    env: envMap
                )
            } else {
                let req = ExecCodeRequest(
                    code: code,
                    timeoutSec: timeoutSec,
                    env: envMap.isEmpty ? nil : envMap,
                    capturePlot: capturePlot
                )
                job = try await store.api.execCode(session: selectedSession, payload: req)
            }
            activeJob = job
            showJobLogs = true
        } catch {
            store.showToast(.error, title: "执行失败", detail: error.localizedDescription)
        }
    }
}
