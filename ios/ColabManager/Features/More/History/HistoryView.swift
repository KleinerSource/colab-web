import SwiftUI

struct HistoryView: View {
    @EnvironmentObject private var store: AppStore

    @State private var sessions: [HistorySessionSummary] = []
    @State private var loading = false

    var body: some View {
        List {
            if loading && sessions.isEmpty {
                ProgressView()
            } else if sessions.isEmpty {
                EmptyStateView(
                    icon: "clock.arrow.circlepath",
                    title: "暂无会话历史记录",
                    message: "colab-cli 的 ~/.config/colab-cli/history/*.jsonl 执行历史将展示在此处。"
                )
            } else {
                ForEach(sessions) { item in
                    NavigationLink {
                        HistoryDetailView(summary: item)
                    } label: {
                        VStack(alignment: .leading, spacing: 4) {
                            HStack {
                                Text(item.session)
                                    .font(.subheadline.weight(.semibold))
                                Spacer()
                                StatusBadge(
                                    text: item.terminated ? "已结束" : "活动",
                                    color: item.terminated ? .secondary : .green
                                )
                            }
                            HStack(spacing: 10) {
                                if let hw = item.hardware, !hw.isEmpty {
                                    Text(hw)
                                }
                                Text("\(item.eventCount) 条事件")
                                Text(DateFormatters.formatBytes(item.fileSizeBytes))
                            }
                            .font(.caption)
                            .foregroundColor(.secondary)
                            if let last = item.lastEventAt {
                                Text("最近事件：\(DateFormatters.formatShort(last))")
                                    .font(.caption2)
                                    .foregroundColor(.secondary)
                            }
                        }
                        .padding(.vertical, 2)
                    }
                }
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle("会话历史")
        .navigationBarTitleDisplayMode(.inline)
        .reliableRefreshable {
            await load()
        }
        .task {
            await load()
        }
    }

    private func load() async {
        loading = true
        defer { loading = false }
        if let list = try? await store.api.listHistory() {
            sessions = list
        }
    }
}

private struct HistoryDetailView: View {
    @EnvironmentObject private var store: AppStore
    let summary: HistorySessionSummary

    @State private var events: [HistoryEvent] = []
    @State private var eventTypeFilter = ""
    @State private var searchText = ""
    @State private var loading = false
    @State private var shareItem: ShareSheetItem?

    var body: some View {
        List {
            if loading && events.isEmpty {
                ProgressView()
            } else if events.isEmpty {
                Text("没有匹配的历史事件")
                    .foregroundColor(.secondary)
            } else {
                ForEach(events) { ev in
                    VStack(alignment: .leading, spacing: 4) {
                        HStack {
                            StatusBadge(text: ev.eventType, color: .accentColor)
                            Spacer()
                            Text(DateFormatters.formatShort(ev.timestamp))
                                .font(.caption2.monospacedDigit())
                                .foregroundColor(.secondary)
                        }
                        Text(ev.raw.map { "\($0.key): \($0.value.displayString)" }.sorted().joined(separator: "\n"))
                            .font(.caption.monospaced())
                            .foregroundColor(.secondary)
                            .lineLimit(6)
                    }
                    .padding(.vertical, 2)
                }
            }
        }
        .listStyle(.insetGrouped)
        .navigationTitle(summary.session)
        .navigationBarTitleDisplayMode(.inline)
        .reliableRefreshable {
            await loadEvents()
        }
        .searchable(text: $searchText, placement: .navigationBarDrawer(displayMode: .always), prompt: "检索日志关键词")
        .onSubmit(of: .search) {
            Task { await loadEvents() }
        }
        .toolbar {
            ToolbarItemGroup(placement: .navigationBarTrailing) {
                Menu {
                    Button("全部类型") { eventTypeFilter = ""; Task { await loadEvents() } }
                    Button("仅代码执行 (exec)") { eventTypeFilter = "exec"; Task { await loadEvents() } }
                    Button("仅输出 (output)") { eventTypeFilter = "output"; Task { await loadEvents() } }
                } label: {
                    Image(systemName: "line.3.horizontal.decrease.circle")
                }

                Menu {
                    Button("导出 Notebook (.ipynb)") { Task { await exportHistory("ipynb") } }
                    Button("导出 Markdown (.md)") { Task { await exportHistory("md") } }
                    Button("导出纯文本 (.txt)") { Task { await exportHistory("txt") } }
                    Button("导出 JSONL (.jsonl)") { Task { await exportHistory("jsonl") } }
                } label: {
                    Image(systemName: "square.and.arrow.up")
                }
            }
        }
        .task {
            await loadEvents()
        }
        .sheet(item: $shareItem) { item in
            ActivityViewController(activityItems: [item.url])
        }
    }

    private func loadEvents() async {
        loading = true
        defer { loading = false }
        if let list = try? await store.api.getHistory(session: summary.session, type: eventTypeFilter, q: searchText) {
            events = list
        }
    }

    private func exportHistory(_ format: String) async {
        do {
            let url = try await store.api.downloadExportedHistory(
                session: summary.session,
                format: format,
                eventType: eventTypeFilter.isEmpty ? nil : eventTypeFilter
            )
            shareItem = ShareSheetItem(url: url)
        } catch {
            store.showToast(.error, title: "导出失败", detail: error.localizedDescription)
        }
    }
}
