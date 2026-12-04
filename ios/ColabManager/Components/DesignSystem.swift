import SwiftUI
import UIKit

// MARK: - Theme Tokens

enum AppTheme {
    static let cardRadius: CGFloat = 16
    static let innerRadius: CGFloat = 12
    static let pillRadius: CGFloat = 10

    static let canvasBackground = Color(UIColor.systemGroupedBackground)
    static let cardBackground = Color(UIColor.secondarySystemGroupedBackground)
    static let insetBackground = Color(UIColor.tertiarySystemGroupedBackground)

    static func hairlineBorder(for colorScheme: ColorScheme) -> Color {
        colorScheme == .dark ? Color.white.opacity(0.09) : Color.black.opacity(0.06)
    }
}

// MARK: - Card Container

struct AppCardModifier: ViewModifier {
    @Environment(\.colorScheme) private var colorScheme
    let padding: CGFloat
    let cornerRadius: CGFloat
    let tint: Color?

    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
        content
            .padding(padding)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(
                ZStack {
                    shape.fill(AppTheme.cardBackground)
                    if let tint = tint {
                        shape.fill(tint.opacity(colorScheme == .dark ? 0.08 : 0.05))
                    }
                }
            )
            .clipShape(shape)
            .overlay(
                shape.strokeBorder(
                    tint != nil
                        ? tint!.opacity(colorScheme == .dark ? 0.30 : 0.24)
                        : AppTheme.hairlineBorder(for: colorScheme),
                    lineWidth: tint != nil ? 0.75 : 0.5
                )
            )
    }
}

extension View {
    func appCard(
        padding: CGFloat = 14,
        cornerRadius: CGFloat = AppTheme.cardRadius,
        tint: Color? = nil
    ) -> some View {
        modifier(AppCardModifier(padding: padding, cornerRadius: cornerRadius, tint: tint))
    }
}

// MARK: - FlowLayout (iOS 16.0+)

struct FlowLayout: Layout {
    var horizontalSpacing: CGFloat = 6
    var verticalSpacing: CGFloat = 6

    private func sanitized(_ value: CGFloat) -> CGFloat {
        (value.isFinite && value > 0) ? value : 0
    }

    func sizeThatFits(
        proposal: ProposedViewSize,
        subviews: Subviews,
        cache: inout ()
    ) -> CGSize {
        guard !subviews.isEmpty else { return .zero }

        let hasBoundedWidth: Bool
        let maxWidth: CGFloat
        if let w = proposal.width, w.isFinite {
            if w > 0 {
                hasBoundedWidth = true
                maxWidth = w
            } else {
                hasBoundedWidth = false
                maxWidth = 0
            }
        } else {
            hasBoundedWidth = false
            maxWidth = .greatestFiniteMagnitude
        }

        let itemProposal: ProposedViewSize = hasBoundedWidth
            ? ProposedViewSize(width: maxWidth, height: nil)
            : .unspecified

        var currentX: CGFloat = 0
        var currentY: CGFloat = 0
        var lineHeight: CGFloat = 0
        var usedWidth: CGFloat = 0

        for subview in subviews {
            let rawSize = subview.sizeThatFits(itemProposal)
            let w = sanitized(rawSize.width)
            let h = sanitized(rawSize.height)
            let clampedW = hasBoundedWidth ? min(w, maxWidth) : w

            if currentX > 0 && currentX + clampedW > maxWidth {
                usedWidth = max(usedWidth, currentX - horizontalSpacing)
                currentX = 0
                currentY += lineHeight + verticalSpacing
                lineHeight = 0
            }
            currentX += clampedW + horizontalSpacing
            lineHeight = max(lineHeight, h)
        }

        if currentX > 0 {
            usedWidth = max(usedWidth, currentX - horizontalSpacing)
        }
        let totalHeight = sanitized(currentY + lineHeight)
        let finalWidth = hasBoundedWidth ? min(maxWidth, sanitized(usedWidth)) : sanitized(usedWidth)
        return CGSize(width: finalWidth, height: totalHeight)
    }

    func placeSubviews(
        in bounds: CGRect,
        proposal: ProposedViewSize,
        subviews: Subviews,
        cache: inout ()
    ) {
        guard !subviews.isEmpty else { return }

        let hasBoundedWidth = bounds.width.isFinite && bounds.width > 0
        let maxWidth = hasBoundedWidth ? bounds.width : .greatestFiniteMagnitude
        let itemProposal: ProposedViewSize = hasBoundedWidth
            ? ProposedViewSize(width: maxWidth, height: nil)
            : .unspecified

        var currentX = bounds.minX
        var currentY = bounds.minY
        var lineHeight: CGFloat = 0

        for subview in subviews {
            let rawSize = subview.sizeThatFits(itemProposal)
            let w = sanitized(rawSize.width)
            let h = sanitized(rawSize.height)
            let clampedW = hasBoundedWidth ? min(w, maxWidth) : w

            if currentX > bounds.minX && currentX + clampedW > bounds.minX + maxWidth {
                currentX = bounds.minX
                currentY += lineHeight + verticalSpacing
                lineHeight = 0
            }
            subview.place(
                at: CGPoint(x: currentX, y: currentY),
                anchor: .topLeading,
                proposal: ProposedViewSize(width: clampedW, height: h)
            )
            currentX += clampedW + horizontalSpacing
            lineHeight = max(lineHeight, h)
        }
    }
}

// MARK: - Action Button

struct ScalePillButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .scaleEffect(configuration.isPressed ? 0.96 : 1.0)
            .opacity(configuration.isPressed ? 0.72 : 1.0)
            .animation(.easeOut(duration: 0.12), value: configuration.isPressed)
    }
}

struct ActionButtonChrome: ViewModifier {
    @Environment(\.colorScheme) private var colorScheme

    var tint: Color = .accentColor
    var variant: ActionPillButton.Variant = .tinted
    var size: ActionPillButton.Size = .compact
    var fullWidth: Bool = false

    private var horizontalPadding: CGFloat {
        switch size {
        case .mini: return 6
        case .compact: return 10
        case .regular: return 14
        }
    }

    private var verticalPadding: CGFloat {
        switch size {
        case .mini: return 6.5
        case .compact: return 6.5
        case .regular: return 9.5
        }
    }

    private var cornerRadius: CGFloat {
        switch size {
        case .mini, .compact: return 8
        case .regular: return 10
        }
    }

    private var font: Font {
        switch size {
        case .mini: return .system(size: 11.5, weight: .semibold)
        case .compact: return .caption.weight(.semibold)
        case .regular: return .subheadline.weight(.semibold)
        }
    }

    private var resolvedTint: Color {
        variant == .destructive ? .red : tint
    }

    private var foregroundColor: Color {
        ActionPillButton.resolvedForegroundColor(
            tint: tint,
            variant: variant,
            colorScheme: colorScheme
        )
    }

    private var backgroundColor: Color {
        switch variant {
        case .primary:
            return resolvedTint
        case .tinted:
            return resolvedTint.opacity(colorScheme == .dark ? 0.22 : 0.13)
        case .destructive:
            return Color.red.opacity(colorScheme == .dark ? 0.22 : 0.12)
        case .neutral:
            return Color(UIColor.tertiarySystemFill)
        }
    }

    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
        content
            .font(font)
            .foregroundColor(foregroundColor)
            .padding(.horizontal, horizontalPadding)
            .padding(.vertical, verticalPadding)
            .frame(maxWidth: fullWidth ? .infinity : nil)
            .background(backgroundColor)
            .clipShape(shape)
            .contentShape(shape)
    }
}

extension View {
    func actionButtonChrome(
        tint: Color = .accentColor,
        variant: ActionPillButton.Variant = .tinted,
        size: ActionPillButton.Size = .compact,
        fullWidth: Bool = false
    ) -> some View {
        modifier(
            ActionButtonChrome(
                tint: tint,
                variant: variant,
                size: size,
                fullWidth: fullWidth
            )
        )
    }
}

struct ActionPillButton: View {
    enum Variant {
        case primary
        case tinted
        case destructive
        case neutral
    }

    enum Size {
        case mini
        case compact
        case regular
    }

    @Environment(\.isEnabled) private var isEnabled
    @Environment(\.colorScheme) private var colorScheme

    let title: String
    var icon: String? = nil
    var tint: Color = .accentColor
    var variant: Variant = .tinted
    var size: Size = .compact
    var isLoading: Bool = false
    var fullWidth: Bool = false
    let action: () -> Void

    static func resolvedForegroundColor(
        tint: Color,
        variant: Variant,
        colorScheme: ColorScheme
    ) -> Color {
        let resolvedTint = variant == .destructive ? .red : tint
        switch variant {
        case .primary:
            return colorScheme == .dark && resolvedTint == .accentColor
                ? Color(red: 0.08, green: 0.08, blue: 0.10)
                : .white
        case .tinted, .destructive:
            return resolvedTint
        case .neutral:
            return .primary
        }
    }

    private var foregroundColor: Color {
        Self.resolvedForegroundColor(
            tint: tint,
            variant: variant,
            colorScheme: colorScheme
        )
    }

    private var contentSpacing: CGFloat {
        switch size {
        case .mini: return 3
        case .compact: return 4.5
        case .regular: return 6
        }
    }

    private var iconFont: Font {
        switch size {
        case .mini: return .system(size: 10.5, weight: .semibold)
        case .compact: return .caption2.weight(.semibold)
        case .regular: return .caption.weight(.semibold)
        }
    }

    var body: some View {
        Button(action: action) {
            HStack(spacing: contentSpacing) {
                if isLoading {
                    ProgressView()
                        .controlSize(.mini)
                        .tint(foregroundColor)
                } else if let icon = icon {
                    Image(systemName: icon)
                        .font(iconFont)
                }
                Text(title)
                    .lineLimit(1)
                    .minimumScaleFactor(size == .mini ? 0.82 : 1.0)
            }
            .actionButtonChrome(
                tint: tint,
                variant: variant,
                size: size,
                fullWidth: fullWidth
            )
        }
        .buttonStyle(ScalePillButtonStyle())
        .fixedSize(horizontal: !fullWidth, vertical: true)
        .opacity(isEnabled ? 1.0 : 0.45)
    }
}

// MARK: - Section Header Row

struct SectionHeaderRow<Trailing: View>: View {
    let title: String
    var count: Int? = nil
    @ViewBuilder var trailing: () -> Trailing

    init(
        title: String,
        count: Int? = nil,
        @ViewBuilder trailing: @escaping () -> Trailing = { EmptyView() }
    ) {
        self.title = title
        self.count = count
        self.trailing = trailing
    }

    var body: some View {
        HStack(spacing: 8) {
            Text(title)
                .font(.subheadline.weight(.semibold))
                .foregroundColor(.secondary)
            if let count = count {
                Text("\(count)")
                    .font(.caption2.monospacedDigit().weight(.semibold))
                    .foregroundColor(.secondary)
                    .padding(.horizontal, 7)
                    .padding(.vertical, 2)
                    .background(Color.secondary.opacity(0.14))
                    .clipShape(Capsule())
            }
            Spacer(minLength: 8)
            trailing()
        }
        .padding(.horizontal, 4)
        .padding(.top, 2)
    }
}

// MARK: - Toolbar Pill Label

struct ToolbarPillLabel: View {
    @Environment(\.colorScheme) private var colorScheme

    var icon: String? = nil
    var iconColor: Color = .accentColor
    var dotColor: Color? = nil
    let text: String
    var subtitle: String? = nil
    var subtitleColor: Color = .secondary

    var body: some View {
        let trimmedSubtitle = subtitle?.trimmingCharacters(in: .whitespacesAndNewlines)
        let hasSubtitle = !(trimmedSubtitle?.isEmpty ?? true)

        HStack(spacing: hasSubtitle ? 5 : 6) {
            if let dotColor = dotColor {
                Circle()
                    .fill(dotColor)
                    .frame(width: 7, height: 7)
            } else if let icon = icon {
                Image(systemName: icon)
                    .font(hasSubtitle ? .system(size: 12, weight: .semibold) : .caption.weight(.semibold))
                    .foregroundColor(iconColor)
            }
            if let sub = trimmedSubtitle, !sub.isEmpty {
                VStack(alignment: .leading, spacing: 0.5) {
                    Text(text)
                        .font(.system(size: 12, weight: .semibold))
                        .foregroundColor(.primary)
                        .lineLimit(1)
                    Text(sub)
                        .font(.system(size: 9.5, weight: .medium))
                        .foregroundColor(subtitleColor)
                        .lineLimit(1)
                }
            } else {
                Text(text)
                    .font(.subheadline.weight(.medium))
                    .foregroundColor(.primary)
                    .lineLimit(1)
            }
            Image(systemName: "chevron.down")
                .font(.system(size: hasSubtitle ? 9 : 10, weight: .semibold))
                .foregroundColor(.secondary)
        }
        .padding(.horizontal, hasSubtitle ? 8.5 : 10)
        .padding(.vertical, hasSubtitle ? 3 : 5.5)
        .background(AppTheme.cardBackground)
        .clipShape(Capsule())
        .overlay(
            Capsule()
                .strokeBorder(AppTheme.hairlineBorder(for: colorScheme), lineWidth: 0.75)
        )
        .fixedSize(horizontal: true, vertical: false)
    }
}

// MARK: - Icon Badge Tile

struct IconBadgeTile: View {
    let icon: String
    let color: Color
    var size: CGFloat = 34
    var cornerRadius: CGFloat = 9

    var body: some View {
        ZStack {
            RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                .fill(color.opacity(0.15))
                .frame(width: size, height: size)
            RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                .strokeBorder(color.opacity(0.25), lineWidth: 0.5)
                .frame(width: size, height: size)
            Image(systemName: icon)
                .font(.system(size: size * 0.44, weight: .semibold))
                .foregroundColor(color)
        }
    }
}

// MARK: - Linear Progress Track

struct LinearProgressTrack: View {
    let progress: Double
    var tint: Color = .accentColor
    var height: CGFloat = 6

    private var clamped: Double {
        min(1.0, max(0.0, progress.isFinite ? progress : 0))
    }

    var body: some View {
        GeometryReader { geo in
            let fillWidth = clamped > 0 ? max(height, geo.size.width * clamped) : 0
            ZStack(alignment: .leading) {
                Capsule()
                    .fill(Color.primary.opacity(0.09))
                Capsule()
                    .fill(
                        LinearGradient(
                            colors: [tint.opacity(0.85), tint],
                            startPoint: .leading,
                            endPoint: .trailing
                        )
                    )
                    .frame(width: min(geo.size.width, fillWidth))
                    .animation(.easeInOut(duration: 0.25), value: clamped)
            }
        }
        .frame(height: height)
    }
}

// MARK: - Info Tooltip Badge

private struct PopoverTooltipAdaptation: ViewModifier {
    func body(content: Content) -> some View {
        if #available(iOS 16.4, *) {
            content.presentationCompactAdaptation(.popover)
        } else {
            content
        }
    }
}

struct InfoTooltipBadge: View {
    @Environment(\.colorScheme) private var colorScheme

    let label: String
    let title: String
    let message: String
    var icon: String = "info.circle"
    var tint: Color = .secondary

    @State private var isPresented = false

    private var pillBackground: Color {
        if tint == .secondary {
            return Color.primary.opacity(colorScheme == .dark ? 0.11 : 0.06)
        }
        return tint.opacity(colorScheme == .dark ? 0.16 : 0.10)
    }

    private var pillBorder: Color {
        if tint == .secondary {
            return AppTheme.hairlineBorder(for: colorScheme)
        }
        return tint.opacity(colorScheme == .dark ? 0.30 : 0.22)
    }

    var body: some View {
        Button {
            HapticManager.selection()
            isPresented = true
        } label: {
            HStack(spacing: 4) {
                Image(systemName: icon)
                    .font(.system(size: 10.5, weight: .semibold))
                Text(label)
                    .font(.caption2.weight(.medium))
                    .lineLimit(1)
            }
            .foregroundColor(tint == .secondary ? .secondary : tint)
            .padding(.horizontal, 8)
            .padding(.vertical, 4)
            .background(pillBackground)
            .clipShape(Capsule())
            .overlay(
                Capsule()
                    .strokeBorder(pillBorder, lineWidth: 0.6)
            )
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .popover(isPresented: $isPresented, arrowEdge: .top) {
            VStack(alignment: .leading, spacing: 6) {
                HStack(spacing: 5) {
                    Image(systemName: icon)
                        .font(.caption.weight(.semibold))
                        .foregroundColor(tint == .secondary ? .blue : tint)
                    Text(title)
                        .font(.caption.weight(.semibold))
                        .foregroundColor(.primary)
                }
                Text(message)
                    .font(.caption)
                    .foregroundColor(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(12)
            .frame(minWidth: 200, maxWidth: 280, alignment: .leading)
            .modifier(PopoverTooltipAdaptation())
        }
    }
}
