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

    private var currentSessionTabs: [TerminalTabItem] {
        tabs.filter { $0.session == selectedSession }
    }

    private var activeTab: TerminalTabItem? {
        guard let tab = tabs.first(where: { $0.id == activeTabKey }), tab.session == selectedSession else {
            return nil
        }
        return tab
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
                } else if let tab = activeTab {
                    VStack(spacing: 0) {
                        tabStripBar
                        Divider()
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
                    }
                } else {
                    emptyTerminalLaunchView
                }
            }
            .navigationTitle(selectedSessionObj?.isLocalNode == true ? "本机终端" : (activeSessions.isEmpty ? "实时终端" : "远程终端"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbarBackground(AppTheme.cardBackground, for: .tabBar)
            .toolbarBackground(.visible, for: .tabBar)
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
                ForEach(currentSessionTabs) { tab in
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
                        Button {
                            closeTab(tab)
                        } label: {
                            Image(systemName: "xmark")
                                .font(.system(size: 9, weight: .bold))
                                .foregroundColor(.secondary)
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
        .background(AppTheme.cardBackground)
    }

    private var emptyTerminalLaunchView: some View {
        RefreshableEmptyScrollView(onRefresh: { await store.refreshAll() }) {
            VStack(spacing: 14) {
                IconBadgeTile(icon: "terminal.fill", color: .accentColor, size: 52, cornerRadius: 14)

                Text("尚未连接终端")
                    .font(.headline)

                Text("选择目标算力节点后手动打开终端会话，进入页面或切换节点不会自动占用连接。")
                    .font(.subheadline)
                    .foregroundColor(.secondary)
                    .multilineTextAlignment(.center)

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
                    HStack(spacing: 8) {
                        Image(systemName: selectedSessionObj?.isLocalNode == true ? "desktopcomputer" : (selectedSessionObj?.isSSHNode == true ? "server.rack" : "cpu"))
                            .font(.subheadline.weight(.semibold))
                            .foregroundColor(selectedSessionObj.map { AccountColorPalette.color(for: $0.accountColor) } ?? .accentColor)
                        VStack(alignment: .leading, spacing: 1) {
                            Text(selectedSessionObj?.name ?? "请选择算力节点")
                                .font(.subheadline.weight(.medium))
                                .foregroundColor(.primary)
                                .lineLimit(1)
                            if let provider = selectedSessionObj?.providerDisplayName, !provider.isEmpty {
                                Text(provider)
                                    .font(.caption2)
                                    .foregroundColor(.secondary)
                                    .lineLimit(1)
                            }
                        }
                        Spacer()
                        Image(systemName: "chevron.up.chevron.down")
                            .font(.caption.weight(.semibold))
                            .foregroundColor(.secondary)
                    }
                    .padding(.horizontal, 12)
                    .padding(.vertical, 10)
                    .background(AppTheme.insetBackground)
                    .clipShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
                }
                .disabled(activeSessions.isEmpty)

                ActionPillButton(
                    title: "连接并打开终端",
                    icon: "terminal",
                    tint: .accentColor,
                    variant: .primary,
                    size: .regular,
                    fullWidth: true
                ) {
                    addNewTab()
                }
                .disabled(selectedSession.isEmpty)
            }
            .padding(20)
            .appCard(padding: 0)
            .padding(.horizontal, 16)
            .padding(.vertical, 24)
        }
        .background(AppTheme.canvasBackground)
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
        guard !activeSessions.isEmpty else {
            selectedSession = ""
            return
        }
        if selectedSession.isEmpty || !activeSessions.contains(where: { $0.apiKey == selectedSession }) {
            selectedSession = activeSessions[0].apiKey
            activeTabKey = tabs.first(where: { $0.session == selectedSession })?.id ?? ""
        }
    }

    private func switchSession(to sessionName: String) {
        selectedSession = sessionName
        activeTabKey = tabs.first(where: { $0.session == sessionName })?.id ?? ""
    }

    private func addNewTab() {
        guard !selectedSession.isEmpty else { return }
        let existingIds = Set(currentSessionTabs.map(\.tabId))
        let item: TerminalTabItem
        if !existingIds.contains("main") {
            item = TerminalTabItem(id: "\(selectedSession)::main", title: "主终端", session: selectedSession, tabId: "main")
        } else {
            var idx = 2
            while existingIds.contains("tab\(idx)") {
                idx += 1
            }
            let tabId = "tab\(idx)"
            item = TerminalTabItem(id: "\(selectedSession)::\(tabId)", title: "终端 \(idx)", session: selectedSession, tabId: tabId)
        }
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
                .background(Color(red: 0.008, green: 0.024, blue: 0.090), ignoresSafeAreaEdges: [])
            Divider()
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
