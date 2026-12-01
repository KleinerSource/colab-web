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

enum SSEClient {
    static func streamJob(request: URLRequest) -> AsyncThrowingStream<JobStreamEvent, Error> {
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
                    let decoder = JSONDecoder()
                    var lineBuffer = Data()

                    func processLineData(_ data: Data) -> Bool {
                        let line = String(data: data, encoding: .utf8) ?? ""
                        if let evt = parser.feedLine(line) {
                            return handleEvent(evt, decoder: decoder, continuation: continuation)
                        }
                        return false
                    }

                    for try await byte in bytes {
                        if Task.isCancelled { break }
                        if byte == 0x0A { // '\n'
                            let finished = processLineData(lineBuffer)
                            lineBuffer.removeAll(keepingCapacity: true)
                            if finished {
                                continuation.finish()
                                return
                            }
                        } else {
                            lineBuffer.append(byte)
                        }
                    }

                    if !lineBuffer.isEmpty {
                        _ = processLineData(lineBuffer)
                    }
                    if let trailing = parser.flush() {
                        _ = handleEvent(trailing, decoder: decoder, continuation: continuation)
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

    private static func handleEvent(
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
