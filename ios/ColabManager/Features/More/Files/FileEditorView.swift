import SwiftUI

struct FileEditorView: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    let session: String
    let remotePath: String

    @State private var content = ""
    @State private var originalContent = ""
    @State private var loading = true
    @State private var saving = false

    private var isDirty: Bool {
        content != originalContent
    }

    var body: some View {
        NavigationStack {
            Group {
                if loading {
                    VStack(spacing: 10) {
                        ProgressView()
                        Text("正在读取文件内容...")
                            .font(.subheadline)
                            .foregroundColor(.secondary)
                    }
                } else {
                    TextEditor(text: $content)
                        .font(.system(size: 13, design: .monospaced))
                        .autocorrectionDisabled()
                        .textInputAutocapitalization(.never)
                        .padding(8)
                }
            }
            .navigationTitle((remotePath as NSString).lastPathComponent + (isDirty ? " •" : ""))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        Task { await save() }
                    } label: {
                        if saving { ProgressView() } else { Text("保存").fontWeight(.semibold) }
                    }
                    .disabled(loading || saving || !isDirty)
                }
            }
            .task {
                await load()
            }
        }
    }

    private func load() async {
        loading = true
        defer { loading = false }
        do {
            let res = try await store.api.readFile(session: session, path: remotePath)
            content = res.content
            originalContent = res.content
        } catch {
            store.showToast(.error, title: "读取文件失败", detail: error.localizedDescription)
        }
    }

    private func save() async {
        saving = true
        defer { saving = false }
        do {
            try await store.api.writeFile(session: session, path: remotePath, content: content)
            originalContent = content
            store.showToast(.success, title: "文件已保存")
        } catch {
            store.showToast(.error, title: "保存失败", detail: error.localizedDescription)
        }
    }
}
