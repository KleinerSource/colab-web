import SwiftUI

struct JasnaPublishTaskSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    @Binding var cfgMeta: JasnaConfigResponse?
    let initialSession: String
    var initialDispatchMode: DispatchMode? = nil
    var initialCloneTask: ManagedTask? = nil
    var editTask: ManagedTask? = nil
    var onPublished: (([ManagedTask]) -> Void)? = nil

    @State private var titleInput = ""
    @State private var batchName = ""

    @State private var dispatchMode: DispatchMode = .auto
    @State private var targetNode = ""
    @State private var targetGPU = ""
    @State private var candidateNodes: Set<String> = []
    @State private var allowAutoReassign = true

    @State private var inputSource = "url"
    @State private var urlsText = ""
    @State private var rclonePathsText = ""
    @State private var sharedPathsText = ""
    @State private var remoteFilePath = "/content/input.mp4"
    @State private var batchPaths: [String] = []
    @State private var inputDir = "/content/jasna-inputs"
    @State private var manualBatchPath = ""
    @State private var splitMode: SplitMode = .split

    @State private var mode = "run"
    @State private var model = "ltx-undistilled"
    @State private var outputFormat = "mp4"
    @State private var codec = "hevc"
    @State private var cq = 20
    @State private var ltxFast = false
    @State private var ltxLargeCanvas = false
    @State private var ltxOverlap = 17
    @State private var vaeEncoder = "auto"
    @State private var vaeDecoder = "auto"
    @State private var ltxSeed = 0
    @State private var upscale = "none"
    @State private var upscaleHeight = 1080
    @State private var encoderSettings = ""

    @State private var autoUpload = true
    @State private var uploadSuffix = ".bin"
    @State private var cleanupStagedInput = true

    @State private var advancedOpen = false
    @State private var hydrated = false
    @State private var submitting = false
    @State private var showVideoPicker = false
    @State private var showMultiVideoPicker = false
    @State private var showInputDirPicker = false

    private var isEditing: Bool { editTask != nil }
    private var editingNodeLocal: Bool { editTask?.usesNodeLocalInput == true }

    private var candidates: [NodeScheduleCandidate] {
        store.taskPool?.nodes ?? []
    }

    private func candidateRank(_ c: NodeScheduleCandidate) -> Int {
        let ready = (mode == "trial") ? c.eligibleForTrial : c.eligibleForRun
        if ready { return 0 }
        if c.jasnaInstalled { return 1 }
        return 2
    }

    private var sortedCandidates: [NodeScheduleCandidate] {
        candidates.sorted { a, b in
            let ra = candidateRank(a)
            let rb = candidateRank(b)
            if ra != rb { return ra < rb }
            if a.online != b.online { return a.online && !b.online }
            if a.freeSlots != b.freeSlots { return a.freeSlots > b.freeSlots }
            return a.name.localizedCaseInsensitiveCompare(b.name) == .orderedAscending
        }
    }

    private var installedCandidates: [NodeScheduleCandidate] {
        sortedCandidates.filter(\.jasnaInstalled)
    }

    private var undeployedCandidates: [NodeScheduleCandidate] {
        sortedCandidates.filter { !$0.jasnaInstalled }
    }

    private var availableNodesList: [(key: String, name: String, badge: String, gpus: [JasnaGPUStatus])] {
        if !candidates.isEmpty {
            let filtered = installedCandidates.filter { $0.jasnaInstalled || (editingNodeLocal && $0.nodeKey == targetNode) }
            let list = editingNodeLocal
                ? sortedCandidates.filter { $0.jasnaInstalled || $0.nodeKey == targetNode }
                : filtered
            return list.map { c in
                let badge: String
                if !c.online {
                    badge = "离线"
                } else if c.deployBusy {
                    badge = "部署中"
                } else if !c.overviewReady {
                    badge = "探测中"
                } else if !c.jasnaInstalled {
                    badge = "未部署 Jasna"
                } else if !c.activated {
                    badge = "未激活"
                } else if c.eligibleForRun {
                    badge = "已就绪"
                } else {
                    badge = "未就绪"
                }
                return (c.nodeKey, "\(c.name) (\(badge))", badge, c.gpus)
            }
        }
        return store.sessions.filter(\.isActive).map { s in
            (s.apiKey, "\(s.name) (\(s.provider))", s.status, [])
        }
    }

    private var selectedCandidate: NodeScheduleCandidate? {
        candidates.first(where: { $0.nodeKey == targetNode })
    }

    private var selectedSessionObj: SessionInfo? {
        store.sessions.first(where: { $0.apiKey == targetNode || $0.name == targetNode })
    }

    private var nodeResolvedWorkDir: String {
        selectedCandidate?.workDir ?? selectedSessionObj?.workDir ?? ""
    }

    private var nodeResolvedDownloadDir: String {
        selectedCandidate?.downloadDir ?? selectedSessionObj?.downloadDir ?? ""
    }

    private var nodeResolvedOutputDir: String {
        selectedCandidate?.outputDir ?? selectedSessionObj?.outputDir ?? ""
    }

    private var effectiveSourceOptions: [(value: String, label: String)] {
        if dispatchMode == .pinned {
            return [
                ("url", "URL 直链"),
                ("rclone", "rclone 远端"),
                ("shared_path", "共享存储"),
                ("remote", "节点单文件"),
                ("batch", "节点多文件"),
                ("dir", "节点目录"),
            ]
        }
        return [
            ("url", "URL 直链"),
            ("rclone", "rclone 远端"),
            ("shared_path", "共享存储"),
        ]
    }

    private var parsedURLItems: [TaskInputItem] {
        urlsText
            .split(whereSeparator: \.isNewline)
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
            .map { line in
                if let sep = line.range(of: "|") {
                    let u = String(line[..<sep.lowerBound]).trimmingCharacters(in: .whitespacesAndNewlines)
                    let name = String(line[sep.upperBound...]).trimmingCharacters(in: .whitespacesAndNewlines)
                    return TaskInputItem(source: "url", url: u, fileName: name.isEmpty ? nil : name)
                }
                return TaskInputItem(source: "url", url: line)
            }
    }

    private var parsedLineItems: [TaskInputItem] {
        let raw = inputSource == "rclone" ? rclonePathsText : sharedPathsText
        return raw
            .split(whereSeparator: \.isNewline)
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
            .map { line in
                if inputSource == "rclone" {
                    return TaskInputItem(source: "rclone", rclonePath: line)
                }
                return TaskInputItem(source: "shared_path", path: line)
            }
    }

    private var multiItemCount: Int {
        switch inputSource {
        case "url": return parsedURLItems.count
        case "rclone", "shared_path": return parsedLineItems.count
        case "batch": return batchPaths.count
        default: return 1
        }
    }

    private var canSubmit: Bool {
        if submitting { return false }
        if isEditing { return true }
        if dispatchMode == .pinned && targetNode.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return false
        }
        if dispatchMode == .pool && candidateNodes.isEmpty {
            return false
        }
        switch inputSource {
        case "url": return !parsedURLItems.isEmpty
        case "rclone", "shared_path": return !parsedLineItems.isEmpty
        case "remote": return !remoteFilePath.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        case "batch": return !batchPaths.isEmpty
        case "dir": return !inputDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        default: return false
        }
    }

    var body: some View {
        NavigationStack {
            Form {
                if !isEditing {
                    dispatchPolicySection
                    inputSourceSection
                } else {
                    Section("编辑调度策略") {
                        TextField("任务标题", text: $titleInput)
                    }
                    dispatchPolicySection
                }

                inferenceParamsSection
                uploadAndCleanupSection
                advancedParamsSection
            }
            .navigationTitle(isEditing ? "编辑调度策略与参数" : "发布多节点任务")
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
                            Text(isEditing ? "保存修改" : "发布")
                                .fontWeight(.semibold)
                        }
                    }
                    .disabled(!canSubmit)
                }
            }
            .onAppear { hydrateIfNeeded() }
            .onChange(of: dispatchMode) { newMode in
                if newMode != .pinned && ["remote", "batch", "dir"].contains(inputSource) {
                    inputSource = "url"
                }
            }
            .sheet(isPresented: $showVideoPicker) {
                RemoteVideoPickerSheet(session: targetNode, mode: .singleFile) { picked in
                    remoteFilePath = picked
                }
                .environmentObject(store)
            }
            .sheet(isPresented: $showMultiVideoPicker) {
                RemoteVideoPickerSheet(
                    session: targetNode,
                    mode: .multiFile,
                    initialSelectedPaths: batchPaths,
                    onSelectMultiple: { picked in
                        for p in picked where !batchPaths.contains(p) {
                            batchPaths.append(p)
                        }
                    }
                )
                .environmentObject(store)
            }
            .sheet(isPresented: $showInputDirPicker) {
                RemoteVideoPickerSheet(session: targetNode, mode: .directory) { dir in
                    inputDir = dir
                }
                .environmentObject(store)
            }
        }
    }

    private var dispatchPolicySection: some View {
        Section {
            Picker("调度策略", selection: $dispatchMode) {
                ForEach(DispatchMode.allCases) { m in
                    Text(m.label).tag(m)
                }
            }
            .pickerStyle(.segmented)
            .disabled(editingNodeLocal)

            if editingNodeLocal {
                Text("当前任务使用节点本地文件或目录，已锁定在原节点运行，不可切换到自动分配或节点池。")
                    .font(.caption)
                    .foregroundColor(.orange)
            } else if dispatchMode != .pinned {
                Text("自动分配 / 自选节点池仅支持 URL 直链、rclone 远端或共享存储路径；输入与导出目录均由执行节点自身配置控制。")
                    .font(.caption)
                    .foregroundColor(.secondary)
            }

            if dispatchMode == .pinned {
                Picker("目标节点", selection: $targetNode) {
                    Text("请选择节点").tag("")
                    ForEach(availableNodesList, id: \.key) { item in
                        Text(item.name).tag(item.key)
                    }
                }
                .disabled(editingNodeLocal)

                if !undeployedCandidates.isEmpty {
                    Text("不可选（未部署 Jasna）：\(undeployedCandidates.map(\.name).joined(separator: "、"))")
                        .font(.caption2)
                        .foregroundColor(.secondary)
                }

                if !targetNode.isEmpty,
                   !nodeResolvedWorkDir.isEmpty || !nodeResolvedDownloadDir.isEmpty || !nodeResolvedOutputDir.isEmpty {
                    VStack(alignment: .leading, spacing: 4) {
                        Text("节点路径配置（只读，由节点控制）")
                            .font(.caption2.weight(.semibold))
                            .foregroundColor(.secondary)
                        if !nodeResolvedWorkDir.isEmpty {
                            Text("工作目录: \(nodeResolvedWorkDir)")
                                .font(.caption2.monospaced())
                                .foregroundColor(.secondary)
                        }
                        if !nodeResolvedDownloadDir.isEmpty {
                            Text("暂存目录: \(nodeResolvedDownloadDir)")
                                .font(.caption2.monospaced())
                                .foregroundColor(.secondary)
                        }
                        if !nodeResolvedOutputDir.isEmpty {
                            Text("输出目录: \(nodeResolvedOutputDir)")
                                .font(.caption2.monospaced())
                                .foregroundColor(.secondary)
                        }
                    }
                    .padding(.vertical, 4)
                }

                if let node = selectedCandidate, node.gpus.count > 1 {
                    Picker("计算显卡", selection: $targetGPU) {
                        Text("自动选择空闲 GPU").tag("")
                        ForEach(node.gpus, id: \.index) { g in
                            Text("GPU #\(g.index) · \(g.name)").tag(String(g.index))
                        }
                    }
                } else if !targetNode.isEmpty {
                    TextField("指定 GPU 编号（留空自动）", text: $targetGPU)
                        .font(.caption.monospaced())
                }
            }

            if dispatchMode == .pool {
                if sortedCandidates.isEmpty {
                    Text("暂无可选算力节点，请先连接或创建节点")
                        .font(.caption)
                        .foregroundColor(.secondary)
                } else {
                    ForEach(sortedCandidates) { c in
                        let isDisabled = !c.jasnaInstalled
                        let badgeLabel = isDisabled
                            ? (c.deployBusy ? "部署中 (不可选)" : (!c.overviewReady && c.online ? "探测中 (不可选)" : "未部署 Jasna (不可选)"))
                            : (!c.online ? "离线" : (!c.activated ? "未激活" : (c.eligibleForRun ? "已就绪" : "未就绪")))
                        Toggle(isOn: Binding(
                            get: { !isDisabled && candidateNodes.contains(c.nodeKey) },
                            set: { checked in
                                guard !isDisabled else { return }
                                if checked { candidateNodes.insert(c.nodeKey) }
                                else { candidateNodes.remove(c.nodeKey) }
                            }
                        )) {
                            HStack {
                                Text(c.name)
                                    .font(.subheadline)
                                Spacer()
                                Text(badgeLabel)
                                    .font(.caption2)
                                    .foregroundColor(c.eligibleForRun ? .green : .secondary)
                            }
                        }
                        .disabled(isDisabled)
                        .opacity(isDisabled ? 0.5 : 1.0)
                    }
                }
            }

            if dispatchMode != .pinned {
                Toggle("节点故障/超限时自动改派其他就绪节点", isOn: $allowAutoReassign)
            }
        } header: {
            Text("节点调度")
        } footer: {
            Text("新任务立即写入服务端本地中央任务池，若暂无「配置完整」的可用节点，任务会持久排队等待直到节点上线就绪。")
        }
    }

    private var inputSourceSection: some View {
        Section("影片输入源") {
            Picker("来源方式", selection: $inputSource) {
                ForEach(effectiveSourceOptions, id: \.value) { opt in
                    Text(opt.label).tag(opt.value)
                }
            }

            if inputSource == "url" {
                Text("每行一条直链，支持「URL | 自定义文件名.mp4」")
                    .font(.caption2)
                    .foregroundColor(.secondary)
                TextEditor(text: $urlsText)
                    .font(.caption.monospaced())
                    .frame(minHeight: 88)
            } else if inputSource == "rclone" {
                Text("每行一个 rclone 远端路径（如 gdrive:inputs/demo.mp4）")
                    .font(.caption2)
                    .foregroundColor(.secondary)
                TextEditor(text: $rclonePathsText)
                    .font(.caption.monospaced())
                    .frame(minHeight: 88)
            } else if inputSource == "shared_path" {
                Text("每行一个所有节点可访问的共享路径（如 /mnt/nas/a.mp4）")
                    .font(.caption2)
                    .foregroundColor(.secondary)
                TextEditor(text: $sharedPathsText)
                    .font(.caption.monospaced())
                    .frame(minHeight: 88)
            } else if inputSource == "remote" {
                HStack {
                    TextField("节点文件路径", text: $remoteFilePath)
                        .font(.caption.monospaced())
                    Button("浏览") { showVideoPicker = true }
                        .disabled(targetNode.isEmpty)
                }
            } else if inputSource == "batch" {
                HStack {
                    TextField("输入节点文件路径后添加", text: $manualBatchPath)
                        .font(.caption.monospaced())
                    Button("添加") {
                        let p = manualBatchPath.trimmingCharacters(in: .whitespacesAndNewlines)
                        if !p.isEmpty && !batchPaths.contains(p) {
                            batchPaths.append(p)
                            manualBatchPath = ""
                        }
                    }
                    Button("浏览多选") { showMultiVideoPicker = true }
                        .disabled(targetNode.isEmpty)
                }
                if !batchPaths.isEmpty {
                    ForEach(batchPaths, id: \.self) { path in
                        HStack {
                            Text(path)
                                .font(.caption2.monospaced())
                                .lineLimit(1)
                            Spacer()
                            Button(role: .destructive) {
                                batchPaths.removeAll { $0 == path }
                            } label: {
                                Image(systemName: "minus.circle.fill")
                            }
                        }
                    }
                }
            } else if inputSource == "dir" {
                HStack {
                    TextField("节点输入目录", text: $inputDir)
                        .font(.caption.monospaced())
                    Button("浏览") { showInputDirPicker = true }
                        .disabled(targetNode.isEmpty)
                }
            }

            if multiItemCount > 1 && inputSource != "dir" {
                Picker("多影片处理方式", selection: $splitMode) {
                    ForEach(SplitMode.allCases) { sm in
                        Text(sm.label).tag(sm)
                    }
                }
                TextField("批次名称（可选）", text: $batchName)
            } else if !isEditing {
                TextField("任务标题（可选，留空按文件名生成）", text: $titleInput)
            }
        }
    }

    private var inferenceParamsSection: some View {
        Section("模型与运行模式") {
            Picker("执行模式", selection: $mode) {
                Text("正式修复 (run)").tag("run")
                Text("试用测速 (trial)").tag("trial")
            }
            .pickerStyle(.segmented)

            Picker("模型", selection: $model) {
                ForEach(JasnaModelOption.all) { opt in
                    Text(opt.label).tag(opt.value)
                }
            }

            Picker("输出格式", selection: $outputFormat) {
                Text("MP4").tag("mp4")
                Text("MKV").tag("mkv")
            }
            .pickerStyle(.segmented)
        }
    }

    private var uploadAndCleanupSection: some View {
        Section("上传与暂存清理") {
            if mode == "trial" {
                Text("trial 试用测速模式仅保留临时校验结果，不执行上传或归档。")
                    .font(.caption)
                    .foregroundColor(.secondary)
            } else {
                Toggle("完成后按执行节点配置自动上传/归档", isOn: $autoUpload)
                Text(
                    autoUpload
                        ? "上传/归档通道与目录由执行节点独立配置，发布任务不携带路径或 Google Drive 挂载配置。"
                        : "导出视频将仅保留在执行节点自身的 output_dir。"
                )
                .font(.caption)
                .foregroundColor(.secondary)
                if autoUpload {
                    TextField("防拦截后缀（如 .bin，可留空）", text: $uploadSuffix)
                        .font(.caption.monospaced())
                }
            }
            Toggle("完成后清理节点拉取的暂存影片", isOn: $cleanupStagedInput)
        }
    }

    private var advancedParamsSection: some View {
        Section("编码与高级参数") {
            DisclosureGroup("编码器 / 超分 / LTX 细节", isExpanded: $advancedOpen) {
                Picker("视频编码器", selection: $codec) {
                    Text("HEVC (H.265)").tag("hevc")
                    Text("H.264").tag("h264")
                    Text("AV1").tag("av1")
                }
                Stepper("画质 CQ: \(cq)", value: $cq, in: 10...40)
                Picker("超分放大", selection: $upscale) {
                    Text("关闭 (none)").tag("none")
                    Text("RealESRGAN x2").tag("realesrgan")
                    Text("Lanczos").tag("lanczos")
                }
                if upscale != "none" {
                    Stepper("目标高度: \(upscaleHeight)p", value: $upscaleHeight, in: 480...4320, step: 120)
                }
                Toggle("LTX Fast 快速模式", isOn: $ltxFast)
                Toggle("LTX Large Canvas 大画幅", isOn: $ltxLargeCanvas)
                Stepper("LTX Overlap: \(ltxOverlap)", value: $ltxOverlap, in: 1...64)
                TextField("VAE Encoder", text: $vaeEncoder).font(.caption.monospaced())
                TextField("VAE Decoder", text: $vaeDecoder).font(.caption.monospaced())
                TextField("自定义编码参数", text: $encoderSettings).font(.caption.monospaced())
                Text("输出路径、暂存目录与磁盘安全检查均由执行节点配置自动决定。")
                    .font(.caption)
                    .foregroundColor(.secondary)
            }
        }
    }

    private func hydrateIfNeeded() {
        guard !hydrated else { return }
        hydrated = true

        if let src = editTask ?? initialCloneTask {
            titleInput = src.title
            batchName = src.batchName
            dispatchMode = DispatchMode(rawValue: src.dispatch.mode) ?? .auto
            targetNode = src.dispatch.targetNode.isEmpty ? initialSession : src.dispatch.targetNode
            targetGPU = src.dispatch.targetGPU
            candidateNodes = Set(src.dispatch.candidateNodes)
            allowAutoReassign = src.dispatch.allowAutoReassign

            inputSource = src.inputSource
            if src.inputSource == "url" {
                let items = src.inputItems.isEmpty ? (src.inputItem.map { [$0] } ?? []) : src.inputItems
                urlsText = items.map { it in
                    if let fn = it.fileName, !fn.isEmpty {
                        return "\(it.url ?? "") | \(fn)"
                    }
                    return it.url ?? ""
                }.joined(separator: "\n")
            } else if src.inputSource == "rclone" {
                let items = src.inputItems.isEmpty ? (src.inputItem.map { [$0] } ?? []) : src.inputItems
                rclonePathsText = items.compactMap(\.rclonePath).joined(separator: "\n")
            } else if src.inputSource == "shared_path" {
                let items = src.inputItems.isEmpty ? (src.inputItem.map { [$0] } ?? []) : src.inputItems
                sharedPathsText = items.compactMap(\.path).joined(separator: "\n")
            } else if src.inputSource == "remote" {
                remoteFilePath = src.inputItem?.path ?? ""
            } else if src.inputSource == "batch" {
                batchPaths = src.inputItems.compactMap(\.path)
            } else if src.inputSource == "dir" {
                inputDir = src.inputDir
            }

            let s = src.spec
            mode = s.mode
            model = s.model
            outputFormat = s.outputFormat
            codec = s.codec
            cq = s.cq
            ltxFast = s.ltxFast
            ltxLargeCanvas = s.ltxLargeCanvas
            ltxOverlap = s.ltxOverlap
            vaeEncoder = s.ltxVaeEncoder
            vaeDecoder = s.ltxVaeDecoder
            ltxSeed = s.ltxSeed
            upscale = s.upscale
            upscaleHeight = s.upscaleHeight
            encoderSettings = s.encoderSettings
            autoUpload = s.uploadMode == "none" ? false : s.autoUpload
            uploadSuffix = s.uploadSuffix
            cleanupStagedInput = s.cleanupStagedInput
            if src.usesNodeLocalInput {
                dispatchMode = .pinned
            }
            return
        }

        let installedSet = Set(installedCandidates.map(\.nodeKey))
        if candidates.isEmpty || installedSet.contains(initialSession) {
            targetNode = initialSession
        } else {
            targetNode = installedCandidates.first?.nodeKey ?? ""
        }
        candidateNodes = installedSet
        if let cfg = cfgMeta?.config {
            dispatchMode = DispatchMode(rawValue: cfg.defaultDispatchMode) ?? .auto
            splitMode = SplitMode(rawValue: cfg.defaultSplitMode) ?? .split
            cleanupStagedInput = cfg.cleanupStagedInput
            mode = cfg.defaultMode ?? "run"
            model = cfg.defaultModel
            outputFormat = cfg.outputFormat
            codec = cfg.codec
            cq = cfg.cq
            ltxFast = cfg.ltxFast
            ltxLargeCanvas = cfg.ltxLargeCanvas
            ltxOverlap = cfg.ltxOverlap
            vaeEncoder = cfg.ltxVaeEncoder
            vaeDecoder = cfg.ltxVaeDecoder
            ltxSeed = cfg.ltxSeed
            upscale = cfg.upscale
            upscaleHeight = cfg.upscaleHeight
            encoderSettings = cfg.encoderSettings
            autoUpload = cfg.autoUpload
            uploadSuffix = cfg.uploadSuffix
            if let s = cfg.inputSource, ["url", "rclone", "shared_path"].contains(s) {
                inputSource = s
            }
        }
        if let initMode = initialDispatchMode {
            dispatchMode = initMode
        }
    }

    private func submit() async {
        let installedSet = Set(installedCandidates.map(\.nodeKey))
        if dispatchMode == .pinned {
            if targetNode.isEmpty {
                store.showToast(.error, title: "请选择目标算力节点")
                return
            }
            if !editingNodeLocal, let c = candidates.first(where: { $0.nodeKey == targetNode }), !c.jasnaInstalled {
                store.showToast(.error, title: "该节点尚未部署 Jasna，禁止选择")
                return
            }
        }
        let filteredPool = candidates.isEmpty
            ? Array(candidateNodes)
            : candidateNodes.filter { installedSet.contains($0) }
        if dispatchMode == .pool && filteredPool.isEmpty {
            store.showToast(.error, title: "请至少选择一个已部署 Jasna 的算力节点")
            return
        }

        submitting = true
        defer { submitting = false }

        let policy = DispatchPolicy(
            mode: dispatchMode.rawValue,
            targetNode: dispatchMode == .pinned ? targetNode : "",
            targetGPU: dispatchMode == .pinned ? targetGPU : "",
            candidateNodes: dispatchMode == .pool ? filteredPool : [],
            allowAutoReassign: allowAutoReassign,
            maxRetries: 2
        )
        let effectiveAutoUpload = (mode == "run") && autoUpload
        let effectiveUploadMode = effectiveAutoUpload ? "" : "none"

        do {
            if let edit = editTask {
                let spec = TaskSpec(
                    mode: mode,
                    model: model,
                    modelLabel: JasnaModelOption.all.first(where: { $0.value == model })?.label ?? model,
                    outputFormat: outputFormat,
                    codec: codec,
                    cq: cq,
                    ltxFast: ltxFast,
                    ltxLargeCanvas: ltxLargeCanvas,
                    ltxOverlap: ltxOverlap,
                    ltxVaeEncoder: vaeEncoder,
                    ltxVaeDecoder: vaeDecoder,
                    ltxSeed: ltxSeed,
                    upscale: upscale,
                    upscaleHeight: upscaleHeight,
                    encoderSettings: encoderSettings,
                    autoUpload: effectiveAutoUpload,
                    uploadMode: effectiveUploadMode,
                    localCopyDir: "",
                    uploadSuffix: uploadSuffix,
                    driveDest: "",
                    outputPath: "",
                    outputDir: "",
                    outputPattern: edit.spec.outputPattern,
                    gpuIndex: dispatchMode == .pinned ? targetGPU : "",
                    cleanupStagedInput: cleanupStagedInput
                )
                let updated = try await store.api.updateManagedTask(
                    id: edit.id,
                    payload: UpdateManagedTaskRequest(
                        title: titleInput.trimmingCharacters(in: .whitespacesAndNewlines),
                        dispatch: policy,
                        spec: spec
                    )
                )
                store.showToast(.success, title: "已更新任务配置", detail: updated.title)
                await store.refreshTaskPool()
                onPublished?([updated])
                dismiss()
                return
            }

            let itemsPayload: [TaskInputItem]?
            switch inputSource {
            case "url": itemsPayload = parsedURLItems
            case "rclone", "shared_path": itemsPayload = parsedLineItems
            default: itemsPayload = nil
            }

            let req = PublishTasksRequest(
                title: titleInput.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : titleInput.trimmingCharacters(in: .whitespacesAndNewlines),
                batchName: batchName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : batchName.trimmingCharacters(in: .whitespacesAndNewlines),
                splitMode: multiItemCount > 1 ? splitMode.rawValue : "split",
                inputSource: inputSource,
                urls: nil,
                inputs: itemsPayload,
                inputPath: inputSource == "remote" ? remoteFilePath.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
                inputPaths: inputSource == "batch" ? batchPaths : nil,
                inputDir: inputSource == "dir" ? inputDir.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
                mode: mode,
                model: model,
                outputFormat: outputFormat,
                codec: codec,
                cq: cq,
                ltxFast: ltxFast,
                ltxLargeCanvas: ltxLargeCanvas,
                ltxOverlap: ltxOverlap,
                ltxVaeEncoder: vaeEncoder,
                ltxVaeDecoder: vaeDecoder,
                ltxSeed: ltxSeed,
                upscale: upscale,
                upscaleHeight: upscaleHeight,
                encoderSettings: encoderSettings.isEmpty ? nil : encoderSettings,
                autoUpload: effectiveAutoUpload,
                uploadMode: effectiveUploadMode,
                localCopyDir: nil,
                uploadSuffix: uploadSuffix,
                driveDest: nil,
                outputPath: nil,
                outputDir: nil,
                outputPattern: nil,
                cleanupStagedInput: cleanupStagedInput,
                dispatch: policy
            )

            let res = try await store.api.publishManagedTasks(req)
            store.taskPool = res.snapshot
            store.showToast(.success, title: "已发布 \(res.tasks.count) 个任务", detail: "已持久保存在本地中央任务池")
            onPublished?(res.tasks)
            dismiss()
        } catch {
            store.showToast(.error, title: isEditing ? "更新任务失败" : "发布任务失败", detail: error.localizedDescription)
        }
    }
}
