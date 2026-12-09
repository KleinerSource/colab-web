import SwiftUI

struct DeviceDetailView: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL

    let session: SessionInfo

    @State private var telemetry: DeviceTelemetry?
    @State private var rcloneQuota: RcloneQuota? = nil
    @State private var loadingTelemetry = false
    @State private var telemetryError: String?
    @State private var poolStatus: SSHTunnelStatus?
    @State private var sshBundle: SSHConfigBundle?
    @State private var showSSHConfigSheet = false
    @State private var confirmStop = false
    @State private var confirmForceStopWithJasna = false
    @State private var confirmRestart = false
    @State private var showPreflightSheet = false
    @State private var pollTask: Task<Void, Never>?

    private var currentSession: SessionInfo {
        store.sessions.first(where: { $0.apiKey == session.apiKey }) ?? session
    }

    var body: some View {
        List {
            quickActionsSection
            gpuSection
            systemTelemetrySection
            if !session.isLocalNode {
                sshTunnelSection
            }
            sessionInfoSection
            if session.effectiveCapabilities.supportsRestartKernel || session.effectiveCapabilities.supportsStop {
                dangerZoneSection
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle(session.name)
        .navigationBarTitleDisplayMode(.large)
        .reliableRefreshable {
            await loadAll(forceTelemetry: true, isPullRefresh: true)
        }
        .task {
            await loadAll(forceTelemetry: false)
            startTelemetryPolling()
        }
        .onDisappear {
            pollTask?.cancel()
        }
        .sheet(isPresented: $showSSHConfigSheet) {
            if let bundle = sshBundle {
                SSHConfigSheet(bundle: bundle)
            }
        }
        .sheet(isPresented: $showPreflightSheet) {
            JasnaPreflightSheet(session: session.apiKey, nodeDisplayName: session.name)
                .environmentObject(store)
        }
        .confirmationDialog("确认停止并释放 \(session.name)？", isPresented: $confirmStop, titleVisibility: .visible) {
            Button("停止释放", role: .destructive) {
                if store.runningJasnaInfo(for: currentSession).isRunning {
                    Task { @MainActor in
                        try? await Task.sleep(nanoseconds: 150_000_000)
                        confirmForceStopWithJasna = true
                    }
                } else {
                    Task { await stopSession() }
                }
            }
            Button("取消", role: .cancel) {}
        }
        .alert("仍有 Jasna 任务正在运行！", isPresented: $confirmForceStopWithJasna) {
            Button("强制停止并释放", role: .destructive) {
                Task { await stopSession() }
            }
            Button("暂不释放", role: .cancel) {}
        } message: {
            Text(store.runningJasnaInfo(for: currentSession).warningMessage)
        }
        .confirmationDialog("确认重启 \(session.name) 内核？", isPresented: $confirmRestart, titleVisibility: .visible) {
            Button("重启内核") {
                Task { await restartKernel() }
            }
            Button("取消", role: .cancel) {}
        }
    }

    private var quickActionsSection: some View {
        Section {
            LazyVGrid(columns: [GridItem(.flexible()), GridItem(.flexible())], spacing: 10) {
                quickActionButton(title: "Jasna LTX", icon: "film.stack.fill", color: .orange) {
                    store.openJasna(session: session.apiKey)
                }
                quickActionButton(title: "Web 终端", icon: "terminal.fill", color: .green) {
                    store.openTerminal(session: session.apiKey)
                }
                NavigationLink {
                    FileManagerView(initialSession: session.apiKey)
                } label: {
                    quickActionLabel(title: "远程文件", icon: "folder.fill", color: .blue)
                }
                .buttonStyle(.plain)

                if session.effectiveCapabilities.supportsPackages {
                    NavigationLink {
                        PackagesView(initialSession: session.apiKey)
                    } label: {
                        quickActionLabel(title: "包管理 & Drive", icon: "shippingbox.fill", color: .purple)
                    }
                    .buttonStyle(.plain)
                } else {
                    quickActionButton(title: "环境预检", icon: "checkmark.shield.fill", color: .teal) {
                        showPreflightSheet = true
                    }
                }
            }
            .padding(.vertical, 4)

            if session.effectiveCapabilities.supportsPackages {
                Button {
                    showPreflightSheet = true
                } label: {
                    Label("Jasna 环境预检 (Preflight)", systemImage: "checkmark.shield")
                }
            }

            if let colabURL = currentSession.colabConnectURL {
                HStack(spacing: 10) {
                    Button {
                        openURL(colabURL)
                    } label: {
                        Label("打开 Colab 官网", systemImage: "safari")
                            .foregroundColor(.orange)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    Button {
                        UIPasteboard.general.string = colabURL.absoluteString
                        HapticManager.notify(.success)
                        store.showToast(.success, title: "已复制 Colab 官网地址")
                    } label: {
                        Image(systemName: "doc.on.doc")
                            .foregroundColor(.secondary)
                    }
                    .buttonStyle(.borderless)
                    .accessibilityLabel("复制 Colab 官网地址")
                }
            }

            if !session.isSSHNode {
                HStack {
                    Text("节点类型")
                        .font(.subheadline)
                        .foregroundColor(.secondary)
                    Spacer()
                    ProviderBadgeView(session: session, compact: false)
                }
            }
        }
    }

    private func quickActionButton(title: String, icon: String, color: Color, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            quickActionLabel(title: title, icon: icon, color: color)
        }
        .buttonStyle(.plain)
    }

    private func quickActionLabel(title: String, icon: String, color: Color) -> some View {
        HStack(spacing: 8) {
            Image(systemName: icon)
                .foregroundColor(color)
                .font(.subheadline.weight(.semibold))
            Text(title)
                .font(.subheadline.weight(.medium))
                .foregroundColor(.primary)
                .lineLimit(1)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 11)
        .background(color.opacity(0.12))
        .clipShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous)
                .strokeBorder(color.opacity(0.24), lineWidth: 0.6)
        )
    }

    private var gpuSection: some View {
        Section("GPU 实时遥测") {
            if let tel = telemetry {
                if tel.gpus.isEmpty {
                    Text("当前实例无独立 GPU（CPU/TPU 模式）")
                        .font(.subheadline)
                        .foregroundColor(.secondary)
                } else {
                    ForEach(tel.gpus) { gpu in
                        VStack(alignment: .leading, spacing: 10) {
                            HStack(spacing: 8) {
                                Text(gpu.name)
                                    .font(.subheadline.weight(.semibold))
                                    .lineLimit(1)
                                Spacer(minLength: 6)
                                let hot = gpu.tempC >= 80
                                Text(String(format: "%.0f°C · %.0fW", gpu.tempC, gpu.powerW))
                                    .font(.caption2.monospacedDigit().weight(.semibold))
                                    .foregroundColor(hot ? .red : .secondary)
                                    .padding(.horizontal, 8)
                                    .padding(.vertical, 3.5)
                                    .background((hot ? Color.red : Color.secondary).opacity(0.12))
                                    .clipShape(Capsule())
                                    .fixedSize(horizontal: true, vertical: false)
                            }
                            let utilRatio = min(1.0, max(0.0, gpu.utilPercent / 100.0))
                            let vramRatio = gpu.memTotalMB > 0 ? min(1.0, max(0.0, gpu.memUsedMB / gpu.memTotalMB)) : 0
                            HStack(spacing: 10) {
                                MetricProgressBar(
                                    label: "负载",
                                    valueText: String(format: "%.0f%%", utilRatio * 100.0),
                                    progress: utilRatio,
                                    tint: .green,
                                    icon: "gauge.with.dots.needle.67percent"
                                )
                                MetricProgressBar(
                                    label: "显存",
                                    valueText: String(format: "%.1f/%.0fG", gpu.memUsedMB / 1024.0, gpu.memTotalMB / 1024.0),
                                    progress: vramRatio,
                                    tint: .indigo,
                                    icon: "memorychip"
                                )
                            }
                        }
                        .padding(.vertical, 4)
                    }
                }
            } else if loadingTelemetry {
                HStack {
                    ProgressView()
                    Text("正在采集硬件遥测...")
                        .font(.subheadline)
                        .foregroundColor(.secondary)
                }
            } else if let err = telemetryError {
                Text("遥测采集失败：\(err)")
                    .font(.caption)
                    .foregroundColor(.red)
            }
        }
    }

    private var systemTelemetrySection: some View {
        Section("主机资源与环境") {
            if let tel = telemetry {
                MetricProgressBar(
                    label: "CPU (\(tel.cpuCores) 核 · Load \(String(format: "%.2f", tel.load1m)))",
                    valueText: String(format: "%.1f%%", tel.cpuUsagePercent),
                    progress: tel.cpuUsagePercent / 100.0,
                    tint: .blue
                )
                let ramRatio = tel.ramTotalMB > 0 ? tel.ramUsedMB / tel.ramTotalMB : 0
                MetricProgressBar(
                    label: "内存 (RAM)",
                    valueText: String(format: "%.1f / %.1f GB", tel.ramUsedMB / 1024.0, tel.ramTotalMB / 1024.0),
                    progress: ramRatio,
                    tint: .purple
                )
                let detailTargets = effectiveStorageTargets
                let singleDiskFallback = DiskMountInfo(
                    mountPoint: tel.disks.first?.mountPoint ?? session.effectiveWorkDir,
                    device: nil,
                    fsType: nil,
                    usedGB: tel.diskUsedGB,
                    totalGB: tel.diskTotalGB,
                    freeGB: max(0, tel.diskTotalGB - tel.diskUsedGB),
                    isPrimary: true
                )
                let outputDiskMount = StorageTargetCapacity.resolveOutputDiskMount(
                    outputDir: session.outputDir,
                    username: session.user,
                    disks: tel.disks.isEmpty ? [singleDiskFallback] : tel.disks
                )
                let displayedLocalMounts: [String] = tel.disks.count > 1
                    ? tel.disks.map(\.mountPoint)
                    : [tel.disks.first?.mountPoint ?? session.effectiveWorkDir]
                let extraTargets = detailTargets.filter { st in
                    guard st.kind == "local_dir", let mp = st.mountPoint else { return true }
                    let cleaned = StorageTargetCapacity.cleanMountPath(mp)
                    return !displayedLocalMounts.contains { StorageTargetCapacity.cleanMountPath($0) == cleaned }
                }

                if tel.disks.count > 1 {
                    let sumUsed = tel.disks.reduce(0.0) { $0 + max(0, $1.usedGB) }
                    let sumTotal = tel.disks.reduce(0.0) { $0 + max(0, $1.totalGB) }
                    let sumRatio = sumTotal > 0 ? sumUsed / sumTotal : 0
                    MetricProgressBar(
                        label: "磁盘总计 (\(tel.disks.count) 块)",
                        valueText: "\(formatDiskSizeGB(sumUsed)) / \(formatDiskSizeGB(sumTotal))",
                        progress: sumRatio,
                        tint: sumRatio > 0.85 ? .red : .teal
                    )
                    ForEach(tel.disks) { disk in
                        let ratio = disk.totalGB > 0 ? disk.usedGB / disk.totalGB : 0
                        let matchedStorage = StorageTargetCapacity.matchingDiskMount(disk.mountPoint, in: detailTargets)
                        let isOutputStorage = outputDiskMount != nil && StorageTargetCapacity.cleanMountPath(disk.mountPoint) == outputDiskMount
                        let roleTag = (disk.isPrimary == true) ? "工作盘" : (disk.mountPoint == "/" ? "系统盘" : "")
                        let tags = [roleTag, isOutputStorage ? "存储盘" : "", matchedStorage != nil ? "上传盘" : ""].filter { !$0.isEmpty }
                        let tagSuffix = tags.isEmpty ? "" : " [\(tags.joined(separator: "·"))]"
                        MetricProgressBar(
                            label: "\(disk.mountPoint)\(tagSuffix)",
                            valueText: "\(formatDiskSizeGB(disk.usedGB)) / \(formatDiskSizeGB(disk.totalGB))",
                            progress: ratio,
                            tint: (ratio > 0.85 || disk.freeGB < 10) ? .orange : .cyan
                        )
                    }
                } else {
                    let diskRatio = tel.diskTotalGB > 0 ? tel.diskUsedGB / tel.diskTotalGB : 0
                    let singleMount = tel.disks.first?.mountPoint
                    let matchedStorage = singleMount.flatMap { StorageTargetCapacity.matchingDiskMount($0, in: detailTargets) }
                    let isOutputStorage = singleMount.map { outputDiskMount != nil && StorageTargetCapacity.cleanMountPath($0) == outputDiskMount } ?? false
                    let tags = [isOutputStorage ? "存储盘" : "", matchedStorage != nil ? "上传盘" : ""].filter { !$0.isEmpty }
                    let storageSuffix = tags.isEmpty ? "" : " [\(tags.joined(separator: "·"))]"
                    MetricProgressBar(
                        label: (singleMount.map { "\($0) 磁盘" } ?? "磁盘空间") + storageSuffix,
                        valueText: "\(formatDiskSizeGB(tel.diskUsedGB)) / \(formatDiskSizeGB(tel.diskTotalGB))",
                        progress: diskRatio,
                        tint: diskRatio > 0.85 ? .red : .teal
                    )
                }

                ForEach(extraTargets) { st in
                    let baseTint: Color = st.kind == "drive_mount" ? .blue : (st.kind == "local_dir" ? .purple : .green)
                    let valTint: Color = st.isCritical ? .red : (st.isLow ? .orange : baseTint)
                    let isClickableRclone = st.kind == "rclone"
                    let content = VStack(alignment: .leading, spacing: 5) {
                        HStack(spacing: 6) {
                            Image(systemName: st.isCloud ? "icloud.fill" : "externaldrive.fill")
                                .font(.caption)
                                .foregroundColor(baseTint)
                            Text(st.displayTarget)
                                .font(.caption.monospaced().weight(.semibold))
                                .foregroundColor(.primary)
                                .lineLimit(1)
                                .truncationMode(.middle)
                            StatusBadge(text: st.displayBadge, color: .green, compact: true)
                            Spacer(minLength: 4)
                            Text(st.compactValueText)
                                .font(.caption.monospacedDigit().weight(.semibold))
                                .foregroundColor(valTint)
                                .lineLimit(1)
                                .minimumScaleFactor(0.8)
                            if isClickableRclone {
                                Image(systemName: "chevron.right")
                                    .font(.system(size: 10, weight: .semibold))
                                    .foregroundColor(.secondary)
                            }
                        }
                        LinearProgressTrack(progress: st.usageRatio, tint: valTint, height: 5)
                    }
                    .padding(.vertical, 2)
                    .contentShape(Rectangle())

                    if isClickableRclone {
                        Button {
                            store.openFileManager(session: session.apiKey, source: .rclone)
                        } label: {
                            content
                        }
                        .buttonStyle(.plain)
                    } else {
                        content
                    }
                }

                LabeledContent("主机名", value: tel.hostname)
                LabeledContent("系统", value: tel.osInfo)
                LabeledContent("运行时长", value: DateFormatters.formatDuration(tel.uptimeSec))
                LabeledContent("Python / PyTorch", value: tel.torchVersion.isEmpty ? tel.pythonVersion : "\(tel.pythonVersion) · Torch \(tel.torchVersion)")
                let cudaStatusText: String = {
                    if tel.torchCudaAvailable {
                        return tel.cudaVersion.isEmpty ? "可用" : "可用 (\(tel.cudaVersion))"
                    }
                    if tel.cudaAvailable {
                        let verPart = tel.cudaVersion.isEmpty ? "" : " (\(tel.cudaVersion))"
                        return "驱动就绪\(verPart) · 未装系统 PyTorch"
                    }
                    return "不可用"
                }()
                LabeledContent("CUDA 可用性", value: cudaStatusText)
                if session.supportsDriveMount {
                    LabeledContent("Google Drive", value: tel.driveMounted ? "已挂载" : "未挂载")
                }
                LabeledContent("采集方式", value: tel.probeMethod)
            }
        }
    }

    private func formatDiskSizeGB(_ gb: Double) -> String {
        let safe = max(0, gb)
        if safe >= 1024 {
            return String(format: "%.1f TB", safe / 1024.0)
        }
        return String(format: "%.1f GB", safe)
    }

    private var sshTunnelSection: some View {
        Section(session.isColabNode ? "SSH 单管道与远程配置" : "SSH 远程连接配置") {
            if session.isColabNode, let pool = poolStatus {
                HStack {
                    Text("单隧道多路复用")
                    Spacer()
                    StatusBadge(
                        text: pool.active ? "活跃 (\(pool.activeChannels) 通道)" : "空闲未连接",
                        color: pool.active ? .green : .secondary
                    )
                }
                if pool.active {
                    Button(role: .destructive) {
                        Task { await disconnectSSHPool() }
                    } label: {
                        Label("释放 SSH 管道给 VS Code 使用", systemImage: "eject")
                    }
                }
            }

            Button {
                Task { await loadSSHConfig() }
            } label: {
                Label("查看 SSH / VS Code Remote 配置", systemImage: "key.horizontal")
            }
        }
    }

    private var sessionInfoSection: some View {
        Section("节点元数据") {
            LabeledContent("提供方", value: session.providerDisplayName.isEmpty ? session.effectiveProvider : session.providerDisplayName)
            if session.isSSHNode, let host = session.host, !host.isEmpty {
                LabeledContent("SSH 地址", value: "\(session.user ?? "root")@\(host):\(String(session.port ?? 22))")
            }
            if let osInfo = session.osInfo, !osInfo.isEmpty {
                LabeledContent("操作系统", value: "\(osInfo) \(session.arch ?? "")")
            }
            LabeledContent("工作目录", value: session.effectiveWorkDir)
            LabeledContent("Jasna 目录", value: session.effectiveJasnaRoot)
            let hwValue = (session.accelerator.isEmpty || session.hardware.localizedCaseInsensitiveContains(session.accelerator))
                ? session.hardware
                : "\(session.hardware) \(session.accelerator)"
            LabeledContent("硬件", value: hwValue)
            LabeledContent("规格", value: session.shape.isEmpty ? "standard" : session.shape)
            let statusDisplay: String = {
                if let r = currentSession.running?.trimmingCharacters(in: .whitespacesAndNewlines), !r.isEmpty {
                    return "\(currentSession.status) (\(r))"
                }
                return currentSession.status
            }()
            LabeledContent("状态", value: statusDisplay)
            if let kMeta = currentSession.colabKernelDisplayMeta() {
                HStack {
                    Text("Colab 内核")
                    Spacer()
                    StatusBadge(
                        text: kMeta.badgeText,
                        color: kMeta.tone == .mismatch ? .red : (kMeta.tone == .active ? .blue : .secondary),
                        compact: true
                    )
                }
                if kMeta.isRuntimeAPI {
                    if let act = kMeta.lastActivityText {
                        LabeledContent("内核最近活跃", value: "\(act)\(kMeta.idleText.map { "（\($0)）" } ?? "")")
                    }
                    LabeledContent("内核连接数", value: "\(kMeta.connections)")
                }
                LabeledContent("状态探测来源", value: kMeta.isRuntimeAPI ? "Jupyter Runtime API" : "本地 CLI 回退")
            }
            if let kid = currentSession.kernelId, !kid.isEmpty {
                LabeledContent("Kernel ID", value: String(kid.prefix(12)))
            }
            if let exp = currentSession.tokenExpiresAt {
                LabeledContent("Token 过期", value: DateFormatters.formatShort(exp))
            }
            if currentSession.hasRuntimeLimit, let createdAt = currentSession.createdAt, !createdAt.isEmpty {
                TimelineView(.periodic(from: .now, by: 30)) { context in
                    if let stats = SessionRuntimeStats.compute(
                        createdAt: createdAt,
                        maxRuntimeHours: store.resolvedMaxRuntimeHours(for: currentSession),
                        now: context.date
                    ) {
                        detailRuntimeRows(stats, createdAt: createdAt)
                    }
                }
            }
            if let endpoint = session.endpoint.isEmpty ? nil : session.endpoint {
                LabeledContent("Endpoint", value: endpoint)
            }
        }
    }

    @ViewBuilder
    private func detailRuntimeRows(_ stats: SessionRuntimeStats, createdAt: String) -> some View {
        let tintColor: Color = {
            if stats.inFinalCountdown || stats.level == .critical { return .red }
            if stats.level == .warning { return .orange }
            return .green
        }()
        let readableTint = AppTheme.readableTint(tintColor, for: colorScheme)

        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                Text("剩余使用时间")
                    .foregroundColor(.primary)
                Spacer()
                Text(stats.remainingText)
                    .font(.subheadline.weight(.semibold).monospacedDigit())
                    .foregroundColor(readableTint)
            }
            LinearProgressTrack(progress: stats.remainingProgress, tint: tintColor, height: 5)
        }
        .padding(.vertical, 2)

        LabeledContent(
            "预计回收时间",
            value: "\(stats.expiresAtText)（上限 \(SessionRuntimeStats.formatRuntimeHours(stats.maxRuntimeHours))h）"
        )
        LabeledContent("创建时间", value: DateFormatters.formatShort(createdAt))
    }

    private var dangerZoneSection: some View {
        let jasnaInfo = store.runningJasnaInfo(for: currentSession)
        let stopBlocked = store.colabBlockStopWhenJasnaRunning && jasnaInfo.isRunning

        return Section {
            if session.effectiveCapabilities.supportsRestartKernel {
                Button {
                    confirmRestart = true
                } label: {
                    Label("重启内核", systemImage: "arrow.triangle.2.circlepath")
                }
            }
            if session.effectiveCapabilities.supportsStop {
                Button(role: .destructive) {
                    if stopBlocked {
                        store.showToast(
                            .warning,
                            title: "已禁止释放设备",
                            detail: "当前有 \(jasnaInfo.count) 个 Jasna 任务运行中（系统设置已开启保护）"
                        )
                    } else {
                        confirmStop = true
                    }
                } label: {
                    Label(
                        stopBlocked ? "运行中禁止停止释放" : "停止并释放设备",
                        systemImage: stopBlocked ? "lock.fill" : "stop.circle.fill"
                    )
                }
                .disabled(stopBlocked)
            }
        } header: {
            Text("设备生命周期")
        } footer: {
            if stopBlocked {
                Text("当前节点有 \(jasnaInfo.count) 个 Jasna 任务运行中，系统设置已开启「运行 Jasna 任务时禁止释放设备」。")
            }
        }
    }

    private var effectiveStorageTargets: [StorageTargetCapacity] {
        let raw = (telemetry?.storageTargets?.isEmpty == false)
            ? telemetry?.storageTargets
            : session.storageTargets
        return StorageTargetCapacity.resolve(raw, fallbackRclone: effectiveRcloneQuota)
    }

    private var effectiveRcloneQuota: RcloneQuota? {
        if let q = telemetry?.rcloneQuota, q.hasQuota {
            return q
        }
        if let q = rcloneQuota, q.hasQuota {
            return q
        }
        if let q = session.rcloneQuota, q.hasQuota {
            return q
        }
        return nil
    }

    private func loadAll(forceTelemetry: Bool, isPullRefresh: Bool = false) async {
        let shouldShowLoading = !isPullRefresh && telemetry == nil
        if shouldShowLoading { loadingTelemetry = true }
        defer { if shouldShowLoading { loadingTelemetry = false } }
        async let telTask: Result<DeviceTelemetry, Error> = {
            do { return .success(try await store.api.telemetry(session.apiKey, force: forceTelemetry)) }
            catch { return .failure(error) }
        }()
        async let poolTask: SSHTunnelStatus? = session.isColabNode ? (try? store.api.sshPoolStatus(session.apiKey)) : nil
        let (tRes, p) = await (telTask, poolTask)
        switch tRes {
        case .success(let t):
            if telemetry?.hasSameContent(as: t) != true {
                telemetry = t
            }
            if let q = t.rcloneQuota, q.hasQuota {
                rcloneQuota = q
            }
            if telemetryError != nil {
                telemetryError = nil
            }
            let configured = (t.rcloneConfigured == true) || (session.rcloneConfigured == true)
            if configured && (forceTelemetry || t.rcloneQuota?.hasQuota != true) {
                if let q = try? await store.api.jasnaRcloneAbout(session: session.apiKey, force: forceTelemetry), q.hasQuota {
                    rcloneQuota = q
                }
            }
        case .failure(let err):
            if !err.isRequestCancellation {
                telemetryError = err.localizedDescription
            }
        }
        if session.isColabNode {
            if let p = p, poolStatus != p { poolStatus = p }
        } else {
            poolStatus = nil
        }
    }

    private func startTelemetryPolling() {
        pollTask?.cancel()
        pollTask = Task {
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 10_000_000_000)
                if Task.isCancelled { break }
                if let t = try? await store.api.telemetry(session.apiKey, force: false) {
                    if telemetry?.hasSameContent(as: t) != true {
                        telemetry = t
                    }
                    if let q = t.rcloneQuota, q.hasQuota {
                        rcloneQuota = q
                    }
                }
                if session.isColabNode,
                   let p = try? await store.api.sshPoolStatus(session.apiKey),
                   poolStatus != p {
                    poolStatus = p
                }
            }
        }
    }

    private func disconnectSSHPool() async {
        do {
            try await store.api.disconnectSSHPool(session.apiKey)
            store.showToast(.success, title: "已释放共享 SSH 隧道")
            poolStatus = try? await store.api.sshPoolStatus(session.apiKey)
        } catch {
            store.showToast(.error, title: "释放失败", detail: error.localizedDescription)
        }
    }

    private func loadSSHConfig() async {
        do {
            sshBundle = try await store.api.sshConfig(session.apiKey)
            showSSHConfigSheet = true
        } catch {
            store.showToast(.error, title: "获取 SSH 配置失败", detail: error.localizedDescription)
        }
    }

    private func restartKernel() async {
        do {
            try await store.api.restartKernel(session.apiKey)
            store.showToast(.success, title: "内核已重启")
        } catch {
            store.showToast(.error, title: "重启失败", detail: error.localizedDescription)
        }
    }

    private func stopSession() async {
        do {
            try await store.api.stopSession(session.apiKey)
            store.showToast(.success, title: "已停止设备", detail: session.name)
            await store.refreshAll()
            dismiss()
        } catch {
            store.showToast(.error, title: "停止失败", detail: error.localizedDescription)
        }
    }
}

struct SSHConfigSheet: View {
    @Environment(\.dismiss) private var dismiss
    let bundle: SSHConfigBundle
    @State private var copiedLabel: String?

    var body: some View {
        NavigationStack {
            List {
                Section("密钥状态") {
                    LabeledContent("SSH 密钥", value: bundle.keyReady ? "已就绪" : "未就绪")
                    if let kp = bundle.keyPath {
                        LabeledContent("路径", value: kp)
                    }
                }
                copyableBlock(title: "SSH Config (~/.ssh/config)", text: bundle.sshConfigText)
                copyableBlock(title: "交互式 CLI 命令", text: bundle.cliInteractive)
                copyableBlock(title: "VS Code Remote-SSH 命令", text: bundle.vscodeCommand)
            }
            .navigationTitle("SSH & VS Code 配置")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
            }
        }
    }

    private func copyableBlock(title: String, text: String) -> some View {
        Section {
            Text(text)
                .font(.caption.monospaced())
                .textSelection(.enabled)
            Button {
                UIPasteboard.general.string = text
                HapticManager.notify(.success)
                copiedLabel = title
            } label: {
                Label(copiedLabel == title ? "已复制" : "复制内容", systemImage: copiedLabel == title ? "checkmark" : "doc.on.doc")
            }
        } header: {
            Text(title)
        }
    }
}
