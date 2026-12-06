import Foundation

struct NodeCapabilities: Codable, Equatable, Hashable {
    let supportsTerminal: Bool
    let supportsFiles: Bool
    let supportsJasna: Bool
    let supportsStop: Bool
    let supportsRestartKernel: Bool
    let supportsPackages: Bool
    let supportsDriveMount: Bool
    let supportsColabUrl: Bool
    let hasRuntimeLimit: Bool

    enum CodingKeys: String, CodingKey {
        case supportsTerminal = "supports_terminal"
        case supportsFiles = "supports_files"
        case supportsJasna = "supports_jasna"
        case supportsStop = "supports_stop"
        case supportsRestartKernel = "supports_restart_kernel"
        case supportsPackages = "supports_packages"
        case supportsDriveMount = "supports_drive_mount"
        case supportsColabUrl = "supports_colab_url"
        case hasRuntimeLimit = "has_runtime_limit"
    }

    init(
        supportsTerminal: Bool = true,
        supportsFiles: Bool = true,
        supportsJasna: Bool = true,
        supportsStop: Bool = true,
        supportsRestartKernel: Bool = true,
        supportsPackages: Bool = true,
        supportsDriveMount: Bool = true,
        supportsColabUrl: Bool = true,
        hasRuntimeLimit: Bool = true
    ) {
        self.supportsTerminal = supportsTerminal
        self.supportsFiles = supportsFiles
        self.supportsJasna = supportsJasna
        self.supportsStop = supportsStop
        self.supportsRestartKernel = supportsRestartKernel
        self.supportsPackages = supportsPackages
        self.supportsDriveMount = supportsDriveMount
        self.supportsColabUrl = supportsColabUrl
        self.hasRuntimeLimit = hasRuntimeLimit
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        supportsTerminal = try c.decodeIfPresent(Bool.self, forKey: .supportsTerminal) ?? true
        supportsFiles = try c.decodeIfPresent(Bool.self, forKey: .supportsFiles) ?? true
        supportsJasna = try c.decodeIfPresent(Bool.self, forKey: .supportsJasna) ?? true
        supportsStop = try c.decodeIfPresent(Bool.self, forKey: .supportsStop) ?? false
        supportsRestartKernel = try c.decodeIfPresent(Bool.self, forKey: .supportsRestartKernel) ?? false
        supportsPackages = try c.decodeIfPresent(Bool.self, forKey: .supportsPackages) ?? false
        supportsDriveMount = try c.decodeIfPresent(Bool.self, forKey: .supportsDriveMount) ?? false
        supportsColabUrl = try c.decodeIfPresent(Bool.self, forKey: .supportsColabUrl) ?? false
        hasRuntimeLimit = try c.decodeIfPresent(Bool.self, forKey: .hasRuntimeLimit) ?? false
    }
}

struct LocalNodeConfig: Codable, Equatable {
    var enabled: Bool
    var name: String
    var jasnaRoot: String?
    var workDir: String?
    var downloadDir: String?
    var outputDir: String?
    var httpProxy: String?
    var httpsProxy: String?
    var noProxy: String?
    var maxConcurrent: Int?
    var gpuIndex: String?

    enum CodingKeys: String, CodingKey {
        case enabled
        case name
        case jasnaRoot = "jasna_root"
        case workDir = "work_dir"
        case downloadDir = "download_dir"
        case outputDir = "output_dir"
        case httpProxy = "http_proxy"
        case httpsProxy = "https_proxy"
        case noProxy = "no_proxy"
        case maxConcurrent = "max_concurrent"
        case gpuIndex = "gpu_index"
    }

    init(
        enabled: Bool = false,
        name: String = "local-gpu",
        jasnaRoot: String? = nil,
        workDir: String? = nil,
        downloadDir: String? = nil,
        outputDir: String? = nil,
        httpProxy: String? = nil,
        httpsProxy: String? = nil,
        noProxy: String? = nil,
        maxConcurrent: Int? = nil,
        gpuIndex: String? = nil
    ) {
        self.enabled = enabled
        self.name = name
        self.jasnaRoot = jasnaRoot
        self.workDir = workDir
        self.downloadDir = downloadDir
        self.outputDir = outputDir
        self.httpProxy = httpProxy
        self.httpsProxy = httpsProxy
        self.noProxy = noProxy
        self.maxConcurrent = maxConcurrent
        self.gpuIndex = gpuIndex
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        enabled = try c.decodeIfPresent(Bool.self, forKey: .enabled) ?? false
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? "local-gpu"
        jasnaRoot = try c.decodeIfPresent(String.self, forKey: .jasnaRoot)
        workDir = try c.decodeIfPresent(String.self, forKey: .workDir)
        downloadDir = try c.decodeIfPresent(String.self, forKey: .downloadDir)
        outputDir = try c.decodeIfPresent(String.self, forKey: .outputDir)
        httpProxy = try c.decodeIfPresent(String.self, forKey: .httpProxy)
        httpsProxy = try c.decodeIfPresent(String.self, forKey: .httpsProxy)
        noProxy = try c.decodeIfPresent(String.self, forKey: .noProxy)
        maxConcurrent = try c.decodeIfPresent(Int.self, forKey: .maxConcurrent)
        gpuIndex = try c.decodeIfPresent(String.self, forKey: .gpuIndex)
    }
}

struct LocalNodeStatusResponse: Codable {
    let node: LocalNodeConfig
    let supported: Bool
    let hostOS: String
    let hostArch: String
    let nodeKey: String

    enum CodingKeys: String, CodingKey {
        case node
        case supported
        case hostOS = "host_os"
        case hostArch = "host_arch"
        case nodeKey = "node_key"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        node = try c.decodeIfPresent(LocalNodeConfig.self, forKey: .node) ?? LocalNodeConfig()
        supported = try c.decodeIfPresent(Bool.self, forKey: .supported) ?? false
        hostOS = try c.decodeIfPresent(String.self, forKey: .hostOS) ?? ""
        hostArch = try c.decodeIfPresent(String.self, forKey: .hostArch) ?? ""
        nodeKey = try c.decodeIfPresent(String.self, forKey: .nodeKey) ?? "local::host"
    }
}

struct SSHNodeConfig: Codable, Identifiable, Equatable, Hashable {
    let id: String
    var name: String
    var color: String
    var enabled: Bool
    var host: String
    var port: Int
    var user: String
    var authType: String
    var keyPath: String?
    var hostKeyPolicy: String?
    var hostFingerprint: String?
    var sudoEnabled: Bool
    var jasnaRoot: String?
    var workDir: String?
    var downloadDir: String?
    var outputDir: String?
    var httpProxy: String?
    var httpsProxy: String?
    var noProxy: String?
    var maxConcurrent: Int?
    var jasnaOverride: AccountJasnaOverride?
    var notes: String?
    var createdAt: String?
    var hasPassword: Bool
    var hasSudoPassword: Bool
    var hasPrivateKey: Bool
    var hasPassphrase: Bool
    var hasRcloneConfig: Bool

    var nodeKey: String { "ssh::\(id)" }

    enum CodingKeys: String, CodingKey {
        case id
        case name
        case color
        case enabled
        case host
        case port
        case user
        case authType = "auth_type"
        case keyPath = "key_path"
        case hostKeyPolicy = "host_key_policy"
        case hostFingerprint = "host_fingerprint"
        case sudoEnabled = "sudo_enabled"
        case jasnaRoot = "jasna_root"
        case workDir = "work_dir"
        case downloadDir = "download_dir"
        case outputDir = "output_dir"
        case httpProxy = "http_proxy"
        case httpsProxy = "https_proxy"
        case noProxy = "no_proxy"
        case maxConcurrent = "max_concurrent"
        case jasnaOverride = "jasna_override"
        case notes
        case createdAt = "created_at"
        case hasPassword = "has_password"
        case hasSudoPassword = "has_sudo_password"
        case hasPrivateKey = "has_private_key"
        case hasPassphrase = "has_passphrase"
        case hasRcloneConfig = "has_rclone_config"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        color = try c.decodeIfPresent(String.self, forKey: .color) ?? "cyan"
        enabled = try c.decodeIfPresent(Bool.self, forKey: .enabled) ?? true
        host = try c.decodeIfPresent(String.self, forKey: .host) ?? ""
        port = try c.decodeIfPresent(Int.self, forKey: .port) ?? 22
        user = try c.decodeIfPresent(String.self, forKey: .user) ?? "root"
        authType = try c.decodeIfPresent(String.self, forKey: .authType) ?? "managed_key"
        keyPath = try c.decodeIfPresent(String.self, forKey: .keyPath)
        hostKeyPolicy = try c.decodeIfPresent(String.self, forKey: .hostKeyPolicy)
        hostFingerprint = try c.decodeIfPresent(String.self, forKey: .hostFingerprint)
        sudoEnabled = try c.decodeIfPresent(Bool.self, forKey: .sudoEnabled) ?? false
        jasnaRoot = try c.decodeIfPresent(String.self, forKey: .jasnaRoot)
        workDir = try c.decodeIfPresent(String.self, forKey: .workDir)
        downloadDir = try c.decodeIfPresent(String.self, forKey: .downloadDir)
        outputDir = try c.decodeIfPresent(String.self, forKey: .outputDir)
        httpProxy = try c.decodeIfPresent(String.self, forKey: .httpProxy)
        httpsProxy = try c.decodeIfPresent(String.self, forKey: .httpsProxy)
        noProxy = try c.decodeIfPresent(String.self, forKey: .noProxy)
        maxConcurrent = try c.decodeIfPresent(Int.self, forKey: .maxConcurrent)
        jasnaOverride = try c.decodeIfPresent(AccountJasnaOverride.self, forKey: .jasnaOverride)
        notes = try c.decodeIfPresent(String.self, forKey: .notes)
        createdAt = try c.decodeIfPresent(String.self, forKey: .createdAt)
        hasPassword = try c.decodeIfPresent(Bool.self, forKey: .hasPassword) ?? false
        hasSudoPassword = try c.decodeIfPresent(Bool.self, forKey: .hasSudoPassword) ?? false
        hasPrivateKey = try c.decodeIfPresent(Bool.self, forKey: .hasPrivateKey) ?? false
        hasPassphrase = try c.decodeIfPresent(Bool.self, forKey: .hasPassphrase) ?? false
        hasRcloneConfig = try c.decodeIfPresent(Bool.self, forKey: .hasRcloneConfig) ?? false
    }
}

struct SSHNodesResponse: Codable {
    let nodes: [SSHNodeConfig]

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        nodes = try c.decodeIfPresent([SSHNodeConfig].self, forKey: .nodes) ?? []
    }
}

struct SSHNodeMutationResponse: Codable {
    let node: SSHNodeConfig
    let nodeKey: String?

    enum CodingKeys: String, CodingKey {
        case node
        case nodeKey = "node_key"
    }
}

struct SSHNodeUpsertRequest: Encodable {
    var name: String
    var color: String
    var enabled: Bool
    var host: String
    var port: Int
    var user: String
    var authType: String
    var keyPath: String?
    var privateKeyPem: String?
    var passphrase: String?
    var password: String?
    var sudoEnabled: Bool?
    var sudoPassword: String?
    var hostKeyPolicy: String?
    var jasnaRoot: String?
    var workDir: String?
    var downloadDir: String?
    var outputDir: String?
    var httpProxy: String?
    var httpsProxy: String?
    var noProxy: String?
    var maxConcurrent: Int?
    var jasnaOverride: AccountJasnaOverride?
    var notes: String?
    var clearPassword: Bool?
    var clearSudoPassword: Bool?
    var clearPrivateKey: Bool?
    var clearPassphrase: Bool?
    var resetHostFingerprint: Bool?

    enum CodingKeys: String, CodingKey {
        case name
        case color
        case enabled
        case host
        case port
        case user
        case authType = "auth_type"
        case keyPath = "key_path"
        case privateKeyPem = "private_key_pem"
        case passphrase
        case password
        case sudoEnabled = "sudo_enabled"
        case sudoPassword = "sudo_password"
        case hostKeyPolicy = "host_key_policy"
        case jasnaRoot = "jasna_root"
        case workDir = "work_dir"
        case downloadDir = "download_dir"
        case outputDir = "output_dir"
        case httpProxy = "http_proxy"
        case httpsProxy = "https_proxy"
        case noProxy = "no_proxy"
        case maxConcurrent = "max_concurrent"
        case jasnaOverride = "jasna_override"
        case notes
        case clearPassword = "clear_password"
        case clearSudoPassword = "clear_sudo_password"
        case clearPrivateKey = "clear_private_key"
        case clearPassphrase = "clear_passphrase"
        case resetHostFingerprint = "reset_host_fingerprint"
    }
}

struct SSHTestRequest: Encodable {
    var id: String?
    var host: String?
    var port: Int?
    var user: String?
    var authType: String?
    var keyPath: String?
    var privateKeyPem: String?
    var passphrase: String?
    var password: String?
    var sudoEnabled: Bool?
    var sudoPassword: String?
    var hostKeyPolicy: String?

    enum CodingKeys: String, CodingKey {
        case id
        case host
        case port
        case user
        case authType = "auth_type"
        case keyPath = "key_path"
        case privateKeyPem = "private_key_pem"
        case passphrase
        case password
        case sudoEnabled = "sudo_enabled"
        case sudoPassword = "sudo_password"
        case hostKeyPolicy = "host_key_policy"
    }
}

struct SSHTestResult: Codable, Equatable {
    let ok: Bool
    let host: String?
    let port: Int?
    let user: String?
    let effectiveUser: String?
    let sudoActive: Bool
    let osInfo: String?
    let arch: String?
    let homeDir: String?
    let gpuNames: [String]
    let driverVer: String?
    let hostFingerprint: String?
    let latencyMs: Int?
    let message: String?
    let error: String?

    enum CodingKeys: String, CodingKey {
        case ok
        case host
        case port
        case user
        case effectiveUser = "effective_user"
        case sudoActive = "sudo_active"
        case osInfo = "os_info"
        case arch
        case homeDir = "home_dir"
        case gpuNames = "gpu_names"
        case driverVer = "driver_ver"
        case hostFingerprint = "host_fingerprint"
        case latencyMs = "latency_ms"
        case message
        case error
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        ok = try c.decodeIfPresent(Bool.self, forKey: .ok) ?? false
        host = try c.decodeIfPresent(String.self, forKey: .host)
        port = try c.decodeIfPresent(Int.self, forKey: .port)
        user = try c.decodeIfPresent(String.self, forKey: .user)
        effectiveUser = try c.decodeIfPresent(String.self, forKey: .effectiveUser)
        sudoActive = try c.decodeIfPresent(Bool.self, forKey: .sudoActive) ?? false
        osInfo = try c.decodeIfPresent(String.self, forKey: .osInfo)
        arch = try c.decodeIfPresent(String.self, forKey: .arch)
        homeDir = try c.decodeIfPresent(String.self, forKey: .homeDir)
        gpuNames = try c.decodeIfPresent([String].self, forKey: .gpuNames) ?? []
        driverVer = try c.decodeIfPresent(String.self, forKey: .driverVer)
        hostFingerprint = try c.decodeIfPresent(String.self, forKey: .hostFingerprint)
        latencyMs = try c.decodeIfPresent(Int.self, forKey: .latencyMs)
        message = try c.decodeIfPresent(String.self, forKey: .message)
        error = try c.decodeIfPresent(String.self, forKey: .error)
    }
}

struct SSHInstallKeyRequest: Encodable {
    var password: String?
    var switchToManagedKey: Bool = true

    enum CodingKeys: String, CodingKey {
        case password
        case switchToManagedKey = "switch_to_managed_key"
    }
}

struct PreflightCheck: Codable, Identifiable, Equatable {
    var id: String { key }

    let key: String
    let label: String
    let status: String
    let summary: String
    let detail: String?
    let remediationCmd: String?
    let remediationDoc: String?

    enum CodingKeys: String, CodingKey {
        case key
        case label
        case status
        case summary
        case detail
        case remediationCmd = "remediation_cmd"
        case remediationDoc = "remediation_doc"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        key = try c.decodeIfPresent(String.self, forKey: .key) ?? ""
        label = try c.decodeIfPresent(String.self, forKey: .label) ?? ""
        status = try c.decodeIfPresent(String.self, forKey: .status) ?? "warn"
        summary = try c.decodeIfPresent(String.self, forKey: .summary) ?? ""
        detail = try c.decodeIfPresent(String.self, forKey: .detail)
        remediationCmd = try c.decodeIfPresent(String.self, forKey: .remediationCmd)
        remediationDoc = try c.decodeIfPresent(String.self, forKey: .remediationDoc)
    }
}

struct GPUDeviceInfo: Codable, Identifiable, Equatable, Hashable {
    var id: Int { index }

    let index: Int
    let name: String
    let driverVersion: String
    let memUsedMB: Double
    let memTotalMB: Double
    let utilPercent: Double
    let tempC: Double
    let powerW: Double

    enum CodingKeys: String, CodingKey {
        case index
        case name
        case driverVersion = "driver_version"
        case memUsedMB = "mem_used_mb"
        case memTotalMB = "mem_total_mb"
        case utilPercent = "util_percent"
        case tempC = "temp_c"
        case powerW = "power_w"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        index = try c.decodeIfPresent(Int.self, forKey: .index) ?? 0
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        driverVersion = try c.decodeIfPresent(String.self, forKey: .driverVersion) ?? ""
        memUsedMB = try c.decodeIfPresent(Double.self, forKey: .memUsedMB) ?? 0
        memTotalMB = try c.decodeIfPresent(Double.self, forKey: .memTotalMB) ?? 0
        utilPercent = try c.decodeIfPresent(Double.self, forKey: .utilPercent) ?? 0
        tempC = try c.decodeIfPresent(Double.self, forKey: .tempC) ?? 0
        powerW = try c.decodeIfPresent(Double.self, forKey: .powerW) ?? 0
    }
}

struct PreflightReport: Codable, Equatable {
    let session: String?
    let nodeKey: String?
    let provider: String?
    let osID: String
    let osVersion: String
    let osPrettyName: String
    let kernel: String
    let arch: String
    let isColab: Bool
    let isContainer: Bool
    let packageManager: String
    let username: String
    let isRoot: Bool
    let hasSudo: Bool
    let passwordlessSudo: Bool
    let canAutoInstallDep: Bool
    let gpus: [GPUDeviceInfo]
    let driverVersion: String?
    let driverMajor: Int
    let libcudaOk: Bool
    let nvencCodecs: [String]
    let missingDeps: [String]
    let jasnaRoot: String
    let workDir: String
    let diskFreeGB: Double
    let diskTotalGB: Double
    let githubReachable: Bool
    let latestReleaseTag: String?
    let jasnaInstalled: Bool
    let jasnaVersion: String?
    let activated: Bool
    let weightsModel: String?
    let weightsBranch: String?
    let weightsReady: Bool?
    let weightsPresent: [String]?
    let weightsMissing: [String]?
    let weightsPartial: [String]?
    let readyToDeploy: Bool
    let readyToRun: Bool
    let checks: [PreflightCheck]
    let checkedAt: String

    enum CodingKeys: String, CodingKey {
        case session
        case nodeKey = "node_key"
        case provider
        case osID = "os_id"
        case osVersion = "os_version"
        case osPrettyName = "os_pretty_name"
        case kernel
        case arch
        case isColab = "is_colab"
        case isContainer = "is_container"
        case packageManager = "package_manager"
        case username
        case isRoot = "is_root"
        case hasSudo = "has_sudo"
        case passwordlessSudo = "passwordless_sudo"
        case canAutoInstallDep = "can_auto_install_dep"
        case gpus
        case driverVersion = "driver_version"
        case driverMajor = "driver_major"
        case libcudaOk = "libcuda_ok"
        case nvencCodecs = "nvenc_codecs"
        case missingDeps = "missing_deps"
        case jasnaRoot = "jasna_root"
        case workDir = "work_dir"
        case diskFreeGB = "disk_free_gb"
        case diskTotalGB = "disk_total_gb"
        case githubReachable = "github_reachable"
        case latestReleaseTag = "latest_release_tag"
        case jasnaInstalled = "jasna_installed"
        case jasnaVersion = "jasna_version"
        case activated
        case weightsModel = "weights_model"
        case weightsBranch = "weights_branch"
        case weightsReady = "weights_ready"
        case weightsPresent = "weights_present"
        case weightsMissing = "weights_missing"
        case weightsPartial = "weights_partial"
        case readyToDeploy = "ready_to_deploy"
        case readyToRun = "ready_to_run"
        case checks
        case checkedAt = "checked_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        session = try c.decodeIfPresent(String.self, forKey: .session)
        nodeKey = try c.decodeIfPresent(String.self, forKey: .nodeKey)
        provider = try c.decodeIfPresent(String.self, forKey: .provider)
        osID = try c.decodeIfPresent(String.self, forKey: .osID) ?? ""
        osVersion = try c.decodeIfPresent(String.self, forKey: .osVersion) ?? ""
        osPrettyName = try c.decodeIfPresent(String.self, forKey: .osPrettyName) ?? ""
        kernel = try c.decodeIfPresent(String.self, forKey: .kernel) ?? ""
        arch = try c.decodeIfPresent(String.self, forKey: .arch) ?? ""
        isColab = try c.decodeIfPresent(Bool.self, forKey: .isColab) ?? false
        isContainer = try c.decodeIfPresent(Bool.self, forKey: .isContainer) ?? false
        packageManager = try c.decodeIfPresent(String.self, forKey: .packageManager) ?? ""
        username = try c.decodeIfPresent(String.self, forKey: .username) ?? ""
        isRoot = try c.decodeIfPresent(Bool.self, forKey: .isRoot) ?? false
        hasSudo = try c.decodeIfPresent(Bool.self, forKey: .hasSudo) ?? false
        passwordlessSudo = try c.decodeIfPresent(Bool.self, forKey: .passwordlessSudo) ?? false
        canAutoInstallDep = try c.decodeIfPresent(Bool.self, forKey: .canAutoInstallDep) ?? false
        gpus = try c.decodeIfPresent([GPUDeviceInfo].self, forKey: .gpus) ?? []
        driverVersion = try c.decodeIfPresent(String.self, forKey: .driverVersion)
        driverMajor = try c.decodeIfPresent(Int.self, forKey: .driverMajor) ?? 0
        libcudaOk = try c.decodeIfPresent(Bool.self, forKey: .libcudaOk) ?? false
        nvencCodecs = try c.decodeIfPresent([String].self, forKey: .nvencCodecs) ?? []
        missingDeps = try c.decodeIfPresent([String].self, forKey: .missingDeps) ?? []
        jasnaRoot = try c.decodeIfPresent(String.self, forKey: .jasnaRoot) ?? ""
        workDir = try c.decodeIfPresent(String.self, forKey: .workDir) ?? ""
        diskFreeGB = try c.decodeIfPresent(Double.self, forKey: .diskFreeGB) ?? 0
        diskTotalGB = try c.decodeIfPresent(Double.self, forKey: .diskTotalGB) ?? 0
        githubReachable = try c.decodeIfPresent(Bool.self, forKey: .githubReachable) ?? false
        latestReleaseTag = try c.decodeIfPresent(String.self, forKey: .latestReleaseTag)
        jasnaInstalled = try c.decodeIfPresent(Bool.self, forKey: .jasnaInstalled) ?? false
        jasnaVersion = try c.decodeIfPresent(String.self, forKey: .jasnaVersion)
        activated = try c.decodeIfPresent(Bool.self, forKey: .activated) ?? false
        weightsModel = try c.decodeIfPresent(String.self, forKey: .weightsModel)
        weightsBranch = try c.decodeIfPresent(String.self, forKey: .weightsBranch)
        weightsReady = try c.decodeIfPresent(Bool.self, forKey: .weightsReady)
        weightsPresent = try c.decodeIfPresent([String].self, forKey: .weightsPresent)
        weightsMissing = try c.decodeIfPresent([String].self, forKey: .weightsMissing)
        weightsPartial = try c.decodeIfPresent([String].self, forKey: .weightsPartial)
        readyToDeploy = try c.decodeIfPresent(Bool.self, forKey: .readyToDeploy) ?? false
        readyToRun = try c.decodeIfPresent(Bool.self, forKey: .readyToRun) ?? false
        checks = try c.decodeIfPresent([PreflightCheck].self, forKey: .checks) ?? []
        checkedAt = try c.decodeIfPresent(String.self, forKey: .checkedAt) ?? ""
    }
}
