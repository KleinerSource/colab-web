import SwiftUI
import UIKit

func formatRcloneBytesHuman(_ bytes: Int64) -> String {
    let safe = max(0.0, Double(bytes))
    if safe == 0 { return "0 B" }
    let units = ["B", "KB", "MB", "GB", "TB", "PB"]
    var val = safe
    var idx = 0
    while val >= 1024.0 && idx < units.count - 1 {
        val /= 1024.0
        idx += 1
    }
    if idx <= 1 {
        return String(format: "%.0f %@", val, units[idx])
    }
    return String(format: "%.1f %@", val, units[idx])
}

func formatRcloneBytesCompact(_ bytes: Int64) -> String {
    let safe = max(0.0, Double(bytes))
    let tb = 1024.0 * 1024.0 * 1024.0 * 1024.0
    let gb = 1024.0 * 1024.0 * 1024.0
    let mb = 1024.0 * 1024.0
    let kb = 1024.0
    if safe >= tb {
        return String(format: "%.1fT", safe / tb)
    }
    if safe >= gb {
        let val = safe / gb
        return val >= 10 ? String(format: "%.0fG", val) : String(format: "%.1fG", val)
    }
    if safe >= mb {
        return String(format: "%.0fM", safe / mb)
    }
    if safe >= kb {
        return String(format: "%.0fK", safe / kb)
    }
    return String(format: "%.0fB", safe)
}

struct RcloneFilesPanelView: View {
    @EnvironmentObject private var store: AppStore

    let session: String
    var searchQuery: String = ""
    var refreshToken: Int = 0
    var initialPath: String = ""
    var onQuotaUpdated: ((RcloneQuota) -> Void)? = nil
    var onOpenJasnaConfig: (() -> Void)? = nil

    @State private var loadedSession = ""
    @State private var currentPath = ""
    @State private var result: RcloneListResult?
    @State private var loading = false
    @State private var refreshingQuota = false
    @State private var errorMsg = ""
    @State private var deletingPath = ""
    @State private var pendingDeleteEntry: RcloneEntry?

    private var breadcrumbs: (remote: String, segments: [(label: String, path: String)]) {
        Self.splitBreadcrumbs(result?.path ?? (currentPath.isEmpty ? initialPath : currentPath))
    }

    private var parentPath: String? {
        let segs = breadcrumbs.segments
        if segs.isEmpty { return nil }
        if segs.count == 1 { return breadcrumbs.remote }
        return segs[segs.count - 2].path
    }

    private var filteredEntries: [RcloneEntry] {
        let list = result?.entries ?? []
        let q = searchQuery.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if q.isEmpty { return list }
        return list.filter { $0.name.lowercased().contains(q) }
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                quotaCard
                navigationControls
                breadcrumbStrip
                directoryContentCard
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 10)
        }
        .background(AppTheme.canvasBackground)
        .reliableRefreshable {
            await loadDirectory(path: currentPath.isEmpty ? initialPath : currentPath, forceAbout: true)
        }
        .task(id: "\(session)#\(refreshToken)") {
            let sessionChanged = loadedSession != session
            if sessionChanged {
                loadedSession = session
                result = nil
                errorMsg = ""
                currentPath = initialPath
            }
            let target = sessionChanged ? initialPath : (currentPath.isEmpty ? initialPath : currentPath)
            await loadDirectory(path: target, forceAbout: false)
        }
        .alert(item: $pendingDeleteEntry) { entry in
            Alert(
                title: Text(entry.isDir ? "确认删除云盘文件夹？" : "确认删除云盘文件？"),
                message: Text("将永久删除 \(entry.path)\(entry.isDir ? " 及其内部所有文件" : "")（删除后无法恢复）。"),
                primaryButton: .destructive(Text("确认删除")) {
                    Task { await deleteEntry(entry) }
                },
                secondaryButton: .cancel(Text("取消"))
            )
        }
    }

    private var quotaCard: some View {
        let quota = result?.quota
        let activeRemote = quota?.remote ?? breadcrumbs.remote
        let total = max(0, quota?.totalBytes ?? 0)
        let used = max(0, quota?.usedBytes ?? 0)
        let ratio = (quota?.hasQuota == true && total > 0) ? min(1.0, max(0.0, Double(used) / Double(total))) : 0.0
        let barColor: Color = ratio >= 0.9 ? .red : (ratio >= 0.75 ? .orange : .green)

        return VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Image(systemName: "externaldrive.badge.icloud")
                    .foregroundColor(.green)
                Text("远端存储空间")
                    .font(.subheadline.weight(.semibold))
                StatusBadge(text: activeRemote, color: .secondary, compact: true)
                Spacer()
                Button {
                    Task { await refreshQuotaOnly() }
                } label: {
                    HStack(spacing: 4) {
                        if refreshingQuota {
                            ProgressView()
                                .controlSize(.mini)
                        } else {
                            Image(systemName: "arrow.clockwise")
                                .font(.caption)
                        }
                        Text("刷新空间")
                            .font(.caption.weight(.medium))
                    }
                    .padding(.horizontal, 8)
                    .padding(.vertical, 4)
                    .background(Color.secondary.opacity(0.12), in: Capsule())
                }
                .buttonStyle(.plain)
                .disabled(loading || refreshingQuota)
            }

            if let q = quota, q.hasQuota {
                VStack(alignment: .leading, spacing: 6) {
                    HStack(spacing: 8) {
                        Text("剩余 \(formatRcloneBytesHuman(q.freeBytes))")
                            .font(.caption.weight(.semibold).monospaced())
                            .foregroundColor(.green)
                        Text(q.totalBytes > 0
                             ? "已用 \(formatRcloneBytesHuman(q.usedBytes)) / 共 \(formatRcloneBytesHuman(q.totalBytes))"
                             : "已用 \(formatRcloneBytesHuman(q.usedBytes))")
                            .font(.caption.monospaced())
                            .foregroundStyle(.secondary)
                        Spacer()
                        if q.totalBytes > 0 {
                            Text("\(Int((ratio * 100).rounded()))%")
                                .font(.caption2.monospaced())
                                .foregroundStyle(.secondary)
                        }
                    }
                    if q.totalBytes > 0 {
                        ProgressView(value: ratio)
                            .tint(barColor)
                    }
                    if q.trashedBytes > 0 {
                        Text("回收站占用：\(formatRcloneBytesHuman(q.trashedBytes))")
                            .font(.caption2.monospaced())
                            .foregroundStyle(.secondary)
                    }
                }
            } else if let qErr = quota?.error, !qErr.isEmpty {
                Text("容量查询提示：\(qErr)")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            } else {
                Text(loading ? "正在读取云盘容量..." : "该远端存储未返回固定总容量或暂不支持容量查询")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        }
        .appCard(padding: 12)
    }

    private var navigationControls: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                if let remotes = result?.remotes, remotes.count > 1 {
                    Menu {
                        ForEach(remotes, id: \.self) { rem in
                            Button(rem) {
                                Task { await loadDirectory(path: rem, forceAbout: true) }
                            }
                        }
                    } label: {
                        Label(breadcrumbs.remote, systemImage: "chevron.down")
                            .font(.caption.monospaced().weight(.semibold))
                            .padding(.horizontal, 10)
                            .padding(.vertical, 6)
                            .background(Color.secondary.opacity(0.14), in: Capsule())
                    }
                }

                Button {
                    if let p = parentPath {
                        Task { await loadDirectory(path: p, forceAbout: false) }
                    }
                } label: {
                    Label("上级", systemImage: "arrow.left")
                        .font(.caption.weight(.medium))
                        .padding(.horizontal, 10)
                        .padding(.vertical, 6)
                        .background(Color.secondary.opacity(0.12), in: Capsule())
                }
                .buttonStyle(.plain)
                .disabled(parentPath == nil || loading)
                .opacity(parentPath == nil ? 0.45 : 1)

                Button {
                    Task { await loadDirectory(path: breadcrumbs.remote, forceAbout: false) }
                } label: {
                    Text("根目录")
                        .font(.caption.weight(.medium))
                        .padding(.horizontal, 10)
                        .padding(.vertical, 6)
                        .background(Color.secondary.opacity(0.12), in: Capsule())
                }
                .buttonStyle(.plain)
                .disabled(loading)

                if let defPath = result?.defaultPath, !defPath.isEmpty, defPath != breadcrumbs.remote {
                    Button {
                        Task { await loadDirectory(path: defPath, forceAbout: false) }
                    } label: {
                        Text("默认输出目录")
                            .font(.caption.weight(.medium))
                            .foregroundColor(.green)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 6)
                            .background(Color.green.opacity(0.12), in: Capsule())
                    }
                    .buttonStyle(.plain)
                    .disabled(loading || defPath == (result?.path ?? currentPath))
                }

                Button {
                    copyPath(result?.path ?? (currentPath.isEmpty ? breadcrumbs.remote : currentPath))
                } label: {
                    Label("复制路径", systemImage: "doc.on.doc")
                        .font(.caption.weight(.medium))
                        .padding(.horizontal, 10)
                        .padding(.vertical, 6)
                        .background(Color.blue.opacity(0.12), in: Capsule())
                }
                .buttonStyle(.plain)
            }
        }
    }

    private var breadcrumbStrip: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 4) {
                Button {
                    Task { await loadDirectory(path: breadcrumbs.remote, forceAbout: false) }
                } label: {
                    Text(breadcrumbs.remote)
                        .font(.caption.monospaced().weight(.semibold))
                        .foregroundColor(.accentColor)
                }
                .buttonStyle(.plain)

                ForEach(Array(breadcrumbs.segments.enumerated()), id: \.element.path) { idx, seg in
                    Image(systemName: "chevron.right")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                    Button {
                        Task { await loadDirectory(path: seg.path, forceAbout: false) }
                    } label: {
                        Text(seg.label)
                            .font(.caption.monospaced().weight(idx == breadcrumbs.segments.count - 1 ? .semibold : .regular))
                            .foregroundColor(idx == breadcrumbs.segments.count - 1 ? .primary : .accentColor)
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Color.secondary.opacity(0.08), in: RoundedRectangle(cornerRadius: 8))
        }
    }

    private var directoryContentCard: some View {
        VStack(alignment: .leading, spacing: 0) {
            if loading && result == nil {
                HStack(spacing: 8) {
                    ProgressView()
                    Text("正在加载云盘目录（首次缺省时会自动部署 rclone）...")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, alignment: .center)
                .padding(.vertical, 36)
            } else if !errorMsg.isEmpty {
                VStack(spacing: 10) {
                    Text(errorMsg)
                        .font(.caption)
                        .foregroundColor(.red)
                        .multilineTextAlignment(.center)
                    HStack(spacing: 10) {
                        Button("重新加载") {
                            Task { await loadDirectory(path: currentPath.isEmpty ? breadcrumbs.remote : currentPath, forceAbout: true) }
                        }
                        .buttonStyle(.bordered)
                        if !store.filteredActiveSessions.isEmpty {
                            Button("前往 Jasna 配置 rclone") {
                                store.openJasna(session: session)
                            }
                            .buttonStyle(.borderedProminent)
                            .tint(.green)
                        }
                    }
                }
                .frame(maxWidth: .infinity)
                .padding(20)
            } else if let res = result, !res.exists {
                VStack(spacing: 10) {
                    Image(systemName: "folder.badge.questionmark")
                        .font(.title2)
                        .foregroundStyle(.secondary)
                    Text("目录 \(res.path) 尚未创建")
                        .font(.caption.weight(.semibold))
                    Text("首次自动上传修复视频时 rclone 会自动创建该目录；您也可以先返回远端根目录查看已有文件。")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                    Button("前往 \(breadcrumbs.remote) 根目录") {
                        Task { await loadDirectory(path: breadcrumbs.remote, forceAbout: false) }
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(.green)
                }
                .frame(maxWidth: .infinity)
                .padding(24)
            } else if filteredEntries.isEmpty {
                Text(searchQuery.isEmpty ? "当前目录为空" : "未找到匹配的文件或目录")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .center)
                    .padding(.vertical, 36)
            } else {
                ForEach(Array(filteredEntries.enumerated()), id: \.element.id) { idx, entry in
                    entryRow(entry)
                    if idx < filteredEntries.count - 1 {
                        Divider().opacity(0.4)
                    }
                }
            }
        }
        .appCard(padding: 0)
    }

    private func entryRow(_ entry: RcloneEntry) -> some View {
        let isBusyDelete = deletingPath == entry.path
        return HStack(spacing: 10) {
            Button {
                if entry.isDir {
                    Task { await loadDirectory(path: entry.path, forceAbout: false) }
                } else {
                    copyPath(entry.path)
                }
            } label: {
                HStack(spacing: 10) {
                    entryIcon(entry)
                        .font(.body)
                        .frame(width: 22)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(entry.name)
                            .font(.subheadline.monospaced().weight(entry.isDir ? .semibold : .regular))
                            .foregroundColor(.primary)
                            .lineLimit(2)
                        HStack(spacing: 8) {
                            Text(entry.isDir ? "目录" : formatRcloneBytesHuman(entry.size))
                                .font(.caption2.monospaced())
                                .foregroundStyle(.secondary)
                            if let mod = entry.modTime, !mod.isEmpty {
                                Text(Self.formatModTime(mod))
                                    .font(.caption2.monospaced())
                                    .foregroundStyle(.tertiary)
                            }
                        }
                    }
                    Spacer()
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)

            Button {
                copyPath(entry.path)
            } label: {
                Image(systemName: "doc.on.doc")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .padding(6)
            }
            .buttonStyle(.plain)

            Button {
                pendingDeleteEntry = entry
            } label: {
                if isBusyDelete {
                    ProgressView()
                        .controlSize(.mini)
                        .padding(6)
                } else {
                    Image(systemName: "trash")
                        .font(.caption)
                        .foregroundColor(.red)
                        .padding(6)
                }
            }
            .buttonStyle(.plain)
            .disabled(isBusyDelete)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 9)
    }

    @ViewBuilder
    private func entryIcon(_ entry: RcloneEntry) -> some View {
        if entry.isDir {
            Image(systemName: "folder.fill")
                .foregroundColor(.orange)
        } else {
            let lower = entry.name.lowercased()
            let mime = (entry.mimeType ?? "").lowercased()
            if lower.hasSuffix(".mp4") || lower.hasSuffix(".mkv") || lower.hasSuffix(".mov") || lower.hasSuffix(".webm") || lower.hasSuffix(".avi") || mime.hasPrefix("video/") {
                Image(systemName: "film")
                    .foregroundColor(.green)
            } else if lower.hasSuffix(".zip") || lower.hasSuffix(".tar") || lower.hasSuffix(".gz") || lower.hasSuffix(".7z") || lower.hasSuffix(".rar") {
                Image(systemName: "doc.zipper")
                    .foregroundColor(.blue)
            } else {
                Image(systemName: "doc.text")
                    .foregroundStyle(.secondary)
            }
        }
    }

    private func loadDirectory(path: String, forceAbout: Bool) async {
        guard !session.isEmpty else { return }
        loading = true
        errorMsg = ""
        defer { loading = false }
        do {
            let res = try await store.api.jasnaRcloneFiles(
                session: session,
                path: path,
                includeAbout: true,
                forceAbout: forceAbout
            )
            result = res
            currentPath = res.path
            if let q = res.quota, q.hasQuota {
                onQuotaUpdated?(q)
            }
        } catch {
            errorMsg = error.localizedDescription
        }
    }

    private func refreshQuotaOnly() async {
        guard !session.isEmpty else { return }
        refreshingQuota = true
        defer { refreshingQuota = false }
        do {
            let remote = result?.remote ?? breadcrumbs.remote
            let q = try await store.api.jasnaRcloneAbout(session: session, remote: remote, force: true)
            if let cur = result {
                result = RcloneListResult(
                    remote: cur.remote,
                    path: cur.path,
                    defaultPath: cur.defaultPath,
                    remotes: cur.remotes,
                    exists: cur.exists,
                    entries: cur.entries,
                    quota: q
                )
            }
            if q.hasQuota {
                onQuotaUpdated?(q)
            }
            store.showToast(.success, title: "\(q.remote) 空间信息已刷新")
        } catch {
            store.showToast(.error, title: "刷新云盘空间失败", detail: error.localizedDescription)
        }
    }

    private func deleteEntry(_ entry: RcloneEntry) async {
        deletingPath = entry.path
        defer { deletingPath = "" }
        do {
            try await store.api.jasnaRcloneDelete(session: session, path: entry.path, isDir: entry.isDir)
            store.showToast(.success, title: "已删除远端条目", detail: entry.name)
            await loadDirectory(path: currentPath, forceAbout: true)
        } catch {
            store.showToast(.error, title: "删除失败", detail: error.localizedDescription)
        }
    }

    private func copyPath(_ value: String) {
        UIPasteboard.general.string = value
        store.showToast(.success, title: "已复制 rclone 路径", detail: value)
    }

    private static func splitBreadcrumbs(_ fullPath: String) -> (remote: String, segments: [(label: String, path: String)]) {
        let trimmed = fullPath.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let colonIdx = trimmed.firstIndex(of: ":") else {
            return ("gdrive:", [])
        }
        let remoteEnd = trimmed.index(after: colonIdx)
        let remote = String(trimmed[..<remoteEnd])
        let sub = String(trimmed[remoteEnd...]).trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        if sub.isEmpty {
            return (remote, [])
        }
        let parts = sub.split(separator: "/").map(String.init).filter { !$0.isEmpty }
        var segs: [(label: String, path: String)] = []
        for idx in parts.indices {
            let joined = parts[0...idx].joined(separator: "/")
            segs.append((label: parts[idx], path: "\(remote)\(joined)"))
        }
        return (remote, segs)
    }

    private static func formatModTime(_ raw: String) -> String {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let d = f.date(from: raw) {
            let out = DateFormatter()
            out.dateFormat = "yyyy-MM-dd HH:mm"
            return out.string(from: d)
        }
        let f2 = ISO8601DateFormatter()
        if let d = f2.date(from: raw) {
            let out = DateFormatter()
            out.dateFormat = "yyyy-MM-dd HH:mm"
            return out.string(from: d)
        }
        return raw
    }
}
