import SwiftUI

struct EditAccountSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    let account: AccountSummary

    @State private var name: String
    @State private var color: String
    @State private var enabled: Bool
    @State private var alertLowBalanceText: String
    @State private var proxyDraft: ProxyDraft
    @State private var notes: String

    @State private var useJasnaOverride: Bool
    @State private var uploadMode: String
    @State private var localCopyDir: String
    @State private var driveDest: String
    @State private var driveMountDir: String
    @State private var uploadSuffix: String
    @State private var rcloneConfig: String = ""
    @State private var clearRcloneConfig: Bool = false

    @State private var saving: Bool = false
    @State private var saveError: String?

    init(account: AccountSummary) {
        self.account = account
        _name = State(initialValue: account.name)
        _color = State(initialValue: account.color)
        _enabled = State(initialValue: account.enabled)
        if let low = account.alertLowBalance {
            _alertLowBalanceText = State(initialValue: String(low))
        } else {
            _alertLowBalanceText = State(initialValue: "")
        }

        var draft = ProxyDraft()
        draft.sync(
            httpProxy: account.httpProxy ?? "",
            httpsProxy: account.httpsProxy ?? "",
            noProxy: account.noProxy ?? ""
        )
        _proxyDraft = State(initialValue: draft)
        _notes = State(initialValue: account.notes ?? "")

        if let ov = account.jasnaOverride {
            _useJasnaOverride = State(initialValue: true)
            _uploadMode = State(initialValue: ov.uploadMode ?? "")
            _localCopyDir = State(initialValue: ov.localCopyDir ?? "")
            _driveDest = State(initialValue: ov.driveDest ?? "")
            _driveMountDir = State(initialValue: ov.driveMountDir ?? "")
            _uploadSuffix = State(initialValue: ov.uploadSuffix ?? "")
        } else {
            _useJasnaOverride = State(initialValue: false)
            _uploadMode = State(initialValue: "")
            _localCopyDir = State(initialValue: "")
            _driveDest = State(initialValue: "")
            _driveMountDir = State(initialValue: "")
            _uploadSuffix = State(initialValue: "")
        }
    }

    var body: some View {
        NavigationStack {
            Form {
                if let saveError, !saveError.isEmpty {
                    Section {
                        Label(saveError, systemImage: "exclamationmark.triangle.fill")
                            .font(.caption)
                            .foregroundColor(.red)
                    }
                }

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
                            Text("不上传").tag("none")
                            Text("本地归档目录").tag("local_dir")
                            Text("rclone 独立通道").tag("rclone")
                            Text("Google Drive 挂载").tag("drive_mount")
                        }
                        if uploadMode == "drive_mount" {
                            Label("使用 Google Drive 挂载盘前，需先在目标 Colab 设备的「节点凭证与 Jasna 配置」中完成 /content/drive 直连挂载。", systemImage: "exclamationmark.triangle.fill")
                                .font(.caption)
                                .foregroundColor(.orange)
                        }
                        if uploadMode == "local_dir" || !localCopyDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                            TextField("本地归档目录 (如 ~/jasna-archive)", text: $localCopyDir)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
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
        }
    }

    private func save() async {
        saveError = nil
        let pair: (http: String, https: String)
        do {
            pair = try proxyDraft.buildPair()
        } catch {
            saveError = error.localizedDescription
            store.showToast(.error, title: "代理配置无效", detail: error.localizedDescription)
            return
        }

        let trimmedLow = alertLowBalanceText.trimmingCharacters(in: .whitespacesAndNewlines)
        var parsedLow: Double?
        if !trimmedLow.isEmpty {
            guard let val = Double(trimmedLow), val >= 0 else {
                let msg = "请输入有效的非负数值作为低配额告警阈值"
                saveError = msg
                store.showToast(.error, title: "低配额阈值无效", detail: msg)
                return
            }
            parsedLow = val
        }

        saving = true
        defer { saving = false }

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
            let trimmedLocalDir = localCopyDir.trimmingCharacters(in: .whitespacesAndNewlines)
            req.jasnaOverride = AccountJasnaOverride(
                uploadMode: uploadMode,
                driveDest: driveDest.trimmingCharacters(in: .whitespacesAndNewlines),
                driveMountDir: driveMountDir.trimmingCharacters(in: .whitespacesAndNewlines),
                localCopyDir: trimmedLocalDir.isEmpty ? nil : trimmedLocalDir,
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
            saveError = error.localizedDescription
            store.showToast(.error, title: "保存失败", detail: error.localizedDescription)
        }
    }
}
