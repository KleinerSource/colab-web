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
    @State private var localName: String = "local-gpu"
    @State private var localGpuIndex: String = ""
    @State private var localWorkDir: String = ""
    @State private var localJasnaRoot: String = ""
    @State private var loadingLocal = false
    @State private var savingLocal = false
    @State private var localError: String?

    // SSH config
    @State private var sshName: String = "gpu-ssh"
    @State private var sshColor: String = "sky"
    @State private var sshHost: String = ""
    @State private var sshPortText: String = "22"
    @State private var sshUser: String = "root"
    @State private var sshAuthType: String = "managed_key"
    @State private var sshKeyPath: String = ""
    @State private var sshPrivateKeyPem: String = ""
    @State private var sshPassphrase: String = ""
    @State private var sshPassword: String = ""
    @State private var testingSSH = false
    @State private var sshTestResult: SSHTestResult?
    @State private var savingSSH = false
    @State private var sshError: String?

    // Colab Auth & Create
    @State private var enablingColab = false
    @State private var showAddAccountSheet = false
    @State private var colabAccountId: String = "default"
    @State private var colabDeviceName: String = "gpu-\(Int.random(in: 100...999))"
    @State private var colabCategory: HardwareCategory = .gpu
    @State private var colabPresetId: String = "T4"
    @State private var colabHighMem: Bool = false
    @State private var colabAutoRetry: Bool = true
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

    private var filteredPresets: [HardwarePreset] {
        HardwarePreset.all.filter { $0.category == colabCategory }
    }

    private var selectedPreset: HardwarePreset {
        HardwarePreset.preset(for: colabPresetId)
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
        case .ready: return "算力节点已就绪"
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
            Section {
                TextField("节点显示名称 (默认 local-gpu)", text: $localName)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("CUDA_VISIBLE_DEVICES (可选，如 0 或 0,1)", text: $localGpuIndex)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("工作目录 work_dir (可选)", text: $localWorkDir)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("Jasna 目录 jasna_root (可选)", text: $localJasnaRoot)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            } header: {
                Text("本机 Linux GPU 参数")
            } footer: {
                Text("保存并启用后，本机将直接成为算力节点（session key: local::host），立即可用于 Jasna LTX 部署与终端访问。")
            }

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
                            Label("启用并接入本机算力节点", systemImage: "checkmark.circle.fill")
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
        Form {
            Section("服务器连接信息") {
                TextField("节点名称 (如 gpu-4090)", text: $sshName)
                    .autocorrectionDisabled()
                TextField("主机地址 / IP", text: $sshHost)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .keyboardType(.URL)
                HStack {
                    Text("SSH 端口")
                    Spacer()
                    TextField("22", text: $sshPortText)
                        .keyboardType(.numberPad)
                        .multilineTextAlignment(.trailing)
                        .frame(width: 80)
                }
                TextField("登录用户名", text: $sshUser)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()

                VStack(alignment: .leading, spacing: 6) {
                    Text("标签颜色")
                        .font(.caption)
                        .foregroundColor(.secondary)
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 10) {
                            ForEach(AccountColorPalette.options) { opt in
                                Button {
                                    sshColor = opt.id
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
                                    .background(sshColor == opt.id ? opt.color.opacity(0.18) : Color.secondary.opacity(0.1))
                                    .overlay(
                                        Capsule().strokeBorder(sshColor == opt.id ? opt.color : Color.clear, lineWidth: 1)
                                    )
                                    .clipShape(Capsule())
                                }
                                .buttonStyle(.plain)
                            }
                        }
                        .padding(.vertical, 4)
                    }
                }
            }

            Section("认证方式") {
                Picker("认证模式", selection: $sshAuthType) {
                    Text("平台托管密钥 (推荐)").tag("managed_key")
                    Text("密码登录").tag("password")
                    Text("私钥 PEM").tag("private_key")
                    Text("服务端私钥路径").tag("key_path")
                }

                if sshAuthType == "password" || sshAuthType == "managed_key" {
                    SecureField(
                        sshAuthType == "managed_key" ? "SSH 密码 (可选，测试或初次安装密钥时填写)" : "SSH 登录密码",
                        text: $sshPassword
                    )
                }
                if sshAuthType == "key_path" {
                    TextField("服务端私钥文件路径 (如 ~/.ssh/id_ed25519)", text: $sshKeyPath)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                }
                if sshAuthType == "private_key" {
                    TextEditor(text: $sshPrivateKeyPem)
                        .font(.caption.monospaced())
                        .frame(minHeight: 84)
                }
                if sshAuthType == "key_path" || sshAuthType == "private_key" {
                    SecureField("私钥口令 Passphrase (如有)", text: $sshPassphrase)
                }
            }

            Section {
                Button {
                    Task { await testSSHConnection() }
                } label: {
                    HStack {
                        if testingSSH { ProgressView() }
                        Text(testingSSH ? "正在测试 SSH 连通性..." : "测试连接并探测 GPU")
                    }
                }
                .disabled(testingSSH || trimmedOrNil(sshHost) == nil)

                if let res = sshTestResult {
                    VStack(alignment: .leading, spacing: 4) {
                        HStack(spacing: 6) {
                            Image(systemName: res.ok ? "checkmark.circle.fill" : "xmark.octagon.fill")
                                .foregroundColor(res.ok ? .green : .red)
                            Text(res.ok ? "连接成功 (\(res.latencyMs ?? 0)ms)" : (res.error ?? res.message ?? "连接失败"))
                                .font(.caption.weight(.semibold))
                                .foregroundColor(res.ok ? .green : .red)
                        }
                        if res.ok {
                            if let os = res.osInfo, !os.isEmpty {
                                Text("系统: \(os) \(res.arch ?? "")")
                                    .font(.caption2)
                                    .foregroundColor(.secondary)
                            }
                            if !res.gpuNames.isEmpty {
                                Text("GPU: \(res.gpuNames.joined(separator: ", "))")
                                    .font(.caption2)
                                    .foregroundColor(.green)
                            }
                        }
                    }
                }
            }

            if let err = sshError {
                Section {
                    Text(err)
                        .font(.caption)
                        .foregroundColor(.red)
                }
            }

            Section {
                Button {
                    Task { await saveSSHNode() }
                } label: {
                    HStack {
                        Spacer()
                        if savingSSH {
                            ProgressView()
                        } else {
                            Label("保存并接入算力节点", systemImage: "checkmark.circle.fill")
                                .font(.subheadline.weight(.semibold))
                        }
                        Spacer()
                    }
                }
                .disabled(savingSSH || trimmedOrNil(sshName) == nil || trimmedOrNil(sshHost) == nil)
            }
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
            if !store.readyColabAccounts.isEmpty {
                Section("目标 Google 账号") {
                    Picker("所属账号", selection: $colabAccountId) {
                        ForEach(store.readyColabAccounts) { acc in
                            HStack {
                                Text(acc.name)
                                if let bal = acc.balance {
                                    Text(String(format: "· %.1f CU", bal))
                                        .foregroundColor(.secondary)
                                }
                            }
                            .tag(acc.id)
                        }
                    }
                }
            }

            Section("实例名称与硬件规格") {
                TextField("设备名称 (如 gpu-l4)", text: $colabDeviceName)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()

                Picker("硬件类别", selection: $colabCategory) {
                    ForEach(HardwareCategory.allCases) { cat in
                        Text(cat.rawValue).tag(cat)
                    }
                }
                .pickerStyle(.segmented)
                .onChange(of: colabCategory) { nextCat in
                    if let first = HardwarePreset.all.first(where: { $0.category == nextCat }) {
                        colabPresetId = first.id
                        if first.singleShape { colabHighMem = false }
                    }
                }

                ForEach(filteredPresets) { preset in
                    Button {
                        colabPresetId = preset.id
                        if preset.singleShape { colabHighMem = false }
                    } label: {
                        HStack(alignment: .top, spacing: 10) {
                            Image(systemName: colabPresetId == preset.id ? "checkmark.circle.fill" : "circle")
                                .foregroundColor(colabPresetId == preset.id ? .accentColor : .secondary)
                            VStack(alignment: .leading, spacing: 3) {
                                HStack(spacing: 6) {
                                    Text(preset.label)
                                        .font(.subheadline.weight(.semibold))
                                        .foregroundColor(.primary)
                                    if let badge = preset.badge {
                                        StatusBadge(text: badge, color: .orange, compact: true)
                                    }
                                    Spacer()
                                    Text(preset.rateLabel)
                                        .font(.caption2.monospacedDigit())
                                        .foregroundColor(.accentColor)
                                }
                                Text(preset.vramOrMem)
                                    .font(.caption2)
                                    .foregroundColor(.secondary)
                            }
                        }
                        .padding(.vertical, 2)
                    }
                    .buttonStyle(.plain)
                }

                if !selectedPreset.singleShape {
                    Toggle("高内存规格 (High-RAM)", isOn: $colabHighMem)
                }
                Toggle("资源紧张时自动排队重试", isOn: $colabAutoRetry)
            }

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
                Button {
                    Task { await createColabInstance() }
                } label: {
                    HStack {
                        Spacer()
                        if creatingColab || (colabJob?.isActive == true) {
                            ProgressView()
                        } else {
                            Label("创建并接入 Colab 算力节点", systemImage: "play.circle.fill")
                                .font(.subheadline.weight(.semibold))
                        }
                        Spacer()
                    }
                }
                .disabled(
                    creatingColab ||
                    (colabJob?.isActive == true) ||
                    trimmedOrNil(colabDeviceName) == nil ||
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
        let ready = store.readyColabAccounts
        if ready.contains(where: { $0.id == colabAccountId }) { return }
        if store.selectedAccountFilter != "all",
           ready.contains(where: { $0.id == store.selectedAccountFilter }) {
            colabAccountId = store.selectedAccountFilter
        } else if ready.contains(where: { $0.id == store.defaultAccountId }) {
            colabAccountId = store.defaultAccountId
        } else if let first = ready.first {
            colabAccountId = first.id
        }
    }

    private func trimmedOrNil(_ s: String) -> String? {
        let t = s.trimmingCharacters(in: .whitespacesAndNewlines)
        return t.isEmpty ? nil : t
    }

    private func loadLocalNodeDraft() async {
        loadingLocal = true
        defer { loadingLocal = false }
        if let res = try? await store.api.getLocalNode() {
            let n = res.node
            localName = n.name.isEmpty ? "local-gpu" : n.name
            localGpuIndex = n.gpuIndex ?? ""
            localWorkDir = n.workDir ?? ""
            localJasnaRoot = n.jasnaRoot ?? ""
        } else if let n = store.localNodeConfig {
            localName = n.name.isEmpty ? "local-gpu" : n.name
            localGpuIndex = n.gpuIndex ?? ""
            localWorkDir = n.workDir ?? ""
            localJasnaRoot = n.jasnaRoot ?? ""
        }
    }

    private func saveLocalNode() async {
        savingLocal = true
        localError = nil
        defer { savingLocal = false }

        var cfg = store.localNodeConfig ?? LocalNodeConfig()
        cfg.enabled = true
        cfg.name = trimmedOrNil(localName) ?? "local-gpu"
        cfg.gpuIndex = trimmedOrNil(localGpuIndex)
        cfg.workDir = trimmedOrNil(localWorkDir)
        cfg.jasnaRoot = trimmedOrNil(localJasnaRoot)

        let ok = await store.saveLocalNode(cfg)
        if ok {
            readySessionKey = "local::host"
            readyNodeTitle = cfg.name
            step = .ready
        } else {
            localError = store.toast?.detail ?? "保存本机 GPU 节点失败"
        }
    }

    private func testSSHConnection() async {
        testingSSH = true
        sshError = nil
        defer { testingSSH = false }

        let port = Int(sshPortText.trimmingCharacters(in: .whitespacesAndNewlines))
        let req = SSHTestRequest(
            host: sshHost.trimmingCharacters(in: .whitespacesAndNewlines),
            port: (port ?? 0) > 0 ? port : 22,
            user: trimmedOrNil(sshUser) ?? "root",
            authType: sshAuthType,
            keyPath: trimmedOrNil(sshKeyPath),
            privateKeyPem: trimmedOrNil(sshPrivateKeyPem),
            passphrase: trimmedOrNil(sshPassphrase),
            password: trimmedOrNil(sshPassword),
            hostKeyPolicy: "tofu"
        )
        do {
            sshTestResult = try await store.api.testSSHNodeConfig(req)
        } catch {
            sshError = error.localizedDescription
        }
    }

    private func saveSSHNode() async {
        savingSSH = true
        sshError = nil
        defer { savingSSH = false }

        let port = Int(sshPortText.trimmingCharacters(in: .whitespacesAndNewlines)) ?? 22
        let nodeName = trimmedOrNil(sshName) ?? "gpu-ssh"
        let payload = SSHNodeUpsertRequest(
            name: nodeName,
            color: sshColor,
            enabled: true,
            host: sshHost.trimmingCharacters(in: .whitespacesAndNewlines),
            port: (1...65535).contains(port) ? port : 22,
            user: trimmedOrNil(sshUser) ?? "root",
            authType: sshAuthType,
            keyPath: trimmedOrNil(sshKeyPath),
            privateKeyPem: trimmedOrNil(sshPrivateKeyPem),
            passphrase: trimmedOrNil(sshPassphrase),
            password: trimmedOrNil(sshPassword),
            hostKeyPolicy: "tofu",
            jasnaRoot: nil,
            workDir: nil,
            downloadDir: nil,
            outputDir: nil,
            httpProxy: nil,
            httpsProxy: nil,
            noProxy: nil,
            maxConcurrent: nil,
            jasnaOverride: nil,
            notes: nil,
            clearPassword: nil,
            clearPrivateKey: nil,
            clearPassphrase: nil,
            resetHostFingerprint: nil
        )
        do {
            let res = try await store.api.createSSHNode(payload)
            await store.refreshAll()
            readySessionKey = res.nodeKey ?? res.node.nodeKey
            readyNodeTitle = res.node.name
            store.showToast(.success, title: "已接入 SSH 算力节点", detail: res.node.name)
            step = .ready
        } catch {
            sshError = error.localizedDescription
        }
    }

    private func createColabInstance() async {
        creatingColab = true
        colabCreateError = nil
        defer { creatingColab = false }

        let trimmed = colabDeviceName.trimmingCharacters(in: .whitespacesAndNewlines)
        let req = CreateSessionRequest(
            accountId: store.readyColabAccounts.isEmpty ? nil : colabAccountId,
            name: trimmed,
            gpu: selectedPreset.gpu,
            tpu: selectedPreset.tpu,
            highMem: selectedPreset.singleShape ? false : colabHighMem,
            autoRetry: colabAutoRetry,
            retryIntervalSec: 20,
            maxRetries: 0
        )
        do {
            let job = try await store.api.createSession(req)
            colabJob = job
            startPollingColabJob(job.id, fallbackTitle: trimmed)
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
