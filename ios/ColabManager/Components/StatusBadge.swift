import SwiftUI

struct StatusBadge: View {
    @Environment(\.colorScheme) private var colorScheme

    let text: String
    let color: Color
    var icon: String? = nil
    var compact: Bool = false
    var dot: Bool = false
    var flexibleWidth: Bool = false
    var bordered: Bool = true

    var body: some View {
        let fg = AppTheme.readableTint(color, for: colorScheme)
        let isNeutral = (color == .secondary || color == .gray)
        let bgColor: Color = colorScheme == .dark
            ? color.opacity(0.14)
            : (isNeutral ? Color.primary.opacity(0.08) : color.opacity(0.15))
        let borderColor: Color = colorScheme == .dark
            ? color.opacity(0.28)
            : (isNeutral ? Color.black.opacity(0.16) : fg.opacity(0.35))

        HStack(spacing: compact ? 3.5 : 4.5) {
            if dot {
                Circle()
                    .fill(fg)
                    .frame(width: 6, height: 6)
            } else if let icon = icon {
                Image(systemName: icon)
                    .font(compact ? .system(size: 10, weight: .semibold) : .caption2.weight(.semibold))
            }
            Text(text)
                .font(compact ? .system(size: 11, weight: .semibold) : .caption2.weight(.semibold))
                .lineLimit(1)
                .truncationMode(.tail)
        }
        .padding(.horizontal, compact ? 7 : 8.5)
        .padding(.vertical, compact ? 3 : 4)
        .foregroundColor(fg)
        .background(bgColor)
        .overlay(
            Capsule()
                .strokeBorder(bordered ? borderColor : Color.clear, lineWidth: bordered ? 0.75 : 0)
        )
        .clipShape(Capsule())
        .fixedSize(horizontal: !flexibleWidth && text.count <= 14, vertical: false)
    }

    static func forJobStatus(_ status: String) -> (label: String, color: Color, icon: String) {
        switch status {
        case "pending": return ("排队中", .blue, "clock")
        case "running": return ("运行中", .orange, "play.circle.fill")
        case "retrying": return ("重试等待", .orange, "arrow.clockwise")
        case "succeeded": return ("成功", .green, "checkmark.circle.fill")
        case "failed": return ("失败", .red, "xmark.circle.fill")
        case "cancelled": return ("已取消", .gray, "slash.circle")
        default: return (status, .secondary, "circle")
        }
    }
}

struct MetricProgressBar: View {
    let label: String
    let valueText: String
    let progress: Double
    let tint: Color
    var icon: String? = nil

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                HStack(spacing: 3.5) {
                    if let icon {
                        Image(systemName: icon)
                            .font(.system(size: 10, weight: .semibold))
                            .foregroundColor(tint.opacity(0.85))
                    }
                    Text(label)
                        .font(.caption.weight(.medium))
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                }
                Spacer(minLength: 4)
                Text(valueText)
                    .font(.caption.monospacedDigit().weight(.semibold))
                    .foregroundColor(.primary)
                    .lineLimit(1)
            }
            LinearProgressTrack(progress: progress, tint: tint, height: 6)
        }
    }
}

struct ToastBannerModifier: ViewModifier {
    @Binding var toast: ToastMessage?
    var onOpenLogCenter: (() -> Void)? = nil

    func body(content: Content) -> some View {
        ZStack(alignment: .top) {
            content
            if let toast = toast {
                toastView(toast)
                    .padding(.horizontal, 16)
                    .padding(.top, 8)
                    .transition(.move(edge: .top).combined(with: .opacity))
                    .zIndex(999)
                    .onTapGesture {
                        let openLogs = toast.opensLogCenter
                        withAnimation(.spring(response: 0.3, dampingFraction: 0.9)) {
                            self.toast = nil
                        }
                        if openLogs {
                            onOpenLogCenter?()
                        }
                    }
            }
        }
    }

    private func toastView(_ toast: ToastMessage) -> some View {
        let iconAndColor: (String, Color) = {
            switch toast.kind {
            case .success: return ("checkmark.circle.fill", .green)
            case .warning: return ("exclamationmark.triangle.fill", .orange)
            case .error: return ("xmark.octagon.fill", .red)
            case .info: return ("info.circle.fill", .blue)
            }
        }()

        return HStack(alignment: .center, spacing: 10) {
            Image(systemName: iconAndColor.0)
                .foregroundColor(iconAndColor.1)
                .font(.body.weight(.semibold))
            VStack(alignment: .leading, spacing: 2) {
                Text(toast.title)
                    .font(.subheadline.weight(.semibold))
                    .foregroundColor(.primary)
                if let detail = toast.detail, !detail.isEmpty {
                    Text(detail)
                        .font(.caption)
                        .foregroundColor(.secondary)
                        .lineLimit(2)
                }
            }
            Spacer(minLength: 0)
            if toast.opensLogCenter && onOpenLogCenter != nil {
                Text("查看")
                    .font(.caption2.weight(.semibold))
                    .foregroundColor(iconAndColor.1)
                    .padding(.horizontal, 8)
                    .padding(.vertical, 4)
                    .background(iconAndColor.1.opacity(0.15))
                    .clipShape(Capsule())
            }
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
        .background(.ultraThinMaterial, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 14, style: .continuous)
                .strokeBorder(iconAndColor.1.opacity(0.35), lineWidth: 1)
        )
        .shadow(color: .black.opacity(0.15), radius: 10, x: 0, y: 4)
    }
}

extension View {
    func toastBanner(_ toast: Binding<ToastMessage?>, onOpenLogCenter: (() -> Void)? = nil) -> some View {
        modifier(ToastBannerModifier(toast: toast, onOpenLogCenter: onOpenLogCenter))
    }
}
