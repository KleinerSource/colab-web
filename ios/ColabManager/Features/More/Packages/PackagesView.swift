import SwiftUI

struct PackagesView: View {
    @EnvironmentObject private var store: AppStore

    var initialSession: String? = nil

    @State private var selectedSession = ""
    @State private var packages: [PackageInfo] = []
    @State private var searchText = ""
    @State private var loading = false

    @State private var customPackagesInput = ""
    @State private var showRequirementsSheet = false
    @State private var requirementsText = ""
    @State private var driveGuide: DriveGuide?
    @State private var installJob: Job?

    private let quickPresets = [
        "torch", "transformers", "diffusers", "accelerate",
        "peft", "bitsandbytes", "opencv-python", "einops", "safetensors"
    ]

    private var activeSessions: [SessionInfo] {
        store.filteredActiveSessions.filter { $0.isColabNode }
    }

    private var filteredPackages: [PackageInfo] {
        guard !searchText.isEmpty else { return packages }
        return packages.filter { $0.name.localizedCaseInsensitiveContains(searchText) }
    }

    var body: some View {
        Group {
            if activeSessions.isEmpty {
                RefreshableEmptyScrollView(onRefresh: { await store.refreshAll() }) {
                    NodeRequiredEmptyStateView(
                        icon: "shippingbox",
                        title: "暂无活跃 Colab 设备",
                        message: "Python 包管理与 Google Drive 挂载仅用于 Colab 实例；请先登录账号并创建实例。",
                        variant: .colab
                    )
                }
                .background(AppTheme.canvasBackground)
            } else {
                List {
                    Section("目标设备") {
                        Picker("设备", selection: $selectedSession) {
                            ForEach(activeSessions) { sess in
                                Text(sess.selectorLabel(in: activeSessions)).tag(sess.apiKey)
                            }
                        }
                        .onChange(of: selectedSession) { _ in
                            Task { await loadAll() }
                        }
                    }

                    Section("Google Drive 挂载检测") {
                        if let guide = driveGuide {
                            HStack {
                                Text("状态")
                                Spacer()
                                StatusBadge(
                                    text: guide.mounted ? "已挂载 (\(guide.mountPath))" : "未挂载",
                                    color: guide.mounted ? .green : .orange
                                )
                            }
                            if !guide.mounted {
                                Text(guide.note)
                                    .font(.caption)
                                    .foregroundColor(.secondary)
                                Button {
                                    UIPasteboard.general.string = guide.cliCommand
                                    store.showToast(.success, title: "已复制挂载命令")
                                } label: {
                                    Label("复制 CLI 命令：\(guide.cliCommand)", systemImage: "doc.on.doc")
                                        .font(.caption)
                                }
                            }
                        } else {
                            Button("检测 Drive 挂载状态") {
                                Task { await loadDriveGuide() }
                            }
                        }
                    }

                    Section("安装 Python 包") {
                        HStack {
                            TextField("包名 (空格或逗号分隔)", text: $customPackagesInput)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                            Button("安装") {
                                let list = customPackagesInput
                                    .components(separatedBy: CharacterSet(charactersIn: " ,\n"))
                                    .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
                                    .filter { !$0.isEmpty }
                                Task { await install(packages: list) }
                            }
                            .buttonStyle(.borderedProminent)
                            .controlSize(.small)
                            .lineLimit(1)
                            .fixedSize(horizontal: true, vertical: false)
                            .disabled(customPackagesInput.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                        }

                        ScrollView(.horizontal, showsIndicators: false) {
                            HStack(spacing: 8) {
                                ForEach(quickPresets, id: \.self) { pkg in
                                    Button("+ \(pkg)") {
                                        Task { await install(packages: [pkg]) }
                                    }
                                    .font(.caption.monospaced())
                                    .buttonStyle(.bordered)
                                    .controlSize(.small)
                                    .lineLimit(1)
                                    .fixedSize(horizontal: true, vertical: false)
                                }
                            }
                            .padding(.vertical, 2)
                        }

                        Button {
                            showRequirementsSheet = true
                        } label: {
                            Label("粘贴 requirements.txt 批量安装", systemImage: "doc.text")
                        }
                    }

                    Section("已安装包 (\(filteredPackages.count))") {
                        if loading && packages.isEmpty {
                            ProgressView()
                        } else if filteredPackages.isEmpty {
                            Text("未检索到包")
                                .foregroundColor(.secondary)
                        } else {
                            ForEach(filteredPackages) { pkg in
                                HStack {
                                    Text(pkg.name)
                                        .font(.subheadline.monospaced())
                                    Spacer()
                                    Text(pkg.version)
                                        .font(.caption.monospaced())
                                        .foregroundColor(.secondary)
                                }
                            }
                        }
                    }
                }
                .listStyle(.insetGrouped)
                .reliableRefreshable {
                    await loadAll()
                }
            }
        }
        .navigationTitle("包管理 & Drive")
        .navigationBarTitleDisplayMode(.inline)
        .searchable(text: $searchText, placement: .navigationBarDrawer(displayMode: .always), prompt: "搜索已安装的 Python 包")
        .onAppear {
            if let initS = initialSession, activeSessions.contains(where: { $0.apiKey == initS }) {
                selectedSession = initS
            } else if (selectedSession.isEmpty || !activeSessions.contains(where: { $0.apiKey == selectedSession })),
                      let first = activeSessions.first {
                selectedSession = first.apiKey
            }
            if !selectedSession.isEmpty {
                Task { await loadAll() }
            }
        }
        .sheet(isPresented: $showRequirementsSheet) {
            NavigationStack {
                Form {
                    Section("requirements.txt 内容") {
                        TextEditor(text: $requirementsText)
                            .font(.caption.monospaced())
                            .frame(minHeight: 220)
                            .autocorrectionDisabled()
                            .textInputAutocapitalization(.never)
                    }
                }
                .navigationTitle("批量安装依赖")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) {
                        Button("取消") { showRequirementsSheet = false }
                    }
                    ToolbarItem(placement: .confirmationAction) {
                        Button("开始安装") {
                            let content = requirementsText
                            showRequirementsSheet = false
                            Task { await install(requirementsTxt: content) }
                        }
                        .disabled(requirementsText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    }
                }
            }
        }
        .sheet(item: $installJob) { job in
            JobLogSheet(jobId: job.id) { updated in
                if updated.status == "succeeded" {
                    Task { await loadPackages() }
                }
            }
            .environmentObject(store)
        }
    }

    private func loadAll() async {
        await loadPackages()
        await loadDriveGuide()
    }

    private func loadPackages() async {
        guard !selectedSession.isEmpty else { return }
        loading = true
        defer { loading = false }
        if let list = try? await store.api.listPackages(session: selectedSession) {
            packages = list
        }
    }

    private func loadDriveGuide() async {
        guard !selectedSession.isEmpty else { return }
        driveGuide = try? await store.api.driveGuide(session: selectedSession)
    }

    private func install(packages: [String]? = nil, requirementsTxt: String? = nil) async {
        guard !selectedSession.isEmpty else { return }
        do {
            let job = try await store.api.installPackages(session: selectedSession, packages: packages, requirementsTxt: requirementsTxt)
            customPackagesInput = ""
            installJob = job
        } catch {
            store.showToast(.error, title: "提交安装失败", detail: error.localizedDescription)
        }
    }
}
