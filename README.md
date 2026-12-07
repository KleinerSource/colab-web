# Jasna Studio — 视频修复与多节点算力控制台

> 当前版本：**v0.9.14** | 更新记录详见 [CHANGELOG.md](./CHANGELOG.md)

基于 **Go 1.27** 与 **React 19 + TypeScript + Tailwind CSS + xterm.js** 构建的单二进制多节点 GPU 算力与 Jasna LTX 视频修复控制台，支持统一接入 **本机 Linux GPU**、**私有 SSH GPU 服务器**（支持非 root `sudo -i` 提权）以及可选的 **Google Colab CLI (`google-colab-cli 0.8.0+`)** 扩展，在浏览器或移动端一站式管理算力节点、Jasna LTX 推理队列、批量视频下载、远程文件与交互式 SSH 终端。

## 核心功能

- **总览与账号诊断**：实时查询计算单元余额、每小时消耗速率与低余额预警；检测 OAuth / ADC 凭据及 4 项 Colab 必需 Scope（缺失时提供一键复制修复命令）。
- **设备全生命周期管理**：查看活跃设备与服务端孤立会话（`[?]`），可视化创建 CPU / GPU (`T4`, `L4`, `G4`, `A100`, `H100`) / TPU (`V5E1`, `V6E1`) + High-RAM 设备，支持重启内核、停止释放、一键释放所有闲置设备、官方网页直连附着，以及实时 GPU/显存/CPU/RAM/磁盘硬件遥测。
- **独立批量视频下载**：在远端持久化 `tmux` 会话中并发下载多条视频直链至用户指定目录（不依赖 Jasna 部署、不占用推理名额、不与推理任务队列绑定），支持 `URL | 自定义文件名`、断点续传、跳过已存在文件、FFprobe 视频流校验与失败项重试（入口同时集成于「Jasna LTX」与「文件管理」页面）。
- **Jasna LTX 视频修复控制台**：支持一键部署环境、行内 `--online` 一次性在线激活（本地不保存激活码，复用远端凭证）、最多 3 并发 `tmux` 断线保活任务、仅基于设备已有视频路径（单视频 / 多视频队列 / 目录批处理，与文件上传及 URL 下载解耦）、多子阶段平滑进度解析、参数自动保存复用以及 Google Drive（rclone / 挂载盘）自动 `.bin` 重命名上传。
- **单隧道 SSH 多路复用连接池 (`internal/sshpool`)**：Web 终端、大文件流式传输、硬件遥测与 Jasna 监控共用单条 SSH 隧道，支持一键释放供 VS Code Remote-SSH 使用。
- **代码 & Notebook 执行工作台 (`colab exec`)**：在线编写 Python/IPython 代码或上传 `.py`/`.ipynb` 文件执行，支持环境变量 (`--env`)、超时设置、实时 SSE 流式日志、Matplotlib 绘图自动捕获预览以及 `*_output.ipynb` 下载。
- **远程文件管理器与在线编辑器**：目录浏览（默认 `/content`）、拖拽批量流式上传、大文件流式下载、新建目录/文件、删除以及在线文本代码编辑回传。
- **浏览器内置 Web SSH 终端 (`xterm.js`)**：基于 `colab ssh --proxy-mode` + Go 原生 `golang.org/x/crypto/ssh` 实现跨平台（无需 Windows ConPTY）Web 终端，内置快捷指令与 `~/.ssh/config` / VS Code Remote-SSH 配置导出。
- **Python 包管理与自动化**：支持常用 AI/ML 包一键安装与 `requirements.txt` 安装，列出已安装包，并提供 Google Drive 挂载检测与引导。
- **会话历史、导出与 Telegram 通知**：读取 `~/.config/colab-cli/history/*.jsonl` 时间线并一键导出 `.ipynb` / `.md` / `.txt` / `.jsonl`；支持设备与 Jasna 任务状态 Telegram 实时推送。
- **全局日志中心**：持久化记录设备创建/抢卡重试、Jasna LTX 推理与上传、批量视频下载、文件操作、账号管理、运行时/余额预警与 Telegram 投递的成功与失败事件，支持 Web 顶栏铃铛抽屉、独立 `/logs` 页面与 iOS 端实时角标同步查看与导出。
- **系统设置**：支持切换 `oauth2` / `adc`、多 `--config` 工作区隔离、子进程代理配置与连通性测试、Ed25519 SSH 密钥一键托管生成及 `colab.log` 日志查看。

## 快速构建与运行

### 前置条件
- 已安装 [Go 1.27+](https://go.dev/dl/)
- 已安装并配置好 [google-colab-cli](https://github.com/googlecolab/google-colab-cli)（`colab` 在 `PATH` 中）
- 源码构建前端需要 Node.js 与 pnpm

### 一键构建（Windows PowerShell）

```powershell
.\scripts\build.ps1
```

### 启动 Web 控制台

```powershell
# 查看当前版本
.\jasna-studio.exe --version

# 默认仅监听本地 127.0.0.1:8787 并自动打开浏览器
.\jasna-studio.exe --open

# 如需局域网/远程访问，建议开启 --token 鉴权
.\jasna-studio.exe --addr 0.0.0.0:8787 --token your-secret-token
```

### 运行测试

```powershell
go test -v ./...
```

## 配套 iOS 客户端 (iOS 16.0+)

仓库 `ios/` 目录提供了原生 SwiftUI + `SwiftTerm` 编写的配套 iOS 管理端 **Jasna Studio**，最低兼容 **iOS 16.0**，完整对接算力节点管理与遥测、Jasna LTX 工作流、原生 SSH 终端（含 iOS 键盘扩展栏）、远程文件管理、全局日志中心及可选的 Colab 配额/工作台/包管理。

### 1. 服务端开启局域网 / 远程访问

在运行 `jasna-studio` 时监听局域网或 Tailscale 地址并设置访问令牌（iOS 端将自动把 Token 存入 Keychain）：

```powershell
.\jasna-studio.exe --addr 0.0.0.0:8787 --token your-secret-token
```

### 2. 使用 GitHub Actions 编译未签名 `.ipa`

仓库已内置工作流 [`.github/workflows/ios-unsigned-ipa.yml`](.github/workflows/ios-unsigned-ipa.yml)：
- 推送 `ios/**` 变更、推送 `v*` 标签，或在 GitHub **Actions -> Build iOS Unsigned IPA -> Run workflow** 手动触发，即可在 `macos-15` Runner 上自动生成 Xcode 工程、运行模拟器单元测试，并导出 `JasnaStudio-v<version>-unsigned.ipa`。
- 生成的未签名 `.ipa` 可通过 TrollStore、AltStore、SideStore、Sideloadly 或 Feather 等工具安装到 iOS 16+ 设备。
