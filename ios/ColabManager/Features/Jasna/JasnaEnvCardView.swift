import SwiftUI

struct JasnaDiskFileTarget: Identifiable, Equatable {
    let id: String
    let source: FileManagerSource
    let path: String
    let title: String
}

struct JasnaEnvCardView: View {
    @Environment(\.colorScheme) private var colorScheme

    let overview: JasnaOverview
    let activeTaskCount: Int
    let waitingTaskCount: Int
    let maxConcurrent: Int
    let deploying: Bool
    let onDeploy: () -> Void
    let onUpdate: () -> Void
    let onActivate: () -> Void
    let onOpenDeployLogs: (JasnaDeployStatus) -> Void
    let onConfirmDeploy: (String) -> Void
    var isLoadingOverview: Bool = false
    var activating: Bool = false
    var upgradingWorker: Bool = false
    var onUpgradeWorker: (() -> Void)? = nil
    var onConfigureDrive: () -> Void = {}
    var onPreflight: (() -> Void)? = nil
    var nodeProvider: String = "colab"
    var effectiveUploadMode: String? = nil
    var effectiveOutputDir: String? = nil
    var hasRuntimeLimit: Bool = false
    var sessionCreatedAt: String? = nil
    var sessionMaxRuntimeHours: Double? = nil
    var rcloneQuota: RcloneQuota? = nil
    var onOpenCloudFiles: (() -> Void)? = nil
    var onOpenDiskFiles: ((JasnaDiskFileTarget) -> Void)? = nil
    var onRetryDeployStage: ((String) -> Void)? = nil
    var dispatchDisabled: Bool = false
    var togglingDispatch: Bool = false
    var onToggleDispatch: (() -> Void)? = nil
    var cancellingDeploy: Bool = false
    var onCancelDeploy: (() -> Void)? = nil
    var managedKeys: [JasnaKeyStatus] = []
    var onDeactivateKey: ((String) -> Void)? = nil

    @ViewBuilder
    private func diskActionContainer<Content: View>(
        target: JasnaDiskFileTarget?,
        fallbackAction: (() -> Void)? = nil,
        @ViewBuilder content: () -> Content
    ) -> some View {
        if let target, let onOpenDiskFiles {
            Button {
                onOpenDiskFiles(target)
            } label: {
                content()
            }
            .buttonStyle(.plain)
        } else if let fallbackAction {
            Button(action: fallbackAction) {
                content()
            }
            .buttonStyle(.plain)
        } else {
            content()
        }
    }

    private func storageTargetDiskTarget(_ st: StorageTargetCapacity) -> JasnaDiskFileTarget {
        if st.kind == "rclone" {
            return JasnaDiskFileTarget(
                id: "rclone:\(st.target)",
                source: .rclone,
                path: st.target,
                title: st.displayTarget
            )
        }
        let targetPath: String
        if st.kind == "drive_mount" {
            targetPath = st.target.isEmpty ? "/content/drive/MyDrive" : st.target
        } else {
            targetPath = st.target.isEmpty ? (st.mountPoint ?? "/") : st.target
        }
        return JasnaDiskFileTarget(
            id: "local:\(targetPath)",
            source: .local,
            path: targetPath,
            title: st.displayTarget
        )
    }

    private var shouldShowDeployBanner: Bool {
        guard let deploy = overview.deploy else { return false }
        return deploy.stage == "deploying" || deploy.stage == "queued" || deploy.stage == "failed" || deploy.needsConfirm == true
    }

    private var jasnaStatusBadge: (text: String, color: Color, icon: String) {
        guard overview.env.jasnaInstalled else {
            return ("Jasna 未部署", .orange, "arrow.down.circle")
        }
        let ver = (overview.env.jasnaVersion ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let base: String
        if ver.isEmpty {
            base = "Jasna 已部署"
        } else if ver.lowercased().hasPrefix("jasna") {
            base = ver
        } else {
            base = "Jasna \(ver)"
        }
        if overview.env.activated {
            return ("\(base) · 已激活", .green, "checkmark.circle.fill")
        }
        if activating {
            return ("\(base) · 激活中...", .blue, "arrow.triangle.2.circlepath")
        }
        return ("\(base) · 待激活", .orange, "key")
    }

    private var workerVersionBadgeText: String {
        let ver = (overview.env.workerVersion ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if ver.isEmpty { return "Worker 就绪" }
        if ver.lowercased().hasPrefix("worker") { return ver }
        let normalized = ver.hasPrefix("v") || ver.hasPrefix("V") ? String(ver.dropFirst()) : ver
        return normalized.isEmpty ? "Worker 就绪" : "Worker \(normalized)"
    }

    private var uploadChannelBadge: (text: String, color: Color, icon: String) {
        let mode = (effectiveUploadMode ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let envDriveMounted = nodeProvider == "colab" && overview.env.driveMounted
        switch mode {
        case "none":
            return ("本地保留 (不上传)", .red, "internaldrive")
        case "local_dir":
            return ("本地目录归档", .green, "folder.fill")
        case "rclone":
            return overview.env.rcloneConfigured
                ? ("rclone 就绪", .green, "icloud.and.arrow.up")
                : ("rclone 未配置", .orange, "exclamationmark.triangle")
        case "drive_mount":
            return envDriveMounted
                ? ("Drive 已挂载", .green, "externaldrive.fill")
                : ("Drive 未挂载", .orange, "exclamationmark.triangle")
        default:
            if overview.env.rcloneConfigured {
                return ("rclone 就绪", .green, "icloud.and.arrow.up")
            }
            if envDriveMounted {
                return ("Drive 已挂载", .green, "externaldrive.fill")
            }
            return ("上传未配置", .orange, "exclamationmark.triangle")
        }
    }

    private var diskMetrics: (usedGB: Double, totalGB: Double, freeGB: Double, progress: Double, valueText: String, isLow: Bool, count: Int) {
        let primaryFree = max(0, overview.env.diskFreeGB)
        let primaryTotal = max(0, overview.env.diskTotalGB ?? 0)
        let primaryUsed = max(0, overview.env.diskUsedGB ?? (primaryTotal > 0 ? max(0, primaryTotal - primaryFree) : 0))
        let primaryPct = primaryTotal > 0 ? min(1.0, primaryUsed / primaryTotal) : 0

        let disks = overview.env.diskList.filter { $0.totalGB > 0 }
        let isMulti = disks.count > 1
        let used = isMulti ? disks.reduce(0.0) { $0 + max(0, $1.usedGB) } : primaryUsed
        let total = isMulti ? disks.reduce(0.0) { $0 + max(0, $1.totalGB) } : primaryTotal
        let free = isMulti ? disks.reduce(0.0) { $0 + max(0, $1.freeGB) } : primaryFree
        let pct = total > 0 ? min(1.0, used / total) : 0
        let isLow = primaryFree < 10 || primaryPct >= 0.85 || (isMulti && pct >= 0.85)
        let txt: String
        if total > 0 {
            txt = "\(formatCompactDiskGB(used))/\(formatCompactDiskGB(total)) (剩\(formatCompactDiskGB(free)))"
        } else {
            txt = String(format: "剩 %.1fG", free)
        }
        return (used, total, free, pct, txt, isLow, disks.count)
    }

    private func formatCompactDiskGB(_ gb: Double) -> String {
        let safe = max(0, gb)
        if safe >= 1024 {
            return String(format: "%.1fT", safe / 1024.0)
        }
        return String(format: "%.0fG", safe)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            gpuHeaderRow

            unifiedMetricsPanel

            HStack(alignment: .top, spacing: 8) {
                FlowLayout(horizontalSpacing: 6, verticalSpacing: 6) {
                    if overview.env.workerUpgradePending == true {
                        StatusBadge(
                            text: overview.env.workerUpgradeMandatory == true ? "Worker 需强制升级" : "Worker 待升级",
                            color: .orange,
                            icon: "arrow.up.circle.fill",
                            compact: true,
                            bordered: false
                        )
                    } else if overview.env.workerReady == true {
                        StatusBadge(
                            text: workerVersionBadgeText,
                            color: .green,
                            icon: "bolt.fill",
                            compact: true,
                            bordered: false
                        )
                    }
                    let jasnaBadge = jasnaStatusBadge
                    if overview.env.jasnaInstalled && !overview.env.activated {
                        if activating {
                            HStack(spacing: 4) {
                                ProgressView()
                                    .controlSize(.mini)
                                Text(jasnaBadge.text)
                                    .font(.caption2.weight(.semibold))
                                    .lineLimit(1)
                            }
                            .foregroundColor(AppTheme.readableTint(.blue, for: colorScheme))
                            .padding(.horizontal, 7)
                            .padding(.vertical, 3)
                            .background(Color.blue.opacity(colorScheme == .dark ? 0.16 : 0.13), in: Capsule())
                        } else {
                            Button(action: onActivate) {
                                StatusBadge(
                                    text: jasnaBadge.text,
                                    color: jasnaBadge.color,
                                    icon: jasnaBadge.icon,
                                    compact: true
                                )
                            }
                            .buttonStyle(.plain)
                        }
                    } else {
                        StatusBadge(
                            text: jasnaBadge.text,
                            color: jasnaBadge.color,
                            icon: jasnaBadge.icon,
                            compact: true,
                            bordered: false
                        )
                    }
                    if overview.env.activated {
                        ForEach(overview.env.activatedKeyIds ?? [], id: \.self) { kid in
                            let keyLabel = managedKeys.first(where: { $0.id == kid })?.name ?? kid
                            HStack(spacing: 3) {
                                StatusBadge(
                                    text: "Key: \(keyLabel)",
                                    color: .orange,
                                    icon: "key.fill",
                                    compact: true
                                )
                                if let onDeactivateKey {
                                    Button {
                                        onDeactivateKey(kid)
                                    } label: {
                                        Image(systemName: "xmark.circle.fill")
                                            .font(.caption2)
                                            .foregroundColor(.secondary)
                                    }
                                    .buttonStyle(.plain)
                                }
                            }
                        }
                    }
                    let uploadBadge = uploadChannelBadge
                    Button(action: onConfigureDrive) {
                        StatusBadge(
                            text: uploadBadge.text,
                            color: uploadBadge.color,
                            icon: uploadBadge.icon,
                            compact: true
                        )
                    }
                    .buttonStyle(.plain)
                    if let driverOk = overview.env.driverOk, !driverOk {
                        StatusBadge(
                            text: "驱动不兼容",
                            color: .red,
                            icon: "exclamationmark.triangle.fill",
                            compact: true,
                            bordered: false
                        )
                    }
                    if hasRuntimeLimit, let createdAt = sessionCreatedAt, !createdAt.isEmpty {
                        ColabReclaimTimeBadge(createdAt: createdAt, maxRuntimeHours: sessionMaxRuntimeHours)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)

                HStack(spacing: 6) {
                    if waitingTaskCount > 0 {
                        StatusBadge(
                            text: "等待 \(waitingTaskCount)",
                            color: .orange,
                            icon: "clock",
                            compact: true,
                            bordered: false
                        )
                    }
                    StatusBadge(
                        text: "并发 \(activeTaskCount)/\(maxConcurrent)",
                        color: activeTaskCount >= maxConcurrent ? .orange : .secondary,
                        compact: true,
                        bordered: false
                    )
                }
            }

            if let deploy = overview.deploy, shouldShowDeployBanner {
                deployBanner(deploy)
            }

            if dispatchDisabled {
                dispatchDisabledBanner
            }

            Divider().opacity(0.45)

            actionBar
        }
        .appCard(padding: 12)
    }

    private var unifiedMetricsPanel: some View {
        let cols = [
            GridItem(.flexible(), spacing: 10),
            GridItem(.flexible(), spacing: 10)
        ]
        let gpu = overview.gpu
        let cpuPct = min(100.0, max(0.0, overview.env.cpuUsagePercent ?? 0))
        let cpuCores = overview.env.cpuCores ?? 0
        let hasCPU = cpuCores > 0 || (overview.env.cpuUsagePercent ?? 0) > 0
        let ramUsed = max(0.0, overview.env.ramUsedGB ?? 0)
        let ramTotal = max(0.0, overview.env.ramTotalGB ?? 0)
        let disk = diskMetrics
        let hasRuntime = hasRuntimeLimit && !(sessionCreatedAt?.isEmpty ?? true)

        return VStack(alignment: .leading, spacing: 8) {
            LazyVGrid(columns: cols, spacing: 8) {
                MetricProgressBar(
                    label: "GPU 负载",
                    valueText: gpu != nil ? String(format: "%.0f%%", gpu?.utilPercent ?? 0) : "--",
                    progress: gpu != nil ? min(1.0, max(0.0, (gpu?.utilPercent ?? 0) / 100.0)) : 0,
                    tint: .green,
                    icon: "gauge.with.dots.needle.67percent"
                )
                MetricProgressBar(
                    label: "显存",
                    valueText: gpu != nil
                        ? String(format: "%.1f/%.0fG", (gpu?.memUsedMB ?? 0) / 1024.0, (gpu?.memTotalMB ?? 0) / 1024.0)
                        : "--",
                    progress: (gpu?.memTotalMB ?? 0) > 0 ? min(1.0, (gpu?.memUsedMB ?? 0) / (gpu?.memTotalMB ?? 1)) : 0,
                    tint: .indigo,
                    icon: "memorychip"
                )
                MetricProgressBar(
                    label: cpuCores > 0 ? "CPU (\(cpuCores)C)" : "CPU",
                    valueText: hasCPU ? String(format: "%.0f%%", cpuPct) : "--",
                    progress: hasCPU ? cpuPct / 100.0 : 0,
                    tint: .blue
                )
                MetricProgressBar(
                    label: "内存",
                    valueText: ramTotal > 0 ? String(format: "%.1f/%.0fG", ramUsed, ramTotal) : "--",
                    progress: ramTotal > 0 ? min(1.0, ramUsed / ramTotal) : 0,
                    tint: .purple
                )
                if hasRuntime, let createdAt = sessionCreatedAt, !createdAt.isEmpty {
                    MetricProgressBar(
                        label: "硬盘",
                        valueText: disk.valueText,
                        progress: disk.progress,
                        tint: disk.isLow ? .orange : .cyan
                    )
                    JasnaRuntimeProgressRow(createdAt: createdAt, maxRuntimeHours: sessionMaxRuntimeHours)
                }
            }

            if !hasRuntime {
                MetricProgressBar(
                    label: "硬盘",
                    valueText: disk.valueText,
                    progress: disk.progress,
                    tint: disk.isLow ? .orange : .cyan
                )
            }

            let storageTargets = StorageTargetCapacity.resolve(overview.env.storageTargets, fallbackRclone: rcloneQuota)
            let showStorageSection = overview.env.diskList.count > 1 || !storageTargets.isEmpty
            if showStorageSection {
                Divider().opacity(0.45)
                let singleDiskMount = overview.env.diskList.first?.mountPoint ?? "/"
                let singleDiskList: [DiskMountInfo] = overview.env.diskList.isEmpty
                    ? [DiskMountInfo(mountPoint: singleDiskMount, device: nil, fsType: nil, usedGB: overview.env.diskUsedGB ?? 0, totalGB: overview.env.diskTotalGB ?? 0, freeGB: overview.env.diskFreeGB, isPrimary: true)]
                    : overview.env.diskList
                let outputDiskMount = StorageTargetCapacity.resolveOutputDiskMount(
                    outputDir: effectiveOutputDir,
                    username: overview.env.username,
                    disks: singleDiskList
                )
                let displayedLocalMounts: [String] = overview.env.diskList.count <= 1
                    ? [singleDiskMount]
                    : overview.env.diskList.map(\.mountPoint)
                let extraTargets = storageTargets.filter { st in
                    guard st.kind == "local_dir", let mp = st.mountPoint else { return true }
                    let cleaned = StorageTargetCapacity.cleanMountPath(mp)
                    return !displayedLocalMounts.contains { StorageTargetCapacity.cleanMountPath($0) == cleaned }
                }

                VStack(alignment: .leading, spacing: 6) {
                    Text("存储空间")
                        .font(.caption2.weight(.semibold))
                        .foregroundColor(.secondary)
                    if overview.env.diskList.count <= 1 {
                        let matchedSingleStorage = StorageTargetCapacity.matchingDiskMount(singleDiskMount, in: storageTargets)
                        let isSingleOutputStorage = outputDiskMount != nil && StorageTargetCapacity.cleanMountPath(singleDiskMount) == outputDiskMount
                        let singleTarget = JasnaDiskFileTarget(
                            id: "local:\(singleDiskMount)",
                            source: .local,
                            path: singleDiskMount,
                            title: singleDiskMount
                        )
                        diskActionContainer(target: singleTarget) {
                            VStack(alignment: .leading, spacing: 4) {
                                HStack(spacing: 6) {
                                    Text(singleDiskMount)
                                        .font(.caption2.monospaced().weight(.semibold))
                                        .lineLimit(1)
                                    StatusBadge(text: "工作盘", color: .orange, compact: true)
                                    if isSingleOutputStorage {
                                        StatusBadge(text: "存储盘", color: .cyan, compact: true)
                                    }
                                    if matchedSingleStorage != nil {
                                        StatusBadge(text: "上传盘", color: .green, compact: true)
                                    }
                                    Spacer(minLength: 4)
                                    Text(disk.valueText)
                                        .font(.caption2.monospacedDigit().weight(.medium))
                                        .foregroundColor(disk.isLow ? .orange : .cyan)
                                    if onOpenDiskFiles != nil {
                                        Image(systemName: "chevron.right")
                                            .font(.system(size: 9, weight: .semibold))
                                            .foregroundColor(.secondary)
                                    }
                                }
                                LinearProgressTrack(progress: disk.progress, tint: disk.isLow ? .orange : .cyan, height: 4)
                            }
                            .padding(7)
                            .background(AppTheme.canvasBackground.opacity(0.45))
                            .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                        }
                    } else {
                        ForEach(overview.env.diskList) { diskItem in
                            let pct = diskItem.totalGB > 0 ? min(1.0, max(0.0, diskItem.usedGB / diskItem.totalGB)) : 0
                            let isLow = (diskItem.freeGB > 0 && diskItem.freeGB < 10) || pct >= 0.85
                            let isOutputStorage = outputDiskMount != nil && StorageTargetCapacity.cleanMountPath(diskItem.mountPoint) == outputDiskMount
                            let matchedStorage = StorageTargetCapacity.matchingDiskMount(diskItem.mountPoint, in: storageTargets)
                            let diskTarget = JasnaDiskFileTarget(
                                id: "local:\(diskItem.mountPoint)",
                                source: .local,
                                path: diskItem.mountPoint,
                                title: diskItem.mountPoint
                            )
                            diskActionContainer(target: diskTarget) {
                                VStack(alignment: .leading, spacing: 4) {
                                    HStack(spacing: 6) {
                                        Text(diskItem.mountPoint)
                                            .font(.caption2.monospaced().weight(.semibold))
                                            .lineLimit(1)
                                            .truncationMode(.middle)
                                        if diskItem.isPrimary == true {
                                            StatusBadge(text: "工作盘", color: .orange, compact: true)
                                        } else if diskItem.mountPoint == "/" {
                                            StatusBadge(text: "系统盘", color: .secondary, compact: true)
                                        }
                                        if isOutputStorage {
                                            StatusBadge(text: "存储盘", color: .cyan, compact: true)
                                        }
                                        if matchedStorage != nil {
                                            StatusBadge(text: "上传盘", color: .green, compact: true)
                                        }
                                        Spacer(minLength: 4)
                                        Text("\(formatCompactDiskGB(diskItem.usedGB))/\(formatCompactDiskGB(diskItem.totalGB)) (剩\(formatCompactDiskGB(diskItem.freeGB)))")
                                            .font(.caption2.monospacedDigit().weight(.medium))
                                            .foregroundColor(isLow ? .orange : .cyan)
                                        if onOpenDiskFiles != nil {
                                            Image(systemName: "chevron.right")
                                                .font(.system(size: 9, weight: .semibold))
                                                .foregroundColor(.secondary)
                                        }
                                    }
                                    LinearProgressTrack(progress: pct, tint: isLow ? .orange : .cyan, height: 4)
                                }
                                .padding(7)
                                .background(AppTheme.canvasBackground.opacity(0.45))
                                .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                            }
                        }
                    }

                    ForEach(extraTargets) { st in
                        let baseTint: Color = st.kind == "drive_mount" ? .blue : (st.kind == "local_dir" ? .purple : .green)
                        let tint: Color = st.isCritical ? .red : (st.isLow ? .orange : baseTint)
                        let diskTarget = storageTargetDiskTarget(st)
                        let showChevron = onOpenDiskFiles != nil || (st.kind == "rclone" && onOpenCloudFiles != nil)
                        diskActionContainer(
                            target: diskTarget,
                            fallbackAction: st.kind == "rclone" ? onOpenCloudFiles : nil
                        ) {
                            VStack(alignment: .leading, spacing: 4) {
                                HStack(spacing: 6) {
                                    Image(systemName: st.isCloud ? "icloud.fill" : "externaldrive.fill")
                                        .font(.caption2)
                                        .foregroundColor(baseTint)
                                    Text(st.displayTarget)
                                        .font(.caption2.monospaced().weight(.semibold))
                                        .lineLimit(1)
                                        .truncationMode(.middle)
                                    StatusBadge(text: st.displayBadge, color: .green, compact: true)
                                    Spacer(minLength: 4)
                                    Text(st.compactValueText)
                                        .font(.caption2.monospacedDigit().weight(.medium))
                                        .foregroundColor(tint)
                                    if showChevron {
                                        Image(systemName: "chevron.right")
                                            .font(.system(size: 9, weight: .semibold))
                                            .foregroundColor(.secondary)
                                    }
                                }
                                LinearProgressTrack(progress: st.usageRatio, tint: tint, height: 4)
                            }
                            .padding(7)
                            .background(AppTheme.canvasBackground.opacity(0.45))
                            .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                        }
                    }
                }
            }

            if overview.gpuList.count > 1 {
                Divider().opacity(0.45)
                VStack(alignment: .leading, spacing: 6) {
                    Text("多 GPU 设备状态 (\(overview.gpuList.count) 张)")
                        .font(.caption2.weight(.semibold))
                        .foregroundColor(.secondary)
                    ForEach(Array(overview.gpuList.enumerated()), id: \.offset) { idx, card in
                        let cardIdx = card.index ?? idx
                        let memUsedGB = card.memUsedMB / 1024.0
                        let memTotalGB = card.memTotalMB / 1024.0
                        let memRatio = card.memTotalMB > 0 ? min(1.0, max(0.0, card.memUsedMB / card.memTotalMB)) : 0
                        let memPct = Int((memRatio * 100.0).rounded())
                        let utilRatio = min(1.0, max(0.0, card.utilPercent / 100.0))
                        let utilPct = Int((utilRatio * 100.0).rounded())
                        let hot = card.tempC >= 80
                        VStack(alignment: .leading, spacing: 6) {
                            HStack(spacing: 6) {
                                Text("GPU #\(cardIdx)")
                                    .font(.caption2.monospacedDigit().weight(.bold))
                                    .foregroundColor(.accentColor)
                                    .fixedSize(horizontal: true, vertical: false)
                                Text(card.name)
                                    .font(.caption2)
                                    .foregroundColor(.secondary)
                                    .lineLimit(1)
                                Spacer(minLength: 4)
                                HStack(spacing: 6) {
                                    Text("\(Int(card.tempC.rounded()))°C")
                                        .foregroundColor(hot ? .red : .orange)
                                    Text("\(Int(card.powerW.rounded()))W")
                                        .foregroundColor(.blue)
                                }
                                .font(.caption2.monospacedDigit().weight(.semibold))
                                .padding(.horizontal, 6)
                                .padding(.vertical, 2)
                                .background(hot ? Color.red.opacity(0.12) : AppTheme.canvasBackground.opacity(0.6))
                                .clipShape(Capsule())
                                .fixedSize(horizontal: true, vertical: false)
                            }
                            HStack(spacing: 10) {
                                VStack(alignment: .leading, spacing: 4) {
                                    HStack(spacing: 4) {
                                        HStack(spacing: 3) {
                                            Image(systemName: "gauge.with.dots.needle.67percent")
                                                .font(.system(size: 9.5, weight: .semibold))
                                                .foregroundColor(.green.opacity(0.85))
                                            Text("负载")
                                                .foregroundColor(.secondary)
                                        }
                                        Spacer(minLength: 2)
                                        Text("\(utilPct)%")
                                            .foregroundColor(.green)
                                            .fontWeight(.semibold)
                                    }
                                    .font(.caption2.monospacedDigit())
                                    LinearProgressTrack(progress: utilRatio, tint: .green, height: 5)
                                }
                                .frame(maxWidth: .infinity, alignment: .leading)

                                VStack(alignment: .leading, spacing: 4) {
                                    HStack(spacing: 4) {
                                        HStack(spacing: 3) {
                                            Image(systemName: "memorychip")
                                                .font(.system(size: 9.5, weight: .semibold))
                                                .foregroundColor(.indigo.opacity(0.85))
                                            Text("显存")
                                                .foregroundColor(.secondary)
                                        }
                                        Spacer(minLength: 2)
                                        Text(String(format: "%.1f/%.0fG (%d%%)", memUsedGB, memTotalGB, memPct))
                                            .foregroundColor(.indigo)
                                            .fontWeight(.semibold)
                                            .lineLimit(1)
                                            .minimumScaleFactor(0.75)
                                    }
                                    .font(.caption2.monospacedDigit())
                                    LinearProgressTrack(progress: memRatio, tint: .indigo, height: 5)
                                }
                                .frame(maxWidth: .infinity, alignment: .leading)
                            }
                        }
                        .padding(8)
                        .background(AppTheme.canvasBackground.opacity(0.45))
                        .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                    }
                }
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(AppTheme.insetBackground)
        .clipShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous)
                .strokeBorder(AppTheme.hairlineBorder(for: colorScheme), lineWidth: 0.5)
        )
    }

    private var gpuHeaderRow: some View {
        HStack(alignment: .center, spacing: 10) {
            IconBadgeTile(
                icon: overview.gpu != nil ? "cpu.fill" : "desktopcomputer",
                color: overview.gpu != nil ? .accentColor : .secondary,
                size: 36,
                cornerRadius: 10
            )

            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(overview.gpu?.name ?? "CPU / 未检测到独立 GPU")
                        .font(.subheadline.weight(.semibold))
                        .foregroundColor(.primary)
                        .lineLimit(1)
                    if overview.gpuList.count > 1 {
                        StatusBadge(text: "\(overview.gpuList.count)x GPU", color: .cyan, compact: true)
                    }
                }

                let disk = diskMetrics
                HStack(spacing: 6) {
                    Text(
                        disk.count > 1
                            ? String(format: "总剩余磁盘 %.1f GB (工作盘 %.1f GB)", disk.freeGB, overview.env.diskFreeGB)
                            : String(format: "剩余磁盘 %.1f GB", overview.env.diskFreeGB)
                    )
                    .foregroundColor(overview.env.diskFreeGB < 5 ? .red : .secondary)
                    if let drv = overview.gpu?.driverVersion, !drv.isEmpty {
                        Text("· Driver \(drv)")
                            .foregroundColor(.secondary)
                    }
                }
                .font(.caption2)
                .lineLimit(1)
            }

            Spacer(minLength: 6)

            if overview.gpuList.count <= 1, let gpu = overview.gpu {
                let hot = gpu.tempC >= 80
                Text(String(format: "%.0f°C  %.0fW", gpu.tempC, gpu.powerW))
                    .font(.caption2.monospacedDigit().weight(.semibold))
                    .foregroundColor(hot ? .red : .secondary)
                    .padding(.horizontal, 8)
                    .padding(.vertical, 4)
                    .background(hot ? Color.red.opacity(0.12) : AppTheme.insetBackground)
                    .clipShape(Capsule())
                    .overlay(
                        Capsule()
                            .strokeBorder(
                                hot ? Color.red.opacity(0.28) : AppTheme.hairlineBorder(for: colorScheme),
                                lineWidth: 0.5
                            )
                    )
                    .fixedSize(horizontal: true, vertical: false)
            }
        }
    }

    private func deployBanner(_ deploy: JasnaDeployStatus) -> some View {
        let isFailed = deploy.stage == "failed"
        let isDeploying = deploy.stage == "deploying" || deploy.stage == "queued"
        let accent: Color = isFailed ? .red : .accentColor
        let stages = deploy.stages ?? []
        let doneCount = stages.filter { $0.status == "done" || $0.status == "skipped" }.count
        let activeIdx = stages.firstIndex(where: { $0.status == "active" })
        let failedIdx = stages.firstIndex(where: { $0.status == "failed" })
        let stepIndex = activeIdx.map { $0 + 1 } ?? failedIdx.map { $0 + 1 } ?? doneCount
        let stepSummary: String? = stages.isEmpty ? nil : "\(stepIndex)/\(stages.count)"

        return VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                Text(isFailed ? "部署失败" : "正在部署")
                    .font(.caption.weight(.semibold))
                    .foregroundColor(.primary)
                    .lineLimit(1)
                if let stepSummary {
                    Text(stepSummary)
                        .font(.caption2.monospacedDigit().weight(.semibold))
                        .foregroundColor(AppTheme.readableTint(accent, for: colorScheme))
                        .padding(.horizontal, 6)
                        .padding(.vertical, 2)
                        .background(accent.opacity(colorScheme == .dark ? 0.18 : 0.14))
                        .clipShape(Capsule())
                }
                Spacer(minLength: 6)
                Text(JasnaHelpers.formatPct(deploy.progress))
                    .font(.caption.monospacedDigit().weight(.bold))
                    .foregroundColor(accent)
                Image(systemName: "chevron.right")
                    .font(.caption2.weight(.semibold))
                    .foregroundColor(.secondary)
            }

            LinearProgressTrack(
                progress: deploy.progress / 100.0,
                tint: accent,
                height: 5
            )

            if let pText = deploy.progressText, !pText.isEmpty {
                Text(pText)
                    .font(.caption2.monospaced())
                    .foregroundColor(.secondary)
                    .lineLimit(1)
            }

            if let err = deploy.error, !err.isEmpty {
                Text(JasnaHelpers.cleanErrorMessage(err))
                    .font(.caption2)
                    .foregroundColor(.red)
                    .lineLimit(2)
            }

            if isDeploying, let onCancelDeploy {
                HStack(spacing: 8) {
                    ActionPillButton(
                        title: cancellingDeploy ? "正在停止..." : "停止部署",
                        icon: "stop.circle.fill",
                        tint: .red,
                        variant: .destructive,
                        size: .compact,
                        isLoading: cancellingDeploy
                    ) {
                        onCancelDeploy()
                    }
                    .disabled(cancellingDeploy)
                    Spacer(minLength: 4)
                }
            }

            if isFailed, let onRetryDeployStage {
                HStack(spacing: 8) {
                    let retryTarget = (deploy.failedStage == "weights") ? "weights" : "resume"
                    let retryTitle = (deploy.failedStage == "weights") ? "仅重试权重下载" : "从失败阶段继续"
                    ActionPillButton(
                        title: retryTitle,
                        icon: "arrow.clockwise",
                        tint: .orange,
                        variant: .primary,
                        size: .compact,
                        isLoading: deploying
                    ) {
                        onRetryDeployStage(retryTarget)
                    }
                    .disabled(deploying)

                    if deploy.failedStage != "weights", let failed = deploy.failedStage, !failed.isEmpty {
                        ActionPillButton(
                            title: "仅重试当前阶段",
                            tint: .secondary,
                            variant: .tinted,
                            size: .compact
                        ) {
                            onRetryDeployStage(failed)
                        }
                        .disabled(deploying)
                    }
                }
            }

            if deploy.needsConfirm == true {
                HStack(spacing: 8) {
                    Text(deploy.confirmPrompt ?? "需要交互确认 [y/N]")
                        .font(.caption2.weight(.medium))
                        .foregroundColor(.orange)
                        .lineLimit(2)
                    Spacer(minLength: 6)
                    ActionPillButton(
                        title: "发送 y 确认",
                        icon: "checkmark",
                        tint: .accentColor,
                        variant: .primary,
                        size: .compact
                    ) {
                        onConfirmDeploy("y")
                    }
                }
            }
        }
        .padding(11)
        .background(isFailed ? Color.red.opacity(0.08) : AppTheme.insetBackground)
        .clipShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous)
                .strokeBorder(
                    isFailed ? Color.red.opacity(0.28) : AppTheme.hairlineBorder(for: colorScheme),
                    lineWidth: 0.75
                )
        )
        .contentShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
        .onTapGesture {
            onOpenDeployLogs(deploy)
        }
    }

    private var dispatchDisabledBanner: some View {
        HStack(alignment: .center, spacing: 8) {
            Image(systemName: "pause.circle.fill")
                .font(.subheadline.weight(.semibold))
                .foregroundColor(.red)
            VStack(alignment: .leading, spacing: 2) {
                Text("已停用派发")
                    .font(.caption.weight(.semibold))
                    .foregroundColor(AppTheme.readableTint(.red, for: colorScheme))
                Text("暂停接收新任务下发，运行中任务不受影响")
                    .font(.caption2)
                    .foregroundColor(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 6)
            if let onToggleDispatch {
                ActionPillButton(
                    title: "启用",
                    icon: "play.fill",
                    tint: .green,
                    variant: .tinted,
                    size: .compact,
                    isLoading: togglingDispatch,
                    action: onToggleDispatch
                )
                .disabled(togglingDispatch)
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 8)
        .background(Color.red.opacity(colorScheme == .dark ? 0.14 : 0.08))
        .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 10, style: .continuous)
                .strokeBorder(Color.red.opacity(0.28), lineWidth: 0.7)
        )
    }

    @ViewBuilder
    private func dispatchDisableButton(fullWidth: Bool = false) -> some View {
        if !dispatchDisabled, let onToggleDispatch {
            ActionPillButton(
                title: "停用节点",
                icon: "pause.circle",
                tint: .red,
                variant: .tinted,
                size: .compact,
                isLoading: togglingDispatch,
                fullWidth: fullWidth,
                action: onToggleDispatch
            )
            .disabled(togglingDispatch)
        }
    }

    private var actionBar: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let deploy = overview.deploy, deploy.stage == "deploying" || deploy.stage == "queued" {
                FlowLayout(horizontalSpacing: 8, verticalSpacing: 8) {
                    ActionPillButton(
                        title: "部署中 (查看日志)",
                        tint: .accentColor,
                        variant: .tinted,
                        size: .compact,
                        isLoading: true
                    ) {
                        onOpenDeployLogs(deploy)
                    }
                    if let onCancelDeploy {
                        ActionPillButton(
                            title: cancellingDeploy ? "正在停止..." : "停止部署",
                            icon: "stop.circle.fill",
                            tint: .red,
                            variant: .destructive,
                            size: .compact,
                            isLoading: cancellingDeploy,
                            action: onCancelDeploy
                        )
                        .disabled(cancellingDeploy)
                    }
                    if let onPreflight {
                        ActionPillButton(
                            title: "环境预检",
                            icon: "checkmark.shield",
                            tint: .teal,
                            variant: .tinted,
                            size: .compact,
                            action: onPreflight
                        )
                    }
                    dispatchDisableButton()
                }
            } else if !overview.env.jasnaInstalled {
                let needsWorkerUpgrade = overview.env.workerUpgradePending == true && onUpgradeWorker != nil
                let canShowDisable = !dispatchDisabled && onToggleDispatch != nil
                if !needsWorkerUpgrade {
                    if canShowDisable {
                        ActionPillButton(
                            title: deploying ? "启动部署中..." : "一键部署 Jasna LTX",
                            icon: "arrow.down.circle.fill",
                            tint: .accentColor,
                            variant: .primary,
                            size: .regular,
                            isLoading: deploying,
                            fullWidth: true,
                            action: onDeploy
                        )
                        .disabled(deploying || isLoadingOverview)

                        HStack(spacing: 8) {
                            if let onPreflight {
                                ActionPillButton(
                                    title: "环境预检",
                                    icon: "checkmark.shield",
                                    tint: .teal,
                                    variant: .tinted,
                                    size: .compact,
                                    fullWidth: true,
                                    action: onPreflight
                                )
                            }
                            dispatchDisableButton(fullWidth: true)
                        }
                    } else if let onPreflight {
                        HStack(spacing: 8) {
                            ActionPillButton(
                                title: deploying ? "启动部署中..." : "一键部署 Jasna LTX",
                                icon: "arrow.down.circle.fill",
                                tint: .accentColor,
                                variant: .primary,
                                size: .regular,
                                isLoading: deploying,
                                fullWidth: true,
                                action: onDeploy
                            )
                            .disabled(deploying || isLoadingOverview)

                            ActionPillButton(
                                title: "环境预检",
                                icon: "checkmark.shield",
                                tint: .teal,
                                variant: .tinted,
                                size: .regular,
                                action: onPreflight
                            )
                        }
                    } else {
                        ActionPillButton(
                            title: deploying ? "启动部署中..." : "一键部署 Jasna LTX",
                            icon: "arrow.down.circle.fill",
                            tint: .accentColor,
                            variant: .primary,
                            size: .regular,
                            isLoading: deploying,
                            fullWidth: true,
                            action: onDeploy
                        )
                        .disabled(deploying || isLoadingOverview)
                    }
                } else {
                    ActionPillButton(
                        title: deploying ? "启动部署中..." : "一键部署 Jasna LTX",
                        icon: "arrow.down.circle.fill",
                        tint: .accentColor,
                        variant: .primary,
                        size: .regular,
                        isLoading: deploying,
                        fullWidth: true,
                        action: onDeploy
                    )
                    .disabled(deploying || isLoadingOverview)

                    FlowLayout(horizontalSpacing: 8, verticalSpacing: 8) {
                        if let onUpgradeWorker {
                            ActionPillButton(
                                title: "升级 Worker",
                                icon: "arrow.up.circle.fill",
                                tint: .indigo,
                                variant: .tinted,
                                size: .compact,
                                isLoading: upgradingWorker,
                                action: onUpgradeWorker
                            )
                            .disabled(upgradingWorker || isLoadingOverview)
                        }
                        if let onPreflight {
                            ActionPillButton(
                                title: "环境预检",
                                icon: "checkmark.shield",
                                tint: .teal,
                                variant: .tinted,
                                size: .compact,
                                action: onPreflight
                            )
                        }
                        dispatchDisableButton()
                    }
                }
            } else {
                FlowLayout(horizontalSpacing: 8, verticalSpacing: 8) {
                    if overview.env.workerUpgradePending == true, let onUpgradeWorker {
                        ActionPillButton(
                            title: "升级 Worker",
                            icon: "arrow.up.circle.fill",
                            tint: .indigo,
                            variant: .tinted,
                            size: .compact,
                            isLoading: upgradingWorker,
                            action: onUpgradeWorker
                        )
                        .disabled(upgradingWorker || isLoadingOverview)
                    }
                    ActionPillButton(
                        title: "更新 Jasna 版本",
                        icon: "arrow.triangle.2.circlepath",
                        tint: .accentColor,
                        variant: .neutral,
                        size: .compact,
                        isLoading: deploying,
                        action: onUpdate
                    )
                    .disabled(deploying || activeTaskCount > 0 || isLoadingOverview)

                    if let onPreflight {
                        ActionPillButton(
                            title: "环境预检",
                            icon: "checkmark.shield",
                            tint: .teal,
                            variant: .tinted,
                            size: .compact,
                            action: onPreflight
                        )
                    }
                    dispatchDisableButton()
                }
            }
        }
    }
}

private struct JasnaRuntimeProgressRow: View {
    let createdAt: String
    var maxRuntimeHours: Double? = nil

    var body: some View {
        TimelineView(.periodic(from: .now, by: 30)) { context in
            if let stats = SessionRuntimeStats.compute(createdAt: createdAt, maxRuntimeHours: maxRuntimeHours, now: context.date) {
                runtimeRowContent(stats)
            }
        }
    }

    private func runtimeRowContent(_ stats: SessionRuntimeStats) -> some View {
        let tintColor: Color = {
            if stats.inFinalCountdown || stats.level == .critical { return .red }
            if stats.level == .warning { return .orange }
            return .green
        }()

        return VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                Text("剩余时长")
                    .font(.caption.weight(.medium))
                    .foregroundColor(.secondary)
                    .lineLimit(1)
                Spacer(minLength: 4)
                Text(stats.remainingText)
                    .font(.caption.monospacedDigit().weight(.semibold))
                    .foregroundColor(tintColor)
                    .lineLimit(1)
            }

            LinearProgressTrack(progress: stats.remainingProgress, tint: tintColor, height: 6)
        }
    }
}
