import Foundation

enum TerminalConnectionState: Equatable {
    case disconnected
    case connecting
    case connected
    case error(String)

    var label: String {
        switch self {
        case .disconnected: return "未连接"
        case .connecting: return "连接中..."
        case .connected: return "已连接"
        case .error(let msg): return msg
        }
    }
}

final class TerminalWebSocketClient: NSObject {
    private var webSocketTask: URLSessionWebSocketTask?
    private var session: URLSession?
    private var pingTimer: Timer?
    private var isClosing = false

    var onOutput: ((Data) -> Void)?
    var onStateChange: ((TerminalConnectionState) -> Void)?

    func connect(url: URL) {
        disconnect(silent: true)
        isClosing = false
        notifyState(.connecting)

        let config = URLSessionConfiguration.default
        config.waitsForConnectivity = false
        let urlSession = URLSession(configuration: config)
        self.session = urlSession

        let task = urlSession.webSocketTask(with: url)
        task.maximumMessageSize = 4 * 1024 * 1024
        self.webSocketTask = task
        task.resume()

        notifyState(.connected)
        startPingTimer()
        receiveLoop(for: task)
    }

    func disconnect(silent: Bool = false) {
        isClosing = true
        pingTimer?.invalidate()
        pingTimer = nil
        webSocketTask?.cancel(with: .normalClosure, reason: nil)
        webSocketTask = nil
        session?.invalidateAndCancel()
        session = nil
        if !silent {
            notifyState(.disconnected)
        }
    }

    func sendBytes(_ bytes: [UInt8]) {
        guard let task = webSocketTask, !bytes.isEmpty else { return }
        if let str = String(bytes: bytes, encoding: .utf8) {
            sendControl(["type": "input", "data": str], on: task)
        } else {
            task.send(.data(Data(bytes))) { _ in }
        }
    }

    func sendText(_ text: String) {
        guard let task = webSocketTask, !text.isEmpty else { return }
        sendControl(["type": "input", "data": text], on: task)
    }

    func sendResize(cols: Int, rows: Int) {
        guard let task = webSocketTask, cols > 0, rows > 0 else { return }
        let payload: [String: Any] = ["type": "resize", "cols": cols, "rows": rows]
        if let data = try? JSONSerialization.data(withJSONObject: payload),
           let json = String(data: data, encoding: .utf8) {
            task.send(.string(json)) { _ in }
        }
    }

    private func sendControl(_ dict: [String: Any], on task: URLSessionWebSocketTask) {
        guard let data = try? JSONSerialization.data(withJSONObject: dict),
              let json = String(data: data, encoding: .utf8) else { return }
        task.send(.string(json)) { _ in }
    }

    private func startPingTimer() {
        DispatchQueue.main.async { [weak self] in
            self?.pingTimer?.invalidate()
            self?.pingTimer = Timer.scheduledTimer(withTimeInterval: 25, repeats: true) { [weak self] _ in
                guard let self = self, let task = self.webSocketTask else { return }
                task.send(.string(#"{"type":"ping"}"#)) { _ in }
            }
        }
    }

    private func receiveLoop(for task: URLSessionWebSocketTask) {
        task.receive { [weak self] result in
            guard let self = self else { return }
            switch result {
            case .success(let message):
                switch message {
                case .data(let data):
                    DispatchQueue.main.async {
                        self.onOutput?(data)
                    }
                case .string(let text):
                    if let data = text.data(using: .utf8) {
                        DispatchQueue.main.async {
                            self.onOutput?(data)
                        }
                    }
                @unknown default:
                    break
                }
                self.receiveLoop(for: task)

            case .failure(let error):
                if self.isClosing { return }
                self.pingTimer?.invalidate()
                self.pingTimer = nil
                self.notifyState(.error(error.localizedDescription))
            }
        }
    }

    private func notifyState(_ state: TerminalConnectionState) {
        DispatchQueue.main.async { [weak self] in
            self?.onStateChange?(state)
        }
    }
}
