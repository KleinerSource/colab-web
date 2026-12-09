import Combine
import SwiftUI

struct NodeRunningJasnaInfo {
    let isRunning: Bool
    let count: Int
    let titles: [String]

    var warningMessage: String {
        var lines = ["检测到当前节点仍有 \(count) 个 Jasna 任务正在运行中！"]
        if !titles.isEmpty {
            let preview = titles.prefix(3).map { "• \($0)" }
            lines.append(contentsOf: preview)
            if titles.count > 3 {
                lines.append("• ... 等共 \(titles.count) 个任务")
            }
        }
        lines.append("强制停止并释放 Colab 将立即中断推理、合成或上传进度，并丢失未保存的容器数据。是否确定仍要继续释放？")
        return lines.joined(separator: "\n")
    }
}

enum SetupWizardSource: String, Identifiable {
    case local
    case ssh
    case colab

    var id: String { rawValue }
}

struct TerminalAttachRequest: Identifiable, Equatable {
    let id = UUID()
    let session: String
    let tabId: String
    let title: String
}

struct FileManagerOpenRequest: Equatable {
    let id = UUID()
    let session: String
    let source: FileManagerSource
}

struct ToastMessage: Identifiable, Equatable {
    enum Kind {
        case info
        case success
        case warning
        case error
    }

    let id = UUID()
    let kind: Kind
    let title: String
    let detail: String?
    let opensLogCenter: Bool

    init(kind: Kind, title: String, detail: String? = nil, opensLogCenter: Bool = false) {
        self.kind = kind
        self.title = title
        self.detail = detail
        self.opensLogCenter = opensLogCenter
    }
}

@MainActor
final class AppStore: ObservableObject {
    @Published var profileStore: ServerProfileStore
    @Published var preferences: AppPreferences
    let api: APIClient

    @Published var isConnected: Bool = false
    @Published var isAuthenticated: Bool = false
    @Published var isConnecting: Bool = false
    @Published var connectionError: String?

    @Published var health: HealthInfo?
    @Published var accounts: [AccountSummary] = []
    @Published var defaultAccountId: String = "default"
    @Published var localNodeConfig: LocalNodeConfig?
    @Published var localNodeSupported: Bool = false
    @Published var sshNodes: [SSHNodeConfig] = []
    @Published var selectedAccountFilter: String = UserDefaults.standard.string(forKey: "colab.selectedAccountFilter") ?? "all" {
        didSet {
            UserDefaults.standard.set(selectedAccountFilter, forKey: "colab.selectedAccountFilter")
        }
    }
    @Published var usage: UsageInfo?
    @Published var usageError: String?
    @Published var whoami: WhoAmIInfo?
    @Published var whoamiAccounts: [WhoAmIInfo] = []
    @Published var sessions: [SessionInfo] = []
    @Published var jobs: [Job] = []
    @Published var taskPool: TaskPoolSnapshot? = nil
    @Published var jasnaKeys: JasnaKeysSnapshot? = nil
    @Published var isRefreshing: Bool = false

    @Published var selectedTab: AppTab = .dashboard
    @Published var showTabOrderEditor: Bool = false
    @Published var pendingMoreDestination: AppTab? = nil
    @Published var showCreateDeviceSheet: Bool = false
    @Published var createDeviceTargetAccountId: String? = nil
    @Published var showSetupWizard: Bool = false
    @Published var setupWizardInitialSource: SetupWizardSource? = nil
    @Published var setupWizardAutoOpened: Bool = false
    @Published var hasCompletedInitialLoad: Bool = false
    @Published var pendingTerminalAttach: TerminalAttachRequest?
    @Published var pendingFileManagerOpen: FileManagerOpenRequest?
    @Published private(set) var connectedTerminalTabIds: Set<String> = []
    @Published var activatingJasnaSessions: Set<String> = []
    @Published var jasnaActivationRevision: Int = 0
    @Published var selectedSessionForJasna: String?
    @Published var toast: ToastMessage?
    @Published var globalStreamConnected: Bool = false

    @Published var recentLogs: [ActivityLogEntry] = []
    @Published var latestLogSeq: Int64 = 0
    @Published var lastReadLogSeq: Int64 = 0
    @Published var readLogSeqs: Set<Int64> = []
    @Published var showLogCenterSheet: Bool = false
    @Published var logCenterInitialMode: String? = nil
    @Published var logsClearedTick: Int = 0

    @Published var availableUpdate: AppUpdateRelease?
    @Published var latestCheckedRelease: AppUpdateRelease?
    @Published var isCheckingAppUpdate: Bool = false
    @Published var appUpdateError: String?
    @Published var showAppUpdateSheet: Bool = false
    @Published var colabRuntimeHoursPro: Double = SessionRuntimeStats.standardColabRuntimeHours
    @Published var colabRuntimeHoursProPlus: Double = SessionRuntimeStats.proPlusColabRuntimeHours
    @Published var colabBlockStopWhenJasnaRunning: Bool = false

    private var autoRefreshTask: Task<Void, Never>?
    private var globalStreamTask: Task<Void, Never>?
    private var toastDismissTask: Task<Void, Never>?
    private var activeRefreshTask: Task<Void, Never>?
    private var activeRefreshForcedWhoami: Bool = false
    private var prevNewJobStatuses: [String: String] = [:]
    private var pendingMarkReadSeq: Int64 = 0
    private var pendingSingleReadSeqs: Set<Int64> = []

    init() {
        let profiles = ServerProfileStore()
        let prefs = AppPreferences()
        self.profileStore = profiles
        self.preferences = prefs
        self.api = APIClient(profileStore: profiles)
        self.preferences.objectWillChange.sink { [weak self] _ in
            self?.objectWillChange.send()
        }.store(in: &cancellables)
        self.profileStore.objectWillChange.sink { [weak self] _ in
            self?.objectWillChange.send()
        }.store(in: &cancellables)
        if let firstVisible = prefs.orderedTabs.first(where: { !$0.requiresColab }) {
            self.selectedTab = firstVisible
        }
    }

    private var cancellables: Set<AnyCancellable> = []

    var visibleSortableTabs: [AppTab] {
        preferences.orderedTabs.filter { !$0.requiresColab || colabEnabled }
    }

    var pinnedBottomTabs: [AppTab] {
        Array(visibleSortableTabs.prefix(AppTab.pinnedBottomSlotCount))
    }

    var moreHubTabs: [AppTab] {
        Array(visibleSortableTabs.dropFirst(AppTab.pinnedBottomSlotCount))
    }

    func isPinnedInTabBar(_ tab: AppTab) -> Bool {
        tab == .more || pinnedBottomTabs.contains(tab)
    }

    func navigateTo(_ tab: AppTab) {
        if tab == .more {
            pendingMoreDestination = nil
            selectedTab = .more
            return
        }
        if tab.requiresColab && !colabEnabled {
            pendingMoreDestination = nil
            selectedTab = .more
            return
        }
        if isPinnedInTabBar(tab) {
            pendingMoreDestination = nil
            selectedTab = tab
        } else {
            pendingMoreDestination = tab
            selectedTab = .more
        }
    }

    func updateTabOrder(visibleOrder: [AppTab]) {
        let merged = AppTab.mergedOrder(visibleOrder: visibleOrder, existingOrder: preferences.orderedTabs)
        preferences.setOrderedTabs(merged)
        ensureSelectedTabVisible()
    }

    func resetTabOrder() {
        preferences.resetTabOrder()
        ensureSelectedTabVisible()
    }

    func ensureSelectedTabVisible() {
        if !isPinnedInTabBar(selectedTab) {
            selectedTab = .more
        }
    }

    var activeSessions: [SessionInfo] {
        sessions.filter { !$0.isOrphan }
    }

    var colabEnabled: Bool {
        health?.colabEnabled ?? false
    }

    var enabledAccounts: [AccountSummary] {
        accounts.filter { $0.enabled }
    }

    var readyColabAccounts: [AccountSummary] {
        accounts.filter { $0.isReadyForColab }
    }

    var colabSessionsCount: Int {
        sessions.filter { $0.isColabNode }.count
    }

    var enabledSSHNodes: [SSHNodeConfig] {
        sshNodes.filter { $0.enabled }
    }

    var filteredSessions: [SessionInfo] {
        switch selectedAccountFilter {
        case "all":
            return sessions
        case "provider:local":
            return sessions.filter { $0.isLocalNode }
        case "provider:ssh":
            return sessions.filter { $0.isSSHNode }
        case "provider:colab":
            return sessions.filter { $0.isColabNode }
        default:
            return sessions.filter { $0.isColabNode && ($0.accountId ?? "default") == selectedAccountFilter }
        }
    }

    var filteredActiveSessions: [SessionInfo] {
        filteredSessions.filter { !$0.isOrphan }
    }

    var filteredJobs: [Job] {
        guard selectedAccountFilter != "all", !selectedAccountFilter.hasPrefix("provider:") else { return jobs }
        return jobs.filter { ($0.accountId ?? "default") == selectedAccountFilter }
    }

    var filteredUsage: UsageInfo? {
        guard let usage = usage else { return nil }
        guard selectedAccountFilter != "all",
              let matched = usage.accounts?.first(where: { $0.accountId == selectedAccountFilter }) else {
            return usage
        }
        return UsageInfo(
            accountId: matched.accountId,
            accountName: matched.accountName,
            accountEmail: matched.accountEmail,
            accountColor: matched.accountColor,
            subscriptionTier: matched.subscriptionTier,
            subscriptionTierSource: matched.subscriptionTierSource,
            eligibleGpus: matched.eligibleGpus,
            ineligibleGpus: matched.ineligibleGpus,
            eligibleTpus: matched.eligibleTpus,
            ineligibleTpus: matched.ineligibleTpus,
            balance: matched.balance,
            usageRateHourly: matched.usageRateHourly,
            activeAssignments: matched.activeAssignments,
            estimatedHoursRemaining: matched.estimatedHoursRemaining,
            lowBalanceAlert: matched.lowBalanceAlert,
            raw: usage.raw,
            accounts: usage.accounts
        )
    }

    var filteredWhoamiAccounts: [WhoAmIInfo] {
        let source: [WhoAmIInfo]
        if !whoamiAccounts.isEmpty {
            source = whoamiAccounts
        } else if let single = whoami {
            source = [single]
        } else {
            source = []
        }
        guard selectedAccountFilter != "all", !selectedAccountFilter.hasPrefix("provider:") else { return source }
        let matched = source.filter { ($0.accountId ?? "default") == selectedAccountFilter }
        if !matched.isEmpty {
            return matched
        }
        if let single = whoami, (single.accountId ?? "default") == selectedAccountFilter {
            return [single]
        }
        return []
    }

    func sessionCount(forAccount accountId: String) -> Int {
        sessions.filter { $0.isColabNode && ($0.accountId ?? "default") == accountId }.count
    }

    func openSetupWizard(source: SetupWizardSource? = nil) {
        setupWizardAutoOpened = false
        setupWizardInitialSource = source
        showSetupWizard = true
    }

    func openCreateColabDevice(accountId: String? = nil) {
        let cliReady = health?.colabFound ?? true
        if colabEnabled && cliReady && !readyColabAccounts.isEmpty {
            createDeviceTargetAccountId = accountId
            showCreateDeviceSheet = true
        } else {
            openSetupWizard(source: .colab)
        }
    }

    func applySettingsConfig(_ cfg: AppConfig) {
        if cfg.colabRuntimeHoursPro > 0 && abs(colabRuntimeHoursPro - cfg.colabRuntimeHoursPro) > 1e-9 {
            colabRuntimeHoursPro = cfg.colabRuntimeHoursPro
        }
        if cfg.colabRuntimeHoursProPlus > 0 && abs(colabRuntimeHoursProPlus - cfg.colabRuntimeHoursProPlus) > 1e-9 {
            colabRuntimeHoursProPlus = cfg.colabRuntimeHoursProPlus
        }
        if colabBlockStopWhenJasnaRunning != cfg.colabBlockStopWhenJasnaRunning {
            colabBlockStopWhenJasnaRunning = cfg.colabBlockStopWhenJasnaRunning
        }
    }

    func enableColabExtension() async -> Bool {
        do {
            let settings = try await api.getSettings()
            applySettingsConfig(settings.config)
            var next = settings.persisted
            next.colabEnabled = true
            let updated = try await api.updateSettings(next)
            applySettingsConfig(updated.config)
            await refreshAll(forceWhoami: true)
            showToast(.success, title: "已开启 Google Colab 扩展")
            return true
        } catch {
            showToast(.error, title: "开启 Colab 扩展失败", detail: error.localizedDescription)
            return false
        }
    }

    var activeProvisionJobs: [Job] {
        filteredJobs.filter { $0.type == "new" && $0.isActive }
    }

    var colabProvisioningCount: Int {
        jobs.filter { $0.type == "new" && $0.isActive }.count
    }

    var jasnaRunningTaskCount: Int {
        guard let pool = taskPool else { return 0 }
        if pool.tasks.isEmpty {
            return pool.summary.running + pool.summary.dispatching
        }
        return pool.tasks.filter { $0.state == .running || $0.state == .dispatching }.count
    }

    func runningJasnaInfo(for session: SessionInfo) -> NodeRunningJasnaInfo {
        let sessionKey = session.apiKey
        let poolTasks = (taskPool?.tasks ?? []).filter { t in
            guard t.state == .running || t.state == .dispatching else { return false }
            return t.assignedNode == sessionKey || (!session.name.isEmpty && t.assignedNode == session.name)
        }
        let candidate = (taskPool?.nodes ?? []).first { n in
            n.nodeKey == sessionKey || (!session.name.isEmpty && n.name == session.name)
        }
        let nodeRunningCount = candidate.map { max($0.runningTaskCount, max($0.activeSlots, $0.inFlightSlots)) } ?? 0

        let runningText = (session.running ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let hasJasnaLabel = runningText.range(of: "jasna", options: .caseInsensitive) != nil
        var sessionRunningCount = 0
        if hasJasnaLabel {
            let digits = runningText.components(separatedBy: CharacterSet.decimalDigits.inverted).joined()
            if let parsed = Int(digits), parsed > 0 {
                sessionRunningCount = parsed
            } else {
                sessionRunningCount = 1
            }
        }

        var seenTitles = Set<String>()
        var titles: [String] = []
        for task in poolTasks {
            let trimmed = task.title.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty && seenTitles.insert(trimmed).inserted {
                titles.append(trimmed)
            }
        }
        if titles.isEmpty,
           let label = candidate?.runningTaskLabel.trimmingCharacters(in: .whitespacesAndNewlines),
           !label.isEmpty {
            titles.append(label)
        }

        let maxCount = max(poolTasks.count, max(nodeRunningCount, sessionRunningCount))
        let isRunning = maxCount > 0 || hasJasnaLabel
        return NodeRunningJasnaInfo(
            isRunning: isRunning,
            count: isRunning ? max(1, maxCount) : 0,
            titles: titles
        )
    }

    var connectedTerminalCount: Int {
        connectedTerminalTabIds.count
    }

    func setTerminalTabConnected(_ tabId: String, connected: Bool) {
        if connected {
            connectedTerminalTabIds.insert(tabId)
        } else {
            connectedTerminalTabIds.remove(tabId)
        }
    }

    func clearConnectedTerminalTabs() {
        if !connectedTerminalTabIds.isEmpty {
            connectedTerminalTabIds.removeAll()
        }
    }

    func isLogUnread(_ entry: ActivityLogEntry) -> Bool {
        entry.seq > lastReadLogSeq && !readLogSeqs.contains(entry.seq)
    }

    var unreadLogsInRecent: [ActivityLogEntry] {
        recentLogs.filter { isLogUnread($0) }
    }

    var unreadLogCount: Int {
        let recentCount = unreadLogsInRecent.count
        let allRecentAboveWatermark = recentLogs.count >= 50 && recentLogs.allSatisfy { $0.seq > lastReadLogSeq }
        if allRecentAboveWatermark && recentCount > 0 && latestLogSeq > lastReadLogSeq {
            let estimated = latestLogSeq - lastReadLogSeq - Int64(readLogSeqs.count)
            return max(recentCount, Int(min(Int64(Int.max), estimated)))
        }
        return recentCount
    }

    var unreadErrorCount: Int {
        unreadLogsInRecent.filter { $0.level == "error" }.count
    }

    var hasUnignoredUpdate: Bool {
        guard let rel = availableUpdate else { return false }
        return rel.tagName != preferences.ignoredUpdateTag
    }

    private var lastReadSeqDefaultsKey: String {
        let id = profileStore.activeProfile?.id.uuidString ?? "default"
        return "colab.lastReadLogSeq.\(id)"
    }

    private var readLogSeqsDefaultsKey: String {
        let id = profileStore.activeProfile?.id.uuidString ?? "default"
        return "colab.readLogSeqs.\(id)"
    }

    private func loadLastReadLogSeq() {
        let raw = UserDefaults.standard.object(forKey: lastReadSeqDefaultsKey) as? NSNumber
        lastReadLogSeq = raw?.int64Value ?? 0
        let rawSeqs = (UserDefaults.standard.array(forKey: readLogSeqsDefaultsKey) as? [NSNumber]) ?? []
        readLogSeqs = Set(rawSeqs.map { $0.int64Value }.filter { $0 > lastReadLogSeq })
    }

    private func persistReadLogSeqs() {
        let arr = readLogSeqs.sorted().map { NSNumber(value: $0) }
        UserDefaults.standard.set(arr, forKey: readLogSeqsDefaultsKey)
    }

    func syncLastReadLogSeq(_ seq: Int64?, readSeqs: [Int64]? = nil) {
        if let seq = seq, seq >= 0 {
            var effective = seq
            if seq >= pendingMarkReadSeq {
                pendingMarkReadSeq = 0
            } else {
                effective = max(seq, pendingMarkReadSeq)
            }
            if lastReadLogSeq != effective {
                lastReadLogSeq = effective
                UserDefaults.standard.set(NSNumber(value: effective), forKey: lastReadSeqDefaultsKey)
            }
        }

        if let serverReadSeqs = readSeqs {
            let watermark = lastReadLogSeq
            var merged = Set(serverReadSeqs.filter { $0 > watermark })
            pendingSingleReadSeqs = pendingSingleReadSeqs.filter { $0 > watermark }
            merged.formUnion(pendingSingleReadSeqs)
            if readLogSeqs != merged {
                readLogSeqs = merged
                persistReadLogSeqs()
            }
        } else {
            let filtered = readLogSeqs.filter { $0 > lastReadLogSeq }
            if filtered.count != readLogSeqs.count {
                readLogSeqs = filtered
                persistReadLogSeqs()
            }
        }
    }

    func markLogRead(seq: Int64) {
        guard seq > 0, seq > lastReadLogSeq else { return }
        pendingSingleReadSeqs.insert(seq)
        if readLogSeqs.insert(seq).inserted {
            persistReadLogSeqs()
        }

        Task { [weak self] in
            guard let self = self, self.isAuthenticated else { return }
            defer { self.pendingSingleReadSeqs.remove(seq) }
            do {
                let res = try await self.api.markActivityLogsRead(seq: seq, single: true)
                self.pendingSingleReadSeqs.remove(seq)
                self.syncLastReadLogSeq(res.lastReadSeq, readSeqs: res.readSeqs)
                if let latest = res.latestSeq {
                    self.syncLatestLogSeq(latest)
                }
            } catch {
                // ignore transient network errors
            }
        }
    }

    func markAllLogsRead() {
        let target = max(latestLogSeq, recentLogs.first?.seq ?? 0)
        if target > pendingMarkReadSeq {
            pendingMarkReadSeq = target
        }
        pendingSingleReadSeqs.removeAll()
        readLogSeqs.removeAll()
        UserDefaults.standard.removeObject(forKey: readLogSeqsDefaultsKey)
        let nextLocal = max(lastReadLogSeq, target)
        lastReadLogSeq = nextLocal
        UserDefaults.standard.set(NSNumber(value: nextLocal), forKey: lastReadSeqDefaultsKey)

        Task { [weak self] in
            guard let self = self, self.isAuthenticated else { return }
            do {
                let res = try await self.api.markActivityLogsRead(seq: target > 0 ? target : nil)
                if self.pendingMarkReadSeq <= max(target, res.lastReadSeq) {
                    self.pendingMarkReadSeq = 0
                }
                self.syncLastReadLogSeq(res.lastReadSeq, readSeqs: res.readSeqs)
                if let latest = res.latestSeq {
                    self.syncLatestLogSeq(latest)
                }
            } catch {
                if self.pendingMarkReadSeq == target {
                    self.pendingMarkReadSeq = 0
                }
            }
        }
    }

    func syncLatestLogSeq(_ seq: Int64) {
        if seq > latestLogSeq {
            latestLogSeq = seq
        }
    }

    func refreshLogsOnly() async {
        guard isAuthenticated else { return }
        if let res = try? await api.listActivityLogs(limit: 50) {
            if recentLogs != res.entries {
                recentLogs = res.entries
            }
            syncLatestLogSeq(res.latestSeq)
            syncLastReadLogSeq(res.lastReadSeq, readSeqs: res.readSeqs)
        }
    }

    func handleSceneDidBecomeActive() async {
        guard isAuthenticated else { return }
        await refreshLogsOnly()
        if !globalStreamConnected {
            startGlobalEventStream()
        }
    }

    func bootstrap() async {
        Task { [weak self] in
            await self?.checkAppUpdate(manual: false)
        }
        guard profileStore.activeProfile != nil else {
            isConnected = false
            isAuthenticated = false
            return
        }
        await checkAndConnectActiveProfile()
    }

    func checkAndConnectActiveProfile() async {
        guard let profile = profileStore.activeProfile else {
            isConnected = false
            isAuthenticated = false
            return
        }
        isConnecting = true
        connectionError = nil
        defer { isConnecting = false }

        do {
            let status = try await api.authStatus()
            if status.required && !status.authenticated {
                isConnected = true
                isAuthenticated = false
                connectionError = "需要验证访问令牌 (--token)"
                return
            }
            isConnected = true
            isAuthenticated = true
            profileStore.markConnected(profile.id)
            loadLastReadLogSeq()
            await refreshAll()
            startGlobalEventStream()
            startAutoRefreshLoop()
        } catch {
            isConnected = false
            isAuthenticated = false
            connectionError = error.localizedDescription
        }
    }

    func connect(name: String, baseURL: String, token: String, existingProfileID: UUID? = nil) async -> Bool {
        let normalized = ServerProfile.normalizeBaseURL(baseURL)
        guard !normalized.isEmpty, URL(string: normalized) != nil else {
            connectionError = "请输入有效的服务器地址，例如 http://192.168.1.10:8787"
            return false
        }

        isConnecting = true
        connectionError = nil
        defer { isConnecting = false }

        do {
            let status = try await api.authStatus(baseURL: normalized, token: token)
            if status.required && !status.authenticated {
                let verify = try await api.authVerify(baseURL: normalized, token: token)
                guard verify.authenticated else {
                    connectionError = "访问令牌校验失败"
                    return false
                }
            }
            _ = try await api.health(baseURL: normalized, token: token)

            let profile = ServerProfile(
                id: existingProfileID ?? UUID(),
                name: name.trimmingCharacters(in: .whitespacesAndNewlines),
                baseURL: normalized,
                lastConnectedAt: Date()
            )
            profileStore.upsert(profile, token: token, setActive: true)
            isConnected = true
            isAuthenticated = true
            loadLastReadLogSeq()
            showToast(.success, title: "已连接服务器", detail: profile.name)
            await refreshAll()
            startGlobalEventStream()
            startAutoRefreshLoop()
            return true
        } catch {
            connectionError = error.localizedDescription
            return false
        }
    }

    func switchServer(_ profile: ServerProfile) async {
        globalStreamTask?.cancel()
        globalStreamConnected = false
        profileStore.select(profile.id)
        accounts = []
        defaultAccountId = "default"
        localNodeConfig = nil
        localNodeSupported = false
        sshNodes = []
        sessions = []
        jobs = []
        taskPool = nil
        jasnaKeys = nil
        clearConnectedTerminalTabs()
        hasCompletedInitialLoad = false
        usage = nil
        whoami = nil
        whoamiAccounts = []
        health = nil
        recentLogs = []
        latestLogSeq = 0
        lastReadLogSeq = 0
        readLogSeqs = []
        pendingMarkReadSeq = 0
        pendingSingleReadSeqs = []
        showLogCenterSheet = false
        colabRuntimeHoursPro = SessionRuntimeStats.standardColabRuntimeHours
        colabRuntimeHoursProPlus = SessionRuntimeStats.proPlusColabRuntimeHours
        colabBlockStopWhenJasnaRunning = false
        await checkAndConnectActiveProfile()
    }

    func disconnectToSetup() {
        autoRefreshTask?.cancel()
        globalStreamTask?.cancel()
        globalStreamConnected = false
        clearConnectedTerminalTabs()
        taskPool = nil
        jasnaKeys = nil
        recentLogs = []
        latestLogSeq = 0
        lastReadLogSeq = 0
        readLogSeqs = []
        pendingMarkReadSeq = 0
        pendingSingleReadSeqs = []
        showLogCenterSheet = false
        isConnected = false
        isAuthenticated = false
    }

    func refreshAll(forceWhoami: Bool = false) async {
        guard isAuthenticated else { return }
        if let existing = activeRefreshTask {
            await existing.value
            if forceWhoami && !activeRefreshForcedWhoami {
                await refreshWhoami(force: true)
            }
            return
        }

        activeRefreshForcedWhoami = forceWhoami
        let task = Task { @MainActor in
            await self.performRefreshAll(forceWhoami: forceWhoami)
        }
        activeRefreshTask = task
        await task.value
        activeRefreshTask = nil
        activeRefreshForcedWhoami = false
    }

    private func performRefreshAll(forceWhoami: Bool) async {
        guard isAuthenticated else { return }
        isRefreshing = true
        defer { isRefreshing = false }

        let diagAcc = (selectedAccountFilter != "all" && !selectedAccountFilter.hasPrefix("provider:")) ? selectedAccountFilter : nil

        let hTask = Task<HealthInfo?, Never> {
            let h = try? await api.health()
            if let h, health?.hasSameContent(as: h) != true {
                health = h
            }
            return h
        }
        let localTask = Task<Void, Never> {
            if let localRes = try? await api.getLocalNode() {
                if localNodeConfig != localRes.node {
                    localNodeConfig = localRes.node
                }
                if localNodeSupported != localRes.supported {
                    localNodeSupported = localRes.supported
                }
            }
        }
        let sshTask = Task<Void, Never> {
            if let sshRes = try? await api.listSSHNodes(), sshNodes != sshRes {
                sshNodes = sshRes
            }
        }
        let jTask = Task<Void, Never> {
            if let j = try? await api.listJobs() {
                syncJobsWithNotifications(j)
            }
        }
        let sTask = Task<Void, Never> {
            if let list = try? await api.listSessions(), sessions != list {
                sessions = list
            }
        }
        let tpTask = Task<Void, Never> {
            if let tp = try? await api.listManagedTasks(), taskPool?.hasSameContent(as: tp) != true {
                taskPool = tp
            }
        }
        let jkTask = Task<Void, Never> {
            if let jk = try? await api.listJasnaKeys(), jasnaKeys != jk {
                jasnaKeys = jk
            }
        }
        let lTask = Task<Void, Never> {
            if let l = try? await api.listActivityLogs(limit: 50) {
                if recentLogs != l.entries {
                    recentLogs = l.entries
                }
                syncLatestLogSeq(l.latestSeq)
                syncLastReadLogSeq(l.lastReadSeq, readSeqs: l.readSeqs)
            }
        }
        let cfgTask = Task<Void, Never> {
            if let res = try? await api.getSettings() {
                applySettingsConfig(res.config)
            }
        }

        let h = await hTask.value
        if let h, localNodeConfig == nil, let supported = h.localNodeSupported, localNodeSupported != supported {
            localNodeSupported = supported
        }

        if h?.colabEnabled ?? colabEnabled {
            async let aTask: AccountsListResponse? = try? api.listAccounts()
            async let uTask: Result<UsageInfo, Error> = {
                do { return .success(try await api.usage()) }
                catch { return .failure(error) }
            }()
            async let wAllTask: [WhoAmIInfo]? = try? api.whoamiAll(force: forceWhoami)

            let (a, uRes, wAll) = await (aTask, uTask, wAllTask)
            if let a = a {
                applyAccountsList(a)
            }
            switch uRes {
            case .success(let info):
                if usage != info {
                    usage = info
                }
                if usageError != nil {
                    usageError = nil
                }
            case .failure(let err):
                if err.isRequestCancellation {
                    break
                }
                if case APIError.unauthorized(let msg) = err {
                    isAuthenticated = false
                    connectionError = msg
                } else if usageError != err.localizedDescription {
                    usageError = err.localizedDescription
                }
            }
            if let list = wAll, !list.isEmpty {
                if whoamiAccounts != list {
                    whoamiAccounts = list
                }
                let preferredId = diagAcc ?? defaultAccountId
                let nextWho = list.first(where: { ($0.accountId ?? "default") == preferredId }) ?? list.first
                if whoami != nextWho {
                    whoami = nextWho
                }
            } else if let w = try? await api.whoami(force: forceWhoami, account: diagAcc) {
                if whoami != w {
                    whoami = w
                }
                if whoamiAccounts.isEmpty {
                    whoamiAccounts = [w]
                }
            }
        } else {
            if usage != nil { usage = nil }
            if usageError != nil { usageError = nil }
            if whoami != nil { whoami = nil }
            if !whoamiAccounts.isEmpty { whoamiAccounts = [] }
            if !accounts.isEmpty { accounts = [] }
        }

        _ = await (localTask.value, sshTask.value, jTask.value, sTask.value, tpTask.value, jkTask.value, lTask.value, cfgTask.value)

        if !hasCompletedInitialLoad {
            hasCompletedInitialLoad = true
            if activeSessions.isEmpty && activeProvisionJobs.isEmpty {
                navigateTo(.devices)
                if !preferences.setupWizardAutoDismissed {
                    setupWizardInitialSource = nil
                    setupWizardAutoOpened = true
                    showSetupWizard = true
                }
            }
        }
    }

    func refreshNodesConfigOnly() async {
        guard isAuthenticated else { return }
        async let localTask = try? api.getLocalNode()
        async let sshTask = try? api.listSSHNodes()
        let (localRes, sshRes) = await (localTask, sshTask)
        if let localRes = localRes {
            if localNodeConfig != localRes.node {
                localNodeConfig = localRes.node
            }
            if localNodeSupported != localRes.supported {
                localNodeSupported = localRes.supported
            }
        }
        if let sshRes = sshRes, sshNodes != sshRes {
            sshNodes = sshRes
        }
    }

    func saveLocalNode(_ cfg: LocalNodeConfig) async -> Bool {
        do {
            let res = try await api.updateLocalNode(cfg)
            localNodeConfig = res.node
            localNodeSupported = res.supported
            await refreshSessionsOnly()
            showToast(.success, title: cfg.enabled ? "已启用本机 GPU 节点" : "已更新本机节点配置")
            return true
        } catch {
            showToast(.error, title: "保存本机节点失败", detail: error.localizedDescription)
            return false
        }
    }

    func deleteSSHNode(_ node: SSHNodeConfig) async -> Bool {
        do {
            try await api.deleteSSHNode(id: node.id)
            sshNodes.removeAll { $0.id == node.id }
            await refreshSessionsOnly()
            showToast(.success, title: "已删除 SSH 节点", detail: node.name)
            return true
        } catch {
            showToast(.error, title: "删除 SSH 节点失败", detail: error.localizedDescription)
            return false
        }
    }

    func refreshAccountsOnly() async {
        guard isAuthenticated else { return }
        if let res = try? await api.listAccounts() {
            applyAccountsList(res)
        }
    }

    func refreshWhoami(force: Bool = false) async {
        guard isAuthenticated else { return }
        if selectedAccountFilter != "all" && !selectedAccountFilter.hasPrefix("provider:") {
            if let info = try? await api.whoami(force: force, account: selectedAccountFilter) {
                if whoami != info {
                    whoami = info
                }
                let key = info.accountId ?? selectedAccountFilter
                if let idx = whoamiAccounts.firstIndex(where: { ($0.accountId ?? "default") == key }) {
                    if whoamiAccounts[idx] != info {
                        whoamiAccounts[idx] = info
                    }
                } else {
                    whoamiAccounts.append(info)
                }
            }
            return
        }
        if let list = try? await api.whoamiAll(force: force), !list.isEmpty {
            if whoamiAccounts != list {
                whoamiAccounts = list
            }
            let nextWho = list.first(where: { ($0.accountId ?? "default") == defaultAccountId }) ?? list.first
            if whoami != nextWho {
                whoami = nextWho
            }
        } else if let info = try? await api.whoami(force: force) {
            if whoami != info {
                whoami = info
            }
            if whoamiAccounts != [info] {
                whoamiAccounts = [info]
            }
        }
    }

    private func applyAccountsList(_ res: AccountsListResponse) {
        if accounts != res.accounts {
            accounts = res.accounts
        }
        if !res.defaultAccountId.isEmpty && defaultAccountId != res.defaultAccountId {
            defaultAccountId = res.defaultAccountId
        }
        if selectedAccountFilter != "all" && !selectedAccountFilter.hasPrefix("provider:") && !res.accounts.isEmpty && !res.accounts.contains(where: { $0.id == selectedAccountFilter }) {
            selectedAccountFilter = "all"
        }
    }

    func refreshSessionsOnly() async {
        guard isAuthenticated else { return }
        if let list = try? await api.listSessions(), sessions != list {
            sessions = list
        }
    }

    func refreshJobsOnly() async {
        guard isAuthenticated else { return }
        if let list = try? await api.listJobs() {
            syncJobsWithNotifications(list)
        }
    }

    private func syncJobsWithNotifications(_ nextJobs: [Job]) {
        var shouldRefreshSessions = false
        for job in nextJobs {
            let prev = prevNewJobStatuses[job.id]
            if job.type == "new", let prev = prev, prev != job.status {
                if job.status == "succeeded" {
                    showToast(.success, title: "设备创建成功", detail: job.title, opensLogCenter: true)
                    shouldRefreshSessions = true
                } else if job.status == "failed" {
                    showToast(.error, title: "设备创建失败", detail: job.hint ?? job.error ?? "退出码 \(job.exitCode)", opensLogCenter: true)
                }
            }
            prevNewJobStatuses[job.id] = job.status
        }
        if jobs != nextJobs {
            jobs = nextJobs
        }
        if shouldRefreshSessions {
            Task { await refreshSessionsOnly() }
        }
    }

    func startGlobalEventStream() {
        globalStreamTask?.cancel()
        globalStreamConnected = false
        guard isAuthenticated else { return }

        globalStreamTask = Task { [weak self] in
            var retryDelaySec: UInt64 = 1
            while !Task.isCancelled {
                guard let self = self, self.isAuthenticated else { return }
                do {
                    let req = try self.api.globalEventsStreamRequest()
                    for try await evt in SSEClient.streamGlobalEvents(request: req) {
                        if Task.isCancelled { return }
                        if !self.globalStreamConnected {
                            self.globalStreamConnected = true
                        }
                        retryDelaySec = 1
                        switch evt {
                        case .sessions(let list):
                            if self.sessions != list {
                                self.sessions = list
                            }
                        case .jobs(let list):
                            self.syncJobsWithNotifications(list)
                        case .usage(let info):
                            if self.usage != info {
                                self.usage = info
                            }
                            if self.usageError != nil {
                                self.usageError = nil
                            }
                        case .accounts(let payload):
                            self.applyAccountsList(payload)
                        case .taskPool(let snap):
                            if self.taskPool?.hasSameContent(as: snap) != true {
                                self.taskPool = snap
                            }
                        case .jasnaKeys(let snap):
                            if self.jasnaKeys != snap {
                                self.jasnaKeys = snap
                            }
                        case .logsSnapshot(let snap):
                            if self.recentLogs != snap.entries {
                                self.recentLogs = snap.entries
                            }
                            self.syncLatestLogSeq(snap.latestSeq)
                            self.syncLastReadLogSeq(snap.lastReadSeq, readSeqs: snap.readSeqs)
                        case .logEntry(let entry):
                            self.handleIncomingLogEntry(entry)
                        case .logsCleared(let latest, let lastRead, let readSeqs):
                            if !self.recentLogs.isEmpty {
                                self.recentLogs = []
                            }
                            if let latest = latest {
                                self.syncLatestLogSeq(latest)
                            }
                            self.syncLastReadLogSeq(lastRead, readSeqs: readSeqs)
                            self.logsClearedTick += 1
                        case .logsRead(let lastRead, let latest, let readSeqs):
                            self.syncLastReadLogSeq(lastRead, readSeqs: readSeqs)
                            if let latest = latest {
                                self.syncLatestLogSeq(latest)
                            }
                        }
                    }
                } catch {
                    if Task.isCancelled { return }
                }
                if self.globalStreamConnected {
                    self.globalStreamConnected = false
                }
                try? await Task.sleep(nanoseconds: retryDelaySec * 1_000_000_000)
                retryDelaySec = min(10, retryDelaySec * 2)
            }
        }
    }

    func startAutoRefreshLoop() {
        autoRefreshTask?.cancel()
        autoRefreshTask = Task { [weak self] in
            while !Task.isCancelled {
                guard let self = self else { return }
                let hasActive = self.jobs.contains { $0.isActive }
                let interval = hasActive ? 3 : max(5, self.preferences.autoRefreshSec)
                try? await Task.sleep(nanoseconds: UInt64(interval) * 1_000_000_000)
                if Task.isCancelled { break }
                if self.isAuthenticated && !self.globalStreamConnected {
                    if hasActive {
                        await self.refreshJobsOnly()
                    } else if self.preferences.autoRefreshSec > 0 {
                        await self.refreshAll()
                    }
                }
            }
        }
    }

    private func handleIncomingLogEntry(_ entry: ActivityLogEntry) {
        if !recentLogs.contains(where: { $0.id == entry.id }) {
            recentLogs.insert(entry, at: 0)
            if recentLogs.count > 100 {
                recentLogs = Array(recentLogs.prefix(100))
            }
        }
        syncLatestLogSeq(entry.seq)

        let bgToastActions: Set<String> = [
            "jasna.done",
            "jasna.uploaded",
            "jasna.failed",
            "download.done",
            "download.partial",
            "download.failed",
            "alert.low_balance",
            "alert.runtime_final",
            "alert.runtime_milestone",
        ]
        if let action = entry.action, bgToastActions.contains(action) {
            let prefix = (entry.accountName?.isEmpty == false) ? "[\(entry.accountName!)] " : ""
            showToast(entry.logLevel.toastKind, title: prefix + entry.title, detail: entry.detail, opensLogCenter: true)
        }
    }

    func handleLogNavigation(targetTab: String?, session: String?) {
        showLogCenterSheet = false
        let raw = targetTab?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() ?? ""
        switch raw {
        case "dashboard":
            navigateTo(.dashboard)
        case "devices":
            navigateTo(.devices)
        case "jasna":
            if let session = session, !session.isEmpty {
                openJasna(session: session)
            } else {
                navigateTo(.jasna)
            }
        case "terminal":
            if let session = session, !session.isEmpty {
                openTerminal(session: session)
            } else {
                navigateTo(.terminal)
            }
        case "files":
            if let session = session, !session.isEmpty {
                openFileManager(session: session)
            } else {
                navigateTo(.files)
            }
        case "logs":
            navigateTo(.logs)
        case "accounts":
            navigateTo(.accounts)
        case "workbench":
            navigateTo(.workbench)
        case "packages":
            navigateTo(.packages)
        case "history":
            navigateTo(.history)
        case "servers":
            navigateTo(.servers)
        case "settings":
            navigateTo(.settings)
        default:
            navigateTo(.more)
        }
    }

    func openTerminal(session: String, tabId: String = "main", title: String? = nil) {
        pendingTerminalAttach = TerminalAttachRequest(
            session: session,
            tabId: tabId,
            title: title ?? (tabId == "main" ? "主终端" : tabId)
        )
        navigateTo(.terminal)
    }

    func openJasna(session: String) {
        selectedSessionForJasna = session
        navigateTo(.jasna)
    }

    func openFileManager(session: String, source: FileManagerSource = .local) {
        pendingFileManagerOpen = FileManagerOpenRequest(session: session, source: source)
        pendingMoreDestination = nil
        if isPinnedInTabBar(.files) {
            selectedTab = .files
        } else {
            selectedTab = .more
        }
    }

    func openLogCenter(mode: String = "events") {
        logCenterInitialMode = mode
        showLogCenterSheet = true
    }

    func checkAppUpdate(manual: Bool = false) async {
        guard !isCheckingAppUpdate else { return }
        if !manual {
            guard preferences.autoCheckAppUpdate else { return }
            let now = Date().timeIntervalSince1970
            if preferences.lastUpdateCheckTimestamp > 0 && now - preferences.lastUpdateCheckTimestamp < 1800 {
                return
            }
        }

        isCheckingAppUpdate = true
        appUpdateError = nil
        defer { isCheckingAppUpdate = false }

        do {
            let result = try await AppUpdateService.checkLatestRelease(repo: preferences.updateGitHubRepo)
            preferences.lastUpdateCheckTimestamp = Date().timeIntervalSince1970
            switch result {
            case .updateAvailable(let release):
                availableUpdate = release
                latestCheckedRelease = release
                if manual {
                    isCheckingAppUpdate = false
                    await Task.yield()
                    showAppUpdateSheet = true
                }
            case .upToDate(let release):
                availableUpdate = nil
                latestCheckedRelease = release
                if manual {
                    showToast(.success, title: "当前已是最新版本", detail: AppVersion.current.displayString)
                }
            case .noIPARelease:
                availableUpdate = nil
                latestCheckedRelease = nil
                if manual {
                    showToast(.info, title: "未找到可用的 IPA 发布包")
                }
            }
        } catch {
            if error.isRequestCancellation { return }
            appUpdateError = error.localizedDescription
            if manual {
                showToast(.error, title: "检查应用更新失败", detail: error.localizedDescription)
            }
        }
    }

    func ignoreUpdate(_ release: AppUpdateRelease) {
        preferences.ignoredUpdateTag = release.tagName
    }

    func clearIgnoredUpdate() {
        preferences.ignoredUpdateTag = ""
    }

    func resolvedMaxRuntimeHours(for session: SessionInfo) -> Double? {
        guard session.hasRuntimeLimit else { return nil }
        if let h = session.maxRuntimeHours, h > 0 {
            return h
        }
        if let tier = session.accountSubscriptionTier, !tier.isEmpty {
            return SessionRuntimeStats.maxRuntimeHours(
                for: tier,
                proHours: colabRuntimeHoursPro,
                proPlusHours: colabRuntimeHoursProPlus
            )
        }
        if let accId = session.accountId,
           let tier = accounts.first(where: { $0.id == accId })?.subscriptionTier,
           !tier.isEmpty {
            return SessionRuntimeStats.maxRuntimeHours(
                for: tier,
                proHours: colabRuntimeHoursPro,
                proPlusHours: colabRuntimeHoursProPlus
            )
        }
        return colabRuntimeHoursPro
    }

    func refreshTaskPool(refresh: Bool = false) async {
        guard isAuthenticated else { return }
        if let snap = try? await api.listManagedTasks(refresh: refresh), taskPool?.hasSameContent(as: snap) != true {
            taskPool = snap
        }
    }

    func refreshJasnaKeys() async {
        guard isAuthenticated else { return }
        if let snap = try? await api.listJasnaKeys(), jasnaKeys != snap {
            jasnaKeys = snap
        }
    }

    func startJasnaOnlineActivation(session: String, sessionName: String, licenseCode: String) {
        startJasnaOnlineActivation(
            session: session,
            sessionName: sessionName,
            request: JasnaActivateRequest(keyId: nil, licenseCode: licenseCode, saveToManager: nil, keyName: nil)
        )
    }

    func startJasnaOnlineActivation(session: String, sessionName: String, request payload: JasnaActivateRequest) {
        let trimmedSession = session.trimmingCharacters(in: .whitespacesAndNewlines)
        let keyId = payload.keyId?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let code = payload.licenseCode?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        guard !trimmedSession.isEmpty, (!keyId.isEmpty || !code.isEmpty) else { return }
        guard !activatingJasnaSessions.contains(trimmedSession) else { return }

        let displayName = sessionName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            ? trimmedSession
            : sessionName.trimmingCharacters(in: .whitespacesAndNewlines)

        activatingJasnaSessions.insert(trimmedSession)
        showToast(.info, title: "已提交后台激活（\(displayName)）", detail: "正在远端校验激活码，完成后自动通知")

        Task { [weak self] in
            guard let self else { return }
            defer {
                self.activatingJasnaSessions.remove(trimmedSession)
                self.jasnaActivationRevision &+= 1
            }
            do {
                let res = try await self.api.jasnaActivate(session: trimmedSession, request: payload)
                let keyDetail = (res.keyName?.isEmpty == false)
                    ? "\(displayName) · \(res.keyName ?? "")"
                    : displayName
                self.showToast(.success, title: "Jasna 在线激活成功", detail: keyDetail)
                await self.refreshJasnaKeys()
                await self.refreshTaskPool(refresh: true)
            } catch {
                self.showToast(.error, title: "在线激活失败（\(displayName)）", detail: error.localizedDescription)
            }
        }
    }

    func showToast(_ kind: ToastMessage.Kind, title: String, detail: String? = nil, opensLogCenter: Bool = false) {
        toastDismissTask?.cancel()
        withAnimation(.spring(response: 0.35, dampingFraction: 0.85)) {
            toast = ToastMessage(kind: kind, title: title, detail: detail, opensLogCenter: opensLogCenter)
        }
        if preferences.hapticsEnabled {
            switch kind {
            case .success: HapticManager.notify(.success)
            case .warning: HapticManager.notify(.warning)
            case .error: HapticManager.notify(.error)
            case .info: HapticManager.impact(.light)
            }
        }
        let delayNs: UInt64 = kind == .error ? 4_500_000_000 : 3_200_000_000
        toastDismissTask = Task { [weak self] in
            try? await Task.sleep(nanoseconds: delayNs)
            guard !Task.isCancelled else { return }
            withAnimation(.spring(response: 0.3, dampingFraction: 0.9)) {
                self?.toast = nil
            }
        }
    }
}
