import SwiftUI

struct TerminalModalTarget: Identifiable, Equatable {
    let id = UUID()
    let session: String
    let tabId: String
    let title: String
    var subtitle: String? = nil
    var defaultPath: String? = nil
}

private enum ModalPaneLayout: String, CaseIterable, Identifiable {
    case split = "分屏"
    case terminal = "终端"
    case files = "文件"

    var id: String { rawValue }
}

struct TerminalModalSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss
    @Environment(\.horizontalSizeClass) private var hSizeClass

    let target: TerminalModalTarget
    var onConnected: (() -> Void)? = nil
    var onOpenInFullTab: ((String, String, String) -> Void)? = nil

    @StateObject private var controller = TerminalController()
    @State private var layout: ModalPaneLayout = .split
    @State private var safariItem: SafariURLItem?
    @State private var notifiedConnected = false

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                controlStrip
                Divider()
                splitContent
            }
            .navigationTitle(target.title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
                ToolbarItemGroup(placement: .navigationBarTrailing) {
                    if layout != .files {
                        Button {
                            controller.focusTerminal()
                        } label: {
                            Image(systemName: "keyboard")
                        }
                        .accessibilityLabel("呼出键盘")
                    }
                    if let onOpenInFullTab {
                        Button("全屏终端") {
                            let s = target.session
                            let tid = target.tabId
                            let title = target.title
                            dismiss()
                            onOpenInFullTab(s, tid, title)
                        }
                        .font(.subheadline)
                    }
                }
            }
            .onAppear {
                controller.onOpenLink = { url in safariItem = SafariURLItem(url: url) }
                controller.onCopyClipboard = { _ in
                    store.showToast(.info, title: "已复制终端选区")
                }
                controller.connect(api: store.api, session: target.session, tabId: target.tabId, force: false)
            }
            .onChange(of: controller.connectionState) { state in
                if state == .connected && !notifiedConnected {
                    notifiedConnected = true
                    onConnected?()
                }
            }
            .onDisappear {
                controller.disconnect()
            }
            .sheet(item: $safariItem) { item in
                SafariView(url: item.url).ignoresSafeArea()
            }
        }
        .interactiveDismissDisabled(true)
    }

    private var controlStrip: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                HStack(spacing: 5) {
                    Circle()
                        .fill(statusColor)
                        .frame(width: 7, height: 7)
                    Text(controller.connectionState.label)
                        .font(.caption2.weight(.medium))
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                }

                Text(target.tabId)
                    .font(.caption2.monospaced())
                    .padding(.horizontal, 6)
                    .padding(.vertical, 2)
                    .background(AppTheme.insetBackground)
                    .clipShape(Capsule())

                Divider().frame(height: 14)

                Button {
                    controller.sendBytes([0x03])
                } label: {
                    let shape = RoundedRectangle(cornerRadius: 7, style: .continuous)
                    Text("Ctrl+C")
                        .font(.caption2.monospaced().weight(.semibold))
                        .padding(.horizontal, 8)
                        .padding(.vertical, 4)
                        .background(Color.red.opacity(0.14))
                        .foregroundColor(.red)
                        .clipShape(shape)
                        .overlay(
                            shape.strokeBorder(Color.red.opacity(0.32), lineWidth: 0.75)
                        )
                }
                .disabled(controller.connectionState != .connected)

                Button {
                    controller.sendText("y\n")
                } label: {
                    let shape = RoundedRectangle(cornerRadius: 7, style: .continuous)
                    Text("发送 y")
                        .font(.caption2.weight(.semibold))
                        .padding(.horizontal, 8)
                        .padding(.vertical, 4)
                        .background(Color.orange.opacity(0.15))
                        .foregroundColor(.orange)
                        .clipShape(shape)
                        .overlay(
                            shape.strokeBorder(Color.orange.opacity(0.32), lineWidth: 0.75)
                        )
                }
                .disabled(controller.connectionState != .connected)

                Button {
                    controller.connect(api: store.api, session: target.session, tabId: target.tabId, force: true)
                } label: {
                    let shape = RoundedRectangle(cornerRadius: 7, style: .continuous)
                    Label("重连", systemImage: "arrow.clockwise")
                        .font(.caption2.weight(.medium))
                        .padding(.horizontal, 8)
                        .padding(.vertical, 4)
                        .background(Color.secondary.opacity(0.14))
                        .foregroundColor(.primary)
                        .clipShape(shape)
                        .overlay(
                            shape.strokeBorder(Color.primary.opacity(0.14), lineWidth: 0.75)
                        )
                }

                Picker("布局", selection: $layout) {
                    ForEach(ModalPaneLayout.allCases) { mode in
                        Text(mode.rawValue).tag(mode)
                    }
                }
                .pickerStyle(.segmented)
                .frame(width: 156)
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 7)
        }
        .background(Color(UIColor.secondarySystemBackground))
    }

    @ViewBuilder
    private var splitContent: some View {
        let terminalView = SwiftTermRepresentable(
            controller: controller,
            fontSize: store.preferences.terminalFontSize
        )
        .background(Color(red: 0.008, green: 0.024, blue: 0.090), ignoresSafeAreaEdges: [])

        let filesView = FileManagerView(
            initialSession: target.session,
            embedded: true,
            defaultPath: target.defaultPath,
            onSendToTerminal: sendToTerminal
        )
        .environmentObject(store)

        if hSizeClass == .regular {
            HStack(spacing: 0) {
                terminalView
                    .frame(
                        width: layout == .files ? 0 : nil,
                        height: layout == .files ? 0 : nil
                    )
                    .frame(maxWidth: layout == .files ? 0 : .infinity, maxHeight: layout == .files ? 0 : .infinity)
                    .opacity(layout == .files ? 0 : 1)
                    .clipped()
                    .allowsHitTesting(layout != .files)

                if layout != .terminal {
                    if layout == .split {
                        Divider()
                    }
                    filesView
                        .frame(width: layout == .split ? 380 : nil)
                        .frame(maxWidth: layout == .files ? .infinity : 380, maxHeight: .infinity)
                }
            }
        } else {
            VStack(spacing: 0) {
                terminalView
                    .frame(
                        maxWidth: layout == .files ? 0 : .infinity,
                        maxHeight: layout == .files ? 0 : .infinity
                    )
                    .opacity(layout == .files ? 0 : 1)
                    .clipped()
                    .allowsHitTesting(layout != .files)

                if layout != .terminal {
                    if layout == .split {
                        Divider()
                    }
                    filesView
                        .frame(height: layout == .split ? 290 : nil)
                        .frame(maxWidth: .infinity, maxHeight: layout == .files ? .infinity : 290)
                }
            }
        }
    }

    private func sendToTerminal(_ text: String) {
        guard controller.connectionState == .connected else {
            store.showToast(.warning, title: "终端尚未连接，无法发送指令")
            return
        }
        controller.sendText(text)
        controller.focusTerminal()
    }

    private var statusColor: Color {
        switch controller.connectionState {
        case .connected: return .green
        case .connecting: return .orange
        case .disconnected: return .gray
        case .error: return .red
        }
    }
}
