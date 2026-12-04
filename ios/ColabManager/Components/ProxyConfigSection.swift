import SwiftUI

enum ProxyType: String, CaseIterable, Identifiable {
    case none
    case http
    case https
    case socks5
    case socks5h

    var id: String { rawValue }

    func label(noneLabel: String = "不使用代理（直连/系统默认）") -> String {
        switch self {
        case .none: return noneLabel
        case .http: return "HTTP (http://)"
        case .https: return "HTTPS (https://)"
        case .socks5: return "SOCKS5 (socks5://)"
        case .socks5h: return "SOCKS5H (socks5h://)"
        }
    }
}

enum ProxyDraftError: LocalizedError {
    case message(String)

    var errorDescription: String? {
        if case .message(let msg) = self { return msg }
        return nil
    }
}

struct ProxyDraft: Equatable {
    var type: ProxyType = .none
    var host: String = ""
    var port: String = ""
    var username: String = ""
    var password: String = ""
    var customMode: Bool = false
    var customHttpProxy: String = ""
    var customHttpsProxy: String = ""
    var noProxy: String = ""

    var trimmedNoProxy: String {
        noProxy.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    mutating func sync(httpProxy: String, httpsProxy: String, noProxy: String = "") {
        self.noProxy = noProxy
        let http = httpProxy.trimmingCharacters(in: .whitespacesAndNewlines)
        let https = httpsProxy.trimmingCharacters(in: .whitespacesAndNewlines)
        customHttpProxy = http
        customHttpsProxy = https

        if http.isEmpty && https.isEmpty {
            customMode = false
            type = .none
            host = ""
            port = ""
            username = ""
            password = ""
            return
        }

        if !http.isEmpty && !https.isEmpty && http != https {
            customMode = true
            return
        }

        let single = https.isEmpty ? http : https
        guard
            let comps = URLComponents(string: single),
            let scheme = comps.scheme?.lowercased(),
            let parsedType = ProxyType(rawValue: scheme),
            parsedType != .none,
            let parsedHost = comps.host, !parsedHost.isEmpty,
            let parsedPort = comps.port, (1...65535).contains(parsedPort),
            comps.path.isEmpty || comps.path == "/"
        else {
            customMode = true
            return
        }

        customMode = false
        type = parsedType
        host = parsedHost
        port = String(parsedPort)
        username = comps.user ?? ""
        password = comps.password ?? ""
    }

    mutating func applyPastedHostIfApplicable(_ raw: String) {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, !trimmed.contains(where: \.isWhitespace) else { return }

        if trimmed.contains("://") {
            guard
                let comps = URLComponents(string: trimmed),
                let scheme = comps.scheme?.lowercased(),
                let parsedType = ProxyType(rawValue: scheme),
                parsedType != .none,
                let parsedHost = comps.host, !parsedHost.isEmpty,
                comps.path.isEmpty || comps.path == "/"
            else {
                return
            }
            type = parsedType
            host = parsedHost
            if let parsedPort = comps.port, (1...65535).contains(parsedPort) {
                port = String(parsedPort)
            }
            if let u = comps.user, !u.isEmpty {
                username = u
            }
            if let p = comps.password, !p.isEmpty {
                password = p
            }
            return
        }

        if trimmed.hasPrefix("["),
           let closeBracket = trimmed.firstIndex(of: "]") {
            let afterBracket = trimmed.index(after: closeBracket)
            if afterBracket < trimmed.endIndex, trimmed[afterBracket] == ":" {
                let portStr = String(trimmed[trimmed.index(after: afterBracket)...])
                if let portNum = Int(portStr), (1...65535).contains(portNum) {
                    host = String(trimmed[trimmed.index(after: trimmed.startIndex)..<closeBracket])
                    port = String(portNum)
                }
            }
            return
        }

        let parts = trimmed.split(separator: ":", omittingEmptySubsequences: false)
        if parts.count == 2,
           !parts[0].isEmpty,
           !parts[0].contains("/"),
           let portNum = Int(parts[1]),
           (1...65535).contains(portNum) {
            host = String(parts[0])
            port = String(portNum)
        }
    }

    func buildPair() throws -> (http: String, https: String) {
        if customMode {
            let http = customHttpProxy.trimmingCharacters(in: .whitespacesAndNewlines)
            let https = customHttpsProxy.trimmingCharacters(in: .whitespacesAndNewlines)
            return (http, https)
        }
        if type == .none {
            return ("", "")
        }

        let rawHost = host.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !rawHost.isEmpty else {
            throw ProxyDraftError.message("请填写代理服务器 IP 或域名")
        }
        let cleanHost = rawHost.trimmingCharacters(in: CharacterSet(charactersIn: "[]"))
        guard !cleanHost.contains(where: { $0.isWhitespace || $0 == "/" || $0 == "@" }) else {
            throw ProxyDraftError.message("代理 IP/域名 格式无效")
        }

        let portText = port.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let portNum = Int(portText), (1...65535).contains(portNum) else {
            throw ProxyDraftError.message("请填写有效的代理端口号 (1-65535)")
        }

        let user = username.trimmingCharacters(in: .whitespacesAndNewlines)
        let pass = password
        if user.isEmpty && !pass.isEmpty {
            throw ProxyDraftError.message("填写代理密码时请同时填写用户名")
        }

        var comps = URLComponents()
        comps.scheme = type.rawValue
        comps.host = cleanHost
        comps.port = portNum
        if !user.isEmpty {
            comps.user = user
            if !pass.isEmpty {
                comps.password = pass
            }
        }
        guard let urlString = comps.string else {
            throw ProxyDraftError.message("无法生成有效的代理地址")
        }
        return (urlString, urlString)
    }

    var maskedPreview: String? {
        let trimmedHost = host.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedPort = port.trimmingCharacters(in: .whitespacesAndNewlines)
        guard type != .none, !trimmedHost.isEmpty, !trimmedPort.isEmpty else { return nil }
        let formattedHost = trimmedHost.contains(":") && !trimmedHost.hasPrefix("[") ? "[\(trimmedHost)]" : trimmedHost
        let user = username.trimmingCharacters(in: .whitespacesAndNewlines)
        let auth = user.isEmpty ? "" : "\(user)\(password.isEmpty ? "" : ":****")@"
        return "\(type.rawValue)://\(auth)\(formattedHost):\(trimmedPort)"
    }
}

struct ProxyConfigSectionContent: View {
    @Binding var draft: ProxyDraft
    var noneLabel: String = "不使用代理（直连/系统默认）"
    var onTestProxy: ((_ httpProxy: String, _ httpsProxy: String) async throws -> ProxyTestResponse)? = nil

    @State private var isTesting = false
    @State private var testFeedback: (ok: Bool, message: String)?

    var body: some View {
        if !draft.customMode {
            Picker("代理类型", selection: $draft.type) {
                ForEach(ProxyType.allCases) { item in
                    Text(item.label(noneLabel: noneLabel)).tag(item)
                }
            }
            .onChange(of: draft.type) { newValue in
                testFeedback = nil
                if newValue != .none && draft.host.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    draft.host = "127.0.0.1"
                }
            }

            if draft.type != .none {
                TextField("IP / 域名 (如 127.0.0.1)", text: $draft.host)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .keyboardType(.URL)
                    .onChange(of: draft.host) { newValue in
                        testFeedback = nil
                        draft.applyPastedHostIfApplicable(newValue)
                    }
                TextField("端口 (如 7890)", text: $draft.port)
                    .keyboardType(.numberPad)
                    .onChange(of: draft.port) { newValue in
                        testFeedback = nil
                        let filtered = String(newValue.filter(\.isNumber).prefix(5))
                        if filtered != newValue {
                            draft.port = filtered
                        }
                    }
                if let preview = draft.maskedPreview {
                    LabeledContent("生效地址") {
                        Text(preview)
                            .font(.caption.monospaced())
                            .foregroundColor(.secondary)
                    }
                }
            }
        }

        DisclosureGroup("高级选项（鉴权 / 分别设置 / NO_PROXY）") {
            Toggle("分别手动填写 HTTP / HTTPS 代理", isOn: $draft.customMode)
                .onChange(of: draft.customMode) { enabled in
                    testFeedback = nil
                    if enabled {
                        if let built = try? draft.buildPair() {
                            if draft.customHttpProxy.isEmpty { draft.customHttpProxy = built.http }
                            if draft.customHttpsProxy.isEmpty { draft.customHttpsProxy = built.https }
                        }
                    } else {
                        draft.sync(
                            httpProxy: draft.customHttpProxy,
                            httpsProxy: draft.customHttpsProxy,
                            noProxy: draft.noProxy
                        )
                    }
                }

            if draft.customMode {
                TextField("HTTP_PROXY (如 http://127.0.0.1:7890)", text: $draft.customHttpProxy)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("HTTPS_PROXY (如 http://127.0.0.1:7890)", text: $draft.customHttpsProxy)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            } else if draft.type != .none {
                TextField("用户名 (可选)", text: $draft.username)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                SecureField("密码 (可选)", text: $draft.password)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            }

            TextField("NO_PROXY (如 localhost,127.0.0.1)", text: $draft.noProxy)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
        }

        if let onTestProxy {
            Button {
                Task { await runProxyTest(onTestProxy) }
            } label: {
                HStack(spacing: 8) {
                    if isTesting {
                        ProgressView()
                            .controlSize(.small)
                    } else {
                        Image(systemName: "network.badge.shield.half.filled")
                    }
                    Text(isTesting ? "正在测试代理连通性..." : "测试代理连通性")
                }
            }
            .disabled(isTesting)

            if let feedback = testFeedback {
                HStack(alignment: .top, spacing: 6) {
                    Image(systemName: feedback.ok ? "checkmark.circle.fill" : "xmark.octagon.fill")
                        .foregroundColor(feedback.ok ? .green : .red)
                    Text(feedback.message)
                        .font(.caption)
                        .foregroundColor(feedback.ok ? .green : .red)
                        .textSelection(.enabled)
                }
            }
        }
    }

    @MainActor
    private func runProxyTest(
        _ handler: (_ httpProxy: String, _ httpsProxy: String) async throws -> ProxyTestResponse
    ) async {
        let pair: (http: String, https: String)
        do {
            pair = try draft.buildPair()
        } catch {
            testFeedback = (false, error.localizedDescription)
            return
        }
        isTesting = true
        testFeedback = nil
        defer { isTesting = false }
        do {
            let res = try await handler(pair.http, pair.https)
            if res.ok {
                let via = (res.proxy ?? "").isEmpty ? "直连" : "via \(res.proxy ?? "")"
                testFeedback = (true, "连接成功 (\(res.latencyMs)ms) · \(via)")
            } else {
                let fallback = res.status.map { "HTTP \($0)" } ?? "连接失败"
                testFeedback = (false, res.error ?? fallback)
            }
        } catch {
            testFeedback = (false, error.localizedDescription)
        }
    }
}
