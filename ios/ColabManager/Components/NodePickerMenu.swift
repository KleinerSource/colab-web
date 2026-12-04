import SwiftUI

enum NodeCapabilityFilter {
    case all
    case packages
    case workbench

    func matches(_ session: SessionInfo) -> Bool {
        guard !session.isOrphan else { return false }
        switch self {
        case .all:
            return true
        case .packages:
            return session.capabilities?.supportsPackages ?? session.isColabNode
        case .workbench:
            return session.isColabNode
        }
    }
}

struct NodePickerMenu: View {
    let sessions: [SessionInfo]
    var allSessions: [SessionInfo]? = nil
    @Binding var selection: String
    var capability: NodeCapabilityFilter = .all
    var emptyPlaceholder: String = "暂无可用节点"
    var fullWidth: Bool = false
    var onChange: ((String) -> Void)? = nil

    private var filteredSessions: [SessionInfo] {
        sessions.filter { capability.matches($0) }
    }

    private var labelSource: [SessionInfo] {
        if let allSessions, !allSessions.isEmpty {
            return allSessions
        }
        return filteredSessions
    }

    private var currentSession: SessionInfo? {
        filteredSessions.first(where: { $0.apiKey == selection })
    }

    var body: some View {
        Menu {
            if filteredSessions.isEmpty {
                Text(emptyPlaceholder)
            } else {
                ForEach(filteredSessions) { item in
                    Button {
                        selection = item.apiKey
                        onChange?(item.apiKey)
                    } label: {
                        HStack {
                            Text(item.selectorLabel(in: labelSource))
                            if item.apiKey == selection {
                                Image(systemName: "checkmark")
                            }
                        }
                    }
                }
            }
        } label: {
            HStack(spacing: 6) {
                if let current = currentSession {
                    ProviderBadgeView(session: current, compact: true)
                    Text(current.selectorLabel(in: labelSource))
                        .font(.subheadline.weight(.medium))
                        .lineLimit(1)
                        .layoutPriority(1)
                        .fixedSize(horizontal: !fullWidth, vertical: false)
                } else {
                    Text(emptyPlaceholder)
                        .font(.subheadline)
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                        .layoutPriority(1)
                }
                if fullWidth {
                    Spacer(minLength: 6)
                }
                Image(systemName: "chevron.up.chevron.down")
                    .font(.caption2.weight(.semibold))
                    .foregroundColor(.secondary)
            }
            .padding(.horizontal, fullWidth ? 12 : 10)
            .padding(.vertical, fullWidth ? 9 : 6)
            .frame(maxWidth: fullWidth ? .infinity : nil, alignment: .leading)
            .background(Color.secondary.opacity(0.12))
            .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
            .contentShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
        }
        .disabled(filteredSessions.isEmpty)
    }
}
