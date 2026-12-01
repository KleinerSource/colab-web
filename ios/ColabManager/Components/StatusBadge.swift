import SwiftUI

struct StatusBadge: View {
    let text: String
    let color: Color
    var icon: String? = nil

    var body: some View {
        HStack(spacing: 4) {
            if let icon = icon {
                Image(systemName: icon)
                    .font(.caption2)
            }
            Text(text)
                .font(.caption2.weight(.semibold))
                .lineLimit(1)
        }
        .padding(.horizontal, 8)
        .padding(.vertical, 3.5)
        .foregroundColor(color)
        .background(color.opacity(0.14))
        .overlay(
            Capsule()
                .strokeBorder(color.opacity(0.28), lineWidth: 0.75)
        )
        .clipShape(Capsule())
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

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack {
                Text(label)
                    .font(.caption.weight(.medium))
                    .foregroundColor(.secondary)
                Spacer()
                Text(valueText)
                    .font(.caption.monospacedDigit().weight(.semibold))
            }
            ProgressView(value: min(1.0, max(0.0, progress)))
                .tint(tint)
        }
    }
}

struct ToastBannerModifier: ViewModifier {
    @Binding var toast: ToastMessage?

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
                        withAnimation(.spring(response: 0.3, dampingFraction: 0.9)) {
                            self.toast = nil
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
    func toastBanner(_ toast: Binding<ToastMessage?>) -> some View {
        modifier(ToastBannerModifier(toast: toast))
    }
}
