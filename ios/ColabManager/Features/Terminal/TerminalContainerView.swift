import SwiftUI

struct SafariURLItem: Identifiable {
    let id = UUID()
    let url: URL
}

struct TerminalTabItem: Identifiable, Equatable {
    let id: String
    var title: String
    let session: String
    let tabId: String
}

struct TerminalContainerView: View {
    @EnvironmentObject private var store: AppStore

    @State private var selectedSession: String = ""
    @State private var tabs: [TerminalTabItem] = []
    @State private var activeTabKey: String = ""
    @State private var controllers: [String: TerminalController] = [:]
    @State private var showQuickCommands = false
    @State private var safariItem: SafariURLItem?

    private var activeSessions: [SessionInfo] {
        store.filteredActiveSessions
    }

    private var selectedSessionObj: SessionInfo? {
        activeSessions.first(where: { $0.apiKey == selectedSession })
    }

    private var activeTab: TerminalTabItem? {
        tabs.first(where: { $0.id == activeTabKey })
    }

    private var activeController: TerminalController? {
        guard let tab = activeTab else { return nil }
        return controller(for: tab)
    }

    var body: some View {
        NavigationStack {
            Group {
                if activeSessions.isEmpty {
                    RefreshableEmptyScrollView(onRefresh: { await store.refreshAll() }) {
                        NodeRequiredEmptyStateView(
                            icon: "terminal",
                            title: "没有可连接的算力节点",
                            message: "请先通过向导接入本机 GPU、SSH 服务器或 Colab 实例，随后即可通过原生终端交互并支持 tmux 断线保活。"
                        )
                    }
                    .background(AppTheme.canvasBackground)
                } else {
                    VStack(spacing: 0) {
                        tabStripBar
                        Divider()
                        if let tab = activeTab {
                            let ctrl = controller(for: tab)
                            TerminalPaneHost(
                                controller: ctrl,
                                fontSize: store.preferences.terminalFontSize,
                                onReconnect: {
                                    ctrl.connect(api: store.api, session: tab.session, tabId: tab.tabId, force: true)
                                },
                                onOpenQuickCommands: { showQuickCommands = true }
                            )
                            .id(tab.id)
                            .onAppear {
                                ctrl.onOpenLink = { url in safariItem = SafariURLItem(url: url) }
                                ctrl.onCopyClipboard = { _ in
                                    store.showToast(.info, title: "已复制终端选区")
                                }
                                ctrl.connect(api: store.api, session: tab.session, tabId: tab.tabId, force: false)
                            }
                        } else {
                            Spacer()
                            ProgressView()
                            Spacer()
                        }
                    }
                }
            }
            .navigationTitle(selectedSessionObj?.isLocalNode == true ? "本机终端" : (activeSessions.isEmpty ? "实时终端" : "远程终端"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .navigationBarLeading) {
                    deviceMenu
                }
                ToolbarItemGroup(placement: .navigationBarTrailing) {
                    if let ctrl = activeController {
                        Button {
                            showQuickCommands = true
                        } label: {
                            Image(systemName: "bolt.horizontal.circle")
                        }
                        Menu {
                            Button {
                                if let tab = activeTab {
                                    ctrl.connect(api: store.api, session: tab.session, tabId: tab.tabId, force: true)
                                }
                            } label: {
                                Label("重新连接", systemImage: "arrow.clockwise")
                            }
                            Button {
                                ctrl.focusTerminal()
                            } label: {
                                Label("呼出键盘", systemImage: "keyboard")
                            }
                            Divider()
                            Button {
                                store.preferences.terminalFontSize = min(22, store.preferences.terminalFontSize + 1)
                            } label: {
                                Label("增大字号", systemImage: "textformat.size.larger")
                            }
                            Button {
                                store.preferences.terminalFontSize = max(9, store.preferences.terminalFontSize - 1)
                            } label: {
                                Label("减小字号", systemImage: "textformat.size.smaller")
                            }
                        } label: {
                            Image(systemName: "ellipsis.circle")
                        }
                    }
                }
            }
            .onAppear {
                handlePendingOrInitialSession()
            }
            .onChange(of: store.pendingTerminalAttach) { req in
                if let req = req {
                    attachRequest(req)
                }
            }
            .onChange(of: store.sessions) { _ in
                syncSessions()
            }
            .sheet(isPresented: $showQuickCommands) {
                quickCommandsSheet
            }
            .sheet(item: $safariItem) { item in
                SafariView(url: item.url).ignoresSafeArea()
            }
        }
    }

    private var deviceMenu: some View {
        Menu {
            ForEach(activeSessions) { sess in
                Button {
                    switchSession(to: sess.apiKey)
                } label: {
                    HStack {
                        Text(sess.selectorLabel(in: activeSessions))
                        if sess.apiKey == selectedSession {
                            Image(systemName: "checkmark")
                        }
                    }
                }
            }
        } label: {
            ToolbarPillLabel(
                icon: selectedSessionObj?.isLocalNode == true ? "desktopcomputer" : (selectedSessionObj?.isSSHNode == true ? "server.rack" : "cpu"),
                iconColor: selectedSessionObj.map { AccountColorPalette.color(for: $0.accountColor) } ?? .accentColor,
                text: selectedSessionObj?.name ?? (selectedSession.isEmpty ? "节点" : selectedSession),
                subtitle: selectedSessionObj?.providerDisplayName,
                subtitleColor: selectedSessionObj.map { AccountColorPalette.color(for: $0.accountColor) } ?? .secondary
            )
        }
        .disabled(activeSessions.isEmpty)
    }

    private var tabStripBar: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                ForEach(tabs.filter { $0.session == selectedSession }) { tab in
                    let isSelected = tab.id == activeTabKey
                    HStack(spacing: 6) {
                        Button {
                            activeTabKey = tab.id
                        } label: {
                            Text(tab.title)
                                .font(.caption.weight(isSelected ? .semibold : .regular))
                                .foregroundColor(isSelected ? .primary : .secondary)
                                .lineLimit(1)
                        }
                        if tabs.filter({ $0.session == selectedSession }).count > 1 {
                            Button {
                                closeTab(tab)
                            } label: {
                                Image(systemName: "xmark")
                                    .font(.system(size: 9, weight: .bold))
                                    .foregroundColor(.secondary)
                            }
                        }
                    }
                    .padding(.horizontal, 10)
                    .padding(.vertical, 6)
                    .background(isSelected ? Color.accentColor.opacity(0.18) : Color.secondary.opacity(0.1))
                    .clipShape(Capsule())
                    .overlay(
                        Capsule()
                            .strokeBorder(isSelected ? Color.accentColor.opacity(0.35) : Color.clear, lineWidth: 0.6)
                    )
                    .fixedSize(horizontal: true, vertical: false)
                }

                Button {
                    addNewTab()
                } label: {
                    Image(systemName: "plus")
                        .font(.caption.weight(.bold))
                        .padding(6)
                        .background(Color.secondary.opacity(0.12))
                        .clipShape(Circle())
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 8)
        }
    }

    private var quickCommandsSheet: some View {
        let workDir = selectedSessionObj?.effectiveWorkDir ?? "/content"
        let commands: [(String, String)] = [
            ("GPU 状态 (nvidia-smi)", "nvidia-smi\n"),
            ("实时监控 GPU", "watch -n 1 nvidia-smi\n"),
            ("查看 Tmux 会话", "tmux ls\n"),
            ("查看磁盘空间", "df -h\n"),
            ("查看内存占用", "free -h\n"),
            ("查看工作目录 (\(workDir))", "ls -lah \(workDir)\n")
        ]
        return NavigationStack {
            List {
                ForEach(commands, id: \.0) { title, cmd in
                    Button {
                        activeController?.sendText(cmd)
                        showQuickCommands = false
                    } label: {
                        VStack(alignment: .leading, spacing: 3) {
                            Text(title)
                                .font(.subheadline.weight(.medium))
                            Text(cmd.trimmingCharacters(in: .newlines))
                                .font(.caption.monospaced())
                                .foregroundColor(.secondary)
                        }
                    }
                }
            }
            .navigationTitle("快捷指令")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { showQuickCommands = false }
                }
            }
        }
        .presentationDetents([.medium])
    }

    private func controller(for tab: TerminalTabItem) -> TerminalController {
        if let existing = controllers[tab.id] {
            return existing
        }
        let c = TerminalController()
        DispatchQueue.main.async {
            if self.controllers[tab.id] == nil {
                self.controllers[tab.id] = c
            }
        }
        return c
    }

    private func handlePendingOrInitialSession() {
        if let req = store.pendingTerminalAttach {
            attachRequest(req)
            return
        }
        syncSessions()
    }

    private func syncSessions() {
        guard !activeSessions.isEmpty else { return }
        if selectedSession.isEmpty || !activeSessions.contains(where: { $0.apiKey == selectedSession }) {
            switchSession(to: activeSessions[0].apiKey)
        }
    }

    private func switchSession(to sessionName: String) {
        selectedSession = sessionName
        if let existing = tabs.first(where: { $0.session == sessionName }) {
            activeTabKey = existing.id
        } else {
            let item = TerminalTabItem(id: "\(sessionName)::main", title: "主终端", session: sessionName, tabId: "main")
            tabs.append(item)
            activeTabKey = item.id
        }
    }

    private func addNewTab() {
        guard !selectedSession.isEmpty else { return }
        let count = tabs.filter { $0.session == selectedSession }.count + 1
        let tabId = "tab\(count)"
        let item = TerminalTabItem(id: "\(selectedSession)::\(tabId)", title: "终端 \(count)", session: selectedSession, tabId: tabId)
        tabs.append(item)
        activeTabKey = item.id
    }

    private func closeTab(_ tab: TerminalTabItem) {
        controllers[tab.id]?.disconnect()
        controllers.removeValue(forKey: tab.id)
        tabs.removeAll { $0.id == tab.id }
        if activeTabKey == tab.id {
            activeTabKey = tabs.first(where: { $0.session == selectedSession })?.id ?? ""
        }
    }

    private func attachRequest(_ req: TerminalAttachRequest) {
        store.pendingTerminalAttach = nil
        selectedSession = req.session
        let key = "\(req.session)::\(req.tabId)"
        if !tabs.contains(where: { $0.id == key }) {
            tabs.append(TerminalTabItem(id: key, title: req.title, session: req.session, tabId: req.tabId))
        }
        activeTabKey = key
    }
}

private struct TerminalPaneHost: View {
    @ObservedObject var controller: TerminalController
    let fontSize: Double
    let onReconnect: () -> Void
    let onOpenQuickCommands: () -> Void

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                Circle()
                    .fill(statusColor)
                    .frame(width: 8, height: 8)
                Text(controller.connectionState.label)
                    .font(.caption)
                    .foregroundColor(.secondary)
                    .lineLimit(1)
                Spacer()
                if case .error = controller.connectionState {
                    Button("重连", action: onReconnect)
                        .font(.caption.weight(.semibold))
                } else if controller.connectionState == .disconnected {
                    Button("连接", action: onReconnect)
                        .font(.caption.weight(.semibold))
                }
                Button(action: onOpenQuickCommands) {
                    Text("快捷命令")
                        .font(.caption)
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 6)
            .background(Color(UIColor.secondarySystemBackground))

            SwiftTermRepresentable(controller: controller, fontSize: fontSize)
                .background(Color(red: 0.008, green: 0.024, blue: 0.090))
        }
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
