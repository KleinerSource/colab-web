import SwiftUI

struct LogBellButton: View {
    @EnvironmentObject private var store: AppStore

    private var hasUnread: Bool {
        store.unreadLogCount > 0
    }

    private var hasError: Bool {
        store.unreadErrorCount > 0
    }

    private var hasUpdate: Bool {
        store.hasUnignoredUpdate
    }

    private var tintColor: Color {
        if hasError { return .red }
        if hasUnread { return .orange }
        if hasUpdate { return .blue }
        return .primary
    }

    private var badgeText: String? {
        if hasUnread {
            return store.unreadLogCount > 99 ? "99+" : "\(store.unreadLogCount)"
        }
        if hasUpdate {
            return "新"
        }
        return nil
    }

    private var badgeBackground: Color {
        if hasError { return .red }
        if hasUnread { return .orange }
        return .blue
    }

    var body: some View {
        Button {
            store.showLogCenterSheet = true
        } label: {
            ZStack(alignment: .topTrailing) {
                Image(systemName: (hasUnread || hasUpdate) ? "bell.fill" : "bell")
                    .foregroundColor(tintColor)
                    .padding(4)

                if let badge = badgeText {
                    Text(badge)
                        .font(.system(size: 9, weight: .bold))
                        .foregroundColor(.white)
                        .padding(.horizontal, 4)
                        .frame(minWidth: 15, minHeight: 15)
                        .background(badgeBackground)
                        .clipShape(Capsule())
                        .offset(x: 4, y: -2)
                }
            }
        }
        .accessibilityLabel(
            hasUnread
                ? "日志中心，\(store.unreadLogCount) 条未读"
                : (hasUpdate ? "日志中心，有应用更新" : "打开日志中心")
        )
    }
}
