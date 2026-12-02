import SwiftUI
import UIKit

struct JasnaConfigSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    @Binding var cfgMeta: JasnaConfigResponse?
    var session: String? = nil
    var connectUrl: String? = nil
    var supportsDriveMount: Bool = true
    var rcloneConfigured: Bool = false
    var driveMounted: Bool = false
    var onOverviewUpdated: (() -> Void)? = nil

    @State private var draft = JasnaConfig()
    @State private var clearRclone = false
    @State private var saving = false
    @State private var testing = false
    @State private var testResultOK: Bool?
    @State private var testResultMessage: String = ""
    @State private var mountState: DriveMountState?
    @State private var mountBusy = false
    @State private var mountPollTask: Task<Void, Never>?

    private var hasActiveSession: Bool {
        !(session ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    private var isDriveMountedNow: Bool {
        driveMounted || (mountState?.mounted == true)
    }

    var body: some View {
        NavigationStack {
            Form {
                if hasActiveSession {
                    Section("当前设备 Drive 状态") {
                        HStack {
                            Text(session ?? "")
                                .font(.caption.monospaced())
                                .foregroundStyle(.secondary)
                            Spacer()
                            StatusBadge(
                                text: rcloneConfigured ? "rclone 已就绪" : (isDriveMountedNow ? "/content/drive 已挂载" : "尚未配置"),
                                color: (rcloneConfigured || isDriveMountedNow) ? .green : .orange,
                                compact: true
                            )
                        }
                    }
                }

                Section("远端路径与版本") {
                    TextField("Jasna 根目录 (jasna_root)", text: $draft.jasnaRoot)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField("指定 GPU 索引（可选，如 0 或 0,1）", text: $draft.gpuIndex)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField("发行版本 (如 latest)", text: $draft.releaseVersion)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    Stepper("手动并行上限：\(draft.maxConcurrent)", value: $draft.maxConcurrent, in: 1...3)
                    Text("默认单槽位串行排队；仅手动点击「并行执行」时可同时运行多任务（单激活码最多 3 个在线并发）。")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                    Toggle("自动升级远端 Worker", isOn: $draft.autoUpgradeWorker)
                    Text("关闭后，兼容版本的远端 Worker 将改为手动点击「升级 Worker」；若远端缺失、低于最低兼容版本或功能需要新版支持，仍会在任务空闲后自动强制升级。")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                }

                Section("输出归档与上传通道") {
                    Picker("默认输出/上传通道", selection: $draft.uploadMode) {
                        Text("rclone 无头上传（推荐）").tag("rclone")
                        Text("本地/挂载目录归档 (local_dir)").tag("local_dir")
                        Text("仅本地输出目录 (none)").tag("none")
                        if supportsDriveMount || draft.uploadMode == "drive_mount" {
                            Text("/content/drive 挂载盘").tag("drive_mount")
                        }
                    }
                    TextField("本地归档目录 (local_copy_dir，可选)", text: $draft.localCopyDir)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField("Drive 目标路径", text: $draft.driveDest)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    if supportsDriveMount || draft.uploadMode == "drive_mount" {
                        TextField("Drive 挂载输出目录", text: $draft.driveMountDir)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                    }
                    TextField("上传前修改后缀（留空不修改，如 .bin）", text: $draft.uploadSuffix)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField("rclone 分块大小 (如 64M)", text: $draft.driveChunkSize)
                        .textInputAutocapitalization(.never)
                    Stepper("rclone 并发传输：\(draft.driveTransfers)", value: $draft.driveTransfers, in: 1...16)

                    if cfgMeta?.rcloneConfigSet == true && !clearRclone {
                        Label("已配置本机 rclone.conf", systemImage: "checkmark.circle.fill")
                            .font(.caption)
                            .foregroundColor(.green)
                    }
                    TextEditor(text: $draft.rcloneConfig)
                        .font(.caption.monospaced())
                        .frame(minHeight: 110)
                    if cfgMeta?.rcloneConfigSet == true {
                        Toggle("保存时清除已存储的 rclone.conf", isOn: $clearRclone)
                            .tint(.red)
                    }
                }

                Section("Drive 配置方法") {
                    if draft.uploadMode == "drive_mount" {
                        Text("注意：不要在浏览器打开的 Colab scratchpad 网页挂载（那会连到另一台新的临时虚拟机）。请直接点击下方按钮，由系统通过 CLI 将 Google Drive 挂载到当前设备：")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        if let sess = session, !sess.isEmpty {
                            let activeStage = mountState?.stage ?? "idle"
                            let mountInFlight = activeStage == "starting" || activeStage == "awaiting_auth" || activeStage == "mounting"
                            Button {
                                Task { await startDirectDriveMount(session: sess) }
                            } label: {
                                HStack {
                                    if mountBusy || activeStage == "starting" || activeStage == "mounting" {
                                        ProgressView().padding(.trailing, 4)
                                    }
                                    Text(isDriveMountedNow ? "重新验证 / 挂载 /content/drive" : "一键挂载 Drive 到当前设备")
                                        .fontWeight(.semibold)
                                }
                            }
                            .disabled(mountBusy || mountInFlight)

                            if mountInFlight {
                                Button("取消挂载", role: .destructive) {
                                    Task { await cancelDirectDriveMount(session: sess) }
                                }
                            }

                            if activeStage == "awaiting_auth",
                               let authStr = mountState?.authUrl,
                               let authURL = URL(string: authStr) {
                                Link(destination: authURL) {
                                    Label("1. 打开 Google Drive 授权页", systemImage: "safari")
                                }
                                Button {
                                    UIPasteboard.general.string = authStr
                                    store.showToast(.success, title: "已复制 Google 授权链接")
                                } label: {
                                    Label("复制授权链接", systemImage: "doc.on.doc")
                                }
                                Button {
                                    Task { await confirmDirectDriveMount(session: sess) }
                                } label: {
                                    Label("2. 我已完成授权，继续挂载", systemImage: "checkmark.circle.fill")
                                        .fontWeight(.semibold)
                                }
                                .disabled(mountBusy)
                            } else if activeStage == "succeeded" {
                                Label("已成功挂载到 \(mountState?.mountPath ?? "/content/drive")", systemImage: "checkmark.circle.fill")
                                    .font(.caption)
                                    .foregroundColor(.green)
                            } else if activeStage == "failed", let err = mountState?.error, !err.isEmpty {
                                Label(err, systemImage: "exclamationmark.triangle.fill")
                                    .font(.caption)
                                    .foregroundColor(.orange)
                            }
                        } else {
                            Text("请先选择并启动在线设备后再进行挂载。")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        Button("切换为 rclone 无头模式（推荐）") {
                            draft.uploadMode = "rclone"
                        }
                    } else {
                        Text("1. 在有浏览器的电脑安装 rclone 并运行 rclone authorize \"drive\"，或在终端运行 rclone config 创建 [gdrive] 远程。\n2. 将完整 [gdrive] 配置粘贴到上方输入框，确保远程名与 Drive 目标路径前缀（如 gdrive:）一致。\n3. 点击下方「保存并同步测试」即可写入当前设备并校验连通性。")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        Button {
                            UIPasteboard.general.string = "rclone authorize \"drive\""
                            store.showToast(.success, title: "已复制授权命令")
                        } label: {
                            Label("复制 rclone authorize 命令", systemImage: "doc.on.doc")
                        }
                    }
                }

                if hasActiveSession {
                    Section("同步到当前设备") {
                        Button {
                            Task { await saveAndTest() }
                        } label: {
                            HStack {
                                if testing { ProgressView().padding(.trailing, 4) }
                                Text(testing ? "同步测试中..." : "保存并同步测试当前设备")
                                    .fontWeight(.semibold)
                            }
                        }
                        .disabled(saving || testing)

                        if let ok = testResultOK {
                            Label(testResultMessage, systemImage: ok ? "checkmark.circle.fill" : "exclamationmark.triangle.fill")
                                .font(.caption)
                                .foregroundColor(ok ? .green : .orange)
                        }
                    }
                }
            }
            .navigationTitle("Jasna 全局配置")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        Task { await save() }
                    } label: {
                        if saving { ProgressView() } else { Text("保存").fontWeight(.semibold) }
                    }
                    .disabled(saving || testing)
                }
            }
            .onAppear {
                if let cfg = cfgMeta?.config {
                    draft = cfg
                    if draft.uploadMode.isEmpty {
                        draft.uploadMode = "rclone"
                    }
                }
            }
            .onDisappear {
                mountPollTask?.cancel()
                mountPollTask = nil
            }
        }
    }

    private func persistConfig() async throws -> JasnaConfigResponse {
        var payload = draft
        if payload.uploadMode.isEmpty {
            payload.uploadMode = "rclone"
        }
        payload.licenseCode = ""
        if let existingPresets = cfgMeta?.config.taskPresets {
            payload.taskPresets = existingPresets
        }
        let res = try await store.api.updateJasnaConfig(payload, clearLicenseCode: false, clearRcloneConfig: clearRclone)
        cfgMeta = res
        return res
    }

    private func save() async {
        saving = true
        defer { saving = false }
        do {
            let res = try await persistConfig()
            let trimmedRclone = draft.rcloneConfig.trimmingCharacters(in: .whitespacesAndNewlines)
            if let sess = session, !sess.isEmpty, !clearRclone,
               (!trimmedRclone.isEmpty || (draft.uploadMode == "rclone" && res.rcloneConfigSet && !rcloneConfigured)) {
                if let testRes = try? await store.api.jasnaTestUpload(
                    session: sess,
                    uploadMode: draft.uploadMode,
                    driveDest: draft.driveDest,
                    driveMountDir: draft.driveMountDir,
                    localCopyDir: draft.localCopyDir,
                    rcloneConfig: trimmedRclone.isEmpty ? nil : trimmedRclone
                ) {
                    onOverviewUpdated?()
                    store.showToast(testRes.ok ? .success : .warning, title: testRes.ok ? "配置已保存并同步到设备" : "配置已保存（设备检测提示）", detail: testRes.message)
                    dismiss()
                    return
                }
            }
            store.showToast(.success, title: "Jasna 配置已保存")
            dismiss()
        } catch {
            store.showToast(.error, title: "保存失败", detail: error.localizedDescription)
        }
    }

    private func saveAndTest() async {
        guard let sess = session, !sess.isEmpty else { return }
        testing = true
        defer { testing = false }
        do {
            _ = try await persistConfig()
            let trimmedRclone = draft.rcloneConfig.trimmingCharacters(in: .whitespacesAndNewlines)
            let res = try await store.api.jasnaTestUpload(
                session: sess,
                uploadMode: draft.uploadMode,
                driveDest: draft.driveDest,
                driveMountDir: draft.driveMountDir,
                localCopyDir: draft.localCopyDir,
                rcloneConfig: (!clearRclone && !trimmedRclone.isEmpty) ? trimmedRclone : nil
            )
            testResultOK = res.ok
            testResultMessage = res.message
            onOverviewUpdated?()
            store.showToast(res.ok ? .success : .warning, title: res.ok ? "Drive 通道就绪" : "Drive 检测未通过", detail: res.message)
        } catch {
            testResultOK = false
            testResultMessage = error.localizedDescription
            store.showToast(.error, title: "同步测试失败", detail: error.localizedDescription)
        }
    }

    private func startDirectDriveMount(session: String) async {
        mountBusy = true
        defer { mountBusy = false }
        do {
            let st = try await store.api.startDriveMount(session: session)
            mountState = st
            if st.stage == "succeeded" {
                onOverviewUpdated?()
                store.showToast(.success, title: "Google Drive 已挂载")
            } else if st.stage == "starting" || st.stage == "awaiting_auth" || st.stage == "mounting" {
                startMountPolling(session: session)
            }
        } catch {
            store.showToast(.error, title: "启动挂载失败", detail: error.localizedDescription)
        }
    }

    private func confirmDirectDriveMount(session: String) async {
        mountBusy = true
        defer { mountBusy = false }
        do {
            let st = try await store.api.confirmDriveMount(session: session)
            mountState = st
            startMountPolling(session: session)
        } catch {
            store.showToast(.error, title: "继续挂载失败", detail: error.localizedDescription)
        }
    }

    private func cancelDirectDriveMount(session: String) async {
        mountPollTask?.cancel()
        mountPollTask = nil
        if let st = try? await store.api.cancelDriveMount(session: session) {
            mountState = st
        }
    }

    private func startMountPolling(session: String) {
        mountPollTask?.cancel()
        mountPollTask = Task {
            while !Task.isCancelled {
                try? await Task.sleep(nanoseconds: 1_200_000_000)
                if Task.isCancelled { break }
                guard let st = try? await store.api.driveMountStatus(session: session) else { continue }
                await MainActor.run {
                    mountState = st
                }
                if st.stage == "succeeded" {
                    await MainActor.run {
                        onOverviewUpdated?()
                        store.showToast(.success, title: "Google Drive 已成功挂载")
                    }
                    break
                } else if st.stage == "failed" || st.stage == "cancelled" || st.stage == "idle" {
                    if st.stage == "failed", let err = st.error, !err.isEmpty {
                        await MainActor.run {
                            store.showToast(.warning, title: "Google Drive 挂载未完成", detail: err)
                        }
                    }
                    break
                }
            }
        }
    }
}
