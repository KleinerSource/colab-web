import SwiftUI

struct ServerProfilesView: View {
    @EnvironmentObject private var store: AppStore

    @State private var showAddSheet = false
    @State private var editingProfile: ServerProfile?

    var body: some View {
        List {
            Section("已保存服务器") {
                ForEach(store.profileStore.profiles) { profile in
                    let isActive = profile.id == store.profileStore.activeProfile?.id
                    HStack {
                        Button {
                            Task { await store.switchServer(profile) }
                        } label: {
                            HStack(spacing: 10) {
                                Image(systemName: isActive ? "checkmark.circle.fill" : "circle")
                                    .foregroundColor(isActive ? .accentColor : .secondary)
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(profile.name)
                                        .font(.subheadline.weight(.semibold))
                                        .foregroundColor(.primary)
                                    Text(profile.baseURL)
                                        .font(.caption.monospaced())
                                        .foregroundColor(.secondary)
                                }
                            }
                        }
                        Spacer()
                        Button("编辑") {
                            editingProfile = profile
                        }
                        .font(.caption)
                    }
                    .swipeActions(edge: .trailing) {
                        if store.profileStore.profiles.count > 1 {
                            Button(role: .destructive) {
                                store.profileStore.delete(profile.id)
                            } label: {
                                Label("删除", systemImage: "trash")
                            }
                            .tint(.red)
                        }
                    }
                }
            }

            Section {
                Button("断开并回到登录引导页", role: .destructive) {
                    store.disconnectToSetup()
                }
            }
        }
        .listStyle(.insetGrouped)
        .reliableRefreshable {
            await store.refreshAll()
        }
        .navigationTitle("服务器管理")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .navigationBarTrailing) {
                Button {
                    showAddSheet = true
                } label: {
                    Image(systemName: "plus")
                }
            }
        }
        .sheet(isPresented: $showAddSheet) {
            EditServerSheet(profile: nil)
                .environmentObject(store)
        }
        .sheet(item: $editingProfile) { p in
            EditServerSheet(profile: p)
                .environmentObject(store)
        }
    }
}

private struct EditServerSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    let profile: ServerProfile?

    @State private var name = ""
    @State private var baseURL = ""
    @State private var token = ""
    @State private var testing = false

    var body: some View {
        NavigationStack {
            Form {
                Section("服务器信息") {
                    TextField("名称", text: $name)
                    TextField("地址 (http://192.168.1.10:8787)", text: $baseURL)
                        .keyboardType(.URL)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    SecureField("访问令牌 (--token，可选)", text: $token)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                }
            }
            .navigationTitle(profile == nil ? "添加服务器" : "编辑服务器")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        Task { await saveAndConnect() }
                    } label: {
                        if testing { ProgressView() } else { Text("连接并保存") }
                    }
                    .disabled(testing || baseURL.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
            .onAppear {
                if let p = profile {
                    name = p.name
                    baseURL = p.baseURL
                    token = store.profileStore.token(for: p.id)
                }
            }
        }
    }

    private func saveAndConnect() async {
        testing = true
        defer { testing = false }
        let ok = await store.connect(name: name, baseURL: baseURL, token: token, existingProfileID: profile?.id)
        if ok {
            dismiss()
        } else if let err = store.connectionError {
            store.showToast(.error, title: "连接失败", detail: err)
        }
    }
}
