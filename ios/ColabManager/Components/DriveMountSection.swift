import SwiftUI
import UIKit

struct DriveMountSection: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.openURL) private var openURL
    @Environment(\.scenePhase) private var scenePhase

    let session: String
    var mountPath: String = "/content/drive"
    var mounted: Bool = false
    var onMounted: ((String) -> Void)? = nil

    @State private var mountState: DriveMountState?
    @State private var isBusy = false
    @State private var isCancelling = false
    @State private var pollTask: Task<Void, Never>?
    @State private var pollGeneration = 0
    @State private var notifiedMountID: String?

    private var latestOutputLine: String? {
        guard let raw = mountState?.output?.trimmingCharacters(in: .whitespacesAndNewlines),
              !raw.isEmpty else {
            return nil
        }
        return raw
            .components(separatedBy: .newlines)
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .last(where: { !$0.isEmpty })
    }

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
                    Button(isCancelling ? "取消中..." : "取消", role: .destructive) {
                        Task { await cancelMount() }
                    }
                    .font(.caption.weight(.medium))
                    .disabled(isCancelling)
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
                    if let probeErr = mountState?.authProbeError, !probeErr.isEmpty {
                        Text("自动检测暂不可用（\(probeErr)），授权完成后可点击「手动继续」")
                            .font(.caption2)
                            .foregroundColor(.orange)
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
                VStack(alignment: .leading, spacing: 4) {
                    HStack(spacing: 6) {
                        ProgressView()
                            .controlSize(.small)
                        Text(
                            mountState?.stage == "starting"
                                ? "正在连接设备并检测 Google Drive 授权状态..."
                                : "已检测到授权，正在写入凭证并完成挂载..."
                        )
                        .font(.caption)
                        .foregroundColor(.blue)
                    }
                    if let line = latestOutputLine {
                        Text("最新日志：\(line)")
                            .font(.caption2.monospaced())
                            .foregroundColor(.secondary)
                            .lineLimit(1)
                            .truncationMode(.middle)
                    }
                }
            }

            if mountState?.stage == "cancelled" {
                Text("已取消挂载，可重新发起")
                    .font(.caption)
                    .foregroundColor(.secondary)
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
            isCancelling = false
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
        .onChange(of: scenePhase) { phase in
            guard phase == .active, mountState?.stage == "awaiting_auth", !session.isEmpty else { return }
            let reqSession = session
            let reqGen = pollGeneration
            Task {
                if let state = try? await store.api.driveMountStatus(session: reqSession, probe: true) {
                    await MainActor.run {
                        guard reqSession == session, reqGen == pollGeneration else { return }
                        applyState(state, notifyOnSuccess: true)
                    }
                }
            }
        }
    }

    @MainActor
    private func stopPoll() {
        pollGeneration += 1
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
        let reqSession = session
        let reqGen = pollGeneration
        if let state = try? await store.api.driveMountStatus(session: reqSession) {
            guard reqSession == session, reqGen == pollGeneration else { return }
            applyState(state, notifyOnSuccess: false)
            if isActiveStage(state.stage) {
                startPoll()
            }
        }
    }

    @MainActor
    private func startMount() async {
        guard !session.isEmpty else { return }
        let reqSession = session
        pollGeneration += 1
        let reqGen = pollGeneration
        isBusy = true
        defer { isBusy = false }
        do {
            let state = try await store.api.startDriveMount(session: reqSession, mountPath: mountPath)
            guard reqSession == session, reqGen == pollGeneration else { return }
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
        let reqSession = session
        pollGeneration += 1
        let reqGen = pollGeneration
        isBusy = true
        defer { isBusy = false }
        do {
            let state = try await store.api.confirmDriveMount(session: reqSession)
            guard reqSession == session, reqGen == pollGeneration else { return }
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
        guard !isCancelling, !session.isEmpty else { return }
        let reqSession = session
        stopPoll()
        let cancelGen = pollGeneration
        isCancelling = true
        defer { isCancelling = false }
        do {
            let state = try await store.api.cancelDriveMount(session: reqSession)
            guard reqSession == session, cancelGen == pollGeneration else { return }
            applyState(state, notifyOnSuccess: false)
            store.showToast(.info, title: "已取消 Google Drive 挂载")
        } catch {
            store.showToast(.error, title: "取消挂载失败", detail: error.localizedDescription)
        }
    }

    @MainActor
    private func startPoll() {
        stopPoll()
        let activeSession = session
        let pollGen = pollGeneration
        pollTask = Task {
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 1_200_000_000)
                if Task.isCancelled { break }
                guard let state = try? await store.api.driveMountStatus(session: activeSession) else { continue }
                let shouldContinue = await MainActor.run { () -> Bool in
                    guard self.session == activeSession, self.pollGeneration == pollGen else {
                        return false
                    }
                    self.applyState(state, notifyOnSuccess: true)
                    return isActiveStage(state.stage)
                }
                if !shouldContinue {
                    break
                }
            }
        }
    }
}
