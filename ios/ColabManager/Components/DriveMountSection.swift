import SwiftUI
import UIKit

struct DriveMountSection: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.openURL) private var openURL

    let session: String
    var mountPath: String = "/content/drive"
    var mounted: Bool = false
    var onMounted: ((String) -> Void)? = nil

    @State private var mountState: DriveMountState?
    @State private var isBusy = false
    @State private var pollTask: Task<Void, Never>?

    private var isRunning: Bool {
        guard let stage = mountState?.stage else { return false }
        return stage == "starting" || stage == "awaiting_auth" || stage == "mounting"
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Button {
                    Task { await startMount() }
                } label: {
                    HStack(spacing: 6) {
                        if isBusy || mountState?.stage == "starting" || mountState?.stage == "mounting" {
                            ProgressView()
                                .controlSize(.small)
                        } else {
                            Image(systemName: "externaldrive.badge.icloud")
                        }
                        Text(mounted ? "重新验证 / 挂载 Drive" : "一键挂载 Google Drive")
                            .fontWeight(.semibold)
                    }
                }
                .disabled(isBusy || isRunning || session.isEmpty)

                if isRunning {
                    Button("取消", role: .destructive) {
                        Task { await cancelMount() }
                    }
                    .font(.caption.weight(.medium))
                }
            }

            if mountState?.stage == "awaiting_auth", let authUrl = mountState?.authUrl, !authUrl.isEmpty {
                VStack(alignment: .leading, spacing: 8) {
                    Text("需要 Google Drive 授权（两步完成）")
                        .font(.caption.weight(.semibold))
                        .foregroundColor(.blue)
                    HStack(spacing: 8) {
                        Button("1. 打开授权页") {
                            if let url = URL(string: authUrl) {
                                openURL(url)
                            }
                        }
                        .buttonStyle(.borderedProminent)
                        .controlSize(.small)

                        Button("复制链接") {
                            UIPasteboard.general.string = authUrl
                            store.showToast(.success, title: "已复制授权链接")
                        }
                        .buttonStyle(.bordered)
                        .controlSize(.small)

                        Button("2. 我已授权") {
                            Task { await confirmMount() }
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(.green)
                        .controlSize(.small)
                        .disabled(isBusy)
                    }
                }
                .padding(10)
                .background(Color.blue.opacity(0.08))
                .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
            }

            if mountState?.stage == "starting" || mountState?.stage == "mounting" {
                HStack(spacing: 6) {
                    ProgressView()
                        .controlSize(.small)
                    Text(
                        mountState?.stage == "starting"
                            ? "正在发起 drive.mount('\(mountPath)')..."
                            : "正在写入凭证并完成挂载..."
                    )
                    .font(.caption)
                    .foregroundColor(.blue)
                }
            }

            if mountState?.stage == "succeeded" {
                Text("已成功挂载到 \(mountState?.mountPath ?? mountPath)")
                    .font(.caption)
                    .foregroundColor(.green)
            }

            if mountState?.stage == "failed", let err = mountState?.error, !err.isEmpty {
                Text("挂载失败：\(err)")
                    .font(.caption)
                    .foregroundColor(.red)
            }
        }
        .onAppear {
            Task { await loadStatus() }
        }
        .onChange(of: session) { _ in
            stopPoll()
            mountState = nil
            Task { await loadStatus() }
        }
        .onDisappear {
            stopPoll()
        }
    }

    private func stopPoll() {
        pollTask?.cancel()
        pollTask = nil
    }

    @MainActor
    private func loadStatus() async {
        guard !session.isEmpty else { return }
        if let state = try? await store.api.driveMountStatus(session: session) {
            mountState = state
        }
    }

    @MainActor
    private func startMount() async {
        guard !session.isEmpty else { return }
        isBusy = true
        defer { isBusy = false }
        do {
            let state = try await store.api.startDriveMount(session: session, mountPath: mountPath)
            mountState = state
            if state.stage == "succeeded" {
                store.showToast(.success, title: "Google Drive 已挂载到 \(state.mountPath)")
                onMounted?(state.mountPath)
            } else if state.stage == "starting" || state.stage == "awaiting_auth" || state.stage == "mounting" {
                startPoll()
            }
        } catch {
            store.showToast(.error, title: "启动挂载失败", detail: error.localizedDescription)
        }
    }

    @MainActor
    private func confirmMount() async {
        guard !session.isEmpty else { return }
        isBusy = true
        defer { isBusy = false }
        do {
            let state = try await store.api.confirmDriveMount(session: session)
            mountState = state
            if state.stage == "succeeded" {
                stopPoll()
                store.showToast(.success, title: "Google Drive 已挂载到 \(state.mountPath)")
                onMounted?(state.mountPath)
            } else {
                startPoll()
            }
        } catch {
            store.showToast(.error, title: "确认挂载失败", detail: error.localizedDescription)
        }
    }

    @MainActor
    private func cancelMount() async {
        stopPoll()
        guard !session.isEmpty else { return }
        if let state = try? await store.api.cancelDriveMount(session: session) {
            mountState = state
        }
    }

    private func startPoll() {
        stopPoll()
        pollTask = Task {
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 1_200_000_000)
                if Task.isCancelled { break }
                guard let state = try? await store.api.driveMountStatus(session: session) else { continue }
                await MainActor.run {
                    self.mountState = state
                }
                if state.stage == "succeeded" {
                    await MainActor.run {
                        self.store.showToast(.success, title: "Google Drive 已挂载到 \(state.mountPath)")
                        self.onMounted?(state.mountPath)
                    }
                    break
                } else if state.stage == "failed" || state.stage == "cancelled" || state.stage == "idle" {
                    if state.stage == "failed", let err = state.error, !err.isEmpty {
                        await MainActor.run {
                            self.store.showToast(.error, title: "Google Drive 挂载失败", detail: err)
                        }
                    }
                    break
                }
            }
        }
    }
}
