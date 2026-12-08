import SwiftUI

struct EditAccountSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    let account: AccountSummary

    @State private var name: String
    @State private var color: String
    @State private var enabled: Bool
    @State private var alertLowBalanceText: String
    @State private var proxyDraft: ProxyDraft
    @State private var notes: String
    @State private var dispatchMinMinutes: [String: Int]
    @State private var autoReleaseDevices: [String: Bool]

    @State private var saving: Bool = false
    @State private var saveError: String?

    init(account: AccountSummary) {
        self.account = account
        _name = State(initialValue: account.name)
        _color = State(initialValue: account.color)
        _enabled = State(initialValue: account.enabled)
        if let low = account.alertLowBalance {
            _alertLowBalanceText = State(initialValue: String(low))
        } else {
            _alertLowBalanceText = State(initialValue: "")
        }

        var draft = ProxyDraft()
        draft.sync(
            httpProxy: account.httpProxy ?? "",
            httpsProxy: account.httpsProxy ?? "",
            noProxy: account.noProxy ?? ""
        )
        _proxyDraft = State(initialValue: draft)
        _notes = State(initialValue: account.notes ?? "")
        _dispatchMinMinutes = State(initialValue: account.colabDispatchMinRemainingMinutes)
        _autoReleaseDevices = State(initialValue: account.colabAutoReleaseIdleDevices)
    }

    private var accountMaxRuntimeHours: Double {
        SessionRuntimeStats.maxRuntimeHours(
            for: account.subscriptionTier,
            proHours: store.colabRuntimeHoursPro,
            proPlusHours: store.colabRuntimeHoursProPlus
        )
    }

    private var accountMaxRuntimeMinutes: Int {
        Int((accountMaxRuntimeHours * 60.0).rounded())
    }

    private func updateDeviceMinutes(_ deviceType: String, hours: Int, minutes: Int) {
        let safeH = max(0, min(Int(SessionRuntimeStats.maxColabRuntimeHours), hours))
        let safeM = safeH >= Int(SessionRuntimeStats.maxColabRuntimeHours) ? 0 : max(0, min(59, minutes))
        let total = safeH * 60 + safeM
        if total <= 0 {
            dispatchMinMinutes.removeValue(forKey: deviceType)
            autoReleaseDevices.removeValue(forKey: deviceType)
        } else {
            dispatchMinMinutes[deviceType] = total
        }
    }

    @ViewBuilder
    private func dispatchPolicyRow(id: String, subtitle: String) -> some View {
        let totalMins = max(0, dispatchMinMinutes[id] ?? 0)
        let hoursPart = min(Int(SessionRuntimeStats.maxColabRuntimeHours), totalMins / 60)
        let minsPart = hoursPart >= Int(SessionRuntimeStats.maxColabRuntimeHours) ? 0 : (totalMins % 60)
        let hasLimit = totalMins > 0
        let autoReleaseOn = hasLimit && (autoReleaseDevices[id] ?? false)
        let exceedsCap = hasLimit && totalMins >= accountMaxRuntimeMinutes

        let hoursBinding = Binding<Int>(
            get: { hoursPart },
            set: { nextH in
                updateDeviceMinutes(id, hours: nextH, minutes: minsPart)
            }
        )
        let minutesBinding = Binding<Int>(
            get: { minsPart },
            set: { nextM in
                updateDeviceMinutes(id, hours: hoursPart, minutes: nextM)
            }
        )
        let autoReleaseBinding = Binding<Bool>(
            get: { autoReleaseOn },
            set: { next in
                if next && hasLimit {
                    autoReleaseDevices[id] = true
                } else {
                    autoReleaseDevices.removeValue(forKey: id)
                }
            }
        )

        VStack(alignment: .leading, spacing: 8) {
            HStack {
                VStack(alignment: .leading, spacing: 1) {
                    Text(id)
                        .font(.subheadline.weight(.semibold).monospaced())
                    Text(subtitle)
                        .font(.caption2)
                        .foregroundColor(.secondary)
                }
                Spacer()
                Text(hasLimit ? "< \(SessionRuntimeStats.formatMinutesCN(totalMins)) 停发" : "不限制")
                    .font(.caption.monospacedDigit())
                    .foregroundColor(exceedsCap ? .red : (hasLimit ? .orange : .secondary))
                if hasLimit {
                    Button("清空") {
                        updateDeviceMinutes(id, hours: 0, minutes: 0)
                    }
                    .font(.caption2)
                    .foregroundColor(.red)
                    .buttonStyle(.borderless)
                }
            }

            HStack(spacing: 12) {
                Picker("小时", selection: hoursBinding) {
                    ForEach(0...Int(SessionRuntimeStats.maxColabRuntimeHours), id: \.self) { h in
                        Text("\(h) 时").tag(h)
                    }
                }
                .pickerStyle(.menu)
                .labelsHidden()

                Picker("分钟", selection: minutesBinding) {
                    ForEach(0..<60, id: \.self) { m in
                        Text("\(m) 分").tag(m)
                    }
                }
                .pickerStyle(.menu)
                .labelsHidden()
                .disabled(hoursPart >= Int(SessionRuntimeStats.maxColabRuntimeHours))

                Spacer()
            }

            if exceedsCap {
                Label(
                    "已达该账号回收上限（\(SessionRuntimeStats.formatMinutesCN(accountMaxRuntimeMinutes))），创建后将立即停发\(autoReleaseOn ? "并自动释放" : "")",
                    systemImage: "exclamationmark.triangle.fill"
                )
                .font(.caption2)
                .foregroundColor(.red)
            }

            Toggle(isOn: autoReleaseBinding) {
                VStack(alignment: .leading, spacing: 1) {
                    Text("空闲自动释放")
                        .font(.caption.weight(.medium))
                    Text(hasLimit ? "剩余低于 \(SessionRuntimeStats.formatMinutesCN(totalMins)) 且空闲时释放" : "需先设置停发时长")
                        .font(.caption2)
                        .foregroundColor(.secondary)
                }
            }
            .disabled(!hasLimit)
            .opacity(hasLimit ? 1.0 : 0.5)
        }
        .padding(.vertical, 2)
    }

    var body: some View {
        NavigationStack {
            Form {
                if let saveError, !saveError.isEmpty {
                    Section {
                        Label(saveError, systemImage: "exclamationmark.triangle.fill")
                            .font(.caption)
                            .foregroundColor(.red)
                    }
                }

                Section("基本设置") {
                    TextField("显示名称", text: $name)
                    Toggle("启用该账号", isOn: $enabled)
                    TextField("低配额告警阈值 (CU，留空使用全局)", text: $alertLowBalanceText)
                        .keyboardType(.decimalPad)
                    AccountColorPickerView(selection: $color, title: "标签色标")
                    TextField("备注", text: $notes)
                }

                Section {
                    ForEach(SessionRuntimeStats.colabDispatchLimitDeviceTypes, id: \.id) { item in
                        dispatchPolicyRow(id: item.id, subtitle: item.subtitle)
                    }
                } header: {
                    HStack {
                        Text("任务派发下限与空闲自动释放")
                        Spacer()
                        Text("参考上限 \(SessionRuntimeStats.formatMinutesCN(accountMaxRuntimeMinutes))")
                            .font(.caption2)
                            .foregroundColor(.secondary)
                    }
                } footer: {
                    Text("仅作用于当前账号（最小精度 1 分钟，0 时 0 分表示不限制）。开启「空闲自动释放」后，该账号下完全空闲且低于设定阈值的设备将被自动释放。")
                }

                Section {
                    ProxyConfigSectionContent(
                        draft: $proxyDraft,
                        noneLabel: "继承全局代理"
                    ) { http, https in
                        try await store.api.testAccountProxy(
                            id: account.id,
                            payload: ProxyTestRequest(httpProxy: http, httpsProxy: https)
                        )
                    }
                } header: {
                    Text("代理配置（留空继承全局代理）")
                }
            }
            .navigationTitle("编辑账号")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        Task { await save() }
                    } label: {
                        if saving {
                            ProgressView()
                        } else {
                            Text("保存").fontWeight(.semibold)
                        }
                    }
                    .disabled(saving || name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
        }
    }

    private func save() async {
        saveError = nil
        let pair: (http: String, https: String)
        do {
            pair = try proxyDraft.buildPair()
        } catch {
            saveError = error.localizedDescription
            store.showToast(.error, title: "代理配置无效", detail: error.localizedDescription)
            return
        }

        let trimmedLow = alertLowBalanceText.trimmingCharacters(in: .whitespacesAndNewlines)
        var parsedLow: Double?
        if !trimmedLow.isEmpty {
            guard let val = Double(trimmedLow), val >= 0 else {
                let msg = "请输入有效的非负数值作为低配额告警阈值"
                saveError = msg
                store.showToast(.error, title: "低配额阈值无效", detail: msg)
                return
            }
            parsedLow = val
        }

        saving = true
        defer { saving = false }

        var req = UpdateAccountRequest()
        req.name = name.trimmingCharacters(in: .whitespacesAndNewlines)
        req.color = color
        req.enabled = enabled
        req.httpProxy = pair.http
        req.httpsProxy = pair.https
        req.noProxy = proxyDraft.trimmedNoProxy
        req.notes = notes.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmedLow.isEmpty {
            req.clearAlertLowBalance = true
        } else if let val = parsedLow {
            req.alertLowBalance = val
        }
        var cleanDispatchLimits: [String: Int] = [:]
        for (k, v) in dispatchMinMinutes where v > 0 {
            cleanDispatchLimits[k] = min(SessionRuntimeStats.maxColabRuntimeMinutes, v)
        }
        var cleanAutoRelease: [String: Bool] = [:]
        for (k, enabledFlag) in autoReleaseDevices where enabledFlag && (cleanDispatchLimits[k] ?? 0) > 0 {
            cleanAutoRelease[k] = true
        }
        req.colabDispatchMinRemainingMinutes = cleanDispatchLimits
        req.colabAutoReleaseIdleDevices = cleanAutoRelease
        req.clearJasnaOverride = true
        req.clearRcloneConfig = true

        do {
            let updated = try await store.api.updateAccount(id: account.id, payload: req)
            await store.refreshAll()
            store.showToast(.success, title: "已保存账号设置", detail: updated.name)
            dismiss()
        } catch {
            saveError = error.localizedDescription
            store.showToast(.error, title: "保存失败", detail: error.localizedDescription)
        }
    }
}
