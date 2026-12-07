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

    private static let presetDefaultsKey = "colab.create.hardwarePresetID"
    private static let retryIntervalDefaultsKey = "colab.create.retryIntervalSec"
    private static let maxRetriesDefaultsKey = "colab.create.maxRetries"

    init(useRemembered: Bool = true) {
        guard useRemembered else { return }
        let defaults = UserDefaults.standard
        if let savedID = defaults.string(forKey: Self.presetDefaultsKey),
           let matched = HardwarePreset.all.first(where: { $0.id == savedID }) {
            selectedPresetID = matched.id
            category = matched.category
        }
        if defaults.object(forKey: Self.retryIntervalDefaultsKey) != nil {
            let raw = defaults.integer(forKey: Self.retryIntervalDefaultsKey)
            retryIntervalSec = max(5, min(300, raw))
        }
        if defaults.object(forKey: Self.maxRetriesDefaultsKey) != nil {
            let raw = defaults.integer(forKey: Self.maxRetriesDefaultsKey)
            maxRetries = max(0, min(100, raw))
        }
    }

    static func saveRememberedPresetID(_ presetID: String) {
        guard HardwarePreset.all.contains(where: { $0.id == presetID }) else { return }
        UserDefaults.standard.set(presetID, forKey: presetDefaultsKey)
    }

    static func saveRememberedRetryInterval(_ sec: Int) {
        UserDefaults.standard.set(max(5, min(300, sec)), forKey: retryIntervalDefaultsKey)
    }

    static func saveRememberedMaxRetries(_ count: Int) {
        UserDefaults.standard.set(max(0, min(100, count)), forKey: maxRetriesDefaultsKey)
    }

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
    @Environment(\.colorScheme) private var colorScheme
    @Binding var draft: ColabDeviceCreateDraft
    let accounts: [AccountSummary]

    @State private var showHardwarePicker = false

    private var selectedAccount: AccountSummary? {
        accounts.first(where: { $0.id == draft.accountId })
    }

    private var selectedEstHoursText: String? {
        formatRuntimeHours(selectedAccount?.balance, avgCU: draft.selectedPreset.avgCU)
    }

    private func formatRuntimeHours(_ balance: Double?, avgCU: Double) -> String? {
        guard let balance, avgCU > 0 else { return nil }
        let hours = max(0, balance / avgCU)
        return hours >= 100 ? String(format: "%.0f 小时", hours) : String(format: "%.1f 小时", hours)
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

        Section("硬件规格") {
            let selectedPreset = draft.selectedPreset
            let currentRestriction = HardwareEligibilitySummary.restrictionReason(
                for: selectedPreset,
                account: selectedAccount
            )

            Button {
                showHardwarePicker = true
            } label: {
                HStack(spacing: 12) {
                    HardwareCategoryIconView(category: selectedPreset.category, size: 36, cornerRadius: 10)

                    VStack(alignment: .leading, spacing: 4) {
                        HStack(spacing: 6) {
                            Text(selectedPreset.label)
                                .font(.caption.monospaced().weight(.bold))
                                .padding(.horizontal, 6)
                                .padding(.vertical, 2)
                                .background(Color.secondary.opacity(0.16))
                                .foregroundColor(.primary)
                                .clipShape(RoundedRectangle(cornerRadius: 5, style: .continuous))
                                .fixedSize(horizontal: true, vertical: false)

                            Spacer(minLength: 4)

                            if let bal = selectedAccount?.balance, let hrs = selectedEstHoursText {
                                Text(String(format: "余额 %.1f CU ≈ %@", bal, hrs))
                                    .font(.caption2.monospacedDigit().weight(.medium))
                                    .foregroundColor(AppTheme.readableTint(.green, for: colorScheme))
                                    .lineLimit(1)
                                    .minimumScaleFactor(0.85)
                            }
                        }

                        HStack(spacing: 6) {
                            Text(selectedPreset.realModel)
                                .font(.subheadline.weight(.semibold))
                                .foregroundColor(.primary)
                                .lineLimit(1)

                            if let badge = selectedPreset.badge {
                                StatusBadge(text: badge, color: .orange, compact: true)
                            }
                        }

                        Text(selectedPreset.vramOrMem)
                            .font(.caption2.monospacedDigit())
                            .foregroundColor(.secondary)
                            .lineLimit(1)

                        HStack(spacing: 4) {
                            Image(systemName: "bolt.circle.fill")
                                .font(.caption)
                            Text("\(selectedPreset.rateLabel) (\(selectedPreset.priceHint))")
                                .font(.caption.monospacedDigit().weight(.semibold))
                                .lineLimit(1)
                                .minimumScaleFactor(0.85)
                        }
                        .foregroundColor(AppTheme.readableTint(.orange, for: colorScheme))
                    }

                    Image(systemName: "chevron.up.chevron.down")
                        .font(.caption.weight(.semibold))
                        .foregroundColor(.secondary)
                }
                .padding(.vertical, 4)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)

            if let nvencWarning = selectedPreset.nvencWarning {
                Label(nvencWarning, systemImage: "exclamationmark.triangle.fill")
                    .font(.caption2.weight(.medium))
                    .foregroundColor(AppTheme.readableTint(.red, for: colorScheme))
            }

            if let currentRestriction {
                Label(currentRestriction, systemImage: "lock.fill")
                    .font(.caption2.weight(.medium))
                    .foregroundColor(AppTheme.readableTint(.orange, for: colorScheme))
            }
        }
        .sheet(isPresented: $showHardwarePicker) {
            HardwarePresetPickerSheet(
                draft: $draft,
                selectedAccount: selectedAccount,
                formatRuntimeHours: formatRuntimeHours
            )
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
        .onChange(of: draft.retryIntervalSec) { nextSec in
            ColabDeviceCreateDraft.saveRememberedRetryInterval(nextSec)
        }
        .onChange(of: draft.maxRetries) { nextMax in
            ColabDeviceCreateDraft.saveRememberedMaxRetries(nextMax)
        }
    }
}

// MARK: - Supporting Hardware Selector Views

private enum HardwareFilterCategory: String, CaseIterable, Identifiable {
    case all = "全部规格"
    case gpu = "GPU"
    case tpu = "TPU"
    case cpu = "CPU"

    var id: String { rawValue }

    func matches(_ preset: HardwarePreset) -> Bool {
        switch self {
        case .all: return true
        case .gpu: return preset.category == .gpu
        case .tpu: return preset.category == .tpu
        case .cpu: return preset.category == .cpu
        }
    }
}

private struct HardwareCategoryIconView: View {
    @Environment(\.colorScheme) private var colorScheme
    let category: HardwareCategory
    var size: CGFloat = 34
    var cornerRadius: CGFloat = 9

    private var iconName: String {
        switch category {
        case .gpu: return "flame.fill"
        case .tpu: return "sparkles"
        case .cpu: return "cpu"
        }
    }

    private var baseTint: Color {
        switch category {
        case .gpu: return .green
        case .tpu: return .purple
        case .cpu: return .blue
        }
    }

    var body: some View {
        let fg = AppTheme.readableTint(baseTint, for: colorScheme)
        Image(systemName: iconName)
            .font(.system(size: size * 0.44, weight: .semibold))
            .foregroundColor(fg)
            .frame(width: size, height: size)
            .background(baseTint.opacity(colorScheme == .dark ? 0.16 : 0.14))
            .clipShape(RoundedRectangle(cornerRadius: cornerRadius, style: .continuous))
    }
}

private struct HardwarePresetPickerSheet: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(\.colorScheme) private var colorScheme

    @Binding var draft: ColabDeviceCreateDraft
    let selectedAccount: AccountSummary?
    let formatRuntimeHours: (Double?, Double) -> String?

    @State private var filter: HardwareFilterCategory = .all
    @State private var detailPreset: HardwarePreset? = nil

    private var filteredPresets: [HardwarePreset] {
        HardwarePreset.all.filter { filter.matches($0) }
    }

    private var tierMeta: SubscriptionTierDisplay? {
        SubscriptionTierDisplay.resolve(
            tier: selectedAccount?.subscriptionTier,
            source: selectedAccount?.subscriptionTierSource
        )
    }

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                VStack(alignment: .leading, spacing: 8) {
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 8) {
                            ForEach(HardwareFilterCategory.allCases) { cat in
                                let active = filter == cat
                                Button {
                                    filter = cat
                                } label: {
                                    Text(cat.rawValue)
                                        .font(.caption.weight(.medium))
                                        .padding(.horizontal, 10)
                                        .padding(.vertical, 6)
                                        .background(
                                            active
                                                ? Color.orange.opacity(colorScheme == .dark ? 0.18 : 0.14)
                                                : AppTheme.insetBackground
                                        )
                                        .foregroundColor(
                                            active
                                                ? AppTheme.readableTint(.orange, for: colorScheme)
                                                : .secondary
                                        )
                                        .overlay(
                                            RoundedRectangle(cornerRadius: 8, style: .continuous)
                                                .strokeBorder(
                                                    active ? Color.orange : AppTheme.hairlineBorder(for: colorScheme),
                                                    lineWidth: active ? 1.0 : 0.75
                                                )
                                        )
                                        .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                                }
                                .buttonStyle(.plain)
                            }
                        }
                    }

                    HStack(spacing: 8) {
                        Text(tierMeta.map { "当前等级：\($0.label)" } ?? "可用性取决于当前账号 Colab 订阅等级")
                            .font(.caption2)
                            .foregroundColor(.secondary)
                            .lineLimit(1)

                        Spacer(minLength: 4)

                        if let bal = selectedAccount?.balance {
                            Text(String(format: "当前余额：%.2f CU", bal))
                                .font(.caption2.monospacedDigit().weight(.medium))
                                .foregroundColor(AppTheme.readableTint(.green, for: colorScheme))
                                .lineLimit(1)
                        }
                    }
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 10)
                .background(AppTheme.cardBackground)

                Divider()

                ScrollView {
                    LazyVStack(spacing: 10) {
                        ForEach(filteredPresets) { preset in
                            let avail = HardwareEligibilitySummary.status(
                                for: preset,
                                eligibleGpus: selectedAccount?.eligibleGpus,
                                ineligibleGpus: selectedAccount?.ineligibleGpus,
                                eligibleTpus: selectedAccount?.eligibleTpus,
                                ineligibleTpus: selectedAccount?.ineligibleTpus
                            )
                            let restriction = HardwareEligibilitySummary.restrictionReason(
                                for: preset,
                                account: selectedAccount
                            )
                            HardwarePresetOptionCard(
                                preset: preset,
                                isSelected: draft.selectedPresetID == preset.id,
                                availability: avail,
                                restrictionReason: restriction,
                                runtimeHoursText: formatRuntimeHours(selectedAccount?.balance, preset.avgCU),
                                onSelect: {
                                    ColabDeviceCreateDraft.saveRememberedPresetID(preset.id)
                                    draft.selectedPresetID = preset.id
                                    draft.category = preset.category
                                    draft.enforceRestrictions(for: selectedAccount)
                                    HapticManager.selection()
                                    dismiss()
                                },
                                onShowDetail: {
                                    detailPreset = preset
                                }
                            )
                        }
                    }
                    .padding(16)
                }
            }
            .background(AppTheme.canvasBackground)
            .navigationTitle("选择硬件规格")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("完成") { dismiss() }
                }
            }
            .sheet(item: $detailPreset) { preset in
                HardwarePresetDetailSheet(
                    preset: preset,
                    balance: selectedAccount?.balance,
                    runtimeHoursText: formatRuntimeHours(selectedAccount?.balance, preset.avgCU),
                    restrictionReason: HardwareEligibilitySummary.restrictionReason(
                        for: preset,
                        account: selectedAccount
                    )
                )
                .presentationDetents([.height(340), .medium])
                .presentationDragIndicator(.visible)
            }
        }
    }
}

private struct HardwarePresetOptionCard: View {
    @Environment(\.colorScheme) private var colorScheme

    let preset: HardwarePreset
    let isSelected: Bool
    let availability: HardwareEligibilitySummary.PresetStatus
    let restrictionReason: String?
    let runtimeHoursText: String?
    let onSelect: () -> Void
    let onShowDetail: () -> Void

    private var isRestricted: Bool {
        restrictionReason != nil
    }

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: 14, style: .continuous)
        let activeBorder = isSelected && !isRestricted

        HStack(alignment: .top, spacing: 11) {
            HardwareCategoryIconView(category: preset.category, size: 34, cornerRadius: 9)
                .padding(.top, 1)
                .opacity(isRestricted ? 0.55 : 1.0)

            VStack(alignment: .leading, spacing: 5) {
                HStack(spacing: 6) {
                    Text(preset.label)
                        .font(.caption.monospaced().weight(.bold))
                        .padding(.horizontal, 6)
                        .padding(.vertical, 2)
                        .background(Color.secondary.opacity(0.16))
                        .foregroundColor(.primary)
                        .clipShape(RoundedRectangle(cornerRadius: 5, style: .continuous))
                        .fixedSize(horizontal: true, vertical: false)
                        .opacity(isRestricted ? 0.55 : 1.0)

                    Spacer(minLength: 4)

                    HStack(spacing: 6) {
                        Text(preset.rateLabel)
                            .font(.caption.monospacedDigit().weight(.semibold))
                            .foregroundColor(AppTheme.readableTint(.orange, for: colorScheme))
                            .lineLimit(1)
                            .minimumScaleFactor(0.85)
                            .opacity(isRestricted ? 0.55 : 1.0)

                        if let runtimeHoursText {
                            Text("≈ \(runtimeHoursText)")
                                .font(.caption.monospacedDigit())
                                .foregroundColor(AppTheme.readableTint(.green, for: colorScheme))
                                .lineLimit(1)
                                .minimumScaleFactor(0.85)
                                .opacity(isRestricted ? 0.55 : 1.0)
                        }

                        Button(action: onShowDetail) {
                            Image(systemName: "info.circle")
                                .font(.system(size: 15, weight: .medium))
                                .foregroundColor(.secondary)
                                .frame(width: 26, height: 26)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("查看 \(preset.label) 详细估价与说明")
                    }
                }

                if preset.badge != nil || preset.nvencBadge != nil || isRestricted || availability == .eligible {
                    FlowLayout(horizontalSpacing: 5, verticalSpacing: 4) {
                        if let badge = preset.badge {
                            StatusBadge(text: badge, color: .orange, compact: true)
                        }
                        if let nvencBadge = preset.nvencBadge {
                            StatusBadge(text: nvencBadge, color: .red, icon: "exclamationmark.triangle.fill", compact: true)
                        }
                        if isRestricted {
                            StatusBadge(text: "等级受限", color: .orange, icon: "lock.fill", compact: true)
                        } else if availability == .eligible {
                            StatusBadge(text: "账号可用", color: .green, compact: true)
                        }
                    }
                    .opacity(isRestricted ? 0.55 : 1.0)
                }

                Text(preset.realModel)
                    .font(.subheadline.weight(.semibold))
                    .foregroundColor(.primary)
                    .lineLimit(1)
                    .opacity(isRestricted ? 0.55 : 1.0)

                Text(preset.vramOrMem)
                    .font(.caption2.monospacedDigit())
                    .foregroundColor(.secondary)
                    .lineLimit(2)
                    .opacity(isRestricted ? 0.55 : 1.0)
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            ZStack {
                shape.fill(AppTheme.cardBackground)
                if activeBorder {
                    shape.fill(Color.orange.opacity(colorScheme == .dark ? 0.10 : 0.08))
                }
            }
        )
        .clipShape(shape)
        .overlay(
            shape.strokeBorder(
                activeBorder ? Color.orange : AppTheme.hairlineBorder(for: colorScheme),
                lineWidth: activeBorder ? 1.5 : 0.75
            )
        )
        .contentShape(Rectangle())
        .onTapGesture {
            guard !isRestricted else { return }
            onSelect()
        }
    }
}

private struct HardwarePresetDetailSheet: View {
    @Environment(\.colorScheme) private var colorScheme

    let preset: HardwarePreset
    let balance: Double?
    let runtimeHoursText: String?
    let restrictionReason: String?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                HStack(spacing: 10) {
                    HardwareCategoryIconView(category: preset.category, size: 38, cornerRadius: 10)

                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: 6) {
                            Text(preset.label)
                                .font(.caption.monospaced().weight(.bold))
                                .padding(.horizontal, 6)
                                .padding(.vertical, 2)
                                .background(Color.secondary.opacity(0.16))
                                .clipShape(RoundedRectangle(cornerRadius: 5, style: .continuous))
                            Text(preset.realModel)
                                .font(.subheadline.weight(.semibold))
                                .foregroundColor(.primary)
                                .lineLimit(1)
                        }

                        Text(preset.vramOrMem)
                            .font(.caption2.monospacedDigit())
                            .foregroundColor(.secondary)
                    }
                }

                VStack(spacing: 8) {
                    HStack {
                        Text("计算单元")
                            .foregroundColor(.secondary)
                        Spacer()
                        Text(preset.rateLabel)
                            .font(.caption.monospacedDigit().weight(.semibold))
                            .foregroundColor(AppTheme.readableTint(.orange, for: colorScheme))
                    }

                    HStack {
                        Text("参考估价")
                            .foregroundColor(.secondary)
                        Spacer()
                        Text("\(preset.priceHint) (1 CU ≈ $0.10)")
                            .font(.caption.monospacedDigit())
                            .foregroundColor(.primary)
                    }

                    if let balance, let runtimeHoursText {
                        HStack {
                            Text(String(format: "预计可用 (余额 %.2f CU)", balance))
                                .foregroundColor(.secondary)
                            Spacer()
                            Text("≈ \(runtimeHoursText)")
                                .font(.caption.monospacedDigit().weight(.medium))
                                .foregroundColor(AppTheme.readableTint(.green, for: colorScheme))
                        }
                    }
                }
                .font(.caption)
                .padding(12)
                .background(AppTheme.insetBackground)
                .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))

                Text(preset.desc)
                    .font(.caption)
                    .foregroundColor(.primary)
                    .fixedSize(horizontal: false, vertical: true)

                if let nvencWarning = preset.nvencWarning {
                    Label(nvencWarning, systemImage: "exclamationmark.triangle.fill")
                        .font(.caption.weight(.medium))
                        .foregroundColor(AppTheme.readableTint(.red, for: colorScheme))
                        .fixedSize(horizontal: false, vertical: true)
                }

                if let restrictionReason {
                    Label(restrictionReason, systemImage: "lock.fill")
                        .font(.caption.weight(.medium))
                        .foregroundColor(AppTheme.readableTint(.orange, for: colorScheme))
                        .fixedSize(horizontal: false, vertical: true)
                }

                Divider()

                Text(HardwarePreset.pricingDisclaimer)
                    .font(.caption2)
                    .foregroundColor(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(18)
        }
        .background(AppTheme.canvasBackground)
    }
}
