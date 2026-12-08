import SwiftUI

struct LocalNodeDraft: Equatable {
    var enabled: Bool = false
    var name: String = "local-gpu"
    var gpuIndex: String = ""
    var workDir: String = ""
    var jasnaRoot: String = ""
    var downloadDir: String = ""
    var outputDir: String = ""
    var maxConcurrent: Int = 0
    var proxy = ProxyDraft()

    mutating func load(from cfg: LocalNodeConfig) {
        enabled = cfg.enabled
        name = cfg.name.isEmpty ? "local-gpu" : cfg.name
        gpuIndex = cfg.gpuIndex ?? ""
        workDir = cfg.workDir ?? ""
        jasnaRoot = cfg.jasnaRoot ?? ""
        downloadDir = cfg.downloadDir ?? ""
        outputDir = cfg.outputDir ?? ""
        maxConcurrent = max(0, min(3, cfg.maxConcurrent ?? 0))
        proxy.sync(
            httpProxy: cfg.httpProxy ?? "",
            httpsProxy: cfg.httpsProxy ?? "",
            noProxy: cfg.noProxy ?? ""
        )
    }

    func toConfig(forceEnabled: Bool? = nil) throws -> LocalNodeConfig {
        let pair = try proxy.buildPair()
        return LocalNodeConfig(
            enabled: forceEnabled ?? enabled,
            name: name.trimmedNil ?? "local-gpu",
            jasnaRoot: jasnaRoot.trimmedNil,
            workDir: workDir.trimmedNil,
            downloadDir: downloadDir.trimmedNil,
            outputDir: outputDir.trimmedNil,
            httpProxy: pair.http.trimmedNil,
            httpsProxy: pair.https.trimmedNil,
            noProxy: proxy.trimmedNoProxy.trimmedNil,
            maxConcurrent: maxConcurrent > 0 ? maxConcurrent : nil,
            gpuIndex: gpuIndex.trimmedNil
        )
    }
}

struct LocalNodeFormSections: View {
    @EnvironmentObject private var store: AppStore

    @Binding var draft: LocalNodeDraft
    var showEnabledToggle: Bool = true
    var hostOS: String = ""
    var hostArch: String = ""

    var body: some View {
        Section {
            if showEnabledToggle {
                Toggle("启用本机 GPU 算力节点", isOn: $draft.enabled)
            }
            TextField("显示名称（默认 local-gpu）", text: $draft.name)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
            TextField("CUDA_VISIBLE_DEVICES（可选，如 0 或 0,1）", text: $draft.gpuIndex)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
            if !hostOS.isEmpty || !hostArch.isEmpty {
                LabeledContent("宿主机平台") {
                    Text([hostOS, hostArch].filter { !$0.isEmpty }.joined(separator: " / "))
                        .font(.caption.monospaced())
                        .foregroundColor(.secondary)
                }
            }
        } header: {
            Text("基础信息（session: local::host）")
        } footer: {
            Text("保存并启用后，宿主机将作为本地 GPU 节点参与终端、文件与 Jasna LTX 调度。")
        }

        Section("本地工作路径与并发") {
            TextField("工作目录 work_dir（如 ~/jasna-work）", text: $draft.workDir)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
            TextField("Jasna 目录 jasna_root（如 /root/jasna-pipeline）", text: $draft.jasnaRoot)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
            TextField("输入下载目录 download_dir（如 ~/jasna-work/inputs）", text: $draft.downloadDir)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
            TextField("导出归档目录 output_dir（如 ~/jasna-work/outputs）", text: $draft.outputDir)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
            Picker("最大并发数", selection: $draft.maxConcurrent) {
                Text("跟随全局（默认）").tag(0)
                ForEach(1...3, id: \.self) { count in
                    Text("\(count) 并发").tag(count)
                }
            }
        }

        Section("独立代理（可选，留空继承全局）") {
            ProxyConfigSectionContent(
                draft: $draft.proxy,
                noneLabel: "继承全局代理"
            ) { http, https in
                try await store.api.testProxy(
                    httpProxy: http.trimmedNil,
                    httpsProxy: https.trimmedNil
                )
            }
        }
    }
}

struct LocalNodeEditorSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    var onSaved: (() -> Void)? = nil

    @State private var draft = LocalNodeDraft()
    @State private var hostOS: String = ""
    @State private var hostArch: String = ""
    @State private var loading = true
    @State private var saving = false
    @State private var errorMessage: String?

    var body: some View {
        NavigationStack {
            Form {
                if loading {
                    Section {
                        HStack(spacing: 8) {
                            ProgressView()
                            Text("正在读取本机 GPU 节点配置...")
                                .font(.caption)
                                .foregroundColor(.secondary)
                        }
                    }
                } else {
                    LocalNodeFormSections(
                        draft: $draft,
                        showEnabledToggle: true,
                        hostOS: hostOS,
                        hostArch: hostArch
                    )
                }

                if let err = errorMessage, !err.isEmpty {
                    Section {
                        Text(err)
                            .font(.caption)
                            .foregroundColor(.red)
                    }
                }
            }
            .navigationTitle("本机 GPU 节点配置")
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
                    .disabled(loading || saving)
                }
            }
            .task {
                await loadConfig()
            }
        }
    }

    @MainActor
    private func loadConfig() async {
        loading = true
        defer { loading = false }
        do {
            let res = try await store.api.getLocalNode()
            draft.load(from: res.node)
            hostOS = res.hostOS
            hostArch = res.hostArch
        } catch {
            if let existing = store.localNodeConfig {
                draft.load(from: existing)
            } else {
                errorMessage = error.localizedDescription
            }
        }
    }

    @MainActor
    private func save() async {
        let payload: LocalNodeConfig
        do {
            payload = try draft.toConfig()
        } catch {
            errorMessage = error.localizedDescription
            return
        }
        saving = true
        errorMessage = nil
        defer { saving = false }
        let ok = await store.saveLocalNode(payload)
        if ok {
            onSaved?()
            dismiss()
        } else {
            errorMessage = store.toast?.detail ?? "保存本机 GPU 节点失败"
        }
    }
}

private extension String {
    var trimmedNil: String? {
        let trimmed = trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }
}
