import SwiftUI

struct SetupWizardSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    var initialSource: SetupWizardSource? = nil

    enum WizardStep: Equatable {
        case source
        case localConfig
        case sshConfig
        case colabAuth
        case colabCreate
        case ready
    }

    @State private var step: WizardStep = .source
    @State private var selectedSource: SetupWizardSource = .ssh
    @State private var initialized = false

    // Local GPU config
    @State private var localDraft = LocalNodeDraft()
    @State private var localHostOS: String = ""
    @State private var localHostArch: String = ""
    @State private var loadingLocal = false
    @State private var savingLocal = false
    @State private var localError: String?

    // Colab Auth & Create
    @State private var enablingColab = false
    @State private var showAddAccountSheet = false
    @State private var colabDraft = ColabDeviceCreateDraft()
    @State private var creatingColab = false
    @State private var colabCreateError: String?
    @State private var colabJob: Job?
    @State private var colabJobLogs: [LogLine] = []
    @State private var jobPollTask: Task<Void, Never>?

    // Ready step
    @State private var readySessionKey: String = ""
    @State private var readyNodeTitle: String = ""
    @State private var showPreflightSheet = false

    private var colabCliReady: Bool {
        store.health?.colabFound ?? true
    }

    private var colabReady: Bool {
        store.colabEnabled && colabCliReady && !store.readyColabAccounts.isEmpty
    }

    var body: some View {
        NavigationStack {
            Group {
                switch step {
                case .source:
                    sourceStepView
                case .localConfig:
                    localStepView
                case .sshConfig:
                    sshStepView
                case .colabAuth:
                    colabAuthStepView
                case .colabCreate:
                    colabCreateStepView
                case .ready:
                    readyStepView
                }
            }
            .navigationTitle(navigationTitle)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    if step == .source || step == .ready {
                        Button(step == .ready ? "完成" : "关闭") {
                            dismiss()
                        }
                    } else {
                        Button {
                            goBack()
                        } label: {
                            Label("返回", systemImage: "chevron.left")
                        }
                    }
                }

                if step != .source && step != .ready {
                    ToolbarItem(placement: .navigationBarTrailing) {
                        Button("关闭") { dismiss() }
                            .foregroundColor(.secondary)
                    }
                }
            }
            .onAppear {
                if !initialized {
                    initialized = true
                    applyInitialRoute()
                }
            }
            .onDisappear {
                jobPollTask?.cancel()
                jobPollTask = nil
            }
            .sheet(isPresented: $showAddAccountSheet, onDismiss: {
                Task {
                    await store.refreshAccountsOnly()
                    await store.refreshAll(forceWhoami: false)
                    syncColabAccountSelection()
                }
            }) {
                AddAccountSheet(reauthAccount: nil)
                    .environmentObject(store)
            }
            .sheet(isPresented: $showPreflightSheet) {
                if !readySessionKey.isEmpty {
                    JasnaPreflightSheet(session: readySessionKey, nodeDisplayName: readyNodeTitle)
                        .environmentObject(store)
                }
            }
        }
    }

    private var navigationTitle: String {
        switch step {
        case .source: return "算力节点创建向导"
        case .localConfig: return "接入本机 Linux GPU"
        case .sshConfig: return "添加私有 SSH 服务器"
        case .colabAuth: return "Colab 第一步：扩展与账号"
        case .colabCreate: return "Colab 第二步：创建实例"
        case .ready: return "算力节点已接入"
        }
    }

    // MARK: - Step 1: Source Selection

    private var sourceStepView: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                VStack(alignment: .leading, spacing: 6) {
                    StatusBadge(text: "第一步 · 选择接入方式", color: .accentColor, icon: "sparkles")
                    Text("先接入算力节点，再使用 Jasna LTX 与工具")
                        .font(.headline.weight(.semibold))
                    Text("本机 Linux GPU 与 SSH 服务器保存/启用后直接成为算力节点；Google Colab 需先开启扩展并登录账号，再创建实例。")
                        .font(.caption)
                        .foregroundColor(.secondary)
                        .lineSpacing(3)
                }
                .appCard(padding: 14)

                sourceOptionCard(
                    source: .local,
                    icon: "desktopcomputer",
                    tint: .green,
                    title: "本机 Linux GPU",
                    badge: store.localNodeSupported ? (store.localNodeConfig?.enabled == true ? "已启用" : "直接成为节点") : "仅 Linux 可用",
                    badgeColor: store.localNodeSupported ? .green : .secondary,
                    subtitle: "直接调度宿主机 GPU、PTY 终端与本地文件，无需 SSH 或外网认证。",
                    disabled: !store.localNodeSupported
                ) {
                    selectedSource = .local
                    step = .localConfig
                    Task { await loadLocalNodeDraft() }
                }

                sourceOptionCard(
                    source: .ssh,
                    icon: "server.rack",
                    tint: .cyan,
                    title: "私有 SSH GPU 服务器",
                    badge: store.sshNodes.isEmpty ? "直接成为节点" : "已配置 \(store.sshNodes.count) 台",
                    badgeColor: .cyan,
                    subtitle: "接入自有 Ubuntu / Debian GPU 主机、内网工作站或云主机，支持密钥与密码。",
                    disabled: false
                ) {
                    selectedSource = .ssh
                    step = .sshConfig
                }

                sourceOptionCard(
                    source: .colab,
                    icon: "cloud.fill",
                    tint: .orange,
                    title: "Google Colab 云端算力",
                    badge: colabReady ? "账号就绪 · 去创建设备" : "两步接入：账号 → 实例",
                    badgeColor: colabReady ? .green : .orange,
                    subtitle: "需先开启 Colab 扩展并登录 Google 账号（OAuth 或 ADC），随后创建云端 GPU/TPU 实例。",
                    disabled: false
                ) {
                    selectedSource = .colab
                    syncColabAccountSelection()
                    step = colabReady ? .colabCreate : .colabAuth
                }

                if store.setupWizardAutoOpened {
                    Toggle("下次进入系统不再自动弹出此向导", isOn: $store.preferences.setupWizardAutoDismissed)
                        .font(.subheadline)
                        .appCard(padding: 14)
                }
            }
            .padding(16)
        }
        .background(AppTheme.canvasBackground)
    }

    private func sourceOptionCard(
        source: SetupWizardSource,
        icon: String,
        tint: Color,
        title: String,
        badge: String,
        badgeColor: Color,
        subtitle: String,
        disabled: Bool,
        action: @escaping () -> Void
    ) -> some View {
        Button(action: action) {
            HStack(alignment: .top, spacing: 12) {
                IconBadgeTile(icon: icon, color: tint, size: 42, cornerRadius: 11)
                VStack(alignment: .leading, spacing: 5) {
                    HStack(spacing: 6) {
                        Text(title)
                            .font(.subheadline.weight(.semibold))
                            .foregroundColor(.primary)
                        StatusBadge(text: badge, color: badgeColor, compact: true)
                    }
                    Text(subtitle)
                        .font(.caption)
                        .foregroundColor(.secondary)
                        .multilineTextAlignment(.leading)
                        .lineSpacing(2)
                }
                Spacer(minLength: 4)
                Image(systemName: "chevron.right")
                    .font(.caption.weight(.semibold))
                    .foregroundColor(.secondary)
                    .padding(.top, 4)
            }
            .appCard(padding: 14, tint: selectedSource == source ? tint : nil)
        }
        .buttonStyle(.plain)
        .disabled(disabled)
        .opacity(disabled ? 0.55 : 1.0)
    }

    // MARK: - Step 2A: Local GPU

    private var localStepView: some View {
        Form {
            LocalNodeFormSections(
                draft: $localDraft,
                showEnabledToggle: false,
                hostOS: localHostOS,
                hostArch: localHostArch
            )

            if let err = localError {
                Section {
                    Text(err)
                        .font(.caption)
                        .foregroundColor(.red)
                }
            }

            Section {
                Button {
                    Task { await saveLocalNode() }
                } label: {
                    HStack {
                        Spacer()
                        if savingLocal || loadingLocal {
                            ProgressView()
                        } else {
                            Label(
                                store.localNodeConfig?.enabled == true ? "保存更新并返回就绪" : "启用并接入本机算力节点",
                                systemImage: "checkmark.circle.fill"
                            )
                            .font(.subheadline.weight(.semibold))
                        }
                        Spacer()
                    }
                }
                .disabled(savingLocal || loadingLocal)
            }
        }
    }

    // MARK: - Step 2B: SSH Node

    private var sshStepView: some View {
        SSHNodeFormView(
            editingNode: nil,
            showEnabledToggle: false,
            inlineSubmitTitle: "保存并接入算力节点"
        ) { res in
            readySessionKey = res.nodeKey ?? res.node.nodeKey
            readyNodeTitle = res.node.name
            step = .ready
        }
    }

    // MARK: - Step 2C-1: Colab Auth

    private var colabAuthStepView: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                VStack(alignment: .leading, spacing: 8) {
                    StatusBadge(text: "Colab 第 1/2 步 · 扩展与账号", color: .orange, icon: "person.badge.key")
                    Text("Colab 需要先开启扩展并完成 Google 账号认证，随后才能创建实例")
                        .font(.subheadline.weight(.semibold))

                    if !colabCliReady {
                        Label("服务端未检测到 colab CLI 可执行文件，请在服务器环境安装或检查 PATH。", systemImage: "exclamationmark.triangle.fill")
                            .font(.caption)
                            .foregroundColor(.red)
                    }
                }
                .appCard(padding: 14)

                VStack(alignment: .leading, spacing: 10) {
                    HStack {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("1. 开启 Google Colab 扩展")
                                .font(.subheadline.weight(.semibold))
                            Text(store.colabEnabled ? "已开启" : "当前已关闭，需开启后才能管理账号与创建设备")
                                .font(.caption)
                                .foregroundColor(.secondary)
                        }
                        Spacer()
                        if store.colabEnabled {
                            StatusBadge(text: "已完成", color: .green, compact: true)
                        } else {
                            ActionPillButton(
                                title: "立即开启",
                                icon: "power",
                                tint: .accentColor,
                                variant: .primary,
                                size: .compact,
                                isLoading: enablingColab
                            ) {
                                Task {
                                    enablingColab = true
                                    _ = await store.enableColabExtension()
                                    enablingColab = false
                                }
                            }
                        }
                    }

                    Divider()

                    HStack {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("2. 登录并绑定 Google 账号")
                                .font(.subheadline.weight(.semibold))
                            Text(
                                store.readyColabAccounts.isEmpty
                                    ? "支持 Google OAuth 网页授权或导入 ADC / Service Account JSON"
                                    : "已就绪 \(store.readyColabAccounts.count) 个账号，可用于创建实例"
                            )
                                .font(.caption)
                                .foregroundColor(.secondary)
                        }
                        Spacer()
                        if !store.readyColabAccounts.isEmpty {
                            StatusBadge(text: "就绪 \(store.readyColabAccounts.count)", color: .green, compact: true)
                        }
                    }

                    if !store.readyColabAccounts.isEmpty {
                        FlowLayout(horizontalSpacing: 6, verticalSpacing: 6) {
                            ForEach(store.readyColabAccounts) { acc in
                                AccountBadgeView(name: acc.name, colorKey: acc.color, compact: true)
                            }
                        }
                    }

                    ActionPillButton(
                        title: store.readyColabAccounts.isEmpty ? "登录 / 添加 Google 账号" : "继续添加其他账号",
                        icon: "person.badge.plus",
                        tint: .accentColor,
                        variant: store.readyColabAccounts.isEmpty ? .primary : .tinted,
                        size: .regular,
                        fullWidth: true
                    ) {
                        showAddAccountSheet = true
                    }
                    .disabled(!store.colabEnabled)
                }
                .appCard(padding: 14)

                ActionPillButton(
                    title: "下一步：创建 Colab 设备",
                    icon: "arrow.right.circle.fill",
                    tint: .accentColor,
                    variant: .primary,
                    size: .regular,
                    fullWidth: true
                ) {
                    syncColabAccountSelection()
                    step = .colabCreate
                }
                .disabled(!colabReady)
            }
            .padding(16)
        }
        .background(AppTheme.canvasBackground)
    }

    // MARK: - Step 2C-2: Colab Create Instance

    private var colabCreateStepView: some View {
        Form {
            ColabDeviceCreateFormSections(
                draft: $colabDraft,
                accounts: store.readyColabAccounts
            )

            if let job = colabJob {
                Section("创建任务进度 (\(job.status))") {
                    if let err = job.error, !err.isEmpty {
                        Text(err)
                            .font(.caption)
                            .foregroundColor(.red)
                    }
                    if let hint = job.hint, !hint.isEmpty {
                        Text(hint)
                            .font(.caption2)
                            .foregroundColor(.secondary)
                    }
                    if !colabJobLogs.isEmpty {
                        VStack(alignment: .leading, spacing: 2) {
                            ForEach(colabJobLogs.suffix(8)) { line in
                                Text(line.text)
                                    .font(.caption2.monospaced())
                                    .foregroundColor(.secondary)
                            }
                        }
                    }
                    if job.status == "retrying" {
                        Button("立即重试") {
                            Task {
                                try? await store.api.retryJobNow(job.id)
                            }
                        }
                    }
                    if job.isActive {
                        Button("取消任务", role: .destructive) {
                            Task {
                                try? await store.api.cancelJob(job.id)
                                jobPollTask?.cancel()
                            }
                        }
                    }
                }
            }

            if let err = colabCreateError {
                Section {
                    Text(err)
                        .font(.caption)
                        .foregroundColor(.red)
                }
            }

            Section {
                let selectedColabAccount = store.readyColabAccounts.first(where: { $0.id == colabDraft.accountId })
                let isHardwareRestricted =
                    HardwareEligibilitySummary.restrictionReason(for: colabDraft.selectedPreset, account: selectedColabAccount) != nil ||
                    (colabDraft.highMem && HardwareEligibilitySummary.highMemRestrictionReason(for: colabDraft.selectedPreset, account: selectedColabAccount) != nil)
                Button {
                    Task { await createColabInstance() }
                } label: {
                    HStack {
                        Spacer()
                        if creatingColab || (colabJob?.isActive == true) {
                            ProgressView()
                        } else {
                            Label(HardwarePreset.createColabDeviceLabel, systemImage: HardwarePreset.createColabDeviceIcon)
                                .font(.subheadline.weight(.semibold))
                        }
                        Spacer()
                    }
                }
                .disabled(
                    creatingColab ||
                    (colabJob?.isActive == true) ||
                    isHardwareRestricted ||
                    trimmedOrNil(colabDraft.sessionName) == nil ||
                    !colabReady
                )
            }
        }
    }

    // MARK: - Step 3: Ready

    private var readyStepView: some View {
        ScrollView {
            VStack(spacing: 16) {
                ZStack {
                    Circle()
                        .fill(Color.green.opacity(0.14))
                        .frame(width: 72, height: 72)
                    Image(systemName: "checkmark.seal.fill")
                        .font(.system(size: 34))
                        .foregroundColor(.green)
                }
                .padding(.top, 12)

                VStack(spacing: 6) {
                    Text("算力节点已成功接入")
                        .font(.title3.weight(.bold))
                    Text("\(readyNodeTitle.isEmpty ? "新节点" : readyNodeTitle) 已加入可用算力集群，现在可以部署 Jasna LTX 或打开终端、文件管理。")
                        .font(.subheadline)
                        .foregroundColor(.secondary)
                        .multilineTextAlignment(.center)
                }
                .padding(.horizontal, 16)

                VStack(spacing: 10) {
                    if !readySessionKey.isEmpty {
                        ActionPillButton(
                            title: "前往 Jasna LTX 部署与工作台",
                            icon: "film.stack",
                            tint: .accentColor,
                            variant: .primary,
                            size: .regular,
                            fullWidth: true
                        ) {
                            let target = readySessionKey
                            dismiss()
                            store.openJasna(session: target)
                        }

                        HStack(spacing: 10) {
                            ActionPillButton(
                                title: "运行环境预检",
                                icon: "checkmark.shield",
                                tint: .teal,
                                variant: .tinted,
                                size: .regular,
                                fullWidth: true
                            ) {
                                showPreflightSheet = true
                            }

                            ActionPillButton(
                                title: "打开实时终端",
                                icon: "terminal",
                                tint: .blue,
                                variant: .tinted,
                                size: .regular,
                                fullWidth: true
                            ) {
                                let target = readySessionKey
                                dismiss()
                                store.openTerminal(session: target)
                            }
                        }
                    }

                    ActionPillButton(
                        title: "返回系统总览",
                        icon: "gauge.with.dots.needle.67percent",
                        tint: .secondary,
                        variant: .neutral,
                        size: .regular,
                        fullWidth: true
                    ) {
                        dismiss()
                        store.selectedTab = .dashboard
                    }
                }
                .appCard(padding: 14)
            }
            .padding(16)
        }
        .background(AppTheme.canvasBackground)
    }

    // MARK: - Helpers

    private func applyInitialRoute() {
        syncColabAccountSelection()
        if let src = initialSource {
            selectedSource = src
            switch src {
            case .local:
                step = store.localNodeSupported ? .localConfig : .source
                if step == .localConfig {
                    Task { await loadLocalNodeDraft() }
                }
            case .ssh:
                step = .sshConfig
            case .colab:
                step = colabReady ? .colabCreate : .colabAuth
            }
        } else {
            selectedSource = store.localNodeSupported ? .local : .ssh
            step = .source
        }
    }

    private func goBack() {
        switch step {
        case .localConfig, .sshConfig, .colabAuth:
            step = .source
        case .colabCreate:
            step = .colabAuth
        case .source, .ready:
            dismiss()
        }
    }

    private func syncColabAccountSelection() {
        colabDraft.syncDefaultAccount(from: store, onlyReadyAccounts: true)
        let matched = store.readyColabAccounts.first(where: { $0.id == colabDraft.accountId })
        colabDraft.enforceRestrictions(for: matched)
    }

    private func trimmedOrNil(_ s: String) -> String? {
        let t = s.trimmingCharacters(in: .whitespacesAndNewlines)
        return t.isEmpty ? nil : t
    }

    private func loadLocalNodeDraft() async {
        loadingLocal = true
        defer { loadingLocal = false }
        if let res = try? await store.api.getLocalNode() {
            localDraft.load(from: res.node)
            localHostOS = res.hostOS
            localHostArch = res.hostArch
        } else if let n = store.localNodeConfig {
            localDraft.load(from: n)
        }
    }

    private func saveLocalNode() async {
        let cfg: LocalNodeConfig
        do {
            cfg = try localDraft.toConfig(forceEnabled: true)
        } catch {
            localError = error.localizedDescription
            return
        }
        savingLocal = true
        localError = nil
        defer { savingLocal = false }

        let ok = await store.saveLocalNode(cfg)
        if ok {
            readySessionKey = "local::host"
            readyNodeTitle = cfg.name
            step = .ready
        } else {
            localError = store.toast?.detail ?? "保存本机 GPU 节点失败"
        }
    }

    private func createColabInstance() async {
        creatingColab = true
        colabCreateError = nil
        defer { creatingColab = false }

        let req = colabDraft.toRequest(accountsEmpty: store.readyColabAccounts.isEmpty)
        do {
            let job = try await store.api.createSession(req)
            colabJob = job
            startPollingColabJob(job.id, fallbackTitle: req.name)
        } catch {
            colabCreateError = error.localizedDescription
        }
    }

    private func startPollingColabJob(_ jobId: String, fallbackTitle: String) {
        jobPollTask?.cancel()
        jobPollTask = Task {
            while !Task.isCancelled {
                do {
                    let detail = try await store.api.getJob(jobId)
                    colabJob = detail.job
                    colabJobLogs = detail.logs
                    if !detail.job.isActive {
                        if detail.job.status == "succeeded" {
                            await store.refreshAll()
                            let key = detail.job.session ?? ""
                            readySessionKey = key
                            readyNodeTitle = store.sessions.first(where: { $0.apiKey == key })?.name ?? fallbackTitle
                            step = .ready
                        } else if detail.job.status == "failed" {
                            colabCreateError = detail.job.error ?? "创建 Colab 实例失败"
                        }
                        break
                    }
                } catch {
                    if Task.isCancelled { break }
                }
                try? await Task.sleep(nanoseconds: 1_500_000_000)
            }
        }
    }
}
