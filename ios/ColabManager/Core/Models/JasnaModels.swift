import Foundation

struct JasnaTaskPreset: Codable, Identifiable, Equatable, Hashable {
    var id: String
    var name: String
    var mode: String
    var inputSource: String
    var inputDir: String
    var outputDir: String
    var model: String
    var outputFormat: String
    var codec: String
    var cq: Int
    var ltxFast: Bool
    var ltxLargeCanvas: Bool
    var ltxOverlap: Int
    var ltxVaeEncoder: String
    var ltxVaeDecoder: String
    var upscale: String
    var upscaleHeight: Int
    var encoderSettings: String
    var autoUpload: Bool
    var uploadMode: String
    var uploadSuffix: String
    var driveDest: String
    var localCopyDir: String
    var gpuIndex: String

    enum CodingKeys: String, CodingKey {
        case id
        case name
        case mode
        case inputSource = "input_source"
        case inputDir = "input_dir"
        case outputDir = "output_dir"
        case model
        case outputFormat = "output_format"
        case codec
        case cq
        case ltxFast = "ltx_fast"
        case ltxLargeCanvas = "ltx_large_canvas"
        case ltxOverlap = "ltx_overlap"
        case ltxVaeEncoder = "ltx_vae_encoder"
        case ltxVaeDecoder = "ltx_vae_decoder"
        case upscale
        case upscaleHeight = "upscale_height"
        case encoderSettings = "encoder_settings"
        case autoUpload = "auto_upload"
        case uploadMode = "upload_mode"
        case uploadSuffix = "upload_suffix"
        case driveDest = "drive_dest"
        case localCopyDir = "local_copy_dir"
        case gpuIndex = "gpu_index"
    }

    init(
        id: String,
        name: String,
        mode: String = "run",
        inputSource: String = "remote",
        inputDir: String = "",
        outputDir: String = "",
        model: String = "ltx-undistilled",
        outputFormat: String = "mp4",
        codec: String = "hevc",
        cq: Int = 20,
        ltxFast: Bool = false,
        ltxLargeCanvas: Bool = false,
        ltxOverlap: Int = 17,
        ltxVaeEncoder: String = "auto",
        ltxVaeDecoder: String = "auto",
        upscale: String = "none",
        upscaleHeight: Int = 1080,
        encoderSettings: String = "",
        autoUpload: Bool = true,
        uploadMode: String = "rclone",
        uploadSuffix: String = ".bin",
        driveDest: String = "gdrive:Jasna/output",
        localCopyDir: String = "",
        gpuIndex: String = ""
    ) {
        self.id = id
        self.name = name
        self.mode = mode
        self.inputSource = inputSource
        self.inputDir = inputDir
        self.outputDir = outputDir
        self.model = model
        self.outputFormat = outputFormat
        self.codec = codec
        self.cq = cq
        self.ltxFast = ltxFast
        self.ltxLargeCanvas = ltxLargeCanvas
        self.ltxOverlap = ltxOverlap
        self.ltxVaeEncoder = ltxVaeEncoder
        self.ltxVaeDecoder = ltxVaeDecoder
        self.upscale = upscale
        self.upscaleHeight = upscaleHeight
        self.encoderSettings = encoderSettings
        self.autoUpload = autoUpload
        self.uploadMode = uploadMode
        self.uploadSuffix = uploadSuffix
        self.driveDest = driveDest
        self.localCopyDir = localCopyDir
        self.gpuIndex = gpuIndex
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? UUID().uuidString
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        mode = try c.decodeIfPresent(String.self, forKey: .mode) ?? "run"
        inputSource = try c.decodeIfPresent(String.self, forKey: .inputSource) ?? "remote"
        inputDir = try c.decodeIfPresent(String.self, forKey: .inputDir) ?? ""
        outputDir = try c.decodeIfPresent(String.self, forKey: .outputDir) ?? ""
        model = try c.decodeIfPresent(String.self, forKey: .model) ?? "ltx-undistilled"
        outputFormat = try c.decodeIfPresent(String.self, forKey: .outputFormat) ?? "mp4"
        codec = try c.decodeIfPresent(String.self, forKey: .codec) ?? "hevc"
        cq = try c.decodeIfPresent(Int.self, forKey: .cq) ?? 20
        ltxFast = try c.decodeIfPresent(Bool.self, forKey: .ltxFast) ?? false
        ltxLargeCanvas = try c.decodeIfPresent(Bool.self, forKey: .ltxLargeCanvas) ?? false
        ltxOverlap = try c.decodeIfPresent(Int.self, forKey: .ltxOverlap) ?? 17
        ltxVaeEncoder = try c.decodeIfPresent(String.self, forKey: .ltxVaeEncoder) ?? "auto"
        ltxVaeDecoder = try c.decodeIfPresent(String.self, forKey: .ltxVaeDecoder) ?? "auto"
        upscale = try c.decodeIfPresent(String.self, forKey: .upscale) ?? "none"
        upscaleHeight = try c.decodeIfPresent(Int.self, forKey: .upscaleHeight) ?? 1080
        encoderSettings = try c.decodeIfPresent(String.self, forKey: .encoderSettings) ?? ""
        autoUpload = try c.decodeIfPresent(Bool.self, forKey: .autoUpload) ?? true
        uploadMode = try c.decodeIfPresent(String.self, forKey: .uploadMode) ?? "rclone"
        uploadSuffix = try c.decodeIfPresent(String.self, forKey: .uploadSuffix) ?? ""
        driveDest = try c.decodeIfPresent(String.self, forKey: .driveDest) ?? ""
        localCopyDir = try c.decodeIfPresent(String.self, forKey: .localCopyDir) ?? ""
        gpuIndex = try c.decodeIfPresent(String.self, forKey: .gpuIndex) ?? ""
    }
}

struct JasnaConfig: Codable, Equatable {
    var jasnaRoot: String
    var releaseVersion: String
    var licenseCode: String
    var defaultMode: String?
    var inputSource: String?
    var defaultModel: String
    var outputFormat: String
    var codec: String
    var cq: Int
    var ltxFast: Bool
    var ltxLargeCanvas: Bool
    var ltxOverlap: Int
    var ltxVaeEncoder: String
    var ltxVaeDecoder: String
    var ltxSeed: Int
    var upscale: String
    var upscaleHeight: Int
    var encoderSettings: String
    var autoUpload: Bool
    var uploadMode: String
    var uploadSuffix: String
    var driveDest: String
    var driveMountDir: String
    var localCopyDir: String
    var workDir: String
    var outputDir: String
    var rcloneConfig: String
    var driveChunkSize: String
    var driveTransfers: Int
    var maxConcurrent: Int
    var gpuIndex: String
    var downloadDir: String
    var downloadConcurrency: Int
    var autoUpgradeWorker: Bool
    var defaultDispatchMode: String
    var defaultSplitMode: String
    var cleanupStagedInput: Bool
    var taskPresets: [JasnaTaskPreset]

    enum CodingKeys: String, CodingKey {
        case jasnaRoot = "jasna_root"
        case releaseVersion = "release_version"
        case licenseCode = "license_code"
        case defaultMode = "default_mode"
        case inputSource = "input_source"
        case defaultModel = "default_model"
        case outputFormat = "output_format"
        case codec
        case cq
        case ltxFast = "ltx_fast"
        case ltxLargeCanvas = "ltx_large_canvas"
        case ltxOverlap = "ltx_overlap"
        case ltxVaeEncoder = "ltx_vae_encoder"
        case ltxVaeDecoder = "ltx_vae_decoder"
        case ltxSeed = "ltx_seed"
        case upscale
        case upscaleHeight = "upscale_height"
        case encoderSettings = "encoder_settings"
        case autoUpload = "auto_upload"
        case uploadMode = "upload_mode"
        case uploadSuffix = "upload_suffix"
        case driveDest = "drive_dest"
        case driveMountDir = "drive_mount_dir"
        case localCopyDir = "local_copy_dir"
        case workDir = "work_dir"
        case outputDir = "output_dir"
        case rcloneConfig = "rclone_config"
        case driveChunkSize = "drive_chunk_size"
        case driveTransfers = "drive_transfers"
        case maxConcurrent = "max_concurrent"
        case gpuIndex = "gpu_index"
        case downloadDir = "download_dir"
        case downloadConcurrency = "download_concurrency"
        case autoUpgradeWorker = "auto_upgrade_worker"
        case defaultDispatchMode = "default_dispatch_mode"
        case defaultSplitMode = "default_split_mode"
        case cleanupStagedInput = "cleanup_staged_input"
        case taskPresets = "task_presets"
    }

    init(
        jasnaRoot: String = "/root/jasna-pipeline",
        releaseVersion: String = "latest",
        licenseCode: String = "",
        defaultMode: String? = "run",
        inputSource: String? = "remote",
        defaultModel: String = "ltx-undistilled",
        outputFormat: String = "mp4",
        codec: String = "hevc",
        cq: Int = 20,
        ltxFast: Bool = false,
        ltxLargeCanvas: Bool = false,
        ltxOverlap: Int = 17,
        ltxVaeEncoder: String = "auto",
        ltxVaeDecoder: String = "auto",
        ltxSeed: Int = 0,
        upscale: String = "none",
        upscaleHeight: Int = 1080,
        encoderSettings: String = "",
        autoUpload: Bool = true,
        uploadMode: String = "rclone",
        uploadSuffix: String = ".bin",
        driveDest: String = "gdrive:Jasna/output",
        driveMountDir: String = "/content/drive/MyDrive/Jasna/output",
        localCopyDir: String = "jasna-archive",
        workDir: String = "",
        outputDir: String = "outputs",
        rcloneConfig: String = "",
        driveChunkSize: String = "64M",
        driveTransfers: Int = 4,
        maxConcurrent: Int = 3,
        gpuIndex: String = "",
        downloadDir: String = "inputs",
        downloadConcurrency: Int = 2,
        autoUpgradeWorker: Bool = true,
        defaultDispatchMode: String = "auto",
        defaultSplitMode: String = "split",
        cleanupStagedInput: Bool = true,
        taskPresets: [JasnaTaskPreset] = []
    ) {
        self.jasnaRoot = jasnaRoot
        self.releaseVersion = releaseVersion
        self.licenseCode = licenseCode
        self.defaultMode = defaultMode
        self.inputSource = inputSource
        self.defaultModel = defaultModel
        self.outputFormat = outputFormat
        self.codec = codec
        self.cq = cq
        self.ltxFast = ltxFast
        self.ltxLargeCanvas = ltxLargeCanvas
        self.ltxOverlap = ltxOverlap
        self.ltxVaeEncoder = ltxVaeEncoder
        self.ltxVaeDecoder = ltxVaeDecoder
        self.ltxSeed = ltxSeed
        self.upscale = upscale
        self.upscaleHeight = upscaleHeight
        self.encoderSettings = encoderSettings
        self.autoUpload = autoUpload
        self.uploadMode = uploadMode
        self.uploadSuffix = uploadSuffix
        self.driveDest = driveDest
        self.driveMountDir = driveMountDir
        self.localCopyDir = localCopyDir
        self.workDir = workDir
        self.outputDir = outputDir
        self.rcloneConfig = rcloneConfig
        self.driveChunkSize = driveChunkSize
        self.driveTransfers = driveTransfers
        self.maxConcurrent = maxConcurrent
        self.gpuIndex = gpuIndex
        self.downloadDir = downloadDir
        self.downloadConcurrency = downloadConcurrency
        self.autoUpgradeWorker = autoUpgradeWorker
        self.defaultDispatchMode = defaultDispatchMode
        self.defaultSplitMode = defaultSplitMode
        self.cleanupStagedInput = cleanupStagedInput
        self.taskPresets = taskPresets
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        jasnaRoot = try c.decodeIfPresent(String.self, forKey: .jasnaRoot) ?? "/root/jasna-pipeline"
        releaseVersion = try c.decodeIfPresent(String.self, forKey: .releaseVersion) ?? "latest"
        licenseCode = try c.decodeIfPresent(String.self, forKey: .licenseCode) ?? ""
        defaultMode = try c.decodeIfPresent(String.self, forKey: .defaultMode)
        inputSource = try c.decodeIfPresent(String.self, forKey: .inputSource)
        defaultModel = try c.decodeIfPresent(String.self, forKey: .defaultModel) ?? "ltx-undistilled"
        outputFormat = try c.decodeIfPresent(String.self, forKey: .outputFormat) ?? "mp4"
        codec = try c.decodeIfPresent(String.self, forKey: .codec) ?? "hevc"
        cq = try c.decodeIfPresent(Int.self, forKey: .cq) ?? 20
        ltxFast = try c.decodeIfPresent(Bool.self, forKey: .ltxFast) ?? false
        ltxLargeCanvas = try c.decodeIfPresent(Bool.self, forKey: .ltxLargeCanvas) ?? false
        ltxOverlap = try c.decodeIfPresent(Int.self, forKey: .ltxOverlap) ?? 17
        ltxVaeEncoder = try c.decodeIfPresent(String.self, forKey: .ltxVaeEncoder) ?? "auto"
        ltxVaeDecoder = try c.decodeIfPresent(String.self, forKey: .ltxVaeDecoder) ?? "auto"
        ltxSeed = try c.decodeIfPresent(Int.self, forKey: .ltxSeed) ?? 0
        upscale = try c.decodeIfPresent(String.self, forKey: .upscale) ?? "none"
        upscaleHeight = try c.decodeIfPresent(Int.self, forKey: .upscaleHeight) ?? 1080
        encoderSettings = try c.decodeIfPresent(String.self, forKey: .encoderSettings) ?? ""
        autoUpload = try c.decodeIfPresent(Bool.self, forKey: .autoUpload) ?? true
        uploadMode = try c.decodeIfPresent(String.self, forKey: .uploadMode) ?? "rclone"
        uploadSuffix = try c.decodeIfPresent(String.self, forKey: .uploadSuffix) ?? ".bin"
        driveDest = try c.decodeIfPresent(String.self, forKey: .driveDest) ?? "gdrive:Jasna/output"
        driveMountDir = try c.decodeIfPresent(String.self, forKey: .driveMountDir) ?? "/content/drive/MyDrive/Jasna/output"
        localCopyDir = try c.decodeIfPresent(String.self, forKey: .localCopyDir) ?? "jasna-archive"
        workDir = try c.decodeIfPresent(String.self, forKey: .workDir) ?? ""
        outputDir = try c.decodeIfPresent(String.self, forKey: .outputDir) ?? "outputs"
        rcloneConfig = try c.decodeIfPresent(String.self, forKey: .rcloneConfig) ?? ""
        driveChunkSize = try c.decodeIfPresent(String.self, forKey: .driveChunkSize) ?? "64M"
        driveTransfers = try c.decodeIfPresent(Int.self, forKey: .driveTransfers) ?? 4
        maxConcurrent = try c.decodeIfPresent(Int.self, forKey: .maxConcurrent) ?? 3
        gpuIndex = try c.decodeIfPresent(String.self, forKey: .gpuIndex) ?? ""
        downloadDir = try c.decodeIfPresent(String.self, forKey: .downloadDir) ?? "inputs"
        downloadConcurrency = try c.decodeIfPresent(Int.self, forKey: .downloadConcurrency) ?? 2
        autoUpgradeWorker = try c.decodeIfPresent(Bool.self, forKey: .autoUpgradeWorker) ?? true
        defaultDispatchMode = try c.decodeIfPresent(String.self, forKey: .defaultDispatchMode) ?? "auto"
        defaultSplitMode = try c.decodeIfPresent(String.self, forKey: .defaultSplitMode) ?? "split"
        cleanupStagedInput = try c.decodeIfPresent(Bool.self, forKey: .cleanupStagedInput) ?? true
        taskPresets = try c.decodeIfPresent([JasnaTaskPreset].self, forKey: .taskPresets) ?? []
    }
}

struct JasnaConfigUpdateBody: Encodable {
    let jasnaRoot: String
    let releaseVersion: String
    let licenseCode: String
    let defaultMode: String?
    let inputSource: String?
    let defaultModel: String
    let outputFormat: String
    let codec: String
    let cq: Int
    let ltxFast: Bool
    let ltxLargeCanvas: Bool
    let ltxOverlap: Int
    let ltxVaeEncoder: String
    let ltxVaeDecoder: String
    let ltxSeed: Int
    let upscale: String
    let upscaleHeight: Int
    let encoderSettings: String
    let autoUpload: Bool
    let uploadMode: String
    let uploadSuffix: String
    let driveDest: String
    let driveMountDir: String
    let localCopyDir: String
    let workDir: String
    let outputDir: String
    let rcloneConfig: String
    let driveChunkSize: String
    let driveTransfers: Int
    let maxConcurrent: Int
    let gpuIndex: String
    let downloadDir: String
    let downloadConcurrency: Int
    let autoUpgradeWorker: Bool
    let defaultDispatchMode: String
    let defaultSplitMode: String
    let cleanupStagedInput: Bool
    let taskPresets: [JasnaTaskPreset]?
    let clearLicenseCode: Bool
    let clearRcloneConfig: Bool

    init(config: JasnaConfig, clearLicenseCode: Bool = false, clearRcloneConfig: Bool = false, includeTaskPresets: Bool = true) {
        self.jasnaRoot = config.jasnaRoot
        self.releaseVersion = config.releaseVersion
        self.licenseCode = config.licenseCode
        self.defaultMode = config.defaultMode
        self.inputSource = config.inputSource
        self.defaultModel = config.defaultModel
        self.outputFormat = config.outputFormat
        self.codec = config.codec
        self.cq = config.cq
        self.ltxFast = config.ltxFast
        self.ltxLargeCanvas = config.ltxLargeCanvas
        self.ltxOverlap = config.ltxOverlap
        self.ltxVaeEncoder = config.ltxVaeEncoder
        self.ltxVaeDecoder = config.ltxVaeDecoder
        self.ltxSeed = config.ltxSeed
        self.upscale = config.upscale
        self.upscaleHeight = config.upscaleHeight
        self.encoderSettings = config.encoderSettings
        self.autoUpload = config.autoUpload
        self.uploadMode = config.uploadMode
        self.uploadSuffix = config.uploadSuffix
        self.driveDest = config.driveDest
        self.driveMountDir = config.driveMountDir
        self.localCopyDir = config.localCopyDir
        self.workDir = config.workDir
        self.outputDir = config.outputDir
        self.rcloneConfig = config.rcloneConfig
        self.driveChunkSize = config.driveChunkSize
        self.driveTransfers = config.driveTransfers
        self.maxConcurrent = config.maxConcurrent
        self.gpuIndex = config.gpuIndex
        self.downloadDir = config.downloadDir
        self.downloadConcurrency = config.downloadConcurrency
        self.autoUpgradeWorker = config.autoUpgradeWorker
        self.defaultDispatchMode = config.defaultDispatchMode
        self.defaultSplitMode = config.defaultSplitMode
        self.cleanupStagedInput = config.cleanupStagedInput
        self.taskPresets = includeTaskPresets ? config.taskPresets : nil
        self.clearLicenseCode = clearLicenseCode
        self.clearRcloneConfig = clearRcloneConfig
    }

    enum CodingKeys: String, CodingKey {
        case jasnaRoot = "jasna_root"
        case releaseVersion = "release_version"
        case licenseCode = "license_code"
        case defaultMode = "default_mode"
        case inputSource = "input_source"
        case defaultModel = "default_model"
        case outputFormat = "output_format"
        case codec
        case cq
        case ltxFast = "ltx_fast"
        case ltxLargeCanvas = "ltx_large_canvas"
        case ltxOverlap = "ltx_overlap"
        case ltxVaeEncoder = "ltx_vae_encoder"
        case ltxVaeDecoder = "ltx_vae_decoder"
        case ltxSeed = "ltx_seed"
        case upscale
        case upscaleHeight = "upscale_height"
        case encoderSettings = "encoder_settings"
        case autoUpload = "auto_upload"
        case uploadMode = "upload_mode"
        case uploadSuffix = "upload_suffix"
        case driveDest = "drive_dest"
        case driveMountDir = "drive_mount_dir"
        case localCopyDir = "local_copy_dir"
        case workDir = "work_dir"
        case outputDir = "output_dir"
        case rcloneConfig = "rclone_config"
        case driveChunkSize = "drive_chunk_size"
        case driveTransfers = "drive_transfers"
        case maxConcurrent = "max_concurrent"
        case gpuIndex = "gpu_index"
        case downloadDir = "download_dir"
        case downloadConcurrency = "download_concurrency"
        case autoUpgradeWorker = "auto_upgrade_worker"
        case defaultDispatchMode = "default_dispatch_mode"
        case defaultSplitMode = "default_split_mode"
        case cleanupStagedInput = "cleanup_staged_input"
        case taskPresets = "task_presets"
        case clearLicenseCode = "clear_license_code"
        case clearRcloneConfig = "clear_rclone_config"
    }
}

struct JasnaConfigResponse: Codable {
    let config: JasnaConfig
    let licenseSet: Bool
    let licenseMasked: String
    let rcloneConfigSet: Bool

    enum CodingKeys: String, CodingKey {
        case config
        case licenseSet = "license_set"
        case licenseMasked = "license_masked"
        case rcloneConfigSet = "rclone_config_set"
    }
}

struct SessionJasnaConfigValues: Codable {
    var workDir: String
    var jasnaRoot: String
    var downloadDir: String
    var outputDir: String
    var releaseVersion: String
    var maxConcurrent: Int
    var gpuIndex: String
    var uploadMode: String
    var localCopyDir: String
    var uploadSuffix: String
    var uploadSuffixOverridden: Bool
    var driveDest: String
    var driveMountDir: String
    var driveChunkSize: String
    var driveTransfers: Int

    enum CodingKeys: String, CodingKey {
        case workDir = "work_dir"
        case jasnaRoot = "jasna_root"
        case downloadDir = "download_dir"
        case outputDir = "output_dir"
        case releaseVersion = "release_version"
        case maxConcurrent = "max_concurrent"
        case gpuIndex = "gpu_index"
        case uploadMode = "upload_mode"
        case localCopyDir = "local_copy_dir"
        case uploadSuffix = "upload_suffix"
        case uploadSuffixOverridden = "upload_suffix_overridden"
        case driveDest = "drive_dest"
        case driveMountDir = "drive_mount_dir"
        case driveChunkSize = "drive_chunk_size"
        case driveTransfers = "drive_transfers"
    }
}

struct SessionJasnaEffectiveValues: Codable {
    var workDir: String
    var jasnaRoot: String
    var downloadDir: String
    var outputDir: String
    var releaseVersion: String
    var maxConcurrent: Int
    var gpuIndex: String
    var uploadMode: String
    var localCopyDir: String
    var uploadSuffix: String
    var driveDest: String
    var driveMountDir: String
    var driveChunkSize: String
    var driveTransfers: Int

    enum CodingKeys: String, CodingKey {
        case workDir = "work_dir"
        case jasnaRoot = "jasna_root"
        case downloadDir = "download_dir"
        case outputDir = "output_dir"
        case releaseVersion = "release_version"
        case maxConcurrent = "max_concurrent"
        case gpuIndex = "gpu_index"
        case uploadMode = "upload_mode"
        case localCopyDir = "local_copy_dir"
        case uploadSuffix = "upload_suffix"
        case driveDest = "drive_dest"
        case driveMountDir = "drive_mount_dir"
        case driveChunkSize = "drive_chunk_size"
        case driveTransfers = "drive_transfers"
    }
}

struct SessionJasnaConfigResponse: Codable {
    var session: String
    var provider: String
    var nodeName: String
    var accountId: String?
    var accountName: String?
    var supportsDriveMount: Bool
    var supportsGPUIndex: Bool
    var supportsWorkDir: Bool
    var config: SessionJasnaConfigValues
    var effective: SessionJasnaEffectiveValues
    var nodeRcloneConfigSet: Bool
    var globalRcloneConfigSet: Bool
    var rcloneConfigSet: Bool
    var rcloneRemotes: [String]? = nil

    enum CodingKeys: String, CodingKey {
        case session
        case provider
        case nodeName = "node_name"
        case accountId = "account_id"
        case accountName = "account_name"
        case supportsDriveMount = "supports_drive_mount"
        case supportsGPUIndex = "supports_gpu_index"
        case supportsWorkDir = "supports_work_dir"
        case config
        case effective
        case nodeRcloneConfigSet = "node_rclone_config_set"
        case globalRcloneConfigSet = "global_rclone_config_set"
        case rcloneConfigSet = "rclone_config_set"
        case rcloneRemotes = "rclone_remotes"
    }
}

struct SessionJasnaConfigUpdateBody: Encodable {
    var workDir: String?
    var jasnaRoot: String?
    var downloadDir: String?
    var outputDir: String?
    var releaseVersion: String?
    var maxConcurrent: Int?
    var gpuIndex: String?
    var uploadMode: String?
    var localCopyDir: String?
    var uploadSuffix: String?
    var clearUploadSuffix: Bool?
    var driveDest: String?
    var driveMountDir: String?
    var driveChunkSize: String?
    var driveTransfers: Int?
    var rcloneConfig: String?
    var clearRcloneConfig: Bool?

    enum CodingKeys: String, CodingKey {
        case workDir = "work_dir"
        case jasnaRoot = "jasna_root"
        case downloadDir = "download_dir"
        case outputDir = "output_dir"
        case releaseVersion = "release_version"
        case maxConcurrent = "max_concurrent"
        case gpuIndex = "gpu_index"
        case uploadMode = "upload_mode"
        case localCopyDir = "local_copy_dir"
        case uploadSuffix = "upload_suffix"
        case clearUploadSuffix = "clear_upload_suffix"
        case driveDest = "drive_dest"
        case driveMountDir = "drive_mount_dir"
        case driveChunkSize = "drive_chunk_size"
        case driveTransfers = "drive_transfers"
        case rcloneConfig = "rclone_config"
        case clearRcloneConfig = "clear_rclone_config"
    }
}

struct JasnaGPUStatus: Codable, Equatable, Hashable {
    let index: Int?
    let name: String
    let driverVersion: String?
    let utilPercent: Double
    let memUsedMB: Double
    let memTotalMB: Double
    let tempC: Double
    let powerW: Double

    enum CodingKeys: String, CodingKey {
        case index
        case name
        case driverVersion = "driver_version"
        case utilPercent = "util_percent"
        case memUsedMB = "mem_used_mb"
        case memTotalMB = "mem_total_mb"
        case tempC = "temp_c"
        case powerW = "power_w"
    }
}

struct JasnaEnvStatus: Codable, Equatable {
    let workerReady: Bool?
    let workerVersion: String?
    let workerUpgradePending: Bool?
    let workerUpgradeMandatory: Bool?
    let workerUpgradeBlockedReason: String?
    let osId: String?
    let osPrettyName: String?
    let arch: String?
    let username: String?
    let isRoot: Bool?
    let isColab: Bool?
    let workDir: String?
    let jasnaRoot: String?
    let driverMajor: Int?
    let driverOk: Bool?
    let libcudaOk: Bool?
    let jasnaInstalled: Bool
    let jasnaVersion: String?
    let activated: Bool
    var activatedKeyIds: [String]? = nil
    var legacyActivated: Bool? = nil
    var rcloneInstalled: Bool
    var rcloneConfigured: Bool
    var rcloneRemotes: [String]?
    var rcloneQuota: RcloneQuota?
    var storageTargets: [StorageTargetCapacity]?
    var driveMounted: Bool
    let installLocked: Bool
    let processLocked: Bool
    let cpuCores: Int?
    let cpuUsagePercent: Double?
    let ramUsedGB: Double?
    let ramTotalGB: Double?
    let diskUsedGB: Double?
    let diskTotalGB: Double?
    let diskFreeGB: Double
    let disks: [DiskMountInfo]?
    let tmuxReady: Bool

    var diskList: [DiskMountInfo] { disks ?? [] }

    enum CodingKeys: String, CodingKey {
        case workerReady = "worker_ready"
        case workerVersion = "worker_version"
        case workerUpgradePending = "worker_upgrade_pending"
        case workerUpgradeMandatory = "worker_upgrade_mandatory"
        case workerUpgradeBlockedReason = "worker_upgrade_blocked_reason"
        case osId = "os_id"
        case osPrettyName = "os_pretty_name"
        case arch
        case username
        case isRoot = "is_root"
        case isColab = "is_colab"
        case workDir = "work_dir"
        case jasnaRoot = "jasna_root"
        case driverMajor = "driver_major"
        case driverOk = "driver_ok"
        case libcudaOk = "libcuda_ok"
        case jasnaInstalled = "jasna_installed"
        case jasnaVersion = "jasna_version"
        case activated
        case activatedKeyIds = "activated_key_ids"
        case legacyActivated = "legacy_activated"
        case rcloneInstalled = "rclone_installed"
        case rcloneConfigured = "rclone_configured"
        case rcloneRemotes = "rclone_remotes"
        case rcloneQuota = "rclone_quota"
        case storageTargets = "storage_targets"
        case driveMounted = "drive_mounted"
        case installLocked = "install_locked"
        case processLocked = "process_locked"
        case cpuCores = "cpu_cores"
        case cpuUsagePercent = "cpu_usage_percent"
        case ramUsedGB = "ram_used_gb"
        case ramTotalGB = "ram_total_gb"
        case diskUsedGB = "disk_used_gb"
        case diskTotalGB = "disk_total_gb"
        case diskFreeGB = "disk_free_gb"
        case disks
        case tmuxReady = "tmux_ready"
    }
}

struct JasnaWorkerUpgradeResult: Codable {
    let upgraded: Bool
    let workerVersion: String
    let message: String

    enum CodingKeys: String, CodingKey {
        case upgraded
        case workerVersion = "worker_version"
        case message
    }
}

struct JasnaDeployStageStep: Codable, Equatable, Identifiable {
    var id: String { key }
    let key: String
    let label: String
    let status: String
    let progress: Double
    let detail: String?
    let error: String?
    let retryable: Bool?
    let updatedAt: String?

    enum CodingKeys: String, CodingKey {
        case key
        case label
        case status
        case progress
        case detail
        case error
        case retryable
        case updatedAt = "updated_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        key = try c.decode(String.self, forKey: .key)
        label = try c.decodeIfPresent(String.self, forKey: .label) ?? key
        status = try c.decodeIfPresent(String.self, forKey: .status) ?? "pending"
        progress = try c.decodeIfPresent(Double.self, forKey: .progress) ?? 0
        detail = try c.decodeIfPresent(String.self, forKey: .detail)
        error = try c.decodeIfPresent(String.self, forKey: .error)
        retryable = try c.decodeIfPresent(Bool.self, forKey: .retryable)
        updatedAt = try c.decodeIfPresent(String.self, forKey: .updatedAt)
    }
}

struct JasnaDeployStatus: Codable, Equatable {
    let stage: String
    let step: String?
    let currentStage: String?
    let failedStage: String?
    let stages: [JasnaDeployStageStep]?
    let tmuxSession: String
    let tabId: String
    let tmuxAlive: Bool
    let progress: Double
    let progressText: String?
    let needsConfirm: Bool?
    let confirmPrompt: String?
    let error: String?
    let startedAt: String?
    let updatedAt: String?
    let finishedAt: String?
    let exitCode: Int

    enum CodingKeys: String, CodingKey {
        case stage
        case step
        case currentStage = "current_stage"
        case failedStage = "failed_stage"
        case stages
        case tmuxSession = "tmux_session"
        case tabId = "tab_id"
        case tmuxAlive = "tmux_alive"
        case progress
        case progressText = "progress_text"
        case needsConfirm = "needs_confirm"
        case confirmPrompt = "confirm_prompt"
        case error
        case startedAt = "started_at"
        case updatedAt = "updated_at"
        case finishedAt = "finished_at"
        case exitCode = "exit_code"
    }
}

struct JasnaStageStep: Codable, Identifiable, Hashable {
    var id: String { key }
    let key: String
    let label: String
    let status: String
    let progress: Double
    let detail: String?
    let speedTest: Bool

    enum CodingKeys: String, CodingKey {
        case key
        case label
        case status
        case progress
        case detail
        case speedTest = "speed_test"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        key = try c.decode(String.self, forKey: .key)
        label = try c.decode(String.self, forKey: .label)
        status = try c.decode(String.self, forKey: .status)
        progress = try c.decodeIfPresent(Double.self, forKey: .progress) ?? 0
        detail = try c.decodeIfPresent(String.self, forKey: .detail)
        speedTest = try c.decodeIfPresent(Bool.self, forKey: .speedTest) ?? false
    }
}

struct OutputMediaInfo: Codable, Equatable, Hashable {
    let fileSizeBytes: Int64
    let mediaDurationSec: Double
    let frameCount: Int64
    let fps: Double
    let videoWidth: Int
    let videoHeight: Int
    let bitrateBps: Int64

    init(
        fileSizeBytes: Int64 = 0,
        mediaDurationSec: Double = 0,
        frameCount: Int64 = 0,
        fps: Double = 0,
        videoWidth: Int = 0,
        videoHeight: Int = 0,
        bitrateBps: Int64 = 0
    ) {
        self.fileSizeBytes = fileSizeBytes
        self.mediaDurationSec = mediaDurationSec
        self.frameCount = frameCount
        self.fps = fps
        self.videoWidth = videoWidth
        self.videoHeight = videoHeight
        self.bitrateBps = bitrateBps
    }

    enum CodingKeys: String, CodingKey {
        case fileSizeBytes = "file_size_bytes"
        case mediaDurationSec = "media_duration_sec"
        case frameCount = "frame_count"
        case fps
        case videoWidth = "video_width"
        case videoHeight = "video_height"
        case bitrateBps = "bitrate_bps"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        fileSizeBytes = try c.decodeIfPresent(Int64.self, forKey: .fileSizeBytes) ?? 0
        mediaDurationSec = try c.decodeIfPresent(Double.self, forKey: .mediaDurationSec) ?? 0
        frameCount = try c.decodeIfPresent(Int64.self, forKey: .frameCount) ?? 0
        fps = try c.decodeIfPresent(Double.self, forKey: .fps) ?? 0
        videoWidth = try c.decodeIfPresent(Int.self, forKey: .videoWidth) ?? 0
        videoHeight = try c.decodeIfPresent(Int.self, forKey: .videoHeight) ?? 0
        bitrateBps = try c.decodeIfPresent(Int64.self, forKey: .bitrateBps) ?? 0
    }

    var hasData: Bool {
        fileSizeBytes > 0 || mediaDurationSec > 0 || frameCount > 0 || fps > 0 || (videoWidth > 0 && videoHeight > 0) || bitrateBps > 0
    }
}

struct JasnaTaskItemStatus: Codable, Identifiable, Hashable {
    var id: String { "\(index)_\(inputPath)" }
    let index: Int
    let inputPath: String
    let outputPath: String?
    let remotePath: String?
    let fileSizeBytes: Int64
    let mediaDurationSec: Double
    let frameCount: Int64
    let fps: Double
    let videoWidth: Int
    let videoHeight: Int
    let bitrateBps: Int64
    let outputMedia: OutputMediaInfo?
    let stage: String
    let progress: Double
    let detail: String?
    let error: String?
    let startedAt: String?
    let finishedAt: String?

    var name: String {
        let trimmed = inputPath.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return "video_\(index + 1)" }
        return (trimmed as NSString).lastPathComponent
    }

    enum CodingKeys: String, CodingKey {
        case index
        case inputPath = "input_path"
        case outputPath = "output_path"
        case remotePath = "remote_path"
        case fileSizeBytes = "file_size_bytes"
        case mediaDurationSec = "media_duration_sec"
        case frameCount = "frame_count"
        case fps
        case videoWidth = "video_width"
        case videoHeight = "video_height"
        case bitrateBps = "bitrate_bps"
        case outputMedia = "output_media"
        case stage
        case progress
        case detail
        case error
        case startedAt = "started_at"
        case finishedAt = "finished_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        index = try c.decodeIfPresent(Int.self, forKey: .index) ?? 0
        inputPath = try c.decodeIfPresent(String.self, forKey: .inputPath) ?? ""
        outputPath = try c.decodeIfPresent(String.self, forKey: .outputPath)
        remotePath = try c.decodeIfPresent(String.self, forKey: .remotePath)
        fileSizeBytes = try c.decodeIfPresent(Int64.self, forKey: .fileSizeBytes) ?? 0
        mediaDurationSec = try c.decodeIfPresent(Double.self, forKey: .mediaDurationSec) ?? 0
        frameCount = try c.decodeIfPresent(Int64.self, forKey: .frameCount) ?? 0
        fps = try c.decodeIfPresent(Double.self, forKey: .fps) ?? 0
        videoWidth = try c.decodeIfPresent(Int.self, forKey: .videoWidth) ?? 0
        videoHeight = try c.decodeIfPresent(Int.self, forKey: .videoHeight) ?? 0
        bitrateBps = try c.decodeIfPresent(Int64.self, forKey: .bitrateBps) ?? 0
        outputMedia = try c.decodeIfPresent(OutputMediaInfo.self, forKey: .outputMedia)
        stage = try c.decodeIfPresent(String.self, forKey: .stage) ?? "pending"
        progress = try c.decodeIfPresent(Double.self, forKey: .progress) ?? 0
        detail = try c.decodeIfPresent(String.self, forKey: .detail)
        error = try c.decodeIfPresent(String.self, forKey: .error)
        startedAt = try c.decodeIfPresent(String.self, forKey: .startedAt)
        finishedAt = try c.decodeIfPresent(String.self, forKey: .finishedAt)
    }
}

struct JasnaTaskStatus: Codable, Identifiable, Hashable {
    let id: String
    let poolTaskId: String?
    let tabId: String
    let tmuxSession: String
    let session: String
    let mode: String
    let model: String
    let modelLabel: String
    let inputSource: String
    let videoURL: String?
    let inputRclonePath: String?
    let inputPath: String?
    let inputPaths: [String]?
    let inputDir: String?
    let fileSizeBytes: Int64
    let mediaDurationSec: Double
    let frameCount: Int64
    let fps: Double
    let videoWidth: Int
    let videoHeight: Int
    let bitrateBps: Int64
    let outputMedia: OutputMediaInfo?
    let outputPath: String?
    let outputDir: String?
    let outputPattern: String?
    let workDir: String?
    let gpuIndex: String?
    let autoUpload: Bool
    let uploadMode: String
    let uploadSuffix: String?
    let driveDest: String?
    let localCopyDir: String?
    let remotePath: String?
    let stage: String
    let lastStage: String?
    let stages: [JasnaStageStep]
    let progress: Double
    let progressText: String?
    let totalItems: Int
    let completedItems: Int
    let failedItems: Int
    let currentItemIndex: Int
    let currentItemName: String?
    let items: [JasnaTaskItemStatus]?
    let resumeCount: Int
    let resumable: Bool
    let hasResumeCache: Bool
    let queuedAt: String?
    let queuePosition: Int?
    let keyId: String?
    let keyName: String?
    let needsConfirm: Bool?
    let confirmPrompt: String?
    let tmuxAlive: Bool
    let localOnly: Bool?
    let createdAt: String?
    let startedAt: String?
    let updatedAt: String?
    let finishedAt: String?
    let durationSec: Double?
    let exitCode: Int
    let error: String?

    enum CodingKeys: String, CodingKey {
        case id
        case poolTaskId = "pool_task_id"
        case tabId = "tab_id"
        case tmuxSession = "tmux_session"
        case session
        case mode
        case model
        case modelLabel = "model_label"
        case inputSource = "input_source"
        case videoURL = "video_url"
        case inputRclonePath = "input_rclone_path"
        case inputPath = "input_path"
        case inputPaths = "input_paths"
        case inputDir = "input_dir"
        case fileSizeBytes = "file_size_bytes"
        case mediaDurationSec = "media_duration_sec"
        case frameCount = "frame_count"
        case fps
        case videoWidth = "video_width"
        case videoHeight = "video_height"
        case bitrateBps = "bitrate_bps"
        case outputMedia = "output_media"
        case outputPath = "output_path"
        case outputDir = "output_dir"
        case outputPattern = "output_pattern"
        case workDir = "work_dir"
        case gpuIndex = "gpu_index"
        case autoUpload = "auto_upload"
        case uploadMode = "upload_mode"
        case uploadSuffix = "upload_suffix"
        case driveDest = "drive_dest"
        case localCopyDir = "local_copy_dir"
        case remotePath = "remote_path"
        case stage
        case lastStage = "last_stage"
        case stages
        case progress
        case progressText = "progress_text"
        case totalItems = "total_items"
        case completedItems = "completed_items"
        case failedItems = "failed_items"
        case currentItemIndex = "current_item_index"
        case currentItemName = "current_item_name"
        case items
        case resumeCount = "resume_count"
        case resumable
        case hasResumeCache = "has_resume_cache"
        case queuedAt = "queued_at"
        case queuePosition = "queue_position"
        case keyId = "key_id"
        case keyName = "key_name"
        case needsConfirm = "needs_confirm"
        case confirmPrompt = "confirm_prompt"
        case tmuxAlive = "tmux_alive"
        case localOnly = "local_only"
        case createdAt = "created_at"
        case startedAt = "started_at"
        case updatedAt = "updated_at"
        case finishedAt = "finished_at"
        case durationSec = "duration_sec"
        case exitCode = "exit_code"
        case error
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        poolTaskId = try c.decodeIfPresent(String.self, forKey: .poolTaskId)
        tabId = try c.decodeIfPresent(String.self, forKey: .tabId) ?? ""
        tmuxSession = try c.decodeIfPresent(String.self, forKey: .tmuxSession) ?? ""
        session = try c.decodeIfPresent(String.self, forKey: .session) ?? ""
        mode = try c.decodeIfPresent(String.self, forKey: .mode) ?? "run"
        model = try c.decodeIfPresent(String.self, forKey: .model) ?? ""
        modelLabel = try c.decodeIfPresent(String.self, forKey: .modelLabel) ?? model
        inputSource = try c.decodeIfPresent(String.self, forKey: .inputSource) ?? "remote"
        videoURL = try c.decodeIfPresent(String.self, forKey: .videoURL)
        inputRclonePath = try c.decodeIfPresent(String.self, forKey: .inputRclonePath)
        inputPath = try c.decodeIfPresent(String.self, forKey: .inputPath)
        inputPaths = try c.decodeIfPresent([String].self, forKey: .inputPaths)
        inputDir = try c.decodeIfPresent(String.self, forKey: .inputDir)
        fileSizeBytes = try c.decodeIfPresent(Int64.self, forKey: .fileSizeBytes) ?? 0
        mediaDurationSec = try c.decodeIfPresent(Double.self, forKey: .mediaDurationSec) ?? 0
        frameCount = try c.decodeIfPresent(Int64.self, forKey: .frameCount) ?? 0
        fps = try c.decodeIfPresent(Double.self, forKey: .fps) ?? 0
        videoWidth = try c.decodeIfPresent(Int.self, forKey: .videoWidth) ?? 0
        videoHeight = try c.decodeIfPresent(Int.self, forKey: .videoHeight) ?? 0
        bitrateBps = try c.decodeIfPresent(Int64.self, forKey: .bitrateBps) ?? 0
        outputMedia = try c.decodeIfPresent(OutputMediaInfo.self, forKey: .outputMedia)
        outputPath = try c.decodeIfPresent(String.self, forKey: .outputPath)
        outputDir = try c.decodeIfPresent(String.self, forKey: .outputDir)
        outputPattern = try c.decodeIfPresent(String.self, forKey: .outputPattern)
        workDir = try c.decodeIfPresent(String.self, forKey: .workDir)
        gpuIndex = try c.decodeIfPresent(String.self, forKey: .gpuIndex)
        autoUpload = try c.decodeIfPresent(Bool.self, forKey: .autoUpload) ?? false
        uploadMode = try c.decodeIfPresent(String.self, forKey: .uploadMode) ?? "rclone"
        uploadSuffix = try c.decodeIfPresent(String.self, forKey: .uploadSuffix)
        driveDest = try c.decodeIfPresent(String.self, forKey: .driveDest)
        localCopyDir = try c.decodeIfPresent(String.self, forKey: .localCopyDir)
        remotePath = try c.decodeIfPresent(String.self, forKey: .remotePath)
        stage = try c.decodeIfPresent(String.self, forKey: .stage) ?? "queued"
        lastStage = try c.decodeIfPresent(String.self, forKey: .lastStage)
        stages = try c.decodeIfPresent([JasnaStageStep].self, forKey: .stages) ?? []
        progress = try c.decodeIfPresent(Double.self, forKey: .progress) ?? 0
        progressText = try c.decodeIfPresent(String.self, forKey: .progressText)
        totalItems = try c.decodeIfPresent(Int.self, forKey: .totalItems) ?? 0
        completedItems = try c.decodeIfPresent(Int.self, forKey: .completedItems) ?? 0
        failedItems = try c.decodeIfPresent(Int.self, forKey: .failedItems) ?? 0
        currentItemIndex = try c.decodeIfPresent(Int.self, forKey: .currentItemIndex) ?? 0
        currentItemName = try c.decodeIfPresent(String.self, forKey: .currentItemName)
        items = try c.decodeIfPresent([JasnaTaskItemStatus].self, forKey: .items)
        resumeCount = try c.decodeIfPresent(Int.self, forKey: .resumeCount) ?? 0
        resumable = try c.decodeIfPresent(Bool.self, forKey: .resumable) ?? false
        hasResumeCache = try c.decodeIfPresent(Bool.self, forKey: .hasResumeCache) ?? false
        queuedAt = try c.decodeIfPresent(String.self, forKey: .queuedAt)
        queuePosition = try c.decodeIfPresent(Int.self, forKey: .queuePosition)
        keyId = try c.decodeIfPresent(String.self, forKey: .keyId)
        keyName = try c.decodeIfPresent(String.self, forKey: .keyName)
        needsConfirm = try c.decodeIfPresent(Bool.self, forKey: .needsConfirm)
        confirmPrompt = try c.decodeIfPresent(String.self, forKey: .confirmPrompt)
        tmuxAlive = try c.decodeIfPresent(Bool.self, forKey: .tmuxAlive) ?? false
        localOnly = try c.decodeIfPresent(Bool.self, forKey: .localOnly)
        createdAt = try c.decodeIfPresent(String.self, forKey: .createdAt)
        startedAt = try c.decodeIfPresent(String.self, forKey: .startedAt)
        updatedAt = try c.decodeIfPresent(String.self, forKey: .updatedAt)
        finishedAt = try c.decodeIfPresent(String.self, forKey: .finishedAt)
        durationSec = try c.decodeIfPresent(Double.self, forKey: .durationSec)
        exitCode = try c.decodeIfPresent(Int.self, forKey: .exitCode) ?? 0
        error = try c.decodeIfPresent(String.self, forKey: .error)
    }

    var isWaiting: Bool {
        stage == "waiting"
    }

    var isActive: Bool {
        stage == "queued" || stage == "downloading" || stage == "downloading_weights" || stage == "activating" || stage == "scanning" || stage == "encoding" || stage == "denoising" || stage == "processing" || stage == "upscaling" || stage == "exporting" || stage == "uploading" || stage == "retrying"
    }

    var isFinished: Bool {
        !isActive && !isWaiting
    }

    var sortTimestamp: String {
        finishedAt ?? updatedAt ?? startedAt ?? createdAt ?? ""
    }

    var isBatch: Bool {
        inputSource == "batch" || inputSource == "dir" || totalItems > 1
    }

    var canResume: Bool {
        if localOnly == true || tmuxAlive || isActive || isWaiting {
            return false
        }
        if resumable { return true }
        return stage == "failed" || stage == "cancelled"
    }
}

struct JasnaTmuxSession: Codable, Identifiable, Hashable {
    var id: String { name }
    let name: String
    let tabId: String
    let command: String
    let isJasna: Bool
    let lastLines: String?

    enum CodingKeys: String, CodingKey {
        case name
        case tabId = "tab_id"
        case command
        case isJasna = "is_jasna"
        case lastLines = "last_lines"
    }
}

struct JasnaOverview: Codable, Equatable {
    let session: String
    let gpu: JasnaGPUStatus?
    let gpus: [JasnaGPUStatus]?
    var env: JasnaEnvStatus
    let deploy: JasnaDeployStatus?
    let activeTask: JasnaTaskStatus?
    let activeTaskCount: Int?
    let waitingTaskCount: Int?
    let maxConcurrent: Int?
    let tasks: [JasnaTaskStatus]
    let tmuxSessions: [JasnaTmuxSession]
    let sshTunnelActive: Bool
    let sshChannels: Int
    let licenseSet: Bool
    let rcloneSet: Bool
    let collectedAt: String

    enum CodingKeys: String, CodingKey {
        case session
        case gpu
        case gpus
        case env
        case deploy
        case activeTask = "active_task"
        case activeTaskCount = "active_task_count"
        case waitingTaskCount = "waiting_task_count"
        case maxConcurrent = "max_concurrent"
        case tasks
        case tmuxSessions = "tmux_sessions"
        case sshTunnelActive = "ssh_tunnel_active"
        case sshChannels = "ssh_channels"
        case licenseSet = "license_set"
        case rcloneSet = "rclone_set"
        case collectedAt = "collected_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        session = try c.decodeIfPresent(String.self, forKey: .session) ?? ""
        gpu = try c.decodeIfPresent(JasnaGPUStatus.self, forKey: .gpu)
        gpus = try c.decodeIfPresent([JasnaGPUStatus].self, forKey: .gpus)
        env = try c.decode(JasnaEnvStatus.self, forKey: .env)
        deploy = try c.decodeIfPresent(JasnaDeployStatus.self, forKey: .deploy)
        activeTask = try c.decodeIfPresent(JasnaTaskStatus.self, forKey: .activeTask)
        activeTaskCount = try c.decodeIfPresent(Int.self, forKey: .activeTaskCount)
        waitingTaskCount = try c.decodeIfPresent(Int.self, forKey: .waitingTaskCount)
        maxConcurrent = try c.decodeIfPresent(Int.self, forKey: .maxConcurrent)
        tasks = try c.decodeIfPresent([JasnaTaskStatus].self, forKey: .tasks) ?? []
        tmuxSessions = try c.decodeIfPresent([JasnaTmuxSession].self, forKey: .tmuxSessions) ?? []
        sshTunnelActive = try c.decodeIfPresent(Bool.self, forKey: .sshTunnelActive) ?? false
        sshChannels = try c.decodeIfPresent(Int.self, forKey: .sshChannels) ?? 0
        licenseSet = try c.decodeIfPresent(Bool.self, forKey: .licenseSet) ?? false
        rcloneSet = try c.decodeIfPresent(Bool.self, forKey: .rcloneSet) ?? false
        collectedAt = try c.decodeIfPresent(String.self, forKey: .collectedAt) ?? ""
    }

    var gpuList: [JasnaGPUStatus] {
        if let gpus = gpus, !gpus.isEmpty {
            return gpus
        }
        if let gpu = gpu {
            return [gpu]
        }
        return []
    }

    func hasSameContent(as other: JasnaOverview) -> Bool {
        session == other.session &&
            gpu == other.gpu &&
            gpus == other.gpus &&
            env == other.env &&
            deploy == other.deploy &&
            activeTask == other.activeTask &&
            activeTaskCount == other.activeTaskCount &&
            waitingTaskCount == other.waitingTaskCount &&
            maxConcurrent == other.maxConcurrent &&
            tasks == other.tasks &&
            tmuxSessions == other.tmuxSessions &&
            sshTunnelActive == other.sshTunnelActive &&
            sshChannels == other.sshChannels &&
            licenseSet == other.licenseSet &&
            rcloneSet == other.rcloneSet
    }
}

struct JasnaTaskLogs: Codable, Equatable {
    let taskId: String
    let tmuxAlive: Bool
    let stage: String?
    let progress: Double
    let progressText: String?
    let needsConfirm: Bool?
    let confirmPrompt: String?
    let logText: String
    let paneText: String?

    enum CodingKeys: String, CodingKey {
        case taskId = "task_id"
        case tmuxAlive = "tmux_alive"
        case stage
        case progress
        case progressText = "progress_text"
        case needsConfirm = "needs_confirm"
        case confirmPrompt = "confirm_prompt"
        case logText = "log_text"
        case paneText = "pane_text"
    }
}

struct JasnaModelOption: Identifiable, Hashable {
    var id: String { value }
    let value: String
    let label: String
    let desc: String

    static let all: [JasnaModelOption] = [
        JasnaModelOption(value: "ltx-undistilled", label: "LTX Top Quality (ltx-undistilled)", desc: "最高画质未蒸馏模型，约 5x 标准耗时，推荐 G4 / L4"),
        JasnaModelOption(value: "ltx-8step", label: "LTX High Quality (ltx-8step)", desc: "高画质 8 步推理，约 2.5x 标准耗时"),
        JasnaModelOption(value: "ltx-4step", label: "LTX Good Quality (ltx-4step)", desc: "良好画质 4 步推理，约 1.5x 标准耗时"),
        JasnaModelOption(value: "ltx", label: "LTX Standard Quality (ltx)", desc: "官方默认推荐平衡档位"),
        JasnaModelOption(value: "ltx-basic", label: "LTX Basic Quality (ltx-basic)", desc: "基础画质快速模式，约 1.7x 提速"),
        JasnaModelOption(value: "basicvsrpp", label: "BasicVSR++ (basicvsrpp)", desc: "开源快速修复模型，无需 LTX 在线激活")
    ]
}

struct JasnaQuickCQOption: Identifiable, Hashable {
    var id: Int { value }
    let value: Int
    let tag: String
}

struct JasnaCodecOption: Identifiable, Hashable {
    var id: String { value }
    let value: String
    let label: String
    let shortLabel: String
    let desc: String
    let maxCq: Int
    let recommendedRange: String
    let quickCqs: [JasnaQuickCQOption]

    static let all: [JasnaCodecOption] = [
        JasnaCodecOption(
            value: "hevc",
            label: "HEVC / H.265 (推荐)",
            shortLabel: "HEVC",
            desc: "体积小画质高，T4 / L4 / G4 均支持 NVENC 硬件编码",
            maxCq: 51,
            recommendedRange: "18–22",
            quickCqs: [
                JasnaQuickCQOption(value: 18, tag: "精修"),
                JasnaQuickCQOption(value: 20, tag: "推荐"),
                JasnaQuickCQOption(value: 22, tag: "均衡")
            ]
        ),
        JasnaCodecOption(
            value: "h264",
            label: "H.264 / AVC (高兼容)",
            shortLabel: "H.264",
            desc: "老设备与网页播放器兼容性最佳，同画质下文件体积比 HEVC 大约 30–50%",
            maxCq: 51,
            recommendedRange: "18–21",
            quickCqs: [
                JasnaQuickCQOption(value: 18, tag: "精修"),
                JasnaQuickCQOption(value: 20, tag: "推荐"),
                JasnaQuickCQOption(value: 22, tag: "省体积")
            ]
        ),
        JasnaCodecOption(
            value: "av1",
            label: "AV1 (Ada / Blackwell)",
            shortLabel: "AV1",
            desc: "压缩率最高，但仅 L4 / G4 / RTX 40·50 支持硬件编码（T4 不支持）",
            maxCq: 63,
            recommendedRange: "24–30",
            quickCqs: [
                JasnaQuickCQOption(value: 24, tag: "精修"),
                JasnaQuickCQOption(value: 27, tag: "推荐"),
                JasnaQuickCQOption(value: 30, tag: "省体积")
            ]
        )
    ]

    static func option(for codec: String) -> JasnaCodecOption {
        all.first(where: { $0.value == codec.lowercased() }) ?? all[0]
    }
}

struct JasnaLTXOverlapOption: Identifiable, Hashable {
    var id: Int { value }
    let value: Int
    let label: String
    let desc: String

    static let all: [JasnaLTXOverlapOption] = [
        JasnaLTXOverlapOption(value: 17, label: "17 帧（默认 · 最快）", desc: "官方默认，速度快，适合大多数镜头与静止码段"),
        JasnaLTXOverlapOption(value: 25, label: "25 帧（轻度增强）", desc: "轻微增加片段过渡帧，适合动作稍快镜头"),
        JasnaLTXOverlapOption(value: 33, label: "33 帧（防闪烁推荐）", desc: "提升时间连贯性，减少快切/抖动处边界闪烁，耗时略增"),
        JasnaLTXOverlapOption(value: 41, label: "41 帧（高连贯）", desc: "进一步减少高速运动闪烁，推理耗时明显增加"),
        JasnaLTXOverlapOption(value: 49, label: "49 帧（最高重叠）", desc: "最高时间平滑度，耗时显著增加，仅剧烈运动长镜头建议")
    ]

    static func option(for value: Int) -> JasnaLTXOverlapOption {
        all.first(where: { $0.value == value }) ?? all[0]
    }
}

struct JasnaLTXVAEOption: Identifiable, Hashable {
    var id: String { value }
    let value: String
    let label: String
    let desc: String

    static let all: [JasnaLTXVAEOption] = [
        JasnaLTXVAEOption(value: "auto", label: "auto（按模型自动）", desc: "ltx-basic 自动设为 Enc=half / Dec=max；其余 LTX 默认 Enc=full / Dec=full"),
        JasnaLTXVAEOption(value: "full", label: "full（最高锐度 · 最慢）", desc: "保留最完整纹理与高频锐度，但编解码耗时最长"),
        JasnaLTXVAEOption(value: "half", label: "half（速度画质均衡）", desc: "比 full 明显提速，通常仅带来极轻微细节差异"),
        JasnaLTXVAEOption(value: "max", label: "max（最快速度 · 略柔和）", desc: "注意：max 表示极速/激进模式而非最高画质，画面纹理会略柔和")
    ]
}

struct JasnaUpscaleOption: Identifiable, Hashable {
    var id: String { value }
    let value: String
    let label: String
    let desc: String

    static let all: [JasnaUpscaleOption] = [
        JasnaUpscaleOption(value: "none", label: "不超分 (none · 原分辨率)", desc: "仅修复原分辨率内容；原片已为 1080p+ 且清晰时建议保持不超分"),
        JasnaUpscaleOption(value: "span", label: "SPAN (span · 快速轻量)", desc: "速度最快，NVIDIA / AMD 通用，适合老片轻度拉高至 1080p/1440p"),
        JasnaUpscaleOption(value: "realplksr", label: "RealPLKSR (realplksr · 精细纹理)", desc: "细节还原与去压缩噪点最强但耗时显著更高，建议搭配 L4/G4 与低 CQ"),
        JasnaUpscaleOption(value: "rtx-super-res", label: "RTX Super Res (硬件加速)", desc: "调用 NVIDIA RTX 视频超分硬件加速极快，仅限 RTX 显卡且需较新驱动（Linux ≥ 580 / Win ≥ 610）")
    ]

    static func option(for value: String) -> JasnaUpscaleOption {
        all.first(where: { $0.value == value }) ?? all[0]
    }
}

struct JasnaUpscaleHeightOption: Identifiable, Hashable {
    var id: Int { value }
    let value: Int
    let label: String
    let desc: String

    static let all: [JasnaUpscaleHeightOption] = [
        JasnaUpscaleHeightOption(value: 1080, label: "1080p（FHD · 性价比首选）", desc: "适合 480p–720p 标清老片提升至主流全高清"),
        JasnaUpscaleHeightOption(value: 1440, label: "1440p（2K · 清晰均衡）", desc: "适合 720p–1080p 片源适度增强观感，体积增幅可控"),
        JasnaUpscaleHeightOption(value: 2160, label: "2160p（4K · 高耗时高体积）", desc: "超分耗时与输出体积大幅上升，建议配合较低 CQ（18–20）与高配显卡")
    ]

    static func option(for value: Int) -> JasnaUpscaleHeightOption {
        all.first(where: { $0.value == value }) ?? all[0]
    }
}

struct JasnaEncoderSettingsPreset: Identifiable, Hashable {
    var id: String { label }
    let label: String
    let value: String
    let hint: String

    static let all: [JasnaEncoderSettingsPreset] = [
        JasnaEncoderSettingsPreset(label: "默认留空", value: "", hint: "交由 Jasna 默认参数"),
        JasnaEncoderSettingsPreset(label: "p4 快速", value: "preset=p4", hint: "NVENC 较快导出"),
        JasnaEncoderSettingsPreset(label: "p5 均衡", value: "preset=p5", hint: "NVENC 速度/压缩均衡"),
        JasnaEncoderSettingsPreset(label: "p6 高质量", value: "preset=p6", hint: "NVENC 高质量导出（推荐）"),
        JasnaEncoderSettingsPreset(label: "p7 极限", value: "preset=p7", hint: "NVENC 最高压缩效率，导出较慢")
    ]
}

struct JasnaAdvancedParamValues: Equatable {
    let codec: String
    let cq: Int
    let ltxOverlap: Int
    let ltxVaeEncoder: String
    let ltxVaeDecoder: String
    let ltxFast: Bool
    let ltxLargeCanvas: Bool
    let upscale: String
    let upscaleHeight: Int
    let encoderSettings: String
}

struct JasnaAdvancedCompanionPreset: Identifiable, Equatable {
    let id: String
    let name: String
    let badge: String
    let summary: String
    let companionHint: String
    let params: JasnaAdvancedParamValues

    static let all: [JasnaAdvancedCompanionPreset] = [
        JasnaAdvancedCompanionPreset(
            id: "balanced",
            name: "日常均衡（默认推荐）",
            badge: "通用",
            summary: "HEVC · CQ 20 · Ovlp 17 · VAE auto · 不超分",
            companionHint: "配套建议：模型 ltx / ltx-4step · 显卡 T4 / L4 / G4",
            params: JasnaAdvancedParamValues(
                codec: "hevc",
                cq: 20,
                ltxOverlap: 17,
                ltxVaeEncoder: "auto",
                ltxVaeDecoder: "auto",
                ltxFast: false,
                ltxLargeCanvas: false,
                upscale: "none",
                upscaleHeight: 1080,
                encoderSettings: ""
            )
        ),
        JasnaAdvancedCompanionPreset(
            id: "cinema",
            name: "极致画质（特写 / 大码）",
            badge: "高画质",
            summary: "HEVC · CQ 18 · Ovlp 33 · VAE full · Large Canvas · p6",
            companionHint: "配套建议：模型 ltx-undistilled / ltx-8step · 显卡 L4 (24GB) / G4 (96GB)",
            params: JasnaAdvancedParamValues(
                codec: "hevc",
                cq: 18,
                ltxOverlap: 33,
                ltxVaeEncoder: "full",
                ltxVaeDecoder: "full",
                ltxFast: false,
                ltxLargeCanvas: true,
                upscale: "none",
                upscaleHeight: 1080,
                encoderSettings: "preset=p6"
            )
        ),
        JasnaAdvancedCompanionPreset(
            id: "blackwell_fast",
            name: "G4 / RTX 50 极速",
            badge: "Blackwell",
            summary: "HEVC · CQ 19 · Ovlp 17 · VAE auto · --ltx-fast · p5",
            companionHint: "配套建议：模型 ltx-undistilled / ltx-8step · 仅限 Blackwell（G4 / RTX 50）",
            params: JasnaAdvancedParamValues(
                codec: "hevc",
                cq: 19,
                ltxOverlap: 17,
                ltxVaeEncoder: "auto",
                ltxVaeDecoder: "auto",
                ltxFast: true,
                ltxLargeCanvas: false,
                upscale: "none",
                upscaleHeight: 1080,
                encoderSettings: "preset=p5"
            )
        ),
        JasnaAdvancedCompanionPreset(
            id: "upscale_1080",
            name: "老片超分 1080p",
            badge: "超分",
            summary: "HEVC · CQ 19 · Ovlp 25 · VAE auto · span 1080p · p5",
            companionHint: "配套建议：模型 ltx / ltx-8step · 适合 480p–720p 片源 · 显卡 L4 / G4",
            params: JasnaAdvancedParamValues(
                codec: "hevc",
                cq: 19,
                ltxOverlap: 25,
                ltxVaeEncoder: "auto",
                ltxVaeDecoder: "auto",
                ltxFast: false,
                ltxLargeCanvas: false,
                upscale: "span",
                upscaleHeight: 1080,
                encoderSettings: "preset=p5"
            )
        ),
        JasnaAdvancedCompanionPreset(
            id: "upscale_4k_pro",
            name: "精修 + 4K 超分",
            badge: "4K",
            summary: "HEVC · CQ 18 · Ovlp 33 · VAE full · Large · realplksr 4K · p6",
            companionHint: "配套建议：模型 ltx-undistilled · 推荐 G4 / 高配卡（耗时较长）",
            params: JasnaAdvancedParamValues(
                codec: "hevc",
                cq: 18,
                ltxOverlap: 33,
                ltxVaeEncoder: "full",
                ltxVaeDecoder: "full",
                ltxFast: false,
                ltxLargeCanvas: true,
                upscale: "realplksr",
                upscaleHeight: 2160,
                encoderSettings: "preset=p6"
            )
        ),
        JasnaAdvancedCompanionPreset(
            id: "fast_batch",
            name: "省时批量（T4 推荐）",
            badge: "省时",
            summary: "HEVC · CQ 22 · Ovlp 17 · VAE half · 不超分 · p4",
            companionHint: "配套建议：模型 ltx / ltx-basic · 适合 T4 省时长队列批量处理",
            params: JasnaAdvancedParamValues(
                codec: "hevc",
                cq: 22,
                ltxOverlap: 17,
                ltxVaeEncoder: "half",
                ltxVaeDecoder: "half",
                ltxFast: false,
                ltxLargeCanvas: false,
                upscale: "none",
                upscaleHeight: 1080,
                encoderSettings: "preset=p4"
            )
        )
    ]
}

struct JasnaAdvancedParamTip: Identifiable, Equatable {
    enum Level: Equatable {
        case warning
        case info
    }

    let id: String
    let level: Level
    let text: String
}

struct JasnaCQGuidance: Equatable {
    enum Status: Equatable {
        case optimal
        case highBitrate
        case lowQuality
    }

    let recommendedRange: String
    let status: Status
    let text: String
}

enum JasnaAdvancedParamAdvisor {
    static func validateEncoderSettings(_ raw: String) -> String? {
        let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if s.isEmpty { return nil }
        if s.count > 128 {
            return "自定义编码参数长度不能超过 128 个字符"
        }
        if s.rangeOfCharacter(from: .whitespacesAndNewlines) != nil {
            return "不能包含空格，多个参数请使用英文逗号分隔（如 preset=p6,rc-lookahead=32）"
        }
        guard s.range(of: "^[A-Za-z0-9_=.,:-]{0,128}$", options: .regularExpression) != nil else {
            return "仅支持字母、数字及 _ = . , : - 字符（例如 preset=p5）"
        }
        return nil
    }

    static func cqGuidance(codec: String, cq: Int) -> JasnaCQGuidance {
        let norm = codec.lowercased()
        if norm == "av1" {
            if cq < 22 {
                return JasnaCQGuidance(recommendedRange: "24–30", status: .highBitrate, text: "AV1 推荐 CQ 24–30；当前偏低，体积显著增大但肉眼提升有限")
            }
            if cq > 34 {
                return JasnaCQGuidance(recommendedRange: "24–30", status: .lowQuality, text: "AV1 推荐 CQ 24–30；当前偏高，暗部与细节可能出现涂抹/块效应")
            }
            return JasnaCQGuidance(recommendedRange: "24–30", status: .optimal, text: "数值越小画质越好体积越大；AV1 常用甜点区间 24–30（27 为默认均衡）")
        }
        if norm == "h264" {
            if cq < 16 {
                return JasnaCQGuidance(recommendedRange: "18–21", status: .highBitrate, text: "H.264 推荐 CQ 18–21；当前偏低，输出文件会明显偏大")
            }
            if cq > 25 {
                return JasnaCQGuidance(recommendedRange: "18–21", status: .lowQuality, text: "H.264 推荐 CQ 18–21；当前偏高，可能损失修复后的精细纹理")
            }
            return JasnaCQGuidance(recommendedRange: "18–21", status: .optimal, text: "数值越小画质越好体积越大；H.264 推荐 18–21（20 为默认均衡）")
        }
        if cq < 16 {
            return JasnaCQGuidance(recommendedRange: "18–22", status: .highBitrate, text: "HEVC 推荐 CQ 18–22；当前偏低，体积显著增大且收益递减")
        }
        if cq > 26 {
            return JasnaCQGuidance(recommendedRange: "18–22", status: .lowQuality, text: "HEVC 推荐 CQ 18–22；当前偏高，可能产生压缩模糊或色带")
        }
        return JasnaCQGuidance(recommendedRange: "18–22", status: .optimal, text: "数值越小画质越好体积越大；HEVC 推荐 18–22（18 精修 / 20 均衡）")
    }

    static func autoVaeResolutionText(model: String) -> String {
        let m = model.lowercased()
        if !m.hasPrefix("ltx") {
            return "仅 LTX 系列模型使用 VAE 编解码精度设置"
        }
        if m == "ltx-basic" {
            return "当前模型为 ltx-basic：auto 将自动解析为 Encoder=half、Decoder=max"
        }
        return "当前模型 (\(model))：auto 将自动解析为 Encoder=full、Decoder=full"
    }

    static func companionTips(model: String, params: JasnaAdvancedParamValues) -> [JasnaAdvancedParamTip] {
        var tips: [JasnaAdvancedParamTip] = []
        let isLtx = model.lowercased().hasPrefix("ltx")

        if !isLtx {
            tips.append(JasnaAdvancedParamTip(
                id: "non_ltx",
                level: .info,
                text: "当前选择 BasicVSR++，所有 LTX 专属参数（Overlap / VAE / --fast / --large-canvas）均不会传递给 Jasna。"
            ))
        } else {
            if params.ltxFast {
                tips.append(JasnaAdvancedParamTip(
                    id: "ltx_fast",
                    level: .warning,
                    text: "已开启 --ltx-fast（NVFP4）：仅支持 RTX 50 / Blackwell 架构显卡（如 Colab G4），在 T4 / L4 / RTX 40 上运行会报错失败。"
                ))
            }
            if params.ltxLargeCanvas {
                tips.append(JasnaAdvancedParamTip(
                    id: "ltx_large_canvas",
                    level: .info,
                    text: "已开启 --ltx-large-canvas：需约 ≥ 9 GB 空闲显存（推荐 L4 24GB / G4 96GB），耗时约增至 2–3×；显存不足的片段会自动回退标准画布。"
                ))
            }
            if params.ltxVaeEncoder == "max" || params.ltxVaeDecoder == "max" {
                tips.append(JasnaAdvancedParamTip(
                    id: "vae_max",
                    level: .info,
                    text: "提示：VAE 中的 max 代表「最快速度模式」（略柔和），而非最高画质；追求最高锐度请选 full 或 auto。"
                ))
            }
            if params.ltxOverlap >= 41 {
                tips.append(JasnaAdvancedParamTip(
                    id: "high_overlap",
                    level: .info,
                    text: "Overlap 设为 \(params.ltxOverlap) 帧会明显增加推理耗时；常规片源通常 17 或 33 帧即可。"
                ))
            }
        }

        if params.codec.lowercased() == "av1" {
            tips.append(JasnaAdvancedParamTip(
                id: "codec_av1",
                level: .warning,
                text: "AV1 硬件编码需要 Ada / Blackwell 显卡（L4 / G4 / RTX 40·50），T4 节点不支持 AV1 NVENC。"
            ))
        }

        if params.upscale == "rtx-super-res" {
            tips.append(JasnaAdvancedParamTip(
                id: "rtx_super_res",
                level: .warning,
                text: "rtx-super-res 仅支持 NVIDIA RTX 显卡且依赖较新驱动（Linux ≥ 580 / Windows ≥ 610），若节点驱动过旧请改用 span 或 realplksr。"
            ))
        } else if params.upscale == "realplksr" && params.upscaleHeight >= 2160 {
            tips.append(JasnaAdvancedParamTip(
                id: "realplksr_4k",
                level: .info,
                text: "realplksr + 2160p 4K 超分耗时与文件体积均大幅上升，建议配合较低 CQ（18–20）并优先调度到 L4 / G4 节点。"
            ))
        }

        return tips
    }

    static func compactSummary(model: String, params: JasnaAdvancedParamValues) -> String {
        let codecUpper = (params.codec.isEmpty ? "hevc" : params.codec).uppercased()
        let isLtx = model.isEmpty || model.lowercased().hasPrefix("ltx")
        var parts = ["\(codecUpper) CQ\(params.cq)"]
        if isLtx {
            parts.append("Ovlp \(params.ltxOverlap)")
            let enc = params.ltxVaeEncoder.isEmpty ? "auto" : params.ltxVaeEncoder
            let dec = params.ltxVaeDecoder.isEmpty ? "auto" : params.ltxVaeDecoder
            parts.append(enc == dec ? "VAE \(enc)" : "VAE \(enc)/\(dec)")
            if params.ltxFast { parts.append("fast") }
            if params.ltxLargeCanvas { parts.append("large-canvas") }
        }
        if !params.upscale.isEmpty && params.upscale != "none" {
            parts.append("\(params.upscale) \(params.upscaleHeight)p")
        } else {
            parts.append("不超分")
        }
        let trimmedEnc = params.encoderSettings.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedEnc.isEmpty {
            parts.append(trimmedEnc)
        }
        return parts.joined(separator: " · ")
    }
}

enum JasnaHelpers {
    static func formatFileSize(_ bytes: Int64) -> String {
        guard bytes > 0 else { return "" }
        let units = ["B", "KB", "MB", "GB", "TB"]
        var val = Double(bytes)
        var u = 0
        while val >= 1024 && u < units.count - 1 {
            val /= 1024
            u += 1
        }
        let decimals = u == 0 ? 0 : (u >= 3 ? 2 : 1)
        return String(format: "%.\(decimals)f \(units[u])", val)
    }

    static func formatMediaDuration(_ sec: Double) -> String {
        guard sec.isFinite, sec > 0 else { return "" }
        let total = max(1, Int(sec.rounded()))
        let h = total / 3600
        let m = (total % 3600) / 60
        let s = total % 60
        if h > 0 {
            return String(format: "%02d:%02d:%02d", h, m, s)
        }
        return String(format: "%02d:%02d", m, s)
    }

    static func formatFrameCount(_ frames: Int64) -> String {
        guard frames > 0 else { return "" }
        let nf = NumberFormatter()
        nf.numberStyle = .decimal
        nf.locale = Locale(identifier: "en_US_POSIX")
        let formatted = nf.string(from: NSNumber(value: frames)) ?? "\(frames)"
        return "\(formatted) 帧"
    }

    static func formatFPS(_ fps: Double) -> String {
        guard fps.isFinite, fps > 0 else { return "" }
        let rounded = (fps * 100).rounded() / 100
        if rounded.truncatingRemainder(dividingBy: 1) == 0 {
            return "\(Int(rounded)) fps"
        }
        var txt = String(format: "%.2f", rounded)
        while txt.hasSuffix("0") {
            txt.removeLast()
        }
        if txt.hasSuffix(".") {
            txt.removeLast()
        }
        return "\(txt) fps"
    }

    static func formatResolution(width: Int, height: Int) -> String {
        guard width > 0, height > 0 else { return "" }
        return "\(width)×\(height)"
    }

    static func formatBitrate(_ bps: Int64) -> String {
        guard bps > 0 else { return "" }
        if bps >= 1_000_000 {
            let mbps = Double(bps) / 1_000_000.0
            var txt = String(format: mbps >= 10 ? "%.1f" : "%.2f", mbps)
            while txt.hasSuffix("0") {
                txt.removeLast()
            }
            if txt.hasSuffix(".") {
                txt.removeLast()
            }
            return "\(txt) Mbps"
        }
        if bps >= 1_000 {
            return "\(Int((Double(bps) / 1000.0).rounded())) kbps"
        }
        return "\(bps) bps"
    }

    static func formatMediaSummary(
        sizeBytes: Int64,
        durationSec: Double,
        frameCount: Int64,
        fps: Double,
        videoWidth: Int = 0,
        videoHeight: Int = 0,
        bitrateBps: Int64 = 0
    ) -> String {
        var parts: [String] = []
        let sz = formatFileSize(sizeBytes)
        if !sz.isEmpty { parts.append(sz) }
        let dur = formatMediaDuration(durationSec)
        if !dur.isEmpty { parts.append(dur) }
        let fc = formatFrameCount(frameCount)
        if !fc.isEmpty { parts.append(fc) }
        let f = formatFPS(fps)
        if !f.isEmpty { parts.append(f) }
        let res = formatResolution(width: videoWidth, height: videoHeight)
        if !res.isEmpty { parts.append(res) }
        let br = formatBitrate(bitrateBps)
        if !br.isEmpty { parts.append(br) }
        return parts.joined(separator: " · ")
    }

    static func formatOutputMediaSummary(_ om: OutputMediaInfo) -> String {
        formatMediaSummary(
            sizeBytes: om.fileSizeBytes,
            durationSec: om.mediaDurationSec,
            frameCount: om.frameCount,
            fps: om.fps,
            videoWidth: om.videoWidth,
            videoHeight: om.videoHeight,
            bitrateBps: om.bitrateBps
        )
    }

    static func aggregateMediaSnapshots(
        _ snapshots: [OutputMediaInfo],
        fallbackSize: Int64 = 0,
        fallbackDuration: Double = 0,
        fallbackFrames: Int64 = 0,
        fallbackFPS: Double = 0,
        fallbackWidth: Int = 0,
        fallbackHeight: Int = 0,
        fallbackBitrate: Int64 = 0
    ) -> OutputMediaInfo {
        var sumSize: Int64 = 0
        var sumDur: Double = 0
        var sumFrames: Int64 = 0
        var commonFPS: Double = 0
        var fpsUniform = true
        var commonW = 0
        var commonH = 0
        var resUniform = true
        var brWeightedSum = 0.0
        var brDurWeight = 0.0
        var brSimpleSum: Int64 = 0
        var brCount: Int64 = 0

        for it in snapshots {
            if it.fileSizeBytes > 0 { sumSize += it.fileSizeBytes }
            if it.mediaDurationSec > 0 { sumDur += it.mediaDurationSec }
            if it.frameCount > 0 { sumFrames += it.frameCount }
            if it.fps > 0 {
                if commonFPS == 0 { commonFPS = it.fps }
                else if abs(it.fps - commonFPS) > 0.01 { fpsUniform = false }
            }
            if it.videoWidth > 0 && it.videoHeight > 0 {
                if commonW == 0 {
                    commonW = it.videoWidth
                    commonH = it.videoHeight
                } else if it.videoWidth != commonW || it.videoHeight != commonH {
                    resUniform = false
                }
            }
            if it.bitrateBps > 0 {
                if it.mediaDurationSec > 0 {
                    brWeightedSum += Double(it.bitrateBps) * it.mediaDurationSec
                    brDurWeight += it.mediaDurationSec
                }
                brSimpleSum += it.bitrateBps
                brCount += 1
            }
        }

        let size = sumSize > 0 ? sumSize : fallbackSize
        let dur = sumDur > 0 ? sumDur : fallbackDuration
        let frames = sumFrames > 0 ? sumFrames : fallbackFrames
        let fpsVal = !snapshots.isEmpty ? (fpsUniform ? commonFPS : 0) : fallbackFPS
        let finalFPS = fpsVal > 0 ? fpsVal : (snapshots.isEmpty ? fallbackFPS : 0)
        let w = (!snapshots.isEmpty ? (resUniform ? commonW : 0) : 0)
        let h = (!snapshots.isEmpty ? (resUniform ? commonH : 0) : 0)
        let finalW = (w > 0 && h > 0) ? w : (snapshots.isEmpty && fallbackWidth > 0 && fallbackHeight > 0 ? fallbackWidth : 0)
        let finalH = (w > 0 && h > 0) ? h : (snapshots.isEmpty && fallbackWidth > 0 && fallbackHeight > 0 ? fallbackHeight : 0)

        var br: Int64 = 0
        if brDurWeight > 0 {
            br = Int64((brWeightedSum / brDurWeight).rounded())
        } else if brCount > 0 {
            br = brSimpleSum / brCount
        } else if fallbackBitrate > 0 {
            br = fallbackBitrate
        } else if size > 0 && dur > 0 {
            br = Int64(((Double(size) * 8.0) / dur).rounded())
        }

        return OutputMediaInfo(
            fileSizeBytes: size,
            mediaDurationSec: dur,
            frameCount: frames,
            fps: finalFPS,
            videoWidth: finalW,
            videoHeight: finalH,
            bitrateBps: br
        )
    }

    static func resolveOutputMediaSummary(items: [JasnaTaskItemStatus], fallback: OutputMediaInfo?) -> OutputMediaInfo? {
        let outItems = items.compactMap { $0.outputMedia }.filter { $0.hasData }
        if !outItems.isEmpty {
            let agg = aggregateMediaSnapshots(
                outItems,
                fallbackSize: fallback?.fileSizeBytes ?? 0,
                fallbackDuration: fallback?.mediaDurationSec ?? 0,
                fallbackFrames: fallback?.frameCount ?? 0,
                fallbackFPS: fallback?.fps ?? 0,
                fallbackWidth: fallback?.videoWidth ?? 0,
                fallbackHeight: fallback?.videoHeight ?? 0,
                fallbackBitrate: fallback?.bitrateBps ?? 0
            )
            return agg.hasData ? agg : nil
        }
        if let fb = fallback, fb.hasData {
            if fb.bitrateBps <= 0 && fb.fileSizeBytes > 0 && fb.mediaDurationSec > 0 {
                return OutputMediaInfo(
                    fileSizeBytes: fb.fileSizeBytes,
                    mediaDurationSec: fb.mediaDurationSec,
                    frameCount: fb.frameCount,
                    fps: fb.fps,
                    videoWidth: fb.videoWidth,
                    videoHeight: fb.videoHeight,
                    bitrateBps: Int64(((Double(fb.fileSizeBytes) * 8.0) / fb.mediaDurationSec).rounded())
                )
            }
            return fb
        }
        return nil
    }

    static func formatPct(_ value: Double?) -> String {
        let clamped = max(0, min(100, value ?? 0))
        let rounded = (clamped * 10).rounded() / 10
        if rounded.truncatingRemainder(dividingBy: 1) == 0 {
            return "\(Int(rounded))%"
        }
        return String(format: "%.1f%%", rounded)
    }

    static func stageLabel(_ stage: String, model: String = "", mode: String = "run") -> String {
        switch stage {
        case "waiting": return "等待排队"
        case "queued": return "排队启动中"
        case "downloading": return "拉取影片中"
        case "activating": return "在线激活校验"
        case "scanning": return "检测扫描中"
        case "encoding": return "VAE 编码中"
        case "denoising": return "AI 修复中"
        case "processing": return mode == "trial" ? "试用测速中" : "推理修复中"
        case "upscaling": return "超分增强中"
        case "exporting": return model.lowercased().hasPrefix("ltx") ? "合成导出中" : "编码导出中"
        case "uploading": return "输出归档/上传中"
        case "succeeded": return "已完成"
        case "failed": return "失败"
        case "cancelled": return "已取消"
        default: return stage
        }
    }

    static func dispatchModeLabel(_ mode: String) -> String {
        switch mode {
        case "pool": return "自定义池"
        case "pinned": return "单节点"
        default: return "自动分配"
        }
    }

    static func inputSourceLabel(_ source: String) -> String {
        switch source {
        case "url": return "URL 直链"
        case "rclone": return "rclone 路径"
        case "shared_path": return "共享路径"
        case "remote": return "节点单视频"
        case "batch": return "节点多视频"
        case "dir": return "节点目录"
        default: return source
        }
    }

    private static let subStageRegex = try? NSRegularExpression(pattern: #"^子阶段\s*(\d+/\d+)\s*"#)
    private static let stagePrefixRegex = try? NSRegularExpression(
        pattern: #"^\[(?:拉取影片|在线激活|检测扫描|VAE\s*编码|试用推理|AI\s*推理|AI\s*修复|推理修复|试用测速|超分增强|合成导出|编码导出|上传\s*GD)\]\s*(?:[:：|·•]\s*)?"#
    )
    private static let batchPrefixRegex = try? NSRegularExpression(pattern: #"^批量\s*\d+\s*/\s*\d+\s*(?:[·•|:]\s*)?"#)
    private static let nthItemPrefixRegex = try? NSRegularExpression(pattern: #"^第\s*\d+\s*/\s*\d+\s*个\s*(?:[·•|:]\s*)?"#)
    private static let pctPrefixRegex = try? NSRegularExpression(pattern: #"^\((\d+(?:\.\d+)?%)\)\s*(?:\|\s*)?"#)
    private static let sepPrefixRegex = try? NSRegularExpression(pattern: #"^[|·•:]\s*"#)
    private static let errorStagePrefixRegex = try? NSRegularExpression(pattern: #"^(?:===\s*\[COLAB_STAGE:[^\]]+\]\s*===\s*)+"#)
    private static let errorTimestampPrefixRegex = try? NSRegularExpression(pattern: #"^\[\d{4}-\d{2}-\d{2}[T\s]\d{2}:\d{2}:\d{2}[^\]]*\]\s*"#)
    private static let colonDurationRegex = try? NSRegularExpression(
        pattern: #"^(?:(\d+)d\s+)?(\d+):(\d{2})(?::(\d{2}))?$"#,
        options: [.caseInsensitive]
    )
    private static let unitDurationRegex = try? NSRegularExpression(
        pattern: #"^(?:(\d+)d)?(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?$"#,
        options: [.caseInsensitive]
    )
    private static let runLeftRegex = try? NSRegularExpression(
        pattern: #"\brun\s+((?:\d+d\s+)?\d+:\d{2}(?::\d{2})?)\s+left\b"#,
        options: [.caseInsensitive]
    )
    private static let stageRemLtRegex = try? NSRegularExpression(
        pattern: #"<\s*((?:\d+d\s+)?\d+:\d{2}(?::\d{2})?)(?=[,\s\]|]|$)"#,
        options: [.caseInsensitive]
    )
    private static let etaRemRegex = try? NSRegularExpression(
        pattern: #"(?:\bETA|剩余)\s+((?:\d+d\s+)?\d+:\d{2}(?::\d{2})?|(?:\d+d)?(?:\d+h)?(?:\d+m)?(?:\d+s)?)"#,
        options: [.caseInsensitive]
    )
    private static let stepRatioRegex = try? NSRegularExpression(
        pattern: #"(?:^|[|\s])(?:进度|步数|帧)?\s*(\d[\d,]*\s*/\s*\d[\d,]*)(?=$|[\s|,\]:\]])"#
    )
    private static let inferenceRateRegex = try? NSRegularExpression(
        pattern: #"(\d+(?:\.\d+)?)\s*(steps?/s|s/steps?|it/s|s/it|frames?/s|fps|f/s)\b"#,
        options: [.caseInsensitive]
    )
    private static let transferRateRegex = try? NSRegularExpression(
        pattern: #"(\d+(?:\.\d+)?)\s*([KMGTP]i?B/s)\b"#,
        options: [.caseInsensitive]
    )
    private static let elapsedRemPairRegex = try? NSRegularExpression(
        pattern: #"((?:\d+d\s+)?\d+:\d{2}(?::\d{2})?)\s*<\s*((?:\d+d\s+)?\d+:\d{2}(?::\d{2})?)(?=[,\s\]:|]|$)"#,
        options: [.caseInsensitive]
    )

    private static func isASCIIAlnum(_ ch: Character) -> Bool {
        guard let scalar = ch.unicodeScalars.first, ch.unicodeScalars.count == 1 else { return false }
        let v = scalar.value
        return (v >= 48 && v <= 57) || (v >= 65 && v <= 90) || (v >= 97 && v <= 122)
    }

    private static func stripLeadingItemName(_ rawName: String, from remaining: String) -> String? {
        guard remaining.hasPrefix(rawName) else { return nil }
        var idx = remaining.index(remaining.startIndex, offsetBy: rawName.count)

        let hasExt: Bool = {
            guard let dotIdx = rawName.lastIndex(of: ".") else { return false }
            let ext = rawName[rawName.index(after: dotIdx)...]
            return !ext.isEmpty && ext.count <= 8 && ext.allSatisfy { $0.isLetter || $0.isNumber }
        }()

        if !hasExt, idx < remaining.endIndex, remaining[idx] == "." {
            var extCursor = remaining.index(after: idx)
            var extCount = 0
            while extCursor < remaining.endIndex && extCount < 8 && isASCIIAlnum(remaining[extCursor]) {
                extCursor = remaining.index(after: extCursor)
                extCount += 1
            }
            if extCount >= 1 {
                idx = extCursor
            }
        }

        if idx < remaining.endIndex {
            let nextChar = remaining[idx]
            let isBoundary = nextChar.isWhitespace || nextChar == "(" || nextChar == "|" || nextChar == "·" || nextChar == "•" || nextChar == ":"
            guard isBoundary else { return nil }
        }

        return String(remaining[idx...]).trimmingCharacters(in: .whitespacesAndNewlines)
    }

    static func parseSubStage(_ text: String?) -> (ratio: String, cleaned: String) {
        let raw = (text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !raw.isEmpty,
              let regex = subStageRegex,
              let match = regex.firstMatch(in: raw, range: NSRange(raw.startIndex..., in: raw)),
              let ratioRange = Range(match.range(at: 1), in: raw),
              let fullRange = Range(match.range(at: 0), in: raw) else {
            return ("", raw)
        }
        let ratio = String(raw[ratioRange])
        let cleaned = String(raw[fullRange.upperBound...]).trimmingCharacters(in: .whitespacesAndNewlines)
        return (ratio, cleaned)
    }

    static func cleanProgressDetail(_ text: String?, currentItemName: String? = nil, hasFileIndicator: Bool = false) -> String {
        var remaining = (text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !remaining.isEmpty else { return "" }

        if let stageRegex = stagePrefixRegex,
           let match = stageRegex.firstMatch(in: remaining, range: NSRange(remaining.startIndex..., in: remaining)),
           let range = Range(match.range(at: 0), in: remaining) {
            remaining = String(remaining[range.upperBound...]).trimmingCharacters(in: .whitespacesAndNewlines)
        }
        guard !remaining.isEmpty else { return "" }
        guard hasFileIndicator else { return remaining }

        var didStrip = false
        for regex in [batchPrefixRegex, nthItemPrefixRegex] {
            if let regex,
               let match = regex.firstMatch(in: remaining, range: NSRange(remaining.startIndex..., in: remaining)),
               let range = Range(match.range(at: 0), in: remaining) {
                remaining = String(remaining[range.upperBound...]).trimmingCharacters(in: .whitespacesAndNewlines)
                didStrip = true
                break
            }
        }

        if let rawName = currentItemName?.trimmingCharacters(in: .whitespacesAndNewlines), !rawName.isEmpty,
           let stripped = stripLeadingItemName(rawName, from: remaining) {
            remaining = stripped
            didStrip = true
        }

        if didStrip {
            if let pctRegex = pctPrefixRegex,
               let match = pctRegex.firstMatch(in: remaining, range: NSRange(remaining.startIndex..., in: remaining)),
               let pctRange = Range(match.range(at: 1), in: remaining),
               let fullRange = Range(match.range(at: 0), in: remaining) {
                let pct = String(remaining[pctRange])
                let rest = String(remaining[fullRange.upperBound...]).trimmingCharacters(in: .whitespacesAndNewlines)
                return rest.isEmpty ? "阶段 \(pct)" : "阶段 \(pct) | \(rest)"
            }
            if let sepRegex = sepPrefixRegex,
               let match = sepRegex.firstMatch(in: remaining, range: NSRange(remaining.startIndex..., in: remaining)),
               let range = Range(match.range(at: 0), in: remaining) {
                remaining = String(remaining[range.upperBound...]).trimmingCharacters(in: .whitespacesAndNewlines)
            }
        }

        return remaining
    }

    static func itemStageLabel(_ stage: String, model: String = "") -> String {
        let isLTX = model.lowercased().hasPrefix("ltx")
        switch stage {
        case "succeeded": return "完成"
        case "scanning": return "检测扫描"
        case "encoding": return "VAE 编码"
        case "denoising": return "AI 修复"
        case "processing": return "推理中"
        case "upscaling": return "超分增强"
        case "exporting": return isLTX ? "合成导出" : "编码导出"
        case "uploading": return "上传中"
        case "failed": return "失败"
        case "cancelled": return "已取消"
        default: return "排队"
        }
    }

    static func cleanErrorMessage(_ raw: String?) -> String {
        let trimmed = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return "" }
        var cleaned = trimmed
        if let regex = errorStagePrefixRegex,
           let match = regex.firstMatch(in: cleaned, range: NSRange(cleaned.startIndex..., in: cleaned)),
           let range = Range(match.range(at: 0), in: cleaned) {
            cleaned = String(cleaned[range.upperBound...]).trimmingCharacters(in: .whitespacesAndNewlines)
        }
        if let regex = errorTimestampPrefixRegex,
           let match = regex.firstMatch(in: cleaned, range: NSRange(cleaned.startIndex..., in: cleaned)),
           let range = Range(match.range(at: 0), in: cleaned) {
            cleaned = String(cleaned[range.upperBound...]).trimmingCharacters(in: .whitespacesAndNewlines)
        }
        return cleaned.isEmpty ? trimmed : cleaned
    }

    static func downloadStageLabel(_ stage: String) -> String {
        switch stage {
        case "queued": return "启动中"
        case "downloading": return "下载中"
        case "succeeded": return "全部完成"
        case "partial": return "部分失败"
        case "failed": return "失败"
        case "cancelled": return "已取消"
        default: return stage
        }
    }

    static func downloadItemStageLabel(_ stage: String) -> String {
        switch stage {
        case "pending": return "排队"
        case "downloading": return "下载中"
        case "succeeded": return "完成"
        case "failed": return "失败"
        case "cancelled": return "已取消"
        default: return stage
        }
    }

    static func formatRemainingDuration(_ seconds: Double?) -> String {
        guard let seconds, seconds.isFinite, seconds > 0 else { return "" }
        let total = Int(seconds.rounded())
        if total >= 3600 {
            let totalMinutes = Int((Double(total) / 60.0).rounded())
            if totalMinutes >= 1440 {
                let d = totalMinutes / 1440
                let remMinutes = totalMinutes % 1440
                let h = remMinutes / 60
                let m = remMinutes % 60
                var res = "\(d)天"
                if h > 0 { res += "\(h)小时" }
                if m > 0 { res += "\(m)分" }
                return res
            }
            let h = totalMinutes / 60
            let m = totalMinutes % 60
            return m > 0 ? "\(h)小时\(m)分" : "\(h)小时"
        }
        if total >= 60 {
            let m = total / 60
            let s = total % 60
            return s > 0 ? "\(m)分\(s)秒" : "\(m)分钟"
        }
        return "\(total)秒"
    }

    private static func parseDurationTokenToSec(_ raw: String) -> Double? {
        let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty else { return nil }

        if let regex = colonDurationRegex,
           let match = regex.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)) {
            let days: Double = {
                guard let r = Range(match.range(at: 1), in: s) else { return 0 }
                return Double(s[r]) ?? 0
            }()
            guard let r1 = Range(match.range(at: 2), in: s),
                  let r2 = Range(match.range(at: 3), in: s),
                  let first = Double(s[r1]),
                  let second = Double(s[r2]) else {
                return nil
            }
            let total: Double
            if let r3 = Range(match.range(at: 4), in: s), let third = Double(s[r3]) {
                total = days * 86400 + first * 3600 + second * 60 + third
            } else {
                total = days * 86400 + first * 60 + second
            }
            return total > 0 ? total : nil
        }

        if let regex = unitDurationRegex,
           let match = regex.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)) {
            var hasAny = false
            let val: (Int) -> Double = { idx in
                guard let r = Range(match.range(at: idx), in: s), let v = Double(s[r]) else { return 0 }
                hasAny = true
                return v
            }
            let total = val(1) * 86400 + val(2) * 3600 + val(3) * 60 + val(4)
            if hasAny, total > 0 { return total }
        }

        return nil
    }

    static func parseTaskRemainingTime(_ progressText: String?, stage: String = "", model: String = "") -> TaskRemainingTimeInfo? {
        let text = (progressText ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return nil }

        var runRemainingSec: Double?
        if let regex = runLeftRegex,
           let match = regex.firstMatch(in: text, range: NSRange(text.startIndex..., in: text)),
           let r = Range(match.range(at: 1), in: text) {
            runRemainingSec = parseDurationTokenToSec(String(text[r]))
        }

        var stageRemainingSec: Double?
        if let regex = stageRemLtRegex,
           let match = regex.firstMatch(in: text, range: NSRange(text.startIndex..., in: text)),
           let r = Range(match.range(at: 1), in: text) {
            stageRemainingSec = parseDurationTokenToSec(String(text[r]))
        }
        if stageRemainingSec == nil,
           let regex = etaRemRegex,
           let match = regex.firstMatch(in: text, range: NSRange(text.startIndex..., in: text)),
           let r = Range(match.range(at: 1), in: text) {
            stageRemainingSec = parseDurationTokenToSec(String(text[r]))
        }

        if let runSec = runRemainingSec {
            let primaryDuration = formatRemainingDuration(runSec)
            guard !primaryDuration.isEmpty else { return nil }
            let primaryLabel = "剩余 \(primaryDuration)"
            return TaskRemainingTimeInfo(
                runRemainingSec: runSec,
                stageRemainingSec: stageRemainingSec,
                primarySec: runSec,
                isWholeRun: true,
                primaryDuration: primaryDuration,
                primaryLabel: primaryLabel,
                stageLabel: nil
            )
        }

        if let stageSec = stageRemainingSec {
            let modelLower = model.lowercased()
            let stageLower = stage.lowercased()
            if modelLower.hasPrefix("ltx")
                || stageLower == "downloading"
                || stageLower == "scanning"
                || stageLower == "uploading" {
                return nil
            }
            let primaryDuration = formatRemainingDuration(stageSec)
            guard !primaryDuration.isEmpty else { return nil }
            let primaryLabel = "剩余 \(primaryDuration)"
            return TaskRemainingTimeInfo(
                runRemainingSec: nil,
                stageRemainingSec: stageSec,
                primarySec: stageSec,
                isWholeRun: false,
                primaryDuration: primaryDuration,
                primaryLabel: primaryLabel,
                stageLabel: nil
            )
        }

        return nil
    }

    static func parseTaskProgressMetrics(_ progressText: String?) -> TaskProgressMetrics? {
        let text = (progressText ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return nil }

        var stepRatio: String?
        if let regex = stepRatioRegex,
           let match = regex.firstMatch(in: text, range: NSRange(text.startIndex..., in: text)),
           let r = Range(match.range(at: 1), in: text) {
            stepRatio = String(text[r]).replacingOccurrences(of: " ", with: "")
        }

        var speedLabel: String?
        var isInferenceRate = false
        if let regex = inferenceRateRegex,
           let match = regex.firstMatch(in: text, range: NSRange(text.startIndex..., in: text)),
           let rNum = Range(match.range(at: 1), in: text),
           let rUnit = Range(match.range(at: 2), in: text) {
            let numStr = String(text[rNum])
            let unitRaw = String(text[rUnit]).lowercased()
            isInferenceRate = true
            switch unitRaw {
            case "step/s", "steps/s": speedLabel = "\(numStr) step/s"
            case "s/step", "s/steps": speedLabel = "\(numStr) s/step"
            case "it/s": speedLabel = "\(numStr) it/s"
            case "s/it": speedLabel = "\(numStr) s/it"
            default: speedLabel = "\(numStr) fps"
            }
        } else if let regex = transferRateRegex,
                  let match = regex.firstMatch(in: text, range: NSRange(text.startIndex..., in: text)),
                  let rNum = Range(match.range(at: 1), in: text),
                  let rUnit = Range(match.range(at: 2), in: text) {
            speedLabel = "\(text[rNum]) \(text[rUnit])"
        }

        var stageElapsedLabel: String?
        var stageRemainingLabel: String?
        var stageRemainingSec: Double?
        if let regex = elapsedRemPairRegex,
           let match = regex.firstMatch(in: text, range: NSRange(text.startIndex..., in: text)),
           let rElapsed = Range(match.range(at: 1), in: text),
           let rRem = Range(match.range(at: 2), in: text) {
            if let elapsedSec = parseDurationTokenToSec(String(text[rElapsed])) {
                let fmt = formatRemainingDuration(elapsedSec)
                if !fmt.isEmpty { stageElapsedLabel = fmt }
            }
            if let remSec = parseDurationTokenToSec(String(text[rRem])) {
                if remSec > 0 { stageRemainingSec = remSec }
                let fmt = formatRemainingDuration(remSec)
                if !fmt.isEmpty { stageRemainingLabel = fmt }
            }
        }

        var runRemainingLabel: String?
        var runRemainingSec: Double?
        if let regex = runLeftRegex,
           let match = regex.firstMatch(in: text, range: NSRange(text.startIndex..., in: text)),
           let r = Range(match.range(at: 1), in: text),
           let runSec = parseDurationTokenToSec(String(text[r])) {
            if runSec > 0 { runRemainingSec = runSec }
            let fmt = formatRemainingDuration(runSec)
            if !fmt.isEmpty { runRemainingLabel = fmt }
        }

        if stepRatio == nil, speedLabel == nil, stageRemainingLabel == nil, runRemainingLabel == nil {
            return nil
        }

        let hitCount = (stepRatio != nil ? 1 : 0) + (speedLabel != nil ? 1 : 0) + (stageRemainingLabel != nil ? 1 : 0) + (runRemainingLabel != nil ? 1 : 0)
        let isTqdmStyle = hitCount >= 2 || isInferenceRate

        return TaskProgressMetrics(
            stepRatio: stepRatio,
            speedLabel: speedLabel,
            stageElapsedLabel: stageElapsedLabel,
            stageRemainingLabel: stageRemainingLabel,
            runRemainingLabel: runRemainingLabel,
            stageRemainingSec: stageRemainingSec,
            runRemainingSec: runRemainingSec,
            isInferenceRate: isInferenceRate,
            isTqdmStyle: isTqdmStyle
        )
    }
}

struct TaskRemainingTimeInfo {
    let runRemainingSec: Double?
    let stageRemainingSec: Double?
    let primarySec: Double
    let isWholeRun: Bool
    let primaryDuration: String
    let primaryLabel: String
    let stageLabel: String?
}

struct TaskProgressMetrics {
    let stepRatio: String?
    let speedLabel: String?
    let stageElapsedLabel: String?
    let stageRemainingLabel: String?
    let runRemainingLabel: String?
    var stageRemainingSec: Double? = nil
    var runRemainingSec: Double? = nil
    let isInferenceRate: Bool
    let isTqdmStyle: Bool

    var compactSummary: String {
        var parts: [String] = []
        if let stepRatio { parts.append("进度 \(stepRatio)") }
        if let speedLabel { parts.append(speedLabel) }
        if let stageElapsedLabel { parts.append("已用 \(stageElapsedLabel)") }
        if let stageRemainingLabel { parts.append("本阶段剩 \(stageRemainingLabel)") }
        if let runRemainingLabel, runRemainingLabel != stageRemainingLabel {
            parts.append("总剩 \(runRemainingLabel)")
        }
        return parts.joined(separator: " · ")
    }
}

// MARK: - Independent Batch Downloads

struct DownloadItemInput: Encodable {
    let url: String
    let fileName: String?

    enum CodingKeys: String, CodingKey {
        case url
        case fileName = "file_name"
    }
}

struct SubmitDownloadRequest: Encodable {
    let items: [DownloadItemInput]
    let targetDir: String
    let concurrency: Int
    let skipExisting: Bool
    let skipProbe: Bool

    enum CodingKeys: String, CodingKey {
        case items
        case targetDir = "target_dir"
        case concurrency
        case skipExisting = "skip_existing"
        case skipProbe = "skip_probe"
    }
}

struct DownloadItemStatus: Codable, Identifiable, Hashable {
    var id: String { "\(index)_\(outputPath)_\(url)" }
    let index: Int
    let url: String
    let fileName: String
    let outputPath: String
    let stage: String
    let progress: Double
    let detail: String?
    let sizeBytes: Int64?
    let error: String?

    enum CodingKeys: String, CodingKey {
        case index
        case url
        case fileName = "file_name"
        case outputPath = "output_path"
        case stage
        case progress
        case detail
        case sizeBytes = "size_bytes"
        case error
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        index = try c.decodeIfPresent(Int.self, forKey: .index) ?? 0
        url = try c.decodeIfPresent(String.self, forKey: .url) ?? ""
        fileName = try c.decodeIfPresent(String.self, forKey: .fileName) ?? ""
        outputPath = try c.decodeIfPresent(String.self, forKey: .outputPath) ?? ""
        stage = try c.decodeIfPresent(String.self, forKey: .stage) ?? "pending"
        progress = try c.decodeIfPresent(Double.self, forKey: .progress) ?? 0
        detail = try c.decodeIfPresent(String.self, forKey: .detail)
        sizeBytes = try c.decodeIfPresent(Int64.self, forKey: .sizeBytes)
        error = try c.decodeIfPresent(String.self, forKey: .error)
    }
}

struct DownloadBatchStatus: Codable, Identifiable, Hashable {
    let id: String
    let tabId: String
    let tmuxSession: String
    let session: String
    let targetDir: String
    let concurrency: Int
    let skipExisting: Bool
    let skipProbe: Bool
    let stage: String
    let total: Int
    let completed: Int
    let failed: Int
    let running: Int
    let progress: Double
    let tmuxAlive: Bool
    let createdAt: String?
    let startedAt: String?
    let updatedAt: String?
    let finishedAt: String?
    let durationSec: Double
    let error: String?
    let items: [DownloadItemStatus]

    enum CodingKeys: String, CodingKey {
        case id
        case tabId = "tab_id"
        case tmuxSession = "tmux_session"
        case session
        case targetDir = "target_dir"
        case concurrency
        case skipExisting = "skip_existing"
        case skipProbe = "skip_probe"
        case stage
        case total
        case completed
        case failed
        case running
        case progress
        case tmuxAlive = "tmux_alive"
        case createdAt = "created_at"
        case startedAt = "started_at"
        case updatedAt = "updated_at"
        case finishedAt = "finished_at"
        case durationSec = "duration_sec"
        case error
        case items
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        tabId = try c.decodeIfPresent(String.self, forKey: .tabId) ?? ""
        tmuxSession = try c.decodeIfPresent(String.self, forKey: .tmuxSession) ?? ""
        session = try c.decodeIfPresent(String.self, forKey: .session) ?? ""
        targetDir = try c.decodeIfPresent(String.self, forKey: .targetDir) ?? ""
        concurrency = try c.decodeIfPresent(Int.self, forKey: .concurrency) ?? 2
        skipExisting = try c.decodeIfPresent(Bool.self, forKey: .skipExisting) ?? true
        skipProbe = try c.decodeIfPresent(Bool.self, forKey: .skipProbe) ?? false
        stage = try c.decodeIfPresent(String.self, forKey: .stage) ?? "queued"
        total = try c.decodeIfPresent(Int.self, forKey: .total) ?? 0
        completed = try c.decodeIfPresent(Int.self, forKey: .completed) ?? 0
        failed = try c.decodeIfPresent(Int.self, forKey: .failed) ?? 0
        running = try c.decodeIfPresent(Int.self, forKey: .running) ?? 0
        progress = try c.decodeIfPresent(Double.self, forKey: .progress) ?? 0
        tmuxAlive = try c.decodeIfPresent(Bool.self, forKey: .tmuxAlive) ?? false
        createdAt = try c.decodeIfPresent(String.self, forKey: .createdAt)
        startedAt = try c.decodeIfPresent(String.self, forKey: .startedAt)
        updatedAt = try c.decodeIfPresent(String.self, forKey: .updatedAt)
        finishedAt = try c.decodeIfPresent(String.self, forKey: .finishedAt)
        durationSec = try c.decodeIfPresent(Double.self, forKey: .durationSec) ?? 0
        error = try c.decodeIfPresent(String.self, forKey: .error)
        items = try c.decodeIfPresent([DownloadItemStatus].self, forKey: .items) ?? []
    }

    var isRunning: Bool {
        stage == "queued" || stage == "downloading"
    }

    var hasFailedItems: Bool {
        items.contains { $0.stage == "failed" || $0.stage == "cancelled" }
    }

    var sortTimestamp: String {
        finishedAt ?? updatedAt ?? startedAt ?? createdAt ?? ""
    }
}

struct DownloadSubmitResult: Codable {
    let batch: DownloadBatchStatus
    let merged: Bool?
    let addedCount: Int?
    let skippedDuplicates: Int?

    enum CodingKeys: String, CodingKey {
        case batch
        case merged
        case addedCount = "added_count"
        case skippedDuplicates = "skipped_duplicates"
    }
}

struct DownloadLogsResponse: Codable {
    let batchId: String
    let tmuxAlive: Bool
    let stage: String?
    let logText: String
    let paneText: String?

    enum CodingKeys: String, CodingKey {
        case batchId = "batch_id"
        case tmuxAlive = "tmux_alive"
        case stage
        case logText = "log_text"
        case paneText = "pane_text"
    }
}

struct JasnaStreamMode: Codable, Equatable {
    let transport: String // "ssh-stream" | "poll-fallback" | "ssh-paused"
    let intervalMs: Int
    let reason: String?

    enum CodingKeys: String, CodingKey {
        case transport
        case intervalMs = "interval_ms"
        case reason
    }
}

struct RcloneQuota: Codable, Equatable, Hashable {
    let remote: String
    let totalBytes: Int64
    let usedBytes: Int64
    let freeBytes: Int64
    let trashedBytes: Int64
    let otherBytes: Int64?
    let hasQuota: Bool
    let updatedAt: String?
    let error: String?

    var displayRemote: String {
        let trimmed = remote.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "gdrive:" : trimmed
    }

    var usageRatio: Double {
        let total = max(0, totalBytes)
        let used = max(0, usedBytes)
        guard total > 0 else { return 0 }
        return min(1.0, max(0.0, Double(used) / Double(total)))
    }

    var isCritical: Bool {
        usageRatio >= 0.95
    }

    var isLow: Bool {
        usageRatio >= 0.85 || (freeBytes > 0 && freeBytes < 10 * 1024 * 1024 * 1024)
    }

    var compactValueText: String {
        let total = max(0, totalBytes)
        let used = max(0, usedBytes)
        let free = max(0, freeBytes)
        if total > 0 {
            return "\(Self.formatBytesCompact(used))/\(Self.formatBytesCompact(total)) (剩\(Self.formatBytesCompact(free)))"
        }
        let freeSuffix = free > 0 ? " (剩\(Self.formatBytesCompact(free)))" : ""
        return "已用 \(Self.formatBytesCompact(used))\(freeSuffix)"
    }

    static func formatBytesCompact(_ bytes: Int64) -> String {
        let safe = max(0.0, Double(bytes))
        let tb = 1024.0 * 1024.0 * 1024.0 * 1024.0
        let gb = 1024.0 * 1024.0 * 1024.0
        let mb = 1024.0 * 1024.0
        let kb = 1024.0
        if safe >= tb {
            return String(format: "%.1fT", safe / tb)
        }
        if safe >= gb {
            let val = safe / gb
            return val >= 10 ? String(format: "%.0fG", val) : String(format: "%.1fG", val)
        }
        if safe >= mb {
            return String(format: "%.0fM", safe / mb)
        }
        if safe >= kb {
            return String(format: "%.0fK", safe / kb)
        }
        return String(format: "%.0fB", safe)
    }

    enum CodingKeys: String, CodingKey {
        case remote
        case totalBytes = "total_bytes"
        case usedBytes = "used_bytes"
        case freeBytes = "free_bytes"
        case trashedBytes = "trashed_bytes"
        case otherBytes = "other_bytes"
        case hasQuota = "has_quota"
        case updatedAt = "updated_at"
        case error
    }

    init(
        remote: String,
        totalBytes: Int64 = 0,
        usedBytes: Int64 = 0,
        freeBytes: Int64 = 0,
        trashedBytes: Int64 = 0,
        otherBytes: Int64? = nil,
        hasQuota: Bool = false,
        updatedAt: String? = nil,
        error: String? = nil
    ) {
        self.remote = remote
        self.totalBytes = totalBytes
        self.usedBytes = usedBytes
        self.freeBytes = freeBytes
        self.trashedBytes = trashedBytes
        self.otherBytes = otherBytes
        self.hasQuota = hasQuota
        self.updatedAt = updatedAt
        self.error = error
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        remote = try c.decodeIfPresent(String.self, forKey: .remote) ?? "gdrive:"
        totalBytes = try c.decodeIfPresent(Int64.self, forKey: .totalBytes) ?? 0
        usedBytes = try c.decodeIfPresent(Int64.self, forKey: .usedBytes) ?? 0
        freeBytes = try c.decodeIfPresent(Int64.self, forKey: .freeBytes) ?? 0
        trashedBytes = try c.decodeIfPresent(Int64.self, forKey: .trashedBytes) ?? 0
        otherBytes = try c.decodeIfPresent(Int64.self, forKey: .otherBytes)
        hasQuota = try c.decodeIfPresent(Bool.self, forKey: .hasQuota) ?? false
        updatedAt = try c.decodeIfPresent(String.self, forKey: .updatedAt)
        error = try c.decodeIfPresent(String.self, forKey: .error)
    }
}

struct StorageTargetCapacity: Codable, Equatable, Hashable, Identifiable {
    let kind: String
    let label: String
    let target: String
    let mountPoint: String?
    let totalBytes: Int64
    let usedBytes: Int64
    let freeBytes: Int64
    let hasQuota: Bool
    let isActive: Bool?
    let updatedAt: String?

    var id: String { "\(kind)|\(target)" }
    var displayBadge: String { "上传盘" }
    var isCloud: Bool { kind == "rclone" || kind == "drive_mount" }

    var displayTarget: String {
        let trimmedTarget = target.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanedMP = Self.cleanMountPath(mountPoint)
        if kind == "drive_mount" {
            if trimmedTarget.hasPrefix("/content/drive/MyDrive") {
                let sub = String(trimmedTarget.dropFirst("/content/drive/MyDrive".count)).trimmingCharacters(in: CharacterSet(charactersIn: "/"))
                return sub.isEmpty ? "GD:/MyDrive" : "GD:/MyDrive/\(sub)"
            }
            if trimmedTarget.hasPrefix("/content/drive") {
                let sub = String(trimmedTarget.dropFirst("/content/drive".count)).trimmingCharacters(in: CharacterSet(charactersIn: "/"))
                return sub.isEmpty ? "GD:/content/drive" : "GD:/\(sub)"
            }
            return trimmedTarget.isEmpty ? "GD:/MyDrive" : trimmedTarget
        }
        if kind == "local_dir" {
            if !cleanedMP.isEmpty && cleanedMP != "/" {
                return cleanedMP
            }
            return trimmedTarget.isEmpty ? (cleanedMP.isEmpty ? "/" : cleanedMP) : trimmedTarget
        }
        return trimmedTarget.isEmpty ? "gdrive:" : trimmedTarget
    }

    var usageRatio: Double {
        let total = max(0, totalBytes)
        let used = max(0, usedBytes)
        guard total > 0 else { return 0 }
        return min(1.0, max(0.0, Double(used) / Double(total)))
    }

    var isCritical: Bool {
        usageRatio >= 0.95
    }

    var isLow: Bool {
        usageRatio >= 0.85 || (freeBytes > 0 && freeBytes < 10 * 1024 * 1024 * 1024)
    }

    var compactValueText: String {
        let total = max(0, totalBytes)
        let used = max(0, usedBytes)
        let free = max(0, freeBytes)
        if total > 0 {
            return "\(RcloneQuota.formatBytesCompact(used))/\(RcloneQuota.formatBytesCompact(total)) (剩\(RcloneQuota.formatBytesCompact(free)))"
        }
        let freeSuffix = free > 0 ? " (剩\(RcloneQuota.formatBytesCompact(free)))" : ""
        return "已用 \(RcloneQuota.formatBytesCompact(used))\(freeSuffix)"
    }

    static func cleanMountPath(_ raw: String?) -> String {
        let trimmed = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty { return "" }
        if trimmed == "/" { return "/" }
        var res = trimmed
        while res.count > 1 && res.hasSuffix("/") {
            res.removeLast()
        }
        return res
    }

    static func resolve(_ targets: [StorageTargetCapacity]?, fallbackRclone: RcloneQuota?) -> [StorageTargetCapacity] {
        let valid = (targets ?? []).filter { $0.hasQuota }
        if !valid.isEmpty {
            return valid
        }
        if let q = fallbackRclone, q.hasQuota {
            return [
                StorageTargetCapacity(
                    kind: "rclone",
                    label: "rclone",
                    target: q.displayRemote,
                    mountPoint: nil,
                    totalBytes: q.totalBytes,
                    usedBytes: q.usedBytes,
                    freeBytes: q.freeBytes,
                    hasQuota: true,
                    isActive: nil,
                    updatedAt: q.updatedAt
                )
            ]
        }
        return []
    }

    static func matchingDiskMount(_ mountPath: String, in targets: [StorageTargetCapacity]) -> StorageTargetCapacity? {
        let cleaned = cleanMountPath(mountPath)
        guard !cleaned.isEmpty else { return nil }
        return targets.first { $0.kind == "local_dir" && cleanMountPath($0.mountPoint) == cleaned }
    }

    static func resolveOutputDiskMount(outputDir: String?, username: String?, disks: [DiskMountInfo]) -> String? {
        var raw = (outputDir ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !raw.isEmpty, !disks.isEmpty else { return nil }
        if raw == "~" || raw.hasPrefix("~/") {
            let user = (username ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            guard !user.isEmpty else { return nil }
            let home = user == "root" ? "/root" : "/home/\(user)"
            raw = raw == "~" ? home : "\(home)/\(String(raw.dropFirst(2)))"
        }
        guard raw.hasPrefix("/") else { return nil }
        let cleaned = cleanMountPath(raw)
        var bestMount: String? = nil
        var bestLen = -1
        for d in disks {
            let mp = cleanMountPath(d.mountPoint)
            guard !mp.isEmpty else { continue }
            let matched = mp == "/" ? cleaned.hasPrefix("/") : (cleaned == mp || cleaned.hasPrefix("\(mp)/"))
            if matched && mp.count > bestLen {
                bestMount = mp
                bestLen = mp.count
            }
        }
        return bestMount
    }

    enum CodingKeys: String, CodingKey {
        case kind
        case label
        case target
        case mountPoint = "mount_point"
        case totalBytes = "total_bytes"
        case usedBytes = "used_bytes"
        case freeBytes = "free_bytes"
        case hasQuota = "has_quota"
        case isActive = "is_active"
        case updatedAt = "updated_at"
    }
}

struct RcloneEntry: Codable, Identifiable, Equatable {
    let name: String
    let path: String
    let isDir: Bool
    let size: Int64
    let modTime: String?
    let mimeType: String?

    var id: String { path }

    enum CodingKeys: String, CodingKey {
        case name
        case path
        case isDir = "is_dir"
        case size
        case modTime = "mod_time"
        case mimeType = "mime_type"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        path = try c.decodeIfPresent(String.self, forKey: .path) ?? ""
        isDir = try c.decodeIfPresent(Bool.self, forKey: .isDir) ?? false
        size = try c.decodeIfPresent(Int64.self, forKey: .size) ?? 0
        modTime = try c.decodeIfPresent(String.self, forKey: .modTime)
        mimeType = try c.decodeIfPresent(String.self, forKey: .mimeType)
    }
}

struct RcloneRemoteDetail: Codable, Identifiable, Equatable {
    var id: String { name }
    let name: String
    let type: String
    let provider: String?
    let label: String
    let fields: [String: String]?
}

struct UpsertRcloneRemoteRequest: Encodable {
    let originalName: String?
    let name: String
    let type: String
    let provider: String?
    let fields: [String: String]

    enum CodingKeys: String, CodingKey {
        case originalName = "original_name"
        case name
        case type
        case provider
        case fields
    }

    init(
        originalName: String? = nil,
        name: String,
        type: String,
        provider: String?,
        fields: [String: String]
    ) {
        self.originalName = originalName
        self.name = name
        self.type = type
        self.provider = provider
        self.fields = fields
    }
}

struct StartRcloneOAuthRequest: Encodable {
    let type: String
    let clientId: String?
    let clientSecret: String?
    let scope: String?
    let hostname: String?

    enum CodingKeys: String, CodingKey {
        case type
        case clientId = "client_id"
        case clientSecret = "client_secret"
        case scope
        case hostname
    }
}

struct StartRcloneOAuthResponse: Decodable {
    let ok: Bool
    let flowId: String
    let type: String
    let authUrl: String
    let localAuthUrl: String?
    let state: String?
    let expiresInSec: Int

    enum CodingKeys: String, CodingKey {
        case ok
        case flowId = "flow_id"
        case type
        case authUrl = "auth_url"
        case localAuthUrl = "local_auth_url"
        case state
        case expiresInSec = "expires_in_sec"
    }
}

struct CompleteRcloneOAuthRequest: Encodable {
    let flowId: String
    let callbackUrl: String?
    let originalName: String?
    let name: String
    let type: String
    let provider: String?
    let fields: [String: String]?
    let test: Bool

    enum CodingKeys: String, CodingKey {
        case flowId = "flow_id"
        case callbackUrl = "callback_url"
        case originalName = "original_name"
        case name
        case type
        case provider
        case fields
        case test
    }
}

struct CompleteRcloneOAuthResponse: Decodable {
    let ok: Bool
    let remote: String
    let config: NodeRcloneConfigResponse
    let testOk: Bool
    let testMessage: String?

    enum CodingKeys: String, CodingKey {
        case ok
        case remote
        case config
        case testOk = "test_ok"
        case testMessage = "test_message"
    }
}

struct RcloneTestResponse: Codable {
    let ok: Bool
    let message: String
}

struct RcloneListResult: Codable, Equatable {
    let remote: String
    let path: String
    let defaultPath: String?
    let remotes: [String]?
    let remoteDetails: [RcloneRemoteDetail]?
    let exists: Bool
    let entries: [RcloneEntry]
    let quota: RcloneQuota?

    enum CodingKeys: String, CodingKey {
        case remote
        case path
        case defaultPath = "default_path"
        case remotes
        case remoteDetails = "remote_details"
        case exists
        case entries
        case quota
    }

    init(
        remote: String,
        path: String,
        defaultPath: String? = nil,
        remotes: [String]? = nil,
        remoteDetails: [RcloneRemoteDetail]? = nil,
        exists: Bool,
        entries: [RcloneEntry],
        quota: RcloneQuota? = nil
    ) {
        self.remote = remote
        self.path = path
        self.defaultPath = defaultPath
        self.remotes = remotes
        self.remoteDetails = remoteDetails
        self.exists = exists
        self.entries = entries
        self.quota = quota
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        remote = try c.decodeIfPresent(String.self, forKey: .remote) ?? "gdrive:"
        path = try c.decodeIfPresent(String.self, forKey: .path) ?? remote
        defaultPath = try c.decodeIfPresent(String.self, forKey: .defaultPath)
        remotes = try c.decodeIfPresent([String].self, forKey: .remotes)
        remoteDetails = try c.decodeIfPresent([RcloneRemoteDetail].self, forKey: .remoteDetails)
        exists = try c.decodeIfPresent(Bool.self, forKey: .exists) ?? false
        entries = try c.decodeIfPresent([RcloneEntry].self, forKey: .entries) ?? []
        quota = try c.decodeIfPresent(RcloneQuota.self, forKey: .quota)
    }
}

struct NodeRcloneConfigResponse: Codable, Equatable {
    let exists: Bool
    let path: String?
    let content: String
    let remotes: [String]?
    let remoteDetails: [RcloneRemoteDetail]?

    enum CodingKeys: String, CodingKey {
        case exists
        case path
        case content
        case remotes
        case remoteDetails = "remote_details"
    }

    init(exists: Bool, path: String? = nil, content: String, remotes: [String]? = nil, remoteDetails: [RcloneRemoteDetail]? = nil) {
        self.exists = exists
        self.path = path
        self.content = content
        self.remotes = remotes
        self.remoteDetails = remoteDetails
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        exists = try c.decodeIfPresent(Bool.self, forKey: .exists) ?? false
        path = try c.decodeIfPresent(String.self, forKey: .path)
        content = try c.decodeIfPresent(String.self, forKey: .content) ?? ""
        remotes = try c.decodeIfPresent([String].self, forKey: .remotes)
        remoteDetails = try c.decodeIfPresent([RcloneRemoteDetail].self, forKey: .remoteDetails)
    }
}

struct RcloneDeleteItem: Codable, Equatable {
    let path: String
    let isDir: Bool

    enum CodingKeys: String, CodingKey {
        case path
        case isDir = "is_dir"
    }
}

struct RcloneTransferSourceInput: Codable, Equatable, Hashable, Identifiable {
    var id: String { path }
    let path: String
    let isDir: Bool
    let name: String?

    enum CodingKeys: String, CodingKey {
        case path
        case isDir = "is_dir"
        case name
    }

    init(path: String, isDir: Bool, name: String? = nil) {
        self.path = path
        self.isDir = isDir
        self.name = name
    }
}

struct RcloneTransferItem: Codable, Identifiable, Equatable {
    var id: Int { index }

    let index: Int
    let name: String
    let sourcePath: String
    let destPath: String
    let isDir: Bool
    let sizeBytes: Int64?
    let stage: String
    let progress: Double
    let transferredText: String?
    let speedText: String?
    let etaText: String?
    let detail: String?
    let error: String?

    enum CodingKeys: String, CodingKey {
        case index
        case name
        case sourcePath = "source_path"
        case destPath = "dest_path"
        case isDir = "is_dir"
        case sizeBytes = "size_bytes"
        case stage
        case progress
        case transferredText = "transferred_text"
        case speedText = "speed_text"
        case etaText = "eta_text"
        case detail
        case error
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        index = try c.decodeIfPresent(Int.self, forKey: .index) ?? 0
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        sourcePath = try c.decodeIfPresent(String.self, forKey: .sourcePath) ?? ""
        destPath = try c.decodeIfPresent(String.self, forKey: .destPath) ?? ""
        isDir = try c.decodeIfPresent(Bool.self, forKey: .isDir) ?? false
        sizeBytes = try c.decodeIfPresent(Int64.self, forKey: .sizeBytes)
        stage = try c.decodeIfPresent(String.self, forKey: .stage) ?? "pending"
        progress = try c.decodeIfPresent(Double.self, forKey: .progress) ?? 0
        transferredText = try c.decodeIfPresent(String.self, forKey: .transferredText)
        speedText = try c.decodeIfPresent(String.self, forKey: .speedText)
        etaText = try c.decodeIfPresent(String.self, forKey: .etaText)
        detail = try c.decodeIfPresent(String.self, forKey: .detail)
        error = try c.decodeIfPresent(String.self, forKey: .error)
    }
}

struct RcloneTransferJob: Codable, Identifiable, Equatable {
    let id: String
    let session: String
    let direction: String
    let op: String
    let overwrite: Bool
    let sourceDir: String?
    let destDir: String
    let stage: String
    let total: Int
    let completed: Int
    let failed: Int
    let progress: Double
    let speedText: String?
    let etaText: String?
    let currentItem: String?
    let createdAt: String?
    let startedAt: String?
    let updatedAt: String?
    let finishedAt: String?
    let durationSec: Int64
    let error: String?
    let items: [RcloneTransferItem]

    var isActive: Bool {
        stage == "queued" || stage == "running"
    }

    var canRetry: Bool {
        stage == "failed" || stage == "partial" || stage == "cancelled"
    }

    var directionLabel: String {
        switch direction {
        case "local_to_rclone": return "本地 → 云盘"
        case "rclone_to_local": return "云盘 → 本地"
        default: return "云盘 → 云盘"
        }
    }

    enum CodingKeys: String, CodingKey {
        case id
        case session
        case direction
        case op
        case overwrite
        case sourceDir = "source_dir"
        case destDir = "dest_dir"
        case stage
        case total
        case completed
        case failed
        case progress
        case speedText = "speed_text"
        case etaText = "eta_text"
        case currentItem = "current_item"
        case createdAt = "created_at"
        case startedAt = "started_at"
        case updatedAt = "updated_at"
        case finishedAt = "finished_at"
        case durationSec = "duration_sec"
        case error
        case items
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        session = try c.decodeIfPresent(String.self, forKey: .session) ?? ""
        direction = try c.decodeIfPresent(String.self, forKey: .direction) ?? "local_to_rclone"
        op = try c.decodeIfPresent(String.self, forKey: .op) ?? "copy"
        overwrite = try c.decodeIfPresent(Bool.self, forKey: .overwrite) ?? false
        sourceDir = try c.decodeIfPresent(String.self, forKey: .sourceDir)
        destDir = try c.decodeIfPresent(String.self, forKey: .destDir) ?? ""
        stage = try c.decodeIfPresent(String.self, forKey: .stage) ?? "queued"
        total = try c.decodeIfPresent(Int.self, forKey: .total) ?? 0
        completed = try c.decodeIfPresent(Int.self, forKey: .completed) ?? 0
        failed = try c.decodeIfPresent(Int.self, forKey: .failed) ?? 0
        progress = try c.decodeIfPresent(Double.self, forKey: .progress) ?? 0
        speedText = try c.decodeIfPresent(String.self, forKey: .speedText)
        etaText = try c.decodeIfPresent(String.self, forKey: .etaText)
        currentItem = try c.decodeIfPresent(String.self, forKey: .currentItem)
        createdAt = try c.decodeIfPresent(String.self, forKey: .createdAt)
        startedAt = try c.decodeIfPresent(String.self, forKey: .startedAt)
        updatedAt = try c.decodeIfPresent(String.self, forKey: .updatedAt)
        finishedAt = try c.decodeIfPresent(String.self, forKey: .finishedAt)
        durationSec = try c.decodeIfPresent(Int64.self, forKey: .durationSec) ?? 0
        error = try c.decodeIfPresent(String.self, forKey: .error)
        items = try c.decodeIfPresent([RcloneTransferItem].self, forKey: .items) ?? []
    }
}

struct RcloneTransferListResponse: Codable {
    let transfers: [RcloneTransferJob]
}

struct RcloneTransferSubmitResponse: Codable {
    let transfer: RcloneTransferJob
}

struct RcloneTransferLogsResponse: Codable {
    let id: String
    let lines: [String]
}
