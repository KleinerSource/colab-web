import SwiftUI
import UIKit

/// Anchors the enclosing `UIScrollView` so vertical pull-to-refresh always bounces,
/// including on short/empty content and on iOS 16.0–16.3 where `.scrollBounceBehavior` is unavailable.
struct AlwaysBounceVerticalAnchor: View {
    var body: some View {
        if #available(iOS 16.4, *) {
            EmptyView()
        } else {
            LegacyAlwaysBounceVerticalAnchor()
        }
    }
}

private struct LegacyAlwaysBounceVerticalAnchor: UIViewRepresentable {
    func makeUIView(context: Context) -> AnchorView {
        AnchorView()
    }

    func updateUIView(_ uiView: AnchorView, context: Context) {
        uiView.configureEnclosingScrollView()
    }

    final class AnchorView: UIView {
        private weak var configuredScrollView: UIScrollView?

        override init(frame: CGRect) {
            super.init(frame: frame)
            backgroundColor = .clear
            isUserInteractionEnabled = false
        }

        @available(*, unavailable)
        required init?(coder: NSCoder) {
            fatalError("init(coder:) has not been implemented")
        }

        override func didMoveToWindow() {
            super.didMoveToWindow()
            configureEnclosingScrollView()
        }

        override func layoutSubviews() {
            super.layoutSubviews()
            configureEnclosingScrollView()
        }

        func configureEnclosingScrollView() {
            if let existing = configuredScrollView, existing.bounces && existing.alwaysBounceVertical {
                return
            }
            var cursor = superview
            while let view = cursor {
                if let scrollView = view as? UIScrollView {
                    if !scrollView.bounces {
                        scrollView.bounces = true
                    }
                    if !scrollView.alwaysBounceVertical {
                        scrollView.alwaysBounceVertical = true
                    }
                    configuredScrollView = scrollView
                    break
                }
                cursor = view.superview
            }
        }
    }
}

extension View {
    /// Ensures vertical scroll views always bounce, enabling pull-to-refresh even on short content.
    @ViewBuilder
    func alwaysBounceVertically() -> some View {
        if #available(iOS 16.4, *) {
            scrollBounceBehavior(.always, axes: .vertical)
        } else {
            self
        }
    }

    /// Attaches `.refreshable` backed by an unstructured main-actor task so SwiftUI redraws
    /// cannot cancel in-flight refreshes mid-pull, and guarantees a minimum settle window.
    func reliableRefreshable(
        minDuration: TimeInterval = 0.25,
        action: @escaping @MainActor () async -> Void
    ) -> some View {
        refreshable {
            let start = Date()
            await Task { @MainActor in
                await action()
            }.value
            let elapsed = Date().timeIntervalSince(start)
            if elapsed < minDuration {
                let remainingNs = UInt64((minDuration - elapsed) * 1_000_000_000)
                try? await Task.sleep(nanoseconds: remainingNs)
            }
        }
    }
}

/// Full-height scrollable container for empty or error states so pull-to-refresh works consistently.
struct RefreshableEmptyScrollView<Content: View>: View {
    let onRefresh: @MainActor () async -> Void
    @ViewBuilder let content: () -> Content

    var body: some View {
        GeometryReader { proxy in
            ScrollView {
                VStack(spacing: 0) {
                    content()
                }
                .frame(maxWidth: .infinity, minHeight: max(1, proxy.size.height + 1))
                .background(AlwaysBounceVerticalAnchor())
            }
            .alwaysBounceVertically()
            .reliableRefreshable(action: onRefresh)
        }
    }
}
