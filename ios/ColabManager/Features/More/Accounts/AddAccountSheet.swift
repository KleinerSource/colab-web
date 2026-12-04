import SwiftUI
import UIKit

struct AddAccountSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL

    let reauthAccount: AccountSummary?

    enum AuthMethod: String, CaseIterable, Identifiable {
        case oauth = "Google OAuth 授权"
        case adc = "ADC / SA JSON 导入"

        var id: String { rawValue }
    }

    @State private var method: AuthMethod = .oauth
    @State private var name: String = ""
    @State private var color: String = "sky"
    @State private var proxyDraft = ProxyDraft()
    @State private var setDefault: Bool = false

    // OAuth flow state
    @State private var flowId: String = ""
    @State private var authUrl: String = ""
    @State private var codeInput: String = ""
    @State private var startingOAuth: Bool = false
    @State private var exchangingOAuth: Bool = false

    // ADC / Service Account JSON state
    @State private var adcMode: Int = 0 // 0 = JSON text, 1 = server path
    @State private var credentialsJson: String = ""
    @State private var credentialsPath: String = ""
    @State private var emailHint: String = ""
    @State private var creatingADC: Bool = false

    private var isReauth: Bool { reauthAccount != nil }

    var body: some View {
        NavigationStack {
            Form {
                if let reauth = reauthAccount {
                    Section("重新授权目标账号") {
                        HStack(spacing: 8) {
                            AccountBadgeView(name: reauth.name, colorKey: reauth.color, compact: false)
                            if let email = reauth.email, !email.isEmpty {
                                Text(email)
                                    .font(.caption)
                                    .foregroundColor(.secondary)
                            }
                        }
                    }
                } else {
                    Section("基础信息") {
                        Picker("授权方式", selection: $method) {
                            ForEach(AuthMethod.allCases) { item in
                                Text(item.rawValue).tag(item)
                            }
                        }
                        .pickerStyle(.segmented)

                        TextField("账号备注名称（可选，OAuth 时默认邮箱）", text: $name)
                        colorPickerRow
                        Toggle("设为默认创建账号", isOn: $setDefault)
                    }

                    Section("独立代理（可选，留空继承全局）") {
                        ProxyConfigSectionContent(
                            draft: $proxyDraft,
                            noneLabel: "继承全局代理"
                        )
                    }
                }

                if isReauth || method == .oauth {
                    oauthSection
                } else {
                    adcSection
                }
            }
            .navigationTitle(isReauth ? "OAuth 重新授权" : "添加 Google Colab 账号")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
            }
            .onAppear {
                if let existing = reauthAccount {
                    color = existing.color
                    proxyDraft.sync(
                        httpProxy: existing.httpProxy ?? "",
                        httpsProxy: existing.httpsProxy ?? "",
                        noProxy: existing.noProxy ?? ""
                    )
                } else if let nextOpt = AccountColorPalette.options[safe: store.accounts.count % AccountColorPalette.options.count] {
                    color = nextOpt.id
                }
            }
        }
    }

    private var colorPickerRow: some View {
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
    }

    @ViewBuilder
    private var oauthSection: some View {
        Section {
            Button {
                Task { await startOAuthFlow() }
            } label: {
                HStack {
                    if startingOAuth {
                        ProgressView()
                    } else {
                        Image(systemName: "link.badge.plus")
                    }
                    Text(flowId.isEmpty ? "1. 生成 Google 授权链接" : "重新生成授权链接")
                }
            }
            .disabled(startingOAuth || exchangingOAuth)

            if !authUrl.isEmpty {
                VStack(alignment: .leading, spacing: 8) {
                    Text(authUrl)
                        .font(.caption2.monospaced())
                        .foregroundColor(.secondary)
                        .lineLimit(4)
                    HStack(spacing: 12) {
                        Button {
                            if let url = URL(string: authUrl) {
                                openURL(url)
                            }
                        } label: {
                            Label("在浏览器中授权", systemImage: "safari")
                        }
                        .buttonStyle(.borderedProminent)

                        Button {
                            UIPasteboard.general.string = authUrl
                            store.showToast(.success, title: "已复制授权链接")
                        } label: {
                            Label("复制链接", systemImage: "doc.on.doc")
                        }
                        .buttonStyle(.bordered)
                    }
                }
                .padding(.vertical, 4)
            }
        } header: {
            Text("Google OAuth2 远程授权")
        } footer: {
            Text("在浏览器完成授权后，即使跳转到本地失败页（localhost），只需复制地址栏完整 URL 或授权码粘贴到下方即可。")
        }

        if !flowId.isEmpty {
            Section("2. 粘贴回调 URL 或授权码") {
                HStack {
                    TextField("粘贴 https://...?code=... 或 4/0A...", text: $codeInput)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    Button("粘贴") {
                        if let str = UIPasteboard.general.string {
                            codeInput = str
                        }
                    }
                    .buttonStyle(.bordered)
                }

                Button {
                    Task { await exchangeOAuthCode() }
                } label: {
                    HStack {
                        Spacer()
                        if exchangingOAuth {
                            ProgressView()
                        }
                        Text(isReauth ? "完成重新授权" : "验证并绑定账号")
                            .fontWeight(.semibold)
                        Spacer()
                    }
                }
                .disabled(exchangingOAuth || codeInput.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
        }
    }

    @ViewBuilder
    private var adcSection: some View {
        Section("ADC / Service Account 凭据") {
            Picker("导入方式", selection: $adcMode) {
                Text("粘贴 JSON 内容").tag(0)
                Text("服务端文件路径").tag(1)
            }
            .pickerStyle(.segmented)

            TextField("账号邮箱提示（可选）", text: $emailHint)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()

            if adcMode == 0 {
                VStack(alignment: .leading, spacing: 6) {
                    HStack {
                        Text("凭据 JSON 内容")
                            .font(.caption)
                            .foregroundColor(.secondary)
                        Spacer()
                        Button("从剪贴板粘贴") {
                            if let str = UIPasteboard.general.string {
                                credentialsJson = str
                            }
                        }
                        .font(.caption)
                    }
                    TextEditor(text: $credentialsJson)
                        .font(.caption.monospaced())
                        .frame(minHeight: 130)
                        .autocorrectionDisabled()
                        .textInputAutocapitalization(.never)
                }
            } else {
                TextField("服务端 JSON 文件绝对路径", text: $credentialsPath)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            }

            Button {
                Task { await createADCAccount() }
            } label: {
                HStack {
                    Spacer()
                    if creatingADC {
                        ProgressView()
                    }
                    Text("保存并验证账号")
                        .fontWeight(.semibold)
                    Spacer()
                }
            }
            .disabled(creatingADC || (adcMode == 0 ? credentialsJson.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty : credentialsPath.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty))
        }
    }

    private func startOAuthFlow() async {
        let pair: (http: String, https: String)
        do {
            pair = try proxyDraft.buildPair()
        } catch {
            store.showToast(.error, title: "代理配置无效", detail: error.localizedDescription)
            return
        }
        startingOAuth = true
        defer { startingOAuth = false }
        do {
            let res = try await store.api.startAccountOAuth(
                OAuthStartRequest(
                    accountId: reauthAccount?.id,
                    httpProxy: pair.http.nilIfEmpty,
                    httpsProxy: pair.https.nilIfEmpty
                )
            )
            flowId = res.flowId
            authUrl = res.authUrl
        } catch {
            store.showToast(.error, title: "生成授权链接失败", detail: error.localizedDescription)
        }
    }

    private func exchangeOAuthCode() async {
        var pair: (http: String, https: String) = ("", "")
        if !isReauth {
            do {
                pair = try proxyDraft.buildPair()
            } catch {
                store.showToast(.error, title: "代理配置无效", detail: error.localizedDescription)
                return
            }
        }
        exchangingOAuth = true
        defer { exchangingOAuth = false }
        do {
            let res = try await store.api.exchangeAccountOAuth(
                OAuthExchangeRequest(
                    flowId: flowId,
                    code: codeInput.trimmingCharacters(in: .whitespacesAndNewlines),
                    accountId: reauthAccount?.id,
                    name: isReauth ? nil : name.trimmingCharacters(in: .whitespacesAndNewlines).nilIfEmpty,
                    color: isReauth ? nil : color,
                    httpProxy: isReauth ? nil : pair.http.nilIfEmpty,
                    httpsProxy: isReauth ? nil : pair.https.nilIfEmpty,
                    noProxy: isReauth ? nil : proxyDraft.trimmedNoProxy.nilIfEmpty,
                    alertLowBalance: nil,
                    jasnaOverride: nil,
                    notes: nil,
                    setDefault: isReauth ? nil : setDefault
                )
            )
            await store.refreshAll()
            store.showToast(.success, title: isReauth ? "重新授权成功" : "已添加 Colab 账号", detail: res.account.name)
            dismiss()
        } catch {
            store.showToast(.error, title: "授权验证失败", detail: error.localizedDescription)
        }
    }

    private func createADCAccount() async {
        let pair: (http: String, https: String)
        do {
            pair = try proxyDraft.buildPair()
        } catch {
            store.showToast(.error, title: "代理配置无效", detail: error.localizedDescription)
            return
        }
        creatingADC = true
        defer { creatingADC = false }
        let finalName = name.trimmingCharacters(in: .whitespacesAndNewlines).nilIfEmpty
            ?? emailHint.trimmingCharacters(in: .whitespacesAndNewlines).nilIfEmpty
            ?? "ADC 账号"
        do {
            let created = try await store.api.createAccount(
                CreateAccountRequest(
                    name: finalName,
                    color: color,
                    enabled: true,
                    authType: "adc_file",
                    credentialsJson: adcMode == 0 ? credentialsJson.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
                    credentialsPath: adcMode == 1 ? credentialsPath.trimmingCharacters(in: .whitespacesAndNewlines) : nil,
                    email: emailHint.trimmingCharacters(in: .whitespacesAndNewlines).nilIfEmpty,
                    httpProxy: pair.http.nilIfEmpty,
                    httpsProxy: pair.https.nilIfEmpty,
                    noProxy: proxyDraft.trimmedNoProxy.nilIfEmpty,
                    alertLowBalance: nil,
                    jasnaOverride: nil,
                    notes: nil,
                    setDefault: setDefault
                )
            )
            await store.refreshAll()
            store.showToast(.success, title: "已添加账号", detail: created.name)
            dismiss()
        } catch {
            store.showToast(.error, title: "创建失败", detail: error.localizedDescription)
        }
    }
}

private extension Collection {
    subscript(safe index: Index) -> Element? {
        indices.contains(index) ? self[index] : nil
    }
}

private extension String {
    var nilIfEmpty: String? {
        isEmpty ? nil : self
    }
}
