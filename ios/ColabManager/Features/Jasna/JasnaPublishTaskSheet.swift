import SwiftUI

struct JasnaPrefillFilesInput: Identifiable, Equatable {
    enum Source: Equatable {
        case node
        case rclone
    }

    let id = UUID()
    let source: Source
    let session: String
    let paths: [String]
}

struct JasnaPublishTaskSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    @Binding var cfgMeta: JasnaConfigResponse?
    let initialSession: String
    var initialDispatchMode: DispatchMode? = nil
    var lockedToNode: Bool = false
    var initialCloneTask: ManagedTask? = nil
    var initialFiles: JasnaPrefillFilesInput? = nil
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
    @State private var inputDir = "/content/inputs"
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

    @State private var selectedPresetId = ""
    @State private var presetNameInput = ""
    @State private var savingPreset = false
    @State private var confirmDeletePreset = false
    @State private var applyingPreset = false

    @State private var advancedOpen = false
    @State private var hydrated = false
    @State private var submitting = false
    @State private var showVideoPicker = false
    @State private var showMultiVideoPicker = false
    @State private var showInputDirPicker = false

    private let maxBatchItems = 50
    private let uploadSuffixPresets: [(label: String, value: String)] = [
        (".bin", ".bin"),
        (".dat", ".dat"),
        (".zip", ".zip"),
        ("不修改", "")
    ]

    private var presets: [JasnaTaskPreset] {
        cfgMeta?.config.taskPresets ?? []
    }

    private func normalizeUploadSuffix(_ raw: String) -> String {
        let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if s.isEmpty { return "" }
        return s.hasPrefix(".") ? s : ".\(s)"
    }

    private func validateUploadSuffix(_ raw: String) -> String? {
        let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if s.isEmpty { return nil }
        let ext = s.hasPrefix(".") ? String(s.dropFirst()) : s
        guard !ext.isEmpty, !ext.contains(".."), !ext.hasSuffix("."),
              ext.range(of: "^[A-Za-z0-9][A-Za-z0-9._-]{0,31}$", options: .regularExpression) != nil else {
            return "上传后缀格式无效，支持字母、数字、点、下划线和连字符（1-32 位，如 .bin / .dat），留空表示不修改后缀"
        }
        return nil
    }

    private var uploadSuffixError: String? {
        guard mode == "run", autoUpload else { return nil }
        return validateUploadSuffix(uploadSuffix)
    }

    private var encoderSettingsError: String? {
        JasnaAdvancedParamAdvisor.validateEncoderSettings(encoderSettings)
    }

    private var currentAdvancedParamValues: JasnaAdvancedParamValues {
        JasnaAdvancedParamValues(
            codec: codec,
            cq: cq,
            ltxOverlap: ltxOverlap,
            ltxVaeEncoder: vaeEncoder,
            ltxVaeDecoder: vaeDecoder,
            ltxFast: ltxFast,
            ltxLargeCanvas: ltxLargeCanvas,
            upscale: upscale,
            upscaleHeight: upscaleHeight,
            encoderSettings: encoderSettings.trimmingCharacters(in: .whitespacesAndNewlines)
        )
    }

    private var activeCompanionPreset: JasnaAdvancedCompanionPreset? {
        let cur = currentAdvancedParamValues
        return JasnaAdvancedCompanionPreset.all.first { preset in
            let p = preset.params
            return p.codec == cur.codec &&
                p.cq == cur.cq &&
                p.ltxOverlap == cur.ltxOverlap &&
                p.ltxVaeEncoder == cur.ltxVaeEncoder &&
                p.ltxVaeDecoder == cur.ltxVaeDecoder &&
                p.ltxFast == cur.ltxFast &&
                p.ltxLargeCanvas == cur.ltxLargeCanvas &&
                p.upscale == cur.upscale &&
                (p.upscale == "none" || p.upscaleHeight == cur.upscaleHeight) &&
                p.encoderSettings == cur.encoderSettings
        }
    }

    private func applyCompanionPreset(_ preset: JasnaAdvancedCompanionPreset) {
        let p = preset.params
        codec = p.codec
        cq = p.cq
        ltxOverlap = p.ltxOverlap
        vaeEncoder = p.ltxVaeEncoder
        vaeDecoder = p.ltxVaeDecoder
        ltxFast = p.ltxFast
        ltxLargeCanvas = p.ltxLargeCanvas
        upscale = p.upscale
        upscaleHeight = p.upscaleHeight
        encoderSettings = p.encoderSettings
    }

    private var isEditing: Bool { editTask != nil }
    private var isLockedToNode: Bool { lockedToNode && !isEditing }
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
            let list = (editingNodeLocal || isEditing)
                ? sortedCandidates.filter { $0.jasnaInstalled || $0.nodeKey == targetNode }
                : installedCandidates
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
                    badge = c.freeSlots > 0 ? "已就绪" : "满负荷"
                } else {
                    badge = "未就绪"
                }
                return (c.nodeKey, "\(c.name) (\(badge))", badge, c.gpus)
            }
        }
        return store.sessions.filter { !$0.isOrphan }.map { s in
            (s.apiKey, "\(s.name) (\(s.provider ?? "colab"))", s.status, [])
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
        let base: [(value: String, label: String)]
        if dispatchMode == .pinned {
            base = [
                ("url", "URL 直链"),
                ("rclone", "rclone 远端"),
                ("shared_path", "共享存储"),
                ("remote", "节点单文件"),
                ("batch", "节点多文件"),
                ("dir", "节点目录"),
            ]
        } else {
            base = [
                ("url", "URL 直链"),
                ("rclone", "rclone 远端"),
                ("shared_path", "共享存储"),
            ]
        }
        if mode == "trial" {
            return base.filter { $0.value != "dir" }
        }
        return base
    }

    private var parsedURLStats: (valid: [TaskInputItem], invalidCount: Int, truncatedCount: Int) {
        let lines = urlsText
            .split(whereSeparator: \.isNewline)
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty && !$0.hasPrefix("#") }

        var valid: [TaskInputItem] = []
        var invalidCount = 0
        var truncatedCount = 0

        for line in lines {
            let urlStr: String
            let fileName: String
            if let sep = line.range(of: "|") {
                urlStr = String(line[..<sep.lowerBound]).trimmingCharacters(in: .whitespacesAndNewlines)
                fileName = String(line[sep.upperBound...]).trimmingCharacters(in: .whitespacesAndNewlines)
            } else {
                urlStr = line
                fileName = ""
            }
            let lower = urlStr.lowercased()
            let validURL = (lower.hasPrefix("http://") || lower.hasPrefix("https://")),
                parsedHost = URL(string: urlStr)?.host
            if !validURL || parsedHost == nil || parsedHost?.isEmpty == true {
                invalidCount += 1
                continue
            }
            if valid.count >= maxBatchItems {
                truncatedCount += 1
                continue
            }
            valid.append(TaskInputItem(source: "url", url: urlStr, fileName: fileName.isEmpty ? nil : fileName))
        }
        return (valid, invalidCount, truncatedCount)
    }

    private var parsedURLItems: [TaskInputItem] {
        parsedURLStats.valid
    }

    private var parsedLineStats: (items: [TaskInputItem], truncatedCount: Int) {
        let raw = inputSource == "rclone" ? rclonePathsText : sharedPathsText
        let lines = raw
            .split(whereSeparator: \.isNewline)
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty && !$0.hasPrefix("#") }
        let limited = Array(lines.prefix(maxBatchItems))
        let truncated = max(0, lines.count - limited.count)
        let items = limited.map { line in
            if inputSource == "rclone" {
                return TaskInputItem(source: "rclone", rclonePath: line)
            }
            return TaskInputItem(source: "shared_path", path: line)
        }
        return (items, truncated)
    }

    private var parsedLineItems: [TaskInputItem] {
        parsedLineStats.items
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
        if uploadSuffixError != nil { return false }
        if encoderSettingsError != nil { return false }
        if isEditing { return true }
        let effectiveMode: DispatchMode = isLockedToNode ? .pinned : dispatchMode
        let effectiveTarget = isLockedToNode ? initialSession : targetNode
        if effectiveMode == .pinned && effectiveTarget.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return false
        }
        if effectiveMode == .pool && candidateNodes.isEmpty {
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
                    presetsSection
                    if !isLockedToNode {
                        dispatchPolicySection
                    } else if let cand = selectedCandidate, !cand.jasnaInstalled {
                        Section {
                            HStack(alignment: .top, spacing: 8) {
                                Image(systemName: "info.circle.fill")
                                    .foregroundColor(.orange)
                                Text("当前节点尚未完成 Jasna 部署，创建后的任务将暂存在本节点队列中，待部署并激活完成后自动启动执行。")
                                    .font(.caption)
                                    .foregroundColor(.secondary)
                            }
                        }
                    }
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
            .navigationTitle(isEditing ? "编辑调度策略与参数" : (isLockedToNode ? "新建视频任务" : "发布多节点任务"))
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
                            Text(isEditing ? "保存修改" : (isLockedToNode ? "创建" : "发布"))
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
            .onChange(of: mode) { nextMode in
                if nextMode == "trial" {
                    splitMode = .split
                    if !model.hasPrefix("ltx") {
                        model = "ltx-undistilled"
                    }
                    if inputSource == "dir" {
                        inputSource = dispatchMode == .pinned ? "remote" : "url"
                    }
                }
            }
            .onChange(of: codec) { nextCodec in
                let maxCQ = nextCodec == "av1" ? 63 : 51
                if cq > maxCQ { cq = maxCQ }
                if cq < 1 { cq = 1 }
            }
            .confirmationDialog("确认删除当前选中的任务预设？", isPresented: $confirmDeletePreset, titleVisibility: .visible) {
                Button("删除预设", role: .destructive) {
                    Task { await deleteSelectedPreset() }
                }
                Button("取消", role: .cancel) {}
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
                        var added = 0
                        for p in picked where !batchPaths.contains(p) {
                            guard batchPaths.count < maxBatchItems else { break }
                            batchPaths.append(p)
                            added += 1
                        }
                        if picked.count > added && batchPaths.count >= maxBatchItems {
                            store.showToast(.warning, title: "最多支持 \(maxBatchItems) 个批量文件，超出部分已忽略")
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

    private var presetsSection: some View {
        Section {
            Picker("选择预设", selection: Binding(
                get: { selectedPresetId },
                set: { nextId in
                    if nextId.isEmpty {
                        selectedPresetId = ""
                        presetNameInput = ""
                    } else if let target = presets.first(where: { $0.id == nextId }) {
                        applyPreset(target)
                    }
                }
            )) {
                Text(presets.isEmpty ? "暂无已保存预设" : "不使用预设").tag("")
                ForEach(presets) { preset in
                    Text("\(preset.name) · \(preset.model) (.\(preset.outputFormat))").tag(preset.id)
                }
            }
            .disabled(presets.isEmpty)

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
            Text("保存模式、输入源、模型、编码与 Google Drive 上传参数，不含单次输入文件清单。")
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
                        ForEach(Array(node.gpus.enumerated()), id: \.offset) { offset, g in
                            let idxVal = g.index ?? offset
                            Text("GPU #\(idxVal) - \(g.name)").tag(String(idxVal))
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
                            : (!c.online ? "离线" : (c.dispatchDisabled ? "已停用" : (!c.activated ? "未激活" : (c.eligibleForRun ? (c.freeSlots > 0 ? "已就绪" : "满负荷") : "未就绪"))))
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
                                    .foregroundColor(c.eligibleForRun ? (c.freeSlots > 0 ? .green : .orange) : .secondary)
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
                Text("每行一条 http(s) 直链，支持「URL | 自定义文件名.mp4」（最多 \(maxBatchItems) 条）")
                    .font(.caption2)
                    .foregroundColor(.secondary)
                TextEditor(text: $urlsText)
                    .font(.caption.monospaced())
                    .frame(minHeight: 88)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                let stats = parsedURLStats
                if !urlsText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    HStack(spacing: 8) {
                        Text("有效 \(stats.valid.count) 条")
                            .foregroundColor(stats.valid.isEmpty ? .secondary : .green)
                        if stats.invalidCount > 0 {
                            Text("格式无效 \(stats.invalidCount) 条（需 http/https）")
                                .foregroundColor(.red)
                        }
                        if stats.truncatedCount > 0 {
                            Text("超出上限 \(stats.truncatedCount) 条已截断")
                                .foregroundColor(.orange)
                        }
                    }
                    .font(.caption2)
                }
            } else if inputSource == "rclone" {
                Text("每行一个 rclone 远端路径（如 gdrive:inputs/demo.mp4，最多 \(maxBatchItems) 条）")
                    .font(.caption2)
                    .foregroundColor(.secondary)
                TextEditor(text: $rclonePathsText)
                    .font(.caption.monospaced())
                    .frame(minHeight: 88)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                if parsedLineStats.truncatedCount > 0 {
                    Text("已达 \(maxBatchItems) 条上限，超出 \(parsedLineStats.truncatedCount) 条已忽略")
                        .font(.caption2)
                        .foregroundColor(.orange)
                }
            } else if inputSource == "shared_path" {
                Text("每行一个所有节点可访问的共享路径（如 /mnt/nas/a.mp4，最多 \(maxBatchItems) 条）")
                    .font(.caption2)
                    .foregroundColor(.secondary)
                TextEditor(text: $sharedPathsText)
                    .font(.caption.monospaced())
                    .frame(minHeight: 88)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                if parsedLineStats.truncatedCount > 0 {
                    Text("已达 \(maxBatchItems) 条上限，超出 \(parsedLineStats.truncatedCount) 条已忽略")
                        .font(.caption2)
                        .foregroundColor(.orange)
                }
            } else if inputSource == "remote" {
                HStack(spacing: 8) {
                    TextField("输入或浏览节点文件路径", text: $remoteFilePath)
                        .font(.caption.monospaced())
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    Button {
                        showVideoPicker = true
                    } label: {
                        Label("浏览", systemImage: "folder")
                            .font(.caption.weight(.medium))
                            .padding(.horizontal, 10)
                            .padding(.vertical, 5)
                            .background(Color.accentColor.opacity(0.15))
                            .foregroundColor(.accentColor)
                            .clipShape(Capsule())
                    }
                    .buttonStyle(.borderless)
                    .disabled(targetNode.isEmpty)
                    .opacity(targetNode.isEmpty ? 0.45 : 1.0)
                }
                .alignmentGuide(.listRowSeparatorLeading) { $0[.leading] }
            } else if inputSource == "batch" {
                let trimmedManual = manualBatchPath.trimmingCharacters(in: .whitespacesAndNewlines)
                HStack(spacing: 8) {
                    TextField("输入节点文件路径后添加", text: $manualBatchPath)
                        .font(.caption.monospaced())
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .submitLabel(.done)
                        .onSubmit {
                            addManualBatchPath()
                        }
                    Button {
                        addManualBatchPath()
                    } label: {
                        Text("添加")
                            .font(.caption.weight(.semibold))
                            .padding(.horizontal, 10)
                            .padding(.vertical, 5)
                            .background(trimmedManual.isEmpty ? Color.secondary.opacity(0.14) : Color.accentColor.opacity(0.16))
                            .foregroundColor(trimmedManual.isEmpty ? .secondary : .accentColor)
                            .clipShape(Capsule())
                    }
                    .buttonStyle(.borderless)
                    .disabled(trimmedManual.isEmpty)
                }
                .alignmentGuide(.listRowSeparatorLeading) { $0[.leading] }

                Button {
                    showMultiVideoPicker = true
                } label: {
                    HStack(spacing: 8) {
                        Label("从节点浏览并多选视频", systemImage: "folder.badge.plus")
                            .font(.subheadline.weight(.medium))
                            .foregroundColor(targetNode.isEmpty ? .secondary : .accentColor)
                        Spacer()
                        if !batchPaths.isEmpty {
                            Text("已选 \(batchPaths.count)")
                                .font(.caption2.monospacedDigit())
                                .foregroundColor(.secondary)
                        }
                        Image(systemName: "chevron.right")
                            .font(.caption.weight(.semibold))
                            .foregroundStyle(.tertiary)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(targetNode.isEmpty)
                .alignmentGuide(.listRowSeparatorLeading) { $0[.leading] }

                if !batchPaths.isEmpty {
                    HStack {
                        Text("已添加 \(batchPaths.count) / \(maxBatchItems) 个文件（按顺序执行）")
                            .font(.caption2)
                            .foregroundColor(.secondary)
                        Spacer()
                        Button(role: .destructive) {
                            batchPaths.removeAll()
                        } label: {
                            Text("清空")
                                .font(.caption2.weight(.medium))
                                .foregroundStyle(.red)
                        }
                        .buttonStyle(.borderless)
                    }
                    .alignmentGuide(.listRowSeparatorLeading) { $0[.leading] }

                    ForEach(Array(batchPaths.enumerated()), id: \.offset) { idx, path in
                        let nsPath = path as NSString
                        let fileName = nsPath.lastPathComponent
                        let parentDir = nsPath.deletingLastPathComponent
                        HStack(spacing: 8) {
                            Text("\(idx + 1)")
                                .font(.caption2.monospacedDigit().weight(.semibold))
                                .foregroundColor(.secondary)
                                .frame(minWidth: 20, minHeight: 20)
                                .padding(.horizontal, 4)
                                .background(Color.secondary.opacity(0.14))
                                .clipShape(RoundedRectangle(cornerRadius: 6, style: .continuous))

                            VStack(alignment: .leading, spacing: 2) {
                                Text(fileName.isEmpty ? path : fileName)
                                    .font(.subheadline.weight(.medium))
                                    .lineLimit(1)
                                    .truncationMode(.middle)
                                if !parentDir.isEmpty && parentDir != "/" && parentDir != "." {
                                    Text(parentDir)
                                        .font(.caption2.monospaced())
                                        .foregroundColor(.secondary)
                                        .lineLimit(1)
                                        .truncationMode(.middle)
                                }
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)

                            HStack(spacing: 10) {
                                if idx > 0 {
                                    Button {
                                        batchPaths.swapAt(idx, idx - 1)
                                    } label: {
                                        Image(systemName: "chevron.up")
                                            .font(.caption.weight(.semibold))
                                            .foregroundColor(.secondary)
                                    }
                                    .buttonStyle(.borderless)
                                }
                                if idx < batchPaths.count - 1 {
                                    Button {
                                        batchPaths.swapAt(idx, idx + 1)
                                    } label: {
                                        Image(systemName: "chevron.down")
                                            .font(.caption.weight(.semibold))
                                            .foregroundColor(.secondary)
                                    }
                                    .buttonStyle(.borderless)
                                }
                                Button(role: .destructive) {
                                    batchPaths.remove(at: idx)
                                } label: {
                                    Image(systemName: "minus.circle.fill")
                                        .font(.body)
                                        .foregroundStyle(.red)
                                }
                                .buttonStyle(.borderless)
                            }
                        }
                        .padding(.vertical, 2)
                        .alignmentGuide(.listRowSeparatorLeading) { $0[.leading] }
                        .swipeActions(edge: .trailing, allowsFullSwipe: true) {
                            Button(role: .destructive) {
                                batchPaths.remove(at: idx)
                            } label: {
                                Label("移除", systemImage: "trash")
                            }
                            .tint(.red)
                        }
                    }
                }
            } else if inputSource == "dir" {
                HStack(spacing: 8) {
                    TextField("节点输入目录", text: $inputDir)
                        .font(.caption.monospaced())
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    Button {
                        showInputDirPicker = true
                    } label: {
                        Label("浏览", systemImage: "folder")
                            .font(.caption.weight(.medium))
                            .padding(.horizontal, 10)
                            .padding(.vertical, 5)
                            .background(Color.accentColor.opacity(0.15))
                            .foregroundColor(.accentColor)
                            .clipShape(Capsule())
                    }
                    .buttonStyle(.borderless)
                    .disabled(targetNode.isEmpty)
                    .opacity(targetNode.isEmpty ? 0.45 : 1.0)
                }
                .alignmentGuide(.listRowSeparatorLeading) { $0[.leading] }
            }

            if multiItemCount > 1 && inputSource != "dir" {
                if mode == "trial" {
                    Picker("多影片处理方式", selection: .constant(SplitMode.split)) {
                        Text(SplitMode.split.label).tag(SplitMode.split)
                    }
                    Text("trial 试用测速模式下自动拆分为独立任务并行分发，不支持合并为单节点批处理。")
                        .font(.caption2)
                        .foregroundColor(.secondary)
                } else {
                    Picker("多影片处理方式", selection: $splitMode) {
                        ForEach(SplitMode.allCases) { sm in
                            Text(sm.label).tag(sm)
                        }
                    }
                    TextField("批次名称（可选）", text: $batchName)
                }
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
                ForEach(JasnaModelOption.all.filter { mode != "trial" || $0.value.hasPrefix("ltx") }) { opt in
                    Text(opt.label).tag(opt.value)
                }
            }
            if let opt = JasnaModelOption.all.first(where: { $0.value == model }) {
                Text(opt.desc)
                    .font(.caption)
                    .foregroundColor(.secondary)
            }
            if mode == "trial" {
                Text("试用测速 (trial) 仅支持 LTX 系列模型；多视频将自动拆分为独立任务分发。")
                    .font(.caption2)
                    .foregroundColor(.secondary)
            }

            Picker("输出格式", selection: $outputFormat) {
                Text("MP4").tag("mp4")
                Text("MKV").tag("mkv")
            }
            .pickerStyle(.segmented)

            if isLockedToNode, let node = selectedCandidate, node.gpus.count > 1 {
                Picker("计算显卡", selection: $targetGPU) {
                    Text("自动选择空闲 GPU").tag("")
                    ForEach(Array(node.gpus.enumerated()), id: \.offset) { offset, g in
                        let idxVal = g.index ?? offset
                        Text("GPU #\(idxVal) - \(g.name)").tag(String(idxVal))
                    }
                }
            }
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
                    TextField("防拦截后缀（如 .bin，留空不修改）", text: $uploadSuffix)
                        .font(.caption.monospaced())
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 8) {
                            ForEach(uploadSuffixPresets, id: \.label) { preset in
                                let active = preset.value.isEmpty
                                    ? uploadSuffix.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                                    : normalizeUploadSuffix(uploadSuffix) == preset.value
                                ActionPillButton(
                                    title: preset.label,
                                    tint: .accentColor,
                                    variant: active ? .primary : .neutral,
                                    size: .compact
                                ) {
                                    uploadSuffix = preset.value
                                }
                            }
                        }
                    }
                    if let suffixErr = uploadSuffixError {
                        Text(suffixErr)
                            .font(.caption2)
                            .foregroundColor(.red)
                    }
                }
            }
            Toggle("完成后清理节点拉取的暂存影片", isOn: $cleanupStagedInput)
        }
    }

    private var advancedParamsSection: some View {
        let currentValues = currentAdvancedParamValues
        let tips = JasnaAdvancedParamAdvisor.companionTips(model: model, params: currentValues)
        let summaryText = JasnaAdvancedParamAdvisor.compactSummary(model: model, params: currentValues)
        let codecOption = JasnaCodecOption.option(for: codec)
        let cqGuide = JasnaAdvancedParamAdvisor.cqGuidance(codec: codec, cq: cq)
        let overlapOption = JasnaLTXOverlapOption.option(for: ltxOverlap)
        let upscaleOption = JasnaUpscaleOption.option(for: upscale)
        let upscaleHeightOption = JasnaUpscaleHeightOption.option(for: upscaleHeight)
        let isLtxModel = model.lowercased().hasPrefix("ltx")

        return Section("编码与高级参数") {
            Button {
                withAnimation(.easeInOut(duration: 0.2)) {
                    advancedOpen.toggle()
                }
            } label: {
                HStack(spacing: 10) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text("高级编码 / LTX / 超分参数")
                            .foregroundColor(.primary)
                        Text(summaryText)
                            .font(.caption2.monospaced())
                            .foregroundColor(.secondary)
                            .lineLimit(2)
                    }
                    Spacer()
                    Image(systemName: "chevron.right")
                        .font(.caption.weight(.semibold))
                        .foregroundColor(.orange)
                        .rotationEffect(.degrees(advancedOpen ? 90 : 0))
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)

            if advancedOpen {
                HStack(spacing: 6) {
                    Image(systemName: "sparkles")
                        .font(.caption.weight(.semibold))
                        .foregroundColor(.orange)
                    Text("推荐配套参数方案（点击套用）")
                        .font(.caption.weight(.semibold))
                        .foregroundColor(.secondary)
                    Spacer()
                }
                .listRowInsets(EdgeInsets(top: 10, leading: 16, bottom: 4, trailing: 16))
                .listRowSeparator(.hidden, edges: .bottom)

                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(alignment: .top, spacing: 10) {
                        ForEach(JasnaAdvancedCompanionPreset.all) { preset in
                            let isActive = activeCompanionPreset?.id == preset.id
                            Button {
                                applyCompanionPreset(preset)
                            } label: {
                                VStack(alignment: .leading, spacing: 5) {
                                    HStack(spacing: 6) {
                                        Text(preset.name)
                                            .font(.caption.weight(.semibold))
                                            .foregroundColor(.primary)
                                            .lineLimit(1)
                                            .minimumScaleFactor(0.9)
                                        Spacer(minLength: 4)
                                        Text(isActive ? "已应用" : preset.badge)
                                            .font(.caption2.weight(.semibold))
                                            .fixedSize(horizontal: true, vertical: false)
                                            .layoutPriority(1)
                                            .padding(.horizontal, 6)
                                            .padding(.vertical, 2)
                                            .background(
                                                Capsule().fill(isActive ? Color.orange : Color.secondary.opacity(0.16))
                                            )
                                            .foregroundColor(isActive ? .white : .secondary)
                                    }
                                    Text(preset.summary)
                                        .font(.caption2.monospaced())
                                        .foregroundColor(.primary.opacity(0.85))
                                        .multilineTextAlignment(.leading)
                                        .frame(maxWidth: .infinity, alignment: .leading)
                                        .lineLimit(2)
                                    Spacer(minLength: 0)
                                    Text(preset.companionHint)
                                        .font(.caption2)
                                        .foregroundColor(.secondary)
                                        .multilineTextAlignment(.leading)
                                        .frame(maxWidth: .infinity, alignment: .leading)
                                        .lineLimit(2)
                                }
                                .padding(10)
                                .frame(width: 228, height: 110, alignment: .topLeading)
                                .background(
                                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                                        .fill(isActive ? Color.orange.opacity(0.12) : Color.secondary.opacity(0.08))
                                )
                                .overlay(
                                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                                        .strokeBorder(isActive ? Color.orange.opacity(0.75) : Color.secondary.opacity(0.22), lineWidth: isActive ? 1.5 : 1)
                                )
                                .contentShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                            }
                            .buttonStyle(.plain)
                        }
                    }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 4)
                }
                .listRowInsets(EdgeInsets(top: 2, leading: 0, bottom: 4, trailing: 0))
                .listRowSeparator(.hidden, edges: .bottom)

                Text("选择推荐卡片可一键填充编码、LTX 与超分配套参数，不会改动模型或输入源。")
                    .font(.caption2)
                    .foregroundColor(.secondary)
                    .listRowInsets(EdgeInsets(top: 2, leading: 16, bottom: 10, trailing: 16))

                if !tips.isEmpty {
                    VStack(alignment: .leading, spacing: 4) {
                        ForEach(tips) { tip in
                            HStack(alignment: .top, spacing: 6) {
                                Image(systemName: tip.level == .warning ? "exclamationmark.triangle.fill" : "info.circle.fill")
                                    .font(.caption2)
                                    .foregroundColor(tip.level == .warning ? .orange : .blue)
                                    .padding(.top, 2)
                                Text(tip.text)
                                    .font(.caption2)
                                    .foregroundColor(tip.level == .warning ? .orange : .secondary)
                            }
                        }
                    }
                    .padding(.vertical, 2)
                }

                Text("1. 视频编码与画质")
                    .font(.caption.weight(.semibold))
                    .foregroundColor(.secondary)

                Picker(selection: $codec) {
                    ForEach(JasnaCodecOption.all) { opt in
                        Text(opt.label).tag(opt.value)
                    }
                } label: {
                    HStack(spacing: 6) {
                        Text("视频编码器")
                        HelpTooltipButton(
                            title: "视频编码 (--codec)",
                            message: "\(codecOption.desc)；对比：HEVC 均衡省体积（全卡通用）；H.264 兼容性最佳但文件大 30–50%；AV1 压缩率最高但仅 L4 / G4 / RTX 40·50 支持",
                            tint: codec == "av1" ? .orange : .secondary
                        )
                    }
                }

                Stepper(value: $cq, in: 1...codecOption.maxCq) {
                    HStack(spacing: 6) {
                        Text("画质 CQ: \(cq)（推荐 \(cqGuide.recommendedRange)）")
                        HelpTooltipButton(
                            title: "CQ 质量（推荐 \(cqGuide.recommendedRange)）",
                            message: "\(cqGuide.text)；各编码参考区间：HEVC 18–22（18 精修 / 20 均衡）、H.264 18–21、AV1 24–30",
                            tint: cqGuide.status == .optimal ? .secondary : .orange
                        )
                    }
                }
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        ForEach(codecOption.quickCqs) { q in
                            let active = cq == q.value
                            ActionPillButton(
                                title: "\(q.value) \(q.tag)",
                                tint: .green,
                                variant: active ? .primary : .neutral,
                                size: .compact
                            ) {
                                cq = q.value
                            }
                        }
                    }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 2)
                }
                .listRowInsets(EdgeInsets(top: 6, leading: 0, bottom: 6, trailing: 0))

                HStack(spacing: 6) {
                    TextField("自定义编码参数（如 preset=p6，勿含空格）", text: $encoderSettings)
                        .font(.caption.monospaced())
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    HelpTooltipButton(
                        title: "自定义编码参数 (--encoder-settings)",
                        message: "透传底层编码器参数（NVENC：p1 最快 → p7 压缩率最高，推荐 preset=p5 或 preset=p6）；多个参数用英文逗号分隔且严禁含空格（如 preset=p6,rc-lookahead=32）",
                        tint: encoderSettingsError == nil ? .secondary : .orange
                    )
                }
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        ForEach(JasnaEncoderSettingsPreset.all) { p in
                            let active = encoderSettings.trimmingCharacters(in: .whitespacesAndNewlines) == p.value
                            ActionPillButton(
                                title: p.label,
                                tint: .orange,
                                variant: active ? .primary : .neutral,
                                size: .compact
                            ) {
                                encoderSettings = p.value
                            }
                        }
                    }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 2)
                }
                .listRowInsets(EdgeInsets(top: 6, leading: 0, bottom: 6, trailing: 0))
                if let encErr = encoderSettingsError {
                    Text(encErr)
                        .font(.caption2)
                        .foregroundColor(.red)
                }

                Text("2. LTX 推理细节\(isLtxModel ? "" : "（当前模型为 BasicVSR++，暂不生效）")")
                    .font(.caption.weight(.semibold))
                    .foregroundColor(isLtxModel ? .secondary : .orange)

                Picker(selection: $ltxOverlap) {
                    ForEach(JasnaLTXOverlapOption.all) { opt in
                        Text(opt.label).tag(opt.value)
                    }
                } label: {
                    HStack(spacing: 6) {
                        Text("Overlap 重叠帧")
                        HelpTooltipButton(
                            title: "Overlap 重叠帧 (--ltx-overlap)",
                            message: "\(overlapOption.desc)；17 帧默认最快；快切或高速动作镜头若边界闪烁可升至 33 帧；41/49 帧耗时明显上升"
                        )
                    }
                }
                .opacity(isLtxModel ? 1.0 : 0.6)

                Picker(selection: $vaeEncoder) {
                    ForEach(JasnaLTXVAEOption.all) { opt in
                        Text(opt.label).tag(opt.value)
                    }
                } label: {
                    HStack(spacing: 6) {
                        Text("VAE Encoder")
                        HelpTooltipButton(
                            title: "VAE 编码器 (Encoder)",
                            message: "\(JasnaAdvancedParamAdvisor.autoVaeResolutionText(model: model))；full 最锐利最慢；half 均衡；max 为最快速度模式（略柔和，非最高画质）",
                            tint: vaeEncoder == "max" ? .orange : .secondary
                        )
                    }
                }
                .opacity(isLtxModel ? 1.0 : 0.6)

                Picker(selection: $vaeDecoder) {
                    ForEach(JasnaLTXVAEOption.all) { opt in
                        Text(opt.label).tag(opt.value)
                    }
                } label: {
                    HStack(spacing: 6) {
                        Text("VAE Decoder")
                        HelpTooltipButton(
                            title: "VAE 解码器 (Decoder)",
                            message: "\(JasnaAdvancedParamAdvisor.autoVaeResolutionText(model: model))；full 最锐利最慢；half 均衡；max 为最快速度模式（略柔和，非最高画质）",
                            tint: vaeDecoder == "max" ? .orange : .secondary
                        )
                    }
                }
                .opacity(isLtxModel ? 1.0 : 0.6)

                Toggle(isOn: $ltxFast) {
                    HStack(spacing: 6) {
                        Text("LTX Fast 快速模式 (--ltx-fast)")
                        HelpTooltipButton(
                            title: "--ltx-fast（NVFP4 极速量化）",
                            message: "推理步提速约 1.4×（整体约快 10%），细节略有妥协；仅限 RTX 50 / Blackwell（如 Colab G4），T4 / L4 开启会报错失败",
                            tint: ltxFast ? .orange : .secondary
                        )
                    }
                }
                .opacity(isLtxModel ? 1.0 : 0.6)

                Toggle(isOn: $ltxLargeCanvas) {
                    HStack(spacing: 6) {
                        Text("LTX Large Canvas 大画幅 (--ltx-large-canvas)")
                        HelpTooltipButton(
                            title: "--ltx-large-canvas（大画幅上下文）",
                            message: "增强特写/大面积遮挡与 4K 画面细节，耗时约增至 2–3×；需约 ≥ 9 GB 空闲显存（推荐 L4 24GB / G4 96GB），不足片段会自动回退标准画布"
                        )
                    }
                }
                .opacity(isLtxModel ? 1.0 : 0.6)

                Text("3. 超分增强参数")
                    .font(.caption.weight(.semibold))
                    .foregroundColor(.secondary)

                Picker(selection: $upscale) {
                    ForEach(JasnaUpscaleOption.all) { opt in
                        Text(opt.label).tag(opt.value)
                    }
                } label: {
                    HStack(spacing: 6) {
                        Text("超分算法")
                        HelpTooltipButton(
                            title: "超分算法 (--upscale)",
                            message: "\(upscaleOption.desc)；原片 1080p+ 保持 none；追求速度选 span；追求精细纹理选 realplksr；rtx-super-res 需较新驱动",
                            tint: upscale == "rtx-super-res" ? .orange : .secondary
                        )
                    }
                }

                if upscale == "none" {
                    HStack {
                        HStack(spacing: 6) {
                            Text("目标高度")
                            HelpTooltipButton(
                                title: "超分目标高度 (--upscale-height)",
                                message: "未开启超分（none）时此项不会下发；选择 span / realplksr / rtx-super-res 后生效"
                            )
                        }
                        Spacer()
                        Text("保持原分辨率")
                            .foregroundColor(.secondary)
                    }
                    .opacity(0.5)
                } else {
                    Picker(selection: $upscaleHeight) {
                        ForEach(JasnaUpscaleHeightOption.all) { opt in
                            Text(opt.label).tag(opt.value)
                        }
                    } label: {
                        HStack(spacing: 6) {
                            Text("目标高度")
                            HelpTooltipButton(
                                title: "超分目标高度 (--upscale-height)",
                                message: upscaleHeightOption.desc
                            )
                        }
                    }
                }

                Text("输出路径、暂存目录与磁盘安全检查均由执行节点配置自动决定。")
                    .font(.caption2)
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
            let nextMode = s.mode == "trial" ? "trial" : "run"
            mode = nextMode
            model = (nextMode == "trial" && !s.model.hasPrefix("ltx")) ? "ltx-undistilled" : (s.model.isEmpty ? "ltx-undistilled" : s.model)
            outputFormat = s.outputFormat == "mkv" ? "mkv" : "mp4"
            let nextCodec = ["hevc", "h264", "av1"].contains(s.codec) ? s.codec : "hevc"
            codec = nextCodec
            let maxCQ = nextCodec == "av1" ? 63 : 51
            cq = s.cq > 0 ? min(maxCQ, max(1, s.cq)) : 20
            ltxFast = s.ltxFast
            ltxLargeCanvas = s.ltxLargeCanvas
            ltxOverlap = [17, 25, 33, 41, 49].contains(s.ltxOverlap) ? s.ltxOverlap : 17
            vaeEncoder = ["auto", "full", "half", "max"].contains(s.ltxVaeEncoder) ? s.ltxVaeEncoder : "auto"
            vaeDecoder = ["auto", "full", "half", "max"].contains(s.ltxVaeDecoder) ? s.ltxVaeDecoder : "auto"
            ltxSeed = s.ltxSeed
            upscale = ["none", "span", "realplksr", "rtx-super-res"].contains(s.upscale) ? s.upscale : "none"
            upscaleHeight = [1080, 1440, 2160].contains(s.upscaleHeight) ? s.upscaleHeight : 1080
            encoderSettings = s.encoderSettings
            autoUpload = nextMode == "trial"
                ? (cfgMeta?.config.autoUpload ?? true)
                : (s.uploadMode == "none" ? false : s.autoUpload)
            uploadSuffix = s.uploadSuffix
            cleanupStagedInput = s.cleanupStagedInput
            if src.usesNodeLocalInput {
                dispatchMode = .pinned
            }
            return
        }

        let installedSet = Set(installedCandidates.map(\.nodeKey))
        if isLockedToNode {
            targetNode = initialSession
        } else if candidates.isEmpty || installedSet.contains(initialSession) {
            targetNode = initialSession
        } else {
            targetNode = installedCandidates.first?.nodeKey ?? ""
        }
        candidateNodes = installedSet
        if let cfg = cfgMeta?.config {
            applyConfigDefaults(cfg)
        }
        if isLockedToNode {
            dispatchMode = .pinned
            targetNode = initialSession
            allowAutoReassign = false
        } else if let initMode = initialDispatchMode {
            dispatchMode = initMode
        }

        if let prefill = initialFiles, !prefill.paths.isEmpty {
            let limited = Array(prefill.paths.prefix(maxBatchItems))
            if prefill.source == .rclone {
                inputSource = "rclone"
                rclonePathsText = limited.joined(separator: "\n")
            } else {
                dispatchMode = .pinned
                if !prefill.session.isEmpty {
                    targetNode = prefill.session
                }
                if limited.count == 1 {
                    inputSource = "remote"
                    remoteFilePath = limited[0]
                } else {
                    mode = "run"
                    inputSource = "batch"
                    batchPaths = limited
                }
            }
        }
    }

    private func applyConfigDefaults(_ cfg: JasnaConfig) {
        applyingPreset = true
        if isLockedToNode {
            dispatchMode = .pinned
            targetNode = initialSession
            allowAutoReassign = false
        } else {
            dispatchMode = DispatchMode(rawValue: cfg.defaultDispatchMode) ?? .auto
        }
        let nextMode = cfg.defaultMode == "trial" ? "trial" : "run"
        mode = nextMode
        splitMode = nextMode == "trial" ? .split : (SplitMode(rawValue: cfg.defaultSplitMode) ?? .split)
        cleanupStagedInput = cfg.cleanupStagedInput
        let rawModel = cfg.defaultModel.isEmpty ? "ltx-undistilled" : cfg.defaultModel
        model = (nextMode == "trial" && !rawModel.hasPrefix("ltx")) ? "ltx-undistilled" : rawModel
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
        ltxSeed = cfg.ltxSeed
        upscale = ["none", "span", "realplksr", "rtx-super-res"].contains(cfg.upscale) ? cfg.upscale : "none"
        upscaleHeight = [1080, 1440, 2160].contains(cfg.upscaleHeight) ? cfg.upscaleHeight : 1080
        encoderSettings = cfg.encoderSettings
        autoUpload = cfg.autoUpload
        uploadSuffix = cfg.uploadSuffix
        if let s = cfg.inputSource, ["url", "rclone", "shared_path"].contains(s) {
            inputSource = s
        }
        if nextMode == "trial" && inputSource == "dir" {
            inputSource = dispatchMode == .pinned ? "remote" : "url"
        }
        selectedPresetId = ""
        presetNameInput = ""
        DispatchQueue.main.async { applyingPreset = false }
    }

    private func applyPreset(_ preset: JasnaTaskPreset) {
        applyingPreset = true
        let nextMode = preset.mode == "trial" ? "trial" : "run"
        mode = nextMode
        if nextMode == "trial" {
            splitMode = .split
        }
        let allowedSources = dispatchMode == .pinned
            ? ["url", "rclone", "shared_path", "remote", "batch", "dir"]
            : ["url", "rclone", "shared_path"]
        if nextMode == "trial" && preset.inputSource == "dir" {
            inputSource = dispatchMode == .pinned ? "remote" : "url"
        } else if allowedSources.contains(preset.inputSource) {
            inputSource = preset.inputSource
        } else {
            inputSource = "url"
        }
        let trimmedInDir = preset.inputDir.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedInDir.isEmpty {
            inputDir = trimmedInDir
        }
        let rawModel = preset.model.isEmpty ? "ltx-undistilled" : preset.model
        model = (nextMode == "trial" && !rawModel.hasPrefix("ltx")) ? "ltx-undistilled" : rawModel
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
        autoUpload = preset.uploadMode == "none" ? false : preset.autoUpload
        uploadSuffix = preset.uploadSuffix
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
        return nil
    }

    private func buildPresetFromForm(id: String, name: String) -> JasnaTaskPreset {
        let safeSource = ["url", "rclone", "shared_path", "remote", "batch", "dir"].contains(inputSource) ? inputSource : "url"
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
            outputDir: "",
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
            autoUpload: autoUpload,
            uploadMode: autoUpload ? "" : "none",
            uploadSuffix: normalizeUploadSuffix(uploadSuffix),
            driveDest: "",
            localCopyDir: "",
            gpuIndex: ""
        )
    }

    private func persistPresetsList(_ nextPresets: [JasnaTaskPreset], nextSelectedId: String, nextSelectedName: String, toastTitle: String) async {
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

    private func submit() async {
        let effectiveDispatchMode: DispatchMode = isLockedToNode ? .pinned : dispatchMode
        let effectiveTargetNode = isLockedToNode ? initialSession : targetNode
        let installedSet = Set(installedCandidates.map(\.nodeKey))
        if effectiveDispatchMode == .pinned {
            if effectiveTargetNode.isEmpty {
                store.showToast(.error, title: "请选择目标算力节点")
                return
            }
            let allowUndeployedTarget =
                isLockedToNode ||
                (isEditing && editTask?.dispatch.mode == "pinned" && editTask?.dispatch.targetNode == effectiveTargetNode)
            if !editingNodeLocal, !allowUndeployedTarget, let c = candidates.first(where: { $0.nodeKey == effectiveTargetNode }), !c.jasnaInstalled {
                store.showToast(.error, title: "该节点尚未部署 Jasna，禁止选择")
                return
            }
        }
        let filteredPool = candidates.isEmpty
            ? Array(candidateNodes)
            : candidateNodes.filter { installedSet.contains($0) }
        if effectiveDispatchMode == .pool && filteredPool.isEmpty {
            store.showToast(.error, title: "请至少选择一个已部署 Jasna 的算力节点")
            return
        }

        if let err = uploadSuffixError {
            store.showToast(.error, title: "上传后缀格式无效", detail: err)
            return
        }
        if let encErr = encoderSettingsError {
            advancedOpen = true
            store.showToast(.error, title: "自定义编码参数格式无效", detail: encErr)
            return
        }
        if mode == "trial" && !model.hasPrefix("ltx") {
            store.showToast(.error, title: "trial 模式仅支持 LTX 系列模型")
            return
        }
        if !isEditing && inputSource == "url" {
            let stats = parsedURLStats
            if stats.valid.isEmpty {
                store.showToast(.error, title: "请至少输入 1 条有效的 http(s) 视频链接")
                return
            }
            if stats.invalidCount > 0 {
                store.showToast(.warning, title: "存在 \(stats.invalidCount) 条无效链接，已跳过")
            }
        }
        submitting = true
        defer { submitting = false }

        let policy = DispatchPolicy(
            mode: effectiveDispatchMode.rawValue,
            targetNode: effectiveDispatchMode == .pinned ? effectiveTargetNode : "",
            targetGPU: effectiveDispatchMode == .pinned ? targetGPU : "",
            candidateNodes: effectiveDispatchMode == .pool ? filteredPool : [],
            allowAutoReassign: effectiveDispatchMode == .pinned ? false : allowAutoReassign,
            maxRetries: 3
        )
        let effectiveAutoUpload = (mode == "run") && autoUpload
        let effectiveUploadMode = effectiveAutoUpload ? "" : "none"
        let normalizedSuffix = normalizeUploadSuffix(uploadSuffix)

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
                    upscaleHeight: upscale == "none" ? 0 : upscaleHeight,
                    encoderSettings: encoderSettings,
                    autoUpload: effectiveAutoUpload,
                    uploadMode: effectiveUploadMode,
                    localCopyDir: "",
                    uploadSuffix: normalizedSuffix,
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
                splitMode: multiItemCount > 1 ? (mode == "trial" ? SplitMode.split.rawValue : splitMode.rawValue) : "split",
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
                upscaleHeight: upscale == "none" ? 0 : upscaleHeight,
                encoderSettings: encoderSettings.isEmpty ? nil : encoderSettings,
                autoUpload: effectiveAutoUpload,
                uploadMode: effectiveUploadMode,
                localCopyDir: nil,
                uploadSuffix: normalizedSuffix,
                driveDest: nil,
                outputPath: nil,
                outputDir: nil,
                outputPattern: nil,
                cleanupStagedInput: cleanupStagedInput,
                dispatch: policy
            )

            let res = try await store.api.publishManagedTasks(req)
            store.taskPool = res.snapshot
            let skippedCnt = res.skippedDuplicates > 0 ? res.skippedDuplicates : res.skippedItems.count
            let previewNames = res.skippedItems.prefix(3).map { item -> String in
                let trimmedName = item.name.trimmingCharacters(in: .whitespacesAndNewlines)
                return trimmedName.isEmpty ? item.input : trimmedName
            }.filter { !$0.isEmpty }
            let previewText = previewNames.isEmpty ? "" : "\(previewNames.joined(separator: "、"))\(skippedCnt > 3 ? " 等 \(skippedCnt) 个" : "")"
            if res.tasks.isEmpty && skippedCnt > 0 {
                let detail = previewText.isEmpty
                    ? "等待队列或运行中已存在相同路径/链接，未重复创建"
                    : "等待队列或运行中已存在相同路径/链接：\(previewText)"
                store.showToast(.info, title: "已自动忽略 \(skippedCnt) 个重复任务", detail: detail)
            } else if skippedCnt > 0 {
                let detail = previewText.isEmpty
                    ? "已持久保存在本地中央任务池，自动忽略 \(skippedCnt) 个重复项"
                    : "已持久保存在本地中央任务池；已忽略重复：\(previewText)"
                store.showToast(.success, title: "已发布 \(res.tasks.count) 个任务（自动忽略 \(skippedCnt) 个重复）", detail: detail)
            } else {
                store.showToast(.success, title: "已发布 \(res.tasks.count) 个任务", detail: "已持久保存在本地中央任务池")
            }
            onPublished?(res.tasks)
            dismiss()
        } catch {
            store.showToast(.error, title: isEditing ? "更新任务失败" : "发布任务失败", detail: error.localizedDescription)
        }
    }

    private func addManualBatchPath() {
        let p = manualBatchPath.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !p.isEmpty else { return }
        if batchPaths.count >= maxBatchItems {
            store.showToast(.warning, title: "最多支持 \(maxBatchItems) 个批量文件")
            return
        }
        if !batchPaths.contains(p) {
            batchPaths.append(p)
        }
        manualBatchPath = ""
    }
}
