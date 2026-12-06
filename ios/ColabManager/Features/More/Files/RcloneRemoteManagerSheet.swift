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
        let defaultValue: String
        let options: [String]

        init(
            key: String,
            label: String,
            placeholder: String,
            isPassword: Bool = false,
            isMultiline: Bool = false,
            defaultValue: String = "",
            options: [String] = []
        ) {
            self.key = key
            self.label = label
            self.placeholder = placeholder
            self.isPassword = isPassword
            self.isMultiline = isMultiline
            self.defaultValue = defaultValue
            self.options = options
        }
    }

    let id: String
    let type: String
    let provider: String?
    let label: String
    let defaultName: String
    let authorizeCmd: String?
    let fields: [FieldSpec]

    static let all: [RcloneProviderPreset] = [
        RcloneProviderPreset(
            id: "onedrive",
            type: "onedrive",
            provider: nil,
            label: "OneDrive",
            defaultName: "onedrive",
            authorizeCmd: "rclone authorize \"onedrive\"",
            fields: [
                FieldSpec(key: "token", label: "OAuth Token JSON", placeholder: "粘贴 rclone authorize \"onedrive\" 输出的 JSON", isMultiline: true),
                FieldSpec(key: "drive_type", label: "账号类型", placeholder: "personal", defaultValue: "personal", options: ["personal", "business", "documentLibrary"]),
                FieldSpec(key: "drive_id", label: "Drive ID (可选)", placeholder: "留空自动或按需填写")
            ]
        ),
        RcloneProviderPreset(
            id: "drive",
            type: "drive",
            provider: nil,
            label: "Google Drive",
            defaultName: "gdrive",
            authorizeCmd: "rclone authorize \"drive\"",
            fields: [
                FieldSpec(key: "token", label: "OAuth Token JSON", placeholder: "粘贴 rclone authorize \"drive\" 输出的 JSON", isMultiline: true),
                FieldSpec(key: "scope", label: "Scope", placeholder: "drive", defaultValue: "drive", options: ["drive", "drive.file", "drive.readonly"]),
                FieldSpec(key: "root_folder_id", label: "Root Folder ID (可选)", placeholder: "留空默认根目录")
            ]
        ),
        RcloneProviderPreset(
            id: "dropbox",
            type: "dropbox",
            provider: nil,
            label: "Dropbox",
            defaultName: "dropbox",
            authorizeCmd: "rclone authorize \"dropbox\"",
            fields: [
                FieldSpec(key: "token", label: "OAuth Token JSON", placeholder: "粘贴 rclone authorize \"dropbox\" 输出的 JSON", isMultiline: true)
            ]
        ),
        RcloneProviderPreset(
            id: "s3_r2",
            type: "s3",
            provider: "Cloudflare",
            label: "Cloudflare R2",
            defaultName: "r2",
            authorizeCmd: nil,
            fields: [
                FieldSpec(key: "access_key_id", label: "Access Key ID", placeholder: "R2 API Access Key ID"),
                FieldSpec(key: "secret_access_key", label: "Secret Access Key", placeholder: "R2 Secret Access Key", isPassword: true),
                FieldSpec(key: "endpoint", label: "Endpoint URL", placeholder: "https://<account_id>.r2.cloudflarestorage.com")
            ]
        ),
        RcloneProviderPreset(
            id: "s3_oss",
            type: "s3",
            provider: "Alibaba",
            label: "阿里云 OSS",
            defaultName: "oss",
            authorizeCmd: nil,
            fields: [
                FieldSpec(key: "access_key_id", label: "AccessKey ID", placeholder: "阿里云 AccessKey ID"),
                FieldSpec(key: "secret_access_key", label: "AccessKey Secret", placeholder: "阿里云 AccessKey Secret", isPassword: true),
                FieldSpec(key: "endpoint", label: "Endpoint", placeholder: "oss-cn-hangzhou.aliyuncs.com")
            ]
        ),
        RcloneProviderPreset(
            id: "s3_cos",
            type: "s3",
            provider: "TencentCOS",
            label: "腾讯云 COS",
            defaultName: "cos",
            authorizeCmd: nil,
            fields: [
                FieldSpec(key: "access_key_id", label: "SecretId", placeholder: "腾讯云 SecretId"),
                FieldSpec(key: "secret_access_key", label: "SecretKey", placeholder: "腾讯云 SecretKey", isPassword: true),
                FieldSpec(key: "endpoint", label: "Endpoint", placeholder: "cos.ap-shanghai.myqcloud.com")
            ]
        ),
        RcloneProviderPreset(
            id: "s3_aws",
            type: "s3",
            provider: "AWS",
            label: "AWS S3 / MinIO",
            defaultName: "s3",
            authorizeCmd: nil,
            fields: [
                FieldSpec(key: "access_key_id", label: "Access Key ID", placeholder: "Access Key"),
                FieldSpec(key: "secret_access_key", label: "Secret Access Key", placeholder: "Secret Key", isPassword: true),
                FieldSpec(key: "endpoint", label: "Endpoint (自建/MinIO 必填)", placeholder: "https://minio.example.com:9000"),
                FieldSpec(key: "region", label: "Region (可选)", placeholder: "us-east-1")
            ]
        ),
        RcloneProviderPreset(
            id: "webdav",
            type: "webdav",
            provider: nil,
            label: "WebDAV / AList / 坚果云",
            defaultName: "alist",
            authorizeCmd: nil,
            fields: [
                FieldSpec(key: "url", label: "WebDAV URL", placeholder: "https://alist.example.com/dav"),
                FieldSpec(key: "vendor", label: "服务端类型", placeholder: "other", defaultValue: "other", options: ["other", "nextcloud", "owncloud", "sharepoint"]),
                FieldSpec(key: "user", label: "用户名", placeholder: "用户名"),
                FieldSpec(key: "pass", label: "密码 (自动加密)", placeholder: "明文输入，后端自动 obscure", isPassword: true)
            ]
        ),
        RcloneProviderPreset(
            id: "b2",
            type: "b2",
            provider: nil,
            label: "Backblaze B2",
            defaultName: "b2",
            authorizeCmd: nil,
            fields: [
                FieldSpec(key: "account", label: "Account ID / keyID", placeholder: "Backblaze keyID"),
                FieldSpec(key: "key", label: "Application Key", placeholder: "Application Key", isPassword: true)
            ]
        ),
        RcloneProviderPreset(
            id: "sftp",
            type: "sftp",
            provider: nil,
            label: "SFTP / SSH",
            defaultName: "sftp",
            authorizeCmd: nil,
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
            type: "ftp",
            provider: nil,
            label: "FTP / FTPS",
            defaultName: "ftp",
            authorizeCmd: nil,
            fields: [
                FieldSpec(key: "host", label: "主机地址", placeholder: "ftp.example.com"),
                FieldSpec(key: "port", label: "端口", placeholder: "21", defaultValue: "21"),
                FieldSpec(key: "user", label: "用户名", placeholder: "ftpuser"),
                FieldSpec(key: "pass", label: "密码", placeholder: "自动 obscure 加密", isPassword: true)
            ]
        ),
        RcloneProviderPreset(
            id: "smb",
            type: "smb",
            provider: nil,
            label: "SMB / NAS",
            defaultName: "smb",
            authorizeCmd: nil,
            fields: [
                FieldSpec(key: "host", label: "主机地址", placeholder: "192.168.1.20"),
                FieldSpec(key: "user", label: "用户名", placeholder: "nasuser"),
                FieldSpec(key: "pass", label: "密码", placeholder: "自动 obscure 加密", isPassword: true),
                FieldSpec(key: "domain", label: "域 (可选)", placeholder: "WORKGROUP")
            ]
        ),
        RcloneProviderPreset(
            id: "mega",
            type: "mega",
            provider: nil,
            label: "MEGA",
            defaultName: "mega",
            authorizeCmd: nil,
            fields: [
                FieldSpec(key: "user", label: "MEGA 邮箱", placeholder: "you@example.com"),
                FieldSpec(key: "pass", label: "密码", placeholder: "自动 obscure 加密", isPassword: true)
            ]
        ),
        RcloneProviderPreset(
            id: "pikpak",
            type: "pikpak",
            provider: nil,
            label: "PikPak",
            defaultName: "pikpak",
            authorizeCmd: nil,
            fields: [
                FieldSpec(key: "user", label: "PikPak 账号/邮箱", placeholder: "you@example.com"),
                FieldSpec(key: "pass", label: "密码", placeholder: "自动 obscure 加密", isPassword: true)
            ]
        ),
        RcloneProviderPreset(
            id: "box",
            type: "box",
            provider: nil,
            label: "Box",
            defaultName: "box",
            authorizeCmd: "rclone authorize \"box\"",
            fields: [
                FieldSpec(key: "token", label: "OAuth Token JSON", placeholder: "粘贴 rclone authorize \"box\" 输出的 JSON", isMultiline: true)
            ]
        ),
        RcloneProviderPreset(
            id: "pcloud",
            type: "pcloud",
            provider: nil,
            label: "pCloud",
            defaultName: "pcloud",
            authorizeCmd: "rclone authorize \"pcloud\"",
            fields: [
                FieldSpec(key: "token", label: "OAuth Token JSON", placeholder: "粘贴 rclone authorize \"pcloud\" 输出的 JSON", isMultiline: true),
                FieldSpec(key: "hostname", label: "区域网关", placeholder: "api.pcloud.com", defaultValue: "api.pcloud.com", options: ["api.pcloud.com", "eapi.pcloud.com"])
            ]
        ),
        RcloneProviderPreset(
            id: "yandex",
            type: "yandex",
            provider: nil,
            label: "Yandex Disk",
            defaultName: "yandex",
            authorizeCmd: "rclone authorize \"yandex\"",
            fields: [
                FieldSpec(key: "token", label: "OAuth Token JSON", placeholder: "粘贴 rclone authorize \"yandex\" 输出的 JSON", isMultiline: true)
            ]
        )
    ]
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

    @State private var selectedPresetID = "onedrive"
    @State private var remoteName = "onedrive"
    @State private var fieldValues: [String: String] = ["drive_type": "personal"]
    @State private var addTestFeedback: (ok: Bool, msg: String)?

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
            return RcloneRemoteDetail(name: norm, type: "", provider: nil, label: "rclone 云盘")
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
                    Text("支持 OneDrive、Google Drive、Dropbox、Cloudflare R2、阿里云 OSS、WebDAV/AList、SFTP、B2、MEGA、PikPak 等。")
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

                        HStack(spacing: 8) {
                            if let onSelectRemote {
                                Button("浏览目录") {
                                    onSelectRemote(det.name)
                                    dismiss()
                                }
                                .font(.caption)
                                .buttonStyle(.borderedProminent)
                                .tint(.blue)
                            }
                            Button("测试连接") {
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
        Form {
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

            if let cmd = preset.authorizeCmd {
                Section("OAuth 授权命令") {
                    Text("在带浏览器的电脑运行下方命令获取 token JSON：")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    Button {
                        UIPasteboard.general.string = cmd
                        store.showToast(.success, title: "已复制授权命令")
                    } label: {
                        Label(cmd, systemImage: "doc.on.doc")
                            .font(.caption.monospaced())
                    }
                }
            }

            Section("连接凭证参数") {
                ForEach(preset.fields) { field in
                    let binding = Binding<String>(
                        get: { fieldValues[field.key] ?? field.defaultValue ?? "" },
                        set: { fieldValues[field.key] = $0 }
                    )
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
                        SecureField(field.label, text: binding)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                    } else {
                        TextField(field.label, text: binding)
                            .font(.subheadline.monospaced())
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                    }
                }
            }

            if let fb = addTestFeedback {
                Section("测试结果") {
                    Text(fb.msg)
                        .font(.caption)
                        .foregroundColor(fb.ok ? .green : .red)
                }
            }

            Section {
                Button {
                    Task { await savePreset(andTest: true) }
                } label: {
                    HStack {
                        if saving { ProgressView().controlSize(.small) }
                        Text(saving ? "保存并测试中..." : "保存并测试连接")
                            .fontWeight(.semibold)
                    }
                    .frame(maxWidth: .infinity)
                }
                .disabled(saving)

                Button {
                    Task { await savePreset(andTest: false) }
                } label: {
                    Text("仅保存并同步到节点")
                        .frame(maxWidth: .infinity)
                }
                .disabled(saving)
            }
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

    private func applyPresetDefaults(_ p: RcloneProviderPreset) {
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
        saving = true
        addTestFeedback = nil
        defer { saving = false }
        do {
            let req = UpsertRcloneRemoteRequest(
                name: cleanName,
                type: preset.type,
                provider: preset.provider,
                fields: fieldValues
            )
            let res = try await store.api.jasnaUpsertRcloneRemote(session: session, payload: req)
            cfg = res.config
            rawText = res.config.content
            onUpdated?(res.config, res.remote)
            store.showToast(.success, title: "已保存云盘 \(res.remote)")
            if andTest {
                let test = try await store.api.jasnaTestRcloneRemote(session: session, target: res.remote)
                addTestFeedback = (test.ok, test.message)
                testFeedback[res.remote] = (test.ok, test.message)
            } else {
                tab = .list
            }
        } catch {
            addTestFeedback = (false, error.localizedDescription)
            store.showToast(.error, title: "添加云盘失败", detail: error.localizedDescription)
        }
    }

    private func saveRaw() async {
        saving = true
        defer { saving = false }
        do {
            let updated = try await store.api.jasnaSaveRcloneConfig(
                session: session,
                content: clearAll ? "" : rawText,
                clear: clearAll
            )
            cfg = updated
            rawText = updated.content
            clearAll = false
            onUpdated?(updated, updated.remotes?.first)
            store.showToast(.success, title: "已保存 rclone.conf")
            tab = .list
        } catch {
            store.showToast(.error, title: "保存失败", detail: error.localizedDescription)
        }
    }
}
