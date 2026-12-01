import SwiftUI
import UniformTypeIdentifiers

struct EphemeralJobsView: View {
    @EnvironmentObject private var store: AppStore

    @State private var showCreateSheet = false
    @State private var selectedJob: Job?

    private var runJobs: [Job] {
        store.jobs.filter { $0.type == "run" }
    }

    var body: some View {
        List {
            if runJobs.isEmpty {
                Section {
                    EmptyStateView(
                        icon: "play.square",
                        title: "暂无一次性任务",
                        message: "按需租用 CPU/GPU/TPU 执行脚本，执行完毕后自动销毁释放实例（可选 keep 保活）。",
                        actionTitle: "发起一次性任务",
                        action: { showCreateSheet = true }
                    )
                }
            } else {
                Section("任务记录 (\(runJobs.count))") {
                    ForEach(runJobs) { job in
                        Button {
                            selectedJob = job
                        } label: {
                            let meta = StatusBadge.forJobStatus(job.status)
                            HStack {
                                VStack(alignment: .leading, spacing: 3) {
                                    Text(job.title.isEmpty ? "colab run" : job.title)
                                        .font(.subheadline.weight(.semibold))
                                        .foregroundColor(.primary)
                                    Text("创建于 \(DateFormatters.formatShort(job.createdAt))")
                                        .font(.caption2)
                                        .foregroundColor(.secondary)
                                }
                                Spacer()
                                StatusBadge(text: meta.label, color: meta.color, icon: meta.icon)
                            }
                        }
                    }
                }
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle("一次性任务")
        .navigationBarTitleDisplayMode(.inline)
        .refreshable {
            await Task { await store.refreshJobsOnly() }.value
        }
        .toolbar {
            ToolbarItem(placement: .navigationBarTrailing) {
                Button {
                    showCreateSheet = true
                } label: {
                    Image(systemName: "plus.circle.fill")
                }
            }
        }
        .sheet(isPresented: $showCreateSheet) {
            CreateEphemeralJobSheet { job in
                selectedJob = job
            }
            .environmentObject(store)
        }
        .sheet(item: $selectedJob) { job in
            JobLogSheet(jobId: job.id)
                .environmentObject(store)
        }
    }
}

private struct CreateEphemeralJobSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    let onCreated: (Job) -> Void

    @State private var presetID = "T4"
    @State private var highMem = false
    @State private var keepAlive = false
    @State private var timeoutSec: Double = 120
    @State private var scriptArgsText = ""
    @State private var code = "import sys, platform\nprint('Python:', platform.python_version())\nprint('Args:', sys.argv[1:])"
    @State private var selectedFileURL: URL?
    @State private var showFileImporter = false
    @State private var submitting = false

    private var selectedPreset: HardwarePreset {
        HardwarePreset.preset(for: presetID)
    }

    var body: some View {
        NavigationStack {
            Form {
                Section("按需算力规格") {
                    Picker("硬件", selection: $presetID) {
                        ForEach(HardwarePreset.all) { p in
                            Text("\(p.label) (\(p.rateLabel))").tag(p.id)
                        }
                    }
                    Toggle("High-RAM", isOn: $highMem)
                        .disabled(selectedPreset.singleShape)
                    Toggle("结束后保留实例 (--keep)", isOn: $keepAlive)
                    Stepper("超时：\(Int(timeoutSec)) 秒", value: $timeoutSec, in: 15...3600, step: 15)
                }

                Section("脚本与参数") {
                    TextField("sys.argv 参数 (空格分隔)", text: $scriptArgsText)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()

                    if let fileURL = selectedFileURL {
                        HStack {
                            Label(fileURL.lastPathComponent, systemImage: "doc.fill")
                            Spacer()
                            Button("清除", role: .destructive) { selectedFileURL = nil }
                        }
                    } else {
                        TextEditor(text: $code)
                            .font(.system(size: 13, design: .monospaced))
                            .frame(minHeight: 160)
                            .autocorrectionDisabled()
                            .textInputAutocapitalization(.never)
                    }
                    Button {
                        showFileImporter = true
                    } label: {
                        Label("上传本地 .py 脚本", systemImage: "doc.badge.plus")
                    }
                }
            }
            .navigationTitle("新建一次性任务")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        Task { await submit() }
                    } label: {
                        if submitting { ProgressView() } else { Text("运行").fontWeight(.semibold) }
                    }
                    .disabled(submitting)
                }
            }
            .fileImporter(isPresented: $showFileImporter, allowedContentTypes: [.pythonScript, .data]) { res in
                if case .success(let url) = res { selectedFileURL = url }
            }
        }
    }

    private func submit() async {
        submitting = true
        defer { submitting = false }

        let args = scriptArgsText
            .split(whereSeparator: { $0.isWhitespace })
            .map(String.init)
        let effectiveHighMem = selectedPreset.singleShape ? false : highMem

        do {
            let job: Job
            if let fileURL = selectedFileURL {
                job = try await store.api.runEphemeralFile(
                    fileURL: fileURL,
                    session: nil,
                    gpu: selectedPreset.gpu,
                    tpu: selectedPreset.tpu,
                    highMem: effectiveHighMem,
                    keep: keepAlive,
                    timeoutSec: timeoutSec,
                    env: [:],
                    scriptArgs: args
                )
            } else {
                let req = RunEphemeralRequest(
                    session: nil,
                    gpu: selectedPreset.gpu,
                    tpu: selectedPreset.tpu,
                    highMem: effectiveHighMem,
                    keep: keepAlive,
                    timeoutSec: timeoutSec,
                    env: nil,
                    code: code,
                    scriptArgs: args.isEmpty ? nil : args
                )
                job = try await store.api.runEphemeral(payload: req)
            }
            await store.refreshJobsOnly()
            dismiss()
            onCreated(job)
        } catch {
            store.showToast(.error, title: "提交失败", detail: error.localizedDescription)
        }
    }
}
