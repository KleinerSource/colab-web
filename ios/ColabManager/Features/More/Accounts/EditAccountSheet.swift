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
        req.clearJasnaOverride = true
        req.clearRcloneConfig = true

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
