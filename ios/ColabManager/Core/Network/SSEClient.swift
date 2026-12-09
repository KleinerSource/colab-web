import Foundation

struct SSEEvent: Equatable {
    let event: String
    let data: String
}

struct SSEParser {
    private var currentEvent: String = "message"
    private var dataLines: [String] = []

    mutating func feedLine(_ rawLine: String) -> SSEEvent? {
        let line = rawLine.hasSuffix("\r") ? String(rawLine.dropLast()) : rawLine
        if line.isEmpty {
            return flush()
        }
        if line.hasPrefix(":") {
            return nil
        }
        if line.hasPrefix("event:") {
            currentEvent = line.dropFirst(6).trimmingCharacters(in: .whitespaces)
        } else if line.hasPrefix("data:") {
            var value = String(line.dropFirst(5))
            if value.hasPrefix(" ") {
                value.removeFirst()
            }
            dataLines.append(value)
        }
        return nil
    }

    mutating func flush() -> SSEEvent? {
        guard !dataLines.isEmpty else {
            currentEvent = "message"
            return nil
        }
        let evt = SSEEvent(event: currentEvent, data: dataLines.joined(separator: "\n"))
        currentEvent = "message"
        dataLines.removeAll(keepingCapacity: true)
        return evt
    }
}

enum JobStreamEvent {
    case status(Job)
    case log(LogLine)
    case done(Job)
}

enum GlobalStreamEvent {
    case sessions([SessionInfo])
    case jobs([Job])
    case usage(UsageInfo)
    case accounts(AccountsListResponse)
    case taskPool(TaskPoolSnapshot)
    case jasnaKeys(JasnaKeysSnapshot)
    case logsSnapshot(ActivityLogsResponse)
    case logEntry(ActivityLogEntry)
    case logsCleared(latestSeq: Int64?, lastReadSeq: Int64?, readSeqs: [Int64]?)
    case logsRead(lastReadSeq: Int64, latestSeq: Int64?, readSeqs: [Int64]?)
}

enum JasnaStreamEvent {
    case overview(JasnaOverview)
    case downloads([DownloadBatchStatus])
    case mode(JasnaStreamMode)
    case error(String)
}

enum JasnaLogStreamEvent {
    case taskLogs(JasnaTaskLogs)
    case downloadLogs(DownloadLogsResponse)
    case done
    case error(String)
}

private final class SSEDataStreamSession: NSObject, URLSessionDataDelegate, @unchecked Sendable {
    private let continuation: AsyncThrowingStream<SSEEvent, Error>.Continuation
    private let lock = NSLock()
    private var parser = SSEParser()
    private var lineBuffer = Data()
    private var statusCode: Int = 200
    private var isErrorResponse = false
    private var errorData = Data()
    private var isFinished = false
    private var session: URLSession?
    private var task: URLSessionDataTask?

    init(continuation: AsyncThrowingStream<SSEEvent, Error>.Continuation) {
        self.continuation = continuation
        super.init()
    }

    func start(request: URLRequest) {
        let config = URLSessionConfiguration.default
        let queue = OperationQueue()
        queue.name = "com.colabweb.manager.sse"
        queue.maxConcurrentOperationCount = 1
        let urlSession = URLSession(configuration: config, delegate: self, delegateQueue: queue)
        let dataTask = urlSession.dataTask(with: request)
        lock.lock()
        let alreadyFinished = isFinished
        if !alreadyFinished {
            self.session = urlSession
            self.task = dataTask
        }
        lock.unlock()
        if alreadyFinished {
            urlSession.invalidateAndCancel()
        } else {
            dataTask.resume()
        }
    }

    func cancel() {
        lock.lock()
        let alreadyFinished = isFinished
        isFinished = true
        let activeTask = task
        let activeSession = session
        task = nil
        session = nil
        lineBuffer.removeAll(keepingCapacity: false)
        errorData.removeAll(keepingCapacity: false)
        lock.unlock()

        if !alreadyFinished {
            continuation.finish()
        }
        activeTask?.cancel()
        activeSession?.invalidateAndCancel()
    }

    func urlSession(
        _ session: URLSession,
        dataTask: URLSessionDataTask,
        didReceive response: URLResponse,
        completionHandler: @escaping (URLSession.ResponseDisposition) -> Void
    ) {
        if let http = response as? HTTPURLResponse, !(200..<300).contains(http.statusCode) {
            lock.lock()
            statusCode = http.statusCode
            isErrorResponse = true
            lock.unlock()
        }
        completionHandler(.allow)
    }

    func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive data: Data) {
        var eventsToYield: [SSEEvent] = []
        var terminalError: Error?
        var shouldFinishError = false

        lock.lock()
        if isFinished {
            lock.unlock()
            return
        }
        if isErrorResponse {
            if errorData.count < 16384 {
                let remaining = 16384 - errorData.count
                errorData.append(data.prefix(remaining))
            }
            if errorData.count >= 16384 {
                terminalError = APIClient.parseServerError(status: statusCode, data: errorData)
                isFinished = true
                shouldFinishError = true
                task = nil
                self.session = nil
            }
        } else {
            var searchStart = data.startIndex
            while searchStart < data.endIndex {
                if let newlineIndex = data[searchStart...].firstIndex(of: 0x0A) {
                    let chunkSlice = data[searchStart..<newlineIndex]
                    let line: String
                    if lineBuffer.isEmpty {
                        line = String(data: chunkSlice, encoding: .utf8) ?? ""
                    } else {
                        lineBuffer.append(contentsOf: chunkSlice)
                        line = String(data: lineBuffer, encoding: .utf8) ?? ""
                        lineBuffer.removeAll(keepingCapacity: true)
                    }
                    if let evt = parser.feedLine(line) {
                        eventsToYield.append(evt)
                    }
                    searchStart = data.index(after: newlineIndex)
                } else {
                    lineBuffer.append(contentsOf: data[searchStart...])
                    break
                }
            }
        }
        lock.unlock()

        for evt in eventsToYield {
            continuation.yield(evt)
        }
        if shouldFinishError, let terminalError {
            continuation.finish(throwing: terminalError)
            dataTask.cancel()
            session.invalidateAndCancel()
        }
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
        var eventsToYield: [SSEEvent] = []
        var terminalError: Error?

        lock.lock()
        if isFinished {
            lock.unlock()
            return
        }
        isFinished = true
        self.task = nil
        self.session = nil

        if isErrorResponse {
            terminalError = APIClient.parseServerError(status: statusCode, data: errorData)
        } else if let error {
            if !error.isRequestCancellation {
                terminalError = error
            }
        } else {
            if !lineBuffer.isEmpty {
                let line = String(data: lineBuffer, encoding: .utf8) ?? ""
                lineBuffer.removeAll(keepingCapacity: false)
                if let evt = parser.feedLine(line) {
                    eventsToYield.append(evt)
                }
            }
            if let trailing = parser.flush() {
                eventsToYield.append(trailing)
            }
        }
        lineBuffer.removeAll(keepingCapacity: false)
        errorData.removeAll(keepingCapacity: false)
        lock.unlock()

        for evt in eventsToYield {
            continuation.yield(evt)
        }
        if let terminalError {
            continuation.finish(throwing: terminalError)
        } else {
            continuation.finish()
        }
        session.finishTasksAndInvalidate()
    }
}

enum SSEClient {
    static func streamRawEvents(request: URLRequest) -> AsyncThrowingStream<SSEEvent, Error> {
        AsyncThrowingStream { continuation in
            let streamSession = SSEDataStreamSession(continuation: continuation)
            continuation.onTermination = { _ in
                streamSession.cancel()
            }
            streamSession.start(request: request)
        }
    }

    static func streamJob(request: URLRequest) -> AsyncThrowingStream<JobStreamEvent, Error> {
        AsyncThrowingStream { continuation in
            let task = Task {
                let decoder = JSONDecoder()
                do {
                    for try await evt in streamRawEvents(request: request) {
                        if Task.isCancelled { break }
                        if handleJobEvent(evt, decoder: decoder, continuation: continuation) {
                            continuation.finish()
                            return
                        }
                    }
                    continuation.finish()
                } catch {
                    if !Task.isCancelled {
                        continuation.finish(throwing: error)
                    } else {
                        continuation.finish()
                    }
                }
            }
            continuation.onTermination = { _ in
                task.cancel()
            }
        }
    }

    static func decodeGlobalEvent(_ evt: SSEEvent, decoder: JSONDecoder = JSONDecoder()) -> GlobalStreamEvent? {
        guard let data = evt.data.data(using: .utf8) else { return nil }
        switch evt.event {
        case "sessions":
            if let res = try? decoder.decode(SessionsListResponse.self, from: data) {
                return .sessions(res.sessions)
            }
        case "jobs":
            if let res = try? decoder.decode(JobsListResponse.self, from: data) {
                return .jobs(res.jobs)
            }
        case "usage":
            if let info = try? decoder.decode(UsageInfo.self, from: data) {
                return .usage(info)
            }
        case "accounts":
            if let payload = try? decoder.decode(AccountsListResponse.self, from: data) {
                return .accounts(payload)
            }
        case "task_pool":
            if let snap = try? decoder.decode(TaskPoolSnapshot.self, from: data) {
                return .taskPool(snap)
            }
        case "jasna_keys":
            if let snap = try? decoder.decode(JasnaKeysSnapshot.self, from: data) {
                return .jasnaKeys(snap)
            }
        case "logs_snapshot":
            if let snap = try? decoder.decode(ActivityLogsResponse.self, from: data) {
                return .logsSnapshot(snap)
            }
        case "log_entry":
            if let entry = try? decoder.decode(ActivityLogEntry.self, from: data) {
                return .logEntry(entry)
            }
        case "logs_cleared":
            let payload = try? decoder.decode(LogsClearedPayload.self, from: data)
            return .logsCleared(
                latestSeq: payload?.latestSeq,
                lastReadSeq: payload?.lastReadSeq,
                readSeqs: payload?.readSeqs
            )
        case "logs_read":
            if let payload = try? decoder.decode(LogsReadPayload.self, from: data) {
                return .logsRead(
                    lastReadSeq: payload.lastReadSeq,
                    latestSeq: payload.latestSeq,
                    readSeqs: payload.readSeqs
                )
            }
        default:
            break
        }
        return nil
    }

    static func streamGlobalEvents(request: URLRequest) -> AsyncThrowingStream<GlobalStreamEvent, Error> {
        AsyncThrowingStream { continuation in
            let task = Task {
                let decoder = JSONDecoder()
                do {
                    for try await evt in streamRawEvents(request: request) {
                        if Task.isCancelled { break }
                        if let parsed = decodeGlobalEvent(evt, decoder: decoder) {
                            continuation.yield(parsed)
                        }
                    }
                    continuation.finish()
                } catch {
                    if !Task.isCancelled {
                        continuation.finish(throwing: error)
                    } else {
                        continuation.finish()
                    }
                }
            }
            continuation.onTermination = { _ in
                task.cancel()
            }
        }
    }

    static func streamJasna(request: URLRequest) -> AsyncThrowingStream<JasnaStreamEvent, Error> {
        AsyncThrowingStream { continuation in
            let task = Task {
                let decoder = JSONDecoder()
                do {
                    for try await evt in streamRawEvents(request: request) {
                        if Task.isCancelled { break }
                        if let parsed = decodeJasnaEvent(evt, decoder: decoder) {
                            continuation.yield(parsed)
                        }
                    }
                    continuation.finish()
                } catch {
                    if !Task.isCancelled {
                        continuation.finish(throwing: error)
                    } else {
                        continuation.finish()
                    }
                }
            }
            continuation.onTermination = { _ in
                task.cancel()
            }
        }
    }

    static func streamJasnaLogs(request: URLRequest, isDownload: Bool) -> AsyncThrowingStream<JasnaLogStreamEvent, Error> {
        AsyncThrowingStream { continuation in
            let task = Task {
                let decoder = JSONDecoder()
                do {
                    for try await evt in streamRawEvents(request: request) {
                        if Task.isCancelled { break }
                        guard let data = evt.data.data(using: .utf8) else { continue }
                        switch evt.event {
                        case "logs":
                            if isDownload {
                                if let res = try? decoder.decode(DownloadLogsResponse.self, from: data) {
                                    continuation.yield(.downloadLogs(res))
                                }
                            } else if let res = try? decoder.decode(JasnaTaskLogs.self, from: data) {
                                continuation.yield(.taskLogs(res))
                            }
                        case "done":
                            if isDownload {
                                if let res = try? decoder.decode(DownloadLogsResponse.self, from: data) {
                                    continuation.yield(.downloadLogs(res))
                                }
                            } else if let res = try? decoder.decode(JasnaTaskLogs.self, from: data) {
                                continuation.yield(.taskLogs(res))
                            }
                            continuation.yield(.done)
                            continuation.finish()
                            return
                        case "error":
                            if let err = decodeErrorPayload(data) {
                                continuation.yield(.error(err))
                            }
                        default:
                            break
                        }
                    }
                    continuation.finish()
                } catch {
                    if !Task.isCancelled {
                        continuation.finish(throwing: error)
                    } else {
                        continuation.finish()
                    }
                }
            }
            continuation.onTermination = { _ in
                task.cancel()
            }
        }
    }

    static func decodeJasnaEvent(_ evt: SSEEvent, decoder: JSONDecoder = JSONDecoder()) -> JasnaStreamEvent? {
        guard let data = evt.data.data(using: .utf8) else { return nil }
        switch evt.event {
        case "overview":
            if let ov = try? decoder.decode(JasnaOverview.self, from: data) {
                return .overview(ov)
            }
        case "downloads":
            struct Resp: Codable { let downloads: [DownloadBatchStatus]? }
            if let res = try? decoder.decode(Resp.self, from: data) {
                return .downloads(res.downloads ?? [])
            }
        case "mode":
            if let mode = try? decoder.decode(JasnaStreamMode.self, from: data) {
                return .mode(mode)
            }
        case "error":
            if let err = decodeErrorPayload(data) {
                return .error(err)
            }
        default:
            break
        }
        return nil
    }

    private static func decodeErrorPayload(_ data: Data) -> String? {
        struct ErrResp: Codable { let error: String? }
        return try? JSONDecoder().decode(ErrResp.self, from: data).error
    }

    private static func handleJobEvent(
        _ evt: SSEEvent,
        decoder: JSONDecoder,
        continuation: AsyncThrowingStream<JobStreamEvent, Error>.Continuation
    ) -> Bool {
        guard let data = evt.data.data(using: .utf8) else { return false }
        switch evt.event {
        case "status":
            if let job = try? decoder.decode(Job.self, from: data) {
                continuation.yield(.status(job))
            }
        case "log":
            if let line = try? decoder.decode(LogLine.self, from: data) {
                continuation.yield(.log(line))
            }
        case "done":
            if let job = try? decoder.decode(Job.self, from: data) {
                continuation.yield(.done(job))
            }
            return true
        default:
            break
        }
        return false
    }
}
