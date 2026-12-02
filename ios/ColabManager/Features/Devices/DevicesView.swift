import SwiftUI

struct DevicesView: View {
    @EnvironmentObject private var store: AppStore

    @State private var selectedJob: Job?
    @State private var confirmStopSession: SessionInfo?
    @State private var confirmRestartSession: SessionInfo?
    @State private var confirmStopIdle = false
    @State private var busySession: String?

    private var visibleOrphanSessions: [SessionInfo] {
        store.filteredSessions.filter { $0.isOrphan }
    }

    var body: some View {
        NavigationStack {
            Group {
                if store.filteredActiveSessions.isEmpty && visibleOrphanSessions.isEmpty && store.activeProvisionJobs.isEmpty {
                    VStack(spacing: 0) {
                        if store.accounts.count > 1 {
                            accountFilterBar(horizontalPadding: 16)
                                .padding(.top, 8)
                                .padding(.bottom, 8)
                        }
                        GeometryReader { proxy in
                            ScrollView {
                                EmptyStateView(
                                    icon: "server.rack",
                                    title: "暂无 Colab 设备",
                                    message: "点击右上角 + 创建一台 CPU / GPU / TPU 云端实例，支持自动抢卡重试。",
                                    actionTitle: "新建设备",
                                    action: { store.showCreateDeviceSheet = true }
                                )
                                .frame(maxWidth: .infinity, minHeight: proxy.size.height)
                            }
                            .refreshable {
                                await Task { await store.refreshAll() }.value
                            }
                        }
                    }
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
                    .background(AppTheme.canvasBackground)
                } else {
                    List {
                        if store.accounts.count > 1 {
                            Section {
                                accountFilterBar()
                            }
                            .listRowInsets(EdgeInsets(top: 6, leading: 12, bottom: 6, trailing: 12))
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

                        if !store.filteredActiveSessions.isEmpty {
                            Section("活跃设备 (\(store.filteredActiveSessions.count))") {
                                ForEach(store.filteredActiveSessions) { sess in
                                    NavigationLink {
                                        DeviceDetailView(session: sess)
                                    } label: {
                                        sessionRow(sess)
                                    }
                                    .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                                        Button(role: .destructive) {
                                            confirmStopSession = sess
                                        } label: {
                                            Label("停止", systemImage: "stop.circle")
                                        }
                                        Button {
                                            confirmRestartSession = sess
                                        } label: {
                                            Label("重启内核", systemImage: "arrow.triangle.2.circlepath")
                                        }
                                        .tint(.orange)
                                    }
                                    .contextMenu {
                                        Button {
                                            store.openTerminal(session: sess.apiKey)
                                        } label: {
                                            Label("打开终端", systemImage: "terminal")
                                        }
                                        Button {
                                            store.openJasna(session: sess.apiKey)
                                        } label: {
                                            Label("打开 Jasna LTX", systemImage: "film.stack")
                                        }
                                        Divider()
                                        Button {
                                            confirmRestartSession = sess
                                        } label: {
                                            Label("重启内核", systemImage: "arrow.triangle.2.circlepath")
                                        }
                                        Button(role: .destructive) {
                                            confirmStopSession = sess
                                        } label: {
                                            Label("停止释放设备", systemImage: "trash")
                                        }
                                    }
                                }
                            }
                        }

                        if !visibleOrphanSessions.isEmpty {
                            Section {
                                ForEach(visibleOrphanSessions) { sess in
                                    sessionRow(sess)
                                        .swipeActions(edge: .trailing) {
                                            Button(role: .destructive) {
                                                confirmStopSession = sess
                                            } label: {
                                                Label("停止", systemImage: "trash")
                                            }
                                        }
                                }
                            } header: {
                                Text("孤立会话 (\(visibleOrphanSessions.count))")
                            } footer: {
                                Text("服务端存在但本地会话文件缺失的实例，可左滑停止释放以节省配额。")
                            }
                        }
                    }
                    .listStyle(.insetGrouped)
                    .refreshable {
                        await Task { await store.refreshAll() }.value
                    }
                }
            }
            .navigationTitle("设备")
            .toolbar {
                ToolbarItemGroup(placement: .navigationBarTrailing) {
                    LogBellButton()

                    if !store.sessions.isEmpty {
                        Menu {
                            Button(role: .destructive) {
                                confirmStopIdle = true
                            } label: {
                                Label("释放全部闲置设备", systemImage: "bolt.slash")
                            }
                        } label: {
                            Image(systemName: "ellipsis.circle")
                        }
                    }

                    Button {
                        store.showCreateDeviceSheet = true
                    } label: {
                        Image(systemName: "plus.circle.fill")
                    }
                }
            }
            .sheet(item: $selectedJob) { job in
                JobLogSheet(jobId: job.id)
                    .environmentObject(store)
            }
            .confirmationDialog(
                "确认停止并释放设备？",
                isPresented: Binding(
                    get: { confirmStopSession != nil },
                    set: { if !$0 { confirmStopSession = nil } }
                ),
                titleVisibility: .visible
            ) {
                if let sess = confirmStopSession {
                    Button("停止并释放 \(sess.name)", role: .destructive) {
                        Task { await stopSession(sess.apiKey, displayName: sess.name) }
                    }
                }
                Button("取消", role: .cancel) {}
            } message: {
                Text("停止后当前 VM 内存与未保存的 /content 数据将会丢失。")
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
    }

    private func accountFilterBar(horizontalPadding: CGFloat = 0) -> some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                Button {
                    store.selectedAccountFilter = "all"
                } label: {
                    Text("全部 (\(store.sessions.count))")
                        .font(.caption.weight(.semibold))
                        .padding(.horizontal, 10)
                        .padding(.vertical, 5)
                        .foregroundColor(store.selectedAccountFilter == "all" ? .white : .primary)
                        .background(store.selectedAccountFilter == "all" ? Color.accentColor : Color.secondary.opacity(0.14))
                        .clipShape(Capsule())
                }
                .buttonStyle(.plain)

                ForEach(store.enabledAccounts) { acc in
                    let selected = store.selectedAccountFilter == acc.id
                    let cnt = store.sessionCount(forAccount: acc.id)
                    Button {
                        store.selectedAccountFilter = selected ? "all" : acc.id
                    } label: {
                        HStack(spacing: 5) {
                            Circle()
                                .fill(AccountColorPalette.color(for: acc.color))
                                .frame(width: 7, height: 7)
                            Text("\(acc.name) (\(cnt))")
                                .font(.caption.weight(.semibold))
                                .lineLimit(1)
                        }
                        .padding(.horizontal, 10)
                        .padding(.vertical, 5)
                        .foregroundColor(selected ? .white : .primary)
                        .background(selected ? AccountColorPalette.color(for: acc.color) : Color.secondary.opacity(0.14))
                        .clipShape(Capsule())
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.horizontal, horizontalPadding)
        }
    }

    private func sessionRow(_ sess: SessionInfo) -> some View {
        HStack(spacing: 12) {
            IconBadgeTile(
                icon: sess.isOrphan ? "questionmark.diamond" : "cpu.fill",
                color: sess.isOrphan ? .orange : .accentColor,
                size: 40,
                cornerRadius: 11
            )

            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 6) {
                    Text(sess.name)
                        .font(.subheadline.weight(.semibold))
                        .lineLimit(1)
                    if let acctName = sess.accountName, !acctName.isEmpty {
                        AccountBadgeView(name: acctName, colorKey: sess.accountColor, compact: true)
                    }
                    if !sess.accelerator.isEmpty {
                        StatusBadge(text: sess.accelerator, color: .orange, compact: true)
                    }
                    if sess.isOrphan {
                        StatusBadge(text: "孤立", color: .orange, compact: true)
                    }
                }
                Text("\(sess.hardware) · \(sess.shape.isEmpty ? "standard" : sess.shape)")
                    .font(.caption)
                    .foregroundColor(.secondary)
                    .lineLimit(1)
                if let last = sess.lastExecution {
                    Text("最近执行：\(last.file) · \(DateFormatters.formatRelative(last.time))")
                        .font(.caption2)
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                }
            }

            Spacer(minLength: 6)

            if busySession == sess.apiKey {
                ProgressView()
            } else {
                StatusBadge(
                    text: sess.status.isEmpty ? "ready" : sess.status,
                    color: sess.isOrphan ? .orange : .green,
                    compact: true,
                    dot: true
                )
            }
        }
        .padding(.vertical, 3)
    }

    private func stopSession(_ apiKey: String, displayName: String) async {
        busySession = apiKey
        defer { busySession = nil }
        do {
            try await store.api.stopSession(apiKey)
            store.showToast(.success, title: "已停止设备", detail: displayName)
            await store.refreshAll()
        } catch {
            store.showToast(.error, title: "停止失败", detail: error.localizedDescription)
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
            let scope = store.selectedAccountFilter != "all" ? store.selectedAccountFilter : nil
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
