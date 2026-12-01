import Charts
import SwiftUI

struct DashboardView: View {
    @EnvironmentObject private var store: AppStore

    @State private var selectedJobForLog: Job?
    @State private var showServerProfiles = false

    var body: some View {
        NavigationStack {
            List {
                quotaSection
                accountSection
                devicesSection
                jobsSection
                systemHealthSection
            }
            .listStyle(.insetGrouped)
            .navigationTitle("总览")
            .refreshable {
                await store.refreshAll()
            }
            .toolbar {
                ToolbarItem(placement: .navigationBarLeading) {
                    serverSwitcherMenu
                }
                ToolbarItemGroup(placement: .navigationBarTrailing) {
                    Button {
                        Task { await store.refreshAll() }
                    } label: {
                        Image(systemName: "arrow.clockwise")
                    }
                    .disabled(store.isRefreshing)

                    Button {
                        store.showCreateDeviceSheet = true
                    } label: {
                        Image(systemName: "plus.circle.fill")
                    }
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
            HStack(spacing: 5) {
                Circle()
                    .fill(store.isConnected ? Color.green : Color.orange)
                    .frame(width: 8, height: 8)
                Text(store.profileStore.activeProfile?.name ?? "服务器")
                    .font(.subheadline.weight(.medium))
                    .lineLimit(1)
                Image(systemName: "chevron.down")
                    .font(.caption2)
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 5)
            .background(Color.secondary.opacity(0.12))
            .clipShape(Capsule())
        }
    }

    private var quotaSection: some View {
        Section {
            if let usage = store.usage {
                VStack(alignment: .leading, spacing: 14) {
                    HStack(alignment: .firstTextBaseline) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("计算单元余额")
                                .font(.caption)
                                .foregroundColor(.secondary)
                            HStack(alignment: .firstTextBaseline, spacing: 6) {
                                Text(String(format: "%.2f", usage.balance))
                                    .font(.system(size: 32, weight: .bold, design: .rounded).monospacedDigit())
                                    .foregroundColor(usage.lowBalanceAlert ? .red : .primary)
                                Text("CU")
                                    .font(.subheadline.weight(.semibold))
                                    .foregroundColor(.secondary)
                            }
                        }
                        Spacer()
                        if usage.lowBalanceAlert {
                            StatusBadge(text: "低余额预警", color: .red, icon: "exclamationmark.triangle.fill")
                        } else {
                            StatusBadge(text: "配额正常", color: .green, icon: "checkmark.seal.fill")
                        }
                    }

                    HStack(spacing: 12) {
                        quotaMetricPill(
                            title: "消耗速率",
                            value: String(format: "%.2f/hr", usage.usageRateHourly),
                            color: usage.usageRateHourly > 0 ? .orange : .secondary
                        )
                        quotaMetricPill(
                            title: "活跃分配",
                            value: "\(usage.activeAssignments) 台",
                            color: .blue
                        )
                        quotaMetricPill(
                            title: "预计剩余",
                            value: usage.estimatedHoursRemaining.map { String(format: "%.1fh", $0) } ?? "-",
                            color: .purple
                        )
                    }

                    if #available(iOS 16.0, *), usage.balance > 0 {
                        let scaleMax = max(100.0, usage.balance * 1.2)
                        Chart {
                            BarMark(
                                x: .value("CU", min(usage.balance, scaleMax)),
                                y: .value("Type", "余额")
                            )
                            .foregroundStyle(usage.lowBalanceAlert ? Color.red : Color.accentColor)
                            .cornerRadius(6)
                        }
                        .chartXScale(domain: 0...scaleMax)
                        .chartYAxis(.hidden)
                        .chartXAxis(.hidden)
                        .frame(height: 16)
                    }
                }
                .padding(.vertical, 6)
            } else if let err = store.usageError {
                Label("配额获取失败：\(err)", systemImage: "exclamationmark.triangle")
                    .font(.subheadline)
                    .foregroundColor(.orange)
            } else {
                HStack {
                    ProgressView()
                    Text("正在加载配额信息...")
                        .font(.subheadline)
                        .foregroundColor(.secondary)
                }
            }
        } header: {
            Text("算力配额")
        }
    }

    private func quotaMetricPill(title: String, value: String, color: Color) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(title)
                .font(.caption2)
                .foregroundColor(.secondary)
            Text(value)
                .font(.caption.monospacedDigit().weight(.semibold))
                .foregroundColor(color)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(8)
        .background(color.opacity(0.08))
        .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
    }

    private var accountSection: some View {
        Section("账号与凭据诊断") {
            if let who = store.whoami {
                VStack(alignment: .leading, spacing: 8) {
                    HStack {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(who.email.isEmpty ? "未识别账号" : who.email)
                                .font(.subheadline.weight(.semibold))
                            Text("Provider: \(who.authProvider.uppercased()) · 过期: \(who.expiresIn.isEmpty ? "-" : who.expiresIn)")
                                .font(.caption)
                                .foregroundColor(.secondary)
                        }
                        Spacer()
                        StatusBadge(
                            text: who.healthy ? "正常" : "异常",
                            color: who.healthy ? .green : .red,
                            icon: who.healthy ? "checkmark.shield.fill" : "xmark.shield.fill"
                        )
                    }

                    if !who.missingScopes.isEmpty {
                        VStack(alignment: .leading, spacing: 6) {
                            Text("缺少必需 Scope：\(who.missingScopes.joined(separator: ", "))")
                                .font(.caption)
                                .foregroundColor(.orange)
                            if let fix = who.fixCommand, !fix.isEmpty {
                                Button {
                                    UIPasteboard.general.string = fix
                                    store.showToast(.success, title: "已复制修复命令")
                                } label: {
                                    Label("复制修复命令", systemImage: "doc.on.doc")
                                        .font(.caption.weight(.medium))
                                }
                                .buttonStyle(.bordered)
                            }
                        }
                    } else if let err = who.error, !err.isEmpty {
                        Text(err)
                            .font(.caption)
                            .foregroundColor(.red)
                    }
                }
                .padding(.vertical, 2)
            } else {
                Text("暂无账号信息")
                    .font(.subheadline)
                    .foregroundColor(.secondary)
            }
        }
    }

    private var devicesSection: some View {
        Section {
            if store.activeSessions.isEmpty {
                HStack {
                    Text("当前无活跃 Colab 设备")
                        .font(.subheadline)
                        .foregroundColor(.secondary)
                    Spacer()
                    Button("新建") {
                        store.showCreateDeviceSheet = true
                    }
                    .font(.subheadline.weight(.semibold))
                }
            } else {
                ForEach(store.activeSessions) { sess in
                    NavigationLink {
                        DeviceDetailView(session: sess)
                    } label: {
                        HStack(spacing: 10) {
                            Image(systemName: "cpu")
                                .foregroundColor(.accentColor)
                                .frame(width: 24)
                            VStack(alignment: .leading, spacing: 3) {
                                HStack(spacing: 6) {
                                    Text(sess.name)
                                        .font(.subheadline.weight(.semibold))
                                    if !sess.accelerator.isEmpty {
                                        StatusBadge(text: sess.accelerator, color: .orange)
                                    }
                                }
                                Text("\(sess.hardware) · \(sess.shape.isEmpty ? "standard" : sess.shape)")
                                    .font(.caption)
                                    .foregroundColor(.secondary)
                            }
                            Spacer()
                            StatusBadge(text: sess.status.isEmpty ? "ready" : sess.status, color: .green)
                        }
                    }
                }
            }
        } header: {
            HStack {
                Text("活跃设备 (\(store.activeSessions.count))")
                Spacer()
                if !store.orphanSessions.isEmpty {
                    Text("孤立会话 \(store.orphanSessions.count)")
                        .font(.caption2)
                        .foregroundColor(.orange)
                }
            }
        }
    }

    private var jobsSection: some View {
        Section("后台任务队列") {
            if store.jobs.isEmpty {
                Text("暂无最近任务")
                    .font(.subheadline)
                    .foregroundColor(.secondary)
            } else {
                ForEach(store.jobs.prefix(6)) { job in
                    Button {
                        selectedJobForLog = job
                    } label: {
                        let meta = StatusBadge.forJobStatus(job.status)
                        HStack {
                            VStack(alignment: .leading, spacing: 3) {
                                Text(job.title.isEmpty ? job.type.uppercased() : job.title)
                                    .font(.subheadline.weight(.medium))
                                    .foregroundColor(.primary)
                                    .lineLimit(1)
                                Text("\(job.type.uppercased()) · \(DateFormatters.formatRelative(job.createdAt))")
                                    .font(.caption)
                                    .foregroundColor(.secondary)
                            }
                            Spacer()
                            StatusBadge(text: meta.label, color: meta.color, icon: meta.icon)
                        }
                    }
                }
            }
        }
    }

    private var systemHealthSection: some View {
        Section("后端状态") {
            if let h = store.health {
                LabeledContent("colab-web", value: "v\(h.appVersion ?? "-")")
                LabeledContent("colab-cli", value: h.cliVersion.isEmpty ? "未找到" : "v\(h.cliVersion)")
                LabeledContent("认证模式", value: h.authMode.uppercased())
                LabeledContent("SSH 密钥", value: h.sshReady ? "已就绪" : "待配置")
                LabeledContent("Telegram 通知", value: (h.telegramEnabled ?? false) ? "已启用" : "未开启")
            }
        }
    }
}
