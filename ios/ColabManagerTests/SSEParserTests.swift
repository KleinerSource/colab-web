import XCTest
@testable import ColabManager

final class SSEParserTests: XCTestCase {
    func testParseMultipleEventsCRLFAndFlush() {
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

        _ = parser.feedLine("event: done")
        _ = parser.feedLine("data: {\"id\":\"j1\",\"status\":\"succeeded\"}")
        let flushed = parser.flush()
        XCTAssertEqual(flushed?.event, "done")
        XCTAssertTrue(flushed?.data.contains("succeeded") == true)
    }

    func testDecodeJasnaAndGlobalStreamEvents() {
        let modeEvt = SSEEvent(event: "mode", data: #"{"transport":"ssh-stream","interval_ms":1000}"#)
        if case .mode(let mode)? = SSEClient.decodeJasnaEvent(modeEvt) {
            XCTAssertEqual(mode.transport, "ssh-stream")
            XCTAssertEqual(mode.intervalMs, 1000)
        } else {
            XCTFail("Expected .mode JasnaStreamEvent")
        }

        let entryEvt = SSEEvent(
            event: "log_entry",
            data: #"{"id":"evt_2_bbbb","seq":2,"timestamp":"2026-12-02T08:05:00Z","level":"error","category":"download","title":"批量下载失败"}"#
        )
        if case .logEntry(let entry)? = SSEClient.decodeGlobalEvent(entryEvt) {
            XCTAssertEqual(entry.seq, 2)
            XCTAssertEqual(entry.logLevel, .error)
        } else {
            XCTFail("Expected .logEntry GlobalStreamEvent")
        }

        let poolEvt = SSEEvent(
            event: "task_pool",
            data: #"{"tasks":[],"summary":{"total":0,"pending":0,"paused":0,"dispatching":0,"running":0,"succeeded":0,"failed":0,"cancelled":0,"ready_nodes":2,"total_nodes":3,"free_slots":4},"nodes":[],"updated_at":"2026-12-03T01:20:00Z"}"#
        )
        if case .taskPool(let snap)? = SSEClient.decodeGlobalEvent(poolEvt) {
            XCTAssertEqual(snap.summary.readyNodes, 2)
            XCTAssertEqual(snap.summary.freeSlots, 4)
        } else {
            XCTFail("Expected .taskPool GlobalStreamEvent")
        }
    }
}
