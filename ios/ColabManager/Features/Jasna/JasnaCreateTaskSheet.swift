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
    @State private var inputSource = "url"
    @State private var videoURL = ""
    @State private var inputPath = "/content/input.mp4"
    @State private var outputPath = ""
    @State private var outputFormat = "mp4"

    @State private var model = "ltx-undistilled"
    @State private var autoUpload = true
    @State private var uploadMode = "rclone"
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
    @State private var showFileImporter = false
    @State private var selectedPhotoItem: PhotosPickerItem?

    private var defaultOutputPreview: String {
        let stem = JasnaHelpers.deriveStem(inputSource: inputSource, videoURL: videoURL, inputPath: inputPath)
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
                        Text("直链 URL").tag("url")
                        Text("VM 本地").tag("remote")
                        Text("手机上传").tag("upload")
                    }
                    .pickerStyle(.segmented)

                    if inputSource == "url" {
                        TextField("输入视频下载直链 URL", text: $videoURL)
                            .keyboardType(.URL)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                    } else if inputSource == "remote" {
                        HStack {
                            TextField("VM 视频路径", text: $inputPath)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                            Button("浏览") {
                                showVideoPicker = true
                            }
                            .buttonStyle(.bordered)
                        }
                    } else {
                        VStack(alignment: .leading, spacing: 10) {
                            HStack(spacing: 10) {
                                PhotosPicker(selection: $selectedPhotoItem, matching: .videos) {
                                    Label("从相册选择视频", systemImage: "photo.on.rectangle")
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
                            } else if !inputPath.isEmpty {
                                Text("已就绪：\(inputPath)")
                                    .font(.caption.monospaced())
                                    .foregroundColor(.green)
                            }
                        }
                    }
                }

                Section {
                    Picker("处理模型", selection: $model) {
                        ForEach(JasnaModelOption.all) { m in
                            VStack(alignment: .leading) {
                                Text(m.label)
                            }.tag(m.value)
                        }
                    }
                    if let opt = JasnaModelOption.all.first(where: { $0.value == model }) {
                        Text(opt.desc)
                            .font(.caption)
                            .foregroundColor(.secondary)
                    }

                    if !envActivated && model != "basicvsrpp" {
                        Label("当前设备尚未激活 LTX，建议先完成在线激活或选择 BasicVSR++。", systemImage: "exclamationmark.triangle.fill")
                            .font(.caption)
                            .foregroundColor(.orange)
                    }

                    Picker("输出封装格式", selection: $outputFormat) {
                        Text("MP4 (.mp4)").tag("mp4")
                        Text("MKV (.mkv)").tag("mkv")
                    }
                    .pickerStyle(.segmented)

                    TextField("自定义输出路径（留空则自动命名）", text: $outputPath)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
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
                        Stepper("LTX Overlap：\(ltxOverlap)", value: $ltxOverlap, in: 1...64)

                        Picker("VAE Encoder", selection: $vaeEncoder) {
                            Text("auto").tag("auto")
                            Text("standard").tag("standard")
                            Text("tiled").tag("tiled")
                        }
                        Picker("VAE Decoder", selection: $vaeDecoder) {
                            Text("auto").tag("auto")
                            Text("standard").tag("standard")
                            Text("tiled").tag("tiled")
                        }
                        Picker("超分放大", selection: $upscale) {
                            Text("不超分 (none)").tag("none")
                            Text("realesrgan").tag("realesrgan")
                            Text("lanczos").tag("lanczos")
                        }
                        if upscale != "none" {
                            Stepper("目标高度：\(upscaleHeight)p", value: $upscaleHeight, in: 480...4320, step: 120)
                        }
                        TextField("额外编码参数 (encoder_settings)", text: $encoderSettings)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                    }
                } footer: {
                    Text("可复用参数调整后会自动防抖保存（严格排除视频直链、VM 输入路径与自定义输出路径）。")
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
            .onChange(of: selectedPhotoItem) { item in
                if let item = item {
                    Task { await handlePickedPhoto(item) }
                }
            }
            .fileImporter(isPresented: $showFileImporter, allowedContentTypes: [.movie, .video, .data]) { res in
                if case .success(let url) = res {
                    Task { await uploadLocalVideoURL(url) }
                }
            }
            .sheet(isPresented: $showVideoPicker) {
                RemoteVideoPickerSheet(session: session) { pickedPath in
                    inputPath = pickedPath
                }
                .environmentObject(store)
            }
        }
    }

    private func hydrateFromConfig() {
        guard !hydrated, let cfg = cfgMeta?.config else {
            hydrated = true
            return
        }
        mode = cfg.defaultMode ?? "run"
        if let src = cfg.inputSource, ["url", "remote", "upload"].contains(src) {
            inputSource = src
        }
        model = cfg.defaultModel
        outputFormat = cfg.outputFormat == "mkv" ? "mkv" : "mp4"
        codec = cfg.codec
        cq = cfg.cq
        ltxFast = cfg.ltxFast
        ltxLargeCanvas = cfg.ltxLargeCanvas
        ltxOverlap = cfg.ltxOverlap
        vaeEncoder = cfg.ltxVaeEncoder
        vaeDecoder = cfg.ltxVaeDecoder
        upscale = cfg.upscale
        upscaleHeight = cfg.upscaleHeight
        encoderSettings = cfg.encoderSettings
        autoUpload = cfg.autoUpload
        uploadMode = cfg.uploadMode == "drive_mount" ? "drive_mount" : "rclone"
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
        next.driveDest = driveDest
        if let updated = try? await store.api.updateJasnaConfig(next) {
            cfgMeta = updated
        }
    }

    private func handlePickedPhoto(_ item: PhotosPickerItem) async {
        uploading = true
        uploadProgress = 0
        defer { uploading = false }
        do {
            guard let movie = try await item.loadTransferable(type: VideoFileTransferable.self) else {
                store.showToast(.error, title: "无法读取所选视频")
                return
            }
            defer { try? FileManager.default.removeItem(at: movie.url) }
            try await performUpload(movie.url)
        } catch {
            store.showToast(.error, title: "视频上传失败", detail: error.localizedDescription)
        }
    }

    private func uploadLocalVideoURL(_ url: URL) async {
        uploading = true
        uploadProgress = 0
        defer { uploading = false }
        do {
            try await performUpload(url)
        } catch {
            store.showToast(.error, title: "视频上传失败", detail: error.localizedDescription)
        }
    }

    private func performUpload(_ url: URL) async throws {
        let uploaded = try await store.api.uploadFiles(session: session, dir: "/content", fileURLs: [url]) { ratio, _, _ in
            uploadProgress = ratio
        }
        if let first = uploaded.first {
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
        let apiSource = inputSource == "url" ? "url" : "remote"
        if apiSource == "url" && videoURL.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            store.showToast(.warning, title: "请输入视频下载 URL")
            return
        }
        if apiSource == "remote" && inputPath.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            store.showToast(.warning, title: "请先选择或上传 VM 视频")
            return
        }

        submitting = true
        defer { submitting = false }

        let customOut = outputPath.trimmingCharacters(in: .whitespacesAndNewlines)
        let req = JasnaSubmitTaskRequest(
            mode: mode,
            inputSource: apiSource,
            videoURL: apiSource == "url" ? videoURL.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
            inputPath: apiSource == "remote" ? inputPath.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
            outputPath: customOut.isEmpty ? nil : customOut,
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
            driveDest: driveDest.trimmingCharacters(in: .whitespacesAndNewlines)
        )

        do {
            let task = try await store.api.jasnaSubmitTask(session: session, payload: req)
            store.showToast(.success, title: "任务已提交", detail: task.modelLabel)
            onSubmitted?(task)
            dismiss()
        } catch {
            store.showToast(.error, title: "提交失败", detail: error.localizedDescription)
        }
    }
}
