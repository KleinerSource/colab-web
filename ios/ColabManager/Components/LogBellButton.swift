import SwiftUI

struct LogBellButton: View {
    @EnvironmentObject private var store: AppStore

    private var hasUnread: Bool {
        store.unreadLogCount > 0
    }

    private var hasError: Bool {
        store.unreadErrorCount > 0
    }

    private var tintColor: Color {
        if hasError { return .red }
        if hasUnread { return .orange }
        return .primary
    }

    private var badgeText: String {
        store.unreadLogCount > 99 ? "99+" : "\(store.unreadLogCount)"
    }

    var body: some View {
        Button {
            store.showLogCenterSheet = true
        } label: {
            ZStack(alignment: .topTrailing) {
                Image(systemName: hasUnread ? "bell.fill" : "bell")
                    .foregroundColor(tintColor)
                    .padding(4)

                if hasUnread {
                    Text(badgeText)
                        .font(.system(size: 9, weight: .bold))
                        .foregroundColor(.white)
                        .padding(.horizontal, 4)
                        .frame(minWidth: 15, minHeight: 15)
                        .background(hasError ? Color.red : Color.orange)
                        .clipShape(Capsule())
                        .offset(x: 4, y: -2)
                }
            }
        }
        .accessibilityLabel(hasUnread ? "日志中心，\(store.unreadLogCount) 条未读" : "打开日志中心")
    }
}
