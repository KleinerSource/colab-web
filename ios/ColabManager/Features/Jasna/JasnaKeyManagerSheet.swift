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
    @State private var savingSingle = false

    @State private var batchLinesText = ""
    @State private var importingBatch = false
    @State private var batchImportNote = ""

    @State private var previewResponse: BatchActivateJasnaKeysResponse? = nil
    @State private var previewingBatchActivate = false
    @State private var runningBatchActivate = false

    @State private var busyKeyId: String? = nil
    @State private var unbindingPair: String? = nil
    @State private var bindTargetByKey: [String: String] = [:]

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
                actionsSection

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
        }
    }

    private var summarySection: some View {
        Section {
            LazyVGrid(columns: [GridItem(.flexible()), GridItem(.flexible())], spacing: 10) {
                summaryCard(
                    title: "已启用 Key",
                    value: "\(summary.enabledKeys) / \(summary.totalKeys)",
                    tint: .primary
                )
                summaryCard(
                    title: "全局并发进程",
                    value: "\(summary.activeProcesses) / \(summary.totalProcessCapacity)",
                    tint: .green
                )
                summaryCard(
                    title: "独立设备占用",
                    value: "\(summary.activeDevices) / \(summary.totalDeviceCapacity)",
                    tint: .blue
                )
                summaryCard(
                    title: "未激活在线节点",
                    value: "\(summary.unactivatedOnlineNodes) 台",
                    tint: summary.unactivatedOnlineNodes > 0 ? .orange : .secondary
                )
            }
            .padding(.vertical, 4)
        } footer: {
            Text("每个 Key 同时最多运行 3 个 Jasna 进程或绑定 3 台独立设备。激活码仅保存于服务端 0600 安全存储。")
        }
    }

    private func summaryCard(title: String, value: String, tint: Color) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(title)
                .font(.caption2)
                .foregroundColor(.secondary)
            Text(value)
                .font(.subheadline.weight(.bold).monospacedDigit())
                .foregroundColor(tint)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(10)
        .background(AppTheme.insetBackground, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
    }

    private var actionsSection: some View {
        Section("快速操作") {
            Button {
                withAnimation {
                    showAddSingle.toggle()
                    if showAddSingle { showBatchImport = false }
                }
            } label: {
                Label("添加单个 Jasna Key", systemImage: "plus.circle.fill")
            }

            Button {
                withAnimation {
                    showBatchImport.toggle()
                    if showBatchImport { showAddSingle = false }
                    batchImportNote = ""
                }
            } label: {
                Label("批量导入多行 Key", systemImage: "square.stack.3d.up")
            }

            Button {
                Task { await previewBatchActivate() }
            } label: {
                HStack {
                    Label("一键分配激活未激活节点 (\(unactivatedOnlineNodes.count))", systemImage: "bolt.fill")
                    Spacer()
                    if previewingBatchActivate {
                        ProgressView()
                    }
                }
            }
            .disabled(previewingBatchActivate || unactivatedOnlineNodes.isEmpty)
        }
    }

    private var addSingleSection: some View {
        Section("新增 Jasna Key") {
            TextField("Key 名称（可选，如 主号Key-1）", text: $newName)
            SecureField("Jasna 激活码 *", text: $newCode)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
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
                    Text("每行一个激活码，或使用「名称,激活码」格式")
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
        let maxSlots = max(1, key.maxSlots)
        let procProgress = min(1.0, Double(key.activeProcesses) / Double(maxSlots))
        let devProgress = min(1.0, Double(key.activeDevices) / Double(maxSlots))
        let boundKeysSet = Set(key.nodes.map(\.nodeKey))
        let bindCandidates = allNodes.filter { $0.online && $0.jasnaInstalled && !boundKeysSet.contains($0.nodeKey) }
        let selectedBind = bindTargetByKey[key.id] ?? ""
        let canDelete = key.activeProcesses == 0 && key.inFlightSlots == 0

        return VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Text(key.name)
                            .font(.subheadline.weight(.semibold))
                        StatusBadge(
                            text: key.statusLabel,
                            color: colorForKeyStatus(key),
                            compact: true
                        )
                    }
                    Text(key.maskedCode)
                        .font(.caption2.monospaced())
                        .foregroundColor(.secondary)
                }
                Spacer()
                Button {
                    Task { await toggleKeyEnabled(key) }
                } label: {
                    Image(systemName: key.enabled ? "power.circle.fill" : "power.circle")
                        .foregroundColor(key.enabled ? .green : .secondary)
                }
                .buttonStyle(.plain)
                .disabled(busyKeyId == key.id)

                Button(role: .destructive) {
                    Task { await deleteKey(key) }
                } label: {
                    Image(systemName: "trash")
                        .foregroundColor(canDelete ? .red : .secondary.opacity(0.4))
                }
                .buttonStyle(.plain)
                .disabled(!canDelete || busyKeyId == key.id)
            }

            VStack(spacing: 4) {
                HStack {
                    Text("并发进程 \(key.activeProcesses)/\(maxSlots)\(key.inFlightSlots > 0 ? " (+\(key.inFlightSlots))" : "")")
                    Spacer()
                    Text("独立设备 \(key.activeDevices)/\(maxSlots)")
                }
                .font(.caption2.monospacedDigit())
                .foregroundColor(.secondary)

                HStack(spacing: 8) {
                    ProgressView(value: procProgress)
                        .tint(key.activeProcesses >= maxSlots ? .red : .green)
                    ProgressView(value: devProgress)
                        .tint(key.activeDevices >= maxSlots ? .orange : .blue)
                }
            }

            if !key.nodes.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    ForEach(key.nodes) { u in
                        let pair = "\(key.id)::\(u.nodeKey)"
                        HStack(spacing: 6) {
                            Circle()
                                .fill(u.online ? Color.green : Color.secondary)
                                .frame(width: 6, height: 6)
                            Text(u.nodeName.isEmpty ? u.nodeKey : u.nodeName)
                                .font(.caption)
                                .lineLimit(1)
                            if u.activeProcesses > 0 {
                                Text("\(u.activeProcesses) 进程")
                                    .font(.caption2.monospaced())
                                    .foregroundColor(.green)
                            }
                            if let cd = u.cooldownUntil, !cd.isEmpty {
                                Text("冷却中")
                                    .font(.caption2)
                                    .foregroundColor(.orange)
                            }
                            Spacer()
                            if let act = u.activatedAt, !act.isEmpty {
                                Button("解绑") {
                                    Task { await unbindNode(keyId: key.id, nodeKey: u.nodeKey, nodeName: u.nodeName) }
                                }
                                .font(.caption2)
                                .foregroundColor(.red)
                                .disabled(unbindingPair == pair || u.activeProcesses > 0 || u.inFlightSlots > 0)
                            }
                        }
                    }
                }
                .padding(.top, 2)
            }

            if key.enabled && key.freeDeviceSlots > 0 && !bindCandidates.isEmpty {
                HStack(spacing: 8) {
                    Picker("绑定节点", selection: Binding(
                        get: { bindTargetByKey[key.id] ?? "" },
                        set: { bindTargetByKey[key.id] = $0 }
                    )) {
                        Text("选择节点激活绑定...").tag("")
                        ForEach(bindCandidates) { n in
                            Text("\(n.name)\(n.activated ? " (追加Key)" : "")").tag(n.nodeKey)
                        }
                    }
                    .labelsHidden()
                    .pickerStyle(.menu)

                    Spacer()

                    Button("激活绑定") {
                        Task { await quickBind(key: key, nodeKey: selectedBind) }
                    }
                    .font(.caption.weight(.semibold))
                    .buttonStyle(.borderedProminent)
                    .controlSize(.small)
                    .disabled(selectedBind.isEmpty || busyKeyId == key.id)
                }
                .padding(.top, 2)
            }
        }
        .padding(.vertical, 4)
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
                    notes: newNotes.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? nil : newNotes.trimmingCharacters(in: .whitespacesAndNewlines)
                )
            )
            if let snap = res.snapshot {
                store.jasnaKeys = snap
            }
            newName = ""
            newCode = ""
            newNotes = ""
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
            if let commaIdx = line.firstIndex(of: ",") {
                let left = String(line[..<commaIdx]).trimmingCharacters(in: .whitespacesAndNewlines)
                let right = String(line[line.index(after: commaIdx)...]).trimmingCharacters(in: .whitespacesAndNewlines)
                if !right.isEmpty {
                    return CreateJasnaKeyRequest(name: left.isEmpty ? nil : left, licenseCode: right, enabled: true, notes: nil)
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
            bindTargetByKey[key.id] = ""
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
