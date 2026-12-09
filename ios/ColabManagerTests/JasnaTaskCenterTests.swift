import XCTest
@testable import ColabManager

final class JasnaTaskCenterTests: XCTestCase {
    private func decodeJSON<T: Decodable>(_ type: T.Type, json: String) throws -> T {
        let data = Data(json.utf8)
        return try JSONDecoder().decode(T.self, from: data)
    }

    func testNodeSortingPrioritizesReadyAndDeployingOverOffline() throws {
        let nodes = try decodeJSON([NodeScheduleCandidate].self, json: """
        [
          {"node_key": "ssh::offline", "name": "OfflineBox", "provider": "ssh", "online": false, "overview_ready": false, "jasna_installed": false, "activated": false, "eligible_for_run": false, "free_slots": 0},
          {"node_key": "ssh::uninstalled", "name": "NoJasna", "provider": "ssh", "online": true, "overview_ready": true, "jasna_installed": false, "activated": false, "eligible_for_run": false, "free_slots": 1},
          {"node_key": "ssh::unactivated", "name": "Unact", "provider": "ssh", "online": true, "overview_ready": true, "jasna_installed": true, "activated": false, "eligible_for_run": false, "free_slots": 1},
          {"node_key": "ssh::deploying", "name": "Deploying", "provider": "ssh", "online": true, "overview_ready": true, "jasna_installed": false, "activated": false, "deploy_busy": true, "deploy_stage": "deploying", "eligible_for_run": false, "free_slots": 0},
          {"node_key": "local::host", "name": "LocalReady", "provider": "local", "online": true, "overview_ready": true, "jasna_installed": true, "activated": true, "eligible_for_run": true, "free_slots": 2}
        ]
        """)

        let sorted = TaskCenterHelpers.sortedNodes(nodes)
        XCTAssertEqual(
            sorted.map(\.nodeKey),
            ["local::host", "ssh::deploying", "ssh::unactivated", "ssh::uninstalled", "ssh::offline"]
        )
    }

    func testNodeSortingUsesProgressThenColabRemainingAndIgnoresScore() throws {
        let nodes = try decodeJSON([NodeScheduleCandidate].self, json: """
        [
          {"node_key": "ssh::slow", "name": "SSH-Slow", "provider": "ssh", "online": true, "overview_ready": true, "jasna_installed": true, "activated": true, "eligible_for_run": true, "running_task_count": 1, "active_slots": 1, "free_slots": 0, "score": 9999},
          {"node_key": "colab::mid_long", "name": "g4-mid-long", "provider": "colab", "online": true, "overview_ready": true, "jasna_installed": true, "activated": true, "eligible_for_run": true, "running_task_count": 1, "active_slots": 1, "free_slots": 0, "colab_remaining_hours": 6.5, "score": 200},
          {"node_key": "colab::mid_short", "name": "g4-mid-short", "provider": "colab", "online": true, "overview_ready": true, "jasna_installed": true, "activated": true, "eligible_for_run": true, "running_task_count": 1, "active_slots": 1, "free_slots": 0, "colab_remaining_hours": 1.2, "score": 10},
          {"node_key": "ssh::fast", "name": "SSH-Fast", "provider": "ssh", "online": true, "overview_ready": true, "jasna_installed": true, "activated": true, "eligible_for_run": true, "running_task_count": 1, "active_slots": 1, "free_slots": 0, "score": 5},
          {"node_key": "ssh::idle", "name": "SSH-Idle", "provider": "ssh", "online": true, "overview_ready": true, "jasna_installed": true, "activated": true, "eligible_for_run": true, "free_slots": 2, "score": 5000},
          {"node_key": "colab::idle_long", "name": "l4-long", "provider": "colab", "online": true, "overview_ready": true, "jasna_installed": true, "activated": true, "eligible_for_run": true, "free_slots": 1, "colab_remaining_hours": 7.5, "score": 300},
          {"node_key": "colab::idle_short", "name": "l4-short", "provider": "colab", "online": true, "overview_ready": true, "jasna_installed": true, "activated": true, "eligible_for_run": true, "free_slots": 1, "colab_remaining_hours": 0.4, "score": 1},
          {"node_key": "ssh::probing", "name": "SSH-Probing", "provider": "ssh", "online": true, "overview_ready": false, "jasna_installed": false},
          {"node_key": "colab::deploy_20", "name": "g4-dep-20", "provider": "colab", "online": true, "overview_ready": true, "jasna_installed": false, "deploy_busy": true, "deploy_stage": "deploying", "deploy_progress": 20, "colab_remaining_hours": 1.0},
          {"node_key": "colab::deploy_80", "name": "g4-dep-80", "provider": "colab", "online": true, "overview_ready": true, "jasna_installed": false, "deploy_busy": true, "deploy_stage": "deploying", "deploy_progress": 80, "colab_remaining_hours": 4.0}
        ]
        """)
        let tasks = try decodeJSON([ManagedTask].self, json: """
        [
          {"id": "t_fast", "title": "fast", "state": "running", "stage": "processing", "progress": 82.0, "assigned_node": "ssh::fast", "spec": {"model": "ltx-undistilled"}, "updated_at": "2026-12-09T09:00:00Z"},
          {"id": "t_mid_short", "title": "mid_short", "state": "running", "stage": "processing", "progress": 45.2, "assigned_node": "colab::mid_short", "spec": {"model": "ltx-undistilled"}, "updated_at": "2026-12-09T09:00:00Z"},
          {"id": "t_mid_long", "title": "mid_long", "state": "running", "stage": "processing", "progress": 45.4, "assigned_node": "colab::mid_long", "spec": {"model": "ltx-undistilled"}, "updated_at": "2026-12-09T09:00:00Z"},
          {"id": "t_slow", "title": "slow", "state": "running", "stage": "processing", "progress": 10.0, "assigned_node": "ssh::slow", "spec": {"model": "ltx-undistilled"}, "updated_at": "2026-12-09T09:00:00Z"},
          {"id": "t_upload", "title": "upload", "state": "running", "stage": "uploading", "progress": 99.0, "assigned_node": "ssh::slow", "spec": {"model": "ltx-undistilled"}, "updated_at": "2026-12-09T09:00:00Z"}
        ]
        """)

        let sorted = TaskCenterHelpers.sortedNodes(nodes, runningTasks: tasks)
        XCTAssertEqual(
            sorted.map(\.nodeKey),
            [
                "ssh::fast",
                "colab::mid_short",
                "colab::mid_long",
                "ssh::slow",
                "colab::idle_short",
                "colab::idle_long",
                "ssh::idle",
                "colab::deploy_80",
                "colab::deploy_20",
                "ssh::probing"
            ]
        )
    }

    func testHistoryFilteringByStateNodeAndQuery() throws {
        let tasks = try decodeJSON([ManagedTask].self, json: """
        [
          {"id": "t1", "title": "ep01_restore", "state": "succeeded", "assigned_node": "local::host", "assigned_node_name": "HostGPU", "spec": {"model": "ltx-undistilled"}, "finished_at": "2026-12-03T12:00:00Z", "updated_at": "2026-12-03T12:00:00Z"},
          {"id": "t2", "title": "ep02_test", "state": "failed", "assigned_node": "ssh::n1", "assigned_node_name": "NodeA", "spec": {"model": "ltx-distilled"}, "finished_at": "2026-12-03T13:00:00Z", "updated_at": "2026-12-03T13:00:00Z"},
          {"id": "t3", "title": "ep03_active", "state": "running", "assigned_node": "ssh::n1", "assigned_node_name": "NodeA", "spec": {"model": "ltx-undistilled"}, "updated_at": "2026-12-03T14:00:00Z"},
          {"id": "t4", "title": "ep04_drop", "state": "cancelled", "assigned_node": "ssh::n1", "assigned_node_name": "NodeA", "spec": {"model": "ltx-undistilled"}, "finished_at": "2026-12-03T11:00:00Z", "updated_at": "2026-12-03T11:00:00Z"}
        ]
        """)

        XCTAssertEqual(TaskCenterHelpers.filterHistoryTasks(tasks, stateFilter: .all, nodeFilter: "all", query: "").map(\.id), ["t2", "t1", "t4"])
        XCTAssertEqual(TaskCenterHelpers.filterHistoryTasks(tasks, stateFilter: .failed, nodeFilter: "all", query: "").map(\.id), ["t2"])
        XCTAssertEqual(TaskCenterHelpers.filterHistoryTasks(tasks, stateFilter: .all, nodeFilter: "ssh::n1", query: "").map(\.id), ["t2", "t4"])
        XCTAssertEqual(TaskCenterHelpers.filterHistoryTasks(tasks, stateFilter: .all, nodeFilter: "all", query: "ep01").map(\.id), ["t1"])
    }

    func testNodeScheduleCandidateMultiDiskDecodingAndFallback() throws {
        let multiDiskNode = try decodeJSON(NodeScheduleCandidate.self, json: """
        {
          "node_key": "ssh::pro6000",
          "name": "Pro 6000",
          "provider": "ssh",
          "online": true,
          "overview_ready": true,
          "jasna_installed": false,
          "activated": false,
          "disk_used_gb": 120.0,
          "disk_total_gb": 2000.0,
          "disk_free_gb": 1880.0,
          "disks": [
            {"mount_point": "/mnt/nvme2", "device": "/dev/nvme2n1", "fs_type": "xfs", "used_gb": 120.0, "total_gb": 2000.0, "free_gb": 1880.0, "is_primary": true},
            {"mount_point": "/", "device": "/dev/nvme0n1p2", "fs_type": "ext4", "used_gb": 38.2, "total_gb": 1000.0, "free_gb": 961.8}
          ]
        }
        """)
        XCTAssertTrue(multiDiskNode.hasMultiDisk)
        XCTAssertEqual(multiDiskNode.effectiveDiskFreeGB, 2841.8, accuracy: 0.01)
        XCTAssertEqual(multiDiskNode.effectiveDiskTotalGB, 3000.0, accuracy: 0.01)
        XCTAssertEqual(multiDiskNode.compactDiskTotalText, "2.9T")
        XCTAssertEqual(multiDiskNode.compactDiskSummaryText, "2.9T")
        XCTAssertEqual(multiDiskNode.resolvedStorageDisk?.displayTarget, "/mnt/nvme2")
        XCTAssertEqual(multiDiskNode.resolvedStorageDisk?.compactValueText, "120G/2.0T (剩1.8T)")
        XCTAssertFalse(multiDiskNode.isDiskLow)

        let legacySingleDiskNode = try decodeJSON(NodeScheduleCandidate.self, json: """
        {
          "node_key": "colab::t4",
          "name": "T4",
          "provider": "colab",
          "online": true,
          "overview_ready": true,
          "jasna_installed": true,
          "activated": true,
          "auto_upload": false,
          "upload_mode": "none",
          "disk_free_gb": 8.5
        }
        """)
        XCTAssertFalse(legacySingleDiskNode.hasMultiDisk)
        XCTAssertTrue(legacySingleDiskNode.isUploadDisabled)
        XCTAssertEqual(legacySingleDiskNode.effectiveDiskFreeGB, 8.5, accuracy: 0.01)
        XCTAssertEqual(legacySingleDiskNode.compactDiskSummaryText, "9G")
        XCTAssertEqual(legacySingleDiskNode.resolvedStorageDisk?.compactValueText, "剩9G")
        XCTAssertTrue(legacySingleDiskNode.isDiskLow)
    }

    func testNodeReadinessBadgeStates() throws {
        let nodes = try decodeJSON([NodeScheduleCandidate].self, json: """
        [
          {"node_key": "colab::busy", "name": "gpu-568", "provider": "colab", "online": true, "overview_ready": true, "jasna_installed": true, "activated": true, "eligible_for_run": true, "active_slots": 1, "free_slots": 0, "colab_device_type": "L4", "colab_remaining_hours": 7.93, "colab_dispatch_min_hours": 10.0, "colab_dispatch_blocked": false},
          {"node_key": "colab::paused", "name": "gpu-569", "provider": "colab", "online": true, "overview_ready": true, "jasna_installed": true, "activated": true, "eligible_for_run": false, "free_slots": 0, "colab_device_type": "L4", "colab_remaining_hours": 7.93, "colab_dispatch_min_hours": 10.0, "colab_dispatch_blocked": true, "colab_dispatch_block_reason": "L4 剩余时间不足（剩 7小时55分 < 派发下限 10h），暂停派发新任务"},
          {"node_key": "colab::cooldown", "name": "gpu-570", "provider": "colab", "online": true, "overview_ready": true, "jasna_installed": true, "activated": true, "eligible_for_run": false, "free_slots": 0, "license_cooldown_until": "2026-12-07T15:00:00Z"},
          {"node_key": "colab::unact", "name": "gpu-571", "provider": "colab", "online": true, "overview_ready": true, "jasna_installed": true, "activated": false, "eligible_for_run": false, "free_slots": 0},
          {"node_key": "colab::undeploy", "name": "gpu-572", "provider": "colab", "online": true, "overview_ready": true, "jasna_installed": false, "activated": false, "eligible_for_run": false, "free_slots": 0},
          {"node_key": "colab::ready", "name": "gpu-573", "provider": "colab", "online": true, "overview_ready": true, "jasna_installed": true, "activated": true, "eligible_for_run": true, "free_slots": 1}
        ]
        """)

        XCTAssertEqual(nodes.map { TaskCenterHelpers.readinessBadge($0).label }, [
            "满负荷",
            "暂停",
            "未就绪",
            "未激活",
            "未部署",
            "已就绪",
        ])
        XCTAssertTrue(nodes[1].colabDispatchBlocked)
        XCTAssertEqual(nodes[1].colabDeviceType, "L4")
        XCTAssertEqual(nodes[1].colabDispatchMinHours ?? 0, 10.0, accuracy: 0.01)
        XCTAssertEqual(nodes[2].licenseCooldownUntil, "2026-12-07T15:00:00Z")
    }

    func testTaskPoolSnapshotHasSameContentIgnoresUpdatedAt() throws {
        let jsonA = """
        {
          "tasks": [
            {"id": "t1", "title": "clip_01", "state": "running", "progress": 50.0, "spec": {"mode": "run", "model": "ltx"}, "updated_at": "2026-12-07T06:00:00Z"}
          ],
          "summary": {"total": 1, "pending": 0, "paused": 0, "dispatching": 0, "running": 1, "succeeded": 0, "failed": 0, "cancelled": 0, "ready_nodes": 1, "total_nodes": 1, "free_slots": 0},
          "nodes": [],
          "updated_at": "2026-12-07T06:00:01Z"
        }
        """
        let jsonB = """
        {
          "tasks": [
            {"id": "t1", "title": "clip_01", "state": "running", "progress": 50.0, "spec": {"mode": "run", "model": "ltx"}, "updated_at": "2026-12-07T06:00:00Z"}
          ],
          "summary": {"total": 1, "pending": 0, "paused": 0, "dispatching": 0, "running": 1, "succeeded": 0, "failed": 0, "cancelled": 0, "ready_nodes": 1, "total_nodes": 1, "free_slots": 0},
          "nodes": [],
          "updated_at": "2026-12-07T06:00:05Z"
        }
        """
        let jsonC = """
        {
          "tasks": [
            {"id": "t1", "title": "clip_01", "state": "running", "progress": 60.0, "spec": {"mode": "run", "model": "ltx"}, "updated_at": "2026-12-07T06:00:00Z"}
          ],
          "summary": {"total": 1, "pending": 0, "paused": 0, "dispatching": 0, "running": 1, "succeeded": 0, "failed": 0, "cancelled": 0, "ready_nodes": 1, "total_nodes": 1, "free_slots": 0},
          "nodes": [],
          "updated_at": "2026-12-07T06:00:05Z"
        }
        """

        let snapA = try decodeJSON(TaskPoolSnapshot.self, json: jsonA)
        let snapB = try decodeJSON(TaskPoolSnapshot.self, json: jsonB)
        let snapC = try decodeJSON(TaskPoolSnapshot.self, json: jsonC)

        XCTAssertNotEqual(snapA, snapB)
        XCTAssertTrue(snapA.hasSameContent(as: snapB))
        XCTAssertFalse(snapA.hasSameContent(as: snapC))
    }

    func testSortedRunningTasksPlacesNewlyDispatchedLast() throws {
        let tasks = try decodeJSON([ManagedTask].self, json: """
        [
          {"id": "mt_new", "title": "new.mp4", "state": "dispatching", "assigned_node": "gpu-568", "created_at": "2026-12-07T06:00:00Z", "dispatched_at": "2026-12-07T07:02:00Z", "updated_at": "2026-12-07T07:02:00Z"},
          {"id": "mt_ext", "title": "ext.mp4", "state": "running", "assigned_node": "gpu-198", "created_at": "2026-12-07T06:50:00Z", "dispatched_at": "", "started_at": "2026-12-07T06:55:00Z", "updated_at": "2026-12-07T07:01:00Z"},
          {"id": "mt_old", "title": "old.mp4", "state": "running", "assigned_node": "gpu-693", "created_at": "2026-12-07T02:00:00Z", "dispatched_at": "2026-12-07T02:01:00Z", "started_at": "2026-12-07T02:01:10Z", "updated_at": "2026-12-07T07:00:00Z"}
        ]
        """)

        let sorted = TaskCenterHelpers.sortedRunningTasks(tasks)
        XCTAssertEqual(sorted.map(\.id), ["mt_old", "mt_ext", "mt_new"])
    }

    func testAdvancedParamAdvisorValidationAndTips() {
        XCTAssertNil(JasnaAdvancedParamAdvisor.validateEncoderSettings(""))
        XCTAssertNil(JasnaAdvancedParamAdvisor.validateEncoderSettings("preset=p6,rc-lookahead=32"))
        XCTAssertNotNil(JasnaAdvancedParamAdvisor.validateEncoderSettings("preset=p6 rc-lookahead=32"))
        XCTAssertNotNil(JasnaAdvancedParamAdvisor.validateEncoderSettings("preset=p6;rm"))

        let riskyParams = JasnaAdvancedParamValues(
            codec: "av1",
            cq: 24,
            ltxOverlap: 41,
            ltxVaeEncoder: "max",
            ltxVaeDecoder: "auto",
            ltxFast: true,
            ltxLargeCanvas: true,
            upscale: "rtx-super-res",
            upscaleHeight: 1440,
            encoderSettings: "preset=p5"
        )
        let tipIds = JasnaAdvancedParamAdvisor.companionTips(model: "ltx-undistilled", params: riskyParams).map(\.id)
        XCTAssertTrue(tipIds.contains("ltx_fast"))
        XCTAssertTrue(tipIds.contains("ltx_large_canvas"))
        XCTAssertTrue(tipIds.contains("vae_max"))
        XCTAssertTrue(tipIds.contains("high_overlap"))
        XCTAssertTrue(tipIds.contains("codec_av1"))
        XCTAssertTrue(tipIds.contains("rtx_super_res"))

        let basicParams = JasnaAdvancedParamValues(
            codec: "hevc",
            cq: 18,
            ltxOverlap: 17,
            ltxVaeEncoder: "auto",
            ltxVaeDecoder: "auto",
            ltxFast: true,
            ltxLargeCanvas: false,
            upscale: "realplksr",
            upscaleHeight: 2160,
            encoderSettings: ""
        )
        let basicTipIds = JasnaAdvancedParamAdvisor.companionTips(model: "basicvsrpp", params: basicParams).map(\.id)
        XCTAssertTrue(basicTipIds.contains("non_ltx"))
        XCTAssertFalse(basicTipIds.contains("ltx_fast"))
        XCTAssertTrue(basicTipIds.contains("realplksr_4k"))

        let summary = JasnaAdvancedParamAdvisor.compactSummary(model: "basicvsrpp", params: basicParams)
        XCTAssertEqual(summary, "HEVC CQ18 · realplksr 2160p")
    }
}
