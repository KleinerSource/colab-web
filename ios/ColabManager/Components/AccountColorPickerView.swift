import SwiftUI

struct AccountColorPickerView: View {
    @Binding var selection: String
    var title: String = "标签色标"

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(title)
                .font(.caption)
                .foregroundColor(.secondary)
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    ForEach(AccountColorPalette.options) { opt in
                        let active = selection.lowercased() == opt.id
                        Button {
                            selection = opt.id
                        } label: {
                            HStack(spacing: 5) {
                                Circle()
                                    .fill(opt.color)
                                    .frame(width: 9, height: 9)
                                Text(opt.label)
                                    .font(.caption2.weight(active ? .semibold : .regular))
                            }
                            .padding(.horizontal, 10)
                            .padding(.vertical, 6)
                            .background(active ? opt.color.opacity(0.18) : Color.secondary.opacity(0.1))
                            .clipShape(Capsule())
                            .overlay(
                                Capsule().strokeBorder(active ? opt.color : .clear, lineWidth: 1.2)
                            )
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
        }
        .padding(.vertical, 4)
    }
}
