import SwiftUI
import UIKit

struct AppUpdateSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL

    private var targetRelease: AppUpdateRelease? {
        store.availableUpdate ?? store.latestCheckedRelease
    }

    private var isNewVersion: Bool {
        guard let rel = targetRelease else { return false }
        return AppVersion.isNewer(rel.version, than: .current)
    }

    private var effectiveDownloadURL: String {
        guard let rel = targetRelease else { return "" }
        return TrollStoreURLBuilder.applyMirrorPrefix(
            store.preferences.updateMirrorPrefix,
            to: rel.ipaDownloadURL
        )
    }

    private var mirrorEnabled: Bool {
        !store.preferences.updateMirrorPrefix.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                Divider()
                    .opacity(0.45)

                ScrollView {
                    VStack(spacing: 0) {
                        if let release = targetRelease {
                            VStack(alignment: .leading, spacing: 12) {
                                headerCard(release)
                                releaseNotesCard(release)
                                Text("通过 TrollStore 覆盖安装，不丢失本地配置（需开启 URL Scheme）")
                                    .font(.caption2)
                                    .foregroundColor(.secondary)
                                    .padding(.horizontal, 4)
                            }
                            .padding(.horizontal, 16)
                            .padding(.vertical, 12)
                        } else {
                            emptyContent
                                .padding(.horizontal, 16)
                                .padding(.vertical, 24)
                        }
                    }
                    .frame(maxWidth: .infinity)
                    .background(AlwaysBounceVerticalAnchor())
                }
                .alwaysBounceVertically()
                .reliableRefreshable {
                    await store.checkAppUpdate(manual: true)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .clipped()
                .background(AppTheme.canvasBackground)

                if let release = targetRelease {
                    bottomActionBar(release)
                }
            }
            .background(AppTheme.canvasBackground)
            .navigationTitle("应用更新")
            .navigationBarTitleDisplayMode(.inline)
            .toolbarBackground(AppTheme.cardBackground, for: .navigationBar)
            .toolbarBackground(.visible, for: .navigationBar)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("关闭") { dismiss() }
                }
                if let release = targetRelease {
                    ToolbarItem(placement: .primaryAction) {
                        Menu {
                            Button {
                                UIPasteboard.general.string = effectiveDownloadURL
                                store.showToast(.success, title: "已复制 IPA 下载链接")
                            } label: {
                                Label("复制 IPA 链接", systemImage: "doc.on.doc")
                            }

                            if let pageURL = URL(string: release.htmlURL), !release.htmlURL.isEmpty {
                                Button {
                                    openURL(pageURL)
                                } label: {
                                    Label("查看 GitHub Release", systemImage: "safari")
                                }
                            }

                            if let sha256 = release.sha256, !sha256.isEmpty {
                                Button {
                                    UIPasteboard.general.string = sha256
                                    store.showToast(.success, title: "已复制 SHA256")
                                } label: {
                                    Label("复制 SHA256", systemImage: "number")
                                }
                            }

                            Divider()

                            Button {
                                Task { await store.checkAppUpdate(manual: true) }
                            } label: {
                                Label("重新检查更新", systemImage: "arrow.clockwise")
                            }
                            .disabled(store.isCheckingAppUpdate)
                        } label: {
                            Image(systemName: "ellipsis.circle")
                        }
                        .accessibilityLabel("更多更新选项")
                    }
                }
            }
        }
    }

    private var emptyContent: some View {
        VStack(spacing: 14) {
            IconBadgeTile(icon: "arrow.down.app.fill", color: .blue, size: 52, cornerRadius: 14)
            Text("当前版本 \(AppVersion.current.displayString)")
                .font(.headline)
            Text(store.appUpdateError ?? "点击检查最新可用版本")
                .font(.subheadline)
                .foregroundColor(.secondary)
                .multilineTextAlignment(.center)
            ActionPillButton(
                title: store.isCheckingAppUpdate ? "检查中..." : "检查更新",
                icon: "arrow.clockwise",
                tint: .accentColor,
                variant: .primary,
                size: .regular,
                isLoading: store.isCheckingAppUpdate
            ) {
                Task { await store.checkAppUpdate(manual: true) }
            }
            .disabled(store.isCheckingAppUpdate)
        }
        .frame(maxWidth: .infinity)
        .appCard(padding: 20)
    }

    private func headerCard(_ release: AppUpdateRelease) -> some View {
        let sizeText = release.ipaSizeBytes > 0 ? DateFormatters.formatBytes(release.ipaSizeBytes) : nil
        let dateText: String? = {
            guard let published = release.publishedAt, !published.isEmpty else { return nil }
            let formatted = DateFormatters.formatShort(published)
            return formatted.isEmpty ? nil : formatted
        }()

        return VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .center, spacing: 12) {
                IconBadgeTile(
                    icon: "arrow.down.app.fill",
                    color: isNewVersion ? .blue : .green,
                    size: 44,
                    cornerRadius: 12
                )
                VStack(alignment: .leading, spacing: 4) {
                    HStack(spacing: 8) {
                        Text("Jasna Studio")
                            .font(.headline.weight(.bold))
                            .foregroundColor(.primary)
                        StatusBadge(
                            text: isNewVersion ? "有新版本" : "已是最新",
                            color: isNewVersion ? .blue : .green,
                            compact: true,
                            dot: isNewVersion
                        )
                    }
                    Text(
                        isNewVersion
                            ? "\(AppVersion.current.displayString) → \(release.displayVersion)"
                            : "当前 \(release.displayVersion)"
                    )
                    .font(.caption.monospaced())
                    .foregroundColor(.secondary)
                }
                Spacer(minLength: 4)
            }

            if sizeText != nil || dateText != nil || mirrorEnabled {
                HStack(spacing: 8) {
                    if let sizeText {
                        Text(sizeText)
                    }
                    if let dateText {
                        Text(dateText)
                    }
                    if mirrorEnabled {
                        Text("加速源")
                            .foregroundColor(.teal)
                            .fontWeight(.medium)
                    }
                }
                .font(.caption2)
                .foregroundColor(.secondary)
            }
        }
        .appCard(padding: 14, tint: isNewVersion ? .blue : nil)
    }

    private func releaseNotesCard(_ release: AppUpdateRelease) -> some View {
        let parsed = release.parsedNotes
        let sections: [ReleaseNoteSection] = {
            if !parsed.sections.isEmpty {
                return parsed.sections
            }
            if !release.commitHighlights.isEmpty {
                return [ReleaseNoteSection(title: nil, items: release.commitHighlights)]
            }
            return []
        }()

        return VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Text("更新内容")
                    .font(.caption.weight(.semibold))
                    .foregroundColor(.secondary)
                Spacer(minLength: 4)
                if let compare = parsed.compareURL, let url = URL(string: compare) {
                    Button {
                        openURL(url)
                    } label: {
                        HStack(spacing: 3) {
                            Text("变更对比")
                            Image(systemName: "arrow.up.right.square")
                                .font(.system(size: 10, weight: .semibold))
                        }
                        .font(.caption2.weight(.medium))
                        .foregroundColor(.blue)
                    }
                    .buttonStyle(.plain)
                }
            }

            if sections.isEmpty {
                Text("常规优化与问题修复")
                    .font(.caption)
                    .foregroundColor(.secondary)
            } else {
                VStack(alignment: .leading, spacing: 10) {
                    ForEach(sections) { section in
                        VStack(alignment: .leading, spacing: 6) {
                            if let title = section.title, (sections.count > 1 || title != "更新内容") {
                                Text(title)
                                    .font(.caption.weight(.semibold))
                                    .foregroundColor(.primary)
                            }
                            ForEach(Array(section.items.enumerated()), id: \.offset) { _, item in
                                HStack(alignment: .top, spacing: 7) {
                                    Circle()
                                        .fill(Color.blue.opacity(0.75))
                                        .frame(width: 4.5, height: 4.5)
                                        .padding(.top, 5)
                                    markdownText(item)
                                        .font(.caption)
                                        .foregroundColor(.primary)
                                        .fixedSize(horizontal: false, vertical: true)
                                        .textSelection(.enabled)
                                }
                            }
                        }
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .appCard(padding: 14)
    }

    private func markdownText(_ raw: String) -> Text {
        if let attr = try? AttributedString(
            markdown: raw,
            options: AttributedString.MarkdownParsingOptions(
                interpretedSyntax: .inlineOnlyPreservingWhitespace
            )
        ) {
            return Text(attr)
        }
        return Text(raw)
    }

    private func bottomActionBar(_ release: AppUpdateRelease) -> some View {
        VStack(spacing: 10) {
            Divider()
            VStack(spacing: 8) {
                ActionPillButton(
                    title: isNewVersion ? "通过巨魔安装" : "重新安装此版本",
                    icon: "arrow.down.app.fill",
                    tint: .accentColor,
                    variant: .primary,
                    size: .regular,
                    fullWidth: true
                ) {
                    installViaTrollStore()
                }

                HStack(spacing: 12) {
                    ActionPillButton(
                        title: "浏览器下载",
                        icon: "safari",
                        tint: .blue,
                        variant: .tinted,
                        size: .compact
                    ) {
                        if let url = URL(string: effectiveDownloadURL) {
                            openURL(url)
                        }
                    }

                    if isNewVersion && store.preferences.ignoredUpdateTag != release.tagName {
                        ActionPillButton(
                            title: "忽略此版本",
                            icon: "bell.slash",
                            tint: .orange,
                            variant: .neutral,
                            size: .compact
                        ) {
                            store.ignoreUpdate(release)
                            store.showToast(.info, title: "已忽略 \(release.tagName)", detail: "可在「系统设置 -> 应用更新」恢复提示")
                            dismiss()
                        }
                    }
                }
            }
            .padding(.horizontal, 16)
            .padding(.bottom, 10)
        }
        .background(AppTheme.cardBackground, ignoresSafeAreaEdges: .bottom)
    }

    private func installViaTrollStore() {
        guard let url = TrollStoreURLBuilder.installURL(for: effectiveDownloadURL) else {
            store.showToast(.error, title: "无效的 IPA 下载地址", detail: effectiveDownloadURL)
            return
        }
        UIApplication.shared.open(url, options: [:]) { success in
            if !success {
                Task { @MainActor in
                    store.showToast(
                        .error,
                        title: "无法拉起巨魔 (TrollStore)",
                        detail: "请确认已安装 TrollStore 并在其设置中开启「URL Scheme」，或点击「浏览器下载」手动导入。"
                    )
                }
            }
        }
    }
}
