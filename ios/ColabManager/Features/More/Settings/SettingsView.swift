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
    @Environment(\.colorScheme) private var colorScheme

    @State private var activeGroup: SettingsGroup = .app
    @State private var settingsMeta: SettingsResponse?
    @State private var initialConfig: AppConfig?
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
    @State private var selectedPolicyTier: String = "pro_plus"

    @State private var initialProxyDraft = ProxyDraft()
    @State private var proxyDraft = ProxyDraft()

    private func normalizedRemoteConfig(_ cfg: AppConfig) -> AppConfig {
        var norm = cfg
        norm.colabEnabled = cfg.colabEnabled ?? false
        norm.httpProxy = ""
        norm.httpsProxy = ""
        norm.noProxy = ""
        norm.colabDispatchMinRemainingMinutesPro = cfg.colabDispatchMinRemainingMinutesPro.filter { $0.value > 0 }
        norm.colabDispatchMinRemainingMinutesProPlus = cfg.colabDispatchMinRemainingMinutesProPlus.filter { $0.value > 0 }
        norm.colabAutoReleaseIdleDevicesPro = cfg.colabAutoReleaseIdleDevicesPro.filter { $0.value }
        norm.colabAutoReleaseIdleDevicesProPlus = cfg.colabAutoReleaseIdleDevicesProPlus.filter { $0.value }
        return norm
    }

    private var hasUnsavedRemoteChanges: Bool {
        guard let draft = draftConfig, let initial = initialConfig else {
            return false
        }
        if clearTelegramToken {
            return true
        }
        if proxyDraft != initialProxyDraft {
            return true
        }
        return normalizedRemoteConfig(draft) != normalizedRemoteConfig(initial)
    }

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
                    proxySection
                    jasnaDefaultPathsSection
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
                        colabReleaseGuardSection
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
                    .disabled(saving || draftConfig == nil || !hasUnsavedRemoteChanges)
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
    private var jasnaDefaultPathsSection: some View {
        if let cfg = Binding($draftConfig) {
            let previewBase = cfg.wrappedValue.jasna.workDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                ? "~/jasna-work"
                : cfg.wrappedValue.jasna.workDir.trimmingCharacters(in: .whitespacesAndNewlines)
            Section {
                TextField("工作目录 work_dir（默认 ~/jasna-work）", text: cfg.jasna.workDir)
                    .font(.callout.monospaced())
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("Jasna 目录 jasna_root（默认 /root/jasna-pipeline）", text: cfg.jasna.jasnaRoot)
                    .font(.callout.monospaced())
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("下载/输入子目录 download_dir（默认 inputs）", text: cfg.jasna.downloadDir)
                    .font(.callout.monospaced())
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("输出子目录 output_dir（默认 outputs）", text: cfg.jasna.outputDir)
                    .font(.callout.monospaced())
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("归档子目录 local_copy_dir（默认 jasna-archive）", text: cfg.jasna.localCopyDir)
                    .font(.callout.monospaced())
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            } header: {
                Text("默认文件路径配置")
            } footer: {
                Text("作为节点与批量部署的默认路径基准。相对子目录自动拼接到 work_dir 下（本机/SSH: \(previewResolvedPath(base: previewBase, val: cfg.wrappedValue.jasna.outputDir, fallback: "outputs")) · Colab: \(previewResolvedPath(base: "/content", val: cfg.wrappedValue.jasna.outputDir, fallback: "outputs"))）。")
            }
        }
    }

    private func previewResolvedPath(base: String, val: String, fallback: String) -> String {
        let trimmed = val.trimmingCharacters(in: .whitespacesAndNewlines)
        let sub = trimmed.isEmpty ? fallback : trimmed
        if sub == "~" || sub.hasPrefix("~/") || sub.hasPrefix("/") {
            return sub
        }
        let b = base.trimmingCharacters(in: .whitespacesAndNewlines)
        if b == "~" {
            return "~/\(sub)"
        }
        let stripped = b.hasSuffix("/") ? String(b.dropLast()) : b
        return stripped.isEmpty ? sub : "\(stripped)/\(sub)"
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

                DisclosureGroup("通知事件订阅（共 12 项）") {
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
                    Toggle("导出与上传实时进度看板", isOn: cfg.telegram.notifyTaskProgress)
                    if draftConfig?.telegram.notifyTaskProgress == true {
                        Stepper(
                            "看板刷新间隔：\(cfg.telegram.taskProgressIntervalSec.wrappedValue) 秒",
                            value: cfg.telegram.taskProgressIntervalSec,
                            in: 5...300,
                            step: 5
                        )
                    }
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

    @ViewBuilder
    private var colabReleaseGuardSection: some View {
        if let cfg = Binding($draftConfig) {
            Section {
                Toggle("运行 Jasna 任务时禁止释放设备", isOn: cfg.colabBlockStopWhenJasnaRunning)
            } header: {
                Text("Colab 释放保护")
            } footer: {
                Text("开启后，正在运行或调度 Jasna 任务的 Colab 设备将直接禁止停止并释放（服务端同步拦截）；关闭时，点击释放仍会弹出双重高危确认提示。")
            }
        }
    }

    @ViewBuilder
    private var colabDispatchAndReleaseSection: some View {
        if let cfg = Binding($draftConfig) {
            let isProPlusTier = selectedPolicyTier == "pro_plus"
            let limits = isProPlusTier
                ? cfg.wrappedValue.colabDispatchMinRemainingMinutesProPlus
                : cfg.wrappedValue.colabDispatchMinRemainingMinutesPro
            let ruleCount = limits.values.filter { $0 > 0 }.count
            let tierMaxHours = isProPlusTier
                ? (cfg.wrappedValue.colabRuntimeHoursProPlus > 0 ? cfg.wrappedValue.colabRuntimeHoursProPlus : SessionRuntimeStats.proPlusColabRuntimeHours)
                : (cfg.wrappedValue.colabRuntimeHoursPro > 0 ? cfg.wrappedValue.colabRuntimeHoursPro : SessionRuntimeStats.standardColabRuntimeHours)
            let tierMaxMinutes = Int((tierMaxHours * 60.0).rounded())

            Section {
                Picker("套餐档位", selection: $selectedPolicyTier) {
                    Text("Pro+ / Ultra").tag("pro_plus")
                    Text("Pro 及其他").tag("pro")
                }
                .pickerStyle(.segmented)

                HStack(spacing: 8) {
                    Text(isProPlusTier
                         ? "参考上限 \(SessionRuntimeStats.formatRuntimeHours(tierMaxHours)) 小时 · 适用 Ultra / Pro+"
                         : "参考上限 \(SessionRuntimeStats.formatRuntimeHours(tierMaxHours)) 小时 · 适用 Pro / PAYG / Free")
                        .font(.caption2)
                        .foregroundColor(.secondary)
                    Spacer(minLength: 4)
                    if ruleCount > 0 {
                        let dangerTint = AppTheme.readableTint(.red, for: colorScheme)
                        Button {
                            clearCurrentTierPolicies(cfg: cfg, isProPlusTier: isProPlusTier)
                        } label: {
                            Text("清空当前档位")
                                .font(.caption2.weight(.semibold))
                                .foregroundColor(dangerTint)
                                .padding(.horizontal, 8)
                                .padding(.vertical, 4)
                                .background(
                                    Capsule().fill(Color.red.opacity(colorScheme == .dark ? 0.16 : 0.10))
                                )
                                .overlay(
                                    Capsule().strokeBorder(dangerTint.opacity(colorScheme == .dark ? 0.40 : 0.30), lineWidth: 0.67)
                                )
                        }
                        .buttonStyle(.plain)
                    }
                }

                ForEach(SessionRuntimeStats.colabDispatchLimitDeviceTypes, id: \.id) { item in
                    tierDispatchPolicyRow(
                        id: item.id,
                        subtitle: item.subtitle,
                        isProPlusTier: isProPlusTier,
                        tierMaxMinutes: tierMaxMinutes,
                        cfg: cfg
                    )
                }
            } header: {
                Text("派发保护与空闲自动释放（按等级自动识别）")
            } footer: {
                Text("系统按设备所属账号订阅等级（Ultra / Pro+ 与 Pro / 其他）自动匹配策略，支持最小 1 分钟精度调节（0 时 0 分表示不限制），点击右上角「保存配置」后生效。")
            }
        }
    }

    private func updateTierDeviceMinutes(
        _ deviceType: String,
        hours: Int,
        minutes: Int,
        isProPlusTier: Bool,
        cfg: Binding<AppConfig>
    ) {
        let safeH = max(0, min(Int(SessionRuntimeStats.maxColabRuntimeHours), hours))
        let safeM = safeH >= Int(SessionRuntimeStats.maxColabRuntimeHours) ? 0 : max(0, min(59, minutes))
        let total = safeH * 60 + safeM
        if isProPlusTier {
            if total <= 0 {
                cfg.wrappedValue.colabDispatchMinRemainingMinutesProPlus.removeValue(forKey: deviceType)
                cfg.wrappedValue.colabAutoReleaseIdleDevicesProPlus.removeValue(forKey: deviceType)
            } else {
                cfg.wrappedValue.colabDispatchMinRemainingMinutesProPlus[deviceType] = total
            }
        } else {
            if total <= 0 {
                cfg.wrappedValue.colabDispatchMinRemainingMinutesPro.removeValue(forKey: deviceType)
                cfg.wrappedValue.colabAutoReleaseIdleDevicesPro.removeValue(forKey: deviceType)
            } else {
                cfg.wrappedValue.colabDispatchMinRemainingMinutesPro[deviceType] = total
            }
        }
    }

    private func clearCurrentTierPolicies(cfg: Binding<AppConfig>, isProPlusTier: Bool) {
        if isProPlusTier {
            cfg.wrappedValue.colabDispatchMinRemainingMinutesProPlus.removeAll()
            cfg.wrappedValue.colabAutoReleaseIdleDevicesProPlus.removeAll()
        } else {
            cfg.wrappedValue.colabDispatchMinRemainingMinutesPro.removeAll()
            cfg.wrappedValue.colabAutoReleaseIdleDevicesPro.removeAll()
        }
    }

    @ViewBuilder
    private func durationMenuChip(
        title: String,
        values: [Int],
        unit: String,
        selected: Int,
        isActive: Bool,
        isWarning: Bool,
        disabled: Bool = false,
        onSelect: @escaping (Int) -> Void
    ) -> some View {
        let activeTint = AppTheme.readableTint(isWarning ? .red : .orange, for: colorScheme)
        let activeFill = (isWarning ? Color.red : Color.orange).opacity(colorScheme == .dark ? 0.16 : 0.11)
        Menu {
            ForEach(values, id: \.self) { v in
                Button {
                    onSelect(v)
                } label: {
                    if v == selected {
                        Label("\(v) \(unit)", systemImage: "checkmark")
                    } else {
                        Text("\(v) \(unit)")
                    }
                }
            }
        } label: {
            HStack(spacing: 4) {
                Text("\(selected) \(unit)")
                    .font(.caption.weight(.semibold).monospacedDigit())
                Image(systemName: "chevron.up.chevron.down")
                    .font(.system(size: 9, weight: .semibold))
                    .opacity(0.75)
            }
            .foregroundColor(disabled ? .secondary : (isActive ? activeTint : .primary))
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .background(
                RoundedRectangle(cornerRadius: 8, style: .continuous)
                    .fill(!disabled && isActive ? activeFill : AppTheme.insetBackground)
            )
            .overlay(
                RoundedRectangle(cornerRadius: 8, style: .continuous)
                    .strokeBorder(
                        !disabled && isActive
                            ? activeTint.opacity(colorScheme == .dark ? 0.42 : 0.35)
                            : AppTheme.hairlineBorder(for: colorScheme),
                        lineWidth: !disabled && isActive ? (colorScheme == .dark ? 0.75 : 0.67) : 0.67
                    )
            )
        }
        .accessibilityLabel(title)
        .buttonStyle(.plain)
        .disabled(disabled)
    }

    @ViewBuilder
    private func tierDispatchPolicyRow(
        id: String,
        subtitle: String,
        isProPlusTier: Bool,
        tierMaxMinutes: Int,
        cfg: Binding<AppConfig>
    ) -> some View {
        let limits = isProPlusTier
            ? cfg.wrappedValue.colabDispatchMinRemainingMinutesProPlus
            : cfg.wrappedValue.colabDispatchMinRemainingMinutesPro
        let releases = isProPlusTier
            ? cfg.wrappedValue.colabAutoReleaseIdleDevicesProPlus
            : cfg.wrappedValue.colabAutoReleaseIdleDevicesPro
        let totalMins = max(0, limits[id] ?? 0)
        let hoursPart = min(Int(SessionRuntimeStats.maxColabRuntimeHours), totalMins / 60)
        let minsPart = hoursPart >= Int(SessionRuntimeStats.maxColabRuntimeHours) ? 0 : (totalMins % 60)
        let hasLimit = totalMins > 0
        let autoReleaseOn = hasLimit && (releases[id] ?? false)
        let exceedsCap = hasLimit && totalMins >= tierMaxMinutes

        let hoursBinding = Binding<Int>(
            get: { hoursPart },
            set: { nextH in
                updateTierDeviceMinutes(id, hours: nextH, minutes: minsPart, isProPlusTier: isProPlusTier, cfg: cfg)
            }
        )
        let minutesBinding = Binding<Int>(
            get: { minsPart },
            set: { nextM in
                updateTierDeviceMinutes(id, hours: hoursPart, minutes: nextM, isProPlusTier: isProPlusTier, cfg: cfg)
            }
        )
        let autoReleaseBinding = Binding<Bool>(
            get: { autoReleaseOn },
            set: { next in
                if isProPlusTier {
                    if next && hasLimit {
                        cfg.wrappedValue.colabAutoReleaseIdleDevicesProPlus[id] = true
                    } else {
                        cfg.wrappedValue.colabAutoReleaseIdleDevicesProPlus.removeValue(forKey: id)
                    }
                } else {
                    if next && hasLimit {
                        cfg.wrappedValue.colabAutoReleaseIdleDevicesPro[id] = true
                    } else {
                        cfg.wrappedValue.colabAutoReleaseIdleDevicesPro.removeValue(forKey: id)
                    }
                }
            }
        )

        let accentTint = AppTheme.readableTint(exceedsCap ? .red : .orange, for: colorScheme)
        let dangerTint = AppTheme.readableTint(.red, for: colorScheme)

        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                HStack(spacing: 8) {
                    Text(id)
                        .font(.caption.weight(.bold).monospaced())
                        .foregroundColor(hasLimit ? accentTint : .primary)
                        .padding(.horizontal, 8)
                        .padding(.vertical, 4)
                        .background(
                            RoundedRectangle(cornerRadius: 7, style: .continuous)
                                .fill(
                                    hasLimit
                                        ? (exceedsCap ? Color.red : Color.orange).opacity(colorScheme == .dark ? 0.16 : 0.11)
                                        : AppTheme.insetBackground
                                )
                        )
                        .overlay(
                            RoundedRectangle(cornerRadius: 7, style: .continuous)
                                .strokeBorder(
                                    hasLimit
                                        ? accentTint.opacity(colorScheme == .dark ? 0.42 : 0.32)
                                        : AppTheme.hairlineBorder(for: colorScheme),
                                    lineWidth: 0.67
                                )
                        )
                    Text(subtitle)
                        .font(.caption)
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                }
                Spacer(minLength: 6)
                HStack(spacing: 6) {
                    Text(hasLimit ? "< \(SessionRuntimeStats.formatMinutesCN(totalMins)) 停发" : "不限制")
                        .font(.caption2.weight(.semibold).monospacedDigit())
                        .foregroundColor(hasLimit ? accentTint : .secondary)
                        .padding(.horizontal, 8)
                        .padding(.vertical, 4)
                        .background(
                            Capsule().fill(
                                hasLimit
                                    ? (exceedsCap ? Color.red : Color.orange).opacity(colorScheme == .dark ? 0.16 : 0.11)
                                    : AppTheme.insetBackground
                            )
                        )
                        .overlay(
                            Capsule().strokeBorder(
                                hasLimit
                                    ? accentTint.opacity(colorScheme == .dark ? 0.40 : 0.32)
                                    : AppTheme.hairlineBorder(for: colorScheme),
                                lineWidth: 0.67
                            )
                        )
                    if hasLimit {
                        Button {
                            updateTierDeviceMinutes(id, hours: 0, minutes: 0, isProPlusTier: isProPlusTier, cfg: cfg)
                        } label: {
                            Text("清空")
                                .font(.caption2.weight(.semibold))
                                .foregroundColor(dangerTint)
                                .padding(.horizontal, 8)
                                .padding(.vertical, 4)
                                .background(
                                    Capsule().fill(Color.red.opacity(colorScheme == .dark ? 0.16 : 0.10))
                                )
                                .overlay(
                                    Capsule().strokeBorder(dangerTint.opacity(colorScheme == .dark ? 0.40 : 0.30), lineWidth: 0.67)
                                )
                        }
                        .buttonStyle(.plain)
                    }
                }
            }

            HStack(spacing: 8) {
                Text("停发下限")
                    .font(.caption.weight(.medium))
                    .foregroundColor(.secondary)
                Spacer(minLength: 8)
                durationMenuChip(
                    title: "小时",
                    values: Array(0...Int(SessionRuntimeStats.maxColabRuntimeHours)),
                    unit: "时",
                    selected: hoursPart,
                    isActive: hasLimit,
                    isWarning: exceedsCap
                ) { nextH in
                    hoursBinding.wrappedValue = nextH
                }
                durationMenuChip(
                    title: "分钟",
                    values: Array(0..<60),
                    unit: "分",
                    selected: minsPart,
                    isActive: hasLimit,
                    isWarning: exceedsCap,
                    disabled: hoursPart >= Int(SessionRuntimeStats.maxColabRuntimeHours)
                ) { nextM in
                    minutesBinding.wrappedValue = nextM
                }
            }

            if exceedsCap {
                HStack(alignment: .top, spacing: 6) {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .font(.caption2)
                        .foregroundColor(dangerTint)
                        .padding(.top, 1)
                    Text("已达当前档位回收上限（\(SessionRuntimeStats.formatMinutesCN(tierMaxMinutes))），设备创建后可能立即停发\(autoReleaseOn ? "或被自动释放" : "")")
                        .font(.caption2)
                        .foregroundColor(dangerTint)
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 7)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(
                    RoundedRectangle(cornerRadius: 8, style: .continuous)
                        .fill(Color.red.opacity(colorScheme == .dark ? 0.14 : 0.08))
                )
                .overlay(
                    RoundedRectangle(cornerRadius: 8, style: .continuous)
                        .strokeBorder(dangerTint.opacity(colorScheme == .dark ? 0.36 : 0.25), lineWidth: 0.67)
                )
            }

            Divider()
                .opacity(colorScheme == .dark ? 0.45 : 0.6)

            Toggle(isOn: autoReleaseBinding) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("空闲自动释放")
                        .font(.caption.weight(.medium))
                        .foregroundColor(hasLimit ? .primary : .secondary)
                    Text(hasLimit ? "剩余低于 \(SessionRuntimeStats.formatMinutesCN(totalMins)) 且空闲时释放" : "需先设置停发时长后开启")
                        .font(.caption2)
                        .foregroundColor(.secondary)
                }
            }
            .tint(.orange)
            .disabled(!hasLimit)
        }
        .padding(.vertical, 4)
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
            initialConfig = res.persisted
            draftConfig = res.persisted
            clearTelegramToken = false
            store.applySettingsConfig(res.config)
            proxyDraft.sync(
                httpProxy: res.persisted.httpProxy,
                httpsProxy: res.persisted.httpsProxy,
                noProxy: res.persisted.noProxy
            )
            initialProxyDraft = proxyDraft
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
            initialConfig = updated.persisted
            draftConfig = updated.persisted
            store.applySettingsConfig(updated.config)
            proxyDraft.sync(
                httpProxy: updated.persisted.httpProxy,
                httpsProxy: updated.persisted.httpsProxy,
                noProxy: updated.persisted.noProxy
            )
            initialProxyDraft = proxyDraft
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
            tg.notifyTaskProgress = true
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
            tg.notifyTaskProgress = true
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
            tg.notifyTaskProgress = false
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
