import SwiftUI

enum AppearanceMode: String, CaseIterable, Identifiable {
    case system
    case light
    case dark

    var id: String { rawValue }

    var label: String {
        switch self {
        case .system: return "跟随系统"
        case .light: return "浅色"
        case .dark: return "深色"
        }
    }

    var colorScheme: ColorScheme? {
        switch self {
        case .system: return nil
        case .light: return .light
        case .dark: return .dark
        }
    }
}

final class AppPreferences: ObservableObject {
    private let defaults: UserDefaults

    @Published var appearanceRaw: String {
        didSet { defaults.set(appearanceRaw, forKey: Keys.appearance) }
    }
    @Published var terminalFontSize: Double {
        didSet { defaults.set(terminalFontSize, forKey: Keys.terminalFontSize) }
    }
    @Published var hapticsEnabled: Bool {
        didSet { defaults.set(hapticsEnabled, forKey: Keys.hapticsEnabled) }
    }
    @Published var autoRefreshSec: Int {
        didSet { defaults.set(autoRefreshSec, forKey: Keys.autoRefreshSec) }
    }
    @Published var autoCheckAppUpdate: Bool {
        didSet { defaults.set(autoCheckAppUpdate, forKey: Keys.autoCheckAppUpdate) }
    }
    @Published var ignoredUpdateTag: String {
        didSet { defaults.set(ignoredUpdateTag, forKey: Keys.ignoredUpdateTag) }
    }
    @Published var updateGitHubRepo: String {
        didSet { defaults.set(updateGitHubRepo, forKey: Keys.updateGitHubRepo) }
    }
    @Published var updateMirrorPrefix: String {
        didSet { defaults.set(updateMirrorPrefix, forKey: Keys.updateMirrorPrefix) }
    }
    @Published var lastUpdateCheckTimestamp: Double {
        didSet { defaults.set(lastUpdateCheckTimestamp, forKey: Keys.lastUpdateCheckTimestamp) }
    }
    @Published var setupWizardAutoDismissed: Bool {
        didSet { defaults.set(setupWizardAutoDismissed, forKey: Keys.setupWizardAutoDismissed) }
    }
    @Published var tabOrderRaw: [String] {
        didSet { defaults.set(tabOrderRaw, forKey: Keys.tabOrder) }
    }

    private enum Keys {
        static let appearance = "pref_appearance_mode"
        static let terminalFontSize = "pref_terminal_font_size"
        static let hapticsEnabled = "pref_haptics_enabled"
        static let autoRefreshSec = "pref_auto_refresh_sec"
        static let autoCheckAppUpdate = "pref_auto_check_app_update"
        static let ignoredUpdateTag = "pref_ignored_update_tag"
        static let updateGitHubRepo = "pref_update_github_repo"
        static let updateMirrorPrefix = "pref_update_mirror_prefix"
        static let lastUpdateCheckTimestamp = "pref_last_update_check_ts"
        static let setupWizardAutoDismissed = "pref_setup_wizard_auto_dismissed"
        static let tabOrder = "pref_tab_order"
    }

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        self.appearanceRaw = defaults.string(forKey: Keys.appearance) ?? AppearanceMode.system.rawValue
        let savedFont = defaults.double(forKey: Keys.terminalFontSize)
        self.terminalFontSize = savedFont >= 9 ? savedFont : 13.0
        if defaults.object(forKey: Keys.hapticsEnabled) == nil {
            self.hapticsEnabled = true
        } else {
            self.hapticsEnabled = defaults.bool(forKey: Keys.hapticsEnabled)
        }
        if defaults.object(forKey: Keys.autoRefreshSec) == nil {
            self.autoRefreshSec = 30
        } else {
            self.autoRefreshSec = defaults.integer(forKey: Keys.autoRefreshSec)
        }
        if defaults.object(forKey: Keys.autoCheckAppUpdate) == nil {
            self.autoCheckAppUpdate = true
        } else {
            self.autoCheckAppUpdate = defaults.bool(forKey: Keys.autoCheckAppUpdate)
        }
        self.ignoredUpdateTag = defaults.string(forKey: Keys.ignoredUpdateTag) ?? ""
        let savedRepo = defaults.string(forKey: Keys.updateGitHubRepo)?.trimmingCharacters(in: .whitespacesAndNewlines)
        self.updateGitHubRepo = (savedRepo?.isEmpty == false) ? savedRepo! : AppUpdateService.defaultRepo
        self.updateMirrorPrefix = defaults.string(forKey: Keys.updateMirrorPrefix) ?? ""
        self.lastUpdateCheckTimestamp = defaults.double(forKey: Keys.lastUpdateCheckTimestamp)
        self.setupWizardAutoDismissed = defaults.bool(forKey: Keys.setupWizardAutoDismissed)
        let savedTabOrder = defaults.stringArray(forKey: Keys.tabOrder) ?? []
        self.tabOrderRaw = AppTab.normalizedOrder(from: savedTabOrder).map(\.rawValue)
    }

    var appearanceMode: AppearanceMode {
        get { AppearanceMode(rawValue: appearanceRaw) ?? .system }
        set { appearanceRaw = newValue.rawValue }
    }

    var colorScheme: ColorScheme? {
        appearanceMode.colorScheme
    }

    var orderedTabs: [AppTab] {
        AppTab.normalizedOrder(from: tabOrderRaw)
    }

    func setOrderedTabs(_ tabs: [AppTab]) {
        tabOrderRaw = AppTab.normalizedOrder(from: tabs.map(\.rawValue)).map(\.rawValue)
    }

    func resetTabOrder() {
        tabOrderRaw = AppTab.sortableDefaults.map(\.rawValue)
    }
}
