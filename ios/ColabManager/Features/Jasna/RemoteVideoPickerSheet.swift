import SwiftUI

private struct QuickDirEntry: Codable, Hashable, Identifiable {
    var id: String { path }
    let label: String
    let path: String
}

private enum RemoteQuickDirStore {
    private static let maxCustomDirs = 20
    private static let maxHistory = 6

    static func normalizePath(_ raw: String) -> String {
        var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        while s.contains("//") {
            s = s.replacingOccurrences(of: "//", with: "/")
        }
        guard !s.isEmpty, s.hasPrefix("/") || s.hasPrefix("~") else { return "" }
        if s == "/" || s == "~" { return s }
        while s.count > 1 && s.hasSuffix("/") {
            s.removeLast()
        }
        return s
    }

    static func defaultLabel(for path: String) -> String {
        let norm = normalizePath(path)
        if norm == "/" { return "根目录 /" }
        if norm == "~" { return "主目录 ~" }
        if norm == "/content/drive/MyDrive" { return "Google Drive" }
        return (norm as NSString).lastPathComponent.isEmpty ? norm : (norm as NSString).lastPathComponent
    }

    static func builtinDirs(for session: String) -> [QuickDirEntry] {
        let isNonColab = session.hasPrefix("ssh::") || session.hasPrefix("local::")
        if isNonColab {
            return [QuickDirEntry(label: "根目录 /", path: "/")]
        }
        return [
            QuickDirEntry(label: "/content", path: "/content"),
            QuickDirEntry(label: "/content/inputs", path: "/content/inputs"),
            QuickDirEntry(label: "/content/outputs", path: "/content/outputs"),
            QuickDirEntry(label: "Google Drive", path: "/content/drive/MyDrive"),
            QuickDirEntry(label: "根目录 /", path: "/")
        ]
    }

    private static func customKey(session: String) -> String {
        "jasna_custom_quick_dirs_\(session.isEmpty ? "default" : session)"
    }

    private static func historyKey(session: String) -> String {
        "jasna_dir_history_\(session.isEmpty ? "default" : session)"
    }

    static func loadCustom(session: String) -> [QuickDirEntry] {
        guard let data = UserDefaults.standard.data(forKey: customKey(session: session)),
              let decoded = try? JSONDecoder().decode([QuickDirEntry].self, from: data) else {
            return []
        }
        var seen = Set<String>()
        return decoded.compactMap { item in
            let p = normalizePath(item.path)
            guard !p.isEmpty, seen.insert(p).inserted else { return nil }
            let lbl = item.label.trimmingCharacters(in: .whitespacesAndNewlines)
            return QuickDirEntry(label: lbl.isEmpty ? defaultLabel(for: p) : lbl, path: p)
        }
    }

    static func addCustom(session: String, path: String, label: String? = nil) -> [QuickDirEntry] {
        let p = normalizePath(path)
        guard !p.isEmpty else { return loadCustom(session: session) }
        let trimmedLabel = (label ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedLabel = trimmedLabel.isEmpty ? defaultLabel(for: p) : trimmedLabel
        var next = loadCustom(session: session).filter { $0.path != p }
        next.append(QuickDirEntry(label: resolvedLabel, path: p))
        if next.count > maxCustomDirs {
            next = Array(next.suffix(maxCustomDirs))
        }
        if let encoded = try? JSONEncoder().encode(next) {
            UserDefaults.standard.set(encoded, forKey: customKey(session: session))
        }
        return next
    }

    static func removeCustom(session: String, path: String) -> [QuickDirEntry] {
        let p = normalizePath(path)
        let next = loadCustom(session: session).filter { $0.path != p }
        if let encoded = try? JSONEncoder().encode(next) {
            UserDefaults.standard.set(encoded, forKey: customKey(session: session))
        }
        return next
    }

    static func loadHistory(session: String) -> [String] {
        let raw = UserDefaults.standard.stringArray(forKey: historyKey(session: session)) ?? []
        var seen = Set<String>()
        return raw.compactMap { item in
            let p = normalizePath(item)
            guard !p.isEmpty, seen.insert(p).inserted else { return nil }
            return p
        }
    }

    static func compactPath(_ raw: String, maxLength: Int = 28) -> String {
        let norm = normalizePath(raw)
        guard !norm.isEmpty else { return raw.trimmingCharacters(in: .whitespacesAndNewlines) }
        guard norm.count > maxLength else { return norm }
        let parts = norm.split(separator: "/").map(String.init).filter { !$0.isEmpty }
        if parts.count >= 2 {
            let tail2 = "…/\(parts[parts.count - 2])/\(parts[parts.count - 1])"
            if tail2.count <= maxLength {
                return tail2
            }
        }
        if let last = parts.last {
            return "…/\(last)"
        }
        return norm
    }

    static func recordHistory(session: String, path: String, excludePaths: Set<String> = []) -> [String] {
        let p = normalizePath(path)
        guard !p.isEmpty, p != "/", p != "~", !excludePaths.contains(p) else {
            return loadHistory(session: session)
        }
        var next = [p] + loadHistory(session: session).filter { $0 != p }
        if next.count > maxHistory {
            next = Array(next.prefix(maxHistory))
        }
        UserDefaults.standard.set(next, forKey: historyKey(session: session))
        return next
    }

    static func removeHistory(session: String, path: String) -> [String] {
        let p = normalizePath(path)
        let next = loadHistory(session: session).filter { $0 != p }
        UserDefaults.standard.set(next, forKey: historyKey(session: session))
        return next
    }

    static func clearHistory(session: String) -> [String] {
        UserDefaults.standard.set([String](), forKey: historyKey(session: session))
        return []
    }
}

struct RemoteVideoPickerSheet: View {
    enum PickerMode {
        case singleFile
        case multiFile
        case directory
    }

    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    let session: String
    let mode: PickerMode
    let initialSelectedPaths: [String]
    let onSelect: (String) -> Void
    let onSelectMultiple: (([String]) -> Void)?

    @State private var currentPath = "/content"
    @State private var entries: [FileEntry] = []
    @State private var loading = false
    @State private var isTransitionLoading = false
    @State private var contentSlideOffset: CGFloat = 0
    @State private var contentOpacity: Double = 1.0
    @State private var loadGeneration: Int = 0
    @State private var errorMsg: String?
    @State private var selectedPaths: [String] = []
    @State private var customQuickDirs: [QuickDirEntry] = []
    @State private var dirHistory: [String] = []
    @State private var showAddQuickDirAlert = false
    @State private var newQuickDirPath = ""
    @State private var newQuickDirLabel = ""

    init(
        session: String,
        mode: PickerMode = .singleFile,
        initialSelectedPaths: [String] = [],
        onSelect: @escaping (String) -> Void = { _ in },
        onSelectMultiple: (([String]) -> Void)? = nil
    ) {
        self.session = session
        self.mode = mode
        self.initialSelectedPaths = initialSelectedPaths
        self.onSelect = onSelect
        self.onSelectMultiple = onSelectMultiple
        let initialDir = (session.hasPrefix("ssh::") || session.hasPrefix("local::")) ? "/" : "/content"
        _currentPath = State(initialValue: initialDir)
        _selectedPaths = State(initialValue: initialSelectedPaths)
    }

    private var videoEntries: [FileEntry] {
        entries.filter { !$0.isDir && $0.isVideo }
    }

    private var isCurrentPinned: Bool {
        let norm = RemoteQuickDirStore.normalizePath(currentPath)
        return !norm.isEmpty && customQuickDirs.contains(where: { $0.path == norm })
    }

    private var excludedHistoryPaths: Set<String> {
        var set: Set<String> = ["/", "~"]
        for d in RemoteQuickDirStore.builtinDirs(for: session) {
            let p = RemoteQuickDirStore.normalizePath(d.path)
            if !p.isEmpty { set.insert(p) }
        }
        for d in customQuickDirs {
            let p = RemoteQuickDirStore.normalizePath(d.path)
            if !p.isEmpty { set.insert(p) }
        }
        return set
    }

    private var visibleDirHistory: [String] {
        let excluded = excludedHistoryPaths
        return dirHistory.filter { hp in
            let norm = RemoteQuickDirStore.normalizePath(hp)
            return !norm.isEmpty && !excluded.contains(norm)
        }
    }

    private var navigationTitleText: String {
        switch mode {
        case .singleFile: return "选择 VM 视频"
        case .multiFile: return "多选 VM 视频 (\(selectedPaths.count))"
        case .directory: return "选择 VM 目录"
        }
    }

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                VStack(spacing: 0) {
                    HStack(spacing: 8) {
                        Text(currentPath)
                            .font(.caption.monospaced())
                            .lineLimit(1)
                            .truncationMode(.head)
                            .foregroundStyle(.secondary)
                        Spacer()
                        if loading {
                            ProgressView()
                                .controlSize(.mini)
                                .transition(.opacity)
                        }
                        if currentPath != "/" {
                            Button {
                                triggerNavHaptic()
                                loadDirectory(parentPath(of: currentPath), direction: .backward)
                            } label: {
                                Label("上一级", systemImage: "arrow.up")
                                    .font(.caption)
                                    .lineLimit(1)
                            }
                            .buttonStyle(.bordered)
                            .controlSize(.small)
                            .fixedSize(horizontal: true, vertical: false)
                        }
                        if mode == .multiFile && !videoEntries.isEmpty {
                            Button("全选本目录") {
                                selectAllInDirectory()
                            }
                            .font(.caption)
                            .buttonStyle(.bordered)
                            .controlSize(.small)
                            .lineLimit(1)
                            .fixedSize(horizontal: true, vertical: false)
                        }
                    }
                    .padding(.horizontal)
                    .padding(.vertical, 8)
                    .background(Color(.secondarySystemGroupedBackground))

                    VStack(alignment: .leading, spacing: 6) {
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 6) {
                            Text("快捷")
                                .font(.caption2)
                                .foregroundStyle(.secondary)
                            ForEach(RemoteQuickDirStore.builtinDirs(for: session)) { q in
                                Button {
                                    triggerNavHaptic()
                                    loadDirectory(q.path, direction: .neutral)
                                } label: {
                                    Text(q.label)
                                        .font(.caption2.weight(.medium))
                                        .padding(.horizontal, 8)
                                        .padding(.vertical, 4)
                                        .background(currentPath == q.path ? Color.accentColor.opacity(0.18) : Color(.tertiarySystemGroupedBackground))
                                        .foregroundColor(currentPath == q.path ? .accentColor : .primary)
                                        .clipShape(Capsule())
                                }
                                .buttonStyle(.plain)
                            }
                            ForEach(customQuickDirs) { q in
                                Button {
                                    triggerNavHaptic()
                                    loadDirectory(q.path, direction: .neutral)
                                } label: {
                                    HStack(spacing: 3) {
                                        Image(systemName: "star.fill")
                                            .font(.caption2)
                                        Text(q.label)
                                    }
                                    .font(.caption2.weight(.medium))
                                    .padding(.horizontal, 8)
                                    .padding(.vertical, 4)
                                    .background(currentPath == q.path ? Color.orange.opacity(0.22) : Color.blue.opacity(0.14))
                                    .foregroundColor(currentPath == q.path ? .orange : .blue)
                                    .clipShape(Capsule())
                                }
                                .buttonStyle(.plain)
                                .contextMenu {
                                    Button("移除快捷目录", role: .destructive) {
                                        customQuickDirs = RemoteQuickDirStore.removeCustom(session: session, path: q.path)
                                    }
                                }
                            }
                            Button {
                                if isCurrentPinned {
                                    customQuickDirs = RemoteQuickDirStore.removeCustom(session: session, path: currentPath)
                                } else {
                                    customQuickDirs = RemoteQuickDirStore.addCustom(session: session, path: currentPath)
                                }
                            } label: {
                                Label(isCurrentPinned ? "已收藏" : "收藏当前", systemImage: isCurrentPinned ? "star.fill" : "star")
                                    .font(.caption2.weight(.medium))
                                    .padding(.horizontal, 8)
                                    .padding(.vertical, 4)
                                    .background(Color.orange.opacity(0.14))
                                    .foregroundColor(.orange)
                                    .clipShape(Capsule())
                            }
                            .buttonStyle(.plain)
                            Button {
                                newQuickDirPath = currentPath
                                newQuickDirLabel = ""
                                showAddQuickDirAlert = true
                            } label: {
                                Label("添加", systemImage: "plus")
                                    .font(.caption2.weight(.medium))
                                    .padding(.horizontal, 8)
                                    .padding(.vertical, 4)
                                    .background(Color(.tertiarySystemGroupedBackground))
                                    .foregroundColor(.accentColor)
                                    .clipShape(Capsule())
                            }
                            .buttonStyle(.plain)
                        }
                    }

                    if !visibleDirHistory.isEmpty {
                        ScrollView(.horizontal, showsIndicators: false) {
                            HStack(spacing: 6) {
                                Label("历史", systemImage: "clock.arrow.circlepath")
                                    .font(.caption2)
                                    .foregroundStyle(.secondary)
                                ForEach(visibleDirHistory, id: \.self) { hp in
                                    Button {
                                        triggerNavHaptic()
                                        loadDirectory(hp, direction: .neutral)
                                    } label: {
                                        Text(RemoteQuickDirStore.compactPath(hp))
                                            .font(.caption2.monospaced())
                                            .lineLimit(1)
                                            .padding(.horizontal, 7)
                                            .padding(.vertical, 3)
                                            .background(currentPath == hp ? Color.green.opacity(0.16) : Color(.tertiarySystemGroupedBackground))
                                            .foregroundColor(currentPath == hp ? .green : .secondary)
                                            .clipShape(Capsule())
                                    }
                                    .buttonStyle(.plain)
                                    .contextMenu {
                                        Button("添加到快捷目录") {
                                            customQuickDirs = RemoteQuickDirStore.addCustom(session: session, path: hp)
                                            dirHistory = RemoteQuickDirStore.removeHistory(session: session, path: hp)
                                        }
                                        Button("删除此历史记录", role: .destructive) {
                                            dirHistory = RemoteQuickDirStore.removeHistory(session: session, path: hp)
                                        }
                                    }
                                }
                                Button("清空") {
                                    dirHistory = RemoteQuickDirStore.clearHistory(session: session)
                                }
                                .font(.caption2)
                                .foregroundColor(.red)
                            }
                        }
                    }
                    }
                    .padding(.horizontal)
                    .padding(.vertical, 6)
                    .background(Color(.secondarySystemGroupedBackground).opacity(0.7))

                    if loading {
                        FileLoadingProgressStrip()
                            .transition(.opacity)
                    }
                }
                .animation(.easeInOut(duration: 0.16), value: loading)

                if !isTransitionLoading, let errorMsg {
                    RefreshableEmptyScrollView(onRefresh: { await loadDirectoryAsync(currentPath, direction: .neutral) }) {
                        VStack(spacing: 10) {
                            Text(errorMsg)
                                .font(.callout)
                                .foregroundStyle(.red)
                                .multilineTextAlignment(.center)
                                .padding(.horizontal)
                            Button("重试") {
                                loadDirectory(currentPath, direction: .neutral)
                            }
                            .buttonStyle(.bordered)
                        }
                        .padding(.vertical, 24)
                    }
                } else {
                    List {
                        if isTransitionLoading || (loading && entries.isEmpty) {
                            ForEach(0..<6, id: \.self) { idx in
                                FileSkeletonRow(index: idx)
                                    .allowsHitTesting(false)
                                    .offset(x: contentSlideOffset)
                                    .opacity(contentOpacity)
                            }
                        } else {
                            ForEach(sortedEntries) { entry in
                                if entry.isDir {
                                    HStack {
                                        Button {
                                            triggerNavHaptic()
                                            loadDirectory(entry.path, direction: .forward)
                                        } label: {
                                            HStack(spacing: 10) {
                                                Image(systemName: "folder.fill")
                                                    .foregroundStyle(.orange)
                                                Text(entry.name)
                                                    .foregroundStyle(.primary)
                                                Spacer()
                                                Image(systemName: "chevron.right")
                                                    .font(.caption)
                                                    .foregroundStyle(.tertiary)
                                            }
                                            .frame(maxWidth: .infinity, alignment: .leading)
                                            .contentShape(Rectangle())
                                        }
                                        .buttonStyle(.plain)
                                        .contentShape(Rectangle())

                                        if mode == .directory {
                                            Button("选定") {
                                                onSelect(entry.path)
                                                dismiss()
                                            }
                                            .font(.caption)
                                            .buttonStyle(.bordered)
                                            .controlSize(.mini)
                                            .lineLimit(1)
                                            .fixedSize(horizontal: true, vertical: false)
                                        }
                                    }
                                    .offset(x: contentSlideOffset)
                                    .opacity(contentOpacity)
                                } else if entry.isVideo {
                                    Button {
                                        handleVideoTap(entry)
                                    } label: {
                                        HStack(spacing: 10) {
                                            if mode == .multiFile {
                                                Image(systemName: selectedPaths.contains(entry.path) ? "checkmark.circle.fill" : "circle")
                                                    .foregroundStyle(selectedPaths.contains(entry.path) ? .blue : .secondary)
                                            } else {
                                                Image(systemName: "film")
                                                    .foregroundStyle(.blue)
                                            }
                                            VStack(alignment: .leading, spacing: 2) {
                                                Text(entry.name)
                                                    .foregroundStyle(mode == .directory ? .secondary : .primary)
                                                    .lineLimit(1)
                                                if let size = entry.size {
                                                    Text(DateFormatters.formatBytes(size))
                                                        .font(.caption2)
                                                        .foregroundStyle(.secondary)
                                                }
                                            }
                                            Spacer()
                                        }
                                        .frame(maxWidth: .infinity, alignment: .leading)
                                        .contentShape(Rectangle())
                                    }
                                    .buttonStyle(.plain)
                                    .contentShape(Rectangle())
                                    .disabled(mode == .directory)
                                    .offset(x: contentSlideOffset)
                                    .opacity(contentOpacity)
                                }
                            }
                        }
                    }
                    .listStyle(.plain)
                    .reliableRefreshable {
                        await loadDirectoryAsync(currentPath, direction: .neutral)
                    }
                    .overlay {
                        if !isTransitionLoading && !loading && sortedEntries.filter({ $0.isDir || $0.isVideo }).isEmpty {
                            VStack(spacing: 8) {
                                Image(systemName: "film.stack")
                                    .font(.largeTitle)
                                    .foregroundStyle(.secondary)
                                Text("暂无子目录或视频文件")
                                    .font(.callout)
                                    .foregroundStyle(.secondary)
                            }
                            .offset(x: contentSlideOffset)
                            .opacity(contentOpacity)
                        }
                    }
                }
            }
            .navigationTitle(navigationTitleText)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                }
                if mode == .multiFile || mode == .directory {
                    ToolbarItem(placement: .confirmationAction) {
                        switch mode {
                        case .multiFile:
                            Button("加入队列 (\(selectedPaths.count))") {
                                dirHistory = RemoteQuickDirStore.recordHistory(session: session, path: currentPath, excludePaths: excludedHistoryPaths)
                                onSelectMultiple?(selectedPaths)
                                dismiss()
                            }
                            .disabled(selectedPaths.isEmpty)
                        case .directory:
                            Button("选当前目录") {
                                dirHistory = RemoteQuickDirStore.recordHistory(session: session, path: currentPath, excludePaths: excludedHistoryPaths)
                                onSelect(currentPath)
                                dismiss()
                            }
                        case .singleFile:
                            EmptyView()
                        }
                    }
                }
            }
            .onAppear {
                customQuickDirs = RemoteQuickDirStore.loadCustom(session: session)
                dirHistory = RemoteQuickDirStore.loadHistory(session: session)
                if entries.isEmpty {
                    loadDirectory(currentPath)
                }
            }
            .alert("添加快捷目录", isPresented: $showAddQuickDirAlert) {
                TextField("目录路径（如 /content/videos 或 ~/work）", text: $newQuickDirPath)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("显示名称（可选）", text: $newQuickDirLabel)
                Button("保存") {
                    customQuickDirs = RemoteQuickDirStore.addCustom(
                        session: session,
                        path: newQuickDirPath,
                        label: newQuickDirLabel
                    )
                }
                Button("取消", role: .cancel) {}
            } message: {
                Text("快捷目录与历史记录按节点独立保存。")
            }
        }
    }

    private var sortedEntries: [FileEntry] {
        entries
            .filter { $0.isDir || $0.isVideo }
            .sorted { lhs, rhs in
                if lhs.isDir != rhs.isDir {
                    return lhs.isDir
                }
                return lhs.name.localizedStandardCompare(rhs.name) == .orderedAscending
            }
    }

    private func handleVideoTap(_ entry: FileEntry) {
        switch mode {
        case .singleFile:
            dirHistory = RemoteQuickDirStore.recordHistory(session: session, path: currentPath, excludePaths: excludedHistoryPaths)
            onSelect(entry.path)
            dismiss()
        case .multiFile:
            if let idx = selectedPaths.firstIndex(of: entry.path) {
                selectedPaths.remove(at: idx)
            } else {
                selectedPaths.append(entry.path)
            }
        case .directory:
            break
        }
    }

    private func selectAllInDirectory() {
        var existing = Set(selectedPaths)
        for entry in videoEntries where !existing.contains(entry.path) {
            selectedPaths.append(entry.path)
            existing.insert(entry.path)
        }
    }

    private func parentPath(of path: String) -> String {
        let trimmed = path.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        if trimmed.isEmpty { return "/" }
        let parts = trimmed.split(separator: "/").dropLast()
        return parts.isEmpty ? "/" : "/" + parts.joined(separator: "/")
    }

    private func triggerNavHaptic() {
        UIImpactFeedbackGenerator(style: .light).impactOccurred()
    }

    private func animateDirectoryTransition(_ direction: FileNavDirection) {
        if reduceMotion || direction == .neutral {
            contentSlideOffset = 0
            contentOpacity = 0.0
            withAnimation(.easeOut(duration: 0.20)) {
                contentOpacity = 1.0
            }
            return
        }
        contentSlideOffset = direction == .forward ? 22 : -22
        contentOpacity = 0.0
        withAnimation(.spring(response: 0.30, dampingFraction: 1.0)) {
            contentSlideOffset = 0
            contentOpacity = 1.0
        }
    }

    private func loadDirectory(_ path: String, direction: FileNavDirection = .neutral) {
        Task {
            await loadDirectoryAsync(path, direction: direction)
        }
    }

    @MainActor
    private func loadDirectoryAsync(_ path: String, direction: FileNavDirection = .neutral) async {
        loadGeneration += 1
        let gen = loadGeneration
        let isDifferentDir = (path != currentPath) || entries.isEmpty

        if isDifferentDir {
            currentPath = path
            isTransitionLoading = true
            loading = true
            errorMsg = nil
            animateDirectoryTransition(direction)
        } else {
            withAnimation(.easeInOut(duration: 0.16)) {
                loading = true
                errorMsg = nil
            }
        }

        defer {
            if gen == loadGeneration {
                withAnimation(.easeOut(duration: 0.18)) {
                    loading = false
                    isTransitionLoading = false
                }
            }
        }

        do {
            let res = try await store.api.listFiles(session: session, path: path, detail: true)
            guard gen == loadGeneration else { return }
            withAnimation(.easeOut(duration: 0.20)) {
                currentPath = res.path
                entries = res.entries
                isTransitionLoading = false
            }
        } catch {
            guard gen == loadGeneration else { return }
            if !error.isRequestCancellation {
                errorMsg = error.localizedDescription
                withAnimation(.easeOut(duration: 0.18)) {
                    isTransitionLoading = false
                }
            }
        }
    }
}
