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
    @State private var tgTesting = false
    @State private var detectedChats: [DetectedChat] = []
    @State private var showLocalNodeSheet = false
    @State private var showRecordsSheet = false
    @State private var showDisabledColabDetails = false

    @State private var proxyDraft = ProxyDraft()

    private var showLocalNodeSection: Bool {
        store.localNodeSupported || localDraft?.enabled == true || store.localNodeConfig?.enabled == true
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
                        colabDispatchAndReleaseSection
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
        .sheet(isPresented: $showLocalNodeSheet) {
            LocalNodeEditorSheet {
                Task { await loadSettings() }
            }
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
        Section("应用更新") {
            LabeledContent("当前版本", value: AppVersion.current.displayString)

            if let rel = store.availableUpdate {
                Button {
                    store.showAppUpdateSheet = true
                } label: {
                    HStack(spacing: 8) {
                        Label("发现新版本 \(rel.displayVersion)", systemImage: "arrow.down.app.fill")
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

                Text("例如 https://gh-proxy.com/，留空直连 GitHub")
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
        if draftConfig != nil {
            Section {
                ProxyConfigSectionContent(
                    draft: $proxyDraft,
                    noneLabel: "不使用代理（直连/系统默认）"
                ) { http, https in
                    try await store.api.testProxy(
                        httpProxy: http.isEmpty ? nil : http,
                        httpsProxy: https.isEmpty ? nil : https
                    )
                }
            } header: {
                Text("全局子进程代理设置")
            } footer: {
                Text("用于 Telegram 推送与 Colab 通信；私有 SSH / 本机节点可在各自编辑页单独覆盖出口代理。")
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

                DisclosureGroup("通知事件订阅（共 11 项）") {
                    HStack(spacing: 8) {
                        Button("全部开启") {
                            applyTelegramPreset(.all)
                        }
                        .buttonStyle(.bordered)
                        .controlSize(.mini)
                        Button("核心告警") {
                            applyTelegramPreset(.core)
                        }
                        .buttonStyle(.bordered)
                        .controlSize(.mini)
                        Button("仅错误与停止") {
                            applyTelegramPreset(.critical)
                        }
                        .buttonStyle(.bordered)
                        .controlSize(.mini)
                    }
                    .padding(.vertical, 2)

                    Toggle("设备创建就绪", isOn: cfg.telegram.notifyDeviceReady)
                    Toggle("设备创建失败", isOn: cfg.telegram.notifyDeviceFail)
                    Toggle("自动抢卡重试进度", isOn: cfg.telegram.notifyRetryProgress)
                    Toggle("设备停止释放", isOn: cfg.telegram.notifyDeviceStop)
                    Toggle("低余额预警", isOn: cfg.telegram.notifyLowBalance)
                    Toggle("长时间运行超时提醒", isOn: cfg.telegram.notifyRuntimeAlert)
                    Toggle("Jasna 任务完成", isOn: cfg.telegram.notifyJasnaDone)
                    Toggle("Jasna 任务失败", isOn: cfg.telegram.notifyJasnaFailed)
                    Toggle("Jasna 上传影片完成", isOn: cfg.telegram.notifyJasnaUploaded)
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
                if let pubKey = st.keys.first(where: { !$0.publicKey.isEmpty })?.publicKey {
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
        if let local = localDraft {
            Section("本机 Linux GPU 节点 (local::host)") {
                Toggle(
                    "启用本机 Linux GPU 节点",
                    isOn: Binding(
                        get: { local.enabled },
                        set: { next in
                            var updated = local
                            updated.enabled = next
                            localDraft = updated
                            Task {
                                savingLocalNode = true
                                _ = await store.saveLocalNode(updated)
                                savingLocalNode = false
                            }
                        }
                    )
                )
                .disabled(savingLocalNode)

                Button {
                    showLocalNodeSheet = true
                } label: {
                    HStack {
                        Label("配置路径、CUDA GPU 与代理", systemImage: "desktopcomputer")
                        Spacer()
                        Text(local.name.isEmpty ? "local-gpu" : local.name)
                            .font(.caption.monospaced())
                            .foregroundColor(.secondary)
                    }
                }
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
            Section {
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
                Stepper(
                    "Pro+ / Ultra 回收时长：\(SessionRuntimeStats.formatRuntimeHours(cfg.colabRuntimeHoursProPlus.wrappedValue)) 小时",
                    value: cfg.colabRuntimeHoursProPlus,
                    in: SessionRuntimeStats.minColabRuntimeHours...SessionRuntimeStats.maxColabRuntimeHours,
                    step: 0.5
                )
                Stepper(
                    "Pro 及其他回收时长：\(SessionRuntimeStats.formatRuntimeHours(cfg.colabRuntimeHoursPro.wrappedValue)) 小时",
                    value: cfg.colabRuntimeHoursPro,
                    in: SessionRuntimeStats.minColabRuntimeHours...SessionRuntimeStats.maxColabRuntimeHours,
                    step: 0.5
                )
                Stepper("Colab 低余额预警：\(Int(cfg.alertLowBalance.wrappedValue)) CU", value: cfg.alertLowBalance, in: 0...500, step: 5)
                Stepper("长时间运行提醒：每 \(cfg.runtimeAlertIntervalHours.wrappedValue) 小时", value: cfg.runtimeAlertIntervalHours, in: 1...24, step: 1)

                Button {
                    Task { await checkCLIUpdate() }
                } label: {
                    Label("检查 colab-cli 更新", systemImage: "arrow.down.app")
                }
            } header: {
                Text("Colab CLI 与认证")
            } footer: {
                Text("回收时长用于计算各套餐设备剩余可用时间、回收倒计时与临近回收预警（支持 0.5 小时步进，如 3.5 小时）；默认 Pro+ / Ultra 为 24 小时，Pro 及其他为 4 小时。")
            }
        }
    }

    private static let colabDispatchLimitDeviceTypes: [(id: String, subtitle: String)] = [
        ("G4", "RTX PRO 6000"),
        ("L4", "24GB"),
        ("T4", "16GB"),
        ("A100", "40/80GB"),
        ("H100", "80GB"),
        ("V100", "16GB"),
    ]

    private func dispatchMinHoursBinding(for deviceType: String, cfg: Binding<AppConfig>) -> Binding<Double> {
        Binding(
            get: {
                max(0, cfg.wrappedValue.colabDispatchMinRemainingHours[deviceType] ?? 0)
            },
            set: { next in
                let rounded = (max(0, min(SessionRuntimeStats.maxColabRuntimeHours, next)) * 100).rounded() / 100
                if rounded <= 0 {
                    cfg.wrappedValue.colabDispatchMinRemainingHours.removeValue(forKey: deviceType)
                    cfg.wrappedValue.colabAutoReleaseIdleDevices.removeValue(forKey: deviceType)
                } else {
                    cfg.wrappedValue.colabDispatchMinRemainingHours[deviceType] = rounded
                }
            }
        )
    }

    private func autoReleaseIdleBinding(for deviceType: String, cfg: Binding<AppConfig>) -> Binding<Bool> {
        Binding(
            get: {
                (cfg.wrappedValue.colabDispatchMinRemainingHours[deviceType] ?? 0) > 0
                    && (cfg.wrappedValue.colabAutoReleaseIdleDevices[deviceType] ?? false)
            },
            set: { next in
                if next && (cfg.wrappedValue.colabDispatchMinRemainingHours[deviceType] ?? 0) > 0 {
                    cfg.wrappedValue.colabAutoReleaseIdleDevices[deviceType] = true
                } else {
                    cfg.wrappedValue.colabAutoReleaseIdleDevices.removeValue(forKey: deviceType)
                }
            }
        )
    }

    private func dispatchLimitRow(id: String, subtitle: String, cfg: Binding<AppConfig>) -> some View {
        let binding = dispatchMinHoursBinding(for: id, cfg: cfg)
        let val = binding.wrappedValue
        return VStack(alignment: .leading, spacing: 8) {
            Stepper(value: binding, in: 0...SessionRuntimeStats.maxColabRuntimeHours, step: 0.5) {
                HStack {
                    VStack(alignment: .leading, spacing: 1) {
                        Text(id)
                            .font(.subheadline.weight(.semibold).monospaced())
                        Text(subtitle)
                            .font(.caption2)
                            .foregroundColor(.secondary)
                    }
                    Spacer()
                    Text(val > 0 ? "< \(SessionRuntimeStats.formatRuntimeHours(val)) 小时停发" : "不限制")
                        .font(.caption.monospacedDigit())
                        .foregroundColor(val > 0 ? .orange : .secondary)
                }
            }

            Toggle(isOn: autoReleaseIdleBinding(for: id, cfg: cfg)) {
                VStack(alignment: .leading, spacing: 1) {
                    Text("空闲自动释放")
                        .font(.caption.weight(.medium))
                    Text(val > 0 ? "剩余低于 \(SessionRuntimeStats.formatRuntimeHours(val)) 小时且空闲时释放" : "需先设置停发时长")
                        .font(.caption2)
                        .foregroundColor(.secondary)
                }
            }
            .disabled(val <= 0)
            .opacity(val > 0 ? 1.0 : 0.5)
        }
    }

    @ViewBuilder
    private var colabDispatchAndReleaseSection: some View {
        if let cfg = Binding($draftConfig) {
            Section {
                ForEach(Self.colabDispatchLimitDeviceTypes, id: \.id) { item in
                    dispatchLimitRow(id: item.id, subtitle: item.subtitle, cfg: cfg)
                }
            } header: {
                Text("派发保护与空闲自动释放")
            } footer: {
                Text("按机型配置剩余可用时间低于设定下限（0 表示不限）时暂停派发新任务；对应机型开启「空闲自动释放」后，设备在无任务、无下载、无终端命令、GPU 空闲且剩余时间低于该停发下限时自动释放（右上角点「保存配置」生效）。")
            }
        }
    }

    private var colabDiagnosticsSection: some View {
        Section("Colab 日志与诊断") {
            Button {
                store.openLogCenter(mode: "cli")
            } label: {
                Label("前往日志中心查看 colab.log", systemImage: "doc.plaintext")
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
            store.applySettingsConfig(res.config)
            proxyDraft.sync(
                httpProxy: res.persisted.httpProxy,
                httpsProxy: res.persisted.httpsProxy,
                noProxy: res.persisted.noProxy
            )
        }
        sshKeyStatus = try? await store.api.listSSHKeys()
    }

    private func saveRemoteSettings() async {
        guard var draft = draftConfig else { return }
        do {
            let pair = try proxyDraft.buildPair()
            draft.httpProxy = pair.http
            draft.httpsProxy = pair.https
            draft.noProxy = proxyDraft.trimmedNoProxy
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
            store.applySettingsConfig(updated.config)
            proxyDraft.sync(
                httpProxy: updated.persisted.httpProxy,
                httpsProxy: updated.persisted.httpsProxy,
                noProxy: updated.persisted.noProxy
            )
            clearTelegramToken = false
            store.showToast(.success, title: "后端设置已保存")
            await store.refreshAll()
        } catch {
            store.showToast(.error, title: "保存设置失败", detail: error.localizedDescription)
        }
    }

    private enum TelegramPreset {
        case all
        case core
        case critical
    }

    private func applyTelegramPreset(_ preset: TelegramPreset) {
        guard var tg = draftConfig?.telegram else { return }
        switch preset {
        case .all:
            tg.notifyDeviceReady = true
            tg.notifyDeviceFail = true
            tg.notifyRetryProgress = true
            tg.notifyDeviceStop = true
            tg.notifyLowBalance = true
            tg.notifyRuntimeAlert = true
            tg.notifyJasnaDone = true
            tg.notifyJasnaFailed = true
            tg.notifyJasnaUploaded = true
            tg.notifyExecDone = true
            tg.notifyInstallDone = true
        case .core:
            tg.notifyDeviceReady = true
            tg.notifyDeviceFail = true
            tg.notifyRetryProgress = false
            tg.notifyDeviceStop = true
            tg.notifyLowBalance = true
            tg.notifyRuntimeAlert = true
            tg.notifyJasnaDone = true
            tg.notifyJasnaFailed = true
            tg.notifyJasnaUploaded = true
            tg.notifyExecDone = false
            tg.notifyInstallDone = false
        case .critical:
            tg.notifyDeviceReady = false
            tg.notifyDeviceFail = true
            tg.notifyRetryProgress = false
            tg.notifyDeviceStop = true
            tg.notifyLowBalance = true
            tg.notifyRuntimeAlert = true
            tg.notifyJasnaDone = false
            tg.notifyJasnaFailed = true
            tg.notifyJasnaUploaded = false
            tg.notifyExecDone = false
            tg.notifyInstallDone = false
        }
        draftConfig?.telegram = tg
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
