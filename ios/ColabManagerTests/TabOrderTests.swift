import XCTest
@testable import ColabManager

final class TabOrderTests: XCTestCase {
    func testNormalizedOrderIncludesAllDefaultsAndDeduplicates() {
        let normalized = AppTab.normalizedOrder(from: [
            "files",
            "unknown_tab",
            "more",
            "settings",
            "files",
            "dashboard"
        ])

        XCTAssertEqual(normalized.count, AppTab.sortableDefaults.count)
        XCTAssertFalse(normalized.contains(.more))
        XCTAssertEqual(Array(normalized.prefix(3)), [.files, .settings, .dashboard])
        XCTAssertEqual(Set(normalized).count, AppTab.sortableDefaults.count)
    }

    func testNormalizedOrderDefaultsWhenEmpty() {
        let normalized = AppTab.normalizedOrder(from: [])
        XCTAssertEqual(normalized, AppTab.sortableDefaults)
    }

    func testMergedOrderPreservesHiddenColabTabs() {
        let existing: [AppTab] = [
            .dashboard, .devices, .jasna, .terminal,
            .files, .logs, .accounts, .workbench, .packages, .history, .servers, .settings
        ]
        // Simulate Colab disabled: user moves .files and .settings into top 4
        let visibleReordered: [AppTab] = [
            .files, .settings, .dashboard, .devices, .jasna, .terminal, .logs, .servers
        ]

        let merged = AppTab.mergedOrder(visibleOrder: visibleReordered, existingOrder: existing)
        XCTAssertEqual(merged.count, AppTab.sortableDefaults.count)
        XCTAssertEqual(Array(merged.prefix(4)), [.files, .settings, .dashboard, .devices])
        XCTAssertTrue(merged.contains(.accounts))
        XCTAssertTrue(merged.contains(.workbench))
        XCTAssertTrue(merged.contains(.packages))
        XCTAssertTrue(merged.contains(.history))
    }

    func testPreferencesPersistenceAndReset() {
        let suiteName = "com.kleinersource.colabmanager.tests.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suiteName)!
        defer {
            defaults.removePersistentDomain(forName: suiteName)
        }

        let prefs = AppPreferences(defaults: defaults)
        XCTAssertEqual(prefs.orderedTabs, AppTab.sortableDefaults)

        let custom: [AppTab] = [
            .files, .settings, .jasna, .terminal,
            .dashboard, .devices, .logs, .accounts, .workbench, .packages, .history, .servers
        ]
        prefs.setOrderedTabs(custom)
        XCTAssertEqual(Array(prefs.orderedTabs.prefix(4)), [.files, .settings, .jasna, .terminal])

        let reloaded = AppPreferences(defaults: defaults)
        XCTAssertEqual(Array(reloaded.orderedTabs.prefix(4)), [.files, .settings, .jasna, .terminal])

        reloaded.resetTabOrder()
        XCTAssertEqual(reloaded.orderedTabs, AppTab.sortableDefaults)

        let afterReset = AppPreferences(defaults: defaults)
        XCTAssertEqual(afterReset.orderedTabs, AppTab.sortableDefaults)
    }

    func testBottomBarAlwaysHasFourPinnedPlusMoreWhenColabToggled() {
        let customOrder: [AppTab] = [
            .files, .accounts, .settings, .workbench,
            .dashboard, .devices, .jasna, .terminal,
            .logs, .packages, .history, .servers
        ]

        let colabOnVisible = customOrder.filter { !$0.requiresColab || true }
        let colabOnPinned = Array(colabOnVisible.prefix(AppTab.pinnedBottomSlotCount))
        let colabOnMore = Array(colabOnVisible.dropFirst(AppTab.pinnedBottomSlotCount))
        XCTAssertEqual(colabOnPinned, [.files, .accounts, .settings, .workbench])
        XCTAssertEqual(colabOnPinned.count + 1, 5)
        XCTAssertEqual(colabOnMore.count, 8)
        XCTAssertTrue(Set(colabOnPinned).isDisjoint(with: Set(colabOnMore)))

        let colabOffVisible = customOrder.filter { !$0.requiresColab }
        let colabOffPinned = Array(colabOffVisible.prefix(AppTab.pinnedBottomSlotCount))
        let colabOffMore = Array(colabOffVisible.dropFirst(AppTab.pinnedBottomSlotCount))
        XCTAssertEqual(colabOffPinned, [.files, .settings, .dashboard, .devices])
        XCTAssertEqual(colabOffPinned.count + 1, 5)
        XCTAssertEqual(colabOffMore, [.jasna, .terminal, .logs, .servers])
        XCTAssertTrue(Set(colabOffPinned).isDisjoint(with: Set(colabOffMore)))
    }
}
