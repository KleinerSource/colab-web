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
}
