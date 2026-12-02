import SwiftUI
import UIKit

struct AppUpdateSheet: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss
    @Environment(\.colorScheme) private var colorScheme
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
                    if let release = targetRelease {
                        LazyVStack(alignment: .leading, spacing: 12) {
                            headerCard(release)
                            releaseNotesCard(release)
                            installSourceCard(release)
                            trollStoreHintCard
                        }
                        .padding(.horizontal, 16)
                        .padding(.vertical, 12)
                    } else {
                        emptyContent
                            .padding(.horizontal, 16)
                            .padding(.vertical, 24)
                    }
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
                ToolbarItem(placement: .navigationBarTrailing) {
                    Button {
                        Task { await store.checkAppUpdate(manual: true) }
                    } label: {
                        if store.isCheckingAppUpdate {
                            ProgressView()
                        } else {
                            Image(systemName: "arrow.clockwise")
                        }
                    }
                    .disabled(store.isCheckingAppUpdate)
                    .accessibilityLabel("重新检查更新")
                }
            }
        }
    }

    private var emptyContent: some View {
        VStack(spacing: 14) {
            IconBadgeTile(icon: "arrow.down.app.fill", color: .blue, size: 52, cornerRadius: 14)
            Text("当前版本 \(AppVersion.current.displayString)")
                .font(.headline)
            Text(store.appUpdateError ?? "点击下方按钮从 GitHub Releases 获取最新未签名 IPA 安装包，并通过巨魔 (TrollStore) 安装。")
                .font(.subheadline)
                .foregroundColor(.secondary)
                .multilineTextAlignment(.center)
            ActionPillButton(
                title: store.isCheckingAppUpdate ? "检查中..." : "检查应用更新",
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
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .top, spacing: 12) {
                IconBadgeTile(
                    icon: "arrow.down.app.fill",
                    color: isNewVersion ? .blue : .green,
                    size: 44,
                    cornerRadius: 12
                )
                VStack(alignment: .leading, spacing: 4) {
                    HStack(spacing: 8) {
                        Text("Colab Manager")
                            .font(.headline.weight(.bold))
                            .foregroundColor(.primary)
                        StatusBadge(
                            text: isNewVersion ? "发现新版本" : "已是最新",
                            color: isNewVersion ? .blue : .green,
                            compact: true,
                            dot: isNewVersion
                        )
                    }
                    Text("\(AppVersion.current.displayString) → \(release.displayVersion)")
                        .font(.caption.monospaced())
                        .foregroundColor(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 4)
            }

            FlowLayout(horizontalSpacing: 6, verticalSpacing: 5) {
                StatusBadge(text: release.tagName, color: .indigo, icon: "tag", compact: true)
                if release.ipaSizeBytes > 0 {
                    StatusBadge(
                        text: DateFormatters.formatBytes(release.ipaSizeBytes),
                        color: .secondary,
                        icon: "doc.zipper",
                        compact: true
                    )
                }
                if let published = release.publishedAt, !published.isEmpty {
                    StatusBadge(
                        text: DateFormatters.formatShort(published),
                        color: .secondary,
                        icon: "calendar",
                        compact: true
                    )
                }
            }

            Text(release.ipaAssetName)
                .font(.caption.monospaced())
                .foregroundColor(.secondary)
                .lineLimit(1)
                .truncationMode(.middle)
        }
        .appCard(padding: 14, tint: isNewVersion ? .blue : nil)
    }

    private func releaseNotesCard(_ release: AppUpdateRelease) -> some View {
        let trimmedNotes = release.body.trimmingCharacters(in: .whitespacesAndNewlines)
        return VStack(alignment: .leading, spacing: 10) {
            Text("更新说明")
                .font(.caption.weight(.semibold))
                .foregroundColor(.secondary)

            Text(trimmedNotes.isEmpty ? "暂无更新说明" : trimmedNotes)
                .font(.caption)
                .foregroundColor(.primary)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)

            if let sha256 = release.sha256, !sha256.isEmpty {
                Divider().opacity(0.45)
                HStack(alignment: .top, spacing: 8) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text("SHA256")
                            .font(.caption2.weight(.medium))
                            .foregroundColor(.secondary)
                        Text(sha256)
                            .font(.caption2.monospaced())
                            .foregroundColor(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                            .textSelection(.enabled)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)

                    Button {
                        UIPasteboard.general.string = sha256
                        store.showToast(.success, title: "已复制 SHA256")
                    } label: {
                        Image(systemName: "doc.on.doc")
                            .font(.caption)
                            .foregroundColor(.secondary)
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("复制 SHA256")
                }
            }
        }
        .appCard(padding: 14)
    }

    private func installSourceCard(_ release: AppUpdateRelease) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                Text("IPA 下载地址")
                    .font(.caption.weight(.semibold))
                    .foregroundColor(.secondary)
                if mirrorEnabled {
                    StatusBadge(text: "已启用加速前缀", color: .teal, compact: true)
                }
                Spacer(minLength: 4)
                Button {
                    UIPasteboard.general.string = effectiveDownloadURL
                    store.showToast(.success, title: "已复制 IPA 下载链接")
                } label: {
                    Image(systemName: "doc.on.doc")
                        .font(.caption)
                        .foregroundColor(.secondary)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("复制 IPA 链接")
            }

            Text(effectiveDownloadURL)
                .font(.caption2.monospaced())
                .foregroundColor(.secondary)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
        }
        .appCard(padding: 14)
    }

    private var trollStoreHintCard: some View {
        HStack(alignment: .top, spacing: 8) {
            Image(systemName: "info.circle.fill")
                .font(.caption.weight(.semibold))
                .foregroundColor(.blue)
                .padding(.top, 2)
            Text("点击下方「通过巨魔安装」将使用 apple-magnifier:// 协议拉起 TrollStore 下载并覆盖安装（本地服务器配置与偏好不会丢失）。请确认已在 TrollStore 设置中开启「URL Scheme」开关。")
                .font(.caption)
                .foregroundColor(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color.blue.opacity(colorScheme == .dark ? 0.14 : 0.08))
        .clipShape(RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: AppTheme.innerRadius, style: .continuous)
                .strokeBorder(Color.blue.opacity(0.26), lineWidth: 0.75)
        )
    }

    private func bottomActionBar(_ release: AppUpdateRelease) -> some View {
        VStack(spacing: 10) {
            Divider()
            VStack(spacing: 8) {
                ActionPillButton(
                    title: isNewVersion ? "通过巨魔 (TrollStore) 安装" : "重新通过巨魔安装此版本",
                    icon: "arrow.down.app.fill",
                    tint: .accentColor,
                    variant: .primary,
                    size: .regular,
                    fullWidth: true
                ) {
                    installViaTrollStore()
                }

                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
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

                        ActionPillButton(
                            title: "复制 IPA 链接",
                            icon: "doc.on.doc",
                            variant: .neutral,
                            size: .compact
                        ) {
                            UIPasteboard.general.string = effectiveDownloadURL
                            store.showToast(.success, title: "已复制 IPA 下载链接")
                        }

                        if let pageURL = URL(string: release.htmlURL), !release.htmlURL.isEmpty {
                            ActionPillButton(
                                title: "查看 Release",
                                icon: "link",
                                variant: .neutral,
                                size: .compact
                            ) {
                                openURL(pageURL)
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
