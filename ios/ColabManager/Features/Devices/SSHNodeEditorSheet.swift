import SwiftUI

struct SSHNodeEditorSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    let editingNode: SSHNodeConfig?
    var onSaved: (() -> Void)? = nil

    @State private var name: String = ""
    @State private var color: String = "cyan"
    @State private var enabled: Bool = true
    @State private var host: String = ""
    @State private var portText: String = "22"
    @State private var user: String = "root"
    @State private var authType: String = "managed_key"
    @State private var keyPath: String = ""
    @State private var privateKeyPem: String = ""
    @State private var passphrase: String = ""
    @State private var password: String = ""
    @State private var clearPassword: Bool = false
    @State private var clearPrivateKey: Bool = false
    @State private var clearPassphrase: Bool = false
    @State private var hostKeyPolicy: String = "tofu"
    @State private var resetHostFingerprint: Bool = false
    @State private var jasnaRoot: String = ""
    @State private var workDir: String = ""
    @State private var downloadDir: String = ""
    @State private var outputDir: String = ""
    @State private var httpProxy: String = ""
    @State private var httpsProxy: String = ""
    @State private var noProxy: String = ""
    @State private var maxConcurrentText: String = ""
    @State private var notes: String = ""

    @State private var isTesting = false
    @State private var testResult: SSHTestResult?
    @State private var isInstallingKey = false
    @State private var isSaving = false
    @State private var errorMessage: String?

    private var isEditing: Bool { editingNode != nil }

    var body: some View {
        NavigationStack {
            Form {
                Section("节点信息") {
                    TextField("节点名称（例如: gpu-4090）", text: $name)
                        .autocorrectionDisabled()
                    Toggle("启用此算力节点", isOn: $enabled)

                    VStack(alignment: .leading, spacing: 8) {
                        Text("标签颜色")
                            .font(.caption)
                            .foregroundColor(.secondary)
                        ScrollView(.horizontal, showsIndicators: false) {
                            HStack(spacing: 10) {
                                ForEach(AccountColorPalette.options) { opt in
                                    Button {
                                        color = opt.id
                                    } label: {
                                        HStack(spacing: 5) {
                                            Circle()
                                                .fill(opt.color)
                                                .frame(width: 10, height: 10)
                                            Text(opt.label)
                                                .font(.caption)
                                        }
                                        .padding(.horizontal, 10)
                                        .padding(.vertical, 6)
                                        .background(color == opt.id ? opt.color.opacity(0.18) : Color.secondary.opacity(0.1))
                                        .clipShape(Capsule())
                                        .overlay(
                                            Capsule().strokeBorder(color == opt.id ? opt.color : .clear, lineWidth: 1.2)
                                        )
                                    }
                                    .buttonStyle(.plain)
                                }
                            }
                        }
                    }
                    .padding(.vertical, 4)
                }

                Section("SSH 连接参数") {
                    TextField("主机地址 / IP（如 192.168.1.50）", text: $host)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .keyboardType(.URL)

                    HStack {
                        Text("端口")
                        Spacer()
                        TextField("22", text: $portText)
                            .keyboardType(.numberPad)
                            .multilineTextAlignment(.trailing)
                            .frame(width: 90)
                    }

                    TextField("用户名（默认 root）", text: $user)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()

                    Picker("认证方式", selection: $authType) {
                        Text("服务端托管密钥 (managed_key)").tag("managed_key")
                        Text("本地私钥路径 (key_file)").tag("key_file")
                        Text("内联 PEM 私钥 (private_key)").tag("private_key")
                        Text("密码认证 (password)").tag("password")
                    }

                    if authType == "key_file" {
                        TextField("私钥路径（如 ~/.ssh/id_ed25519）", text: $keyPath)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                    }

                    if authType == "private_key" {
                        VStack(alignment: .leading, spacing: 4) {
                            Text(editingNode?.hasPrivateKey == true ? "粘贴新私钥 PEM（留空保留已保存私钥）" : "粘贴私钥 PEM 内容")
                                .font(.caption)
                                .foregroundColor(.secondary)
                            TextEditor(text: $privateKeyPem)
                                .font(.caption.monospaced())
                                .frame(minHeight: 84)
                        }
                        if editingNode?.hasPrivateKey == true {
                            Toggle("清除已保存私钥", isOn: $clearPrivateKey)
                        }
                    }

                    if authType == "key_file" || authType == "private_key" || authType == "managed_key" {
                        SecureField(
                            editingNode?.hasPassphrase == true ? "密钥口令（已保存，留空不变）" : "密钥口令（可选）",
                            text: $passphrase
                        )
                        if editingNode?.hasPassphrase == true {
                            Toggle("清除已保存口令", isOn: $clearPassphrase)
                        }
                    }

                    if authType == "password" {
                        SecureField(
                            editingNode?.hasPassword == true ? "SSH 密码（已保存，留空不变）" : "SSH 密码",
                            text: $password
                        )
                        if editingNode?.hasPassword == true {
                            Toggle("清除已保存密码", isOn: $clearPassword)
                        }
                    }

                    Picker("主机指纹策略", selection: $hostKeyPolicy) {
                        Text("首次信任 (TOFU)").tag("tofu")
                        Text("忽略指纹校验 (insecure)").tag("insecure")
                    }

                    if let fp = editingNode?.hostFingerprint, !fp.isEmpty {
                        LabeledContent("已记录指纹", value: fp)
                            .font(.caption.monospaced())
                        Toggle("重设主机指纹", isOn: $resetHostFingerprint)
                    }
                }

                Section("连通性测试") {
                    Button {
                        Task { await runConnectionTest() }
                    } label: {
                        HStack {
                            Label(isTesting ? "正在测试连接..." : "测试 SSH 连通性与 GPU", systemImage: "antenna.radiowaves.left.and.right")
                            Spacer()
                            if isTesting {
                                ProgressView()
                            }
                        }
                    }
                    .disabled(isTesting || host.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)

                    if let node = editingNode, authType != "managed_key" {
                        Button {
                            Task { await installManagedKey(nodeId: node.id) }
                        } label: {
                            HStack {
                                Label(isInstallingKey ? "正在部署托管公钥..." : "部署托管公钥并切换为免密密钥", systemImage: "key.fill")
                                Spacer()
                                if isInstallingKey {
                                    ProgressView()
                                }
                            }
                        }
                        .disabled(isInstallingKey)
                    }

                    if let res = testResult {
                        VStack(alignment: .leading, spacing: 6) {
                            HStack(spacing: 6) {
                                Image(systemName: res.ok ? "checkmark.circle.fill" : "xmark.circle.fill")
                                    .foregroundColor(res.ok ? .green : .red)
                                Text(res.ok ? "SSH 连接成功" : "SSH 连接失败")
                                    .font(.subheadline.weight(.semibold))
                                if let ms = res.latencyMs, res.ok {
                                    Text("(\(ms) ms)")
                                        .font(.caption.monospacedDigit())
                                        .foregroundColor(.secondary)
                                }
                            }
                            if let msg = res.error ?? res.message, !msg.isEmpty {
                                Text(msg)
                                    .font(.caption)
                                    .foregroundColor(res.ok ? .secondary : .red)
                            }
                            if res.ok {
                                if let os = res.osInfo, !os.isEmpty {
                                    Text("系统: \(os) \(res.arch ?? "")")
                                        .font(.caption)
                                        .foregroundColor(.secondary)
                                }
                                if !res.gpuNames.isEmpty {
                                    Text("GPU: \(res.gpuNames.joined(separator: ", ")) (驱动 \(res.driverVer ?? "-"))")
                                        .font(.caption)
                                        .foregroundColor(.green)
                                }
                            }
                        }
                        .padding(.vertical, 4)
                    }
                }

                Section {
                    TextField("工作目录 work_dir（默认 ~/jasna-work 或按服务配置）", text: $workDir)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField("Jasna 目录 jasna_root（可选）", text: $jasnaRoot)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField("输入下载目录 download_dir（可选）", text: $downloadDir)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField("导出归档目录 output_dir（可选）", text: $outputDir)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    HStack {
                        Text("最大并发数")
                        Spacer()
                        TextField("默认", text: $maxConcurrentText)
                            .keyboardType(.numberPad)
                            .multilineTextAlignment(.trailing)
                            .frame(width: 80)
                    }
                } header: {
                    Text("远程目录与并发（可选）")
                }

                Section("节点网络代理与备注（可选）") {
                    TextField("HTTP Proxy", text: $httpProxy)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField("HTTPS Proxy", text: $httpsProxy)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField("NO_PROXY", text: $noProxy)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    TextField("备注", text: $notes)
                }

                if let err = errorMessage {
                    Section {
                        Text(err)
                            .font(.caption)
                            .foregroundColor(.red)
                    }
                }
            }
            .navigationTitle(isEditing ? "编辑 SSH 服务器" : "添加 SSH 服务器")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(isSaving ? "保存中..." : "保存") {
                        Task { await saveNode() }
                    }
                    .disabled(isSaving || name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || host.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
            .onAppear(perform: populateFromEditingNode)
        }
    }

    private func populateFromEditingNode() {
        guard let node = editingNode else { return }
        name = node.name
        color = node.color.isEmpty ? "cyan" : node.color
        enabled = node.enabled
        host = node.host
        portText = String(node.port > 0 ? node.port : 22)
        user = node.user.isEmpty ? "root" : node.user
        authType = node.authType.isEmpty ? "managed_key" : node.authType
        keyPath = node.keyPath ?? ""
        hostKeyPolicy = node.hostKeyPolicy ?? "tofu"
        jasnaRoot = node.jasnaRoot ?? ""
        workDir = node.workDir ?? ""
        downloadDir = node.downloadDir ?? ""
        outputDir = node.outputDir ?? ""
        httpProxy = node.httpProxy ?? ""
        httpsProxy = node.httpsProxy ?? ""
        noProxy = node.noProxy ?? ""
        maxConcurrentText = node.maxConcurrent.map(String.init) ?? ""
        notes = node.notes ?? ""
    }

    private func parsedPort() -> Int {
        if let p = Int(portText.trimmingCharacters(in: .whitespacesAndNewlines)), (1...65535).contains(p) {
            return p
        }
        return 22
    }

    private func trimmedOrNil(_ s: String) -> String? {
        let t = s.trimmingCharacters(in: .whitespacesAndNewlines)
        return t.isEmpty ? nil : t
    }

    private func runConnectionTest() async {
        isTesting = true
        errorMessage = nil
        defer { isTesting = false }

        let req = SSHTestRequest(
            host: host.trimmingCharacters(in: .whitespacesAndNewlines),
            port: parsedPort(),
            user: user.trimmingCharacters(in: .whitespacesAndNewlines),
            authType: authType,
            keyPath: trimmedOrNil(keyPath),
            privateKeyPem: trimmedOrNil(privateKeyPem),
            passphrase: trimmedOrNil(passphrase),
            password: trimmedOrNil(password),
            hostKeyPolicy: hostKeyPolicy
        )
        do {
            if let editing = editingNode,
               privateKeyPem.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
               password.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                testResult = try await store.api.testSSHNode(id: editing.id, payload: req)
            } else {
                testResult = try await store.api.testSSHNodeConfig(req)
            }
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    private func installManagedKey(nodeId: String) async {
        isInstallingKey = true
        errorMessage = nil
        defer { isInstallingKey = false }
        do {
            let res = try await store.api.installSSHNodeKey(
                id: nodeId,
                payload: SSHInstallKeyRequest(
                    password: trimmedOrNil(password),
                    switchToManagedKey: true
                )
            )
            authType = res.node.authType
            await store.refreshNodesConfigOnly()
            store.showToast(.success, title: "托管密钥部署成功", detail: res.node.name)
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    private func saveNode() async {
        isSaving = true
        errorMessage = nil
        defer { isSaving = false }

        let maxConc = Int(maxConcurrentText.trimmingCharacters(in: .whitespacesAndNewlines))
        let payload = SSHNodeUpsertRequest(
            name: name.trimmingCharacters(in: .whitespacesAndNewlines),
            color: color,
            enabled: enabled,
            host: host.trimmingCharacters(in: .whitespacesAndNewlines),
            port: parsedPort(),
            user: trimmedOrNil(user) ?? "root",
            authType: authType,
            keyPath: trimmedOrNil(keyPath),
            privateKeyPem: trimmedOrNil(privateKeyPem),
            passphrase: trimmedOrNil(passphrase),
            password: trimmedOrNil(password),
            hostKeyPolicy: hostKeyPolicy,
            jasnaRoot: trimmedOrNil(jasnaRoot),
            workDir: trimmedOrNil(workDir),
            downloadDir: trimmedOrNil(downloadDir),
            outputDir: trimmedOrNil(outputDir),
            httpProxy: trimmedOrNil(httpProxy),
            httpsProxy: trimmedOrNil(httpsProxy),
            noProxy: trimmedOrNil(noProxy),
            maxConcurrent: (maxConc ?? 0) > 0 ? maxConc : nil,
            jasnaOverride: editingNode?.jasnaOverride,
            notes: trimmedOrNil(notes),
            clearPassword: clearPassword ? true : nil,
            clearPrivateKey: clearPrivateKey ? true : nil,
            clearPassphrase: clearPassphrase ? true : nil,
            resetHostFingerprint: resetHostFingerprint ? true : nil
        )

        do {
            if let editing = editingNode {
                _ = try await store.api.updateSSHNode(id: editing.id, payload: payload)
                store.showToast(.success, title: "已更新 SSH 节点", detail: payload.name)
            } else {
                _ = try await store.api.createSSHNode(payload)
                store.showToast(.success, title: "已添加 SSH 节点", detail: payload.name)
            }
            await store.refreshAll()
            onSaved?()
            dismiss()
        } catch {
            errorMessage = error.localizedDescription
        }
    }
}
