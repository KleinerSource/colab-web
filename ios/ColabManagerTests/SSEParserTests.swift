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
}
