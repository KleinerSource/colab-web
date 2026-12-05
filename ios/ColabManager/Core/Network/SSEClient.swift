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

enum SSEClient {
    static func streamRawEvents(request: URLRequest) -> AsyncThrowingStream<SSEEvent, Error> {
        AsyncThrowingStream { continuation in
            let task = Task {
                do {
                    let (bytes, response) = try await URLSession.shared.bytes(for: request)
                    if let http = response as? HTTPURLResponse, !(200..<300).contains(http.statusCode) {
                        var errData = Data()
                        for try await byte in bytes {
                            errData.append(byte)
                            if errData.count >= 16384 { break }
                        }
                        throw APIClient.parseServerError(status: http.statusCode, data: errData)
                    }

                    var parser = SSEParser()
                    var lineBuffer = Data()

                    for try await byte in bytes {
                        if Task.isCancelled { break }
                        if byte == 0x0A { // '\n'
                            let line = String(data: lineBuffer, encoding: .utf8) ?? ""
                            lineBuffer.removeAll(keepingCapacity: true)
                            if let evt = parser.feedLine(line) {
                                continuation.yield(evt)
                            }
                        } else {
                            lineBuffer.append(byte)
                        }
                    }

                    if !lineBuffer.isEmpty {
                        let line = String(data: lineBuffer, encoding: .utf8) ?? ""
                        if let evt = parser.feedLine(line) {
                            continuation.yield(evt)
                        }
                    }
                    if let trailing = parser.flush() {
                        continuation.yield(trailing)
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
