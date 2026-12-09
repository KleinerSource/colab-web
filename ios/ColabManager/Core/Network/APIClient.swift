import Foundation

enum APIError: LocalizedError, Equatable {
    case invalidURL
    case unauthorized(String)
    case serverError(status: Int, message: String, hint: String?)
    case network(String)
    case decoding(String)

    var errorDescription: String? {
        switch self {
        case .invalidURL:
            return "服务器地址无效，请检查 URL 格式"
        case .unauthorized(let msg):
            return msg.isEmpty ? "访问令牌无效或未授权 (--token)" : msg
        case .serverError(_, let message, let hint):
            if let hint = hint, !hint.isEmpty {
                return "\(message)\n建议：\(hint)"
            }
            return message
        case .network(let msg):
            return "网络请求失败：\(msg)"
        case .decoding(let msg):
            return "响应数据解析失败：\(msg)"
        }
    }
}

extension Error {
    var isRequestCancellation: Bool {
        if self is CancellationError {
            return true
        }
        if let urlError = self as? URLError, urlError.code == .cancelled {
            return true
        }
        let nsError = self as NSError
        return nsError.domain == NSURLErrorDomain && nsError.code == NSURLErrorCancelled
    }
}

private struct ServerErrorPayload: Decodable {
    let error: String?
    let hint: String?
}

struct GenericOKResponse: Codable {
    let ok: Bool?
    let message: String?
}

private final class UploadProgressDelegate: NSObject, URLSessionTaskDelegate {
    private let onProgress: (Double, Int64, Int64) -> Void

    init(onProgress: @escaping (Double, Int64, Int64) -> Void) {
        self.onProgress = onProgress
    }

    func urlSession(
        _ session: URLSession,
        task: URLSessionTask,
        didSendBodyData bytesSent: Int64,
        totalBytesSent: Int64,
        totalBytesExpectedToSend: Int64
    ) {
        guard totalBytesExpectedToSend > 0 else { return }
        let ratio = min(1.0, max(0.0, Double(totalBytesSent) / Double(totalBytesExpectedToSend)))
        DispatchQueue.main.async {
            self.onProgress(ratio, totalBytesSent, totalBytesExpectedToSend)
        }
    }
}

final class APIClient {
    private let profileStore: ServerProfileStore
    private let session: URLSession
    private let decoder: JSONDecoder
    private let encoder: JSONEncoder

    init(profileStore: ServerProfileStore, session: URLSession = .shared) {
        self.profileStore = profileStore
        self.session = session
        self.decoder = JSONDecoder()
        self.encoder = JSONEncoder()
    }

    var currentBaseURL: String {
        profileStore.activeProfile?.baseURL ?? ""
    }

    var currentToken: String {
        profileStore.activeToken
    }

    static func encodePathSegment(_ value: String) -> String {
        var allowed = CharacterSet.urlPathAllowed
        allowed.remove(charactersIn: "/?#")
        return value.addingPercentEncoding(withAllowedCharacters: allowed) ?? value
    }

    func buildURL(
        path: String,
        query: [URLQueryItem] = [],
        overrideBaseURL: String? = nil
    ) throws -> URL {
        let base = ServerProfile.normalizeBaseURL(overrideBaseURL ?? currentBaseURL)
        guard !base.isEmpty, var comps = URLComponents(string: base) else {
            throw APIError.invalidURL
        }
        let cleanPath = path.hasPrefix("/") ? path : "/" + path
        comps.percentEncodedPath = (comps.percentEncodedPath == "/" ? "" : comps.percentEncodedPath) + cleanPath
        if !query.isEmpty {
            comps.queryItems = query
        }
        guard let url = comps.url else {
            throw APIError.invalidURL
        }
        return url
    }

    func buildRequest(
        path: String,
        method: String = "GET",
        query: [URLQueryItem] = [],
        bodyData: Data? = nil,
        contentType: String? = nil,
        overrideBaseURL: String? = nil,
        overrideToken: String? = nil,
        timeout: TimeInterval = 45
    ) throws -> URLRequest {
        let url = try buildURL(path: path, query: query, overrideBaseURL: overrideBaseURL)
        var req = URLRequest(url: url, timeoutInterval: timeout)
        req.httpMethod = method
        let token = overrideToken ?? currentToken
        if !token.isEmpty {
            req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        if let contentType = contentType {
            req.setValue(contentType, forHTTPHeaderField: "Content-Type")
        }
        if let bodyData = bodyData {
            req.httpBody = bodyData
        }
        return req
    }

    static func parseServerError(status: Int, data: Data) -> APIError {
        if let payload = try? JSONDecoder().decode(ServerErrorPayload.self, from: data),
           let msg = payload.error, !msg.isEmpty {
            if status == 401 {
                return .unauthorized(msg)
            }
            return .serverError(status: status, message: msg, hint: payload.hint)
        }
        let rawText = String(data: data, encoding: .utf8)?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if status == 401 {
            return .unauthorized(rawText)
        }
        return .serverError(status: status, message: rawText.isEmpty ? "HTTP \(status)" : rawText, hint: nil)
    }

    func request<T: Decodable>(
        _ path: String,
        method: String = "GET",
        query: [URLQueryItem] = [],
        body: Encodable? = nil,
        overrideBaseURL: String? = nil,
        overrideToken: String? = nil,
        timeout: TimeInterval = 45
    ) async throws -> T {
        var data: Data?
        var contentType: String?
        if let body = body {
            data = try encoder.encode(AnyEncodable(body))
            contentType = "application/json"
        }
        let req = try buildRequest(
            path: path,
            method: method,
            query: query,
            bodyData: data,
            contentType: contentType,
            overrideBaseURL: overrideBaseURL,
            overrideToken: overrideToken,
            timeout: timeout
        )
        let respData: Data
        let response: URLResponse
        do {
            (respData, response) = try await session.data(for: req)
        } catch {
            if error.isRequestCancellation {
                throw CancellationError()
            }
            throw APIError.network(error.localizedDescription)
        }
        guard let http = response as? HTTPURLResponse else {
            throw APIError.network("无效的 HTTP 响应")
        }
        guard (200..<300).contains(http.statusCode) else {
            throw Self.parseServerError(status: http.statusCode, data: respData)
        }
        do {
            return try decoder.decode(T.self, from: respData)
        } catch {
            throw APIError.decoding(error.localizedDescription)
        }
    }

    // MARK: - Auth & System

    func authStatus(baseURL: String? = nil, token: String? = nil) async throws -> AuthStatusResponse {
        try await request("/api/auth/status", overrideBaseURL: baseURL, overrideToken: token, timeout: 12)
    }

    func authVerify(baseURL: String? = nil, token: String) async throws -> AuthVerifyResponse {
        try await request("/api/auth/verify", method: "POST", body: ["token": token], overrideBaseURL: baseURL, overrideToken: token, timeout: 12)
    }

    func health(baseURL: String? = nil, token: String? = nil) async throws -> HealthInfo {
        try await request("/api/health", overrideBaseURL: baseURL, overrideToken: token, timeout: 15)
    }

    func usage(force: Bool = false, account: String? = nil) async throws -> UsageInfo {
        var query: [URLQueryItem] = []
        if force {
            query.append(URLQueryItem(name: "force", value: "1"))
        }
        if let account = account, !account.isEmpty, account != "all" {
            query.append(URLQueryItem(name: "account", value: account))
        }
        return try await request("/api/usage", query: query)
    }

    func whoami(force: Bool = false, account: String? = nil) async throws -> WhoAmIInfo {
        var query: [URLQueryItem] = []
        if force {
            query.append(URLQueryItem(name: "force", value: "1"))
        }
        if let account = account, !account.isEmpty, account != "all" {
            query.append(URLQueryItem(name: "account", value: account))
        }
        return try await request("/api/whoami", query: query)
    }

    func whoamiAll(force: Bool = false) async throws -> [WhoAmIInfo] {
        var query = [URLQueryItem(name: "all", value: "1")]
        if force {
            query.append(URLQueryItem(name: "force", value: "1"))
        }
        let res: WhoAmIAllResponse = try await request("/api/whoami", query: query)
        return res.accounts
    }

    func checkUpdate() async throws -> UpdateCheckResponse {
        try await request("/api/update/check", method: "POST")
    }

    func systemLogs(lines: Int = 200, q: String = "") async throws -> SystemLogsResponse {
        try await request("/api/system/logs", query: [
            URLQueryItem(name: "lines", value: String(lines)),
            URLQueryItem(name: "q", value: q)
        ])
    }

    // MARK: - Activity Log Center

    func buildActivityLogsQueryItems(
        level: String? = nil,
        category: String? = nil,
        account: String? = nil,
        session: String? = nil,
        q: String? = nil,
        beforeSeq: Int64? = nil,
        limit: Int? = nil
    ) -> [URLQueryItem] {
        var query: [URLQueryItem] = []
        if let level = level?.trimmingCharacters(in: .whitespacesAndNewlines), !level.isEmpty, level != "all" {
            query.append(URLQueryItem(name: "level", value: level))
        }
        if let category = category?.trimmingCharacters(in: .whitespacesAndNewlines), !category.isEmpty, category != "all" {
            query.append(URLQueryItem(name: "category", value: category))
        }
        if let account = account?.trimmingCharacters(in: .whitespacesAndNewlines), !account.isEmpty, account != "all" {
            query.append(URLQueryItem(name: "account", value: account))
        }
        if let session = session?.trimmingCharacters(in: .whitespacesAndNewlines), !session.isEmpty {
            query.append(URLQueryItem(name: "session", value: session))
        }
        if let q = q?.trimmingCharacters(in: .whitespacesAndNewlines), !q.isEmpty {
            query.append(URLQueryItem(name: "q", value: q))
        }
        if let beforeSeq = beforeSeq, beforeSeq > 0 {
            query.append(URLQueryItem(name: "before_seq", value: String(beforeSeq)))
        }
        if let limit = limit, limit > 0 {
            query.append(URLQueryItem(name: "limit", value: String(limit)))
        }
        return query
    }

    func listActivityLogs(
        level: String? = nil,
        category: String? = nil,
        account: String? = nil,
        session: String? = nil,
        q: String? = nil,
        beforeSeq: Int64? = nil,
        limit: Int = 80
    ) async throws -> ActivityLogsResponse {
        let query = buildActivityLogsQueryItems(
            level: level,
            category: category,
            account: account,
            session: session,
            q: q,
            beforeSeq: beforeSeq,
            limit: limit
        )
        return try await request("/api/logs", query: query)
    }

    func clearActivityLogs(
        level: String? = nil,
        category: String? = nil,
        account: String? = nil
    ) async throws -> ClearLogsResponse {
        let query = buildActivityLogsQueryItems(level: level, category: category, account: account)
        return try await request("/api/logs", method: "DELETE", query: query)
    }

    func markActivityLogsRead(seq: Int64? = nil, single: Bool = false) async throws -> LogsReadPayload {
        try await request(
            "/api/logs/read",
            method: "POST",
            body: MarkLogsReadRequest(seq: seq, single: single ? true : nil)
        )
    }

    func downloadExportedLogs(
        format: String = "txt",
        level: String? = nil,
        category: String? = nil,
        account: String? = nil,
        q: String? = nil
    ) async throws -> URL {
        let fmt = format == "json" ? "json" : "txt"
        var query = [URLQueryItem(name: "format", value: fmt)]
        query.append(contentsOf: buildActivityLogsQueryItems(level: level, category: category, account: account, q: q))
        let req = try buildRequest(path: "/api/logs/export", query: query, timeout: 60)
        return try await downloadToTemp(request: req, suggestedFilename: "jasna-studio-logs.\(fmt)")
    }

    // MARK: - Accounts Management

    func listAccounts() async throws -> AccountsListResponse {
        try await request("/api/accounts")
    }

    func createAccount(_ payload: CreateAccountRequest) async throws -> AccountSummary {
        let res: AccountEnvelope = try await request("/api/accounts", method: "POST", body: payload)
        return res.account
    }

    func updateAccount(id: String, payload: UpdateAccountRequest) async throws -> AccountSummary {
        let seg = Self.encodePathSegment(id)
        let res: AccountEnvelope = try await request("/api/accounts/\(seg)", method: "PUT", body: payload)
        return res.account
    }

    func deleteAccount(id: String) async throws -> DeleteAccountResponse {
        let seg = Self.encodePathSegment(id)
        return try await request("/api/accounts/\(seg)", method: "DELETE")
    }

    func setDefaultAccount(id: String) async throws -> SetDefaultAccountResponse {
        let seg = Self.encodePathSegment(id)
        return try await request("/api/accounts/\(seg)/default", method: "POST")
    }

    func refreshAccount(id: String) async throws -> AccountSummary {
        let seg = Self.encodePathSegment(id)
        let res: AccountEnvelope = try await request("/api/accounts/\(seg)/refresh", method: "POST", timeout: 30)
        return res.account
    }

    func startAccountOAuth(_ payload: OAuthStartRequest) async throws -> OAuthStartResponse {
        try await request("/api/accounts/oauth/start", method: "POST", body: payload, timeout: 20)
    }

    func exchangeAccountOAuth(_ payload: OAuthExchangeRequest) async throws -> OAuthExchangeResponse {
        try await request("/api/accounts/oauth/exchange", method: "POST", body: payload, timeout: 30)
    }

    func testAccountProxy(id: String, payload: ProxyTestRequest? = nil) async throws -> ProxyTestResponse {
        let seg = Self.encodePathSegment(id)
        return try await request("/api/accounts/\(seg)/test-proxy", method: "POST", body: payload, timeout: 20)
    }

    // MARK: - Compute Nodes & Providers

    func listNodes(force: Bool = false, provider: String? = nil, account: String? = nil) async throws -> [SessionInfo] {
        var query: [URLQueryItem] = []
        if force {
            query.append(URLQueryItem(name: "force", value: "1"))
        }
        if let provider = provider?.trimmingCharacters(in: .whitespacesAndNewlines), !provider.isEmpty, provider != "all" {
            query.append(URLQueryItem(name: "provider", value: provider))
        }
        if let account = account?.trimmingCharacters(in: .whitespacesAndNewlines), !account.isEmpty, account != "all" {
            query.append(URLQueryItem(name: "account", value: account))
        }
        let res: SessionsListResponse = try await request("/api/nodes", query: query, timeout: 30)
        return res.sessions
    }

    func getLocalNode() async throws -> LocalNodeStatusResponse {
        try await request("/api/nodes/local")
    }

    func updateLocalNode(_ config: LocalNodeConfig) async throws -> LocalNodeStatusResponse {
        try await request("/api/nodes/local", method: "PUT", body: config)
    }

    func listSSHNodes() async throws -> [SSHNodeConfig] {
        let res: SSHNodesResponse = try await request("/api/nodes/ssh")
        return res.nodes
    }

    func createSSHNode(_ payload: SSHNodeUpsertRequest) async throws -> SSHNodeMutationResponse {
        try await request("/api/nodes/ssh", method: "POST", body: payload, timeout: 30)
    }

    func updateSSHNode(id: String, payload: SSHNodeUpsertRequest) async throws -> SSHNodeMutationResponse {
        let seg = Self.encodePathSegment(id)
        return try await request("/api/nodes/ssh/\(seg)", method: "PUT", body: payload, timeout: 30)
    }

    func deleteSSHNode(id: String) async throws {
        struct Resp: Codable { let deleted: String? }
        let seg = Self.encodePathSegment(id)
        let _: Resp = try await request("/api/nodes/ssh/\(seg)", method: "DELETE")
    }

    func testSSHNodeConfig(_ payload: SSHTestRequest) async throws -> SSHTestResult {
        try await request("/api/nodes/ssh/test", method: "POST", body: payload, timeout: 25)
    }

    func testSSHNode(id: String, payload: SSHTestRequest? = nil) async throws -> SSHTestResult {
        let seg = Self.encodePathSegment(id)
        return try await request("/api/nodes/ssh/\(seg)/test", method: "POST", body: payload, timeout: 25)
    }

    func installSSHNodeKey(id: String, payload: SSHInstallKeyRequest? = nil) async throws -> SSHNodeMutationResponse {
        let seg = Self.encodePathSegment(id)
        return try await request("/api/nodes/ssh/\(seg)/install-key", method: "POST", body: payload ?? SSHInstallKeyRequest(), timeout: 30)
    }

    // MARK: - Sessions / Devices

    func listSessions(force: Bool = false, account: String? = nil) async throws -> [SessionInfo] {
        do {
            return try await listNodes(force: force, account: account)
        } catch APIError.serverError(let status, _, _) where status == 404 {
            var query: [URLQueryItem] = []
            if force {
                query.append(URLQueryItem(name: "force", value: "1"))
            }
            if let account = account, !account.isEmpty, account != "all" {
                query.append(URLQueryItem(name: "account", value: account))
            }
            let res: SessionsListResponse = try await request("/api/sessions", query: query)
            return res.sessions
        }
    }

    func createSession(_ payload: CreateSessionRequest) async throws -> Job {
        let res: JobEnvelope = try await request("/api/sessions", method: "POST", body: payload)
        return res.job
    }

    func stopSession(_ name: String) async throws {
        let seg = Self.encodePathSegment(name)
        let _: [String: String] = try await request("/api/sessions/\(seg)/stop", method: "POST")
    }

    func adoptOrphanSession(
        accountId: String?,
        endpoint: String,
        name: String? = nil,
        key: String? = nil
    ) async throws -> AdoptOrphanSessionResponse {
        struct Req: Encodable {
            let accountId: String?
            let endpoint: String
            let name: String?
            let key: String?

            enum CodingKeys: String, CodingKey {
                case accountId = "account_id"
                case endpoint
                case name
                case key
            }
        }
        return try await request(
            "/api/sessions/orphan/adopt",
            method: "POST",
            body: Req(
                accountId: (accountId?.isEmpty == false) ? accountId : nil,
                endpoint: endpoint,
                name: name?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false ? name : nil,
                key: (key?.isEmpty == false) ? key : nil
            ),
            timeout: 30
        )
    }

    func stopOrphanSession(
        accountId: String?,
        endpoint: String,
        key: String? = nil
    ) async throws -> StopOrphanSessionResponse {
        struct Req: Encodable {
            let accountId: String?
            let endpoint: String
            let key: String?

            enum CodingKeys: String, CodingKey {
                case accountId = "account_id"
                case endpoint
                case key
            }
        }
        return try await request(
            "/api/sessions/orphan/stop",
            method: "POST",
            body: Req(
                accountId: (accountId?.isEmpty == false) ? accountId : nil,
                endpoint: endpoint,
                key: (key?.isEmpty == false) ? key : nil
            ),
            timeout: 30
        )
    }

    func stopIdleSessions(account: String? = nil) async throws -> (stopped: [String], errors: [String]) {
        struct Resp: Codable {
            let stopped: [String]?
            let errors: [String]?
        }
        var query: [URLQueryItem] = []
        if let account = account, !account.isEmpty, account != "all" {
            query.append(URLQueryItem(name: "account", value: account))
        }
        let res: Resp = try await request("/api/sessions/stop-idle", method: "POST", query: query)
        return (res.stopped ?? [], res.errors ?? [])
    }

    func restartKernel(_ name: String) async throws {
        let seg = Self.encodePathSegment(name)
        let _: [String: String] = try await request("/api/sessions/\(seg)/restart-kernel", method: "POST")
    }

    func sessionURL(_ name: String) async throws -> String {
        struct Resp: Codable { let url: String }
        let seg = Self.encodePathSegment(name)
        let res: Resp = try await request("/api/sessions/\(seg)/url")
        return res.url
    }

    func telemetry(_ name: String, force: Bool = false) async throws -> DeviceTelemetry {
        let seg = Self.encodePathSegment(name)
        let q = force ? [URLQueryItem(name: "force", value: "1")] : []
        return try await request("/api/sessions/\(seg)/telemetry", query: q, timeout: 30)
    }

    func sshConfig(_ name: String) async throws -> SSHConfigBundle {
        let seg = Self.encodePathSegment(name)
        return try await request("/api/sessions/\(seg)/ssh-config")
    }

    func sshPoolStatus(_ name: String) async throws -> SSHTunnelStatus {
        let seg = Self.encodePathSegment(name)
        return try await request("/api/sessions/\(seg)/ssh-pool")
    }

    func disconnectSSHPool(_ name: String) async throws {
        struct Resp: Codable { let disconnected: Bool }
        let seg = Self.encodePathSegment(name)
        let _: Resp = try await request("/api/sessions/\(seg)/ssh-pool/disconnect", method: "POST")
    }

    // MARK: - Jobs & Code Execution

    func listJobs() async throws -> [Job] {
        let res: JobsListResponse = try await request("/api/jobs")
        return res.jobs
    }

    func getJob(_ id: String) async throws -> JobDetail {
        let seg = Self.encodePathSegment(id)
        return try await request("/api/jobs/\(seg)")
    }

    func cancelJob(_ id: String) async throws {
        struct Resp: Codable { let cancelled: String }
        let seg = Self.encodePathSegment(id)
        let _: Resp = try await request("/api/jobs/\(seg)/cancel", method: "POST")
    }

    func retryJobNow(_ id: String) async throws {
        struct Resp: Codable { let retried: String }
        let seg = Self.encodePathSegment(id)
        let _: Resp = try await request("/api/jobs/\(seg)/retry-now", method: "POST")
    }

    func execCode(session: String, payload: ExecCodeRequest) async throws -> Job {
        let seg = Self.encodePathSegment(session)
        let res: JobEnvelope = try await request("/api/sessions/\(seg)/exec", method: "POST", body: payload)
        return res.job
    }

    func execCodeFile(
        session: String,
        fileURL: URL,
        timeoutSec: Double,
        capturePlot: Bool,
        env: [String: String]
    ) async throws -> Job {
        let seg = Self.encodePathSegment(session)
        var fields: [String: String] = [
            "timeout_sec": String(timeoutSec),
            "capture_plot": capturePlot ? "1" : "0"
        ]
        if !env.isEmpty, let envData = try? JSONEncoder().encode(env), let envStr = String(data: envData, encoding: .utf8) {
            fields["env"] = envStr
        }
        let res: JobEnvelope = try await uploadMultipart(
            path: "/api/sessions/\(seg)/exec",
            fields: fields,
            fileFieldName: "file",
            fileURLs: [fileURL]
        )
        return res.job
    }

    func jobStreamRequest(jobId: String, after: Int = 0) throws -> URLRequest {
        let seg = Self.encodePathSegment(jobId)
        var query: [URLQueryItem] = []
        if after > 0 {
            query.append(URLQueryItem(name: "after", value: String(after)))
        }
        var req = try buildRequest(path: "/api/jobs/\(seg)/stream", query: query, timeout: 3600)
        req.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        return req
    }

    func artifactRequest(artifactPath: String, download: Bool = false) throws -> URLRequest {
        let query = download ? [URLQueryItem(name: "download", value: "1")] : []
        return try buildRequest(path: artifactPath, query: query, timeout: 120)
    }

    // MARK: - Files

    func listFiles(session: String, path: String, detail: Bool = true) async throws -> FileListResponse {
        let seg = Self.encodePathSegment(session)
        return try await request("/api/sessions/\(seg)/files", query: [
            URLQueryItem(name: "path", value: path),
            URLQueryItem(name: "detail", value: detail ? "1" : "0")
        ], timeout: 60)
    }

    func readFile(session: String, path: String) async throws -> FileContentResponse {
        let seg = Self.encodePathSegment(session)
        return try await request("/api/sessions/\(seg)/files/content", query: [
            URLQueryItem(name: "path", value: path)
        ])
    }

    func writeFile(session: String, path: String, content: String) async throws {
        struct Resp: Codable { let saved: String }
        let seg = Self.encodePathSegment(session)
        let _: Resp = try await request("/api/sessions/\(seg)/files/content", method: "PUT", body: [
            "path": path,
            "content": content
        ])
    }

    func makeDir(session: String, path: String) async throws {
        struct Resp: Codable { let created: String }
        let seg = Self.encodePathSegment(session)
        let _: Resp = try await request("/api/sessions/\(seg)/files/mkdir", method: "POST", body: ["path": path])
    }

    func moveFiles(session: String, sources: [String], destDir: String? = nil, newName: String? = nil, overwrite: Bool = false) async throws {
        struct Body: Encodable {
            let sources: [String]
            let destDir: String?
            let newName: String?
            let overwrite: Bool
            enum CodingKeys: String, CodingKey {
                case sources
                case destDir = "dest_dir"
                case newName = "new_name"
                case overwrite
            }
        }
        struct Resp: Codable { let paths: [String]? }
        let seg = Self.encodePathSegment(session)
        let _: Resp = try await request("/api/sessions/\(seg)/files/move", method: "POST", body: Body(sources: sources, destDir: destDir, newName: newName, overwrite: overwrite))
    }

    func copyFiles(session: String, sources: [String], destDir: String, overwrite: Bool = false) async throws {
        struct Body: Encodable {
            let sources: [String]
            let destDir: String
            let overwrite: Bool
            enum CodingKeys: String, CodingKey {
                case sources
                case destDir = "dest_dir"
                case overwrite
            }
        }
        struct Resp: Codable { let paths: [String]? }
        let seg = Self.encodePathSegment(session)
        let _: Resp = try await request("/api/sessions/\(seg)/files/copy", method: "POST", body: Body(sources: sources, destDir: destDir, overwrite: overwrite))
    }

    func batchDeleteFiles(session: String, paths: [String]) async throws {
        struct Body: Encodable { let paths: [String] }
        struct Resp: Codable { let deleted: [String]? }
        let seg = Self.encodePathSegment(session)
        let _: Resp = try await request("/api/sessions/\(seg)/files/delete", method: "POST", body: Body(paths: paths))
    }

    func extractArchive(session: String, path: String, destDir: String? = nil) async throws -> String {
        struct Body: Encodable {
            let path: String
            let destDir: String?
            enum CodingKeys: String, CodingKey {
                case path
                case destDir = "dest_dir"
            }
        }
        struct Resp: Codable {
            let destDir: String
            enum CodingKeys: String, CodingKey { case destDir = "dest_dir" }
        }
        let seg = Self.encodePathSegment(session)
        let res: Resp = try await request("/api/sessions/\(seg)/files/extract", method: "POST", body: Body(path: path, destDir: destDir), timeout: 180)
        return res.destDir
    }

    func compressFiles(session: String, paths: [String], outputPath: String) async throws -> String {
        struct Body: Encodable {
            let paths: [String]
            let outputPath: String
            enum CodingKeys: String, CodingKey {
                case paths
                case outputPath = "output_path"
            }
        }
        struct Resp: Codable {
            let outputPath: String
            enum CodingKeys: String, CodingKey { case outputPath = "output_path" }
        }
        let seg = Self.encodePathSegment(session)
        let res: Resp = try await request("/api/sessions/\(seg)/files/compress", method: "POST", body: Body(paths: paths, outputPath: outputPath), timeout: 180)
        return res.outputPath
    }

    func chmodFile(session: String, path: String, mode: String) async throws {
        struct Resp: Codable { let ok: Bool }
        let seg = Self.encodePathSegment(session)
        let _: Resp = try await request("/api/sessions/\(seg)/files/chmod", method: "POST", body: ["path": path, "mode": mode])
    }

    func statFile(session: String, path: String) async throws -> FileStat {
        let seg = Self.encodePathSegment(session)
        return try await request("/api/sessions/\(seg)/files/stat", query: [URLQueryItem(name: "path", value: path)])
    }

    func uploadFiles(
        session: String,
        dir: String,
        fileURLs: [URL],
        onProgress: ((Double, Int64, Int64) -> Void)? = nil
    ) async throws -> [String] {
        struct Resp: Codable { let uploaded: [String]? }
        let seg = Self.encodePathSegment(session)
        let res: Resp = try await uploadMultipart(
            path: "/api/sessions/\(seg)/files/upload",
            fields: ["dir": dir],
            fileFieldName: "files",
            fileURLs: fileURLs,
            onProgress: onProgress
        )
        return res.uploaded ?? []
    }

    func downloadRemoteFile(session: String, remotePath: String, filename: String, archiveZip: Bool = false) async throws -> URL {
        let seg = Self.encodePathSegment(session)
        var query = [URLQueryItem(name: "path", value: remotePath)]
        if archiveZip {
            query.append(URLQueryItem(name: "archive", value: "zip"))
        }
        let req = try buildRequest(
            path: "/api/sessions/\(seg)/files/download",
            query: query,
            timeout: 600
        )
        return try await downloadToTemp(request: req, suggestedFilename: filename)
    }

    func downloadArtifact(artifact: Artifact) async throws -> URL {
        let req = try artifactRequest(artifactPath: artifact.url, download: true)
        return try await downloadToTemp(request: req, suggestedFilename: artifact.name)
    }

    func downloadExportedHistory(session: String, format: String, eventType: String? = nil) async throws -> URL {
        let seg = Self.encodePathSegment(session)
        var q = [URLQueryItem(name: "format", value: format)]
        if let eventType = eventType, !eventType.isEmpty {
            q.append(URLQueryItem(name: "type", value: eventType))
        }
        let req = try buildRequest(path: "/api/history/\(seg)/export", query: q, timeout: 120)
        return try await downloadToTemp(request: req, suggestedFilename: "\(session).\(format)")
    }

    private func downloadToTemp(request: URLRequest, suggestedFilename: String) async throws -> URL {
        let (tempLocation, response): (URL, URLResponse)
        do {
            (tempLocation, response) = try await session.download(for: request)
        } catch {
            if error.isRequestCancellation {
                throw CancellationError()
            }
            throw APIError.network(error.localizedDescription)
        }
        guard let http = response as? HTTPURLResponse else {
            throw APIError.network("无效的下载响应")
        }
        guard (200..<300).contains(http.statusCode) else {
            let errData = (try? Data(contentsOf: tempLocation)) ?? Data()
            throw Self.parseServerError(status: http.statusCode, data: errData)
        }
        let cleanName = suggestedFilename.replacingOccurrences(of: "/", with: "_")
        let destDir = FileManager.default.temporaryDirectory.appendingPathComponent("colab_downloads_\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: destDir, withIntermediateDirectories: true)
        let destURL = destDir.appendingPathComponent(cleanName.isEmpty ? "download.bin" : cleanName)
        if FileManager.default.fileExists(atPath: destURL.path) {
            try? FileManager.default.removeItem(at: destURL)
        }
        try FileManager.default.moveItem(at: tempLocation, to: destURL)
        return destURL
    }

    private func uploadMultipart<T: Decodable>(
        path: String,
        fields: [String: String],
        fileFieldName: String,
        fileURLs: [URL],
        onProgress: ((Double, Int64, Int64) -> Void)? = nil
    ) async throws -> T {
        let boundary = "Boundary-\(UUID().uuidString)"
        let tempMultipartURL = FileManager.default.temporaryDirectory
            .appendingPathComponent("colab_upload_\(UUID().uuidString).multipart")

        try buildMultipartBodyFile(
            to: tempMultipartURL,
            boundary: boundary,
            fields: fields,
            fileFieldName: fileFieldName,
            fileURLs: fileURLs
        )
        defer { try? FileManager.default.removeItem(at: tempMultipartURL) }

        let req = try buildRequest(
            path: path,
            method: "POST",
            contentType: "multipart/form-data; boundary=\(boundary)",
            timeout: 1800
        )

        let delegate = onProgress.map { UploadProgressDelegate(onProgress: $0) }
        let uploadSession = delegate != nil
            ? URLSession(configuration: .default, delegate: delegate, delegateQueue: nil)
            : session
        defer {
            if delegate != nil {
                uploadSession.finishTasksAndInvalidate()
            }
        }

        let respData: Data
        let response: URLResponse
        do {
            (respData, response) = try await uploadSession.upload(for: req, fromFile: tempMultipartURL)
        } catch {
            if error.isRequestCancellation {
                throw CancellationError()
            }
            throw APIError.network(error.localizedDescription)
        }
        guard let http = response as? HTTPURLResponse else {
            throw APIError.network("无效的上传响应")
        }
        guard (200..<300).contains(http.statusCode) else {
            throw Self.parseServerError(status: http.statusCode, data: respData)
        }
        do {
            return try decoder.decode(T.self, from: respData)
        } catch {
            throw APIError.decoding(error.localizedDescription)
        }
    }

    private func buildMultipartBodyFile(
        to destURL: URL,
        boundary: String,
        fields: [String: String],
        fileFieldName: String,
        fileURLs: [URL]
    ) throws {
        FileManager.default.createFile(atPath: destURL.path, contents: nil)
        let outHandle = try FileHandle(forWritingTo: destURL)
        defer { try? outHandle.close() }

        func writeString(_ str: String) throws {
            if let d = str.data(using: .utf8) {
                try outHandle.write(contentsOf: d)
            }
        }

        for (key, value) in fields {
            try writeString("--\(boundary)\r\n")
            try writeString("Content-Disposition: form-data; name=\"\(key)\"\r\n\r\n")
            try writeString("\(value)\r\n")
        }

        for fileURL in fileURLs {
            let scoped = fileURL.startAccessingSecurityScopedResource()
            defer {
                if scoped { fileURL.stopAccessingSecurityScopedResource() }
            }
            let filename = fileURL.lastPathComponent.replacingOccurrences(of: "\"", with: "_")
            try writeString("--\(boundary)\r\n")
            try writeString("Content-Disposition: form-data; name=\"\(fileFieldName)\"; filename=\"\(filename)\"\r\n")
            try writeString("Content-Type: application/octet-stream\r\n\r\n")

            let inHandle = try FileHandle(forReadingFrom: fileURL)
            defer { try? inHandle.close() }
            while true {
                let chunk = try inHandle.read(upToCount: 256 * 1024) ?? Data()
                if chunk.isEmpty { break }
                try outHandle.write(contentsOf: chunk)
            }
            try writeString("\r\n")
        }

        try writeString("--\(boundary)--\r\n")
    }

    // MARK: - Packages & Drive

    func listPackages(session: String) async throws -> [PackageInfo] {
        let seg = Self.encodePathSegment(session)
        let res: PackageListResponse = try await request("/api/sessions/\(seg)/packages", timeout: 60)
        return res.packages
    }

    func installPackages(session: String, packages: [String]? = nil, requirementsTxt: String? = nil) async throws -> Job {
        struct Body: Encodable {
            let packages: [String]?
            let requirementsTxt: String?
            enum CodingKeys: String, CodingKey {
                case packages
                case requirementsTxt = "requirements_txt"
            }
        }
        let seg = Self.encodePathSegment(session)
        let res: JobEnvelope = try await request("/api/sessions/\(seg)/packages/install", method: "POST", body: Body(packages: packages, requirementsTxt: requirementsTxt))
        return res.job
    }

    func driveGuide(session: String, mountPath: String = "/content/drive") async throws -> DriveGuide {
        let seg = Self.encodePathSegment(session)
        return try await request("/api/sessions/\(seg)/drivemount-guide", method: "POST", body: ["mount_path": mountPath])
    }

    func startDriveMount(session: String, mountPath: String = "/content/drive") async throws -> DriveMountState {
        struct Resp: Codable { let state: DriveMountState }
        let seg = Self.encodePathSegment(session)
        let res: Resp = try await request("/api/sessions/\(seg)/drivemount/start", method: "POST", body: ["mount_path": mountPath], timeout: 30)
        return res.state
    }

    func driveMountStatus(session: String) async throws -> DriveMountState {
        struct Resp: Codable { let state: DriveMountState }
        let seg = Self.encodePathSegment(session)
        let res: Resp = try await request("/api/sessions/\(seg)/drivemount/status", timeout: 15)
        return res.state
    }

    func confirmDriveMount(session: String) async throws -> DriveMountState {
        struct Resp: Codable { let state: DriveMountState }
        let seg = Self.encodePathSegment(session)
        let res: Resp = try await request("/api/sessions/\(seg)/drivemount/confirm", method: "POST", timeout: 20)
        return res.state
    }

    func cancelDriveMount(session: String) async throws -> DriveMountState {
        struct Resp: Codable { let state: DriveMountState }
        let seg = Self.encodePathSegment(session)
        let res: Resp = try await request("/api/sessions/\(seg)/drivemount/cancel", method: "POST", timeout: 15)
        return res.state
    }

    // MARK: - History

    func listHistory() async throws -> [HistorySessionSummary] {
        struct Resp: Codable {
            let sessions: [HistorySessionSummary]?
        }
        let res: Resp = try await request("/api/history")
        return res.sessions ?? []
    }

    func getHistory(session: String, type: String = "", q: String = "", limit: Int = 200) async throws -> [HistoryEvent] {
        struct Resp: Codable {
            let session: String
            let events: [HistoryEvent]?
        }
        let seg = Self.encodePathSegment(session)
        var query: [URLQueryItem] = []
        if !type.isEmpty { query.append(URLQueryItem(name: "type", value: type)) }
        if !q.isEmpty { query.append(URLQueryItem(name: "q", value: q)) }
        if limit > 0 { query.append(URLQueryItem(name: "limit", value: String(limit))) }
        let res: Resp = try await request("/api/history/\(seg)", query: query)
        return res.events ?? []
    }

    // MARK: - Settings & SSH Keys

    func getSettings() async throws -> SettingsResponse {
        try await request("/api/settings")
    }

    func updateSettings(_ config: AppConfig, clearTelegramToken: Bool = false) async throws -> SettingsResponse {
        try await request("/api/settings", method: "PUT", body: AppConfigUpdateBody(config: config, clearTelegramToken: clearTelegramToken))
    }

    func listSSHKeys() async throws -> SSHKeyStatus {
        try await request("/api/settings/ssh-keys")
    }

    func generateSSHKey(overwrite: Bool = false) async throws -> SSHKeyStatus {
        struct Resp: Codable { let status: SSHKeyStatus }
        let res: Resp = try await request("/api/settings/ssh-keys/generate", method: "POST", body: ["overwrite": overwrite])
        return res.status
    }

    func testProxy(httpProxy: String? = nil, httpsProxy: String? = nil) async throws -> ProxyTestResponse {
        if httpProxy != nil || httpsProxy != nil {
            struct Body: Encodable {
                let httpProxy: String?
                let httpsProxy: String?

                enum CodingKeys: String, CodingKey {
                    case httpProxy = "http_proxy"
                    case httpsProxy = "https_proxy"
                }
            }
            return try await request(
                "/api/settings/test-proxy",
                method: "POST",
                body: Body(httpProxy: httpProxy, httpsProxy: httpsProxy),
                timeout: 15
            )
        }
        return try await request("/api/settings/test-proxy", method: "POST", timeout: 15)
    }

    func testTelegram(_ config: TelegramConfig? = nil) async throws -> GenericOKResponse {
        try await request("/api/settings/telegram/test", method: "POST", body: config, timeout: 20)
    }

    func detectTelegramChats(_ config: TelegramConfig? = nil) async throws -> [DetectedChat] {
        struct Resp: Codable { let chats: [DetectedChat]? }
        let res: Resp = try await request("/api/settings/telegram/detect-chats", method: "POST", body: config, timeout: 20)
        return res.chats ?? []
    }

    func telegramRecords() async throws -> [NotificationRecord] {
        struct Resp: Codable { let records: [NotificationRecord]? }
        let res: Resp = try await request("/api/settings/telegram/records")
        return res.records ?? []
    }

    // MARK: - Jasna LTX

    func getJasnaConfig() async throws -> JasnaConfigResponse {
        try await request("/api/jasna/config")
    }

    func updateJasnaConfig(_ config: JasnaConfig, clearLicenseCode: Bool = false, clearRcloneConfig: Bool = false, includeTaskPresets: Bool = true) async throws -> JasnaConfigResponse {
        try await request(
            "/api/jasna/config",
            method: "PUT",
            body: JasnaConfigUpdateBody(config: config, clearLicenseCode: clearLicenseCode, clearRcloneConfig: clearRcloneConfig, includeTaskPresets: includeTaskPresets)
        )
    }

    func getSessionJasnaConfig(session: String) async throws -> SessionJasnaConfigResponse {
        let seg = Self.encodePathSegment(session)
        return try await request("/api/sessions/\(seg)/jasna/config")
    }

    func updateSessionJasnaConfig(session: String, body: SessionJasnaConfigUpdateBody) async throws -> SessionJasnaConfigResponse {
        let seg = Self.encodePathSegment(session)
        return try await request("/api/sessions/\(seg)/jasna/config", method: "PUT", body: body)
    }

    func jasnaOverview(session: String, force: Bool = false) async throws -> JasnaOverview {
        let seg = Self.encodePathSegment(session)
        let query = force ? [URLQueryItem(name: "force", value: "1")] : []
        return try await request("/api/sessions/\(seg)/jasna/overview", query: query, timeout: 30)
    }

    func jasnaPreflight(session: String, force: Bool = false) async throws -> PreflightReport {
        let seg = Self.encodePathSegment(session)
        let query = force ? [URLQueryItem(name: "force", value: "1")] : []
        return try await request("/api/nodes/\(seg)/jasna/preflight", query: query, timeout: 45)
    }

    func globalEventsStreamRequest() throws -> URLRequest {
        var req = try buildRequest(path: "/api/events/stream", timeout: 3600)
        req.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        return req
    }

    func jasnaStreamRequest(session: String) throws -> URLRequest {
        let seg = Self.encodePathSegment(session)
        var req = try buildRequest(path: "/api/sessions/\(seg)/jasna/stream", timeout: 3600)
        req.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        return req
    }

    func jasnaTaskLogsStreamRequest(session: String, taskId: String, tail: Int = 300) throws -> URLRequest {
        let sSeg = Self.encodePathSegment(session)
        let tSeg = Self.encodePathSegment(taskId)
        var req = try buildRequest(
            path: "/api/sessions/\(sSeg)/jasna/tasks/\(tSeg)/logs/stream",
            query: [URLQueryItem(name: "tail", value: String(tail))],
            timeout: 3600
        )
        req.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        return req
    }

    func downloadLogsStreamRequest(session: String, batchId: String, tail: Int = 300) throws -> URLRequest {
        let sSeg = Self.encodePathSegment(session)
        let bSeg = Self.encodePathSegment(batchId)
        var req = try buildRequest(
            path: "/api/sessions/\(sSeg)/downloads/\(bSeg)/logs/stream",
            query: [URLQueryItem(name: "tail", value: String(tail))],
            timeout: 3600
        )
        req.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        return req
    }

    func jasnaDeploy(
        session: String,
        version: String? = nil,
        update: Bool = false,
        stage: String? = nil,
        downloadWeights: Bool? = nil,
        weightDownloadMethod: String? = nil
    ) async throws -> JasnaDeployStatus {
        struct Body: Encodable {
            let version: String?
            let update: Bool
            let stage: String?
            let downloadWeights: Bool?
            let weightDownloadMethod: String?

            enum CodingKeys: String, CodingKey {
                case version
                case update
                case stage
                case downloadWeights = "download_weights"
                case weightDownloadMethod = "weight_download_method"
            }
        }
        struct Resp: Codable { let deploy: JasnaDeployStatus }
        let seg = Self.encodePathSegment(session)
        let res: Resp = try await request(
            "/api/sessions/\(seg)/jasna/deploy",
            method: "POST",
            body: Body(
                version: version,
                update: update,
                stage: stage,
                downloadWeights: downloadWeights,
                weightDownloadMethod: weightDownloadMethod
            ),
            timeout: 60
        )
        return res.deploy
    }

    func jasnaCancelDeploy(session: String) async throws -> (deploy: JasnaDeployStatus?, remoteReached: Bool) {
        struct Resp: Codable {
            let deploy: JasnaDeployStatus?
            let remoteReached: Bool

            enum CodingKeys: String, CodingKey {
                case deploy
                case remoteReached = "remote_reached"
            }
        }
        let seg = Self.encodePathSegment(session)
        let res: Resp = try await request(
            "/api/sessions/\(seg)/jasna/deploy/cancel",
            method: "POST",
            timeout: 35
        )
        return (res.deploy, res.remoteReached)
    }

    func jasnaActivate(session: String, request payload: JasnaActivateRequest) async throws -> JasnaActivateResponse {
        let seg = Self.encodePathSegment(session)
        return try await request("/api/sessions/\(seg)/jasna/activate", method: "POST", body: payload, timeout: 130)
    }

    func jasnaActivate(session: String, licenseCode: String) async throws -> (ok: Bool, output: String) {
        let res = try await jasnaActivate(
            session: session,
            request: JasnaActivateRequest(keyId: nil, licenseCode: licenseCode, saveToManager: nil, keyName: nil)
        )
        return (res.ok, res.output)
    }

    func listJasnaKeys() async throws -> JasnaKeysSnapshot {
        return try await request("/api/jasna/keys", timeout: 20)
    }

    func createJasnaKey(_ payload: CreateJasnaKeyRequest) async throws -> JasnaKeyMutationResponse {
        return try await request("/api/jasna/keys", method: "POST", body: payload, timeout: 20)
    }

    func batchCreateJasnaKeys(items: [CreateJasnaKeyRequest]) async throws -> BatchCreateJasnaKeysResponse {
        return try await request("/api/jasna/keys", method: "POST", body: BatchCreateJasnaKeysRequest(items: items), timeout: 30)
    }

    func updateJasnaKey(id: String, payload: UpdateJasnaKeyRequest) async throws -> JasnaKeyMutationResponse {
        let kSeg = Self.encodePathSegment(id)
        return try await request("/api/jasna/keys/\(kSeg)", method: "PUT", body: payload, timeout: 20)
    }

    func deleteJasnaKey(id: String) async throws -> JasnaKeyDeleteResponse {
        let kSeg = Self.encodePathSegment(id)
        return try await request("/api/jasna/keys/\(kSeg)", method: "DELETE", timeout: 20)
    }

    func batchActivateJasnaKeys(_ payload: BatchActivateJasnaKeysRequest) async throws -> BatchActivateJasnaKeysResponse {
        return try await request("/api/jasna/keys/batch-activate", method: "POST", body: payload, timeout: 180)
    }

    func deactivateNodeJasnaKey(session: String, keyId: String) async throws -> JasnaKeyDeleteResponse {
        let sSeg = Self.encodePathSegment(session)
        let kSeg = Self.encodePathSegment(keyId)
        return try await request("/api/sessions/\(sSeg)/jasna/keys/\(kSeg)", method: "DELETE", timeout: 30)
    }

    func jasnaUpgradeWorker(session: String) async throws -> JasnaWorkerUpgradeResult {
        let seg = Self.encodePathSegment(session)
        return try await request("/api/sessions/\(seg)/jasna/upgrade-worker", method: "POST", timeout: 90)
    }

    func jasnaTestUpload(
        session: String,
        uploadMode: String? = nil,
        driveDest: String? = nil,
        driveMountDir: String? = nil,
        localCopyDir: String? = nil,
        rcloneConfig: String? = nil
    ) async throws -> (ok: Bool, message: String) {
        struct ReqBody: Encodable {
            let upload_mode: String?
            let drive_dest: String?
            let drive_mount_dir: String?
            let local_copy_dir: String?
            let rclone_config: String?
        }
        struct Resp: Codable {
            let ok: Bool
            let message: String
        }
        let seg = Self.encodePathSegment(session)
        let hasOverride = (uploadMode?.isEmpty == false) ||
            (driveDest?.isEmpty == false) ||
            (driveMountDir?.isEmpty == false) ||
            (localCopyDir?.isEmpty == false) ||
            (rcloneConfig?.isEmpty == false)
        let res: Resp
        if hasOverride {
            let body = ReqBody(
                upload_mode: uploadMode?.isEmpty == false ? uploadMode : nil,
                drive_dest: driveDest?.isEmpty == false ? driveDest : nil,
                drive_mount_dir: driveMountDir?.isEmpty == false ? driveMountDir : nil,
                local_copy_dir: localCopyDir?.isEmpty == false ? localCopyDir : nil,
                rclone_config: rcloneConfig?.isEmpty == false ? rcloneConfig : nil
            )
            res = try await request("/api/sessions/\(seg)/jasna/test-upload", method: "POST", body: body, timeout: 95)
        } else {
            res = try await request("/api/sessions/\(seg)/jasna/test-upload", method: "POST", timeout: 95)
        }
        return (res.ok, res.message)
    }

    func jasnaRcloneConfig(session: String) async throws -> NodeRcloneConfigResponse {
        let seg = Self.encodePathSegment(session)
        return try await request("/api/sessions/\(seg)/jasna/rclone/config", timeout: 30)
    }

    func jasnaSaveRcloneConfig(session: String, content: String, clear: Bool = false) async throws -> NodeRcloneConfigResponse {
        struct ReqBody: Encodable {
            let content: String
            let clear: Bool
        }
        let seg = Self.encodePathSegment(session)
        return try await request(
            "/api/sessions/\(seg)/jasna/rclone/config",
            method: "PUT",
            body: ReqBody(content: content, clear: clear),
            timeout: 45
        )
    }

    func jasnaUpsertRcloneRemote(
        session: String,
        payload: UpsertRcloneRemoteRequest
    ) async throws -> (remote: String, config: NodeRcloneConfigResponse) {
        struct Resp: Decodable {
            let ok: Bool
            let remote: String
            let config: NodeRcloneConfigResponse
        }
        let seg = Self.encodePathSegment(session)
        let resp: Resp = try await request(
            "/api/sessions/\(seg)/jasna/rclone/remotes",
            method: "POST",
            body: payload,
            timeout: 45
        )
        return (resp.remote, resp.config)
    }

    func jasnaDeleteRcloneRemote(session: String, remote: String) async throws -> NodeRcloneConfigResponse {
        struct Resp: Decodable {
            let ok: Bool
            let config: NodeRcloneConfigResponse
        }
        let sSeg = Self.encodePathSegment(session)
        let cleanRemote = remote.trimmingCharacters(in: CharacterSet(charactersIn: ":"))
        let rSeg = Self.encodePathSegment(cleanRemote)
        let resp: Resp = try await request(
            "/api/sessions/\(sSeg)/jasna/rclone/remotes/\(rSeg)",
            method: "DELETE",
            timeout: 45
        )
        return resp.config
    }

    func jasnaTestRcloneRemote(session: String, target: String) async throws -> RcloneTestResponse {
        struct ReqBody: Encodable { let target: String }
        let seg = Self.encodePathSegment(session)
        return try await request(
            "/api/sessions/\(seg)/jasna/rclone/test",
            method: "POST",
            body: ReqBody(target: target),
            timeout: 65
        )
    }

    func jasnaStartRcloneOAuth(
        session: String,
        payload: StartRcloneOAuthRequest
    ) async throws -> StartRcloneOAuthResponse {
        let seg = Self.encodePathSegment(session)
        return try await request(
            "/api/sessions/\(seg)/jasna/rclone/oauth/start",
            method: "POST",
            body: payload,
            timeout: 120
        )
    }

    func jasnaCompleteRcloneOAuth(
        session: String,
        payload: CompleteRcloneOAuthRequest
    ) async throws -> CompleteRcloneOAuthResponse {
        let seg = Self.encodePathSegment(session)
        return try await request(
            "/api/sessions/\(seg)/jasna/rclone/oauth/complete",
            method: "POST",
            body: payload,
            timeout: 90
        )
    }

    func jasnaCancelRcloneOAuth(session: String, flowId: String) async {
        struct ReqBody: Encodable { let flow_id: String }
        struct EmptyResp: Decodable {}
        let seg = Self.encodePathSegment(session)
        let _: EmptyResp? = try? await request(
            "/api/sessions/\(seg)/jasna/rclone/oauth/cancel",
            method: "POST",
            body: ReqBody(flow_id: flowId),
            timeout: 15
        )
    }

    func jasnaRcloneAbout(session: String, remote: String? = nil, force: Bool = false) async throws -> RcloneQuota {
        let seg = Self.encodePathSegment(session)
        var query: [URLQueryItem] = []
        if let remote, !remote.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            query.append(URLQueryItem(name: "remote", value: remote))
        }
        if force {
            query.append(URLQueryItem(name: "force", value: "1"))
        }
        return try await request("/api/sessions/\(seg)/jasna/rclone/about", query: query, timeout: 50)
    }

    func jasnaRcloneFiles(
        session: String,
        path: String? = nil,
        includeAbout: Bool = true,
        forceAbout: Bool = false
    ) async throws -> RcloneListResult {
        let seg = Self.encodePathSegment(session)
        var query: [URLQueryItem] = []
        if let path, !path.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            query.append(URLQueryItem(name: "path", value: path))
        }
        if !includeAbout {
            query.append(URLQueryItem(name: "about", value: "0"))
        }
        if forceAbout {
            query.append(URLQueryItem(name: "force_about", value: "1"))
        }
        return try await request("/api/sessions/\(seg)/jasna/rclone/files", query: query, timeout: 55)
    }

    func jasnaRcloneDelete(session: String, path: String, isDir: Bool = false) async throws {
        struct ReqBody: Encodable {
            let path: String
            let is_dir: Bool
        }
        let seg = Self.encodePathSegment(session)
        let _: GenericOKResponse = try await request(
            "/api/sessions/\(seg)/jasna/rclone/files",
            method: "DELETE",
            body: ReqBody(path: path, is_dir: isDir),
            timeout: 65
        )
    }

    func jasnaRcloneMkdir(session: String, path: String) async throws -> String {
        struct ReqBody: Encodable { let path: String }
        struct Resp: Decodable { let path: String }
        let seg = Self.encodePathSegment(session)
        let resp: Resp = try await request(
            "/api/sessions/\(seg)/jasna/rclone/mkdir",
            method: "POST",
            body: ReqBody(path: path),
            timeout: 50
        )
        return resp.path
    }

    func jasnaRcloneRename(session: String, source: String, dest: String? = nil, newName: String? = nil) async throws -> String {
        struct ReqBody: Encodable {
            let source: String
            let dest: String?
            let new_name: String?
        }
        struct Resp: Decodable { let dest: String }
        let seg = Self.encodePathSegment(session)
        let resp: Resp = try await request(
            "/api/sessions/\(seg)/jasna/rclone/rename",
            method: "POST",
            body: ReqBody(source: source, dest: dest, new_name: newName),
            timeout: 95
        )
        return resp.dest
    }

    func jasnaRcloneBatchDelete(session: String, items: [RcloneDeleteItem]) async throws -> [String] {
        struct ReqBody: Encodable { let items: [RcloneDeleteItem] }
        struct Resp: Decodable { let deleted: [String] }
        let seg = Self.encodePathSegment(session)
        let resp: Resp = try await request(
            "/api/sessions/\(seg)/jasna/rclone/delete",
            method: "POST",
            body: ReqBody(items: items),
            timeout: 120
        )
        return resp.deleted
    }

    func jasnaRcloneTransfers(session: String) async throws -> [RcloneTransferJob] {
        let seg = Self.encodePathSegment(session)
        let resp: RcloneTransferListResponse = try await request(
            "/api/sessions/\(seg)/jasna/rclone/transfers",
            timeout: 30
        )
        return resp.transfers
    }

    func jasnaSubmitRcloneTransfer(
        session: String,
        direction: String,
        op: String,
        overwrite: Bool,
        sourceDir: String,
        destDir: String,
        sources: [RcloneTransferSourceInput]
    ) async throws -> RcloneTransferJob {
        struct ReqBody: Encodable {
            let direction: String
            let op: String
            let overwrite: Bool
            let source_dir: String
            let dest_dir: String
            let sources: [RcloneTransferSourceInput]
        }
        let seg = Self.encodePathSegment(session)
        let resp: RcloneTransferSubmitResponse = try await request(
            "/api/sessions/\(seg)/jasna/rclone/transfers",
            method: "POST",
            body: ReqBody(
                direction: direction,
                op: op,
                overwrite: overwrite,
                source_dir: sourceDir,
                dest_dir: destDir,
                sources: sources
            ),
            timeout: 40
        )
        return resp.transfer
    }

    func jasnaCancelRcloneTransfer(session: String, transferId: String) async throws {
        let sSeg = Self.encodePathSegment(session)
        let tSeg = Self.encodePathSegment(transferId)
        let _: GenericOKResponse = try await request(
            "/api/sessions/\(sSeg)/jasna/rclone/transfers/\(tSeg)/cancel",
            method: "POST",
            timeout: 30
        )
    }

    func jasnaDeleteRcloneTransfer(session: String, transferId: String) async throws {
        let sSeg = Self.encodePathSegment(session)
        let tSeg = Self.encodePathSegment(transferId)
        let _: GenericOKResponse = try await request(
            "/api/sessions/\(sSeg)/jasna/rclone/transfers/\(tSeg)",
            method: "DELETE",
            timeout: 30
        )
    }

    func jasnaClearRcloneTransfers(session: String) async throws {
        let sSeg = Self.encodePathSegment(session)
        let _: GenericOKResponse = try await request(
            "/api/sessions/\(sSeg)/jasna/rclone/transfers",
            method: "DELETE",
            timeout: 30
        )
    }

    func jasnaRcloneTransferLogs(session: String, transferId: String, tail: Int = 200) async throws -> RcloneTransferLogsResponse {
        let sSeg = Self.encodePathSegment(session)
        let tSeg = Self.encodePathSegment(transferId)
        return try await request(
            "/api/sessions/\(sSeg)/jasna/rclone/transfers/\(tSeg)/logs",
            query: [URLQueryItem(name: "tail", value: String(tail))],
            timeout: 30
        )
    }

    func jasnaTaskLogs(session: String, taskId: String, tail: Int = 300) async throws -> JasnaTaskLogs {
        let sSeg = Self.encodePathSegment(session)
        let tSeg = Self.encodePathSegment(taskId)
        return try await request("/api/sessions/\(sSeg)/jasna/tasks/\(tSeg)/logs", query: [
            URLQueryItem(name: "tail", value: String(tail))
        ])
    }

    func jasnaConfirmTask(session: String, taskId: String, answer: String = "y") async throws {
        let sSeg = Self.encodePathSegment(session)
        let tSeg = Self.encodePathSegment(taskId)
        let _: GenericOKResponse = try await request("/api/sessions/\(sSeg)/jasna/tasks/\(tSeg)/confirm", method: "POST", body: ["answer": answer])
    }

    func jasnaCancelTask(session: String, taskId: String) async throws {
        struct Resp: Codable { let cancelled: String }
        let sSeg = Self.encodePathSegment(session)
        let tSeg = Self.encodePathSegment(taskId)
        let _: Resp = try await request("/api/sessions/\(sSeg)/jasna/tasks/\(tSeg)/cancel", method: "POST")
    }

    func jasnaStartTask(session: String, taskId: String) async throws -> JasnaTaskStatus {
        struct Resp: Codable { let task: JasnaTaskStatus }
        let sSeg = Self.encodePathSegment(session)
        let tSeg = Self.encodePathSegment(taskId)
        let res: Resp = try await request("/api/sessions/\(sSeg)/jasna/tasks/\(tSeg)/start", method: "POST", timeout: 60)
        return res.task
    }

    func jasnaResumeTask(session: String, taskId: String) async throws -> JasnaTaskStatus {
        struct Resp: Codable { let task: JasnaTaskStatus }
        let sSeg = Self.encodePathSegment(session)
        let tSeg = Self.encodePathSegment(taskId)
        let res: Resp = try await request("/api/sessions/\(sSeg)/jasna/tasks/\(tSeg)/resume", method: "POST", timeout: 60)
        return res.task
    }

    func jasnaRetryUpload(session: String, taskId: String) async throws {
        struct Resp: Codable { let retrying: String }
        let sSeg = Self.encodePathSegment(session)
        let tSeg = Self.encodePathSegment(taskId)
        let _: Resp = try await request("/api/sessions/\(sSeg)/jasna/tasks/\(tSeg)/retry-upload", method: "POST")
    }

    func jasnaDeleteTask(session: String, taskId: String) async throws {
        struct Resp: Codable { let deleted: String }
        let sSeg = Self.encodePathSegment(session)
        let tSeg = Self.encodePathSegment(taskId)
        let _: Resp = try await request("/api/sessions/\(sSeg)/jasna/tasks/\(tSeg)", method: "DELETE")
    }

    func jasnaKillTmuxSession(session: String, tabId: String) async throws {
        struct Resp: Codable { let killed: String? }
        let sSeg = Self.encodePathSegment(session)
        let tSeg = Self.encodePathSegment(tabId)
        let _: Resp = try await request("/api/sessions/\(sSeg)/jasna/tmux/\(tSeg)", method: "DELETE")
    }

    // MARK: - Multi-Node Task Pool

    func listManagedTasks(state: String? = nil, node: String? = nil, batchId: String? = nil, refresh: Bool = false) async throws -> TaskPoolSnapshot {
        var items: [URLQueryItem] = []
        if let state, !state.isEmpty {
            items.append(URLQueryItem(name: "state", value: state))
        }
        if let node, !node.isEmpty {
            items.append(URLQueryItem(name: "node", value: node))
        }
        if let batchId, !batchId.isEmpty {
            items.append(URLQueryItem(name: "batch_id", value: batchId))
        }
        if refresh {
            items.append(URLQueryItem(name: "refresh", value: "1"))
        }
        return try await request("/api/jasna/tasks", query: items)
    }

    func publishManagedTasks(_ payload: PublishTasksRequest) async throws -> PublishTasksResponse {
        return try await request("/api/jasna/tasks", method: "POST", body: payload, timeout: 60)
    }

    func updateManagedTask(id: String, payload: UpdateManagedTaskRequest) async throws -> ManagedTask {
        let tSeg = Self.encodePathSegment(id)
        let res: ManagedTaskWrapperResponse = try await request("/api/jasna/tasks/\(tSeg)", method: "PATCH", body: payload)
        return res.task
    }

    func reorderManagedTasks(taskIds: [String]) async throws {
        struct Resp: Codable {
            let taskIds: [String]?
            enum CodingKeys: String, CodingKey { case taskIds = "task_ids" }
        }
        let _: Resp = try await request(
            "/api/jasna/tasks/reorder",
            method: "POST",
            body: ReorderManagedTasksRequest(taskIds: taskIds)
        )
    }

    func pauseManagedTask(id: String) async throws -> ManagedTask {
        let tSeg = Self.encodePathSegment(id)
        let res: ManagedTaskWrapperResponse = try await request("/api/jasna/tasks/\(tSeg)/pause", method: "POST")
        return res.task
    }

    func unpauseManagedTask(id: String) async throws -> ManagedTask {
        let tSeg = Self.encodePathSegment(id)
        let res: ManagedTaskWrapperResponse = try await request("/api/jasna/tasks/\(tSeg)/resume-queue", method: "POST")
        return res.task
    }

    func dispatchNowManagedTask(id: String, targetNode: String? = nil, targetGPU: String? = nil) async throws -> ManagedTask {
        let tSeg = Self.encodePathSegment(id)
        let body = DispatchNowRequest(targetNode: targetNode, targetGPU: targetGPU)
        let res: ManagedTaskWrapperResponse = try await request("/api/jasna/tasks/\(tSeg)/dispatch-now", method: "POST", body: body, timeout: 60)
        return res.task
    }

    func cancelManagedTask(id: String) async throws -> ManagedTask {
        let tSeg = Self.encodePathSegment(id)
        let res: ManagedTaskWrapperResponse = try await request("/api/jasna/tasks/\(tSeg)/cancel", method: "POST")
        return res.task
    }

    func retryManagedTask(id: String, payload: RetryManagedTaskRequest) async throws -> ManagedTask {
        let tSeg = Self.encodePathSegment(id)
        let res: ManagedTaskWrapperResponse = try await request("/api/jasna/tasks/\(tSeg)/retry", method: "POST", body: payload, timeout: 60)
        return res.task
    }

    func retryUploadManagedTask(id: String) async throws {
        struct Resp: Codable { let retrying: String? }
        let tSeg = Self.encodePathSegment(id)
        let _: Resp = try await request("/api/jasna/tasks/\(tSeg)/retry-upload", method: "POST")
    }

    func confirmManagedTask(id: String, answer: String = "y") async throws {
        struct Body: Encodable { let answer: String }
        struct Resp: Codable { let confirmed: Bool? }
        let tSeg = Self.encodePathSegment(id)
        let _: Resp = try await request("/api/jasna/tasks/\(tSeg)/confirm", method: "POST", body: Body(answer: answer))
    }

    func managedTaskLogs(id: String, tail: Int = 300) async throws -> JasnaTaskLogs {
        let tSeg = Self.encodePathSegment(id)
        return try await request("/api/jasna/tasks/\(tSeg)/logs", query: [
            URLQueryItem(name: "tail", value: String(tail))
        ])
    }

    func managedTaskLogsStreamRequest(id: String, tail: Int = 300) throws -> URLRequest {
        let tSeg = Self.encodePathSegment(id)
        var req = try buildRequest(
            path: "/api/jasna/tasks/\(tSeg)/logs/stream",
            query: [URLQueryItem(name: "tail", value: String(tail))],
            timeout: 3600
        )
        req.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        return req
    }

    func deleteManagedTask(id: String) async throws {
        struct Resp: Codable { let deleted: String? }
        let tSeg = Self.encodePathSegment(id)
        let _: Resp = try await request("/api/jasna/tasks/\(tSeg)", method: "DELETE")
    }

    func batchDeployJasnaNodes(_ payload: BatchDeployNodesRequest) async throws -> BatchDeployNodesResponse {
        return try await request("/api/jasna/nodes/batch-deploy", method: "POST", body: payload, timeout: 60)
    }

    func setJasnaNodeDispatchState(nodeKey: String, disabled: Bool) async throws -> SetNodeDispatchStateResponse {
        let payload = SetNodeDispatchStateRequest(nodeKey: nodeKey, disabled: disabled)
        return try await request("/api/jasna/nodes/dispatch-state", method: "POST", body: payload, timeout: 20)
    }

    // MARK: - Independent Batch Downloads

    func listDownloads(session: String, force: Bool = false) async throws -> [DownloadBatchStatus] {
        struct Resp: Codable { let downloads: [DownloadBatchStatus]? }
        let sSeg = Self.encodePathSegment(session)
        let query = force ? [URLQueryItem(name: "force", value: "1")] : []
        let res: Resp = try await request("/api/sessions/\(sSeg)/downloads", query: query, timeout: 30)
        return res.downloads ?? []
    }

    func submitDownload(session: String, payload: SubmitDownloadRequest) async throws -> DownloadSubmitResult {
        let sSeg = Self.encodePathSegment(session)
        return try await request("/api/sessions/\(sSeg)/downloads", method: "POST", body: payload, timeout: 60)
    }

    func downloadLogs(session: String, batchId: String, tail: Int = 300) async throws -> DownloadLogsResponse {
        let sSeg = Self.encodePathSegment(session)
        let bSeg = Self.encodePathSegment(batchId)
        return try await request("/api/sessions/\(sSeg)/downloads/\(bSeg)/logs", query: [
            URLQueryItem(name: "tail", value: String(tail))
        ])
    }

    func cancelDownload(session: String, batchId: String) async throws {
        struct Resp: Codable { let cancelled: String }
        let sSeg = Self.encodePathSegment(session)
        let bSeg = Self.encodePathSegment(batchId)
        let _: Resp = try await request("/api/sessions/\(sSeg)/downloads/\(bSeg)/cancel", method: "POST")
    }

    func deleteDownload(session: String, batchId: String) async throws {
        struct Resp: Codable { let deleted: String }
        let sSeg = Self.encodePathSegment(session)
        let bSeg = Self.encodePathSegment(batchId)
        let _: Resp = try await request("/api/sessions/\(sSeg)/downloads/\(bSeg)", method: "DELETE")
    }

    // MARK: - WebSocket Terminal URL

    func terminalWebSocketURL(session: String, cols: Int, rows: Int, autoKey: Bool = true, tabId: String = "main") throws -> URL {
        let base = ServerProfile.normalizeBaseURL(currentBaseURL)
        guard !base.isEmpty, var comps = URLComponents(string: base) else {
            throw APIError.invalidURL
        }
        comps.scheme = (comps.scheme?.lowercased() == "https") ? "wss" : "ws"
        let seg = Self.encodePathSegment(session)
        let basePath = comps.percentEncodedPath == "/" ? "" : comps.percentEncodedPath
        comps.percentEncodedPath = "\(basePath)/ws/terminal/\(seg)"

        var items: [URLQueryItem] = [
            URLQueryItem(name: "cols", value: String(max(20, cols))),
            URLQueryItem(name: "rows", value: String(max(10, rows))),
            URLQueryItem(name: "autoKey", value: autoKey ? "1" : "0"),
            URLQueryItem(name: "tab", value: tabId.isEmpty ? "main" : tabId)
        ]
        if !currentToken.isEmpty {
            items.append(URLQueryItem(name: "token", value: currentToken))
        }
        comps.queryItems = items
        guard let url = comps.url else {
            throw APIError.invalidURL
        }
        return url
    }
}

private struct AnyEncodable: Encodable {
    private let encodeImpl: (Encoder) throws -> Void

    init(_ wrapped: Encodable) {
        self.encodeImpl = { encoder in
            try wrapped.encode(to: encoder)
        }
    }

    func encode(to encoder: Encoder) throws {
        try encodeImpl(encoder)
    }
}
