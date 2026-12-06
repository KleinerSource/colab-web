import SwiftUI
import UIKit

private struct RcloneProviderPreset: Identifiable {
    struct FieldSpec: Identifiable {
        var id: String { key }
        let key: String
        let label: String
        let placeholder: String
        let isPassword: Bool
        let isMultiline: Bool
        let isAdvanced: Bool
        let defaultValue: String
        let options: [String]

        init(
            key: String,
            label: String,
            placeholder: String,
            isPassword: Bool = false,
            isMultiline: Bool = false,
            isAdvanced: Bool = false,
            defaultValue: String = "",
            options: [String] = []
        ) {
            self.key = key
            self.label = label
            self.placeholder = placeholder
            self.isPassword = isPassword
            self.isMultiline = isMultiline
            self.isAdvanced = isAdvanced
            self.defaultValue = defaultValue
            self.options = options
        }
    }

    let id: String
    let category: String // oauth | object | protocol
    let type: String
    let provider: String?
    let label: String
    let defaultName: String
    let isOAuth: Bool
    let fields: [FieldSpec]

    static let all: [RcloneProviderPreset] = [
        RcloneProviderPreset(
            id: "drive",
            category: "oauth",
            type: "drive",
            provider: nil,
            label: "Google Drive",
            defaultName: "gdrive",
            isOAuth: true,
            fields: [
                FieldSpec(key: "scope", label: "Scope", placeholder: "drive", defaultValue: "drive", options: ["drive", "drive.file", "drive.readonly"]),
                FieldSpec(key: "root_folder_id", label: "Root Folder ID (可选)", placeholder: "留空默认根目录"),
                FieldSpec(key: "team_drive", label: "团队盘 ID (可选)", placeholder: "共享云端硬盘 ID（如有）"),
                FieldSpec(key: "client_id", label: "Client ID (可选)", placeholder: "Google OAuth Client ID", isAdvanced: true),
                FieldSpec(key: "client_secret", label: "Client Secret (可选)", placeholder: "Google OAuth Client Secret", isPassword: true, isAdvanced: true),
                FieldSpec(key: "token", label: "OAuth Token JSON", placeholder: "已有现成 Token JSON 时粘贴", isMultiline: true, isAdvanced: true)
            ]
        ),
        RcloneProviderPreset(
            id: "onedrive",
            category: "oauth",
            type: "onedrive",
            provider: nil,
            label: "OneDrive",
            defaultName: "onedrive",
            isOAuth: true,
            fields: [
                FieldSpec(key: "drive_type", label: "账号类型", placeholder: "personal", defaultValue: "personal", options: ["personal", "business", "documentLibrary"]),
                FieldSpec(key: "drive_id", label: "Drive ID (可选)", placeholder: "留空（授权后自动识别）"),
                FieldSpec(key: "client_id", label: "Client ID (可选)", placeholder: "Azure App Client ID", isAdvanced: true),
                FieldSpec(key: "client_secret", label: "Client Secret (可选)", placeholder: "Azure App Client Secret", isPassword: true, isAdvanced: true),
                FieldSpec(key: "token", label: "OAuth Token JSON", placeholder: "已有现成 Token JSON 时粘贴", isMultiline: true, isAdvanced: true)
            ]
        ),
        RcloneProviderPreset(
            id: "dropbox",
            category: "oauth",
            type: "dropbox",
            provider: nil,
            label: "Dropbox",
            defaultName: "dropbox",
            isOAuth: true,
            fields: [
                FieldSpec(key: "client_id", label: "App Key (可选)", placeholder: "Dropbox App Key", isAdvanced: true),
                FieldSpec(key: "client_secret", label: "App Secret (可选)", placeholder: "Dropbox App Secret", isPassword: true, isAdvanced: true),
                FieldSpec(key: "token", label: "OAuth Token JSON", placeholder: "已有现成 Token JSON 时粘贴", isMultiline: true, isAdvanced: true)
            ]
        ),
        RcloneProviderPreset(
            id: "box",
            category: "oauth",
            type: "box",
            provider: nil,
            label: "Box",
            defaultName: "box",
            isOAuth: true,
            fields: [
                FieldSpec(key: "client_id", label: "Client ID (可选)", placeholder: "Box Client ID", isAdvanced: true),
                FieldSpec(key: "client_secret", label: "Client Secret (可选)", placeholder: "Box Client Secret", isPassword: true, isAdvanced: true),
                FieldSpec(key: "token", label: "OAuth Token JSON", placeholder: "已有现成 Token JSON 时粘贴", isMultiline: true, isAdvanced: true)
            ]
        ),
        RcloneProviderPreset(
            id: "pcloud",
            category: "oauth",
            type: "pcloud",
            provider: nil,
            label: "pCloud",
            defaultName: "pcloud",
            isOAuth: true,
            fields: [
                FieldSpec(key: "hostname", label: "区域网关", placeholder: "api.pcloud.com", defaultValue: "api.pcloud.com", options: ["api.pcloud.com", "eapi.pcloud.com"]),
                FieldSpec(key: "client_id", label: "Client ID (可选)", placeholder: "pCloud Client ID", isAdvanced: true),
                FieldSpec(key: "client_secret", label: "Client Secret (可选)", placeholder: "pCloud Client Secret", isPassword: true, isAdvanced: true),
                FieldSpec(key: "token", label: "OAuth Token JSON", placeholder: "已有现成 Token JSON 时粘贴", isMultiline: true, isAdvanced: true)
            ]
        ),
        RcloneProviderPreset(
            id: "yandex",
            category: "oauth",
            type: "yandex",
            provider: nil,
            label: "Yandex Disk",
            defaultName: "yandex",
            isOAuth: true,
            fields: [
                FieldSpec(key: "client_id", label: "Client ID (可选)", placeholder: "Yandex Client ID", isAdvanced: true),
                FieldSpec(key: "client_secret", label: "Client Secret (可选)", placeholder: "Yandex Client Secret", isPassword: true, isAdvanced: true),
                FieldSpec(key: "token", label: "OAuth Token JSON", placeholder: "已有现成 Token JSON 时粘贴", isMultiline: true, isAdvanced: true)
            ]
        ),
        RcloneProviderPreset(
            id: "s3_r2",
            category: "object",
            type: "s3",
            provider: "Cloudflare",
            label: "Cloudflare R2",
            defaultName: "r2",
            isOAuth: false,
            fields: [
                FieldSpec(key: "access_key_id", label: "Access Key ID", placeholder: "R2 API Access Key ID"),
                FieldSpec(key: "secret_access_key", label: "Secret Access Key", placeholder: "R2 Secret Access Key", isPassword: true),
                FieldSpec(key: "endpoint", label: "Endpoint URL", placeholder: "https://<account_id>.r2.cloudflarestorage.com")
            ]
        ),
        RcloneProviderPreset(
            id: "s3_oss",
            category: "object",
            type: "s3",
            provider: "Alibaba",
            label: "阿里云 OSS",
            defaultName: "oss",
            isOAuth: false,
            fields: [
                FieldSpec(key: "access_key_id", label: "AccessKey ID", placeholder: "阿里云 AccessKey ID"),
                FieldSpec(key: "secret_access_key", label: "AccessKey Secret", placeholder: "阿里云 AccessKey Secret", isPassword: true),
                FieldSpec(key: "endpoint", label: "Endpoint", placeholder: "oss-cn-hangzhou.aliyuncs.com")
            ]
        ),
        RcloneProviderPreset(
            id: "s3_cos",
            category: "object",
            type: "s3",
            provider: "TencentCOS",
            label: "腾讯云 COS",
            defaultName: "cos",
            isOAuth: false,
            fields: [
                FieldSpec(key: "access_key_id", label: "SecretId", placeholder: "腾讯云 SecretId"),
                FieldSpec(key: "secret_access_key", label: "SecretKey", placeholder: "腾讯云 SecretKey", isPassword: true),
                FieldSpec(key: "endpoint", label: "Endpoint", placeholder: "cos.ap-shanghai.myqcloud.com")
            ]
        ),
        RcloneProviderPreset(
            id: "s3_aws",
            category: "object",
            type: "s3",
            provider: "AWS",
            label: "AWS S3 / MinIO",
            defaultName: "s3",
            isOAuth: false,
            fields: [
                FieldSpec(key: "access_key_id", label: "Access Key ID", placeholder: "Access Key"),
                FieldSpec(key: "secret_access_key", label: "Secret Access Key", placeholder: "Secret Key", isPassword: true),
                FieldSpec(key: "endpoint", label: "Endpoint (自建/MinIO 必填)", placeholder: "https://minio.example.com:9000"),
                FieldSpec(key: "region", label: "Region (可选)", placeholder: "us-east-1")
            ]
        ),
        RcloneProviderPreset(
            id: "b2",
            category: "object",
            type: "b2",
            provider: nil,
            label: "Backblaze B2",
            defaultName: "b2",
            isOAuth: false,
            fields: [
                FieldSpec(key: "account", label: "Account ID / keyID", placeholder: "Backblaze keyID"),
                FieldSpec(key: "key", label: "Application Key", placeholder: "Application Key", isPassword: true)
            ]
        ),
        RcloneProviderPreset(
            id: "webdav",
            category: "protocol",
            type: "webdav",
            provider: nil,
            label: "WebDAV / AList / 坚果云",
            defaultName: "alist",
            isOAuth: false,
            fields: [
                FieldSpec(key: "url", label: "WebDAV URL", placeholder: "https://alist.example.com/dav"),
                FieldSpec(key: "vendor", label: "服务端类型", placeholder: "other", defaultValue: "other", options: ["other", "nextcloud", "owncloud", "sharepoint"]),
                FieldSpec(key: "user", label: "用户名", placeholder: "用户名"),
                FieldSpec(key: "pass", label: "密码 (自动加密)", placeholder: "明文输入，后端自动 obscure", isPassword: true)
            ]
        ),
        RcloneProviderPreset(
            id: "sftp",
            category: "protocol",
            type: "sftp",
            provider: nil,
            label: "SFTP / SSH",
            defaultName: "sftp",
            isOAuth: false,
            fields: [
                FieldSpec(key: "host", label: "主机地址", placeholder: "192.168.1.100"),
                FieldSpec(key: "port", label: "端口", placeholder: "22", defaultValue: "22"),
                FieldSpec(key: "user", label: "用户名", placeholder: "root"),
                FieldSpec(key: "pass", label: "密码 (可选)", placeholder: "自动 obscure 加密", isPassword: true),
                FieldSpec(key: "key_file", label: "私钥路径 (可选)", placeholder: "/root/.ssh/id_ed25519")
            ]
        ),
        RcloneProviderPreset(
            id: "ftp",
            category: "protocol",
            type: "ftp",
            provider: nil,
            label: "FTP / FTPS",
            defaultName: "ftp",
            isOAuth: false,
            fields: [
                FieldSpec(key: "host", label: "主机地址", placeholder: "ftp.example.com"),
                FieldSpec(key: "port", label: "端口", placeholder: "21", defaultValue: "21"),
                FieldSpec(key: "user", label: "用户名", placeholder: "ftpuser"),
                FieldSpec(key: "pass", label: "密码", placeholder: "自动 obscure 加密", isPassword: true)
            ]
        ),
        RcloneProviderPreset(
            id: "smb",
            category: "protocol",
            type: "smb",
            provider: nil,
            label: "SMB / NAS",
            defaultName: "smb",
            isOAuth: false,
            fields: [
                FieldSpec(key: "host", label: "主机地址", placeholder: "192.168.1.20"),
                FieldSpec(key: "user", label: "用户名", placeholder: "nasuser"),
                FieldSpec(key: "pass", label: "密码", placeholder: "自动 obscure 加密", isPassword: true),
                FieldSpec(key: "domain", label: "域 (可选)", placeholder: "WORKGROUP")
            ]
        ),
        RcloneProviderPreset(
            id: "mega",
            category: "protocol",
            type: "mega",
            provider: nil,
            label: "MEGA",
            defaultName: "mega",
            isOAuth: false,
            fields: [
                FieldSpec(key: "user", label: "MEGA 邮箱", placeholder: "you@example.com"),
                FieldSpec(key: "pass", label: "密码", placeholder: "自动 obscure 加密", isPassword: true)
            ]
        ),
        RcloneProviderPreset(
            id: "pikpak",
            category: "protocol",
            type: "pikpak",
            provider: nil,
            label: "PikPak",
            defaultName: "pikpak",
            isOAuth: false,
            fields: [
                FieldSpec(key: "user", label: "PikPak 账号/邮箱", placeholder: "you@example.com"),
                FieldSpec(key: "pass", label: "密码", placeholder: "自动 obscure 加密", isPassword: true)
            ]
        )
    ]

    static func match(type: String, provider: String?) -> RcloneProviderPreset? {
        let t = type.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let pv = (provider ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if t == "s3" {
            switch pv {
            case "cloudflare": return all.first(where: { $0.id == "s3_r2" })
            case "alibaba": return all.first(where: { $0.id == "s3_oss" })
            case "tencentcos": return all.first(where: { $0.id == "s3_cos" })
            default: return all.first(where: { $0.id == "s3_aws" })
            }
        }
        return all.first(where: { $0.type.lowercased() == t })
    }

    static func isOAuthType(_ type: String) -> Bool {
        ["drive", "onedrive", "dropbox", "box", "pcloud", "yandex"].contains(type.lowercased())
    }
}

struct RcloneRemoteManagerSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    enum Tab: String, CaseIterable {
        case list = "已配置"
        case add = "添加云盘"
        case raw = "INI 编辑"
    }

    let session: String
    var initialTab: Tab = .list
    var onSelectRemote: ((String) -> Void)? = nil
    var onUpdated: ((NodeRcloneConfigResponse, String?) -> Void)? = nil

    @State private var tab: Tab = .list
    @State private var initializedTab = false
    @State private var cfg: NodeRcloneConfigResponse?
    @State private var loading = false
    @State private var saving = false

    @State private var testingRemote = ""
    @State private var testFeedback: [String: (ok: Bool, msg: String)] = [:]
    @State private var pendingDeleteRemote: String?

    @State private var editingOriginalName: String? = nil
    @State private var existingObscuredPass: String = ""
    @State private var extraFields: [String: String] = [:]

    @State private var selectedPresetID = "drive"
    @State private var remoteName = "gdrive"
    @State private var fieldValues: [String: String] = ["scope": "drive"]
    @State private var addTestFeedback: (ok: Bool, msg: String)?

    // Interactive OAuth state
    @State private var oauthStarting = false
    @State private var oauthCompleting = false
    @State private var oauthFlow: StartRcloneOAuthResponse?
    @State private var oauthCallbackURL = ""
    @State private var showAdvancedOAuth = false
    @State private var showManualToken = false

    @State private var rawText = ""
    @State private var clearAll = false

    private var preset: RcloneProviderPreset {
        RcloneProviderPreset.all.first(where: { $0.id == selectedPresetID }) ?? RcloneProviderPreset.all[0]
    }

    private var remoteDetails: [RcloneRemoteDetail] {
        if let dets = cfg?.remoteDetails, !dets.isEmpty {
            return dets
        }
        return (cfg?.remotes ?? []).map { rem in
            let norm = rem.hasSuffix(":") ? rem : "\(rem):"
            return RcloneRemoteDetail(name: norm, type: "", provider: nil, label: "rclone 云盘", fields: nil)
        }
    }

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                Picker("模式", selection: $tab) {
                    ForEach(Tab.allCases, id: \.self) { t in
                        Text(t.rawValue).tag(t)
                    }
                }
                .pickerStyle(.segmented)
                .padding(.horizontal, 12)
                .padding(.vertical, 8)

                Divider()

                switch tab {
                case .list:
                    listTab
                case .add:
                    addTab
                case .raw:
                    rawTab
                }
            }
            .navigationTitle("多云盘管理 (rclone)")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
                ToolbarItem(placement: .navigationBarTrailing) {
                    Button {
                        Task { await loadConfig() }
                    } label: {
                        Image(systemName: "arrow.clockwise")
                    }
                    .disabled(loading)
                }
            }
            .onAppear {
                if !initializedTab {
                    initializedTab = true
                    tab = initialTab
                }
            }
            .onDisappear {
                if let fid = oauthFlow?.flowId {
                    Task { await store.api.jasnaCancelRcloneOAuth(session: session, flowId: fid) }
                }
            }
            .task {
                await loadConfig()
            }
            .alert("移除云盘远端？", isPresented: Binding(get: { pendingDeleteRemote != nil }, set: { if !$0 { pendingDeleteRemote = nil } })) {
                Button("移除", role: .destructive) {
                    if let target = pendingDeleteRemote {
                        pendingDeleteRemote = nil
                        Task { await deleteRemote(target) }
                    }
                }
                Button("取消", role: .cancel) { pendingDeleteRemote = nil }
            } message: {
                Text("将从节点 rclone.conf 中删除 [\(pendingDeleteRemote ?? "")]，不会删除云盘内的文件。")
            }
        }
    }

    private var listTab: some View {
        List {
            if loading && cfg == nil {
                HStack(spacing: 8) {
                    ProgressView()
                    Text("正在读取节点云盘列表...")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            } else if remoteDetails.isEmpty {
                VStack(spacing: 10) {
                    Image(systemName: "externaldrive.badge.icloud")
                        .font(.largeTitle)
                        .foregroundStyle(.secondary)
                    Text("当前节点尚未配置云盘")
                        .font(.subheadline.weight(.semibold))
                    Text("支持 Google Drive、OneDrive、Dropbox 交互式登录授权，以及 Cloudflare R2、阿里云 OSS、WebDAV/AList、SFTP 等图形化配置。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                    Button("添加第一个云盘") {
                        tab = .add
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(.green)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 24)
            } else {
                ForEach(remoteDetails) { det in
                    VStack(alignment: .leading, spacing: 8) {
                        HStack(spacing: 8) {
                            Text(det.name)
                                .font(.subheadline.monospaced().weight(.bold))
                                .foregroundColor(.green)
                            StatusBadge(text: det.label, color: .blue, compact: true)
                            Spacer()
                            if testingRemote == det.name {
                                ProgressView()
                                    .controlSize(.small)
                            }
                        }

                        HStack(spacing: 6) {
                            if let onSelectRemote {
                                Button("浏览目录") {
                                    onSelectRemote(det.name)
                                    dismiss()
                                }
                                .font(.caption)
                                .buttonStyle(.borderedProminent)
                                .tint(.blue)
                            }
                            Button("编辑") {
                                startEditing(det, autoStartOAuth: false)
                            }
                            .font(.caption)
                            .buttonStyle(.bordered)

                            if RcloneProviderPreset.isOAuthType(det.type) {
                                Button("重连授权") {
                                    startEditing(det, autoStartOAuth: true)
                                }
                                .font(.caption)
                                .buttonStyle(.bordered)
                                .tint(.indigo)
                            }

                            Button("测试") {
                                Task { await testRemote(det.name) }
                            }
                            .font(.caption)
                            .buttonStyle(.bordered)
                            .disabled(testingRemote == det.name)

                            Spacer()

                            Button(role: .destructive) {
                                pendingDeleteRemote = det.name
                            } label: {
                                Image(systemName: "trash")
                                    .font(.caption)
                            }
                            .buttonStyle(.bordered)
                        }

                        if let fb = testFeedback[det.name] {
                            Text(fb.msg)
                                .font(.caption2)
                                .foregroundColor(fb.ok ? .green : .red)
                        }
                    }
                    .padding(.vertical, 4)
                }
            }
        }
    }

    private var addTab: some View {
        let standardFields = preset.fields.filter { !$0.isAdvanced && !(preset.isOAuth && $0.key == "token") }
        let advancedOAuthFields = preset.fields.filter { $0.isAdvanced && $0.key != "token" }
        let tokenSpec = preset.fields.first(where: { $0.key == "token" })

        return Form {
            if let orig = editingOriginalName {
                Section {
                    HStack {
                        Text("正在编辑远端 [\(orig)]")
                            .font(.caption.weight(.semibold))
                            .foregroundColor(.blue)
                        Spacer()
                        Button("取消编辑并新建") {
                            applyPresetDefaults(preset)
                        }
                        .font(.caption)
                    }
                }
            }

            Section("选择云盘类型") {
                Picker("云盘服务商", selection: $selectedPresetID) {
                    ForEach(RcloneProviderPreset.all) { p in
                        Text(p.label).tag(p.id)
                    }
                }
                .onChange(of: selectedPresetID) { nextID in
                    if let next = RcloneProviderPreset.all.first(where: { $0.id == nextID }) {
                        applyPresetDefaults(next)
                    }
                }

                HStack {
                    Text("远端别名")
                    TextField(preset.defaultName, text: $remoteName)
                        .font(.subheadline.monospaced())
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .multilineTextAlignment(.trailing)
                }
            }

            if !standardFields.isEmpty {
                Section(preset.isOAuth ? "常规参数" : "连接凭证参数") {
                    ForEach(standardFields) { field in
                        presetFieldRow(field)
                    }
                }
            }

            if preset.isOAuth {
                if !advancedOAuthFields.isEmpty {
                    Section {
                        DisclosureGroup("高级选项：自定义 Client ID / Secret", isExpanded: $showAdvancedOAuth) {
                            ForEach(advancedOAuthFields) { field in
                                presetFieldRow(field)
                            }
                        }
                    }
                }

                Section {
                    if let flow = oauthFlow {
                        VStack(alignment: .leading, spacing: 10) {
                            Text("第 2 步：在 Safari 中登录并允许访问，授权后浏览器会尝试跳转到 127.0.0.1（页面打不开属于正常现象），复制地址栏整串网址即可。")
                                .font(.caption)
                                .foregroundStyle(.secondary)

                            HStack(spacing: 8) {
                                Button {
                                    if let url = URL(string: flow.authUrl) {
                                        UIApplication.shared.open(url)
                                    }
                                } label: {
                                    Label("打开官方授权页", systemImage: "safari")
                                        .fontWeight(.semibold)
                                }
                                .buttonStyle(.borderedProminent)

                                Button {
                                    UIPasteboard.general.string = flow.authUrl
                                    store.showToast(.success, title: "已复制官方授权链接")
                                } label: {
                                    Label("复制链接", systemImage: "doc.on.doc")
                                }
                                .buttonStyle(.bordered)
                            }
                            .font(.caption)

                            Text("第 3 步：粘贴浏览器跳转后的回调网址")
                                .font(.caption.weight(.semibold))
                                .padding(.top, 4)

                            TextField("http://127.0.0.1:53682/?code=...", text: $oauthCallbackURL)
                                .font(.caption.monospaced())
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                                .textFieldStyle(.roundedBorder)

                            Button {
                                Task { await completeOAuthFlow() }
                            } label: {
                                HStack {
                                    if oauthCompleting { ProgressView().controlSize(.small) }
                                    Text(oauthCompleting ? "正在授权保存测试..." : "完成授权并保存测试")
                                        .fontWeight(.semibold)
                                }
                                .frame(maxWidth: .infinity)
                            }
                            .buttonStyle(.borderedProminent)
                            .tint(.green)
                            .disabled(oauthCompleting || oauthCallbackURL.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)

                            HStack {
                                Button("重新生成授权链接") {
                                    Task { await startOAuthFlow(presetOverride: nil, fieldsOverride: nil) }
                                }
                                .font(.caption)
                                .disabled(oauthStarting)

                                Spacer()

                                Button("取消本次授权", role: .destructive) {
                                    cancelActiveOAuth()
                                }
                                .font(.caption)
                            }
                        }
                        .padding(.vertical, 4)
                    } else {
                        Button {
                            Task { await startOAuthFlow(presetOverride: nil, fieldsOverride: nil) }
                        } label: {
                            HStack {
                                if oauthStarting { ProgressView().controlSize(.small) }
                                Label(oauthStarting ? "正在获取官方授权链接..." : "第 1 步：获取官方登录授权链接", systemImage: "person.badge.key.fill")
                                    .fontWeight(.semibold)
                            }
                            .frame(maxWidth: .infinity)
                        }
                        .buttonStyle(.borderedProminent)
                        .disabled(oauthStarting)
                    }
                } header: {
                    Text("交互式浏览器登录授权")
                }

                if editingOriginalName != nil, !(fieldValues["token"] ?? "").isEmpty {
                    Section {
                        Button {
                            Task { await savePreset(andTest: true) }
                        } label: {
                            HStack {
                                if saving { ProgressView().controlSize(.small) }
                                Text("仅保存参数修改（保留现有授权）")
                            }
                            .frame(maxWidth: .infinity)
                        }
                        .disabled(saving)
                    }
                }

                if let tokenSpec {
                    Section {
                        DisclosureGroup("已有现成 Token JSON？点此手动粘贴", isExpanded: $showManualToken) {
                            let tokBinding = Binding<String>(
                                get: { fieldValues["token"] ?? "" },
                                set: { fieldValues["token"] = $0 }
                            )
                            TextEditor(text: tokBinding)
                                .font(.caption.monospaced())
                                .frame(minHeight: 90)
                            Button("保存手动粘贴的 Token 并测试") {
                                Task { await savePreset(andTest: true) }
                            }
                            .disabled(saving)
                        }
                        .accessibilityLabel(tokenSpec.label)
                    }
                }
            } else {
                Section {
                    Button {
                        Task { await savePreset(andTest: true) }
                    } label: {
                        HStack {
                            if saving { ProgressView().controlSize(.small) }
                            Text(saving ? "保存并测试中..." : (editingOriginalName != nil ? "保存修改并测试" : "保存并测试连接"))
                                .fontWeight(.semibold)
                        }
                        .frame(maxWidth: .infinity)
                    }
                    .disabled(saving)

                    Button {
                        Task { await savePreset(andTest: false) }
                    } label: {
                        Text(editingOriginalName != nil ? "仅保存修改到节点" : "仅保存并同步到节点")
                            .frame(maxWidth: .infinity)
                    }
                    .disabled(saving)
                }
            }

            if let fb = addTestFeedback {
                Section("测试结果") {
                    Text(fb.msg)
                        .font(.caption)
                        .foregroundColor(fb.ok ? .green : .red)
                }
            }
        }
    }

    @ViewBuilder
    private func presetFieldRow(_ field: RcloneProviderPreset.FieldSpec) -> some View {
        let binding = Binding<String>(
            get: { fieldValues[field.key] ?? field.defaultValue ?? "" },
            set: { fieldValues[field.key] = $0 }
        )
        let isMaskedPassEdit = editingOriginalName != nil && field.key == "pass" && !existingObscuredPass.isEmpty
        if !field.options.isEmpty {
            Picker(field.label, selection: binding) {
                ForEach(field.options, id: \.self) { opt in
                    Text(opt).tag(opt)
                }
            }
        } else if field.isMultiline {
            VStack(alignment: .leading, spacing: 4) {
                Text(field.label)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                TextEditor(text: binding)
                    .font(.caption.monospaced())
                    .frame(minHeight: 110)
            }
        } else if field.isPassword {
            SecureField(isMaskedPassEdit ? "\(field.label)（留空保留原密码）" : field.label, text: binding)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
        } else {
            TextField(field.label, text: binding)
                .font(.subheadline.monospaced())
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
        }
    }

    private var rawTab: some View {
        Form {
            Section("完整 rclone.conf INI 内容") {
                TextEditor(text: $rawText)
                    .font(.caption.monospaced())
                    .frame(minHeight: 240)
                Toggle("清空当前节点磁盘上的 rclone.conf", isOn: $clearAll)
                    .tint(.red)
            }
            Section {
                Button(saving ? "保存中..." : "保存到节点") {
                    Task { await saveRaw() }
                }
                .frame(maxWidth: .infinity)
                .disabled(saving)
            }
        }
    }

    private func cancelActiveOAuth() {
        if let fid = oauthFlow?.flowId {
            Task { await store.api.jasnaCancelRcloneOAuth(session: session, flowId: fid) }
        }
        oauthFlow = nil
        oauthCallbackURL = ""
    }

    private func applyPresetDefaults(_ p: RcloneProviderPreset) {
        cancelActiveOAuth()
        editingOriginalName = nil
        existingObscuredPass = ""
        extraFields = [:]
        showAdvancedOAuth = false
        showManualToken = false
        addTestFeedback = nil

        let existing = Set(remoteDetails.map { $0.name.replacingOccurrences(of: ":", with: "").lowercased() })
        var name = p.defaultName
        if existing.contains(name.lowercased()) {
            var i = 2
            while existing.contains("\(p.defaultName)\(i)".lowercased()) {
                i += 1
            }
            name = "\(p.defaultName)\(i)"
        }
        remoteName = name
        var defaults: [String: String] = [:]
        for f in p.fields where !f.defaultValue.isEmpty {
            defaults[f.key] = f.defaultValue
        }
        fieldValues = defaults
    }

    private func startEditing(_ det: RcloneRemoteDetail, autoStartOAuth: Bool) {
        let cleanName = det.name.replacingOccurrences(of: ":", with: "")
        let rawFields = det.fields ?? [:]
        guard let matched = RcloneProviderPreset.match(type: det.type, provider: det.provider ?? rawFields["provider"]) else {
            tab = .raw
            store.showToast(.info, title: "远端 \(det.name) 请在 INI 模式编辑")
            return
        }

        cancelActiveOAuth()
        editingOriginalName = cleanName
        selectedPresetID = matched.id
        remoteName = cleanName
        addTestFeedback = nil

        let knownKeys = Set(matched.fields.map { $0.key })
        var nextValues: [String: String] = [:]
        for f in matched.fields {
            if f.key == "pass" {
                nextValues["pass"] = ""
            } else if let val = rawFields[f.key] {
                nextValues[f.key] = val
            } else if !f.defaultValue.isEmpty {
                nextValues[f.key] = f.defaultValue
            }
        }
        fieldValues = nextValues
        existingObscuredPass = rawFields["pass"] ?? ""
        showAdvancedOAuth = !(rawFields["client_id"] ?? "").isEmpty || !(rawFields["client_secret"] ?? "").isEmpty
        showManualToken = false

        var nextExtra: [String: String] = [:]
        for (k, v) in rawFields {
            if k == "type" || k == "pass" || knownKeys.contains(k) { continue }
            if matched.provider != nil && k == "provider" { continue }
            nextExtra[k] = v
        }
        extraFields = nextExtra
        tab = .add

        if autoStartOAuth && matched.isOAuth {
            Task { await startOAuthFlow(presetOverride: matched, fieldsOverride: nextValues) }
        }
    }

    private func startOAuthFlow(presetOverride: RcloneProviderPreset?, fieldsOverride: [String: String]?) async {
        let targetPreset = presetOverride ?? preset
        let sourceFields = fieldsOverride ?? fieldValues
        oauthStarting = true
        addTestFeedback = nil
        oauthCallbackURL = ""
        defer { oauthStarting = false }
        do {
            let req = StartRcloneOAuthRequest(
                type: targetPreset.type,
                clientId: sourceFields["client_id"]?.trimmingCharacters(in: .whitespacesAndNewlines).nilIfEmpty,
                clientSecret: sourceFields["client_secret"]?.trimmingCharacters(in: .whitespacesAndNewlines).nilIfEmpty,
                scope: sourceFields["scope"]?.trimmingCharacters(in: .whitespacesAndNewlines).nilIfEmpty,
                hostname: sourceFields["hostname"]?.trimmingCharacters(in: .whitespacesAndNewlines).nilIfEmpty
            )
            let res = try await store.api.jasnaStartRcloneOAuth(session: session, payload: req)
            oauthFlow = res
            store.showToast(.success, title: "已生成官方授权链接", detail: "请打开 Safari 完成登录后复制回调网址")
        } catch {
            addTestFeedback = (false, error.localizedDescription)
            store.showToast(.error, title: "获取官方授权链接失败", detail: error.localizedDescription)
        }
    }

    private func completeOAuthFlow() async {
        let cleanName = remoteName.trimmingCharacters(in: .whitespacesAndNewlines)
            .trimmingCharacters(in: CharacterSet(charactersIn: ":"))
        guard !cleanName.isEmpty else {
            store.showToast(.error, title: "请输入远端别名")
            return
        }
        guard let flow = oauthFlow else {
            store.showToast(.error, title: "请先获取官方授权链接")
            return
        }
        var merged = extraFields
        for (k, v) in fieldValues where k != "token" {
            let trimmed = v.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty { merged[k] = trimmed }
        }
        oauthCompleting = true
        addTestFeedback = nil
        defer { oauthCompleting = false }
        do {
            let req = CompleteRcloneOAuthRequest(
                flowId: flow.flowId,
                callbackUrl: oauthCallbackURL.trimmingCharacters(in: .whitespacesAndNewlines),
                originalName: editingOriginalName,
                name: cleanName,
                type: preset.type,
                provider: preset.provider,
                fields: merged,
                test: true
            )
            let res = try await store.api.jasnaCompleteRcloneOAuth(session: session, payload: req)
            cfg = res.config
            rawText = res.config.content
            oauthFlow = nil
            oauthCallbackURL = ""
            editingOriginalName = nil
            extraFields = [:]
            onUpdated?(res.config, res.remote)
            let fbMsg = res.testMessage ?? (res.testOk ? "OAuth 授权并测试通过" : "配置已保存")
            addTestFeedback = (res.testOk, fbMsg)
            testFeedback[res.remote] = (res.testOk, fbMsg)
            store.showToast(res.testOk ? .success : .info, title: "\(res.remote) 授权配置完成", detail: fbMsg)
            if res.testOk {
                dismiss()
            }
        } catch {
            addTestFeedback = (false, error.localizedDescription)
            store.showToast(.error, title: "完成授权失败", detail: error.localizedDescription)
        }
    }

    private func loadConfig() async {
        guard !session.isEmpty else { return }
        loading = true
        defer { loading = false }
        do {
            let res = try await store.api.jasnaRcloneConfig(session: session)
            cfg = res
            rawText = res.content
            clearAll = false
        } catch {
            store.showToast(.error, title: "读取 rclone.conf 失败", detail: error.localizedDescription)
        }
    }

    private func testRemote(_ remote: String) async {
        testingRemote = remote
        defer { testingRemote = "" }
        do {
            let res = try await store.api.jasnaTestRcloneRemote(session: session, target: remote)
            testFeedback[remote] = (res.ok, res.message)
        } catch {
            testFeedback[remote] = (false, error.localizedDescription)
        }
    }

    private func deleteRemote(_ remote: String) async {
        do {
            let updated = try await store.api.jasnaDeleteRcloneRemote(session: session, remote: remote)
            cfg = updated
            rawText = updated.content
            onUpdated?(updated, nil)
            store.showToast(.success, title: "已移除远端 \(remote)")
        } catch {
            store.showToast(.error, title: "移除远端失败", detail: error.localizedDescription)
        }
    }

    private func savePreset(andTest: Bool) async {
        let cleanName = remoteName.trimmingCharacters(in: .whitespacesAndNewlines)
            .trimmingCharacters(in: CharacterSet(charactersIn: ":"))
        guard !cleanName.isEmpty else {
            store.showToast(.error, title: "请输入远端别名")
            return
        }
        var merged = extraFields
        for (k, v) in fieldValues where !v.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            merged[k] = v
        }
        if !existingObscuredPass.isEmpty && (merged["pass"] ?? "").isEmpty {
            merged["pass"] = existingObscuredPass
            merged["_pass_is_obscured"] = "true"
        }

        saving = true
        addTestFeedback = nil
        defer { saving = false }
        do {
            let req = UpsertRcloneRemoteRequest(
                originalName: editingOriginalName,
                name: cleanName,
                type: preset.type,
                provider: preset.provider,
                fields: merged
            )
            let res = try await store.api.jasnaUpsertRcloneRemote(session: session, payload: req)
            let wasEditing = editingOriginalName != nil
            cfg = res.config
            rawText = res.config.content
            editingOriginalName = nil
            existingObscuredPass = ""
            extraFields = [:]
            onUpdated?(res.config, res.remote)
            if andTest {
                let test = try await store.api.jasnaTestRcloneRemote(session: session, target: res.remote)
                addTestFeedback = (test.ok, test.message)
                testFeedback[res.remote] = (test.ok, test.message)
                store.showToast(
                    test.ok ? .success : .info,
                    title: test.ok
                        ? "\(wasEditing ? "已更新" : "已保存")云盘 \(res.remote) 并测试通过"
                        : "\(res.remote) 已保存，连通性待确认",
                    detail: test.message
                )
                if test.ok {
                    dismiss()
                }
            } else {
                store.showToast(.success, title: wasEditing ? "已更新云盘 \(res.remote)" : "已保存云盘 \(res.remote)")
                dismiss()
            }
        } catch {
            addTestFeedback = (false, error.localizedDescription)
            store.showToast(.error, title: "保存云盘失败", detail: error.localizedDescription)
        }
    }

    private func saveRaw() async {
        let wasClearAll = clearAll
        saving = true
        defer { saving = false }
        do {
            let updated = try await store.api.jasnaSaveRcloneConfig(
                session: session,
                content: wasClearAll ? "" : rawText,
                clear: wasClearAll
            )
            cfg = updated
            rawText = updated.content
            clearAll = false
            onUpdated?(updated, updated.remotes?.first)
            store.showToast(.success, title: wasClearAll ? "已清空 rclone.conf" : "已保存 rclone.conf")
            if !wasClearAll {
                dismiss()
            } else {
                tab = .list
            }
        } catch {
            store.showToast(.error, title: "保存失败", detail: error.localizedDescription)
        }
    }
}

private extension String {
    var nilIfEmpty: String? {
        isEmpty ? nil : self
    }
}
