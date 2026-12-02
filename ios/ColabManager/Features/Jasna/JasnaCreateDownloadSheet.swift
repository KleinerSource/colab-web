import SwiftUI

struct JasnaCreateDownloadSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    let session: String
    let defaultDir: String
    let defaultConcurrency: Int
    var onSubmitted: ((DownloadBatchStatus) -> Void)?

    @State private var rawURLs = ""
    @State private var targetDir = "/content/jasna-inputs"
    @State private var concurrency = 2
    @State private var skipExisting = true
    @State private var ffprobeCheck = true
    @State private var submitting = false
    @State private var showDirPicker = false

    private var presetDirs: [String] {
        var list: [String] = []
        let trimmedDefault = defaultDir.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedDefault.isEmpty {
            list.append(trimmedDefault)
        }
        for d in ["/content/jasna-inputs", "/content/videos", "/content/drive/MyDrive/Jasna/input"] {
            if !list.contains(d) {
                list.append(d)
            }
        }
        return list
    }

    private var parsedLines: (valid: [DownloadItemInput], invalidCount: Int) {
        var valid: [DownloadItemInput] = []
        var invalid = 0
        for raw in rawURLs.components(separatedBy: .newlines) {
            let line = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            if line.isEmpty || line.hasPrefix("#") { continue }
            let parts = line.split(separator: "|", maxSplits: 1, omittingEmptySubsequences: false)
            let urlPart = String(parts[0]).trimmingCharacters(in: .whitespacesAndNewlines)
            let namePart = parts.count > 1 ? String(parts[1]).trimmingCharacters(in: .whitespacesAndNewlines) : ""
            if let url = URL(string: urlPart),
               let scheme = url.scheme?.lowercased(),
               (scheme == "http" || scheme == "https"),
               url.host != nil,
               !urlPart.contains(where: { $0.isWhitespace }) {
                valid.append(DownloadItemInput(url: urlPart, fileName: namePart.isEmpty ? nil : namePart))
            } else {
                invalid += 1
            }
        }
        return (valid, invalid)
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextEditor(text: $rawURLs)
                        .font(.caption.monospaced())
                        .frame(minHeight: 130)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()

                    HStack {
                        let parsed = parsedLines
                        Text("有效 \(parsed.valid.count) 条")
                            .font(.caption.monospacedDigit())
                            .foregroundColor(parsed.valid.isEmpty ? .secondary : .green)
                        if parsed.invalidCount > 0 {
                            Text("· 无效 \(parsed.invalidCount) 条")
                                .font(.caption.monospacedDigit())
                                .foregroundColor(.red)
                        }
                        Spacer()
                        if !rawURLs.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                            Button("清空", role: .destructive) {
                                rawURLs = ""
                            }
                            .font(.caption)
                        }
                    }
                } header: {
                    Text("视频下载直链（每行一条）")
                } footer: {
                    Text("支持 URL 或 `URL | 自定义文件名.mp4`，单批最多 50 条。若当前已有下载队列运行中，将自动并入同一队列。")
                }

                Section("远端保存目录与并发") {
                    HStack {
                        TextField("远端目录 (如 /content/jasna-inputs)", text: $targetDir)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                        Button("浏览") {
                            showDirPicker = true
                        }
                        .buttonStyle(.bordered)
                        .lineLimit(1)
                        .fixedSize(horizontal: true, vertical: false)
                    }

                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 6) {
                            ForEach(presetDirs, id: \.self) { dir in
                                ActionPillButton(
                                    title: dir,
                                    tint: .blue,
                                    variant: targetDir == dir ? .tinted : .neutral,
                                    size: .compact
                                ) {
                                    targetDir = dir
                                }
                            }
                        }
                    }

                    Picker("并发下载线程", selection: $concurrency) {
                        ForEach(1...4, id: \.self) { n in
                            Text("\(n) 线程并发").tag(n)
                        }
                    }

                    Toggle("跳过已存在文件", isOn: $skipExisting)
                    Toggle("校验视频流 (ffprobe)", isOn: $ffprobeCheck)
                }
            }
            .navigationTitle("新建批量视频下载")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        Task { await submit() }
                    } label: {
                        if submitting {
                            ProgressView()
                        } else {
                            Text("下载 (\(parsedLines.valid.count))")
                                .fontWeight(.semibold)
                        }
                    }
                    .disabled(submitting || parsedLines.valid.isEmpty || parsedLines.invalidCount > 0)
                }
            }
            .onAppear {
                if !defaultDir.isEmpty { targetDir = defaultDir }
                if (1...4).contains(defaultConcurrency) { concurrency = defaultConcurrency }
            }
            .sheet(isPresented: $showDirPicker) {
                RemoteVideoPickerSheet(session: session, mode: .directory) { picked in
                    targetDir = picked
                }
                .environmentObject(store)
            }
        }
    }

    private func submit() async {
        let parsed = parsedLines
        guard !parsed.valid.isEmpty, parsed.invalidCount == 0 else { return }
        if parsed.valid.count > 50 {
            store.showToast(.warning, title: "单批最多支持 50 条视频链接")
            return
        }
        let cleanDir = targetDir.trimmingCharacters(in: .whitespacesAndNewlines)
        guard cleanDir.hasPrefix("/") else {
            store.showToast(.warning, title: "保存目录必须以 / 开头")
            return
        }

        submitting = true
        defer { submitting = false }

        let req = SubmitDownloadRequest(
            items: parsed.valid,
            targetDir: cleanDir,
            concurrency: concurrency,
            skipExisting: skipExisting,
            skipProbe: !ffprobeCheck
        )
        do {
            let res = try await store.api.submitDownload(session: session, payload: req)
            if res.merged == true {
                let added = res.addedCount ?? parsed.valid.count
                store.showToast(
                    added == 0 ? .info : .success,
                    title: added == 0 ? "链接已在当前下载队列中" : "已并入下载队列 \(res.batch.id)（新增 \(added) 项）"
                )
            } else {
                store.showToast(.success, title: "已启动批量下载 (\(res.batch.total) 个文件)", detail: res.batch.targetDir)
            }
            onSubmitted?(res.batch)
            dismiss()
        } catch {
            store.showToast(.error, title: "启动批量下载失败", detail: error.localizedDescription)
        }
    }
}
