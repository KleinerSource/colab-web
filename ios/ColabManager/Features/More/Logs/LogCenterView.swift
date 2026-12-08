import SwiftUI
import UIKit

struct LogCenterView: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    var isSheet: Bool = false

    enum LogPane: String, CaseIterable, Identifiable {
        case events = "events"
        case cli = "cli"

        var id: String { rawValue }
        var label: String {
            switch self {
            case .events: return "操作事件"
            case .cli: return "CLI 日志"
            }
        }
    }

    @State private var activePane: LogPane = .events
    @State private var entries: [ActivityLogEntry] = []
    @State private var counts: ActivityLogCounts = .empty
    @State private var hasMore = false
    @State private var loading = false
    @State private var loadingMore = false

    @State private var levelFilter: String = "all"
    @State private var categoryFilter: String = "all"
    @State private var searchText = ""
    @State private var debouncedQuery = ""
    @State private var onlyUnread = false
    @State private var followAccountScope = true

    @State private var expandedIds: Set<String> = []
    @State private var confirmClear = false
    @State private var clearing = false
    @State private var exporting = false
    @State private var exportItem: ShareSheetItem?
    @State private var showUpdateSheet = false

    init(isSheet: Bool = false) {
        self.isSheet = isSheet
        _onlyUnread = State(initialValue: isSheet)
    }

    private var effectiveAccountFilter: String {
        (store.selectedAccountFilter != "all" && followAccountScope) ? store.selectedAccountFilter : "all"
    }

    private var displayedEntries: [ActivityLogEntry] {
        guard onlyUnread else { return entries }
        return entries.filter { store.isLogUnread($0) }
    }

    var body: some View {
        VStack(spacing: 0) {
            Picker("日志视图", selection: $activePane) {
                ForEach(LogPane.allCases) { pane in
                    Text(pane.label).tag(pane)
                }
            }
            .pickerStyle(.segmented)
            .padding(.horizontal, 16)
            .padding(.vertical, 8)
            .background(AppTheme.canvasBackground)

            if activePane == .events {
                eventsPane
            } else {
                CliRawLogsView()
                    .environmentObject(store)
            }
        }
        .background(AppTheme.canvasBackground)
        .navigationTitle("日志中心")
        .navigationBarTitleDisplayMode(.inline)
        .searchable(text: $searchText, placement: .navigationBarDrawer(displayMode: .always), prompt: "搜索标题、错误详情、设备名...")
        .onSubmit(of: .search) {
            debouncedQuery = searchText.trimmingCharacters(in: .whitespacesAndNewlines)
            Task { await loadLogs() }
        }
        .task(id: searchText) {
            guard activePane == .events else { return }
            let trimmed = searchText.trimmingCharacters(in: .whitespacesAndNewlines)
            if trimmed == debouncedQuery { return }
            try? await Task.sleep(nanoseconds: 250_000_000)
            guard !Task.isCancelled else { return }
            debouncedQuery = trimmed
            await loadLogs()
        }
        .toolbar {
            if isSheet {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
            }
            ToolbarItemGroup(placement: .navigationBarTrailing) {
                if activePane == .events && store.unreadLogCount > 0 {
                    Button("已读") {
                        store.markAllLogsRead()
                    }
                    .font(.subheadline.weight(.medium))
                }
                if activePane == .events {
                    actionsMenu
                }
            }
        }
        .confirmationDialog(
            "确认清空当前筛选范围的日志？",
            isPresented: $confirmClear,
            titleVisibility: .visible
        ) {
            Button("确认清空", role: .destructive) {
                Task { await clearLogs() }
            }
            Button("取消", role: .cancel) {}
        }
        .sheet(isPresented: $showUpdateSheet) {
            AppUpdateSheet()
                .environmentObject(store)
        }
        .sheet(item: $exportItem) { item in
            ActivityViewController(activityItems: [item.url])
        }
        .onAppear {
            if let initial = store.logCenterInitialMode,
               let pane = LogPane(rawValue: initial) {
                activePane = pane
                store.logCenterInitialMode = nil
            }
        }
        .onChange(of: store.logCenterInitialMode) { mode in
            if let mode, let pane = LogPane(rawValue: mode) {
                activePane = pane
                store.logCenterInitialMode = nil
            }
        }
        .task {
            await loadLogs()
        }
        .onChange(of: levelFilter) { _ in
            Task { await loadLogs() }
        }
        .onChange(of: categoryFilter) { _ in
            Task { await loadLogs() }
        }
        .onChange(of: followAccountScope) { _ in
            Task { await loadLogs() }
        }
        .onChange(of: store.selectedAccountFilter) { _ in
            Task { await loadLogs() }
        }
        .onChange(of: store.logsClearedTick) { _ in
            Task { await loadLogs() }
        }
        .onChange(of: store.recentLogs.first?.id) { _ in
            mergeNewestFromStore()
        }
    }

    private var hasMenuFilterActive: Bool {
        categoryFilter != "all"
    }

    private var actionsMenu: some View {
        Menu {
            Menu {
                Button {
                    categoryFilter = "all"
                } label: {
                    HStack {
                        Text("全部分类")
                        if categoryFilter == "all" {
                            Image(systemName: "checkmark")
                        }
                    }
                }
                Divider()
                ForEach(ActivityLogCategory.orderedKeys, id: \.self) { key in
                    Button {
                        categoryFilter = key
                    } label: {
                        HStack {
                            Text(ActivityLogCategory.label(for: key))
                            if categoryFilter == key {
                                Image(systemName: "checkmark")
                            }
                        }
                    }
                }
            } label: {
                Label(
                    categoryFilter == "all" ? "分类：全部分类" : "分类：\(ActivityLogCategory.label(for: categoryFilter))",
                    systemImage: "line.3.horizontal.decrease.circle"
                )
            }

            if store.selectedAccountFilter != "all" {
                Button {
                    followAccountScope.toggle()
                } label: {
                    Label(
                        "仅看当前账号",
                        systemImage: followAccountScope ? "checkmark.circle.fill" : "circle"
                    )
                }
            }

            if store.unreadLogCount > 0 {
                Divider()

                Button {
                    store.markAllLogsRead()
                } label: {
                    Label("全部标为已读", systemImage: "checkmark.circle")
                }
            }

            Divider()

            Button {
                Task { await exportLogs(format: "txt") }
            } label: {
                Label("导出文本日志 (.txt)", systemImage: "square.and.arrow.up")
            }
            .disabled(exporting)

            Button {
                Task { await exportLogs(format: "json") }
            } label: {
                Label("导出结构化日志 (.json)", systemImage: "curlybraces")
            }
            .disabled(exporting)

            Divider()

            Button(role: .destructive) {
                confirmClear = true
            } label: {
                Label("清空当前筛选日志", systemImage: "trash")
            }
        } label: {
            Image(systemName: hasMenuFilterActive ? "ellipsis.circle.fill" : "ellipsis.circle")
        }
        .disabled(clearing || exporting)
    }

    private var eventsPane: some View {
        let visibleEntries = displayedEntries
        return ScrollView {
            LazyVStack(alignment: .leading, spacing: 12) {
                LogCombinedFilterBar(
                    counts: counts,
                    levelFilter: $levelFilter,
                    onlyUnread: $onlyUnread
                )

                if store.hasUnignoredUpdate, let release = store.availableUpdate {
                    appUpdateCard(release)
                }

                if loading && entries.isEmpty {
                    HStack {
                        Spacer()
                        ProgressView("正在加载日志...")
                        Spacer()
                    }
                    .padding(.vertical, 40)
                } else if visibleEntries.isEmpty {
                    EmptyStateView(
                        icon: onlyUnread ? "checkmark.circle" : "bell.slash",
                        title: onlyUnread ? "暂无未读通知" : "暂无匹配日志",
                        message: onlyUnread
                            ? "已读记录已隐藏，可关闭「仅看未读」或前往完整日志中心查看历史记录。"
                            : "设备创建/回收、Jasna 任务与激活、批量下载及异常告警结果会自动持久记录在此。"
                    )
                    .padding(.top, 20)
                } else {
                    ForEach(visibleEntries) { entry in
                        let entryUnread = store.isLogUnread(entry)
                        LogEntryCardView(
                            entry: entry,
                            isUnread: entryUnread,
                            isExpanded: isEntryExpanded(entry),
                            onToggleExpand: { toggleExpand(entry) },
                            onCopy: { copyEntry(entry) },
                            onMarkRead: entryUnread ? { store.markLogRead(seq: entry.seq) } : nil,
                            onNavigate: { tab, session in
                                if isSheet { dismiss() }
                                store.handleLogNavigation(targetTab: tab, session: session)
                            }
                        )
                    }

                    if hasMore, let lastSeq = entries.last?.seq {
                        Button {
                            Task { await loadLogs(beforeSeq: lastSeq) }
                        } label: {
                            HStack(spacing: 6) {
                                if loadingMore {
                                    ProgressView()
                                        .scaleEffect(0.85)
                                }
                                Text(loadingMore ? "加载中..." : "加载更早日志")
                                    .font(.subheadline.weight(.medium))
                            }
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 10)
                        }
                        .buttonStyle(.bordered)
                        .disabled(loadingMore)
                        .padding(.top, 4)
                    }
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 10)
            .background(AlwaysBounceVerticalAnchor())
        }
        .alwaysBounceVertically()
        .scrollDismissesKeyboard(.interactively)
        .reliableRefreshable {
            await loadLogs()
        }
    }

    private func isEntryExpanded(_ entry: ActivityLogEntry) -> Bool {
        expandedIds.contains(entry.id)
    }

    private func toggleExpand(_ entry: ActivityLogEntry) {
        if expandedIds.contains(entry.id) {
            expandedIds.remove(entry.id)
        } else {
            expandedIds.insert(entry.id)
        }
    }

    private func copyEntry(_ entry: ActivityLogEntry) {
        let header = "[\(DateFormatters.formatShort(entry.timestamp))] [\(entry.logLevel.label)] \(entry.title)"
        let full = (entry.detail?.isEmpty == false) ? "\(header)\n\(entry.detail!)" : header
        UIPasteboard.general.string = full
        store.showToast(.info, title: "已复制日志内容")
    }

    private func mergeNewestFromStore() {
        guard let newest = store.recentLogs.first else { return }
        if effectiveAccountFilter != "all" && (newest.accountId ?? "") != effectiveAccountFilter {
            return
        }
        if categoryFilter != "all" && newest.category != categoryFilter {
            return
        }
        if !debouncedQuery.isEmpty {
            let q = debouncedQuery.lowercased()
            let hay = "\(newest.title) \(newest.detail ?? "") \(newest.sessionName ?? "") \(newest.accountName ?? "") \(newest.action ?? "")".lowercased()
            if !hay.contains(q) { return }
        }
        if !entries.contains(where: { $0.id == newest.id }) {
            counts = ActivityLogCounts(
                all: counts.all + 1,
                success: counts.success + (newest.level == "success" ? 1 : 0),
                error: counts.error + (newest.level == "error" ? 1 : 0),
                warning: counts.warning + (newest.level == "warning" ? 1 : 0),
                info: counts.info + (newest.level == "info" ? 1 : 0)
            )
            if levelFilter == "all" || newest.level == levelFilter {
                entries.insert(newest, at: 0)
            }
        }
    }

    private func exportLogs(format: String) async {
        exporting = true
        defer { exporting = false }
        do {
            let url = try await store.api.downloadExportedLogs(
                format: format,
                level: levelFilter,
                category: categoryFilter,
                account: effectiveAccountFilter,
                q: debouncedQuery
            )
            exportItem = ShareSheetItem(url: url)
        } catch {
            store.showToast(.error, title: "导出日志失败", detail: error.localizedDescription)
        }
    }

    private func loadLogs(beforeSeq: Int64? = nil) async {
        let isAppend = beforeSeq != nil
        if isAppend {
            loadingMore = true
        } else {
            loading = true
        }
        defer {
            loading = false
            loadingMore = false
        }

        do {
            let res = try await store.api.listActivityLogs(
                level: levelFilter,
                category: categoryFilter,
                account: effectiveAccountFilter,
                q: debouncedQuery,
                beforeSeq: beforeSeq,
                limit: 80
            )
            if isAppend {
                let existing = Set(entries.map { $0.id })
                let extra = res.entries.filter { !existing.contains($0.id) }
                entries.append(contentsOf: extra)
            } else {
                entries = res.entries
            }
            counts = res.counts
            hasMore = res.hasMore
            store.syncLatestLogSeq(res.latestSeq)
            store.syncLastReadLogSeq(res.lastReadSeq, readSeqs: res.readSeqs)
        } catch {
            if !error.isRequestCancellation {
                store.showToast(.error, title: "读取日志失败", detail: error.localizedDescription)
            }
        }
    }

    private func clearLogs() async {
        clearing = true
        defer { clearing = false }
        do {
            let res = try await store.api.clearActivityLogs(
                level: levelFilter,
                category: categoryFilter,
                account: effectiveAccountFilter
            )
            if let latest = res.latestSeq {
                store.syncLatestLogSeq(latest)
            }
            store.syncLastReadLogSeq(res.lastReadSeq, readSeqs: res.readSeqs)
            store.showToast(.info, title: "已清理 \(res.deleted) 条日志")
            await loadLogs()
        } catch {
            store.showToast(.error, title: "清空日志失败", detail: error.localizedDescription)
        }
    }

    private func appUpdateCard(_ release: AppUpdateRelease) -> some View {
        let sizePart = release.ipaSizeBytes > 0 ? " · \(DateFormatters.formatBytes(release.ipaSizeBytes))" : ""
        let trimmedBody = release.body.trimmingCharacters(in: .whitespacesAndNewlines)

        return Button {
            showUpdateSheet = true
        } label: {
            VStack(alignment: .leading, spacing: 8) {
                HStack(alignment: .top, spacing: 10) {
                    IconBadgeTile(icon: "arrow.down.app.fill", color: .blue, size: 36, cornerRadius: 10)

                    VStack(alignment: .leading, spacing: 3) {
                        HStack(spacing: 6) {
                            Text("发现新版本 \(release.displayVersion)")
                                .font(.subheadline.weight(.semibold))
                                .foregroundColor(.primary)
                                .lineLimit(1)
                            Spacer(minLength: 6)
                            StatusBadge(text: "应用更新", color: .blue, compact: true, dot: true)
                        }
                        Text("当前 \(AppVersion.current.displayString) → 最新 \(release.displayVersion)\(sizePart)")
                            .font(.caption)
                            .foregroundColor(.secondary)
                            .lineLimit(1)
                    }
                }

                if !trimmedBody.isEmpty {
                    Text(trimmedBody)
                        .font(.caption)
                        .foregroundColor(.secondary)
                        .lineLimit(2)
                        .multilineTextAlignment(.leading)
                }

                HStack {
                    Text("点击查看详情并通过巨魔安装")
                        .font(.caption)
                        .foregroundColor(.secondary)
                    Spacer(minLength: 0)
                    HStack(spacing: 3) {
                        Text("立即更新")
                        Image(systemName: "arrow.right")
                    }
                    .font(.caption.weight(.semibold))
                    .foregroundColor(.blue)
                }
            }
            .appCard(tint: .blue)
        }
        .buttonStyle(.plain)
    }
}

private struct LogCombinedFilterBar: View {
    @Environment(\.colorScheme) private var colorScheme

    let counts: ActivityLogCounts
    @Binding var levelFilter: String
    @Binding var onlyUnread: Bool

    private var levelItems: [(id: String, label: String, count: Int, tint: Color)] {
        [
            ("all", "全部", counts.all, .accentColor),
            ("success", "成功", counts.success, .green),
            ("error", "失败", counts.error, .red),
            ("warning", "警告", counts.warning, .orange),
            ("info", "信息", counts.info, .blue),
        ]
    }

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 5) {
                HStack(spacing: 1) {
                    ForEach(levelItems, id: \.id) { item in
                        let active = levelFilter == item.id
                        Button {
                            levelFilter = item.id
                        } label: {
                            HStack(spacing: 2) {
                                Text(item.label)
                                    .font(.system(size: 11, weight: .medium))
                                Text("\(item.count)")
                                    .font(.system(size: 11, weight: .bold).monospacedDigit())
                            }
                            .lineLimit(1)
                            .fixedSize(horizontal: true, vertical: false)
                            .padding(.horizontal, 5)
                            .padding(.vertical, 5)
                            .foregroundColor(active ? .white : item.tint)
                            .background(active ? item.tint : Color.clear)
                            .clipShape(Capsule())
                        }
                        .buttonStyle(.plain)
                    }
                }
                .padding(2.5)
                .background(AppTheme.cardBackground)
                .clipShape(Capsule())
                .overlay(
                    Capsule()
                        .strokeBorder(AppTheme.hairlineBorder(for: colorScheme), lineWidth: 0.5)
                )

                Button {
                    onlyUnread.toggle()
                } label: {
                    HStack(spacing: 3) {
                        Image(systemName: onlyUnread ? "checkmark.circle.fill" : "circle")
                            .font(.system(size: 10, weight: .semibold))
                        Text("仅看未读")
                    }
                    .font(.system(size: 11, weight: .medium))
                    .lineLimit(1)
                    .fixedSize(horizontal: true, vertical: false)
                    .padding(.horizontal, 7)
                    .padding(.vertical, 7)
                    .foregroundColor(onlyUnread ? .orange : .secondary)
                    .background(onlyUnread ? Color.orange.opacity(0.15) : AppTheme.cardBackground)
                    .clipShape(Capsule())
                    .overlay(
                        Capsule()
                            .strokeBorder(
                                onlyUnread ? Color.orange.opacity(0.28) : AppTheme.hairlineBorder(for: colorScheme),
                                lineWidth: 0.5
                            )
                    )
                }
                .buttonStyle(.plain)
            }
        }
    }
}

private struct LogEntryCardView: View {
    let entry: ActivityLogEntry
    let isUnread: Bool
    let isExpanded: Bool
    let onToggleExpand: () -> Void
    let onCopy: () -> Void
    var onMarkRead: (() -> Void)? = nil
    let onNavigate: (String, String?) -> Void

    private var isLocalOnlyNotice: Bool {
        entry.title.contains("仅保留本地") || (entry.detail?.contains("仅保留本地") ?? false)
    }

    @ViewBuilder
    private func highlightedDetailText(_ detail: String) -> some View {
        let lines = detail.components(separatedBy: .newlines)
        VStack(alignment: .leading, spacing: 2) {
            ForEach(Array(lines.enumerated()), id: \.offset) { _, line in
                Text(line)
                    .font(.caption.monospaced())
                    .fontWeight(line.contains("仅保留本地") ? .semibold : .regular)
                    .foregroundColor(line.contains("仅保留本地") ? .red : .primary)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
    }

    var body: some View {
        let lvl = entry.logLevel
        let jumpLabel = ActivityLogCategory.targetLabel(for: entry.targetTab)

        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .top, spacing: 8) {
                Image(systemName: lvl.icon)
                    .foregroundColor(lvl.color)
                    .font(.subheadline.weight(.semibold))
                    .padding(.top, 1)
                    .opacity(isUnread ? 1.0 : 0.60)
                    .accessibilityLabel(lvl.label)

                VStack(alignment: .leading, spacing: 3) {
                    HStack(spacing: 5) {
                        if isUnread {
                            Circle()
                                .fill(lvl.color)
                                .frame(width: 7, height: 7)
                        }
                        Text(entry.title)
                            .font(isUnread ? .subheadline.weight(.semibold) : .subheadline.weight(.medium))
                            .foregroundColor(isUnread ? .primary : .secondary)
                    }

                    Text("\(DateFormatters.formatRelative(entry.timestamp)) · \(DateFormatters.formatShort(entry.timestamp))")
                        .font(.caption2.monospacedDigit())
                        .foregroundColor(.secondary)
                }
                Spacer(minLength: 0)
            }

            FlowLayout(horizontalSpacing: 6, verticalSpacing: 6) {
                StatusBadge(text: entry.categoryLabel, color: .secondary, compact: true)
                if isLocalOnlyNotice {
                    StatusBadge(text: "仅保留本地", color: .red, icon: "exclamationmark.triangle.fill", compact: true)
                }
                if let acctName = entry.accountName, !acctName.isEmpty {
                    AccountBadgeView(name: acctName, colorKey: entry.accountColor, compact: true)
                }
                if let sessName = entry.sessionName, !sessName.isEmpty {
                    StatusBadge(text: sessName, color: .indigo, icon: "server.rack", compact: true)
                }
            }
            .opacity(isUnread ? 1.0 : 0.65)

            if let detail = entry.detail, !detail.isEmpty {
                if isExpanded {
                    highlightedDetailText(detail)
                        .padding(10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(AppTheme.insetBackground)
                        .clipShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
                } else {
                    Button(action: onToggleExpand) {
                        Text(detail)
                            .font(.caption)
                            .fontWeight(detail.contains("仅保留本地") ? .medium : .regular)
                            .foregroundColor(detail.contains("仅保留本地") ? .red : .secondary)
                            .lineLimit(1)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .buttonStyle(.plain)
                }
            }

            HStack(spacing: 14) {
                if let detail = entry.detail, !detail.isEmpty {
                    Button(isExpanded ? "收起详情" : "展开详情") {
                        onToggleExpand()
                    }
                    .font(.caption.weight(.medium))
                }

                Button {
                    onCopy()
                } label: {
                    Label("复制", systemImage: "doc.on.doc")
                        .font(.caption.weight(.medium))
                }

                if isUnread, let onMarkRead = onMarkRead {
                    Button {
                        onMarkRead()
                    } label: {
                        Label("已读", systemImage: "checkmark")
                            .font(.caption.weight(.medium))
                    }
                    .foregroundColor(.green)
                }

                Spacer(minLength: 0)

                if let tab = entry.targetTab, let jumpLabel = jumpLabel {
                    Button {
                        onNavigate(tab, entry.session)
                    } label: {
                        HStack(spacing: 3) {
                            Text(jumpLabel)
                            Image(systemName: "arrow.right")
                        }
                        .font(.caption.weight(.semibold))
                    }
                }
            }
            .foregroundColor(.accentColor)
            .opacity(isUnread ? 1.0 : 0.72)
        }
        .appCard(tint: isUnread ? lvl.color : nil)
    }
}

private struct CliRawLogsView: View {
    @EnvironmentObject private var store: AppStore

    @State private var lines: [String] = []
    @State private var query = ""
    @State private var loading = false

    private var lineChunks: [String] {
        guard !lines.isEmpty else { return [] }
        let chunkSize = 40
        var result: [String] = []
        result.reserveCapacity((lines.count + chunkSize - 1) / chunkSize)
        var start = 0
        while start < lines.count {
            let end = min(start + chunkSize, lines.count)
            result.append(lines[start..<end].joined(separator: "\n"))
            start = end
        }
        return result
    }

    var body: some View {
        VStack(spacing: 10) {
            HStack(spacing: 8) {
                TextField("过滤 colab.log 关键字...", text: $query)
                    .textFieldStyle(.roundedBorder)
                    .font(.caption)
                    .onSubmit {
                        Task { await load() }
                    }

                if !lines.isEmpty {
                    Button {
                        UIPasteboard.general.string = lines.joined(separator: "\n")
                        store.showToast(.info, title: "已复制 CLI 日志")
                    } label: {
                        Image(systemName: "doc.on.doc")
                    }
                    .buttonStyle(.bordered)
                }
            }
            .padding(.horizontal, 16)
            .padding(.top, 6)

            if loading && lines.isEmpty {
                Spacer()
                ProgressView("正在读取 colab.log...")
                Spacer()
            } else if lines.isEmpty {
                RefreshableEmptyScrollView(onRefresh: { await load() }) {
                    EmptyStateView(
                        icon: "terminal",
                        title: "暂无 CLI 日志",
                        message: "colab-cli 尚未输出日志，或当前过滤条件无匹配。"
                    )
                }
            } else {
                let chunks = lineChunks
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 0) {
                        ForEach(Array(chunks.enumerated()), id: \.offset) { idx, chunk in
                            Text(chunk)
                                .font(.system(size: 11, design: .monospaced))
                                .foregroundColor(.green)
                                .textSelection(.enabled)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .padding(.horizontal, 12)
                                .padding(.top, idx == 0 ? 12 : 0)
                                .padding(.bottom, idx == chunks.count - 1 ? 12 : 0)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(AlwaysBounceVerticalAnchor())
                }
                .alwaysBounceVertically()
                .scrollDismissesKeyboard(.interactively)
                .reliableRefreshable {
                    await load()
                }
                .background(Color.black.opacity(0.9))
                .clipShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
                .padding(.horizontal, 16)
                .padding(.bottom, 12)
            }
        }
        .task {
            await load()
        }
    }

    private func load() async {
        loading = true
        defer { loading = false }
        do {
            let res = try await store.api.systemLogs(lines: 250, q: query)
            lines = res.lines
        } catch {
            if !error.isRequestCancellation {
                store.showToast(.error, title: "读取 colab.log 失败", detail: error.localizedDescription)
            }
        }
    }
}
