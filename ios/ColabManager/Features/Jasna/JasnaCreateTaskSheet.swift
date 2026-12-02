import SwiftUI

struct JasnaCreateTaskSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    let session: String
    @Binding var cfgMeta: JasnaConfigResponse?
    let envActivated: Bool
    var initialPresetId: String? = nil
    var defaultWorkDir: String = "/content"
    var defaultDownloadDir: String = "/content/jasna-inputs"
    var supportsDriveMount: Bool = true
    var availableGPUs: [JasnaGPUStatus] = []
    var onSubmitted: ((JasnaTaskStatus) -> Void)?

    @State private var selectedPresetId = ""
    @State private var presetNameInput = ""
    @State private var savingPreset = false
    @State private var confirmDeletePreset = false
    @State private var applyingPreset = false

    @State private var mode = "run"
    @State private var inputSource = "remote"
    @State private var inputPath = "/content/input.mp4"
    @State private var inputPaths: [String] = []
    @State private var manualBatchPath = ""
    @State private var inputDir = "/content/jasna-inputs"
    @State private var outputPath = ""
    @State private var outputDir = ""
    @State private var outputFormat = "mp4"

    @State private var model = "ltx-undistilled"
    @State private var gpuIndex = ""
    @State private var autoUpload = true
    @State private var uploadMode = "rclone"
    @State private var uploadSuffix = ".bin"
    @State private var driveDest = "gdrive:Jasna/output"
    @State private var localCopyDir = ""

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
    @State private var testingUpload = false
    @State private var showVideoPicker = false
    @State private var showMultiVideoPicker = false
    @State private var showInputDirPicker = false
    @State private var showOutputDirPicker = false

    private var presets: [JasnaTaskPreset] {
        cfgMeta?.config.taskPresets ?? []
    }

    private var resolvedWorkDir: String {
        let trimmed = defaultWorkDir.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "/content" : trimmed
    }

    private var resolvedDownloadDir: String {
        let trimmed = defaultDownloadDir.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "\(resolvedWorkDir)/jasna-inputs" : trimmed
    }

    private var defaultOutputPreview: String {
        if inputSource == "dir" {
            let trimmedOut = outputDir.trimmingCharacters(in: .whitespacesAndNewlines)
            let effectiveOutDir = trimmedOut.isEmpty ? "\(resolvedWorkDir)/jasna-jobs/<task>/outputs" : trimmedOut
            return "\(effectiveOutDir)/{original}-LTX.\(outputFormat)"
        }
        if inputSource == "batch" {
            let count = inputPaths.count
            let trimmedOut = outputDir.trimmingCharacters(in: .whitespacesAndNewlines)
            let effectiveOutDir = trimmedOut.isEmpty ? "\(resolvedWorkDir)/jasna-jobs/<task>/outputs" : trimmedOut
            let sample = inputPaths.first ?? "\(resolvedWorkDir)/video.mp4"
            let stem = JasnaHelpers.deriveStem(inputSource: "remote", videoURL: "", inputPath: sample)
            let suffix = mode == "trial" ? "-LTX-trial" : "-LTX"
            return count > 0
                ? "共 \(count) 个视频，例如 \(effectiveOutDir)/\(stem)\(suffix).\(outputFormat)"
                : "请先添加至少 1 个远程视频到顺序队列"
        }
        let stem = JasnaHelpers.deriveStem(inputSource: "remote", videoURL: "", inputPath: inputPath)
        let suffix = mode == "trial" ? "-LTX-trial" : "-LTX"
        return "\(resolvedWorkDir)/\(stem)\(suffix).\(outputFormat)"
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    if !presets.isEmpty {
                        ScrollView(.horizontal, showsIndicators: false) {
                            HStack(spacing: 8) {
                                ForEach(presets) { preset in
                                    let isSelected = selectedPresetId == preset.id
                                    ActionPillButton(
                                        title: "\(preset.name) · \(preset.model)",
                                        icon: isSelected ? "checkmark.circle.fill" : "bookmark",
                                        tint: .orange,
                                        variant: isSelected ? .primary : .neutral,
                                        size: .compact
                                    ) {
                                        applyPreset(preset)
                                    }
                                }
                            }
                            .padding(.vertical, 2)
                        }
                    }

                    TextField("输入预设名称（如：G4 高画质 + .bin）", text: $presetNameInput)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()

                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 8) {
                            ActionPillButton(
                                title: savingPreset ? "保存中..." : "保存为新预设",
                                icon: "plus",
                                tint: .orange,
                                variant: .tinted,
                                size: .compact,
                                isLoading: savingPreset
                            ) {
                                Task { await saveNewPreset() }
                            }
                            .disabled(savingPreset)

                            if !selectedPresetId.isEmpty {
                                ActionPillButton(
                                    title: "更新此预设",
                                    icon: "checkmark.circle",
                                    tint: .blue,
                                    variant: .tinted,
                                    size: .compact,
                                    isLoading: savingPreset
                                ) {
                                    Task { await updateSelectedPreset() }
                                }
                                .disabled(savingPreset)

                                ActionPillButton(
                                    title: "删除",
                                    icon: "trash",
                                    variant: .destructive,
                                    size: .compact,
                                    isLoading: savingPreset
                                ) {
                                    confirmDeletePreset = true
                                }
                                .disabled(savingPreset)

                                ActionPillButton(
                                    title: "恢复默认",
                                    icon: "arrow.uturn.backward",
                                    variant: .neutral,
                                    size: .compact
                                ) {
                                    resetToDefaults()
                                }
                            }
                        }
                        .padding(.vertical, 2)
                    }
                } header: {
                    Text("任务预设")
                } footer: {
                    Text("保存模式、目录、模型、编码与 Google Drive 上传参数，不含单次 VM 视频文件。")
                }

                Section("运行模式与输入源") {
                    Picker("运行模式", selection: $mode) {
                        Text("正式修复 (run)").tag("run")
                        Text("片段试用 (trial)").tag("trial")
                    }
                    .pickerStyle(.segmented)
                    .disabled(!envActivated)

                    if !envActivated {
                        Label("当前设备尚未完成在线激活，仅允许创建试用测速 (trial)；如需正式修复，请先在主界面完成在线激活。", systemImage: "exclamationmark.triangle.fill")
                            .font(.caption)
                            .foregroundStyle(.orange)
                    }

                    Picker("输入方式", selection: $inputSource) {
                        Text("单视频").tag("remote")
                        Text("队列").tag("batch")
                        Text("目录").tag("dir")
                    }
                    .pickerStyle(.segmented)
                    .disabled(mode == "trial")

                    if mode == "trial" {
                        Text("试用测速模式仅支持单个视频。")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }

                    if inputSource == "remote" {
                        HStack {
                            TextField("VM 视频路径", text: $inputPath)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                            Button("浏览") {
                                showVideoPicker = true
                            }
                            .buttonStyle(.bordered)
                            .lineLimit(1)
                            .fixedSize(horizontal: true, vertical: false)
                        }
                    } else if inputSource == "batch" {
                        VStack(alignment: .leading, spacing: 10) {
                            HStack(spacing: 8) {
                                Button {
                                    showMultiVideoPicker = true
                                } label: {
                                    Label("多选 VM 视频", systemImage: "checklist")
                                        .lineLimit(1)
                                }
                                .buttonStyle(.borderedProminent)
                                .fixedSize(horizontal: true, vertical: false)

                                if !inputPaths.isEmpty {
                                    Button("清空", role: .destructive) {
                                        inputPaths.removeAll()
                                    }
                                    .buttonStyle(.bordered)
                                    .lineLimit(1)
                                    .fixedSize(horizontal: true, vertical: false)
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
                                .lineLimit(1)
                                .fixedSize(horizontal: true, vertical: false)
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

                            HStack {
                                TextField("输出目录（留空自动生成）", text: $outputDir)
                                    .textInputAutocapitalization(.never)
                                    .autocorrectionDisabled()
                                Button("浏览") {
                                    showOutputDirPicker = true
                                }
                                .buttonStyle(.bordered)
                                .lineLimit(1)
                                .fixedSize(horizontal: true, vertical: false)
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
                                .lineLimit(1)
                                .fixedSize(horizontal: true, vertical: false)
                            }

                            HStack {
                                TextField("输出目录（留空自动生成）", text: $outputDir)
                                    .textInputAutocapitalization(.never)
                                    .autocorrectionDisabled()
                                Button("浏览") {
                                    showOutputDirPicker = true
                                }
                                .buttonStyle(.bordered)
                                .lineLimit(1)
                                .fixedSize(horizontal: true, vertical: false)
                            }

                            Text("原生目录模式仅加载一次模型，逐片导出后触发上传。")
                                .font(.caption)
                                .foregroundStyle(.secondary)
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

                    Picker("输出封装格式", selection: $outputFormat) {
                        Text("MP4 (.mp4)").tag("mp4")
                        Text("MKV (.mkv)").tag("mkv")
                    }
                    .pickerStyle(.segmented)

                    if availableGPUs.count > 1 {
                        Picker("执行 GPU", selection: $gpuIndex) {
                            Text("自动分配").tag("")
                            ForEach(Array(availableGPUs.enumerated()), id: \.offset) { offset, gpu in
                                let idxText = String(gpu.index ?? offset)
                                Text("#\(idxText) \(gpu.name)").tag(idxText)
                            }
                        }
                    }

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

                Section("输出归档与上传") {
                    Picker("输出处理方式", selection: $uploadMode) {
                        Text("仅本地保存").tag("none")
                        Text("本地目录归档").tag("local_dir")
                        Text("rclone 上传").tag("rclone")
                        if supportsDriveMount || uploadMode == "drive_mount" {
                            Text("Drive 挂载盘").tag("drive_mount")
                        }
                    }

                    if uploadMode == "local_dir" {
                        TextField("归档目标目录 (local_copy_dir)", text: $localCopyDir)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                    } else if uploadMode == "rclone" || uploadMode == "drive_mount" {
                        TextField("目标路径 (如 gdrive:Jasna/output)", text: $driveDest)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()

                        TextField("上传前修改后缀（留空不修改，如 .bin）", text: $uploadSuffix)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                    }

                    if uploadMode != "none" {
                        Button {
                            Task { await testUploadChannel() }
                        } label: {
                            HStack {
                                Label(uploadMode == "local_dir" ? "检测归档目录" : "测试上传通道", systemImage: "checkmark.icloud")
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
                        Stepper("画质 CQ：\(cq)", value: $cq, in: 1...(codec == "av1" ? 63 : 51))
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
                    .disabled(submitting || (!envActivated && mode != "trial"))
                }
            }
            .onAppear { hydrateFromConfig() }
            .onChange(of: mode) { nextMode in
                if !envActivated && nextMode != "trial" {
                    mode = "trial"
                    if !model.hasPrefix("ltx") {
                        model = "ltx-undistilled"
                    }
                    return
                }
                if nextMode == "trial" && !model.hasPrefix("ltx") {
                    model = "ltx-undistilled"
                }
                if nextMode == "trial" && inputSource != "remote" {
                    inputSource = "remote"
                }
                scheduleAutoSave()
            }
            .onChange(of: inputSource) { nextSource in
                if mode == "trial" && nextSource != "remote" {
                    inputSource = "remote"
                    return
                }
                scheduleAutoSave()
            }
            .onChange(of: model) { _ in scheduleAutoSave() }
            .onChange(of: outputFormat) { _ in scheduleAutoSave() }
            .onChange(of: gpuIndex) { _ in scheduleAutoSave() }
            .onChange(of: autoUpload) { _ in scheduleAutoSave() }
            .onChange(of: uploadMode) { nextUploadMode in
                autoUpload = nextUploadMode != "none"
                if hydrated && !applyingPreset, let cfg = cfgMeta?.config {
                    if nextUploadMode == "drive_mount" {
                        driveDest = cfg.driveMountDir
                    } else if nextUploadMode == "rclone" {
                        driveDest = cfg.driveDest
                    } else if nextUploadMode == "local_dir" && localCopyDir.isEmpty {
                        localCopyDir = cfg.localCopyDir
                    }
                }
                scheduleAutoSave()
            }
            .onChange(of: uploadSuffix) { _ in scheduleAutoSave() }
            .onChange(of: driveDest) { _ in scheduleAutoSave() }
            .onChange(of: localCopyDir) { _ in scheduleAutoSave() }
            .onChange(of: codec) { nextCodec in
                let maxCQ = nextCodec == "av1" ? 63 : 51
                if cq > maxCQ {
                    cq = maxCQ
                }
                scheduleAutoSave()
            }
            .onChange(of: cq) { _ in scheduleAutoSave() }
            .onChange(of: ltxFast) { _ in scheduleAutoSave() }
            .onChange(of: ltxLargeCanvas) { _ in scheduleAutoSave() }
            .onChange(of: ltxOverlap) { _ in scheduleAutoSave() }
            .onChange(of: vaeEncoder) { _ in scheduleAutoSave() }
            .onChange(of: vaeDecoder) { _ in scheduleAutoSave() }
            .onChange(of: upscale) { _ in scheduleAutoSave() }
            .onChange(of: upscaleHeight) { _ in scheduleAutoSave() }
            .onChange(of: encoderSettings) { _ in scheduleAutoSave() }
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
            .confirmationDialog(
                "确认删除选中的任务预设？",
                isPresented: $confirmDeletePreset,
                titleVisibility: .visible
            ) {
                Button("确认删除预设", role: .destructive) {
                    Task { await deleteSelectedPreset() }
                }
                Button("取消", role: .cancel) {}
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
            inputPath = "\(resolvedWorkDir)/input.mp4"
            inputDir = resolvedDownloadDir
            if !supportsDriveMount {
                uploadMode = "none"
                autoUpload = false
            }
            if !envActivated {
                mode = "trial"
                if !model.hasPrefix("ltx") {
                    model = "ltx-undistilled"
                }
            }
            if mode == "trial" {
                inputSource = "remote"
            }
            hydrated = true
            return
        }
        if let presetId = initialPresetId, !presetId.isEmpty,
           let target = cfg.taskPresets.first(where: { $0.id == presetId }) {
            applyPreset(target)
            hydrated = true
            return
        }
        applyConfigDefaults(cfg)
        hydrated = true
    }

    private func applyConfigDefaults(_ cfg: JasnaConfig) {
        autoSaveTask?.cancel()
        applyingPreset = true
        let nextMode = !envActivated ? "trial" : (cfg.defaultMode == "trial" ? "trial" : "run")
        mode = nextMode
        if nextMode == "trial" {
            inputSource = "remote"
        } else if let src = cfg.inputSource, ["remote", "batch", "dir"].contains(src) {
            inputSource = src
        } else {
            inputSource = "remote"
        }
        if inputPath == "/content/input.mp4" || inputPath.isEmpty {
            inputPath = "\(resolvedWorkDir)/input.mp4"
        }
        let cfgDL = cfg.downloadDir.trimmingCharacters(in: .whitespacesAndNewlines)
        inputDir = (cfgDL.isEmpty || (!supportsDriveMount && cfgDL == "/content/jasna-inputs"))
            ? resolvedDownloadDir
            : cfgDL
        outputDir = ""
        let rawModel = cfg.defaultModel.isEmpty ? "ltx-undistilled" : cfg.defaultModel
        model = (nextMode == "trial" && !rawModel.hasPrefix("ltx")) ? "ltx-undistilled" : rawModel
        gpuIndex = cfg.gpuIndex
        outputFormat = cfg.outputFormat == "mkv" ? "mkv" : "mp4"
        let nextCodec = ["hevc", "h264", "av1"].contains(cfg.codec) ? cfg.codec : "hevc"
        codec = nextCodec
        let maxCQ = nextCodec == "av1" ? 63 : 51
        cq = cfg.cq > 0 ? min(maxCQ, max(1, cfg.cq)) : 20
        ltxFast = cfg.ltxFast
        ltxLargeCanvas = cfg.ltxLargeCanvas
        ltxOverlap = [17, 25, 33, 41, 49].contains(cfg.ltxOverlap) ? cfg.ltxOverlap : 17
        vaeEncoder = ["auto", "full", "half", "max"].contains(cfg.ltxVaeEncoder) ? cfg.ltxVaeEncoder : "auto"
        vaeDecoder = ["auto", "full", "half", "max"].contains(cfg.ltxVaeDecoder) ? cfg.ltxVaeDecoder : "auto"
        upscale = ["none", "span", "realplksr", "rtx-super-res"].contains(cfg.upscale) ? cfg.upscale : "none"
        upscaleHeight = [1080, 1440, 2160].contains(cfg.upscaleHeight) ? cfg.upscaleHeight : 1080
        encoderSettings = cfg.encoderSettings
        var resolvedMode = ["none", "local_dir", "rclone", "drive_mount"].contains(cfg.uploadMode) ? cfg.uploadMode : "rclone"
        if !supportsDriveMount && resolvedMode == "drive_mount" {
            resolvedMode = "none"
        }
        if !cfg.autoUpload && resolvedMode == "rclone" && !supportsDriveMount {
            resolvedMode = "none"
        }
        uploadMode = resolvedMode
        autoUpload = resolvedMode != "none"
        uploadSuffix = cfg.uploadSuffix
        driveDest = resolvedMode == "drive_mount" ? cfg.driveMountDir : cfg.driveDest
        localCopyDir = cfg.localCopyDir
        selectedPresetId = ""
        presetNameInput = ""
        DispatchQueue.main.async { applyingPreset = false }
    }

    private func applyPreset(_ preset: JasnaTaskPreset) {
        autoSaveTask?.cancel()
        applyingPreset = true
        let nextMode = !envActivated ? "trial" : (preset.mode == "trial" ? "trial" : "run")
        mode = nextMode
        inputSource = nextMode == "trial" ? "remote" : (["remote", "batch", "dir"].contains(preset.inputSource) ? preset.inputSource : "remote")
        let trimmedInDir = preset.inputDir.trimmingCharacters(in: .whitespacesAndNewlines)
        let defaultInDir = cfgMeta?.config.downloadDir.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        inputDir = !trimmedInDir.isEmpty ? trimmedInDir : (!defaultInDir.isEmpty ? defaultInDir : resolvedDownloadDir)
        outputDir = preset.outputDir.trimmingCharacters(in: .whitespacesAndNewlines)
        let rawModel = preset.model.isEmpty ? "ltx-undistilled" : preset.model
        model = (nextMode == "trial" && !rawModel.hasPrefix("ltx")) ? "ltx-undistilled" : rawModel
        gpuIndex = preset.gpuIndex
        outputFormat = preset.outputFormat == "mkv" ? "mkv" : "mp4"
        let nextCodec = ["hevc", "h264", "av1"].contains(preset.codec) ? preset.codec : "hevc"
        codec = nextCodec
        let maxCQ = nextCodec == "av1" ? 63 : 51
        cq = preset.cq > 0 ? min(maxCQ, max(1, preset.cq)) : 20
        ltxFast = preset.ltxFast
        ltxLargeCanvas = preset.ltxLargeCanvas
        ltxOverlap = [17, 25, 33, 41, 49].contains(preset.ltxOverlap) ? preset.ltxOverlap : 17
        vaeEncoder = ["auto", "full", "half", "max"].contains(preset.ltxVaeEncoder) ? preset.ltxVaeEncoder : "auto"
        vaeDecoder = ["auto", "full", "half", "max"].contains(preset.ltxVaeDecoder) ? preset.ltxVaeDecoder : "auto"
        upscale = ["none", "span", "realplksr", "rtx-super-res"].contains(preset.upscale) ? preset.upscale : "none"
        upscaleHeight = [1080, 1440, 2160].contains(preset.upscaleHeight) ? preset.upscaleHeight : 1080
        encoderSettings = preset.encoderSettings
        var resolvedMode = ["none", "local_dir", "rclone", "drive_mount"].contains(preset.uploadMode) ? preset.uploadMode : "rclone"
        if !supportsDriveMount && resolvedMode == "drive_mount" {
            resolvedMode = "none"
        }
        uploadMode = resolvedMode
        autoUpload = resolvedMode != "none" && preset.autoUpload
        uploadSuffix = preset.uploadSuffix
        if !preset.driveDest.isEmpty {
            driveDest = preset.driveDest
        } else if let cfg = cfgMeta?.config {
            driveDest = uploadMode == "drive_mount" ? cfg.driveMountDir : cfg.driveDest
        }
        localCopyDir = preset.localCopyDir
        selectedPresetId = preset.id
        presetNameInput = preset.name
        DispatchQueue.main.async { applyingPreset = false }
    }

    private func resetToDefaults() {
        guard let cfg = cfgMeta?.config else { return }
        applyConfigDefaults(cfg)
        store.showToast(.info, title: "已恢复默认任务参数")
    }

    private func validatePresetDirs() -> String? {
        let trimIn = inputDir.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimOut = outputDir.trimmingCharacters(in: .whitespacesAndNewlines)
        let normTrim: (String) -> String = { s in
            guard s.count > 1 else { return s }
            var trimmed = s
            while trimmed.count > 1 && trimmed.hasSuffix("/") {
                trimmed.removeLast()
            }
            return trimmed
        }
        if inputSource == "dir" && !trimIn.isEmpty {
            if !trimIn.hasPrefix("/") || normTrim(trimIn) == "/" {
                return "输入目录必须是以 / 开头的有效远端路径且不能为根目录 /"
            }
        }
        if (inputSource == "dir" || inputSource == "batch") && !trimOut.isEmpty {
            if !trimOut.hasPrefix("/") || normTrim(trimOut) == "/" {
                return "输出目录必须是以 / 开头的有效远端路径且不能为根目录 /"
            }
        }
        if inputSource == "dir" && !trimIn.isEmpty && !trimOut.isEmpty && normTrim(trimIn) == normTrim(trimOut) {
            return "输出目录不能与输入目录相同"
        }
        return nil
    }

    private func buildPresetFromForm(id: String, name: String) -> JasnaTaskPreset {
        let safeSource = ["remote", "batch", "dir"].contains(inputSource) ? inputSource : "remote"
        let safeMode = mode == "trial" ? "trial" : "run"
        let safeModel = (safeMode == "trial" && !model.hasPrefix("ltx")) ? "ltx-undistilled" : model
        let maxCQ = codec == "av1" ? 63 : 51
        let safeCQ = min(maxCQ, max(1, cq))
        return JasnaTaskPreset(
            id: id,
            name: name.trimmingCharacters(in: .whitespacesAndNewlines),
            mode: safeMode,
            inputSource: safeSource,
            inputDir: safeSource == "dir" ? inputDir.trimmingCharacters(in: .whitespacesAndNewlines) : "",
            outputDir: (safeSource == "dir" || safeSource == "batch") ? outputDir.trimmingCharacters(in: .whitespacesAndNewlines) : "",
            model: safeModel,
            outputFormat: outputFormat == "mkv" ? "mkv" : "mp4",
            codec: codec,
            cq: safeCQ,
            ltxFast: ltxFast,
            ltxLargeCanvas: ltxLargeCanvas,
            ltxOverlap: ltxOverlap,
            ltxVaeEncoder: vaeEncoder,
            ltxVaeDecoder: vaeDecoder,
            upscale: upscale,
            upscaleHeight: upscaleHeight,
            encoderSettings: encoderSettings.trimmingCharacters(in: .whitespacesAndNewlines),
            autoUpload: uploadMode != "none",
            uploadMode: ["none", "local_dir", "rclone", "drive_mount"].contains(uploadMode) ? uploadMode : "rclone",
            uploadSuffix: uploadSuffix.trimmingCharacters(in: .whitespacesAndNewlines),
            driveDest: driveDest.trimmingCharacters(in: .whitespacesAndNewlines),
            localCopyDir: localCopyDir.trimmingCharacters(in: .whitespacesAndNewlines),
            gpuIndex: gpuIndex.trimmingCharacters(in: .whitespacesAndNewlines)
        )
    }

    private func persistPresetsList(_ nextPresets: [JasnaTaskPreset], nextSelectedId: String, nextSelectedName: String, toastTitle: String) async {
        autoSaveTask?.cancel()
        savingPreset = true
        defer { savingPreset = false }
        var next = cfgMeta?.config ?? JasnaConfig()
        next.licenseCode = ""
        next.rcloneConfig = ""
        next.taskPresets = nextPresets
        do {
            let updated = try await store.api.updateJasnaConfig(next, clearLicenseCode: false, clearRcloneConfig: false)
            cfgMeta = updated
            let savedList = updated.config.taskPresets
            var resolvedId = ""
            if !nextSelectedId.isEmpty {
                if savedList.contains(where: { $0.id == nextSelectedId }) {
                    resolvedId = nextSelectedId
                } else if !nextSelectedName.isEmpty,
                          let matched = savedList.last(where: { $0.name == nextSelectedName.trimmingCharacters(in: .whitespacesAndNewlines) }) {
                    resolvedId = matched.id
                }
            }
            selectedPresetId = resolvedId
            store.showToast(.success, title: toastTitle)
        } catch {
            store.showToast(.error, title: "保存预设失败", detail: error.localizedDescription)
        }
    }

    private func saveNewPreset() async {
        if let dirErr = validatePresetDirs() {
            store.showToast(.warning, title: "预设目录无效", detail: dirErr)
            return
        }
        let trimmed = presetNameInput.trimmingCharacters(in: .whitespacesAndNewlines)
        let name = trimmed.isEmpty ? "\(model) (\(outputFormat))" : trimmed
        let suffix = String(UUID().uuidString.prefix(4)).lowercased()
        let id = "p_\(Int(Date().timeIntervalSince1970 * 1000))_\(suffix)"
        let nextPresets = presets + [buildPresetFromForm(id: id, name: name)]
        presetNameInput = name
        await persistPresetsList(nextPresets, nextSelectedId: id, nextSelectedName: name, toastTitle: "已保存新预设「\(name)」")
    }

    private func updateSelectedPreset() async {
        guard !selectedPresetId.isEmpty else { return }
        if let dirErr = validatePresetDirs() {
            store.showToast(.warning, title: "预设目录无效", detail: dirErr)
            return
        }
        let existing = presets.first(where: { $0.id == selectedPresetId })
        let trimmed = presetNameInput.trimmingCharacters(in: .whitespacesAndNewlines)
        let name = trimmed.isEmpty ? (existing?.name ?? "\(model) (\(outputFormat))") : trimmed
        let nextPresets = presets.map { item in
            item.id == selectedPresetId ? buildPresetFromForm(id: selectedPresetId, name: name) : item
        }
        presetNameInput = name
        await persistPresetsList(nextPresets, nextSelectedId: selectedPresetId, nextSelectedName: name, toastTitle: "已更新预设「\(name)」")
    }

    private func deleteSelectedPreset() async {
        guard !selectedPresetId.isEmpty else { return }
        let target = presets.first(where: { $0.id == selectedPresetId })
        let nextPresets = presets.filter { $0.id != selectedPresetId }
        presetNameInput = ""
        await persistPresetsList(nextPresets, nextSelectedId: "", nextSelectedName: "", toastTitle: "已删除预设「\(target?.name ?? selectedPresetId)」")
    }

    private func scheduleAutoSave() {
        guard hydrated, !applyingPreset else { return }
        autoSaveTask?.cancel()
        autoSaveTask = Task {
            try? await Task.sleep(nanoseconds: 600_000_000)
            guard !Task.isCancelled else { return }
            await saveReusableConfig()
        }
    }

    private func saveReusableConfig() async {
        guard !savingPreset else { return }
        var next = cfgMeta?.config ?? JasnaConfig()
        next.licenseCode = ""
        next.rcloneConfig = ""
        next.defaultMode = envActivated ? mode : (cfgMeta?.config.defaultMode ?? "run")
        next.inputSource = (mode == "trial") ? (cfgMeta?.config.inputSource ?? inputSource) : inputSource
        next.defaultModel = (mode == "trial" && !model.hasPrefix("ltx")) ? "ltx-undistilled" : model
        next.outputFormat = outputFormat
        next.codec = codec
        let maxCQ = codec == "av1" ? 63 : 51
        next.cq = min(maxCQ, max(1, cq))
        next.ltxFast = ltxFast
        next.ltxLargeCanvas = ltxLargeCanvas
        next.ltxOverlap = ltxOverlap
        next.ltxVaeEncoder = vaeEncoder
        next.ltxVaeDecoder = vaeDecoder
        next.upscale = upscale
        next.upscaleHeight = upscaleHeight
        next.encoderSettings = encoderSettings.trimmingCharacters(in: .whitespacesAndNewlines)
        next.gpuIndex = gpuIndex.trimmingCharacters(in: .whitespacesAndNewlines)
        next.autoUpload = uploadMode != "none"
        next.uploadMode = uploadMode
        next.uploadSuffix = uploadSuffix.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedLocalCopy = localCopyDir.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedLocalCopy.isEmpty {
            next.localCopyDir = trimmedLocalCopy
        }
        let trimmedDest = driveDest.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedDest.isEmpty {
            if uploadMode == "drive_mount" {
                next.driveMountDir = trimmedDest
            } else if uploadMode == "rclone" {
                next.driveDest = trimmedDest
            }
        }
        if let updated = try? await store.api.updateJasnaConfig(next, clearLicenseCode: false, clearRcloneConfig: false, includeTaskPresets: false) {
            cfgMeta = updated
        }
    }

    private func testUploadChannel() async {
        testingUpload = true
        defer { testingUpload = false }
        do {
            let trimmedDest = driveDest.trimmingCharacters(in: .whitespacesAndNewlines)
            let trimmedLocalCopy = localCopyDir.trimmingCharacters(in: .whitespacesAndNewlines)
            let res = try await store.api.jasnaTestUpload(
                session: session,
                uploadMode: uploadMode,
                driveDest: uploadMode == "rclone" ? trimmedDest : nil,
                driveMountDir: uploadMode == "drive_mount" ? trimmedDest : nil,
                localCopyDir: uploadMode == "local_dir" ? trimmedLocalCopy : nil
            )
            store.showToast(res.ok ? .success : .warning, title: res.ok ? "上传/归档通道正常" : "通道检测异常", detail: res.message)
        } catch {
            store.showToast(.error, title: "通道检测失败", detail: error.localizedDescription)
        }
    }

    private func submitTask() async {
        if !envActivated && mode != "trial" {
            store.showToast(.warning, title: "当前设备尚未完成在线激活", detail: "未激活状态下仅允许创建试用测速 (trial)，请先在主界面完成在线激活")
            return
        }
        let trimmedPath = inputPath.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedInDir = inputDir.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedOutDir = outputDir.trimmingCharacters(in: .whitespacesAndNewlines)
        let customOut = outputPath.trimmingCharacters(in: .whitespacesAndNewlines)

        let effectiveSource = (mode == "trial") ? "remote" : (["remote", "batch", "dir"].contains(inputSource) ? inputSource : "remote")
        if mode == "trial" && inputSource != "remote" {
            store.showToast(.warning, title: "试用测速仅支持单个视频")
            return
        }

        if effectiveSource == "remote" && trimmedPath.isEmpty {
            store.showToast(.warning, title: "请先选择 VM 视频")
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
            outputDir: (effectiveSource == "dir" || effectiveSource == "batch") && !trimmedOutDir.isEmpty ? trimmedOutDir : nil,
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
            encoderSettings: encoderSettings.trimmingCharacters(in: .whitespacesAndNewlines),
            autoUpload: uploadMode != "none",
            uploadMode: uploadMode,
            uploadSuffix: uploadSuffix.trimmingCharacters(in: .whitespacesAndNewlines),
            driveDest: driveDest.trimmingCharacters(in: .whitespacesAndNewlines),
            localCopyDir: localCopyDir.trimmingCharacters(in: .whitespacesAndNewlines),
            gpuIndex: gpuIndex.trimmingCharacters(in: .whitespacesAndNewlines)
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
