import SwiftTerm
import SwiftUI
import UIKit

final class TerminalController: ObservableObject {
    @Published var connectionState: TerminalConnectionState = .disconnected
    @Published var terminalTitle: String = ""

    private let wsClient = TerminalWebSocketClient()
    fileprivate weak var terminalView: TerminalView?
    fileprivate weak var accessoryBar: TerminalAccessoryBar?
    private var currentCols: Int = 80
    private var currentRows: Int = 24
    private var connectedURL: URL?

    var onOpenLink: ((URL) -> Void)?
    var onCopyClipboard: ((String) -> Void)?
    var onConnectionStateChange: ((TerminalConnectionState) -> Void)?

    init() {
        wsClient.onStateChange = { [weak self] state in
            self?.connectionState = state
            self?.onConnectionStateChange?(state)
        }
        wsClient.onOutput = { [weak self] data in
            guard let self = self, let tv = self.terminalView else { return }
            let slice = ArraySlice([UInt8](data))
            tv.feed(byteArray: slice)
        }
    }

    func connect(api: APIClient, session: String, tabId: String, force: Bool = false) {
        let cols = max(20, currentCols)
        let rows = max(10, currentRows)
        guard let url = try? api.terminalWebSocketURL(session: session, cols: cols, rows: rows, autoKey: true, tabId: tabId) else {
            connectionState = .error("无法构建终端 WebSocket URL")
            onConnectionStateChange?(connectionState)
            return
        }
        if !force, connectedURL == url, connectionState == .connected || connectionState == .connecting {
            return
        }
        connectedURL = url
        wsClient.connect(url: url)
    }

    func disconnect() {
        connectedURL = nil
        wsClient.disconnect(silent: false)
    }

    func sendText(_ text: String) {
        wsClient.sendText(text)
    }

    func sendBytes(_ bytes: [UInt8]) {
        wsClient.sendBytes(bytes)
    }

    func sendResize(cols: Int, rows: Int) {
        currentCols = cols
        currentRows = rows
        wsClient.sendResize(cols: cols, rows: rows)
    }

    func focusTerminal() {
        terminalView?.becomeFirstResponder()
    }
}

struct SwiftTermRepresentable: UIViewRepresentable {
    @ObservedObject var controller: TerminalController
    let fontSize: Double

    func makeCoordinator() -> Coordinator {
        Coordinator(controller: controller)
    }

    func makeUIView(context: Context) -> TerminalView {
        let font = UIFont.monospacedSystemFont(ofSize: CGFloat(fontSize), weight: .regular)
        let tv = TerminalView(frame: .zero, font: font)
        tv.terminalDelegate = context.coordinator
        tv.nativeBackgroundColor = UIColor(red: 0.008, green: 0.024, blue: 0.090, alpha: 1.0) // #020617
        tv.nativeForegroundColor = UIColor(red: 0.886, green: 0.910, blue: 0.941, alpha: 1.0) // #e2e8f0
        tv.caretColor = UIColor(red: 0.961, green: 0.620, blue: 0.043, alpha: 1.0) // #f59e0b
        tv.backgroundColor = tv.nativeBackgroundColor
        tv.autocapitalizationType = .none
        tv.autocorrectionType = .no
        tv.spellCheckingType = .no
        tv.smartQuotesType = .no
        tv.smartDashesType = .no

        let accessory = TerminalAccessoryBar()
        accessory.onSendBytes = { [weak controller] bytes in
            controller?.sendBytes(bytes)
        }
        accessory.onToggleControl = { [weak tv] enabled in
            tv?.controlModifier = enabled
        }
        accessory.onPaste = { [weak controller] in
            if let text = UIPasteboard.general.string, !text.isEmpty {
                controller?.sendText(text)
            }
        }
        accessory.onDismissKeyboard = { [weak tv] in
            tv?.resignFirstResponder()
        }
        tv.inputAccessoryView = accessory

        controller.terminalView = tv
        controller.accessoryBar = accessory
        return tv
    }

    func updateUIView(_ uiView: TerminalView, context: Context) {
        let targetFont = UIFont.monospacedSystemFont(ofSize: CGFloat(fontSize), weight: .regular)
        if abs(uiView.font.pointSize - targetFont.pointSize) > 0.1 {
            uiView.font = targetFont
        }
    }

    final class Coordinator: NSObject, TerminalViewDelegate {
        let controller: TerminalController

        init(controller: TerminalController) {
            self.controller = controller
        }

        func sizeChanged(source: TerminalView, newCols: Int, newRows: Int) {
            controller.sendResize(cols: newCols, rows: newRows)
        }

        func setTerminalTitle(source: TerminalView, title: String) {
            DispatchQueue.main.async {
                self.controller.terminalTitle = title
            }
        }

        func hostCurrentDirectoryUpdate(source: TerminalView, directory: String?) {}

        func send(source: TerminalView, data: ArraySlice<UInt8>) {
            let bytes = Array(data)
            controller.sendBytes(bytes)
            if source.controlModifier {
                DispatchQueue.main.async {
                    source.controlModifier = false
                    self.controller.accessoryBar?.resetControlModifier()
                }
            }
        }

        func scrolled(source: TerminalView, position: Double) {}

        func requestOpenLink(source: TerminalView, link: String, params: [String: String]) {
            if let url = URL(string: link), url.scheme == "http" || url.scheme == "https" {
                DispatchQueue.main.async {
                    self.controller.onOpenLink?(url)
                }
            }
        }

        func bell(source: TerminalView) {
            DispatchQueue.main.async {
                HapticManager.impact(.light)
            }
        }

        func clipboardCopy(source: TerminalView, content: Data) {
            if let str = String(data: content, encoding: .utf8) {
                UIPasteboard.general.string = str
                DispatchQueue.main.async {
                    self.controller.onCopyClipboard?(str)
                }
            }
        }

        func clipboardRead(source: TerminalView) -> Data? {
            UIPasteboard.general.string?.data(using: .utf8)
        }

        func iTermContent(source: TerminalView, content: ArraySlice<UInt8>) {}

        func rangeChanged(source: TerminalView, startY: Int, endY: Int) {}
    }
}
