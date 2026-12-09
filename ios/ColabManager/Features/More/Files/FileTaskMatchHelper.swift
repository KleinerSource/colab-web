import SwiftUI

enum FileJasnaTaskStatus: Int {
    case completed = 1
    case queued = 2
    case running = 3

    var label: String {
        switch self {
        case .running: return "修复中"
        case .queued: return "队列中"
        case .completed: return "已完成"
        }
    }

    var tintColor: Color {
        switch self {
        case .running: return .blue
        case .queued: return .orange
        case .completed: return .green
        }
    }
}

struct FileJasnaTaskMatch: Equatable {
    let status: FileJasnaTaskStatus
    let taskId: String
    let progress: Double?
    let assignedNodeName: String?

    var isLocked: Bool {
        status == .running || status == .queued
    }
}

struct FileJasnaTaskIndex {
    private var localPaths: [String: FileJasnaTaskMatch] = [:]
    private var rclonePaths: [String: FileJasnaTaskMatch] = [:]
    private var driveMountRelPaths: [String: FileJasnaTaskMatch] = [:]
    private var rcloneRelPaths: [String: FileJasnaTaskMatch] = [:]
    private var dirPaths: [String: FileJasnaTaskMatch] = [:]

    private static let terminalStages: Set<String> = ["succeeded", "failed", "cancelled"]

    static func normalizePosixPath(_ raw: String?) -> String {
        var s = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty else { return "" }
        s = s.replacingOccurrences(of: "\\", with: "/")
        let isAbs = s.hasPrefix("/")
        var parts: [String] = []
        for seg in s.split(separator: "/", omittingEmptySubsequences: true) {
            let part = String(seg)
            if part == "." { continue }
            if part == ".." {
                if let last = parts.last, last != ".." {
                    parts.removeLast()
                } else if !isAbs {
                    parts.append("..")
                }
                continue
            }
            parts.append(part)
        }
        let joined = (isAbs ? "/" : "") + parts.joined(separator: "/")
        return joined.isEmpty ? (isAbs ? "/" : "") : joined
    }

    static func splitNormalizedRclonePath(_ raw: String?) -> (full: String, rel: String)? {
        let s = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty, let colonIdx = s.firstIndex(of: ":") else { return nil }
        let remote = String(s[..<colonIdx]).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let afterColon = String(s[s.index(after: colonIdx)...])
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .replacingOccurrences(of: "\\", with: "/")
        let trimmedLeading = String(afterColon.drop(while: { $0 == "/" }))
        let rel = normalizePosixPath(trimmedLeading)
        guard !remote.isEmpty, !rel.isEmpty, rel != "." else { return nil }
        return ("\(remote):\(rel)", rel)
    }

    static func extractDriveMountRelPath(_ posixPath: String) -> String {
        guard !posixPath.isEmpty else { return "" }
        let lower = posixPath.lowercased()
        let prefixes = ["/content/drive/mydrive/", "/content/drive/my drive/"]
        for prefix in prefixes where lower.hasPrefix(prefix) {
            let start = posixPath.index(posixPath.startIndex, offsetBy: prefix.count)
            let rel = String(posixPath[start...].drop(while: { $0 == "/" }))
            return (!rel.isEmpty && rel != ".") ? rel : ""
        }
        return ""
    }

    private static func statusFromTaskState(_ state: ManagedTaskState) -> FileJasnaTaskStatus? {
        switch state {
        case .running, .dispatching:
            return .running
        case .pending, .paused:
            return .queued
        case .succeeded:
            return .completed
        case .failed, .cancelled:
            return nil
        }
    }

    private static func statusFromItemStage(_ stage: String, taskStatus: FileJasnaTaskStatus) -> FileJasnaTaskStatus? {
        let st = stage.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if st.isEmpty { return taskStatus }
        if st == "failed" || st == "cancelled" { return nil }
        if st == "succeeded" { return .completed }
        if st == "pending" || st == "queued" || st == "waiting" {
            return taskStatus == .completed ? .completed : .queued
        }
        if !terminalStages.contains(st) {
            return taskStatus == .queued ? .queued : .running
        }
        return taskStatus
    }

    private static func record(_ map: inout [String: FileJasnaTaskMatch], key: String, candidate: FileJasnaTaskMatch) {
        guard !key.isEmpty else { return }
        if let prev = map[key] {
            if candidate.status.rawValue < prev.status.rawValue {
                return
            }
            if candidate.status.rawValue == prev.status.rawValue && (candidate.progress ?? 0) <= (prev.progress ?? 0) {
                return
            }
        }
        map[key] = candidate
    }

    private static func pickHigher(_ a: FileJasnaTaskMatch?, _ b: FileJasnaTaskMatch?) -> FileJasnaTaskMatch? {
        guard let a else { return b }
        guard let b else { return a }
        return b.status.rawValue > a.status.rawValue ? b : a
    }

    static func build(from tasks: [ManagedTask]) -> FileJasnaTaskIndex {
        var index = FileJasnaTaskIndex()
        guard !tasks.isEmpty else { return index }

        func addLocal(_ rawPath: String?, _ match: FileJasnaTaskMatch) {
            let clean = normalizePosixPath(rawPath)
            guard !clean.isEmpty else { return }
            record(&index.localPaths, key: clean, candidate: match)
            let driveRel = extractDriveMountRelPath(clean)
            if !driveRel.isEmpty {
                record(&index.driveMountRelPaths, key: driveRel, candidate: match)
            }
        }

        func addRclone(_ rawPath: String?, _ match: FileJasnaTaskMatch) {
            guard let parsed = splitNormalizedRclonePath(rawPath) else { return }
            record(&index.rclonePaths, key: parsed.full, candidate: match)
            record(&index.rcloneRelPaths, key: parsed.rel, candidate: match)
        }

        for t in tasks {
            guard let taskStatus = statusFromTaskState(t.state) else { continue }
            let nodeName = t.assignedNodeName.isEmpty ? (t.assignedNode.isEmpty ? nil : t.assignedNode) : t.assignedNodeName
            let baseMatch = FileJasnaTaskMatch(
                status: taskStatus,
                taskId: t.id,
                progress: taskStatus == .running ? t.progress : nil,
                assignedNodeName: nodeName
            )

            let isDirTask = t.inputSource.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "dir"
            if isDirTask && !t.inputDir.isEmpty {
                let cleanDir = normalizePosixPath(t.inputDir)
                if !cleanDir.isEmpty {
                    record(&index.dirPaths, key: cleanDir, candidate: baseMatch)
                }
            }

            if !t.inputItems.isEmpty {
                let aligned = t.items.count == t.inputItems.count
                for i in t.inputItems.indices {
                    let inp = t.inputItems[i]
                    let subStatus: FileJasnaTaskStatus?
                    let subProgress: Double?
                    if aligned {
                        subStatus = statusFromItemStage(t.items[i].stage, taskStatus: taskStatus)
                        subProgress = t.items[i].progress
                    } else {
                        subStatus = taskStatus
                        subProgress = t.progress
                    }
                    guard let resolved = subStatus else { continue }
                    let itemMatch = FileJasnaTaskMatch(
                        status: resolved,
                        taskId: t.id,
                        progress: resolved == .running ? subProgress : nil,
                        assignedNodeName: nodeName
                    )
                    if let p = inp.path { addLocal(p, itemMatch) }
                    if let rp = inp.rclonePath { addRclone(rp, itemMatch) }
                }
            } else if let inp = t.inputItem {
                if let p = inp.path { addLocal(p, baseMatch) }
                if let rp = inp.rclonePath { addRclone(rp, baseMatch) }
            }

            if !t.items.isEmpty {
                for sub in t.items {
                    guard let subStatus = statusFromItemStage(sub.stage, taskStatus: taskStatus) else { continue }
                    let subMatch = FileJasnaTaskMatch(
                        status: subStatus,
                        taskId: t.id,
                        progress: subStatus == .running ? sub.progress : nil,
                        assignedNodeName: nodeName
                    )
                    if !sub.inputPath.isEmpty { addLocal(sub.inputPath, subMatch) }
                    if subStatus == .running || subStatus == .completed {
                        if let out = sub.outputPath { addLocal(out, subMatch) }
                        if let rem = sub.remotePath { addRclone(rem, subMatch) }
                    }
                }
            }

            if taskStatus == .running || taskStatus == .completed {
                if !isDirTask, let out = t.outputPath {
                    addLocal(out, baseMatch)
                }
                if let rem = t.remotePath {
                    addRclone(rem, baseMatch)
                }
            }
        }

        return index
    }

    func lookupLocal(path: String, isDir: Bool) -> FileJasnaTaskMatch? {
        let clean = Self.normalizePosixPath(path)
        guard !clean.isEmpty else { return nil }
        if isDir {
            return dirPaths[clean]
        }
        let direct = localPaths[clean]
        let driveRel = Self.extractDriveMountRelPath(clean)
        let cross = driveRel.isEmpty ? nil : rcloneRelPaths[driveRel]
        return Self.pickHigher(direct, cross)
    }

    func lookupRclone(path: String, isDir: Bool) -> FileJasnaTaskMatch? {
        guard !isDir, let parsed = Self.splitNormalizedRclonePath(path) else { return nil }
        let direct = rclonePaths[parsed.full]
        let cross = driveMountRelPaths[parsed.rel]
        return Self.pickHigher(direct, cross)
    }
}

struct FileJasnaTaskBadgeView: View {
    let match: FileJasnaTaskMatch

    private var badgeText: String {
        if match.status == .running, let p = match.progress, p > 0, p < 100 {
            return "\(match.status.label) \(Int(p.rounded()))%"
        }
        return match.status.label
    }

    var body: some View {
        HStack(spacing: 3) {
            if match.status == .running {
                Circle()
                    .fill(match.status.tintColor)
                    .frame(width: 5, height: 5)
            }
            Text(badgeText)
                .font(.system(size: 10, weight: .semibold))
                .foregroundColor(match.status.tintColor)
        }
        .padding(.horizontal, 6)
        .padding(.vertical, 1.5)
        .background(match.status.tintColor.opacity(0.14))
        .overlay(
            Capsule()
                .strokeBorder(match.status.tintColor.opacity(0.32), lineWidth: 0.75)
        )
        .clipShape(Capsule())
    }
}
