import PhotosUI
import SwiftUI
import UIKit
import UniformTypeIdentifiers

enum FileManagerSource: String, CaseIterable, Hashable {
    case local
    case rclone
}

struct FileManagerView: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var initialSession: String? = nil
    var initialSource: FileManagerSource = .local
    var embedded: Bool = false
    var defaultPath: String? = nil
    var initialRclonePath: String = ""
    var modalTitle: String? = nil
    var onCloseModal: (() -> Void)? = nil
    var onSendToTerminal: ((String) -> Void)? = nil

    @State private var source: FileManagerSource = .local
    @State private var initializedSource = false
    @State private var rcloneRefreshToken = 0
    @State private var selectedSession = ""
    @State private var pickerSession = ""
    @State private var currentPath = "/content"
    @State private var entries: [FileEntry] = []
    @State private var searchText = ""
    @State private var loading = false
    @State private var isTransitionLoading = false
    @State private var contentSlideOffset: CGFloat = 0
    @State private var contentOpacity: Double = 1.0
    @State private var loadGeneration: Int = 0
    @State private var busyOperationLabel: String?
    @State private var uploading = false
    @State private var uploadProgress: Double = 0
    @State private var selection = Set<String>()
    @State private var editMode: EditMode = .inactive

    @State private var editingFilePath: String?
    @State private var showEditor = false
    @State private var showFileImporter = false
    @State private var selectedPhotoItems: [PhotosPickerItem] = []

    @State private var showNewFolderAlert = false
    @State private var newFolderName = ""
    @State private var showNewFileAlert = false
    @State private var newFileName = ""

    @State private var renameTarget: FileEntry?
    @State private var renameText = ""
    @State private var chmodTarget: FileEntry?
    @State private var chmodText = "755"
    @State private var statResult: FileStat?

    @State private var batchMoveMode: String? // "compress"
    @State private var batchTargetPaths: [String] = []
    @State private var batchDestInput = "/content"
    @State private var directoryTransferDraft: DirectoryTransferDraft?
    @State private var confirmDeletePaths: [String] = []
    @State private var showDeleteConfirm = false
    @State private var downloadingPath: String?
    @State private var shareItem: ShareSheetItem?

    @State private var rcloneCurrentPath = ""
    @State private var rcloneDefaultPath = ""
    @State private var rcloneRemotes: [String] = []
    @State private var rcloneConfigured = false
    @State private var showRcloneSetupSheet = false
    @State private var transfers: [RcloneTransferJob] = []
    @State private var prevTransferStages: [String: String] = [:]
    @State private var pendingTransferDraft: PendingRcloneTransferDraft?
    @State private var showTransferQueueSheet = false
    @State private var jasnaPrefillTarget: JasnaPrefillFilesInput?
    @State private var jasnaCfgMeta: JasnaConfigResponse?

    private var activeSessions: [SessionInfo] {
        store.filteredActiveSessions
    }

    private var selectedSessionObj: SessionInfo? {
        activeSessions.first(where: { $0.apiKey == selectedSession })
    }

    private static func sortedEntries(_ items: [FileEntry]) -> [FileEntry] {
        items.sorted { a, b in
            if a.isDir != b.isDir { return a.isDir }
            return a.name.localizedStandardCompare(b.name) == .orderedAscending
        }
    }

    private var filteredEntries: [FileEntry] {
        guard !searchText.isEmpty else { return entries }
        return entries.filter { $0.name.localizedCaseInsensitiveContains(searchText) }
    }

    var body: some View {
        applyStandaloneChrome(baseContent)
            .onAppear {
                consumePendingFileManagerOpen()
                if !initializedSource {
                    initializedSource = true
                    source = embedded ? .local : initialSource
                }
                syncSession()
            }
            .onChange(of: store.pendingFileManagerOpen) { _ in
                consumePendingFileManagerOpen()
            }
            .onChange(of: source) { next in
                if next == .rclone {
                    editMode = .inactive
                    selection.removeAll()
                } else if entries.isEmpty, !selectedSession.isEmpty {
                    Task { await loadDir(currentPath) }
                }
            }
            .onChange(of: store.sessions) { _ in
                syncSession()
                if selectedSessionObj?.rcloneConfigured == true {
                    rcloneConfigured = true
                }
            }
            .onChange(of: store.selectedAccountFilter) { _ in
                syncSession()
            }
            .fileImporter(isPresented: $showFileImporter, allowedContentTypes: [.data], allowsMultipleSelection: true) { res in
                if case .success(let urls) = res {
                    Task { await uploadURLs(urls) }
                }
            }
            .alert("新建文件夹", isPresented: $showNewFolderAlert) {
                TextField("文件夹名称", text: $newFolderName)
                    .textInputAutocapitalization(.never)
                Button("创建") { Task { await createFolder() } }
                Button("取消", role: .cancel) {}
            }
            .alert("新建文件", isPresented: $showNewFileAlert) {
                TextField("文件名 (如 run.py)", text: $newFileName)
                    .textInputAutocapitalization(.never)
                Button("创建并编辑") { Task { await createEmptyFile() } }
                Button("取消", role: .cancel) {}
            }
            .alert("重命名", isPresented: Binding(get: { renameTarget != nil }, set: { if !$0 { renameTarget = nil } })) {
                TextField("新名称", text: $renameText)
                    .textInputAutocapitalization(.never)
                Button("确定") { Task { await performRename() } }
                Button("取消", role: .cancel) {}
            }
            .alert("修改权限 (chmod)", isPresented: Binding(get: { chmodTarget != nil }, set: { if !$0 { chmodTarget = nil } })) {
                TextField("如 755 或 +x", text: $chmodText)
                    .textInputAutocapitalization(.never)
                Button("应用") { Task { await performChmod() } }
                Button("取消", role: .cancel) {}
            }
            .alert(batchTitle, isPresented: Binding(get: { batchMoveMode != nil }, set: { if !$0 { batchMoveMode = nil; batchTargetPaths = [] } })) {
                TextField("目标路径", text: $batchDestInput)
                    .textInputAutocapitalization(.never)
                Button("执行") { Task { await performBatchTransfer() } }
                Button("取消", role: .cancel) {}
            }
            .alert("文件属性", isPresented: Binding(get: { statResult != nil }, set: { if !$0 { statResult = nil } })) {
                Button("好", role: .cancel) {}
            } message: {
                if let st = statResult {
                    Text("路径：\(st.path)\n大小：\(DateFormatters.formatBytes(st.size))\n类型：\(st.isDir ? "目录" : "文件")")
                }
            }
            .confirmationDialog("确认删除所选项目？", isPresented: $showDeleteConfirm, titleVisibility: .visible) {
                Button("永久删除 (\(confirmDeletePaths.count) 项)", role: .destructive) {
                    Task { await deletePaths(confirmDeletePaths) }
                }
                Button("取消", role: .cancel) {}
            }
            .sheet(item: $directoryTransferDraft) { draft in
                RemoteDirectoryPickerSheet(
                    session: selectedSession,
                    mode: draft.mode,
                    sourcePaths: draft.paths,
                    initialDir: draft.initialDir,
                    workDir: selectedSessionObj?.effectiveWorkDir ?? "/content",
                    onConfirm: { destDir, overwrite in
                        await performDirectoryTransfer(
                            mode: draft.mode,
                            paths: draft.paths,
                            dest: destDir,
                            overwrite: overwrite
                        )
                    }
                )
                .environmentObject(store)
            }
            .sheet(isPresented: $showEditor) {
                if let path = editingFilePath {
                    FileEditorView(session: selectedSession, remotePath: path)
                        .environmentObject(store)
                }
            }
            .sheet(item: $shareItem) { item in
                ActivityViewController(activityItems: [item.url])
            }
            .sheet(item: $pendingTransferDraft) { draft in
                RcloneTransferConfirmSheet(draft: draft) { op, overwrite, destDir in
                    await submitTransferDraft(draft: draft, op: op, overwrite: overwrite, destDir: destDir)
                }
            }
            .sheet(isPresented: $showTransferQueueSheet) {
                RcloneTransferQueueSheet(
                    session: selectedSession,
                    transfers: $transfers,
                    onRefresh: { await refreshTransfers(silent: false) },
                    onRetry: { job in await retryTransferJob(job) }
                )
                .environmentObject(store)
            }
            .sheet(isPresented: $showRcloneSetupSheet) {
                RcloneRemoteManagerSheet(
                    session: selectedSession,
                    initialTab: .add,
                    onUpdated: { updatedCfg, _ in
                        let remotes = updatedCfg.remotes ?? []
                        let configured = updatedCfg.exists && !remotes.isEmpty
                        rcloneRemotes = remotes
                        rcloneConfigured = configured
                        if configured {
                            source = .rclone
                            rcloneRefreshToken += 1
                            showRcloneSetupSheet = false
                        }
                    }
                )
                .environmentObject(store)
            }
            .sheet(item: $jasnaPrefillTarget) { target in
                JasnaPublishTaskSheet(
                    cfgMeta: $jasnaCfgMeta,
                    initialSession: target.session,
                    initialFiles: target,
                    onPublished: { _ in
                        editMode = .inactive
                        selection.removeAll()
                    }
                )
                .environmentObject(store)
            }
            .task {
                if store.taskPool == nil {
                    await store.refreshTaskPool()
                }
            }
            .task(id: selectedSession) {
                transfers = []
                prevTransferStages = [:]
                rcloneCurrentPath = ""
                rcloneDefaultPath = ""
                rcloneRemotes = []
                let initConfigured = (initialSource == .rclone) || (selectedSessionObj?.rcloneConfigured == true)
                rcloneConfigured = initConfigured
                if !initConfigured && source == .rclone {
                    source = .local
                }
                guard !selectedSession.isEmpty else { return }
                let targetSession = selectedSession
                if let cfg = try? await store.api.jasnaRcloneConfig(session: targetSession),
                   selectedSession == targetSession {
                    let remotes = cfg.remotes ?? []
                    let configured = cfg.exists && !remotes.isEmpty
                    rcloneRemotes = remotes
                    rcloneConfigured = configured
                    if !configured && source == .rclone {
                        source = .local
                    }
                }
                if selectedSession == targetSession && rcloneConfigured {
                    await refreshTransfers(silent: true)
                }
            }
            .task(id: transferPollingKey) {
                guard !selectedSession.isEmpty, transfers.contains(where: { $0.isActive }) else { return }
                while !Task.isCancelled {
                    try? await Task.sleep(nanoseconds: 2_000_000_000)
                    if Task.isCancelled { break }
                    await refreshTransfers(silent: true)
                }
            }
    }

    @ViewBuilder
    private var baseContent: some View {
        Group {
            if activeSessions.isEmpty {
                RefreshableEmptyScrollView(onRefresh: { await store.refreshAll() }) {
                    NodeRequiredEmptyStateView(
                        icon: "folder",
                        title: "暂无可用算力节点",
                        message: "请先通过向导添加本机 Linux GPU、SSH 服务器或 Colab 实例，然后浏览与传输节点文件。"
                    )
                }
                .background(AppTheme.canvasBackground)
            } else if selectedSession.isEmpty || selectedSessionObj == nil {
                emptyFilesLaunchView
            } else {
                VStack(spacing: 0) {
                    if !embedded && onCloseModal == nil {
                        deviceSelectorBar
                        if rcloneConfigured {
                            Divider()
                            sourcePickerBar
                        }
                        if !transfers.isEmpty {
                            transferStatusBanner
                        }
                    }
                    Divider()
                    if !embedded && rcloneConfigured && source == .rclone {
                        RcloneFilesPanelView(
                            session: selectedSession,
                            searchQuery: searchText,
                            refreshToken: rcloneRefreshToken,
                            initialPath: initialRclonePath,
                            localCurrentPath: currentPath,
                            onPathChanged: { path, defPath, remotes in
                                rcloneCurrentPath = path
                                if let defPath, !defPath.isEmpty {
                                    rcloneDefaultPath = defPath
                                }
                                if let remotes {
                                    rcloneRemotes = remotes
                                }
                            },
                            onConfigChanged: { configured, remotes in
                                rcloneRemotes = remotes
                                rcloneConfigured = configured
                                if !configured && source == .rclone {
                                    source = .local
                                }
                            },
                            onRequestTransferToLocal: { sources, op, sourceDir in
                                openTransferToLocalDraft(sources: sources, op: op, sourceDir: sourceDir)
                            },
                            onCreateJasnaTask: { paths in
                                openCreateJasnaTask(source: .rclone, paths: paths)
                            }
                        )
                    } else {
                        breadcrumbBar
                        Divider()
                        if let opLabel = busyOperationLabel {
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
                            .padding(.vertical, 7)
                            .background(Color.accentColor.opacity(0.10))
                            .transition(.move(edge: .top).combined(with: .opacity))
                            Divider()
                        }
                        List(selection: $selection) {
                            Section {
                                if currentPath != "/" {
                                    let parent = (currentPath as NSString).deletingLastPathComponent
                                    let parentTarget = parent.isEmpty ? "/" : parent
                                    Button {
                                        triggerNavHaptic()
                                        Task { await loadDir(parentTarget, direction: .backward) }
                                    } label: {
                                        HStack(spacing: 10) {
                                            Image(systemName: "arrow.up.doc")
                                                .foregroundColor(.accentColor)
                                                .frame(width: 24)
                                            Text(".. 返回上一级")
                                                .font(.subheadline)
                                                .foregroundColor(.primary)
                                            Spacer()
                                        }
                                        .contentShape(Rectangle())
                                    }
                                }

                                if uploading {
                                    ProgressView(value: uploadProgress) {
                                        Text("正在上传至 \(currentPath) (\(Int(uploadProgress * 100))%)")
                                            .font(.caption)
                                    }
                                }

                                let visibleEntries = filteredEntries
                                if isTransitionLoading {
                                    ForEach(0..<6, id: \.self) { idx in
                                        FileSkeletonRow(index: idx)
                                            .allowsHitTesting(false)
                                            .offset(x: contentSlideOffset)
                                            .opacity(contentOpacity)
                                    }
                                } else if visibleEntries.isEmpty {
                                    Text("目录为空或无匹配项")
                                        .foregroundColor(.secondary)
                                        .offset(x: contentSlideOffset)
                                        .opacity(contentOpacity)
                                } else {
                                    ForEach(visibleEntries) { entry in
                                        fileRow(entry)
                                            .tag(entry.path)
                                            .offset(x: contentSlideOffset)
                                            .opacity(contentOpacity)
                                    }
                                }
                            }
                        }
                        .listStyle(.plain)
                        .environment(\.editMode, $editMode)
                        .reliableRefreshable {
                            await loadDir(currentPath)
                        }

                        if editMode == .active && !selection.isEmpty {
                            batchActionToolbar
                        }
                    }
                }
            }
        }
    }

    @ViewBuilder
    private func applyStandaloneChrome<Content: View>(_ content: Content) -> some View {
        if embedded {
            content
        } else {
            let navStyled = content
                .navigationTitle(modalTitle ?? "远程文件")
                .navigationBarTitleDisplayMode(.inline)
                .searchable(text: $searchText, placement: .navigationBarDrawer(displayMode: .always), prompt: "筛选文件名")
                .toolbar {
                    if let onCloseModal {
                        ToolbarItem(placement: .navigationBarLeading) {
                            Button("关闭", action: onCloseModal)
                        }
                    }
                    ToolbarItem(placement: .navigationBarTrailing) {
                        HStack(spacing: 12) {
                            if !activeSessions.isEmpty && !selectedSession.isEmpty && selectedSessionObj != nil {
                                if rcloneConfigured || !transfers.isEmpty {
                                    Button {
                                        showTransferQueueSheet = true
                                    } label: {
                                        ZStack(alignment: .topTrailing) {
                                            Image(systemName: "arrow.left.arrow.right.circle")
                                            if activeTransferCount > 0 {
                                                Circle()
                                                    .fill(Color.orange)
                                                    .frame(width: 7, height: 7)
                                                    .offset(x: 3, y: -2)
                                            }
                                        }
                                    }
                                }

                                if rcloneConfigured && source == .rclone {
                                    Button {
                                        rcloneRefreshToken += 1
                                    } label: {
                                        Image(systemName: "arrow.clockwise")
                                    }
                                } else {
                                    Button(editMode == .active ? "完成" : "多选") {
                                        withAnimation {
                                            editMode = editMode == .active ? .inactive : .active
                                            selection.removeAll()
                                        }
                                    }

                                    Menu {
                                        Button {
                                            showFileImporter = true
                                        } label: {
                                            Label("从文件 App 上传", systemImage: "arrow.up.doc")
                                        }
                                        Button {
                                            showNewFolderAlert = true
                                        } label: {
                                            Label("新建文件夹", systemImage: "folder.badge.plus")
                                        }
                                        Button {
                                            showNewFileAlert = true
                                        } label: {
                                            Label("新建文本文件", systemImage: "doc.badge.plus")
                                        }
                                        if !embedded && !rcloneConfigured {
                                            Divider()
                                            Button {
                                                showRcloneSetupSheet = true
                                            } label: {
                                                Label("关联 rclone 云盘", systemImage: "icloud.and.arrow.up")
                                            }
                                        }
                                    } label: {
                                        Image(systemName: "plus.circle.fill")
                                    }
                                }
                            }
                        }
                    }
                }
            if onCloseModal == nil {
                navStyled
                    .toolbarBackground(AppTheme.cardBackground, for: .tabBar)
                    .toolbarBackground(.visible, for: .tabBar)
            } else {
                navStyled
            }
        }
    }

    private var embeddedToolbar: some View {
        VStack(spacing: 6) {
            HStack(spacing: 8) {
                Label("文件管理", systemImage: "folder.fill")
                    .font(.caption.weight(.semibold))
                    .foregroundColor(.primary)

                Spacer(minLength: 4)

                if let onSendToTerminal {
                    Button {
                        let escaped = currentPath.replacingOccurrences(of: "'", with: "'\\''")
                        onSendToTerminal("cd '\(escaped)'\n")
                    } label: {
                        Label("终端 cd", systemImage: "terminal")
                            .font(.caption2.weight(.medium))
                            .padding(.horizontal, 8)
                            .padding(.vertical, 4)
                            .background(Color.accentColor.opacity(0.14))
                            .foregroundColor(.accentColor)
                            .clipShape(Capsule())
                    }
                    .buttonStyle(.plain)
                }

                Button {
                    triggerNavHaptic()
                    Task { await loadDir(currentPath) }
                } label: {
                    if loading {
                        ProgressView()
                            .controlSize(.mini)
                            .padding(5)
                    } else {
                        Image(systemName: "arrow.clockwise")
                            .font(.caption)
                            .foregroundColor(.secondary)
                            .padding(5)
                    }
                }
                .buttonStyle(.plain)
                .disabled(loading)

                Menu {
                    Button {
                        showFileImporter = true
                    } label: {
                        Label("从文件 App 上传", systemImage: "arrow.up.doc")
                    }
                    Button {
                        showNewFolderAlert = true
                    } label: {
                        Label("新建文件夹", systemImage: "folder.badge.plus")
                    }
                    Button {
                        showNewFileAlert = true
                    } label: {
                        Label("新建文本文件", systemImage: "doc.badge.plus")
                    }
                    Divider()
                    Button {
                        withAnimation {
                            editMode = editMode == .active ? .inactive : .active
                            selection.removeAll()
                        }
                    } label: {
                        Label(editMode == .active ? "退出多选" : "批量多选", systemImage: "checklist")
                    }
                } label: {
                    Image(systemName: "plus.circle.fill")
                        .font(.subheadline)
                        .foregroundColor(.accentColor)
                }
            }

            HStack(spacing: 6) {
                Image(systemName: "magnifyingglass")
                    .font(.caption2)
                    .foregroundColor(.secondary)
                TextField("筛选当前目录文件名", text: $searchText)
                    .font(.caption)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                if !searchText.isEmpty {
                    Button {
                        searchText = ""
                    } label: {
                        Image(systemName: "xmark.circle.fill")
                            .font(.caption)
                            .foregroundColor(.secondary)
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.horizontal, 8)
            .padding(.vertical, 5)
            .background(AppTheme.insetBackground)
            .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
        .background(AppTheme.canvasBackground)
    }

    private var sourcePickerBar: some View {
        Picker("文件来源", selection: $source) {
            Text("节点文件").tag(FileManagerSource.local)
            Text("rclone 云盘").tag(FileManagerSource.rclone)
        }
        .pickerStyle(.segmented)
        .padding(.horizontal, 12)
        .padding(.vertical, 6)
        .background(AppTheme.canvasBackground)
    }

    private var deviceSelectorBar: some View {
        HStack(spacing: 8) {
            NodePickerMenu(
                sessions: activeSessions,
                allSessions: store.sessions,
                selection: $selectedSession,
                capability: .all,
                emptyPlaceholder: "选择节点"
            ) { newSession in
                pickerSession = newSession
                if let sess = activeSessions.first(where: { $0.apiKey == newSession }) {
                    let workDir = sess.effectiveWorkDir
                    currentPath = workDir
                    batchDestInput = workDir
                    if source == .local {
                        Task { await loadDir(workDir) }
                    } else {
                        entries = []
                    }
                }
            }

            Spacer(minLength: 6)

            if source == .local {
                PhotosPicker(selection: $selectedPhotoItems, matching: .any(of: [.images, .videos])) {
                    Label("传相册", systemImage: "photo")
                        .font(.caption.weight(.medium))
                        .foregroundColor(.accentColor)
                        .padding(.horizontal, 10)
                        .padding(.vertical, 6)
                        .background(AppTheme.cardBackground)
                        .clipShape(Capsule())
                        .overlay(
                            Capsule()
                                .strokeBorder(AppTheme.hairlineBorder(for: colorScheme), lineWidth: 0.75)
                        )
                }
                .onChange(of: selectedPhotoItems) { items in
                    if !items.isEmpty {
                        Task { await uploadPhotoItems(items) }
                    }
                }
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
        .background(AppTheme.canvasBackground)
    }

    private var breadcrumbBar: some View {
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                ScrollViewReader { proxy in
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 4) {
                            Button("/") {
                                guard currentPath != "/" else { return }
                                triggerNavHaptic()
                                Task { await loadDir("/", direction: .backward) }
                            }
                            .font(.caption.monospaced().weight(currentPath == "/" ? .bold : .semibold))
                            .foregroundColor(currentPath == "/" ? .primary : .accentColor)
                            .padding(.horizontal, 2)
                            .padding(.vertical, 2)

                            let parts = currentPath.split(separator: "/").map(String.init)
                            ForEach(Array(parts.enumerated()), id: \.offset) { idx, part in
                                let target = "/" + parts[0...idx].joined(separator: "/")
                                let isCurrent = idx == parts.count - 1
                                Image(systemName: "chevron.right")
                                    .font(.caption2)
                                    .foregroundColor(.secondary)
                                Button(part) {
                                    guard !isCurrent else { return }
                                    triggerNavHaptic()
                                    Task { await loadDir(target, direction: .backward) }
                                }
                                .font(.caption.monospaced().weight(isCurrent ? .bold : .regular))
                                .foregroundColor(isCurrent ? .primary : .accentColor)
                                .padding(.horizontal, 2)
                                .padding(.vertical, 2)
                            }

                            Color.clear
                                .frame(width: 1, height: 1)
                                .id("local_crumb_end")
                        }
                        .padding(.leading, 12)
                        .padding(.trailing, loading ? 4 : 12)
                        .padding(.vertical, 8)
                    }
                    .onChange(of: currentPath) { _ in
                        withAnimation(.easeOut(duration: 0.2)) {
                            proxy.scrollTo("local_crumb_end", anchor: .trailing)
                        }
                    }
                }

                if loading {
                    ProgressView()
                        .controlSize(.mini)
                        .padding(.trailing, 10)
                        .transition(.opacity)
                }
            }

            if loading || busyOperationLabel != nil {
                FileLoadingProgressStrip()
                    .transition(.opacity)
            }
        }
        .background(Color(UIColor.secondarySystemBackground))
        .animation(.easeInOut(duration: 0.16), value: loading || busyOperationLabel != nil)
    }

    private func fileRow(_ entry: FileEntry) -> some View {
        Group {
            if entry.isDir && editMode != .active {
                HStack(spacing: 10) {
                    Button {
                        triggerNavHaptic()
                        Task { await loadDir(entry.path, direction: .forward) }
                    } label: {
                        fileRowContent(entry, showTrailingAccessory: false)
                    }
                    .buttonStyle(.plain)

                    if downloadingPath == entry.path {
                        ProgressView()
                            .controlSize(.small)
                    } else {
                        Button {
                            Task { await downloadAndShare(entry) }
                        } label: {
                            Image(systemName: "arrow.down.circle")
                                .font(.body)
                                .foregroundColor(.accentColor)
                        }
                        .accessibilityLabel("打包 ZIP 并下载")
                        .buttonStyle(.borderless)
                        .disabled(downloadingPath != nil)
                    }

                    Image(systemName: "chevron.right")
                        .font(.caption)
                        .foregroundColor(.secondary)
                }
            } else if !entry.isDir && entry.isEditableText && editMode != .active {
                Button {
                    editingFilePath = entry.path
                    showEditor = true
                } label: {
                    fileRowContent(entry)
                }
            } else {
                fileRowContent(entry)
            }
        }
        .contextMenu {
            fileContextMenu(entry)
        }
    }

    private var taskIndex: FileJasnaTaskIndex {
        FileJasnaTaskIndex.build(from: store.taskPool?.tasks ?? [])
    }

    private func fileRowContent(_ entry: FileEntry, showTrailingAccessory: Bool = true) -> some View {
        let taskMatch = taskIndex.lookupLocal(path: entry.path, isDir: entry.isDir)
        let isTaskLocked = taskMatch?.isLocked == true

        return HStack(spacing: 10) {
            Image(systemName: entry.isDir ? "folder.fill" : (entry.isVideo ? "film.fill" : (entry.isArchive ? "doc.zipper" : (entry.isEditableText ? "doc.text" : "doc"))))
                .foregroundColor(entry.isDir ? .accentColor : .secondary)
                .frame(width: 24)
            VStack(alignment: .leading, spacing: 2) {
                Text(entry.name)
                    .font(.subheadline)
                    .foregroundColor(.primary)
                    .lineLimit(1)
                HStack(spacing: 6) {
                    if let taskMatch {
                        FileJasnaTaskBadgeView(match: taskMatch)
                    }
                    if !entry.isDir {
                        Text(DateFormatters.formatBytes(entry.size))
                    }
                    if let mod = entry.modTime {
                        Text(DateFormatters.formatShort(mod))
                    }
                }
                .font(.caption2)
                .foregroundColor(.secondary)
            }
            Spacer()
            if showTrailingAccessory {
                if downloadingPath == entry.path {
                    ProgressView()
                        .controlSize(.small)
                } else if entry.isDir {
                    Image(systemName: "chevron.right")
                        .font(.caption)
                        .foregroundColor(.secondary)
                } else if editMode != .active {
                    HStack(spacing: 10) {
                        if entry.isVideo {
                            Button {
                                openCreateJasnaTask(source: .node, paths: [entry.path])
                            } label: {
                                Image(systemName: "film.stack")
                                    .font(.body)
                                    .foregroundColor(isTaskLocked ? .secondary : .orange)
                                    .opacity(isTaskLocked ? 0.35 : 1)
                            }
                            .accessibilityLabel(isTaskLocked ? "已有活跃 Jasna 任务" : "创建 Jasna 任务")
                            .buttonStyle(.borderless)
                            .disabled(isTaskLocked)
                        }
                        Button {
                            Task { await downloadAndShare(entry) }
                        } label: {
                            Image(systemName: "arrow.down.circle")
                                .font(.body)
                                .foregroundColor(.accentColor)
                        }
                        .accessibilityLabel("下载")
                        .buttonStyle(.borderless)
                        .disabled(downloadingPath != nil)
                    }
                }
            }
        }
        .contentShape(Rectangle())
    }

    @ViewBuilder
    private func fileContextMenu(_ entry: FileEntry) -> some View {
        if !entry.isDir && entry.isVideo {
            Button {
                openCreateJasnaTask(source: .node, paths: [entry.path])
            } label: {
                Label("创建 Jasna 任务", systemImage: "film.stack")
            }
            Divider()
        }
        if entry.isDir {
            Button {
                Task { await downloadAndShare(entry) }
            } label: {
                Label("打包 ZIP 并下载", systemImage: "arrow.down.circle")
            }
            .disabled(downloadingPath != nil)
            Divider()
        } else {
            if entry.isEditableText {
                Button {
                    editingFilePath = entry.path
                    showEditor = true
                } label: {
                    Label("在线文本编辑", systemImage: "pencil")
                }
            }
            Button {
                Task { await downloadAndShare(entry) }
            } label: {
                Label("下载并分享", systemImage: "square.and.arrow.up")
            }
            .disabled(downloadingPath != nil)
            if entry.isArchive {
                Button {
                    Task { await extractEntry(entry) }
                } label: {
                    Label("解压到此目录", systemImage: "archivebox")
                }
            }
            Divider()
        }

        Group {
            if !embedded && rcloneConfigured {
                Button {
                    openTransferToRcloneDraft(
                        entries: [entry],
                        op: "copy"
                    )
                } label: {
                    Label("复制到 rclone 云盘...", systemImage: "icloud.and.arrow.up")
                }
                Button {
                    openTransferToRcloneDraft(
                        entries: [entry],
                        op: "move"
                    )
                } label: {
                    Label("移动到 rclone 云盘...", systemImage: "arrow.up.right.square")
                }
                Divider()
            }
            Button {
                directoryTransferDraft = DirectoryTransferDraft(
                    mode: "move",
                    paths: [entry.path],
                    initialDir: currentPath
                )
            } label: {
                Label("移动到...", systemImage: "folder")
            }
            Button {
                directoryTransferDraft = DirectoryTransferDraft(
                    mode: "copy",
                    paths: [entry.path],
                    initialDir: currentPath
                )
            } label: {
                Label("复制到...", systemImage: "plus.square.on.square")
            }
            Button {
                batchTargetPaths = [entry.path]
                batchDestInput = (currentPath as NSString).appendingPathComponent("\(entry.name).zip")
                batchMoveMode = "compress"
            } label: {
                Label("压缩为 ZIP", systemImage: "doc.zipper")
            }
        }

        Group {
            Button {
                renameTarget = entry
                renameText = entry.name
            } label: {
                Label("重命名", systemImage: "pencil.line")
            }
            Button {
                chmodTarget = entry
                chmodText = "755"
            } label: {
                Label("修改权限 (chmod)", systemImage: "lock.shield")
            }
            Button {
                Task { await inspectStat(entry) }
            } label: {
                Label("属性详情", systemImage: "info.circle")
            }
            Button {
                UIPasteboard.general.string = entry.path
                store.showToast(.info, title: "已复制路径")
            } label: {
                Label("复制路径", systemImage: "doc.on.doc")
            }
            if let onSendToTerminal {
                Button {
                    let escaped = entry.path.replacingOccurrences(of: "'", with: "'\\''")
                    onSendToTerminal(entry.isDir ? "cd '\(escaped)'\n" : "'\(escaped)' ")
                } label: {
                    Label(entry.isDir ? "在终端中 cd 到此目录" : "发送路径到终端", systemImage: "terminal")
                }
            }
        }

        Divider()

        Button(role: .destructive) {
            confirmDeletePaths = [entry.path]
            showDeleteConfirm = true
        } label: {
            Label("删除", systemImage: "trash")
        }
    }

    private func copySelectedPaths() {
        var ordered = filteredEntries.filter { selection.contains($0.path) }.map(\.path)
        var seen = Set(ordered)
        for entry in entries where selection.contains(entry.path) && seen.insert(entry.path).inserted {
            ordered.append(entry.path)
        }
        for path in selection.sorted() where seen.insert(path).inserted {
            ordered.append(path)
        }
        guard !ordered.isEmpty else { return }
        UIPasteboard.general.string = ordered.joined(separator: "\n")
        if ordered.count == 1 {
            store.showToast(.success, title: "已复制路径", detail: ordered[0])
        } else {
            store.showToast(.success, title: "已复制 \(ordered.count) 条路径", detail: "\(ordered[0]) 等 \(ordered.count) 项")
        }
    }

    private var selectedVideoPaths: [String] {
        var ordered: [String] = []
        var seen = Set<String>()
        for entry in filteredEntries where !entry.isDir && entry.isVideo && selection.contains(entry.path) {
            if seen.insert(entry.path).inserted {
                ordered.append(entry.path)
            }
        }
        for entry in entries where !entry.isDir && entry.isVideo && selection.contains(entry.path) {
            if seen.insert(entry.path).inserted {
                ordered.append(entry.path)
            }
        }
        return ordered
    }

    private func openCreateJasnaTask(source: JasnaPrefillFilesInput.Source, paths: [String]) {
        var cleaned: [String] = []
        var seen = Set<String>()
        for raw in paths {
            let p = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            if !p.isEmpty && seen.insert(p).inserted {
                cleaned.append(p)
            }
        }
        guard !cleaned.isEmpty, !selectedSession.isEmpty else { return }
        if cleaned.count > 50 {
            store.showToast(.warning, title: "单批最多支持 50 个视频，已自动选取前 50 个")
            cleaned = Array(cleaned.prefix(50))
        }
        let targetSess = selectedSession
        let pickedPaths = cleaned
        Task {
            if jasnaCfgMeta == nil {
                jasnaCfgMeta = try? await store.api.getJasnaConfig()
            }
            if store.taskPool == nil {
                await store.refreshTaskPool()
            }
            await MainActor.run {
                jasnaPrefillTarget = JasnaPrefillFilesInput(
                    source: source,
                    session: targetSess,
                    paths: pickedPaths
                )
            }
        }
    }

    private var batchActionToolbar: some View {
        let videoPaths = selectedVideoPaths
        return HStack(spacing: 12) {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 14) {
                    if !videoPaths.isEmpty {
                        Button("创建任务 (\(videoPaths.count))") {
                            openCreateJasnaTask(source: .node, paths: videoPaths)
                        }
                        .foregroundColor(.orange)
                        .fontWeight(.semibold)
                    }
                    Button("复制路径") {
                        copySelectedPaths()
                    }
                    if !embedded && rcloneConfigured {
                        Button("传云盘") {
                            let picked = entries.filter { selection.contains($0.path) }
                            openTransferToRcloneDraft(entries: picked, op: "copy")
                        }
                    }
                    Button("移动") {
                        directoryTransferDraft = DirectoryTransferDraft(
                            mode: "move",
                            paths: Array(selection),
                            initialDir: currentPath
                        )
                    }
                    Button("复制") {
                        directoryTransferDraft = DirectoryTransferDraft(
                            mode: "copy",
                            paths: Array(selection),
                            initialDir: currentPath
                        )
                    }
                    Button("压缩") {
                        batchTargetPaths = Array(selection)
                        batchDestInput = (currentPath as NSString).appendingPathComponent("archive.zip")
                        batchMoveMode = "compress"
                    }
                }
            }
            Button("删除 (\(selection.count))", role: .destructive) {
                confirmDeletePaths = Array(selection)
                showDeleteConfirm = true
            }
            .fixedSize(horizontal: true, vertical: false)
        }
        .font(.subheadline.weight(.medium))
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
        .background(.ultraThinMaterial)
    }

    private var batchTitle: String {
        switch batchMoveMode {
        case "move": return "移动到目标目录"
        case "copy": return "复制到目标目录"
        case "compress": return "压缩输出文件路径"
        default: return ""
        }
    }

    private var emptyFilesLaunchView: some View {
        RefreshableEmptyScrollView(onRefresh: { await store.refreshAll() }) {
            VStack(spacing: 14) {
                IconBadgeTile(icon: "folder.fill", color: .accentColor, size: 52, cornerRadius: 14)

                Text("当前未加载节点文件")
                    .font(.headline)

                Text("选择目标算力节点后手动打开文件工作台，进入页面不会自动连接设备。")
                    .font(.subheadline)
                    .foregroundColor(.secondary)
                    .multilineTextAlignment(.center)

                NodePickerMenu(
                    sessions: activeSessions,
                    allSessions: store.sessions,
                    selection: $pickerSession,
                    capability: .all,
                    emptyPlaceholder: "请选择算力节点",
                    fullWidth: true
                ) { newKey in
                    pickerSession = newKey
                }

                ActionPillButton(
                    title: "打开文件管理",
                    icon: "folder",
                    tint: .accentColor,
                    variant: .primary,
                    size: .regular,
                    fullWidth: true
                ) {
                    openSession(pickerSession)
                }
                .disabled(pickerSession.isEmpty)
            }
            .padding(20)
            .appCard(padding: 0)
            .padding(.horizontal, 16)
            .padding(.vertical, 24)
        }
        .background(AppTheme.canvasBackground)
    }

    private func openSession(_ key: String) {
        guard let matched = activeSessions.first(where: { $0.apiKey == key }) else { return }
        let activeSource = embedded ? .local : (initializedSource ? source : initialSource)
        let trimmedDefault = defaultPath?.trimmingCharacters(in: .whitespacesAndNewlines)
        pickerSession = key
        selectedSession = key
        selection.removeAll()
        editMode = .inactive
        let startPath = (trimmedDefault?.isEmpty == false) ? trimmedDefault! : matched.effectiveWorkDir
        currentPath = startPath
        batchDestInput = startPath
        if activeSource == .local {
            Task { await loadDir(startPath) }
        } else {
            entries = []
            rcloneRefreshToken += 1
        }
    }

    private func consumePendingFileManagerOpen() {
        guard !embedded, initialSession == nil else { return }
        guard let req = store.pendingFileManagerOpen else { return }
        store.pendingFileManagerOpen = nil
        initializedSource = true
        source = req.source
        if let matched = activeSessions.first(where: { $0.apiKey == req.session }) {
            let sessionChanged = (selectedSession != req.session)
            pickerSession = req.session
            selectedSession = req.session
            let startPath = matched.effectiveWorkDir
            if sessionChanged {
                currentPath = startPath
                batchDestInput = startPath
            }
            if req.source == .local {
                Task { await loadDir(currentPath) }
            } else {
                entries = []
                rcloneRefreshToken += 1
            }
        }
    }

    private func syncSession() {
        if pickerSession.isEmpty || !activeSessions.contains(where: { $0.apiKey == pickerSession }) {
            pickerSession = activeSessions.first?.apiKey ?? ""
        }
        let activeSource = embedded ? .local : (initializedSource ? source : initialSource)
        let trimmedDefault = defaultPath?.trimmingCharacters(in: .whitespacesAndNewlines)
        if let initS = initialSession, let matched = activeSessions.first(where: { $0.apiKey == initS }) {
            pickerSession = initS
            if selectedSession != initS {
                selectedSession = initS
                let startPath = (trimmedDefault?.isEmpty == false) ? trimmedDefault! : matched.effectiveWorkDir
                currentPath = startPath
                batchDestInput = startPath
                if activeSource == .local {
                    Task { await loadDir(startPath) }
                } else {
                    entries = []
                }
            }
            return
        }
        if !selectedSession.isEmpty, !activeSessions.contains(where: { $0.apiKey == selectedSession }) {
            selectedSession = ""
            entries = []
            rcloneConfigured = false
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

    private func loadDir(_ path: String, direction: FileNavDirection = .neutral, allowFileFallback: Bool = true) async {
        guard !selectedSession.isEmpty else { return }
        loadGeneration += 1
        let gen = loadGeneration
        let prevPath = currentPath
        let prevEntries = entries
        let isDifferentDir = (path != currentPath) || entries.isEmpty

        if isDifferentDir {
            currentPath = path
            selection.removeAll()
            isTransitionLoading = true
            loading = true
            animateDirectoryTransition(direction)
        } else {
            withAnimation(.easeInOut(duration: 0.16)) {
                loading = true
            }
        }

        defer {
            if gen == loadGeneration {
                withAnimation(.easeOut(duration: 0.18)) {
                    loading = false
                    isTransitionLoading = false
                }
            }
        }

        do {
            let res = try await store.api.listFiles(session: selectedSession, path: path, detail: true)
            guard gen == loadGeneration else { return }
            let sorted = Self.sortedEntries(res.entries)
            withAnimation(.easeOut(duration: 0.20)) {
                currentPath = res.path
                entries = sorted
                isTransitionLoading = false
            }
        } catch {
            guard gen == loadGeneration else { return }
            if !error.isRequestCancellation {
                let detail = error.localizedDescription
                let low = detail.lowercased()
                if allowFileFallback,
                   path != "/",
                   low.contains("not a directory") || detail.contains("不是目录") || low.contains("enotdir") {
                    let parent = (path as NSString).deletingLastPathComponent
                    let fallback = parent.isEmpty ? "/" : parent
                    store.showToast(.info, title: "目标为挂载文件，已定位至上级目录", detail: "\(path) → \(fallback)")
                    await loadDir(fallback, direction: .backward, allowFileFallback: false)
                    return
                }
                if isDifferentDir {
                    withAnimation(.easeOut(duration: 0.18)) {
                        currentPath = prevPath
                        entries = prevEntries
                        isTransitionLoading = false
                    }
                }
                store.showToast(.error, title: "读取目录失败", detail: detail)
            }
        }
    }

    private func uploadURLs(_ urls: [URL]) async {
        uploading = true
        uploadProgress = 0
        defer { uploading = false }
        do {
            let uploaded = try await store.api.uploadFiles(session: selectedSession, dir: currentPath, fileURLs: urls) { pct, _, _ in
                uploadProgress = pct
            }
            store.showToast(.success, title: "已上传 \(uploaded.count) 个文件")
            await loadDir(currentPath)
        } catch {
            store.showToast(.error, title: "上传失败", detail: error.localizedDescription)
        }
    }

    private func uploadPhotoItems(_ items: [PhotosPickerItem]) async {
        uploading = true
        uploadProgress = 0
        defer {
            uploading = false
            selectedPhotoItems = []
        }
        var tempURLs: [URL] = []
        defer {
            for u in tempURLs { try? FileManager.default.removeItem(at: u) }
        }
        do {
            for (idx, item) in items.enumerated() {
                if let data = try await item.loadTransferable(type: Data.self) {
                    let isVideo = item.supportedContentTypes.contains { $0.conforms(to: .movie) }
                    let ext = isVideo ? "mp4" : "jpg"
                    let url = FileManager.default.temporaryDirectory.appendingPathComponent("upload_\(idx)_\(UUID().uuidString.prefix(6)).\(ext)")
                    try data.write(to: url)
                    tempURLs.append(url)
                }
            }
            guard !tempURLs.isEmpty else { return }
            let uploaded = try await store.api.uploadFiles(session: selectedSession, dir: currentPath, fileURLs: tempURLs) { pct, _, _ in
                uploadProgress = pct
            }
            store.showToast(.success, title: "已上传 \(uploaded.count) 个媒体文件")
            await loadDir(currentPath)
        } catch {
            store.showToast(.error, title: "上传失败", detail: error.localizedDescription)
        }
    }

    private func createFolder() async {
        let trimmed = newFolderName.trimmingCharacters(in: .whitespacesAndNewlines)
        newFolderName = ""
        guard !trimmed.isEmpty else { return }
        let target = (currentPath as NSString).appendingPathComponent(trimmed)
        withAnimation(.easeInOut(duration: 0.16)) {
            busyOperationLabel = "正在创建文件夹 \(trimmed)..."
        }
        defer {
            withAnimation(.easeInOut(duration: 0.16)) {
                busyOperationLabel = nil
            }
        }
        do {
            try await store.api.makeDir(session: selectedSession, path: target)
            await loadDir(currentPath)
        } catch {
            store.showToast(.error, title: "创建失败", detail: error.localizedDescription)
        }
    }

    private func createEmptyFile() async {
        let trimmed = newFileName.trimmingCharacters(in: .whitespacesAndNewlines)
        newFileName = ""
        guard !trimmed.isEmpty else { return }
        let target = (currentPath as NSString).appendingPathComponent(trimmed)
        withAnimation(.easeInOut(duration: 0.16)) {
            busyOperationLabel = "正在创建文件 \(trimmed)..."
        }
        defer {
            withAnimation(.easeInOut(duration: 0.16)) {
                busyOperationLabel = nil
            }
        }
        do {
            try await store.api.writeFile(session: selectedSession, path: target, content: "")
            await loadDir(currentPath)
            editingFilePath = target
            showEditor = true
        } catch {
            store.showToast(.error, title: "新建文件失败", detail: error.localizedDescription)
        }
    }

    private func performRename() async {
        guard let target = renameTarget else { return }
        let newName = renameText.trimmingCharacters(in: .whitespacesAndNewlines)
        renameTarget = nil
        guard !newName.isEmpty else { return }
        withAnimation(.easeInOut(duration: 0.16)) {
            busyOperationLabel = "正在重命名为 \(newName)..."
        }
        defer {
            withAnimation(.easeInOut(duration: 0.16)) {
                busyOperationLabel = nil
            }
        }
        do {
            try await store.api.moveFiles(session: selectedSession, sources: [target.path], newName: newName)
            await loadDir(currentPath)
        } catch {
            store.showToast(.error, title: "重命名失败", detail: error.localizedDescription)
        }
    }

    private func performChmod() async {
        guard let target = chmodTarget else { return }
        chmodTarget = nil
        withAnimation(.easeInOut(duration: 0.16)) {
            busyOperationLabel = "正在修改权限..."
        }
        defer {
            withAnimation(.easeInOut(duration: 0.16)) {
                busyOperationLabel = nil
            }
        }
        do {
            try await store.api.chmodFile(session: selectedSession, path: target.path, mode: chmodText)
            store.showToast(.success, title: "权限已更新")
        } catch {
            store.showToast(.error, title: "修改权限失败", detail: error.localizedDescription)
        }
    }

    private func inspectStat(_ entry: FileEntry) async {
        withAnimation(.easeInOut(duration: 0.16)) {
            busyOperationLabel = "正在读取属性..."
        }
        defer {
            withAnimation(.easeInOut(duration: 0.16)) {
                busyOperationLabel = nil
            }
        }
        do {
            statResult = try await store.api.statFile(session: selectedSession, path: entry.path)
        } catch {
            store.showToast(.error, title: "获取属性失败", detail: error.localizedDescription)
        }
    }

    private func extractEntry(_ entry: FileEntry) async {
        withAnimation(.easeInOut(duration: 0.16)) {
            busyOperationLabel = "正在解压 \(entry.name)..."
        }
        defer {
            withAnimation(.easeInOut(duration: 0.16)) {
                busyOperationLabel = nil
            }
        }
        do {
            let dest = try await store.api.extractArchive(session: selectedSession, path: entry.path, destDir: currentPath)
            store.showToast(.success, title: "解压完成", detail: dest)
            await loadDir(currentPath)
        } catch {
            store.showToast(.error, title: "解压失败", detail: error.localizedDescription)
        }
    }

    private func downloadAndShare(_ entry: FileEntry) async {
        guard downloadingPath == nil else { return }
        downloadingPath = entry.path
        defer { downloadingPath = nil }
        let targetName = entry.isDir ? "\(entry.name).zip" : entry.name
        do {
            store.showToast(
                .info,
                title: entry.isDir ? "正在打包并下载 \(targetName)..." : "正在下载 \(entry.name)..."
            )
            let localURL = try await store.api.downloadRemoteFile(
                session: selectedSession,
                remotePath: entry.path,
                filename: targetName,
                archiveZip: entry.isDir
            )
            shareItem = ShareSheetItem(url: localURL)
        } catch {
            store.showToast(.error, title: "下载失败", detail: error.localizedDescription)
        }
    }

    private func performBatchTransfer() async {
        guard let mode = batchMoveMode else { return }
        let paths = batchTargetPaths.isEmpty ? Array(selection) : batchTargetPaths
        let dest = batchDestInput.trimmingCharacters(in: .whitespacesAndNewlines)
        batchMoveMode = nil
        batchTargetPaths = []
        guard !paths.isEmpty, !dest.isEmpty else { return }

        let label: String
        switch mode {
        case "move": label = "正在移动 (\(paths.count) 项)..."
        case "copy": label = "正在复制 (\(paths.count) 项)..."
        case "compress": label = "正在压缩打包..."
        default: label = "正在处理..."
        }
        withAnimation(.easeInOut(duration: 0.16)) {
            busyOperationLabel = label
        }
        defer {
            withAnimation(.easeInOut(duration: 0.16)) {
                busyOperationLabel = nil
            }
        }

        do {
            switch mode {
            case "move":
                try await store.api.moveFiles(session: selectedSession, sources: paths, destDir: dest)
            case "copy":
                try await store.api.copyFiles(session: selectedSession, sources: paths, destDir: dest)
            case "compress":
                _ = try await store.api.compressFiles(session: selectedSession, paths: paths, outputPath: dest)
            default:
                break
            }
            if editMode == .active {
                selection.removeAll()
                editMode = .inactive
            }
            store.showToast(.success, title: "操作完成")
            await loadDir(currentPath)
        } catch {
            store.showToast(.error, title: "批量操作失败", detail: error.localizedDescription)
        }
    }

    private func performDirectoryTransfer(
        mode: String,
        paths: [String],
        dest: String,
        overwrite: Bool
    ) async {
        let cleanDest = RemoteDirectoryPickerSheet.normalizePath(dest)
        guard !paths.isEmpty, !cleanDest.isEmpty else { return }

        let label = mode == "move"
            ? "正在移动 (\(paths.count) 项)..."
            : "正在复制 (\(paths.count) 项)..."
        withAnimation(.easeInOut(duration: 0.16)) {
            busyOperationLabel = label
        }
        defer {
            withAnimation(.easeInOut(duration: 0.16)) {
                busyOperationLabel = nil
            }
        }

        do {
            if mode == "move" {
                try await store.api.moveFiles(
                    session: selectedSession,
                    sources: paths,
                    destDir: cleanDest,
                    overwrite: overwrite
                )
            } else {
                try await store.api.copyFiles(
                    session: selectedSession,
                    sources: paths,
                    destDir: cleanDest,
                    overwrite: overwrite
                )
            }
            if editMode == .active {
                selection.removeAll()
                editMode = .inactive
            }
            store.showToast(.success, title: mode == "move" ? "移动完成" : "复制完成", detail: cleanDest)
            await loadDir(currentPath)
        } catch {
            store.showToast(.error, title: "操作失败", detail: error.localizedDescription)
        }
    }

    private func deletePaths(_ paths: [String]) async {
        guard !paths.isEmpty else { return }
        withAnimation(.easeInOut(duration: 0.16)) {
            busyOperationLabel = "正在删除 (\(paths.count) 项)..."
        }
        defer {
            withAnimation(.easeInOut(duration: 0.16)) {
                busyOperationLabel = nil
            }
        }
        do {
            try await store.api.batchDeleteFiles(session: selectedSession, paths: paths)
            selection.removeAll()
            editMode = .inactive
            store.showToast(.success, title: "已删除")
            await loadDir(currentPath)
        } catch {
            store.showToast(.error, title: "删除失败", detail: error.localizedDescription)
        }
    }

    private var activeTransferCount: Int {
        transfers.filter { $0.isActive }.count
    }

    private var transferPollingKey: String {
        "\(selectedSession)#\(activeTransferCount)"
    }

    private var transferStatusBanner: some View {
        let activeJobs = transfers.filter { $0.isActive }
        return Button {
            showTransferQueueSheet = true
        } label: {
            HStack(spacing: 8) {
                if let first = activeJobs.first {
                    ProgressView()
                        .controlSize(.mini)
                    Text("\(first.directionLabel) · \(first.currentItem ?? first.destDir) (\(Int(first.progress.rounded()))%)")
                        .font(.caption.monospaced())
                        .lineLimit(1)
                    Spacer()
                    if activeJobs.count > 1 {
                        Text("共 \(activeJobs.count) 项运行中")
                            .font(.caption2)
                            .foregroundStyle(.secondary)
                    }
                } else {
                    Image(systemName: "arrow.left.arrow.right.circle")
                        .font(.caption)
                        .foregroundColor(.accentColor)
                    Text("双向传输队列（共 \(transfers.count) 条记录）")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    Spacer()
                }
                Image(systemName: "chevron.right")
                    .font(.caption2)
                    .foregroundStyle(.tertiary)
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 7)
            .background(activeJobs.isEmpty ? Color.secondary.opacity(0.08) : Color.accentColor.opacity(0.1))
        }
        .buttonStyle(.plain)
    }

    private func openTransferToRcloneDraft(entries picked: [FileEntry], op: String) {
        guard !picked.isEmpty else { return }
        let targetRclone = !rcloneCurrentPath.isEmpty
            ? rcloneCurrentPath
            : (!rcloneDefaultPath.isEmpty ? rcloneDefaultPath : (rcloneRemotes.first ?? "gdrive:"))
        var presets: [String] = []
        for p in ([rcloneCurrentPath, rcloneDefaultPath] + rcloneRemotes) where !p.isEmpty && !presets.contains(p) {
            presets.append(p)
        }
        if presets.isEmpty {
            presets.append("gdrive:")
        }
        pendingTransferDraft = PendingRcloneTransferDraft(
            direction: "local_to_rclone",
            op: op,
            sourceDir: currentPath,
            destDir: targetRclone,
            items: picked.map { RcloneTransferSourceInput(path: $0.path, isDir: $0.isDir, name: $0.name) },
            presets: presets
        )
    }

    private func openTransferToLocalDraft(sources: [RcloneTransferSourceInput], op: String, sourceDir: String) {
        guard !sources.isEmpty else { return }
        var presets: [String] = []
        let workDir = selectedSessionObj?.effectiveWorkDir ?? ""
        let dlDir = selectedSessionObj?.downloadDir ?? ""
        for p in [currentPath, workDir, dlDir, "/content"] where !p.isEmpty && !presets.contains(p) {
            presets.append(p)
        }
        pendingTransferDraft = PendingRcloneTransferDraft(
            direction: "rclone_to_local",
            op: op,
            sourceDir: sourceDir,
            destDir: currentPath,
            items: sources,
            presets: presets
        )
    }

    private func submitTransferDraft(
        draft: PendingRcloneTransferDraft,
        op: String,
        overwrite: Bool,
        destDir: String
    ) async -> Bool {
        do {
            let job = try await store.api.jasnaSubmitRcloneTransfer(
                session: selectedSession,
                direction: draft.direction,
                op: op,
                overwrite: overwrite,
                sourceDir: draft.sourceDir,
                destDir: destDir,
                sources: draft.items
            )
            prevTransferStages[job.id] = job.stage
            transfers.removeAll { $0.id == job.id }
            transfers.insert(job, at: 0)
            if editMode == .active {
                selection.removeAll()
                editMode = .inactive
            }
            store.showToast(.success, title: "已提交后台传输 (\(job.total) 项)", detail: destDir)
            return true
        } catch {
            store.showToast(.error, title: "提交传输失败", detail: error.localizedDescription)
            return false
        }
    }

    private func retryTransferJob(_ job: RcloneTransferJob) async {
        let failed = job.items.filter { $0.stage != "succeeded" }
        let sources = (failed.isEmpty ? job.items : failed).map {
            RcloneTransferSourceInput(path: $0.sourcePath, isDir: $0.isDir, name: $0.name)
        }
        do {
            let newJob = try await store.api.jasnaSubmitRcloneTransfer(
                session: selectedSession,
                direction: job.direction,
                op: job.op,
                overwrite: job.overwrite,
                sourceDir: job.sourceDir ?? "",
                destDir: job.destDir,
                sources: sources
            )
            prevTransferStages[newJob.id] = newJob.stage
            transfers.insert(newJob, at: 0)
            store.showToast(.success, title: "已重新提交传输任务")
        } catch {
            store.showToast(.error, title: "重试失败", detail: error.localizedDescription)
        }
    }

    private func refreshTransfers(silent: Bool) async {
        guard !selectedSession.isEmpty else { return }
        do {
            let list = try await store.api.jasnaRcloneTransfers(session: selectedSession)
            var needLocalRefresh = false
            var needRcloneRefresh = false
            var nextStages: [String: String] = [:]
            for job in list {
                nextStages[job.id] = job.stage
                if let prev = prevTransferStages[job.id],
                   (prev == "queued" || prev == "running"),
                   !job.isActive {
                    if job.stage == "succeeded" || job.stage == "partial" {
                        if job.direction == "local_to_rclone" {
                            needRcloneRefresh = true
                            if job.op == "move" { needLocalRefresh = true }
                        } else if job.direction == "rclone_to_local" {
                            needLocalRefresh = true
                            if job.op == "move" { needRcloneRefresh = true }
                        } else {
                            needRcloneRefresh = true
                        }
                    }
                    if job.stage == "succeeded" {
                        store.showToast(.success, title: "传输完成 (\(job.completed)/\(job.total))", detail: job.destDir)
                    } else if job.stage == "failed" {
                        store.showToast(.error, title: "传输失败", detail: job.error ?? job.destDir)
                    }
                }
            }
            prevTransferStages = nextStages
            transfers = list
            if needLocalRefresh {
                await loadDir(currentPath)
            }
            if needRcloneRefresh {
                rcloneRefreshToken += 1
            }
        } catch {
            if !silent {
                store.showToast(.error, title: "刷新传输队列失败", detail: error.localizedDescription)
            }
        }
    }
}

enum FileNavDirection {
    case forward
    case backward
    case neutral
}

struct FileFlatRowButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .background(
                Color(UIColor.systemFill).opacity(configuration.isPressed ? 0.45 : 0.0)
            )
            .animation(
                configuration.isPressed ? nil : .easeOut(duration: 0.18),
                value: configuration.isPressed
            )
    }
}

struct FileLoadingProgressStrip: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var travel = false
    @State private var pulse = false

    var body: some View {
        Group {
            if reduceMotion {
                Rectangle()
                    .fill(Color.accentColor.opacity(pulse ? 0.55 : 0.18))
                    .onAppear {
                        withAnimation(.easeInOut(duration: 0.85).repeatForever(autoreverses: true)) {
                            pulse = true
                        }
                    }
                    .onDisappear { pulse = false }
            } else {
                GeometryReader { geo in
                    let barWidth = max(56, geo.size.width * 0.36)
                    ZStack(alignment: .leading) {
                        Color.accentColor.opacity(0.12)
                        Capsule()
                            .fill(
                                LinearGradient(
                                    colors: [
                                        Color.accentColor.opacity(0.0),
                                        Color.accentColor,
                                        Color.accentColor.opacity(0.0),
                                    ],
                                    startPoint: .leading,
                                    endPoint: .trailing
                                )
                            )
                            .frame(width: barWidth, height: 2)
                            .offset(x: travel ? geo.size.width : -barWidth)
                            .animation(.linear(duration: 0.9).repeatForever(autoreverses: false), value: travel)
                    }
                    .clipped()
                }
                .onAppear { travel = true }
                .onDisappear { travel = false }
            }
        }
        .frame(height: 2)
    }
}

struct FileSkeletonRow: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let index: Int
    @State private var shimmer = false

    private static let titleWidths: [CGFloat] = [148, 186, 128, 168, 138, 174]
    private static let subtitleWidths: [CGFloat] = [92, 114, 84, 108, 96, 120]

    private var titleWidth: CGFloat {
        Self.titleWidths[abs(index) % Self.titleWidths.count]
    }

    private var subtitleWidth: CGFloat {
        Self.subtitleWidths[abs(index) % Self.subtitleWidths.count]
    }

    private var pulseOpacity: Double {
        if reduceMotion { return 0.62 }
        return shimmer ? 0.90 : 0.42
    }

    var body: some View {
        HStack(spacing: 10) {
            RoundedRectangle(cornerRadius: 5, style: .continuous)
                .fill(Color(UIColor.tertiarySystemFill))
                .frame(width: 24, height: 22)

            VStack(alignment: .leading, spacing: 5) {
                RoundedRectangle(cornerRadius: 4, style: .continuous)
                    .fill(Color(UIColor.tertiarySystemFill))
                    .frame(width: titleWidth, height: 13)

                RoundedRectangle(cornerRadius: 3, style: .continuous)
                    .fill(Color(UIColor.quaternarySystemFill))
                    .frame(width: subtitleWidth, height: 10)
            }

            Spacer(minLength: 8)

            RoundedRectangle(cornerRadius: 3, style: .continuous)
                .fill(Color(UIColor.quaternarySystemFill))
                .frame(width: 10, height: 12)
        }
        .padding(.vertical, 4)
        .opacity(pulseOpacity)
        .onAppear {
            guard !reduceMotion else { return }
            withAnimation(.easeInOut(duration: 0.85).repeatForever(autoreverses: true)) {
                shimmer = true
            }
        }
        .onDisappear {
            shimmer = false
        }
    }
}

private struct DirectoryTransferDraft: Identifiable {
    let id = UUID()
    let mode: String // "move" | "copy"
    let paths: [String]
    let initialDir: String
}

private struct RemoteDirectoryPickerSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    let session: String
    let mode: String
    let sourcePaths: [String]
    let initialDir: String
    let workDir: String
    let onConfirm: (String, Bool) async -> Void

    @State private var browseDir: String
    @State private var pathInput: String
    @State private var dirs: [FileEntry] = []
    @State private var loading = false
    @State private var isTransitionLoading = false
    @State private var contentSlideOffset: CGFloat = 0
    @State private var contentOpacity: Double = 1.0
    @State private var pendingNavDirection: FileNavDirection = .neutral
    @State private var loadedDirPath = ""
    @State private var errorMessage: String?
    @State private var loadSeq = 0
    @State private var overwrite = false
    @State private var submitting = false

    @State private var showMkdirAlert = false
    @State private var newFolderName = ""
    @State private var mkdirBusy = false

    init(
        session: String,
        mode: String,
        sourcePaths: [String],
        initialDir: String,
        workDir: String,
        onConfirm: @escaping (String, Bool) async -> Void
    ) {
        self.session = session
        self.mode = mode
        self.sourcePaths = sourcePaths
        self.initialDir = initialDir
        self.workDir = workDir
        self.onConfirm = onConfirm
        let start = Self.normalizePath(initialDir)
        _browseDir = State(initialValue: start)
        _pathInput = State(initialValue: start)
    }

    static func normalizePath(_ raw: String) -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty || trimmed == "/" { return "/" }
        var collapsed = trimmed
        while collapsed.contains("//") {
            collapsed = collapsed.replacingOccurrences(of: "//", with: "/")
        }
        while collapsed.count > 1 && collapsed.hasSuffix("/") {
            collapsed.removeLast()
        }
        return collapsed.isEmpty ? "/" : collapsed
    }

    private static func parentDir(of path: String) -> String {
        let norm = normalizePath(path)
        if norm == "/" { return "/" }
        let parent = (norm as NSString).deletingLastPathComponent
        return parent.isEmpty ? "/" : parent
    }

    static func isInvalidMoveDest(_ dest: String, sources: [String]) -> Bool {
        let cleanDest = normalizePath(dest)
        return sources.contains { rawSrc in
            let src = normalizePath(rawSrc)
            if src == "/" { return true }
            return cleanDest == src || cleanDest.hasPrefix(src + "/")
        }
    }

    private var isMove: Bool {
        mode == "move"
    }

    private var quickPresets: [(label: String, path: String)] {
        var result: [(label: String, path: String)] = []
        var seen = Set<String>()
        let candidates: [(String, String)] = [
            ("当前目录", Self.normalizePath(initialDir)),
            ("上级目录", Self.parentDir(of: initialDir)),
            ("工作目录", Self.normalizePath(workDir)),
            ("/content", "/content"),
            ("根目录 /", "/")
        ]
        for (label, path) in candidates where !path.isEmpty && seen.insert(path).inserted {
            result.append((label: label, path: path))
        }
        return result
    }

    private var breadcrumbs: [(label: String, path: String)] {
        if browseDir == "/" { return [] }
        let parts = browseDir.split(separator: "/").map(String.init)
        var acc = ""
        return parts.map { part in
            acc += "/" + part
            return (part, acc)
        }
    }

    private var resolvedDest: String {
        Self.normalizePath(pathInput)
    }

    private var isDestInvalidForMove: Bool {
        guard isMove else { return false }
        let trimmed = pathInput.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty { return true }
        return Self.isInvalidMoveDest(trimmed, sources: sourcePaths)
    }

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                VStack(spacing: 0) {
                    VStack(alignment: .leading, spacing: 10) {
                        HStack(spacing: 8) {
                            Image(systemName: isMove ? "folder.badge.gearshape" : "plus.rectangle.on.folder")
                                .foregroundStyle(Color.accentColor)
                            Text(isMove ? "将移动 \(sourcePaths.count) 项到：" : "将复制 \(sourcePaths.count) 项到：")
                                .font(.subheadline.weight(.medium))
                            Spacer(minLength: 4)
                            if loading {
                                ProgressView()
                                    .controlSize(.mini)
                                    .transition(.opacity)
                            }
                            Text(resolvedDest)
                                .font(.caption.monospaced())
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                                .truncationMode(.middle)
                        }

                    HStack(spacing: 8) {
                        TextField("输入目标目录路径", text: $pathInput)
                            .font(.callout.monospaced())
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled(true)
                            .submitLabel(.go)
                            .onSubmit {
                                jumpToInput()
                            }
                            .padding(.horizontal, 10)
                            .padding(.vertical, 8)
                            .background(Color(UIColor.secondarySystemGroupedBackground))
                            .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))

                        Button("定位") {
                            jumpToInput()
                        }
                        .font(.subheadline.weight(.medium))
                        .padding(.horizontal, 12)
                        .padding(.vertical, 8)
                        .background(Color(UIColor.tertiarySystemFill))
                        .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                    }

                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 8) {
                            ForEach(quickPresets, id: \.path) { preset in
                                let active = Self.normalizePath(preset.path) == resolvedDest
                                Button {
                                    navigate(to: preset.path, direction: .neutral)
                                } label: {
                                    Text(preset.label)
                                        .font(.caption.weight(.medium))
                                        .padding(.horizontal, 10)
                                        .padding(.vertical, 5)
                                        .background(
                                            active
                                            ? Color.accentColor.opacity(0.18)
                                            : Color(UIColor.tertiarySystemFill)
                                        )
                                        .foregroundStyle(active ? Color.accentColor : Color.primary)
                                        .clipShape(Capsule())
                                }
                                .buttonStyle(.plain)
                            }
                        }
                    }

                    HStack(spacing: 6) {
                        if browseDir != "/" {
                            Button {
                                navigate(to: Self.parentDir(of: browseDir), direction: .backward)
                            } label: {
                                Label("上级", systemImage: "arrow.up")
                                    .font(.caption.weight(.medium))
                                    .padding(.horizontal, 8)
                                    .padding(.vertical, 4)
                                    .background(Color(UIColor.tertiarySystemFill))
                                    .clipShape(Capsule())
                            }
                            .buttonStyle(.plain)
                        }

                        ScrollView(.horizontal, showsIndicators: false) {
                            HStack(spacing: 4) {
                                Button {
                                    navigate(to: "/", direction: .backward)
                                } label: {
                                    Text("/")
                                        .font(.caption.monospaced().weight(browseDir == "/" ? .semibold : .regular))
                                        .foregroundStyle(browseDir == "/" ? Color.accentColor : .secondary)
                                        .padding(.horizontal, 6)
                                        .padding(.vertical, 3)
                                }
                                .buttonStyle(.plain)

                                ForEach(Array(breadcrumbs.enumerated()), id: \.element.path) { idx, seg in
                                    Image(systemName: "chevron.right")
                                        .font(.caption2)
                                        .foregroundStyle(.tertiary)
                                    let isLast = idx == breadcrumbs.count - 1
                                    Button {
                                        navigate(to: seg.path, direction: isLast ? .neutral : .backward)
                                    } label: {
                                        Text(seg.label)
                                            .font(.caption.monospaced().weight(isLast ? .semibold : .regular))
                                            .foregroundStyle(isLast ? Color.accentColor : .secondary)
                                            .padding(.horizontal, 6)
                                            .padding(.vertical, 3)
                                    }
                                    .buttonStyle(.plain)
                                }
                            }
                        }
                    }
                    }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 12)
                    .background(Color(UIColor.systemGroupedBackground))

                    Divider()
                    if loading {
                        FileLoadingProgressStrip()
                            .transition(.opacity)
                    }
                }
                .animation(.easeInOut(duration: 0.16), value: loading)

                List {
                    if isTransitionLoading || (loading && dirs.isEmpty) {
                        ForEach(0..<6, id: \.self) { idx in
                            FileSkeletonRow(index: idx)
                                .allowsHitTesting(false)
                                .offset(x: contentSlideOffset)
                                .opacity(contentOpacity)
                        }
                    } else if let errorMessage {
                        VStack(spacing: 10) {
                            Text(errorMessage)
                                .font(.caption)
                                .foregroundStyle(.red)
                                .multilineTextAlignment(.center)
                            HStack(spacing: 12) {
                                Button("重试") {
                                    Task { await loadSubdirs(browseDir, direction: .neutral) }
                                }
                                .buttonStyle(.bordered)
                                if browseDir != "/" {
                                    Button("回到上级") {
                                        navigate(to: Self.parentDir(of: browseDir), direction: .backward)
                                    }
                                    .buttonStyle(.bordered)
                                }
                            }
                        }
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 20)
                        .offset(x: contentSlideOffset)
                        .opacity(contentOpacity)
                    } else if dirs.isEmpty {
                        VStack(spacing: 6) {
                            Image(systemName: "folder")
                                .font(.title2)
                                .foregroundStyle(.tertiary)
                            Text("当前目录下没有子文件夹")
                                .font(.subheadline)
                                .foregroundStyle(.secondary)
                            Text("可直接点击下方按钮选择此目录")
                                .font(.caption)
                                .foregroundStyle(.tertiary)
                        }
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 28)
                        .offset(x: contentSlideOffset)
                        .opacity(contentOpacity)
                    } else {
                        ForEach(dirs) { entry in
                            let blocked = isMove && Self.isInvalidMoveDest(entry.path, sources: sourcePaths)
                            Button {
                                guard !blocked else { return }
                                navigate(to: entry.path, direction: .forward)
                            } label: {
                                HStack(spacing: 10) {
                                    Image(systemName: "folder.fill")
                                        .foregroundStyle(blocked ? Color.secondary : Color.orange)
                                    Text(entry.name)
                                        .font(.body.monospaced())
                                        .foregroundStyle(blocked ? .secondary : .primary)
                                        .lineLimit(1)
                                        .truncationMode(.middle)
                                    Spacer(minLength: 8)
                                    if blocked {
                                        Text("源目录")
                                            .font(.caption2)
                                            .padding(.horizontal, 6)
                                            .padding(.vertical, 2)
                                            .background(Color(UIColor.tertiarySystemFill))
                                            .foregroundStyle(.secondary)
                                            .clipShape(Capsule())
                                    } else {
                                        Image(systemName: "chevron.right")
                                            .font(.caption.weight(.semibold))
                                            .foregroundStyle(.tertiary)
                                    }
                                }
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .disabled(blocked)
                            .offset(x: contentSlideOffset)
                            .opacity(contentOpacity)
                        }
                    }
                }
                .listStyle(.insetGrouped)

                Divider()

                VStack(spacing: 10) {
                    Toggle("覆盖目标目录中的同名文件", isOn: $overwrite)
                        .font(.subheadline)

                    if isDestInvalidForMove {
                        HStack(spacing: 6) {
                            Image(systemName: "exclamationmark.triangle.fill")
                            Text("不能将文件夹移动到其自身或子目录中")
                        }
                        .font(.caption)
                        .foregroundStyle(.red)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    }

                    Button {
                        Task { await confirmSelection() }
                    } label: {
                        HStack(spacing: 8) {
                            if submitting {
                                ProgressView()
                                    .tint(.white)
                            }
                            Text(
                                submitting
                                ? "执行中..."
                                : (isMove ? "移动到此目录" : "复制到此目录")
                            )
                            .fontWeight(.semibold)
                        }
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 11)
                    }
                    .buttonStyle(.borderedProminent)
                    .disabled(
                        submitting
                        || mkdirBusy
                        || pathInput.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                        || isDestInvalidForMove
                    )
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 12)
                .background(Color(UIColor.systemGroupedBackground))
            }
            .navigationTitle(isMove ? "移动到..." : "复制到...")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                        .disabled(submitting)
                }
                ToolbarItem(placement: .primaryAction) {
                    Button {
                        newFolderName = ""
                        showMkdirAlert = true
                    } label: {
                        Image(systemName: "folder.badge.plus")
                    }
                    .disabled(submitting || mkdirBusy)
                }
            }
            .alert("在当前目录新建文件夹", isPresented: $showMkdirAlert) {
                TextField("文件夹名称", text: $newFolderName)
                    .textInputAutocapitalization(.never)
                Button("创建并进入") {
                    Task { await createSubFolder() }
                }
                Button("取消", role: .cancel) {}
            }
            .task(id: browseDir) {
                let dirDirection = pendingNavDirection
                pendingNavDirection = .neutral
                await loadSubdirs(browseDir, direction: dirDirection)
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

    private func navigate(to target: String, direction: FileNavDirection = .neutral) {
        let norm = Self.normalizePath(target)
        triggerNavHaptic()
        pathInput = norm
        if browseDir == norm {
            Task { await loadSubdirs(norm, direction: direction) }
        } else {
            pendingNavDirection = direction
            browseDir = norm
        }
    }

    private func jumpToInput() {
        let norm = Self.normalizePath(pathInput)
        navigate(to: norm, direction: .neutral)
    }

    private func loadSubdirs(_ targetDir: String, direction: FileNavDirection = .neutral) async {
        guard !session.isEmpty else { return }
        let norm = Self.normalizePath(targetDir)
        loadSeq += 1
        let mySeq = loadSeq
        let isDifferentDir = (norm != loadedDirPath) || dirs.isEmpty
        errorMessage = nil

        if isDifferentDir {
            isTransitionLoading = true
            loading = true
            animateDirectoryTransition(direction)
        } else {
            withAnimation(.easeInOut(duration: 0.16)) {
                loading = true
            }
        }

        defer {
            if mySeq == loadSeq {
                withAnimation(.easeOut(duration: 0.18)) {
                    loading = false
                    isTransitionLoading = false
                }
            }
        }

        do {
            let res = try await store.api.listFiles(session: session, path: norm, detail: false)
            guard mySeq == loadSeq else { return }
            let resolved = Self.normalizePath(res.path)
            loadedDirPath = resolved
            let sortedDirs = res.entries
                .filter(\.isDir)
                .sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
            withAnimation(.easeOut(duration: 0.20)) {
                if resolved != browseDir {
                    browseDir = resolved
                }
                dirs = sortedDirs
                isTransitionLoading = false
            }
        } catch is CancellationError {
            return
        } catch {
            guard mySeq == loadSeq, !Task.isCancelled else { return }
            if !error.isRequestCancellation {
                dirs = []
                errorMessage = error.localizedDescription
                withAnimation(.easeOut(duration: 0.18)) {
                    isTransitionLoading = false
                }
            }
        }
    }

    private func createSubFolder() async {
        let name = newFolderName.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty, !mkdirBusy else { return }
        if name.contains("/") {
            store.showToast(.warning, title: "目录名无效", detail: "目录名称不能包含 /")
            return
        }
        mkdirBusy = true
        defer { mkdirBusy = false }
        let target = browseDir == "/" ? "/\(name)" : "\(browseDir)/\(name)"
        do {
            try await store.api.makeDir(session: session, path: target)
            navigate(to: target, direction: .forward)
        } catch {
            store.showToast(.error, title: "新建文件夹失败", detail: error.localizedDescription)
        }
    }

    private func confirmSelection() async {
        guard !submitting else { return }
        let dest = resolvedDest
        guard !dest.isEmpty, !isDestInvalidForMove else { return }
        submitting = true
        await onConfirm(dest, overwrite)
        submitting = false
        dismiss()
    }
}
