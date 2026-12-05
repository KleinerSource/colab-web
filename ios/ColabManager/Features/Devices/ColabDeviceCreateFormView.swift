import SwiftUI

struct ColabDeviceCreateDraft: Equatable {
    var accountId: String = "default"
    var sessionName: String = "gpu-\(Int.random(in: 100...999))"
    var category: HardwareCategory = .gpu
    var selectedPresetID: String = "T4"
    var highMem: Bool = false
    var autoRetry: Bool = true
    var retryIntervalSec: Int = 15
    var maxRetries: Int = 0

    static let retryIntervalPresets: [Int] = [10, 15, 30, 60]

    var selectedPreset: HardwarePreset {
        HardwarePreset.preset(for: selectedPresetID)
    }

    @MainActor
    mutating func syncDefaultAccount(
        from store: AppStore,
        explicitAccountId: String? = nil,
        onlyReadyAccounts: Bool = false
    ) {
        let ready = store.readyColabAccounts
        let candidates = onlyReadyAccounts ? ready : (ready.isEmpty ? store.enabledAccounts : ready)
        if let explicit = explicitAccountId,
           !explicit.isEmpty,
           candidates.contains(where: { $0.id == explicit }) {
            accountId = explicit
        } else if store.selectedAccountFilter != "all",
                  !store.selectedAccountFilter.hasPrefix("provider:"),
                  candidates.contains(where: { $0.id == store.selectedAccountFilter }) {
            accountId = store.selectedAccountFilter
        } else if candidates.contains(where: { $0.id == store.defaultAccountId }) {
            accountId = store.defaultAccountId
        } else if let first = candidates.first {
            accountId = first.id
        }
        let matched = candidates.first(where: { $0.id == accountId })
        enforceRestrictions(for: matched)
    }

    mutating func enforceRestrictions(for account: AccountSummary?) {
        if HardwareEligibilitySummary.restrictionReason(for: selectedPreset, account: account) != nil {
            let fallback = HardwareEligibilitySummary.preferredAllowedPreset(currentID: selectedPresetID, for: account)
            selectedPresetID = fallback.id
            category = fallback.category
        }
        let nextPreset = HardwarePreset.preset(for: selectedPresetID)
        if highMem && (nextPreset.singleShape || HardwareEligibilitySummary.highMemRestrictionReason(for: nextPreset, account: account) != nil) {
            highMem = false
        }
    }

    func toRequest(accountsEmpty: Bool) -> CreateSessionRequest {
        let trimmed = sessionName.trimmingCharacters(in: .whitespacesAndNewlines)
        return CreateSessionRequest(
            accountId: accountsEmpty ? nil : accountId,
            name: trimmed,
            gpu: selectedPreset.gpu,
            tpu: selectedPreset.tpu,
            highMem: selectedPreset.singleShape ? false : highMem,
            autoRetry: autoRetry,
            retryIntervalSec: max(5, min(300, retryIntervalSec)),
            maxRetries: max(0, min(100, maxRetries))
        )
    }
}

struct ColabDeviceCreateFormSections: View {
    @Binding var draft: ColabDeviceCreateDraft
    let accounts: [AccountSummary]

    private var filteredPresets: [HardwarePreset] {
        HardwarePreset.all.filter { $0.category == draft.category }
    }

    private var selectedAccount: AccountSummary? {
        accounts.first(where: { $0.id == draft.accountId })
    }

    var body: some View {
        if !accounts.isEmpty {
            Section {
                Picker("所属账号", selection: $draft.accountId) {
                    ForEach(accounts) { acc in
                        HStack {
                            Text(acc.name)
                            if let tierMeta = SubscriptionTierDisplay.resolve(tier: acc.subscriptionTier, source: acc.subscriptionTierSource) {
                                Text("· \(tierMeta.shortLabel)")
                                    .foregroundColor(.secondary)
                            }
                            if let bal = acc.balance {
                                Text(String(format: "· %.1f CU", bal))
                                    .foregroundColor(.secondary)
                            }
                        }
                        .tag(acc.id)
                    }
                }
                if let notice = HardwareEligibilitySummary.accountRestrictionNotice(for: selectedAccount) {
                    Label(notice, systemImage: "lock.fill")
                        .font(.caption)
                        .foregroundColor(.orange)
                }
            } header: {
                Text("目标 Google 账号")
            }
        }

        Section("设备标识") {
            TextField("会话名称 (如 gpu-l4)", text: $draft.sessionName)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
        }

        Section {
            Picker("硬件类别", selection: $draft.category) {
                ForEach(HardwareCategory.allCases) { cat in
                    Text(cat.rawValue).tag(cat)
                }
            }
            .pickerStyle(.segmented)
            .onChange(of: draft.category) { newCat in
                if let firstAllowed = HardwarePreset.all.first(where: {
                    $0.category == newCat && HardwareEligibilitySummary.restrictionReason(for: $0, account: selectedAccount) == nil
                }) {
                    draft.selectedPresetID = firstAllowed.id
                    draft.enforceRestrictions(for: selectedAccount)
                }
            }

            ForEach(filteredPresets) { preset in
                let avail = HardwareEligibilitySummary.status(
                    for: preset,
                    eligibleGpus: selectedAccount?.eligibleGpus,
                    ineligibleGpus: selectedAccount?.ineligibleGpus,
                    eligibleTpus: selectedAccount?.eligibleTpus,
                    ineligibleTpus: selectedAccount?.ineligibleTpus
                )
                let restriction = HardwareEligibilitySummary.restrictionReason(for: preset, account: selectedAccount)
                let isRestricted = restriction != nil
                Button {
                    guard !isRestricted else { return }
                    draft.selectedPresetID = preset.id
                    draft.enforceRestrictions(for: selectedAccount)
                    HapticManager.selection()
                } label: {
                    HStack(alignment: .top, spacing: 10) {
                        Image(systemName: isRestricted ? "lock.fill" : (draft.selectedPresetID == preset.id ? "checkmark.circle.fill" : "circle"))
                            .foregroundColor(isRestricted ? .orange : (draft.selectedPresetID == preset.id ? .accentColor : .secondary))
                            .padding(.top, 2)
                        VStack(alignment: .leading, spacing: 4) {
                            HStack(spacing: 6) {
                                Text(preset.label)
                                    .font(.subheadline.weight(.semibold))
                                    .foregroundColor(.primary)
                                Spacer()
                                Text(preset.rateLabel)
                                    .font(.caption.monospacedDigit())
                                    .foregroundColor(.accentColor)
                            }
                            if preset.badge != nil || preset.nvencBadge != nil || isRestricted || avail == .eligible {
                                FlowLayout(horizontalSpacing: 5, verticalSpacing: 4) {
                                    if let badge = preset.badge {
                                        StatusBadge(text: badge, color: .orange, compact: true)
                                    }
                                    if let nvencBadge = preset.nvencBadge {
                                        StatusBadge(text: nvencBadge, color: .red, icon: "exclamationmark.triangle.fill", compact: true)
                                    }
                                    if isRestricted {
                                        StatusBadge(text: "等级受限", color: .orange, icon: "lock.fill", compact: true)
                                    } else if avail == .eligible {
                                        StatusBadge(text: "可用", color: .green, compact: true)
                                    }
                                }
                            }
                            Text(preset.realModel)
                                .font(.caption)
                                .foregroundColor(.secondary)
                            Text(preset.vramOrMem)
                                .font(.caption2)
                                .foregroundColor(.secondary)
                            Text(preset.desc)
                                .font(.caption2)
                                .foregroundColor(.secondary)
                            if let nvencWarning = preset.nvencWarning {
                                Label(nvencWarning, systemImage: "exclamationmark.triangle.fill")
                                    .font(.caption2.weight(.medium))
                                    .foregroundColor(.red)
                            }
                            if let restriction {
                                Text(restriction)
                                    .font(.caption2.weight(.medium))
                                    .foregroundColor(.orange)
                            }
                        }
                    }
                    .padding(.vertical, 4)
                    .opacity(isRestricted ? 0.55 : 1.0)
                }
                .buttonStyle(.plain)
                .disabled(isRestricted)
            }
        } header: {
            Text("硬件规格")
        } footer: {
            Text(HardwarePreset.pricingDisclaimer)
        }

        Section("内存与抢卡策略") {
            let highMemRestriction = HardwareEligibilitySummary.highMemRestrictionReason(
                for: draft.selectedPreset,
                account: selectedAccount
            )
            Toggle("高内存规格 (High-RAM)", isOn: $draft.highMem)
                .disabled(draft.selectedPreset.singleShape || highMemRestriction != nil)
            if draft.selectedPreset.singleShape {
                Text("\(draft.selectedPreset.label) 为固定单规格实例，无需单独开启 High-RAM。")
                    .font(.caption)
                    .foregroundColor(.secondary)
            } else if let highMemRestriction {
                Text(highMemRestriction)
                    .font(.caption)
                    .foregroundColor(.orange)
            }

            Toggle("配额不足时后台自动重试", isOn: $draft.autoRetry)
            if draft.autoRetry {
                VStack(alignment: .leading, spacing: 8) {
                    Stepper("重试间隔：\(draft.retryIntervalSec) 秒", value: $draft.retryIntervalSec, in: 5...300, step: 5)
                    HStack(spacing: 8) {
                        Text("快捷预设:")
                            .font(.caption)
                            .foregroundColor(.secondary)
                        ForEach(ColabDeviceCreateDraft.retryIntervalPresets, id: \.self) { sec in
                            let active = draft.retryIntervalSec == sec
                            Button("\(sec)s") {
                                draft.retryIntervalSec = sec
                            }
                            .font(.caption2.monospacedDigit().weight(active ? .semibold : .regular))
                            .padding(.horizontal, 8)
                            .padding(.vertical, 4)
                            .background(active ? Color.accentColor.opacity(0.18) : Color.secondary.opacity(0.12))
                            .foregroundColor(active ? .accentColor : .primary)
                            .clipShape(Capsule())
                            .buttonStyle(.plain)
                        }
                    }
                }
                Stepper(
                    draft.maxRetries == 0 ? "最大次数：无限重试" : "最大次数：\(draft.maxRetries) 次",
                    value: $draft.maxRetries,
                    in: 0...100
                )
            }
        }
        .onAppear {
            draft.enforceRestrictions(for: selectedAccount)
        }
        .onChange(of: draft.accountId) { _ in
            draft.enforceRestrictions(for: selectedAccount)
        }
        .onChange(of: selectedAccount) { nextAccount in
            draft.enforceRestrictions(for: nextAccount)
        }
    }
}
