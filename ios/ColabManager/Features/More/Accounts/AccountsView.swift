import SwiftUI

struct AccountsView: View {
    @EnvironmentObject private var store: AppStore

    @State private var showAddSheet = false
    @State private var reauthTarget: AccountSummary?
    @State private var editTarget: AccountSummary?
    @State private var busyAccountId: String?
    @State private var deleteCandidate: AccountSummary?

    var body: some View {
        List {
            if store.accounts.isEmpty {
                Section {
                    VStack(spacing: 12) {
                        Image(systemName: "person.2.slash")
                            .font(.largeTitle)
                            .foregroundColor(.secondary)
                        Text("暂无 Google Colab 账号")
                            .font(.subheadline.weight(.medium))
                        Text("Google Colab 需先添加并授权 Google 账号，随后才能创建 Colab 实例成为算力节点。")
                            .font(.caption)
                            .foregroundColor(.secondary)
                            .multilineTextAlignment(.center)
                        ActionPillButton(
                            title: "添加账号",
                            icon: "plus",
                            tint: .accentColor,
                            variant: .primary,
                            size: .compact
                        ) {
                            reauthTarget = nil
                            showAddSheet = true
                        }
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 24)
                }
            } else {
                if !store.readyColabAccounts.isEmpty && store.colabSessionsCount == 0 {
                    Section {
                        VStack(alignment: .leading, spacing: 8) {
                            HStack(spacing: 6) {
                                StatusBadge(text: "第 2/2 步", color: .orange, compact: true)
                                Text("账号已就绪，请创建 Colab 设备")
                                    .font(.subheadline.weight(.semibold))
                            }
                            Text("已有 \(store.readyColabAccounts.count) 个可用账号，创建 Colab 实例后即可成为算力节点。")
                                .font(.caption)
                                .foregroundColor(.secondary)
                            ActionPillButton(
                                title: "创建 Colab 设备",
                                icon: "plus.circle.fill",
                                tint: .accentColor,
                                variant: .primary,
                                size: .compact
                            ) {
                                store.openCreateColabDevice()
                            }
                        }
                        .padding(.vertical, 4)
                    }
                }

                Section {
                    ForEach(store.accounts) { acc in
                        accountRow(acc)
                    }
                } header: {
                    Text("已配置账号 (\(store.enabledAccounts.count) 启用 / 共 \(store.accounts.count))")
                } footer: {
                    Text("Colab 账号用于创建并绑定云端算力节点；点击“为此账号创建设备”可直接进入创建流程。")
                }
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle("Colab 账号管理")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItemGroup(placement: .primaryAction) {
                if !store.readyColabAccounts.isEmpty {
                    Button {
                        store.openCreateColabDevice()
                    } label: {
                        Label("创建设备", systemImage: "cpu")
                    }
                }
                Button {
                    reauthTarget = nil
                    showAddSheet = true
                } label: {
                    Label("添加账号", systemImage: "plus")
                }
            }
        }
        .reliableRefreshable {
            await store.refreshAll()
        }
        .sheet(isPresented: $showAddSheet) {
            AddAccountSheet(reauthAccount: nil)
                .environmentObject(store)
        }
        .sheet(item: $reauthTarget) { acc in
            AddAccountSheet(reauthAccount: acc)
                .environmentObject(store)
        }
        .sheet(item: $editTarget) { acc in
            EditAccountSheet(account: acc)
                .environmentObject(store)
        }
        .confirmationDialog(
            "删除账号",
            isPresented: Binding(
                get: { deleteCandidate != nil },
                set: { if !$0 { deleteCandidate = nil } }
            ),
            presenting: deleteCandidate
        ) { acc in
            Button("确认删除 \(acc.name)", role: .destructive) {
                Task { await deleteAccount(acc) }
            }
            Button("取消", role: .cancel) {}
        } message: { acc in
            Text("将移除账号“\(acc.name)”及服务端保存的凭据文件，该操作不可撤销。")
        }
    }

    @ViewBuilder
    private func accountRow(_ acc: AccountSummary) -> some View {
        let isBusy = busyAccountId == acc.id
        let liveSessions = store.sessionCount(forAccount: acc.id)
        let displayDevices = max(liveSessions, acc.sessionCount)

        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .top, spacing: 10) {
                Circle()
                    .fill(AccountColorPalette.color(for: acc.color))
                    .frame(width: 11, height: 11)
                    .padding(.top, 5)

                VStack(alignment: .leading, spacing: 4) {
                    HStack(spacing: 6) {
                        Text(acc.name)
                            .font(.subheadline.weight(.semibold))
                        if acc.isDefault {
                            StatusBadge(text: "默认", color: .orange, compact: true)
                        }
                        if !acc.enabled {
                            StatusBadge(text: "已停用", color: .gray, compact: true)
                        } else if acc.healthy == true {
                            StatusBadge(text: "凭据正常", color: .green, compact: true)
                        } else if acc.healthy == false || !acc.credentialsSet {
                            StatusBadge(text: "需授权", color: .red, compact: true)
                        }
                    }

                    Text(acc.email?.isEmpty == false ? acc.email! : acc.authTypeLabel)
                        .font(.caption)
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                }

                Spacer(minLength: 4)

                if isBusy {
                    ProgressView()
                } else {
                    Menu {
                        if acc.isReadyForColab {
                            Button {
                                store.openCreateColabDevice(accountId: acc.id)
                            } label: {
                                Label("为此账号创建设备", systemImage: "plus.circle")
                            }
                        }

                        Button {
                            store.selectedAccountFilter = acc.id
                            store.selectedTab = .devices
                        } label: {
                            Label("只看此账号设备", systemImage: "server.rack")
                        }

                        Button {
                            Task { await refreshAccount(acc) }
                        } label: {
                            Label("立即检测配额与状态", systemImage: "arrow.clockwise")
                        }

                        if !acc.isDefault && acc.enabled {
                            Button {
                                Task { await setDefault(acc) }
                            } label: {
                                Label("设为默认账号", systemImage: "star")
                            }
                        }

                        if acc.authType != "system_default" {
                            Button {
                                reauthTarget = acc
                            } label: {
                                Label("OAuth 重新授权", systemImage: "key.fill")
                            }
                        }

                        Button {
                            editTarget = acc
                        } label: {
                            Label("编辑配置（代理 / Drive / 颜色）", systemImage: "slider.horizontal.3")
                        }

                        if acc.id != "default" {
                            Divider()
                            Button(role: .destructive) {
                                deleteCandidate = acc
                            } label: {
                                Label("删除账号", systemImage: "trash")
                            }
                        }
                    } label: {
                        Image(systemName: "ellipsis.circle")
                            .font(.title3)
                            .foregroundColor(.secondary)
                    }
                }
            }

            HStack(spacing: 12) {
                Label {
                    Text(acc.balance.map { String(format: "%.1f CU", $0) } ?? "-- CU")
                        .font(.caption.monospacedDigit())
                        .foregroundColor(acc.lowBalanceAlert ? .red : .primary)
                } icon: {
                    Image(systemName: "bolt.fill")
                        .foregroundColor(acc.lowBalanceAlert ? .red : .orange)
                }

                Label("\(displayDevices) 台设备", systemImage: "server.rack")
                    .font(.caption.monospacedDigit())
                    .foregroundColor(.secondary)

                if acc.httpsProxy?.isEmpty == false || acc.httpProxy?.isEmpty == false {
                    Label("独立代理", systemImage: "network")
                        .font(.caption2)
                        .foregroundColor(.blue)
                }

                if acc.jasnaOverride != nil {
                    Label("Drive 覆盖", systemImage: "externaldrive.fill")
                        .font(.caption2)
                        .foregroundColor(.purple)
                }
            }
            .font(.caption)

            if let err = acc.lastError, !err.isEmpty {
                Text(err)
                    .font(.caption2)
                    .foregroundColor(.red)
                    .lineLimit(2)
            }
        }
        .padding(.vertical, 4)
        .contentShape(Rectangle())
        .onTapGesture {
            editTarget = acc
        }
    }

    private func refreshAccount(_ acc: AccountSummary) async {
        busyAccountId = acc.id
        defer { busyAccountId = nil }
        do {
            _ = try await store.api.refreshAccount(id: acc.id)
            await store.refreshAll()
            store.showToast(.success, title: "账号状态已刷新", detail: acc.name)
        } catch {
            store.showToast(.error, title: "刷新失败", detail: error.localizedDescription)
        }
    }

    private func setDefault(_ acc: AccountSummary) async {
        busyAccountId = acc.id
        defer { busyAccountId = nil }
        do {
            _ = try await store.api.setDefaultAccount(id: acc.id)
            await store.refreshAccountsOnly()
            store.showToast(.success, title: "已设为默认账号", detail: acc.name)
        } catch {
            store.showToast(.error, title: "设置默认失败", detail: error.localizedDescription)
        }
    }

    private func deleteAccount(_ acc: AccountSummary) async {
        busyAccountId = acc.id
        defer { busyAccountId = nil }
        do {
            _ = try await store.api.deleteAccount(id: acc.id)
            await store.refreshAll()
            store.showToast(.success, title: "已删除账号", detail: acc.name)
        } catch {
            store.showToast(.error, title: "删除失败", detail: error.localizedDescription)
        }
    }
}
