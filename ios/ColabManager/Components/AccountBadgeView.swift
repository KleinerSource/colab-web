import SwiftUI

enum AccountColorPalette {
    struct ColorOption: Identifiable {
        let id: String
        let label: String
        let color: Color
    }

    static let options: [ColorOption] = [
        ColorOption(id: "amber", label: "琥珀金", color: .orange),
        ColorOption(id: "sky", label: "晴空蓝", color: .blue),
        ColorOption(id: "emerald", label: "翡翠绿", color: .green),
        ColorOption(id: "violet", label: "紫罗兰", color: .purple),
        ColorOption(id: "rose", label: "玫瑰红", color: .pink),
        ColorOption(id: "cyan", label: "青碧色", color: .cyan),
        ColorOption(id: "indigo", label: "靛青蓝", color: .indigo),
        ColorOption(id: "orange", label: "活力橙", color: Color(red: 0.96, green: 0.45, blue: 0.14)),
    ]

    static func color(for raw: String?) -> Color {
        guard let key = raw?.lowercased(), let opt = options.first(where: { $0.id == key }) else {
            return .orange
        }
        return opt.color
    }
}

struct AccountBadgeView: View {
    let name: String
    var colorKey: String? = nil
    var compact: Bool = true

    var body: some View {
        let tint = AccountColorPalette.color(for: colorKey)
        HStack(spacing: compact ? 4 : 5) {
            Circle()
                .fill(tint)
                .frame(width: compact ? 6 : 7, height: compact ? 6 : 7)
            Text(name)
                .font(compact ? .system(size: 11, weight: .semibold) : .caption2.weight(.semibold))
                .lineLimit(1)
                .truncationMode(.tail)
        }
        .padding(.horizontal, compact ? 7 : 8.5)
        .padding(.vertical, compact ? 2.5 : 3.5)
        .foregroundColor(tint)
        .background(tint.opacity(0.14))
        .overlay(
            Capsule()
                .strokeBorder(tint.opacity(0.28), lineWidth: 0.75)
        )
        .clipShape(Capsule())
        .fixedSize(horizontal: name.count <= 14, vertical: false)
    }
}

struct ProviderBadgeView: View {
    let session: SessionInfo
    var compact: Bool = true

    private var labelText: String {
        switch session.effectiveProvider {
        case "local":
            return "本机"
        case "ssh":
            return "SSH"
        default:
            if let acct = session.accountName, !acct.isEmpty {
                return acct
            }
            return "Colab"
        }
    }

    private var tint: Color {
        switch session.effectiveProvider {
        case "local":
            return .green
        case "ssh":
            if let color = session.accountColor, !color.isEmpty {
                return AccountColorPalette.color(for: color)
            }
            return .cyan
        default:
            return AccountColorPalette.color(for: session.accountColor)
        }
    }

    private var iconName: String {
        switch session.effectiveProvider {
        case "local": return "desktopcomputer"
        case "ssh": return "server.rack"
        default: return "cloud.fill"
        }
    }

    var body: some View {
        HStack(spacing: compact ? 3.5 : 4.5) {
            Image(systemName: iconName)
                .font(.system(size: compact ? 9 : 10, weight: .semibold))
            Text(labelText)
                .font(compact ? .system(size: 11, weight: .semibold) : .caption2.weight(.semibold))
                .lineLimit(1)
        }
        .padding(.horizontal, compact ? 7 : 8.5)
        .padding(.vertical, compact ? 2.5 : 3.5)
        .foregroundColor(tint)
        .background(tint.opacity(0.14))
        .overlay(
            Capsule()
                .strokeBorder(tint.opacity(0.28), lineWidth: 0.75)
        )
        .clipShape(Capsule())
        .fixedSize(horizontal: true, vertical: false)
    }
}

struct SubscriptionTierDisplay: Equatable {
    let label: String
    let shortLabel: String
    let sourceLabel: String
    let iconName: String
    let tint: Color

    static func resolve(tier: String?, source: String?) -> SubscriptionTierDisplay? {
        let norm = (tier ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !norm.isEmpty else { return nil }
        let isOfficial = source == "public_api" || source == "gapi"
        let sourceLabel = source == "public_api" ? "Colab API" : (source == "gapi" ? "Colab GAPI" : "ccu-info 推断")
        switch norm {
        case "pro_plus":
            return SubscriptionTierDisplay(
                label: isOfficial ? "Colab Pro+" : "Pro+ / Ultra",
                shortLabel: isOfficial ? "Pro+" : "Pro+ / Ultra",
                sourceLabel: sourceLabel,
                iconName: "crown.fill",
                tint: .purple
            )
        case "pro":
            return SubscriptionTierDisplay(
                label: isOfficial ? "Colab Pro" : "Pro / 付费",
                shortLabel: isOfficial ? "Pro" : "Pro / 付费",
                sourceLabel: sourceLabel,
                iconName: "sparkles",
                tint: .orange
            )
        case "paid":
            return SubscriptionTierDisplay(
                label: "付费算力",
                shortLabel: "付费",
                sourceLabel: sourceLabel,
                iconName: "bolt.fill",
                tint: .orange
            )
        case "free":
            return SubscriptionTierDisplay(
                label: isOfficial ? "Free" : "免费版",
                shortLabel: "Free",
                sourceLabel: sourceLabel,
                iconName: "person.fill",
                tint: .secondary
            )
        default:
            return nil
        }
    }
}

struct SubscriptionTierBadgeView: View {
    let tier: String?
    var source: String? = nil
    var compact: Bool = true

    var body: some View {
        if let meta = SubscriptionTierDisplay.resolve(tier: tier, source: source) {
            StatusBadge(
                text: meta.label,
                color: meta.tint,
                icon: meta.iconName,
                compact: compact
            )
        }
    }
}

enum HardwareEligibilitySummary {
    static func format(gpus: [String]?, tpus: [String]?) -> String? {
        let gpuList = (gpus ?? []).map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
        let tpuList = (tpus ?? []).map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
        let gpuText = gpuList.joined(separator: " · ")
        let tpuText = tpuList.joined(separator: " · ")
        if !gpuText.isEmpty && !tpuText.isEmpty {
            return "GPU: \(gpuText) | TPU: \(tpuText)"
        }
        if !gpuText.isEmpty {
            return "GPU: \(gpuText)"
        }
        if !tpuText.isEmpty {
            return "TPU: \(tpuText)"
        }
        return nil
    }

    enum PresetStatus {
        case eligible
        case ineligible
        case unknown
    }

    static func status(
        for preset: HardwarePreset,
        eligibleGpus: [String]?,
        ineligibleGpus: [String]?,
        eligibleTpus: [String]?,
        ineligibleTpus: [String]?
    ) -> PresetStatus {
        guard preset.category != .cpu else { return .unknown }
        let key = (preset.gpu ?? preset.tpu ?? preset.id).uppercased()
        let elig = ((preset.category == .tpu ? eligibleTpus : eligibleGpus) ?? []).map { $0.uppercased() }
        if elig.contains(key) { return .eligible }
        let inelig = ((preset.category == .tpu ? ineligibleTpus : ineligibleGpus) ?? []).map { $0.uppercased() }
        if inelig.contains(key) { return .ineligible }
        return .unknown
    }

    private static func tierDisplayLabel(_ tier: String?, source: String?) -> String {
        let isInferred = (source ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "ccu_info"
        switch (tier ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
        case "pro_plus": return isInferred ? "Pro+ / Ultra" : "Colab Pro+"
        case "pro": return isInferred ? "Pro / 付费" : "Colab Pro"
        case "paid": return "付费算力"
        case "free": return "免费版"
        default: return "当前账号"
        }
    }

    static func restrictionReason(for preset: HardwarePreset, account: AccountSummary?) -> String? {
        guard let account else { return nil }
        let normTier = (account.subscriptionTier ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let eligGpus = (account.eligibleGpus ?? []).map { $0.trimmingCharacters(in: .whitespacesAndNewlines).uppercased() }.filter { !$0.isEmpty }
        let ineligGpus = (account.ineligibleGpus ?? []).map { $0.trimmingCharacters(in: .whitespacesAndNewlines).uppercased() }.filter { !$0.isEmpty }
        let eligTpus = (account.eligibleTpus ?? []).map { $0.trimmingCharacters(in: .whitespacesAndNewlines).uppercased() }.filter { !$0.isEmpty }
        let ineligTpus = (account.ineligibleTpus ?? []).map { $0.trimmingCharacters(in: .whitespacesAndNewlines).uppercased() }.filter { !$0.isEmpty }

        if normTier.isEmpty && eligGpus.isEmpty && ineligGpus.isEmpty && eligTpus.isEmpty && ineligTpus.isEmpty {
            return nil
        }
        if preset.category == .cpu {
            return nil
        }

        let label = tierDisplayLabel(normTier, source: account.subscriptionTierSource)
        if preset.category == .gpu {
            let gpu = (preset.gpu ?? preset.id).uppercased()
            if ineligGpus.contains(gpu) {
                return eligGpus.isEmpty
                    ? "\(label)不支持 \(gpu)"
                    : "\(label)不支持 \(gpu)（可用 GPU：\(eligGpus.joined(separator: " / "))）"
            }
            if !eligGpus.isEmpty && !eligGpus.contains(gpu) {
                return "\(label)不支持 \(gpu)（可用 GPU：\(eligGpus.joined(separator: " / "))）"
            }
            if eligGpus.isEmpty && normTier == "free" && gpu != "T4" {
                return "免费版账号不支持 \(gpu)，仅支持 CPU 或 T4"
            }
            return nil
        }

        if preset.category == .tpu {
            let tpu = (preset.tpu ?? preset.id).uppercased()
            if ineligTpus.contains(tpu) {
                return eligTpus.isEmpty
                    ? "\(label)不支持 TPU \(tpu)"
                    : "\(label)不支持 TPU \(tpu)（可用 TPU：\(eligTpus.joined(separator: " / "))）"
            }
            if !eligTpus.isEmpty && !eligTpus.contains(tpu) {
                return "\(label)不支持 TPU \(tpu)（可用 TPU：\(eligTpus.joined(separator: " / "))）"
            }
            if eligTpus.isEmpty && normTier == "free" && (tpu == "V6E1" || !eligGpus.isEmpty) {
                return "\(label)不支持 TPU \(tpu)"
            }
            return nil
        }

        return nil
    }

    static func highMemRestrictionReason(for preset: HardwarePreset, account: AccountSummary?) -> String? {
        guard !preset.singleShape, let account else { return nil }
        let normTier = (account.subscriptionTier ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if normTier == "free" {
            return "免费版账号不支持高内存规格 (High-RAM)，仅付费或 Colab Pro / Pro+ 账号可用"
        }
        return nil
    }

    static func preferredAllowedPreset(currentID: String, for account: AccountSummary?) -> HardwarePreset {
        let current = HardwarePreset.preset(for: currentID)
        if restrictionReason(for: current, account: account) == nil {
            return current
        }
        let t4 = HardwarePreset.preset(for: "T4")
        if restrictionReason(for: t4, account: account) == nil {
            return t4
        }
        if let firstGPU = HardwarePreset.all.first(where: { $0.category == .gpu && restrictionReason(for: $0, account: account) == nil }) {
            return firstGPU
        }
        return HardwarePreset.preset(for: "CPU")
    }

    static func accountRestrictionNotice(for account: AccountSummary?) -> String? {
        guard let account else { return nil }
        let normTier = (account.subscriptionTier ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let hasRestrictedPreset = HardwarePreset.all.contains { restrictionReason(for: $0, account: account) != nil }
        let hasHighMemRestriction = normTier == "free"
        guard hasRestrictedPreset || hasHighMemRestriction else { return nil }
        if normTier == "free" {
            return "当前账号为免费版，已限制仅可创建允许的设备规格（不支持 High-RAM 与受限高阶 GPU/TPU）。"
        }
        let gpus = (account.eligibleGpus ?? []).filter { !$0.isEmpty }
        if !gpus.isEmpty {
            return "已按当前账号等级限制可选设备（可用 GPU：\(gpus.joined(separator: " · "))）。"
        }
        return "已按当前账号等级限制可选设备。"
    }
}
