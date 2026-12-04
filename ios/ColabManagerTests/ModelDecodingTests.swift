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

        let whoAllJSON = """
        {
          "accounts": [
            {
              "account_id": "default",
              "account_name": "默认账号",
              "account_color": "amber",
              "auth_provider": "oauth2",
              "email": "default@example.com",
              "expires_in": "52m",
              "healthy": true
            },
            {
              "account_id": "ultra",
              "account_name": "羊村Ultra",
              "account_color": "sky",
              "auth_provider": "oauth_managed",
              "email": "ultra@example.com",
              "expires_in": "48m",
              "healthy": true
            }
          ]
        }
        """.data(using: .utf8)!
        let decodedAll = try JSONDecoder().decode(WhoAmIAllResponse.self, from: whoAllJSON)
        XCTAssertEqual(decodedAll.accounts.count, 2)
        XCTAssertEqual(decodedAll.accounts[0].id, "default")
        XCTAssertEqual(decodedAll.accounts[1].id, "ultra")
        XCTAssertEqual(decodedAll.accounts[1].accountName, "羊村Ultra")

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

    func testCleanProgressDetail() {
        XCTAssertEqual(
            JasnaHelpers.cleanProgressDetail(
                "批量 1/3 · YRZ-042.mp4 (68%) | 进度 26916/39720 | 6:00:59<2:22:29, 1.50step/s, run 3:16:18",
                currentItemName: "YRZ-042.mp4",
                hasFileIndicator: true
            ),
            "阶段 68% | 进度 26916/39720 | 6:00:59<2:22:29, 1.50step/s, run 3:16:18"
        )
        XCTAssertEqual(
            JasnaHelpers.cleanProgressDetail(
                "批量 1/3 · YRZ-042.mp4 | 45.2% | 12.4 MiB/s",
                currentItemName: "YRZ-042.mp4",
                hasFileIndicator: true
            ),
            "45.2% | 12.4 MiB/s"
        )
        XCTAssertEqual(
            JasnaHelpers.cleanProgressDetail(
                "批量 1/3 · YRZ-042.mp4",
                currentItemName: "YRZ-042.mp4",
                hasFileIndicator: true
            ),
            ""
        )
        XCTAssertEqual(
            JasnaHelpers.cleanProgressDetail(
                "批量 2/3 | 帧 1200/3000",
                currentItemName: nil,
                hasFileIndicator: true
            ),
            "帧 1200/3000"
        )
        XCTAssertEqual(
            JasnaHelpers.cleanProgressDetail(
                "批量 1/3",
                currentItemName: nil,
                hasFileIndicator: true
            ),
            ""
        )
        XCTAssertEqual(
            JasnaHelpers.cleanProgressDetail(
                "批量 1/3 · clip1.mp4 (50%) | 帧 10/20",
                currentItemName: nil,
                hasFileIndicator: true
            ),
            "clip1.mp4 (50%) | 帧 10/20"
        )
        XCTAssertEqual(
            JasnaHelpers.cleanProgressDetail(
                "进度 26916/39720 | 1.50step/s",
                currentItemName: nil,
                hasFileIndicator: false
            ),
            "进度 26916/39720 | 1.50step/s"
        )
    }

    func testItemStageLabel() {
        XCTAssertEqual(JasnaHelpers.itemStageLabel("succeeded", model: "ltx-undistilled"), "完成")
        XCTAssertEqual(JasnaHelpers.itemStageLabel("denoising", model: "ltx-undistilled"), "AI 推理")
        XCTAssertEqual(JasnaHelpers.itemStageLabel("exporting", model: "ltx-undistilled"), "合成导出")
        XCTAssertEqual(JasnaHelpers.itemStageLabel("exporting", model: "basicvsrpp"), "编码导出")
        XCTAssertEqual(JasnaHelpers.itemStageLabel("uploading"), "上传中")
        XCTAssertEqual(JasnaHelpers.itemStageLabel("failed"), "失败")
        XCTAssertEqual(JasnaHelpers.itemStageLabel("cancelled"), "已取消")
        XCTAssertEqual(JasnaHelpers.itemStageLabel("pending"), "排队")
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

    func testDecodeJasnaConfigWithPresets() throws {
        let json = """
        {
          "config": {
            "jasna_root": "/content/jasna",
            "release_version": "latest",
            "default_mode": "run",
            "input_source": "batch",
            "default_model": "ltx-undistilled",
            "output_format": "mp4",
            "codec": "hevc",
            "cq": 20,
            "download_dir": "/content/jasna-inputs",
            "download_concurrency": 3,
            "task_presets": [
              {
                "id": "p_1",
                "name": "G4 高画质 + .bin",
                "mode": "run",
                "input_source": "dir",
                "input_dir": "/content/raw-clips",
                "output_dir": "/content/fixed-clips",
                "model": "ltx-undistilled",
                "output_format": "mkv",
                "codec": "hevc",
                "cq": 18,
                "ltx_fast": false,
                "ltx_large_canvas": true,
                "ltx_overlap": 25,
                "ltx_vae_encoder": "auto",
                "ltx_vae_decoder": "auto",
                "upscale": "span",
                "upscale_height": 2160,
                "encoder_settings": "",
                "auto_upload": true,
                "upload_mode": "rclone",
                "upload_suffix": ".bin",
                "drive_dest": "gdrive:Jasna/output"
              }
            ]
          },
          "license_set": true,
          "license_masked": "ab****yz",
          "rclone_config_set": true
        }
        """.data(using: .utf8)!

        let res = try JSONDecoder().decode(JasnaConfigResponse.self, from: json)
        XCTAssertEqual(res.config.downloadDir, "/content/jasna-inputs")
        XCTAssertEqual(res.config.downloadConcurrency, 3)
        XCTAssertEqual(res.config.taskPresets.count, 1)
        let preset = res.config.taskPresets[0]
        XCTAssertEqual(preset.id, "p_1")
        XCTAssertEqual(preset.name, "G4 高画质 + .bin")
        XCTAssertEqual(preset.inputDir, "/content/raw-clips")
        XCTAssertEqual(preset.outputDir, "/content/fixed-clips")
        XCTAssertEqual(preset.outputFormat, "mkv")
        XCTAssertEqual(preset.upscaleHeight, 2160)
        XCTAssertTrue(preset.ltxLargeCanvas)

        let body = JasnaConfigUpdateBody(config: res.config)
        let encoded = try JSONEncoder().encode(body)
        let encodedObj = try JSONSerialization.jsonObject(with: encoded) as? [String: Any]
        let encodedPresets = encodedObj?["task_presets"] as? [[String: Any]]
        XCTAssertEqual(encodedPresets?.count, 1)
        XCTAssertEqual(encodedPresets?.first?["input_dir"] as? String, "/content/raw-clips")
        XCTAssertEqual(encodedPresets?.first?["output_dir"] as? String, "/content/fixed-clips")
        XCTAssertEqual(encodedObj?["download_concurrency"] as? Int, 3)

        let bodyWithoutPresets = JasnaConfigUpdateBody(config: res.config, includeTaskPresets: false)
        let encodedNoPresets = try JSONEncoder().encode(bodyWithoutPresets)
        let encodedNoPresetsObj = try JSONSerialization.jsonObject(with: encodedNoPresets) as? [String: Any]
        XCTAssertNil(encodedNoPresetsObj?["task_presets"])
    }

    func testDecodeDownloadBatchAndLogs() throws {
        let json = """
        {
          "downloads": [
            {
              "id": "dl_001",
              "tab_id": "dl_001",
              "tmux_session": "cw_dl_001",
              "session": "g4",
              "target_dir": "/content/jasna-inputs",
              "concurrency": 2,
              "skip_existing": true,
              "skip_probe": false,
              "stage": "partial",
              "total": 2,
              "completed": 1,
              "failed": 1,
              "running": 0,
              "progress": 50.0,
              "tmux_alive": false,
              "duration_sec": 35.0,
              "items": [
                {
                  "index": 0,
                  "url": "https://example.com/a.mp4",
                  "file_name": "a.mp4",
                  "output_path": "/content/jasna-inputs/a.mp4",
                  "stage": "succeeded",
                  "progress": 100.0,
                  "size_bytes": 1048576
                },
                {
                  "index": 1,
                  "url": "https://example.com/b.mp4",
                  "file_name": "b.mp4",
                  "output_path": "/content/jasna-inputs/b.mp4",
                  "stage": "failed",
                  "progress": 42.5,
                  "error": "HTTP 403"
                }
              ]
            }
          ]
        }
        """.data(using: .utf8)!

        struct Envelope: Decodable { let downloads: [DownloadBatchStatus] }
        let res = try JSONDecoder().decode(Envelope.self, from: json)
        XCTAssertEqual(res.downloads.count, 1)
        let batch = res.downloads[0]
        XCTAssertFalse(batch.isRunning)
        XCTAssertTrue(batch.hasFailedItems)
        XCTAssertEqual(JasnaHelpers.downloadStageLabel(batch.stage), "部分失败")
        XCTAssertEqual(batch.items.count, 2)
        XCTAssertEqual(JasnaHelpers.downloadItemStageLabel(batch.items[1].stage), "失败")
    }

    func testDecodeMultiAccountListSessionRefAndAggregatedUsage() throws {
        let accountsJSON = """
        {
          "default_account_id": "acc_alpha",
          "accounts": [
            {
              "id": "default",
              "name": "默认账号",
              "color": "amber",
              "enabled": true,
              "auth_type": "system_default",
              "email": "main@gmail.com",
              "is_default": false,
              "effective_auth_mode": "oauth2",
              "session_file_path": "/root/.config/colab-cli/sessions.json",
              "credentials_set": true,
              "rclone_config_set": false,
              "effective_alert_low_balance": 10.0,
              "healthy": true,
              "balance": 82.5,
              "usage_rate_hourly": 1.74,
              "active_assignments": 1,
              "low_balance_alert": false,
              "session_count": 1
            },
            {
              "id": "acc_alpha",
              "name": "Studio B",
              "color": "emerald",
              "enabled": true,
              "auth_type": "oauth_managed",
              "email": "b@gmail.com",
              "https_proxy": "http://127.0.0.1:7890",
              "is_default": true,
              "effective_auth_mode": "adc",
              "session_file_path": "/data/accounts/acc_alpha/sessions.json",
              "credentials_set": true,
              "rclone_config_set": true,
              "effective_alert_low_balance": 15.0,
              "jasna_override": {
                "upload_mode": "rclone",
                "drive_dest": "gdrive:team"
              },
              "active_assignments": 0,
              "low_balance_alert": false,
              "session_count": 2
            }
          ]
        }
        """.data(using: .utf8)!

        let acctList = try JSONDecoder().decode(AccountsListResponse.self, from: accountsJSON)
        XCTAssertEqual(acctList.defaultAccountId, "acc_alpha")
        XCTAssertEqual(acctList.accounts.count, 2)
        XCTAssertTrue(acctList.accounts[1].isDefault)
        XCTAssertTrue(acctList.accounts[1].rcloneConfigSet)
        XCTAssertEqual(acctList.accounts[1].jasnaOverride?.driveDest, "gdrive:team")

        let sessionsJSON = """
        {
          "sessions": [
            {
              "name": "gpu-1",
              "key": "acc_alpha::gpu-1",
              "account_id": "acc_alpha",
              "account_name": "Studio B",
              "account_color": "emerald",
              "hardware": "GPU",
              "status": "ready"
            },
            {
              "name": "gpu-1",
              "account_id": "default",
              "account_name": "默认账号",
              "hardware": "CPU",
              "status": "ready"
            }
          ]
        }
        """.data(using: .utf8)!
        let sessRes = try JSONDecoder().decode(SessionsListResponse.self, from: sessionsJSON)
        XCTAssertEqual(sessRes.sessions.count, 2)
        XCTAssertEqual(sessRes.sessions[0].apiKey, "acc_alpha::gpu-1")
        XCTAssertEqual(sessRes.sessions[0].id, "acc_alpha::gpu-1")
        XCTAssertEqual(sessRes.sessions[1].apiKey, "gpu-1")
        XCTAssertNotEqual(sessRes.sessions[0].id, sessRes.sessions[1].id)

        let aggUsageJSON = """
        {
          "balance": 120.5,
          "usage_rate_hourly": 1.74,
          "active_assignments": 1,
          "low_balance_alert": false,
          "accounts": [
            {
              "account_id": "default",
              "account_name": "默认账号",
              "account_color": "amber",
              "balance": 82.5,
              "usage_rate_hourly": 1.74,
              "active_assignments": 1,
              "low_balance_alert": false
            }
          ]
        }
        """.data(using: .utf8)!
        let usage = try JSONDecoder().decode(UsageInfo.self, from: aggUsageJSON)
        XCTAssertEqual(usage.accounts?.count, 1)
        XCTAssertEqual(usage.accounts?.first?.balance ?? 0, 82.5, accuracy: 0.001)
    }

    func testDecodeActivityLogsResponseAndNullEntries() throws {
        let json = """
        {
          "entries": [
            {
              "id": "evt_12_abcd",
              "seq": 12,
              "timestamp": "2026-12-02T08:10:00Z",
              "level": "error",
              "category": "jasna",
              "action": "jasna.failed",
              "title": "Jasna 任务失败 · LTX Top Quality",
              "detail": "CUDA out of memory",
              "account_id": "acc_1",
              "account_name": "主力账号",
              "account_color": "sky",
              "session": "acc_1::g4",
              "session_name": "g4",
              "target_id": "jasna_12345678",
              "target_tab": "jasna"
            }
          ],
          "total": 1,
          "has_more": false,
          "latest_seq": 12,
          "counts": {
            "all": 5,
            "success": 3,
            "error": 1,
            "warning": 1,
            "info": 0
          }
        }
        """.data(using: .utf8)!
        let res = try JSONDecoder().decode(ActivityLogsResponse.self, from: json)
        XCTAssertEqual(res.entries.count, 1)
        XCTAssertEqual(res.entries[0].seq, 12)
        XCTAssertEqual(res.entries[0].logLevel, .error)
        XCTAssertEqual(res.entries[0].categoryLabel, "Jasna LTX")
        XCTAssertEqual(res.entries[0].accountName, "主力账号")
        XCTAssertEqual(res.entries[0].sessionName, "g4")
        XCTAssertEqual(res.counts.all, 5)
        XCTAssertEqual(res.counts.error, 1)
        XCTAssertEqual(res.latestSeq, 12)
        XCTAssertFalse(res.hasMore)

        let nullJSON = """
        {
          "entries": null,
          "total": 0,
          "has_more": false,
          "latest_seq": 12,
          "counts": { "all": 0, "success": 0, "error": 0, "warning": 0, "info": 0 }
        }
        """.data(using: .utf8)!
        let emptyRes = try JSONDecoder().decode(ActivityLogsResponse.self, from: nullJSON)
        XCTAssertTrue(emptyRes.entries.isEmpty)
        XCTAssertEqual(emptyRes.latestSeq, 12)
    }

    func testSessionCreatedAtAndRuntimeStats() throws {
        let json = """
        {
          "sessions": [
            {
              "name": "g4",
              "hardware": "G4",
              "status": "ready",
              "created_at": "2026-12-01T00:00:00Z"
            },
            {
              "name": "legacy-no-ts",
              "hardware": "T4",
              "status": "ready"
            }
          ]
        }
        """.data(using: .utf8)!
        let res = try JSONDecoder().decode(SessionsListResponse.self, from: json)
        XCTAssertEqual(res.sessions.count, 2)
        XCTAssertEqual(res.sessions[0].createdAt, "2026-12-01T00:00:00Z")
        XCTAssertNil(res.sessions[1].createdAt)
        XCTAssertNil(res.sessions[1].runtimeStats())

        let base = try XCTUnwrap(DateFormatters.parseISO8601("2026-12-01T00:00:00Z"))

        let normal = try XCTUnwrap(res.sessions[0].runtimeStats(now: base.addingTimeInterval(4 * 3600)))
        XCTAssertEqual(normal.remainingText, "20h 0m")
        XCTAssertEqual(normal.level, .normal)
        XCTAssertFalse(normal.inFinalCountdown)
        XCTAssertEqual(normal.remainingProgress, 20.0 / 24.0, accuracy: 0.001)

        let warning = try XCTUnwrap(res.sessions[0].runtimeStats(now: base.addingTimeInterval(14 * 3600)))
        XCTAssertEqual(warning.remainingText, "10h 0m")
        XCTAssertEqual(warning.level, .warning)
        XCTAssertFalse(warning.inFinalCountdown)

        let critical = try XCTUnwrap(res.sessions[0].runtimeStats(now: base.addingTimeInterval(20 * 3600)))
        XCTAssertEqual(critical.remainingText, "4h 0m")
        XCTAssertEqual(critical.level, .critical)
        XCTAssertFalse(critical.inFinalCountdown)

        let finalCountdown = try XCTUnwrap(res.sessions[0].runtimeStats(now: base.addingTimeInterval(23.75 * 3600)))
        XCTAssertEqual(finalCountdown.remainingText, "15m")
        XCTAssertEqual(finalCountdown.level, .critical)
        XCTAssertTrue(finalCountdown.inFinalCountdown)

        let expired = try XCTUnwrap(res.sessions[0].runtimeStats(now: base.addingTimeInterval(25 * 3600)))
        XCTAssertEqual(expired.remainingText, "已达上限")
        XCTAssertEqual(expired.remainingProgress, 0, accuracy: 0.0001)
        XCTAssertTrue(expired.inFinalCountdown)
    }

    func testDecodeMultiProviderNodesAndPreflightReport() throws {
        let healthJSON = """
        {
          "status": "ok",
          "product_name": "Jasna Studio",
          "app_version": "0.3.0",
          "go_version": "go1.27",
          "os": "linux/amd64",
          "colab_enabled": false,
          "colab_found": false,
          "colab_bin": "",
          "cli_version": "",
          "local_node_enabled": true,
          "local_node_supported": true,
          "ssh_node_count": 2,
          "enabled_ssh_count": 1,
          "auth_mode": "oauth2",
          "ssh_ready": true,
          "time": "2026-12-02T12:00:00Z"
        }
        """.data(using: .utf8)!
        let health = try JSONDecoder().decode(HealthInfo.self, from: healthJSON)
        XCTAssertEqual(health.productName, "Jasna Studio")
        XCTAssertEqual(health.colabEnabled, false)
        XCTAssertEqual(health.localNodeEnabled, true)
        XCTAssertEqual(health.sshNodeCount, 2)

        let nodesJSON = """
        {
          "nodes": [
            {
              "key": "ssh::gpu-4090",
              "provider": "ssh",
              "node_id": "gpu-4090",
              "host": "10.0.0.8",
              "port": 22,
              "user": "ubuntu",
              "os_info": "Ubuntu 24.04",
              "arch": "amd64",
              "work_dir": "/data/jasna-work",
              "jasna_root": "/opt/jasna",
              "download_dir": "/data/inputs",
              "gpu_count": 2,
              "name": "gpu-4090",
              "hardware": "2x RTX 4090",
              "status": "ready",
              "created_at": "2026-12-01T00:00:00Z",
              "capabilities": {
                "supports_terminal": true,
                "supports_files": true,
                "supports_jasna": true,
                "supports_stop": false,
                "supports_restart_kernel": false,
                "supports_packages": false,
                "supports_drive_mount": false,
                "supports_colab_url": false,
                "has_runtime_limit": false
              }
            }
          ]
        }
        """.data(using: .utf8)!
        let listRes = try JSONDecoder().decode(SessionsListResponse.self, from: nodesJSON)
        XCTAssertEqual(listRes.sessions.count, 1)
        let sshSess = listRes.sessions[0]
        XCTAssertEqual(sshSess.apiKey, "ssh::gpu-4090")
        XCTAssertTrue(sshSess.isSSHNode)
        XCTAssertFalse(sshSess.hasRuntimeLimit)
        XCTAssertNil(sshSess.runtimeStats())
        XCTAssertEqual(sshSess.effectiveWorkDir, "/data/jasna-work")

        let preflightJSON = """
        {
          "session": "ssh::gpu-4090",
          "node_key": "ssh::gpu-4090",
          "provider": "ssh",
          "os_id": "ubuntu",
          "os_version": "24.04",
          "os_pretty_name": "Ubuntu 24.04 LTS",
          "kernel": "6.8.0",
          "arch": "amd64",
          "is_colab": false,
          "is_container": false,
          "package_manager": "apt-get",
          "username": "ubuntu",
          "is_root": false,
          "has_sudo": true,
          "passwordless_sudo": true,
          "can_auto_install_dep": true,
          "gpus": [
            { "index": 0, "name": "NVIDIA RTX 4090", "driver_version": "580.65.06", "mem_used_mb": 512, "mem_total_mb": 24564, "util_percent": 5, "temp_c": 41, "power_w": 28 }
          ],
          "driver_version": "580.65.06",
          "driver_major": 580,
          "libcuda_ok": true,
          "nvenc_codecs": ["hevc_nvenc", "h264_nvenc"],
          "missing_deps": [],
          "jasna_root": "/opt/jasna",
          "work_dir": "/data/jasna-work",
          "disk_free_gb": 180.5,
          "disk_total_gb": 500.0,
          "github_reachable": true,
          "latest_release_tag": "v1.2.3",
          "jasna_installed": false,
          "activated": false,
          "ready_to_deploy": true,
          "ready_to_run": false,
          "checks": [
            { "key": "driver", "label": "NVIDIA Driver", "status": "pass", "summary": "Driver 580.65.06 >= 580" }
          ],
          "checked_at": "2026-12-02T12:00:00Z"
        }
        """.data(using: .utf8)!
        let preflight = try JSONDecoder().decode(PreflightReport.self, from: preflightJSON)
        XCTAssertTrue(preflight.readyToDeploy)
        XCTAssertTrue(preflight.passwordlessSudo)
        XCTAssertEqual(preflight.gpus.count, 1)
        XCTAssertEqual(preflight.driverMajor, 580)
        XCTAssertEqual(preflight.checks.count, 1)
    }

    func testDecodeHealthColabReadyAccountCountAndAccountReadiness() throws {
        let healthJSON = """
        {
          "status": "ok",
          "go_version": "go1.27",
          "os": "linux/amd64",
          "colab_enabled": true,
          "colab_found": true,
          "colab_bin": "/usr/local/bin/colab",
          "cli_version": "0.8.1",
          "auth_mode": "oauth2",
          "ssh_ready": true,
          "colab_ready_account_count": 2,
          "time": "2026-12-02T12:00:00Z"
        }
        """.data(using: .utf8)!
        let health = try JSONDecoder().decode(HealthInfo.self, from: healthJSON)
        XCTAssertEqual(health.colabReadyAccountCount, 2)
        XCTAssertEqual(health.colabEnabled, true)

        let accountsJSON = """
        {
          "default_account_id": "acc_ready",
          "accounts": [
            {
              "id": "default",
              "name": "默认账号",
              "color": "amber",
              "enabled": true,
              "auth_type": "system_default",
              "is_default": false,
              "effective_auth_mode": "oauth2",
              "session_file_path": "/root/.config/colab-cli/sessions.json",
              "credentials_set": false,
              "rclone_config_set": false,
              "effective_alert_low_balance": 10.0,
              "healthy": false
            },
            {
              "id": "acc_ready",
              "name": "Studio Ready",
              "color": "emerald",
              "enabled": true,
              "auth_type": "oauth_managed",
              "is_default": true,
              "effective_auth_mode": "oauth2",
              "session_file_path": "/data/accounts/acc_ready/sessions.json",
              "credentials_set": true,
              "rclone_config_set": false,
              "effective_alert_low_balance": 10.0
            },
            {
              "id": "acc_disabled",
              "name": "Disabled",
              "color": "sky",
              "enabled": false,
              "auth_type": "oauth_managed",
              "is_default": false,
              "effective_auth_mode": "oauth2",
              "session_file_path": "/data/accounts/acc_disabled/sessions.json",
              "credentials_set": true,
              "rclone_config_set": false,
              "effective_alert_low_balance": 10.0,
              "healthy": true
            }
          ]
        }
        """.data(using: .utf8)!
        let list = try JSONDecoder().decode(AccountsListResponse.self, from: accountsJSON)
        XCTAssertEqual(list.accounts.count, 3)
        XCTAssertFalse(list.accounts[0].isReadyForColab)
        XCTAssertTrue(list.accounts[1].isReadyForColab)
        XCTAssertFalse(list.accounts[2].isReadyForColab)
    }

    func testDecodeTaskPoolSnapshotWithDownloadingStage() throws {
        let json = """
        {
          "tasks": [
            {
              "id": "pool_1234",
              "title": "clip-1",
              "input_source": "url",
              "input_item": {
                "source": "url",
                "url": "https://cdn.test/clip-1.mp4",
                "file_name": "clip-1.mp4"
              },
              "spec": {
                "mode": "run",
                "model": "ltx-undistilled",
                "output_format": "mp4",
                "codec": "hevc",
                "cq": 20,
                "cleanup_staged_input": true
              },
              "dispatch": {
                "mode": "auto",
                "allow_auto_reassign": true
              },
              "state": "running",
              "assigned_node": "ssh::gpu-1",
              "assigned_node_name": "gpu-1",
              "assigned_gpu": "0",
              "remote_task_id": "jtask_1",
              "stage": "downloading",
              "stages": [
                {"key": "downloading", "label": "拉取影片", "status": "active", "progress": 35.5},
                {"key": "scanning", "label": "检测扫描", "status": "pending", "progress": 0}
              ],
              "progress": 35.5,
              "tmux_alive": true,
              "attempts": [
                {
                  "attempt": 1,
                  "node_key": "ssh::gpu-1",
                  "node_name": "gpu-1",
                  "status": "running",
                  "started_at": "2026-12-03T01:00:00Z",
                  "duration_sec": 12.5
                }
              ],
              "created_at": "2026-12-03T01:00:00Z",
              "updated_at": "2026-12-03T01:00:12Z"
            }
          ],
          "summary": {
            "total": 1,
            "pending": 0,
            "paused": 0,
            "dispatching": 0,
            "running": 1,
            "succeeded": 0,
            "failed": 0,
            "cancelled": 0,
            "ready_nodes": 1,
            "total_nodes": 1,
            "free_slots": 2
          },
          "nodes": [
            {
              "node_key": "ssh::gpu-1",
              "name": "gpu-1",
              "provider": "ssh",
              "status": "ready",
              "online": true,
              "overview_ready": true,
              "jasna_installed": true,
              "activated": true,
              "supports_staging": true,
              "work_dir": "/data/jasna",
              "download_dir": "/data/jasna/downloads",
              "output_dir": "/data/jasna/outputs",
              "disk_free_gb": 120.5,
              "eligible_for_run": true,
              "eligible_for_trial": true,
              "score": 88.2
            }
          ],
          "updated_at": "2026-12-03T01:00:12Z"
        }
        """.data(using: .utf8)!
        let snap = try JSONDecoder().decode(TaskPoolSnapshot.self, from: json)
        XCTAssertEqual(snap.tasks.count, 1)
        XCTAssertEqual(snap.tasks[0].id, "pool_1234")
        XCTAssertEqual(snap.tasks[0].state, .running)
        XCTAssertEqual(snap.tasks[0].stage, "downloading")
        XCTAssertEqual(snap.tasks[0].stages.first?.label, "拉取影片")
        XCTAssertEqual(snap.tasks[0].attempts.count, 1)
        XCTAssertFalse(snap.tasks[0].usesNodeLocalInput)
        XCTAssertEqual(snap.nodes.count, 1)
        XCTAssertEqual(snap.nodes[0].workDir, "/data/jasna")
        XCTAssertEqual(snap.nodes[0].downloadDir, "/data/jasna/downloads")
        XCTAssertEqual(snap.nodes[0].outputDir, "/data/jasna/outputs")
        XCTAssertTrue(snap.nodes[0].eligibleForRun)
        XCTAssertEqual(snap.summary.readyNodes, 1)
        XCTAssertEqual(JasnaHelpers.stageLabel("downloading"), "拉取影片中")

        let nodeLocalJson = """
        {
          "id": "pool_local",
          "title": "local-dir-job",
          "input_source": "batch",
          "input_items": [{"source": "remote", "path": "/data/in/a.mp4"}],
          "spec": {"mode": "run", "model": "ltx-undistilled"},
          "dispatch": {"mode": "pinned", "target_node": "ssh::gpu-1"},
          "state": "pending",
          "created_at": "2026-12-03T01:00:00Z",
          "updated_at": "2026-12-03T01:00:00Z"
        }
        """.data(using: .utf8)!
        let localTask = try JSONDecoder().decode(ManagedTask.self, from: nodeLocalJson)
        XCTAssertTrue(localTask.usesNodeLocalInput)
    }

    func testDecodeBatchDeployResponseAndJasnaConfigOutputDir() throws {
        let cfgJSON = """
        {
          "config": {
            "jasna_root": "~/jasna-pipeline",
            "output_dir": "~/jasna-work/outputs",
            "upload_mode": "rclone",
            "local_copy_dir": "~/jasna-archive",
            "release_version": "v0.12.9",
            "output_format": "mkv",
            "max_concurrent": 2
          },
          "license_set": false,
          "license_masked": "",
          "rclone_config_set": true
        }
        """.data(using: .utf8)!
        let cfgResp = try JSONDecoder().decode(JasnaConfigResponse.self, from: cfgJSON)
        XCTAssertEqual(cfgResp.config.outputDir, "~/jasna-work/outputs")
        XCTAssertEqual(cfgResp.config.outputFormat, "mkv")
        XCTAssertTrue(cfgResp.rcloneConfigSet)

        let deployJSON = """
        {
          "total": 2,
          "started": 1,
          "succeeded": 0,
          "failed": 1,
          "results": [
            {"node_key": "ssh::gpu1", "name": "GPU-1", "ok": true, "stage": "deploying", "message": "已启动后台部署"},
            {"node_key": "ssh::gpu2", "name": "GPU-2", "ok": false, "stage": "failed", "error": "SSH 离线"}
          ]
        }
        """.data(using: .utf8)!
        let res = try JSONDecoder().decode(BatchDeployNodesResponse.self, from: deployJSON)
        XCTAssertEqual(res.total, 2)
        XCTAssertEqual(res.started, 1)
        XCTAssertEqual(res.failed, 1)
        XCTAssertEqual(res.results.count, 2)
        XCTAssertTrue(res.results[0].ok)
        XCTAssertFalse(res.results[1].ok)
    }

    func testDecodeAppConfigWithRuntimeAlertAndBackwardCompatDefaults() throws {
        let fullJSON = """
        {
          "colab_enabled": true,
          "colab_bin": "/usr/local/bin/colab",
          "auth_mode": "oauth2",
          "oauth_config_path": "",
          "session_config_path": "",
          "ssh_identity_path": "",
          "http_proxy": "http://127.0.0.1:7890",
          "https_proxy": "http://127.0.0.1:7890",
          "no_proxy": "localhost,127.0.0.1",
          "alert_low_balance": 15.5,
          "runtime_alert_interval_hours": 12,
          "auto_refresh_sec": 20,
          "language": "zh",
          "telegram": {
            "enabled": true,
            "notify_runtime_alert": false,
            "notify_jasna_done": true
          }
        }
        """.data(using: .utf8)!
        let fullCfg = try JSONDecoder().decode(AppConfig.self, from: fullJSON)
        XCTAssertEqual(fullCfg.runtimeAlertIntervalHours, 12)
        XCTAssertFalse(fullCfg.telegram.notifyRuntimeAlert)
        XCTAssertTrue(fullCfg.telegram.notifyJasnaDone)
        XCTAssertEqual(fullCfg.alertLowBalance, 15.5, accuracy: 0.001)

        let minimalJSON = """
        {
          "colab_bin": "colab",
          "auth_mode": "oauth2",
          "http_proxy": "",
          "https_proxy": "",
          "telegram": {}
        }
        """.data(using: .utf8)!
        let compatCfg = try JSONDecoder().decode(AppConfig.self, from: minimalJSON)
        XCTAssertEqual(compatCfg.runtimeAlertIntervalHours, 6)
        XCTAssertTrue(compatCfg.telegram.notifyRuntimeAlert)
        XCTAssertEqual(compatCfg.autoRefreshSec, 15)
    }
}
