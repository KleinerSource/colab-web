import SwiftUI

struct CreateDeviceSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    var initialAccountId: String? = nil

    @State private var targetAccountId = "default"
    @State private var sessionName = "gpu-\(Int.random(in: 100...999))"
    @State private var category: HardwareCategory = .gpu
    @State private var selectedPresetID: String = "T4"
    @State private var highMem = false
    @State private var autoRetry = true
    @State private var retryIntervalSec = 20
    @State private var maxRetries = 0
    @State private var submitting = false
    @State private var createdJob: Job?

    private var filteredPresets: [HardwarePreset] {
        HardwarePreset.all.filter { $0.category == category }
    }

    private var selectedPreset: HardwarePreset {
        HardwarePreset.preset(for: selectedPresetID)
    }

    var body: some View {
        NavigationStack {
            Form {
                if !store.enabledAccounts.isEmpty {
                    Section("目标 Google 账号") {
                        Picker("所属账号", selection: $targetAccountId) {
                            ForEach(store.enabledAccounts) { acc in
                                HStack {
                                    Text(acc.name)
                                    if let bal = acc.balance {
                                        Text(String(format: "· %.1f CU", bal))
                                            .foregroundColor(.secondary)
                                    }
                                }
                                .tag(acc.id)
                            }
                        }
                    }
                }

                Section("设备标识") {
                    TextField("会话名称 (如 gpu-l4)", text: $sessionName)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                }

                Section {
                    Picker("硬件类别", selection: $category) {
                        ForEach(HardwareCategory.allCases) { cat in
                            Text(cat.rawValue).tag(cat)
                        }
                    }
                    .pickerStyle(.segmented)
                    .onChange(of: category) { newCat in
                        if let first = HardwarePreset.all.first(where: { $0.category == newCat }) {
                            selectedPresetID = first.id
                            if first.singleShape { highMem = false }
                        }
                    }

                    ForEach(filteredPresets) { preset in
                        Button {
                            selectedPresetID = preset.id
                            if preset.singleShape { highMem = false }
                            HapticManager.selection()
                        } label: {
                            HStack(alignment: .top, spacing: 10) {
                                Image(systemName: selectedPresetID == preset.id ? "checkmark.circle.fill" : "circle")
                                    .foregroundColor(selectedPresetID == preset.id ? .accentColor : .secondary)
                                    .padding(.top, 2)
                                VStack(alignment: .leading, spacing: 4) {
                                    HStack(spacing: 6) {
                                        Text(preset.label)
                                            .font(.subheadline.weight(.semibold))
                                            .foregroundColor(.primary)
                                        if let badge = preset.badge {
                                            StatusBadge(text: badge, color: .orange)
                                        }
                                        Spacer()
                                        Text(preset.rateLabel)
                                            .font(.caption.monospacedDigit())
                                            .foregroundColor(.accentColor)
                                    }
                                    Text(preset.realModel)
                                        .font(.caption)
                                        .foregroundColor(.secondary)
                                    Text(preset.vramOrMem)
                                        .font(.caption2)
                                        .foregroundColor(.secondary)
                                    Text(preset.desc)
                                        .font(.caption2)
                                        .foregroundColor(.secondary)
                                }
                            }
                            .padding(.vertical, 4)
                        }
                        .buttonStyle(.plain)
                    }
                } header: {
                    Text("硬件规格")
                } footer: {
                    Text(HardwarePreset.pricingDisclaimer)
                }

                Section("内存与抢卡策略") {
                    Toggle("高内存规格 (High-RAM)", isOn: $highMem)
                        .disabled(selectedPreset.singleShape)
                    if selectedPreset.singleShape {
                        Text("\(selectedPreset.label) 为固定单规格实例，无需单独开启 High-RAM。")
                            .font(.caption)
                            .foregroundColor(.secondary)
                    }

                    Toggle("配额不足时后台自动重试", isOn: $autoRetry)
                    if autoRetry {
                        Stepper("重试间隔：\(retryIntervalSec) 秒", value: $retryIntervalSec, in: 5...300, step: 5)
                        Stepper(
                            maxRetries == 0 ? "最大次数：无限重试" : "最大次数：\(maxRetries) 次",
                            value: $maxRetries,
                            in: 0...100
                        )
                    }
                }
            }
            .navigationTitle("新建 Colab 设备")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        Task { await submit() }
                    } label: {
                        if submitting {
                            ProgressView()
                        } else {
                            Text("创建")
                                .fontWeight(.semibold)
                        }
                    }
                    .disabled(submitting || sessionName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || (!store.accounts.isEmpty && store.enabledAccounts.isEmpty))
                }
            }
            .onAppear {
                let ready = store.readyColabAccounts
                let candidates = ready.isEmpty ? store.enabledAccounts : ready
                if let explicit = initialAccountId,
                   !explicit.isEmpty,
                   candidates.contains(where: { $0.id == explicit }) {
                    targetAccountId = explicit
                } else if store.selectedAccountFilter != "all",
                          candidates.contains(where: { $0.id == store.selectedAccountFilter }) {
                    targetAccountId = store.selectedAccountFilter
                } else if candidates.contains(where: { $0.id == store.defaultAccountId }) {
                    targetAccountId = store.defaultAccountId
                } else if let first = candidates.first {
                    targetAccountId = first.id
                }
            }
            .sheet(item: $createdJob, onDismiss: {
                dismiss()
            }) { job in
                JobLogSheet(jobId: job.id)
                    .environmentObject(store)
            }
        }
    }

    private func submit() async {
        submitting = true
        defer { submitting = false }

        let trimmed = sessionName.trimmingCharacters(in: .whitespacesAndNewlines)
        let req = CreateSessionRequest(
            accountId: store.accounts.isEmpty ? nil : targetAccountId,
            name: trimmed,
            gpu: selectedPreset.gpu,
            tpu: selectedPreset.tpu,
            highMem: selectedPreset.singleShape ? false : highMem,
            autoRetry: autoRetry,
            retryIntervalSec: retryIntervalSec,
            maxRetries: maxRetries
        )
        do {
            let job = try await store.api.createSession(req)
            store.showToast(.info, title: "已提交创建任务", detail: trimmed)
            await store.refreshJobsOnly()
            createdJob = job
        } catch {
            store.showToast(.error, title: "创建失败", detail: error.localizedDescription)
        }
    }
}
