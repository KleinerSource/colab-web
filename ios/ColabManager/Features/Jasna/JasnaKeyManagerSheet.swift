import SwiftUI

struct JasnaKeyManagerSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    @State private var loading = false
    @State private var activeSheet: ActiveSheet? = nil
    @State private var previewingBatchActivate = false
    @State private var runningBatchActivate = false
    @State private var busyKeyId: String? = nil
    @State private var keyPendingDelete: JasnaKeyStatus? = nil

    private enum ActiveSheet: Identifiable {
        case addSingle
        case batchImport
        case batchActivatePreview(BatchActivateJasnaKeysResponse)

        var id: String {
            switch self {
            case .addSingle:
                return "addSingle"
            case .batchImport:
                return "batchImport"
            case .batchActivatePreview(let resp):
                return "preview-\(resp.total)-\(resp.plan.map(\.nodeKey).joined(separator: ","))"
            }
        }
    }

    private var keys: [JasnaKeyStatus] {
        store.jasnaKeys?.keys ?? []
    }

    private var summary: JasnaKeyPoolSummary {
        store.jasnaKeys?.summary ?? JasnaKeyPoolSummary()
    }

    private var allNodes: [NodeScheduleCandidate] {
        store.taskPool?.nodes ?? []
    }

    private var unactivatedOnlineNodes: [NodeScheduleCandidate] {
        allNodes.filter { $0.online && $0.jasnaInstalled && !$0.activated }
    }

    var body: some View {
        NavigationStack {
            List {
                summarySection
                keysSection
            }
            .listStyle(.insetGrouped)
            .navigationTitle("Key 管理")
            .navigationBarTitleDisplayMode(.inline)
            .refreshable {
                await refreshSnapshot()
            }
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("完成") {
                        dismiss()
                    }
                }
                ToolbarItem(placement: .primaryAction) {
                    Menu {
                        Button {
                            activeSheet = .addSingle
                        } label: {
                            Label("添加单个 Key", systemImage: "key.fill")
                        }
                        Button {
                            activeSheet = .batchImport
                        } label: {
                            Label("批量导入 Key", systemImage: "square.stack.3d.up")
                        }
                    } label: {
                        Image(systemName: "plus")
                    }
                    .accessibilityLabel("新增 Key")
                }
            }
            .task {
                await refreshSnapshot()
            }
            .sheet(item: $activeSheet) { sheet in
                switch sheet {
                case .addSingle:
                    AddSingleJasnaKeySheet()
                        .environmentObject(store)
                case .batchImport:
                    BatchImportJasnaKeysSheet()
                        .environmentObject(store)
                case .batchActivatePreview(let preview):
                    BatchActivatePreviewSheet(
                        preview: preview,
                        running: $runningBatchActivate,
                        onExecute: {
                            await executeBatchActivate(preview)
                        }
                    )
                    .environmentObject(store)
                }
            }
            .alert(
                "确认删除 Jasna Key？",
                isPresented: Binding(
                    get: { keyPendingDelete != nil },
                    set: { if !$0 { keyPendingDelete = nil } }
                ),
                presenting: keyPendingDelete
            ) { target in
                Button("取消", role: .cancel) {
                    keyPendingDelete = nil
                }
                Button("删除", role: .destructive) {
                    keyPendingDelete = nil
                    Task { await deleteKey(target) }
                }
            } message: { target in
                Text("将移除「\(target.name)」(\(target.maskedCode))\(target.nodes.isEmpty ? "" : "，并清理 \(target.nodes.count) 条节点关联记录")。")
            }
        }
    }

    // MARK: - Overview Section

    private var summarySection: some View {
        Section {
            HStack(spacing: 0) {
                summaryMetric(
                    title: "启用",
                    value: "\(summary.enabledKeys)/\(summary.totalKeys)",
                    tint: .primary
                )
                Divider().frame(height: 26)
                summaryMetric(
                    title: "并发进程",
                    value: "\(summary.activeProcesses)/\(summary.totalProcessCapacity)",
                    tint: summary.activeProcesses > 0 ? Color.green : Color.primary
                )
                Divider().frame(height: 26)
                summaryMetric(
                    title: "绑定设备",
                    value: "\(summary.activeDevices)/\(summary.totalDeviceCapacity)",
                    tint: summary.activeDevices > 0 ? Color.blue : Color.primary
                )
                Divider().frame(height: 26)
                summaryMetric(
                    title: "待激活",
                    value: "\(unactivatedOnlineNodes.count)",
                    tint: unactivatedOnlineNodes.isEmpty ? Color.secondary : Color.orange
                )
            }
            .padding(.vertical, 4)

            if !unactivatedOnlineNodes.isEmpty {
                Button {
                    Task { await previewBatchActivate() }
                } label: {
                    HStack(spacing: 12) {
                        ZStack {
                            RoundedRectangle(cornerRadius: 8, style: .continuous)
                                .fill(Color.orange.opacity(0.15))
                                .frame(width: 32, height: 32)
                            Image(systemName: "bolt.fill")
                                .font(.subheadline.weight(.semibold))
                                .foregroundStyle(.orange)
                        }

                        VStack(alignment: .leading, spacing: 2) {
                            Text("一键激活 \(unactivatedOnlineNodes.count) 台在线节点")
                                .font(.subheadline.weight(.medium))
                                .foregroundStyle(.primary)
                            Text("自动均衡分配可用 Key 额度并预览方案")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }

                        Spacer(minLength: 6)

                        if previewingBatchActivate {
                            ProgressView()
                                .controlSize(.small)
                        } else {
                            Image(systemName: "chevron.right")
                                .font(.caption.weight(.semibold))
                                .foregroundStyle(.tertiary)
                        }
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(previewingBatchActivate)
            }
        }
    }

    private func summaryMetric(title: String, value: String, tint: Color) -> some View {
        VStack(spacing: 3) {
            Text(value)
                .font(.headline.weight(.semibold).monospacedDigit())
                .foregroundStyle(tint)
                .lineLimit(1)
                .minimumScaleFactor(0.75)
            Text(title)
                .font(.caption2)
                .foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity)
    }

    // MARK: - Keys Section

    private var keysSection: some View {
        Section {
            if keys.isEmpty {
                VStack(spacing: 12) {
                    Image(systemName: "key.slash")
                        .font(.system(size: 32, weight: .light))
                        .foregroundStyle(.tertiary)
                    VStack(spacing: 4) {
                        Text("暂无托管 Key")
                            .font(.subheadline.weight(.semibold))
                        Text("点击右上角「+」添加单个或批量导入 Jasna 激活码")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .multilineTextAlignment(.center)
                    }
                    Button {
                        activeSheet = .addSingle
                    } label: {
                        Label("添加 Key", systemImage: "plus")
                            .font(.subheadline.weight(.medium))
                    }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.small)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 24)
            } else {
                ForEach(keys) { key in
                    let canDelete = key.activeProcesses == 0 && key.inFlightSlots == 0
                    NavigationLink {
                        JasnaKeyDetailView(keyId: key.id)
                            .environmentObject(store)
                    } label: {
                        keyListRow(key)
                    }
                    .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                        Button(role: .destructive) {
                            if canDelete {
                                keyPendingDelete = key
                            } else {
                                store.showToast(.warning, title: "无法删除", detail: "该 Key 当前仍有运行或调度中的任务")
                            }
                        } label: {
                            Label("删除", systemImage: "trash")
                        }
                        .tint(.red)

                        Button {
                            Task { await toggleKeyEnabled(key) }
                        } label: {
                            Label(
                                key.enabled ? "禁用" : "启用",
                                systemImage: key.enabled ? "pause.circle.fill" : "play.circle.fill"
                            )
                        }
                        .tint(key.enabled ? .orange : .green)
                    }
                    .contextMenu {
                        Menu {
                            ForEach([3, 2, 1, 0], id: \.self) { count in
                                Button {
                                    Task { await updateKeyMaxSlots(key, maxSlots: count) }
                                } label: {
                                    if count == max(0, key.maxSlots) {
                                        Label("可用 \(count)/3 次", systemImage: "checkmark")
                                    } else {
                                        Text("设为可用 \(count)/3 次")
                                    }
                                }
                            }
                        } label: {
                            Label("本机可用次数", systemImage: "slider.horizontal.3")
                        }

                        Button {
                            Task { await toggleKeyEnabled(key) }
                        } label: {
                            Label(
                                key.enabled ? "禁用此 Key" : "启用此 Key",
                                systemImage: key.enabled ? "pause.circle" : "play.circle"
                            )
                        }

                        Divider()

                        Button(role: .destructive) {
                            if canDelete {
                                keyPendingDelete = key
                            } else {
                                store.showToast(.warning, title: "无法删除", detail: "该 Key 当前仍有运行或调度中的任务")
                            }
                        } label: {
                            Label("删除此 Key", systemImage: "trash")
                        }
                        .disabled(!canDelete)
                    }
                }
            }
        } header: {
            Text("已托管 Key (\(keys.count))")
        } footer: {
            if !keys.isEmpty {
                Text("轻点查看详情、调整可用额度或管理绑定节点；左滑可快速禁用/启用或删除。")
            }
        }
    }

    private func keyListRow(_ key: JasnaKeyStatus) -> some View {
        let maxSlots = max(0, key.maxSlots)
        let procRatio = maxSlots > 0 ? Double(key.activeProcesses) / Double(maxSlots) : 0
        let devRatio = maxSlots > 0 ? Double(key.activeDevices) / Double(maxSlots) : 0
        let tint = Self.statusColor(for: key)
        let shouldShowStatusBadge = !key.enabled || key.status == "cooldown" || key.status == "busy"
        let nodeSummary = key.nodes.map { $0.nodeName.isEmpty ? $0.nodeKey : $0.nodeName }.joined(separator: "、")

        return HStack(spacing: 12) {
            ZStack {
                RoundedRectangle(cornerRadius: 9, style: .continuous)
                    .fill(tint.opacity(0.14))
                    .frame(width: 36, height: 36)
                Image(systemName: key.enabled ? "key.fill" : "key.slash.fill")
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(tint)
            }

            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 6) {
                    Text(key.name)
                        .font(.body.weight(.semibold))
                        .foregroundStyle(key.enabled ? Color.primary : Color.secondary)
                        .lineLimit(1)

                    if shouldShowStatusBadge {
                        StatusBadge(text: key.statusLabel, color: tint, compact: true)
                    }
                }

                HStack(spacing: 5) {
                    Text(key.maskedCode)
                        .font(.caption.monospaced())
                        .foregroundStyle(.secondary)
                        .lineLimit(1)

                    Text("·")
                        .font(.caption)
                        .foregroundStyle(.tertiary)

                    if maxSlots == 0 {
                        Text(key.externalUsedSlots > 0 ? "外部已占满" : "本机额度为 0")
                            .font(.caption)
                            .foregroundStyle(.orange)
                            .lineLimit(1)
                    } else {
                        Text("进程 \(key.activeProcesses)/\(maxSlots)\(key.inFlightSlots > 0 ? "+\(key.inFlightSlots)" : "") · 设备 \(key.activeDevices)/\(maxSlots)")
                            .font(.caption.monospacedDigit())
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                }

                if maxSlots > 0 {
                    HStack(spacing: 8) {
                        CapsuleProgressBar(
                            fraction: procRatio,
                            tint: key.activeProcesses >= maxSlots ? .red : .green
                        )
                        CapsuleProgressBar(
                            fraction: devRatio,
                            tint: key.activeDevices >= maxSlots ? .orange : .blue
                        )
                    }
                    .padding(.top, 1)
                }

                if !key.nodes.isEmpty {
                    HStack(spacing: 4) {
                        Image(systemName: "server.rack")
                            .font(.caption2)
                        Text("已绑定 \(key.nodes.count) 台：\(nodeSummary)")
                            .lineLimit(1)
                            .truncationMode(.tail)
                    }
                    .font(.caption2)
                    .foregroundStyle(.secondary)
                }
            }

            Spacer(minLength: 4)

            if busyKeyId == key.id {
                ProgressView()
                    .controlSize(.small)
            } else {
                Text("\(maxSlots)/3")
                    .font(.caption.weight(.semibold).monospacedDigit())
                    .foregroundStyle(maxSlots == 0 ? Color.red : Color.secondary)
                    .padding(.horizontal, 7)
                    .padding(.vertical, 3)
                    .background(Color(UIColor.tertiarySystemFill), in: Capsule())
            }
        }
        .padding(.vertical, 4)
        .opacity(key.enabled ? 1.0 : 0.72)
    }

    // MARK: - Helpers & Actions

    static func statusColor(for key: JasnaKeyStatus) -> Color {
        if !key.enabled || key.status == "disabled" { return .secondary }
        switch key.status {
        case "full": return .red
        case "cooldown": return .orange
        case "busy": return .blue
        default: return .green
        }
    }

    private func refreshSnapshot() async {
        loading = true
        defer { loading = false }
        await store.refreshJasnaKeys()
    }

    private func toggleKeyEnabled(_ key: JasnaKeyStatus) async {
        busyKeyId = key.id
        defer { busyKeyId = nil }
        do {
            let res = try await store.api.updateJasnaKey(
                id: key.id,
                payload: UpdateJasnaKeyRequest(name: nil, licenseCode: nil, enabled: !key.enabled, notes: nil)
            )
            if let snap = res.snapshot { store.jasnaKeys = snap }
            store.showToast(.info, title: !key.enabled ? "已启用「\(key.name)」" : "已禁用「\(key.name)」")
        } catch {
            store.showToast(.error, title: "切换状态失败", detail: error.localizedDescription)
        }
    }

    private func updateKeyMaxSlots(_ key: JasnaKeyStatus, maxSlots: Int) async {
        busyKeyId = key.id
        defer { busyKeyId = nil }
        do {
            let res = try await store.api.updateJasnaKey(
                id: key.id,
                payload: UpdateJasnaKeyRequest(name: nil, licenseCode: nil, enabled: nil, notes: nil, maxSlots: maxSlots)
            )
            if let snap = res.snapshot { store.jasnaKeys = snap }
            store.showToast(.info, title: "「\(key.name)」可用额度已设为 \(maxSlots)/3")
        } catch {
            store.showToast(.error, title: "更新额度失败", detail: error.localizedDescription)
        }
    }

    private func deleteKey(_ key: JasnaKeyStatus) async {
        busyKeyId = key.id
        defer { busyKeyId = nil }
        do {
            let res = try await store.api.deleteJasnaKey(id: key.id)
            if let snap = res.snapshot { store.jasnaKeys = snap }
            store.showToast(.info, title: "已删除「\(key.name)」")
        } catch {
            store.showToast(.error, title: "删除 Key 失败", detail: error.localizedDescription)
        }
    }

    private func previewBatchActivate() async {
        let targets = unactivatedOnlineNodes.map(\.nodeKey)
        guard !targets.isEmpty else { return }
        previewingBatchActivate = true
        defer { previewingBatchActivate = false }
        do {
            let resp = try await store.api.batchActivateJasnaKeys(
                BatchActivateJasnaKeysRequest(
                    nodes: targets,
                    preferredKeyIds: nil,
                    assignments: nil,
                    includeAlreadyActivated: false,
                    dryRun: true
                )
            )
            activeSheet = .batchActivatePreview(resp)
        } catch {
            store.showToast(.error, title: "预演批量激活失败", detail: error.localizedDescription)
        }
    }

    private func executeBatchActivate(_ preview: BatchActivateJasnaKeysResponse) async {
        var targets: [String] = []
        var assignments: [String: String] = [:]
        for p in preview.plan where p.action == "activate" {
            targets.append(p.nodeKey)
            if let kid = p.keyId {
                assignments[p.nodeKey] = kid
            }
        }
        guard !targets.isEmpty else {
            activeSheet = nil
            return
        }
        runningBatchActivate = true
        defer { runningBatchActivate = false }
        do {
            let resp = try await store.api.batchActivateJasnaKeys(
                BatchActivateJasnaKeysRequest(
                    nodes: targets,
                    preferredKeyIds: nil,
                    assignments: assignments,
                    includeAlreadyActivated: false,
                    dryRun: false
                )
            )
            if let snap = resp.snapshot { store.jasnaKeys = snap }
            await store.refreshTaskPool(refresh: true)
            activeSheet = nil
            store.showToast(
                resp.failed == 0 ? .success : .warning,
                title: "批量激活完成：成功 \(resp.activated)，跳过 \(resp.skipped)，失败 \(resp.failed)"
            )
        } catch {
            store.showToast(.error, title: "批量激活失败", detail: error.localizedDescription)
        }
    }
}

// MARK: - Detail View (Push Navigation)

private struct JasnaKeyDetailView: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    let keyId: String

    @State private var draftName = ""
    @State private var draftNotes = ""
    @State private var draftsLoaded = false
    @State private var savingMeta = false
    @State private var busyAction = false
    @State private var unbindingPair: String? = nil
    @State private var nodePendingUnbind: JasnaKeyNodeUsage? = nil
    @State private var showDeleteConfirm = false

    private var key: JasnaKeyStatus? {
        store.jasnaKeys?.keys.first(where: { $0.id == keyId })
    }

    private var allNodes: [NodeScheduleCandidate] {
        store.taskPool?.nodes ?? []
    }

    private func hasUnsavedMetaChanges(for key: JasnaKeyStatus) -> Bool {
        let trimmedName = draftName.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedNotes = draftNotes.trimmingCharacters(in: .whitespacesAndNewlines)
        let originalNotes = (key.notes ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmedName != key.name || trimmedNotes != originalNotes
    }

    var body: some View {
        Group {
            if let key {
                detailList(for: key)
                    .onAppear {
                        if !draftsLoaded {
                            draftName = key.name
                            draftNotes = key.notes ?? ""
                            draftsLoaded = true
                        }
                    }
            } else {
                ProgressView()
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .onAppear {
                        dismiss()
                    }
            }
        }
        .navigationTitle(key?.name ?? "Key 详情")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if let key, hasUnsavedMetaChanges(for: key) {
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        Task { await saveMetadata(for: key) }
                    } label: {
                        if savingMeta {
                            ProgressView()
                        } else {
                            Text("保存")
                                .fontWeight(.semibold)
                        }
                    }
                    .disabled(savingMeta || draftName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
        }
    }

    private func detailList(for key: JasnaKeyStatus) -> some View {
        let maxSlots = max(0, key.maxSlots)
        let tint = JasnaKeyManagerSheet.statusColor(for: key)
        let canDelete = key.activeProcesses == 0 && key.inFlightSlots == 0
        let boundKeysSet = Set(key.nodes.map(\.nodeKey))
        let bindCandidates = allNodes.filter { $0.online && $0.jasnaInstalled && !boundKeysSet.contains($0.nodeKey) }

        return List {
            Section {
                HStack(spacing: 12) {
                    ZStack {
                        RoundedRectangle(cornerRadius: 10, style: .continuous)
                            .fill(tint.opacity(0.14))
                            .frame(width: 42, height: 42)
                        Image(systemName: key.enabled ? "key.fill" : "key.slash.fill")
                            .font(.title3.weight(.semibold))
                            .foregroundStyle(tint)
                    }

                    VStack(alignment: .leading, spacing: 3) {
                        Text(key.name)
                            .font(.headline)
                        Text(key.maskedCode)
                            .font(.caption.monospaced())
                            .foregroundStyle(.secondary)
                    }

                    Spacer(minLength: 6)

                    if !key.enabled || key.status != "full" {
                        StatusBadge(text: key.statusLabel, color: tint, compact: true)
                    }
                }
                .padding(.vertical, 2)

                Toggle(
                    "启用此 Key",
                    isOn: Binding(
                        get: { key.enabled },
                        set: { next in
                            Task { await setEnabled(key, enabled: next) }
                        }
                    )
                )
                .disabled(busyAction)
            }

            Section {
                VStack(alignment: .leading, spacing: 8) {
                    HStack {
                        Text("本机可用次数")
                            .font(.subheadline)
                        Spacer()
                        Text("\(maxSlots)/3")
                            .font(.subheadline.weight(.semibold).monospacedDigit())
                            .foregroundStyle(maxSlots == 0 ? Color.red : Color.secondary)
                    }

                    Picker(
                        "本机可用次数",
                        selection: Binding(
                            get: { max(0, min(3, key.maxSlots)) },
                            set: { next in
                                guard next != key.maxSlots else { return }
                                Task { await updateMaxSlots(key, maxSlots: next) }
                            }
                        )
                    ) {
                        Text("0 次").tag(0)
                        Text("1 次").tag(1)
                        Text("2 次").tag(2)
                        Text("3 次").tag(3)
                    }
                    .pickerStyle(.segmented)
                    .disabled(busyAction)
                }
                .padding(.vertical, 4)

                VStack(alignment: .leading, spacing: 6) {
                    HStack {
                        Text("并发进程")
                            .font(.subheadline)
                        Spacer()
                        Text("\(key.activeProcesses)/\(maxSlots)\(key.inFlightSlots > 0 ? " (+\(key.inFlightSlots) 调度中)" : "")")
                            .font(.subheadline.monospacedDigit())
                            .foregroundStyle(.secondary)
                    }
                    CapsuleProgressBar(
                        fraction: maxSlots > 0 ? Double(key.activeProcesses) / Double(maxSlots) : 0,
                        tint: maxSlots > 0 && key.activeProcesses >= maxSlots ? .red : .green
                    )
                }
                .padding(.vertical, 2)

                VStack(alignment: .leading, spacing: 6) {
                    HStack {
                        Text("绑定设备")
                            .font(.subheadline)
                        Spacer()
                        Text("\(key.activeDevices)/\(maxSlots)")
                            .font(.subheadline.monospacedDigit())
                            .foregroundStyle(.secondary)
                    }
                    CapsuleProgressBar(
                        fraction: maxSlots > 0 ? Double(key.activeDevices) / Double(maxSlots) : 0,
                        tint: maxSlots > 0 && key.activeDevices >= maxSlots ? .orange : .blue
                    )
                }
                .padding(.vertical, 2)
            } header: {
                Text("额度与负载")
            } footer: {
                Text("单个激活码官方最多支持 3 台设备并发。当前外部已占用 \(key.externalUsedSlots) 次，本机可调度 \(maxSlots) 次。")
            }

            Section("名称与备注") {
                LabeledContent("名称") {
                    TextField("Key 名称", text: $draftName)
                        .multilineTextAlignment(.trailing)
                }
                LabeledContent("备注") {
                    TextField("可选备注", text: $draftNotes)
                        .multilineTextAlignment(.trailing)
                }
            }

            Section {
                if key.nodes.isEmpty {
                    Text("暂未绑定任何在线算力节点")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                } else {
                    ForEach(key.nodes) { u in
                        let pair = "\(key.id)::\(u.nodeKey)"
                        let canUnbind = !(u.activatedAt ?? "").isEmpty && u.activeProcesses == 0 && u.inFlightSlots == 0
                        HStack(spacing: 10) {
                            Circle()
                                .fill(u.online ? Color.green : Color.secondary.opacity(0.5))
                                .frame(width: 8, height: 8)

                            VStack(alignment: .leading, spacing: 2) {
                                Text(u.nodeName.isEmpty ? u.nodeKey : u.nodeName)
                                    .font(.subheadline.weight(.medium))
                                    .lineLimit(1)

                                HStack(spacing: 8) {
                                    Text(u.online ? "在线" : "离线")
                                        .foregroundStyle(u.online ? Color.green : Color.secondary)
                                    if u.activeProcesses > 0 {
                                        Text("\(u.activeProcesses) 个运行进程")
                                            .foregroundStyle(Color.blue)
                                    }
                                    if let cd = u.cooldownUntil, !cd.isEmpty {
                                        Text("冷却中")
                                            .foregroundStyle(Color.orange)
                                    }
                                }
                                .font(.caption2)
                            }

                            Spacer(minLength: 6)

                            if unbindingPair == pair {
                                ProgressView()
                                    .controlSize(.small)
                            } else if canUnbind {
                                Button("解绑") {
                                    nodePendingUnbind = u
                                }
                                .font(.caption.weight(.medium))
                                .buttonStyle(.bordered)
                                .tint(.orange)
                                .controlSize(.mini)
                            }
                        }
                        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                            if !(u.activatedAt ?? "").isEmpty {
                                Button(role: .destructive) {
                                    if canUnbind {
                                        nodePendingUnbind = u
                                    } else {
                                        store.showToast(.warning, title: "无法解绑", detail: "节点上仍有运行或调度中的任务")
                                    }
                                } label: {
                                    Label("解绑", systemImage: "link.badge.minus")
                                }
                                .tint(.red)
                            }
                        }
                    }
                }

                if key.enabled && key.freeDeviceSlots > 0 && !bindCandidates.isEmpty {
                    Menu {
                        ForEach(bindCandidates) { node in
                            Button {
                                Task { await quickBind(key: key, nodeKey: node.nodeKey) }
                            } label: {
                                Text("\(node.name)\(node.activated ? " (追加 Key)" : "")")
                            }
                        }
                    } label: {
                        Label("绑定到在线节点...", systemImage: "plus.circle.fill")
                            .font(.subheadline.weight(.medium))
                    }
                    .disabled(busyAction)
                }
            } header: {
                Text("绑定节点 (\(key.nodes.count))")
            } footer: {
                if !key.nodes.isEmpty {
                    Text("对空闲已绑定节点左滑或点击「解绑」可释放设备槽位。")
                }
            }

            Section {
                Button(role: .destructive) {
                    showDeleteConfirm = true
                } label: {
                    HStack {
                        Spacer()
                        Text("删除此 Key")
                            .fontWeight(.medium)
                        Spacer()
                    }
                }
                .disabled(!canDelete || busyAction)
            } footer: {
                if !canDelete {
                    Text("当前有任务正在运行或调度中，需等待完成后方可删除。")
                }
            }
        }
        .listStyle(.insetGrouped)
        .alert("确认删除 Key？", isPresented: $showDeleteConfirm) {
            Button("取消", role: .cancel) {}
            Button("删除", role: .destructive) {
                Task { await deleteKey(key) }
            }
        } message: {
            Text("将移除「\(key.name)」(\(key.maskedCode))。")
        }
        .alert(
            "确认解绑节点？",
            isPresented: Binding(
                get: { nodePendingUnbind != nil },
                set: { if !$0 { nodePendingUnbind = nil } }
            ),
            presenting: nodePendingUnbind
        ) { target in
            Button("取消", role: .cancel) {
                nodePendingUnbind = nil
            }
            Button("解绑", role: .destructive) {
                nodePendingUnbind = nil
                Task {
                    await unbindNode(
                        keyId: key.id,
                        nodeKey: target.nodeKey,
                        nodeName: target.nodeName
                    )
                }
            }
        } message: { target in
            Text("确定将 Key「\(key.name)」从节点「\(target.nodeName.isEmpty ? target.nodeKey : target.nodeName)」解绑吗？")
        }
    }

    private func setEnabled(_ key: JasnaKeyStatus, enabled: Bool) async {
        busyAction = true
        defer { busyAction = false }
        do {
            let res = try await store.api.updateJasnaKey(
                id: key.id,
                payload: UpdateJasnaKeyRequest(name: nil, licenseCode: nil, enabled: enabled, notes: nil)
            )
            if let snap = res.snapshot { store.jasnaKeys = snap }
        } catch {
            store.showToast(.error, title: "更新状态失败", detail: error.localizedDescription)
        }
    }

    private func updateMaxSlots(_ key: JasnaKeyStatus, maxSlots: Int) async {
        busyAction = true
        defer { busyAction = false }
        do {
            let res = try await store.api.updateJasnaKey(
                id: key.id,
                payload: UpdateJasnaKeyRequest(name: nil, licenseCode: nil, enabled: nil, notes: nil, maxSlots: maxSlots)
            )
            if let snap = res.snapshot { store.jasnaKeys = snap }
            store.showToast(.info, title: "可用额度已设为 \(maxSlots)/3")
        } catch {
            store.showToast(.error, title: "更新额度失败", detail: error.localizedDescription)
        }
    }

    private func saveMetadata(for key: JasnaKeyStatus) async {
        let nameTrimmed = draftName.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !nameTrimmed.isEmpty else { return }
        let notesTrimmed = draftNotes.trimmingCharacters(in: .whitespacesAndNewlines)
        savingMeta = true
        defer { savingMeta = false }
        do {
            let res = try await store.api.updateJasnaKey(
                id: key.id,
                payload: UpdateJasnaKeyRequest(
                    name: nameTrimmed,
                    licenseCode: nil,
                    enabled: nil,
                    notes: notesTrimmed
                )
            )
            if let snap = res.snapshot { store.jasnaKeys = snap }
            store.showToast(.success, title: "已保存 Key 信息")
        } catch {
            store.showToast(.error, title: "保存失败", detail: error.localizedDescription)
        }
    }

    private func quickBind(key: JasnaKeyStatus, nodeKey: String) async {
        guard !nodeKey.isEmpty else { return }
        busyAction = true
        defer { busyAction = false }
        do {
            _ = try await store.api.jasnaActivate(
                session: nodeKey,
                request: JasnaActivateRequest(keyId: key.id, licenseCode: nil, saveToManager: nil, keyName: nil)
            )
            await store.refreshJasnaKeys()
            await store.refreshTaskPool(refresh: true)
            store.showToast(.success, title: "已绑定节点")
        } catch {
            store.showToast(.error, title: "激活绑定失败", detail: error.localizedDescription)
        }
    }

    private func unbindNode(keyId: String, nodeKey: String, nodeName: String) async {
        let pair = "\(keyId)::\(nodeKey)"
        unbindingPair = pair
        defer { unbindingPair = nil }
        do {
            let res = try await store.api.deactivateNodeJasnaKey(session: nodeKey, keyId: keyId)
            if let snap = res.snapshot { store.jasnaKeys = snap }
            await store.refreshTaskPool(refresh: true)
            store.showToast(.info, title: "已解绑节点 Key", detail: nodeName.isEmpty ? nodeKey : nodeName)
        } catch {
            store.showToast(.error, title: "解绑失败", detail: error.localizedDescription)
        }
    }

    private func deleteKey(_ key: JasnaKeyStatus) async {
        busyAction = true
        defer { busyAction = false }
        do {
            let res = try await store.api.deleteJasnaKey(id: key.id)
            if let snap = res.snapshot { store.jasnaKeys = snap }
            store.showToast(.info, title: "已删除「\(key.name)」")
            dismiss()
        } catch {
            store.showToast(.error, title: "删除 Key 失败", detail: error.localizedDescription)
        }
    }
}

// MARK: - Sub-Sheets

private struct AddSingleJasnaKeySheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    @State private var name = ""
    @State private var code = ""
    @State private var notes = ""
    @State private var maxSlots = 3
    @State private var saving = false

    private var trimmedCode: String {
        code.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var body: some View {
        NavigationStack {
            Form {
                Section("激活码信息") {
                    TextField("名称（可选，如 主号Key-1）", text: $name)
                    SecureField("Jasna 激活码 *", text: $code)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                }

                Section {
                    Picker("本机可用次数", selection: $maxSlots) {
                        Text("3 次").tag(3)
                        Text("2 次").tag(2)
                        Text("1 次").tag(1)
                        Text("0 次").tag(0)
                    }
                    .pickerStyle(.segmented)
                } header: {
                    Text("可用额度配额")
                } footer: {
                    Text("单 Key 官方上限 3 台设备，可根据外部已占用名额调整本机可调度次数。")
                }

                Section("备注") {
                    TextField("备注信息（可选）", text: $notes)
                }
            }
            .navigationTitle("添加 Jasna Key")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                        .disabled(saving)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        Task { await submit() }
                    } label: {
                        if saving {
                            ProgressView()
                        } else {
                            Text("保存")
                                .fontWeight(.semibold)
                        }
                    }
                    .disabled(saving || trimmedCode.isEmpty)
                }
            }
            .presentationDetents([.medium, .large])
        }
    }

    private func submit() async {
        guard !trimmedCode.isEmpty else { return }
        saving = true
        defer { saving = false }
        let cleanName = name.trimmingCharacters(in: .whitespacesAndNewlines)
        let cleanNotes = notes.trimmingCharacters(in: .whitespacesAndNewlines)
        do {
            let res = try await store.api.createJasnaKey(
                CreateJasnaKeyRequest(
                    name: cleanName.isEmpty ? nil : cleanName,
                    licenseCode: trimmedCode,
                    enabled: true,
                    notes: cleanNotes.isEmpty ? nil : cleanNotes,
                    maxSlots: maxSlots
                )
            )
            if let snap = res.snapshot {
                store.jasnaKeys = snap
            }
            store.showToast(.success, title: "已添加 Jasna Key", detail: res.key?.name)
            dismiss()
        } catch {
            store.showToast(.error, title: "添加 Key 失败", detail: error.localizedDescription)
        }
    }
}

private struct BatchImportJasnaKeysSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    @State private var batchLinesText = ""
    @State private var importing = false
    @State private var resultNote = ""

    private var parsedItems: [CreateJasnaKeyRequest] {
        let lines = batchLinesText
            .components(separatedBy: .newlines)
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty && !$0.hasPrefix("#") }

        return lines.map { line in
            let parts = line.components(separatedBy: ",").map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            if parts.count >= 3, let slot = Int(parts.last ?? ""), (0...3).contains(slot), !parts[1].isEmpty {
                return CreateJasnaKeyRequest(
                    name: parts[0].isEmpty ? nil : parts[0],
                    licenseCode: parts[1],
                    enabled: true,
                    notes: nil,
                    maxSlots: slot
                )
            }
            if parts.count == 2 {
                if let slot = Int(parts[1]), (0...3).contains(slot), !parts[0].isEmpty {
                    return CreateJasnaKeyRequest(name: nil, licenseCode: parts[0], enabled: true, notes: nil, maxSlots: slot)
                }
                if !parts[1].isEmpty {
                    return CreateJasnaKeyRequest(
                        name: parts[0].isEmpty ? nil : parts[0],
                        licenseCode: parts[1],
                        enabled: true,
                        notes: nil
                    )
                }
            }
            return CreateJasnaKeyRequest(name: nil, licenseCode: line, enabled: true, notes: nil)
        }
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    ZStack(alignment: .topLeading) {
                        if batchLinesText.isEmpty {
                            Text("粘贴激活码列表，每行一条...")
                                .font(.caption.monospaced())
                                .foregroundStyle(.tertiary)
                                .padding(.top, 8)
                                .padding(.leading, 4)
                        }
                        TextEditor(text: $batchLinesText)
                            .font(.caption.monospaced())
                            .frame(minHeight: 160)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                    }
                } header: {
                    Text("批量激活码")
                } footer: {
                    Text("每行支持以下格式（可用 # 注释）：\n• 激活码\n• 名称,激活码\n• 名称,激活码,本机可用次数(0~3)")
                }

                Section {
                    LabeledContent("已识别待导入") {
                        Text("\(parsedItems.count) 条")
                            .font(.subheadline.weight(.semibold).monospacedDigit())
                            .foregroundStyle(parsedItems.isEmpty ? Color.secondary : Color.primary)
                    }

                    if !resultNote.isEmpty {
                        Text(resultNote)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
            }
            .navigationTitle("批量导入 Key")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                        .disabled(importing)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        Task { await submit() }
                    } label: {
                        if importing {
                            ProgressView()
                        } else {
                            Text("导入")
                                .fontWeight(.semibold)
                        }
                    }
                    .disabled(importing || parsedItems.isEmpty)
                }
            }
        }
    }

    private func submit() async {
        let items = parsedItems
        guard !items.isEmpty else { return }
        importing = true
        defer { importing = false }
        do {
            let res = try await store.api.batchCreateJasnaKeys(items: items)
            if let snap = res.snapshot {
                store.jasnaKeys = snap
            }
            let summary = "导入完成：新增 \(res.created)，重复 \(res.duplicates)，无效 \(res.invalid)"
            resultNote = summary
            store.showToast(res.created > 0 ? .success : .info, title: summary)
            if res.created > 0 && res.invalid == 0 {
                dismiss()
            } else if res.created > 0 {
                batchLinesText = ""
            }
        } catch {
            store.showToast(.error, title: "批量导入失败", detail: error.localizedDescription)
        }
    }
}

private struct BatchActivatePreviewSheet: View {
    @Environment(\.dismiss) private var dismiss

    let preview: BatchActivateJasnaKeysResponse
    @Binding var running: Bool
    let onExecute: () async -> Void

    private var activatableCount: Int {
        preview.plan.filter { $0.action == "activate" }.count
    }

    var body: some View {
        NavigationStack {
            List {
                Section("节点分配方案 (\(preview.plan.count) 台)") {
                    ForEach(preview.plan) { item in
                        HStack(spacing: 10) {
                            Image(systemName: item.action == "activate" ? "checkmark.circle.fill" : "exclamationmark.circle")
                                .foregroundStyle(item.action == "activate" ? Color.green : Color.orange)
                            Text(item.nodeName)
                                .font(.subheadline)
                            Spacer(minLength: 6)
                            if item.action == "activate" {
                                Text("→ \(item.keyName ?? item.keyId ?? "")")
                                    .font(.caption.monospaced())
                                    .foregroundStyle(.green)
                            } else {
                                Text(item.reason ?? "配额不足")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }
                    }
                }
            }
            .listStyle(.insetGrouped)
            .safeAreaInset(edge: .bottom) {
                VStack(spacing: 0) {
                    Divider()
                    Button {
                        Task { await onExecute() }
                    } label: {
                        HStack(spacing: 8) {
                            if running {
                                ProgressView()
                                    .tint(.white)
                            }
                            Text(running ? "正在激活..." : "确认激活 \(activatableCount) 台节点")
                                .fontWeight(.semibold)
                        }
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 10)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(.orange)
                    .disabled(running || activatableCount == 0)
                    .padding(.horizontal, 16)
                    .padding(.vertical, 12)
                }
                .background(.bar)
            }
            .navigationTitle("批量激活预演")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                        .disabled(running)
                }
            }
            .presentationDetents([.medium, .large])
        }
    }
}

private struct CapsuleProgressBar: View {
    let fraction: Double
    let tint: Color

    var body: some View {
        GeometryReader { geo in
            let clamped = max(0, min(1, fraction))
            ZStack(alignment: .leading) {
                Capsule()
                    .fill(Color(UIColor.tertiarySystemFill))
                if clamped > 0 {
                    Capsule()
                        .fill(tint)
                        .frame(width: max(4, geo.size.width * clamped))
                }
            }
        }
        .frame(height: 4)
    }
}
