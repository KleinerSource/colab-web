import SwiftUI

/// 统一的算力集群作用域筛选胶囊栏，采用自动换行的 FlowLayout 避免嵌套横向 ScrollView 导致点击被吞与边缘裁切。
struct ClusterScopeBar: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.colorScheme) private var colorScheme

    var showAccountBalance: Bool = true

    private struct ScopeOption: Identifiable, Equatable {
        let id: String
        let title: String
        let badge: String?
        let isBalanceBadge: Bool
        let icon: String?
        let dotColor: Color?
        let tint: Color

        static func == (lhs: ScopeOption, rhs: ScopeOption) -> Bool {
            lhs.id == rhs.id &&
            lhs.title == rhs.title &&
            lhs.badge == rhs.badge &&
            lhs.isBalanceBadge == rhs.isBalanceBadge &&
            lhs.icon == rhs.icon
        }
    }

    private var options: [ScopeOption] {
        let localCount = store.sessions.filter { $0.isLocalNode }.count
        let sshCount = store.sessions.filter { $0.isSSHNode }.count
        let colabCount = store.sessions.filter { $0.isColabNode }.count

        var list: [ScopeOption] = [
            ScopeOption(
                id: "all",
                title: "全部",
                badge: "\(store.sessions.count)",
                isBalanceBadge: false,
                icon: "square.grid.2x2.fill",
                dotColor: nil,
                tint: .accentColor
            )
        ]

        if localCount > 0 || store.selectedAccountFilter == "provider:local" {
            list.append(
                ScopeOption(
                    id: "provider:local",
                    title: "本机 GPU",
                    badge: "\(localCount)",
                    isBalanceBadge: false,
                    icon: "desktopcomputer",
                    dotColor: nil,
                    tint: .green
                )
            )
        }

        if !store.sshNodes.isEmpty || sshCount > 0 || store.selectedAccountFilter == "provider:ssh" {
            list.append(
                ScopeOption(
                    id: "provider:ssh",
                    title: "SSH",
                    badge: "\(sshCount)",
                    isBalanceBadge: false,
                    icon: "server.rack",
                    dotColor: nil,
                    tint: .cyan
                )
            )
        }

        if store.colabEnabled || colabCount > 0 || store.selectedAccountFilter == "provider:colab" {
            list.append(
                ScopeOption(
                    id: "provider:colab",
                    title: "Colab",
                    badge: "\(colabCount)",
                    isBalanceBadge: false,
                    icon: "cloud.fill",
                    dotColor: nil,
                    tint: .orange
                )
            )

            if store.colabEnabled && store.enabledAccounts.count > 1 {
                for acc in store.enabledAccounts {
                    let accTint = AccountColorPalette.color(for: acc.color)
                    let badgeText: String? = showAccountBalance
                        ? acc.balance.map { String(format: "%.1f", $0) }
                        : "\(store.sessionCount(forAccount: acc.id))"
                    list.append(
                        ScopeOption(
                            id: acc.id,
                            title: acc.name,
                            badge: badgeText,
                            isBalanceBadge: showAccountBalance && acc.balance != nil,
                            icon: nil,
                            dotColor: accTint,
                            tint: accTint
                        )
                    )
                }
            }
        }

        return list
    }

    var body: some View {
        FlowLayout(horizontalSpacing: 8, verticalSpacing: 8) {
            ForEach(options) { option in
                scopeChip(option)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func scopeChip(_ option: ScopeOption) -> some View {
        let selected = store.selectedAccountFilter == option.id
        return Button {
            guard store.selectedAccountFilter != option.id else { return }
            HapticManager.selection()
            withAnimation(.easeInOut(duration: 0.18)) {
                store.selectedAccountFilter = option.id
            }
        } label: {
            HStack(spacing: 6) {
                if let dot = option.dotColor {
                    Circle()
                        .fill(selected ? Color.white : dot)
                        .frame(width: 7, height: 7)
                } else if let icon = option.icon {
                    Image(systemName: icon)
                        .font(.system(size: 11, weight: .semibold))
                        .foregroundColor(selected ? .white : option.tint)
                }

                Text(option.title)
                    .font(.caption.weight(.semibold))
                    .foregroundColor(selected ? .white : .primary)
                    .lineLimit(1)

                if let badge = option.badge {
                    if option.isBalanceBadge {
                        Text(badge)
                            .font(.caption2.monospacedDigit().weight(.medium))
                            .foregroundColor(selected ? .white.opacity(0.92) : .secondary)
                    } else {
                        Text(badge)
                            .font(.caption2.monospacedDigit().weight(.semibold))
                            .foregroundColor(selected ? .white : .secondary)
                            .padding(.horizontal, 6)
                            .padding(.vertical, 1.5)
                            .background(
                                selected
                                    ? Color.white.opacity(0.22)
                                    : Color.secondary.opacity(0.12)
                            )
                            .clipShape(Capsule())
                    }
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 7)
            .frame(minHeight: 36)
            .fixedSize(horizontal: true, vertical: false)
            .background(
                Capsule()
                    .fill(selected ? option.tint : AppTheme.cardBackground)
            )
            .overlay(
                Capsule()
                    .strokeBorder(
                        selected ? Color.clear : AppTheme.hairlineBorder(for: colorScheme),
                        lineWidth: 0.5
                    )
            )
            .contentShape(Capsule())
        }
        .buttonStyle(ScalePillButtonStyle())
        .accessibilityAddTraits(selected ? [.isSelected] : [])
    }
}
