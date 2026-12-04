import Foundation
import UIKit

struct AppVersion: Equatable, Hashable {
    let rawVersion: String
    let components: [Int]
    let buildNumber: Int?

    static var current: AppVersion {
        let info = Bundle.main.infoDictionary
        let rawShort = (info?["CFBundleShortVersionString"] as? String)?
            .trimmingCharacters(in: .whitespacesAndNewlines)
        let shortVersion = (rawShort?.isEmpty == false ? rawShort! : "0.0.0")
        let rawBuild = (info?["CFBundleVersion"] as? String)?
            .trimmingCharacters(in: .whitespacesAndNewlines)
        let buildNumber = rawBuild.flatMap { Int($0) }
        return AppVersion(
            rawVersion: stripLeadingV(shortVersion),
            components: parseNumericComponents(shortVersion),
            buildNumber: buildNumber
        )
    }

    var displayString: String {
        if let buildNumber = buildNumber {
            return "v\(rawVersion) (Build #\(buildNumber))"
        }
        return "v\(rawVersion)"
    }

    static func parse(tagName: String, releaseName: String? = nil, body: String? = nil) -> AppVersion {
        let trimmedTag = tagName.trimmingCharacters(in: .whitespacesAndNewlines)
        let withoutV = stripLeadingV(trimmedTag)
        let mainPart = withoutV
            .split(whereSeparator: { $0 == "-" || $0 == "+" })
            .first
            .map(String.init) ?? withoutV
        let components = parseNumericComponents(mainPart)

        let build = extractBuildNumber(tagName: trimmedTag, releaseName: releaseName, body: body)
        return AppVersion(
            rawVersion: mainPart.isEmpty ? "0.0.0" : mainPart,
            components: components,
            buildNumber: build
        )
    }

    static func isNewer(_ remote: AppVersion, than local: AppVersion) -> Bool {
        let maxLen = max(remote.components.count, local.components.count)
        for idx in 0..<maxLen {
            let r = idx < remote.components.count ? remote.components[idx] : 0
            let l = idx < local.components.count ? local.components[idx] : 0
            if r > l { return true }
            if r < l { return false }
        }
        if let remoteBuild = remote.buildNumber, let localBuild = local.buildNumber {
            return remoteBuild > localBuild
        }
        return false
    }

    private static func stripLeadingV(_ value: String) -> String {
        if value.hasPrefix("v") || value.hasPrefix("V") {
            return String(value.dropFirst())
        }
        return value
    }

    private static func parseNumericComponents(_ raw: String) -> [Int] {
        let cleaned = stripLeadingV(raw.trimmingCharacters(in: .whitespacesAndNewlines))
        let base = cleaned
            .split(whereSeparator: { $0 == "-" || $0 == "+" })
            .first
            .map(String.init) ?? cleaned
        let parts = base.split(separator: ".").compactMap { segment -> Int? in
            let digits = segment.prefix { $0.isNumber }
            guard !digits.isEmpty else { return nil }
            return Int(digits)
        }
        return parts.isEmpty ? [0] : parts
    }

    private static func extractBuildNumber(tagName: String, releaseName: String?, body: String?) -> Int? {
        if let match = firstIntCapture(in: tagName, pattern: #"(?i)[-+.]build\.?(\d+)"#) {
            return match
        }
        if let name = releaseName,
           let match = firstIntCapture(in: name, pattern: #"(?i)build\s*#?\s*(\d+)"#) {
            return match
        }
        if let body = body {
            if let match = firstIntCapture(
                in: body,
                pattern: #"(?i)构建号\s*(?:\(Build\))?\s*\*{0,2}[:：]\s*\*{0,2}`?(\d+)`?"#
            ) {
                return match
            }
            if let match = firstIntCapture(
                in: body,
                pattern: #"(?i)build\s*[:#]\s*`?(\d+)`?"#
            ) {
                return match
            }
        }
        return nil
    }

    private static func firstIntCapture(in text: String, pattern: String) -> Int? {
        guard let regex = try? NSRegularExpression(pattern: pattern),
              let match = regex.firstMatch(in: text, range: NSRange(text.startIndex..., in: text)),
              let range = Range(match.range(at: 1), in: text) else {
            return nil
        }
        return Int(text[range])
    }
}

struct GitHubReleaseAssetDTO: Decodable {
    let name: String
    let size: Int64
    let browserDownloadURL: String

    enum CodingKeys: String, CodingKey {
        case name
        case size
        case browserDownloadURL = "browser_download_url"
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        size = try c.decodeIfPresent(Int64.self, forKey: .size) ?? 0
        browserDownloadURL = try c.decodeIfPresent(String.self, forKey: .browserDownloadURL) ?? ""
    }
}

struct GitHubReleaseDTO: Decodable {
    let tagName: String
    let name: String
    let body: String
    let draft: Bool
    let prerelease: Bool
    let publishedAt: String?
    let htmlURL: String
    let assets: [GitHubReleaseAssetDTO]

    enum CodingKeys: String, CodingKey {
        case tagName = "tag_name"
        case name
        case body
        case draft
        case prerelease
        case publishedAt = "published_at"
        case htmlURL = "html_url"
        case assets
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        tagName = try c.decodeIfPresent(String.self, forKey: .tagName) ?? ""
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        body = try c.decodeIfPresent(String.self, forKey: .body) ?? ""
        draft = try c.decodeIfPresent(Bool.self, forKey: .draft) ?? false
        prerelease = try c.decodeIfPresent(Bool.self, forKey: .prerelease) ?? false
        publishedAt = try c.decodeIfPresent(String.self, forKey: .publishedAt)
        htmlURL = try c.decodeIfPresent(String.self, forKey: .htmlURL) ?? ""
        assets = try c.decodeIfPresent([GitHubReleaseAssetDTO].self, forKey: .assets) ?? []
    }
}

struct ReleaseNoteSection: Equatable, Hashable, Identifiable {
    var id: String { "\(title ?? "")::\(items.joined(separator: "|"))" }
    let title: String?
    let items: [String]
}

struct ParsedReleaseNotes: Equatable, Hashable {
    let sections: [ReleaseNoteSection]
    let compareURL: String?
    let compareBase: String?
    let compareHead: String?
}

enum AppUpdateNotesParser {
    private static let comparePattern = #"https?://github\.com/[^/\s]+/[^/\s]+/compare/([^\s.)]+)\.\.\.([^\s.)]+)"#
    private static let backtickRelativeLinkPattern = #"\[`([^`]+)`\]\((?!https?://)[^)]+\)"#
    private static let relativeLinkPattern = #"\[([^\]]+)\]\((?!https?://)[^)]+\)"#

    static func parse(body: String) -> ParsedReleaseNotes {
        let lines = body
            .replacingOccurrences(of: "\r\n", with: "\n")
            .components(separatedBy: "\n")

        var compareURL: String?
        var compareBase: String?
        var compareHead: String?

        var sections: [ReleaseNoteSection] = []
        var currentTitle: String?
        var currentItems: [String] = []
        var skipBuildSection = false

        func flushSection() {
            guard !currentItems.isEmpty else { return }
            if let last = sections.last, last.title == currentTitle {
                sections[sections.count - 1] = ReleaseNoteSection(
                    title: last.title,
                    items: last.items + currentItems
                )
            } else {
                sections.append(ReleaseNoteSection(title: currentTitle, items: currentItems))
            }
            currentItems.removeAll()
        }

        for rawLine in lines {
            let trimmed = rawLine.trimmingCharacters(in: .whitespacesAndNewlines)
            if trimmed.isEmpty {
                continue
            }

            if let match = extractCompare(in: trimmed) {
                compareURL = match.url
                compareBase = match.base
                compareHead = match.head
                if trimmed.lowercased().contains("full changelog") || trimmed.hasPrefix("http") {
                    continue
                }
            }

            if trimmed.hasPrefix("#") {
                let heading = trimmed.drop { $0 == "#" }.trimmingCharacters(in: .whitespacesAndNewlines)
                let lowerHeading = heading.lowercased()
                if lowerHeading == "构建信息" || lowerHeading == "build info" || lowerHeading == "产物信息" {
                    flushSection()
                    currentTitle = nil
                    skipBuildSection = true
                    continue
                }
                skipBuildSection = false
                if lowerHeading.hasPrefix("jasna studio")
                    || lowerHeading.hasPrefix("colab manager")
                    || lowerHeading == "what's changed" {
                    continue
                }
                if heading != currentTitle {
                    flushSection()
                    currentTitle = heading
                }
                continue
            }

            if skipBuildSection {
                continue
            }

            if trimmed.hasPrefix(">") {
                let quote = trimmed.dropFirst().trimmingCharacters(in: .whitespacesAndNewlines)
                if quote.contains("TrollStore") || quote.contains(".ipa") {
                    continue
                }
            }

            var itemText = trimmed
            if itemText.hasPrefix("- ") || itemText.hasPrefix("* ") || itemText.hasPrefix("• ") {
                itemText = String(itemText.dropFirst(2)).trimmingCharacters(in: .whitespacesAndNewlines)
            }

            if isBoilerplateMetadataLine(itemText) {
                continue
            }

            let cleaned = stripRelativeMarkdownLinks(in: itemText)
            if !cleaned.isEmpty {
                currentItems.append(cleaned)
            }
        }

        flushSection()
        return ParsedReleaseNotes(
            sections: sections,
            compareURL: compareURL,
            compareBase: compareBase,
            compareHead: compareHead
        )
    }

    private static func isBoilerplateMetadataLine(_ line: String) -> Bool {
        let normalized = line.replacingOccurrences(of: "*", with: "").lowercased()
        let prefixes = [
            "最低兼容版本",
            "构建号",
            "指令集架构",
            "产物文件",
            "sha256",
            "new contributors",
        ]
        if prefixes.contains(where: { normalized.hasPrefix($0) }) {
            return true
        }
        return false
    }

    private static func stripRelativeMarkdownLinks(in text: String) -> String {
        var output = text
        if let btRegex = try? NSRegularExpression(pattern: backtickRelativeLinkPattern) {
            let range = NSRange(output.startIndex..., in: output)
            output = btRegex.stringByReplacingMatches(in: output, range: range, withTemplate: "`$1`")
        }
        guard let regex = try? NSRegularExpression(pattern: relativeLinkPattern) else {
            return output
        }
        let range = NSRange(output.startIndex..., in: output)
        return regex.stringByReplacingMatches(in: output, range: range, withTemplate: "`$1`")
    }

    private static func extractCompare(in text: String) -> (url: String, base: String, head: String)? {
        guard let regex = try? NSRegularExpression(pattern: comparePattern),
              let match = regex.firstMatch(in: text, range: NSRange(text.startIndex..., in: text)),
              let urlRange = Range(match.range(at: 0), in: text),
              let baseRange = Range(match.range(at: 1), in: text),
              let headRange = Range(match.range(at: 2), in: text) else {
            return nil
        }
        return (String(text[urlRange]), String(text[baseRange]), String(text[headRange]))
    }
}

struct AppUpdateRelease: Identifiable, Equatable, Hashable {
    var id: String { tagName }
    let tagName: String
    let name: String
    let version: AppVersion
    let body: String
    let publishedAt: String?
    let htmlURL: String
    let ipaAssetName: String
    let ipaDownloadURL: String
    let ipaSizeBytes: Int64
    let sha256: String?
    let commitHighlights: [String]

    init(
        tagName: String,
        name: String,
        version: AppVersion,
        body: String,
        publishedAt: String?,
        htmlURL: String,
        ipaAssetName: String,
        ipaDownloadURL: String,
        ipaSizeBytes: Int64,
        sha256: String?,
        commitHighlights: [String] = []
    ) {
        self.tagName = tagName
        self.name = name
        self.version = version
        self.body = body
        self.publishedAt = publishedAt
        self.htmlURL = htmlURL
        self.ipaAssetName = ipaAssetName
        self.ipaDownloadURL = ipaDownloadURL
        self.ipaSizeBytes = ipaSizeBytes
        self.sha256 = sha256
        self.commitHighlights = commitHighlights
    }

    var displayVersion: String {
        version.displayString
    }

    var parsedNotes: ParsedReleaseNotes {
        AppUpdateNotesParser.parse(body: body)
    }

    func withCommitHighlights(_ highlights: [String]) -> AppUpdateRelease {
        AppUpdateRelease(
            tagName: tagName,
            name: name,
            version: version,
            body: body,
            publishedAt: publishedAt,
            htmlURL: htmlURL,
            ipaAssetName: ipaAssetName,
            ipaDownloadURL: ipaDownloadURL,
            ipaSizeBytes: ipaSizeBytes,
            sha256: sha256,
            commitHighlights: highlights
        )
    }

    static func extractSHA256(from body: String) -> String? {
        let pattern = #"(?i)sha256\*{0,2}\s*[:：]\s*\*{0,2}`?([0-9a-f]{64})`?"#
        guard let regex = try? NSRegularExpression(pattern: pattern),
              let match = regex.firstMatch(in: body, range: NSRange(body.startIndex..., in: body)),
              let range = Range(match.range(at: 1), in: body) else {
            return nil
        }
        return String(body[range]).lowercased()
    }

    static func selectLatestIPARelease(from releases: [GitHubReleaseDTO]) -> AppUpdateRelease? {
        for release in releases {
            guard !release.draft, !release.tagName.isEmpty else { continue }
            let ipaAssets = release.assets.filter { asset in
                asset.name.lowercased().hasSuffix(".ipa") && !asset.browserDownloadURL.isEmpty
            }
            guard !ipaAssets.isEmpty else { continue }

            let chosen = ipaAssets.first(where: { asset in
                let lower = asset.name.lowercased()
                return lower.contains("unsigned") || lower.contains("jasnastudio") || lower.contains("colabmanager")
            }) ?? ipaAssets[0]

            let parsedVersion = AppVersion.parse(
                tagName: release.tagName,
                releaseName: release.name,
                body: release.body
            )
            return AppUpdateRelease(
                tagName: release.tagName,
                name: release.name.isEmpty ? release.tagName : release.name,
                version: parsedVersion,
                body: release.body,
                publishedAt: release.publishedAt,
                htmlURL: release.htmlURL,
                ipaAssetName: chosen.name,
                ipaDownloadURL: chosen.browserDownloadURL,
                ipaSizeBytes: chosen.size,
                sha256: extractSHA256(from: release.body)
            )
        }
        return nil
    }
}

enum TrollStoreURLBuilder {
    private static let rfc3986Allowed: CharacterSet = {
        var set = CharacterSet.alphanumerics
        set.insert(charactersIn: "-._~")
        return set
    }()

    static func normalizeRepo(_ raw: String) -> String {
        var cleaned = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if let range = cleaned.range(of: "github.com/", options: .caseInsensitive) {
            cleaned = String(cleaned[range.upperBound...])
        }
        cleaned = cleaned.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        if cleaned.hasSuffix(".git") {
            cleaned = String(cleaned.dropLast(4))
        }
        let segments = cleaned.split(separator: "/").map(String.init).filter { !$0.isEmpty }
        guard segments.count >= 2 else {
            return AppUpdateService.defaultRepo
        }
        return "\(segments[0])/\(segments[1])"
    }

    static func applyMirrorPrefix(_ prefix: String, to rawURL: String) -> String {
        let trimmedPrefix = prefix.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedPrefix.isEmpty else { return rawURL }

        var normalized = trimmedPrefix
        if !normalized.lowercased().hasPrefix("http://") && !normalized.lowercased().hasPrefix("https://") {
            normalized = "https://\(normalized)"
        }
        if !normalized.hasSuffix("/") && !normalized.hasSuffix("?") && !normalized.hasSuffix("=") {
            normalized += "/"
        }
        if rawURL.lowercased().hasPrefix(normalized.lowercased()) {
            return rawURL
        }
        return normalized + rawURL
    }

    static func installURL(for ipaURL: String) -> URL? {
        let trimmed = ipaURL.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let parsed = URL(string: trimmed),
              let scheme = parsed.scheme?.lowercased(),
              scheme == "http" || scheme == "https",
              let encoded = trimmed.addingPercentEncoding(withAllowedCharacters: rfc3986Allowed) else {
            return nil
        }
        return URL(string: "apple-magnifier://install?url=\(encoded)")
    }

    @MainActor
    static func canOpenTrollStoreScheme() -> Bool {
        guard let url = URL(string: "apple-magnifier://") else { return false }
        return UIApplication.shared.canOpenURL(url)
    }
}

enum AppUpdateCheckResult: Equatable {
    case updateAvailable(AppUpdateRelease)
    case upToDate(AppUpdateRelease?)
    case noIPARelease
}

enum AppUpdateError: LocalizedError {
    case invalidRepository
    case rateLimited
    case releaseNotFound
    case serverError(Int)
    case invalidResponse

    var errorDescription: String? {
        switch self {
        case .invalidRepository:
            return "GitHub 仓库格式无效，请检查是否为 owner/repo"
        case .rateLimited:
            return "GitHub API 请求频率受限，请稍后再试"
        case .releaseNotFound:
            return "未找到该仓库或 Release 发布记录"
        case .serverError(let code):
            return "检查更新失败 (HTTP \(code))"
        case .invalidResponse:
            return "GitHub Releases 返回数据无效"
        }
    }
}

enum AppUpdateService {
    static let defaultRepo = "KleinerSource/colab-web"

    static func checkLatestRelease(
        repo: String,
        currentVersion: AppVersion = .current,
        session: URLSession = .shared
    ) async throws -> AppUpdateCheckResult {
        let normalizedRepo = TrollStoreURLBuilder.normalizeRepo(repo)
        guard let url = URL(string: "https://api.github.com/repos/\(normalizedRepo)/releases?per_page=10") else {
            throw AppUpdateError.invalidRepository
        }

        var request = URLRequest(url: url, timeoutInterval: 15)
        request.setValue("application/vnd.github+json", forHTTPHeaderField: "Accept")
        request.setValue("JasnaStudio-iOS/\(currentVersion.rawVersion)", forHTTPHeaderField: "User-Agent")

        let (data, response) = try await session.data(for: request)
        guard let http = response as? HTTPURLResponse else {
            throw AppUpdateError.invalidResponse
        }

        switch http.statusCode {
        case 200...299:
            break
        case 403, 429:
            throw AppUpdateError.rateLimited
        case 404:
            throw AppUpdateError.releaseNotFound
        default:
            throw AppUpdateError.serverError(http.statusCode)
        }

        let releases = try JSONDecoder().decode([GitHubReleaseDTO].self, from: data)
        guard var latest = AppUpdateRelease.selectLatestIPARelease(from: releases) else {
            return .noIPARelease
        }

        let parsed = latest.parsedNotes
        if parsed.sections.isEmpty,
           let base = parsed.compareBase,
           let head = parsed.compareHead {
            let highlights = await fetchCompareCommits(
                repo: normalizedRepo,
                base: base,
                head: head,
                currentVersion: currentVersion,
                session: session
            )
            if !highlights.isEmpty {
                latest = latest.withCommitHighlights(highlights)
            }
        }

        if AppVersion.isNewer(latest.version, than: currentVersion) {
            return .updateAvailable(latest)
        }
        return .upToDate(latest)
    }

    private struct GitHubCompareDTO: Decodable {
        struct CommitItem: Decodable {
            struct CommitInfo: Decodable {
                let message: String?
            }
            let commit: CommitInfo?
        }
        let commits: [CommitItem]?
    }

    private static func fetchCompareCommits(
        repo: String,
        base: String,
        head: String,
        currentVersion: AppVersion,
        session: URLSession
    ) async -> [String] {
        let allowed = CharacterSet.urlPathAllowed
        guard let encodedBase = base.addingPercentEncoding(withAllowedCharacters: allowed),
              let encodedHead = head.addingPercentEncoding(withAllowedCharacters: allowed),
              let url = URL(string: "https://api.github.com/repos/\(repo)/compare/\(encodedBase)...\(encodedHead)") else {
            return []
        }
        var request = URLRequest(url: url, timeoutInterval: 8)
        request.setValue("application/vnd.github+json", forHTTPHeaderField: "Accept")
        request.setValue("JasnaStudio-iOS/\(currentVersion.rawVersion)", forHTTPHeaderField: "User-Agent")

        guard let (data, response) = try? await session.data(for: request),
              let http = response as? HTTPURLResponse,
              (200...299).contains(http.statusCode),
              let dto = try? JSONDecoder().decode(GitHubCompareDTO.self, from: data),
              let commits = dto.commits else {
            return []
        }

        var seen = Set<String>()
        var result: [String] = []
        for item in commits.reversed() {
            let firstLine = (item.commit?.message ?? "")
                .components(separatedBy: .newlines)
                .first?
                .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            guard !firstLine.isEmpty, !firstLine.hasPrefix("Merge "), !seen.contains(firstLine) else {
                continue
            }
            seen.insert(firstLine)
            result.append(firstLine)
            if result.count >= 15 {
                break
            }
        }
        return result
    }
}
