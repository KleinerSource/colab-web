import SwiftUI
import UIKit

struct JasnaBatchDeploySheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss
    @Environment(\.colorScheme) private var colorScheme

    @Binding var cfgMeta: JasnaConfigResponse?
    var onOpenNodeManage: ((String) -> Void)? = nil

    @State private var selectedNodes: Set<String> = []
    @State private var initializedSelection = false

    @State private var applyConfig = true
    @State private var workDir = "~/jasna-work"
    @State private var jasnaRoot = "/root/jasna-pipeline"
    @State private var downloadDir = "inputs"
    @State private var outputDir = "outputs"
    @State private var uploadMode = "none"
    @State private var localCopyDir = ""
    @State private var releaseVersion = ""
    @State private var maxConcurrent = 3
    @State private var autoUpgradeWorker = true

    @State private var syncRcloneConfig = false
    @State private var rcloneConfig = ""
    @State private var autoActivate = false
    @State private var selectedDeployKeyId = ""

    @State private var submitting = false
    @State private var savingDefaults = false
    @State private var response: BatchDeployNodesResponse?

    private var rawNodes: [NodeScheduleCandidate] {
        store.taskPool?.nodes ?? []
    }

    private var deployableNodes: [NodeScheduleCandidate] {
        rawNodes.filter { !$0.jasnaInstalled }
    }

    private var deployedCount: Int {
        max(0, rawNodes.count - deployableNodes.count)
    }

    private var sortedNodes: [NodeScheduleCandidate] {
        TaskCenterHelpers.sortedNodesForBatchDeploy(deployableNodes)
    }

    private var onlineKeys: [String] {
        deployableNodes.filter(\.online).map(\.nodeKey)
    }

    var body: some View {
        NavigationStack {
            Form {
                selectionSection
                commonConfigSection
                if applyConfig && uploadMode == "rclone" {
                    rcloneSection
                }
                optionsAndDefaultsSection

                if let response {
                    resultsSection(response)
                }
            }
            .onChange(of: applyConfig) { enabled in
                if !enabled {
                    syncRcloneConfig = false
                }
            }
            .onChange(of: uploadMode) { mode in
                if mode != "rclone" {
                    syncRcloneConfig = false
                }
            }
            .onChange(of: deployableNodes.map(\.nodeKey)) { keys in
                selectedNodes = selectedNodes.intersection(Set(keys))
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
            if sortedNodes.isEmpty {
                if rawNodes.isEmpty {
                    Text("暂无算力节点，请先通过「添加节点」接入服务器或本机 GPU。")
                        .font(.caption)
                        .foregroundColor(.secondary)
                } else {
                    Text("全部 \(rawNodes.count) 台算力节点均已部署 Jasna，已自动排除；如需调整单节点配置请在节点管理中操作（仍可修改下方参数并「仅保存为默认配置」）。")
                        .font(.caption)
                        .foregroundColor(.secondary)
                }
            } else {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        ActionPillButton(
                            title: "全选在线 (\(onlineKeys.count))",
                            tint: .green,
                            variant: .tinted,
                            size: .compact
                        ) {
                            selectedNodes = Set(onlineKeys)
                        }
                        .disabled(onlineKeys.isEmpty)

                        ActionPillButton(
                            title: "全选",
                            tint: .accentColor,
                            variant: .neutral,
                            size: .compact
                        ) {
                            selectedNodes = Set(deployableNodes.map(\.nodeKey))
                        }

                        ActionPillButton(
                            title: "清空",
                            tint: .secondary,
                            variant: .neutral,
                            size: .compact
                        ) {
                            selectedNodes.removeAll()
                        }
                        .disabled(selectedNodes.isEmpty)
                    }
                    .padding(.vertical, 2)
                }

                ForEach(sortedNodes) { node in
                    nodeSelectionRow(node)
                }
            }
        } header: {
            if deployedCount > 0 {
                Text("选择目标算力节点 (已选 \(selectedNodes.count)/\(deployableNodes.count) · 已排除 \(deployedCount) 台已部署)")
            } else {
                Text("选择目标算力节点 (已选 \(selectedNodes.count)/\(deployableNodes.count))")
            }
        }
    }

    private func nodeSelectionRow(_ node: NodeScheduleCandidate) -> some View {
        let isSelected = selectedNodes.contains(node.nodeKey)
        let badge = TaskCenterHelpers.readinessBadge(node)
        let gpuText = TaskCenterHelpers.gpuSummary(node.gpus, fallbackCount: node.gpuCount)
        let diskText = node.compactDiskSummaryText
        let isDeploying = node.deployBusy || node.deployStage == "queued" || node.deployStage == "deploying"
        let deployPct = max(0, min(100, Int(node.deployProgress.rounded())))

        return Button {
            if isSelected {
                selectedNodes.remove(node.nodeKey)
            } else {
                selectedNodes.insert(node.nodeKey)
            }
        } label: {
            HStack(spacing: 10) {
                Image(systemName: isSelected ? "checkmark.circle.fill" : "circle")
                    .font(.title3)
                    .foregroundColor(isSelected ? .accentColor : .secondary)

                VStack(alignment: .leading, spacing: 4) {
                    HStack(spacing: 6) {
                        Image(systemName: providerIcon(for: node.provider))
                            .font(.caption.weight(.semibold))
                            .foregroundColor(badge.color)
                        Text(node.name)
                            .font(.subheadline.weight(.semibold))
                            .foregroundColor(node.online ? .primary : .secondary)
                            .lineLimit(1)
                        Spacer(minLength: 4)
                        StatusBadge(
                            text: badge.label,
                            color: badge.color,
                            compact: true,
                            dot: node.eligibleForRun
                        )
                    }

                    HStack(spacing: 6) {
                        Text(gpuText)
                            .lineLimit(1)
                        Text("|")
                        HStack(spacing: 3) {
                            Image(systemName: "internaldrive")
                            Text(diskText)
                        }
                        .foregroundColor(node.isDiskLow ? .orange : .secondary)
                        if let ver = node.jasnaVersion, !ver.isEmpty, node.jasnaInstalled {
                            Text("|")
                            Text(ver)
                                .lineLimit(1)
                        }
                        Spacer(minLength: 0)
                        if isDeploying {
                            Text(deployPct > 0 ? "\(deployPct)%" : "部署中")
                                .font(.caption2.monospacedDigit().weight(.semibold))
                                .foregroundColor(.blue)
                        }
                    }
                    .font(.caption2.monospacedDigit())
                    .foregroundColor(.secondary)
                }
            }
            .padding(.vertical, 2)
            .opacity(node.online ? 1.0 : 0.65)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }

    private var commonConfigSection: some View {
        Section {
            Toggle("同步下发公共部署配置到所选节点", isOn: $applyConfig)
            if applyConfig {
                JasnaLabeledField(
                    title: "节点工作目录",
                    keyTag: "work_dir",
                    icon: "folder.badge.gearshape",
                    placeholder: "默认: ~/jasna-work (Colab 固定 /content)",
                    text: $workDir,
                    showInheritedBadge: false
                )
                JasnaLabeledField(
                    title: "Jasna 安装目录",
                    keyTag: "jasna_root",
                    icon: "shippingbox",
                    placeholder: "默认: /root/jasna-pipeline",
                    text: $jasnaRoot,
                    showInheritedBadge: false
                )
                JasnaLabeledField(
                    title: "默认下载 / 输入目录",
                    keyTag: "download_dir",
                    icon: "arrow.down.doc",
                    placeholder: "默认: inputs (基于 work_dir)",
                    text: $downloadDir,
                    showInheritedBadge: false
                )
                JasnaLabeledField(
                    title: "默认输出目录",
                    keyTag: "output_dir",
                    icon: "film.stack",
                    placeholder: "默认: outputs (基于 work_dir)",
                    text: $outputDir,
                    showInheritedBadge: false
                )
                Picker("默认上传 / 归档通道", selection: $uploadMode) {
                    Text("不自动上传 (none)").tag("none")
                    Text("本地目录归档 (local_dir)").tag("local_dir")
                    Text("rclone 无头上传 (rclone)").tag("rclone")
                }
                if uploadMode == "local_dir" {
                    JasnaLabeledField(
                        title: "本地归档目录",
                        keyTag: "local_copy_dir",
                        icon: "externaldrive",
                        placeholder: "默认: jasna-archive (基于 work_dir)",
                        text: $localCopyDir,
                        showInheritedBadge: false
                    )
                }
                JasnaLabeledField(
                    title: "指定 Jasna 版本",
                    keyTag: "release_version",
                    icon: "tag",
                    placeholder: "留空安装最新正式版",
                    text: $releaseVersion,
                    showInheritedBadge: true
                )
                Stepper("手动并行上限：\(maxConcurrent)", value: $maxConcurrent, in: 1...24)
                Toggle("自动升级远端 Worker", isOn: $autoUpgradeWorker)
            }
        } header: {
            Text("公共部署参数 (可选统一下发)")
        } footer: {
            Text("Google Drive 目标路径 (drive_dest)、GD 挂载目录 (drive_mount_dir) 与默认 CUDA GPU 索引均保持单节点独立配置，不会被批量部署覆盖。")
        }
    }

    private var rcloneSection: some View {
        Section {
            Toggle("同步 rclone.conf 到所选节点", isOn: $syncRcloneConfig)
            if syncRcloneConfig {
                ZStack(alignment: .topLeading) {
                    if rcloneConfig.isEmpty {
                        Text("粘贴完整 [gdrive] 配置区块")
                            .font(.caption.monospaced())
                            .foregroundColor(.secondary)
                            .padding(.horizontal, 12)
                            .padding(.vertical, 12)
                    }
                    TextEditor(text: $rcloneConfig)
                        .font(.caption.monospaced())
                        .frame(minHeight: 96)
                        .padding(6)
                        .opacity(rcloneConfig.isEmpty ? 0.85 : 1.0)
                }
                .background(AppTheme.insetBackground)
                .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                .overlay(
                    RoundedRectangle(cornerRadius: 10, style: .continuous)
                        .strokeBorder(AppTheme.hairlineBorder(for: colorScheme), lineWidth: 0.5)
                )

                Button {
                    UIPasteboard.general.string = "rclone authorize \"drive\""
                    store.showToast(.success, title: "已复制授权命令")
                } label: {
                    Label("复制 rclone authorize 命令", systemImage: "doc.on.doc")
                }
            }
        } header: {
            Text("rclone.conf 凭证")
        } footer: {
            Text("部署所选节点时将自动检测并安装 rclone 环境（若已安装则跳过）。")
        }
    }

    private var optionsAndDefaultsSection: some View {
        let unactivatedSelected = deployableNodes.filter { selectedNodes.contains($0.nodeKey) && !$0.activated }.count
        let enabledKeys = (store.jasnaKeys?.keys ?? []).filter { $0.enabled && $0.maxSlots > 0 }
        let totalParallelCapacity = store.jasnaKeys?.summary.totalProcessCapacity ?? 0
        return Section {
            Toggle("部署完成后自动使用 Key 在线激活", isOn: $autoActivate)
            if autoActivate {
                HStack {
                    Text("Key 池并行总名额")
                        .font(.caption)
                        .foregroundColor(.secondary)
                    Spacer()
                    Text("总名额 \(totalParallelCapacity) · 待激活 \(unactivatedSelected) 台")
                        .font(.caption.monospacedDigit())
                        .foregroundColor(enabledKeys.isEmpty ? .orange : .green)
                }
                if !enabledKeys.isEmpty {
                    Picker("激活使用的 Key", selection: $selectedDeployKeyId) {
                        Text("自动均衡分配 Key 池").tag("")
                        ForEach(enabledKeys) { key in
                            Text("\(key.name) (并行 \(key.activeProcesses)/\(max(0, key.maxSlots)) · 已激活 \(key.activeDevices) 台)")
                                .tag(key.id)
                        }
                    }
                }
                Text("同一个 Key 可部署超过 3 台设备，运行 Jasna 时共享该 Key 的全局并发进程名额。")
                    .font(.caption2)
                    .foregroundColor(.secondary)
            }
            Button {
                Task { await saveDefaultsOnly() }
            } label: {
                HStack(spacing: 8) {
                    if savingDefaults {
                        ProgressView()
                    } else {
                        Image(systemName: "square.and.arrow.down")
                    }
                    Text(savingDefaults ? "保存中..." : "仅保存为默认配置")
                        .fontWeight(.semibold)
                }
            }
            .disabled(submitting || savingDefaults)
        } header: {
            Text("部署策略与默认模板")
        } footer: {
            Text("此处保存的公共配置会自动作为新增节点与下次批量部署的默认参数。")
        }
    }

    private func resultsSection(_ res: BatchDeployNodesResponse) -> some View {
        Section("批量部署结果 (启动 \(res.started) / 已最新 \(res.succeeded) / 失败 \(res.failed))") {
            ForEach(res.results) { item in
                HStack(spacing: 10) {
                    Image(systemName: item.ok ? "checkmark.circle.fill" : "xmark.circle.fill")
                        .font(.subheadline)
                        .foregroundColor(item.ok ? .green : .red)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(item.name.isEmpty ? item.nodeKey : item.name)
                            .font(.subheadline.weight(.medium))
                        Text(item.ok ? (item.message.isEmpty ? item.stage : item.message) : item.error)
                            .font(.caption2)
                            .foregroundColor(item.ok ? .green : .red)
                    }
                    Spacer()
                    if let onOpenNodeManage {
                        ActionPillButton(title: "查看", tint: .accentColor, variant: .neutral, size: .compact) {
                            dismiss()
                            onOpenNodeManage(item.nodeKey)
                        }
                    }
                }
            }
        }
    }

    private func providerIcon(for provider: String) -> String {
        switch provider.lowercased() {
        case "local": return "desktopcomputer"
        case "ssh": return "server.rack"
        default: return "cloud.fill"
        }
    }

    private func applyGlobalDefaults(_ cfg: JasnaConfig) {
        if !cfg.workDir.isEmpty { workDir = cfg.workDir }
        if !cfg.jasnaRoot.isEmpty { jasnaRoot = cfg.jasnaRoot }
        let dl = cfg.downloadDir.trimmingCharacters(in: .whitespacesAndNewlines)
        if !dl.isEmpty && !["/content/jasna-inputs", "~/jasna-work/inputs", "~/jasna-workspace/inputs"].contains(dl) {
            downloadDir = dl
        } else {
            downloadDir = "inputs"
        }
        let od = cfg.outputDir.trimmingCharacters(in: .whitespacesAndNewlines)
        if !od.isEmpty && !["~/jasna-work/outputs", "~/jasna-workspace/outputs"].contains(od) {
            outputDir = od
        } else {
            outputDir = "outputs"
        }
        if ["none", "local_dir", "rclone"].contains(cfg.uploadMode) {
            uploadMode = cfg.uploadMode
        }
        let lc = cfg.localCopyDir.trimmingCharacters(in: .whitespacesAndNewlines)
        if !lc.isEmpty && !["~/jasna-archive", "~/jasna-work/jasna-archive", "~/jasna-workspace/jasna-archive"].contains(lc) {
            localCopyDir = lc
        } else {
            localCopyDir = "jasna-archive"
        }
        releaseVersion = cfg.releaseVersion
        maxConcurrent = max(1, min(24, cfg.maxConcurrent))
        autoUpgradeWorker = cfg.autoUpgradeWorker
    }

    private func hydrateOnce() {
        guard !initializedSelection else { return }
        initializedSelection = true

        let readyOnline = deployableNodes.filter { $0.online && $0.overviewReady && !$0.deployBusy }.map(\.nodeKey)
        if !readyOnline.isEmpty {
            selectedNodes = Set(readyOnline)
        } else {
            selectedNodes = Set(deployableNodes.filter { $0.online && !$0.deployBusy }.map(\.nodeKey))
        }

        if let cfg = cfgMeta?.config {
            applyGlobalDefaults(cfg)
        }
        syncRcloneConfig = false
        Task {
            if let latest = try? await store.api.getJasnaConfig() {
                cfgMeta = latest
                applyGlobalDefaults(latest.config)
            }
        }
    }

    private func saveDefaultsOnly() async {
        savingDefaults = true
        defer { savingDefaults = false }
        let globalMode = uploadMode == "rclone" ? "none" : uploadMode
        var payload = cfgMeta?.config ?? JasnaConfig()
        payload.workDir = workDir.trimmingCharacters(in: .whitespacesAndNewlines)
        if payload.workDir.isEmpty { payload.workDir = "~/jasna-work" }
        payload.jasnaRoot = jasnaRoot.trimmingCharacters(in: .whitespacesAndNewlines)
        if payload.jasnaRoot.isEmpty { payload.jasnaRoot = "/root/jasna-pipeline" }
        payload.downloadDir = downloadDir.trimmingCharacters(in: .whitespacesAndNewlines)
        if payload.downloadDir.isEmpty { payload.downloadDir = "inputs" }
        payload.outputDir = outputDir.trimmingCharacters(in: .whitespacesAndNewlines)
        if payload.outputDir.isEmpty { payload.outputDir = "outputs" }
        payload.uploadMode = globalMode
        payload.autoUpload = globalMode != "none"
        let trimmedLocalCopy = localCopyDir.trimmingCharacters(in: .whitespacesAndNewlines)
        payload.localCopyDir = globalMode == "local_dir" ? (trimmedLocalCopy.isEmpty ? "jasna-archive" : trimmedLocalCopy) : ""
        payload.releaseVersion = releaseVersion.trimmingCharacters(in: .whitespacesAndNewlines)
        payload.maxConcurrent = maxConcurrent
        payload.autoUpgradeWorker = autoUpgradeWorker
        payload.licenseCode = ""
        payload.rcloneConfig = ""
        do {
            let updated = try await store.api.updateJasnaConfig(
                payload,
                clearLicenseCode: false,
                clearRcloneConfig: true
            )
            cfgMeta = updated
            rcloneConfig = ""
            store.showToast(.success, title: "批量部署默认配置已保存")
        } catch {
            store.showToast(.error, title: "保存默认配置失败", detail: error.localizedDescription)
        }
    }

    private func submit() async {
        let deployableKeySet = Set(deployableNodes.map(\.nodeKey))
        let targetNodes = Array(selectedNodes.intersection(deployableKeySet))
        guard !targetNodes.isEmpty else {
            store.showToast(.error, title: "请至少选择一个待部署的算力节点")
            return
        }
        let trimmedRclone = rcloneConfig.trimmingCharacters(in: .whitespacesAndNewlines)
        let effectiveSyncRclone = applyConfig && uploadMode == "rclone" && syncRcloneConfig
        if effectiveSyncRclone && trimmedRclone.isEmpty {
            store.showToast(.error, title: "请填写 rclone.conf 内容", detail: "请先粘贴要同步到所选节点的 rclone.conf。")
            return
        }
        submitting = true
        defer { submitting = false }
        let trimmedLocalCopy = localCopyDir.trimmingCharacters(in: .whitespacesAndNewlines)
        let payload = BatchDeployNodesRequest(
            nodes: targetNodes,
            update: false,
            applyConfig: applyConfig,
            workDir: applyConfig ? workDir.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
            jasnaRoot: applyConfig ? jasnaRoot.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
            downloadDir: applyConfig ? downloadDir.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
            outputDir: applyConfig ? outputDir.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
            uploadMode: applyConfig ? uploadMode : nil,
            localCopyDir: (applyConfig && uploadMode == "local_dir") ? (trimmedLocalCopy.isEmpty ? nil : trimmedLocalCopy) : nil,
            releaseVersion: applyConfig ? releaseVersion.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
            maxConcurrent: applyConfig ? maxConcurrent : nil,
            autoUpgradeWorker: applyConfig ? autoUpgradeWorker : nil,
            syncRcloneConfig: effectiveSyncRclone,
            rcloneConfig: effectiveSyncRclone ? trimmedRclone : nil,
            autoActivate: autoActivate,
            preferredKeyIds: (autoActivate && !selectedDeployKeyId.isEmpty) ? [selectedDeployKeyId] : nil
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
