import SwiftUI

struct EditAccountSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    let account: AccountSummary

    @State private var name: String = ""
    @State private var color: String = "amber"
    @State private var enabled: Bool = true
    @State private var alertLowBalanceText: String = ""
    @State private var httpsProxy: String = ""
    @State private var httpProxy: String = ""
    @State private var noProxy: String = ""
    @State private var notes: String = ""

    @State private var useJasnaOverride: Bool = false
    @State private var uploadMode: String = ""
    @State private var driveDest: String = ""
    @State private var driveMountDir: String = ""
    @State private var uploadSuffix: String = ""
    @State private var rcloneConfig: String = ""
    @State private var clearRcloneConfig: Bool = false

    @State private var saving: Bool = false
    @State private var testingProxy: Bool = false
    @State private var proxyResult: ProxyTestResponse?

    var body: some View {
        NavigationStack {
            Form {
                Section("基本设置") {
                    TextField("账号名称", text: $name)
                    Toggle("启用该账号", isOn: $enabled)
                    TextField("低配额告警阈值 (CU，留空使用全局)", text: $alertLowBalanceText)
                        .keyboardType(.decimalPad)
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 10) {
                            ForEach(AccountColorPalette.options) { opt in
                                Button {
                                    color = opt.id
                                } label: {
                                    HStack(spacing: 4) {
                                        Circle()
                                            .fill(opt.color)
                                            .frame(width: 12, height: 12)
                                        Text(opt.label)
                                            .font(.caption)
                                    }
                                    .padding(.horizontal, 9)
                                    .padding(.vertical, 5)
                                    .background(color == opt.id ? opt.color.opacity(0.18) : Color.secondary.opacity(0.1))
                                    .overlay(
                                        Capsule().strokeBorder(color == opt.id ? opt.color : Color.clear, lineWidth: 1)
                                    )
                                    .clipShape(Capsule())
                                }
                                .buttonStyle(.plain)
                            }
                        }
                        .padding(.vertical, 4)
                    }
                    TextField("备注", text: $notes)
                }

                Section {
                    TextField("HTTPS Proxy", text: $httpsProxy)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField("HTTP Proxy", text: $httpProxy)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField("NO_PROXY", text: $noProxy)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()

                    Button {
                        Task { await testProxy() }
                    } label: {
                        HStack {
                            if testingProxy {
                                ProgressView()
                            } else {
                                Image(systemName: "network.badge.shield.half.filled")
                            }
                            Text("测试代理连通性")
                        }
                    }
                    .disabled(testingProxy)

                    if let res = proxyResult {
                        HStack {
                            Image(systemName: res.ok ? "checkmark.circle.fill" : "xmark.circle.fill")
                                .foregroundColor(res.ok ? .green : .red)
                            Text(res.ok ? "连通成功 · \(res.latencyMs)ms" : (res.error ?? "连接失败"))
                                .font(.caption)
                                .foregroundColor(res.ok ? .green : .red)
                        }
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
                httpsProxy = account.httpsProxy ?? ""
                httpProxy = account.httpProxy ?? ""
                noProxy = account.noProxy ?? ""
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

    private func testProxy() async {
        testingProxy = true
        defer { testingProxy = false }
        do {
            proxyResult = try await store.api.testAccountProxy(
                id: account.id,
                payload: ProxyTestRequest(
                    httpProxy: httpProxy.trimmingCharacters(in: .whitespacesAndNewlines),
                    httpsProxy: httpsProxy.trimmingCharacters(in: .whitespacesAndNewlines)
                )
            )
        } catch {
            store.showToast(.error, title: "代理测试失败", detail: error.localizedDescription)
        }
    }

    private func save() async {
        saving = true
        defer { saving = false }

        let trimmedLow = alertLowBalanceText.trimmingCharacters(in: .whitespacesAndNewlines)
        let parsedLow = Double(trimmedLow)

        var req = UpdateAccountRequest()
        req.name = name.trimmingCharacters(in: .whitespacesAndNewlines)
        req.color = color
        req.enabled = enabled
        req.httpProxy = httpProxy.trimmingCharacters(in: .whitespacesAndNewlines)
        req.httpsProxy = httpsProxy.trimmingCharacters(in: .whitespacesAndNewlines)
        req.noProxy = noProxy.trimmingCharacters(in: .whitespacesAndNewlines)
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
