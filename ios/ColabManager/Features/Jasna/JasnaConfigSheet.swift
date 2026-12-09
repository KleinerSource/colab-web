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
    var onConfigPersisted: ((SessionJasnaConfigResponse) -> Void)? = nil
    var onOverviewUpdated: (() -> Void)? = nil
    var onUploadSynced: ((String, Bool) -> Void)? = nil
    var onOpenCloudFiles: (() -> Void)? = nil

    @State private var nodeCfg: SessionJasnaConfigResponse?
    @State private var loadingNodeCfg = false
    @State private var loadError = ""

    @State private var workDir = ""
    @State private var jasnaRoot = ""
    @State private var downloadDir = ""
    @State private var outputDir = ""
    @State private var workDirCustom = false
    @State private var jasnaRootCustom = false
    @State private var downloadDirCustom = false
    @State private var outputDirCustom = false
    @State private var releaseVersion = ""
    @State private var maxConcurrent = 0
    @State private var gpuIndex = ""

    @State private var uploadMode = ""
    @State private var localCopyDir = ""
    @State private var localCopyDirCustom = false
    @State private var uploadSuffixOverridden = false
    @State private var uploadSuffix = ""

    @State private var driveDest = ""
    @State private var driveMountSubpath = ""
    @State private var driveChunkSize = ""
    @State private var driveDestCustom = false
    @State private var driveMountSubpathCustom = false
    @State private var driveChunkSizeCustom = false
    @State private var driveTransfers = 0

    private enum ChannelWizardKind: String, Identifiable {
        case rclone
        case driveMount
        var id: String { rawValue }
    }

    @State private var rcloneConfigText = ""
    @State private var rcloneConfigDirty = false
    @State private var rcloneConfigLoaded = false
    @State private var rcloneConfigPath = ""
    @State private var loadingRcloneConfig = false
    @State private var rcloneConfigLoadError = ""
    @State private var suppressNextRcloneOnChange = false
    @State private var clearRclone = false
    @State private var saving = false
    @State private var testing = false
    @State private var testResultOK: Bool?
    @State private var testResultMessage: String = ""
    @State private var localDriveMounted = false
    @State private var activeWizard: ChannelWizardKind? = nil
    @State private var driveWizardOpenedUnmounted = false
    @State private var driveWizardAutoCloseTask: Task<Void, Never>? = nil
    @State private var showRemoteManagerSheet = false
    @State private var selectedOAuthProvider = "drive"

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
        effectiveSupportsDriveMount && (driveMounted || localDriveMounted)
    }

    private var rcloneConfiguredNow: Bool {
        ((rcloneConfigured || nodeCfg?.nodeRcloneConfigSet == true) && !clearRclone) ||
            !rcloneConfigText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    private var effectiveUploadMode: String {
        let mode = uploadMode.isEmpty ? (nodeCfg?.effective.uploadMode ?? "none") : uploadMode
        return mode.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    }

    private var driveMountBlocked: Bool {
        effectiveSupportsDriveMount && !isDriveMountedNow && effectiveUploadMode == "drive_mount"
    }

    private var rcloneGateBlocked: Bool {
        effectiveUploadMode == "rclone" && !rcloneConfiguredNow
    }

    private var channelGateBlocked: Bool {
        driveMountBlocked || rcloneGateBlocked
    }

    private var uploadModeBinding: Binding<String> {
        Binding<String>(
            get: { uploadMode },
            set: { nextVal in
                let prev = uploadMode
                uploadMode = nextVal
                testResultOK = nil
                guard nextVal != prev else { return }
                let nextEff = (nextVal.isEmpty ? (nodeCfg?.effective.uploadMode ?? "none") : nextVal)
                    .trimmingCharacters(in: .whitespacesAndNewlines)
                    .lowercased()
                if nextEff == "rclone" && !rcloneConfiguredNow {
                    activeWizard = .rclone
                } else if nextEff == "drive_mount" && effectiveSupportsDriveMount && !isDriveMountedNow {
                    activeWizard = .driveMount
                }
            }
        )
    }

    private var availableRcloneRemotes: [String] {
        let pasted = Self.extractRcloneRemotes(rcloneConfigText)
        let serverRemotes = clearRclone ? [] : (nodeCfg?.rcloneRemotes ?? [])
        let currentRemote = Self.splitRcloneDest(driveDest).remote
        let effRemote = Self.splitRcloneDest(nodeCfg?.effective.driveDest ?? "").remote
        var merged: [String] = []
        for item in pasted + serverRemotes + [currentRemote, effRemote] {
            let clean = item.trimmingCharacters(in: .whitespacesAndNewlines)
            if !clean.isEmpty && !merged.contains(clean) {
                merged.append(clean)
            }
        }
        if merged.isEmpty && rcloneConfiguredNow {
            merged.append("gdrive")
        }
        return merged
    }

    private var activeRcloneRemote: String {
        let cur = Self.splitRcloneDest(driveDest).remote
        if !cur.isEmpty { return cur }
        let eff = Self.splitRcloneDest(nodeCfg?.effective.driveDest ?? "").remote
        if !eff.isEmpty { return eff }
        return availableRcloneRemotes.first ?? "gdrive"
    }

    private var activeRcloneSubpathPlaceholder: String {
        let sub = Self.splitRcloneDest(nodeCfg?.effective.driveDest ?? "").subpath
        return sub.isEmpty ? "Jasna/output" : sub
    }

    private var modalStatusBadgeMeta: (text: String, color: Color) {
        switch effectiveUploadMode {
        case "none":
            return ("仅节点本地保留", .red)
        case "local_dir":
            return ("本地目录归档", .green)
        case "rclone":
            return rcloneConfiguredNow ? ("rclone 已就绪", .green) : ("rclone 凭证未就绪", .orange)
        case "drive_mount":
            return isDriveMountedNow
                ? ("/content/drive 已挂载", .green)
                : ("Drive 未挂载（需先直连挂载）", .orange)
        default:
            if rcloneConfiguredNow { return ("rclone 已就绪", .green) }
            if isDriveMountedNow { return ("/content/drive 已挂载", .green) }
            return ("上传凭证未就绪", .orange)
        }
    }

    private static let driveMountRoot = "/content/drive"
    private static let rclonePathPresets = ["Jasna/output", "Jasna", "Video/Jasna"]
    private static let driveMountSubpathPresets = ["/MyDrive/Jasna/output", "/MyDrive/Jasna"]

    private static func extractRcloneRemotes(_ raw: String) -> [String] {
        var out: [String] = []
        var seen = Set<String>()
        for line in raw.replacingOccurrences(of: "\r\n", with: "\n").split(separator: "\n", omittingEmptySubsequences: false) {
            let s = line.trimmingCharacters(in: .whitespacesAndNewlines)
            guard s.count >= 3, s.hasPrefix("["), s.hasSuffix("]") else { continue }
            let name = String(s.dropFirst().dropLast()).trimmingCharacters(in: .whitespacesAndNewlines)
            guard !name.isEmpty,
                  name.rangeOfCharacter(from: CharacterSet(charactersIn: " \t:/\\[]")) == nil,
                  seen.insert(name).inserted else {
                continue
            }
            out.append(name)
        }
        return out
    }

    private static func splitRcloneDest(_ dest: String) -> (remote: String, subpath: String) {
        let trimmed = dest.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return ("", "") }
        guard let idx = trimmed.firstIndex(of: ":"), idx > trimmed.startIndex else {
            return ("", String(trimmed.drop(while: { $0 == "/" })))
        }
        let remote = String(trimmed[..<idx]).trimmingCharacters(in: .whitespacesAndNewlines)
        let after = trimmed[trimmed.index(after: idx)...].drop(while: { $0 == "/" })
        return (remote, String(after))
    }

    private static func joinRcloneDest(remote: String, subpath: String) -> String {
        let cleanRemote = remote.trimmingCharacters(in: .whitespacesAndNewlines)
            .trimmingCharacters(in: CharacterSet(charactersIn: ":"))
        let cleanSub = String(subpath.trimmingCharacters(in: .whitespacesAndNewlines).drop(while: { $0 == "/" }))
        if cleanRemote.isEmpty && cleanSub.isEmpty { return "" }
        if cleanRemote.isEmpty { return cleanSub }
        return "\(cleanRemote):\(cleanSub)"
    }

    private static func extractDriveMountSubpath(_ fullPath: String) -> String {
        let s = fullPath.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty, s != driveMountRoot else { return "" }
        var rest = s
        if s.hasPrefix("\(driveMountRoot)/") {
            rest = String(s.dropFirst(driveMountRoot.count))
        }
        let cleaned = rest.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        return cleaned.isEmpty ? "" : "/\(cleaned)"
    }

    private static func buildDriveMountFullPath(_ subpath: String) -> String {
        var s = subpath.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty, s != driveMountRoot else { return "" }
        if s.hasPrefix("\(driveMountRoot)/") {
            s = String(s.dropFirst(driveMountRoot.count))
        }
        let segs = s.split(separator: "/").map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty && $0 != "." }
        if segs.isEmpty || segs.contains("..") {
            return ""
        }
        return "\(driveMountRoot)/\(segs.joined(separator: "/"))"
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
                            let modalBadge = modalStatusBadgeMeta
                            StatusBadge(
                                text: modalBadge.text,
                                color: modalBadge.color,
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
                        let previewWorkBase = effectiveSupportsWorkDir
                            ? (workDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                                ? effectiveOrFallback(eff.workDir, "~/jasna-work")
                                : workDir.trimmingCharacters(in: .whitespacesAndNewlines))
                            : "/content"
                        let workDirBinding = Binding<String>(
                            get: { workDir },
                            set: { nextVal in
                                let trimmed = nextVal.trimmingCharacters(in: .whitespacesAndNewlines)
                                let defEff = eff.workDir.isEmpty ? "~/jasna-work" : eff.workDir
                                workDir = nextVal
                                workDirCustom = !trimmed.isEmpty && (!cfg.config.workDir.isEmpty || trimmed != defEff)
                                let nextBase = trimmed.isEmpty ? defEff : trimmed
                                if !downloadDirCustom, let sub = Self.extractWorkSubdir(eff.downloadDir, from: eff.workDir) {
                                    downloadDir = Self.joinPreviewWorkDir(nextBase, subdir: sub)
                                }
                                if !outputDirCustom, let sub = Self.extractWorkSubdir(eff.outputDir, from: eff.workDir) {
                                    outputDir = Self.joinPreviewWorkDir(nextBase, subdir: sub)
                                }
                                if !localCopyDirCustom, let sub = Self.extractWorkSubdir(eff.localCopyDir, from: eff.workDir) {
                                    localCopyDir = Self.joinPreviewWorkDir(nextBase, subdir: sub)
                                }
                            }
                        )
                        let jasnaRootBinding = Binding<String>(
                            get: { jasnaRoot },
                            set: { nextVal in
                                jasnaRoot = nextVal
                                jasnaRootCustom = !nextVal.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                            }
                        )
                        let downloadDirBinding = Binding<String>(
                            get: { downloadDir },
                            set: { nextVal in
                                downloadDir = nextVal
                                downloadDirCustom = !nextVal.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                            }
                        )
                        let outputDirBinding = Binding<String>(
                            get: { outputDir },
                            set: { nextVal in
                                outputDir = nextVal
                                outputDirCustom = !nextVal.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                            }
                        )
                        if effectiveSupportsWorkDir {
                            JasnaLabeledField(
                                title: "节点工作目录",
                                keyTag: "work_dir",
                                icon: "folder.badge.gearshape",
                                placeholder: "默认: \(effectiveOrFallback(eff.workDir, "~/jasna-work"))",
                                text: workDirBinding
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
                            placeholder: "默认: \(effectiveOrFallback(eff.jasnaRoot, "/root/jasna-pipeline"))",
                            text: jasnaRootBinding
                        )
                        JasnaLabeledField(
                            title: "默认下载 / 输入目录",
                            keyTag: "download_dir",
                            icon: "arrow.down.doc",
                            placeholder: "默认: \(Self.joinPreviewWorkDir(previewWorkBase, subdir: "inputs"))",
                            text: downloadDirBinding
                        )
                        JasnaLabeledField(
                            title: "默认输出目录",
                            keyTag: "output_dir",
                            icon: "film.stack",
                            placeholder: "默认: \(Self.joinPreviewWorkDir(previewWorkBase, subdir: "outputs"))",
                            text: outputDirBinding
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
                            ForEach([1, 2, 3, 4, 6, 8, 9, 12, 16, 24], id: \.self) { count in
                                Text("\(count) 个并发槽位").tag(count)
                            }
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
                        Picker("上传 / 归档通道", selection: uploadModeBinding) {
                            let defaultSuffix = (effectiveSupportsDriveMount && !isDriveMountedNow && eff.uploadMode == "drive_mount") ? " · 未挂载" : ""
                            Text("跟随默认 (\(uploadModeLabel(eff.uploadMode))\(defaultSuffix))").tag("")
                            Text("仅保留在节点本地").tag("none")
                            Text("归档到节点本地目录").tag("local_dir")
                            Text("Google Drive (rclone)").tag("rclone")
                            if effectiveSupportsDriveMount {
                                Text(isDriveMountedNow ? "Google Drive 挂载盘 (/content/drive)（已挂载）" : "Google Drive 挂载盘 (/content/drive)（需先直连挂载）")
                                    .tag("drive_mount")
                            }
                        }
                        if effectiveUploadMode == "local_dir" {
                            let localCopyBinding = Binding<String>(
                                get: { localCopyDir },
                                set: { nextVal in
                                    localCopyDir = nextVal
                                    localCopyDirCustom = !nextVal.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                                }
                            )
                            JasnaLabeledField(
                                title: "本地归档目录",
                                keyTag: "local_copy_dir",
                                icon: "externaldrive",
                                placeholder: effectiveOrFallback(eff.localCopyDir, "jasna-archive"),
                                text: localCopyBinding
                            )
                            HStack(spacing: 8) {
                                Text("常用预设")
                                    .font(.caption2)
                                    .foregroundColor(.secondary)
                                ForEach(effectiveSupportsDriveMount ? ["/content/jasna-archive", "jasna-archive"] : ["jasna-archive", "~/jasna-work/jasna-archive"], id: \.self) { preset in
                                    ActionPillButton(
                                        title: preset,
                                        tint: localCopyDir.trimmingCharacters(in: .whitespacesAndNewlines) == preset ? .accentColor : .secondary,
                                        variant: localCopyDir.trimmingCharacters(in: .whitespacesAndNewlines) == preset ? .tinted : .neutral,
                                        size: .compact
                                    ) {
                                        localCopyDir = preset
                                        localCopyDirCustom = true
                                    }
                                }
                            }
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

                    if effectiveUploadMode == "rclone" {
                        rcloneCredentialsStatusSection
                        if rcloneConfiguredNow {
                            rcloneTargetSection(eff: eff)
                        }
                    }

                    if effectiveUploadMode == "drive_mount" && effectiveSupportsDriveMount {
                        driveMountStatusSection
                        if isDriveMountedNow {
                            driveMountSubpathSection(eff: eff)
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
                            .disabled(loadingNodeCfg || nodeCfg == nil || saving || testing || channelGateBlocked)

                            if driveMountBlocked {
                                Text("未完成 /content/drive 直连挂载，暂不可保存或测试挂载盘通道。")
                                    .font(.caption2)
                                    .foregroundColor(.orange)
                            } else if rcloneGateBlocked {
                                Text("未配置 rclone.conf 凭证，暂不可保存或测试 rclone 通道。")
                                    .font(.caption2)
                                    .foregroundColor(.orange)
                            }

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
                    .disabled(loadingNodeCfg || nodeCfg == nil || saving || testing || channelGateBlocked)
                }
            }
            .task(id: trimmedSession) {
                localDriveMounted = false
                activeWizard = nil
                await loadNodeConfig()
            }
            .sheet(item: $activeWizard) { kind in
                switch kind {
                case .rclone:
                    rcloneWizardSheet
                case .driveMount:
                    driveMountWizardSheet
                }
            }
            .sheet(isPresented: $showRemoteManagerSheet) {
                RcloneRemoteManagerSheet(
                    session: trimmedSession,
                    initialTab: rcloneConfiguredNow ? .list : .add,
                    onUpdated: { updatedCfg, focusRemote in
                        suppressNextRcloneOnChange = true
                        rcloneConfigText = updatedCfg.content
                        rcloneConfigDirty = false
                        rcloneConfigLoaded = true
                        clearRclone = false
                        if let focus = focusRemote?.trimmingCharacters(in: CharacterSet(charactersIn: ":")), !focus.isEmpty {
                            driveDest = Self.joinRcloneDest(remote: focus, subpath: activeRcloneSubpathPlaceholder)
                        }
                        onOverviewUpdated?()
                    }
                )
                .environmentObject(store)
            }
        }
    }

    @ViewBuilder
    private var rcloneCredentialsStatusSection: some View {
        Section {
            if !rcloneConfiguredNow {
                Label("尚未配置 rclone.conf 凭证，完成后将自动解锁目标路径配置。", systemImage: "exclamationmark.triangle.fill")
                    .font(.caption)
                    .foregroundColor(.orange)
                Button {
                    if hasActiveSession {
                        showRemoteManagerSheet = true
                    } else {
                        activeWizard = .rclone
                    }
                } label: {
                    Label("打开 rclone 配置向导", systemImage: "wand.and.stars")
                        .fontWeight(.semibold)
                }
            } else {
                VStack(alignment: .leading, spacing: 4) {
                    if rcloneConfigDirty && !rcloneConfigText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        Label("已修改待保存的 rclone.conf", systemImage: "checkmark.circle.fill")
                            .font(.caption)
                            .foregroundColor(.green)
                    } else {
                        Label("当前节点已配置 rclone.conf", systemImage: "checkmark.circle.fill")
                            .font(.caption)
                            .foregroundColor(.green)
                    }
                    Text("已识别远端：\(availableRcloneRemotes.map { "\($0):" }.joined(separator: ", "))")
                        .font(.caption2.monospaced())
                        .foregroundStyle(.secondary)
                }
                Button {
                    if hasActiveSession {
                        showRemoteManagerSheet = true
                    } else {
                        activeWizard = .rclone
                    }
                } label: {
                    Label("查看 / 管理多云盘配置", systemImage: "doc.text.magnifyingglass")
                }
                if hasActiveSession, let onOpenCloudFiles {
                    Button {
                        dismiss()
                        onOpenCloudFiles()
                    } label: {
                        Label("在文件管理器查看云盘", systemImage: "externaldrive.badge.icloud")
                    }
                }
            }
        } header: {
            Text("rclone 凭证状态")
        }
    }

    @ViewBuilder
    private var driveMountStatusSection: some View {
        Section {
            HStack {
                Text("挂载盘状态")
                    .font(.caption.weight(.medium))
                Spacer()
                StatusBadge(
                    text: isDriveMountedNow ? "/content/drive 已挂载就绪" : "未挂载 · 需先完成向导",
                    color: isDriveMountedNow ? .green : .orange,
                    compact: true
                )
            }
            if !isDriveMountedNow {
                Text("需先通过直连挂载向导完成 /content/drive 挂载后，方可设置扩展输出目录。")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                Button {
                    activeWizard = .driveMount
                } label: {
                    Label("打开直连挂载向导", systemImage: "externaldrive.badge.icloud")
                        .fontWeight(.semibold)
                }
            } else {
                Button {
                    activeWizard = .driveMount
                } label: {
                    Label("查看 / 重新挂载 Google Drive", systemImage: "externaldrive.badge.checkmark")
                }
            }
        } header: {
            Text("/content/drive 挂载盘状态")
        }
    }

    private var rcloneWizardSheet: some View {
        let pastedRemotes = Self.extractRcloneRemotes(rcloneConfigText)
        let hasTypedText = !rcloneConfigText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        return NavigationStack {
            Form {
                Section("第 1 步：添加多云盘或获取 OAuth 授权") {
                    if hasActiveSession {
                        Button {
                            showRemoteManagerSheet = true
                        } label: {
                            Label("可视化添加云盘 (OneDrive / R2 / OSS / WebDAV / SFTP 等)", systemImage: "externaldrive.badge.plus")
                                .fontWeight(.semibold)
                        }
                    }
                    Text("或为 OAuth 网盘运行授权命令后，将生成的 [remote] INI 区块粘贴到下方：")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    Picker("OAuth 网盘类型", selection: $selectedOAuthProvider) {
                        Text("Google Drive").tag("drive")
                        Text("OneDrive").tag("onedrive")
                        Text("Dropbox").tag("dropbox")
                        Text("Box").tag("box")
                        Text("pCloud").tag("pcloud")
                        Text("Yandex").tag("yandex")
                    }
                    Button {
                        let cmd = "rclone authorize \"\(selectedOAuthProvider)\""
                        UIPasteboard.general.string = cmd
                        store.showToast(.success, title: "已复制 \(cmd)")
                    } label: {
                        Label("复制 rclone authorize \"\(selectedOAuthProvider)\"", systemImage: "doc.on.doc")
                            .font(.caption.monospaced())
                    }
                }

                Section {
                    if loadingRcloneConfig {
                        HStack(spacing: 8) {
                            ProgressView()
                                .controlSize(.small)
                            Text("正在从节点读取 rclone.conf...")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    } else if !rcloneConfigLoadError.isEmpty {
                        Text("读取节点 rclone.conf 失败：\(rcloneConfigLoadError)")
                            .font(.caption)
                            .foregroundColor(.orange)
                    } else if (rcloneConfigured || nodeCfg?.nodeRcloneConfigSet == true) && !clearRclone {
                        Label("当前节点已配置 rclone.conf（粘贴或修改内容将覆盖）", systemImage: "checkmark.circle.fill")
                            .font(.caption)
                            .foregroundColor(.green)
                    } else {
                        Label("当前节点尚未配置 rclone.conf", systemImage: "exclamationmark.triangle.fill")
                            .font(.caption)
                            .foregroundColor(.orange)
                    }

                    if !rcloneConfigPath.isEmpty {
                        Text("文件路径：\(rcloneConfigPath)")
                            .font(.caption2.monospaced())
                            .foregroundStyle(.secondary)
                    }

                    if hasActiveSession {
                        HStack(spacing: 12) {
                            Button {
                                Task { await loadNodeRcloneConfig(force: true) }
                            } label: {
                                Label("重新读取", systemImage: "arrow.clockwise")
                            }
                            .disabled(loadingRcloneConfig)

                            if hasTypedText {
                                Button {
                                    UIPasteboard.general.string = rcloneConfigText
                                    store.showToast(.success, title: "已复制 rclone.conf")
                                } label: {
                                    Label("复制配置", systemImage: "doc.on.doc")
                                }
                            }
                        }
                        .font(.caption)
                    }

                    TextEditor(text: $rcloneConfigText)
                        .font(.caption.monospaced())
                        .frame(minHeight: 190)
                        .onChange(of: rcloneConfigText) { txt in
                            if suppressNextRcloneOnChange {
                                suppressNextRcloneOnChange = false
                                return
                            }
                            rcloneConfigDirty = true
                            clearRclone = false
                            testResultOK = nil
                            let remotes = Self.extractRcloneRemotes(txt)
                            if let first = remotes.first, driveDest.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                                driveDest = Self.joinRcloneDest(remote: first, subpath: activeRcloneSubpathPlaceholder)
                            }
                        }

                    if hasTypedText {
                        if !pastedRemotes.isEmpty {
                            Text("已从输入内容识别远端：\(pastedRemotes.map { "\($0):" }.joined(separator: ", "))")
                                .font(.caption2.monospaced())
                                .foregroundColor(.green)
                        } else {
                            Text("未识别到标准 [remote] 区块头，请确认粘贴了完整 rclone.conf（包含如 [onedrive] / [gdrive]）。")
                                .font(.caption2)
                                .foregroundColor(.orange)
                        }
                    }

                    if rcloneConfigured || nodeCfg?.nodeRcloneConfigSet == true {
                        Toggle("清除当前节点磁盘上的 rclone.conf", isOn: $clearRclone)
                            .tint(.red)
                    }
                } header: {
                    Text("第 2 步：查看或编辑 rclone.conf")
                }
            }
            .navigationTitle("rclone 配置向导")
            .navigationBarTitleDisplayMode(.inline)
            .task {
                if hasActiveSession && (rcloneConfigured || nodeCfg?.nodeRcloneConfigSet == true) && !rcloneConfigLoaded {
                    await loadNodeRcloneConfig(force: false)
                }
            }
            .sheet(isPresented: $showRemoteManagerSheet) {
                RcloneRemoteManagerSheet(
                    session: trimmedSession,
                    initialTab: .add,
                    onUpdated: { updatedCfg, focusRemote in
                        suppressNextRcloneOnChange = true
                        rcloneConfigText = updatedCfg.content
                        rcloneConfigDirty = false
                        rcloneConfigLoaded = true
                        clearRclone = false
                        if let focus = focusRemote?.trimmingCharacters(in: CharacterSet(charactersIn: ":")), !focus.isEmpty {
                            driveDest = Self.joinRcloneDest(remote: focus, subpath: activeRcloneSubpathPlaceholder)
                        }
                        onOverviewUpdated?()
                    }
                )
                .environmentObject(store)
            }
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { activeWizard = nil }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("完成") {
                        if driveDest.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                           let first = availableRcloneRemotes.first {
                            driveDest = Self.joinRcloneDest(remote: first, subpath: activeRcloneSubpathPlaceholder)
                        }
                        activeWizard = nil
                    }
                    .fontWeight(.semibold)
                    .disabled(!rcloneConfiguredNow)
                }
            }
        }
    }

    private var driveMountWizardSheet: some View {
        NavigationStack {
            Form {
                Section("固定挂载根目录") {
                    HStack {
                        Text("挂载路径")
                            .font(.caption.weight(.medium))
                            .foregroundStyle(.secondary)
                        Spacer()
                        Text(Self.driveMountRoot)
                            .font(.caption.monospaced().weight(.semibold))
                    }
                    HStack {
                        Text("挂载状态")
                            .font(.caption.weight(.medium))
                        Spacer()
                        StatusBadge(
                            text: isDriveMountedNow ? "已挂载就绪" : "未挂载 · 请先完成直连挂载",
                            color: isDriveMountedNow ? .green : .orange,
                            compact: true
                        )
                    }
                }

                Section("直连挂载操作") {
                    Text("请直接点击下方按钮，由系统通过 CLI 将 Google Drive 挂载到当前设备（不要在 Colab scratchpad 网页挂载）：")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    if hasActiveSession {
                        DriveMountSection(
                            session: trimmedSession,
                            mountPath: Self.driveMountRoot,
                            mounted: isDriveMountedNow
                        ) { _ in
                            localDriveMounted = true
                            onOverviewUpdated?()
                            scheduleDriveWizardAutoClose()
                        }
                    } else {
                        Text("请先选择并启动在线设备后再进行挂载。")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                    if isDriveMountedNow {
                        Label("\(Self.driveMountRoot) 已挂载就绪，正在自动返回节点配置...", systemImage: "checkmark.circle.fill")
                            .font(.caption)
                            .foregroundColor(.green)
                    }
                }
            }
            .navigationTitle("Google Drive 直连挂载向导")
            .navigationBarTitleDisplayMode(.inline)
            .onAppear {
                driveWizardOpenedUnmounted = !isDriveMountedNow
            }
            .onDisappear {
                driveWizardAutoCloseTask?.cancel()
                driveWizardAutoCloseTask = nil
                driveWizardOpenedUnmounted = false
            }
            .onChange(of: isDriveMountedNow) { mountedNow in
                if mountedNow && driveWizardOpenedUnmounted {
                    scheduleDriveWizardAutoClose()
                }
            }
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { activeWizard = nil }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("完成") { activeWizard = nil }
                        .fontWeight(.semibold)
                        .disabled(!isDriveMountedNow)
                }
            }
        }
    }

    @ViewBuilder
    private func rcloneTargetSection(eff: SessionJasnaEffectiveValues) -> some View {
        Section {
            if !rcloneConfiguredNow {
                Label("请先在上方完成 rclone.conf 凭证配置后，再选择远端与目录。", systemImage: "lock.fill")
                    .font(.caption)
                    .foregroundColor(.orange)
            } else {
                let remoteBinding = Binding<String>(
                    get: { activeRcloneRemote },
                    set: { nextRemote in
                        let curSub = Self.splitRcloneDest(driveDest).subpath
                        let sub = curSub.isEmpty ? activeRcloneSubpathPlaceholder : curSub
                        driveDest = Self.joinRcloneDest(remote: nextRemote, subpath: sub)
                        driveDestCustom = true
                    }
                )
                let subpathBinding = Binding<String>(
                    get: { Self.splitRcloneDest(driveDest).subpath },
                    set: { nextSub in
                        let hadRemote = !Self.splitRcloneDest(driveDest).remote.isEmpty
                        if nextSub.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !hadRemote {
                            driveDest = ""
                            driveDestCustom = false
                        } else {
                            driveDest = Self.joinRcloneDest(remote: activeRcloneRemote, subpath: nextSub)
                            driveDestCustom = true
                        }
                    }
                )
                let chunkSizeBinding = Binding<String>(
                    get: { driveChunkSize },
                    set: { nextVal in
                        driveChunkSize = nextVal
                        driveChunkSizeCustom = !nextVal.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                    }
                )
                Picker("远端名称", selection: remoteBinding) {
                    ForEach(availableRcloneRemotes, id: \.self) { rem in
                        Text("\(rem):").tag(rem)
                    }
                }
                JasnaLabeledField(
                    title: "目标子目录",
                    keyTag: "drive_dest",
                    icon: "folder.fill",
                    placeholder: activeRcloneSubpathPlaceholder,
                    text: subpathBinding
                )
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        ForEach(Self.rclonePathPresets, id: \.self) { preset in
                            let selected = Self.splitRcloneDest(driveDest).subpath == preset
                            ActionPillButton(
                                title: preset,
                                tint: selected ? .accentColor : .secondary,
                                variant: selected ? .tinted : .neutral,
                                size: .compact
                            ) {
                                driveDest = Self.joinRcloneDest(remote: activeRcloneRemote, subpath: preset)
                                driveDestCustom = true
                            }
                        }
                    }
                }
                Text("生效路径：\(driveDest.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? effectiveOrFallback(eff.driveDest, Self.joinRcloneDest(remote: activeRcloneRemote, subpath: activeRcloneSubpathPlaceholder)) : driveDest)")
                    .font(.caption2.monospaced())
                    .foregroundColor(.secondary)

                JasnaLabeledField(
                    title: "rclone 分块大小",
                    keyTag: "drive_chunk_size",
                    icon: "square.split.2x2",
                    placeholder: effectiveOrFallback(eff.driveChunkSize, "如 64M"),
                    text: chunkSizeBinding
                )
                Stepper(
                    driveTransfers == 0 ? "rclone 并发传输：跟随默认 (\(eff.driveTransfers))" : "rclone 并发传输：\(driveTransfers)",
                    value: $driveTransfers,
                    in: 0...16
                )
            }
        } header: {
            Text("远端目标路径与传输参数")
        }
    }

    @ViewBuilder
    private func driveMountSubpathSection(eff: SessionJasnaEffectiveValues) -> some View {
        let effSub = Self.extractDriveMountSubpath(eff.driveMountDir)
        let fullPreview = Self.buildDriveMountFullPath(driveMountSubpath)
        let fallbackPreview = Self.buildDriveMountFullPath(effSub)
        let previewText = !fullPreview.isEmpty
            ? fullPreview
            : (!fallbackPreview.isEmpty ? fallbackPreview : "\(Self.driveMountRoot)/MyDrive/Jasna/output")

        Section {
            HStack {
                Text("固定根路径")
                    .font(.caption.weight(.medium))
                    .foregroundColor(.secondary)
                Spacer()
                Text(Self.driveMountRoot)
                    .font(.caption.monospaced().weight(.semibold))
                    .padding(.horizontal, 8)
                    .padding(.vertical, 3)
                    .background(AppTheme.insetBackground)
                    .clipShape(RoundedRectangle(cornerRadius: 6, style: .continuous))
            }
            let mountBinding = Binding<String>(
                get: { driveMountSubpath },
                set: { nextVal in
                    driveMountSubpath = nextVal
                    driveMountSubpathCustom = !nextVal.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                }
            )
            JasnaLabeledField(
                title: "挂载盘扩展目录",
                keyTag: "drive_mount_dir",
                icon: "folder.fill",
                placeholder: effSub.isEmpty ? "/MyDrive/Jasna/output" : effSub,
                text: mountBinding
            )
            .disabled(!isDriveMountedNow)
            .opacity(isDriveMountedNow ? 1.0 : 0.55)

            if isDriveMountedNow {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        ForEach(Self.driveMountSubpathPresets, id: \.self) { preset in
                            let selected = driveMountSubpath.trimmingCharacters(in: .whitespacesAndNewlines) == preset
                            ActionPillButton(
                                title: preset,
                                tint: selected ? .accentColor : .secondary,
                                variant: selected ? .tinted : .neutral,
                                size: .compact
                            ) {
                                driveMountSubpath = preset
                                driveMountSubpathCustom = true
                            }
                        }
                    }
                }
                Text("完整路径：\(previewText)")
                    .font(.caption2.monospaced())
                    .foregroundColor(.green)
            } else {
                Text("请先完成上方 /content/drive 直连挂载后配置扩展目录")
                    .font(.caption2)
                    .foregroundColor(.orange)
            }
        } header: {
            Text("挂载盘扩展输出目录")
        }
    }

    private static func extractWorkSubdir(_ effectivePath: String, from effectiveWorkDir: String) -> String? {
        let wd = effectiveWorkDir.trimmingCharacters(in: .whitespacesAndNewlines).trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        let ep = effectivePath.trimmingCharacters(in: .whitespacesAndNewlines).trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        let rawWD = effectiveWorkDir.trimmingCharacters(in: .whitespacesAndNewlines)
        let rawEP = effectivePath.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanWD = rawWD.hasSuffix("/") && rawWD.count > 1 ? String(rawWD.dropLast()) : rawWD
        let cleanEP = rawEP.hasSuffix("/") && rawEP.count > 1 ? String(rawEP.dropLast()) : rawEP
        guard !cleanWD.isEmpty, !cleanEP.isEmpty, !wd.isEmpty, !ep.isEmpty else { return nil }
        let prefix = cleanWD == "/" ? "/" : "\(cleanWD)/"
        guard cleanEP.hasPrefix(prefix) else { return nil }
        let sub = String(cleanEP.dropFirst(prefix.count))
        return sub.isEmpty ? nil : sub
    }

    private static func joinPreviewWorkDir(_ workBase: String, subdir: String) -> String {
        let raw = workBase.trimmingCharacters(in: .whitespacesAndNewlines)
        let stripped = raw.hasSuffix("/") && raw.count > 1 ? String(raw.dropLast()) : raw
        if stripped.isEmpty { return subdir }
        return stripped == "~" ? "~/\(subdir)" : "\(stripped)/\(subdir)"
    }

    private func applyResponse(_ res: SessionJasnaConfigResponse) {
        nodeCfg = res
        workDir = res.config.workDir.isEmpty ? res.effective.workDir : res.config.workDir
        workDirCustom = !res.config.workDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        jasnaRoot = res.config.jasnaRoot.isEmpty ? res.effective.jasnaRoot : res.config.jasnaRoot
        jasnaRootCustom = !res.config.jasnaRoot.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        downloadDir = res.config.downloadDir.isEmpty ? res.effective.downloadDir : res.config.downloadDir
        downloadDirCustom = !res.config.downloadDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        outputDir = res.config.outputDir.isEmpty ? res.effective.outputDir : res.config.outputDir
        outputDirCustom = !res.config.outputDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        releaseVersion = res.config.releaseVersion
        maxConcurrent = res.config.maxConcurrent
        gpuIndex = res.config.gpuIndex
        uploadMode = res.config.uploadMode
        localCopyDir = res.config.localCopyDir.isEmpty ? res.effective.localCopyDir : res.config.localCopyDir
        localCopyDirCustom = !res.config.localCopyDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        uploadSuffixOverridden = res.config.uploadSuffixOverridden
        uploadSuffix = res.config.uploadSuffix
        driveDest = res.config.driveDest.isEmpty ? res.effective.driveDest : res.config.driveDest
        driveDestCustom = !res.config.driveDest.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        driveMountSubpath = res.supportsDriveMount
            ? Self.extractDriveMountSubpath(res.config.driveMountDir.isEmpty ? res.effective.driveMountDir : res.config.driveMountDir)
            : ""
        driveMountSubpathCustom = !res.config.driveMountDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        driveChunkSize = res.config.driveChunkSize.isEmpty ? res.effective.driveChunkSize : res.config.driveChunkSize
        driveChunkSizeCustom = !res.config.driveChunkSize.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        driveTransfers = res.config.driveTransfers
    }

    private func scheduleDriveWizardAutoClose() {
        driveWizardAutoCloseTask?.cancel()
        driveWizardAutoCloseTask = Task {
            try? await Task.sleep(nanoseconds: 650_000_000)
            if Task.isCancelled { return }
            await MainActor.run {
                if activeWizard == .driveMount {
                    activeWizard = nil
                }
                driveWizardAutoCloseTask = nil
            }
        }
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

    private func loadNodeRcloneConfig(force: Bool = false) async {
        guard hasActiveSession else { return }
        if !force && rcloneConfigLoaded { return }
        loadingRcloneConfig = true
        rcloneConfigLoadError = ""
        defer { loadingRcloneConfig = false }
        do {
            let res = try await store.api.jasnaRcloneConfig(session: trimmedSession)
            rcloneConfigPath = res.path ?? ""
            rcloneConfigLoaded = true
            if force || !rcloneConfigDirty {
                if rcloneConfigText != res.content {
                    suppressNextRcloneOnChange = true
                    rcloneConfigText = res.content
                }
                rcloneConfigDirty = false
                clearRclone = false
            }
        } catch {
            rcloneConfigLoadError = error.localizedDescription
        }
    }

    private func persistConfig() async throws -> SessionJasnaConfigResponse {
        guard hasActiveSession, let cur = nodeCfg else {
            throw APIError.serverError(status: 400, message: "尚未选择在线节点", hint: nil)
        }
        var resolvedMountDir: String? = nil
        if cur.supportsDriveMount {
            let trimmedSub = driveMountSubpath.trimmingCharacters(in: .whitespacesAndNewlines)
            let built = Self.buildDriveMountFullPath(trimmedSub)
            if !trimmedSub.isEmpty && built.isEmpty {
                throw APIError.serverError(status: 400, message: "Drive 挂载盘扩展目录格式无效（禁止包含 .. 路径）", hint: nil)
            }
            resolvedMountDir = built
        }
        let resolvedUploadMode = (!cur.supportsDriveMount && uploadMode == "drive_mount") ? "" : uploadMode
        let effModeAfterSave = (resolvedUploadMode.isEmpty ? cur.effective.uploadMode : resolvedUploadMode).lowercased()
        let trimmedLocalCopy = localCopyDir.trimmingCharacters(in: .whitespacesAndNewlines)
        var body = SessionJasnaConfigUpdateBody(
            workDir: cur.supportsWorkDir ? (workDirCustom ? workDir.trimmingCharacters(in: .whitespacesAndNewlines) : "") : nil,
            jasnaRoot: jasnaRootCustom ? jasnaRoot.trimmingCharacters(in: .whitespacesAndNewlines) : "",
            downloadDir: downloadDirCustom ? downloadDir.trimmingCharacters(in: .whitespacesAndNewlines) : "",
            outputDir: outputDirCustom ? outputDir.trimmingCharacters(in: .whitespacesAndNewlines) : "",
            releaseVersion: releaseVersion.trimmingCharacters(in: .whitespacesAndNewlines),
            maxConcurrent: maxConcurrent,
            gpuIndex: cur.supportsGPUIndex ? gpuIndex.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
            uploadMode: resolvedUploadMode,
            localCopyDir: localCopyDirCustom ? trimmedLocalCopy : "",
            uploadSuffix: uploadSuffixOverridden ? uploadSuffix.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
            clearUploadSuffix: uploadSuffixOverridden ? false : true,
            driveDest: driveDestCustom ? driveDest.trimmingCharacters(in: .whitespacesAndNewlines) : "",
            driveMountDir: driveMountSubpathCustom ? resolvedMountDir : (cur.supportsDriveMount ? "" : nil),
            driveChunkSize: driveChunkSizeCustom ? driveChunkSize.trimmingCharacters(in: .whitespacesAndNewlines) : "",
            driveTransfers: driveTransfers,
            rcloneConfig: (effModeAfterSave == "rclone" && rcloneConfigDirty) ? rcloneConfigText : "",
            clearRcloneConfig: clearRclone
        )
        if !cur.supportsDriveMount {
            body.driveMountDir = nil
        }
        let res = try await store.api.updateSessionJasnaConfig(session: trimmedSession, body: body)
        applyResponse(res)
        if !rcloneConfigText.isEmpty {
            suppressNextRcloneOnChange = true
            rcloneConfigText = ""
        }
        rcloneConfigDirty = false
        rcloneConfigLoaded = false
        clearRclone = false
        return res
    }

    private func save() async {
        if driveMountBlocked {
            store.showToast(.warning, title: "请先完成 /content/drive 直连挂载", detail: "已为您打开直连挂载向导。")
            activeWizard = .driveMount
            return
        }
        if rcloneGateBlocked {
            store.showToast(.warning, title: "请先完成 rclone 凭证配置", detail: "已为您打开 rclone 配置向导。")
            activeWizard = .rclone
            return
        }
        saving = true
        defer { saving = false }
        let trimmedRclone = rcloneConfigDirty ? rcloneConfigText.trimmingCharacters(in: .whitespacesAndNewlines) : ""
        let didClearRclone = clearRclone
        do {
            let res = try await persistConfig()
            onConfigPersisted?(res)
            let effMode = res.effective.uploadMode.lowercased()
            if hasActiveSession, effMode == "rclone", !didClearRclone {
                if let testRes = try? await store.api.jasnaTestUpload(
                    session: trimmedSession,
                    uploadMode: "rclone",
                    driveDest: res.effective.driveDest,
                    driveMountDir: res.supportsDriveMount ? res.effective.driveMountDir : nil,
                    localCopyDir: nil,
                    rcloneConfig: trimmedRclone.isEmpty ? nil : trimmedRclone
                ) {
                    if testRes.ok {
                        onUploadSynced?("rclone", true)
                    }
                    onOverviewUpdated?()
                    store.showToast(testRes.ok ? .success : .warning, title: testRes.ok ? "节点配置已保存并部署检测 rclone 就绪" : "节点配置已保存（检测提示）", detail: testRes.message)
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
        if driveMountBlocked {
            store.showToast(.warning, title: "请先完成 /content/drive 直连挂载", detail: "已为您打开直连挂载向导。")
            activeWizard = .driveMount
            return
        }
        if rcloneGateBlocked {
            store.showToast(.warning, title: "请先完成 rclone 凭证配置", detail: "已为您打开 rclone 配置向导。")
            activeWizard = .rclone
            return
        }
        testing = true
        var didPersist = false
        defer {
            if didPersist {
                onOverviewUpdated?()
            }
            testing = false
        }
        let trimmedRclone = rcloneConfigDirty ? rcloneConfigText.trimmingCharacters(in: .whitespacesAndNewlines) : ""
        let didClearRclone = clearRclone
        do {
            let resCfg = try await persistConfig()
            didPersist = true
            onConfigPersisted?(resCfg)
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
            if res.ok {
                onUploadSynced?(testMode, true)
            }
            store.showToast(res.ok ? .success : .warning, title: res.ok ? "配置已保存且通道就绪" : "配置已保存（检测未通过）", detail: res.message)
        } catch {
            testResultOK = false
            testResultMessage = error.localizedDescription
            store.showToast(.error, title: "同步测试失败", detail: error.localizedDescription)
        }
    }
}

struct JasnaLabeledField: View {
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
