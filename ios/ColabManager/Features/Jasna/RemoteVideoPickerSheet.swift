import SwiftUI

struct RemoteVideoPickerSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    let session: String
    let onSelect: (String) -> Void

    @State private var currentPath = "/content"
    @State private var entries: [FileEntry] = []
    @State private var loading = false
    @State private var errorMsg: String?

    var body: some View {
        NavigationStack {
            List {
                if currentPath != "/" {
                    Button {
                        let parent = (currentPath as NSString).deletingLastPathComponent
                        Task { await loadDir(parent.isEmpty ? "/" : parent) }
                    } label: {
                        Label(".. 返回上一级", systemImage: "arrow.up.doc")
                    }
                }

                if loading {
                    HStack {
                        ProgressView()
                        Text("正在读取目录...")
                            .foregroundColor(.secondary)
                    }
                } else if let err = errorMsg {
                    Text(err)
                        .font(.caption)
                        .foregroundColor(.red)
                } else if entries.isEmpty {
                    Text("当前目录为空")
                        .foregroundColor(.secondary)
                } else {
                    ForEach(entries) { entry in
                        Button {
                            if entry.isDir {
                                Task { await loadDir(entry.path) }
                            } else {
                                onSelect(entry.path)
                                dismiss()
                            }
                        } label: {
                            HStack(spacing: 10) {
                                Image(systemName: entry.isDir ? "folder.fill" : (entry.isVideo ? "film.fill" : "doc"))
                                    .foregroundColor(entry.isDir ? .accentColor : (entry.isVideo ? .green : .secondary))
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(entry.name)
                                        .foregroundColor(.primary)
                                        .lineLimit(1)
                                    if !entry.isDir {
                                        Text(DateFormatters.formatBytes(entry.size))
                                            .font(.caption2)
                                            .foregroundColor(.secondary)
                                    }
                                }
                                Spacer()
                                if entry.isDir {
                                    Image(systemName: "chevron.right")
                                        .font(.caption)
                                        .foregroundColor(.secondary)
                                }
                            }
                        }
                    }
                }
            }
            .navigationTitle("选择 VM 视频")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                }
                ToolbarItem(placement: .navigationBarTrailing) {
                    Button {
                        Task { await loadDir(currentPath) }
                    } label: {
                        Image(systemName: "arrow.clockwise")
                    }
                }
            }
            .task {
                await loadDir("/content")
            }
        }
    }

    private func loadDir(_ path: String) async {
        loading = true
        errorMsg = nil
        defer { loading = false }
        do {
            let res = try await store.api.listFiles(session: session, path: path, detail: true)
            currentPath = res.path
            entries = res.entries.sorted { a, b in
                if a.isDir != b.isDir { return a.isDir }
                if a.isVideo != b.isVideo { return a.isVideo }
                return a.name.localizedStandardCompare(b.name) == .orderedAscending
            }
        } catch {
            errorMsg = error.localizedDescription
        }
    }
}
