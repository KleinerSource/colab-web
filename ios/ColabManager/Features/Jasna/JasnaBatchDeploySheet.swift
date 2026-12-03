import SwiftUI

struct JasnaBatchDeploySheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    @Binding var cfgMeta: JasnaConfigResponse?
    var onOpenNodeManage: ((String) -> Void)? = nil

    @State private var selectedNodes: Set<String> = []
    @State private var initializedSelection = false

    @State private var applyConfig = true
    @State private var jasnaRoot = "~/jasna-pipeline"
    @State private var outputDir = "~/jasna-work/outputs"
    @State private var uploadMode = "none"
    @State private var localCopyDir = "~/jasna-archive"
    @State private var releaseVersion = ""
    @State private var maxConcurrent = 3
    @State private var autoUpgradeWorker = true

    @State private var syncRcloneConfig = false
    @State private var rcloneConfig = ""
    @State private var clearRclone = false
    @State private var updateExisting = false

    @State private var submitting = false
    @State private var savingDefaults = false
    @State private var response: BatchDeployNodesResponse?

    private var nodes: [NodeScheduleCandidate] {
        store.taskPool?.nodes ?? []
    }

    var body: some View {
        NavigationStack {
            Form {
                selectionSection
                isolationNoticeSection
                commonConfigSection
                rcloneSection
                optionsSection
                saveDefaultsSection

                if let response {
                    resultsSection(response)
                }
            }
            .navigationTitle("批量部署与公共配置")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                        .disabled(submitting || savingDefaults)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        Task { await submit() }
                    } label: {
                        if submitting {
                            ProgressView()
                        } else {
                            Text("部署 (\(selectedNodes.count))")
                                .fontWeight(.semibold)
                        }
                    }
                    .disabled(submitting || savingDefaults || selectedNodes.isEmpty)
                }
            }
            .onAppear { hydrateOnce() }
        }
    }

    private var selectionSection: some View {
        Section {
            if nodes.isEmpty {
                Text("暂无算力节点，请先通过「添加节点」接入服务器或本机 GPU。")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            } else {
                HStack(spacing: 12) {
                    Button("仅选未部署") {
                        selectedNodes = Set(nodes.filter { $0.online && !$0.jasnaInstalled }.map(\.nodeKey))
                    }
                    Button("全选在线") {
                        selectedNodes = Set(nodes.filter(\.online).map(\.nodeKey))
                    }
                    Button("全选") {
                        selectedNodes = Set(nodes.map(\.nodeKey))
                    }
                    Button("清空") {
                        selectedNodes.removeAll()
                    }
                }
                .font(.caption.weight(.medium))

                ForEach(nodes) { node in
                    let isSelected = selectedNodes.contains(node.nodeKey)
                    Button {
                        if isSelected {
                            selectedNodes.remove(node.nodeKey)
                        } else {
                            selectedNodes.insert(node.nodeKey)
                        }
                    } label: {
                        HStack(spacing: 10) {
                            Image(systemName: isSelected ? "checkmark.circle.fill" : "circle")
                                .foregroundColor(isSelected ? .accentColor : .secondary)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(node.name)
                                    .font(.subheadline.weight(.medium))
                                    .foregroundColor(.primary)
                                Text("\(node.provider.uppercased()) · \(badgeText(for: node))")
                                    .font(.caption2)
                                    .foregroundColor(badgeColor(for: node))
                            }
                            Spacer()
                        }
                    }
                    .buttonStyle(.plain)
                }
            }
        } header: {
            Text("选择目标算力节点（已选 \(selectedNodes.count)/\(nodes.count)）")
        }
    }

    private var isolationNoticeSection: some View {
        Section {
            Text("Google Drive 远端目标路径 (drive_dest)、GD 挂载目录 (drive_mount_dir) 与默认 CUDA GPU 索引仅支持单节点或账号独立配置，批量部署不会覆盖上述设置；共享 rclone.conf 凭证可按需统一下发。")
                .font(.caption)
                .foregroundStyle(.secondary)
        }
    }

    private var commonConfigSection: some View {
        Section("公共部署参数（可选统一下发）") {
            Toggle("同步下发公共部署配置到所选节点", isOn: $applyConfig)
            if applyConfig {
                TextField("Jasna 安装目录 (jasna_root)", text: $jasnaRoot)
                    .font(.caption.monospaced())
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("默认输出目录 (output_dir)", text: $outputDir)
                    .font(.caption.monospaced())
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                Picker("默认上传 / 归档通道", selection: $uploadMode) {
                    Text("不自动上传 (none)").tag("none")
                    Text("本地目录归档 (local_dir)").tag("local_dir")
                    Text("rclone 无头上传 (rclone)").tag("rclone")
                }
                TextField("上传 / 归档目录 (local_copy_dir)", text: $localCopyDir)
                    .font(.caption.monospaced())
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("指定 Jasna 版本号 (留空=最新)", text: $releaseVersion)
                    .font(.caption.monospaced())
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                Stepper("手动并行上限：\(maxConcurrent)", value: $maxConcurrent, in: 1...3)
                Toggle("自动升级远端 Worker", isOn: $autoUpgradeWorker)
            }
        }
    }

    private var rcloneSection: some View {
        Section("共享 rclone.conf 凭证（可选统一下发）") {
            Toggle("统一下发共享 rclone.conf 到所选节点", isOn: $syncRcloneConfig)
            if syncRcloneConfig {
                if cfgMeta?.rcloneConfigSet == true && !clearRclone {
                    Label("本机已存共享 rclone.conf（下方留空则直接下发已保存配置）", systemImage: "checkmark.circle.fill")
                        .font(.caption)
                        .foregroundColor(.green)
                }
                TextEditor(text: $rcloneConfig)
                    .font(.caption.monospaced())
                    .frame(minHeight: 90)
                if cfgMeta?.rcloneConfigSet == true {
                    Toggle("保存默认配置时清除已存储的 rclone.conf", isOn: $clearRclone)
                        .tint(.red)
                }
            }
        }
    }

    private var optionsSection: some View {
        Section("部署选项") {
            Toggle("对已部署节点同步检查更新 (update)", isOn: $updateExisting)
        }
    }

    private var saveDefaultsSection: some View {
        Section {
            Button {
                Task { await saveDefaultsOnly() }
            } label: {
                HStack {
                    if savingDefaults {
                        ProgressView().padding(.trailing, 4)
                    }
                    Text(savingDefaults ? "保存中..." : "仅保存为默认配置")
                        .fontWeight(.semibold)
                }
            }
            .disabled(submitting || savingDefaults)
        } footer: {
            Text("任务级推理与编码参数可在「发布任务」时按需调整；此处保存的公共配置会自动作为新节点与下次批量部署的默认值。")
        }
    }

    private func resultsSection(_ res: BatchDeployNodesResponse) -> some View {
        Section("批量部署结果（启动 \(res.started) · 已最新 \(res.succeeded) · 失败 \(res.failed)）") {
            ForEach(res.results) { item in
                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(item.name.isEmpty ? item.nodeKey : item.name)
                            .font(.subheadline.weight(.medium))
                        Text(item.ok ? (item.message.isEmpty ? item.stage : item.message) : item.error)
                            .font(.caption2)
                            .foregroundColor(item.ok ? .green : .red)
                    }
                    Spacer()
                    if let onOpenNodeManage {
                        Button("查看") {
                            dismiss()
                            onOpenNodeManage(item.nodeKey)
                        }
                        .font(.caption)
                    }
                }
            }
        }
    }

    private func hydrateOnce() {
        guard !initializedSelection else { return }
        initializedSelection = true

        let undeployed = nodes.filter { $0.online && $0.overviewReady && !$0.jasnaInstalled && !$0.deployBusy }.map(\.nodeKey)
        if !undeployed.isEmpty {
            selectedNodes = Set(undeployed)
        } else {
            selectedNodes = Set(nodes.filter { $0.online && !$0.deployBusy }.map(\.nodeKey))
        }

        if let cfg = cfgMeta?.config {
            if !cfg.jasnaRoot.isEmpty { jasnaRoot = cfg.jasnaRoot }
            if !cfg.outputDir.isEmpty { outputDir = cfg.outputDir }
            if ["none", "local_dir", "rclone"].contains(cfg.uploadMode) {
                uploadMode = cfg.uploadMode
            }
            if !cfg.localCopyDir.isEmpty { localCopyDir = cfg.localCopyDir }
            releaseVersion = cfg.releaseVersion
            maxConcurrent = max(1, min(3, cfg.maxConcurrent))
            autoUpgradeWorker = cfg.autoUpgradeWorker
        }
        syncRcloneConfig = cfgMeta?.rcloneConfigSet == true
    }

    private func saveDefaultsOnly() async {
        savingDefaults = true
        defer { savingDefaults = false }
        var payload = cfgMeta?.config ?? JasnaConfig()
        payload.jasnaRoot = jasnaRoot.trimmingCharacters(in: .whitespacesAndNewlines)
        if payload.jasnaRoot.isEmpty { payload.jasnaRoot = "~/jasna-pipeline" }
        payload.outputDir = outputDir.trimmingCharacters(in: .whitespacesAndNewlines)
        payload.uploadMode = uploadMode
        payload.autoUpload = uploadMode != "none"
        payload.localCopyDir = localCopyDir.trimmingCharacters(in: .whitespacesAndNewlines)
        payload.releaseVersion = releaseVersion.trimmingCharacters(in: .whitespacesAndNewlines)
        payload.maxConcurrent = maxConcurrent
        payload.autoUpgradeWorker = autoUpgradeWorker
        payload.gpuIndex = ""
        payload.licenseCode = ""
        payload.rcloneConfig = clearRclone ? "" : rcloneConfig.trimmingCharacters(in: .whitespacesAndNewlines)
        do {
            let updated = try await store.api.updateJasnaConfig(
                payload,
                clearLicenseCode: true,
                clearRcloneConfig: clearRclone
            )
            cfgMeta = updated
            if clearRclone { rcloneConfig = "" }
            store.showToast(.success, title: "批量部署默认配置已保存")
        } catch {
            store.showToast(.error, title: "保存默认配置失败", detail: error.localizedDescription)
        }
    }

    private func badgeText(for n: NodeScheduleCandidate) -> String {
        if !n.online { return "离线" }
        if n.deployBusy { return "部署中" }
        if !n.overviewReady { return "探测中" }
        if !n.jasnaInstalled { return "未部署 Jasna" }
        if !n.activated { return "未激活" }
        return n.eligibleForRun ? "已就绪" : "未就绪"
    }

    private func badgeColor(for n: NodeScheduleCandidate) -> Color {
        if !n.online { return .secondary }
        if n.deployBusy || !n.overviewReady { return .blue }
        if !n.jasnaInstalled { return .red }
        if !n.activated { return .orange }
        return n.eligibleForRun ? .green : .secondary
    }

    private func submit() async {
        submitting = true
        defer { submitting = false }
        let payload = BatchDeployNodesRequest(
            nodes: Array(selectedNodes),
            update: updateExisting,
            applyConfig: applyConfig,
            jasnaRoot: applyConfig ? jasnaRoot.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
            outputDir: applyConfig ? outputDir.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
            uploadMode: applyConfig ? uploadMode : nil,
            localCopyDir: applyConfig ? localCopyDir.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
            releaseVersion: applyConfig ? releaseVersion.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
            maxConcurrent: applyConfig ? maxConcurrent : nil,
            autoUpgradeWorker: applyConfig ? autoUpgradeWorker : nil,
            syncRcloneConfig: syncRcloneConfig,
            rcloneConfig: rcloneConfig.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : rcloneConfig
        )
        do {
            let res = try await store.api.batchDeployJasnaNodes(payload)
            if res.queued {
                store.showToast(
                    .success,
                    title: "已在后台下发批量部署（共 \(res.total) 台节点）",
                    detail: "可在算力节点卡片实时查看每台节点的部署状态与进度"
                )
                Task { await store.refreshTaskPool() }
                dismiss()
                return
            }
            response = res
            store.showToast(
                res.failed == 0 ? .success : .warning,
                title: "批量部署：启动 \(res.started)，已最新 \(res.succeeded)，失败 \(res.failed)"
            )
            await store.refreshTaskPool()
        } catch {
            store.showToast(.error, title: "批量部署失败", detail: error.localizedDescription)
        }
    }
}
