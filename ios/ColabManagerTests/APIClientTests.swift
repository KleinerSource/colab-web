import XCTest
@testable import ColabManager

final class APIClientTests: XCTestCase {
    func testServerProfileURLNormalization() {
        XCTAssertEqual(ServerProfile.normalizeBaseURL("192.168.1.10:8787/"), "http://192.168.1.10:8787")
        XCTAssertEqual(ServerProfile.normalizeBaseURL(" https://colab.example.com/// "), "https://colab.example.com")
    }

    func testBuildRequestInjectsBearerAndEncodesSegments() throws {
        let suiteName = "APIClientTests.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suiteName)!
        let store = ServerProfileStore(defaults: defaults)
        let profile = ServerProfile(name: "Test", baseURL: "https://colab.local:8787")
        store.upsert(profile, token: "secret-123", setActive: true)

        let client = APIClient(profileStore: store)
        let seg = APIClient.encodePathSegment("gpu test")
        XCTAssertEqual(seg, "gpu%20test")

        let req = try client.buildRequest(
            path: "/api/sessions/\(seg)/files",
            query: [URLQueryItem(name: "path", value: "/content/my video.mp4")]
        )
        XCTAssertEqual(req.value(forHTTPHeaderField: "Authorization"), "Bearer secret-123")
        XCTAssertEqual(req.url?.scheme, "https")
        XCTAssertTrue(req.url?.absoluteString.contains("/api/sessions/gpu%20test/files") == true)

        let wsURL = try client.terminalWebSocketURL(session: "gpu-l4", cols: 100, rows: 30, tabId: "main")
        XCTAssertEqual(wsURL.scheme, "wss")
        XCTAssertTrue(wsURL.absoluteString.contains("token=secret-123"))

        store.delete(profile.id)
        defaults.removePersistentDomain(forName: suiteName)
    }

    func testParseServerErrorPayload() {
        let data = #"{"error":"设备不存在","hint":"请先创建设备"}"#.data(using: .utf8)!
        let err = APIClient.parseServerError(status: 404, data: data)
        XCTAssertEqual(err, .serverError(status: 404, message: "设备不存在", hint: "请先创建设备"))

        let unauth = APIClient.parseServerError(status: 401, data: #"{"error":"未授权"}"#.data(using: .utf8)!)
        XCTAssertEqual(unauth, .unauthorized("未授权"))
    }

    func testJasnaStemDerivation() {
        XCTAssertEqual(JasnaHelpers.deriveStem(inputSource: "url", videoURL: "https://cdn.test/demo%20clip.mp4?token=1", inputPath: ""), "demo clip")
        XCTAssertEqual(JasnaHelpers.deriveStem(inputSource: "remote", videoURL: "", inputPath: "/content/raw_video.mkv"), "raw_video")
    }

    func testErrorIsRequestCancellation() {
        XCTAssertTrue(CancellationError().isRequestCancellation)
        XCTAssertTrue(URLError(.cancelled).isRequestCancellation)
        XCTAssertTrue(NSError(domain: NSURLErrorDomain, code: NSURLErrorCancelled).isRequestCancellation)

        XCTAssertFalse(URLError(.timedOut).isRequestCancellation)
        XCTAssertFalse(APIError.network("timeout").isRequestCancellation)
    }

    func testMultiAccountSessionRefEncodingAndAccountQuery() throws {
        let suiteName = "APIClientTests.MultiAccount.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suiteName)!
        let store = ServerProfileStore(defaults: defaults)
        let profile = ServerProfile(name: "Test", baseURL: "https://colab.local:8787")
        store.upsert(profile, token: "tok", setActive: true)

        let client = APIClient(profileStore: store)
        let seg = APIClient.encodePathSegment("acc_12ab::gpu-1")
        let req = try client.buildRequest(
            path: "/api/sessions/\(seg)/telemetry",
            query: [URLQueryItem(name: "account", value: "acc_12ab")]
        )
        XCTAssertTrue(req.url?.absoluteString.contains("/api/sessions/acc_12ab::gpu-1/telemetry") == true)
        XCTAssertTrue(req.url?.absoluteString.contains("account=acc_12ab") == true)

        let wsURL = try client.terminalWebSocketURL(session: "acc_12ab::gpu-1", cols: 120, rows: 40)
        XCTAssertTrue(wsURL.absoluteString.contains("/ws/terminal/acc_12ab::gpu-1") == true)

        store.delete(profile.id)
        defaults.removePersistentDomain(forName: suiteName)
    }

    func testBuildActivityLogsRequestQueries() throws {
        let suiteName = "APIClientTests.Logs.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suiteName)!
        let store = ServerProfileStore(defaults: defaults)
        let profile = ServerProfile(name: "Test", baseURL: "https://colab.local:8787")
        store.upsert(profile, token: "tok", setActive: true)

        let client = APIClient(profileStore: store)
        let query = client.buildActivityLogsQueryItems(
            level: "error",
            category: "jasna",
            account: "all",
            q: "OOM",
            beforeSeq: 25,
            limit: 80
        )
        let req = try client.buildRequest(path: "/api/logs", query: query)
        let urlStr = req.url?.absoluteString ?? ""
        XCTAssertTrue(urlStr.contains("level=error"))
        XCTAssertTrue(urlStr.contains("category=jasna"))
        XCTAssertFalse(urlStr.contains("account=all"))
        XCTAssertTrue(urlStr.contains("q=OOM"))
        XCTAssertTrue(urlStr.contains("before_seq=25"))
        XCTAssertTrue(urlStr.contains("limit=80"))

        store.delete(profile.id)
        defaults.removePersistentDomain(forName: suiteName)
    }

    func testMultiProviderNodeKeyEncoding() throws {
        let suiteName = "APIClientTests.Nodes.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suiteName)!
        let store = ServerProfileStore(defaults: defaults)
        let profile = ServerProfile(name: "Jasna", baseURL: "https://jasna.local:8787")
        store.upsert(profile, token: "tok", setActive: true)

        let client = APIClient(profileStore: store)
        let sshSeg = APIClient.encodePathSegment("ssh::gpu-1")
        let preflightReq = try client.buildRequest(
            path: "/api/nodes/\(sshSeg)/jasna/preflight",
            query: [URLQueryItem(name: "force", value: "1")]
        )
        XCTAssertTrue(preflightReq.url?.absoluteString.contains("/api/nodes/ssh::gpu-1/jasna/preflight") == true)
        XCTAssertTrue(preflightReq.url?.absoluteString.contains("force=1") == true)

        let localSeg = APIClient.encodePathSegment("local::host")
        let wsURL = try client.terminalWebSocketURL(session: localSeg, cols: 100, rows: 30)
        XCTAssertTrue(wsURL.absoluteString.contains("/ws/terminal/local::host") == true)

        let logsReq = try client.managedTaskLogsStreamRequest(id: "pool_abcd", tail: 200)
        XCTAssertTrue(logsReq.url?.absoluteString.contains("/api/jasna/tasks/pool_abcd/logs/stream") == true)
        XCTAssertTrue(logsReq.url?.absoluteString.contains("tail=200") == true)

        let payload = PublishTasksRequest(
            title: "demo",
            batchName: nil,
            splitMode: "split",
            inputSource: "url",
            urls: nil,
            inputs: [TaskInputItem(source: "url", url: "https://cdn.test/demo.mp4")],
            inputPath: nil,
            inputPaths: nil,
            inputDir: nil,
            mode: "run",
            model: "ltx-undistilled",
            outputFormat: "mp4",
            codec: "hevc",
            cq: 20,
            ltxFast: false,
            ltxLargeCanvas: false,
            ltxOverlap: 17,
            ltxVaeEncoder: "auto",
            ltxVaeDecoder: "auto",
            ltxSeed: 0,
            upscale: "none",
            upscaleHeight: 1080,
            encoderSettings: nil,
            autoUpload: true,
            uploadMode: "rclone",
            localCopyDir: nil,
            uploadSuffix: ".bin",
            driveDest: "gdrive:Jasna/output",
            outputPath: nil,
            outputDir: nil,
            outputPattern: nil,
            cleanupStagedInput: true,
            dispatch: DispatchPolicy(mode: "auto")
        )
        let encoded = try JSONEncoder().encode(payload)
        let dict = try XCTUnwrap(JSONSerialization.jsonObject(with: encoded) as? [String: Any])
        XCTAssertEqual(dict["input_source"] as? String, "url")
        XCTAssertEqual(dict["split_mode"] as? String, "split")
        XCTAssertEqual(dict["cleanup_staged_input"] as? Bool, true)

        store.delete(profile.id)
        defaults.removePersistentDomain(forName: suiteName)
    }
}
