import Foundation

struct TelegramConfig: Codable, Equatable {
    var enabled: Bool
    var botToken: String
    var chatId: String
    var messageThreadId: String
    var apiBaseUrl: String
    var silent: Bool
    var notifyDeviceReady: Bool
    var notifyDeviceFail: Bool
    var notifyRetryProgress: Bool
    var notifyExecDone: Bool
    var notifyInstallDone: Bool
    var notifyDeviceStop: Bool
    var notifyLowBalance: Bool
    var notifyJasnaDone: Bool
    var notifyJasnaFailed: Bool
    var notifyJasnaUploaded: Bool
    var notifyTaskProgress: Bool
    var taskProgressIntervalSec: Int
    var notifyRuntimeAlert: Bool

    enum CodingKeys: String, CodingKey {
        case enabled
        case botToken = "bot_token"
        case chatId = "chat_id"
        case messageThreadId = "message_thread_id"
        case apiBaseUrl = "api_base_url"
        case silent
        case notifyDeviceReady = "notify_device_ready"
        case notifyDeviceFail = "notify_device_fail"
        case notifyRetryProgress = "notify_retry_progress"
        case notifyExecDone = "notify_exec_done"
        case notifyInstallDone = "notify_install_done"
        case notifyDeviceStop = "notify_device_stop"
        case notifyLowBalance = "notify_low_balance"
        case notifyJasnaDone = "notify_jasna_done"
        case notifyJasnaFailed = "notify_jasna_failed"
        case notifyJasnaUploaded = "notify_jasna_uploaded"
        case notifyTaskProgress = "notify_task_progress"
        case taskProgressIntervalSec = "task_progress_interval_sec"
        case notifyRuntimeAlert = "notify_runtime_alert"
    }

    init(
        enabled: Bool = false,
        botToken: String = "",
        chatId: String = "",
        messageThreadId: String = "",
        apiBaseUrl: String = "",
        silent: Bool = false,
        notifyDeviceReady: Bool = true,
        notifyDeviceFail: Bool = true,
        notifyRetryProgress: Bool = false,
        notifyExecDone: Bool = false,
        notifyInstallDone: Bool = false,
        notifyDeviceStop: Bool = true,
        notifyLowBalance: Bool = true,
        notifyJasnaDone: Bool = true,
        notifyJasnaFailed: Bool = true,
        notifyJasnaUploaded: Bool = true,
        notifyTaskProgress: Bool = true,
        taskProgressIntervalSec: Int = 15,
        notifyRuntimeAlert: Bool = true
    ) {
        self.enabled = enabled
        self.botToken = botToken
        self.chatId = chatId
        self.messageThreadId = messageThreadId
        self.apiBaseUrl = apiBaseUrl
        self.silent = silent
        self.notifyDeviceReady = notifyDeviceReady
        self.notifyDeviceFail = notifyDeviceFail
        self.notifyRetryProgress = notifyRetryProgress
        self.notifyExecDone = notifyExecDone
        self.notifyInstallDone = notifyInstallDone
        self.notifyDeviceStop = notifyDeviceStop
        self.notifyLowBalance = notifyLowBalance
        self.notifyJasnaDone = notifyJasnaDone
        self.notifyJasnaFailed = notifyJasnaFailed
        self.notifyJasnaUploaded = notifyJasnaUploaded
        self.notifyTaskProgress = notifyTaskProgress
        self.taskProgressIntervalSec = taskProgressIntervalSec
        self.notifyRuntimeAlert = notifyRuntimeAlert
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        enabled = try c.decodeIfPresent(Bool.self, forKey: .enabled) ?? false
        botToken = try c.decodeIfPresent(String.self, forKey: .botToken) ?? ""
        chatId = try c.decodeIfPresent(String.self, forKey: .chatId) ?? ""
        messageThreadId = try c.decodeIfPresent(String.self, forKey: .messageThreadId) ?? ""
        apiBaseUrl = try c.decodeIfPresent(String.self, forKey: .apiBaseUrl) ?? ""
        silent = try c.decodeIfPresent(Bool.self, forKey: .silent) ?? false
        notifyDeviceReady = try c.decodeIfPresent(Bool.self, forKey: .notifyDeviceReady) ?? true
        notifyDeviceFail = try c.decodeIfPresent(Bool.self, forKey: .notifyDeviceFail) ?? true
        notifyRetryProgress = try c.decodeIfPresent(Bool.self, forKey: .notifyRetryProgress) ?? false
        notifyExecDone = try c.decodeIfPresent(Bool.self, forKey: .notifyExecDone) ?? false
        notifyInstallDone = try c.decodeIfPresent(Bool.self, forKey: .notifyInstallDone) ?? false
        notifyDeviceStop = try c.decodeIfPresent(Bool.self, forKey: .notifyDeviceStop) ?? true
        notifyLowBalance = try c.decodeIfPresent(Bool.self, forKey: .notifyLowBalance) ?? true
        notifyJasnaDone = try c.decodeIfPresent(Bool.self, forKey: .notifyJasnaDone) ?? true
        notifyJasnaFailed = try c.decodeIfPresent(Bool.self, forKey: .notifyJasnaFailed) ?? true
        notifyJasnaUploaded = try c.decodeIfPresent(Bool.self, forKey: .notifyJasnaUploaded) ?? true
        notifyTaskProgress = try c.decodeIfPresent(Bool.self, forKey: .notifyTaskProgress) ?? true
        taskProgressIntervalSec = try c.decodeIfPresent(Int.self, forKey: .taskProgressIntervalSec) ?? 15
        notifyRuntimeAlert = try c.decodeIfPresent(Bool.self, forKey: .notifyRuntimeAlert) ?? true
    }
}

struct AppConfig: Codable, Equatable {
    var colabEnabled: Bool?
    var colabBin: String
    var authMode: String
    var oauthConfigPath: String
    var sessionConfigPath: String
    var sshIdentityPath: String
    var httpProxy: String
    var httpsProxy: String
    var noProxy: String
    var alertLowBalance: Double
    var runtimeAlertIntervalHours: Int
    var colabRuntimeHoursPro: Double
    var colabRuntimeHoursProPlus: Double
    var colabDispatchMinRemainingMinutesPro: [String: Int]
    var colabDispatchMinRemainingMinutesProPlus: [String: Int]
    var colabAutoReleaseIdleDevicesPro: [String: Bool]
    var colabAutoReleaseIdleDevicesProPlus: [String: Bool]
    var colabBlockStopWhenJasnaRunning: Bool
    var autoRefreshSec: Int
    var language: String
    var telegram: TelegramConfig
    var jasna: JasnaConfig

    enum CodingKeys: String, CodingKey {
        case colabEnabled = "colab_enabled"
        case colabBin = "colab_bin"
        case authMode = "auth_mode"
        case oauthConfigPath = "oauth_config_path"
        case sessionConfigPath = "session_config_path"
        case sshIdentityPath = "ssh_identity_path"
        case httpProxy = "http_proxy"
        case httpsProxy = "https_proxy"
        case noProxy = "no_proxy"
        case alertLowBalance = "alert_low_balance"
        case runtimeAlertIntervalHours = "runtime_alert_interval_hours"
        case colabRuntimeHoursPro = "colab_runtime_hours_pro"
        case colabRuntimeHoursProPlus = "colab_runtime_hours_pro_plus"
        case colabDispatchMinRemainingMinutesPro = "colab_dispatch_min_remaining_minutes_pro"
        case colabDispatchMinRemainingMinutesProPlus = "colab_dispatch_min_remaining_minutes_pro_plus"
        case colabAutoReleaseIdleDevicesPro = "colab_auto_release_idle_devices_pro"
        case colabAutoReleaseIdleDevicesProPlus = "colab_auto_release_idle_devices_pro_plus"
        case colabBlockStopWhenJasnaRunning = "colab_block_stop_when_jasna_running"
        case autoRefreshSec = "auto_refresh_sec"
        case language
        case telegram
        case jasna
    }

    init(
        colabEnabled: Bool? = nil,
        colabBin: String = "",
        authMode: String = "oauth2",
        oauthConfigPath: String = "",
        sessionConfigPath: String = "",
        sshIdentityPath: String = "",
        httpProxy: String = "",
        httpsProxy: String = "",
        noProxy: String = "",
        alertLowBalance: Double = 10,
        runtimeAlertIntervalHours: Int = 6,
        colabRuntimeHoursPro: Double = SessionRuntimeStats.standardColabRuntimeHours,
        colabRuntimeHoursProPlus: Double = SessionRuntimeStats.proPlusColabRuntimeHours,
        colabDispatchMinRemainingMinutesPro: [String: Int] = [:],
        colabDispatchMinRemainingMinutesProPlus: [String: Int] = [:],
        colabAutoReleaseIdleDevicesPro: [String: Bool] = [:],
        colabAutoReleaseIdleDevicesProPlus: [String: Bool] = [:],
        colabBlockStopWhenJasnaRunning: Bool = false,
        autoRefreshSec: Int = 15,
        language: String = "zh",
        telegram: TelegramConfig = TelegramConfig(),
        jasna: JasnaConfig = JasnaConfig()
    ) {
        self.colabEnabled = colabEnabled
        self.colabBin = colabBin
        self.authMode = authMode
        self.oauthConfigPath = oauthConfigPath
        self.sessionConfigPath = sessionConfigPath
        self.sshIdentityPath = sshIdentityPath
        self.httpProxy = httpProxy
        self.httpsProxy = httpsProxy
        self.noProxy = noProxy
        self.alertLowBalance = alertLowBalance
        self.runtimeAlertIntervalHours = runtimeAlertIntervalHours
        self.colabRuntimeHoursPro = colabRuntimeHoursPro
        self.colabRuntimeHoursProPlus = colabRuntimeHoursProPlus
        self.colabDispatchMinRemainingMinutesPro = colabDispatchMinRemainingMinutesPro
        self.colabDispatchMinRemainingMinutesProPlus = colabDispatchMinRemainingMinutesProPlus
        self.colabAutoReleaseIdleDevicesPro = colabAutoReleaseIdleDevicesPro
        self.colabAutoReleaseIdleDevicesProPlus = colabAutoReleaseIdleDevicesProPlus
        self.colabBlockStopWhenJasnaRunning = colabBlockStopWhenJasnaRunning
        self.autoRefreshSec = autoRefreshSec
        self.language = language
        self.telegram = telegram
        self.jasna = jasna
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        colabEnabled = try c.decodeIfPresent(Bool.self, forKey: .colabEnabled)
        colabBin = try c.decodeIfPresent(String.self, forKey: .colabBin) ?? ""
        authMode = try c.decodeIfPresent(String.self, forKey: .authMode) ?? "oauth2"
        oauthConfigPath = try c.decodeIfPresent(String.self, forKey: .oauthConfigPath) ?? ""
        sessionConfigPath = try c.decodeIfPresent(String.self, forKey: .sessionConfigPath) ?? ""
        sshIdentityPath = try c.decodeIfPresent(String.self, forKey: .sshIdentityPath) ?? ""
        httpProxy = try c.decodeIfPresent(String.self, forKey: .httpProxy) ?? ""
        httpsProxy = try c.decodeIfPresent(String.self, forKey: .httpsProxy) ?? ""
        noProxy = try c.decodeIfPresent(String.self, forKey: .noProxy) ?? ""
        alertLowBalance = try c.decodeIfPresent(Double.self, forKey: .alertLowBalance) ?? 10
        runtimeAlertIntervalHours = try c.decodeIfPresent(Int.self, forKey: .runtimeAlertIntervalHours) ?? 6
        let decodedPro = try c.decodeIfPresent(Double.self, forKey: .colabRuntimeHoursPro) ?? SessionRuntimeStats.standardColabRuntimeHours
        colabRuntimeHoursPro = decodedPro > 0 ? decodedPro : SessionRuntimeStats.standardColabRuntimeHours
        let decodedProPlus = try c.decodeIfPresent(Double.self, forKey: .colabRuntimeHoursProPlus) ?? SessionRuntimeStats.proPlusColabRuntimeHours
        colabRuntimeHoursProPlus = decodedProPlus > 0 ? decodedProPlus : SessionRuntimeStats.proPlusColabRuntimeHours
        colabDispatchMinRemainingMinutesPro = try c.decodeIfPresent([String: Int].self, forKey: .colabDispatchMinRemainingMinutesPro) ?? [:]
        colabDispatchMinRemainingMinutesProPlus = try c.decodeIfPresent([String: Int].self, forKey: .colabDispatchMinRemainingMinutesProPlus) ?? [:]
        colabAutoReleaseIdleDevicesPro = try c.decodeIfPresent([String: Bool].self, forKey: .colabAutoReleaseIdleDevicesPro) ?? [:]
        colabAutoReleaseIdleDevicesProPlus = try c.decodeIfPresent([String: Bool].self, forKey: .colabAutoReleaseIdleDevicesProPlus) ?? [:]
        colabBlockStopWhenJasnaRunning = try c.decodeIfPresent(Bool.self, forKey: .colabBlockStopWhenJasnaRunning) ?? false
        autoRefreshSec = try c.decodeIfPresent(Int.self, forKey: .autoRefreshSec) ?? 15
        language = try c.decodeIfPresent(String.self, forKey: .language) ?? "zh"
        telegram = try c.decodeIfPresent(TelegramConfig.self, forKey: .telegram) ?? TelegramConfig()
        jasna = try c.decodeIfPresent(JasnaConfig.self, forKey: .jasna) ?? JasnaConfig()
    }
}

struct JasnaPathDefaultsBody: Encodable {
    let workDir: String
    let jasnaRoot: String
    let downloadDir: String
    let outputDir: String
    let localCopyDir: String

    enum CodingKeys: String, CodingKey {
        case workDir = "work_dir"
        case jasnaRoot = "jasna_root"
        case downloadDir = "download_dir"
        case outputDir = "output_dir"
        case localCopyDir = "local_copy_dir"
    }
}

struct AppConfigUpdateBody: Encodable {
    let colabEnabled: Bool?
    let colabBin: String
    let authMode: String
    let oauthConfigPath: String
    let sessionConfigPath: String
    let sshIdentityPath: String
    let httpProxy: String
    let httpsProxy: String
    let noProxy: String
    let alertLowBalance: Double
    let runtimeAlertIntervalHours: Int
    let colabRuntimeHoursPro: Double
    let colabRuntimeHoursProPlus: Double
    let colabDispatchMinRemainingMinutesPro: [String: Int]
    let colabDispatchMinRemainingMinutesProPlus: [String: Int]
    let colabAutoReleaseIdleDevicesPro: [String: Bool]
    let colabAutoReleaseIdleDevicesProPlus: [String: Bool]
    let colabBlockStopWhenJasnaRunning: Bool
    let autoRefreshSec: Int
    let language: String
    let telegram: TelegramConfig
    let clearTelegramToken: Bool
    let jasnaDefaults: JasnaPathDefaultsBody?

    init(config: AppConfig, clearTelegramToken: Bool = false) {
        self.colabEnabled = config.colabEnabled
        self.colabBin = config.colabBin
        self.authMode = config.authMode
        self.oauthConfigPath = config.oauthConfigPath
        self.sessionConfigPath = config.sessionConfigPath
        self.sshIdentityPath = config.sshIdentityPath
        self.httpProxy = config.httpProxy
        self.httpsProxy = config.httpsProxy
        self.noProxy = config.noProxy
        self.alertLowBalance = config.alertLowBalance
        self.runtimeAlertIntervalHours = config.runtimeAlertIntervalHours
        self.colabRuntimeHoursPro = config.colabRuntimeHoursPro
        self.colabRuntimeHoursProPlus = config.colabRuntimeHoursProPlus
        self.colabDispatchMinRemainingMinutesPro = Self.sanitizeMinutes(config.colabDispatchMinRemainingMinutesPro)
        self.colabDispatchMinRemainingMinutesProPlus = Self.sanitizeMinutes(config.colabDispatchMinRemainingMinutesProPlus)
        self.colabAutoReleaseIdleDevicesPro = Self.sanitizeToggles(
            config.colabAutoReleaseIdleDevicesPro,
            limits: self.colabDispatchMinRemainingMinutesPro
        )
        self.colabAutoReleaseIdleDevicesProPlus = Self.sanitizeToggles(
            config.colabAutoReleaseIdleDevicesProPlus,
            limits: self.colabDispatchMinRemainingMinutesProPlus
        )
        self.colabBlockStopWhenJasnaRunning = config.colabBlockStopWhenJasnaRunning
        self.autoRefreshSec = config.autoRefreshSec
        self.language = config.language
        self.telegram = config.telegram
        self.clearTelegramToken = clearTelegramToken
        self.jasnaDefaults = JasnaPathDefaultsBody(
            workDir: config.jasna.workDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                ? "~/jasna-work"
                : config.jasna.workDir.trimmingCharacters(in: .whitespacesAndNewlines),
            jasnaRoot: config.jasna.jasnaRoot.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                ? "/root/jasna-pipeline"
                : config.jasna.jasnaRoot.trimmingCharacters(in: .whitespacesAndNewlines),
            downloadDir: config.jasna.downloadDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                ? "inputs"
                : config.jasna.downloadDir.trimmingCharacters(in: .whitespacesAndNewlines),
            outputDir: config.jasna.outputDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                ? "outputs"
                : config.jasna.outputDir.trimmingCharacters(in: .whitespacesAndNewlines),
            localCopyDir: config.jasna.localCopyDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                ? "jasna-archive"
                : config.jasna.localCopyDir.trimmingCharacters(in: .whitespacesAndNewlines)
        )
    }

    private static func sanitizeMinutes(_ raw: [String: Int]) -> [String: Int] {
        var out: [String: Int] = [:]
        for (k, v) in raw where v > 0 {
            out[k] = min(SessionRuntimeStats.maxColabRuntimeMinutes, v)
        }
        return out
    }

    private static func sanitizeToggles(_ raw: [String: Bool], limits: [String: Int]) -> [String: Bool] {
        var out: [String: Bool] = [:]
        for (k, enabled) in raw where enabled && (limits[k] ?? 0) > 0 {
            out[k] = true
        }
        return out
    }

    enum CodingKeys: String, CodingKey {
        case colabEnabled = "colab_enabled"
        case colabBin = "colab_bin"
        case authMode = "auth_mode"
        case oauthConfigPath = "oauth_config_path"
        case sessionConfigPath = "session_config_path"
        case sshIdentityPath = "ssh_identity_path"
        case httpProxy = "http_proxy"
        case httpsProxy = "https_proxy"
        case noProxy = "no_proxy"
        case alertLowBalance = "alert_low_balance"
        case runtimeAlertIntervalHours = "runtime_alert_interval_hours"
        case colabRuntimeHoursPro = "colab_runtime_hours_pro"
        case colabRuntimeHoursProPlus = "colab_runtime_hours_pro_plus"
        case colabDispatchMinRemainingMinutesPro = "colab_dispatch_min_remaining_minutes_pro"
        case colabDispatchMinRemainingMinutesProPlus = "colab_dispatch_min_remaining_minutes_pro_plus"
        case colabAutoReleaseIdleDevicesPro = "colab_auto_release_idle_devices_pro"
        case colabAutoReleaseIdleDevicesProPlus = "colab_auto_release_idle_devices_pro_plus"
        case colabBlockStopWhenJasnaRunning = "colab_block_stop_when_jasna_running"
        case autoRefreshSec = "auto_refresh_sec"
        case language
        case telegram
        case clearTelegramToken = "clear_telegram_token"
        case jasnaDefaults = "jasna_defaults"
    }
}

struct SettingsResponse: Codable {
    let config: AppConfig
    let persisted: AppConfig
    let telegramTokenSet: Bool
    let telegramTokenMasked: String
    let resolvedBin: String
    let binFound: Bool
    let sessionFilePath: String
    let colabConfigDir: String?

    enum CodingKeys: String, CodingKey {
        case config
        case persisted
        case telegramTokenSet = "telegram_token_set"
        case telegramTokenMasked = "telegram_token_masked"
        case resolvedBin = "resolved_bin"
        case binFound = "bin_found"
        case sessionFilePath = "session_file_path"
        case colabConfigDir = "colab_config_dir"
    }
}

struct SSHKeyInfo: Codable, Identifiable, Hashable {
    var id: String { path }
    let path: String
    let pubPath: String
    let keyType: String
    let publicKey: String
    let source: String
    let supported: Bool
    let note: String?

    enum CodingKeys: String, CodingKey {
        case path
        case pubPath = "pub_path"
        case keyType = "key_type"
        case publicKey = "public_key"
        case source
        case supported
        case note
    }
}

struct SSHKeyStatus: Codable {
    let ready: Bool
    let activePath: String?
    let activeType: String?
    let managedPath: String
    let keys: [SSHKeyInfo]
    let warning: String?

    enum CodingKeys: String, CodingKey {
        case ready
        case activePath = "active_path"
        case activeType = "active_type"
        case managedPath = "managed_path"
        case keys
        case warning
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        ready = try c.decodeIfPresent(Bool.self, forKey: .ready) ?? false
        activePath = try c.decodeIfPresent(String.self, forKey: .activePath)
        activeType = try c.decodeIfPresent(String.self, forKey: .activeType)
        managedPath = try c.decodeIfPresent(String.self, forKey: .managedPath) ?? ""
        keys = try c.decodeIfPresent([SSHKeyInfo].self, forKey: .keys) ?? []
        warning = try c.decodeIfPresent(String.self, forKey: .warning)
    }
}

struct DetectedChat: Codable, Identifiable, Hashable {
    var id: String { chatId }
    let chatId: String
    let type: String
    let title: String
    let username: String?

    enum CodingKeys: String, CodingKey {
        case chatId = "chat_id"
        case type
        case title
        case username
    }
}

struct NotificationRecord: Codable, Identifiable, Hashable {
    let id: String
    let eventType: String
    let title: String
    let success: Bool
    let error: String?
    let sentAt: String

    enum CodingKeys: String, CodingKey {
        case id
        case eventType = "event_type"
        case title
        case success
        case error
        case sentAt = "sent_at"
    }
}

struct ProxyTestResponse: Codable {
    let ok: Bool
    let status: Int?
    let latencyMs: Int64
    let proxy: String?
    let error: String?

    enum CodingKeys: String, CodingKey {
        case ok
        case status
        case latencyMs = "latency_ms"
        case proxy
        case error
    }
}

struct HistorySessionSummary: Codable, Identifiable, Hashable {
    var id: String { session }
    let session: String
    let eventCount: Int
    let firstEventAt: String?
    let lastEventAt: String?
    let hardware: String?
    let variant: String?
    let machineShape: String?
    let terminated: Bool
    let fileSizeBytes: Int64

    enum CodingKeys: String, CodingKey {
        case session
        case eventCount = "event_count"
        case firstEventAt = "first_event_at"
        case lastEventAt = "last_event_at"
        case hardware
        case variant
        case machineShape = "machine_shape"
        case terminated
        case fileSizeBytes = "file_size_bytes"
    }
}

enum AnyCodableValue: Codable, Hashable {
    case string(String)
    case int(Int64)
    case double(Double)
    case bool(Bool)
    case array([AnyCodableValue])
    case object([String: AnyCodableValue])
    case null

    init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if c.decodeNil() {
            self = .null
        } else if let b = try? c.decode(Bool.self) {
            self = .bool(b)
        } else if let i = try? c.decode(Int64.self) {
            self = .int(i)
        } else if let d = try? c.decode(Double.self) {
            self = .double(d)
        } else if let s = try? c.decode(String.self) {
            self = .string(s)
        } else if let a = try? c.decode([AnyCodableValue].self) {
            self = .array(a)
        } else if let o = try? c.decode([String: AnyCodableValue].self) {
            self = .object(o)
        } else {
            self = .null
        }
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        switch self {
        case .string(let s): try c.encode(s)
        case .int(let i): try c.encode(i)
        case .double(let d): try c.encode(d)
        case .bool(let b): try c.encode(b)
        case .array(let a): try c.encode(a)
        case .object(let o): try c.encode(o)
        case .null: try c.encodeNil()
        }
    }

    var displayString: String {
        switch self {
        case .string(let s): return s
        case .int(let i): return String(i)
        case .double(let d): return String(d)
        case .bool(let b): return b ? "true" : "false"
        case .null: return "null"
        case .array(let a):
            return "[" + a.map(\.displayString).joined(separator: ", ") + "]"
        case .object(let o):
            return "{" + o.map { "\($0.key): \($0.value.displayString)" }.sorted().joined(separator: ", ") + "}"
        }
    }
}

struct HistoryEvent: Codable, Identifiable, Hashable {
    var id: String { "\(timestamp)_\(eventType)_\(raw.hashValue)" }
    let timestamp: String
    let eventType: String
    let raw: [String: AnyCodableValue]

    enum CodingKeys: String, CodingKey {
        case timestamp
        case eventType = "event_type"
        case raw
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        timestamp = try c.decodeIfPresent(String.self, forKey: .timestamp) ?? ""
        eventType = try c.decodeIfPresent(String.self, forKey: .eventType) ?? ""
        raw = try c.decodeIfPresent([String: AnyCodableValue].self, forKey: .raw) ?? [:]
    }
}
