import Foundation

struct ServerProfile: Identifiable, Codable, Equatable, Hashable {
    let id: UUID
    var name: String
    var baseURL: String
    var lastConnectedAt: Date?

    init(id: UUID = UUID(), name: String, baseURL: String, lastConnectedAt: Date? = nil) {
        self.id = id
        self.name = name
        self.baseURL = Self.normalizeBaseURL(baseURL)
        self.lastConnectedAt = lastConnectedAt
    }

    static func normalizeBaseURL(_ raw: String) -> String {
        var trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty && !trimmed.lowercased().hasPrefix("http://") && !trimmed.lowercased().hasPrefix("https://") {
            trimmed = "http://" + trimmed
        }
        while trimmed.hasSuffix("/") {
            trimmed.removeLast()
        }
        return trimmed
    }

    var hostDisplay: String {
        guard let url = URL(string: baseURL), let host = url.host else {
            return baseURL
        }
        if let port = url.port {
            return "\(host):\(port)"
        }
        return host
    }
}

final class ServerProfileStore: ObservableObject {
    @Published private(set) var profiles: [ServerProfile] = []
    @Published var activeProfileID: UUID? {
        didSet {
            if let id = activeProfileID {
                defaults.set(id.uuidString, forKey: activeIDKey)
            } else {
                defaults.removeObject(forKey: activeIDKey)
            }
        }
    }

    private let defaults: UserDefaults
    private let profilesKey = "colab_manager_server_profiles"
    private let activeIDKey = "colab_manager_active_server_id"

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        load()
    }

    var activeProfile: ServerProfile? {
        if let id = activeProfileID, let match = profiles.first(where: { $0.id == id }) {
            return match
        }
        return profiles.first
    }

    var activeToken: String {
        guard let id = activeProfile?.id else { return "" }
        return KeychainStore.read(for: id.uuidString) ?? ""
    }

    func token(for profileID: UUID) -> String {
        KeychainStore.read(for: profileID.uuidString) ?? ""
    }

    func upsert(_ profile: ServerProfile, token: String?, setActive: Bool = true) {
        var clean = profile
        clean.baseURL = ServerProfile.normalizeBaseURL(profile.baseURL)
        if clean.name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            clean.name = clean.hostDisplay
        }

        if let idx = profiles.firstIndex(where: { $0.id == clean.id }) {
            profiles[idx] = clean
        } else {
            profiles.append(clean)
        }
        if let token = token {
            KeychainStore.save(token: token, for: clean.id.uuidString)
        }
        if setActive || activeProfileID == nil {
            activeProfileID = clean.id
        }
        persist()
    }

    func markConnected(_ profileID: UUID) {
        guard let idx = profiles.firstIndex(where: { $0.id == profileID }) else { return }
        profiles[idx].lastConnectedAt = Date()
        persist()
    }

    func delete(_ profileID: UUID) {
        profiles.removeAll { $0.id == profileID }
        KeychainStore.delete(for: profileID.uuidString)
        if activeProfileID == profileID {
            activeProfileID = profiles.first?.id
        }
        persist()
    }

    func select(_ profileID: UUID) {
        guard profiles.contains(where: { $0.id == profileID }) else { return }
        activeProfileID = profileID
    }

    private func load() {
        if let data = defaults.data(forKey: profilesKey),
           let decoded = try? JSONDecoder().decode([ServerProfile].self, from: data) {
            profiles = decoded
        }
        if let rawID = defaults.string(forKey: activeIDKey),
           let uuid = UUID(uuidString: rawID),
           profiles.contains(where: { $0.id == uuid }) {
            activeProfileID = uuid
        } else {
            activeProfileID = profiles.first?.id
        }
    }

    private func persist() {
        if let data = try? JSONEncoder().encode(profiles) {
            defaults.set(data, forKey: profilesKey)
        }
    }
}
