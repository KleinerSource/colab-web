import Foundation

enum DispatchMode: String, Codable, CaseIterable, Identifiable {
    case auto
    case pool
    case pinned

    var id: String { rawValue }

    var label: String {
        switch self {
        case .auto: return "自动分配"
        case .pool: return "自定义池"
        case .pinned: return "单节点"
        }
    }
}

enum SplitMode: String, Codable, CaseIterable, Identifiable {
    case split
    case singleBatch = "single_batch"

    var id: String { rawValue }

    var label: String {
        switch self {
        case .split: return "拆分为独立任务"
        case .singleBatch: return "合并为单节点批处理"
        }
    }
}

enum ManagedTaskState: String, Codable {
    case pending
    case paused
    case dispatching
    case running
    case succeeded
    case failed
    case cancelled

    var isQueued: Bool {
        self == .pending || self == .paused
    }

    var isActive: Bool {
        self == .dispatching || self == .running
    }

    var isTerminal: Bool {
        self == .succeeded || self == .failed || self == .cancelled
    }

    var label: String {
        switch self {
        case .pending: return "等待调度"
        case .paused: return "已暂停"
        case .dispatching: return "派发中"
        case .running: return "运行中"
        case .succeeded: return "已完成"
        case .failed: return "失败"
        case .cancelled: return "已取消"
        }
    }
}

struct TaskInputItem: Codable, Equatable, Hashable {
    var source: String
    var url: String?
    var fileName: String?
    var rclonePath: String?
    var path: String?
    var fileSizeBytes: Int64
    var mediaDurationSec: Double
    var frameCount: Int64
    var fps: Double
    var videoWidth: Int
    var videoHeight: Int
    var bitrateBps: Int64

    enum CodingKeys: String, CodingKey {
        case source
        case url
        case fileName = "file_name"
        case rclonePath = "rclone_path"
        case path
        case fileSizeBytes = "file_size_bytes"
        case mediaDurationSec = "media_duration_sec"
        case frameCount = "frame_count"
        case fps
        case videoWidth = "video_width"
        case videoHeight = "video_height"
        case bitrateBps = "bitrate_bps"
    }

    init(
        source: String,
        url: String? = nil,
        fileName: String? = nil,
        rclonePath: String? = nil,
        path: String? = nil,
        fileSizeBytes: Int64 = 0,
        mediaDurationSec: Double = 0,
        frameCount: Int64 = 0,
        fps: Double = 0,
        videoWidth: Int = 0,
        videoHeight: Int = 0,
        bitrateBps: Int64 = 0
    ) {
        self.source = source
        self.url = url
        self.fileName = fileName
        self.rclonePath = rclonePath
        self.path = path
        self.fileSizeBytes = fileSizeBytes
        self.mediaDurationSec = mediaDurationSec
        self.frameCount = frameCount
        self.fps = fps
        self.videoWidth = videoWidth
        self.videoHeight = videoHeight
        self.bitrateBps = bitrateBps
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        source = try c.decodeIfPresent(String.self, forKey: .source) ?? "remote"
        url = try c.decodeIfPresent(String.self, forKey: .url)
        fileName = try c.decodeIfPresent(String.self, forKey: .fileName)
        rclonePath = try c.decodeIfPresent(String.self, forKey: .rclonePath)
        path = try c.decodeIfPresent(String.self, forKey: .path)
        fileSizeBytes = try c.decodeIfPresent(Int64.self, forKey: .fileSizeBytes) ?? 0
        mediaDurationSec = try c.decodeIfPresent(Double.self, forKey: .mediaDurationSec) ?? 0
        frameCount = try c.decodeIfPresent(Int64.self, forKey: .frameCount) ?? 0
        fps = try c.decodeIfPresent(Double.self, forKey: .fps) ?? 0
        videoWidth = try c.decodeIfPresent(Int.self, forKey: .videoWidth) ?? 0
        videoHeight = try c.decodeIfPresent(Int.self, forKey: .videoHeight) ?? 0
        bitrateBps = try c.decodeIfPresent(Int64.self, forKey: .bitrateBps) ?? 0
    }

    var displayValue: String {
        url ?? rclonePath ?? path ?? fileName ?? "-"
    }
}

struct TaskSpec: Codable, Equatable, Hashable {
    var mode: String
    var model: String
    var modelLabel: String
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
    var localCopyDir: String
    var uploadSuffix: String
    var driveDest: String
    var outputPath: String
    var outputDir: String
    var outputPattern: String
    var gpuIndex: String
    var cleanupStagedInput: Bool

    init(
        mode: String = "run",
        model: String = "ltx-undistilled",
        modelLabel: String = "",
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
        localCopyDir: String = "",
        uploadSuffix: String = ".bin",
        driveDest: String = "gdrive:Jasna/output",
        outputPath: String = "",
        outputDir: String = "",
        outputPattern: String = "",
        gpuIndex: String = "",
        cleanupStagedInput: Bool = true
    ) {
        self.mode = mode
        self.model = model
        self.modelLabel = modelLabel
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
        self.localCopyDir = localCopyDir
        self.uploadSuffix = uploadSuffix
        self.driveDest = driveDest
        self.outputPath = outputPath
        self.outputDir = outputDir
        self.outputPattern = outputPattern
        self.gpuIndex = gpuIndex
        self.cleanupStagedInput = cleanupStagedInput
    }

    enum CodingKeys: String, CodingKey {
        case mode
        case model
        case modelLabel = "model_label"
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
        case localCopyDir = "local_copy_dir"
        case uploadSuffix = "upload_suffix"
        case driveDest = "drive_dest"
        case outputPath = "output_path"
        case outputDir = "output_dir"
        case outputPattern = "output_pattern"
        case gpuIndex = "gpu_index"
        case cleanupStagedInput = "cleanup_staged_input"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        mode = try c.decodeIfPresent(String.self, forKey: .mode) ?? "run"
        model = try c.decodeIfPresent(String.self, forKey: .model) ?? "ltx-undistilled"
        modelLabel = try c.decodeIfPresent(String.self, forKey: .modelLabel) ?? model
        outputFormat = try c.decodeIfPresent(String.self, forKey: .outputFormat) ?? "mp4"
        codec = try c.decodeIfPresent(String.self, forKey: .codec) ?? "hevc"
        cq = try c.decodeIfPresent(Int.self, forKey: .cq) ?? 20
        ltxFast = try c.decodeIfPresent(Bool.self, forKey: .ltxFast) ?? false
        ltxLargeCanvas = try c.decodeIfPresent(Bool.self, forKey: .ltxLargeCanvas) ?? false
        ltxOverlap = try c.decodeIfPresent(Int.self, forKey: .ltxOverlap) ?? 17
        ltxVaeEncoder = try c.decodeIfPresent(String.self, forKey: .ltxVaeEncoder) ?? "auto"
        ltxVaeDecoder = try c.decodeIfPresent(String.self, forKey: .ltxVaeDecoder) ?? "auto"
        ltxSeed = try c.decodeIfPresent(Int.self, forKey: .ltxSeed) ?? 0
        let decodedUpscale = (try c.decodeIfPresent(String.self, forKey: .upscale) ?? "none").trimmingCharacters(in: .whitespacesAndNewlines)
        upscale = decodedUpscale.isEmpty ? "none" : decodedUpscale
        let defaultUpscaleHeight = upscale.lowercased() == "none" ? 0 : 1080
        upscaleHeight = try c.decodeIfPresent(Int.self, forKey: .upscaleHeight) ?? defaultUpscaleHeight
        encoderSettings = try c.decodeIfPresent(String.self, forKey: .encoderSettings) ?? ""
        autoUpload = try c.decodeIfPresent(Bool.self, forKey: .autoUpload) ?? true
        uploadMode = try c.decodeIfPresent(String.self, forKey: .uploadMode) ?? "rclone"
        localCopyDir = try c.decodeIfPresent(String.self, forKey: .localCopyDir) ?? ""
        uploadSuffix = try c.decodeIfPresent(String.self, forKey: .uploadSuffix) ?? ""
        driveDest = try c.decodeIfPresent(String.self, forKey: .driveDest) ?? ""
        outputPath = try c.decodeIfPresent(String.self, forKey: .outputPath) ?? ""
        outputDir = try c.decodeIfPresent(String.self, forKey: .outputDir) ?? ""
        outputPattern = try c.decodeIfPresent(String.self, forKey: .outputPattern) ?? ""
        gpuIndex = try c.decodeIfPresent(String.self, forKey: .gpuIndex) ?? ""
        cleanupStagedInput = try c.decodeIfPresent(Bool.self, forKey: .cleanupStagedInput) ?? true
    }
}

struct DispatchPolicy: Codable, Equatable, Hashable {
    var mode: String
    var targetNode: String
    var targetGPU: String
    var targetKeyId: String
    var candidateNodes: [String]
    var allowAutoReassign: Bool
    var maxRetries: Int

    enum CodingKeys: String, CodingKey {
        case mode
        case targetNode = "target_node"
        case targetGPU = "target_gpu"
        case targetKeyId = "target_key_id"
        case candidateNodes = "candidate_nodes"
        case allowAutoReassign = "allow_auto_reassign"
        case maxRetries = "max_retries"
    }

    init(
        mode: String = "auto",
        targetNode: String = "",
        targetGPU: String = "",
        candidateNodes: [String] = [],
        allowAutoReassign: Bool = true,
        maxRetries: Int = 2,
        targetKeyId: String = ""
    ) {
        self.mode = mode
        self.targetNode = targetNode
        self.targetGPU = targetGPU
        self.targetKeyId = targetKeyId
        self.candidateNodes = candidateNodes
        self.allowAutoReassign = allowAutoReassign
        self.maxRetries = maxRetries
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        mode = try c.decodeIfPresent(String.self, forKey: .mode) ?? "auto"
        targetNode = try c.decodeIfPresent(String.self, forKey: .targetNode) ?? ""
        targetGPU = try c.decodeIfPresent(String.self, forKey: .targetGPU) ?? ""
        targetKeyId = try c.decodeIfPresent(String.self, forKey: .targetKeyId) ?? ""
        candidateNodes = try c.decodeIfPresent([String].self, forKey: .candidateNodes) ?? []
        allowAutoReassign = try c.decodeIfPresent(Bool.self, forKey: .allowAutoReassign) ?? true
        maxRetries = try c.decodeIfPresent(Int.self, forKey: .maxRetries) ?? 2
    }
}

struct TaskAttempt: Codable, Equatable, Hashable, Identifiable {
    var id: Int { attempt }
    let attempt: Int
    let nodeKey: String
    let nodeName: String
    let provider: String
    let gpuIndex: String
    let assignedKeyId: String
    let assignedKeyName: String
    let remoteTaskId: String
    let startedAt: String
    let finishedAt: String?
    let status: String
    let error: String?
    let durationSec: Double

    enum CodingKeys: String, CodingKey {
        case attempt
        case nodeKey = "node_key"
        case nodeName = "node_name"
        case provider
        case gpuIndex = "gpu_index"
        case assignedKeyId = "assigned_key_id"
        case assignedKeyName = "assigned_key_name"
        case remoteTaskId = "remote_task_id"
        case startedAt = "started_at"
        case finishedAt = "finished_at"
        case status
        case error
        case durationSec = "duration_sec"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        attempt = try c.decodeIfPresent(Int.self, forKey: .attempt) ?? 1
        nodeKey = try c.decodeIfPresent(String.self, forKey: .nodeKey) ?? ""
        nodeName = try c.decodeIfPresent(String.self, forKey: .nodeName) ?? nodeKey
        provider = try c.decodeIfPresent(String.self, forKey: .provider) ?? ""
        gpuIndex = try c.decodeIfPresent(String.self, forKey: .gpuIndex) ?? ""
        assignedKeyId = try c.decodeIfPresent(String.self, forKey: .assignedKeyId) ?? ""
        assignedKeyName = try c.decodeIfPresent(String.self, forKey: .assignedKeyName) ?? ""
        remoteTaskId = try c.decodeIfPresent(String.self, forKey: .remoteTaskId) ?? ""
        startedAt = try c.decodeIfPresent(String.self, forKey: .startedAt) ?? ""
        finishedAt = try c.decodeIfPresent(String.self, forKey: .finishedAt)
        status = try c.decodeIfPresent(String.self, forKey: .status) ?? "running"
        error = try c.decodeIfPresent(String.self, forKey: .error)
        durationSec = try c.decodeIfPresent(Double.self, forKey: .durationSec) ?? 0
    }
}

struct ManagedTask: Codable, Identifiable, Equatable, Hashable {
    let id: String
    let title: String
    let batchId: String
    let batchName: String
    let batchIndex: Int
    let batchTotal: Int
    let inputSource: String
    let inputItem: TaskInputItem?
    let inputItems: [TaskInputItem]
    let inputDir: String
    let fileSizeBytes: Int64
    let mediaDurationSec: Double
    let frameCount: Int64
    let fps: Double
    let videoWidth: Int
    let videoHeight: Int
    let bitrateBps: Int64
    let outputMedia: OutputMediaInfo?
    let spec: TaskSpec
    let dispatch: DispatchPolicy
    let state: ManagedTaskState
    let queueOrder: Int
    let priority: Int
    let waitReason: String?
    let assignedNode: String
    let assignedNodeName: String
    let assignedProvider: String
    let assignedGPU: String
    let assignedKeyId: String
    let assignedKeyName: String
    let remoteTaskId: String
    let stage: String
    let lastStage: String?
    let stages: [JasnaStageStep]
    let progress: Double
    let progressText: String?
    let needsConfirm: Bool
    let confirmPrompt: String?
    let tmuxAlive: Bool
    let outputPath: String?
    let remotePath: String?
    let effectiveUploadMode: String?
    let effectiveUploadDest: String?
    let effectiveUploadSuffix: String?
    let totalItems: Int
    let completedItems: Int
    let failedItems: Int
    let currentItemIndex: Int
    let currentItemName: String?
    let items: [JasnaTaskItemStatus]
    let resumable: Bool
    let hasResumeCache: Bool
    let resumeCount: Int
    let retryCount: Int
    let error: String?
    let exitCode: Int
    let attempts: [TaskAttempt]
    let external: Bool
    let createdAt: String
    let queuedAt: String?
    let dispatchedAt: String?
    let startedAt: String?
    let updatedAt: String
    let finishedAt: String?
    let durationSec: Double

    enum CodingKeys: String, CodingKey {
        case id
        case title
        case batchId = "batch_id"
        case batchName = "batch_name"
        case batchIndex = "batch_index"
        case batchTotal = "batch_total"
        case inputSource = "input_source"
        case inputItem = "input_item"
        case inputItems = "input_items"
        case inputDir = "input_dir"
        case fileSizeBytes = "file_size_bytes"
        case mediaDurationSec = "media_duration_sec"
        case frameCount = "frame_count"
        case fps
        case videoWidth = "video_width"
        case videoHeight = "video_height"
        case bitrateBps = "bitrate_bps"
        case outputMedia = "output_media"
        case spec
        case dispatch
        case state
        case queueOrder = "queue_order"
        case priority
        case waitReason = "wait_reason"
        case assignedNode = "assigned_node"
        case assignedNodeName = "assigned_node_name"
        case assignedProvider = "assigned_provider"
        case assignedGPU = "assigned_gpu"
        case assignedKeyId = "assigned_key_id"
        case assignedKeyName = "assigned_key_name"
        case remoteTaskId = "remote_task_id"
        case stage
        case lastStage = "last_stage"
        case stages
        case progress
        case progressText = "progress_text"
        case needsConfirm = "needs_confirm"
        case confirmPrompt = "confirm_prompt"
        case tmuxAlive = "tmux_alive"
        case outputPath = "output_path"
        case remotePath = "remote_path"
        case effectiveUploadMode = "effective_upload_mode"
        case effectiveUploadDest = "effective_upload_dest"
        case effectiveUploadSuffix = "effective_upload_suffix"
        case totalItems = "total_items"
        case completedItems = "completed_items"
        case failedItems = "failed_items"
        case currentItemIndex = "current_item_index"
        case currentItemName = "current_item_name"
        case items
        case resumable
        case hasResumeCache = "has_resume_cache"
        case resumeCount = "resume_count"
        case retryCount = "retry_count"
        case error
        case exitCode = "exit_code"
        case attempts
        case external
        case createdAt = "created_at"
        case queuedAt = "queued_at"
        case dispatchedAt = "dispatched_at"
        case startedAt = "started_at"
        case updatedAt = "updated_at"
        case finishedAt = "finished_at"
        case durationSec = "duration_sec"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? id
        batchId = try c.decodeIfPresent(String.self, forKey: .batchId) ?? ""
        batchName = try c.decodeIfPresent(String.self, forKey: .batchName) ?? ""
        batchIndex = try c.decodeIfPresent(Int.self, forKey: .batchIndex) ?? 0
        batchTotal = try c.decodeIfPresent(Int.self, forKey: .batchTotal) ?? 0
        inputSource = try c.decodeIfPresent(String.self, forKey: .inputSource) ?? "remote"
        inputItem = try c.decodeIfPresent(TaskInputItem.self, forKey: .inputItem)
        inputItems = try c.decodeIfPresent([TaskInputItem].self, forKey: .inputItems) ?? []
        inputDir = try c.decodeIfPresent(String.self, forKey: .inputDir) ?? ""
        fileSizeBytes = try c.decodeIfPresent(Int64.self, forKey: .fileSizeBytes) ?? 0
        mediaDurationSec = try c.decodeIfPresent(Double.self, forKey: .mediaDurationSec) ?? 0
        frameCount = try c.decodeIfPresent(Int64.self, forKey: .frameCount) ?? 0
        fps = try c.decodeIfPresent(Double.self, forKey: .fps) ?? 0
        videoWidth = try c.decodeIfPresent(Int.self, forKey: .videoWidth) ?? 0
        videoHeight = try c.decodeIfPresent(Int.self, forKey: .videoHeight) ?? 0
        bitrateBps = try c.decodeIfPresent(Int64.self, forKey: .bitrateBps) ?? 0
        outputMedia = try c.decodeIfPresent(OutputMediaInfo.self, forKey: .outputMedia)
        spec = try c.decode(TaskSpec.self, forKey: .spec)
        dispatch = try c.decodeIfPresent(DispatchPolicy.self, forKey: .dispatch) ?? DispatchPolicy()
        let rawState = try c.decodeIfPresent(String.self, forKey: .state) ?? "pending"
        state = ManagedTaskState(rawValue: rawState) ?? .pending
        queueOrder = try c.decodeIfPresent(Int.self, forKey: .queueOrder) ?? 0
        priority = try c.decodeIfPresent(Int.self, forKey: .priority) ?? 0
        waitReason = try c.decodeIfPresent(String.self, forKey: .waitReason)
        assignedNode = try c.decodeIfPresent(String.self, forKey: .assignedNode) ?? ""
        assignedNodeName = try c.decodeIfPresent(String.self, forKey: .assignedNodeName) ?? assignedNode
        assignedProvider = try c.decodeIfPresent(String.self, forKey: .assignedProvider) ?? ""
        assignedGPU = try c.decodeIfPresent(String.self, forKey: .assignedGPU) ?? ""
        assignedKeyId = try c.decodeIfPresent(String.self, forKey: .assignedKeyId) ?? ""
        assignedKeyName = try c.decodeIfPresent(String.self, forKey: .assignedKeyName) ?? ""
        remoteTaskId = try c.decodeIfPresent(String.self, forKey: .remoteTaskId) ?? ""
        stage = try c.decodeIfPresent(String.self, forKey: .stage) ?? ""
        lastStage = try c.decodeIfPresent(String.self, forKey: .lastStage)
        stages = try c.decodeIfPresent([JasnaStageStep].self, forKey: .stages) ?? []
        progress = try c.decodeIfPresent(Double.self, forKey: .progress) ?? 0
        progressText = try c.decodeIfPresent(String.self, forKey: .progressText)
        needsConfirm = try c.decodeIfPresent(Bool.self, forKey: .needsConfirm) ?? false
        confirmPrompt = try c.decodeIfPresent(String.self, forKey: .confirmPrompt)
        tmuxAlive = try c.decodeIfPresent(Bool.self, forKey: .tmuxAlive) ?? false
        outputPath = try c.decodeIfPresent(String.self, forKey: .outputPath)
        remotePath = try c.decodeIfPresent(String.self, forKey: .remotePath)
        effectiveUploadMode = try c.decodeIfPresent(String.self, forKey: .effectiveUploadMode)
        effectiveUploadDest = try c.decodeIfPresent(String.self, forKey: .effectiveUploadDest)
        effectiveUploadSuffix = try c.decodeIfPresent(String.self, forKey: .effectiveUploadSuffix)
        totalItems = try c.decodeIfPresent(Int.self, forKey: .totalItems) ?? 0
        completedItems = try c.decodeIfPresent(Int.self, forKey: .completedItems) ?? 0
        failedItems = try c.decodeIfPresent(Int.self, forKey: .failedItems) ?? 0
        currentItemIndex = try c.decodeIfPresent(Int.self, forKey: .currentItemIndex) ?? 0
        currentItemName = try c.decodeIfPresent(String.self, forKey: .currentItemName)
        items = try c.decodeIfPresent([JasnaTaskItemStatus].self, forKey: .items) ?? []
        resumable = try c.decodeIfPresent(Bool.self, forKey: .resumable) ?? false
        hasResumeCache = try c.decodeIfPresent(Bool.self, forKey: .hasResumeCache) ?? false
        resumeCount = try c.decodeIfPresent(Int.self, forKey: .resumeCount) ?? 0
        retryCount = try c.decodeIfPresent(Int.self, forKey: .retryCount) ?? 0
        error = try c.decodeIfPresent(String.self, forKey: .error)
        exitCode = try c.decodeIfPresent(Int.self, forKey: .exitCode) ?? 0
        attempts = try c.decodeIfPresent([TaskAttempt].self, forKey: .attempts) ?? []
        external = try c.decodeIfPresent(Bool.self, forKey: .external) ?? false
        createdAt = try c.decodeIfPresent(String.self, forKey: .createdAt) ?? ""
        queuedAt = try c.decodeIfPresent(String.self, forKey: .queuedAt)
        dispatchedAt = try c.decodeIfPresent(String.self, forKey: .dispatchedAt)
        startedAt = try c.decodeIfPresent(String.self, forKey: .startedAt)
        updatedAt = try c.decodeIfPresent(String.self, forKey: .updatedAt) ?? ""
        finishedAt = try c.decodeIfPresent(String.self, forKey: .finishedAt)
        durationSec = try c.decodeIfPresent(Double.self, forKey: .durationSec) ?? 0
    }

    var effectiveStage: String {
        if !stage.isEmpty { return stage }
        switch state {
        case .pending, .paused: return "waiting"
        case .dispatching: return "queued"
        case .running: return "scanning"
        case .succeeded: return "succeeded"
        case .failed: return "failed"
        case .cancelled: return "cancelled"
        }
    }

    var canResumeInPlace: Bool {
        if resumable { return true }
        return (state == .failed || state == .cancelled) && !assignedNode.isEmpty && !remoteTaskId.isEmpty
    }

    var usesNodeLocalInput: Bool {
        if inputSource == "remote" || inputSource == "dir" { return true }
        if inputItem?.source == "remote" { return true }
        return inputItems.contains(where: { $0.source == "remote" })
    }
}

enum JasnaUploadPathFormatter {
    static func resolveTargetPath(
        destDir: String,
        outputPath: String?,
        outputDir: String? = nil,
        uploadSuffix: String?,
        inputSource: String?
    ) -> String {
        var cleanDest = destDir.trimmingCharacters(in: .whitespacesAndNewlines)
        while cleanDest.hasSuffix("/") {
            cleanDest.removeLast()
        }
        guard !cleanDest.isEmpty else { return "" }
        let srcLow = (inputSource ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if srcLow == "batch" || srcLow == "dir" {
            return cleanDest
        }

        var cleanOut = (outputPath ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        while cleanOut.hasSuffix("/") || cleanOut.hasSuffix("\\") {
            cleanOut.removeLast()
        }
        var cleanOutDir = (outputDir ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        while cleanOutDir.hasSuffix("/") || cleanOutDir.hasSuffix("\\") {
            cleanOutDir.removeLast()
        }
        guard !cleanOut.isEmpty, cleanOutDir.isEmpty || cleanOut != cleanOutDir else {
            return cleanDest
        }

        let baseName: String
        if let sepIdx = cleanOut.lastIndex(where: { $0 == "/" || $0 == "\\" }) {
            baseName = String(cleanOut[cleanOut.index(after: sepIdx)...])
        } else {
            baseName = cleanOut
        }
        guard !baseName.isEmpty, baseName != ".", baseName != ".." else {
            return cleanDest
        }

        let uploadName: String
        let rawSuf = (uploadSuffix ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !rawSuf.isEmpty {
            let suf = rawSuf.hasPrefix(".") ? rawSuf : "." + rawSuf
            if baseName != suf && baseName.hasSuffix(suf) {
                uploadName = baseName
            } else if baseName.hasPrefix(".") && !baseName.dropFirst().contains(".") {
                uploadName = baseName + suf
            } else if let dotIdx = baseName.lastIndex(of: ".") {
                uploadName = String(baseName[..<dotIdx]) + suf
            } else {
                uploadName = baseName + suf
            }
        } else {
            uploadName = baseName
        }

        if cleanDest.hasSuffix("/" + uploadName) || cleanDest.hasSuffix(":" + uploadName) {
            return cleanDest
        }
        if cleanDest.hasSuffix(":") {
            return cleanDest + uploadName
        }
        return cleanDest + "/" + uploadName
    }
}

struct NodeScheduleCandidate: Codable, Identifiable, Equatable, Hashable {
    var id: String { nodeKey }
    let nodeKey: String
    let name: String
    let provider: String
    let accountId: String?
    let accountName: String?
    let accountColor: String?
    let status: String
    let online: Bool
    let overviewReady: Bool
    let jasnaInstalled: Bool
    let jasnaVersion: String?
    let activated: Bool
    let activatedKeyIds: [String]
    let activatedKeyNames: [String]
    let legacyActivated: Bool
    let keyBlockedReason: String?
    let workerVersion: String?
    let supportsStaging: Bool
    let deployBusy: Bool
    let deployStage: String?
    let deployStep: String?
    let deployProgress: Double
    let deployProgressText: String?
    let deployError: String?
    let deployNeedsConfirm: Bool
    let rcloneInstalled: Bool
    let rcloneReady: Bool
    let rcloneQuota: RcloneQuota?
    let storageTargets: [StorageTargetCapacity]?
    let driveMounted: Bool
    let autoUpload: Bool?
    let uploadMode: String?
    let diskUsedGB: Double?
    let diskTotalGB: Double?
    let diskFreeGB: Double
    let disks: [DiskMountInfo]
    let workDir: String?
    let downloadDir: String?
    let outputDir: String?
    let gpuCount: Int
    let gpus: [JasnaGPUStatus]
    let activeSlots: Int
    let inFlightSlots: Int
    let autoDispatchLimit: Int
    let maxConcurrent: Int
    let freeSlots: Int
    let runningTaskCount: Int
    let runningTaskLabel: String
    let eligibleForRun: Bool
    let eligibleForTrial: Bool
    let dispatchDisabled: Bool
    let ineligibleReasons: [String]
    let licenseCooldownUntil: String?
    let colabDeviceType: String?
    let colabRemainingHours: Double?
    let colabDispatchMinHours: Double?
    let colabDispatchMinMinutes: Int?
    let colabDispatchBlocked: Bool
    let colabDispatchBlockReason: String?
    let score: Double

    enum CodingKeys: String, CodingKey {
        case nodeKey = "node_key"
        case name
        case provider
        case accountId = "account_id"
        case accountName = "account_name"
        case accountColor = "account_color"
        case status
        case online
        case overviewReady = "overview_ready"
        case jasnaInstalled = "jasna_installed"
        case jasnaVersion = "jasna_version"
        case activated
        case activatedKeyIds = "activated_key_ids"
        case activatedKeyNames = "activated_key_names"
        case legacyActivated = "legacy_activated"
        case keyBlockedReason = "key_blocked_reason"
        case workerVersion = "worker_version"
        case supportsStaging = "supports_staging"
        case deployBusy = "deploy_busy"
        case deployStage = "deploy_stage"
        case deployStep = "deploy_step"
        case deployProgress = "deploy_progress"
        case deployProgressText = "deploy_progress_text"
        case deployError = "deploy_error"
        case deployNeedsConfirm = "deploy_needs_confirm"
        case rcloneInstalled = "rclone_installed"
        case rcloneReady = "rclone_ready"
        case rcloneQuota = "rclone_quota"
        case storageTargets = "storage_targets"
        case driveMounted = "drive_mounted"
        case autoUpload = "auto_upload"
        case uploadMode = "upload_mode"
        case diskUsedGB = "disk_used_gb"
        case diskTotalGB = "disk_total_gb"
        case diskFreeGB = "disk_free_gb"
        case disks
        case workDir = "work_dir"
        case downloadDir = "download_dir"
        case outputDir = "output_dir"
        case gpuCount = "gpu_count"
        case gpus
        case activeSlots = "active_slots"
        case inFlightSlots = "in_flight_slots"
        case autoDispatchLimit = "auto_dispatch_limit"
        case maxConcurrent = "max_concurrent"
        case freeSlots = "free_slots"
        case runningTaskCount = "running_task_count"
        case runningTaskLabel = "running_task_label"
        case eligibleForRun = "eligible_for_run"
        case eligibleForTrial = "eligible_for_trial"
        case dispatchDisabled = "dispatch_disabled"
        case ineligibleReasons = "ineligible_reasons"
        case licenseCooldownUntil = "license_cooldown_until"
        case colabDeviceType = "colab_device_type"
        case colabRemainingHours = "colab_remaining_hours"
        case colabDispatchMinHours = "colab_dispatch_min_hours"
        case colabDispatchMinMinutes = "colab_dispatch_min_minutes"
        case colabDispatchBlocked = "colab_dispatch_blocked"
        case colabDispatchBlockReason = "colab_dispatch_block_reason"
        case score
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        nodeKey = try c.decode(String.self, forKey: .nodeKey)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? nodeKey
        provider = try c.decodeIfPresent(String.self, forKey: .provider) ?? ""
        accountId = try c.decodeIfPresent(String.self, forKey: .accountId)
        accountName = try c.decodeIfPresent(String.self, forKey: .accountName)
        accountColor = try c.decodeIfPresent(String.self, forKey: .accountColor)
        status = try c.decodeIfPresent(String.self, forKey: .status) ?? ""
        online = try c.decodeIfPresent(Bool.self, forKey: .online) ?? false
        overviewReady = try c.decodeIfPresent(Bool.self, forKey: .overviewReady) ?? false
        jasnaInstalled = try c.decodeIfPresent(Bool.self, forKey: .jasnaInstalled) ?? false
        jasnaVersion = try c.decodeIfPresent(String.self, forKey: .jasnaVersion)
        activated = try c.decodeIfPresent(Bool.self, forKey: .activated) ?? false
        activatedKeyIds = try c.decodeIfPresent([String].self, forKey: .activatedKeyIds) ?? []
        activatedKeyNames = try c.decodeIfPresent([String].self, forKey: .activatedKeyNames) ?? []
        legacyActivated = try c.decodeIfPresent(Bool.self, forKey: .legacyActivated) ?? false
        keyBlockedReason = try c.decodeIfPresent(String.self, forKey: .keyBlockedReason)
        workerVersion = try c.decodeIfPresent(String.self, forKey: .workerVersion)
        supportsStaging = try c.decodeIfPresent(Bool.self, forKey: .supportsStaging) ?? false
        deployBusy = try c.decodeIfPresent(Bool.self, forKey: .deployBusy) ?? false
        deployStage = try c.decodeIfPresent(String.self, forKey: .deployStage)
        deployStep = try c.decodeIfPresent(String.self, forKey: .deployStep)
        deployProgress = try c.decodeIfPresent(Double.self, forKey: .deployProgress) ?? 0
        deployProgressText = try c.decodeIfPresent(String.self, forKey: .deployProgressText)
        deployError = try c.decodeIfPresent(String.self, forKey: .deployError)
        deployNeedsConfirm = try c.decodeIfPresent(Bool.self, forKey: .deployNeedsConfirm) ?? false
        rcloneInstalled = try c.decodeIfPresent(Bool.self, forKey: .rcloneInstalled) ?? false
        rcloneReady = try c.decodeIfPresent(Bool.self, forKey: .rcloneReady) ?? false
        rcloneQuota = try c.decodeIfPresent(RcloneQuota.self, forKey: .rcloneQuota)
        storageTargets = try c.decodeIfPresent([StorageTargetCapacity].self, forKey: .storageTargets)
        driveMounted = try c.decodeIfPresent(Bool.self, forKey: .driveMounted) ?? false
        autoUpload = try c.decodeIfPresent(Bool.self, forKey: .autoUpload)
        uploadMode = try c.decodeIfPresent(String.self, forKey: .uploadMode)
        diskUsedGB = try c.decodeIfPresent(Double.self, forKey: .diskUsedGB)
        diskTotalGB = try c.decodeIfPresent(Double.self, forKey: .diskTotalGB)
        diskFreeGB = try c.decodeIfPresent(Double.self, forKey: .diskFreeGB) ?? 0
        disks = try c.decodeIfPresent([DiskMountInfo].self, forKey: .disks) ?? []
        workDir = try c.decodeIfPresent(String.self, forKey: .workDir)
        downloadDir = try c.decodeIfPresent(String.self, forKey: .downloadDir)
        outputDir = try c.decodeIfPresent(String.self, forKey: .outputDir)
        gpuCount = try c.decodeIfPresent(Int.self, forKey: .gpuCount) ?? 0
        gpus = try c.decodeIfPresent([JasnaGPUStatus].self, forKey: .gpus) ?? []
        activeSlots = try c.decodeIfPresent(Int.self, forKey: .activeSlots) ?? 0
        inFlightSlots = try c.decodeIfPresent(Int.self, forKey: .inFlightSlots) ?? 0
        autoDispatchLimit = try c.decodeIfPresent(Int.self, forKey: .autoDispatchLimit) ?? 1
        maxConcurrent = try c.decodeIfPresent(Int.self, forKey: .maxConcurrent) ?? 1
        freeSlots = try c.decodeIfPresent(Int.self, forKey: .freeSlots) ?? 0
        runningTaskCount = try c.decodeIfPresent(Int.self, forKey: .runningTaskCount) ?? 0
        runningTaskLabel = try c.decodeIfPresent(String.self, forKey: .runningTaskLabel) ?? ""
        eligibleForRun = try c.decodeIfPresent(Bool.self, forKey: .eligibleForRun) ?? false
        eligibleForTrial = try c.decodeIfPresent(Bool.self, forKey: .eligibleForTrial) ?? false
        dispatchDisabled = try c.decodeIfPresent(Bool.self, forKey: .dispatchDisabled) ?? false
        ineligibleReasons = try c.decodeIfPresent([String].self, forKey: .ineligibleReasons) ?? []
        licenseCooldownUntil = try c.decodeIfPresent(String.self, forKey: .licenseCooldownUntil)
        colabDeviceType = try c.decodeIfPresent(String.self, forKey: .colabDeviceType)
        colabRemainingHours = try c.decodeIfPresent(Double.self, forKey: .colabRemainingHours)
        colabDispatchMinHours = try c.decodeIfPresent(Double.self, forKey: .colabDispatchMinHours)
        colabDispatchMinMinutes = try c.decodeIfPresent(Int.self, forKey: .colabDispatchMinMinutes)
        colabDispatchBlocked = try c.decodeIfPresent(Bool.self, forKey: .colabDispatchBlocked) ?? false
        colabDispatchBlockReason = try c.decodeIfPresent(String.self, forKey: .colabDispatchBlockReason)
        score = try c.decodeIfPresent(Double.self, forKey: .score) ?? 0
    }

    var validDisks: [DiskMountInfo] {
        disks.filter { $0.totalGB > 0 }
    }

    var hasMultiDisk: Bool {
        validDisks.count > 1
    }

    var effectiveDiskFreeGB: Double {
        if hasMultiDisk {
            return validDisks.reduce(0.0) { $0 + max(0, $1.freeGB) }
        }
        return max(0, validDisks.first?.freeGB ?? diskFreeGB)
    }

    var effectiveDiskTotalGB: Double {
        if hasMultiDisk {
            return validDisks.reduce(0.0) { $0 + max(0, $1.totalGB) }
        }
        return max(0, validDisks.first?.totalGB ?? diskTotalGB ?? 0)
    }

    var effectiveDiskUsedGB: Double {
        if hasMultiDisk {
            return validDisks.reduce(0.0) { $0 + max(0, $1.usedGB) }
        }
        if let first = validDisks.first {
            return max(0, first.usedGB)
        }
        if let used = diskUsedGB {
            return max(0, used)
        }
        let total = max(0, diskTotalGB ?? 0)
        return total > 0 ? max(0, total - max(0, diskFreeGB)) : 0
    }

    var isDiskLow: Bool {
        if diskFreeGB > 0 && diskFreeGB < 10 {
            return true
        }
        let total = effectiveDiskTotalGB
        return total > 0 && (effectiveDiskUsedGB / total) >= 0.85
    }

    var isUploadDisabled: Bool {
        if autoUpload == false {
            return true
        }
        return (uploadMode ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "none"
    }

    var compactDiskTotalText: String {
        let total = effectiveDiskTotalGB
        if total > 0 {
            return Self.formatCompactDiskGB(total)
        }
        let free = effectiveDiskFreeGB
        if free > 0 {
            return Self.formatCompactDiskGB(free)
        }
        return "--"
    }

    var compactDiskSummaryText: String {
        compactDiskTotalText
    }

    var resolvedStorageDisk: LocalStorageDiskSummary? {
        let outputMount = StorageTargetCapacity.resolveOutputDiskMount(
            outputDir: outputDir,
            username: nil,
            disks: validDisks
        )
        let matchedDisk: DiskMountInfo? = {
            if let mp = outputMount,
               let found = validDisks.first(where: { StorageTargetCapacity.cleanMountPath($0.mountPoint) == mp }) {
                return found
            }
            if let primary = validDisks.first(where: { $0.isPrimary == true }) {
                return primary
            }
            return validDisks.first
        }()

        let used = matchedDisk.map { max(0, $0.usedGB) } ?? effectiveDiskUsedGB
        let total = matchedDisk.map { max(0, $0.totalGB) } ?? effectiveDiskTotalGB
        let free = matchedDisk.map { max(0, $0.freeGB) } ?? effectiveDiskFreeGB
        guard total > 0 || free > 0 else { return nil }

        let cleanedMount = StorageTargetCapacity.cleanMountPath(matchedDisk?.mountPoint ?? outputMount)
        let trimmedOutput = (outputDir ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let displayTarget: String
        if !cleanedMount.isEmpty && cleanedMount != "/" {
            displayTarget = cleanedMount
        } else if !trimmedOutput.isEmpty {
            displayTarget = trimmedOutput
        } else if !cleanedMount.isEmpty {
            displayTarget = cleanedMount
        } else {
            displayTarget = "/"
        }

        let ratio = total > 0 ? min(1.0, max(0.0, used / total)) : 0
        let isCritical = ratio >= 0.95
        let isLow = ratio >= 0.85 || (free > 0 && free < 10)
        let valueText: String
        if total > 0 {
            valueText = "\(Self.formatCompactDiskGB(used))/\(Self.formatCompactDiskGB(total)) (剩\(Self.formatCompactDiskGB(free)))"
        } else {
            valueText = "剩\(Self.formatCompactDiskGB(free))"
        }
        return LocalStorageDiskSummary(
            displayTarget: displayTarget,
            compactValueText: valueText,
            usageRatio: ratio,
            isCritical: isCritical,
            isLow: isLow
        )
    }

    static func formatCompactDiskGB(_ gb: Double) -> String {
        guard gb.isFinite else { return "0G" }
        let safe = max(0, gb)
        if safe >= 1024 {
            return String(format: "%.1fT", safe / 1024.0)
        }
        return "\(Int(safe.rounded()))G"
    }
}

struct LocalStorageDiskSummary: Equatable {
    let displayTarget: String
    let compactValueText: String
    let usageRatio: Double
    let isCritical: Bool
    let isLow: Bool
}

struct TaskPoolSummary: Codable, Equatable {
    let total: Int
    let pending: Int
    let paused: Int
    let dispatching: Int
    let running: Int
    let succeeded: Int
    let failed: Int
    let cancelled: Int
    let readyNodes: Int
    let totalNodes: Int
    let freeSlots: Int

    enum CodingKeys: String, CodingKey {
        case total
        case pending
        case paused
        case dispatching
        case running
        case succeeded
        case failed
        case cancelled
        case readyNodes = "ready_nodes"
        case totalNodes = "total_nodes"
        case freeSlots = "free_slots"
    }

    init(
        total: Int = 0,
        pending: Int = 0,
        paused: Int = 0,
        dispatching: Int = 0,
        running: Int = 0,
        succeeded: Int = 0,
        failed: Int = 0,
        cancelled: Int = 0,
        readyNodes: Int = 0,
        totalNodes: Int = 0,
        freeSlots: Int = 0
    ) {
        self.total = total
        self.pending = pending
        self.paused = paused
        self.dispatching = dispatching
        self.running = running
        self.succeeded = succeeded
        self.failed = failed
        self.cancelled = cancelled
        self.readyNodes = readyNodes
        self.totalNodes = totalNodes
        self.freeSlots = freeSlots
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        total = try c.decodeIfPresent(Int.self, forKey: .total) ?? 0
        pending = try c.decodeIfPresent(Int.self, forKey: .pending) ?? 0
        paused = try c.decodeIfPresent(Int.self, forKey: .paused) ?? 0
        dispatching = try c.decodeIfPresent(Int.self, forKey: .dispatching) ?? 0
        running = try c.decodeIfPresent(Int.self, forKey: .running) ?? 0
        succeeded = try c.decodeIfPresent(Int.self, forKey: .succeeded) ?? 0
        failed = try c.decodeIfPresent(Int.self, forKey: .failed) ?? 0
        cancelled = try c.decodeIfPresent(Int.self, forKey: .cancelled) ?? 0
        readyNodes = try c.decodeIfPresent(Int.self, forKey: .readyNodes) ?? 0
        totalNodes = try c.decodeIfPresent(Int.self, forKey: .totalNodes) ?? 0
        freeSlots = try c.decodeIfPresent(Int.self, forKey: .freeSlots) ?? 0
    }
}

struct TaskPoolSnapshot: Codable, Equatable {
    let tasks: [ManagedTask]
    let summary: TaskPoolSummary
    let nodes: [NodeScheduleCandidate]
    let updatedAt: String

    enum CodingKeys: String, CodingKey {
        case tasks
        case summary
        case nodes
        case updatedAt = "updated_at"
    }

    init(
        tasks: [ManagedTask] = [],
        summary: TaskPoolSummary = TaskPoolSummary(),
        nodes: [NodeScheduleCandidate] = [],
        updatedAt: String = ""
    ) {
        self.tasks = tasks
        self.summary = summary
        self.nodes = nodes
        self.updatedAt = updatedAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        tasks = try c.decodeIfPresent([ManagedTask].self, forKey: .tasks) ?? []
        summary = try c.decodeIfPresent(TaskPoolSummary.self, forKey: .summary) ?? TaskPoolSummary()
        nodes = try c.decodeIfPresent([NodeScheduleCandidate].self, forKey: .nodes) ?? []
        updatedAt = try c.decodeIfPresent(String.self, forKey: .updatedAt) ?? ""
    }

    func hasSameContent(as other: TaskPoolSnapshot) -> Bool {
        tasks == other.tasks &&
            summary == other.summary &&
            nodes == other.nodes
    }
}

struct PublishTasksRequest: Encodable {
    let title: String?
    let batchName: String?
    let splitMode: String?
    let inputSource: String
    let urls: [String]?
    let inputs: [TaskInputItem]?
    let inputPath: String?
    let inputPaths: [String]?
    let inputDir: String?
    let mode: String
    let model: String
    let outputFormat: String?
    let codec: String?
    let cq: Int?
    let ltxFast: Bool?
    let ltxLargeCanvas: Bool?
    let ltxOverlap: Int?
    let ltxVaeEncoder: String?
    let ltxVaeDecoder: String?
    let ltxSeed: Int?
    let upscale: String?
    let upscaleHeight: Int?
    let encoderSettings: String?
    let autoUpload: Bool?
    let uploadMode: String?
    let localCopyDir: String?
    let uploadSuffix: String?
    let driveDest: String?
    let outputPath: String?
    let outputDir: String?
    let outputPattern: String?
    let cleanupStagedInput: Bool?
    let dispatch: DispatchPolicy

    enum CodingKeys: String, CodingKey {
        case title
        case batchName = "batch_name"
        case splitMode = "split_mode"
        case inputSource = "input_source"
        case urls
        case inputs
        case inputPath = "input_path"
        case inputPaths = "input_paths"
        case inputDir = "input_dir"
        case mode
        case model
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
        case localCopyDir = "local_copy_dir"
        case uploadSuffix = "upload_suffix"
        case driveDest = "drive_dest"
        case outputPath = "output_path"
        case outputDir = "output_dir"
        case outputPattern = "output_pattern"
        case cleanupStagedInput = "cleanup_staged_input"
        case dispatch
    }
}

struct SkippedDuplicateItem: Codable {
    let name: String
    let source: String
    let input: String
    let reason: String
    let existingTaskId: String?
    let existingState: String?

    enum CodingKeys: String, CodingKey {
        case name
        case source
        case input
        case reason
        case existingTaskId = "existing_task_id"
        case existingState = "existing_state"
    }
}

struct PublishTasksResponse: Codable {
    let tasks: [ManagedTask]
    let batchId: String?
    let skippedDuplicates: Int
    let skippedItems: [SkippedDuplicateItem]
    let snapshot: TaskPoolSnapshot

    enum CodingKeys: String, CodingKey {
        case tasks
        case batchId = "batch_id"
        case skippedDuplicates = "skipped_duplicates"
        case skippedItems = "skipped_items"
        case snapshot
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        tasks = try c.decodeIfPresent([ManagedTask].self, forKey: .tasks) ?? []
        batchId = try c.decodeIfPresent(String.self, forKey: .batchId)
        skippedDuplicates = try c.decodeIfPresent(Int.self, forKey: .skippedDuplicates) ?? 0
        skippedItems = try c.decodeIfPresent([SkippedDuplicateItem].self, forKey: .skippedItems) ?? []
        snapshot = try c.decodeIfPresent(TaskPoolSnapshot.self, forKey: .snapshot) ?? TaskPoolSnapshot()
    }
}

struct UpdateManagedTaskRequest: Encodable {
    let title: String?
    let dispatch: DispatchPolicy?
    let spec: TaskSpec?
    let priority: Int?

    init(title: String? = nil, dispatch: DispatchPolicy? = nil, spec: TaskSpec? = nil, priority: Int? = nil) {
        self.title = title
        self.dispatch = dispatch
        self.spec = spec
        self.priority = priority
    }
}

struct RetryManagedTaskRequest: Encodable {
    let mode: String
    let dispatch: DispatchPolicy?

    init(mode: String = "redispatch", dispatch: DispatchPolicy? = nil) {
        self.mode = mode
        self.dispatch = dispatch
    }
}

struct DispatchNowRequest: Encodable {
    let targetNode: String?
    let targetGPU: String?

    enum CodingKeys: String, CodingKey {
        case targetNode = "target_node"
        case targetGPU = "target_gpu"
    }
}

struct ReorderManagedTasksRequest: Encodable {
    let taskIds: [String]

    enum CodingKeys: String, CodingKey {
        case taskIds = "task_ids"
    }
}

struct ManagedTaskWrapperResponse: Codable {
    let task: ManagedTask
}

struct BatchDeployNodesRequest: Encodable {
    let nodes: [String]
    let update: Bool
    let applyConfig: Bool
    let workDir: String?
    let jasnaRoot: String?
    let downloadDir: String?
    let outputDir: String?
    let uploadMode: String?
    let localCopyDir: String?
    let releaseVersion: String?
    let maxConcurrent: Int?
    let autoUpgradeWorker: Bool?
    let syncRcloneConfig: Bool
    let rcloneConfig: String?
    let autoActivate: Bool?
    let preferredKeyIds: [String]?

    enum CodingKeys: String, CodingKey {
        case nodes
        case update
        case applyConfig = "apply_config"
        case workDir = "work_dir"
        case jasnaRoot = "jasna_root"
        case downloadDir = "download_dir"
        case outputDir = "output_dir"
        case uploadMode = "upload_mode"
        case localCopyDir = "local_copy_dir"
        case releaseVersion = "release_version"
        case maxConcurrent = "max_concurrent"
        case autoUpgradeWorker = "auto_upgrade_worker"
        case syncRcloneConfig = "sync_rclone_config"
        case rcloneConfig = "rclone_config"
        case autoActivate = "auto_activate"
        case preferredKeyIds = "preferred_key_ids"
    }

    init(
        nodes: [String],
        update: Bool,
        applyConfig: Bool,
        workDir: String?,
        jasnaRoot: String?,
        downloadDir: String?,
        outputDir: String?,
        uploadMode: String?,
        localCopyDir: String?,
        releaseVersion: String?,
        maxConcurrent: Int?,
        autoUpgradeWorker: Bool?,
        syncRcloneConfig: Bool,
        rcloneConfig: String?,
        autoActivate: Bool? = nil,
        preferredKeyIds: [String]? = nil
    ) {
        self.nodes = nodes
        self.update = update
        self.applyConfig = applyConfig
        self.workDir = workDir
        self.jasnaRoot = jasnaRoot
        self.downloadDir = downloadDir
        self.outputDir = outputDir
        self.uploadMode = uploadMode
        self.localCopyDir = localCopyDir
        self.releaseVersion = releaseVersion
        self.maxConcurrent = maxConcurrent
        self.autoUpgradeWorker = autoUpgradeWorker
        self.syncRcloneConfig = syncRcloneConfig
        self.rcloneConfig = rcloneConfig
        self.autoActivate = autoActivate
        self.preferredKeyIds = preferredKeyIds
    }
}

struct BatchDeployNodeResult: Codable, Identifiable {
    var id: String { nodeKey }
    let nodeKey: String
    let name: String
    let ok: Bool
    let stage: String
    let message: String
    let error: String

    enum CodingKeys: String, CodingKey {
        case nodeKey = "node_key"
        case name
        case ok
        case stage
        case message
        case error
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        nodeKey = try c.decodeIfPresent(String.self, forKey: .nodeKey) ?? ""
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        ok = try c.decodeIfPresent(Bool.self, forKey: .ok) ?? false
        stage = try c.decodeIfPresent(String.self, forKey: .stage) ?? ""
        message = try c.decodeIfPresent(String.self, forKey: .message) ?? ""
        error = try c.decodeIfPresent(String.self, forKey: .error) ?? ""
    }
}

struct BatchDeployNodesResponse: Codable {
    let total: Int
    let started: Int
    let succeeded: Int
    let failed: Int
    let queued: Bool
    let results: [BatchDeployNodeResult]
    let keyAllocationPlan: [JasnaKeyAllocationPlanItem]

    enum CodingKeys: String, CodingKey {
        case total, started, succeeded, failed, queued, results
        case keyAllocationPlan = "key_allocation_plan"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        total = try c.decodeIfPresent(Int.self, forKey: .total) ?? 0
        started = try c.decodeIfPresent(Int.self, forKey: .started) ?? 0
        succeeded = try c.decodeIfPresent(Int.self, forKey: .succeeded) ?? 0
        failed = try c.decodeIfPresent(Int.self, forKey: .failed) ?? 0
        queued = try c.decodeIfPresent(Bool.self, forKey: .queued) ?? false
        results = try c.decodeIfPresent([BatchDeployNodeResult].self, forKey: .results) ?? []
        keyAllocationPlan = try c.decodeIfPresent([JasnaKeyAllocationPlanItem].self, forKey: .keyAllocationPlan) ?? []
    }
}

struct SetNodeDispatchStateRequest: Encodable {
    let nodeKey: String
    let disabled: Bool

    enum CodingKeys: String, CodingKey {
        case nodeKey = "node_key"
        case disabled
    }
}

struct SetNodeDispatchStateResponse: Decodable {
    let nodeKey: String
    let disabled: Bool
    let node: NodeScheduleCandidate?
    let snapshot: TaskPoolSnapshot?

    enum CodingKeys: String, CodingKey {
        case nodeKey = "node_key"
        case disabled
        case node
        case snapshot
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        nodeKey = try c.decodeIfPresent(String.self, forKey: .nodeKey) ?? ""
        disabled = try c.decodeIfPresent(Bool.self, forKey: .disabled) ?? false
        node = try c.decodeIfPresent(NodeScheduleCandidate.self, forKey: .node)
        snapshot = try c.decodeIfPresent(TaskPoolSnapshot.self, forKey: .snapshot)
    }
}
