import SwiftUI

enum AppTab: String, Codable, CaseIterable, Identifiable, Hashable {
    case dashboard
    case devices
    case jasna
    case terminal
    case files
    case logs
    case accounts
    case workbench
    case packages
    case history
    case servers
    case settings
    case more

    var id: String { rawValue }

    static let pinnedBottomSlotCount = 4

    static let sortableDefaults: [AppTab] = [
        .dashboard,
        .devices,
        .jasna,
        .terminal,
        .files,
        .logs,
        .accounts,
        .workbench,
        .packages,
        .history,
        .servers,
        .settings
    ]

    var isSortable: Bool {
        self != .more
    }

    var requiresColab: Bool {
        switch self {
        case .accounts, .workbench, .packages, .history:
            return true
        case .dashboard, .devices, .jasna, .terminal, .files, .logs, .servers, .settings, .more:
            return false
        }
    }

    var tabTitle: String {
        switch self {
        case .dashboard: return "总览"
        case .devices: return "节点"
        case .jasna: return "Jasna"
        case .terminal: return "终端"
        case .files: return "文件"
        case .logs: return "日志"
        case .accounts: return "账号"
        case .workbench: return "工作台"
        case .packages: return "依赖包"
        case .history: return "历史"
        case .servers: return "服务器"
        case .settings: return "设置"
        case .more: return "更多"
        }
    }

    var menuTitle: String {
        switch self {
        case .dashboard: return "总览仪表盘"
        case .devices: return "算力节点管理"
        case .jasna: return "Jasna LTX 工作区"
        case .terminal: return "实时远程终端"
        case .files: return "远程文件管理"
        case .logs: return "日志中心"
        case .accounts: return "Colab 多账号与配额"
        case .workbench: return "代码 & Notebook 工作台"
        case .packages: return "Python 包与 Google Drive"
        case .history: return "Colab 会话历史与导出"
        case .servers: return "服务器连接管理"
        case .settings: return "系统设置与偏好"
        case .more: return "更多功能"
        }
    }

    var subtitle: String {
        switch self {
        case .dashboard: return "算力集群状态、节点配额与系统健康"
        case .devices: return "本机 GPU、SSH 服务器与 Colab 实例管理"
        case .jasna: return "任务中心、环境部署与运行状态监控"
        case .terminal: return "多标签 SSH/tmux 交互终端与快捷命令"
        case .files: return "浏览、上传与管理节点及 rclone 云盘文件"
        case .logs: return "任务与节点事件追踪、系统运行日志"
        case .accounts: return "独立 OAuth/ADC 凭据、代理与色标"
        case .workbench: return "执行 Python 片段与预览绘图产物"
        case .packages: return "pip 依赖安装与 Drive 挂载指引"
        case .history: return "审计记录与日志导出"
        case .servers: return "管理多个 Jasna Studio 服务实例"
        case .settings: return "算力提供方、应用更新、代理与通知"
        case .more: return "查看其余功能与底部导航栏排序"
        }
    }

    var systemImage: String {
        switch self {
        case .dashboard: return "gauge.with.dots.needle.67percent"
        case .devices: return "server.rack"
        case .jasna: return "film.stack"
        case .terminal: return "terminal"
        case .files: return "folder"
        case .logs: return "bell.badge"
        case .accounts: return "person.2"
        case .workbench: return "chevron.left.forwardslash.chevron.right"
        case .packages: return "shippingbox"
        case .history: return "clock.arrow.circlepath"
        case .servers: return "network"
        case .settings: return "gearshape"
        case .more: return "square.grid.2x2"
        }
    }

    var menuIcon: String {
        switch self {
        case .dashboard: return "gauge.with.dots.needle.67percent"
        case .devices: return "server.rack"
        case .jasna: return "film.stack"
        case .terminal: return "terminal.fill"
        case .files: return "folder.fill"
        case .logs: return "bell.badge.fill"
        case .accounts: return "person.2.fill"
        case .workbench: return "chevron.left.forwardslash.chevron.right"
        case .packages: return "shippingbox.fill"
        case .history: return "clock.arrow.circlepath"
        case .servers: return "network"
        case .settings: return "gearshape.fill"
        case .more: return "square.grid.2x2.fill"
        }
    }

    var accentColor: Color {
        switch self {
        case .dashboard: return .blue
        case .devices: return .cyan
        case .jasna: return .purple
        case .terminal: return .green
        case .files: return .blue
        case .logs: return .orange
        case .accounts: return .orange
        case .workbench: return .indigo
        case .packages: return .teal
        case .history: return .purple
        case .servers: return .green
        case .settings: return .gray
        case .more: return .accentColor
        }
    }

    static func normalizedOrder(from rawIDs: [String]) -> [AppTab] {
        var result: [AppTab] = []
        var seen = Set<AppTab>()

        for raw in rawIDs {
            guard let tab = AppTab(rawValue: raw), tab.isSortable else { continue }
            if seen.insert(tab).inserted {
                result.append(tab)
            }
        }

        for tab in sortableDefaults where seen.insert(tab).inserted {
            result.append(tab)
        }

        return result
    }

    static func mergedOrder(visibleOrder: [AppTab], existingOrder: [AppTab]) -> [AppTab] {
        let normalizedExisting = normalizedOrder(from: existingOrder.map(\.rawValue))
        var result: [AppTab] = []
        var seenVisible = Set<AppTab>()

        for tab in visibleOrder where tab.isSortable {
            if seenVisible.insert(tab).inserted {
                result.append(tab)
            }
        }

        for (index, tab) in normalizedExisting.enumerated() where !seenVisible.contains(tab) {
            let insertIndex = min(index, result.count)
            result.insert(tab, at: insertIndex)
        }

        return normalizedOrder(from: result.map(\.rawValue))
    }
}
