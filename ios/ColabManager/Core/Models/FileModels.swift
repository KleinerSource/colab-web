import Foundation

struct FileEntry: Codable, Identifiable, Hashable {
    var id: String { path }

    let name: String
    let path: String
    let isDir: Bool
    let size: Int64?
    let modTime: String?

    enum CodingKeys: String, CodingKey {
        case name
        case path
        case isDir = "is_dir"
        case size
        case modTime = "mod_time"
    }

    var isArchive: Bool {
        let lower = name.lowercased()
        return lower.hasSuffix(".zip")
            || lower.hasSuffix(".tar")
            || lower.hasSuffix(".tar.gz")
            || lower.hasSuffix(".tgz")
            || lower.hasSuffix(".tar.bz2")
            || lower.hasSuffix(".tar.xz")
    }

    var isVideo: Bool {
        let lower = name.lowercased()
        return [".mp4", ".mkv", ".mov", ".avi", ".webm", ".ts", ".flv", ".m4v", ".wmv"].contains {
            lower.hasSuffix($0)
        }
    }

    var isLikelyText: Bool {
        let lower = name.lowercased()
        let exts = [".txt", ".py", ".sh", ".json", ".yaml", ".yml", ".toml", ".md", ".log", ".conf", ".ini", ".csv", ".env", ".ipynb", ".js", ".ts", ".go", ".swift"]
        return exts.contains { lower.hasSuffix($0) } || !name.contains(".")
    }
}

struct FileListResponse: Codable {
    let path: String
    let entries: [FileEntry]

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        path = try c.decodeIfPresent(String.self, forKey: .path) ?? "/content"
        entries = try c.decodeIfPresent([FileEntry].self, forKey: .entries) ?? []
    }
}

struct FileContentResponse: Codable {
    let path: String
    let content: String
}

struct FileStat: Codable {
    let path: String
    let name: String
    let exists: Bool
    let isDir: Bool
    let size: Int64
    let streamViaSSH: Bool

    enum CodingKeys: String, CodingKey {
        case path
        case name
        case exists
        case isDir = "is_dir"
        case size
        case streamViaSSH = "stream_via_ssh"
    }
}

struct PackageInfo: Codable, Identifiable, Hashable {
    var id: String { name }
    let name: String
    let version: String
}

struct PackageListResponse: Codable {
    let packages: [PackageInfo]

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        packages = try c.decodeIfPresent([PackageInfo].self, forKey: .packages) ?? []
    }
}

struct DriveGuide: Codable {
    let mounted: Bool
    let mountPath: String
    let checkError: String?
    let cliCommand: String
    let vmAuthCommand: String
    let notebookSnippet: String
    let note: String

    enum CodingKeys: String, CodingKey {
        case mounted
        case mountPath = "mount_path"
        case checkError = "check_error"
        case cliCommand = "cli_command"
        case vmAuthCommand = "vm_auth_command"
        case notebookSnippet = "notebook_snippet"
        case note
    }
}

struct DriveMountState: Codable, Equatable {
    let id: String
    let session: String
    let mountPath: String
    let stage: String
    let authUrl: String?
    let output: String?
    let error: String?
    let mounted: Bool
    let updatedAt: String

    enum CodingKeys: String, CodingKey {
        case id
        case session
        case mountPath = "mount_path"
        case stage
        case authUrl = "auth_url"
        case output
        case error
        case mounted
        case updatedAt = "updated_at"
    }
}
