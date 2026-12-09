import XCTest
@testable import ColabManager

final class ModelDecodingTests: XCTestCase {
    func testDecodeHealthAndSessions() throws {
        let healthJSON = """
        {
          "status": "ok",
          "app_version": "0.8.3",
          "go_version": "go1.27",
          "os": "windows/amd64",
          "colab_found": true,
          "colab_bin": "C:\\\\colab.exe",
          "cli_version": "0.8.3",
          "auth_mode": "oauth2",
          "ssh_ready": true,
          "telegram_enabled": false,
          "time": "2026-12-01T11:38:17Z"
        }
        """.data(using: .utf8)!
        let health = try JSONDecoder().decode(HealthInfo.self, from: healthJSON)
        XCTAssertEqual(health.status, "ok")
        XCTAssertEqual(health.appVersion, "0.8.3")
        XCTAssertTrue(health.sshReady)

        let sessionsJSON = """
        {
          "sessions": [
            {"name": "gpu-l4", "endpoint": "m-s-abc123", "status": "ready", "is_orphan": false},
            {"name": "orphan-1", "is_orphan": true}
          ]
        }
        """.data(using: .utf8)!
        let res = try JSONDecoder().decode(SessionsListResponse.self, from: sessionsJSON)
        XCTAssertEqual(res.sessions.count, 2)
        XCTAssertFalse(res.sessions[0].isOrphan)
        XCTAssertTrue(res.sessions[1].isOrphan)
    }

    func testDecodeJasnaOverviewCore() throws {
        let json = """
        {
          "session": "gpu-l4",
          "env": {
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
        XCTAssertEqual(ov.tasks[0].needsConfirm, true)
        XCTAssertTrue(ov.tmuxSessions.isEmpty)
    }

    func testDecodeTaskPoolSnapshot() throws {
        let json = """
        {
          "tasks": [
            {"id": "run1", "title": "demo_run.mp4", "state": "running", "assigned_node": "local::host", "assigned_node_name": "HostGPU", "assigned_gpu": "0", "progress": 64.0, "progress_text": "step 12/20", "duration_sec": 92, "spec": {"mode": "run", "model": "ltx-undistilled", "model_label": "LTX Undistilled"}, "stages": [{"key": "denoising", "label": "去噪", "status": "active", "progress": 64}], "updated_at": "2026-12-03T15:00:00Z"},
            {"id": "que1", "title": "demo_queue.mp4", "state": "pending", "queue_order": 1, "input_source": "url", "wait_reason": "等待空闲槽位", "spec": {"mode": "run", "model": "ltx-distilled"}, "dispatch": {"mode": "auto"}, "updated_at": "2026-12-03T15:00:00Z"}
          ],
          "summary": {"total": 2, "pending": 1, "paused": 0, "dispatching": 0, "running": 1, "succeeded": 0, "failed": 0, "cancelled": 0, "ready_nodes": 1, "total_nodes": 1, "free_slots": 1},
          "nodes": [
            {"node_key": "local::host", "name": "HostGPU", "provider": "local", "online": true, "overview_ready": true, "jasna_installed": true, "jasna_version": "v1.4.0", "activated": true, "disk_free_gb": 180.5, "gpu_count": 1, "gpus": [{"index": 0, "name": "RTX 4090", "util_percent": 80, "mem_used_mb": 12000, "mem_total_mb": 24576, "temp_c": 65, "power_w": 280}], "active_slots": 1, "auto_dispatch_limit": 2, "max_concurrent": 2, "free_slots": 1, "eligible_for_run": true, "eligible_for_trial": true},
            {"node_key": "ssh::gpu2", "name": "GPU2", "provider": "ssh", "online": true, "overview_ready": true, "jasna_installed": true, "activated": true, "dispatch_disabled": true, "eligible_for_run": false, "eligible_for_trial": false, "ineligible_reasons": ["节点已手动停用（停止接收新任务）"]}
          ],
          "updated_at": "2026-12-03T15:00:00Z"
        }
        """.data(using: .utf8)!
        let snap = try JSONDecoder().decode(TaskPoolSnapshot.self, from: json)
        XCTAssertEqual(snap.tasks.count, 2)
        XCTAssertEqual(snap.nodes.count, 2)
        XCTAssertEqual(snap.summary.readyNodes, 1)
        XCTAssertFalse(snap.nodes[0].dispatchDisabled)
        XCTAssertTrue(snap.nodes[1].dispatchDisabled)
    }

    func testDecodeAppConfigWithBackwardCompatDefaults() throws {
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
          "colab_runtime_hours_pro": 3.5,
          "colab_runtime_hours_pro_plus": 20.0,
          "colab_dispatch_min_remaining_minutes_pro": {"L4": 45},
          "colab_dispatch_min_remaining_minutes_pro_plus": {"G4": 240},
          "colab_auto_release_idle_devices_pro": {"L4": true},
          "colab_auto_release_idle_devices_pro_plus": {"G4": true},
          "auto_refresh_sec": 20,
          "language": "zh",
          "telegram": {
            "enabled": true,
            "notify_runtime_alert": false,
            "notify_jasna_done": true,
            "notify_task_progress": false,
            "task_progress_interval_sec": 30
          }
        }
        """.data(using: .utf8)!
        let fullCfg = try JSONDecoder().decode(AppConfig.self, from: fullJSON)
        XCTAssertEqual(fullCfg.runtimeAlertIntervalHours, 12)
        XCTAssertEqual(fullCfg.colabRuntimeHoursPro, 3.5, accuracy: 0.001)
        XCTAssertEqual(fullCfg.colabRuntimeHoursProPlus, 20.0, accuracy: 0.001)
        XCTAssertEqual(fullCfg.colabDispatchMinRemainingMinutesPro["L4"], 45)
        XCTAssertEqual(fullCfg.colabDispatchMinRemainingMinutesProPlus["G4"], 240)
        XCTAssertEqual(fullCfg.colabAutoReleaseIdleDevicesPro["L4"], true)
        XCTAssertEqual(fullCfg.colabAutoReleaseIdleDevicesProPlus["G4"], true)
        XCTAssertFalse(fullCfg.telegram.notifyRuntimeAlert)
        XCTAssertTrue(fullCfg.telegram.notifyJasnaDone)
        XCTAssertFalse(fullCfg.telegram.notifyTaskProgress)
        XCTAssertEqual(fullCfg.telegram.taskProgressIntervalSec, 30)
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
        XCTAssertEqual(compatCfg.colabRuntimeHoursPro, 4.0, accuracy: 0.001)
        XCTAssertEqual(compatCfg.colabRuntimeHoursProPlus, 24.0, accuracy: 0.001)
        XCTAssertTrue(compatCfg.colabDispatchMinRemainingMinutesPro.isEmpty)
        XCTAssertTrue(compatCfg.colabDispatchMinRemainingMinutesProPlus.isEmpty)
        XCTAssertTrue(compatCfg.colabAutoReleaseIdleDevicesPro.isEmpty)
        XCTAssertTrue(compatCfg.colabAutoReleaseIdleDevicesProPlus.isEmpty)
        XCTAssertTrue(compatCfg.telegram.notifyRuntimeAlert)
        XCTAssertTrue(compatCfg.telegram.notifyTaskProgress)
        XCTAssertEqual(compatCfg.telegram.taskProgressIntervalSec, 15)
        XCTAssertEqual(compatCfg.autoRefreshSec, 15)
    }

    func testDecodeAccountTierAndUsage() throws {
        let fullAccountJSON = """
        {
          "id": "default",
          "name": "主账号",
          "color": "amber",
          "enabled": true,
          "auth_type": "system_default",
          "is_default": true,
          "effective_auth_mode": "oauth2",
          "session_file_path": "/tmp/sessions.json",
          "credentials_set": true,
          "rclone_config_set": false,
          "effective_alert_low_balance": 50.0,
          "subscription_tier": "pro_plus",
          "subscription_tier_source": "public_api",
          "eligible_gpus": ["H100", "A100", "T4"],
          "ineligible_gpus": [],
          "eligible_tpus": ["V6E1", "V5E1"],
          "balance": 500.0,
          "usage_rate_hourly": 1.25,
          "active_assignments": 1,
          "low_balance_alert": false,
          "session_count": 1
        }
        """.data(using: .utf8)!
        let acc = try JSONDecoder().decode(AccountSummary.self, from: fullAccountJSON)
        XCTAssertEqual(acc.subscriptionTier, "pro_plus")
        XCTAssertEqual(acc.subscriptionTierSource, "public_api")
        XCTAssertEqual(acc.eligibleGpus ?? [], ["H100", "A100", "T4"])
        XCTAssertEqual(acc.eligibleTpus ?? [], ["V6E1", "V5E1"])

        let legacyAccountJSON = """
        {
          "id": "acc_legacy",
          "name": "旧账号"
        }
        """.data(using: .utf8)!
        let legacyAcc = try JSONDecoder().decode(AccountSummary.self, from: legacyAccountJSON)
        XCTAssertNil(legacyAcc.subscriptionTier)
        XCTAssertNil(legacyAcc.eligibleGpus)

        let usageJSON = """
        {
          "account_id": "default",
          "subscription_tier": "paid",
          "subscription_tier_source": "ccu_info",
          "eligible_gpus": ["H100", "G4", "A100", "L4", "T4"],
          "eligible_tpus": ["V6E1", "V5E1"],
          "balance": 2466.76,
          "usage_rate_hourly": 1.32,
          "active_assignments": 1,
          "low_balance_alert": false,
          "accounts": [
            {
              "account_id": "default",
              "account_name": "主账号",
              "subscription_tier": "paid",
              "subscription_tier_source": "ccu_info",
              "eligible_gpus": ["H100", "T4"],
              "balance": 2466.76,
              "usage_rate_hourly": 1.32,
              "active_assignments": 1,
              "low_balance_alert": false
            }
          ]
        }
        """.data(using: .utf8)!
        let usage = try JSONDecoder().decode(UsageInfo.self, from: usageJSON)
        XCTAssertEqual(usage.subscriptionTier, "paid")
        XCTAssertEqual(usage.subscriptionTierSource, "ccu_info")
        XCTAssertEqual(usage.accounts?.first?.eligibleGpus ?? [], ["H100", "T4"])
    }

    func testHardwareEligibilityRestrictions() throws {
        let decoder = JSONDecoder()
        let freeAcc = try decoder.decode(AccountSummary.self, from: """
        {
          "id": "acc_free",
          "name": "免费账号",
          "subscription_tier": "free",
          "subscription_tier_source": "ccu_info",
          "eligible_gpus": ["T4"],
          "ineligible_gpus": ["H100", "G4", "A100", "L4"],
          "ineligible_tpus": ["V5E1", "V6E1"]
        }
        """.data(using: .utf8)!)

        XCTAssertNil(HardwareEligibilitySummary.restrictionReason(for: HardwarePreset.preset(for: "CPU"), account: freeAcc))
        XCTAssertNil(HardwareEligibilitySummary.restrictionReason(for: HardwarePreset.preset(for: "T4"), account: freeAcc))
        XCTAssertNotNil(HardwareEligibilitySummary.restrictionReason(for: HardwarePreset.preset(for: "A100"), account: freeAcc))
        XCTAssertNotNil(HardwareEligibilitySummary.restrictionReason(for: HardwarePreset.preset(for: "V6E1"), account: freeAcc))
        XCTAssertNotNil(HardwareEligibilitySummary.highMemRestrictionReason(for: HardwarePreset.preset(for: "T4"), account: freeAcc))
        XCTAssertEqual(HardwareEligibilitySummary.preferredAllowedPreset(currentID: "H100", for: freeAcc).id, "T4")

        let partialPaidAcc = try decoder.decode(AccountSummary.self, from: """
        {
          "id": "acc_paid",
          "name": "付费账号",
          "subscription_tier": "pro",
          "subscription_tier_source": "public_api",
          "eligible_gpus": ["L4", "T4"],
          "ineligible_gpus": ["H100", "A100"]
        }
        """.data(using: .utf8)!)
        XCTAssertNil(HardwareEligibilitySummary.restrictionReason(for: HardwarePreset.preset(for: "L4"), account: partialPaidAcc))
        XCTAssertNotNil(HardwareEligibilitySummary.restrictionReason(for: HardwarePreset.preset(for: "H100"), account: partialPaidAcc))
        XCTAssertNil(HardwareEligibilitySummary.highMemRestrictionReason(for: HardwarePreset.preset(for: "T4"), account: partialPaidAcc))

        let unknownAcc = try decoder.decode(AccountSummary.self, from: """
        {"id": "acc_unknown", "name": "未探测账号"}
        """.data(using: .utf8)!)
        XCTAssertNil(HardwareEligibilitySummary.restrictionReason(for: HardwarePreset.preset(for: "H100"), account: unknownAcc))
        XCTAssertNil(HardwareEligibilitySummary.highMemRestrictionReason(for: HardwarePreset.preset(for: "T4"), account: unknownAcc))

        XCTAssertEqual(SubscriptionTierDisplay.resolve(tier: "pro_plus", source: "ccu_info")?.label, "Pro+ / Ultra")
        XCTAssertEqual(SubscriptionTierDisplay.resolve(tier: "pro", source: "ccu_info")?.label, "Pro / 付费")

        let inferredProAcc = try decoder.decode(AccountSummary.self, from: """
        {
          "id": "acc_ccu_pro",
          "name": "Pro付费",
          "subscription_tier": "pro",
          "subscription_tier_source": "ccu_info",
          "eligible_gpus": ["G4", "A100", "L4", "T4"],
          "ineligible_gpus": ["H100"]
        }
        """.data(using: .utf8)!)
        let h100Reason = HardwareEligibilitySummary.restrictionReason(for: HardwarePreset.preset(for: "H100"), account: inferredProAcc)
        XCTAssertNotNil(h100Reason)
        XCTAssertTrue(h100Reason?.contains("Pro / 付费") == true)
        XCTAssertNil(HardwareEligibilitySummary.restrictionReason(for: HardwarePreset.preset(for: "G4"), account: inferredProAcc))
    }

    func testHardwarePresetNVENCWarnings() {
        for id in ["A100", "H100"] {
            let preset = HardwarePreset.preset(for: id)
            XCTAssertEqual(preset.nvencBadge, "无 NVENC")
            XCTAssertNotNil(preset.nvencWarning)
        }
        for id in ["T4", "L4", "G4", "CPU", "V5E1", "V6E1"] {
            let preset = HardwarePreset.preset(for: id)
            XCTAssertNil(preset.nvencBadge)
            XCTAssertNil(preset.nvencWarning)
        }
    }

    func testSessionRuntimeStatsBySubscriptionTier() throws {
        let decoder = JSONDecoder()
        let proSession = try decoder.decode(SessionInfo.self, from: """
        {
          "key": "acc_pro::l4-pro",
          "name": "l4-pro",
          "endpoint": "gpu-l4-pro",
          "hardware": "L4",
          "accelerator": "L4",
          "shape": "Standard",
          "variant": "GPU",
          "status": "IDLE",
          "created_at": "2026-12-06T00:00:00Z",
          "account_subscription_tier": "pro",
          "max_runtime_hours": 4,
          "is_orphan": false,
          "connect_url": ""
        }
        """.data(using: .utf8)!)
        XCTAssertEqual(proSession.accountSubscriptionTier, "pro")
        XCTAssertEqual(proSession.maxRuntimeHours ?? 0, 4.0, accuracy: 0.001)
        XCTAssertEqual(proSession.effectiveMaxRuntimeHours, 4.0, accuracy: 0.001)

        let customProSession = try decoder.decode(SessionInfo.self, from: """
        {
          "key": "acc_pro::l4-pro-frac",
          "name": "l4-pro-frac",
          "endpoint": "gpu-l4-pro-frac",
          "hardware": "L4",
          "accelerator": "L4",
          "shape": "Standard",
          "variant": "GPU",
          "status": "IDLE",
          "created_at": "2026-12-06T00:00:00Z",
          "account_subscription_tier": "pro",
          "max_runtime_hours": 3.5,
          "is_orphan": false,
          "connect_url": ""
        }
        """.data(using: .utf8)!)
        XCTAssertEqual(customProSession.effectiveMaxRuntimeHours, 3.5, accuracy: 0.001)

        let proPlusSession = try decoder.decode(SessionInfo.self, from: """
        {
          "key": "l4-ultra",
          "name": "l4-ultra",
          "endpoint": "gpu-l4-ultra",
          "hardware": "L4",
          "accelerator": "L4",
          "shape": "Standard",
          "variant": "GPU",
          "status": "IDLE",
          "created_at": "2026-12-06T00:00:00Z",
          "account_subscription_tier": "pro_plus",
          "max_runtime_hours": 24,
          "is_orphan": false,
          "connect_url": ""
        }
        """.data(using: .utf8)!)
        XCTAssertEqual(proPlusSession.effectiveMaxRuntimeHours, 24.0, accuracy: 0.001)

        let now2h = DateFormatters.parseISO8601("2026-12-06T02:00:00Z")!
        let proStats = SessionRuntimeStats.compute(
            createdAt: proSession.createdAt,
            maxRuntimeHours: proSession.effectiveMaxRuntimeHours,
            now: now2h
        )
        XCTAssertEqual(proStats?.maxRuntimeHours ?? 0, 4.0, accuracy: 0.001)
        XCTAssertEqual(proStats?.remainingText, "2h 0m")
        XCTAssertEqual(proStats?.remainingCompactText, "2h")
        XCTAssertEqual(proStats?.level, .warning)

        let customWarnStats = SessionRuntimeStats.compute(
            createdAt: customProSession.createdAt,
            maxRuntimeHours: customProSession.effectiveMaxRuntimeHours,
            now: now2h
        )
        XCTAssertEqual(customWarnStats?.maxRuntimeHours ?? 0, 3.5, accuracy: 0.001)
        XCTAssertEqual(customWarnStats?.remainingText, "1h 30m")
        XCTAssertEqual(customWarnStats?.remainingCompactText, "1h")
        XCTAssertEqual(customWarnStats?.level, .warning)
        XCTAssertEqual(customWarnStats?.inFinalCountdown, false)

        let now3h10m = DateFormatters.parseISO8601("2026-12-06T03:10:00Z")!
        let customFinalStats = SessionRuntimeStats.compute(
            createdAt: customProSession.createdAt,
            maxRuntimeHours: customProSession.effectiveMaxRuntimeHours,
            now: now3h10m
        )
        XCTAssertEqual(customFinalStats?.remainingText, "20m")
        XCTAssertEqual(customFinalStats?.remainingCompactText, "20m")
        XCTAssertEqual(customFinalStats?.level, .critical)
        XCTAssertEqual(customFinalStats?.inFinalCountdown, true)

        let now6h = DateFormatters.parseISO8601("2026-12-06T06:00:00Z")!
        let proPlusStats = SessionRuntimeStats.compute(
            createdAt: proPlusSession.createdAt,
            maxRuntimeHours: proPlusSession.effectiveMaxRuntimeHours,
            now: now6h
        )
        XCTAssertEqual(proPlusStats?.maxRuntimeHours ?? 0, 24.0, accuracy: 0.001)
        XCTAssertEqual(proPlusStats?.remainingText, "18h 0m")
        XCTAssertEqual(proPlusStats?.remainingCompactText, "18h")
        XCTAssertEqual(proPlusStats?.level, .normal)
        XCTAssertEqual(SessionRuntimeStats.formatRuntimeHours(4.0), "4")
        XCTAssertEqual(SessionRuntimeStats.formatRuntimeHours(3.5), "3.5")
    }

    func testSessionInfoColabKernelStatusDecodingAndMismatch() throws {
        let decoder = JSONDecoder()
        let now = DateFormatters.parseISO8601("2026-12-06T14:51:19Z")!

        let mismatchSession = try decoder.decode(SessionInfo.self, from: """
        {
          "key": "gpu-568",
          "provider": "colab",
          "name": "gpu-568",
          "endpoint": "gpu-l4-s-abc",
          "hardware": "L4",
          "accelerator": "L4",
          "shape": "Standard",
          "variant": "GPU",
          "status": "BUSY",
          "running": "Jasna 任务",
          "colab_kernel_status": "IDLE",
          "colab_kernel_last_activity": "2026-12-06T14:39:19.265765Z",
          "colab_kernel_connections": 1,
          "colab_status_source": "runtime_api",
          "is_orphan": false,
          "connect_url": ""
        }
        """.data(using: .utf8)!)
        XCTAssertEqual(mismatchSession.colabKernelStatus, "IDLE")
        XCTAssertEqual(mismatchSession.colabKernelLastActivity, "2026-12-06T14:39:19.265765Z")
        XCTAssertEqual(mismatchSession.colabKernelConnections, 1)
        XCTAssertEqual(mismatchSession.colabStatusSource, "runtime_api")
        XCTAssertTrue(mismatchSession.isColabKernelIdleMismatch)

        let mismatchMeta = mismatchSession.colabKernelDisplayMeta(now: now)
        XCTAssertEqual(mismatchMeta?.tone, .mismatch)
        XCTAssertTrue(mismatchMeta?.isMismatch == true)
        XCTAssertTrue(mismatchMeta?.badgeText.contains("回收风险") == true)
        XCTAssertEqual(mismatchMeta?.idleText, "已空闲 12m")
        XCTAssertEqual(mismatchMeta?.connections, 1)

        let activeSession = try decoder.decode(SessionInfo.self, from: """
        {
          "key": "gpu-568",
          "provider": "colab",
          "name": "gpu-568",
          "endpoint": "gpu-l4-s-abc",
          "hardware": "L4",
          "accelerator": "L4",
          "shape": "Standard",
          "variant": "GPU",
          "status": "BUSY",
          "running": "Jasna 任务",
          "colab_kernel_status": "BUSY",
          "colab_kernel_connections": 2,
          "colab_status_source": "runtime_api",
          "is_orphan": false,
          "connect_url": ""
        }
        """.data(using: .utf8)!)
        XCTAssertFalse(activeSession.isColabKernelIdleMismatch)
        let activeMeta = activeSession.colabKernelDisplayMeta(now: now)
        XCTAssertEqual(activeMeta?.tone, .active)
        XCTAssertEqual(activeMeta?.compactText, "内核 BUSY")
        XCTAssertEqual(activeMeta?.badgeText, "Colab 内核: BUSY · 2 连接")

        let legacySession = try decoder.decode(SessionInfo.self, from: """
        {
          "key": "legacy",
          "name": "legacy",
          "endpoint": "gpu-t4",
          "hardware": "T4",
          "accelerator": "T4",
          "shape": "Standard",
          "variant": "GPU",
          "status": "IDLE",
          "is_orphan": false,
          "connect_url": ""
        }
        """.data(using: .utf8)!)
        XCTAssertNil(legacySession.colabKernelStatus)
        XCTAssertNil(legacySession.colabKernelDisplayMeta(now: now))
    }

    func testSessionColabConnectURLResolution() throws {
        let decoder = JSONDecoder()

        let explicit = try decoder.decode(SessionInfo.self, from: """
        {
          "key": "acc::gpu-t4",
          "provider": "colab",
          "name": "gpu-t4",
          "endpoint": "m-s-abc",
          "status": "IDLE",
          "is_orphan": false,
          "connect_url": "https://colab.research.google.com/notebooks/empty.ipynb?dbu=%2Ftun%2Fm%2Fm-s-abc#datalabBackendUrl=https://colab.research.google.com/tun/m/m-s-abc"
        }
        """.data(using: .utf8)!)
        XCTAssertEqual(
            explicit.colabConnectURL?.absoluteString,
            "https://colab.research.google.com/notebooks/empty.ipynb?dbu=%2Ftun%2Fm%2Fm-s-abc#datalabBackendUrl=https://colab.research.google.com/tun/m/m-s-abc"
        )

        let orphanFallback = try decoder.decode(SessionInfo.self, from: """
        {
          "key": "acc::orphan::m-s-xyz",
          "provider": "colab",
          "name": "?",
          "endpoint": "m-s-xyz",
          "status": "ACTIVE",
          "is_orphan": true,
          "connect_url": ""
        }
        """.data(using: .utf8)!)
        XCTAssertEqual(
            orphanFallback.colabConnectURL?.absoluteString,
            "https://colab.research.google.com/notebooks/empty.ipynb?dbu=%2Ftun%2Fm%2Fm-s-xyz#datalabBackendUrl=https://colab.research.google.com/tun/m/m-s-xyz"
        )

        let sshNode = try decoder.decode(SessionInfo.self, from: """
        {
          "key": "ssh::node1",
          "provider": "ssh",
          "name": "node1",
          "endpoint": "m-s-ignored",
          "status": "ONLINE",
          "is_orphan": false,
          "connect_url": "https://colab.research.google.com/ignored",
          "capabilities": { "supports_colab_url": false }
        }
        """.data(using: .utf8)!)
        XCTAssertNil(sshNode.colabConnectURL)

        let localNode = try decoder.decode(SessionInfo.self, from: """
        {
          "key": "local::host",
          "provider": "local",
          "name": "local-gpu",
          "endpoint": "",
          "status": "ONLINE",
          "is_orphan": false
        }
        """.data(using: .utf8)!)
        XCTAssertNil(localNode.colabConnectURL)
    }

    func testManagedTaskEffectiveUploadSuffixAndPathFormatter() throws {
        let decoder = JSONDecoder()
        let task = try decoder.decode(ManagedTask.self, from: """
        {
          "id": "mt_upload_fmt",
          "title": "wanz-834",
          "input_source": "url",
          "spec": {
            "mode": "run",
            "model": "ltx-undistilled",
            "auto_upload": true,
            "upload_mode": "drive_mount",
            "upload_suffix": ".bin"
          },
          "dispatch": { "mode": "auto" },
          "state": "running",
          "output_path": "/root/jasna-work/outputs/wanz-834-LTX-a943b7f7.mp4",
          "effective_upload_mode": "drive_mount",
          "effective_upload_dest": "/content/drive/MyDrive/Jasna/output",
          "effective_upload_suffix": "",
          "created_at": "2026-12-07T00:23:26Z",
          "updated_at": "2026-12-07T05:23:26Z"
        }
        """.data(using: .utf8)!)
        XCTAssertEqual(task.effectiveUploadSuffix, "")

        XCTAssertEqual(
            JasnaUploadPathFormatter.resolveTargetPath(
                destDir: "/content/drive/MyDrive/Jasna/output",
                outputPath: task.outputPath,
                uploadSuffix: task.effectiveUploadSuffix,
                inputSource: task.inputSource
            ),
            "/content/drive/MyDrive/Jasna/output/wanz-834-LTX-a943b7f7.mp4"
        )
        XCTAssertEqual(
            JasnaUploadPathFormatter.resolveTargetPath(
                destDir: "/root/jasna-archive/",
                outputPath: "/root/jasna-work/outputs/wanz-834-LTX-a943b7f7.mp4",
                uploadSuffix: ".zip",
                inputSource: "url"
            ),
            "/root/jasna-archive/wanz-834-LTX-a943b7f7.zip"
        )
        XCTAssertEqual(
            JasnaUploadPathFormatter.resolveTargetPath(
                destDir: "gdrive:",
                outputPath: "/root/jasna-work/outputs/wanz-834-LTX-a943b7f7.mp4",
                uploadSuffix: "bin",
                inputSource: "remote"
            ),
            "gdrive:wanz-834-LTX-a943b7f7.bin"
        )
        XCTAssertEqual(
            JasnaUploadPathFormatter.resolveTargetPath(
                destDir: "gdrive:Jasna/output",
                outputPath: "/root/jasna-work/outputs/wanz-834-LTX-a943b7f7.mp4",
                uploadSuffix: "",
                inputSource: "remote"
            ),
            "gdrive:Jasna/output/wanz-834-LTX-a943b7f7.mp4"
        )
        XCTAssertEqual(
            JasnaUploadPathFormatter.resolveTargetPath(
                destDir: "/content/drive/MyDrive/Jasna/output",
                outputPath: "/root/jasna-work/outputs/batch_out",
                outputDir: "/root/jasna-work/outputs/batch_out",
                uploadSuffix: ".zip",
                inputSource: "batch"
            ),
            "/content/drive/MyDrive/Jasna/output"
        )
    }

    func testDateFormattersCachingAndFormatting() {
        let fractional = DateFormatters.parseISO8601("2026-12-07T06:30:15.123Z")
        let basic = DateFormatters.parseISO8601("2026-12-07T06:30:15Z")
        XCTAssertNotNil(fractional)
        XCTAssertNotNil(basic)
        XCTAssertNil(DateFormatters.parseISO8601("   "))
        XCTAssertEqual(DateFormatters.formatRelative(nil), "-")
        XCTAssertEqual(DateFormatters.formatRelative("invalid-date"), "-")
        XCTAssertNotEqual(DateFormatters.formatRelative("2026-12-07T06:30:15Z"), "-")
        XCTAssertEqual(DateFormatters.formatBytes(nil), "-")
        XCTAssertNotEqual(DateFormatters.formatBytes(2048), "-")
        XCTAssertEqual(DateFormatters.formatYearMonthDayHourMinute("raw-text"), "raw-text")
        XCTAssertFalse(DateFormatters.formatYearMonthDayHourMinute("2026-12-07T06:30:15Z").isEmpty)
    }

    func testJasnaHelpersParsingAndCleaning() {
        let sub = JasnaHelpers.parseSubStage("子阶段 2/4 推理中 45%")
        XCTAssertEqual(sub.ratio, "2/4")
        XCTAssertEqual(sub.cleaned, "推理中 45%")

        let cleaned = JasnaHelpers.cleanProgressDetail(
            "[推理修复] 批量 1/3 · clip_01.mp4 (45%) | 12.5 it/s",
            currentItemName: "clip_01",
            hasFileIndicator: true
        )
        XCTAssertEqual(cleaned, "阶段 45% | 12.5 it/s")

        let cleanedWithExt = JasnaHelpers.cleanProgressDetail(
            "第 2/5 个 clip_02.mov | 编码中",
            currentItemName: "clip_02.mov",
            hasFileIndicator: true
        )
        XCTAssertEqual(cleanedWithExt, "编码中")

        let err = JasnaHelpers.cleanErrorMessage("=== [COLAB_STAGE:uploading] === [2026-12-07T06:00:00Z] 上传超时")
        XCTAssertEqual(err, "上传超时")

        let metrics = JasnaHelpers.parseTaskProgressMetrics("进度 12/20 | 1.85 step/s | 00:42<00:28 | run 03:10 left")
        XCTAssertEqual(metrics?.stepRatio, "12/20")
        XCTAssertEqual(metrics?.speedLabel, "1.85 step/s")
        XCTAssertEqual(metrics?.stageElapsedLabel, "42秒")
        XCTAssertEqual(metrics?.stageRemainingLabel, "28秒")
        XCTAssertEqual(metrics?.runRemainingLabel, "3分10秒")
        XCTAssertTrue(metrics?.isTqdmStyle == true)

        let eta = JasnaHelpers.parseTaskRemainingTime("45%| 12/20 [00:42<00:28, 1.85 step/s] | run 03:10 left", stage: "processing", model: "ltx-undistilled")
        XCTAssertEqual(eta?.isWholeRun, true)
        XCTAssertEqual(eta?.primaryLabel, "剩余 3分10秒")
    }

    func testJasnaKeyManagerModelsDecoding() throws {
        let decoder = JSONDecoder()

        let snapshot = try decoder.decode(JasnaKeysSnapshot.self, from: """
        {
          "keys": [
            {
              "id": "jkey_1a2b3c4d",
              "name": "主号 Key-1",
              "masked_code": "JSN-****-9911",
              "code_fingerprint": "abcdef1234",
              "enabled": true,
              "notes": "3-gpu cluster",
              "max_slots": 3,
              "active_processes": 2,
              "in_flight_slots": 1,
              "active_devices": 2,
              "free_process_slots": 0,
              "free_device_slots": 1,
              "status": "busy",
              "nodes": [
                {
                  "node_key": "ssh::gpu1",
                  "node_name": "GPU-1",
                  "online": true,
                  "active_processes": 2,
                  "in_flight_slots": 1,
                  "activated_at": "2026-12-09T05:00:00Z"
                }
              ],
              "created_at": "2026-12-09T04:00:00Z",
              "updated_at": "2026-12-09T05:00:00Z"
            }
          ],
          "summary": {
            "total_keys": 1,
            "enabled_keys": 1,
            "total_process_capacity": 3,
            "active_processes": 2,
            "free_process_slots": 1,
            "total_device_capacity": 3,
            "active_devices": 2,
            "free_device_slots": 1,
            "unactivated_online_nodes": 1
          },
          "updated_at": "2026-12-09T05:05:00Z"
        }
        """.data(using: .utf8)!)
        XCTAssertEqual(snapshot.keys.count, 1)
        XCTAssertEqual(snapshot.keys[0].id, "jkey_1a2b3c4d")
        XCTAssertEqual(snapshot.keys[0].activeProcesses, 2)
        XCTAssertEqual(snapshot.keys[0].nodes.first?.nodeKey, "ssh::gpu1")
        XCTAssertEqual(snapshot.summary.totalProcessCapacity, 3)
        XCTAssertEqual(snapshot.summary.unactivatedOnlineNodes, 1)

        let env = try decoder.decode(JasnaEnvStatus.self, from: """
        {
          "jasna_installed": true,
          "activated": true,
          "activated_key_ids": ["jkey_1a2b3c4d", "jkey_deadbeef"],
          "legacy_activated": true,
          "rclone_installed": true,
          "rclone_configured": true,
          "drive_mounted": false,
          "install_locked": false,
          "process_locked": false,
          "disk_free_gb": 120.5,
          "tmux_ready": true
        }
        """.data(using: .utf8)!)
        XCTAssertEqual(env.activatedKeyIds, ["jkey_1a2b3c4d", "jkey_deadbeef"])
        XCTAssertEqual(env.legacyActivated, true)

        let candidate = try decoder.decode(NodeScheduleCandidate.self, from: """
        {
          "node_key": "ssh::gpu2",
          "name": "GPU-2",
          "provider": "ssh",
          "activated": true,
          "activated_key_ids": ["jkey_1a2b3c4d"],
          "activated_key_names": ["主号 Key-1"],
          "legacy_activated": false,
          "key_blocked_reason": "该节点绑定的 Key 已达到全局 3 进程上限",
          "max_concurrent": 6
        }
        """.data(using: .utf8)!)
        XCTAssertEqual(candidate.activatedKeyNames, ["主号 Key-1"])
        XCTAssertEqual(candidate.keyBlockedReason, "该节点绑定的 Key 已达到全局 3 进程上限")
        XCTAssertEqual(candidate.maxConcurrent, 6)

        let zeroSlotKey = try decoder.decode(JasnaKeyStatus.self, from: """
        {
          "id": "jkey_zero",
          "name": "ExternalFull",
          "masked_code": "JSN-****-0000",
          "code_fingerprint": "deadbeef",
          "enabled": true,
          "max_slots": 0,
          "external_used_slots": 3,
          "active_processes": 0,
          "in_flight_slots": 0,
          "active_devices": 0,
          "free_process_slots": 0,
          "free_device_slots": 0,
          "status": "full",
          "nodes": [],
          "created_at": "2026-12-09T04:00:00Z",
          "updated_at": "2026-12-09T05:00:00Z"
        }
        """.data(using: .utf8)!)
        XCTAssertEqual(zeroSlotKey.maxSlots, 0)
        XCTAssertEqual(zeroSlotKey.externalUsedSlots, 3)
        XCTAssertEqual(zeroSlotKey.status, "full")
    }
}
