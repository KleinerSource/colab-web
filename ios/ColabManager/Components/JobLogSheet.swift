import Photos
import SwiftUI

struct JobLogSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    let jobId: String
    var onJobUpdated: ((Job) -> Void)? = nil

    @State private var job: Job?
    @State private var logs: [LogLine] = []
    @State private var streamError: String?
    @State private var streamTask: Task<Void, Never>?
    @State private var actionBusy = false
    @State private var shareItem: ShareSheetItem?
    @State private var previewImage: UIImage?
    @State private var showImagePreview = false

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                if let job = job {
                    headerCard(job)
                } else {
                    HStack(spacing: 8) {
                        ProgressView()
                        Text("正在连接任务流...")
                            .font(.subheadline)
                            .foregroundColor(.secondary)
                    }
                    .padding()
                }

                if let streamError = streamError {
                    Text(streamError)
                        .font(.caption)
                        .foregroundColor(.red)
                        .padding(.horizontal)
                        .padding(.bottom, 6)
                }

                Divider()

                ScrollViewReader { proxy in
                    ScrollView {
                        LazyVStack(alignment: .leading, spacing: 4) {
                            if logs.isEmpty {
                                Text("等待日志输出...")
                                    .font(.caption.monospaced())
                                    .foregroundColor(.secondary)
                                    .padding()
                            } else {
                                ForEach(logs) { line in
                                    HStack(alignment: .top, spacing: 6) {
                                        Text(line.text)
                                            .font(.system(size: 12, design: .monospaced))
                                            .foregroundColor(colorForStream(line.stream))
                                            .textSelection(.enabled)
                                    }
                                    .frame(maxWidth: .infinity, alignment: .leading)
                                    .id(line.seq)
                                }
                            }
                        }
                        .padding(12)
                        .background(AlwaysBounceVerticalAnchor())
                    }
                    .alwaysBounceVertically()
                    .reliableRefreshable {
                        await refreshJobSnapshot()
                    }
                    .background(Color(UIColor.secondarySystemBackground))
                    .onChange(of: logs.count) { _ in
                        if let last = logs.last {
                            withAnimation(.easeOut(duration: 0.15)) {
                                proxy.scrollTo(last.seq, anchor: .bottom)
                            }
                        }
                    }
                }

                if let artifacts = job?.artifacts, !artifacts.isEmpty {
                    Divider()
                    artifactsBar(artifacts)
                }
            }
            .navigationTitle(job?.title.isEmpty == false ? (job?.title ?? "任务日志") : "任务日志")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
                ToolbarItemGroup(placement: .primaryAction) {
                    if let job = job, job.isActive {
                        if job.status == "retrying" {
                            Button {
                                Task { await retryNow() }
                            } label: {
                                Label("立即重试", systemImage: "forward.fill")
                            }
                            .disabled(actionBusy)
                        }
                        Button(role: .destructive) {
                            Task { await cancelJob() }
                        } label: {
                            Label("取消", systemImage: "stop.circle")
                        }
                        .disabled(actionBusy)
                    }
                }
            }
            .sheet(item: $shareItem) { item in
                ActivityViewController(activityItems: [item.url])
            }
            .sheet(isPresented: $showImagePreview) {
                if let img = previewImage {
                    ImageArtifactPreviewSheet(image: img)
                }
            }
            .task {
                await startStreaming()
            }
            .onDisappear {
                streamTask?.cancel()
            }
        }
    }

    private func headerCard(_ job: Job) -> some View {
        let meta = StatusBadge.forJobStatus(job.status)
        return VStack(alignment: .leading, spacing: 8) {
            HStack {
                StatusBadge(text: meta.label, color: meta.color, icon: meta.icon)
                if let session = job.session, !session.isEmpty {
                    StatusBadge(text: session, color: .secondary, icon: "server.rack")
                }
                if let attempt = job.attempt, attempt > 0 {
                    let maxText = (job.maxRetries ?? 0) > 0 ? "/\(job.maxRetries ?? 0)" : ""
                    StatusBadge(text: "第\(attempt)\(maxText)次", color: .orange)
                }
                Spacer()
                Text("行数 \(logs.count)")
                    .font(.caption2.monospacedDigit())
                    .foregroundColor(.secondary)
            }

            if let err = job.error, !err.isEmpty {
                Text(err)
                    .font(.caption)
                    .foregroundColor(.red)
                    .lineLimit(3)
            }
            if let hint = job.hint, !hint.isEmpty {
                Text("提示：\(hint)")
                    .font(.caption)
                    .foregroundColor(.orange)
            }
            if job.status == "retrying", let nextRetry = job.nextRetryAt {
                Text("下次自动重试：\(DateFormatters.formatRelative(nextRetry))")
                    .font(.caption)
                    .foregroundColor(.orange)
            }
        }
        .padding(12)
    }

    private func artifactsBar(_ artifacts: [Artifact]) -> some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 10) {
                ForEach(artifacts) { art in
                    Button {
                        Task { await openArtifact(art) }
                    } label: {
                        HStack(spacing: 6) {
                            Image(systemName: art.isImage ? "photo" : "doc.fill")
                            Text(art.name)
                                .lineLimit(1)
                            Text("(\(DateFormatters.formatBytes(art.size)))")
                                .foregroundColor(.secondary)
                        }
                        .font(.caption.weight(.medium))
                        .padding(.horizontal, 10)
                        .padding(.vertical, 7)
                        .background(Color.accentColor.opacity(0.12))
                        .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 10)
        }
    }

    private func colorForStream(_ stream: String) -> Color {
        switch stream {
        case "stderr": return .red
        case "system": return .orange
        default: return .primary
        }
    }

    private func refreshJobSnapshot() async {
        if let detail = try? await store.api.getJob(jobId) {
            job = detail.job
            logs = detail.logs
            onJobUpdated?(detail.job)
            if detail.job.isActive {
                await startStreaming()
            }
        }
    }

    private func startStreaming() async {
        streamTask?.cancel()
        streamError = nil

        if let detail = try? await store.api.getJob(jobId) {
            job = detail.job
            logs = detail.logs
            onJobUpdated?(detail.job)
            if !detail.job.isActive {
                return
            }
        }

        let afterSeq = logs.last?.seq ?? 0
        guard let req = try? store.api.jobStreamRequest(jobId: jobId, after: afterSeq) else {
            streamError = "无法构造日志流请求"
            return
        }

        streamTask = Task {
            do {
                for try await event in SSEClient.streamJob(request: req) {
                    if Task.isCancelled { break }
                    switch event {
                    case .status(let j):
                        job = j
                        onJobUpdated?(j)
                    case .log(let line):
                        if !logs.contains(where: { $0.seq == line.seq }) {
                            logs.append(line)
                        }
                    case .done(let j):
                        job = j
                        onJobUpdated?(j)
                        await store.refreshJobsOnly()
                    }
                }
            } catch {
                if !Task.isCancelled {
                    streamError = error.localizedDescription
                }
            }
        }
    }

    private func cancelJob() async {
        actionBusy = true
        defer { actionBusy = false }
        do {
            try await store.api.cancelJob(jobId)
            store.showToast(.info, title: "已发送取消指令")
            await store.refreshJobsOnly()
        } catch {
            store.showToast(.error, title: "取消失败", detail: error.localizedDescription)
        }
    }

    private func retryNow() async {
        actionBusy = true
        defer { actionBusy = false }
        do {
            try await store.api.retryJobNow(jobId)
            store.showToast(.info, title: "已触发立即重试")
            await refreshJobSnapshot()
            await store.refreshJobsOnly()
        } catch {
            store.showToast(.error, title: "触发失败", detail: error.localizedDescription)
        }
    }

    private func openArtifact(_ art: Artifact) async {
        do {
            let localURL = try await store.api.downloadArtifact(artifact: art)
            if art.isImage, let data = try? Data(contentsOf: localURL), let img = UIImage(data: data) {
                previewImage = img
                showImagePreview = true
            } else {
                shareItem = ShareSheetItem(url: localURL)
            }
        } catch {
            store.showToast(.error, title: "获取产物失败", detail: error.localizedDescription)
        }
    }
}

struct ImageArtifactPreviewSheet: View {
    @Environment(\.dismiss) private var dismiss
    @EnvironmentObject private var store: AppStore
    let image: UIImage
    @State private var shareImageURL: ShareSheetItem?

    var body: some View {
        NavigationStack {
            GeometryReader { geo in
                ScrollView([.horizontal, .vertical]) {
                    Image(uiImage: image)
                        .resizable()
                        .scaledToFit()
                        .frame(width: geo.size.width, height: geo.size.height)
                }
            }
            .background(Color.black)
            .navigationTitle("绘图预览")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
                ToolbarItemGroup(placement: .primaryAction) {
                    Button {
                        saveToPhotos()
                    } label: {
                        Label("存入相册", systemImage: "square.and.arrow.down")
                    }
                    Button {
                        sharePNG()
                    } label: {
                        Label("分享", systemImage: "square.and.arrow.up")
                    }
                }
            }
            .sheet(item: $shareImageURL) { item in
                ActivityViewController(activityItems: [item.url])
            }
        }
    }

    private func saveToPhotos() {
        PHPhotoLibrary.requestAuthorization(for: .addOnly) { status in
            DispatchQueue.main.async {
                guard status == .authorized || status == .limited else {
                    store.showToast(.warning, title: "需要相册写入权限")
                    return
                }
                UIImageWriteToSavedPhotosAlbum(image, nil, nil, nil)
                store.showToast(.success, title: "已保存到相册")
            }
        }
    }

    private func sharePNG() {
        guard let data = image.pngData() else { return }
        let url = FileManager.default.temporaryDirectory.appendingPathComponent("plot_\(UUID().uuidString).png")
        try? data.write(to: url)
        shareImageURL = ShareSheetItem(url: url)
    }
}
