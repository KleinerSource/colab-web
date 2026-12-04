import SwiftUI
import UIKit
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

        let batchSorted = TaskCenterHelpers.sortedNodesForBatchDeploy(nodes)
        XCTAssertEqual(
            batchSorted.map(\.nodeKey),
            ["ssh::uninstalled", "ssh::deploying", "ssh::unactivated", "local::host", "ssh::offline"]
        )
    }

    func testGPUSummaryAndDurationFormatting() throws {
        let dualSame = try decodeJSON([JasnaGPUStatus].self, json: """
        [
          {"index": 0, "name": "RTX 4090", "util_percent": 10, "mem_used_mb": 100, "mem_total_mb": 24576, "temp_c": 40, "power_w": 50},
          {"index": 1, "name": "RTX 4090", "util_percent": 0, "mem_used_mb": 0, "mem_total_mb": 24576, "temp_c": 35, "power_w": 30}
        ]
        """)
        XCTAssertEqual(TaskCenterHelpers.gpuSummary(dualSame, fallbackCount: 2), "2x RTX 4090")

        let mixed = try decodeJSON([JasnaGPUStatus].self, json: """
        [
          {"index": 0, "name": "H100", "util_percent": 50, "mem_used_mb": 1000, "mem_total_mb": 81920, "temp_c": 55, "power_w": 200},
          {"index": 1, "name": "L4", "util_percent": 0, "mem_used_mb": 0, "mem_total_mb": 24576, "temp_c": 38, "power_w": 25}
        ]
        """)
        XCTAssertEqual(TaskCenterHelpers.gpuSummary(mixed, fallbackCount: 2), "H100 + 1 张")
        XCTAssertEqual(TaskCenterHelpers.gpuSummary([], fallbackCount: 0), "待探测 GPU")

        XCTAssertEqual(TaskCenterHelpers.formatDuration(45), "45s")
        XCTAssertEqual(TaskCenterHelpers.formatDuration(125), "2m 05s")
        XCTAssertEqual(TaskCenterHelpers.formatDuration(3665), "1h 01m")

        XCTAssertNil(TaskCenterHelpers.gpuAggregateMetrics([]))
        let metrics = try XCTUnwrap(TaskCenterHelpers.gpuAggregateMetrics(dualSame))
        XCTAssertEqual(metrics.utilPercent, 5.0, accuracy: 0.01)
        XCTAssertEqual(metrics.memUsedGB, 100.0 / 1024.0, accuracy: 0.001)
        XCTAssertEqual(metrics.memTotalGB, 48.0, accuracy: 0.01)
        XCTAssertGreaterThan(metrics.memRatio, 0)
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

        let allTerminal = TaskCenterHelpers.filterHistoryTasks(tasks, stateFilter: .all, nodeFilter: "all", query: "")
        XCTAssertEqual(allTerminal.map(\.id), ["t2", "t1", "t4"])

        let failedOnly = TaskCenterHelpers.filterHistoryTasks(tasks, stateFilter: .failed, nodeFilter: "all", query: "")
        XCTAssertEqual(failedOnly.map(\.id), ["t2"])

        let nodeN1 = TaskCenterHelpers.filterHistoryTasks(tasks, stateFilter: .all, nodeFilter: "ssh::n1", query: "")
        XCTAssertEqual(nodeN1.map(\.id), ["t2", "t4"])

        let searchMatch = TaskCenterHelpers.filterHistoryTasks(tasks, stateFilter: .all, nodeFilter: "all", query: "ep01")
        XCTAssertEqual(searchMatch.map(\.id), ["t1"])
    }

    @MainActor
    func testTaskCenterEnvCardAndConfigSheetRenderInLightAndDarkWithoutOverflow() throws {
        let store = AppStore()

        let emptyHost = UIHostingController(
            rootView: JasnaTaskCenterView(
                onOpenPublish: {},
                onOpenBatchDeploy: {},
                onSelectNodeManage: { _ in },
                onSelectTask: { _ in },
                onOpenLogs: { _ in },
                onEditTask: { _ in },
                onCloneTask: { _ in }
            ).environmentObject(store)
        )
        for style: UIUserInterfaceStyle in [.light, .dark] {
            emptyHost.overrideUserInterfaceStyle = style
            emptyHost.view.frame = CGRect(x: 0, y: 0, width: 375, height: 812)
            emptyHost.view.setNeedsLayout()
            emptyHost.view.layoutIfNeeded()
        }

        let snap = try decodeJSON(TaskPoolSnapshot.self, json: """
        {
          "tasks": [
            {"id": "run1", "title": "demo_run.mp4", "state": "running", "assigned_node": "local::host", "assigned_node_name": "HostGPU", "assigned_gpu": "0", "progress": 64.0, "progress_text": "step 12/20", "duration_sec": 92, "spec": {"mode": "run", "model": "ltx-undistilled", "model_label": "LTX Undistilled"}, "stages": [{"key": "denoising", "label": "去噪", "status": "active", "progress": 64}], "updated_at": "2026-12-03T15:00:00Z"},
            {"id": "que1", "title": "demo_queue.mp4", "state": "pending", "queue_order": 1, "input_source": "url", "wait_reason": "等待空闲槽位", "spec": {"mode": "run", "model": "ltx-distilled"}, "dispatch": {"mode": "auto"}, "updated_at": "2026-12-03T15:00:00Z"},
            {"id": "his1", "title": "demo_done.mp4", "state": "succeeded", "assigned_node": "local::host", "assigned_node_name": "HostGPU", "output_path": "/data/out/demo_done.mp4", "duration_sec": 180, "spec": {"mode": "run", "model": "ltx-undistilled", "output_format": "mp4"}, "finished_at": "2026-12-03T14:50:00Z", "updated_at": "2026-12-03T14:50:00Z"}
          ],
          "summary": {"total": 3, "pending": 1, "paused": 0, "dispatching": 0, "running": 1, "succeeded": 1, "failed": 0, "cancelled": 0, "ready_nodes": 1, "total_nodes": 1, "free_slots": 1},
          "nodes": [
            {"node_key": "local::host", "name": "HostGPU", "provider": "local", "online": true, "overview_ready": true, "jasna_installed": true, "jasna_version": "v1.4.0", "activated": true, "disk_free_gb": 180.5, "gpu_count": 1, "gpus": [{"index": 0, "name": "RTX 4090", "util_percent": 80, "mem_used_mb": 12000, "mem_total_mb": 24576, "temp_c": 65, "power_w": 280}], "active_slots": 1, "auto_dispatch_limit": 2, "max_concurrent": 2, "free_slots": 1, "eligible_for_run": true, "eligible_for_trial": true}
          ],
          "updated_at": "2026-12-03T15:00:00Z"
        }
        """)
        store.taskPool = snap

        let popHost = UIHostingController(
            rootView: JasnaTaskCenterView(
                onOpenPublish: {},
                onOpenBatchDeploy: {},
                onSelectNodeManage: { _ in },
                onSelectTask: { _ in },
                onOpenLogs: { _ in },
                onEditTask: { _ in },
                onCloneTask: { _ in }
            ).environmentObject(store)
        )
        popHost.view.frame = CGRect(x: 0, y: 0, width: 375, height: 812)
        popHost.view.setNeedsLayout()
        popHost.view.layoutIfNeeded()

        let cfgHost = UIHostingController(
            rootView: JasnaConfigSheet(cfgMeta: .constant(nil), session: "local::host")
                .environmentObject(store)
        )
        cfgHost.view.frame = CGRect(x: 0, y: 0, width: 375, height: 812)
        cfgHost.view.setNeedsLayout()
        cfgHost.view.layoutIfNeeded()

        let envOverview = try decodeJSON(JasnaOverview.self, json: """
        {
          "session": "local::host",
          "gpus": [
            {"index": 0, "name": "RTX 4090", "util_percent": 75, "mem_used_mb": 12288, "mem_total_mb": 24576, "temp_c": 65, "power_w": 280},
            {"index": 1, "name": "RTX 4090", "util_percent": 25, "mem_used_mb": 4096, "mem_total_mb": 24576, "temp_c": 52, "power_w": 110}
          ],
          "env": {
            "scripts_ready": true,
            "worker_ready": true,
            "worker_version": "2.3.0",
            "jasna_installed": false,
            "activated": false,
            "rclone_installed": true,
            "rclone_configured": true,
            "drive_mounted": false,
            "install_locked": false,
            "process_locked": false,
            "disk_free_gb": 120.0,
            "tmux_ready": true
          },
          "tasks": [],
          "tmux_sessions": [],
          "ssh_tunnel_active": false,
          "ssh_channels": 0,
          "license_set": false,
          "rclone_set": true,
          "collected_at": "2026-12-03T15:00:00Z"
        }
        """)
        let envHost = UIHostingController(
            rootView: JasnaEnvCardView(
                overview: envOverview,
                activeTaskCount: 0,
                waitingTaskCount: 0,
                maxConcurrent: 2,
                deploying: false,
                onDeploy: {},
                onUpdate: {},
                onActivate: {},
                onOpenDeployLogs: { _ in },
                onConfirmDeploy: { _ in },
                onPreflight: {}
            )
        )
        envHost.view.frame = CGRect(x: 0, y: 0, width: 375, height: 600)
        envHost.view.setNeedsLayout()
        envHost.view.layoutIfNeeded()

        let batchHost = UIHostingController(
            rootView: JasnaBatchDeploySheet(cfgMeta: .constant(nil))
                .environmentObject(store)
        )
        for style: UIUserInterfaceStyle in [.light, .dark] {
            batchHost.overrideUserInterfaceStyle = style
            batchHost.view.frame = CGRect(x: 0, y: 0, width: 375, height: 812)
            batchHost.view.setNeedsLayout()
            batchHost.view.layoutIfNeeded()
        }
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
        XCTAssertEqual(multiDiskNode.compactDiskSummaryText, "剩 2.8T (2盘)")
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
          "disk_free_gb": 8.5
        }
        """)
        XCTAssertFalse(legacySingleDiskNode.hasMultiDisk)
        XCTAssertEqual(legacySingleDiskNode.effectiveDiskFreeGB, 8.5, accuracy: 0.01)
        XCTAssertEqual(legacySingleDiskNode.effectiveDiskTotalGB, 0.0, accuracy: 0.01)
        XCTAssertEqual(legacySingleDiskNode.compactDiskSummaryText, "剩 9G")
        XCTAssertTrue(legacySingleDiskNode.isDiskLow)
    }
}
