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
    @State private var notifiedMountID: String?

    private func isActiveStage(_ stage: String?) -> Bool {
        guard let stage else { return false }
        return stage == "starting" || stage == "awaiting_auth" || stage == "mounting"
    }

    private var isRunning: Bool {
        isActiveStage(mountState?.stage)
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
                    Text("需要 Google Drive 授权（完成后自动继续）")
                        .font(.caption.weight(.semibold))
                        .foregroundColor(.blue)
                    HStack(spacing: 6) {
                        ProgressView()
                            .controlSize(.mini)
                        Text("正在自动监听授权状态，浏览器点击「允许」后将自动继续挂载...")
                            .font(.caption2)
                            .foregroundColor(.secondary)
                    }
                    HStack(spacing: 8) {
                        Button("打开授权页") {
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

                        Button("手动继续") {
                            Task { await confirmMount() }
                        }
                        .buttonStyle(.bordered)
                        .tint(.secondary)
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
                            : "已检测到授权，正在写入凭证并完成挂载..."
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
            notifiedMountID = nil
            Task { await loadStatus() }
        }
        .onChange(of: mounted) { isMountedNow in
            if isMountedNow && isRunning && pollTask == nil {
                Task { await loadStatus() }
            }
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
    private func applyState(_ state: DriveMountState, notifyOnSuccess: Bool) {
        mountState = state
        if state.stage == "succeeded" {
            stopPoll()
            if notifyOnSuccess && notifiedMountID != state.id {
                notifiedMountID = state.id
                store.showToast(.success, title: "Google Drive 已挂载到 \(state.mountPath)")
                onMounted?(state.mountPath)
            }
        } else if state.stage == "failed" || state.stage == "cancelled" || state.stage == "idle" {
            stopPoll()
            if state.stage == "failed", notifyOnSuccess, let err = state.error, !err.isEmpty {
                store.showToast(.error, title: "Google Drive 挂载失败", detail: err)
            }
        }
    }

    @MainActor
    private func loadStatus() async {
        guard !session.isEmpty else { return }
        if let state = try? await store.api.driveMountStatus(session: session) {
            applyState(state, notifyOnSuccess: false)
            if isActiveStage(state.stage) {
                startPoll()
            }
        }
    }

    @MainActor
    private func startMount() async {
        guard !session.isEmpty else { return }
        isBusy = true
        defer { isBusy = false }
        do {
            let state = try await store.api.startDriveMount(session: session, mountPath: mountPath)
            if state.stage != "succeeded" {
                notifiedMountID = nil
            }
            applyState(state, notifyOnSuccess: true)
            if isActiveStage(state.stage) {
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
            applyState(state, notifyOnSuccess: true)
            if isActiveStage(state.stage) {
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
        let activeSession = session
        pollTask = Task {
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 1_200_000_000)
                if Task.isCancelled { break }
                guard let state = try? await store.api.driveMountStatus(session: activeSession) else { continue }
                await MainActor.run {
                    self.applyState(state, notifyOnSuccess: true)
                }
                if !isActiveStage(state.stage) {
                    break
                }
            }
        }
    }
}
