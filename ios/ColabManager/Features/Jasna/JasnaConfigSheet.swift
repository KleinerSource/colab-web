import SwiftUI

struct JasnaConfigSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    @Binding var cfgMeta: JasnaConfigResponse?

    @State private var draft = JasnaConfig()
    @State private var clearRclone = false
    @State private var saving = false

    var body: some View {
        NavigationStack {
            Form {
                Section("远端路径与版本") {
                    TextField("Jasna 根目录 (jasna_root)", text: $draft.jasnaRoot)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField("发行版本 (如 latest)", text: $draft.releaseVersion)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    Stepper("手动并行上限：\(draft.maxConcurrent)", value: $draft.maxConcurrent, in: 1...3)
                    Text("默认单槽位串行排队；仅手动点击「并行执行」时可同时运行多任务（单激活码最多 3 个在线并发）。")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                }

                Section("Google Drive 与 rclone") {
                    TextField("Drive 目标路径", text: $draft.driveDest)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField("Drive 挂载输出目录", text: $draft.driveMountDir)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField("上传前修改后缀（留空不修改，如 .bin）", text: $draft.uploadSuffix)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField("rclone 分块大小 (如 64M)", text: $draft.driveChunkSize)
                        .textInputAutocapitalization(.never)
                    Stepper("rclone 并发传输：\(draft.driveTransfers)", value: $draft.driveTransfers, in: 1...16)

                    if cfgMeta?.rcloneConfigSet == true {
                        Label("已配置远端 rclone.conf", systemImage: "checkmark.circle.fill")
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
                    .disabled(saving)
                }
            }
            .onAppear {
                if let cfg = cfgMeta?.config {
                    draft = cfg
                }
            }
        }
    }

    private func save() async {
        saving = true
        defer { saving = false }
        do {
            var payload = draft
            payload.licenseCode = ""
            if let existingPresets = cfgMeta?.config.taskPresets {
                payload.taskPresets = existingPresets
            }
            let res = try await store.api.updateJasnaConfig(payload, clearLicenseCode: false, clearRcloneConfig: clearRclone)
            cfgMeta = res
            store.showToast(.success, title: "Jasna 配置已保存")
            dismiss()
        } catch {
            store.showToast(.error, title: "保存失败", detail: error.localizedDescription)
        }
    }
}
