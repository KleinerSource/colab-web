import SwiftUI

struct TabOrderEditorView: View {
    @EnvironmentObject private var store: AppStore
    @Environment(\.dismiss) private var dismiss
    @Environment(\.colorScheme) private var colorScheme

    @State private var draftOrder: [AppTab] = []

    private var defaultVisibleOrder: [AppTab] {
        AppTab.sortableDefaults.filter { !$0.requiresColab || store.colabEnabled }
    }

    private var isDefaultOrder: Bool {
        draftOrder == defaultVisibleOrder
    }

    private var previewPinnedTabs: [AppTab] {
        Array(draftOrder.prefix(AppTab.pinnedBottomSlotCount))
    }

    var body: some View {
        NavigationStack {
            List {
                Section {
                    tabBarPreviewStrip
                        .listRowInsets(EdgeInsets(top: 10, leading: 12, bottom: 10, trailing: 12))
                } header: {
                    Text("底部导航栏预览（固定 5 项）")
                } footer: {
                    Text("底部导航栏始终保持 5 个入口：前 4 项来自下方排序前 4 位，第 5 项固定为「更多」，其余功能自动放入「更多功能」。")
                }

                Section {
                    ForEach(draftOrder) { tab in
                        TabOrderRowView(
                            tab: tab,
                            index: rowIndex(for: tab)
                        )
                    }
                    .onMove(perform: moveTabs)
                } header: {
                    Text("按住右侧手柄上下拖拽调整顺序")
                } footer: {
                    if !store.colabEnabled {
                        Text("当前已隐藏需要 Colab 扩展的功能（开启 Colab 后可一并排序）。")
                    }
                }
            }
            .listStyle(.insetGrouped)
            .environment(\.editMode, .constant(.active))
            .navigationTitle("底部导航栏排序")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("取消") {
                        dismiss()
                    }
                }
                ToolbarItemGroup(placement: .navigationBarTrailing) {
                    Button("恢复默认") {
                        withAnimation(.easeInOut(duration: 0.2)) {
                            draftOrder = defaultVisibleOrder
                        }
                    }
                    .disabled(isDefaultOrder)

                    Button("保存") {
                        store.updateTabOrder(visibleOrder: draftOrder)
                        store.showToast(.success, title: "底部导航栏排序已更新")
                        dismiss()
                    }
                    .fontWeight(.semibold)
                    .disabled(draftOrder.isEmpty)
                }
            }
            .onAppear {
                if draftOrder.isEmpty {
                    draftOrder = store.visibleSortableTabs
                }
            }
        }
    }

    private var tabBarPreviewStrip: some View {
        HStack(spacing: 4) {
            ForEach(previewPinnedTabs) { tab in
                previewSlot(
                    title: tab.tabTitle,
                    systemImage: tab.systemImage,
                    tint: .accentColor,
                    isFixedMore: false
                )
            }
            previewSlot(
                title: AppTab.more.tabTitle,
                systemImage: AppTab.more.systemImage,
                tint: .secondary,
                isFixedMore: true
            )
        }
        .padding(.vertical, 8)
        .padding(.horizontal, 6)
        .background(AppTheme.insetBackground)
        .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
        .overlay(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .strokeBorder(AppTheme.hairlineBorder(for: colorScheme), lineWidth: 0.75)
        )
    }

    private func previewSlot(title: String, systemImage: String, tint: Color, isFixedMore: Bool) -> some View {
        VStack(spacing: 4) {
            ZStack(alignment: .topTrailing) {
                Image(systemName: systemImage)
                    .font(.system(size: 16, weight: .semibold))
                    .foregroundColor(tint)
                    .frame(width: 28, height: 22)

                if isFixedMore {
                    Image(systemName: "pin.fill")
                        .font(.system(size: 8, weight: .bold))
                        .foregroundColor(.secondary)
                        .offset(x: 4, y: -2)
                }
            }

            Text(title)
                .font(.system(size: 10, weight: isFixedMore ? .medium : .semibold))
                .foregroundColor(isFixedMore ? .secondary : .primary)
                .lineLimit(1)
        }
        .frame(maxWidth: .infinity)
    }

    private func rowIndex(for tab: AppTab) -> Int {
        draftOrder.firstIndex(of: tab) ?? 0
    }

    private func moveTabs(from source: IndexSet, to destination: Int) {
        draftOrder.move(fromOffsets: source, toOffset: destination)
    }
}

private struct TabOrderRowView: View {
    let tab: AppTab
    let index: Int

    private var isPinnedInTabBar: Bool {
        index < AppTab.pinnedBottomSlotCount
    }

    var body: some View {
        HStack(spacing: 12) {
            IconBadgeTile(
                icon: tab.menuIcon,
                color: tab.accentColor,
                size: 30,
                cornerRadius: 8
            )

            VStack(alignment: .leading, spacing: 2) {
                Text(tab.menuTitle)
                    .font(.subheadline.weight(.medium))
                    .foregroundColor(.primary)
                    .lineLimit(1)

                if tab.tabTitle != tab.menuTitle {
                    Text("底栏显示「\(tab.tabTitle)」 · \(tab.subtitle)")
                        .font(.caption2)
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                } else {
                    Text(tab.subtitle)
                        .font(.caption2)
                        .foregroundColor(.secondary)
                        .lineLimit(1)
                }
            }

            Spacer(minLength: 6)

            StatusBadge(
                text: isPinnedInTabBar ? "底栏 \(index + 1)" : "更多",
                color: isPinnedInTabBar ? .accentColor : .secondary,
                compact: true
            )
        }
        .padding(.vertical, 2)
    }
}
