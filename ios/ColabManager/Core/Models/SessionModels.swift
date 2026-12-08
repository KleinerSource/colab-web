import Foundation

struct LastExecution: Codable, Hashable {
    let file: String
    let cell: String?
    let time: String
}

struct SessionInfo: Codable, Identifiable, Hashable {
    var apiKey: String {
        if let key = key, !key.isEmpty {
            return key
        }
        return name
    }

    var id: String { apiKey }

    func selectorLabel(in sessions: [SessionInfo]) -> String {
        let hasDupName = sessions.filter { $0.name == name }.count > 1
        if hasDupName {
            let suffix = providerDisplayName
            return suffix.isEmpty ? name : "\(name) (\(suffix))"
        }
        return name
    }

    let key: String?
    let provider: String?
    let nodeId: String?
    let host: String?
    let port: Int?
    let user: String?
    let osInfo: String?
    let arch: String?
    let workDir: String?
    let jasnaRoot: String?
    let downloadDir: String?
    let outputDir: String?
    let gpuCount: Int?
    let connectionError: String?
    let capabilities: NodeCapabilities?
    let accountId: String?
    let accountName: String?
    let accountEmail: String?
    let accountColor: String?
    let rcloneConfigured: Bool?
    let rcloneQuota: RcloneQuota?
    let storageTargets: [StorageTargetCapacity]?
    let name: String
    let endpoint: String
    let hardware: String
    let accelerator: String
    let shape: String
    let variant: String
    let status: String
    let running: String?
    let lastExecution: LastExecution?
    let kernelId: String?
    let sessionId: String?
    let tokenExpiresAt: String?
    let colabKernelStatus: String?
    let colabKernelLastActivity: String?
    let colabKernelConnections: Int?
    let colabStatusSource: String?
    let createdAt: String?
    let accountSubscriptionTier: String?
    let maxRuntimeHours: Double?
    let isOrphan: Bool
    let connectUrl: String

    enum CodingKeys: String, CodingKey {
        case key
        case provider
        case nodeId = "node_id"
        case host
        case port
        case user
        case osInfo = "os_info"
        case arch
        case workDir = "work_dir"
        case jasnaRoot = "jasna_root"
        case downloadDir = "download_dir"
        case outputDir = "output_dir"
        case gpuCount = "gpu_count"
        case connectionError = "connection_error"
        case capabilities
        case accountId = "account_id"
        case accountName = "account_name"
        case accountEmail = "account_email"
        case accountColor = "account_color"
        case rcloneConfigured = "rclone_configured"
        case rcloneQuota = "rclone_quota"
        case storageTargets = "storage_targets"
        case name
        case endpoint
        case hardware
        case accelerator
        case shape
        case variant
        case status
        case running
        case lastExecution = "last_execution"
        case kernelId = "kernel_id"
        case sessionId = "session_id"
        case tokenExpiresAt = "token_expires_at"
        case colabKernelStatus = "colab_kernel_status"
        case colabKernelLastActivity = "colab_kernel_last_activity"
        case colabKernelConnections = "colab_kernel_connections"
        case colabStatusSource = "colab_status_source"
        case createdAt = "created_at"
        case accountSubscriptionTier = "account_subscription_tier"
        case maxRuntimeHours = "max_runtime_hours"
        case isOrphan = "is_orphan"
        case connectUrl = "connect_url"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        key = try c.decodeIfPresent(String.self, forKey: .key)
        provider = try c.decodeIfPresent(String.self, forKey: .provider)
        nodeId = try c.decodeIfPresent(String.self, forKey: .nodeId)
        host = try c.decodeIfPresent(String.self, forKey: .host)
        port = try c.decodeIfPresent(Int.self, forKey: .port)
        user = try c.decodeIfPresent(String.self, forKey: .user)
        osInfo = try c.decodeIfPresent(String.self, forKey: .osInfo)
        arch = try c.decodeIfPresent(String.self, forKey: .arch)
        workDir = try c.decodeIfPresent(String.self, forKey: .workDir)
        jasnaRoot = try c.decodeIfPresent(String.self, forKey: .jasnaRoot)
        downloadDir = try c.decodeIfPresent(String.self, forKey: .downloadDir)
        outputDir = try c.decodeIfPresent(String.self, forKey: .outputDir)
        gpuCount = try c.decodeIfPresent(Int.self, forKey: .gpuCount)
        connectionError = try c.decodeIfPresent(String.self, forKey: .connectionError)
        capabilities = try c.decodeIfPresent(NodeCapabilities.self, forKey: .capabilities)
        accountId = try c.decodeIfPresent(String.self, forKey: .accountId)
        accountName = try c.decodeIfPresent(String.self, forKey: .accountName)
        accountEmail = try c.decodeIfPresent(String.self, forKey: .accountEmail)
        accountColor = try c.decodeIfPresent(String.self, forKey: .accountColor)
        rcloneConfigured = try c.decodeIfPresent(Bool.self, forKey: .rcloneConfigured)
        rcloneQuota = try c.decodeIfPresent(RcloneQuota.self, forKey: .rcloneQuota)
        storageTargets = try c.decodeIfPresent([StorageTargetCapacity].self, forKey: .storageTargets)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        endpoint = try c.decodeIfPresent(String.self, forKey: .endpoint) ?? ""
        hardware = try c.decodeIfPresent(String.self, forKey: .hardware) ?? ""
        accelerator = try c.decodeIfPresent(String.self, forKey: .accelerator) ?? ""
        shape = try c.decodeIfPresent(String.self, forKey: .shape) ?? ""
        variant = try c.decodeIfPresent(String.self, forKey: .variant) ?? ""
        status = try c.decodeIfPresent(String.self, forKey: .status) ?? ""
        running = try c.decodeIfPresent(String.self, forKey: .running)
        lastExecution = try c.decodeIfPresent(LastExecution.self, forKey: .lastExecution)
        kernelId = try c.decodeIfPresent(String.self, forKey: .kernelId)
        sessionId = try c.decodeIfPresent(String.self, forKey: .sessionId)
        tokenExpiresAt = try c.decodeIfPresent(String.self, forKey: .tokenExpiresAt)
        colabKernelStatus = try c.decodeIfPresent(String.self, forKey: .colabKernelStatus)
        colabKernelLastActivity = try c.decodeIfPresent(String.self, forKey: .colabKernelLastActivity)
        colabKernelConnections = try c.decodeIfPresent(Int.self, forKey: .colabKernelConnections)
        colabStatusSource = try c.decodeIfPresent(String.self, forKey: .colabStatusSource)
        createdAt = try c.decodeIfPresent(String.self, forKey: .createdAt)
        accountSubscriptionTier = try c.decodeIfPresent(String.self, forKey: .accountSubscriptionTier)
        maxRuntimeHours = try c.decodeIfPresent(Double.self, forKey: .maxRuntimeHours)
        isOrphan = try c.decodeIfPresent(Bool.self, forKey: .isOrphan) ?? false
        connectUrl = try c.decodeIfPresent(String.self, forKey: .connectUrl) ?? ""
    }

    init(taskPoolNode node: NodeScheduleCandidate) {
        let trimmedKey = node.nodeKey.trimmingCharacters(in: .whitespacesAndNewlines)
        let prov = node.provider.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let isColab = prov.isEmpty ? (!trimmedKey.hasPrefix("local::") && !trimmedKey.hasPrefix("ssh::")) : prov == "colab"
        let firstGpu = node.gpus.first?.name ?? ""
        self.key = trimmedKey
        self.provider = prov.isEmpty ? (isColab ? "colab" : "ssh") : prov
        self.nodeId = nil
        self.host = nil
        self.port = nil
        self.user = nil
        self.osInfo = nil
        self.arch = nil
        self.workDir = node.workDir
        self.jasnaRoot = nil
        self.downloadDir = node.downloadDir
        self.outputDir = node.outputDir
        self.gpuCount = node.gpuCount
        self.connectionError = nil
        self.capabilities = NodeCapabilities(
            supportsTerminal: true,
            supportsFiles: true,
            supportsJasna: true,
            supportsStop: isColab,
            supportsRestartKernel: isColab,
            supportsPackages: isColab,
            supportsDriveMount: isColab,
            supportsColabUrl: isColab,
            hasRuntimeLimit: isColab
        )
        self.accountId = node.accountId
        self.accountName = node.accountName
        self.accountEmail = nil
        self.accountColor = node.accountColor
        self.rcloneConfigured = node.rcloneReady
        self.rcloneQuota = node.rcloneQuota
        self.storageTargets = node.storageTargets
        self.name = node.name.isEmpty ? trimmedKey : node.name
        self.endpoint = ""
        self.hardware = firstGpu
        self.accelerator = firstGpu
        self.shape = ""
        self.variant = ""
        self.status = node.status.isEmpty ? (node.online ? "IDLE" : "OFFLINE") : node.status
        self.running = nil
        self.lastExecution = nil
        self.kernelId = nil
        self.sessionId = nil
        self.tokenExpiresAt = nil
        self.colabKernelStatus = nil
        self.colabKernelLastActivity = nil
        self.colabKernelConnections = nil
        self.colabStatusSource = nil
        self.createdAt = nil
        self.accountSubscriptionTier = nil
        self.maxRuntimeHours = nil
        self.isOrphan = false
        self.connectUrl = ""
    }

    var effectiveProvider: String {
        if let raw = provider?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty {
            return raw.lowercased()
        }
        if apiKey.hasPrefix("local::") { return "local" }
        if apiKey.hasPrefix("ssh::") { return "ssh" }
        return "colab"
    }

    var isLocalNode: Bool { effectiveProvider == "local" }
    var isSSHNode: Bool { effectiveProvider == "ssh" }
    var isColabNode: Bool { effectiveProvider == "colab" }

    var effectiveCapabilities: NodeCapabilities {
        if let capabilities { return capabilities }
        if isColabNode {
            return NodeCapabilities(
                supportsTerminal: true,
                supportsFiles: true,
                supportsJasna: true,
                supportsStop: true,
                supportsRestartKernel: true,
                supportsPackages: true,
                supportsDriveMount: true,
                supportsColabUrl: true,
                hasRuntimeLimit: true
            )
        }
        return NodeCapabilities(
            supportsTerminal: true,
            supportsFiles: true,
            supportsJasna: true,
            supportsStop: false,
            supportsRestartKernel: false,
            supportsPackages: false,
            supportsDriveMount: false,
            supportsColabUrl: false,
            hasRuntimeLimit: false
        )
    }

    var hasRuntimeLimit: Bool { effectiveCapabilities.hasRuntimeLimit }
    var supportsDriveMount: Bool { effectiveCapabilities.supportsDriveMount }
    var supportsColabURL: Bool {
        effectiveCapabilities.supportsColabUrl && isColabNode
    }

    var resolvedColabConnectURLString: String? {
        guard supportsColabURL else { return nil }
        let direct = connectUrl.trimmingCharacters(in: .whitespacesAndNewlines)
        if !direct.isEmpty {
            return direct
        }
        let ep = endpoint.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !ep.isEmpty else { return nil }
        let backendPath = "/tun/m/\(ep)"
        var allowed = CharacterSet.alphanumerics
        allowed.insert(charactersIn: "-._~")
        let dbu = backendPath.addingPercentEncoding(withAllowedCharacters: allowed) ?? backendPath
        return "https://colab.research.google.com/notebooks/empty.ipynb?dbu=\(dbu)#datalabBackendUrl=https://colab.research.google.com\(backendPath)"
    }

    var colabConnectURL: URL? {
        guard let raw = resolvedColabConnectURLString else { return nil }
        return URL(string: raw)
    }

    var effectiveMaxRuntimeHours: Double {
        if let maxRuntimeHours, maxRuntimeHours > 0 {
            return maxRuntimeHours
        }
        return SessionRuntimeStats.maxRuntimeHours(for: accountSubscriptionTier)
    }

    var providerDisplayName: String {
        switch effectiveProvider {
        case "local":
            return "本机"
        case "ssh":
            return accountName?.isEmpty == false ? accountName! : "SSH"
        default:
            return accountName ?? ""
        }
    }

    var effectiveWorkDir: String {
        if let w = workDir?.trimmingCharacters(in: .whitespacesAndNewlines), !w.isEmpty {
            return w
        }
        return isColabNode ? "/content" : "~/jasna-work"
    }

    var effectiveJasnaRoot: String {
        if let r = jasnaRoot?.trimmingCharacters(in: .whitespacesAndNewlines), !r.isEmpty {
            return r
        }
        return "/root/jasna-pipeline"
    }

    var effectiveDownloadDir: String {
        if let d = downloadDir?.trimmingCharacters(in: .whitespacesAndNewlines), !d.isEmpty {
            return d
        }
        return isColabNode ? "/content/inputs" : "\(effectiveWorkDir)/inputs"
    }

    struct ColabKernelDisplayMeta: Equatable {
        enum Tone: Equatable {
            case active
            case mismatch
            case neutral
        }

        let badgeText: String
        let compactText: String
        let tone: Tone
        let isMismatch: Bool
        let lastActivityText: String?
        let idleText: String?
        let connections: Int
        let isRuntimeAPI: Bool
    }

    var isColabKernelIdleMismatch: Bool {
        guard isColabNode, !isOrphan else { return false }
        guard status.trimmingCharacters(in: .whitespacesAndNewlines).uppercased() == "BUSY" else { return false }
        let kStatus = (colabKernelStatus ?? "").trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        return kStatus == "IDLE" || kStatus == "NO_KERNEL"
    }

    func colabKernelDisplayMeta(now: Date = Date()) -> ColabKernelDisplayMeta? {
        guard isColabNode, !isOrphan else { return nil }
        let kStatus = (colabKernelStatus ?? "").trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        guard !kStatus.isEmpty else { return nil }

        let isRuntimeAPI = (colabStatusSource ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "runtime_api"
        let conn = colabKernelConnections ?? 0
        let mismatch = isColabKernelIdleMismatch

        var lastActivityText: String? = nil
        var idleText: String? = nil
        if let actDate = DateFormatters.parseISO8601(colabKernelLastActivity) {
            lastActivityText = DateFormatters.formatMonthDayHourMinute(actDate)
            let diffSec = max(0, now.timeIntervalSince(actDate))
            if diffSec < 60 {
                idleText = "已空闲 <1m"
            } else {
                idleText = "已空闲 \(SessionRuntimeStats.formatDurationShort(diffSec))"
            }
        }

        if kStatus == "BUSY" || kStatus == "STARTING" {
            let connSuffix = (isRuntimeAPI && conn > 0) ? " · \(conn) 连接" : ""
            return ColabKernelDisplayMeta(
                badgeText: "Colab 内核: \(kStatus)\(connSuffix)",
                compactText: "内核 \(kStatus)",
                tone: .active,
                isMismatch: false,
                lastActivityText: lastActivityText,
                idleText: idleText,
                connections: conn,
                isRuntimeAPI: isRuntimeAPI
            )
        }

        if mismatch {
            let badgeText = kStatus == "NO_KERNEL"
                ? "Colab 内核: 未启动（回收风险）"
                : "Colab 内核: IDLE（回收风险）"
            let compactText = kStatus == "NO_KERNEL" ? "内核未启动" : "内核 IDLE"
            return ColabKernelDisplayMeta(
                badgeText: badgeText,
                compactText: compactText,
                tone: .mismatch,
                isMismatch: true,
                lastActivityText: lastActivityText,
                idleText: idleText,
                connections: conn,
                isRuntimeAPI: isRuntimeAPI
            )
        }

        let label = kStatus == "NO_KERNEL" ? "未启动" : kStatus
        let idleSuffix: String = {
            guard isRuntimeAPI, let idleText else { return "" }
            let shortIdle = idleText.hasPrefix("已") ? String(idleText.dropFirst()) : idleText
            return " · \(shortIdle)"
        }()
        return ColabKernelDisplayMeta(
            badgeText: "Colab 内核: \(label)\(idleSuffix)",
            compactText: "内核 \(label)",
            tone: .neutral,
            isMismatch: false,
            lastActivityText: lastActivityText,
            idleText: idleText,
            connections: conn,
            isRuntimeAPI: isRuntimeAPI
        )
    }
}

struct SessionRuntimeStats: Equatable {
    enum Level: Equatable {
        case normal
        case warning
        case critical
    }

    static let standardColabRuntimeHours: Double = 4.0
    static let proPlusColabRuntimeHours: Double = 24.0
    static let minColabRuntimeHours: Double = 0.5
    static let maxColabRuntimeHours: Double = 72.0
    static let maxColabRuntimeMinutes: Int = Int(maxColabRuntimeHours * 60)
    static let maxColabRuntimeSec: TimeInterval = 24 * 60 * 60
    static let finalAlertLeadSec: TimeInterval = 30 * 60

    static let colabDispatchLimitDeviceTypes: [(id: String, subtitle: String)] = [
        ("G4", "RTX PRO 6000"),
        ("L4", "24GB"),
        ("T4", "16GB"),
        ("A100", "40/80GB"),
        ("H100", "80GB"),
        ("V100", "16GB"),
    ]

    static func formatMinutesCN(_ minutes: Int) -> String {
        let safe = max(0, minutes)
        if safe == 0 { return "0 分钟" }
        let h = safe / 60
        let m = safe % 60
        if h == 0 { return "\(m) 分钟" }
        if m == 0 { return "\(h) 小时" }
        return "\(h) 小时 \(m) 分钟"
    }

    static func formatMinutesShort(_ minutes: Int) -> String {
        let safe = max(0, minutes)
        if safe == 0 { return "0m" }
        let h = safe / 60
        let m = safe % 60
        if h == 0 { return "\(m)m" }
        if m == 0 { return "\(h)h" }
        return "\(h)h \(m)m"
    }

    let maxRuntimeHours: Double
    let elapsedSec: TimeInterval
    let remainingSec: TimeInterval
    let remainingProgress: Double
    let elapsedText: String
    let remainingText: String
    let remainingCompactText: String
    let expiresAtText: String
    let inFinalCountdown: Bool
    let level: Level

    static func formatRuntimeHours(_ hours: Double) -> String {
        let safe = (hours.isFinite && hours > 0) ? (hours * 100).rounded() / 100 : standardColabRuntimeHours
        if abs(safe.rounded() - safe) < 0.005 {
            return String(Int(safe.rounded()))
        }
        var text = String(format: "%.2f", safe)
        while text.contains(".") && (text.hasSuffix("0") || text.hasSuffix(".")) {
            text.removeLast()
        }
        return text
    }

    static func maxRuntimeHours(
        for subscriptionTier: String?,
        proHours: Double = standardColabRuntimeHours,
        proPlusHours: Double = proPlusColabRuntimeHours
    ) -> Double {
        let safePro = (proHours.isFinite && proHours > 0) ? proHours : standardColabRuntimeHours
        let safeProPlus = (proPlusHours.isFinite && proPlusHours > 0) ? proPlusHours : proPlusColabRuntimeHours
        let normalized = (subscriptionTier ?? "")
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased()
        if normalized == "pro_plus" || normalized == "ultra" {
            return safeProPlus
        }
        return safePro
    }

    static func formatDurationShort(_ sec: TimeInterval) -> String {
        if sec <= 0 { return "0m" }
        if sec < 60 { return "< 1m" }
        let totalMinutes = Int(floor(sec / 60))
        let hours = totalMinutes / 60
        let minutes = totalMinutes % 60
        if hours == 0 { return "\(minutes)m" }
        return "\(hours)h \(minutes)m"
    }

    static func formatDurationCompact(_ sec: TimeInterval) -> String {
        if sec <= 0 { return "0m" }
        if sec < 60 { return "< 1m" }
        let totalMinutes = Int(floor(sec / 60))
        let hours = totalMinutes / 60
        let minutes = totalMinutes % 60
        if hours == 0 { return "\(minutes)m" }
        if hours < 10 && minutes > 0 { return "\(hours)h \(minutes)m" }
        return "\(hours)h"
    }

    static func compute(
        createdAt: String?,
        maxRuntimeHours: Double? = nil,
        subscriptionTier: String? = nil,
        proHours: Double = standardColabRuntimeHours,
        proPlusHours: Double = proPlusColabRuntimeHours,
        now: Date = Date()
    ) -> SessionRuntimeStats? {
        guard let createdDate = DateFormatters.parseISO8601(createdAt) else { return nil }
        let resolvedHours: Double = {
            if let maxRuntimeHours, maxRuntimeHours.isFinite, maxRuntimeHours > 0 {
                return (maxRuntimeHours * 100).rounded() / 100
            }
            return self.maxRuntimeHours(for: subscriptionTier, proHours: proHours, proPlusHours: proPlusHours)
        }()
        let maxRuntimeSec = resolvedHours * 3600.0
        let elapsedSec = max(0, now.timeIntervalSince(createdDate))
        let expiresAt = createdDate.addingTimeInterval(maxRuntimeSec)
        let remainingSec = max(0, expiresAt.timeIntervalSince(now))
        let remainingProgress = max(0, min(1, remainingSec / maxRuntimeSec))
        let inFinalCountdown = remainingSec <= finalAlertLeadSec

        let level: Level
        if remainingSec <= maxRuntimeSec * 0.25 {
            level = .critical
        } else if remainingSec <= maxRuntimeSec * 0.5 {
            level = .warning
        } else {
            level = .normal
        }

        return SessionRuntimeStats(
            maxRuntimeHours: resolvedHours,
            elapsedSec: elapsedSec,
            remainingSec: remainingSec,
            remainingProgress: remainingProgress,
            elapsedText: formatDurationShort(elapsedSec),
            remainingText: remainingSec > 0 ? formatDurationShort(remainingSec) : "已达上限",
            remainingCompactText: remainingSec > 0 ? formatDurationCompact(remainingSec) : "已达上限",
            expiresAtText: DateFormatters.formatMonthDayHourMinute(expiresAt),
            inFinalCountdown: inFinalCountdown,
            level: level
        )
    }
}

struct SessionsListResponse: Codable {
    let sessions: [SessionInfo]

    enum CodingKeys: String, CodingKey {
        case sessions
        case nodes
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        if let nodes = try c.decodeIfPresent([SessionInfo].self, forKey: .nodes), !nodes.isEmpty {
            sessions = nodes
        } else {
            sessions = try c.decodeIfPresent([SessionInfo].self, forKey: .sessions) ?? []
        }
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(sessions, forKey: .sessions)
    }
}

struct GPUInfo: Codable, Identifiable, Equatable {
    var id: String { name }

    let name: String
    let utilPercent: Double
    let memUsedMB: Double
    let memTotalMB: Double
    let tempC: Double
    let powerW: Double

    enum CodingKeys: String, CodingKey {
        case name
        case utilPercent = "util_percent"
        case memUsedMB = "mem_used_mb"
        case memTotalMB = "mem_total_mb"
        case tempC = "temp_c"
        case powerW = "power_w"
    }
}

struct DiskMountInfo: Codable, Equatable, Hashable, Identifiable {
    let mountPoint: String
    let device: String?
    let fsType: String?
    let usedGB: Double
    let totalGB: Double
    let freeGB: Double
    let isPrimary: Bool?

    var id: String { mountPoint }

    enum CodingKeys: String, CodingKey {
        case mountPoint = "mount_point"
        case device
        case fsType = "fs_type"
        case usedGB = "used_gb"
        case totalGB = "total_gb"
        case freeGB = "free_gb"
        case isPrimary = "is_primary"
    }
}

struct DeviceTelemetry: Codable, Equatable {
    let session: String
    let hostname: String
    let osInfo: String
    let uptimeSec: Double
    let cpuCores: Int
    let load1m: Double
    let cpuUsagePercent: Double
    let ramUsedMB: Double
    let ramTotalMB: Double
    let diskUsedGB: Double
    let diskTotalGB: Double
    let disks: [DiskMountInfo]
    let pythonVersion: String
    let cudaVersion: String
    let cudaAvailable: Bool
    let torchVersion: String
    let torchCudaAvailable: Bool
    let driveMounted: Bool
    let rcloneConfigured: Bool?
    let rcloneQuota: RcloneQuota?
    let storageTargets: [StorageTargetCapacity]?
    let gpus: [GPUInfo]
    let probeMethod: String
    let collectedAt: String

    enum CodingKeys: String, CodingKey {
        case session
        case hostname
        case osInfo = "os_info"
        case uptimeSec = "uptime_sec"
        case cpuCores = "cpu_cores"
        case load1m = "load_1m"
        case cpuUsagePercent = "cpu_usage_percent"
        case ramUsedMB = "ram_used_mb"
        case ramTotalMB = "ram_total_mb"
        case diskUsedGB = "disk_used_gb"
        case diskTotalGB = "disk_total_gb"
        case disks
        case pythonVersion = "python_version"
        case cudaVersion = "cuda_version"
        case cudaAvailable = "cuda_available"
        case torchVersion = "torch_version"
        case torchCudaAvailable = "torch_cuda_available"
        case driveMounted = "drive_mounted"
        case rcloneConfigured = "rclone_configured"
        case rcloneQuota = "rclone_quota"
        case storageTargets = "storage_targets"
        case gpus
        case probeMethod = "probe_method"
        case collectedAt = "collected_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        session = try c.decodeIfPresent(String.self, forKey: .session) ?? ""
        hostname = try c.decodeIfPresent(String.self, forKey: .hostname) ?? ""
        osInfo = try c.decodeIfPresent(String.self, forKey: .osInfo) ?? ""
        uptimeSec = try c.decodeIfPresent(Double.self, forKey: .uptimeSec) ?? 0
        cpuCores = try c.decodeIfPresent(Int.self, forKey: .cpuCores) ?? 0
        load1m = try c.decodeIfPresent(Double.self, forKey: .load1m) ?? 0
        cpuUsagePercent = try c.decodeIfPresent(Double.self, forKey: .cpuUsagePercent) ?? 0
        ramUsedMB = try c.decodeIfPresent(Double.self, forKey: .ramUsedMB) ?? 0
        ramTotalMB = try c.decodeIfPresent(Double.self, forKey: .ramTotalMB) ?? 0
        diskUsedGB = try c.decodeIfPresent(Double.self, forKey: .diskUsedGB) ?? 0
        diskTotalGB = try c.decodeIfPresent(Double.self, forKey: .diskTotalGB) ?? 0
        disks = try c.decodeIfPresent([DiskMountInfo].self, forKey: .disks) ?? []
        pythonVersion = try c.decodeIfPresent(String.self, forKey: .pythonVersion) ?? ""
        cudaVersion = try c.decodeIfPresent(String.self, forKey: .cudaVersion) ?? ""
        torchVersion = try c.decodeIfPresent(String.self, forKey: .torchVersion) ?? ""
        torchCudaAvailable = try c.decodeIfPresent(Bool.self, forKey: .torchCudaAvailable) ?? false
        cudaAvailable = try c.decodeIfPresent(Bool.self, forKey: .cudaAvailable) ?? torchCudaAvailable
        driveMounted = try c.decodeIfPresent(Bool.self, forKey: .driveMounted) ?? false
        rcloneConfigured = try c.decodeIfPresent(Bool.self, forKey: .rcloneConfigured)
        rcloneQuota = try c.decodeIfPresent(RcloneQuota.self, forKey: .rcloneQuota)
        storageTargets = try c.decodeIfPresent([StorageTargetCapacity].self, forKey: .storageTargets)
        gpus = try c.decodeIfPresent([GPUInfo].self, forKey: .gpus) ?? []
        probeMethod = try c.decodeIfPresent(String.self, forKey: .probeMethod) ?? ""
        collectedAt = try c.decodeIfPresent(String.self, forKey: .collectedAt) ?? ""
    }

    func hasSameContent(as other: DeviceTelemetry) -> Bool {
        session == other.session &&
            hostname == other.hostname &&
            osInfo == other.osInfo &&
            uptimeSec == other.uptimeSec &&
            cpuCores == other.cpuCores &&
            load1m == other.load1m &&
            cpuUsagePercent == other.cpuUsagePercent &&
            ramUsedMB == other.ramUsedMB &&
            ramTotalMB == other.ramTotalMB &&
            diskUsedGB == other.diskUsedGB &&
            diskTotalGB == other.diskTotalGB &&
            disks == other.disks &&
            pythonVersion == other.pythonVersion &&
            cudaVersion == other.cudaVersion &&
            cudaAvailable == other.cudaAvailable &&
            torchVersion == other.torchVersion &&
            torchCudaAvailable == other.torchCudaAvailable &&
            driveMounted == other.driveMounted &&
            rcloneConfigured == other.rcloneConfigured &&
            rcloneQuota == other.rcloneQuota &&
            storageTargets == other.storageTargets &&
            gpus == other.gpus &&
            probeMethod == other.probeMethod
    }
}

struct SSHConfigBundle: Codable {
    let session: String
    let hostAlias: String
    let sshConfigText: String
    let cliInteractive: String
    let vscodeCommand: String
    let vscodeURI: String
    let keyReady: Bool
    let keyPath: String?

    enum CodingKeys: String, CodingKey {
        case session
        case hostAlias = "host_alias"
        case sshConfigText = "ssh_config_text"
        case cliInteractive = "cli_interactive"
        case vscodeCommand = "vscode_command"
        case vscodeURI = "vscode_uri"
        case keyReady = "key_ready"
        case keyPath = "key_path"
    }
}

struct SSHTunnelStatus: Codable, Equatable {
    let session: String
    let active: Bool
    let activeChannels: Int
    let connectedAt: String?
    let idleTimeoutSec: Int

    enum CodingKeys: String, CodingKey {
        case session
        case active
        case activeChannels = "active_channels"
        case connectedAt = "connected_at"
        case idleTimeoutSec = "idle_timeout_sec"
    }
}

enum HardwareCategory: String, CaseIterable, Identifiable {
    case gpu = "GPU"
    case cpu = "CPU"
    case tpu = "TPU"

    var id: String { rawValue }
}

struct HardwarePreset: Identifiable, Hashable {
    let id: String
    let label: String
    let realModel: String
    let category: HardwareCategory
    let gpu: String?
    let tpu: String?
    let singleShape: Bool
    let vramOrMem: String
    let rateLabel: String
    let avgCU: Double
    let priceHint: String
    let desc: String
    let badge: String?
    var nvencBadge: String? = nil
    var nvencWarning: String? = nil

    static let pricingDisclaimer = "费用按 Google Colab 动态计算单元参考费率（1 CU ≈ $0.10）估算，实际消耗会随地区与实时负载动态浮动。"
    static let createColabDeviceLabel = "创建 Colab 设备"
    static let createColabDeviceIcon = "cloud.fill"

    static let all: [HardwarePreset] = [
        HardwarePreset(
            id: "CPU", label: "CPU", realModel: "标准 / 高内存虚拟 CPU (Xeon / EPYC)",
            category: .cpu, gpu: nil, tpu: nil, singleShape: false,
            vramOrMem: "Standard: ~2 vCPU · 12.7 GB RAM / High-RAM: ~8 vCPU · 51 GB RAM",
            rateLabel: "~0.07–0.11 CU/hr", avgCU: 0.08, priceHint: "≈ $0.01/hr",
            desc: "轻量脚本、数据预处理与文档解析，最省计算单元", badge: "最省算力"
        ),
        HardwarePreset(
            id: "T4", label: "T4", realModel: "NVIDIA Tesla T4 (Turing)",
            category: .gpu, gpu: "T4", tpu: nil, singleShape: false,
            vramOrMem: "16 GB GDDR6 VRAM · 12.7 / 51 GB RAM",
            rateLabel: "~1.07–1.27 CU/hr", avgCU: 1.17, priceHint: "≈ $0.11–$0.13/hr",
            desc: "入门 GPU，适合中小模型推理、LoRA 微调与常规 CUDA 实验", badge: "性价比"
        ),
        HardwarePreset(
            id: "L4", label: "L4", realModel: "NVIDIA L4 (Ada Lovelace)",
            category: .gpu, gpu: "L4", tpu: nil, singleShape: true,
            vramOrMem: "24 GB GDDR6 VRAM · ~53 GB RAM (单规格)",
            rateLabel: "~1.54–1.94 CU/hr", avgCU: 1.74, priceHint: "≈ $0.15–$0.19/hr",
            desc: "24GB 显存且支持 BF16/FP8，多模态与 7B-14B 模型推理优选", badge: "推理优选"
        ),
        HardwarePreset(
            id: "A100", label: "A100", realModel: "NVIDIA A100 SXM4 (Ampere)",
            category: .gpu, gpu: "A100", tpu: nil, singleShape: false,
            vramOrMem: "40 / 80 GB HBM2e VRAM · 83.5 / 167 GB RAM",
            rateLabel: "~5.30–6.77 CU/hr", avgCU: 6.0, priceHint: "≈ $0.53–$0.68/hr",
            desc: "高带宽 HBM2e 显存，大批量训练与全量微调主力卡（需 Pro/Pro+）", badge: "训练主力",
            nvencBadge: "无 NVENC",
            nvencWarning: "该 GPU 无硬件 NVENC 编码器，无法用于 Jasna HEVC 硬件编码（推荐选择 L4 / T4 / G4）"
        ),
        HardwarePreset(
            id: "G4", label: "G4", realModel: "NVIDIA RTX PRO 6000 Blackwell",
            category: .gpu, gpu: "G4", tpu: nil, singleShape: false,
            vramOrMem: "96 GB GDDR7 VRAM · ~176 GB RAM · 48 vCPU",
            rateLabel: "~8.90–10.05 CU/hr", avgCU: 9.5, priceHint: "≈ $0.89–$1.01/hr",
            desc: "96GB 超大显存 Blackwell 工作站架构卡，适合超大上下文与大模型部署", badge: "96GB Blackwell"
        ),
        HardwarePreset(
            id: "H100", label: "H100", realModel: "NVIDIA H100 (Hopper)",
            category: .gpu, gpu: "H100", tpu: nil, singleShape: false,
            vramOrMem: "80 GB HBM3 VRAM · ~167 GB RAM",
            rateLabel: "~18.05 CU/hr", avgCU: 18.05, priceHint: "≈ $1.81/hr",
            desc: "旗舰 Hopper 架构 + FP8 Transformer Engine，极速训练首选", badge: "旗舰算力",
            nvencBadge: "无 NVENC",
            nvencWarning: "该 GPU 无硬件 NVENC 编码器，无法用于 Jasna HEVC 硬件编码（推荐选择 L4 / T4 / G4）"
        ),
        HardwarePreset(
            id: "V5E1", label: "TPU v5e-1", realModel: "Google TPU v5e-1 (v5 Lite)",
            category: .tpu, gpu: nil, tpu: "V5E1", singleShape: true,
            vramOrMem: "16 GB HBM · ~47 GB RAM (单规格)",
            rateLabel: "~2.92 CU/hr", avgCU: 2.92, priceHint: "≈ $0.29/hr",
            desc: "适合 JAX / Flax / PyTorch XLA 矩阵计算与中小型 TPU 实验", badge: "TPU"
        ),
        HardwarePreset(
            id: "V6E1", label: "TPU v6e-1", realModel: "Google TPU v6e-1 (Trillium)",
            category: .tpu, gpu: nil, tpu: "V6E1", singleShape: true,
            vramOrMem: "32 GB HBM · ~170 GB RAM (单规格)",
            rateLabel: "~4.08 CU/hr", avgCU: 4.08, priceHint: "≈ $0.41/hr",
            desc: "新一代 Trillium TPU，32GB HBM 与更高张量吞吐", badge: "新一代 TPU"
        )
    ]

    static func preset(for id: String) -> HardwarePreset {
        all.first(where: { $0.id == id }) ?? all[0]
    }
}

struct CreateSessionRequest: Encodable {
    var accountId: String? = nil
    let name: String
    let gpu: String?
    let tpu: String?
    let highMem: Bool
    let autoRetry: Bool
    let retryIntervalSec: Int
    let maxRetries: Int

    enum CodingKeys: String, CodingKey {
        case accountId = "account_id"
        case name
        case gpu
        case tpu
        case highMem = "high_mem"
        case autoRetry = "auto_retry"
        case retryIntervalSec = "retry_interval_sec"
        case maxRetries = "max_retries"
    }
}

struct AdoptOrphanSessionResponse: Decodable {
    let session: SessionInfo
    let key: String
    let message: String
}

struct StopOrphanSessionResponse: Decodable {
    let stopped: String?
    let endpoint: String?
    let message: String?
}
