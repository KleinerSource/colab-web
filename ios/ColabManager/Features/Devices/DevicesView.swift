import SwiftUI

struct DevicesView: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.openURL) private var openURL

    var embeddedInNavigationStack: Bool = false

    @State private var selectedJob: Job?
    @State private var confirmStopSession: SessionInfo?
    @State private var forceStopJasnaSession: SessionInfo?
    @State private var confirmRestartSession: SessionInfo?
    @State private var confirmStopIdle = false
    @State private var busySession: String?
    @State private var showSSHAddSheet = false
    @State private var editingSSHNode: SSHNodeConfig?
    @State private var confirmDeleteSSHNode: SSHNodeConfig?
    @State private var preflightSession: SessionInfo?
    @State private var testingSSHNodeID: String?
    @State private var savingLocalNode = false
    @State private var showLocalNodeEditor = false

    private var visibleOrphanSessions: [SessionInfo] {
        store.filteredSessions.filter { $0.isOrphan }
    }

    private var showProviderFilterBar: Bool {
        !store.sessions.isEmpty || (store.localNodeConfig?.enabled == true) || !store.sshNodes.isEmpty || store.accounts.count > 1
    }

    @ViewBuilder
    var body: some View {
        if embeddedInNavigationStack {
            rootContent
        } else {
            NavigationStack {
                rootContent
            }
        }
    }

    private var rootContent: some View {
        Group {
                let showFilteredEmptyOverlay = store.selectedAccountFilter != "all"
                    && store.filteredActiveSessions.isEmpty
                    && visibleOrphanSessions.isEmpty
                    && store.activeProvisionJobs.isEmpty
                    && store.selectedAccountFilter != "provider:local"
                    && store.selectedAccountFilter != "provider:ssh"

                if (store.filteredActiveSessions.isEmpty && visibleOrphanSessions.isEmpty && store.activeProvisionJobs.isEmpty && store.sshNodes.isEmpty && !(store.localNodeConfig?.enabled == true)) || showFilteredEmptyOverlay {
                    VStack(spacing: 0) {
                        if showProviderFilterBar {
                            ClusterScopeBar(showAccountBalance: false)
                                .padding(.horizontal, 16)
                                .padding(.top, 8)
                                .padding(.bottom, 8)
                        }
                        RefreshableEmptyScrollView(onRefresh: { await store.refreshAll() }) {
                            NodeRequiredEmptyStateView(
                                icon: "server.rack",
                                title: "暂无算力节点",
                                message: "添加一台 Ubuntu / Debian GPU SSH 服务器、启用本机 GPU，或开启 Colab 扩展后登录账号并创建实例。",
                                variant: store.selectedAccountFilter == "provider:colab" ? .colab : .any
                            )
                        }
                    }
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
                    .background(AppTheme.canvasBackground)
                } else {
                    List {
                        if showProviderFilterBar {
                            Section {
                                ClusterScopeBar(showAccountBalance: false)
                            }
                            .listRowBackground(Color.clear)
                            .listRowInsets(EdgeInsets(top: 4, leading: 0, bottom: 4, trailing: 0))
                        }

                        if store.localNodeSupported {
                            let localCfg = store.localNodeConfig ?? LocalNodeConfig()
                            Section("本机 Linux GPU") {
                                Button {
                                    showLocalNodeEditor = true
                                } label: {
                                    HStack(spacing: 10) {
                                        IconBadgeTile(icon: "desktopcomputer", color: .green, size: 36, cornerRadius: 9)
                                        VStack(alignment: .leading, spacing: 2) {
                                            Text(localCfg.name.isEmpty ? "local-gpu" : localCfg.name)
                                                .font(.subheadline.weight(.semibold))
                                                .foregroundColor(.primary)
                                            Text("配置路径、CUDA GPU 与代理 · \(localCfg.enabled ? "已启用" : "未启用")")
                                                .font(.caption2)
                                                .foregroundColor(.secondary)
                                        }
                                        Spacer()
                                        StatusBadge(text: localCfg.enabled ? "已启用" : "未启用", color: localCfg.enabled ? .green : .secondary, compact: true)
                                    }
                                }
                                .buttonStyle(.plain)

                                Toggle(isOn: Binding(
                                    get: { localCfg.enabled },
                                    set: { next in
                                        var updated = localCfg
                                        updated.enabled = next
                                        Task {
                                            savingLocalNode = true
                                            _ = await store.saveLocalNode(updated)
                                            savingLocalNode = false
                                        }
                                    }
                                )) {
                                    Text("启用本机 GPU 算力节点")
                                        .font(.subheadline)
                                }
                                .disabled(savingLocalNode)
                            }
                        }

                        if !store.activeProvisionJobs.isEmpty {
                            Section("后台设备创建队列 (\(store.activeProvisionJobs.count))") {
                                ForEach(store.activeProvisionJobs) { job in
                                    Button {
                                        selectedJob = job
                                    } label: {
                                        let meta = StatusBadge.forJobStatus(job.status)
                                        HStack {
                                            VStack(alignment: .leading, spacing: 4) {
                                                HStack(spacing: 6) {
                                                    if let acct = job.accountName, !acct.isEmpty {
                                                        AccountBadgeView(name: acct, compact: true)
                                                    }
                                                    Text(job.title.isEmpty ? "创建设备" : job.title)
                                                        .font(.subheadline.weight(.semibold))
                                                        .foregroundColor(.primary)
                                                        .lineLimit(1)
                                                }
                                                HStack(spacing: 6) {
                                                    if let attempt = job.attempt, attempt > 0 {
                                                        Text("第 \(attempt) 次尝试")
                                                            .font(.caption)
                                                            .foregroundColor(.orange)
                                                    }
                                                    if let next = job.nextRetryAt, job.status == "retrying" {
                                                        Text("· 下次 \(DateFormatters.formatRelative(next))")
                                                            .font(.caption)
                                                            .foregroundColor(.secondary)
                                                    }
                                                }
                                            }
                                            Spacer(minLength: 6)
                                            StatusBadge(text: meta.label, color: meta.color, icon: meta.icon, compact: true)
                                        }
                                    }
                                }
                            }
                        }

                        if store.filteredActiveSessions.isEmpty && store.activeProvisionJobs.isEmpty && visibleOrphanSessions.isEmpty {
                            Section {
                                NodeRequiredEmptyStateView(
                                    icon: "server.rack",
                                    title: "当前暂无在线算力节点",
                                    message: "启用本机 GPU、保存并启用 SSH 服务器，或通过创建向导启动新的 Colab 实例。",
                                    variant: store.selectedAccountFilter == "provider:colab" ? .colab : .any
                                )
                                .listRowInsets(EdgeInsets())
                            }
                        } else if !store.filteredActiveSessions.isEmpty {
                            Section("在线算力节点 (\(store.filteredActiveSessions.count))") {
                                ForEach(store.filteredActiveSessions) { sess in
                                    NavigationLink {
                                        DeviceDetailView(session: sess)
                                    } label: {
                                        sessionRow(sess)
                                    }
                                    .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                                        if sess.effectiveCapabilities.supportsStop {
                                            if isStopBlockedByJasna(sess) {
                                                Button {
                                                    requestStopSession(sess)
                                                } label: {
                                                    Label("运行中禁止", systemImage: "lock.fill")
                                                }
                                                .tint(.gray)
                                            } else {
                                                Button(role: .destructive) {
                                                    requestStopSession(sess)
                                                } label: {
                                                    Label("停止", systemImage: "stop.circle")
                                                }
                                                .tint(.red)
                                            }
                                        }
                                        if sess.effectiveCapabilities.supportsRestartKernel {
                                            Button {
                                                confirmRestartSession = sess
                                            } label: {
                                                Label("重启内核", systemImage: "arrow.triangle.2.circlepath")
                                            }
                                            .tint(.orange)
                                        }
                                        Button {
                                            preflightSession = sess
                                        } label: {
                                            Label("预检", systemImage: "checkmark.shield")
                                        }
                                        .tint(.blue)
                                    }
                                    .swipeActions(edge: .leading, allowsFullSwipe: false) {
                                        if let colabURL = sess.colabConnectURL {
                                            Button {
                                                openURL(colabURL)
                                            } label: {
                                                Label("官网", systemImage: "safari")
                                            }
                                            .tint(.orange)
                                        }
                                    }
                                    .contextMenu {
                                        Button {
                                            store.openJasna(session: sess.apiKey)
                                        } label: {
                                            Label("打开 Jasna LTX", systemImage: "film.stack")
                                        }
                                        Button {
                                            preflightSession = sess
                                        } label: {
                                            Label("环境预检", systemImage: "checkmark.shield")
                                        }
                                        Button {
                                            store.openTerminal(session: sess.apiKey)
                                        } label: {
                                            Label("打开终端", systemImage: "terminal")
                                        }
                                        if let colabURL = sess.colabConnectURL {
                                            Button {
                                                openURL(colabURL)
                                            } label: {
                                                Label("打开 Colab 官网", systemImage: "safari")
                                            }
                                            Button {
                                                UIPasteboard.general.string = colabURL.absoluteString
                                                HapticManager.notify(.success)
                                                store.showToast(.success, title: "已复制 Colab 官网地址")
                                            } label: {
                                                Label("复制 Colab 官网地址", systemImage: "doc.on.doc")
                                            }
                                        }
                                        if sess.effectiveCapabilities.supportsRestartKernel || sess.effectiveCapabilities.supportsStop {
                                            Divider()
                                        }
                                        if sess.effectiveCapabilities.supportsRestartKernel {
                                            Button {
                                                confirmRestartSession = sess
                                            } label: {
                                                Label("重启内核", systemImage: "arrow.triangle.2.circlepath")
                                            }
                                        }
                                        if sess.effectiveCapabilities.supportsStop {
                                            let blocked = isStopBlockedByJasna(sess)
                                            Button(role: .destructive) {
                                                requestStopSession(sess)
                                            } label: {
                                                Label(blocked ? "运行中禁止释放" : "停止释放设备", systemImage: blocked ? "lock.fill" : "trash")
                                            }
                                            .disabled(blocked)
                                        }
                                    }
                                }
                            }
                        }

                        if !store.sshNodes.isEmpty {
                            Section("已配置的 SSH 服务器 (\(store.sshNodes.count))") {
                                ForEach(store.sshNodes) { node in
                                    sshNodeRow(node)
                                        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                                            Button(role: .destructive) {
                                                confirmDeleteSSHNode = node
                                            } label: {
                                                Label("删除", systemImage: "trash")
                                            }
                                            .tint(.red)
                                            Button {
                                                editingSSHNode = node
                                            } label: {
                                                Label("编辑", systemImage: "pencil")
                                            }
                                            .tint(.blue)
                                        }
                                }
                            }
                        }

                        if !visibleOrphanSessions.isEmpty {
                            Section {
                                ForEach(visibleOrphanSessions) { sess in
                                    orphanSessionRow(sess)
                                        .swipeActions(edge: .leading) {
                                            Button {
                                                Task { await adoptOrphan(sess) }
                                            } label: {
                                                Label("纳管", systemImage: "checkmark.circle.fill")
                                            }
                                            .tint(.green)
                                        }
                                        .swipeActions(edge: .trailing) {
                                            Button(role: .destructive) {
                                                requestStopSession(sess)
                                            } label: {
                                                Label("释放", systemImage: "trash")
                                            }
                                            .tint(.red)
                                        }
                                        .contextMenu {
                                            if let colabURL = sess.colabConnectURL {
                                                Button {
                                                    openURL(colabURL)
                                                } label: {
                                                    Label("打开 Colab 官网", systemImage: "safari")
                                                }
                                                Button {
                                                    UIPasteboard.general.string = colabURL.absoluteString
                                                    HapticManager.notify(.success)
                                                    store.showToast(.success, title: "已复制 Colab 官网地址")
                                                } label: {
                                                    Label("复制 Colab 官网地址", systemImage: "doc.on.doc")
                                                }
                                            }
                                        }
                                }
                            } header: {
                                Text("孤立会话 (\(visibleOrphanSessions.count))")
                            } footer: {
                                Text("服务端存在但本地会话文件缺失的实例。点击「纳管启用」即可纳入管理并配置/使用，或点击「释放」直接回收以节省配额。")
                            }
                        }
                    }
                    .listStyle(.insetGrouped)
                    .reliableRefreshable {
                        await store.refreshAll()
                    }
                }
            }
            .navigationTitle("算力节点")
            .toolbar {
                ToolbarItemGroup(placement: .navigationBarTrailing) {
                    LogBellButton()

                    if store.colabEnabled && store.sessions.contains(where: { $0.isColabNode }) {
                        Menu {
                            Button(role: .destructive) {
                                confirmStopIdle = true
                            } label: {
                                Label("释放全部闲置 Colab 设备", systemImage: "bolt.slash")
                            }
                        } label: {
                            Image(systemName: "ellipsis.circle")
                        }
                    }

                    Menu {
                        Button {
                            store.openSetupWizard()
                        } label: {
                            Label("启动创建向导", systemImage: "wand.and.stars")
                        }
                        Divider()
                        if store.localNodeSupported {
                            Button {
                                store.openSetupWizard(source: .local)
                            } label: {
                                Label(store.localNodeConfig?.enabled == true ? "配置本机 Linux GPU" : "添加本机 Linux GPU", systemImage: "desktopcomputer")
                            }
                        }
                        Button {
                            showSSHAddSheet = true
                        } label: {
                            Label("添加 SSH 服务器", systemImage: "server.rack")
                        }
                        Button {
                            store.openCreateColabDevice()
                        } label: {
                            Label(store.colabEnabled ? HardwarePreset.createColabDeviceLabel : "接入 Colab 并创建设备", systemImage: HardwarePreset.createColabDeviceIcon)
                        }
                    } label: {
                        Image(systemName: "plus.circle.fill")
                    }
                }
            }
            .sheet(item: $selectedJob) { job in
                JobLogSheet(jobId: job.id)
                    .environmentObject(store)
            }
            .sheet(isPresented: $showSSHAddSheet) {
                SSHNodeEditorSheet(editingNode: nil)
                    .environmentObject(store)
            }
            .sheet(isPresented: $showLocalNodeEditor) {
                LocalNodeEditorSheet()
                    .environmentObject(store)
            }
            .sheet(item: $editingSSHNode) { node in
                SSHNodeEditorSheet(editingNode: node)
                    .environmentObject(store)
            }
            .sheet(item: $preflightSession) { sess in
                JasnaPreflightSheet(session: sess.apiKey, nodeDisplayName: sess.name)
                    .environmentObject(store)
            }
            .confirmationDialog(
                "确认删除 SSH 节点？",
                isPresented: Binding(
                    get: { confirmDeleteSSHNode != nil },
                    set: { if !$0 { confirmDeleteSSHNode = nil } }
                ),
                titleVisibility: .visible
            ) {
                if let node = confirmDeleteSSHNode {
                    Button("删除 \(node.name)", role: .destructive) {
                        Task { _ = await store.deleteSSHNode(node) }
                    }
                }
                Button("取消", role: .cancel) {}
            }
            .confirmationDialog(
                confirmStopSession?.isOrphan == true ? "确认释放并删除孤立实例？" : "确认停止并释放设备？",
                isPresented: Binding(
                    get: { confirmStopSession != nil },
                    set: { if !$0 { confirmStopSession = nil } }
                ),
                titleVisibility: .visible
            ) {
                if let sess = confirmStopSession {
                    let targetName = sess.isOrphan ? sess.endpoint : sess.name
                    Button(sess.isOrphan ? "释放 \(targetName)" : "停止并释放 \(targetName)", role: .destructive) {
                        if store.runningJasnaInfo(for: sess).isRunning {
                            Task { @MainActor in
                                try? await Task.sleep(nanoseconds: 150_000_000)
                                forceStopJasnaSession = sess
                            }
                        } else {
                            Task { await stopSession(sess) }
                        }
                    }
                }
                Button("取消", role: .cancel) {}
            } message: {
                Text("停止后当前 VM 内存与未保存的 /content 数据将会丢失。")
            }
            .alert(
                "仍有 Jasna 任务正在运行！",
                isPresented: Binding(
                    get: { forceStopJasnaSession != nil },
                    set: { if !$0 { forceStopJasnaSession = nil } }
                ),
                presenting: forceStopJasnaSession
            ) { sess in
                Button("强制停止并释放", role: .destructive) {
                    forceStopJasnaSession = nil
                    Task { await stopSession(sess) }
                }
                Button("暂不释放", role: .cancel) {
                    forceStopJasnaSession = nil
                }
            } message: { sess in
                Text(store.runningJasnaInfo(for: sess).warningMessage)
            }
            .confirmationDialog(
                "确认重启内核？",
                isPresented: Binding(
                    get: { confirmRestartSession != nil },
                    set: { if !$0 { confirmRestartSession = nil } }
                ),
                titleVisibility: .visible
            ) {
                if let sess = confirmRestartSession {
                    Button("重启 \(sess.name) 内核") {
                        Task { await restartKernel(sess.apiKey, displayName: sess.name) }
                    }
                }
                Button("取消", role: .cancel) {}
            }
            .confirmationDialog(
                "释放所有闲置设备？",
                isPresented: $confirmStopIdle,
                titleVisibility: .visible
            ) {
                Button("立即释放闲置设备", role: .destructive) {
                    Task { await stopIdle() }
                }
                Button("取消", role: .cancel) {}
            }
    }

    private func orphanSessionRow(_ sess: SessionInfo) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 12) {
                IconBadgeTile(
                    icon: "questionmark.diamond",
                    color: .orange,
                    size: 40,
                    cornerRadius: 11
                )

                VStack(alignment: .leading, spacing: 4) {
                    HStack(spacing: 6) {
                        Text("孤立实例")
                            .font(.subheadline.weight(.semibold))
                            .lineLimit(1)
                            .layoutPriority(1)
                        ProviderBadgeView(session: sess, compact: true)
                        if !sess.accelerator.isEmpty {
                            StatusBadge(text: sess.accelerator, color: .orange, compact: true)
                        }
                        StatusBadge(text: "孤立", color: .orange, compact: true)
                    }
                    Text(sess.endpoint)
                        .font(.caption.monospaced())
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                    Text(sessionSubtitle(sess))
                        .font(.caption2)
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                    if sess.hasRuntimeLimit, let createdAt = sess.createdAt, !createdAt.isEmpty {
                        DeviceReclaimRuntimeView(
                            createdAt: createdAt,
                            maxRuntimeHours: store.resolvedMaxRuntimeHours(for: sess)
                        )
                    }
                }
                .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)

                if busySession == sess.apiKey {
                    ProgressView()
                } else {
                    StatusBadge(
                        text: sess.status.isEmpty ? "ACTIVE" : sess.status,
                        color: .orange,
                        compact: true,
                        dot: true
                    )
                }
            }

            HStack(spacing: 8) {
                Button {
                    Task { await adoptOrphan(sess) }
                } label: {
                    Label("纳管启用", systemImage: "checkmark.circle.fill")
                        .font(.caption.weight(.semibold))
                        .padding(.horizontal, 12)
                        .padding(.vertical, 6)
                        .background(AppTheme.readableTint(.green, for: colorScheme).opacity(0.14))
                        .foregroundColor(AppTheme.readableTint(.green, for: colorScheme))
                        .clipShape(Capsule())
                }
                .buttonStyle(.plain)
                .disabled(busySession == sess.apiKey)

                if let colabURL = sess.colabConnectURL {
                    Button {
                        openURL(colabURL)
                    } label: {
                        Label("官网", systemImage: "safari")
                            .font(.caption.weight(.semibold))
                            .padding(.horizontal, 12)
                            .padding(.vertical, 6)
                            .background(AppTheme.readableTint(.orange, for: colorScheme).opacity(0.14))
                            .foregroundColor(AppTheme.readableTint(.orange, for: colorScheme))
                            .clipShape(Capsule())
                    }
                    .buttonStyle(.plain)
                }

                Button {
                    requestStopSession(sess)
                } label: {
                    Label("释放", systemImage: "trash")
                        .font(.caption.weight(.semibold))
                        .padding(.horizontal, 12)
                        .padding(.vertical, 6)
                        .background(Color.red.opacity(0.12))
                        .foregroundColor(.red)
                        .clipShape(Capsule())
                }
                .buttonStyle(.plain)
                .disabled(busySession == sess.apiKey)

                Spacer()
            }
        }
        .padding(.vertical, 4)
    }

    private func sessionRow(_ sess: SessionInfo) -> some View {
        HStack(spacing: 12) {
            IconBadgeTile(
                icon: sess.isOrphan ? "questionmark.diamond" : (sess.isLocalNode ? "desktopcomputer" : (sess.isSSHNode ? "server.rack" : "cpu.fill")),
                color: sess.isOrphan ? .orange : (sess.isLocalNode ? .green : (sess.isSSHNode ? .cyan : .accentColor)),
                size: 40,
                cornerRadius: 11
            )

            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 6) {
                    Text(sess.name)
                        .font(.subheadline.weight(.semibold))
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .layoutPriority(1)
                    ProviderBadgeView(session: sess, compact: true)
                    if !sess.isSSHNode && !sess.isLocalNode && !sess.accelerator.isEmpty {
                        StatusBadge(text: sess.accelerator, color: .orange, compact: true)
                    }
                    if sess.isOrphan {
                        StatusBadge(text: "孤立", color: .orange, compact: true)
                    }
                }
                Text(sessionSubtitle(sess))
                    .font(.caption)
                    .foregroundColor(.secondary)
                    .lineLimit(1)
                    .truncationMode(.tail)
                if let connErr = sess.connectionError, !connErr.isEmpty {
                    Text("连接异常：\(connErr)")
                        .font(.caption2)
                        .foregroundColor(.red)
                        .lineLimit(1)
                        .truncationMode(.tail)
                } else if let last = sess.lastExecution {
                    Text("最近执行：\(last.file) · \(DateFormatters.formatRelative(last.time))")
                        .font(.caption2)
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                }
                if sess.hasRuntimeLimit, let createdAt = sess.createdAt, !createdAt.isEmpty {
                    DeviceReclaimRuntimeView(
                        createdAt: createdAt,
                        maxRuntimeHours: store.resolvedMaxRuntimeHours(for: sess)
                    )
                }
                if let kMeta = sess.colabKernelDisplayMeta() {
                    StatusBadge(
                        text: kMeta.badgeText,
                        color: kMeta.tone == .mismatch ? .red : (kMeta.tone == .active ? .blue : .secondary),
                        compact: true
                    )
                    if kMeta.isRuntimeAPI, let act = kMeta.lastActivityText {
                        Text("内核活跃：\(act)\(kMeta.idleText.map { "（\($0)）" } ?? "") · \(kMeta.connections) 连接")
                            .font(.caption2)
                            .foregroundColor(.secondary)
                            .lineLimit(1)
                            .truncationMode(.tail)
                    }
                }
            }
            .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)

            Spacer(minLength: 6)

            if busySession == sess.apiKey {
                ProgressView()
            } else {
                StatusBadge(
                    text: sess.status.isEmpty ? "UNKNOWN" : sess.status,
                    color: sess.connectionError?.isEmpty == false ? .red : ((sess.isOrphan || sess.status.uppercased() == "BUSY") ? .orange : .green),
                    compact: true,
                    dot: true
                )
            }
        }
        .padding(.vertical, 3)
    }

    private func sessionSubtitle(_ sess: SessionInfo) -> String {
        if sess.isSSHNode {
            let userHost = [sess.user, sess.host].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: "@")
            let portText = (sess.port ?? 22) != 22 ? ":\(sess.port ?? 22)" : ""
            let osPart = (sess.osInfo?.isEmpty == false) ? " · \(sess.osInfo!)" : ""
            let hwPart = (!sess.hardware.isEmpty && sess.hardware != "SSH") ? " · \(sess.hardware)" : ""
            return (userHost.isEmpty ? "SSH 服务器" : "\(userHost)\(portText)") + hwPart + osPart
        }
        if sess.isLocalNode {
            let osPart = (sess.osInfo?.isEmpty == false) ? sess.osInfo! : "本机 Linux"
            let hwPart = !sess.hardware.isEmpty ? " · \(sess.hardware)" : ""
            return osPart + hwPart
        }
        return "\(sess.hardware) · \(sess.shape.isEmpty ? "standard" : sess.shape)"
    }

    private func sshNodeRow(_ node: SSHNodeConfig) -> some View {
        HStack(spacing: 10) {
            Button {
                editingSSHNode = node
            } label: {
                HStack(spacing: 10) {
                    Circle()
                        .fill(AccountColorPalette.color(for: node.color))
                        .frame(width: 10, height: 10)
                    VStack(alignment: .leading, spacing: 3) {
                        HStack(spacing: 6) {
                            Text(node.name)
                                .font(.subheadline.weight(.semibold))
                                .foregroundColor(.primary)
                                .lineLimit(1)
                                .truncationMode(.tail)
                                .layoutPriority(1)
                            StatusBadge(
                                text: node.enabled ? "已启用" : "已禁用",
                                color: node.enabled ? .green : .secondary,
                                compact: true
                            )
                            StatusBadge(text: node.authType, color: .cyan, compact: true)
                            if node.sudoEnabled && node.user.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() != "root" {
                                StatusBadge(text: "sudo root", color: .orange, compact: true)
                            }
                        }
                        Text("\(node.user)@\(node.host):\(String(node.port > 0 ? node.port : 22))")
                            .font(.caption.monospaced())
                            .foregroundColor(.secondary)
                            .lineLimit(1)
                            .truncationMode(.tail)
                    }
                    .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
                }
            }
            .buttonStyle(.plain)

            Spacer(minLength: 6)

            Button {
                Task { await testSSHNode(node) }
            } label: {
                if testingSSHNodeID == node.id {
                    ProgressView()
                } else {
                    Text("测试")
                        .font(.caption.weight(.semibold))
                        .padding(.horizontal, 10)
                        .padding(.vertical, 5)
                        .background(Color.accentColor.opacity(0.14))
                        .foregroundColor(.accentColor)
                        .clipShape(Capsule())
                }
            }
            .buttonStyle(.plain)
            .disabled(testingSSHNodeID == node.id)
        }
        .padding(.vertical, 2)
    }

    private func testSSHNode(_ node: SSHNodeConfig) async {
        testingSSHNodeID = node.id
        defer { testingSSHNodeID = nil }
        do {
            let res = try await store.api.testSSHNode(id: node.id)
            if res.ok {
                let gpuInfo = res.gpuNames.isEmpty ? "未检测到 GPU" : res.gpuNames.joined(separator: ", ")
                store.showToast(.success, title: "\(node.name) 连接成功", detail: "\(gpuInfo) · \(res.latencyMs ?? 0)ms")
            } else {
                store.showToast(.error, title: "\(node.name) 连接失败", detail: res.error ?? res.message)
            }
        } catch {
            store.showToast(.error, title: "\(node.name) 测试失败", detail: error.localizedDescription)
        }
    }

    private func adoptOrphan(_ sess: SessionInfo) async {
        busySession = sess.apiKey
        defer { busySession = nil }
        do {
            let res = try await store.api.adoptOrphanSession(
                accountId: sess.accountId,
                endpoint: sess.endpoint,
                key: sess.apiKey
            )
            store.showToast(.success, title: "已纳管设备", detail: res.session.name)
            await store.refreshAll()
        } catch {
            store.showToast(.error, title: "纳管失败", detail: error.localizedDescription)
        }
    }

    private func isStopBlockedByJasna(_ sess: SessionInfo) -> Bool {
        store.colabBlockStopWhenJasnaRunning && store.runningJasnaInfo(for: sess).isRunning
    }

    private func requestStopSession(_ sess: SessionInfo) {
        let info = store.runningJasnaInfo(for: sess)
        if store.colabBlockStopWhenJasnaRunning && info.isRunning {
            store.showToast(
                .warning,
                title: "已禁止释放设备",
                detail: "当前有 \(info.count) 个 Jasna 任务运行中（系统设置已开启保护）"
            )
            return
        }
        confirmStopSession = sess
    }

    private func stopSession(_ sess: SessionInfo) async {
        busySession = sess.apiKey
        defer { busySession = nil }
        let displayName = sess.isOrphan ? sess.endpoint : sess.name
        do {
            if sess.isOrphan {
                _ = try await store.api.stopOrphanSession(
                    accountId: sess.accountId,
                    endpoint: sess.endpoint,
                    key: sess.apiKey
                )
                store.showToast(.success, title: "已释放孤立实例", detail: displayName)
            } else {
                try await store.api.stopSession(sess.apiKey)
                store.showToast(.success, title: "已停止设备", detail: displayName)
            }
            await store.refreshAll()
        } catch {
            store.showToast(.error, title: sess.isOrphan ? "释放失败" : "停止失败", detail: error.localizedDescription)
        }
    }

    private func restartKernel(_ apiKey: String, displayName: String) async {
        busySession = apiKey
        defer { busySession = nil }
        do {
            try await store.api.restartKernel(apiKey)
            store.showToast(.success, title: "内核已重启", detail: displayName)
            await store.refreshSessionsOnly()
        } catch {
            store.showToast(.error, title: "重启失败", detail: error.localizedDescription)
        }
    }

    private func stopIdle() async {
        do {
            let scope = (store.selectedAccountFilter != "all" && !store.selectedAccountFilter.hasPrefix("provider:"))
                ? store.selectedAccountFilter
                : nil
            let res = try await store.api.stopIdleSessions(account: scope)
            if res.stopped.isEmpty {
                store.showToast(.info, title: "没有需要释放的闲置设备")
            } else {
                store.showToast(.success, title: "已释放 \(res.stopped.count) 台闲置设备", detail: res.stopped.joined(separator: ", "))
            }
            await store.refreshAll()
        } catch {
            store.showToast(.error, title: "释放失败", detail: error.localizedDescription)
        }
    }
}

private struct DeviceReclaimRuntimeView: View {
    @Environment(\.colorScheme) private var colorScheme
    let createdAt: String
    var maxRuntimeHours: Double? = nil

    var body: some View {
        TimelineView(.periodic(from: .now, by: 30)) { context in
            if let stats = SessionRuntimeStats.compute(createdAt: createdAt, maxRuntimeHours: maxRuntimeHours, now: context.date) {
                runtimeContent(stats)
            }
        }
    }

    private func runtimeContent(_ stats: SessionRuntimeStats) -> some View {
        let tintColor: Color = {
            if stats.inFinalCountdown || stats.level == .critical { return .red }
            if stats.level == .warning { return .orange }
            return .green
        }()
        let readableTint = AppTheme.readableTint(tintColor, for: colorScheme)

        return VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 4) {
                Image(systemName: "trash")
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundColor(readableTint)
                Text("剩余 \(stats.remainingText)")
                    .font(.caption2.weight(.semibold).monospacedDigit())
                    .foregroundColor(readableTint)
                Text("· 预计 \(stats.expiresAtText) 回收")
                    .font(.caption2.monospacedDigit())
                    .foregroundColor(.secondary)
                    .lineLimit(1)
                    .truncationMode(.tail)
            }
            LinearProgressTrack(progress: stats.remainingProgress, tint: tintColor, height: 3.5)
        }
        .padding(.top, 1)
    }
}
