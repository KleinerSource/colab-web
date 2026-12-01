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

    private enum Keys {
        static let appearance = "pref_appearance_mode"
        static let terminalFontSize = "pref_terminal_font_size"
        static let hapticsEnabled = "pref_haptics_enabled"
        static let autoRefreshSec = "pref_auto_refresh_sec"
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
    }

    var appearanceMode: AppearanceMode {
        get { AppearanceMode(rawValue: appearanceRaw) ?? .system }
        set { appearanceRaw = newValue.rawValue }
    }

    var colorScheme: ColorScheme? {
        appearanceMode.colorScheme
    }
}
