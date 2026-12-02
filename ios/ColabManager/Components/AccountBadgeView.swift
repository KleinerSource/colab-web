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
        if session.effectiveProvider != "ssh" {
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
}
