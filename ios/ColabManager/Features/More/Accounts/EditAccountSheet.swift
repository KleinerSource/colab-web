import SwiftUI

struct EditAccountSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    let account: AccountSummary

    @State private var name: String = ""
    @State private var color: String = "amber"
    @State private var enabled: Bool = true
    @State private var alertLowBalanceText: String = ""
    @State private var proxyDraft = ProxyDraft()
    @State private var notes: String = ""

    @State private var useJasnaOverride: Bool = false
    @State private var uploadMode: String = ""
    @State private var driveDest: String = ""
    @State private var driveMountDir: String = ""
    @State private var uploadSuffix: String = ""
    @State private var rcloneConfig: String = ""
    @State private var clearRcloneConfig: Bool = false

    @State private var saving: Bool = false

    var body: some View {
        NavigationStack {
            Form {
                Section("基本设置") {
                    TextField("显示名称", text: $name)
                    Toggle("启用该账号", isOn: $enabled)
                    TextField("低配额告警阈值 (CU，留空使用全局)", text: $alertLowBalanceText)
                        .keyboardType(.decimalPad)
                    AccountColorPickerView(selection: $color, title: "标签色标")
                    TextField("备注", text: $notes)
                }

                Section {
                    ProxyConfigSectionContent(
                        draft: $proxyDraft,
                        noneLabel: "继承全局代理"
                    ) { http, https in
                        try await store.api.testAccountProxy(
                            id: account.id,
                            payload: ProxyTestRequest(httpProxy: http, httpsProxy: https)
                        )
                    }
                } header: {
                    Text("代理配置（留空继承全局代理）")
                }

                Section {
                    Toggle("覆盖全局 Jasna Drive 上传配置", isOn: $useJasnaOverride)
                    if useJasnaOverride {
                        Picker("上传通道", selection: $uploadMode) {
                            Text("沿用全局").tag("")
                            Text("rclone 独立通道").tag("rclone")
                            Text("Google Drive 挂载").tag("drive_mount")
                        }
                        if uploadMode == "drive_mount" {
                            Label("使用 Google Drive 挂载盘前，需先在目标 Colab 设备的「节点凭证与 Jasna 配置」中完成 /content/drive 直连挂载。", systemImage: "exclamationmark.triangle.fill")
                                .font(.caption)
                                .foregroundColor(.orange)
                        }
                        TextField("Drive 目标路径 (如 gdrive:outputs)", text: $driveDest)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                        TextField("Drive 挂载目录 (如 /content/drive/MyDrive)", text: $driveMountDir)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                        TextField("输出文件后缀（可选）", text: $uploadSuffix)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()

                        if account.rcloneConfigSet && !clearRcloneConfig {
                            HStack {
                                Text("已配置账号专属 rclone.conf")
                                    .font(.caption)
                                    .foregroundColor(.green)
                                Spacer()
                                Button("清除", role: .destructive) {
                                    clearRcloneConfig = true
                                }
                                .font(.caption)
                            }
                        }

                        VStack(alignment: .leading, spacing: 4) {
                            Text("更新 rclone.conf（留空则保持不变）")
                                .font(.caption)
                                .foregroundColor(.secondary)
                            TextEditor(text: $rcloneConfig)
                                .font(.caption.monospaced())
                                .frame(minHeight: 80)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                        }
                    }
                } header: {
                    Text("Jasna Drive 上传隔离")
                }
            }
            .navigationTitle("编辑账号")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        Task { await save() }
                    } label: {
                        if saving {
                            ProgressView()
                        } else {
                            Text("保存").fontWeight(.semibold)
                        }
                    }
                    .disabled(saving || name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
            .onAppear {
                name = account.name
                color = account.color
                enabled = account.enabled
                if let low = account.alertLowBalance {
                    alertLowBalanceText = String(low)
                }
                proxyDraft.sync(
                    httpProxy: account.httpProxy ?? "",
                    httpsProxy: account.httpsProxy ?? "",
                    noProxy: account.noProxy ?? ""
                )
                notes = account.notes ?? ""
                if let ov = account.jasnaOverride {
                    useJasnaOverride = true
                    uploadMode = ov.uploadMode ?? ""
                    driveDest = ov.driveDest ?? ""
                    driveMountDir = ov.driveMountDir ?? ""
                    uploadSuffix = ov.uploadSuffix ?? ""
                }
            }
        }
    }

    private func save() async {
        let pair: (http: String, https: String)
        do {
            pair = try proxyDraft.buildPair()
        } catch {
            store.showToast(.error, title: "代理配置无效", detail: error.localizedDescription)
            return
        }
        saving = true
        defer { saving = false }

        let trimmedLow = alertLowBalanceText.trimmingCharacters(in: .whitespacesAndNewlines)
        let parsedLow = Double(trimmedLow)

        var req = UpdateAccountRequest()
        req.name = name.trimmingCharacters(in: .whitespacesAndNewlines)
        req.color = color
        req.enabled = enabled
        req.httpProxy = pair.http
        req.httpsProxy = pair.https
        req.noProxy = proxyDraft.trimmedNoProxy
        req.notes = notes.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmedLow.isEmpty {
            req.clearAlertLowBalance = true
        } else if let val = parsedLow {
            req.alertLowBalance = val
        }

        if useJasnaOverride {
            req.jasnaOverride = AccountJasnaOverride(
                uploadMode: uploadMode,
                driveDest: driveDest.trimmingCharacters(in: .whitespacesAndNewlines),
                driveMountDir: driveMountDir.trimmingCharacters(in: .whitespacesAndNewlines),
                rcloneConfig: rcloneConfig.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : rcloneConfig,
                uploadSuffix: uploadSuffix.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : uploadSuffix.trimmingCharacters(in: .whitespacesAndNewlines)
            )
            req.clearRcloneConfig = clearRcloneConfig
        } else {
            req.clearJasnaOverride = true
        }

        do {
            let updated = try await store.api.updateAccount(id: account.id, payload: req)
            await store.refreshAll()
            store.showToast(.success, title: "已保存账号设置", detail: updated.name)
            dismiss()
        } catch {
            store.showToast(.error, title: "保存失败", detail: error.localizedDescription)
        }
    }
}
