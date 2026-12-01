import Foundation

struct LogLine: Codable, Identifiable, Hashable {
    var id: Int { seq }

    let seq: Int
    let stream: String
    let text: String
    let timestamp: String
}

struct Artifact: Codable, Identifiable, Hashable {
    var id: String { name + url }

    let name: String
    let contentType: String
    let size: Int64
    let url: String

    enum CodingKeys: String, CodingKey {
        case name
        case contentType = "content_type"
        case size
        case url
    }

    var isImage: Bool {
        contentType.lowercased().hasPrefix("image/")
    }
}

struct Job: Codable, Identifiable, Hashable {
    let id: String
    let type: String
    let session: String?
    let title: String
    let status: String
    let exitCode: Int
    let createdAt: String
    let startedAt: String?
    let finishedAt: String?
    let error: String?
    let hint: String?
    let artifacts: [Artifact]
    let lineCount: Int
    let attempt: Int?
    let maxRetries: Int?
    let autoRetry: Bool?
    let retryIntervalSec: Int?
    let nextRetryAt: String?
    let lastError: String?

    enum CodingKeys: String, CodingKey {
        case id
        case type
        case session
        case title
        case status
        case exitCode = "exit_code"
        case createdAt = "created_at"
        case startedAt = "started_at"
        case finishedAt = "finished_at"
        case error
        case hint
        case artifacts
        case lineCount = "line_count"
        case attempt
        case maxRetries = "max_retries"
        case autoRetry = "auto_retry"
        case retryIntervalSec = "retry_interval_sec"
        case nextRetryAt = "next_retry_at"
        case lastError = "last_error"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        type = try c.decodeIfPresent(String.self, forKey: .type) ?? ""
        session = try c.decodeIfPresent(String.self, forKey: .session)
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        status = try c.decodeIfPresent(String.self, forKey: .status) ?? "pending"
        exitCode = try c.decodeIfPresent(Int.self, forKey: .exitCode) ?? 0
        createdAt = try c.decodeIfPresent(String.self, forKey: .createdAt) ?? ""
        startedAt = try c.decodeIfPresent(String.self, forKey: .startedAt)
        finishedAt = try c.decodeIfPresent(String.self, forKey: .finishedAt)
        error = try c.decodeIfPresent(String.self, forKey: .error)
        hint = try c.decodeIfPresent(String.self, forKey: .hint)
        artifacts = try c.decodeIfPresent([Artifact].self, forKey: .artifacts) ?? []
        lineCount = try c.decodeIfPresent(Int.self, forKey: .lineCount) ?? 0
        attempt = try c.decodeIfPresent(Int.self, forKey: .attempt)
        maxRetries = try c.decodeIfPresent(Int.self, forKey: .maxRetries)
        autoRetry = try c.decodeIfPresent(Bool.self, forKey: .autoRetry)
        retryIntervalSec = try c.decodeIfPresent(Int.self, forKey: .retryIntervalSec)
        nextRetryAt = try c.decodeIfPresent(String.self, forKey: .nextRetryAt)
        lastError = try c.decodeIfPresent(String.self, forKey: .lastError)
    }

    var isActive: Bool {
        status == "pending" || status == "running" || status == "retrying"
    }
}

struct JobDetail: Codable, Identifiable {
    var id: String { job.id }
    let job: Job
    let logs: [LogLine]

    init(from decoder: Decoder) throws {
        job = try Job(from: decoder)
        let c = try decoder.container(keyedBy: CodingKeys.self)
        logs = try c.decodeIfPresent([LogLine].self, forKey: .logs) ?? []
    }

    private enum CodingKeys: String, CodingKey {
        case logs
    }
}

struct JobsListResponse: Codable {
    let jobs: [Job]

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        jobs = try c.decodeIfPresent([Job].self, forKey: .jobs) ?? []
    }
}

struct JobEnvelope: Codable {
    let job: Job
}

struct ExecCodeRequest: Encodable {
    let code: String
    let timeoutSec: Double
    let env: [String: String]?
    let capturePlot: Bool

    enum CodingKeys: String, CodingKey {
        case code
        case timeoutSec = "timeout_sec"
        case env
        case capturePlot = "capture_plot"
    }
}

struct RunEphemeralRequest: Encodable {
    let session: String?
    let gpu: String?
    let tpu: String?
    let highMem: Bool
    let keep: Bool
    let timeoutSec: Double
    let env: [String: String]?
    let code: String
    let scriptArgs: [String]?

    enum CodingKeys: String, CodingKey {
        case session
        case gpu
        case tpu
        case highMem = "high_mem"
        case keep
        case timeoutSec = "timeout_sec"
        case env
        case code
        case scriptArgs = "script_args"
    }
}
