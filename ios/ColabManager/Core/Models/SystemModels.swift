import Foundation

struct AuthStatusResponse: Codable {
    let required: Bool
    let authenticated: Bool
}

struct AuthVerifyResponse: Codable {
    let authenticated: Bool
}

struct HealthInfo: Codable, Equatable {
    let status: String
    let productName: String?
    let appVersion: String?
    let goVersion: String
    let os: String
    let colabEnabled: Bool?
    let colabFound: Bool
    let colabBin: String
    let cliVersion: String
    let latestVersion: String?
    let localNodeEnabled: Bool?
    let localNodeSupported: Bool?
    let sshNodeCount: Int?
    let enabledSshCount: Int?
    let authMode: String
    let sshReady: Bool
    let telegramEnabled: Bool?
    let accountCount: Int?
    let enabledAccountCount: Int?
    let colabReadyAccountCount: Int?
    let defaultAccountId: String?
    let time: String

    enum CodingKeys: String, CodingKey {
        case status
        case productName = "product_name"
        case appVersion = "app_version"
        case goVersion = "go_version"
        case os
        case colabEnabled = "colab_enabled"
        case colabFound = "colab_found"
        case colabBin = "colab_bin"
        case cliVersion = "cli_version"
        case latestVersion = "latest_version"
        case localNodeEnabled = "local_node_enabled"
        case localNodeSupported = "local_node_supported"
        case sshNodeCount = "ssh_node_count"
        case enabledSshCount = "enabled_ssh_count"
        case authMode = "auth_mode"
        case sshReady = "ssh_ready"
        case telegramEnabled = "telegram_enabled"
        case accountCount = "account_count"
        case enabledAccountCount = "enabled_account_count"
        case colabReadyAccountCount = "colab_ready_account_count"
        case defaultAccountId = "default_account_id"
        case time
    }

    func hasSameContent(as other: HealthInfo) -> Bool {
        status == other.status &&
            productName == other.productName &&
            appVersion == other.appVersion &&
            goVersion == other.goVersion &&
            os == other.os &&
            colabEnabled == other.colabEnabled &&
            colabFound == other.colabFound &&
            colabBin == other.colabBin &&
            cliVersion == other.cliVersion &&
            latestVersion == other.latestVersion &&
            localNodeEnabled == other.localNodeEnabled &&
            localNodeSupported == other.localNodeSupported &&
            sshNodeCount == other.sshNodeCount &&
            enabledSshCount == other.enabledSshCount &&
            authMode == other.authMode &&
            sshReady == other.sshReady &&
            telegramEnabled == other.telegramEnabled &&
            accountCount == other.accountCount &&
            enabledAccountCount == other.enabledAccountCount &&
            colabReadyAccountCount == other.colabReadyAccountCount &&
            defaultAccountId == other.defaultAccountId
    }
}

struct UsageInfo: Codable, Equatable {
    let accountId: String?
    let accountName: String?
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
    let raw: String?
    let accounts: [AccountUsageItem]?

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
        case raw
        case accounts
    }

    init(
        accountId: String? = nil,
        accountName: String? = nil,
        accountEmail: String? = nil,
        accountColor: String? = nil,
        subscriptionTier: String? = nil,
        subscriptionTierSource: String? = nil,
        eligibleGpus: [String]? = nil,
        ineligibleGpus: [String]? = nil,
        eligibleTpus: [String]? = nil,
        ineligibleTpus: [String]? = nil,
        balance: Double,
        usageRateHourly: Double,
        activeAssignments: Int,
        estimatedHoursRemaining: Double? = nil,
        lowBalanceAlert: Bool,
        raw: String? = nil,
        accounts: [AccountUsageItem]? = nil
    ) {
        self.accountId = accountId
        self.accountName = accountName
        self.accountEmail = accountEmail
        self.accountColor = accountColor
        self.subscriptionTier = subscriptionTier
        self.subscriptionTierSource = subscriptionTierSource
        self.eligibleGpus = eligibleGpus
        self.ineligibleGpus = ineligibleGpus
        self.eligibleTpus = eligibleTpus
        self.ineligibleTpus = ineligibleTpus
        self.balance = balance
        self.usageRateHourly = usageRateHourly
        self.activeAssignments = activeAssignments
        self.estimatedHoursRemaining = estimatedHoursRemaining
        self.lowBalanceAlert = lowBalanceAlert
        self.raw = raw
        self.accounts = accounts
    }
}

struct WhoAmIInfo: Codable, Identifiable, Equatable {
    var id: String {
        let raw = (accountId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !raw.isEmpty { return raw }
        return email.isEmpty ? "default" : email
    }

    let accountId: String?
    let accountName: String?
    let accountColor: String?
    let subscriptionTier: String?
    let subscriptionTierSource: String?
    let eligibleGpus: [String]?
    let ineligibleGpus: [String]?
    let eligibleTpus: [String]?
    let ineligibleTpus: [String]?
    let authProvider: String
    let email: String
    let audience: String
    let expiresIn: String
    let scopes: [String]
    let missingScopes: [String]
    let healthy: Bool
    let error: String?
    let hint: String?
    let fixCommand: String?

    enum CodingKeys: String, CodingKey {
        case accountId = "account_id"
        case accountName = "account_name"
        case accountColor = "account_color"
        case subscriptionTier = "subscription_tier"
        case subscriptionTierSource = "subscription_tier_source"
        case eligibleGpus = "eligible_gpus"
        case ineligibleGpus = "ineligible_gpus"
        case eligibleTpus = "eligible_tpus"
        case ineligibleTpus = "ineligible_tpus"
        case authProvider = "auth_provider"
        case email
        case audience
        case expiresIn = "expires_in"
        case scopes
        case missingScopes = "missing_scopes"
        case healthy
        case error
        case hint
        case fixCommand = "fix_command"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        accountId = try c.decodeIfPresent(String.self, forKey: .accountId)
        accountName = try c.decodeIfPresent(String.self, forKey: .accountName)
        accountColor = try c.decodeIfPresent(String.self, forKey: .accountColor)
        subscriptionTier = try c.decodeIfPresent(String.self, forKey: .subscriptionTier)
        subscriptionTierSource = try c.decodeIfPresent(String.self, forKey: .subscriptionTierSource)
        eligibleGpus = try c.decodeIfPresent([String].self, forKey: .eligibleGpus)
        ineligibleGpus = try c.decodeIfPresent([String].self, forKey: .ineligibleGpus)
        eligibleTpus = try c.decodeIfPresent([String].self, forKey: .eligibleTpus)
        ineligibleTpus = try c.decodeIfPresent([String].self, forKey: .ineligibleTpus)
        authProvider = try c.decodeIfPresent(String.self, forKey: .authProvider) ?? ""
        email = try c.decodeIfPresent(String.self, forKey: .email) ?? ""
        audience = try c.decodeIfPresent(String.self, forKey: .audience) ?? ""
        expiresIn = try c.decodeIfPresent(String.self, forKey: .expiresIn) ?? ""
        scopes = try c.decodeIfPresent([String].self, forKey: .scopes) ?? []
        missingScopes = try c.decodeIfPresent([String].self, forKey: .missingScopes) ?? []
        healthy = try c.decodeIfPresent(Bool.self, forKey: .healthy) ?? false
        error = try c.decodeIfPresent(String.self, forKey: .error)
        hint = try c.decodeIfPresent(String.self, forKey: .hint)
        fixCommand = try c.decodeIfPresent(String.self, forKey: .fixCommand)
    }
}

struct WhoAmIAllResponse: Codable {
    let accounts: [WhoAmIInfo]

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        accounts = try c.decodeIfPresent([WhoAmIInfo].self, forKey: .accounts) ?? []
    }
}

struct UpdateCheckResponse: Codable {
    let cliVersion: String
    let latestVersion: String?
    let updateAvailable: Bool
    let message: String?

    enum CodingKeys: String, CodingKey {
        case cliVersion = "cli_version"
        case latestVersion = "latest_version"
        case updateAvailable = "update_available"
        case message
    }
}

struct SystemLogsResponse: Codable {
    let lines: [String]
    let count: Int

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        lines = try c.decodeIfPresent([String].self, forKey: .lines) ?? []
        count = try c.decodeIfPresent(Int.self, forKey: .count) ?? lines.count
    }
}

enum DateFormatters {
    private static let lock = NSLock()
    private static let maxIsoParseCacheCount = 512
    private static var isoParseCache: [String: Date] = [:]

    private static let isoWithFractional: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()

    private static let isoBasic: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime]
        return f
    }()

    private static let shortDisplay: DateFormatter = {
        let f = DateFormatter()
        f.dateFormat = "MM-dd HH:mm:ss"
        return f
    }()

    private static let monthDayHourMinute: DateFormatter = {
        let f = DateFormatter()
        f.dateFormat = "MM-dd HH:mm"
        return f
    }()

    private static let yearMonthDayHourMinute: DateFormatter = {
        let f = DateFormatter()
        f.dateFormat = "yyyy-MM-dd HH:mm"
        return f
    }()

    private static let relativeFormatter: RelativeDateTimeFormatter = {
        let f = RelativeDateTimeFormatter()
        f.unitsStyle = .short
        return f
    }()

    private static let byteCountFormatter: ByteCountFormatter = {
        let f = ByteCountFormatter()
        f.countStyle = .file
        return f
    }()

    private static func parseISO8601Locked(_ raw: String?) -> Date? {
        guard let trimmed = raw?.trimmingCharacters(in: .whitespacesAndNewlines), !trimmed.isEmpty else {
            return nil
        }
        if let cached = isoParseCache[trimmed] {
            return cached
        }
        guard let parsed = isoWithFractional.date(from: trimmed) ?? isoBasic.date(from: trimmed) else {
            return nil
        }
        if isoParseCache.count >= maxIsoParseCacheCount {
            isoParseCache.removeAll(keepingCapacity: true)
        }
        isoParseCache[trimmed] = parsed
        return parsed
    }

    static func parseISO8601(_ raw: String?) -> Date? {
        lock.lock()
        defer { lock.unlock() }
        return parseISO8601Locked(raw)
    }

    static func formatShort(_ raw: String?) -> String {
        lock.lock()
        defer { lock.unlock() }
        guard let d = parseISO8601Locked(raw) else { return "-" }
        return shortDisplay.string(from: d)
    }

    static func formatMonthDayHourMinute(_ date: Date) -> String {
        lock.lock()
        defer { lock.unlock() }
        return monthDayHourMinute.string(from: date)
    }

    static func formatYearMonthDayHourMinute(_ raw: String?) -> String {
        lock.lock()
        defer { lock.unlock() }
        guard let d = parseISO8601Locked(raw) else {
            return raw ?? "-"
        }
        return yearMonthDayHourMinute.string(from: d)
    }

    static func formatRelative(_ raw: String?) -> String {
        lock.lock()
        defer { lock.unlock() }
        guard let d = parseISO8601Locked(raw) else { return "-" }
        return relativeFormatter.localizedString(for: d, relativeTo: Date())
    }

    static func formatDuration(_ sec: Double?) -> String {
        guard let sec = sec, sec >= 0 else { return "-" }
        let whole = Int(sec)
        if whole < 60 { return "\(whole)s" }
        let h = whole / 3600
        let m = (whole % 3600) / 60
        let s = whole % 60
        if h > 0 { return "\(h)h \(m)m \(s)s" }
        return "\(m)m \(s)s"
    }

    static func formatBytes(_ bytes: Int64?) -> String {
        guard let bytes = bytes, bytes >= 0 else { return "-" }
        lock.lock()
        defer { lock.unlock() }
        return byteCountFormatter.string(fromByteCount: bytes)
    }
}
