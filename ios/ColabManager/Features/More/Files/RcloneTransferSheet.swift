import SwiftUI

struct PendingRcloneTransferDraft: Identifiable {
    let id = UUID()
    let direction: String // "local_to_rclone" | "rclone_to_local" | "rclone_to_rclone"
    let op: String        // "copy" | "move"
    let sourceDir: String
    let destDir: String
    let items: [RcloneTransferSourceInput]
    let presets: [String]
}

struct RcloneTransferConfirmSheet: View {
    @Environment(\.dismiss) private var dismiss

    let draft: PendingRcloneTransferDraft
    let onSubmit: (_ op: String, _ overwrite: Bool, _ destDir: String) async -> Bool

    @State private var op: String
    @State private var overwrite = false
    @State private var destDir: String
    @State private var submitting = false

    init(
        draft: PendingRcloneTransferDraft,
        onSubmit: @escaping (_ op: String, _ overwrite: Bool, _ destDir: String) async -> Bool
    ) {
        self.draft = draft
        self.onSubmit = onSubmit
        _op = State(initialValue: draft.op)
        _destDir = State(initialValue: draft.destDir)
    }

    private var titleText: String {
        switch draft.direction {
        case "local_to_rclone": return "复制到 rclone 云盘"
        case "rclone_to_local": return "复制到节点本地"
        default: return "云盘间传输"
        }
    }

    var body: some View {
        NavigationStack {
            Form {
                Section("传输内容 (\(draft.items.count) 项)") {
                    ForEach(draft.items.prefix(6)) { item in
                        HStack(spacing: 8) {
                            Image(systemName: item.isDir ? "folder.fill" : "doc")
                                .foregroundColor(item.isDir ? .orange : .accentColor)
                            Text(item.name ?? (item.path as NSString).lastPathComponent)
                                .font(.caption.monospaced())
                                .lineLimit(1)
                        }
                    }
                    if draft.items.count > 6 {
                        Text("另有 \(draft.items.count - 6) 项...")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }

                Section(draft.direction == "rclone_to_local" ? "本地目标目录" : "rclone 云盘目标目录") {
                    TextField(
                        draft.direction == "rclone_to_local" ? "/content" : "gdrive:Jasna/inputs",
                        text: $destDir
                    )
                    .font(.subheadline.monospaced())
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()

                    if !draft.presets.isEmpty {
                        ScrollView(.horizontal, showsIndicators: false) {
                            HStack(spacing: 6) {
                                ForEach(draft.presets, id: \.self) { preset in
                                    Button(preset) {
                                        destDir = preset
                                    }
                                    .font(.caption2.monospaced())
                                    .padding(.horizontal, 8)
                                    .padding(.vertical, 5)
                                    .background(Color.secondary.opacity(0.14), in: Capsule())
                                    .buttonStyle(.plain)
                                }
                            }
                            .padding(.vertical, 2)
                        }
                    }
                }

                Section("传输选项") {
                    Picker("操作方式", selection: $op) {
                        Text("复制 (保留源文件)").tag("copy")
                        Text("移动 (成功后删除源)").tag("move")
                    }
                    .pickerStyle(.segmented)

                    Toggle("覆盖目标目录中已存在的同名文件", isOn: $overwrite)
                }
            }
            .navigationTitle(titleText)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                        .disabled(submitting)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(submitting ? "提交中..." : "开始传输") {
                        let trimmed = destDir.trimmingCharacters(in: .whitespacesAndNewlines)
                        guard !trimmed.isEmpty else { return }
                        submitting = true
                        Task {
                            let ok = await onSubmit(op, overwrite, trimmed)
                            submitting = false
                            if ok {
                                dismiss()
                            }
                        }
                    }
                    .disabled(submitting || destDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
        }
    }
}

struct RcloneTransferQueueSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    let session: String
    @Binding var transfers: [RcloneTransferJob]
    let onRefresh: () async -> Void
    let onRetry: (RcloneTransferJob) async -> Void

    @State private var selectedLogJob: RcloneTransferJob?
    @State private var logLines: [String] = []
    @State private var loadingLogs = false

    private var hasTerminal: Bool {
        transfers.contains { !$0.isActive }
    }

    var body: some View {
        NavigationStack {
            List {
                if transfers.isEmpty {
                    VStack(spacing: 8) {
                        Image(systemName: "arrow.left.arrow.right.circle")
                            .font(.largeTitle)
                            .foregroundStyle(.secondary)
                        Text("暂无双向传输记录")
                            .font(.subheadline.weight(.medium))
                        Text("在「节点文件」或「rclone 云盘」长按条目或多选后，即可复制到对侧目录。")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .multilineTextAlignment(.center)
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 32)
                    .listRowBackground(Color.clear)
                } else {
                    ForEach(transfers) { job in
                        transferRow(job)
                    }
                }
            }
            .navigationTitle("双向传输队列")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
                ToolbarItem(placement: .navigationBarTrailing) {
                    HStack(spacing: 12) {
                        if hasTerminal {
                            Button("清除已结束") {
                                Task { await clearCompleted() }
                            }
                            .font(.caption)
                        }
                        Button {
                            Task { await onRefresh() }
                        } label: {
                            Image(systemName: "arrow.clockwise")
                        }
                    }
                }
            }
            .sheet(item: $selectedLogJob) { job in
                NavigationStack {
                    ScrollView {
                        Text(loadingLogs && logLines.isEmpty ? "正在加载日志..." : (logLines.isEmpty ? "暂无日志输出" : logLines.joined(separator: "\n")))
                            .font(.caption2.monospaced())
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(12)
                            .textSelection(.enabled)
                    }
                    .navigationTitle("传输日志 · \(job.id)")
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar {
                        ToolbarItem(placement: .cancellationAction) {
                            Button("关闭") { selectedLogJob = nil }
                        }
                        ToolbarItem(placement: .navigationBarTrailing) {
                            Button {
                                Task { await loadLogs(for: job) }
                            } label: {
                                Image(systemName: "arrow.clockwise")
                            }
                        }
                    }
                }
            }
        }
    }

    private func transferRow(_ job: RcloneTransferJob) -> some View {
        let primary = job.items.first?.name ?? "\(job.total) 项"
        let title = job.items.count > 1 ? "\(primary) 等 \(job.items.count) 项" : primary
        let badge = stageBadgeMeta(job.stage)

        return VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                StatusBadge(text: job.directionLabel, color: job.direction == "local_to_rclone" ? .green : .blue, compact: true)
                StatusBadge(text: job.op == "move" ? "移动" : "复制", color: .secondary, compact: true)
                StatusBadge(text: badge.label, color: badge.color, compact: true)
                Spacer()
                Text("\(job.completed)/\(job.total)")
                    .font(.caption.monospaced())
                    .foregroundStyle(.secondary)
            }

            Text(title)
                .font(.subheadline.monospaced().weight(.semibold))
                .lineLimit(1)

            Text("→ \(job.destDir)")
                .font(.caption.monospaced())
                .foregroundStyle(.secondary)
                .lineLimit(1)

            ProgressView(value: min(1.0, max(0.0, job.progress / 100.0)))
                .tint(badge.color)

            HStack(spacing: 8) {
                Text("\(Int(job.progress.rounded()))%")
                    .font(.caption2.monospaced().weight(.semibold))
                if job.isActive, let speed = job.speedText, !speed.isEmpty {
                    Text(speed)
                        .font(.caption2.monospaced())
                        .foregroundColor(.green)
                }
                if job.isActive, let eta = job.etaText, !eta.isEmpty {
                    Text("ETA \(eta)")
                        .font(.caption2.monospaced())
                        .foregroundStyle(.secondary)
                }
                Spacer()
                Button("日志") {
                    selectedLogJob = job
                    Task { await loadLogs(for: job) }
                }
                .font(.caption2)
                .buttonStyle(.bordered)

                if job.isActive {
                    Button("取消", role: .destructive) {
                        Task { await cancelJob(job.id) }
                    }
                    .font(.caption2)
                    .buttonStyle(.bordered)
                } else {
                    if job.canRetry {
                        Button("重试") {
                            Task { await onRetry(job) }
                        }
                        .font(.caption2)
                        .buttonStyle(.bordered)
                    }
                    Button(role: .destructive) {
                        Task { await deleteJob(job.id) }
                    } label: {
                        Image(systemName: "trash")
                            .font(.caption2)
                    }
                    .buttonStyle(.bordered)
                }
            }

            if let err = job.error, !err.isEmpty {
                Text(err)
                    .font(.caption2)
                    .foregroundColor(.red)
            }
        }
        .padding(.vertical, 4)
    }

    private func stageBadgeMeta(_ stage: String) -> (label: String, color: Color) {
        switch stage {
        case "queued": return ("排队中", .secondary)
        case "running": return ("传输中", .orange)
        case "succeeded": return ("已完成", .green)
        case "partial": return ("部分完成", .orange)
        case "cancelled": return ("已取消", .gray)
        default: return ("失败", .red)
        }
    }

    private func loadLogs(for job: RcloneTransferJob) async {
        loadingLogs = true
        defer { loadingLogs = false }
        do {
            let res = try await store.api.jasnaRcloneTransferLogs(session: session, transferId: job.id, tail: 300)
            logLines = res.lines
        } catch {
            store.showToast(.error, title: "读取日志失败", detail: error.localizedDescription)
        }
    }

    private func cancelJob(_ id: String) async {
        do {
            try await store.api.jasnaCancelRcloneTransfer(session: session, transferId: id)
            await onRefresh()
        } catch {
            store.showToast(.error, title: "取消失败", detail: error.localizedDescription)
        }
    }

    private func deleteJob(_ id: String) async {
        do {
            try await store.api.jasnaDeleteRcloneTransfer(session: session, transferId: id)
            transfers.removeAll { $0.id == id }
        } catch {
            store.showToast(.error, title: "删除记录失败", detail: error.localizedDescription)
        }
    }

    private func clearCompleted() async {
        do {
            try await store.api.jasnaClearRcloneTransfers(session: session)
            transfers.removeAll { !$0.isActive }
        } catch {
            store.showToast(.error, title: "清理失败", detail: error.localizedDescription)
        }
    }
}
