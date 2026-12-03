import XCTest
@testable import ColabManager

final class SSEParserTests: XCTestCase {
    func testParseMultipleEventsAndCRLF() {
        var parser = SSEParser()

        XCTAssertNil(parser.feedLine(": keepalive"))
        XCTAssertNil(parser.feedLine(""))

        XCTAssertNil(parser.feedLine("event: status\r"))
        XCTAssertNil(parser.feedLine("data: {\"id\":\"j1\",\"status\":\"running\"}\r"))
        let evt1 = parser.feedLine("\r")
        XCTAssertEqual(evt1?.event, "status")
        XCTAssertEqual(evt1?.data, "{\"id\":\"j1\",\"status\":\"running\"}")

        XCTAssertNil(parser.feedLine("event: log"))
        XCTAssertNil(parser.feedLine("data: line 1"))
        XCTAssertNil(parser.feedLine("data: 中文日志"))
        let evt2 = parser.feedLine("")
        XCTAssertEqual(evt2?.event, "log")
        XCTAssertEqual(evt2?.data, "line 1\n中文日志")
    }

    func testFlushTrailingEventWithoutBlankLine() {
        var parser = SSEParser()
        _ = parser.feedLine("event: done")
        _ = parser.feedLine("data: {\"id\":\"j1\",\"status\":\"succeeded\"}")
        let evt = parser.flush()
        XCTAssertEqual(evt?.event, "done")
        XCTAssertTrue(evt?.data.contains("succeeded") == true)
    }

    func testDecodeJasnaStreamModeAndDownloadsEvents() {
        var parser = SSEParser()
        _ = parser.feedLine("event: mode")
        _ = parser.feedLine("data: {\"transport\":\"ssh-stream\",\"interval_ms\":1000}")
        let modeEvt = parser.feedLine("")
        XCTAssertNotNil(modeEvt)
        if let modeEvt = modeEvt, case .mode(let mode)? = SSEClient.decodeJasnaEvent(modeEvt) {
            XCTAssertEqual(mode.transport, "ssh-stream")
            XCTAssertEqual(mode.intervalMs, 1000)
        } else {
            XCTFail("Expected .mode JasnaStreamEvent")
        }

        _ = parser.feedLine("event: downloads")
        _ = parser.feedLine("data: {\"downloads\":[{\"id\":\"dl_1111aaaa\",\"stage\":\"downloading\",\"total\":2,\"completed\":1,\"progress\":50.0}]}")
        let dlEvt = parser.feedLine("")
        XCTAssertNotNil(dlEvt)
        if let dlEvt = dlEvt, case .downloads(let list)? = SSEClient.decodeJasnaEvent(dlEvt) {
            XCTAssertEqual(list.count, 1)
            XCTAssertEqual(list[0].id, "dl_1111aaaa")
            XCTAssertEqual(list[0].stage, "downloading")
        } else {
            XCTFail("Expected .downloads JasnaStreamEvent")
        }
    }

    func testDecodeGlobalLogEvents() {
        let snapEvt = SSEEvent(
            event: "logs_snapshot",
            data: #"{"entries":[{"id":"evt_1_aaaa","seq":1,"timestamp":"2026-12-02T08:00:00Z","level":"success","category":"device","title":"设备创建成功"}],"total":1,"has_more":false,"latest_seq":1,"last_read_seq":1,"counts":{"all":1,"success":1,"error":0,"warning":0,"info":0}}"#
        )
        if case .logsSnapshot(let snap)? = SSEClient.decodeGlobalEvent(snapEvt) {
            XCTAssertEqual(snap.entries.count, 1)
            XCTAssertEqual(snap.latestSeq, 1)
            XCTAssertEqual(snap.lastReadSeq, 1)
            XCTAssertEqual(snap.entries[0].logLevel, .success)
        } else {
            XCTFail("Expected .logsSnapshot GlobalStreamEvent")
        }

        let entryEvt = SSEEvent(
            event: "log_entry",
            data: #"{"id":"evt_2_bbbb","seq":2,"timestamp":"2026-12-02T08:05:00Z","level":"error","category":"download","title":"批量下载失败"}"#
        )
        if case .logEntry(let entry)? = SSEClient.decodeGlobalEvent(entryEvt) {
            XCTAssertEqual(entry.seq, 2)
            XCTAssertEqual(entry.logLevel, .error)
            XCTAssertEqual(entry.category, "download")
        } else {
            XCTFail("Expected .logEntry GlobalStreamEvent")
        }

        let readEvt = SSEEvent(event: "logs_read", data: #"{"last_read_seq":2,"latest_seq":3}"#)
        if case .logsRead(let lastRead, let latest)? = SSEClient.decodeGlobalEvent(readEvt) {
            XCTAssertEqual(lastRead, 2)
            XCTAssertEqual(latest, 3)
        } else {
            XCTFail("Expected .logsRead GlobalStreamEvent")
        }

        let clearedEvt = SSEEvent(event: "logs_cleared", data: #"{"latest_seq":2,"last_read_seq":2}"#)
        if case .logsCleared(let latest, let lastRead)? = SSEClient.decodeGlobalEvent(clearedEvt) {
            XCTAssertEqual(latest, 2)
            XCTAssertEqual(lastRead, 2)
        } else {
            XCTFail("Expected .logsCleared GlobalStreamEvent")
        }
    }

    func testDecodeGlobalTaskPoolEvent() {
        let poolEvt = SSEEvent(
            event: "task_pool",
            data: #"{"tasks":[],"summary":{"total":0,"pending":0,"paused":0,"dispatching":0,"running":0,"succeeded":0,"failed":0,"cancelled":0,"ready_nodes":2,"total_nodes":3,"free_slots":4},"nodes":[],"updated_at":"2026-12-03T01:20:00Z"}"#
        )
        if case .taskPool(let snap)? = SSEClient.decodeGlobalEvent(poolEvt) {
            XCTAssertEqual(snap.summary.readyNodes, 2)
            XCTAssertEqual(snap.summary.totalNodes, 3)
            XCTAssertEqual(snap.summary.freeSlots, 4)
        } else {
            XCTFail("Expected .taskPool GlobalStreamEvent")
        }
    }
}
