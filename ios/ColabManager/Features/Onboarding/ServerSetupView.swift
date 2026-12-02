import SwiftUI

struct ServerSetupView: View {
    @EnvironmentObject private var store: AppStore

    @State private var name = ""
    @State private var baseURL = ""
    @State private var token = ""
    @State private var selectedExistingID: UUID?

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    HStack(spacing: 14) {
                        ZStack {
                            RoundedRectangle(cornerRadius: 14, style: .continuous)
                                .fill(
                                    LinearGradient(
                                        colors: [Color(red: 0.98, green: 0.75, blue: 0.14), Color(red: 0.92, green: 0.35, blue: 0.05)],
                                        startPoint: .topLeading,
                                        endPoint: .bottomTrailing
                                    )
                                )
                                .frame(width: 52, height: 52)
                            Image(systemName: "bolt.fill")
                                .font(.title2.weight(.bold))
                                .foregroundColor(Color(red: 0.06, green: 0.09, blue: 0.16))
                        }
                        VStack(alignment: .leading, spacing: 3) {
                            Text("Jasna Studio")
                                .font(.title3.weight(.bold))
                            Text("连接您局域网或远程运行的 Jasna Studio 控制台")
                                .font(.caption)
                                .foregroundColor(.secondary)
                        }
                    }
                    .padding(.vertical, 6)
                }

                if !store.profileStore.profiles.isEmpty {
                    Section("已保存的服务器") {
                        ForEach(store.profileStore.profiles) { profile in
                            Button {
                                selectedExistingID = profile.id
                                name = profile.name
                                baseURL = profile.baseURL
                                token = store.profileStore.token(for: profile.id)
                            } label: {
                                HStack {
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(profile.name)
                                            .font(.subheadline.weight(.semibold))
                                            .foregroundColor(.primary)
                                        Text(profile.baseURL)
                                            .font(.caption.monospaced())
                                            .foregroundColor(.secondary)
                                    }
                                    Spacer()
                                    if selectedExistingID == profile.id {
                                        Image(systemName: "checkmark.circle.fill")
                                            .foregroundColor(.accentColor)
                                    }
                                }
                            }
                        }
                    }
                }

                Section {
                    TextField("服务器名称（如：家里主机）", text: $name)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField("服务地址 (如 http://192.168.1.10:8787)", text: $baseURL)
                        .keyboardType(.URL)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    SecureField("访问令牌 --token（未开启鉴权可留空）", text: $token)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                } header: {
                    Text("连接配置")
                } footer: {
                    Text("Token 将加密保存在 iOS Keychain 中。建议在服务端使用 --addr 0.0.0.0:8787 --token <秘钥> 启动以允许局域网或 Tailscale 访问。")
                }

                if let err = store.connectionError, !err.isEmpty {
                    Section {
                        Label(err, systemImage: "exclamationmark.triangle.fill")
                            .font(.caption)
                            .foregroundColor(.red)
                    }
                }

                Section {
                    Button {
                        Task {
                            await store.connect(
                                name: name,
                                baseURL: baseURL,
                                token: token,
                                existingProfileID: selectedExistingID
                            )
                        }
                    } label: {
                        HStack {
                            Spacer()
                            if store.isConnecting {
                                ProgressView()
                                    .padding(.trailing, 6)
                                Text("正在验证连接...")
                            } else {
                                Text("测试并连接")
                                    .fontWeight(.semibold)
                            }
                            Spacer()
                        }
                    }
                    .disabled(store.isConnecting || baseURL.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
            .navigationTitle("连接服务器")
            .onAppear {
                if baseURL.isEmpty, let active = store.profileStore.activeProfile {
                    selectedExistingID = active.id
                    name = active.name
                    baseURL = active.baseURL
                    token = store.profileStore.token(for: active.id)
                }
            }
        }
    }
}
