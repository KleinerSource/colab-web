import SwiftUI
import UIKit

// MARK: - Theme Tokens

enum AppTheme {
    static let cardRadius: CGFloat = 16
    static let innerRadius: CGFloat = 12

    static let canvasBackground = Color(UIColor.systemGroupedBackground)
    static let cardBackground = Color(UIColor.secondarySystemGroupedBackground)
    static let insetBackground = Color(UIColor.tertiarySystemGroupedBackground)

    static func hairlineBorder(for colorScheme: ColorScheme) -> Color {
        colorScheme == .dark ? Color.white.opacity(0.09) : Color.black.opacity(0.11)
    }

    static func readableTint(_ color: Color, for colorScheme: ColorScheme) -> Color {
        guard colorScheme == .light else { return color }
        switch color {
        case .green:
            return Color(red: 0.08, green: 0.50, blue: 0.24)
        case .orange:
            return Color(red: 0.72, green: 0.35, blue: 0.02)
        case .yellow:
            return Color(red: 0.62, green: 0.42, blue: 0.00)
        case .cyan:
            return Color(red: 0.03, green: 0.47, blue: 0.62)
        case .teal:
            return Color(red: 0.05, green: 0.48, blue: 0.46)
        case .mint:
            return Color(red: 0.06, green: 0.50, blue: 0.42)
        case .blue:
            return Color(red: 0.00, green: 0.38, blue: 0.78)
        case .indigo:
            return Color(red: 0.26, green: 0.22, blue: 0.68)
        case .purple:
            return Color(red: 0.48, green: 0.16, blue: 0.68)
        case .pink:
            return Color(red: 0.74, green: 0.11, blue: 0.34)
        case .red:
            return Color(red: 0.76, green: 0.12, blue: 0.14)
        case .accentColor:
            return Color(red: 0.68, green: 0.34, blue: 0.01)
        case .secondary, .gray:
            return Color(UIColor.label).opacity(0.68)
        default:
            return color
        }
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
        cardBase(content: content, shape: shape)
            .overlay(
                shape.strokeBorder(
                    tint != nil
                        ? AppTheme.readableTint(tint!, for: colorScheme).opacity(colorScheme == .dark ? 0.30 : 0.34)
                        : AppTheme.hairlineBorder(for: colorScheme),
                    lineWidth: colorScheme == .dark ? (tint != nil ? 0.75 : 0.5) : (tint != nil ? 1.0 : 0.67)
                )
            )
    }

    @ViewBuilder
    private func cardBase(content: Content, shape: RoundedRectangle) -> some View {
        let base = content
            .padding(padding)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(cardBackground(shape: shape))

        if padding == 0 {
            base.clipShape(shape)
        } else {
            base
        }
    }

    @ViewBuilder
    private func cardBackground(shape: RoundedRectangle) -> some View {
        if colorScheme == .dark {
            if let tint = tint {
                ZStack {
                    shape.fill(AppTheme.cardBackground)
                    shape.fill(tint.opacity(0.08))
                }
            } else {
                shape.fill(AppTheme.cardBackground)
            }
        } else {
            if let tint = tint {
                ZStack {
                    shape
                        .fill(AppTheme.cardBackground)
                        .shadow(color: Color.black.opacity(0.04), radius: 3, x: 0, y: 1)
                    shape.fill(tint.opacity(0.07))
                }
            } else {
                shape
                    .fill(AppTheme.cardBackground)
                    .shadow(color: Color.black.opacity(0.04), radius: 3, x: 0, y: 1)
            }
        }
    }
}

struct RoundedCornerShape: InsettableShape {
    var radius: CGFloat
    var corners: UIRectCorner
    var insetAmount: CGFloat = 0

    func inset(by amount: CGFloat) -> some InsettableShape {
        var copy = self
        copy.insetAmount += amount
        return copy
    }

    func path(in rect: CGRect) -> Path {
        let insetRect = rect.insetBy(dx: insetAmount, dy: insetAmount)
        guard insetRect.width > 0, insetRect.height > 0 else { return Path() }
        let effectiveRadius = max(0, radius - insetAmount)
        let path = UIBezierPath(
            roundedRect: insetRect,
            byRoundingCorners: corners,
            cornerRadii: CGSize(width: effectiveRadius, height: effectiveRadius)
        )
        return Path(path.cgPath)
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
    struct Cache {
        var width: CGFloat? = nil
        var hasBoundedWidth: Bool = false
        var count: Int = 0
        var size: CGSize = .zero
        var frames: [CGRect] = []
    }

    var horizontalSpacing: CGFloat = 6
    var verticalSpacing: CGFloat = 6

    func makeCache(subviews: Subviews) -> Cache {
        Cache()
    }

    func updateCache(_ cache: inout Cache, subviews: Subviews) {
        cache = Cache()
    }

    private func sanitized(_ value: CGFloat) -> CGFloat {
        (value.isFinite && value > 0) ? value : 0
    }

    private func arrange(
        maxWidth: CGFloat,
        hasBoundedWidth: Bool,
        subviews: Subviews
    ) -> (size: CGSize, frames: [CGRect]) {
        guard !subviews.isEmpty else { return (.zero, []) }

        let itemProposal: ProposedViewSize = hasBoundedWidth
            ? ProposedViewSize(width: maxWidth, height: nil)
            : .unspecified
        let wrapEpsilon: CGFloat = 0.5

        var currentX: CGFloat = 0
        var currentY: CGFloat = 0
        var lineHeight: CGFloat = 0
        var usedWidth: CGFloat = 0
        var frames: [CGRect] = []
        frames.reserveCapacity(subviews.count)

        for subview in subviews {
            let rawSize = subview.sizeThatFits(itemProposal)
            let w = sanitized(rawSize.width)
            let h = sanitized(rawSize.height)
            let clampedW = hasBoundedWidth ? min(w, maxWidth) : w

            if hasBoundedWidth && currentX > 0 && currentX + clampedW > maxWidth + wrapEpsilon {
                usedWidth = max(usedWidth, currentX - horizontalSpacing)
                currentX = 0
                currentY += lineHeight + verticalSpacing
                lineHeight = 0
            }

            frames.append(CGRect(x: currentX, y: currentY, width: clampedW, height: h))
            currentX += clampedW + horizontalSpacing
            lineHeight = max(lineHeight, h)
        }

        if currentX > 0 {
            usedWidth = max(usedWidth, currentX - horizontalSpacing)
        }
        let totalHeight = sanitized(currentY + lineHeight)
        let finalWidth = hasBoundedWidth ? maxWidth : ceil(sanitized(usedWidth))
        return (CGSize(width: finalWidth, height: totalHeight), frames)
    }

    private func resolveLayout(
        maxWidth: CGFloat,
        hasBoundedWidth: Bool,
        subviews: Subviews,
        cache: inout Cache
    ) -> (size: CGSize, frames: [CGRect]) {
        let widthMatches: Bool = {
            if !hasBoundedWidth {
                return !cache.hasBoundedWidth
            }
            guard cache.hasBoundedWidth, let cachedWidth = cache.width else { return false }
            return abs(cachedWidth - maxWidth) < 0.25
        }()
        if cache.count == subviews.count && widthMatches && cache.frames.count == subviews.count {
            return (cache.size, cache.frames)
        }
        let computed = arrange(maxWidth: maxWidth, hasBoundedWidth: hasBoundedWidth, subviews: subviews)
        cache.width = hasBoundedWidth ? maxWidth : nil
        cache.hasBoundedWidth = hasBoundedWidth
        cache.count = subviews.count
        cache.size = computed.size
        cache.frames = computed.frames
        return computed
    }

    func sizeThatFits(
        proposal: ProposedViewSize,
        subviews: Subviews,
        cache: inout Cache
    ) -> CGSize {
        guard !subviews.isEmpty else { return .zero }

        let hasBoundedWidth: Bool
        let maxWidth: CGFloat
        if let w = proposal.width, w.isFinite {
            hasBoundedWidth = true
            maxWidth = max(0, w)
        } else {
            hasBoundedWidth = false
            maxWidth = .greatestFiniteMagnitude
        }

        return resolveLayout(
            maxWidth: maxWidth,
            hasBoundedWidth: hasBoundedWidth,
            subviews: subviews,
            cache: &cache
        ).size
    }

    func placeSubviews(
        in bounds: CGRect,
        proposal: ProposedViewSize,
        subviews: Subviews,
        cache: inout Cache
    ) {
        guard !subviews.isEmpty else { return }

        let hasBoundedWidth = bounds.width.isFinite && bounds.width > 0
        let maxWidth = hasBoundedWidth ? bounds.width : .greatestFiniteMagnitude
        let layout = resolveLayout(
            maxWidth: maxWidth,
            hasBoundedWidth: hasBoundedWidth,
            subviews: subviews,
            cache: &cache
        )

        for (index, subview) in subviews.enumerated() where index < layout.frames.count {
            let frame = layout.frames[index]
            subview.place(
                at: CGPoint(x: bounds.minX + frame.minX, y: bounds.minY + frame.minY),
                anchor: .topLeading,
                proposal: ProposedViewSize(width: frame.width, height: frame.height)
            )
        }
    }
}

struct EqualHeightHStack: Layout {
    struct Cache {
        var sizes: [CGSize] = []
        var totalWidth: CGFloat = 0
        var maxHeight: CGFloat = 0
    }

    var spacing: CGFloat = 10

    func makeCache(subviews: Subviews) -> Cache {
        Cache()
    }

    func updateCache(_ cache: inout Cache, subviews: Subviews) {
        cache = Cache()
    }

    private func sanitized(_ value: CGFloat) -> CGFloat {
        (value.isFinite && value > 0) ? value : 0
    }

    private func measure(subviews: Subviews, cache: inout Cache) {
        if cache.sizes.count == subviews.count {
            return
        }
        var sizes: [CGSize] = []
        sizes.reserveCapacity(subviews.count)
        var totalWidth: CGFloat = 0
        var maxHeight: CGFloat = 0
        for (idx, subview) in subviews.enumerated() {
            let size = subview.sizeThatFits(.unspecified)
            sizes.append(size)
            totalWidth += sanitized(size.width)
            maxHeight = max(maxHeight, sanitized(size.height))
            if idx > 0 {
                totalWidth += spacing
            }
        }
        cache.sizes = sizes
        cache.totalWidth = sanitized(totalWidth)
        cache.maxHeight = sanitized(maxHeight)
    }

    func sizeThatFits(
        proposal: ProposedViewSize,
        subviews: Subviews,
        cache: inout Cache
    ) -> CGSize {
        guard !subviews.isEmpty else { return .zero }
        measure(subviews: subviews, cache: &cache)
        return CGSize(width: cache.totalWidth, height: cache.maxHeight)
    }

    func placeSubviews(
        in bounds: CGRect,
        proposal: ProposedViewSize,
        subviews: Subviews,
        cache: inout Cache
    ) {
        guard !subviews.isEmpty else { return }

        measure(subviews: subviews, cache: &cache)
        let targetHeight = (bounds.height.isFinite && bounds.height > 0)
            ? max(bounds.height, cache.maxHeight)
            : cache.maxHeight

        var currentX = bounds.minX
        for (subview, size) in zip(subviews, cache.sizes) {
            let w = sanitized(size.width)
            subview.place(
                at: CGPoint(x: currentX, y: bounds.minY),
                anchor: .topLeading,
                proposal: ProposedViewSize(width: w, height: targetHeight)
            )
            currentX += w + spacing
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
            return resolvedTint.opacity(colorScheme == .dark ? 0.22 : 0.14)
        case .destructive:
            return Color.red.opacity(colorScheme == .dark ? 0.22 : 0.13)
        case .neutral:
            return colorScheme == .dark ? Color(UIColor.tertiarySystemFill) : Color(UIColor.secondarySystemFill)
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
            .overlay(
                shape.strokeBorder(
                    colorScheme == .dark
                        ? .clear
                        : (variant == .primary
                           ? .clear
                           : (variant == .neutral
                              ? AppTheme.hairlineBorder(for: colorScheme)
                              : foregroundColor.opacity(0.22))),
                    lineWidth: 0.67
                )
            )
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
            return AppTheme.readableTint(resolvedTint, for: colorScheme)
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
    @Environment(\.colorScheme) private var colorScheme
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
                    .foregroundColor(AppTheme.readableTint(.secondary, for: colorScheme))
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

struct ProgressCapsuleFillShape: Shape {
    var fraction: Double
    var minWidth: CGFloat

    var animatableData: Double {
        get { fraction }
        set { fraction = newValue }
    }

    func path(in rect: CGRect) -> Path {
        guard fraction > 0, rect.width > 0, rect.height > 0 else {
            return Path()
        }
        let clamped = min(1.0, max(0.0, fraction))
        let fillWidth = min(rect.width, max(minWidth, rect.width * clamped))
        let fillRect = CGRect(x: rect.minX, y: rect.minY, width: fillWidth, height: rect.height)
        return Path(roundedRect: fillRect, cornerRadius: rect.height / 2, style: .continuous)
    }
}

struct LinearProgressTrack: View {
    @Environment(\.colorScheme) private var colorScheme
    let progress: Double
    var tint: Color = .accentColor
    var height: CGFloat = 6

    private var clamped: Double {
        min(1.0, max(0.0, progress.isFinite ? progress : 0))
    }

    var body: some View {
        ZStack {
            Capsule()
                .fill(Color.primary.opacity(colorScheme == .dark ? 0.09 : 0.13))
            ProgressCapsuleFillShape(fraction: clamped, minWidth: height)
                .fill(
                    LinearGradient(
                        colors: [tint.opacity(0.85), tint],
                        startPoint: .leading,
                        endPoint: .trailing
                    )
                )
                .animation(.easeInOut(duration: 0.25), value: clamped)
        }
        .frame(height: height)
    }
}

// MARK: - Info Tooltip Badge

struct PopoverTooltipAdaptation: ViewModifier {
    func body(content: Content) -> some View {
        if #available(iOS 16.4, *) {
            content.presentationCompactAdaptation(.popover)
        } else {
            content
        }
    }
}

struct PopoverTooltipCard: View {
    let title: String
    let message: String
    var icon: String = "info.circle"
    var tint: Color = .secondary

    private var formattedMessage: String {
        var text = message.trimmingCharacters(in: .whitespacesAndNewlines)
        text = text.replacingOccurrences(of: "暂无可用节点：", with: "暂无可用节点：\n")
        text = text.replacingOccurrences(of: "暂无可用节点: ", with: "暂无可用节点:\n")
        text = text.replacingOccurrences(of: "；", with: "\n")
        text = text.replacingOccurrences(of: "; ", with: "\n")
        return text
    }

    private var useScrollableLayout: Bool {
        let lines = formattedMessage.split(separator: "\n", omittingEmptySubsequences: false).count
        return formattedMessage.count > 280 || lines > 9
    }

    private var tooltipHeader: some View {
        HStack(spacing: 5) {
            Image(systemName: icon)
                .font(.caption.weight(.semibold))
                .foregroundColor(tint == .secondary ? .blue : tint)
            Text(title)
                .font(.caption.weight(.semibold))
                .foregroundColor(.primary)
        }
    }

    private var tooltipMessageText: some View {
        Text(formattedMessage)
            .font(.caption)
            .foregroundColor(.secondary)
            .lineSpacing(3)
            .multilineTextAlignment(.leading)
            .fixedSize(horizontal: false, vertical: true)
            .frame(maxWidth: .infinity, alignment: .leading)
    }

    var body: some View {
        Group {
            if useScrollableLayout {
                VStack(alignment: .leading, spacing: 8) {
                    tooltipHeader
                    ScrollView(.vertical, showsIndicators: true) {
                        tooltipMessageText
                    }
                }
                .padding(14)
                .frame(width: 260, height: 220, alignment: .topLeading)
            } else {
                VStack(alignment: .leading, spacing: 6) {
                    tooltipHeader
                    tooltipMessageText
                }
                .padding(.horizontal, 14)
                .padding(.vertical, 14)
                .frame(width: 248, alignment: .leading)
                .fixedSize(horizontal: false, vertical: true)
            }
        }
        .modifier(PopoverTooltipAdaptation())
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
            return Color.primary.opacity(colorScheme == .dark ? 0.11 : 0.08)
        }
        return tint.opacity(colorScheme == .dark ? 0.16 : 0.13)
    }

    private var pillBorder: Color {
        if tint == .secondary {
            return AppTheme.hairlineBorder(for: colorScheme)
        }
        return AppTheme.readableTint(tint, for: colorScheme).opacity(colorScheme == .dark ? 0.30 : 0.32)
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
            .foregroundColor(AppTheme.readableTint(tint, for: colorScheme))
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
        .popover(isPresented: $isPresented, attachmentAnchor: .rect(.bounds), arrowEdge: .top) {
            PopoverTooltipCard(
                title: title,
                message: message,
                icon: icon,
                tint: tint
            )
        }
    }
}

struct HelpTooltipButton: View {
    let title: String
    let message: String
    var tint: Color = .secondary

    @State private var isPresented = false

    var body: some View {
        Button {
            HapticManager.selection()
            isPresented = true
        } label: {
            Image(systemName: "questionmark.circle")
                .font(.caption.weight(.medium))
                .foregroundColor(tint == .secondary ? .secondary : tint)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(title)
        .popover(isPresented: $isPresented, attachmentAnchor: .rect(.bounds), arrowEdge: .top) {
            PopoverTooltipCard(
                title: title,
                message: message,
                icon: "questionmark.circle",
                tint: tint
            )
        }
    }
}
