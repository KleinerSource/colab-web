import Foundation
import SwiftUI

enum ActivityLogLevel: String, Codable, CaseIterable, Identifiable {
    case success
    case error
    case warning
    case info

    var id: String { rawValue }

    static func from(_ raw: String) -> ActivityLogLevel {
        switch raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "success": return .success
        case "error": return .error
        case "warning": return .warning
        default: return .info
        }
    }

    var label: String {
        switch self {
        case .success: return "成功"
        case .error: return "失败"
        case .warning: return "警告"
        case .info: return "信息"
        }
    }

    var icon: String {
        switch self {
        case .success: return "checkmark.circle.fill"
        case .error: return "xmark.octagon.fill"
        case .warning: return "exclamationmark.triangle.fill"
        case .info: return "info.circle.fill"
        }
    }

    var color: Color {
        switch self {
        case .success: return .green
        case .error: return .red
        case .warning: return .orange
        case .info: return .blue
        }
    }

    var toastKind: ToastMessage.Kind {
        switch self {
        case .success: return .success
        case .error: return .error
        case .warning: return .warning
        case .info: return .info
        }
    }
}

enum ActivityLogCategory {
    static let orderedKeys: [String] = [
        "device",
        "jasna",
        "download",
        "job",
        "file",
        "account",
        "alert",
        "telegram",
        "system",
    ]

    static func label(for raw: String) -> String {
        switch raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "device": return "设备管理"
        case "jasna": return "Jasna LTX"
        case "download": return "批量下载"
        case "job": return "后台任务"
        case "file": return "文件操作"
        case "account": return "账号管理"
        case "alert": return "预警告警"
        case "telegram": return "Telegram"
        case "system": return "系统设置"
        default: return raw.isEmpty ? "系统" : raw
        }
    }

    static func targetLabel(for rawTab: String?) -> String? {
        guard let rawTab = rawTab?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(), !rawTab.isEmpty else {
            return nil
        }
        switch rawTab {
        case "dashboard": return "前往总览"
        case "devices": return "前往设备"
        case "jasna": return "前往 Jasna"
        case "terminal": return "前往终端"
        case "files": return "前往文件"
        case "workbench": return "前往工作台"
        case "packages": return "前往包管理"
        case "accounts": return "前往账号"
        case "settings": return "前往设置"
        case "logs": return nil
        default: return nil
        }
    }
}

struct ActivityLogEntry: Codable, Identifiable, Equatable {
    let id: String
    let seq: Int64
    let timestamp: String
    let level: String
    let category: String
    let action: String?
    let title: String
    let detail: String?
    let accountId: String?
    let accountName: String?
    let accountColor: String?
    let session: String?
    let sessionName: String?
    let targetId: String?
    let targetTab: String?

    enum CodingKeys: String, CodingKey {
        case id
        case seq
        case timestamp
        case level
        case category
        case action
        case title
        case detail
        case accountId = "account_id"
        case accountName = "account_name"
        case accountColor = "account_color"
        case session
        case sessionName = "session_name"
        case targetId = "target_id"
        case targetTab = "target_tab"
    }

    init(
        id: String,
        seq: Int64,
        timestamp: String,
        level: String,
        category: String,
        action: String? = nil,
        title: String,
        detail: String? = nil,
        accountId: String? = nil,
        accountName: String? = nil,
        accountColor: String? = nil,
        session: String? = nil,
        sessionName: String? = nil,
        targetId: String? = nil,
        targetTab: String? = nil
    ) {
        self.id = id
        self.seq = seq
        self.timestamp = timestamp
        self.level = level
        self.category = category
        self.action = action
        self.title = title
        self.detail = detail
        self.accountId = accountId
        self.accountName = accountName
        self.accountColor = accountColor
        self.session = session
        self.sessionName = sessionName
        self.targetId = targetId
        self.targetTab = targetTab
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? UUID().uuidString
        seq = try c.decodeIfPresent(Int64.self, forKey: .seq) ?? 0
        timestamp = try c.decodeIfPresent(String.self, forKey: .timestamp) ?? ""
        level = try c.decodeIfPresent(String.self, forKey: .level) ?? "info"
        category = try c.decodeIfPresent(String.self, forKey: .category) ?? "system"
        action = try c.decodeIfPresent(String.self, forKey: .action)
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        detail = try c.decodeIfPresent(String.self, forKey: .detail)
        accountId = try c.decodeIfPresent(String.self, forKey: .accountId)
        accountName = try c.decodeIfPresent(String.self, forKey: .accountName)
        accountColor = try c.decodeIfPresent(String.self, forKey: .accountColor)
        session = try c.decodeIfPresent(String.self, forKey: .session)
        sessionName = try c.decodeIfPresent(String.self, forKey: .sessionName)
        targetId = try c.decodeIfPresent(String.self, forKey: .targetId)
        targetTab = try c.decodeIfPresent(String.self, forKey: .targetTab)
    }

    var logLevel: ActivityLogLevel {
        ActivityLogLevel.from(level)
    }

    var categoryLabel: String {
        ActivityLogCategory.label(for: category)
    }
}

struct ActivityLogCounts: Codable, Equatable {
    let all: Int
    let success: Int
    let error: Int
    let warning: Int
    let info: Int

    static let empty = ActivityLogCounts(all: 0, success: 0, error: 0, warning: 0, info: 0)

    init(all: Int, success: Int, error: Int, warning: Int, info: Int) {
        self.all = all
        self.success = success
        self.error = error
        self.warning = warning
        self.info = info
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        all = try c.decodeIfPresent(Int.self, forKey: .all) ?? 0
        success = try c.decodeIfPresent(Int.self, forKey: .success) ?? 0
        error = try c.decodeIfPresent(Int.self, forKey: .error) ?? 0
        warning = try c.decodeIfPresent(Int.self, forKey: .warning) ?? 0
        info = try c.decodeIfPresent(Int.self, forKey: .info) ?? 0
    }
}

struct ActivityLogsResponse: Codable, Equatable {
    let entries: [ActivityLogEntry]
    let total: Int
    let hasMore: Bool
    let latestSeq: Int64
    let lastReadSeq: Int64?
    let readSeqs: [Int64]
    let counts: ActivityLogCounts

    enum CodingKeys: String, CodingKey {
        case entries
        case total
        case hasMore = "has_more"
        case latestSeq = "latest_seq"
        case lastReadSeq = "last_read_seq"
        case readSeqs = "read_seqs"
        case counts
    }

    init(
        entries: [ActivityLogEntry],
        total: Int,
        hasMore: Bool,
        latestSeq: Int64,
        lastReadSeq: Int64? = nil,
        readSeqs: [Int64] = [],
        counts: ActivityLogCounts
    ) {
        self.entries = entries
        self.total = total
        self.hasMore = hasMore
        self.latestSeq = latestSeq
        self.lastReadSeq = lastReadSeq
        self.readSeqs = readSeqs
        self.counts = counts
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        entries = try c.decodeIfPresent([ActivityLogEntry].self, forKey: .entries) ?? []
        total = try c.decodeIfPresent(Int.self, forKey: .total) ?? entries.count
        hasMore = try c.decodeIfPresent(Bool.self, forKey: .hasMore) ?? false
        latestSeq = try c.decodeIfPresent(Int64.self, forKey: .latestSeq) ?? 0
        lastReadSeq = try c.decodeIfPresent(Int64.self, forKey: .lastReadSeq)
        readSeqs = try c.decodeIfPresent([Int64].self, forKey: .readSeqs) ?? []
        counts = try c.decodeIfPresent(ActivityLogCounts.self, forKey: .counts) ?? .empty
    }
}

struct ClearLogsResponse: Codable, Equatable {
    let deleted: Int
    let remaining: Int
    let latestSeq: Int64?
    let lastReadSeq: Int64?
    let readSeqs: [Int64]?

    enum CodingKeys: String, CodingKey {
        case deleted
        case remaining
        case latestSeq = "latest_seq"
        case lastReadSeq = "last_read_seq"
        case readSeqs = "read_seqs"
    }
}

struct LogsClearedPayload: Codable, Equatable {
    let latestSeq: Int64?
    let lastReadSeq: Int64?
    let readSeqs: [Int64]?

    enum CodingKeys: String, CodingKey {
        case latestSeq = "latest_seq"
        case lastReadSeq = "last_read_seq"
        case readSeqs = "read_seqs"
    }
}

struct LogsReadPayload: Codable, Equatable {
    let lastReadSeq: Int64
    let latestSeq: Int64?
    let readSeqs: [Int64]?

    enum CodingKeys: String, CodingKey {
        case lastReadSeq = "last_read_seq"
        case latestSeq = "latest_seq"
        case readSeqs = "read_seqs"
    }
}

struct MarkLogsReadRequest: Encodable {
    let seq: Int64?
    let single: Bool?
}
