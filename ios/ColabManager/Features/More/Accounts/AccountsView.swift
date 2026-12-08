import SwiftUI
import UIKit

struct AccountsView: View {
    private enum ActiveSheet: Identifiable {
        case add
        case reauth(AccountSummary)
        case edit(AccountSummary)
        case errorDetail(AccountSummary)

        var id: String {
            switch self {
            case .add:
                return "add"
            case .reauth(let acc):
                return "reauth:\(acc.id)"
            case .edit(let acc):
                return "edit:\(acc.id)"
            case .errorDetail(let acc):
                return "error:\(acc.id)"
            }
        }
    }

    @EnvironmentObject private var store: AppStore

    @State private var activeSheet: ActiveSheet?
    @State private var pendingSheetTask: Task<Void, Never>?
    @State private var busyAccountId: String?
    @State private var deleteCandidate: AccountSummary?

    private func openSheetImmediately(_ sheet: ActiveSheet) {
        pendingSheetTask?.cancel()
        pendingSheetTask = nil
        activeSheet = sheet
    }

    private func presentAfterMenuDismiss(_ action: @escaping @MainActor () -> Void) {
        pendingSheetTask?.cancel()
        pendingSheetTask = Task { @MainActor in
            // Wait for UIKit's UIContextMenuInteraction dismissal animation (~0.25-0.3s)
            // so .sheet/.confirmationDialog presentation is not suppressed or deferred.
            try? await Task.sleep(nanoseconds: 300_000_000)
            guard !Task.isCancelled else { return }
            pendingSheetTask = nil
            action()
        }
    }

    private func presentSheet(_ sheet: ActiveSheet) {
        presentAfterMenuDismiss {
            activeSheet = sheet
        }
    }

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
                            openSheetImmediately(.add)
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
                                title: HardwarePreset.createColabDeviceLabel,
                                icon: HardwarePreset.createColabDeviceIcon,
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
                    Text("Colab 账号用于创建并绑定云端算力节点；点击「创建 Colab 设备」可直接进入创建流程。")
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
                        Label(HardwarePreset.createColabDeviceLabel, systemImage: HardwarePreset.createColabDeviceIcon)
                    }
                }
                Button {
                    openSheetImmediately(.add)
                } label: {
                    Label("添加账号", systemImage: "plus")
                }
            }
        }
        .onDisappear {
            pendingSheetTask?.cancel()
            pendingSheetTask = nil
        }
        .reliableRefreshable {
            await store.refreshAll()
        }
        .sheet(item: $activeSheet) { sheet in
            switch sheet {
            case .add:
                AddAccountSheet(reauthAccount: nil)
                    .environmentObject(store)
            case .reauth(let acc):
                AddAccountSheet(reauthAccount: acc)
                    .environmentObject(store)
            case .edit(let acc):
                EditAccountSheet(account: acc)
                    .environmentObject(store)
            case .errorDetail(let acc):
                let liveAcc = store.accounts.first(where: { $0.id == acc.id }) ?? acc
                let liveErr = (liveAcc.lastError ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                NavigationStack {
                    VStack(alignment: .leading, spacing: 14) {
                        VStack(alignment: .leading, spacing: 4) {
                            HStack(spacing: 8) {
                                Circle()
                                    .fill(AccountColorPalette.color(for: liveAcc.color))
                                    .frame(width: 10, height: 10)
                                Text(liveAcc.name)
                                    .font(.headline)
                            }
                            if let email = liveAcc.email, !email.isEmpty {
                                Text(email)
                                    .font(.caption)
                                    .foregroundColor(.secondary)
                            }
                        }

                        if liveErr.isEmpty {
                            Label("当前账号未记录诊断错误。", systemImage: "checkmark.circle.fill")
                                .font(.subheadline)
                                .foregroundColor(.green)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .padding()
                                .background(Color.green.opacity(0.08))
                                .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                        } else {
                            ScrollView {
                                Text(liveErr)
                                    .font(.caption.monospaced())
                                    .foregroundColor(.red)
                                    .textSelection(.enabled)
                                    .frame(maxWidth: .infinity, alignment: .leading)
                            }
                            .padding(12)
                            .background(Color.red.opacity(0.08))
                            .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                            .overlay(
                                RoundedRectangle(cornerRadius: 12, style: .continuous)
                                    .strokeBorder(Color.red.opacity(0.28), lineWidth: 0.75)
                            )
                        }

                        HStack(spacing: 10) {
                            if !liveErr.isEmpty {
                                ActionPillButton(
                                    title: "复制错误信息",
                                    icon: "doc.on.doc",
                                    tint: .secondary,
                                    variant: .neutral,
                                    size: .compact
                                ) {
                                    UIPasteboard.general.string = liveErr
                                    store.showToast(.success, title: "已复制错误信息")
                                }
                            }

                            ActionPillButton(
                                title: busyAccountId == liveAcc.id ? "刷新中..." : "重新刷新诊断",
                                icon: "arrow.clockwise",
                                tint: .orange,
                                variant: .tinted,
                                size: .compact,
                                isLoading: busyAccountId == liveAcc.id
                            ) {
                                Task { await refreshAccount(liveAcc) }
                            }
                            .disabled(busyAccountId == liveAcc.id)

                            Spacer()
                        }
                    }
                    .padding(16)
                    .navigationTitle("账号诊断错误详情")
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar {
                        ToolbarItem(placement: .cancellationAction) {
                            Button("关闭") { activeSheet = nil }
                        }
                    }
                }
                .presentationDetents([.medium, .large])
            }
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

        HStack(alignment: .top, spacing: 10) {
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
                            SubscriptionTierBadgeView(tier: acc.subscriptionTier, source: acc.subscriptionTierSource, compact: true)
                            if acc.isDefault {
                                StatusBadge(text: "默认", color: .orange, compact: true)
                            }
                            if !acc.enabled {
                                StatusBadge(text: "已停用", color: .gray, compact: true)
                            } else {
                                let hasErr = acc.lastError?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty == false
                                if acc.healthy == true {
                                    StatusBadge(text: "凭据正常", color: .green, compact: true)
                                }
                                if hasErr {
                                    Button {
                                        openSheetImmediately(.errorDetail(acc))
                                    } label: {
                                        StatusBadge(
                                            text: (acc.healthy == false || !acc.credentialsSet) ? "需检查 · 详情" : "最近异常",
                                            color: .red,
                                            icon: "exclamationmark.triangle.fill",
                                            compact: true
                                        )
                                    }
                                    .buttonStyle(.borderless)
                                } else if acc.healthy == false || !acc.credentialsSet {
                                    StatusBadge(text: "需授权", color: .red, compact: true)
                                }
                            }
                        }

                        Text(acc.email?.isEmpty == false ? acc.email! : acc.authTypeLabel)
                            .font(.caption)
                            .foregroundColor(.secondary)
                            .lineLimit(1)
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
                }
                .font(.caption)

                let activePolicies = acc.colabDispatchMinRemainingMinutes
                    .filter { $0.value > 0 }
                    .sorted { $0.key < $1.key }
                if !activePolicies.isEmpty {
                    let summary = activePolicies.map { item -> String in
                        let autoRel = acc.colabAutoReleaseIdleDevices[item.key] == true
                        return "\(item.key)<\(SessionRuntimeStats.formatMinutesShort(item.value))\(autoRel ? "释放" : "停发")"
                    }.joined(separator: " · ")
                    Label(summary, systemImage: "shield.lefthalf.filled")
                        .font(.caption2.monospaced())
                        .foregroundColor(.orange)
                        .lineLimit(2)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
            .onTapGesture {
                openSheetImmediately(.edit(acc))
            }

            if isBusy {
                ProgressView()
                    .padding(.top, 2)
            } else {
                Menu {
                    if acc.isReadyForColab {
                        Button {
                            store.openCreateColabDevice(accountId: acc.id)
                        } label: {
                            Label(HardwarePreset.createColabDeviceLabel, systemImage: HardwarePreset.createColabDeviceIcon)
                        }
                    }

                    Button {
                        store.selectedAccountFilter = acc.id
                        store.navigateTo(.devices)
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
                            presentSheet(.reauth(acc))
                        } label: {
                            Label("OAuth 重新授权", systemImage: "key.fill")
                        }
                    }

                    Button {
                        presentSheet(.edit(acc))
                    } label: {
                        Label("编辑配置（策略 / 代理 / 颜色）", systemImage: "slider.horizontal.3")
                    }

                    if let err = acc.lastError, !err.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        Button {
                            presentSheet(.errorDetail(acc))
                        } label: {
                            Label("查看诊断错误", systemImage: "exclamationmark.triangle")
                        }
                    }

                    if acc.id != "default" {
                        Divider()
                        Button(role: .destructive) {
                            presentAfterMenuDismiss {
                                deleteCandidate = acc
                            }
                        } label: {
                            Label("删除账号", systemImage: "trash")
                        }
                    }
                } label: {
                    Image(systemName: "ellipsis.circle")
                        .font(.title3)
                        .foregroundColor(.secondary)
                        .frame(width: 32, height: 32, alignment: .center)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.borderless)
            }
        }
        .padding(.vertical, 4)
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
