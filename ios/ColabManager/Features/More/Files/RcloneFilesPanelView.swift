import SwiftUI
import UIKit

func formatRcloneBytesHuman(_ bytes: Int64) -> String {
    let safe = max(0.0, Double(bytes))
    if safe == 0 { return "0 B" }
    let units = ["B", "KB", "MB", "GB", "TB", "PB"]
    var val = safe
    var idx = 0
    while val >= 1024.0 && idx < units.count - 1 {
        val /= 1024.0
        idx += 1
    }
    if idx <= 1 {
        return String(format: "%.0f %@", val, units[idx])
    }
    return String(format: "%.1f %@", val, units[idx])
}

func formatRcloneBytesCompact(_ bytes: Int64) -> String {
    RcloneQuota.formatBytesCompact(bytes)
}

struct RcloneFilesPanelView: View {
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @EnvironmentObject private var store: AppStore

    let session: String
    var searchQuery: String = ""
    var refreshToken: Int = 0
    var initialPath: String = ""
    var localCurrentPath: String = "/content"
    var onQuotaUpdated: ((RcloneQuota) -> Void)? = nil
    var onPathChanged: ((String, String?, [String]?) -> Void)? = nil
    var onConfigChanged: ((Bool, [String]) -> Void)? = nil
    var onRequestTransferToLocal: (([RcloneTransferSourceInput], String, String) -> Void)? = nil
    var onOpenJasnaConfig: (() -> Void)? = nil
    var onCreateJasnaTask: (([String]) -> Void)? = nil

    @State private var loadedSession = ""
    @State private var currentPath = ""
    @State private var result: RcloneListResult?
    @State private var loading = false
    @State private var isTransitionLoading = false
    @State private var contentSlideOffset: CGFloat = 0
    @State private var contentOpacity: Double = 1.0
    @State private var loadGeneration: Int = 0
    @State private var busyOp = false
    @State private var busyOpLabel: String?
    @State private var refreshingQuota = false
    @State private var errorMsg = ""
    @State private var deletingPath = ""
    @State private var pendingDeleteItems: [RcloneDeleteItem] = []
    @State private var showBatchDeleteConfirm = false

    @State private var selectionMode = false
    @State private var selectedPaths = Set<String>()

    @State private var showNewFolderAlert = false
    @State private var newFolderName = ""
    @State private var renameTarget: RcloneEntry?
    @State private var renameText = ""
    @State private var showRemoteManager = false
    @State private var remoteManagerInitialTab: RcloneRemoteManagerSheet.Tab = .list

    private var breadcrumbs: (remote: String, segments: [(label: String, path: String)]) {
        Self.splitBreadcrumbs(result?.path ?? (currentPath.isEmpty ? initialPath : currentPath))
    }

    private var activeDirPath: String {
        result?.path ?? (currentPath.isEmpty ? breadcrumbs.remote : currentPath)
    }

    private var parentPath: String? {
        let segs = breadcrumbs.segments
        if segs.isEmpty { return nil }
        if segs.count == 1 { return breadcrumbs.remote }
        return segs[segs.count - 2].path
    }

    private var filteredEntries: [RcloneEntry] {
        let list = result?.entries ?? []
        let q = searchQuery.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if q.isEmpty { return list }
        return list.filter { $0.name.lowercased().contains(q) }
    }

    private var selectedEntries: [RcloneEntry] {
        (result?.entries ?? []).filter { selectedPaths.contains($0.path) }
    }

    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 0) {
                    VStack(alignment: .leading, spacing: 12) {
                        quotaCard
                        navigationControls
                        breadcrumbStrip
                        if let opLabel = busyOpLabel {
                            HStack(spacing: 8) {
                                ProgressView()
                                    .controlSize(.small)
                                Text(opLabel)
                                    .font(.caption.weight(.medium))
                                    .foregroundColor(.primary)
                                    .lineLimit(1)
                                Spacer()
                            }
                            .padding(.horizontal, 12)
                            .padding(.vertical, 8)
                            .background(Color.accentColor.opacity(0.10), in: RoundedRectangle(cornerRadius: 8))
                            .transition(.move(edge: .top).combined(with: .opacity))
                        }
                    }
                    .padding(.bottom, 12)

                    directoryContentSection
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 10)
            }
            .background(AppTheme.canvasBackground)
            .reliableRefreshable {
                await loadDirectory(path: currentPath.isEmpty ? initialPath : currentPath, forceAbout: true)
            }

            if selectionMode && !selectedEntries.isEmpty {
                batchActionBar
            }
        }
        .task(id: "\(session)#\(refreshToken)") {
            let sessionChanged = loadedSession != session
            if sessionChanged {
                loadedSession = session
                result = nil
                errorMsg = ""
                currentPath = initialPath
                selectedPaths.removeAll()
                selectionMode = false
            }
            let target = sessionChanged ? initialPath : (currentPath.isEmpty ? initialPath : currentPath)
            await loadDirectory(path: target, forceAbout: false)
        }
        .alert("新建云盘文件夹", isPresented: $showNewFolderAlert) {
            TextField("文件夹名称", text: $newFolderName)
                .textInputAutocapitalization(.never)
            Button("创建") { Task { await createFolder() } }
            Button("取消", role: .cancel) {}
        }
        .alert("重命名云盘条目", isPresented: Binding(get: { renameTarget != nil }, set: { if !$0 { renameTarget = nil } })) {
            TextField("新名称", text: $renameText)
                .textInputAutocapitalization(.never)
            Button("确定") { Task { await performRename() } }
            Button("取消", role: .cancel) {}
        }
        .confirmationDialog("确认删除所选云盘条目？", isPresented: $showBatchDeleteConfirm, titleVisibility: .visible) {
            Button("永久删除 (\(pendingDeleteItems.count) 项)", role: .destructive) {
                Task { await performDelete(items: pendingDeleteItems) }
            }
            Button("取消", role: .cancel) {
                pendingDeleteItems = []
            }
        } message: {
            if pendingDeleteItems.count == 1, let first = pendingDeleteItems.first {
                Text("将永久删除 \(first.path)\(first.isDir ? " 及其内部所有文件" : "")（删除后无法恢复）。")
            } else {
                Text("将永久删除选中的 \(pendingDeleteItems.count) 个云盘文件/目录，删除后无法恢复。")
            }
        }
        .sheet(isPresented: $showRemoteManager) {
            RcloneRemoteManagerSheet(
                session: session,
                initialTab: remoteManagerInitialTab,
                onSelectRemote: { rem in
                    Task { await loadDirectory(path: rem, forceAbout: true) }
                },
                onUpdated: { updatedCfg, focusRemote in
                    let remotes = updatedCfg.remotes ?? []
                    let configured = updatedCfg.exists && !remotes.isEmpty
                    onConfigChanged?(configured, remotes)
                    guard configured else {
                        result = nil
                        currentPath = ""
                        errorMsg = ""
                        return
                    }
                    let nextPath = focusRemote ?? remotes.first ?? activeDirPath
                    if !nextPath.isEmpty {
                        Task { await loadDirectory(path: nextPath, forceAbout: true) }
                    }
                }
            )
            .environmentObject(store)
        }
    }

    private var quotaCard: some View {
        let quota = result?.quota
        let activeRemote = quota?.remote ?? breadcrumbs.remote
        let activeDetail = result?.remoteDetails?.first(where: { $0.name == activeRemote })
        let total = max(0, quota?.totalBytes ?? 0)
        let used = max(0, quota?.usedBytes ?? 0)
        let ratio = (quota?.hasQuota == true && total > 0) ? min(1.0, max(0.0, Double(used) / Double(total))) : 0.0
        let barColor: Color = ratio >= 0.9 ? .red : (ratio >= 0.75 ? .orange : .green)

        return VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Image(systemName: "externaldrive.badge.icloud")
                    .foregroundColor(.green)
                Text("远端存储空间")
                    .font(.subheadline.weight(.semibold))
                StatusBadge(text: activeRemote, color: .secondary, compact: true)
                if let label = activeDetail?.label, !label.isEmpty, label != "rclone 云盘" {
                    StatusBadge(text: label, color: .blue, compact: true)
                }
                Spacer()
                Button {
                    Task { await refreshQuotaOnly() }
                } label: {
                    HStack(spacing: 4) {
                        if refreshingQuota {
                            ProgressView()
                                .controlSize(.mini)
                        } else {
                            Image(systemName: "arrow.clockwise")
                                .font(.caption)
                        }
                        Text("刷新空间")
                            .font(.caption.weight(.medium))
                    }
                    .padding(.horizontal, 8)
                    .padding(.vertical, 4)
                    .background(Color.secondary.opacity(0.12), in: Capsule())
                }
                .buttonStyle(.plain)
                .disabled(loading || refreshingQuota)
            }

            if let q = quota, q.hasQuota {
                VStack(alignment: .leading, spacing: 6) {
                    HStack(spacing: 8) {
                        Text("剩余 \(formatRcloneBytesHuman(q.freeBytes))")
                            .font(.caption.weight(.semibold).monospaced())
                            .foregroundColor(.green)
                        Text(q.totalBytes > 0
                             ? "已用 \(formatRcloneBytesHuman(q.usedBytes)) / 共 \(formatRcloneBytesHuman(q.totalBytes))"
                             : "已用 \(formatRcloneBytesHuman(q.usedBytes))")
                            .font(.caption.monospaced())
                            .foregroundStyle(.secondary)
                        Spacer()
                        if q.totalBytes > 0 {
                            Text("\(Int((ratio * 100).rounded()))%")
                                .font(.caption2.monospaced())
                                .foregroundStyle(.secondary)
                        }
                    }
                    if q.totalBytes > 0 {
                        ProgressView(value: ratio)
                            .tint(barColor)
                    }
                    if q.trashedBytes > 0 {
                        Text("回收站占用：\(formatRcloneBytesHuman(q.trashedBytes))")
                            .font(.caption2.monospaced())
                            .foregroundStyle(.secondary)
                    }
                }
            } else if let qErr = quota?.error, !qErr.isEmpty {
                Text("容量查询提示：\(qErr)")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            } else {
                Text(loading ? "正在读取云盘容量..." : "该远端存储未返回固定总容量或暂不支持容量查询")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        }
        .appCard(padding: 12)
    }

    private var navigationControls: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                if let remotes = result?.remotes, remotes.count > 1 {
                    Menu {
                        ForEach(remotes, id: \.self) { rem in
                            Button(rem) {
                                Task { await loadDirectory(path: rem, forceAbout: true) }
                            }
                        }
                    } label: {
                        Label(breadcrumbs.remote, systemImage: "chevron.down")
                            .font(.caption.monospaced().weight(.semibold))
                            .padding(.horizontal, 10)
                            .padding(.vertical, 6)
                            .background(Color.secondary.opacity(0.14), in: Capsule())
                    }
                }

                Button {
                    remoteManagerInitialTab = .list
                    showRemoteManager = true
                } label: {
                    Label("管理云盘", systemImage: "externaldrive.badge.icloud")
                        .font(.caption.weight(.medium))
                        .foregroundColor(.green)
                        .padding(.horizontal, 10)
                        .padding(.vertical, 6)
                        .background(Color.green.opacity(0.14), in: Capsule())
                }
                .buttonStyle(.plain)

                Button {
                    newFolderName = ""
                    showNewFolderAlert = true
                } label: {
                    Label("新建目录", systemImage: "folder.badge.plus")
                        .font(.caption.weight(.medium))
                        .foregroundColor(.green)
                        .padding(.horizontal, 10)
                        .padding(.vertical, 6)
                        .background(Color.green.opacity(0.14), in: Capsule())
                }
                .buttonStyle(.plain)
                .disabled(loading || busyOp)

                Button {
                    withAnimation {
                        selectionMode.toggle()
                        if !selectionMode {
                            selectedPaths.removeAll()
                        }
                    }
                } label: {
                    Label(selectionMode ? "完成多选" : "多选", systemImage: selectionMode ? "checkmark.circle.fill" : "checklist")
                        .font(.caption.weight(.medium))
                        .foregroundColor(selectionMode ? .white : .primary)
                        .padding(.horizontal, 10)
                        .padding(.vertical, 6)
                        .background(selectionMode ? Color.accentColor : Color.secondary.opacity(0.12), in: Capsule())
                }
                .buttonStyle(.plain)

                Button {
                    if let p = parentPath {
                        triggerNavHaptic()
                        Task { await loadDirectory(path: p, forceAbout: false, direction: .backward) }
                    }
                } label: {
                    Label("上级", systemImage: "arrow.left")
                        .font(.caption.weight(.medium))
                        .foregroundColor(.primary)
                        .padding(.horizontal, 10)
                        .padding(.vertical, 6)
                        .background(Color.secondary.opacity(0.12), in: Capsule())
                }
                .buttonStyle(.plain)
                .disabled(parentPath == nil || loading)
                .opacity(parentPath == nil ? 0.45 : 1)

                Button {
                    triggerNavHaptic()
                    Task { await loadDirectory(path: breadcrumbs.remote, forceAbout: false, direction: .backward) }
                } label: {
                    Text("根目录")
                        .font(.caption.weight(.medium))
                        .padding(.horizontal, 10)
                        .padding(.vertical, 6)
                        .background(Color.secondary.opacity(0.12), in: Capsule())
                }
                .buttonStyle(.plain)
                .disabled(activeDirPath == breadcrumbs.remote || loading)

                if let defPath = result?.defaultPath, !defPath.isEmpty, defPath != breadcrumbs.remote {
                    Button {
                        triggerNavHaptic()
                        Task { await loadDirectory(path: defPath, forceAbout: false, direction: .neutral) }
                    } label: {
                        Text("默认输出目录")
                            .font(.caption.weight(.medium))
                            .foregroundColor(.green)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 6)
                            .background(Color.green.opacity(0.12), in: Capsule())
                    }
                    .buttonStyle(.plain)
                    .disabled(defPath == activeDirPath || loading)
                }

                Button {
                    copyPath(activeDirPath)
                } label: {
                    Label("复制路径", systemImage: "doc.on.doc")
                        .font(.caption.weight(.medium))
                        .padding(.horizontal, 10)
                        .padding(.vertical, 6)
                        .background(Color.blue.opacity(0.12), in: Capsule())
                }
                .buttonStyle(.plain)
            }
        }
    }

    private var breadcrumbStrip: some View {
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                ScrollViewReader { proxy in
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 4) {
                            let isAtRoot = breadcrumbs.segments.isEmpty
                            Button {
                                guard !isAtRoot else { return }
                                triggerNavHaptic()
                                Task { await loadDirectory(path: breadcrumbs.remote, forceAbout: false, direction: .backward) }
                            } label: {
                                Text(breadcrumbs.remote)
                                    .font(.caption.monospaced().weight(.semibold))
                                    .foregroundColor(isAtRoot ? .primary : .accentColor)
                                    .padding(.horizontal, 2)
                                    .padding(.vertical, 2)
                            }
                            .buttonStyle(.plain)

                            ForEach(Array(breadcrumbs.segments.enumerated()), id: \.element.path) { idx, seg in
                                let isCurrent = idx == breadcrumbs.segments.count - 1
                                Image(systemName: "chevron.right")
                                    .font(.caption2)
                                    .foregroundStyle(.secondary)
                                Button {
                                    guard !isCurrent else { return }
                                    triggerNavHaptic()
                                    Task { await loadDirectory(path: seg.path, forceAbout: false, direction: .backward) }
                                } label: {
                                    Text(seg.label)
                                        .font(.caption.monospaced().weight(isCurrent ? .semibold : .regular))
                                        .foregroundColor(isCurrent ? .primary : .accentColor)
                                        .padding(.horizontal, 2)
                                        .padding(.vertical, 2)
                                }
                                .buttonStyle(.plain)
                            }

                            Color.clear
                                .frame(width: 1, height: 1)
                                .id("rclone_crumb_end")
                        }
                        .padding(.leading, 10)
                        .padding(.trailing, loading ? 4 : 10)
                        .padding(.vertical, 6)
                    }
                    .onChange(of: currentPath) { _ in
                        withAnimation(.easeOut(duration: 0.2)) {
                            proxy.scrollTo("rclone_crumb_end", anchor: .trailing)
                        }
                    }
                }

                if loading {
                    ProgressView()
                        .controlSize(.mini)
                        .padding(.trailing, 8)
                        .transition(.opacity)
                }
            }

            if loading || busyOp {
                FileLoadingProgressStrip()
                    .transition(.opacity)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color.secondary.opacity(0.08), in: RoundedRectangle(cornerRadius: 8))
        .clipShape(RoundedRectangle(cornerRadius: 8))
        .animation(.easeInOut(duration: 0.16), value: loading || busyOp)
    }

    @ViewBuilder
    private var directoryContentSection: some View {
        if isTransitionLoading || (loading && result == nil) {
            VStack(spacing: 0) {
                ForEach(0..<6, id: \.self) { idx in
                    FileSkeletonRow(index: idx)
                        .padding(.horizontal, 12)
                        .padding(.vertical, 9)
                    if idx < 5 {
                        Divider().opacity(0.4)
                    }
                }
            }
            .allowsHitTesting(false)
            .appCard(padding: 0)
            .offset(x: contentSlideOffset)
            .opacity(contentOpacity)
        } else if !errorMsg.isEmpty {
            VStack(spacing: 10) {
                Text(errorMsg)
                    .font(.caption)
                    .foregroundColor(.red)
                    .multilineTextAlignment(.center)
                HStack(spacing: 10) {
                    Button("添加 / 管理云盘") {
                        remoteManagerInitialTab = .add
                        showRemoteManager = true
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(.green)
                    Button("重新加载") {
                        Task { await loadDirectory(path: currentPath.isEmpty ? breadcrumbs.remote : currentPath, forceAbout: true) }
                    }
                    .buttonStyle(.bordered)
                }
            }
            .frame(maxWidth: .infinity)
            .padding(20)
            .appCard(padding: 0)
            .offset(x: contentSlideOffset)
            .opacity(contentOpacity)
        } else if let res = result, !res.exists {
            VStack(spacing: 10) {
                Image(systemName: "folder.badge.questionmark")
                    .font(.title2)
                    .foregroundStyle(.secondary)
                Text("目录 \(res.path) 尚未创建")
                    .font(.caption.weight(.semibold))
                Text("可直接创建此目录以便将本地文件复制到此处，或先返回远端根目录查看已有文件。")
                    .font(.caption2)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                HStack(spacing: 10) {
                    if res.path != breadcrumbs.remote {
                        Button("立即创建此目录") {
                            Task { await createCurrentMissingDir(res.path) }
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(.green)
                        .disabled(busyOp)
                    }
                    Button("前往 \(breadcrumbs.remote) 根目录") {
                        Task { await loadDirectory(path: breadcrumbs.remote, forceAbout: false, direction: .backward) }
                    }
                    .buttonStyle(.bordered)
                }
            }
            .frame(maxWidth: .infinity)
            .padding(24)
            .appCard(padding: 0)
            .offset(x: contentSlideOffset)
            .opacity(contentOpacity)
        } else {
            let visibleEntries = filteredEntries
            if visibleEntries.isEmpty {
                Text(searchQuery.isEmpty ? "当前目录为空" : "未找到匹配的文件或目录")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .center)
                    .padding(.vertical, 36)
                    .appCard(padding: 0)
                    .offset(x: contentSlideOffset)
                    .opacity(contentOpacity)
            } else {
                let totalCount = visibleEntries.count
                ForEach(Array(visibleEntries.enumerated()), id: \.element.id) { idx, entry in
                    let isFirst = idx == 0
                    let isLast = idx == totalCount - 1
                    let corners: UIRectCorner = {
                        if isFirst && isLast { return .allCorners }
                        if isFirst { return [.topLeft, .topRight] }
                        if isLast { return [.bottomLeft, .bottomRight] }
                        return []
                    }()
                    let rowShape = RoundedCornerShape(
                        radius: (isFirst || isLast) ? AppTheme.cardRadius : 0,
                        corners: corners
                    )

                    VStack(spacing: 0) {
                        entryRow(entry)
                        if !isLast {
                            Divider().opacity(0.4)
                        }
                    }
                    .background(AppTheme.cardBackground)
                    .clipShape(rowShape)
                    .overlay(
                        rowShape.strokeBorder(
                            AppTheme.hairlineBorder(for: colorScheme),
                            lineWidth: colorScheme == .dark ? 0.5 : 0.67
                        )
                    )
                    .offset(x: contentSlideOffset)
                    .opacity(contentOpacity)
                }
            }
        }
    }

    private var taskIndex: FileJasnaTaskIndex {
        FileJasnaTaskIndex.build(from: store.taskPool?.tasks ?? [])
    }

    private func entryRow(_ entry: RcloneEntry) -> some View {
        let isBusyDelete = deletingPath == entry.path
        let isSelected = selectedPaths.contains(entry.path)
        let taskMatch = taskIndex.lookupRclone(path: entry.path, isDir: entry.isDir)
        let isTaskLocked = taskMatch?.isLocked == true
        return HStack(spacing: 0) {
            if selectionMode {
                Button {
                    if isSelected {
                        selectedPaths.remove(entry.path)
                    } else {
                        selectedPaths.insert(entry.path)
                    }
                } label: {
                    Image(systemName: isSelected ? "checkmark.circle.fill" : "circle")
                        .foregroundColor(isSelected ? .accentColor : .secondary)
                        .font(.body)
                        .padding(.leading, 12)
                        .padding(.trailing, 10)
                        .padding(.vertical, 12)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }

            Button {
                if selectionMode {
                    if isSelected {
                        selectedPaths.remove(entry.path)
                    } else {
                        selectedPaths.insert(entry.path)
                    }
                } else if entry.isDir {
                    triggerNavHaptic()
                    Task { await loadDirectory(path: entry.path, forceAbout: false, direction: .forward) }
                } else {
                    copyPath(entry.path)
                }
            } label: {
                HStack(spacing: 10) {
                    entryIcon(entry)
                        .font(.body)
                        .frame(width: 22)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(entry.name)
                            .font(.subheadline.monospaced().weight(entry.isDir ? .semibold : .regular))
                            .foregroundColor(.primary)
                            .lineLimit(2)
                        HStack(spacing: 6) {
                            if let taskMatch {
                                FileJasnaTaskBadgeView(match: taskMatch)
                            }
                            Text(entry.isDir ? "目录" : formatRcloneBytesHuman(entry.size))
                                .font(.caption2.monospaced())
                                .foregroundStyle(.secondary)
                            if let mod = entry.modTime, !mod.isEmpty {
                                Text(Self.formatModTime(mod))
                                    .font(.caption2.monospaced())
                                    .foregroundStyle(.tertiary)
                            }
                        }
                    }
                    Spacer()
                    if entry.isDir && !selectionMode {
                        Image(systemName: "chevron.right")
                            .font(.caption2)
                            .foregroundStyle(.tertiary)
                    }
                }
                .padding(.leading, selectionMode ? 0 : 12)
                .padding(.trailing, selectionMode ? 12 : 8)
                .padding(.vertical, 9)
                .contentShape(Rectangle())
            }
            .buttonStyle(FileFlatRowButtonStyle())

            if !selectionMode {
                HStack(spacing: 2) {
                    if isVideoEntry(entry), let onCreateJasnaTask {
                        Button {
                            onCreateJasnaTask([entry.path])
                        } label: {
                            Image(systemName: "film.stack")
                                .font(.caption)
                                .foregroundColor(isTaskLocked ? .secondary : .orange)
                                .opacity(isTaskLocked ? 0.35 : 1)
                                .padding(6)
                        }
                        .accessibilityLabel(isTaskLocked ? "已有活跃 Jasna 任务" : "创建 Jasna 任务")
                        .buttonStyle(.plain)
                        .disabled(isTaskLocked)
                    }
                    if let onRequestTransferToLocal {
                        Button {
                            onRequestTransferToLocal(
                                [RcloneTransferSourceInput(path: entry.path, isDir: entry.isDir, name: entry.name)],
                                "copy",
                                activeDirPath
                            )
                        } label: {
                            Image(systemName: "arrow.down.doc")
                                .font(.caption)
                                .foregroundColor(.blue)
                                .padding(6)
                        }
                        .buttonStyle(.plain)
                    }

                    Button {
                        pendingDeleteItems = [RcloneDeleteItem(path: entry.path, isDir: entry.isDir)]
                        showBatchDeleteConfirm = true
                    } label: {
                        if isBusyDelete {
                            ProgressView()
                                .controlSize(.mini)
                                .padding(6)
                        } else {
                            Image(systemName: "trash")
                                .font(.caption)
                                .foregroundColor(.red)
                                .padding(6)
                        }
                    }
                    .buttonStyle(.plain)
                    .disabled(isBusyDelete)
                }
                .padding(.trailing, 8)
            }
        }
        .background(isSelected && selectionMode ? Color.accentColor.opacity(0.08) : Color.clear)
        .contextMenu {
            if isVideoEntry(entry), let onCreateJasnaTask {
                Button {
                    onCreateJasnaTask([entry.path])
                } label: {
                    Label("创建 Jasna 任务", systemImage: "film.stack")
                }
                Divider()
            }
            if let onRequestTransferToLocal {
                Button {
                    onRequestTransferToLocal(
                        [RcloneTransferSourceInput(path: entry.path, isDir: entry.isDir, name: entry.name)],
                        "copy",
                        activeDirPath
                    )
                } label: {
                    Label("复制到本地 (\(localCurrentPath))...", systemImage: "arrow.down.doc")
                }
                Button {
                    onRequestTransferToLocal(
                        [RcloneTransferSourceInput(path: entry.path, isDir: entry.isDir, name: entry.name)],
                        "move",
                        activeDirPath
                    )
                } label: {
                    Label("移动到本地...", systemImage: "folder.badge.minus")
                }
                Divider()
            }
            Button {
                renameTarget = entry
                renameText = entry.name
            } label: {
                Label("重命名", systemImage: "pencil")
            }
            Button {
                copyPath(entry.path)
            } label: {
                Label("复制 rclone 路径", systemImage: "doc.on.doc")
            }
            Divider()
            Button(role: .destructive) {
                pendingDeleteItems = [RcloneDeleteItem(path: entry.path, isDir: entry.isDir)]
                showBatchDeleteConfirm = true
            } label: {
                Label("删除", systemImage: "trash")
            }
        }
    }

    private var batchActionBar: some View {
        let videoPaths = selectedEntries.filter { isVideoEntry($0) }.map(\.path)
        return HStack(spacing: 12) {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 14) {
                    if !videoPaths.isEmpty, let onCreateJasnaTask {
                        Button("创建任务 (\(videoPaths.count))") {
                            onCreateJasnaTask(videoPaths)
                        }
                        .foregroundColor(.orange)
                        .fontWeight(.semibold)
                    }
                    Button("复制路径") {
                        copySelectedPaths()
                    }
                    if let onRequestTransferToLocal {
                        Button("复制到本地") {
                            let sources = selectedEntries.map {
                                RcloneTransferSourceInput(path: $0.path, isDir: $0.isDir, name: $0.name)
                            }
                            onRequestTransferToLocal(sources, "copy", activeDirPath)
                        }
                        Button("移动到本地") {
                            let sources = selectedEntries.map {
                                RcloneTransferSourceInput(path: $0.path, isDir: $0.isDir, name: $0.name)
                            }
                            onRequestTransferToLocal(sources, "move", activeDirPath)
                        }
                    }
                }
            }
            Button("删除 (\(selectedEntries.count))", role: .destructive) {
                pendingDeleteItems = selectedEntries.map { RcloneDeleteItem(path: $0.path, isDir: $0.isDir) }
                showBatchDeleteConfirm = true
            }
            .fixedSize(horizontal: true, vertical: false)
        }
        .font(.subheadline.weight(.medium))
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
        .background(.ultraThinMaterial)
    }

    private func isVideoEntry(_ entry: RcloneEntry) -> Bool {
        if entry.isDir { return false }
        let lower = entry.name.lowercased()
        let mime = (entry.mimeType ?? "").lowercased()
        return lower.hasSuffix(".mp4")
            || lower.hasSuffix(".mkv")
            || lower.hasSuffix(".mov")
            || lower.hasSuffix(".webm")
            || lower.hasSuffix(".avi")
            || lower.hasSuffix(".ts")
            || lower.hasSuffix(".flv")
            || lower.hasSuffix(".m4v")
            || lower.hasSuffix(".wmv")
            || mime.hasPrefix("video/")
    }

    private func isArchiveEntry(_ entry: RcloneEntry) -> Bool {
        if entry.isDir { return false }
        let lower = entry.name.lowercased()
        return lower.hasSuffix(".zip")
            || lower.hasSuffix(".tar")
            || lower.hasSuffix(".gz")
            || lower.hasSuffix(".7z")
            || lower.hasSuffix(".rar")
    }

    @ViewBuilder
    private func entryIcon(_ entry: RcloneEntry) -> some View {
        if entry.isDir {
            Image(systemName: "folder.fill")
                .foregroundColor(.orange)
        } else {
            if isVideoEntry(entry) {
                Image(systemName: "film")
                    .foregroundColor(.green)
            } else if isArchiveEntry(entry) {
                Image(systemName: "doc.zipper")
                    .foregroundColor(.blue)
            } else {
                Image(systemName: "doc.text")
                    .foregroundStyle(.secondary)
            }
        }
    }

    private func triggerNavHaptic() {
        UIImpactFeedbackGenerator(style: .light).impactOccurred()
    }

    private func animateDirectoryTransition(_ direction: FileNavDirection) {
        if reduceMotion || direction == .neutral {
            contentSlideOffset = 0
            contentOpacity = 0.0
            withAnimation(.easeOut(duration: 0.20)) {
                contentOpacity = 1.0
            }
            return
        }
        contentSlideOffset = direction == .forward ? 22 : -22
        contentOpacity = 0.0
        withAnimation(.spring(response: 0.30, dampingFraction: 1.0)) {
            contentSlideOffset = 0
            contentOpacity = 1.0
        }
    }

    private func loadDirectory(path: String, forceAbout: Bool, direction: FileNavDirection = .neutral) async {
        guard !session.isEmpty else { return }
        loadGeneration += 1
        let gen = loadGeneration
        let prevPath = currentPath
        let prevResult = result
        let isDifferentDir = (path != currentPath) || (result == nil)

        if isDifferentDir {
            currentPath = path
            isTransitionLoading = true
            loading = true
            animateDirectoryTransition(direction)
        } else {
            withAnimation(.easeInOut(duration: 0.16)) {
                loading = true
            }
        }
        errorMsg = ""
        selectedPaths.removeAll()

        defer {
            if gen == loadGeneration {
                withAnimation(.easeOut(duration: 0.18)) {
                    loading = false
                    isTransitionLoading = false
                }
            }
        }

        do {
            let res = try await store.api.jasnaRcloneFiles(
                session: session,
                path: path,
                includeAbout: true,
                forceAbout: forceAbout
            )
            guard gen == loadGeneration else { return }
            withAnimation(.easeOut(duration: 0.20)) {
                result = res
                currentPath = res.path
                isTransitionLoading = false
            }
            onPathChanged?(res.path, res.defaultPath, res.remotes)
            if let q = res.quota, q.hasQuota {
                onQuotaUpdated?(q)
            }
        } catch {
            guard gen == loadGeneration else { return }
            if isDifferentDir, let prevResult {
                withAnimation(.easeOut(duration: 0.18)) {
                    currentPath = prevPath
                    result = prevResult
                    isTransitionLoading = false
                }
                store.showToast(.error, title: "打开目录失败", detail: error.localizedDescription)
            } else {
                errorMsg = error.localizedDescription
            }
        }
    }

    private func refreshQuotaOnly() async {
        guard !session.isEmpty else { return }
        refreshingQuota = true
        defer { refreshingQuota = false }
        do {
            let remote = result?.remote ?? breadcrumbs.remote
            let q = try await store.api.jasnaRcloneAbout(session: session, remote: remote, force: true)
            if let cur = result {
                result = RcloneListResult(
                    remote: cur.remote,
                    path: cur.path,
                    defaultPath: cur.defaultPath,
                    remotes: cur.remotes,
                    exists: cur.exists,
                    entries: cur.entries,
                    quota: q
                )
            }
            if q.hasQuota {
                onQuotaUpdated?(q)
            }
            store.showToast(.success, title: "\(q.remote) 空间信息已刷新")
        } catch {
            store.showToast(.error, title: "刷新云盘空间失败", detail: error.localizedDescription)
        }
    }

    private func createFolder() async {
        let trimmed = newFolderName.trimmingCharacters(in: .whitespacesAndNewlines).trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        newFolderName = ""
        guard !trimmed.isEmpty else { return }
        let base = activeDirPath.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        let target = base.hasSuffix(":") ? "\(base)\(trimmed)" : "\(base)/\(trimmed)"
        withAnimation(.easeInOut(duration: 0.16)) {
            busyOp = true
            busyOpLabel = "正在创建云盘目录 \(trimmed)..."
        }
        defer {
            withAnimation(.easeInOut(duration: 0.16)) {
                busyOp = false
                busyOpLabel = nil
            }
        }
        do {
            let created = try await store.api.jasnaRcloneMkdir(session: session, path: target)
            store.showToast(.success, title: "已创建云盘目录", detail: created)
            await loadDirectory(path: activeDirPath, forceAbout: false)
        } catch {
            store.showToast(.error, title: "创建目录失败", detail: error.localizedDescription)
        }
    }

    private func createCurrentMissingDir(_ targetPath: String) async {
        withAnimation(.easeInOut(duration: 0.16)) {
            busyOp = true
            busyOpLabel = "正在创建云盘目录..."
        }
        defer {
            withAnimation(.easeInOut(duration: 0.16)) {
                busyOp = false
                busyOpLabel = nil
            }
        }
        do {
            let created = try await store.api.jasnaRcloneMkdir(session: session, path: targetPath)
            store.showToast(.success, title: "已创建云盘目录", detail: created)
            await loadDirectory(path: created, forceAbout: false)
        } catch {
            store.showToast(.error, title: "创建目录失败", detail: error.localizedDescription)
        }
    }

    private func performRename() async {
        guard let target = renameTarget else { return }
        let newName = renameText.trimmingCharacters(in: .whitespacesAndNewlines)
        renameTarget = nil
        guard !newName.isEmpty else { return }
        withAnimation(.easeInOut(duration: 0.16)) {
            busyOp = true
            busyOpLabel = "正在重命名为 \(newName)..."
        }
        defer {
            withAnimation(.easeInOut(duration: 0.16)) {
                busyOp = false
                busyOpLabel = nil
            }
        }
        do {
            let dest = try await store.api.jasnaRcloneRename(session: session, source: target.path, newName: newName)
            store.showToast(.success, title: "重命名成功", detail: dest)
            await loadDirectory(path: activeDirPath, forceAbout: false)
        } catch {
            store.showToast(.error, title: "重命名失败", detail: error.localizedDescription)
        }
    }

    private func performDelete(items: [RcloneDeleteItem]) async {
        guard !items.isEmpty else { return }
        pendingDeleteItems = []
        withAnimation(.easeInOut(duration: 0.16)) {
            if items.count == 1 {
                deletingPath = items[0].path
            } else {
                busyOp = true
            }
            busyOpLabel = "正在删除 \(items.count) 项云盘条目..."
        }
        defer {
            withAnimation(.easeInOut(duration: 0.16)) {
                deletingPath = ""
                busyOp = false
                busyOpLabel = nil
            }
        }
        do {
            if items.count == 1 {
                try await store.api.jasnaRcloneDelete(session: session, path: items[0].path, isDir: items[0].isDir)
            } else {
                _ = try await store.api.jasnaRcloneBatchDelete(session: session, items: items)
            }
            selectionMode = false
            selectedPaths.removeAll()
            store.showToast(.success, title: "已删除 \(items.count) 项云盘条目")
            await loadDirectory(path: activeDirPath, forceAbout: true)
        } catch {
            store.showToast(.error, title: "删除失败", detail: error.localizedDescription)
        }
    }

    private func copyPath(_ value: String) {
        UIPasteboard.general.string = value
        store.showToast(.success, title: "已复制 rclone 路径", detail: value)
    }

    private func copySelectedPaths() {
        var ordered = filteredEntries.filter { selectedPaths.contains($0.path) }.map(\.path)
        var seen = Set(ordered)
        for entry in selectedEntries where seen.insert(entry.path).inserted {
            ordered.append(entry.path)
        }
        for path in selectedPaths.sorted() where seen.insert(path).inserted {
            ordered.append(path)
        }
        guard !ordered.isEmpty else { return }
        UIPasteboard.general.string = ordered.joined(separator: "\n")
        if ordered.count == 1 {
            store.showToast(.success, title: "已复制 rclone 路径", detail: ordered[0])
        } else {
            store.showToast(.success, title: "已复制 \(ordered.count) 条 rclone 路径", detail: "\(ordered[0]) 等 \(ordered.count) 项")
        }
    }

    private static func splitBreadcrumbs(_ fullPath: String) -> (remote: String, segments: [(label: String, path: String)]) {
        let trimmed = fullPath.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let colonIdx = trimmed.firstIndex(of: ":") else {
            return ("gdrive:", [])
        }
        let remoteEnd = trimmed.index(after: colonIdx)
        let remote = String(trimmed[..<remoteEnd])
        let sub = String(trimmed[remoteEnd...]).trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        if sub.isEmpty {
            return (remote, [])
        }
        let parts = sub.split(separator: "/").map(String.init).filter { !$0.isEmpty }
        var segs: [(label: String, path: String)] = []
        for idx in parts.indices {
            let joined = parts[0...idx].joined(separator: "/")
            segs.append((label: parts[idx], path: "\(remote)\(joined)"))
        }
        return (remote, segs)
    }

    private static func formatModTime(_ raw: String) -> String {
        DateFormatters.formatYearMonthDayHourMinute(raw)
    }
}
