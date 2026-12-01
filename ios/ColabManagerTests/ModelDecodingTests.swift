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
              "input_source": "remote",
              "auto_upload": true,
              "upload_mode": "rclone",
              "stage": "exporting",
              "stages": [
                {"key": "processing", "label": "推理修复", "status": "done", "progress": 100},
                {"key": "exporting", "label": "编码导出", "status": "active", "progress": 22.0},
                {"key": "uploading", "label": "上传 GD", "status": "pending", "progress": 0}
              ],
              "progress": 22.0,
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
        XCTAssertEqual(ov.tasks[0].stages.count, 3)
        XCTAssertTrue(ov.tasks[0].isActive)
        XCTAssertEqual(JasnaHelpers.stageLabel(ov.tasks[0].stage, model: ov.tasks[0].model, mode: ov.tasks[0].mode), "合成导出中")
        XCTAssertEqual(JasnaHelpers.stageLabel("exporting"), "编码导出中")
        XCTAssertEqual(JasnaHelpers.stageLabel("scanning"), "检测扫描中")
        XCTAssertEqual(JasnaHelpers.stageLabel("encoding"), "VAE 编码中")
        XCTAssertEqual(JasnaHelpers.stageLabel("denoising"), "AI 推理修复中")
        XCTAssertEqual(JasnaHelpers.stageLabel("denoising", model: "ltx", mode: "trial"), "试用推理中")
        XCTAssertEqual(JasnaHelpers.stageLabel("upscaling"), "超分增强中")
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

    func testDecodeJasnaBatchAndResumableTask() throws {
        let json = """
        {
          "id": "jasna_batch_01",
          "tab_id": "jasna_jasna_batch_01",
          "tmux_session": "jasna_jasna_batch_01",
          "session": "dev",
          "mode": "run",
          "model": "ltx-undistilled",
          "model_label": "LTX (Undistilled)",
          "input_source": "batch",
          "input_paths": ["/content/clip1.mp4", "/content/clip2.mp4", "/content/clip3.mp4"],
          "work_dir": "/root/.jasna-web/tasks/jasna_batch_01",
          "auto_upload": true,
          "upload_mode": "rclone",
          "upload_suffix": ".bin",
          "stage": "failed",
          "last_stage": "processing",
          "stages": [
            {"key": "processing", "label": "推理修复", "status": "failed", "progress": 45.0, "detail": "第 2/3 个: clip2.mp4"}
          ],
          "progress": 45.0,
          "progress_text": "第 2/3 个: clip2.mp4",
          "total_items": 3,
          "completed_items": 1,
          "failed_items": 1,
          "current_item_index": 1,
          "current_item_name": "clip2.mp4",
          "resume_count": 1,
          "resumable": true,
          "has_resume_cache": true,
          "items": [
            {
              "index": 0,
              "input_path": "/content/clip1.mp4",
              "output_path": "/content/clip1-LTX.mp4",
              "remote_path": "gdrive:Jasna/output/clip1-LTX.bin",
              "stage": "succeeded",
              "progress": 100
            },
            {
              "index": 1,
              "input_path": "/content/clip2.mp4",
              "output_path": "/content/clip2-LTX.mp4",
              "stage": "failed",
              "progress": 35,
              "detail": "推理阶段中断",
              "error": "tmux exited early"
            },
            {
              "index": 2,
              "input_path": "/content/clip3.mp4",
              "output_path": "/content/clip3-LTX.mp4",
              "stage": "pending",
              "progress": 0
            }
          ],
          "tmux_alive": false,
          "exit_code": 1,
          "error": "clip2 failed"
        }
        """.data(using: .utf8)!

        let task = try JSONDecoder().decode(JasnaTaskStatus.self, from: json)
        XCTAssertEqual(task.id, "jasna_batch_01")
        XCTAssertEqual(task.inputSource, "batch")
        XCTAssertTrue(task.isBatch)
        XCTAssertTrue(task.canResume)
        XCTAssertTrue(task.resumable)
        XCTAssertTrue(task.hasResumeCache)
        XCTAssertEqual(task.resumeCount, 1)
        XCTAssertEqual(task.uploadSuffix, ".bin")
        XCTAssertEqual(task.totalItems, 3)
        XCTAssertEqual(task.completedItems, 1)
        XCTAssertEqual(task.failedItems, 1)
        XCTAssertEqual(task.currentItemIndex, 1)
        XCTAssertEqual(task.currentItemName, "clip2.mp4")
        XCTAssertEqual(task.items?.count, 3)
        XCTAssertEqual(task.items?[0].name, "clip1.mp4")
        XCTAssertEqual(task.items?[0].stage, "succeeded")
        XCTAssertEqual(task.items?[1].stage, "failed")
        XCTAssertEqual(task.items?[1].detail, "推理阶段中断")
        XCTAssertEqual(task.items?[1].error, "tmux exited early")
        XCTAssertEqual(task.items?[2].stage, "pending")
    }

    func testJasnaTaskCanResumeConditions() throws {
        let cancelledRemote = """
        {
          "id": "jasna_11112222",
          "tab_id": "jasna_11112222",
          "tmux_session": "cw_jasna_11112222",
          "session": "g4",
          "mode": "run",
          "model": "ltx-undistilled",
          "stage": "cancelled",
          "tmux_alive": false,
          "local_only": false,
          "resumable": true
        }
        """.data(using: .utf8)!
        let decodedCancelled = try JSONDecoder().decode(JasnaTaskStatus.self, from: cancelledRemote)
        XCTAssertTrue(decodedCancelled.canResume)

        let cancelledLocalOnly = """
        {
          "id": "jasna_33334444",
          "tab_id": "jasna_33334444",
          "tmux_session": "cw_jasna_33334444",
          "session": "g4",
          "mode": "run",
          "model": "ltx-undistilled",
          "stage": "cancelled",
          "tmux_alive": false,
          "local_only": true,
          "resumable": false
        }
        """.data(using: .utf8)!
        let decodedLocalOnly = try JSONDecoder().decode(JasnaTaskStatus.self, from: cancelledLocalOnly)
        XCTAssertFalse(decodedLocalOnly.canResume)

        let runningTask = """
        {
          "id": "jasna_55556666",
          "tab_id": "jasna_55556666",
          "tmux_session": "cw_jasna_55556666",
          "session": "g4",
          "mode": "run",
          "model": "ltx-undistilled",
          "stage": "processing",
          "tmux_alive": true,
          "local_only": false,
          "resumable": false
        }
        """.data(using: .utf8)!
        let decodedRunning = try JSONDecoder().decode(JasnaTaskStatus.self, from: runningTask)
        XCTAssertFalse(decodedRunning.canResume)
    }

    func testDecodeJasnaWaitingQueueOverview() throws {
        let json = """
        {
          "session": "g4",
          "env": {
            "scripts_ready": true,
            "jasna_installed": true,
            "activated": true,
            "rclone_installed": true,
            "rclone_configured": true,
            "drive_mounted": false,
            "install_locked": false,
            "process_locked": false,
            "disk_free_gb": 80.0,
            "tmux_ready": true
          },
          "active_task_count": 1,
          "waiting_task_count": 1,
          "max_concurrent": 3,
          "tasks": [
            {
              "id": "jasna_wait_01",
              "tab_id": "jasna_wait_01",
              "tmux_session": "cw_jasna_wait_01",
              "session": "g4",
              "mode": "run",
              "model": "ltx-undistilled",
              "model_label": "LTX Top Quality (ltx-undistilled)",
              "input_source": "remote",
              "auto_upload": true,
              "upload_mode": "rclone",
              "stage": "waiting",
              "queued_at": "2026-12-01T10:00:00Z",
              "queue_position": 1,
              "progress": 0,
              "tmux_alive": false,
              "exit_code": 0
            }
          ],
          "tmux_sessions": [],
          "ssh_tunnel_active": false,
          "ssh_channels": 0,
          "license_set": false,
          "rclone_set": true,
          "collected_at": "2026-12-01T10:00:05Z"
        }
        """.data(using: .utf8)!
        let ov = try JSONDecoder().decode(JasnaOverview.self, from: json)
        XCTAssertEqual(ov.activeTaskCount, 1)
        XCTAssertEqual(ov.waitingTaskCount, 1)
        XCTAssertEqual(ov.tasks.count, 1)
        let wt = ov.tasks[0]
        XCTAssertTrue(wt.isWaiting)
        XCTAssertFalse(wt.isActive)
        XCTAssertFalse(wt.canResume)
        XCTAssertEqual(wt.queuePosition, 1)
        XCTAssertEqual(wt.queuedAt, "2026-12-01T10:00:00Z")
        XCTAssertEqual(JasnaHelpers.stageLabel(wt.stage), "等待排队")
    }

    func testCleanErrorMessage() {
        let noisy = "=== [COLAB_STAGE:downloading] === [2026-12-01 08:28:08] 错误: 目标文件已存在: /content/jasna-jobs/out.mkv"
        XCTAssertEqual(
            JasnaHelpers.cleanErrorMessage(noisy),
            "错误: 目标文件已存在: /content/jasna-jobs/out.mkv"
        )

        let plain = "CUDA out of memory"
        XCTAssertEqual(JasnaHelpers.cleanErrorMessage(plain), "CUDA out of memory")
        XCTAssertEqual(JasnaHelpers.cleanErrorMessage(nil), "")
    }
}
