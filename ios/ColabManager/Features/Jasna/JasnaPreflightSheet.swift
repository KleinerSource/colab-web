import SwiftUI

struct JasnaPreflightSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss

    let session: String
    var nodeDisplayName: String = ""
    var initialReport: PreflightReport? = nil
    var onDeployRequested: (() -> Void)? = nil
    var onDownloadWeights: (() -> Void)? = nil

    @State private var report: PreflightReport?
    @State private var isLoading = false
    @State private var isDownloadingWeights = false
    @State private var errorMessage: String?
    @State private var copiedKey: String?

    var body: some View {
        NavigationStack {
            List {
                if isLoading && report == nil {
                    Section {
                        HStack(spacing: 10) {
                            ProgressView()
                            Text("正在检测主机 OS、NVIDIA 驱动、NVENC 与依赖...")
                                .font(.subheadline)
                                .foregroundColor(.secondary)
                        }
                        .padding(.vertical, 8)
                    }
                } else if let err = errorMessage, report == nil {
                    Section {
                        VStack(alignment: .leading, spacing: 8) {
                            Label("环境检测失败", systemImage: "exclamationmark.triangle.fill")
                                .foregroundColor(.red)
                                .font(.subheadline.weight(.semibold))
                            Text(err)
                                .font(.caption)
                                .foregroundColor(.secondary)
                            Button("重试检测") {
                                Task { await loadReport(force: true) }
                            }
                        }
                        .padding(.vertical, 4)
                    }
                }

                if let report {
                    summarySection(report)
                    hostAndPrivilegeSection(report)
                    if !report.gpus.isEmpty {
                        gpuSection(report)
                    }
                    checksSection(report)
                }
            }
            .listStyle(.insetGrouped)
            .navigationTitle(nodeDisplayName.isEmpty ? "Jasna 环境预检" : "预检 · \(nodeDisplayName)")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
                ToolbarItem(placement: .navigationBarTrailing) {
                    Button {
                        Task { await loadReport(force: true) }
                    } label: {
                        if isLoading {
                            ProgressView()
                        } else {
                            Image(systemName: "arrow.clockwise")
                        }
                    }
                    .disabled(isLoading)
                }
            }
            .task {
                if let initial = initialReport {
                    report = initial
                } else {
                    await loadReport(force: true)
                }
            }
        }
    }

    @ViewBuilder
    private func summarySection(_ report: PreflightReport) -> some View {
        Section("就绪状态") {
            HStack {
                VStack(alignment: .leading, spacing: 4) {
                    Text(report.readyToRun ? "可直接运行 Jasna 任务" : (report.readyToDeploy ? "可自动部署并安装依赖" : "存在阻塞项，需处理后再部署"))
                        .font(.subheadline.weight(.semibold))
                    Text(report.osPrettyName.isEmpty ? "\(report.osID) \(report.osVersion)" : report.osPrettyName)
                        .font(.caption)
                        .foregroundColor(.secondary)
                }
                Spacer()
                StatusBadge(
                    text: report.readyToRun ? "已就绪" : (report.readyToDeploy ? "可部署" : "需修复"),
                    color: report.readyToRun ? .green : (report.readyToDeploy ? .blue : .red),
                    compact: false
                )
            }

            if !report.jasnaInstalled, report.readyToDeploy, let onDeployRequested {
                Button {
                    dismiss()
                    onDeployRequested()
                } label: {
                    Label("立即一键部署 Jasna", systemImage: "icloud.and.arrow.down.fill")
                        .font(.subheadline.weight(.semibold))
                }
            }
        }
    }

    @ViewBuilder
    private func hostAndPrivilegeSection(_ report: PreflightReport) -> some View {
        Section("系统与目录") {
            LabeledContent("架构 / 内核", value: "\(report.arch) · \(report.kernel)")
            LabeledContent("用户权限", value: privilegeLabel(report))
            LabeledContent("包管理器", value: report.packageManager.isEmpty ? "未识别" : report.packageManager)
            LabeledContent("NVIDIA 驱动", value: report.driverVersion ?? "未检测到")
            LabeledContent("libcuda / NVENC", value: "\(report.libcudaOk ? "正常" : "缺失") · \(report.nvencCodecs.isEmpty ? "无" : report.nvencCodecs.joined(separator: ", "))")
            LabeledContent("磁盘可用空间", value: String(format: "%.1f / %.1f GB", report.diskFreeGB, report.diskTotalGB))
            LabeledContent("GitHub 发布源", value: report.githubReachable ? (report.latestReleaseTag ?? "可达") : "不可达")
            LabeledContent("Jasna 路径", value: report.jasnaRoot)
            LabeledContent("工作目录", value: report.workDir)
            if let weightsReady = report.weightsReady {
                let modelText = report.weightsModel ?? "ltx"
                let val = weightsReady
                    ? "已就绪 (\(modelText))"
                    : "缺 \(report.weightsMissing?.count ?? 0) 个文件 (\(modelText))"
                LabeledContent("LTX 模型权重", value: val)
                    .foregroundColor(weightsReady ? .primary : .orange)
            }
            if !report.missingDeps.isEmpty {
                LabeledContent("缺失依赖", value: report.missingDeps.joined(separator: ", "))
                    .foregroundColor(.orange)
            }
        }
    }

    private func privilegeLabel(_ report: PreflightReport) -> String {
        if report.isRoot { return "\(report.username) (root)" }
        if report.passwordlessSudo { return "\(report.username) (免密 sudo)" }
        if report.hasSudo { return "\(report.username) (sudo 需密码)" }
        return "\(report.username) (普通用户)"
    }

    @ViewBuilder
    private func gpuSection(_ report: PreflightReport) -> some View {
        Section("检测到的 GPU (\(report.gpus.count))") {
            ForEach(report.gpus) { gpu in
                VStack(alignment: .leading, spacing: 6) {
                    HStack {
                        Text("#\(gpu.index) \(gpu.name)")
                            .font(.subheadline.weight(.semibold))
                        Spacer()
                        Text(String(format: "%.0f°C  %.0fW", gpu.tempC, gpu.powerW))
                            .font(.caption.monospacedDigit())
                            .foregroundColor(.secondary)
                    }
                    let utilRatio = min(1.0, max(0.0, gpu.utilPercent / 100.0))
                    let memRatio = gpu.memTotalMB > 0 ? min(1.0, max(0.0, gpu.memUsedMB / gpu.memTotalMB)) : 0
                    let memPct = Int((memRatio * 100.0).rounded())
                    HStack(spacing: 10) {
                        MetricProgressBar(
                            label: "负载",
                            valueText: String(format: "%.0f%%", utilRatio * 100.0),
                            progress: utilRatio,
                            tint: .green,
                            icon: "gauge.with.dots.needle.67percent"
                        )
                        MetricProgressBar(
                            label: "显存",
                            valueText: String(format: "%.1f/%.0fG (%d%%)", gpu.memUsedMB / 1024.0, gpu.memTotalMB / 1024.0, memPct),
                            progress: memRatio,
                            tint: .indigo,
                            icon: "memorychip"
                        )
                    }
                }
                .padding(.vertical, 2)
            }
        }
    }

    @ViewBuilder
    private func checksSection(_ report: PreflightReport) -> some View {
        Section("检查清单 (\(report.checks.count))") {
            ForEach(report.checks) { check in
                VStack(alignment: .leading, spacing: 6) {
                    HStack(spacing: 8) {
                        Image(systemName: iconForStatus(check.status))
                            .foregroundColor(colorForStatus(check.status))
                        Text(check.label)
                            .font(.subheadline.weight(.semibold))
                        Spacer()
                        StatusBadge(text: check.status.uppercased(), color: colorForStatus(check.status), compact: true)
                    }
                    Text(check.summary)
                        .font(.caption)
                        .foregroundColor(.primary)
                    if let detail = check.detail, !detail.isEmpty {
                        Text(detail)
                            .font(.caption2)
                            .foregroundColor(.secondary)
                    }
                    if check.key == "weights", check.status != "pass" {
                        let hasPartial = !(report.weightsPartial?.isEmpty ?? true)
                        Button {
                            if let onDownloadWeights {
                                dismiss()
                                onDownloadWeights()
                            } else {
                                Task { await triggerWeightsDownload() }
                            }
                        } label: {
                            Label(
                                hasPartial ? "续传下载权重" : "单独下载权重",
                                systemImage: "arrow.down.circle.fill"
                            )
                            .font(.caption.weight(.semibold))
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(.orange)
                        .disabled(isDownloadingWeights)
                    }
                    if let cmd = check.remediationCmd, !cmd.isEmpty {
                        HStack(spacing: 8) {
                            Text(cmd)
                                .font(.caption2.monospaced())
                                .textSelection(.enabled)
                                .padding(8)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .background(Color.secondary.opacity(0.1))
                                .clipShape(RoundedRectangle(cornerRadius: 8))
                            Button {
                                UIPasteboard.general.string = cmd
                                HapticManager.notify(.success)
                                copiedKey = check.key
                            } label: {
                                Image(systemName: copiedKey == check.key ? "checkmark.circle.fill" : "doc.on.doc")
                                    .foregroundColor(copiedKey == check.key ? .green : .accentColor)
                            }
                            .buttonStyle(.plain)
                        }
                    }
                }
                .padding(.vertical, 3)
            }
        }
    }

    private func iconForStatus(_ status: String) -> String {
        switch status.lowercased() {
        case "pass": return "checkmark.circle.fill"
        case "fail": return "xmark.circle.fill"
        default: return "exclamationmark.triangle.fill"
        }
    }

    private func colorForStatus(_ status: String) -> Color {
        switch status.lowercased() {
        case "pass": return .green
        case "fail": return .red
        default: return .orange
        }
    }

    private func loadReport(force: Bool) async {
        isLoading = true
        errorMessage = nil
        defer { isLoading = false }
        do {
            report = try await store.api.jasnaPreflight(session: session, force: force)
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    private func triggerWeightsDownload() async {
        isDownloadingWeights = true
        defer { isDownloadingWeights = false }
        do {
            _ = try await store.api.jasnaDeploy(session: session, stage: "weights")
            store.showToast(.success, title: "已启动 LTX 模型权重预下载")
            dismiss()
        } catch {
            store.showToast(.error, title: "启动权重下载失败", detail: error.localizedDescription)
        }
    }
}
