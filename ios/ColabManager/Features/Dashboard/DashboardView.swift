import SwiftUI

struct DashboardView: View {
    @EnvironmentObject private var store: AppStore

    @State private var selectedJobForLog: Job?
    @State private var showServerProfiles = false

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    if store.activeSessions.isEmpty {
                        zeroNodeGuideCard
                    }
                    providerSummarySection
                    if store.colabEnabled {
                        quotaSection
                        accountSection
                    }
                    devicesSection
                    jobsSection
                    systemHealthSection
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(AlwaysBounceVerticalAnchor())
            }
            .alwaysBounceVertically()
            .reliableRefreshable {
                await store.refreshAll(forceWhoami: store.colabEnabled)
            }
            .background(AppTheme.canvasBackground)
            .navigationTitle("总览")
            .toolbar {
                ToolbarItem(placement: .navigationBarLeading) {
                    serverSwitcherMenu
                }
                ToolbarItemGroup(placement: .navigationBarTrailing) {
                    Button {
                        store.openSetupWizard()
                    } label: {
                        Image(systemName: "wand.and.stars")
                    }
                    .accessibilityLabel("创建向导")

                    LogBellButton()
                }
            }
            .sheet(item: $selectedJobForLog) { job in
                JobLogSheet(jobId: job.id)
                    .environmentObject(store)
            }
            .sheet(isPresented: $showServerProfiles) {
                NavigationStack {
                    ServerProfilesView()
                        .toolbar {
                            ToolbarItem(placement: .cancellationAction) {
                                Button("关闭") { showServerProfiles = false }
                            }
                        }
                }
                .environmentObject(store)
            }
            .onChange(of: store.selectedAccountFilter) { nextScope in
                if store.colabEnabled,
                   nextScope != "all",
                   !nextScope.hasPrefix("provider:"),
                   !store.whoamiAccounts.contains(where: { ($0.accountId ?? "default") == nextScope }) {
                    Task { await store.refreshWhoami(force: false) }
                }
            }
        }
    }

    private var serverSwitcherMenu: some View {
        Menu {
            ForEach(store.profileStore.profiles) { profile in
                Button {
                    Task { await store.switchServer(profile) }
                } label: {
                    HStack {
                        Text(profile.name)
                        if profile.id == store.profileStore.activeProfile?.id {
                            Image(systemName: "checkmark")
                        }
                    }
                }
            }
            Divider()
            Button {
                showServerProfiles = true
            } label: {
                Label("管理服务器...", systemImage: "slider.horizontal.3")
            }
        } label: {
            ToolbarPillLabel(
                dotColor: store.isConnected ? .green : .orange,
                text: store.profileStore.activeProfile?.name ?? "服务器"
            )
        }
    }

    @ViewBuilder
    private var providerSummarySection: some View {
        let localCount = store.sessions.filter { $0.isLocalNode }.count
        let sshCount = store.sessions.filter { $0.isSSHNode }.count
        let colabCount = store.sessions.filter { $0.isColabNode }.count

        SectionHeaderRow(title: "算力集群总览", count: store.activeSessions.count)

        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                providerChip(title: "全部节点 (\(store.sessions.count))", filter: "all", tint: .accentColor)
                if localCount > 0 || store.selectedAccountFilter == "provider:local" {
                    providerChip(title: "本机 GPU (\(localCount))", filter: "provider:local", tint: .green)
                }
                if !store.sshNodes.isEmpty || sshCount > 0 {
                    providerChip(title: "SSH 服务器 (\(sshCount))", filter: "provider:ssh", tint: .cyan)
                }
                if store.colabEnabled || colabCount > 0 {
                    providerChip(title: "Colab (\(colabCount))", filter: "provider:colab", tint: .orange)
                }
            }
        }
    }

    private func providerChip(title: String, filter: String, tint: Color) -> some View {
        let selected = store.selectedAccountFilter == filter
        return Button {
            store.selectedAccountFilter = (filter != "all" && selected) ? "all" : filter
        } label: {
            Text(title)
                .font(.caption.weight(.semibold))
                .lineLimit(1)
                .padding(.horizontal, 11)
                .padding(.vertical, 6)
                .foregroundColor(selected ? .white : .primary)
                .background(selected ? tint : AppTheme.cardBackground)
                .clipShape(Capsule())
        }
        .buttonStyle(.plain)
    }

    @ViewBuilder
    private var quotaSection: some View {
        if store.accounts.count > 1 {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    Button {
                        store.selectedAccountFilter = "all"
                    } label: {
                        HStack(spacing: 5) {
                            Image(systemName: "square.stack.3d.up.fill")
                                .font(.caption2)
                            Text("全部账号 (\(store.sessions.count))")
                                .font(.caption.weight(.semibold))
                        }
                        .padding(.horizontal, 11)
                        .padding(.vertical, 6)
                        .foregroundColor(store.selectedAccountFilter == "all" ? .white : .primary)
                        .background(store.selectedAccountFilter == "all" ? Color.accentColor : AppTheme.cardBackground)
                        .clipShape(Capsule())
                    }
                    .buttonStyle(.plain)

                    ForEach(store.enabledAccounts) { acc in
                        let selected = store.selectedAccountFilter == acc.id
                        Button {
                            store.selectedAccountFilter = selected ? "all" : acc.id
                        } label: {
                            HStack(spacing: 6) {
                                Circle()
                                    .fill(AccountColorPalette.color(for: acc.color))
                                    .frame(width: 7, height: 7)
                                Text(acc.name)
                                    .font(.caption.weight(.semibold))
                                    .lineLimit(1)
                                if let bal = acc.balance {
                                    Text(String(format: "%.1f", bal))
                                        .font(.caption2.monospacedDigit())
                                        .foregroundColor(selected ? .white.opacity(0.9) : .secondary)
                                }
                            }
                            .padding(.horizontal, 11)
                            .padding(.vertical, 6)
                            .foregroundColor(selected ? .white : .primary)
                            .background(selected ? AccountColorPalette.color(for: acc.color) : AppTheme.cardBackground)
                            .clipShape(Capsule())
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
        }

        SectionHeaderRow(title: "算力配额")

        if let usage = store.filteredUsage {
            let scaleMax = max(100.0, usage.balance * 1.2)
            let progress = scaleMax > 0 ? min(1.0, max(0.0, usage.balance / scaleMax)) : 0
            let accent: Color = usage.lowBalanceAlert ? .red : .accentColor

            VStack(alignment: .leading, spacing: 14) {
                HStack(alignment: .top, spacing: 10) {
                    VStack(alignment: .leading, spacing: 4) {
                        Text("计算单元余额")
                            .font(.caption.weight(.medium))
                            .foregroundColor(.secondary)
                        HStack(alignment: .firstTextBaseline, spacing: 6) {
                            Text(String(format: "%.2f", usage.balance))
                                .font(.system(size: 34, weight: .bold, design: .rounded).monospacedDigit())
                                .foregroundColor(usage.lowBalanceAlert ? .red : .primary)
                            Text("CU")
                                .font(.subheadline.weight(.semibold))
                                .foregroundColor(.secondary)
                        }
                    }
                    Spacer(minLength: 8)
                    if usage.lowBalanceAlert {
                        StatusBadge(text: "低余额预警", color: .red, icon: "exclamationmark.triangle.fill")
                    } else {
                        StatusBadge(text: "配额正常", color: .green, icon: "checkmark.seal.fill")
                    }
                }

                LinearProgressTrack(progress: progress, tint: accent, height: 7)

                HStack(spacing: 10) {
                    quotaMetricPill(
                        title: "消耗速率",
                        value: String(format: "%.2f/hr", usage.usageRateHourly),
                        icon: "flame.fill",
                        color: usage.usageRateHourly > 0 ? .orange : .secondary
                    )
                    quotaMetricPill(
                        title: "活跃分配",
                        value: "\(usage.activeAssignments) 台",
                        icon: "cpu",
                        color: .blue
                    )
                    quotaMetricPill(
                        title: "预计剩余",
                        value: usage.estimatedHoursRemaining.map { String(format: "%.1fh", $0) } ?? "-",
                        icon: "hourglass",
                        color: .purple
                    )
                }
            }
            .appCard(padding: 15, tint: usage.lowBalanceAlert ? .red : nil)
        } else if let err = store.usageError {
            HStack(spacing: 10) {
                IconBadgeTile(icon: "exclamationmark.triangle.fill", color: .orange, size: 32, cornerRadius: 8)
                Text("配额获取失败：\(err)")
                    .font(.subheadline)
                    .foregroundColor(.orange)
                    .lineLimit(3)
                Spacer(minLength: 0)
            }
            .appCard(padding: 14, tint: .orange)
        } else {
            HStack(spacing: 10) {
                ProgressView()
                Text("正在加载配额信息...")
                    .font(.subheadline)
                    .foregroundColor(.secondary)
                Spacer()
            }
            .appCard(padding: 14)
        }
    }

    private func quotaMetricPill(title: String, value: String, icon: String, color: Color) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 4) {
                Image(systemName: icon)
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundColor(color)
                Text(title)
                    .font(.caption2)
                    .foregroundColor(.secondary)
                    .lineLimit(1)
            }
            Text(value)
                .font(.caption.monospacedDigit().weight(.bold))
                .foregroundColor(.primary)
                .lineLimit(1)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(10)
        .background(AppTheme.insetBackground)
        .clipShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
    }

    @ViewBuilder
    private var accountSection: some View {
        let visibleAccounts = store.filteredWhoamiAccounts
        let showAccountBadge = store.accounts.count > 1 || visibleAccounts.count > 1

        SectionHeaderRow(title: "账号与凭据", count: visibleAccounts.count > 1 ? visibleAccounts.count : nil)

        if !visibleAccounts.isEmpty {
            VStack(spacing: 0) {
                ForEach(Array(visibleAccounts.enumerated()), id: \.element.id) { idx, who in
                    accountIdentityRow(who, showAccountBadge: showAccountBadge)
                        .padding(.horizontal, 14)
                        .padding(.vertical, 12)
                    if idx < visibleAccounts.count - 1 {
                        Divider().padding(.leading, 60)
                    }
                }
            }
            .appCard(padding: 0)
        } else if store.isRefreshing {
            HStack(spacing: 10) {
                ProgressView()
                Text("正在检测凭据状态...")
                    .font(.subheadline)
                    .foregroundColor(.secondary)
                Spacer()
            }
            .appCard(padding: 14)
        } else {
            Text("暂无账号信息")
                .font(.subheadline)
                .foregroundColor(.secondary)
                .appCard(padding: 14)
        }
    }

    private func accountIdentityRow(_ who: WhoAmIInfo, showAccountBadge: Bool) -> some View {
        let acctLabel: String = {
            if let name = who.accountName?.trimmingCharacters(in: .whitespacesAndNewlines), !name.isEmpty {
                return name
            }
            if let aid = who.accountId?.trimmingCharacters(in: .whitespacesAndNewlines), !aid.isEmpty {
                return aid
            }
            return "默认账号"
        }()

        return VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .top, spacing: 10) {
                IconBadgeTile(
                    icon: who.healthy ? "person.crop.circle.badge.checkmark" : "person.crop.circle.badge.exclamationmark",
                    color: who.healthy ? .green : .red,
                    size: 36,
                    cornerRadius: 10
                )

                VStack(alignment: .leading, spacing: 3) {
                    if showAccountBadge {
                        HStack(spacing: 6) {
                            AccountBadgeView(name: acctLabel, colorKey: who.accountColor, compact: true)
                            Spacer(minLength: 6)
                            StatusBadge(
                                text: who.healthy ? "正常" : "异常",
                                color: who.healthy ? .green : .red,
                                compact: true,
                                dot: true
                            )
                        }
                        Text(who.email.isEmpty ? "未识别账号" : who.email)
                            .font(.subheadline.weight(.semibold))
                            .foregroundColor(.primary)
                            .lineLimit(1)
                    } else {
                        HStack(spacing: 6) {
                            Text(who.email.isEmpty ? "未识别账号" : who.email)
                                .font(.subheadline.weight(.semibold))
                                .foregroundColor(.primary)
                                .lineLimit(1)
                            Spacer(minLength: 6)
                            StatusBadge(
                                text: who.healthy ? "正常" : "异常",
                                color: who.healthy ? .green : .red,
                                dot: true
                            )
                        }
                    }

                    Text("\(who.authProvider.isEmpty ? "-" : who.authProvider.uppercased()) · 过期: \(who.expiresIn.isEmpty ? "-" : who.expiresIn)")
                        .font(.caption)
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                }
            }

            if !who.missingScopes.isEmpty {
                VStack(alignment: .leading, spacing: 8) {
                    Text("缺少必需 Scope：\(who.missingScopes.joined(separator: ", "))")
                        .font(.caption)
                        .foregroundColor(.orange)
                    if let fix = who.fixCommand, !fix.isEmpty {
                        ActionPillButton(
                            title: "复制修复命令",
                            icon: "doc.on.doc",
                            tint: .orange,
                            variant: .tinted,
                            size: .compact
                        ) {
                            UIPasteboard.general.string = fix
                            store.showToast(.success, title: "已复制修复命令")
                        }
                    }
                }
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Color.orange.opacity(0.10))
                .clipShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
            } else if let err = who.error, !err.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    Text(err)
                        .font(.caption)
                        .foregroundColor(.red)
                    if let hint = who.hint, !hint.isEmpty {
                        Text(hint)
                            .font(.caption)
                            .foregroundColor(.orange)
                    }
                }
            }
        }
    }

    @ViewBuilder
    private var zeroNodeGuideCard: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(alignment: .top, spacing: 10) {
                IconBadgeTile(icon: "wand.and.stars", color: .accentColor, size: 38, cornerRadius: 10)
                VStack(alignment: .leading, spacing: 3) {
                    HStack(spacing: 6) {
                        Text("新手引导：先接入算力节点")
                            .font(.subheadline.weight(.bold))
                        StatusBadge(text: "待接入", color: .orange, compact: true)
                    }
                    Text("1. 选择本机 Linux GPU 或 SSH 服务器可直接作为算力节点；Google Colab 需先开启扩展并登录账号，再创建实例。接入后即可部署 Jasna LTX 与使用终端/文件工具。")
                        .font(.caption)
                        .foregroundColor(.secondary)
                        .lineSpacing(2)
                }
            }

            HStack(spacing: 8) {
                ActionPillButton(
                    title: "打开创建向导",
                    icon: "wand.and.stars",
                    tint: .accentColor,
                    variant: .primary,
                    size: .compact
                ) {
                    store.openSetupWizard()
                }

                ActionPillButton(
                    title: "前往节点管理",
                    icon: "server.rack",
                    tint: .secondary,
                    variant: .neutral,
                    size: .compact
                ) {
                    store.selectedTab = .devices
                }
            }
        }
        .appCard(padding: 14, tint: .accentColor)
    }

    @ViewBuilder
    private var devicesSection: some View {
        let visibleActive = store.filteredActiveSessions
        let visibleOrphans = store.filteredSessions.filter { $0.isOrphan }
        SectionHeaderRow(title: "在线算力节点", count: visibleActive.count) {
            HStack(spacing: 6) {
                if !visibleOrphans.isEmpty {
                    StatusBadge(text: "孤立 \(visibleOrphans.count)", color: .orange, compact: true)
                }
                ActionPillButton(
                    title: "添加节点",
                    icon: "plus",
                    tint: .accentColor,
                    variant: .tinted,
                    size: .compact
                ) {
                    store.openSetupWizard()
                }
            }
        }

        if visibleActive.isEmpty {
            NodeRequiredEmptyStateView(
                icon: "server.rack",
                title: "当前无在线算力节点",
                message: "点击向导接入本机 Linux GPU、私有 SSH 服务器，或开启 Colab 扩展后创建云端实例。"
            )
            .appCard(padding: 4)
        } else {
            VStack(spacing: 0) {
                ForEach(Array(visibleActive.enumerated()), id: \.element.id) { idx, sess in
                    NavigationLink {
                        DeviceDetailView(session: sess)
                    } label: {
                        HStack(spacing: 12) {
                            IconBadgeTile(
                                icon: sess.isLocalNode ? "desktopcomputer" : (sess.isSSHNode ? "server.rack" : "cpu.fill"),
                                color: sess.isLocalNode ? .green : (sess.isSSHNode ? .cyan : .accentColor),
                                size: 36,
                                cornerRadius: 10
                            )

                            VStack(alignment: .leading, spacing: 3) {
                                HStack(spacing: 6) {
                                    Text(sess.name)
                                        .font(.subheadline.weight(.semibold))
                                        .foregroundColor(.primary)
                                        .lineLimit(1)
                                        .truncationMode(.tail)
                                        .layoutPriority(1)
                                    ProviderBadgeView(session: sess, compact: true)
                                    if !sess.isSSHNode && !sess.isLocalNode && !sess.accelerator.isEmpty {
                                        StatusBadge(text: sess.accelerator, color: .orange, compact: true)
                                    }
                                }
                                let portSuffix = (sess.port ?? 22) != 22 ? ":\(String(sess.port ?? 22))" : ""
                                let sshSub = sess.host?.isEmpty == false
                                    ? "\(sess.user ?? "root")@\(sess.host!)\(portSuffix) · \(sess.hardware)"
                                    : sess.hardware
                                Text(sess.isSSHNode ? sshSub : "\(sess.hardware) · \(sess.osInfo ?? (sess.shape.isEmpty ? "standard" : sess.shape))")
                                    .font(.caption)
                                    .foregroundColor(.secondary)
                                    .lineLimit(1)
                                    .truncationMode(.tail)
                            }
                            .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)

                            Spacer(minLength: 6)

                            StatusBadge(
                                text: sess.status.isEmpty ? "ready" : sess.status,
                                color: sess.connectionError?.isEmpty == false ? .red : .green,
                                compact: true,
                                dot: true
                            )
                            Image(systemName: "chevron.right")
                                .font(.caption2.weight(.semibold))
                                .foregroundColor(.secondary)
                        }
                        .padding(.horizontal, 14)
                        .padding(.vertical, 12)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)

                    if idx < visibleActive.count - 1 {
                        Divider().padding(.leading, 62)
                    }
                }
            }
            .appCard(padding: 0)
        }
    }

    @ViewBuilder
    private var jobsSection: some View {
        let scopedJobs = store.filteredJobs
        SectionHeaderRow(title: "后台任务队列", count: scopedJobs.isEmpty ? nil : scopedJobs.count)

        if scopedJobs.isEmpty {
            HStack(spacing: 10) {
                Image(systemName: "tray")
                    .foregroundColor(.secondary)
                Text("暂无最近后台任务")
                    .font(.subheadline)
                    .foregroundColor(.secondary)
                Spacer()
            }
            .appCard(padding: 14)
        } else {
            let visibleJobs = Array(scopedJobs.prefix(6))
            VStack(spacing: 0) {
                ForEach(Array(visibleJobs.enumerated()), id: \.element.id) { idx, job in
                    let meta = StatusBadge.forJobStatus(job.status)
                    Button {
                        selectedJobForLog = job
                    } label: {
                        HStack(spacing: 10) {
                            IconBadgeTile(icon: meta.icon, color: meta.color, size: 32, cornerRadius: 8)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(job.title.isEmpty ? job.type.uppercased() : job.title)
                                    .font(.subheadline.weight(.medium))
                                    .foregroundColor(.primary)
                                    .lineLimit(1)
                                Text("\(job.type.uppercased()) · \(DateFormatters.formatRelative(job.createdAt))")
                                    .font(.caption2)
                                    .foregroundColor(.secondary)
                                    .lineLimit(1)
                            }
                            Spacer(minLength: 6)
                            StatusBadge(text: meta.label, color: meta.color, compact: true)
                        }
                        .padding(.horizontal, 14)
                        .padding(.vertical, 11)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)

                    if idx < visibleJobs.count - 1 {
                        Divider().padding(.leading, 56)
                    }
                }
            }
            .appCard(padding: 0)
        }
    }

    @ViewBuilder
    private var systemHealthSection: some View {
        if let h = store.health {
            SectionHeaderRow(title: "后端状态")

            LazyVGrid(columns: [GridItem(.flexible(), spacing: 10), GridItem(.flexible(), spacing: 10)], spacing: 10) {
                healthTile(label: h.productName ?? "Jasna Studio", value: "v\(h.appVersion ?? "-")", color: .accentColor)
                if h.localNodeEnabled == true {
                    healthTile(
                        label: "本机 GPU 节点",
                        value: "已启用",
                        color: .green
                    )
                }
                healthTile(
                    label: "SSH 节点",
                    value: "\(h.enabledSshCount ?? store.enabledSSHNodes.count)/\(h.sshNodeCount ?? store.sshNodes.count)",
                    color: (h.enabledSshCount ?? store.enabledSSHNodes.count) > 0 ? .cyan : .secondary
                )
                healthTile(
                    label: "Colab 扩展",
                    value: store.colabEnabled ? (h.cliVersion.isEmpty ? "已开启(无CLI)" : "v\(h.cliVersion)") : "未开启",
                    color: store.colabEnabled ? (h.cliVersion.isEmpty ? .orange : .green) : .secondary
                )
                healthTile(label: "托管 SSH 密钥", value: h.sshReady ? "已就绪" : "待配置", color: h.sshReady ? .green : .orange)
                healthTile(label: "Telegram 通知", value: (h.telegramEnabled ?? false) ? "已启用" : "未开启", color: (h.telegramEnabled ?? false) ? .green : .secondary)
            }
            .appCard(padding: 12)
        }
    }

    private func healthTile(label: String, value: String, color: Color) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label)
                .font(.caption2)
                .foregroundColor(.secondary)
                .lineLimit(1)
            HStack(spacing: 5) {
                Circle()
                    .fill(color)
                    .frame(width: 6, height: 6)
                Text(value)
                    .font(.caption.monospacedDigit().weight(.semibold))
                    .foregroundColor(.primary)
                    .lineLimit(1)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(10)
        .background(AppTheme.insetBackground)
        .clipShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
    }
}
