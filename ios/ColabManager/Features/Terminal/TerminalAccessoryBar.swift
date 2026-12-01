import UIKit

final class TerminalAccessoryBar: UIInputView {
    var onSendBytes: (([UInt8]) -> Void)?
    var onToggleControl: ((Bool) -> Void)?
    var onPaste: (() -> Void)?
    var onDismissKeyboard: (() -> Void)?

    private var ctrlButton: UIButton?
    private var ctrlActive = false {
        didSet {
            updateCtrlAppearance()
            onToggleControl?(ctrlActive)
        }
    }

    init() {
        super.init(frame: CGRect(x: 0, y: 0, width: UIScreen.main.bounds.width, height: 44), inputViewStyle: .keyboard)
        setupViews()
    }

    required init?(coder: NSCoder) {
        super.init(coder: coder)
        setupViews()
    }

    func resetControlModifier() {
        if ctrlActive {
            ctrlActive = false
        }
    }

    private func setupViews() {
        let scroll = UIScrollView()
        scroll.showsHorizontalScrollIndicator = false
        scroll.translatesAutoresizingMaskIntoConstraints = false
        addSubview(scroll)

        NSLayoutConstraint.activate([
            scroll.topAnchor.constraint(equalTo: topAnchor),
            scroll.bottomAnchor.constraint(equalTo: bottomAnchor),
            scroll.leadingAnchor.constraint(equalTo: safeAreaLayoutGuide.leadingAnchor),
            scroll.trailingAnchor.constraint(equalTo: safeAreaLayoutGuide.trailingAnchor)
        ])

        let stack = UIStackView()
        stack.axis = .horizontal
        stack.spacing = 6
        stack.alignment = .center
        stack.translatesAutoresizingMaskIntoConstraints = false
        scroll.addSubview(stack)

        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: scroll.topAnchor, constant: 4),
            stack.bottomAnchor.constraint(equalTo: scroll.bottomAnchor, constant: -4),
            stack.leadingAnchor.constraint(equalTo: scroll.leadingAnchor, constant: 8),
            stack.trailingAnchor.constraint(equalTo: scroll.trailingAnchor, constant: -8),
            stack.heightAnchor.constraint(equalToConstant: 36)
        ])

        stack.addArrangedSubview(makeKeyButton(title: "Esc") { [weak self] in
            self?.onSendBytes?([0x1B])
        })
        stack.addArrangedSubview(makeKeyButton(title: "Tab") { [weak self] in
            self?.onSendBytes?([0x09])
        })

        let ctrlBtn = makeKeyButton(title: "Ctrl") { [weak self] in
            self?.ctrlActive.toggle()
            HapticManager.selection()
        }
        self.ctrlButton = ctrlBtn
        stack.addArrangedSubview(ctrlBtn)

        stack.addArrangedSubview(makeKeyButton(title: "^C", tint: .systemRed) { [weak self] in
            self?.onSendBytes?([0x03])
        })
        stack.addArrangedSubview(makeKeyButton(title: "^D") { [weak self] in
            self?.onSendBytes?([0x04])
        })
        stack.addArrangedSubview(makeKeyButton(title: "^Z") { [weak self] in
            self?.onSendBytes?([0x1A])
        })

        // Arrow keys (ANSI CSI sequences)
        stack.addArrangedSubview(makeKeyButton(title: "↑") { [weak self] in
            self?.onSendBytes?([0x1B, 0x5B, 0x41])
        })
        stack.addArrangedSubview(makeKeyButton(title: "↓") { [weak self] in
            self?.onSendBytes?([0x1B, 0x5B, 0x42])
        })
        stack.addArrangedSubview(makeKeyButton(title: "←") { [weak self] in
            self?.onSendBytes?([0x1B, 0x5B, 0x44])
        })
        stack.addArrangedSubview(makeKeyButton(title: "→") { [weak self] in
            self?.onSendBytes?([0x1B, 0x5B, 0x43])
        })

        for symbol in ["/", "-", "|", "~", "_"] {
            let bytes = Array(symbol.utf8)
            stack.addArrangedSubview(makeKeyButton(title: symbol) { [weak self] in
                self?.onSendBytes?(bytes)
            })
        }

        stack.addArrangedSubview(makeKeyButton(title: "粘贴") { [weak self] in
            self?.onPaste?()
        })
        stack.addArrangedSubview(makeKeyButton(title: "收起") { [weak self] in
            self?.onDismissKeyboard?()
        })
    }

    private func makeKeyButton(title: String, tint: UIColor = .label, action: @escaping () -> Void) -> UIButton {
        var config = UIButton.Configuration.filled()
        config.title = title
        config.baseBackgroundColor = UIColor.secondarySystemBackground
        config.baseForegroundColor = tint
        config.cornerStyle = .medium
        config.contentInsets = NSDirectionalEdgeInsets(top: 4, leading: 10, bottom: 4, trailing: 10)
        config.titleTextAttributesTransformer = UIConfigurationTextAttributesTransformer { incoming in
            var out = incoming
            out.font = UIFont.monospacedSystemFont(ofSize: 13, weight: .semibold)
            return out
        }

        let btn = UIButton(configuration: config, primaryAction: UIAction { _ in
            HapticManager.impact(.light)
            action()
        })
        btn.setContentHuggingPriority(.required, for: .horizontal)
        return btn
    }

    private func updateCtrlAppearance() {
        guard let btn = ctrlButton, var config = btn.configuration else { return }
        if ctrlActive {
            config.baseBackgroundColor = UIColor.systemOrange
            config.baseForegroundColor = UIColor.black
        } else {
            config.baseBackgroundColor = UIColor.secondarySystemBackground
            config.baseForegroundColor = UIColor.label
        }
        btn.configuration = config
    }
}
