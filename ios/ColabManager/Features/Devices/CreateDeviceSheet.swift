import SwiftUI

struct CreateDeviceSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    var initialAccountId: String? = nil

    @State private var draft = ColabDeviceCreateDraft()
    @State private var submitting = false

    private var selectedAccount: AccountSummary? {
        store.enabledAccounts.first(where: { $0.id == draft.accountId })
    }

    private var isHardwareRestricted: Bool {
        HardwareEligibilitySummary.restrictionReason(for: draft.selectedPreset, account: selectedAccount) != nil ||
            (draft.highMem && HardwareEligibilitySummary.highMemRestrictionReason(for: draft.selectedPreset, account: selectedAccount) != nil)
    }

    var body: some View {
        NavigationStack {
            Form {
                ColabDeviceCreateFormSections(
                    draft: $draft,
                    accounts: store.enabledAccounts
                )
            }
            .navigationTitle(HardwarePreset.createColabDeviceLabel)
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
                    .disabled(submitting || isHardwareRestricted || draft.sessionName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || (!store.accounts.isEmpty && store.enabledAccounts.isEmpty))
                }
            }
            .onAppear {
                draft.syncDefaultAccount(from: store, explicitAccountId: initialAccountId)
            }
        }
    }

    private func submit() async {
        submitting = true
        defer { submitting = false }

        let req = draft.toRequest(accountsEmpty: store.accounts.isEmpty)
        do {
            let job = try await store.api.createSession(req)
            let detail = req.name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? job.title : req.name
            store.showToast(.info, title: "已提交创建任务", detail: detail)
            await store.refreshJobsOnly()
            dismiss()
        } catch {
            store.showToast(.error, title: "创建失败", detail: error.localizedDescription)
        }
    }
}
