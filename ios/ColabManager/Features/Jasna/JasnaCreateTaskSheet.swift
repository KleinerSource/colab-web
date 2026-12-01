import PhotosUI
import SwiftUI
import UniformTypeIdentifiers

struct VideoFileTransferable: Transferable {
    let url: URL

    static var transferRepresentation: some TransferRepresentation {
        FileRepresentation(contentType: .movie) { item in
            SentTransferredFile(item.url)
        } importing: { received in
            let ext = received.file.pathExtension.isEmpty ? "mp4" : received.file.pathExtension
            let dest = FileManager.default.temporaryDirectory
                .appendingPathComponent("jasna_pick_\(UUID().uuidString).\(ext)")
            try FileManager.default.copyItem(at: received.file, to: dest)
            return Self(url: dest)
        }
    }
}

struct JasnaCreateTaskSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    let session: String
    @Binding var cfgMeta: JasnaConfigResponse?
    let envActivated: Bool
    var onSubmitted: ((JasnaTaskStatus) -> Void)?

    @State private var mode = "run"
    @State private var inputSource = "remote"
    @State private var inputPath = "/content/input.mp4"
    @State private var inputPaths: [String] = []
    @State private var manualBatchPath = ""
    @State private var inputDir = "/content"
    @State private var outputPath = ""
    @State private var outputDir = ""
    @State private var outputFormat = "mp4"

    @State private var model = "ltx-undistilled"
    @State private var autoUpload = true
    @State private var uploadMode = "rclone"
    @State private var uploadSuffix = ".bin"
    @State private var driveDest = "gdrive:Jasna/output"

    @State private var advancedOpen = false
    @State private var codec = "hevc"
    @State private var cq = 20
    @State private var ltxFast = false
    @State private var ltxLargeCanvas = false
    @State private var ltxOverlap = 17
    @State private var vaeEncoder = "auto"
    @State private var vaeDecoder = "auto"
    @State private var upscale = "none"
    @State private var upscaleHeight = 1080
    @State private var encoderSettings = ""

    @State private var hydrated = false
    @State private var autoSaveTask: Task<Void, Never>?
    @State private var submitting = false
    @State private var uploading = false
    @State private var uploadProgress: Double = 0
    @State private var testingUpload = false
    @State private var showVideoPicker = false
    @State private var showMultiVideoPicker = false
    @State private var showInputDirPicker = false
    @State private var showOutputDirPicker = false
    @State private var showFileImporter = false
    @State private var selectedPhotoItems: [PhotosPickerItem] = []

    private var defaultOutputPreview: String {
        if inputSource == "dir" {
            let trimmedIn = inputDir.trimmingCharacters(in: .whitespacesAndNewlines)
            let trimmedOut = outputDir.trimmingCharacters(in: .whitespacesAndNewlines)
            let effectiveOutDir = trimmedOut.isEmpty ? trimmedIn : trimmedOut
            return "\(effectiveOutDir)/{original}-LTX.\(outputFormat)"
        }
        if inputSource == "batch" {
            let count = inputPaths.count
            let sample = inputPaths.first ?? "/content/video.mp4"
            let stem = JasnaHelpers.deriveStem(inputSource: "remote", videoURL: "", inputPath: sample)
            let suffix = mode == "trial" ? "-LTX-trial" : "-LTX"
            return count > 0
                ? "共 \(count) 个视频，例如 /content/\(stem)\(suffix).\(outputFormat)"
                : "请先添加至少 1 个 VM 视频到顺序队列"
        }
        let stem = JasnaHelpers.deriveStem(inputSource: "remote", videoURL: "", inputPath: inputPath)
        let suffix = mode == "trial" ? "-LTX-trial" : "-LTX"
        return "/content/\(stem)\(suffix).\(outputFormat)"
    }

    var body: some View {
        NavigationStack {
            Form {
                Section("运行模式与输入源") {
                    Picker("运行模式", selection: $mode) {
                        Text("正式修复 (run)").tag("run")
                        Text("片段试用 (trial)").tag("trial")
                    }
                    .pickerStyle(.segmented)

                    Picker("输入方式", selection: $inputSource) {
                        Text("单视频").tag("remote")
                        Text("队列").tag("batch")
                        Text("目录").tag("dir")
                        Text("上传").tag("upload")
                    }
                    .pickerStyle(.segmented)

                    if inputSource == "remote" {
                        HStack {
                            TextField("VM 视频路径", text: $inputPath)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                            Button("浏览") {
                                showVideoPicker = true
                            }
                            .buttonStyle(.bordered)
                        }
                    } else if inputSource == "batch" {
                        VStack(alignment: .leading, spacing: 10) {
                            HStack(spacing: 8) {
                                Button {
                                    showMultiVideoPicker = true
                                } label: {
                                    Label("多选 VM 视频", systemImage: "checklist")
                                }
                                .buttonStyle(.borderedProminent)

                                if !inputPaths.isEmpty {
                                    Button("清空", role: .destructive) {
                                        inputPaths.removeAll()
                                    }
                                    .buttonStyle(.bordered)
                                }
                            }

                            HStack(spacing: 8) {
                                TextField("手动追加 VM 路径", text: $manualBatchPath)
                                    .textInputAutocapitalization(.never)
                                    .autocorrectionDisabled()
                                Button("添加") {
                                    addBatchPath(manualBatchPath)
                                    manualBatchPath = ""
                                }
                                .buttonStyle(.bordered)
                                .disabled(manualBatchPath.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                            }

                            if inputPaths.isEmpty {
                                Text("队列为空，最多支持 50 个视频按顺序修复并逐个自动上传。")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            } else {
                                Text("已加入 \(inputPaths.count) / 50 个视频：")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                ForEach(Array(inputPaths.enumerated()), id: \.offset) { idx, path in
                                    HStack(spacing: 6) {
                                        Text("\(idx + 1).")
                                            .font(.caption.monospacedDigit())
                                            .foregroundStyle(.secondary)
                                        Text(path)
                                            .font(.caption.monospaced())
                                            .lineLimit(1)
                                            .truncationMode(.middle)
                                        Spacer()
                                        if idx > 0 {
                                            Button {
                                                inputPaths.swapAt(idx, idx - 1)
                                            } label: {
                                                Image(systemName: "arrow.up")
                                            }
                                            .buttonStyle(.borderless)
                                        }
                                        if idx < inputPaths.count - 1 {
                                            Button {
                                                inputPaths.swapAt(idx, idx + 1)
                                            } label: {
                                                Image(systemName: "arrow.down")
                                            }
                                            .buttonStyle(.borderless)
                                        }
                                        Button(role: .destructive) {
                                            inputPaths.remove(at: idx)
                                        } label: {
                                            Image(systemName: "xmark.circle.fill")
                                        }
                                        .buttonStyle(.borderless)
                                    }
                                }
                            }
                        }
                    } else if inputSource == "dir" {
                        VStack(alignment: .leading, spacing: 10) {
                            HStack {
                                TextField("输入目录 (VM)", text: $inputDir)
                                    .textInputAutocapitalization(.never)
                                    .autocorrectionDisabled()
                                Button("选目录") {
                                    showInputDirPicker = true
                                }
                                .buttonStyle(.bordered)
                            }

                            HStack {
                                TextField("输出目录（留空同输入目录）", text: $outputDir)
                                    .textInputAutocapitalization(.never)
                                    .autocorrectionDisabled()
                                Button("浏览") {
                                    showOutputDirPicker = true
                                }
                                .buttonStyle(.bordered)
                            }

                            Text("原生目录模式仅加载一次模型，逐片导出后触发上传。")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    } else {
                        VStack(alignment: .leading, spacing: 10) {
                            HStack(spacing: 10) {
                                PhotosPicker(selection: $selectedPhotoItems, maxSelectionCount: 20, matching: .videos) {
                                    Label("从相册多选视频", systemImage: "photo.on.rectangle")
                                }
                                .buttonStyle(.bordered)

                                Button {
                                    showFileImporter = true
                                } label: {
                                    Label("文件 App", systemImage: "folder")
                                }
                                .buttonStyle(.bordered)
                            }
                            .disabled(uploading)

                            if uploading {
                                ProgressView(value: uploadProgress) {
                                    Text("正在流式上传至 /content (\(Int(uploadProgress * 100))%)")
                                        .font(.caption)
                                }
                            } else if inputPaths.count > 1 {
                                Text("已上传 \(inputPaths.count) 个视频，将按顺序队列提交。")
                                    .font(.caption)
                                    .foregroundStyle(.green)
                            } else if !inputPath.isEmpty {
                                Text("已就绪：\(inputPath)")
                                    .font(.caption.monospaced())
                                    .foregroundStyle(.green)
                            }
                        }
                    }
                }

                Section {
                    Picker("处理模型", selection: $model) {
                        ForEach(JasnaModelOption.all) { m in
                            Text(m.label).tag(m.value)
                        }
                    }
                    if let opt = JasnaModelOption.all.first(where: { $0.value == model }) {
                        Text(opt.desc)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }

                    if !envActivated && model != "basicvsrpp" {
                        Label("当前设备尚未激活 LTX，建议先完成在线激活或选择 BasicVSR++。", systemImage: "exclamationmark.triangle.fill")
                            .font(.caption)
                            .foregroundStyle(.orange)
                    }

                    Picker("输出封装格式", selection: $outputFormat) {
                        Text("MP4 (.mp4)").tag("mp4")
                        Text("MKV (.mkv)").tag("mkv")
                    }
                    .pickerStyle(.segmented)

                    if inputSource != "dir" && inputSource != "batch" {
                        TextField("自定义输出路径（留空则自动命名）", text: $outputPath)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                    }
                } header: {
                    Text("模型与输出")
                } footer: {
                    Text("默认输出：\(defaultOutputPreview)")
                }

                Section("Google Drive 自动上传") {
                    Toggle("完成后自动上传 Google Drive", isOn: $autoUpload)
                    if autoUpload {
                        Picker("上传通道", selection: $uploadMode) {
                            Text("rclone").tag("rclone")
                            Text("Drive 挂载盘").tag("drive_mount")
                        }
                        .pickerStyle(.segmented)

                        TextField("目标路径 (如 gdrive:Jasna/output)", text: $driveDest)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()

                        TextField("上传前修改后缀（留空不修改，如 .bin）", text: $uploadSuffix)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()

                        Button {
                            Task { await testUploadChannel() }
                        } label: {
                            HStack {
                                Label("测试上传通道", systemImage: "checkmark.icloud")
                                if testingUpload {
                                    Spacer()
                                    ProgressView()
                                }
                            }
                        }
                        .disabled(testingUpload)
                    }
                }

                Section {
                    DisclosureGroup("高级 LTX / 超分 / 编码参数", isExpanded: $advancedOpen) {
                        Picker("视频编码器", selection: $codec) {
                            Text("HEVC (H.265)").tag("hevc")
                            Text("H.264").tag("h264")
                            Text("AV1").tag("av1")
                        }
                        Stepper("画质 CQ：\(cq)", value: $cq, in: 10...40)
                        Toggle("LTX Fast 模式", isOn: $ltxFast)
                        Toggle("LTX Large Canvas", isOn: $ltxLargeCanvas)

                        Picker("LTX Overlap", selection: $ltxOverlap) {
                            ForEach([17, 25, 33, 41, 49], id: \.self) { overlap in
                                Text("\(overlap) 帧").tag(overlap)
                            }
                        }

                        Picker("VAE Encoder", selection: $vaeEncoder) {
                            Text("auto").tag("auto")
                            Text("full").tag("full")
                            Text("half").tag("half")
                            Text("max").tag("max")
                        }
                        Picker("VAE Decoder", selection: $vaeDecoder) {
                            Text("auto").tag("auto")
                            Text("full").tag("full")
                            Text("half").tag("half")
                            Text("max").tag("max")
                        }
                        Picker("超分放大", selection: $upscale) {
                            Text("不超分 (none)").tag("none")
                            Text("SPAN").tag("span")
                            Text("RealPLKSR").tag("realplksr")
                            Text("RTX Super Res").tag("rtx-super-res")
                        }
                        if upscale != "none" {
                            Picker("目标高度", selection: $upscaleHeight) {
                                Text("1080p").tag(1080)
                                Text("1440p").tag(1440)
                                Text("2160p").tag(2160)
                            }
                        }
                        TextField("额外编码参数 (encoder_settings)", text: $encoderSettings)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                    }
                } footer: {
                    Text("可复用参数调整后会自动防抖保存（严格排除 VM 输入/输出路径与队列列表）。")
                }
            }
            .navigationTitle("新建 Jasna 任务")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        Task { await submitTask() }
                    } label: {
                        if submitting { ProgressView() } else { Text("提交").fontWeight(.semibold) }
                    }
                    .disabled(submitting || uploading)
                }
            }
            .onAppear { hydrateFromConfig() }
            .onChange(of: mode) { _ in scheduleAutoSave() }
            .onChange(of: inputSource) { _ in scheduleAutoSave() }
            .onChange(of: model) { _ in scheduleAutoSave() }
            .onChange(of: outputFormat) { _ in scheduleAutoSave() }
            .onChange(of: autoUpload) { _ in scheduleAutoSave() }
            .onChange(of: uploadMode) { _ in scheduleAutoSave() }
            .onChange(of: uploadSuffix) { _ in scheduleAutoSave() }
            .onChange(of: driveDest) { _ in scheduleAutoSave() }
            .onChange(of: codec) { _ in scheduleAutoSave() }
            .onChange(of: cq) { _ in scheduleAutoSave() }
            .onChange(of: ltxFast) { _ in scheduleAutoSave() }
            .onChange(of: ltxLargeCanvas) { _ in scheduleAutoSave() }
            .onChange(of: ltxOverlap) { _ in scheduleAutoSave() }
            .onChange(of: vaeEncoder) { _ in scheduleAutoSave() }
            .onChange(of: vaeDecoder) { _ in scheduleAutoSave() }
            .onChange(of: upscale) { _ in scheduleAutoSave() }
            .onChange(of: upscaleHeight) { _ in scheduleAutoSave() }
            .onChange(of: encoderSettings) { _ in scheduleAutoSave() }
            .onChange(of: selectedPhotoItems) { items in
                if !items.isEmpty {
                    Task { await handlePickedPhotos(items) }
                }
            }
            .fileImporter(
                isPresented: $showFileImporter,
                allowedContentTypes: [.movie, .video, .data],
                allowsMultipleSelection: true
            ) { res in
                if case .success(let urls) = res, !urls.isEmpty {
                    Task { await uploadLocalVideoURLs(urls) }
                }
            }
            .sheet(isPresented: $showVideoPicker) {
                RemoteVideoPickerSheet(session: session, mode: .singleFile) { pickedPath in
                    inputPath = pickedPath
                }
                .environmentObject(store)
            }
            .sheet(isPresented: $showMultiVideoPicker) {
                RemoteVideoPickerSheet(
                    session: session,
                    mode: .multiFile,
                    initialSelectedPaths: inputPaths,
                    onSelectMultiple: { pickedPaths in
                        mergeIntoQueue(pickedPaths)
                    }
                )
                .environmentObject(store)
            }
            .sheet(isPresented: $showInputDirPicker) {
                RemoteVideoPickerSheet(session: session, mode: .directory) { pickedDir in
                    inputDir = pickedDir
                }
                .environmentObject(store)
            }
            .sheet(isPresented: $showOutputDirPicker) {
                RemoteVideoPickerSheet(session: session, mode: .directory) { pickedDir in
                    outputDir = pickedDir
                }
                .environmentObject(store)
            }
        }
    }

    private func addBatchPath(_ raw: String) {
        let clean = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !clean.isEmpty else { return }
        if !inputPaths.contains(clean) && inputPaths.count < 50 {
            inputPaths.append(clean)
        }
    }

    private func mergeIntoQueue(_ paths: [String]) {
        for path in paths {
            addBatchPath(path)
        }
    }

    private func hydrateFromConfig() {
        guard !hydrated, let cfg = cfgMeta?.config else {
            hydrated = true
            return
        }
        mode = cfg.defaultMode ?? "run"
        if let src = cfg.inputSource, ["remote", "batch", "dir", "upload"].contains(src) {
            inputSource = src
        } else {
            inputSource = "remote"
        }
        model = cfg.defaultModel
        outputFormat = cfg.outputFormat == "mkv" ? "mkv" : "mp4"
        codec = cfg.codec
        cq = cfg.cq
        ltxFast = cfg.ltxFast
        ltxLargeCanvas = cfg.ltxLargeCanvas
        ltxOverlap = [17, 25, 33, 41, 49].contains(cfg.ltxOverlap) ? cfg.ltxOverlap : 17
        vaeEncoder = ["auto", "full", "half", "max"].contains(cfg.ltxVaeEncoder) ? cfg.ltxVaeEncoder : "auto"
        vaeDecoder = ["auto", "full", "half", "max"].contains(cfg.ltxVaeDecoder) ? cfg.ltxVaeDecoder : "auto"
        upscale = ["none", "span", "realplksr", "rtx-super-res"].contains(cfg.upscale) ? cfg.upscale : "none"
        upscaleHeight = [1080, 1440, 2160].contains(cfg.upscaleHeight) ? cfg.upscaleHeight : 1080
        encoderSettings = cfg.encoderSettings
        autoUpload = cfg.autoUpload
        uploadMode = cfg.uploadMode == "drive_mount" ? "drive_mount" : "rclone"
        uploadSuffix = cfg.uploadSuffix
        driveDest = cfg.driveDest
        hydrated = true
    }

    private func scheduleAutoSave() {
        guard hydrated else { return }
        autoSaveTask?.cancel()
        autoSaveTask = Task {
            try? await Task.sleep(nanoseconds: 600_000_000)
            guard !Task.isCancelled else { return }
            await saveReusableConfig()
        }
    }

    private func saveReusableConfig() async {
        var next = cfgMeta?.config ?? JasnaConfig()
        next.defaultMode = mode
        next.inputSource = inputSource
        next.defaultModel = model
        next.outputFormat = outputFormat
        next.codec = codec
        next.cq = cq
        next.ltxFast = ltxFast
        next.ltxLargeCanvas = ltxLargeCanvas
        next.ltxOverlap = ltxOverlap
        next.ltxVaeEncoder = vaeEncoder
        next.ltxVaeDecoder = vaeDecoder
        next.upscale = upscale
        next.upscaleHeight = upscaleHeight
        next.encoderSettings = encoderSettings
        next.autoUpload = autoUpload
        next.uploadMode = uploadMode
        next.uploadSuffix = uploadSuffix.trimmingCharacters(in: .whitespacesAndNewlines)
        next.driveDest = driveDest
        if let updated = try? await store.api.updateJasnaConfig(next) {
            cfgMeta = updated
        }
    }

    private func handlePickedPhotos(_ items: [PhotosPickerItem]) async {
        uploading = true
        uploadProgress = 0
        defer {
            uploading = false
            selectedPhotoItems = []
        }
        var tempURLs: [URL] = []
        defer {
            for url in tempURLs {
                try? FileManager.default.removeItem(at: url)
            }
        }
        do {
            for item in items {
                if let movie = try await item.loadTransferable(type: VideoFileTransferable.self) {
                    tempURLs.append(movie.url)
                }
            }
            guard !tempURLs.isEmpty else {
                store.showToast(.error, title: "无法读取所选视频")
                return
            }
            try await performUpload(tempURLs)
        } catch {
            store.showToast(.error, title: "视频上传失败", detail: error.localizedDescription)
        }
    }

    private func uploadLocalVideoURLs(_ urls: [URL]) async {
        uploading = true
        uploadProgress = 0
        defer { uploading = false }
        var accessed: [URL] = []
        for url in urls {
            if url.startAccessingSecurityScopedResource() {
                accessed.append(url)
            }
        }
        defer {
            for url in accessed {
                url.stopAccessingSecurityScopedResource()
            }
        }
        do {
            try await performUpload(urls)
        } catch {
            store.showToast(.error, title: "视频上传失败", detail: error.localizedDescription)
        }
    }

    private func performUpload(_ urls: [URL]) async throws {
        let uploaded = try await store.api.uploadFiles(session: session, dir: "/content", fileURLs: urls) { ratio, _, _ in
            uploadProgress = ratio
        }
        if uploaded.count > 1 {
            mergeIntoQueue(uploaded)
            inputSource = "batch"
            store.showToast(.success, title: "已上传 \(uploaded.count) 个视频", detail: "已加入多视频队列")
        } else if let first = uploaded.first {
            inputPath = first
            store.showToast(.success, title: "视频已上传到 VM", detail: first)
        }
    }

    private func testUploadChannel() async {
        testingUpload = true
        defer { testingUpload = false }
        do {
            let res = try await store.api.jasnaTestUpload(session: session)
            store.showToast(res.ok ? .success : .warning, title: res.ok ? "上传通道正常" : "上传检查异常", detail: res.message)
        } catch {
            store.showToast(.error, title: "通道检测失败", detail: error.localizedDescription)
        }
    }

    private func submitTask() async {
        let trimmedPath = inputPath.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedInDir = inputDir.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedOutDir = outputDir.trimmingCharacters(in: .whitespacesAndNewlines)
        let customOut = outputPath.trimmingCharacters(in: .whitespacesAndNewlines)

        let effectiveSource: String
        if inputSource == "upload" {
            effectiveSource = inputPaths.count > 1 ? "batch" : "remote"
        } else {
            effectiveSource = inputSource
        }

        if effectiveSource == "remote" && trimmedPath.isEmpty {
            store.showToast(.warning, title: "请先选择或上传 VM 视频")
            return
        }
        if effectiveSource == "batch" && inputPaths.isEmpty {
            store.showToast(.warning, title: "请至少添加 1 个 VM 视频到队列")
            return
        }
        if effectiveSource == "dir" && trimmedInDir.isEmpty {
            store.showToast(.warning, title: "请输入 VM 输入目录路径")
            return
        }

        submitting = true
        defer { submitting = false }

        let req = JasnaSubmitTaskRequest(
            mode: mode,
            inputSource: effectiveSource,
            videoURL: nil,
            inputPath: effectiveSource == "remote" ? trimmedPath : nil,
            inputPaths: effectiveSource == "batch" ? inputPaths : nil,
            inputDir: effectiveSource == "dir" ? trimmedInDir : nil,
            outputPath: effectiveSource == "remote" && !customOut.isEmpty ? customOut : nil,
            outputDir: effectiveSource == "dir" && !trimmedOutDir.isEmpty ? trimmedOutDir : nil,
            outputPattern: nil,
            outputFormat: outputFormat,
            model: model,
            codec: codec,
            cq: cq,
            ltxFast: ltxFast,
            ltxLargeCanvas: ltxLargeCanvas,
            ltxOverlap: ltxOverlap,
            ltxVaeEncoder: vaeEncoder,
            ltxVaeDecoder: vaeDecoder,
            ltxSeed: nil,
            upscale: upscale,
            upscaleHeight: upscaleHeight,
            encoderSettings: encoderSettings.isEmpty ? nil : encoderSettings,
            autoUpload: autoUpload,
            uploadMode: uploadMode,
            uploadSuffix: uploadSuffix.trimmingCharacters(in: .whitespacesAndNewlines),
            driveDest: driveDest.trimmingCharacters(in: .whitespacesAndNewlines)
        )

        do {
            let task = try await store.api.jasnaSubmitTask(session: session, payload: req)
            if task.isWaiting {
                store.showToast(.info, title: "已加入等待队列", detail: "\(task.modelLabel) · 不占并发槽位，前序完成后自动启动")
            } else {
                store.showToast(.success, title: "任务已提交", detail: task.modelLabel)
            }
            onSubmitted?(task)
            dismiss()
        } catch {
            store.showToast(.error, title: "提交失败", detail: error.localizedDescription)
        }
    }
}
