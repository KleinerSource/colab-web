import Foundation

struct AccountJasnaOverride: Codable, Equatable, Hashable {
    var uploadMode: String?
    var driveDest: String?
    var driveMountDir: String?
    var localCopyDir: String?
    var rcloneConfig: String?
    var uploadSuffix: String?

    enum CodingKeys: String, CodingKey {
        case uploadMode = "upload_mode"
        case driveDest = "drive_dest"
        case driveMountDir = "drive_mount_dir"
        case localCopyDir = "local_copy_dir"
        case rcloneConfig = "rclone_config"
        case uploadSuffix = "upload_suffix"
    }

    init(
        uploadMode: String? = nil,
        driveDest: String? = nil,
        driveMountDir: String? = nil,
        localCopyDir: String? = nil,
        rcloneConfig: String? = nil,
        uploadSuffix: String? = nil
    ) {
        self.uploadMode = uploadMode
        self.driveDest = driveDest
        self.driveMountDir = driveMountDir
        self.localCopyDir = localCopyDir
        self.rcloneConfig = rcloneConfig
        self.uploadSuffix = uploadSuffix
    }
}

struct AccountSummary: Codable, Identifiable, Equatable, Hashable {
    let id: String
    let name: String
    let color: String
    let enabled: Bool
    let authType: String
    let credentialsPath: String?
    let sessionConfigPath: String?
    let email: String?
    let httpProxy: String?
    let httpsProxy: String?
    let noProxy: String?
    let alertLowBalance: Double?
    let colabDispatchMinRemainingMinutes: [String: Int]
    let colabAutoReleaseIdleDevices: [String: Bool]
    let jasnaOverride: AccountJasnaOverride?
    let notes: String?
    let createdAt: String?

    let isDefault: Bool
    let effectiveAuthMode: String
    let sessionFilePath: String
    let credentialsSet: Bool
    let rcloneConfigSet: Bool
    let effectiveAlertLowBalance: Double
    let healthy: Bool?
    let missingScopes: [String]?
    let subscriptionTier: String?
    let subscriptionTierSource: String?
    let eligibleGpus: [String]?
    let ineligibleGpus: [String]?
    let eligibleTpus: [String]?
    let ineligibleTpus: [String]?
    let balance: Double?
    let usageRateHourly: Double?
    let activeAssignments: Int
    let lowBalanceAlert: Bool
    let sessionCount: Int
    let lastError: String?
    let lastUpdatedAt: String?

    enum CodingKeys: String, CodingKey {
        case id
        case name
        case color
        case enabled
        case authType = "auth_type"
        case credentialsPath = "credentials_path"
        case sessionConfigPath = "session_config_path"
        case email
        case httpProxy = "http_proxy"
        case httpsProxy = "https_proxy"
        case noProxy = "no_proxy"
        case alertLowBalance = "alert_low_balance"
        case colabDispatchMinRemainingMinutes = "colab_dispatch_min_remaining_minutes"
        case colabAutoReleaseIdleDevices = "colab_auto_release_idle_devices"
        case jasnaOverride = "jasna_override"
        case notes
        case createdAt = "created_at"
        case isDefault = "is_default"
        case effectiveAuthMode = "effective_auth_mode"
        case sessionFilePath = "session_file_path"
        case credentialsSet = "credentials_set"
        case rcloneConfigSet = "rclone_config_set"
        case effectiveAlertLowBalance = "effective_alert_low_balance"
        case healthy
        case missingScopes = "missing_scopes"
        case subscriptionTier = "subscription_tier"
        case subscriptionTierSource = "subscription_tier_source"
        case eligibleGpus = "eligible_gpus"
        case ineligibleGpus = "ineligible_gpus"
        case eligibleTpus = "eligible_tpus"
        case ineligibleTpus = "ineligible_tpus"
        case balance
        case usageRateHourly = "usage_rate_hourly"
        case activeAssignments = "active_assignments"
        case lowBalanceAlert = "low_balance_alert"
        case sessionCount = "session_count"
        case lastError = "last_error"
        case lastUpdatedAt = "last_updated_at"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? id
        color = try c.decodeIfPresent(String.self, forKey: .color) ?? "amber"
        enabled = try c.decodeIfPresent(Bool.self, forKey: .enabled) ?? true
        authType = try c.decodeIfPresent(String.self, forKey: .authType) ?? "system_default"
        credentialsPath = try c.decodeIfPresent(String.self, forKey: .credentialsPath)
        sessionConfigPath = try c.decodeIfPresent(String.self, forKey: .sessionConfigPath)
        email = try c.decodeIfPresent(String.self, forKey: .email)
        httpProxy = try c.decodeIfPresent(String.self, forKey: .httpProxy)
        httpsProxy = try c.decodeIfPresent(String.self, forKey: .httpsProxy)
        noProxy = try c.decodeIfPresent(String.self, forKey: .noProxy)
        alertLowBalance = try c.decodeIfPresent(Double.self, forKey: .alertLowBalance)
        colabDispatchMinRemainingMinutes = try c.decodeIfPresent([String: Int].self, forKey: .colabDispatchMinRemainingMinutes) ?? [:]
        colabAutoReleaseIdleDevices = try c.decodeIfPresent([String: Bool].self, forKey: .colabAutoReleaseIdleDevices) ?? [:]
        jasnaOverride = try c.decodeIfPresent(AccountJasnaOverride.self, forKey: .jasnaOverride)
        notes = try c.decodeIfPresent(String.self, forKey: .notes)
        createdAt = try c.decodeIfPresent(String.self, forKey: .createdAt)
        isDefault = try c.decodeIfPresent(Bool.self, forKey: .isDefault) ?? false
        effectiveAuthMode = try c.decodeIfPresent(String.self, forKey: .effectiveAuthMode) ?? authType
        sessionFilePath = try c.decodeIfPresent(String.self, forKey: .sessionFilePath) ?? ""
        credentialsSet = try c.decodeIfPresent(Bool.self, forKey: .credentialsSet) ?? false
        rcloneConfigSet = try c.decodeIfPresent(Bool.self, forKey: .rcloneConfigSet) ?? false
        effectiveAlertLowBalance = try c.decodeIfPresent(Double.self, forKey: .effectiveAlertLowBalance) ?? 0
        healthy = try c.decodeIfPresent(Bool.self, forKey: .healthy)
        missingScopes = try c.decodeIfPresent([String].self, forKey: .missingScopes)
        subscriptionTier = try c.decodeIfPresent(String.self, forKey: .subscriptionTier)
        subscriptionTierSource = try c.decodeIfPresent(String.self, forKey: .subscriptionTierSource)
        eligibleGpus = try c.decodeIfPresent([String].self, forKey: .eligibleGpus)
        ineligibleGpus = try c.decodeIfPresent([String].self, forKey: .ineligibleGpus)
        eligibleTpus = try c.decodeIfPresent([String].self, forKey: .eligibleTpus)
        ineligibleTpus = try c.decodeIfPresent([String].self, forKey: .ineligibleTpus)
        balance = try c.decodeIfPresent(Double.self, forKey: .balance)
        usageRateHourly = try c.decodeIfPresent(Double.self, forKey: .usageRateHourly)
        activeAssignments = try c.decodeIfPresent(Int.self, forKey: .activeAssignments) ?? 0
        lowBalanceAlert = try c.decodeIfPresent(Bool.self, forKey: .lowBalanceAlert) ?? false
        sessionCount = try c.decodeIfPresent(Int.self, forKey: .sessionCount) ?? 0
        lastError = try c.decodeIfPresent(String.self, forKey: .lastError)
        lastUpdatedAt = try c.decodeIfPresent(String.self, forKey: .lastUpdatedAt)
    }

    var authTypeLabel: String {
        switch authType {
        case "system_default": return "CLI 系统默认"
        case "oauth_managed": return "OAuth 托管凭据"
        case "adc_file": return "ADC / SA JSON"
        default: return authType
        }
    }

    var isReadyForColab: Bool {
        guard enabled else { return false }
        if healthy == true { return true }
        if authType != "system_default" && credentialsSet { return true }
        let errEmpty = lastError?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true
        if authType == "system_default" && credentialsSet && errEmpty { return true }
        if let email = email?.trimmingCharacters(in: .whitespacesAndNewlines), !email.isEmpty, errEmpty {
            return true
        }
        return false
    }
}

struct AccountsListResponse: Codable {
    let accounts: [AccountSummary]
    let defaultAccountId: String

    enum CodingKeys: String, CodingKey {
        case accounts
        case defaultAccountId = "default_account_id"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        accounts = try c.decodeIfPresent([AccountSummary].self, forKey: .accounts) ?? []
        defaultAccountId = try c.decodeIfPresent(String.self, forKey: .defaultAccountId) ?? "default"
    }
}

struct AccountEnvelope: Codable {
    let account: AccountSummary
}

struct AccountUsageItem: Codable, Identifiable, Equatable, Hashable {
    var id: String { accountId }

    let accountId: String
    let accountName: String
    let accountEmail: String?
    let accountColor: String?
    let subscriptionTier: String?
    let subscriptionTierSource: String?
    let eligibleGpus: [String]?
    let ineligibleGpus: [String]?
    let eligibleTpus: [String]?
    let ineligibleTpus: [String]?
    let balance: Double
    let usageRateHourly: Double
    let activeAssignments: Int
    let estimatedHoursRemaining: Double?
    let lowBalanceAlert: Bool
    let error: String?
    let updatedAt: String?

    enum CodingKeys: String, CodingKey {
        case accountId = "account_id"
        case accountName = "account_name"
        case accountEmail = "account_email"
        case accountColor = "account_color"
        case subscriptionTier = "subscription_tier"
        case subscriptionTierSource = "subscription_tier_source"
        case eligibleGpus = "eligible_gpus"
        case ineligibleGpus = "ineligible_gpus"
        case eligibleTpus = "eligible_tpus"
        case ineligibleTpus = "ineligible_tpus"
        case balance
        case usageRateHourly = "usage_rate_hourly"
        case activeAssignments = "active_assignments"
        case estimatedHoursRemaining = "estimated_hours_remaining"
        case lowBalanceAlert = "low_balance_alert"
        case error
        case updatedAt = "updated_at"
    }
}

struct OAuthStartRequest: Encodable {
    let accountId: String?
    let httpProxy: String?
    let httpsProxy: String?

    enum CodingKeys: String, CodingKey {
        case accountId = "account_id"
        case httpProxy = "http_proxy"
        case httpsProxy = "https_proxy"
    }
}

struct OAuthStartResponse: Codable {
    let flowId: String
    let authUrl: String
    let redirectUri: String
    let expiresAt: String

    enum CodingKeys: String, CodingKey {
        case flowId = "flow_id"
        case authUrl = "auth_url"
        case redirectUri = "redirect_uri"
        case expiresAt = "expires_at"
    }
}

struct OAuthExchangeRequest: Encodable {
    let flowId: String
    let code: String
    let accountId: String?
    let name: String?
    let color: String?
    let httpProxy: String?
    let httpsProxy: String?
    let noProxy: String?
    let alertLowBalance: Double?
    let colabDispatchMinRemainingMinutes: [String: Int]
    let colabAutoReleaseIdleDevices: [String: Bool]
    let jasnaOverride: AccountJasnaOverride?
    let notes: String?
    let setDefault: Bool?

    enum CodingKeys: String, CodingKey {
        case flowId = "flow_id"
        case code
        case accountId = "account_id"
        case name
        case color
        case httpProxy = "http_proxy"
        case httpsProxy = "https_proxy"
        case noProxy = "no_proxy"
        case alertLowBalance = "alert_low_balance"
        case colabDispatchMinRemainingMinutes = "colab_dispatch_min_remaining_minutes"
        case colabAutoReleaseIdleDevices = "colab_auto_release_idle_devices"
        case jasnaOverride = "jasna_override"
        case notes
        case setDefault = "set_default"
    }
}

struct OAuthExchangeInfo: Codable {
    let email: String?
    let expiresIn: String?
    let scopes: [String]?
    let missingScopes: [String]?
    let healthy: Bool

    enum CodingKeys: String, CodingKey {
        case email
        case expiresIn = "expires_in"
        case scopes
        case missingScopes = "missing_scopes"
        case healthy
    }
}

struct OAuthExchangeResponse: Codable {
    let account: AccountSummary
    let oauth: OAuthExchangeInfo
}

struct CreateAccountRequest: Encodable {
    let name: String
    let color: String?
    let enabled: Bool?
    let authType: String
    let credentialsJson: String?
    let credentialsPath: String?
    let email: String?
    let httpProxy: String?
    let httpsProxy: String?
    let noProxy: String?
    let alertLowBalance: Double?
    let colabDispatchMinRemainingMinutes: [String: Int]
    let colabAutoReleaseIdleDevices: [String: Bool]
    let jasnaOverride: AccountJasnaOverride?
    let notes: String?
    let setDefault: Bool?

    enum CodingKeys: String, CodingKey {
        case name
        case color
        case enabled
        case authType = "auth_type"
        case credentialsJson = "credentials_json"
        case credentialsPath = "credentials_path"
        case email
        case httpProxy = "http_proxy"
        case httpsProxy = "https_proxy"
        case noProxy = "no_proxy"
        case alertLowBalance = "alert_low_balance"
        case colabDispatchMinRemainingMinutes = "colab_dispatch_min_remaining_minutes"
        case colabAutoReleaseIdleDevices = "colab_auto_release_idle_devices"
        case jasnaOverride = "jasna_override"
        case notes
        case setDefault = "set_default"
    }
}

struct UpdateAccountRequest: Encodable {
    var name: String?
    var color: String?
    var enabled: Bool?
    var email: String?
    var httpProxy: String?
    var httpsProxy: String?
    var noProxy: String?
    var alertLowBalance: Double?
    var clearAlertLowBalance: Bool?
    var colabDispatchMinRemainingMinutes: [String: Int]?
    var colabAutoReleaseIdleDevices: [String: Bool]?
    var jasnaOverride: AccountJasnaOverride?
    var clearJasnaOverride: Bool?
    var clearRcloneConfig: Bool?
    var notes: String?
    var credentialsJson: String?
    var credentialsPath: String?

    enum CodingKeys: String, CodingKey {
        case name
        case color
        case enabled
        case email
        case httpProxy = "http_proxy"
        case httpsProxy = "https_proxy"
        case noProxy = "no_proxy"
        case alertLowBalance = "alert_low_balance"
        case clearAlertLowBalance = "clear_alert_low_balance"
        case colabDispatchMinRemainingMinutes = "colab_dispatch_min_remaining_minutes"
        case colabAutoReleaseIdleDevices = "colab_auto_release_idle_devices"
        case jasnaOverride = "jasna_override"
        case clearJasnaOverride = "clear_jasna_override"
        case clearRcloneConfig = "clear_rclone_config"
        case notes
        case credentialsJson = "credentials_json"
        case credentialsPath = "credentials_path"
    }
}

struct DeleteAccountResponse: Codable {
    let deleted: String
    let defaultAccountId: String

    enum CodingKeys: String, CodingKey {
        case deleted
        case defaultAccountId = "default_account_id"
    }
}

struct SetDefaultAccountResponse: Codable {
    let defaultAccountId: String

    enum CodingKeys: String, CodingKey {
        case defaultAccountId = "default_account_id"
    }
}

struct ProxyTestRequest: Encodable {
    let httpProxy: String?
    let httpsProxy: String?

    enum CodingKeys: String, CodingKey {
        case httpProxy = "http_proxy"
        case httpsProxy = "https_proxy"
    }
}
