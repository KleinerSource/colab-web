import SwiftUI

struct JasnaKeyManagerSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss
    @Environment(\.colorScheme) private var colorScheme

    @State private var loading = false
    @State private var showAddSingle = false
    @State private var showBatchImport = false

    @State private var newName = ""
    @State private var newCode = ""
    @State private var newNotes = ""
    @State private var newMaxSlots = 3
    @State private var savingSingle = false

    @State private var batchLinesText = ""
    @State private var importingBatch = false
    @State private var batchImportNote = ""

    @State private var previewResponse: BatchActivateJasnaKeysResponse? = nil
    @State private var previewingBatchActivate = false
    @State private var runningBatchActivate = false

    @State private var busyKeyId: String? = nil
    @State private var unbindingPair: String? = nil
    @State private var keyPendingDelete: JasnaKeyStatus? = nil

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

                if showAddSingle {
                    addSingleSection
                }

                if showBatchImport {
                    batchImportSection
                }

                if let preview = previewResponse {
                    batchActivatePreviewSection(preview)
                }

                keysSection
            }
            .listStyle(.insetGrouped)
            .navigationTitle("Jasna Key 管理器")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") {
                        dismiss()
                    }
                }
                ToolbarItem(placement: .navigationBarTrailing) {
                    Button {
                        Task { await refreshSnapshot() }
                    } label: {
                        if loading {
                            ProgressView()
                        } else {
                            Image(systemName: "arrow.clockwise")
                        }
                    }
                    .disabled(loading)
                }
            }
            .task {
                await refreshSnapshot()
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
                Button("确认删除", role: .destructive) {
                    keyPendingDelete = nil
                    Task { await deleteKey(target) }
                }
            } message: { target in
                Text("将移除「\(target.name)」(\(target.maskedCode))\(target.nodes.isEmpty ? "" : "，关联 \(target.nodes.count) 台节点记录")。")
            }
        }
    }

    private var summarySection: some View {
        Section {
            VStack(spacing: 10) {
                HStack(spacing: 8) {
                    compactSummaryItem(title: "启用", value: "\(summary.enabledKeys)/\(summary.totalKeys)", tint: .primary)
                    compactSummaryItem(title: "进程", value: "\(summary.activeProcesses)/\(summary.totalProcessCapacity)", tint: .green)
                    compactSummaryItem(title: "设备", value: "\(summary.activeDevices)/\(summary.totalDeviceCapacity)", tint: .blue)
                    compactSummaryItem(title: "未激活", value: "\(summary.unactivatedOnlineNodes)", tint: summary.unactivatedOnlineNodes > 0 ? .orange : .secondary)
                }

                HStack(spacing: 8) {
                    Button {
                        withAnimation {
                            showAddSingle.toggle()
                            if showAddSingle { showBatchImport = false }
                        }
                    } label: {
                        Label("添加", systemImage: "plus")
                            .font(.caption.weight(.semibold))
                            .frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.small)

                    Button {
                        withAnimation {
                            showBatchImport.toggle()
                            if showBatchImport { showAddSingle = false }
                            batchImportNote = ""
                        }
                    } label: {
                        Label("导入", systemImage: "square.stack.3d.up")
                            .font(.caption.weight(.semibold))
                            .frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.small)

                    Button {
                        Task { await previewBatchActivate() }
                    } label: {
                        HStack(spacing: 4) {
                            if previewingBatchActivate {
                                ProgressView().controlSize(.mini)
                            } else {
                                Image(systemName: "bolt.fill")
                            }
                            Text("激活(\(unactivatedOnlineNodes.count))")
                                .lineLimit(1)
                        }
                        .font(.caption.weight(.semibold))
                        .frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(.orange)
                    .controlSize(.small)
                    .disabled(previewingBatchActivate || unactivatedOnlineNodes.isEmpty)
                }
            }
            .padding(.vertical, 2)
        }
    }

    private func compactSummaryItem(title: String, value: String, tint: Color) -> some View {
        VStack(spacing: 2) {
            Text(title)
                .font(.caption2)
                .foregroundColor(.secondary)
            Text(value)
                .font(.caption.weight(.bold).monospacedDigit())
                .foregroundColor(tint)
        }
        .frame(maxWidth: .infinity)
    }

    private var addSingleSection: some View {
        Section("新增 Jasna Key") {
            TextField("Key 名称（可选，如 主号Key-1）", text: $newName)
            SecureField("Jasna 激活码 *", text: $newCode)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
            Picker("剩余可用次数", selection: $newMaxSlots) {
                Text("3 次可用 (全新 / 外部 0 占用)").tag(3)
                Text("2 次可用 (外部已用 1 次)").tag(2)
                Text("1 次可用 (外部已用 2 次)").tag(1)
                Text("0 次可用 (外部已占满)").tag(0)
            }
            TextField("备注（可选）", text: $newNotes)

            Button {
                Task { await submitAddSingle() }
            } label: {
                HStack {
                    if savingSingle { ProgressView() }
                    Text(savingSingle ? "保存中..." : "保存 Key")
                        .fontWeight(.semibold)
                }
            }
            .disabled(savingSingle || newCode.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
        }
    }

    private var batchImportSection: some View {
        Section {
            ZStack(alignment: .topLeading) {
                if batchLinesText.isEmpty {
                    Text("每行一个激活码，支持「名称,激活码」或「名称,激活码,2」格式")
                        .font(.caption.monospaced())
                        .foregroundColor(.secondary)
                        .padding(.horizontal, 6)
                        .padding(.vertical, 8)
                }
                TextEditor(text: $batchLinesText)
                    .font(.caption.monospaced())
                    .frame(minHeight: 90)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            }
            if !batchImportNote.isEmpty {
                Text(batchImportNote)
                    .font(.caption2)
                    .foregroundColor(.secondary)
            }
            Button {
                Task { await submitBatchImport() }
            } label: {
                HStack {
                    if importingBatch { ProgressView() }
                    Text(importingBatch ? "导入中..." : "执行批量导入")
                        .fontWeight(.semibold)
                }
            }
            .disabled(importingBatch || batchLinesText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
        } header: {
            Text("批量导入")
        }
    }

    private func batchActivatePreviewSection(_ preview: BatchActivateJasnaKeysResponse) -> some View {
        let activatableCount = preview.plan.filter { $0.action == "activate" }.count
        return Section {
            ForEach(preview.plan) { item in
                HStack {
                    Text(item.nodeName)
                        .font(.subheadline)
                    Spacer()
                    if item.action == "activate" {
                        Text("→ \(item.keyName ?? item.keyId ?? "")")
                            .font(.caption.monospaced())
                            .foregroundColor(.green)
                    } else {
                        Text(item.reason ?? "配额不足")
                            .font(.caption)
                            .foregroundColor(.red)
                    }
                }
            }
            HStack {
                Button("取消", role: .cancel) {
                    previewResponse = nil
                }
                Spacer()
                Button {
                    Task { await executeBatchActivate(preview) }
                } label: {
                    HStack(spacing: 6) {
                        if runningBatchActivate { ProgressView() }
                        Text("确认激活 (\(activatableCount) 台)")
                            .fontWeight(.semibold)
                    }
                }
                .disabled(runningBatchActivate || activatableCount == 0)
            }
        } header: {
            Text("批量激活预演方案")
        }
    }

    private var keysSection: some View {
        Section("已托管 Key 列表 (\(keys.count))") {
            if keys.isEmpty {
                Text("暂无托管 Key，点击上方「添加单个 Jasna Key」开始配置。")
                    .font(.caption)
                    .foregroundColor(.secondary)
            } else {
                ForEach(keys) { key in
                    keyCardRow(key)
                }
            }
        }
    }

    private func keyCardRow(_ key: JasnaKeyStatus) -> some View {
        let maxSlots = max(0, key.maxSlots)
        let procProgress = maxSlots > 0 ? min(1.0, Double(key.activeProcesses) / Double(maxSlots)) : 1.0
        let devProgress = maxSlots > 0 ? min(1.0, Double(key.activeDevices) / Double(maxSlots)) : 1.0
        let boundKeysSet = Set(key.nodes.map(\.nodeKey))
        let bindCandidates = allNodes.filter { $0.online && $0.jasnaInstalled && !boundKeysSet.contains($0.nodeKey) }
        let canDelete = key.activeProcesses == 0 && key.inFlightSlots == 0

        return VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 6) {
                Circle()
                    .fill(colorForKeyStatus(key))
                    .frame(width: 7, height: 7)
                Text(key.name)
                    .font(.subheadline.weight(.semibold))
                    .lineLimit(1)
                Text(key.maskedCode)
                    .font(.caption2.monospaced())
                    .foregroundColor(.secondary)
                    .lineLimit(1)
                if key.externalUsedSlots > 0 {
                    StatusBadge(
                        text: "外占\(key.externalUsedSlots)",
                        color: .orange,
                        compact: true
                    )
                }
                Spacer(minLength: 4)
                Menu {
                    ForEach([3, 2, 1, 0], id: \.self) { count in
                        Button {
                            Task { await updateKeyMaxSlots(key, maxSlots: count) }
                        } label: {
                            if count == maxSlots {
                                Label("可用 \(count)/3 次", systemImage: "checkmark")
                            } else {
                                Text("设为可用 \(count)/3 次")
                            }
                        }
                    }
                } label: {
                    StatusBadge(
                        text: "\(maxSlots)/3",
                        color: maxSlots == 0 ? .red : .secondary,
                        compact: true
                    )
                }
                .disabled(busyKeyId == key.id)

                if key.enabled && key.freeDeviceSlots > 0 && !bindCandidates.isEmpty {
                    Menu {
                        ForEach(bindCandidates) { n in
                            Button {
                                Task { await quickBind(key: key, nodeKey: n.nodeKey) }
                            } label: {
                                Text("\(n.name)\(n.activated ? " (追加Key)" : "")")
                            }
                        }
                    } label: {
                        Image(systemName: "link.badge.plus")
                            .font(.caption)
                            .foregroundColor(.orange)
                    }
                    .disabled(busyKeyId == key.id)
                }

                Button {
                    Task { await toggleKeyEnabled(key) }
                } label: {
                    Image(systemName: key.enabled ? "power.circle.fill" : "power.circle")
                        .font(.subheadline)
                        .foregroundColor(key.enabled ? .green : .secondary)
                }
                .buttonStyle(.plain)
                .disabled(busyKeyId == key.id)

                Button(role: .destructive) {
                    keyPendingDelete = key
                } label: {
                    Image(systemName: "trash")
                        .font(.caption)
                        .foregroundColor(canDelete ? .red : .secondary.opacity(0.4))
                }
                .buttonStyle(.plain)
                .disabled(!canDelete || busyKeyId == key.id)
            }

            HStack(spacing: 10) {
                HStack(spacing: 4) {
                    Text("进程 \(key.activeProcesses)/\(maxSlots)\(key.inFlightSlots > 0 ? "+\(key.inFlightSlots)" : "")")
                        .font(.caption2.monospacedDigit())
                        .foregroundColor(.secondary)
                    ProgressView(value: procProgress)
                        .tint(key.activeProcesses >= maxSlots ? .red : .green)
                }
                HStack(spacing: 4) {
                    Text("设备 \(key.activeDevices)/\(maxSlots)")
                        .font(.caption2.monospacedDigit())
                        .foregroundColor(.secondary)
                    ProgressView(value: devProgress)
                        .tint(key.activeDevices >= maxSlots ? .orange : .blue)
                }
            }

            if !key.nodes.isEmpty {
                FlowLayout(horizontalSpacing: 6, verticalSpacing: 4) {
                    ForEach(key.nodes) { u in
                        let pair = "\(key.id)::\(u.nodeKey)"
                        HStack(spacing: 4) {
                            Circle()
                                .fill(u.online ? Color.green : Color.secondary)
                                .frame(width: 5, height: 5)
                            Text(u.nodeName.isEmpty ? u.nodeKey : u.nodeName)
                                .font(.caption2)
                                .lineLimit(1)
                            if u.activeProcesses > 0 {
                                Text("\(u.activeProcesses)进程")
                                    .font(.caption2.monospaced())
                                    .foregroundColor(.green)
                            }
                            if let cd = u.cooldownUntil, !cd.isEmpty {
                                Text("冷却")
                                    .font(.caption2)
                                    .foregroundColor(.orange)
                            }
                            if let act = u.activatedAt, !act.isEmpty {
                                Button {
                                    Task { await unbindNode(keyId: key.id, nodeKey: u.nodeKey, nodeName: u.nodeName) }
                                } label: {
                                    Image(systemName: "xmark.circle.fill")
                                        .font(.caption2)
                                        .foregroundColor(.secondary)
                                }
                                .buttonStyle(.plain)
                                .disabled(unbindingPair == pair || u.activeProcesses > 0 || u.inFlightSlots > 0)
                            }
                        }
                        .padding(.horizontal, 6)
                        .padding(.vertical, 3)
                        .background(AppTheme.insetBackground, in: Capsule())
                    }
                }
            }
        }
        .padding(.vertical, 2)
    }

    private func colorForKeyStatus(_ key: JasnaKeyStatus) -> Color {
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

    private func submitAddSingle() async {
        let code = newCode.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !code.isEmpty else { return }
        savingSingle = true
        defer { savingSingle = false }
        do {
            let res = try await store.api.createJasnaKey(
                CreateJasnaKeyRequest(
                    name: newName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : newName.trimmingCharacters(in: .whitespacesAndNewlines),
                    licenseCode: code,
                    enabled: true,
                    notes: newNotes.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : newNotes.trimmingCharacters(in: .whitespacesAndNewlines),
                    maxSlots: newMaxSlots
                )
            )
            if let snap = res.snapshot {
                store.jasnaKeys = snap
            }
            newName = ""
            newCode = ""
            newNotes = ""
            newMaxSlots = 3
            showAddSingle = false
            store.showToast(.success, title: "已添加 Jasna Key", detail: res.key?.name)
        } catch {
            store.showToast(.error, title: "添加 Key 失败", detail: error.localizedDescription)
        }
    }

    private func submitBatchImport() async {
        let lines = batchLinesText
            .components(separatedBy: .newlines)
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty && !$0.hasPrefix("#") }

        let items: [CreateJasnaKeyRequest] = lines.map { line in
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
        guard !items.isEmpty else { return }

        importingBatch = true
        defer { importingBatch = false }
        do {
            let res = try await store.api.batchCreateJasnaKeys(items: items)
            if let snap = res.snapshot {
                store.jasnaKeys = snap
            }
            batchImportNote = "导入完成：新增 \(res.created)，重复 \(res.duplicates)，无效 \(res.invalid)"
            if res.created > 0 {
                batchLinesText = ""
            }
            store.showToast(res.created > 0 ? .success : .info, title: batchImportNote)
        } catch {
            store.showToast(.error, title: "批量导入失败", detail: error.localizedDescription)
        }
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
            store.showToast(.info, title: "Key「\(key.name)」可用额度已设为 \(maxSlots)/3")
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
            store.showToast(.info, title: "已删除 Key「\(key.name)」")
        } catch {
            store.showToast(.error, title: "删除 Key 失败", detail: error.localizedDescription)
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

    private func quickBind(key: JasnaKeyStatus, nodeKey: String) async {
        guard !nodeKey.isEmpty else { return }
        busyKeyId = key.id
        defer { busyKeyId = nil }
        do {
            _ = try await store.api.jasnaActivate(
                session: nodeKey,
                request: JasnaActivateRequest(keyId: key.id, licenseCode: nil, saveToManager: nil, keyName: nil)
            )
            await store.refreshJasnaKeys()
            await store.refreshTaskPool(refresh: true)
            store.showToast(.success, title: "Key「\(key.name)」已绑定节点")
        } catch {
            store.showToast(.error, title: "激活绑定失败", detail: error.localizedDescription)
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
            previewResponse = resp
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
            previewResponse = nil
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
            previewResponse = nil
            store.showToast(
                resp.failed == 0 ? .success : .warning,
                title: "批量激活完成：成功 \(resp.activated)，跳过 \(resp.skipped)，失败 \(resp.failed)"
            )
        } catch {
            store.showToast(.error, title: "批量激活失败", detail: error.localizedDescription)
        }
    }
}
