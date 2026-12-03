import SwiftUI
import UIKit

struct JasnaConfigSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    @Binding var cfgMeta: JasnaConfigResponse?
    var session: String? = nil
    var connectUrl: String? = nil
    var supportsDriveMount: Bool = true
    var rcloneConfigured: Bool = false
    var driveMounted: Bool = false
    var onOverviewUpdated: (() -> Void)? = nil

    @State private var nodeCfg: SessionJasnaConfigResponse?
    @State private var loadingNodeCfg = false
    @State private var loadError = ""

    @State private var workDir = ""
    @State private var jasnaRoot = ""
    @State private var downloadDir = ""
    @State private var outputDir = ""
    @State private var releaseVersion = ""
    @State private var maxConcurrent = 0
    @State private var gpuIndex = ""

    @State private var uploadMode = ""
    @State private var localCopyDir = ""
    @State private var uploadSuffixOverridden = false
    @State private var uploadSuffix = ""

    @State private var driveDest = ""
    @State private var driveMountDir = ""
    @State private var driveChunkSize = ""
    @State private var driveTransfers = 0

    @State private var rcloneConfigText = ""
    @State private var clearRclone = false
    @State private var saving = false
    @State private var testing = false
    @State private var testResultOK: Bool?
    @State private var testResultMessage: String = ""
    @State private var mountState: DriveMountState?
    @State private var mountBusy = false
    @State private var mountPollTask: Task<Void, Never>?

    private var trimmedSession: String {
        (session ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var hasActiveSession: Bool {
        !trimmedSession.isEmpty
    }

    private var effectiveSupportsDriveMount: Bool {
        nodeCfg?.supportsDriveMount ?? supportsDriveMount
    }

    private var effectiveSupportsGPUIndex: Bool {
        nodeCfg?.supportsGPUIndex ?? false
    }

    private var effectiveSupportsWorkDir: Bool {
        nodeCfg?.supportsWorkDir ?? false
    }

    private var isDriveMountedNow: Bool {
        effectiveSupportsDriveMount && (driveMounted || (mountState?.mounted == true))
    }

    private var effectiveUploadMode: String {
        let mode = uploadMode.isEmpty ? (nodeCfg?.effective.uploadMode ?? "none") : uploadMode
        return mode.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var providerScopeText: String {
        guard let cfg = nodeCfg else { return effectiveSupportsDriveMount ? "Colab 节点" : "私有节点" }
        switch cfg.provider {
        case "local": return "本机 GPU 节点"
        case "ssh": return "SSH 节点"
        default:
            if let acc = cfg.accountName, !acc.isEmpty {
                return "Colab 账号 (\(acc))"
            }
            return "Colab 节点"
        }
    }

    private func effectiveOrFallback(_ raw: String?, _ fallback: String) -> String {
        let trimmed = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? fallback : trimmed
    }

    private func uploadModeLabel(_ mode: String) -> String {
        switch mode.trimmingCharacters(in: .whitespacesAndNewlines) {
        case "none": return "仅保留在节点本地"
        case "local_dir": return "归档到节点本地目录"
        case "rclone": return "Google Drive (rclone)"
        case "drive_mount": return "Google Drive 挂载盘 (/content/drive)"
        default: return "未设置"
        }
    }

    var body: some View {
        NavigationStack {
            Form {
                if hasActiveSession {
                    Section("当前节点状态") {
                        HStack {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(nodeCfg?.nodeName.isEmpty == false ? (nodeCfg?.nodeName ?? trimmedSession) : trimmedSession)
                                    .font(.subheadline.weight(.semibold))
                                Text("\(trimmedSession) | \(providerScopeText)")
                                    .font(.caption.monospaced())
                                    .foregroundStyle(.secondary)
                            }
                            Spacer()
                            StatusBadge(
                                text: rcloneConfigured ? "rclone 已就绪" : (isDriveMountedNow ? "/content/drive 已挂载" : (effectiveUploadMode == "local_dir" ? "本地归档" : (effectiveUploadMode == "none" ? "本地保留" : "凭证未配置"))),
                                color: (rcloneConfigured || isDriveMountedNow || effectiveUploadMode == "local_dir" || effectiveUploadMode == "none") ? .green : .orange,
                                compact: true
                            )
                        }
                        if let eff = nodeCfg?.effective {
                            VStack(alignment: .leading, spacing: 4) {
                                HStack(spacing: 6) {
                                    Text("生效安装")
                                        .font(.caption2.weight(.semibold))
                                        .foregroundColor(.secondary)
                                    Text(eff.jasnaRoot)
                                        .font(.caption2.monospaced())
                                        .foregroundColor(.primary)
                                        .lineLimit(1)
                                        .truncationMode(.middle)
                                }
                                if !eff.outputDir.isEmpty {
                                    HStack(spacing: 6) {
                                        Text("生效输出")
                                            .font(.caption2.weight(.semibold))
                                            .foregroundColor(.secondary)
                                        Text(eff.outputDir)
                                            .font(.caption2.monospaced())
                                            .foregroundColor(.primary)
                                            .lineLimit(1)
                                            .truncationMode(.middle)
                                    }
                                }
                            }
                        }
                    }
                }

                if loadingNodeCfg && nodeCfg == nil {
                    Section {
                        HStack(spacing: 10) {
                            ProgressView()
                            Text("正在读取节点独立配置...")
                                .font(.subheadline)
                                .foregroundStyle(.secondary)
                        }
                    }
                } else if !loadError.isEmpty && nodeCfg == nil {
                    Section("读取配置失败") {
                        Text(loadError)
                            .font(.caption)
                            .foregroundColor(.orange)
                        Button("重试读取") {
                            Task { await loadNodeConfig() }
                        }
                    }
                } else if let cfg = nodeCfg {
                    let eff = cfg.effective
                    Section {
                        if effectiveSupportsWorkDir {
                            JasnaLabeledField(
                                title: "节点工作目录",
                                keyTag: "work_dir",
                                icon: "folder.badge.gearshape",
                                placeholder: "默认: \(effectiveOrFallback(eff.workDir, "~/jasna-work"))",
                                text: $workDir
                            )
                        } else {
                            VStack(alignment: .leading, spacing: 6) {
                                HStack(spacing: 6) {
                                    Image(systemName: "folder.badge.gearshape")
                                        .font(.caption.weight(.semibold))
                                        .foregroundColor(.secondary)
                                        .frame(width: 16)
                                    Text("节点工作目录")
                                        .font(.caption.weight(.semibold))
                                        .foregroundColor(.primary)
                                    Spacer(minLength: 4)
                                    Text("work_dir")
                                        .font(.caption2.monospaced())
                                        .foregroundColor(.secondary)
                                        .padding(.horizontal, 6)
                                        .padding(.vertical, 2)
                                        .background(AppTheme.insetBackground)
                                        .clipShape(Capsule())
                                    Text("Colab 固定")
                                        .font(.system(size: 10, weight: .semibold))
                                        .foregroundColor(.secondary)
                                }
                                Text("/content")
                                    .font(.callout.monospaced())
                                    .foregroundColor(.secondary)
                                    .frame(maxWidth: .infinity, alignment: .leading)
                                    .padding(.horizontal, 10)
                                    .padding(.vertical, 8)
                                    .background(AppTheme.insetBackground)
                                    .clipShape(RoundedRectangle(cornerRadius: 9, style: .continuous))
                            }
                            .padding(.vertical, 3)
                        }
                        JasnaLabeledField(
                            title: "Jasna 安装目录",
                            keyTag: "jasna_root",
                            icon: "shippingbox",
                            placeholder: "默认: \(effectiveOrFallback(eff.jasnaRoot, "~/jasna"))",
                            text: $jasnaRoot
                        )
                        JasnaLabeledField(
                            title: "默认下载 / 输入目录",
                            keyTag: "download_dir",
                            icon: "arrow.down.doc",
                            placeholder: "默认: \(effectiveOrFallback(eff.downloadDir, "跟随工作目录"))",
                            text: $downloadDir
                        )
                        JasnaLabeledField(
                            title: "默认输出目录",
                            keyTag: "output_dir",
                            icon: "film.stack",
                            placeholder: "默认: \(effectiveOrFallback(eff.outputDir, "跟随工作目录"))",
                            text: $outputDir
                        )
                        JasnaLabeledField(
                            title: "指定 Jasna 版本",
                            keyTag: "release_version",
                            icon: "tag",
                            placeholder: effectiveOrFallback(eff.releaseVersion, "留空跟随默认版本"),
                            text: $releaseVersion
                        )
                        Picker("手动并行上限", selection: $maxConcurrent) {
                            Text("跟随默认 (当前 \(eff.maxConcurrent))").tag(0)
                            Text("1 个并发槽位").tag(1)
                            Text("2 个并发槽位").tag(2)
                            Text("3 个并发槽位").tag(3)
                        }
                        if effectiveSupportsGPUIndex {
                            JasnaLabeledField(
                                title: "默认 CUDA GPU",
                                keyTag: "gpu_index",
                                icon: "cpu",
                                placeholder: effectiveOrFallback(eff.gpuIndex, "留空自动选空闲卡 (如 0 或 0,1)"),
                                text: $gpuIndex
                            )
                        }
                    } header: {
                        Text("Jasna 环境与文件路径")
                    } footer: {
                        Text("支持 / 绝对路径或 ~/ 路径；留空项自动继承默认配置并显示生效默认值。批量部署参数请在任务中心「批量部署」统一维护。")
                    }

                    Section("输出归档通道与文件后缀") {
                        Picker("上传 / 归档通道", selection: $uploadMode) {
                            Text("跟随默认 (\(uploadModeLabel(eff.uploadMode)))").tag("")
                            Text("仅保留在节点本地").tag("none")
                            Text("归档到节点本地目录").tag("local_dir")
                            Text("Google Drive (rclone)").tag("rclone")
                            if effectiveSupportsDriveMount {
                                Text("Google Drive 挂载盘 (/content/drive)").tag("drive_mount")
                            }
                        }
                        if uploadMode == "local_dir" || (uploadMode.isEmpty && eff.uploadMode == "local_dir") || !localCopyDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                            JasnaLabeledField(
                                title: "本地归档目录",
                                keyTag: "local_copy_dir",
                                icon: "externaldrive",
                                placeholder: effectiveOrFallback(eff.localCopyDir, "输入节点本地归档目录"),
                                text: $localCopyDir
                            )
                        }
                        Toggle("自定义输出后缀", isOn: $uploadSuffixOverridden)
                        if uploadSuffixOverridden {
                            JasnaLabeledField(
                                title: "输出文件后缀",
                                keyTag: "upload_suffix",
                                icon: "doc.badge.ellipsis",
                                placeholder: "留空为无后缀 (如 .bin)",
                                text: $uploadSuffix,
                                showInheritedBadge: false
                            )
                        } else {
                            HStack {
                                Text("当前继承后缀")
                                Spacer()
                                Text(eff.uploadSuffix.isEmpty ? "(无后缀)" : eff.uploadSuffix)
                                    .font(.caption.monospaced())
                                    .foregroundStyle(.secondary)
                            }
                        }
                    }

                    Section {
                        JasnaLabeledField(
                            title: effectiveSupportsDriveMount ? "Google Drive 目标路径" : "rclone 目标路径",
                            keyTag: "drive_dest",
                            icon: "icloud.and.arrow.up",
                            placeholder: effectiveOrFallback(eff.driveDest, "如 gdrive:Jasna/output"),
                            text: $driveDest
                        )
                        if effectiveSupportsDriveMount {
                            JasnaLabeledField(
                                title: "Drive 挂载输出目录",
                                keyTag: "drive_mount_dir",
                                icon: "folder.fill",
                                placeholder: effectiveOrFallback(eff.driveMountDir, "如 /content/drive/MyDrive/Jasna"),
                                text: $driveMountDir
                            )
                        }
                        JasnaLabeledField(
                            title: "rclone 分块大小",
                            keyTag: "drive_chunk_size",
                            icon: "square.split.2x2",
                            placeholder: effectiveOrFallback(eff.driveChunkSize, "如 64M"),
                            text: $driveChunkSize
                        )
                        Stepper(
                            driveTransfers == 0 ? "rclone 并发传输：跟随默认 (\(eff.driveTransfers))" : "rclone 并发传输：\(driveTransfers)",
                            value: $driveTransfers,
                            in: 0...16
                        )
                    } header: {
                        Text(effectiveSupportsDriveMount ? "Colab Drive 目标与传输参数" : "单节点 rclone 目标与传输参数")
                    } footer: {
                        Text(
                            effectiveSupportsDriveMount
                                ? "Colab 节点支持交互式 /content/drive 挂载盘与 rclone 无头上传。"
                                : "SSH 与本机节点仅支持 rclone 上传（不支持 /content/drive 交互式挂载）。"
                        )
                    }

                    Section("rclone.conf 凭证（节点独立配置）") {
                        if nodeCfg?.nodeRcloneConfigSet == true && !clearRclone {
                            Label("当前节点已配置独立 rclone.conf", systemImage: "checkmark.circle.fill")
                                .font(.caption)
                                .foregroundColor(.green)
                        } else if nodeCfg?.globalRcloneConfigSet == true {
                            Label("当前继承共享 rclone.conf（粘贴新内容可覆盖）", systemImage: "arrow.triangle.branch")
                                .font(.caption)
                                .foregroundColor(.blue)
                        }
                        TextEditor(text: $rcloneConfigText)
                            .font(.caption.monospaced())
                            .frame(minHeight: 100)
                        if nodeCfg?.nodeRcloneConfigSet == true {
                            Toggle("保存时清除当前节点的独立 rclone.conf", isOn: $clearRclone)
                                .tint(.red)
                        }
                        Text("在有浏览器的电脑运行 rclone authorize \"drive\"，或粘贴完整 [gdrive] 配置区块。")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        Button {
                            UIPasteboard.general.string = "rclone authorize \"drive\""
                            store.showToast(.success, title: "已复制授权命令")
                        } label: {
                            Label("复制 rclone authorize 命令", systemImage: "doc.on.doc")
                        }
                    }

                    if effectiveSupportsDriveMount {
                        Section("/content/drive 挂载（仅 Colab 单节点）") {
                            Text("请直接点击下方按钮，由系统通过 CLI 将 Google Drive 挂载到当前设备（不要在 Colab scratchpad 网页挂载）：")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                            if hasActiveSession {
                                let sess = trimmedSession
                                let activeStage = mountState?.stage ?? "idle"
                                let mountInFlight = activeStage == "starting" || activeStage == "awaiting_auth" || activeStage == "mounting"
                                Button {
                                    Task { await startDirectDriveMount(session: sess) }
                                } label: {
                                    HStack {
                                        if mountBusy || activeStage == "starting" || activeStage == "mounting" {
                                            ProgressView().padding(.trailing, 4)
                                        }
                                        Text(isDriveMountedNow ? "重新验证 / 挂载 /content/drive" : "一键挂载 Drive 到当前设备")
                                            .fontWeight(.semibold)
                                    }
                                }
                                .disabled(mountBusy || mountInFlight)

                                if mountInFlight {
                                    Button("取消挂载", role: .destructive) {
                                        Task { await cancelDirectDriveMount(session: sess) }
                                    }
                                }

                                if activeStage == "awaiting_auth",
                                   let authStr = mountState?.authUrl,
                                   let authURL = URL(string: authStr) {
                                    Link(destination: authURL) {
                                        Label("1. 打开 Google Drive 授权页", systemImage: "safari")
                                    }
                                    Button {
                                        UIPasteboard.general.string = authStr
                                        store.showToast(.success, title: "已复制 Google 授权链接")
                                    } label: {
                                        Label("复制授权链接", systemImage: "doc.on.doc")
                                    }
                                    Button {
                                        Task { await confirmDirectDriveMount(session: sess) }
                                    } label: {
                                        Label("2. 我已完成授权，继续挂载", systemImage: "checkmark.circle.fill")
                                            .fontWeight(.semibold)
                                    }
                                    .disabled(mountBusy)
                                } else if activeStage == "succeeded" {
                                    Label("已成功挂载到 \(mountState?.mountPath ?? "/content/drive")", systemImage: "checkmark.circle.fill")
                                        .font(.caption)
                                        .foregroundColor(.green)
                                } else if activeStage == "failed", let err = mountState?.error, !err.isEmpty {
                                    Label(err, systemImage: "exclamationmark.triangle.fill")
                                        .font(.caption)
                                        .foregroundColor(.orange)
                                }
                            } else {
                                Text("请先选择并启动在线设备后再进行挂载。")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }
                    }

                    if hasActiveSession {
                        Section("同步到当前设备") {
                            Button {
                                Task { await saveAndTest() }
                            } label: {
                                HStack {
                                    if testing { ProgressView().padding(.trailing, 4) }
                                    Text(testing ? "同步测试中..." : "保存并同步测试当前节点")
                                        .fontWeight(.semibold)
                                }
                            }
                            .disabled(loadingNodeCfg || nodeCfg == nil || saving || testing)

                            if let ok = testResultOK {
                                Label(testResultMessage, systemImage: ok ? "checkmark.circle.fill" : "exclamationmark.triangle.fill")
                                    .font(.caption)
                                    .foregroundColor(ok ? .green : .orange)
                            }
                        }
                    }
                }
            }
            .navigationTitle("节点凭证与 Jasna 配置")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        Task { await save() }
                    } label: {
                        if saving { ProgressView() } else { Text("保存").fontWeight(.semibold) }
                    }
                    .disabled(loadingNodeCfg || nodeCfg == nil || saving || testing)
                }
            }
            .task(id: trimmedSession) {
                await loadNodeConfig()
            }
            .onDisappear {
                mountPollTask?.cancel()
                mountPollTask = nil
            }
        }
    }

    private func applyResponse(_ res: SessionJasnaConfigResponse) {
        nodeCfg = res
        workDir = res.config.workDir
        jasnaRoot = res.config.jasnaRoot
        downloadDir = res.config.downloadDir
        outputDir = res.config.outputDir
        releaseVersion = res.config.releaseVersion
        maxConcurrent = res.config.maxConcurrent
        gpuIndex = res.config.gpuIndex
        uploadMode = res.config.uploadMode
        localCopyDir = res.config.localCopyDir
        uploadSuffixOverridden = res.config.uploadSuffixOverridden
        uploadSuffix = res.config.uploadSuffix
        driveDest = res.config.driveDest
        driveMountDir = res.supportsDriveMount ? res.config.driveMountDir : ""
        driveChunkSize = res.config.driveChunkSize
        driveTransfers = res.config.driveTransfers
    }

    private func loadNodeConfig() async {
        guard hasActiveSession else { return }
        loadingNodeCfg = true
        loadError = ""
        defer { loadingNodeCfg = false }
        do {
            let res = try await store.api.getSessionJasnaConfig(session: trimmedSession)
            applyResponse(res)
        } catch {
            loadError = error.localizedDescription
        }
    }

    private func persistConfig() async throws -> SessionJasnaConfigResponse {
        guard hasActiveSession, let cur = nodeCfg else {
            throw APIError.serverError(status: 400, message: "尚未选择在线节点", hint: nil)
        }
        var body = SessionJasnaConfigUpdateBody(
            workDir: cur.supportsWorkDir ? workDir.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
            jasnaRoot: jasnaRoot.trimmingCharacters(in: .whitespacesAndNewlines),
            downloadDir: downloadDir.trimmingCharacters(in: .whitespacesAndNewlines),
            outputDir: outputDir.trimmingCharacters(in: .whitespacesAndNewlines),
            releaseVersion: releaseVersion.trimmingCharacters(in: .whitespacesAndNewlines),
            maxConcurrent: maxConcurrent,
            gpuIndex: cur.supportsGPUIndex ? gpuIndex.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
            uploadMode: (!cur.supportsDriveMount && uploadMode == "drive_mount") ? "" : uploadMode,
            localCopyDir: localCopyDir.trimmingCharacters(in: .whitespacesAndNewlines),
            uploadSuffix: uploadSuffixOverridden ? uploadSuffix.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
            clearUploadSuffix: uploadSuffixOverridden ? false : true,
            driveDest: driveDest.trimmingCharacters(in: .whitespacesAndNewlines),
            driveMountDir: cur.supportsDriveMount ? driveMountDir.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
            driveChunkSize: driveChunkSize.trimmingCharacters(in: .whitespacesAndNewlines),
            driveTransfers: driveTransfers,
            rcloneConfig: rcloneConfigText,
            clearRcloneConfig: clearRclone
        )
        if !cur.supportsDriveMount {
            body.driveMountDir = nil
        }
        let res = try await store.api.updateSessionJasnaConfig(session: trimmedSession, body: body)
        applyResponse(res)
        rcloneConfigText = ""
        clearRclone = false
        return res
    }

    private func save() async {
        saving = true
        defer { saving = false }
        let trimmedRclone = rcloneConfigText.trimmingCharacters(in: .whitespacesAndNewlines)
        let didClearRclone = clearRclone
        do {
            let res = try await persistConfig()
            let effMode = res.effective.uploadMode.lowercased()
            if hasActiveSession, effMode == "rclone", !didClearRclone,
               (!trimmedRclone.isEmpty || (res.rcloneConfigSet && !rcloneConfigured)) {
                if let testRes = try? await store.api.jasnaTestUpload(
                    session: trimmedSession,
                    uploadMode: "rclone",
                    driveDest: res.effective.driveDest,
                    driveMountDir: res.supportsDriveMount ? res.effective.driveMountDir : nil,
                    localCopyDir: nil,
                    rcloneConfig: trimmedRclone.isEmpty ? nil : trimmedRclone
                ) {
                    onOverviewUpdated?()
                    store.showToast(testRes.ok ? .success : .warning, title: testRes.ok ? "节点配置已保存并同步凭证" : "节点配置已保存（检测提示）", detail: testRes.message)
                    dismiss()
                    return
                }
            }
            onOverviewUpdated?()
            store.showToast(.success, title: "节点 Jasna 与通道配置已保存")
            dismiss()
        } catch {
            store.showToast(.error, title: "保存失败", detail: error.localizedDescription)
        }
    }

    private func saveAndTest() async {
        guard hasActiveSession else { return }
        testing = true
        defer { testing = false }
        let trimmedRclone = rcloneConfigText.trimmingCharacters(in: .whitespacesAndNewlines)
        let didClearRclone = clearRclone
        do {
            let resCfg = try await persistConfig()
            var testMode = resCfg.effective.uploadMode.lowercased()
            if !resCfg.supportsDriveMount && testMode == "drive_mount" {
                testMode = "rclone"
            }
            if resCfg.supportsDriveMount && isDriveMountedNow && !rcloneConfigured && trimmedRclone.isEmpty && testMode == "rclone" {
                testMode = "drive_mount"
            }
            let res = try await store.api.jasnaTestUpload(
                session: trimmedSession,
                uploadMode: testMode,
                driveDest: resCfg.effective.driveDest,
                driveMountDir: resCfg.supportsDriveMount ? resCfg.effective.driveMountDir : nil,
                localCopyDir: resCfg.effective.localCopyDir,
                rcloneConfig: (!didClearRclone && !trimmedRclone.isEmpty) ? trimmedRclone : nil
            )
            testResultOK = res.ok
            testResultMessage = res.message
            onOverviewUpdated?()
            store.showToast(res.ok ? .success : .warning, title: res.ok ? "配置已保存且通道就绪" : "配置已保存（检测未通过）", detail: res.message)
        } catch {
            testResultOK = false
            testResultMessage = error.localizedDescription
            store.showToast(.error, title: "同步测试失败", detail: error.localizedDescription)
        }
    }

    private func startDirectDriveMount(session: String) async {
        mountBusy = true
        defer { mountBusy = false }
        do {
            let st = try await store.api.startDriveMount(session: session)
            mountState = st
            if st.stage == "succeeded" {
                onOverviewUpdated?()
                store.showToast(.success, title: "Google Drive 已挂载")
            } else if st.stage == "starting" || st.stage == "awaiting_auth" || st.stage == "mounting" {
                startMountPolling(session: session)
            }
        } catch {
            store.showToast(.error, title: "启动挂载失败", detail: error.localizedDescription)
        }
    }

    private func confirmDirectDriveMount(session: String) async {
        mountBusy = true
        defer { mountBusy = false }
        do {
            let st = try await store.api.confirmDriveMount(session: session)
            mountState = st
            startMountPolling(session: session)
        } catch {
            store.showToast(.error, title: "继续挂载失败", detail: error.localizedDescription)
        }
    }

    private func cancelDirectDriveMount(session: String) async {
        mountPollTask?.cancel()
        mountPollTask = nil
        if let st = try? await store.api.cancelDriveMount(session: session) {
            mountState = st
        }
    }

    private func startMountPolling(session: String) {
        mountPollTask?.cancel()
        mountPollTask = Task {
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 1_200_000_000)
                if Task.isCancelled { break }
                guard let st = try? await store.api.driveMountStatus(session: session) else { continue }
                await MainActor.run {
                    mountState = st
                }
                if st.stage == "succeeded" {
                    await MainActor.run {
                        onOverviewUpdated?()
                        store.showToast(.success, title: "Google Drive 已成功挂载")
                    }
                    break
                } else if st.stage == "failed" || st.stage == "cancelled" || st.stage == "idle" {
                    if st.stage == "failed", let err = st.error, !err.isEmpty {
                        await MainActor.run {
                            store.showToast(.warning, title: "Google Drive 挂载未完成", detail: err)
                        }
                    }
                    break
                }
            }
        }
    }
}

private struct JasnaLabeledField: View {
    @Environment(\.colorScheme) private var colorScheme

    let title: String
    let keyTag: String
    let icon: String
    let placeholder: String
    @Binding var text: String
    var showInheritedBadge: Bool = true
    var keyboardType: UIKeyboardType = .default

    private var isCustomized: Bool {
        !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                Image(systemName: icon)
                    .font(.caption.weight(.semibold))
                    .foregroundColor(isCustomized ? .accentColor : .secondary)
                    .frame(width: 16)
                Text(title)
                    .font(.caption.weight(.semibold))
                    .foregroundColor(.primary)
                Spacer(minLength: 4)
                Text(keyTag)
                    .font(.caption2.monospaced())
                    .foregroundColor(.secondary)
                    .padding(.horizontal, 6)
                    .padding(.vertical, 2)
                    .background(AppTheme.insetBackground)
                    .clipShape(Capsule())
                if showInheritedBadge {
                    Text(isCustomized ? "已自定义" : "继承默认")
                        .font(.system(size: 10, weight: .semibold))
                        .foregroundColor(isCustomized ? .accentColor : .secondary)
                }
            }

            HStack(spacing: 6) {
                TextField(placeholder, text: $text)
                    .font(.callout.monospaced())
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .keyboardType(keyboardType)
                if isCustomized {
                    Button {
                        text = ""
                    } label: {
                        Image(systemName: "xmark.circle.fill")
                            .font(.subheadline)
                            .foregroundColor(.secondary)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("清除\(title)")
                }
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 8)
            .background(AppTheme.insetBackground)
            .clipShape(RoundedRectangle(cornerRadius: 9, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 9, style: .continuous)
                    .strokeBorder(
                        isCustomized
                            ? Color.accentColor.opacity(colorScheme == .dark ? 0.42 : 0.32)
                            : AppTheme.hairlineBorder(for: colorScheme),
                        lineWidth: isCustomized ? 0.9 : 0.5
                    )
            )
        }
        .padding(.vertical, 3)
    }
}
