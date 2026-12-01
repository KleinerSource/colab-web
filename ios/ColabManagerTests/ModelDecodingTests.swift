import XCTest
@testable import ColabManager

final class ModelDecodingTests: XCTestCase {
    func testDecodeHealthAndUsage() throws {
        let healthJSON = """
        {
          "status": "ok",
          "app_version": "0.2.0",
          "go_version": "go1.27",
          "os": "windows/amd64",
          "colab_found": true,
          "colab_bin": "C:\\\\colab.exe",
          "cli_version": "0.8.1",
          "auth_mode": "oauth2",
          "ssh_ready": true,
          "telegram_enabled": false,
          "time": "2026-12-01T11:38:17Z"
        }
        """.data(using: .utf8)!
        let health = try JSONDecoder().decode(HealthInfo.self, from: healthJSON)
        XCTAssertEqual(health.status, "ok")
        XCTAssertEqual(health.appVersion, "0.2.0")
        XCTAssertTrue(health.sshReady)

        let usageJSON = """
        {
          "balance": 98.45,
          "usage_rate_hourly": 1.74,
          "active_assignments": 1,
          "estimated_hours_remaining": 56.5,
          "low_balance_alert": false
        }
        """.data(using: .utf8)!
        let usage = try JSONDecoder().decode(UsageInfo.self, from: usageJSON)
        XCTAssertEqual(usage.balance, 98.45, accuracy: 0.001)
        XCTAssertEqual(usage.activeAssignments, 1)
    }

    func testDecodeSessionsWithNullOptionalFields() throws {
        let json = """
        {
          "sessions": [
            {
              "name": "gpu-l4",
              "endpoint": "m-s-abc123",
              "hardware": "GPU",
              "accelerator": "L4",
              "shape": "standard",
              "variant": "gpu",
              "status": "ready",
              "is_orphan": false,
              "connect_url": "https://colab.research.google.com/"
            },
            {
              "name": "orphan-1",
              "is_orphan": true
            }
          ]
        }
        """.data(using: .utf8)!
        let res = try JSONDecoder().decode(SessionsListResponse.self, from: json)
        XCTAssertEqual(res.sessions.count, 2)
        XCTAssertFalse(res.sessions[0].isOrphan)
        XCTAssertTrue(res.sessions[1].isOrphan)
    }

    func testDecodeDeviceTelemetryWithNullGPUs() throws {
        let json = """
        {
          "session": "cpu-1",
          "hostname": "colab-vm",
          "os_info": "Ubuntu 22.04",
          "uptime_sec": 320.5,
          "cpu_cores": 8,
          "load_1m": 0.42,
          "cpu_usage_percent": 12.3,
          "ram_used_mb": 2048,
          "ram_total_mb": 51200,
          "disk_used_gb": 22.1,
          "disk_total_gb": 100.0,
          "python_version": "3.11.10",
          "cuda_version": "",
          "torch_version": "2.5.0",
          "torch_cuda_available": false,
          "drive_mounted": false,
          "gpus": null,
          "probe_method": "ssh",
          "collected_at": "2026-12-01T11:40:00Z"
        }
        """.data(using: .utf8)!
        let tel = try JSONDecoder().decode(DeviceTelemetry.self, from: json)
        XCTAssertEqual(tel.session, "cpu-1")
        XCTAssertTrue(tel.gpus.isEmpty)
    }

    func testDecodeJasnaOverviewWithStagesAndNullTasks() throws {
        let json = """
        {
          "session": "gpu-l4",
          "env": {
            "scripts_ready": true,
            "jasna_installed": true,
            "jasna_version": "1.5.0",
            "activated": true,
            "rclone_installed": true,
            "rclone_configured": true,
            "drive_mounted": false,
            "install_locked": false,
            "process_locked": true,
            "disk_free_gb": 48.2,
            "tmux_ready": true
          },
          "active_task_count": 1,
          "max_concurrent": 3,
          "tasks": [
            {
              "id": "task-1",
              "tab_id": "jasna-1",
              "tmux_session": "cw_jasna-1",
              "session": "gpu-l4",
              "mode": "run",
              "model": "ltx-undistilled",
              "model_label": "LTX Top Quality (ltx-undistilled)",
              "input_source": "url",
              "auto_upload": true,
              "upload_mode": "rclone",
              "stage": "processing",
              "stages": [
                {"key": "downloading", "label": "下载视频", "status": "done", "progress": 100},
                {"key": "processing", "label": "推理编码(2/3)", "status": "active", "progress": 42.5}
              ],
              "progress": 42.5,
              "needs_confirm": true,
              "confirm_prompt": "Overwrite existing file? [y/N]",
              "tmux_alive": true,
              "exit_code": 0
            }
          ],
          "tmux_sessions": null,
          "ssh_tunnel_active": true,
          "ssh_channels": 2,
          "license_set": false,
          "rclone_set": true,
          "collected_at": "2026-12-01T11:45:00Z"
        }
        """.data(using: .utf8)!
        let ov = try JSONDecoder().decode(JasnaOverview.self, from: json)
        XCTAssertTrue(ov.env.activated)
        XCTAssertEqual(ov.tasks.count, 1)
        XCTAssertEqual(ov.tasks[0].stages.count, 2)
        XCTAssertEqual(ov.tasks[0].needsConfirm, true)
        XCTAssertTrue(ov.tmuxSessions.isEmpty)
    }

    func testDecodeWhoAmIAndHistoryEvent() throws {
        let whoJSON = """
        {
          "auth_provider": "oauth2",
          "email": "user@example.com",
          "audience": "client",
          "expires_in": "52m",
          "scopes": null,
          "missing_scopes": ["https://www.googleapis.com/auth/colaboratory"],
          "healthy": false,
          "fix_command": "colab auth login"
        }
        """.data(using: .utf8)!
        let who = try JSONDecoder().decode(WhoAmIInfo.self, from: whoJSON)
        XCTAssertTrue(who.scopes.isEmpty)
        XCTAssertEqual(who.missingScopes.count, 1)

        let evJSON = """
        {
          "timestamp": "2026-12-01T11:30:00Z",
          "event_type": "exec",
          "raw": {
            "code": "print('hello')",
            "exit_code": 0,
            "ok": true
          }
        }
        """.data(using: .utf8)!
        let ev = try JSONDecoder().decode(HistoryEvent.self, from: evJSON)
        XCTAssertEqual(ev.eventType, "exec")
        XCTAssertEqual(ev.raw["exit_code"]?.displayString, "0")
    }

    func testParseSubStage() {
        let parsed = JasnaHelpers.parseSubStage("子阶段 3/3 编码导出 (42.3%) | 进度 11275/26640")
        XCTAssertEqual(parsed.ratio, "3/3")
        XCTAssertEqual(parsed.cleaned, "编码导出 (42.3%) | 进度 11275/26640")

        let plain = JasnaHelpers.parseSubStage("正在下载模型")
        XCTAssertEqual(plain.ratio, "")
        XCTAssertEqual(plain.cleaned, "正在下载模型")
    }
}
