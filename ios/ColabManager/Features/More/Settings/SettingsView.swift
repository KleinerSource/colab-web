import SwiftUI

private enum SettingsGroup: String, CaseIterable, Identifiable {
    case app
    case ssh
    case colab

    var id: String { rawValue }

    var title: String {
        switch self {
        case .app: return "程序配置"
        case .ssh: return "SSH 配置"
        case .colab: return "Colab 配置"
        }
    }
}

struct SettingsView: View {
    @EnvironmentObject private var store: AppStore

    @State private var activeGroup: SettingsGroup = .app
    @State private var settingsMeta: SettingsResponse?
    @State private var draftConfig: AppConfig?
    @State private var localDraft: LocalNodeConfig?
    @State private var savingLocalNode = false
    @State private var clearTelegramToken = false
    @State private var sshKeyStatus: SSHKeyStatus?
    @State private var saving = false
    @State private var proxyTesting = false
    @State private var tgTesting = false
    @State private var detectedChats: [DetectedChat] = []
    @State private var showLogsSheet = false
    @State private var showRecordsSheet = false
    @State private var showDisabledColabDetails = false

    @State private var proxyType: ProxyType = .none
    @State private var proxyHost = ""
    @State private var proxyPort = ""
    @State private var proxyUsername = ""
    @State private var proxyPassword = ""
    @State private var proxyCustomMode = false

    private var showLocalNodeSection: Bool {
        localDraft?.enabled == true || store.localNodeConfig?.enabled == true
    }

    private var isColabEnabled: Bool {
        draftConfig?.colabEnabled ?? store.colabEnabled
    }

    var body: some View {
        VStack(spacing: 0) {
            groupPickerBar

            Form {
                switch activeGroup {
                case .app:
                    localPreferencesSection
                    appUpdateSection
                    proxySection
                    telegramSection
                case .ssh:
                    sshKeysSection
                    if showLocalNodeSection {
                        localNodeSection
                    }
                case .colab:
                    colabToggleSection
                    if isColabEnabled || showDisabledColabDetails {
                        colabConfigSection
                        colabDiagnosticsSection
                    }
                }
            }
            .reliableRefreshable {
                await loadSettings()
            }
        }
        .background(AppTheme.canvasBackground)
        .navigationTitle("系统设置")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .navigationBarTrailing) {
                if activeGroup != .ssh {
                    Button {
                        Task { await saveRemoteSettings() }
                    } label: {
                        if saving {
                            ProgressView()
                        } else {
                            Text("保存配置").fontWeight(.semibold)
                        }
                    }
                    .disabled(saving || draftConfig == nil)
                }
            }
        }
        .task {
            await loadSettings()
        }
        .sheet(isPresented: $showLogsSheet) {
            SystemLogsSheet()
                .environmentObject(store)
        }
        .sheet(isPresented: $showRecordsSheet) {
            TelegramRecordsSheet()
                .environmentObject(store)
        }
    }

    private var groupPickerBar: some View {
        VStack(spacing: 0) {
            Picker("设置分组", selection: $activeGroup) {
                ForEach(SettingsGroup.allCases) { group in
                    Text(group.title).tag(group)
                }
            }
            .pickerStyle(.segmented)
            .padding(.horizontal, 16)
            .padding(.vertical, 10)
            Divider()
        }
        .background(AppTheme.canvasBackground)
    }

    // MARK: - Group 1: 程序配置

    private var localPreferencesSection: some View {
        Section("iOS 客户端偏好") {
            Picker("外观主题", selection: Binding(
                get: { store.preferences.appearanceMode },
                set: { store.preferences.appearanceMode = $0 }
            )) {
                ForEach(AppearanceMode.allCases) { mode in
                    Text(mode.label).tag(mode)
                }
            }
            Stepper(
                "终端字号：\(Int(store.preferences.terminalFontSize)) pt",
                value: $store.preferences.terminalFontSize,
                in: 9...22,
                step: 1
            )
            Toggle("触觉震动反馈", isOn: $store.preferences.hapticsEnabled)
            Stepper(
                store.preferences.autoRefreshSec == 0
                    ? "后台自动刷新：关闭"
                    : "后台自动刷新：\(store.preferences.autoRefreshSec) 秒",
                value: $store.preferences.autoRefreshSec,
                in: 0...120,
                step: 5
            )
        }
    }

    private var appUpdateSection: some View {
        Section("应用更新（巨魔 TrollStore）") {
            LabeledContent("当前版本", value: AppVersion.current.displayString)

            if let rel = store.availableUpdate {
                Button {
                    store.showAppUpdateSheet = true
                } label: {
                    HStack(spacing: 8) {
                        Label("发现新版本 \(rel.displayVersion) · 巨魔安装", systemImage: "arrow.down.app.fill")
                            .foregroundColor(.blue)
                        Spacer()
                        StatusBadge(text: "更新", color: .blue, compact: true, dot: true)
                    }
                }
            } else if let rel = store.latestCheckedRelease {
                Button {
                    store.showAppUpdateSheet = true
                } label: {
                    HStack {
                        Text("最新构建")
                            .foregroundColor(.primary)
                        Spacer()
                        Text(rel.displayVersion)
                            .font(.caption.monospaced())
                            .foregroundColor(.secondary)
                    }
                }
            }

            Button {
                Task { await store.checkAppUpdate(manual: true) }
            } label: {
                HStack {
                    Label("检查应用更新", systemImage: "arrow.triangle.2.circlepath")
                    if store.isCheckingAppUpdate {
                        Spacer()
                        ProgressView()
                    }
                }
            }
            .disabled(store.isCheckingAppUpdate)

            Toggle("启动时自动检查更新", isOn: $store.preferences.autoCheckAppUpdate)

            DisclosureGroup("更新源与加速设置（高级）") {
                TextField("GitHub 仓库 (owner/repo)", text: $store.preferences.updateGitHubRepo)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .keyboardType(.URL)

                TextField("IPA 下载加速前缀 (可选，留空直连)", text: $store.preferences.updateMirrorPrefix)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .keyboardType(.URL)

                Text("加速前缀示例：https://gh-proxy.com/ ，留空则直连 GitHub Releases 下载并唤起 apple-magnifier:// 安装。")
                    .font(.caption2)
                    .foregroundColor(.secondary)

                if !store.preferences.ignoredUpdateTag.isEmpty {
                    Button {
                        store.clearIgnoredUpdate()
                        store.showToast(.info, title: "已恢复新版本提示")
                    } label: {
                        Label(
                            "恢复已忽略版本提示 (\(store.preferences.ignoredUpdateTag))",
                            systemImage: "bell.badge"
                        )
                    }
                }
            }
        }
    }

    @ViewBuilder
    private var proxySection: some View {
        if let cfg = Binding($draftConfig) {
            Section {
                if !proxyCustomMode {
                    Picker("代理类型", selection: $proxyType) {
                        ForEach(ProxyType.allCases) { item in
                            Text(item.label).tag(item)
                        }
                    }
                    .onChange(of: proxyType) { newValue in
                        if newValue != .none && proxyHost.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                            proxyHost = "127.0.0.1"
                        }
                    }

                    if proxyType != .none {
                        TextField("IP / 域名 (如 127.0.0.1)", text: $proxyHost)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                            .keyboardType(.URL)
                        TextField("端口 (如 7890)", text: $proxyPort)
                            .keyboardType(.numberPad)
                            .onChange(of: proxyPort) { newValue in
                                let filtered = newValue.filter(\.isNumber)
                                if filtered != newValue {
                                    proxyPort = String(filtered.prefix(5))
                                } else if filtered.count > 5 {
                                    proxyPort = String(filtered.prefix(5))
                                }
                            }
                        if let preview = composeStructuredProxyPreview() {
                            LabeledContent("生效地址") {
                                Text(preview)
                                    .font(.caption.monospaced())
                                    .foregroundColor(.secondary)
                            }
                        }
                    }
                }

                DisclosureGroup("高级选项（鉴权 / 分别设置 / NO_PROXY）") {
                    Toggle("分别手动填写 HTTP / HTTPS 代理", isOn: $proxyCustomMode)
                        .onChange(of: proxyCustomMode) { enabled in
                            if enabled {
                                if let built = try? buildProxyPair() {
                                    if cfg.httpProxy.wrappedValue.isEmpty { cfg.httpProxy.wrappedValue = built.http }
                                    if cfg.httpsProxy.wrappedValue.isEmpty { cfg.httpsProxy.wrappedValue = built.https }
                                }
                            } else {
                                syncProxyDraft(
                                    httpProxy: cfg.httpProxy.wrappedValue,
                                    httpsProxy: cfg.httpsProxy.wrappedValue
                                )
                            }
                        }

                    if proxyCustomMode {
                        TextField("HTTP_PROXY (如 http://127.0.0.1:7890)", text: cfg.httpProxy)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                        TextField("HTTPS_PROXY (如 http://127.0.0.1:7890)", text: cfg.httpsProxy)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                    } else if proxyType != .none {
                        TextField("用户名 (可选)", text: $proxyUsername)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                        SecureField("密码 (可选)", text: $proxyPassword)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                    }

                    TextField("NO_PROXY (如 localhost,127.0.0.1)", text: cfg.noProxy)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                }

                Button {
                    Task { await testProxy() }
                } label: {
                    HStack {
                        Label("测试代理连通性", systemImage: "network")
                        if proxyTesting {
                            Spacer()
                            ProgressView()
                        }
                    }
                }
                .disabled(proxyTesting)
            } header: {
                Text("全局子进程代理设置")
            } footer: {
                Text("用于 Telegram 推送与 Colab 通信；私有 SSH 节点可在节点编辑页单独覆盖出口代理。")
            }
        }
    }

    @ViewBuilder
    private var telegramSection: some View {
        if let cfg = Binding($draftConfig) {
            Section("Telegram 实时通知") {
                Toggle("启用 Telegram 通知", isOn: cfg.telegram.enabled)
                SecureField(
                    settingsMeta?.telegramTokenSet == true ? "已设置 (\(settingsMeta?.telegramTokenMasked ?? "***"))，留空保持不变" : "Bot Token",
                    text: cfg.telegram.botToken
                )
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()

                TextField("Chat ID", text: cfg.telegram.chatId)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("Topic / Thread ID (可选)", text: cfg.telegram.messageThreadId)
                    .textInputAutocapitalization(.never)
                TextField("自定义 API Base URL (可选)", text: cfg.telegram.apiBaseUrl)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                Toggle("静默推送 (Silent)", isOn: cfg.telegram.silent)

                if settingsMeta?.telegramTokenSet == true {
                    Toggle("保存时清除 Bot Token", isOn: $clearTelegramToken)
                        .tint(.red)
                }

                DisclosureGroup("通知事件订阅") {
                    Toggle("设备创建就绪", isOn: cfg.telegram.notifyDeviceReady)
                    Toggle("设备创建失败", isOn: cfg.telegram.notifyDeviceFail)
                    Toggle("设备停止释放", isOn: cfg.telegram.notifyDeviceStop)
                    Toggle("低余额预警", isOn: cfg.telegram.notifyLowBalance)
                    Toggle("Jasna 任务完成", isOn: cfg.telegram.notifyJasnaDone)
                    Toggle("Jasna 任务失败", isOn: cfg.telegram.notifyJasnaFailed)
                    Toggle("Jasna 上传 GD 完成", isOn: cfg.telegram.notifyJasnaUploaded)
                    Toggle("工作台执行完成", isOn: cfg.telegram.notifyExecDone)
                    Toggle("包安装完成", isOn: cfg.telegram.notifyInstallDone)
                }

                Button {
                    Task { await detectTelegramChats() }
                } label: {
                    Label("自动探测最近对话 Chat ID", systemImage: "magnifyingglass")
                }

                if !detectedChats.isEmpty {
                    ForEach(detectedChats) { chat in
                        Button {
                            draftConfig?.telegram.chatId = chat.chatId
                            store.showToast(.info, title: "已填入 Chat ID", detail: chat.title)
                        } label: {
                            HStack {
                                Text(chat.title.isEmpty ? chat.type : chat.title)
                                Spacer()
                                Text(chat.chatId)
                                    .font(.caption.monospaced())
                                    .foregroundColor(.secondary)
                            }
                        }
                    }
                }

                Button {
                    Task { await testTelegram() }
                } label: {
                    HStack {
                        Label("发送测试消息", systemImage: "paperplane.fill")
                        if tgTesting {
                            Spacer()
                            ProgressView()
                        }
                    }
                }
                .disabled(tgTesting)

                Button("查看通知发送记录") {
                    showRecordsSheet = true
                }
            }
        }
    }

    // MARK: - Group 2: SSH 配置

    private var sshKeysSection: some View {
        Section("SSH 密钥托管") {
            if let st = sshKeyStatus {
                HStack {
                    Text("就绪状态")
                    Spacer()
                    StatusBadge(text: st.ready ? "已就绪" : "待生成", color: st.ready ? .green : .orange)
                }
                if let active = st.activePath {
                    LabeledContent("当前密钥", value: (active as NSString).lastPathComponent)
                }
                if let pubKey = st.keys.first(where: { $0.publicKey?.isEmpty == false })?.publicKey {
                    Button {
                        UIPasteboard.general.string = pubKey
                        store.showToast(.success, title: "已复制 SSH 公钥")
                    } label: {
                        Label("复制当前公钥", systemImage: "doc.on.doc")
                    }
                }
                Button {
                    Task { await generateSSHKey(overwrite: st.ready) }
                } label: {
                    Label(st.ready ? "重新生成托管 Ed25519 密钥" : "一键生成 Ed25519 密钥", systemImage: "key.fill")
                }
            } else {
                ProgressView()
            }
        }
    }

    @ViewBuilder
    private var localNodeSection: some View {
        if let local = Binding($localDraft) {
            Section("本机 Linux GPU 节点 (local::host)") {
                Toggle("启用本机 Linux GPU 节点", isOn: local.enabled)
                if local.enabled.wrappedValue {
                    TextField("本机节点名称 (如 local-gpu)", text: local.name)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField(
                        "本机工作目录 (可选)",
                        text: Binding(
                            get: { local.workDir.wrappedValue ?? "" },
                            set: { local.workDir.wrappedValue = $0.isEmpty ? nil : $0 }
                        )
                    )
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                }
                Button {
                    guard let cfgToSave = localDraft else { return }
                    Task {
                        savingLocalNode = true
                        _ = await store.saveLocalNode(cfgToSave)
                        savingLocalNode = false
                    }
                } label: {
                    HStack {
                        Label(savingLocalNode ? "正在保存本机节点..." : "保存本机节点配置", systemImage: "desktopcomputer")
                        if savingLocalNode {
                            Spacer()
                            ProgressView()
                        }
                    }
                }
                .disabled(savingLocalNode)
            }
        }
    }

    // MARK: - Group 3: Colab 配置

    @ViewBuilder
    private var colabToggleSection: some View {
        if let cfg = Binding($draftConfig) {
            Section {
                Toggle(
                    "启用 Google Colab 扩展",
                    isOn: Binding(
                        get: { cfg.colabEnabled.wrappedValue ?? false },
                        set: { cfg.colabEnabled.wrappedValue = $0 }
                    )
                )
                if !(cfg.colabEnabled.wrappedValue ?? false) {
                    Button {
                        showDisabledColabDetails.toggle()
                    } label: {
                        Label(
                            showDisabledColabDetails ? "收起底层配置" : "展开查看底层配置",
                            systemImage: showDisabledColabDetails ? "chevron.up" : "chevron.down"
                        )
                    }
                }
            } header: {
                Text("Google Colab 扩展")
            } footer: {
                Text("关闭后将隐藏 Colab 账号配额、工作台与会话创建入口，仅管理本机与私有 SSH GPU 节点（修改后请点右上角「保存配置」生效）。")
            }
        }
    }

    @ViewBuilder
    private var colabConfigSection: some View {
        if let cfg = Binding($draftConfig) {
            Section("Colab CLI 与认证") {
                Picker("Colab 认证模式 (--auth)", selection: cfg.authMode) {
                    Text("oauth2").tag("oauth2")
                    Text("adc").tag("adc")
                }
                .pickerStyle(.segmented)

                TextField("colab-cli 二进制路径", text: cfg.colabBin)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("配置文件 / 会话状态路径 (--config)", text: cfg.sessionConfigPath)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("OAuth Client Config (-c，可选)", text: cfg.oauthConfigPath)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                Stepper("Colab 低余额预警：\(Int(cfg.alertLowBalance.wrappedValue)) CU", value: cfg.alertLowBalance, in: 0...500, step: 5)

                Button {
                    Task { await checkCLIUpdate() }
                } label: {
                    Label("检查 colab-cli 更新", systemImage: "arrow.down.app")
                }
            }
        }
    }

    private var colabDiagnosticsSection: some View {
        Section("Colab 日志与诊断") {
            Button {
                showLogsSheet = true
            } label: {
                Label("查看后端系统日志", systemImage: "doc.plaintext")
            }
        }
    }

    // MARK: - Actions & Helpers

    private func loadSettings() async {
        await store.refreshNodesConfigOnly()
        localDraft = store.localNodeConfig ?? LocalNodeConfig()
        if let res = try? await store.api.getSettings() {
            settingsMeta = res
            draftConfig = res.persisted
            syncProxyDraft(httpProxy: res.persisted.httpProxy, httpsProxy: res.persisted.httpsProxy)
        }
        sshKeyStatus = try? await store.api.listSSHKeys()
    }

    private func saveRemoteSettings() async {
        guard var draft = draftConfig else { return }
        do {
            let pair = try buildProxyPair()
            draft.httpProxy = pair.http
            draft.httpsProxy = pair.https
            draftConfig = draft
        } catch {
            store.showToast(.error, title: "代理配置无效", detail: error.localizedDescription)
            return
        }
        saving = true
        defer { saving = false }
        do {
            let updated = try await store.api.updateSettings(draft, clearTelegramToken: clearTelegramToken)
            settingsMeta = updated
            draftConfig = updated.persisted
            syncProxyDraft(httpProxy: updated.persisted.httpProxy, httpsProxy: updated.persisted.httpsProxy)
            clearTelegramToken = false
            store.showToast(.success, title: "后端设置已保存")
            await store.refreshAll()
        } catch {
            store.showToast(.error, title: "保存设置失败", detail: error.localizedDescription)
        }
    }

    private func testProxy() async {
        let pair: (http: String, https: String)
        do {
            pair = try buildProxyPair()
        } catch {
            store.showToast(.error, title: "代理配置无效", detail: error.localizedDescription)
            return
        }
        proxyTesting = true
        defer { proxyTesting = false }
        do {
            let res = try await store.api.testProxy(httpProxy: pair.http, httpsProxy: pair.https)
            if res.ok {
                store.showToast(.success, title: "代理连通正常", detail: "HTTP \(res.status ?? 200) · \(res.latencyMs)ms")
            } else {
                store.showToast(.error, title: "连通测试失败", detail: res.error)
            }
        } catch {
            store.showToast(.error, title: "测试失败", detail: error.localizedDescription)
        }
    }

    private func syncProxyDraft(httpProxy: String, httpsProxy: String) {
        let http = httpProxy.trimmingCharacters(in: .whitespacesAndNewlines)
        let https = httpsProxy.trimmingCharacters(in: .whitespacesAndNewlines)

        if http.isEmpty && https.isEmpty {
            proxyCustomMode = false
            proxyType = .none
            proxyHost = ""
            proxyPort = ""
            proxyUsername = ""
            proxyPassword = ""
            return
        }

        if !http.isEmpty && !https.isEmpty && http != https {
            proxyCustomMode = true
            return
        }

        let single = https.isEmpty ? http : https
        guard
            let comps = URLComponents(string: single),
            let scheme = comps.scheme?.lowercased(),
            let type = ProxyType(rawValue: scheme),
            type != .none,
            let host = comps.host, !host.isEmpty,
            let port = comps.port, (1...65535).contains(port),
            comps.path.isEmpty || comps.path == "/"
        else {
            proxyCustomMode = true
            return
        }

        proxyCustomMode = false
        proxyType = type
        proxyHost = host
        proxyPort = String(port)
        proxyUsername = comps.user ?? ""
        proxyPassword = comps.password ?? ""
    }

    private func buildProxyPair() throws -> (http: String, https: String) {
        if proxyCustomMode {
            let http = draftConfig?.httpProxy.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            let https = draftConfig?.httpsProxy.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            return (http, https)
        }
        if proxyType == .none {
            return ("", "")
        }

        let rawHost = proxyHost.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !rawHost.isEmpty else {
            throw ProxyDraftError.message("请填写代理服务器 IP 或域名")
        }
        let cleanHost = rawHost.trimmingCharacters(in: CharacterSet(charactersIn: "[]"))
        guard !cleanHost.contains(where: { $0.isWhitespace || $0 == "/" || $0 == "@" }) else {
            throw ProxyDraftError.message("代理 IP/域名 格式无效")
        }

        let portText = proxyPort.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let portNum = Int(portText), (1...65535).contains(portNum) else {
            throw ProxyDraftError.message("请填写有效的代理端口号 (1-65535)")
        }

        let user = proxyUsername.trimmingCharacters(in: .whitespacesAndNewlines)
        let pass = proxyPassword
        if user.isEmpty && !pass.isEmpty {
            throw ProxyDraftError.message("填写代理密码时请同时填写用户名")
        }

        var comps = URLComponents()
        comps.scheme = proxyType.rawValue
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

    private func composeStructuredProxyPreview() -> String? {
        let host = proxyHost.trimmingCharacters(in: .whitespacesAndNewlines)
        let port = proxyPort.trimmingCharacters(in: .whitespacesAndNewlines)
        guard proxyType != .none, !host.isEmpty, !port.isEmpty else { return nil }
        let formattedHost = host.contains(":") && !host.hasPrefix("[") ? "[\(host)]" : host
        let user = proxyUsername.trimmingCharacters(in: .whitespacesAndNewlines)
        let auth = user.isEmpty ? "" : "\(user)\(proxyPassword.isEmpty ? "" : ":****")@"
        return "\(proxyType.rawValue)://\(auth)\(formattedHost):\(port)"
    }

    private func generateSSHKey(overwrite: Bool) async {
        do {
            sshKeyStatus = try await store.api.generateSSHKey(overwrite: overwrite)
            store.showToast(.success, title: "Ed25519 密钥已生成")
            await store.refreshAll()
        } catch {
            store.showToast(.error, title: "生成密钥失败", detail: error.localizedDescription)
        }
    }

    private func detectTelegramChats() async {
        do {
            detectedChats = try await store.api.detectTelegramChats(draftConfig?.telegram)
            if detectedChats.isEmpty {
                store.showToast(.info, title: "未发现新对话", detail: "请先在 Telegram 给 Bot 发送一条消息后重试")
            }
        } catch {
            store.showToast(.error, title: "探测失败", detail: error.localizedDescription)
        }
    }

    private func testTelegram() async {
        tgTesting = true
        defer { tgTesting = false }
        do {
            let res = try await store.api.testTelegram(draftConfig?.telegram)
            store.showToast(.success, title: "发送成功", detail: res.message)
        } catch {
            store.showToast(.error, title: "发送失败", detail: error.localizedDescription)
        }
    }

    private func checkCLIUpdate() async {
        do {
            let res = try await store.api.checkUpdate()
            if res.updateAvailable {
                store.showToast(.info, title: "发现新版 colab-cli", detail: "当前 \(res.cliVersion) -> 最新 \(res.latestVersion ?? "-")")
            } else {
                store.showToast(.success, title: "colab-cli 已是最新", detail: "v\(res.cliVersion)")
            }
        } catch {
            store.showToast(.error, title: "检查更新失败", detail: error.localizedDescription)
        }
    }
}

private struct SystemLogsSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    @State private var lines: [String] = []
    @State private var query = ""
    @State private var loading = false

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 0) {
                    if loading && lines.isEmpty {
                        ProgressView().padding()
                    } else {
                        Text(lines.isEmpty ? "暂无日志" : lines.joined(separator: "\n"))
                            .font(.system(size: 11, design: .monospaced))
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(12)
                            .textSelection(.enabled)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(AlwaysBounceVerticalAnchor())
            }
            .alwaysBounceVertically()
            .reliableRefreshable {
                await load()
            }
            .navigationTitle("colab.log")
            .navigationBarTitleDisplayMode(.inline)
            .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always), prompt: "过滤日志")
            .onSubmit(of: .search) { Task { await load() } }
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
            }
            .task { await load() }
        }
    }

    private func load() async {
        loading = true
        defer { loading = false }
        if let res = try? await store.api.systemLogs(lines: 300, q: query) {
            lines = res.lines
        }
    }
}

private struct TelegramRecordsSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss
    @State private var records: [NotificationRecord] = []

    var body: some View {
        NavigationStack {
            List {
                if records.isEmpty {
                    Text("暂无推送记录").foregroundColor(.secondary)
                } else {
                    ForEach(records) { rec in
                        VStack(alignment: .leading, spacing: 4) {
                            HStack {
                                Text(rec.title).font(.subheadline.weight(.medium))
                                Spacer()
                                StatusBadge(text: rec.success ? "成功" : "失败", color: rec.success ? .green : .red)
                            }
                            Text("\(rec.eventType) · \(DateFormatters.formatShort(rec.sentAt))")
                                .font(.caption2)
                                .foregroundColor(.secondary)
                            if let err = rec.error, !err.isEmpty {
                                Text(err).font(.caption2).foregroundColor(.red)
                            }
                        }
                    }
                }
            }
            .navigationTitle("Telegram 发送记录")
            .navigationBarTitleDisplayMode(.inline)
            .reliableRefreshable {
                await loadRecords()
            }
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
            }
            .task {
                await loadRecords()
            }
        }
    }

    private func loadRecords() async {
        records = (try? await store.api.telegramRecords()) ?? []
    }
}

private enum ProxyType: String, CaseIterable, Identifiable {
    case none
    case http
    case https
    case socks5
    case socks5h

    var id: String { rawValue }

    var label: String {
        switch self {
        case .none: return "不使用代理（直连/系统默认）"
        case .http: return "HTTP (http://)"
        case .https: return "HTTPS (https://)"
        case .socks5: return "SOCKS5 (socks5://)"
        case .socks5h: return "SOCKS5H (socks5h://)"
        }
    }
}

private enum ProxyDraftError: LocalizedError {
    case message(String)

    var errorDescription: String? {
        if case .message(let msg) = self { return msg }
        return nil
    }
}
