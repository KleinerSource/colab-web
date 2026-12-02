import SwiftUI

struct RemoteVideoPickerSheet: View {
    enum PickerMode {
        case singleFile
        case multiFile
        case directory
    }

    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    let session: String
    let mode: PickerMode
    let initialSelectedPaths: [String]
    let onSelect: (String) -> Void
    let onSelectMultiple: (([String]) -> Void)?

    @State private var currentPath = "/content"
    @State private var entries: [FileEntry] = []
    @State private var loading = false
    @State private var errorMsg: String?
    @State private var selectedPaths: [String] = []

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
        _selectedPaths = State(initialValue: initialSelectedPaths)
    }

    private var videoEntries: [FileEntry] {
        entries.filter { !$0.isDir && $0.isVideo }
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
                HStack(spacing: 8) {
                    Text(currentPath)
                        .font(.caption.monospaced())
                        .lineLimit(1)
                        .truncationMode(.head)
                        .foregroundStyle(.secondary)
                    Spacer()
                    if currentPath != "/" {
                        Button {
                            loadDirectory(parentPath(of: currentPath))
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

                if loading && entries.isEmpty {
                    Spacer()
                    ProgressView("加载目录...")
                    Spacer()
                } else if let errorMsg {
                    RefreshableEmptyScrollView(onRefresh: { await loadDirectoryAsync(currentPath) }) {
                        VStack(spacing: 10) {
                            Text(errorMsg)
                                .font(.callout)
                                .foregroundStyle(.red)
                                .multilineTextAlignment(.center)
                                .padding(.horizontal)
                            Button("重试") {
                                loadDirectory(currentPath)
                            }
                            .buttonStyle(.bordered)
                        }
                        .padding(.vertical, 24)
                    }
                } else {
                    List {
                        ForEach(sortedEntries) { entry in
                            if entry.isDir {
                                HStack {
                                    Button {
                                        loadDirectory(entry.path)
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
                                    }
                                    .buttonStyle(.plain)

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
                                                Text(ByteCountFormatter.string(fromByteCount: size, countStyle: .file))
                                                    .font(.caption2)
                                                    .foregroundStyle(.secondary)
                                            }
                                        }
                                        Spacer()
                                    }
                                }
                                .buttonStyle(.plain)
                                .disabled(mode == .directory)
                            }
                        }
                    }
                    .listStyle(.plain)
                    .reliableRefreshable {
                        await loadDirectoryAsync(currentPath)
                    }
                    .overlay {
                        if sortedEntries.filter({ $0.isDir || $0.isVideo }).isEmpty && !loading {
                            VStack(spacing: 8) {
                                Image(systemName: "film.stack")
                                    .font(.largeTitle)
                                    .foregroundStyle(.secondary)
                                Text("暂无子目录或视频文件")
                                    .font(.callout)
                                    .foregroundStyle(.secondary)
                            }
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
                                onSelectMultiple?(selectedPaths)
                                dismiss()
                            }
                            .disabled(selectedPaths.isEmpty)
                        case .directory:
                            Button("选当前目录") {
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
                if entries.isEmpty {
                    loadDirectory(currentPath)
                }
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

    private func loadDirectory(_ path: String) {
        Task {
            await loadDirectoryAsync(path)
        }
    }

    @MainActor
    private func loadDirectoryAsync(_ path: String) async {
        loading = true
        errorMsg = nil
        do {
            let res = try await store.api.listFiles(session: session, path: path, detail: true)
            currentPath = res.path
            entries = res.entries
            loading = false
        } catch {
            if !error.isRequestCancellation {
                errorMsg = error.localizedDescription
            }
            loading = false
        }
    }
}
