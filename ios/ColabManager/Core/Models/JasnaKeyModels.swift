import Foundation

struct JasnaKeyNodeUsage: Codable, Identifiable, Equatable, Hashable {
    var id: String { nodeKey }
    let nodeKey: String
    let nodeName: String
    let online: Bool
    let activeProcesses: Int
    let inFlightSlots: Int
    let cooldownSlots: Int
    let cooldownUntil: String?
    let activatedAt: String?

    enum CodingKeys: String, CodingKey {
        case nodeKey = "node_key"
        case nodeName = "node_name"
        case online
        case activeProcesses = "active_processes"
        case inFlightSlots = "in_flight_slots"
        case cooldownSlots = "cooldown_slots"
        case cooldownUntil = "cooldown_until"
        case activatedAt = "activated_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        nodeKey = try c.decodeIfPresent(String.self, forKey: .nodeKey) ?? ""
        nodeName = try c.decodeIfPresent(String.self, forKey: .nodeName) ?? nodeKey
        online = try c.decodeIfPresent(Bool.self, forKey: .online) ?? false
        activeProcesses = try c.decodeIfPresent(Int.self, forKey: .activeProcesses) ?? 0
        inFlightSlots = try c.decodeIfPresent(Int.self, forKey: .inFlightSlots) ?? 0
        cooldownSlots = try c.decodeIfPresent(Int.self, forKey: .cooldownSlots) ?? 0
        cooldownUntil = try c.decodeIfPresent(String.self, forKey: .cooldownUntil)
        activatedAt = try c.decodeIfPresent(String.self, forKey: .activatedAt)
    }
}

struct JasnaKeyStatus: Codable, Identifiable, Equatable, Hashable {
    let id: String
    let name: String
    let maskedCode: String
    let codeFingerprint: String
    let enabled: Bool
    let notes: String?
    let maxSlots: Int
    let externalUsedSlots: Int
    let activeProcesses: Int
    let inFlightSlots: Int
    let cooldownSlots: Int
    let cooldownUntil: String?
    let limitBlockedUntil: String?
    let limitBlockedReason: String?
    let activeDevices: Int
    let freeProcessSlots: Int
    let freeDeviceSlots: Int
    let status: String
    let nodes: [JasnaKeyNodeUsage]
    let createdAt: String
    let updatedAt: String
    let lastUsedAt: String?

    enum CodingKeys: String, CodingKey {
        case id
        case name
        case maskedCode = "masked_code"
        case codeFingerprint = "code_fingerprint"
        case enabled
        case notes
        case maxSlots = "max_slots"
        case externalUsedSlots = "external_used_slots"
        case activeProcesses = "active_processes"
        case inFlightSlots = "in_flight_slots"
        case cooldownSlots = "cooldown_slots"
        case cooldownUntil = "cooldown_until"
        case limitBlockedUntil = "limit_blocked_until"
        case limitBlockedReason = "limit_blocked_reason"
        case activeDevices = "active_devices"
        case freeProcessSlots = "free_process_slots"
        case freeDeviceSlots = "free_device_slots"
        case status
        case nodes
        case createdAt = "created_at"
        case updatedAt = "updated_at"
        case lastUsedAt = "last_used_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        maskedCode = try c.decodeIfPresent(String.self, forKey: .maskedCode) ?? ""
        codeFingerprint = try c.decodeIfPresent(String.self, forKey: .codeFingerprint) ?? ""
        enabled = try c.decodeIfPresent(Bool.self, forKey: .enabled) ?? true
        notes = try c.decodeIfPresent(String.self, forKey: .notes)
        let decodedMax = try c.decodeIfPresent(Int.self, forKey: .maxSlots) ?? 3
        maxSlots = decodedMax
        externalUsedSlots = try c.decodeIfPresent(Int.self, forKey: .externalUsedSlots) ?? max(0, 3 - decodedMax)
        activeProcesses = try c.decodeIfPresent(Int.self, forKey: .activeProcesses) ?? 0
        inFlightSlots = try c.decodeIfPresent(Int.self, forKey: .inFlightSlots) ?? 0
        cooldownSlots = try c.decodeIfPresent(Int.self, forKey: .cooldownSlots) ?? 0
        cooldownUntil = try c.decodeIfPresent(String.self, forKey: .cooldownUntil)
        limitBlockedUntil = try c.decodeIfPresent(String.self, forKey: .limitBlockedUntil)
        limitBlockedReason = try c.decodeIfPresent(String.self, forKey: .limitBlockedReason)
        activeDevices = try c.decodeIfPresent(Int.self, forKey: .activeDevices) ?? 0
        freeProcessSlots = try c.decodeIfPresent(Int.self, forKey: .freeProcessSlots) ?? 0
        freeDeviceSlots = try c.decodeIfPresent(Int.self, forKey: .freeDeviceSlots) ?? 0
        status = try c.decodeIfPresent(String.self, forKey: .status) ?? "available"
        nodes = try c.decodeIfPresent([JasnaKeyNodeUsage].self, forKey: .nodes) ?? []
        createdAt = try c.decodeIfPresent(String.self, forKey: .createdAt) ?? ""
        updatedAt = try c.decodeIfPresent(String.self, forKey: .updatedAt) ?? ""
        lastUsedAt = try c.decodeIfPresent(String.self, forKey: .lastUsedAt)
    }

    var statusLabel: String {
        if !enabled || status == "disabled" { return "已禁用" }
        switch status {
        case "full": return "已满载"
        case "busy": return "运行中"
        case "cooldown":
        default: return "可用"
        }
    }
}

struct JasnaKeyPoolSummary: Codable, Equatable, Hashable {
    let totalKeys: Int
    let enabledKeys: Int
    let totalProcessCapacity: Int
    let activeProcesses: Int
    let freeProcessSlots: Int
    let totalDeviceCapacity: Int
    let activeDevices: Int
    let freeDeviceSlots: Int
    let unactivatedOnlineNodes: Int

    enum CodingKeys: String, CodingKey {
        case totalKeys = "total_keys"
        case enabledKeys = "enabled_keys"
        case totalProcessCapacity = "total_process_capacity"
        case activeProcesses = "active_processes"
        case freeProcessSlots = "free_process_slots"
        case totalDeviceCapacity = "total_device_capacity"
        case activeDevices = "active_devices"
        case freeDeviceSlots = "free_device_slots"
        case unactivatedOnlineNodes = "unactivated_online_nodes"
    }

    init(
        totalKeys: Int = 0,
        enabledKeys: Int = 0,
        totalProcessCapacity: Int = 0,
        activeProcesses: Int = 0,
        freeProcessSlots: Int = 0,
        totalDeviceCapacity: Int = 0,
        activeDevices: Int = 0,
        freeDeviceSlots: Int = 0,
        unactivatedOnlineNodes: Int = 0
    ) {
        self.totalKeys = totalKeys
        self.enabledKeys = enabledKeys
        self.totalProcessCapacity = totalProcessCapacity
        self.activeProcesses = activeProcesses
        self.freeProcessSlots = freeProcessSlots
        self.totalDeviceCapacity = totalDeviceCapacity
        self.activeDevices = activeDevices
        self.freeDeviceSlots = freeDeviceSlots
        self.unactivatedOnlineNodes = unactivatedOnlineNodes
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        totalKeys = try c.decodeIfPresent(Int.self, forKey: .totalKeys) ?? 0
        enabledKeys = try c.decodeIfPresent(Int.self, forKey: .enabledKeys) ?? 0
        totalProcessCapacity = try c.decodeIfPresent(Int.self, forKey: .totalProcessCapacity) ?? 0
        activeProcesses = try c.decodeIfPresent(Int.self, forKey: .activeProcesses) ?? 0
        freeProcessSlots = try c.decodeIfPresent(Int.self, forKey: .freeProcessSlots) ?? 0
        totalDeviceCapacity = try c.decodeIfPresent(Int.self, forKey: .totalDeviceCapacity) ?? 0
        activeDevices = try c.decodeIfPresent(Int.self, forKey: .activeDevices) ?? 0
        freeDeviceSlots = try c.decodeIfPresent(Int.self, forKey: .freeDeviceSlots) ?? 0
        unactivatedOnlineNodes = try c.decodeIfPresent(Int.self, forKey: .unactivatedOnlineNodes) ?? 0
    }
}

struct JasnaKeysSnapshot: Codable, Equatable {
    let keys: [JasnaKeyStatus]
    let summary: JasnaKeyPoolSummary
    let updatedAt: String

    enum CodingKeys: String, CodingKey {
        case keys
        case summary
        case updatedAt = "updated_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        keys = try c.decodeIfPresent([JasnaKeyStatus].self, forKey: .keys) ?? []
        summary = try c.decodeIfPresent(JasnaKeyPoolSummary.self, forKey: .summary) ?? JasnaKeyPoolSummary()
        updatedAt = try c.decodeIfPresent(String.self, forKey: .updatedAt) ?? ""
    }
}

struct CreateJasnaKeyRequest: Encodable {
    let name: String?
    let licenseCode: String
    let enabled: Bool?
    let maxSlots: Int?
    let notes: String?

    init(name: String?, licenseCode: String, enabled: Bool?, notes: String?, maxSlots: Int? = nil) {
        self.name = name
        self.licenseCode = licenseCode
        self.enabled = enabled
        self.maxSlots = maxSlots
        self.notes = notes
    }

    enum CodingKeys: String, CodingKey {
        case name
        case licenseCode = "license_code"
        case enabled
        case maxSlots = "max_slots"
        case notes
    }
}

struct BatchCreateJasnaKeysRequest: Encodable {
    let items: [CreateJasnaKeyRequest]
}

struct BatchCreateJasnaKeysItemResult: Codable, Identifiable {
    var id: Int { index }
    let index: Int
    let name: String
    let status: String
    let message: String?
    let key: JasnaKeyStatus?
}

struct BatchCreateJasnaKeysResponse: Codable {
    let created: Int
    let duplicates: Int
    let invalid: Int
    let results: [BatchCreateJasnaKeysItemResult]
    let snapshot: JasnaKeysSnapshot?

    enum CodingKeys: String, CodingKey {
        case created, duplicates, invalid, results, snapshot
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        created = try c.decodeIfPresent(Int.self, forKey: .created) ?? 0
        duplicates = try c.decodeIfPresent(Int.self, forKey: .duplicates) ?? 0
        invalid = try c.decodeIfPresent(Int.self, forKey: .invalid) ?? 0
        results = try c.decodeIfPresent([BatchCreateJasnaKeysItemResult].self, forKey: .results) ?? []
        snapshot = try c.decodeIfPresent(JasnaKeysSnapshot.self, forKey: .snapshot)
    }
}

struct UpdateJasnaKeyRequest: Encodable {
    let name: String?
    let licenseCode: String?
    let enabled: Bool?
    let maxSlots: Int?
    let notes: String?

    init(name: String?, licenseCode: String?, enabled: Bool?, notes: String?, maxSlots: Int? = nil) {
        self.name = name
        self.licenseCode = licenseCode
        self.enabled = enabled
        self.maxSlots = maxSlots
        self.notes = notes
    }

    enum CodingKeys: String, CodingKey {
        case name
        case licenseCode = "license_code"
        case enabled
        case maxSlots = "max_slots"
        case notes
    }
}

struct JasnaKeyMutationResponse: Codable {
    let key: JasnaKeyStatus?
    let snapshot: JasnaKeysSnapshot?
}

struct JasnaKeyDeleteResponse: Codable {
    let ok: Bool
    let snapshot: JasnaKeysSnapshot?
}

struct JasnaActivateRequest: Encodable {
    let keyId: String?
    let licenseCode: String?
    let saveToManager: Bool?
    let keyName: String?
    let keyMaxSlots: Int?

    init(keyId: String?, licenseCode: String?, saveToManager: Bool?, keyName: String?, keyMaxSlots: Int? = nil) {
        self.keyId = keyId
        self.licenseCode = licenseCode
        self.saveToManager = saveToManager
        self.keyName = keyName
        self.keyMaxSlots = keyMaxSlots
    }

    enum CodingKeys: String, CodingKey {
        case keyId = "key_id"
        case licenseCode = "license_code"
        case saveToManager = "save_to_manager"
        case keyName = "key_name"
        case keyMaxSlots = "key_max_slots"
    }
}

struct JasnaActivateResponse: Codable {
    let ok: Bool
    let output: String
    let keyId: String?
    let keyName: String?
    let maskedCode: String?

    enum CodingKeys: String, CodingKey {
        case ok
        case output
        case keyId = "key_id"
        case keyName = "key_name"
        case maskedCode = "masked_code"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        ok = try c.decodeIfPresent(Bool.self, forKey: .ok) ?? false
        output = try c.decodeIfPresent(String.self, forKey: .output) ?? ""
        keyId = try c.decodeIfPresent(String.self, forKey: .keyId)
        keyName = try c.decodeIfPresent(String.self, forKey: .keyName)
        maskedCode = try c.decodeIfPresent(String.self, forKey: .maskedCode)
    }
}

struct JasnaKeyAllocationPlanItem: Codable, Identifiable, Equatable, Hashable {
    var id: String { nodeKey }
    let nodeKey: String
    let nodeName: String
    let keyId: String?
    let keyName: String?
    let action: String
    let reason: String?

    enum CodingKeys: String, CodingKey {
        case nodeKey = "node_key"
        case nodeName = "node_name"
        case keyId = "key_id"
        case keyName = "key_name"
        case action
        case reason
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        nodeKey = try c.decodeIfPresent(String.self, forKey: .nodeKey) ?? ""
        nodeName = try c.decodeIfPresent(String.self, forKey: .nodeName) ?? nodeKey
        keyId = try c.decodeIfPresent(String.self, forKey: .keyId)
        keyName = try c.decodeIfPresent(String.self, forKey: .keyName)
        action = try c.decodeIfPresent(String.self, forKey: .action) ?? ""
        reason = try c.decodeIfPresent(String.self, forKey: .reason)
    }
}

struct BatchActivateJasnaKeysRequest: Encodable {
    let nodes: [String]
    let preferredKeyIds: [String]?
    let assignments: [String: String]?
    let includeAlreadyActivated: Bool?
    let dryRun: Bool?

    enum CodingKeys: String, CodingKey {
        case nodes
        case preferredKeyIds = "preferred_key_ids"
        case assignments
        case includeAlreadyActivated = "include_already_activated"
        case dryRun = "dry_run"
    }
}

struct BatchActivateJasnaKeysNodeResult: Codable, Identifiable {
    var id: String { nodeKey }
    let nodeKey: String
    let nodeName: String
    let keyId: String?
    let keyName: String?
    let maskedCode: String?
    let status: String
    let message: String?

    enum CodingKeys: String, CodingKey {
        case nodeKey = "node_key"
        case nodeName = "node_name"
        case keyId = "key_id"
        case keyName = "key_name"
        case maskedCode = "masked_code"
        case status
        case message
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        nodeKey = try c.decodeIfPresent(String.self, forKey: .nodeKey) ?? ""
        nodeName = try c.decodeIfPresent(String.self, forKey: .nodeName) ?? nodeKey
        keyId = try c.decodeIfPresent(String.self, forKey: .keyId)
        keyName = try c.decodeIfPresent(String.self, forKey: .keyName)
        maskedCode = try c.decodeIfPresent(String.self, forKey: .maskedCode)
        status = try c.decodeIfPresent(String.self, forKey: .status) ?? ""
        message = try c.decodeIfPresent(String.self, forKey: .message)
    }
}

struct BatchActivateJasnaKeysResponse: Codable {
    let total: Int
    let activated: Int
    let skipped: Int
    let failed: Int
    let plan: [JasnaKeyAllocationPlanItem]
    let results: [BatchActivateJasnaKeysNodeResult]
    let snapshot: JasnaKeysSnapshot?

    enum CodingKeys: String, CodingKey {
        case total, activated, skipped, failed, plan, results, snapshot
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        total = try c.decodeIfPresent(Int.self, forKey: .total) ?? 0
        activated = try c.decodeIfPresent(Int.self, forKey: .activated) ?? 0
        skipped = try c.decodeIfPresent(Int.self, forKey: .skipped) ?? 0
        failed = try c.decodeIfPresent(Int.self, forKey: .failed) ?? 0
        plan = try c.decodeIfPresent([JasnaKeyAllocationPlanItem].self, forKey: .plan) ?? []
        results = try c.decodeIfPresent([BatchActivateJasnaKeysNodeResult].self, forKey: .results) ?? []
        snapshot = try c.decodeIfPresent(JasnaKeysSnapshot.self, forKey: .snapshot)
    }
}
