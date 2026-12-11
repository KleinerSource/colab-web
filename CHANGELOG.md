# 更新日志 (Changelog)

本项目所有重要版本变更均记录在此文件中。格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.0.0/)，版本号遵循语义化版本规范。

## [0.9.37] - 2026-12-11

### 问题修复

- **修复 Colab 计算单元余额低阈值告警反复推送（[`telegram.go`](internal/notify/telegram.go)、[`telegram_test.go`](internal/notify/telegram_test.go)、[`Settings.tsx`](web/src/pages/Settings.tsx)）**：
  - 将原先「60 分钟冷却到期即重推」调整为**同一轮低余额期间每个账号仅推送一次**，并将已发送标记持久化到 `runtime-alerts.json`（服务重启不重复推送，仅在余额恢复至预警阈值以上时重置）；
  - 增加**已启用账号**与**活跃消耗**校验：仅当账号处于启用状态（`enabled == true`）且存在正在消耗计算单元的活跃设备（`active_assignments > 0` 且 `usage_rate_hourly > 0`）时才触发低余额推送，未启用或未消耗算力的空闲账号不再推送；
  - 同步更新 Web 端通知设置说明及多账号、重启持久化、禁用/空闲过滤单元测试。
- **清理 Web 端节点环境管理中冗余的操作按钮（[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)）**：移除节点状态卡片标题栏及黄色前置步骤引导横幅中的重复「环境预检」与「一键部署 Jasna LTX」按钮（仅保留顶部控制栏唯一入口并将引导横幅精简为纯提示文案），同时移除节点停用提示条内与右上角「启用节点」重复的「立即启用」按钮。

## [0.9.36] - 2026-12-10

### 新增特性

- **视频信息扩展分辨率与码率展示，任务编码完成自动采集输出视频 6 项元数据并精简详情 Key 展示（Worker `2.7.4` + 服务端 + Web + iOS）**：
  - **全量 6 项媒体指标采集与持久化（[`cmd/colab-worker/media_probe.go`](cmd/colab-worker/media_probe.go)、[`cmd/colab-worker/task.go`](cmd/colab-worker/task.go)、[`internal/jasna/media_probe.go`](internal/jasna/media_probe.go)、[`models.go`](internal/jasna/models.go)、[`pool_models.go`](internal/jasna/pool_models.go)、[`task_store.go`](internal/jasna/task_store.go)、[`scheduler.go`](internal/jasna/scheduler.go)）**：`colab-worker` 升级至 `2.7.4`，`probe-media` 与 `python3` 兜底脚本新增视频分辨率（`video_width × video_height`）及码率（`bitrate_bps`，缺省时按文件大小与时长反算）采集；在单视频、多视频批量（`batch`）与目录（`dir`）编码导出后立即探测编码产物完整 6 项信息（文件大小、时长、帧数、帧率、分辨率、码率）并持久化至 `output_media`。
  - **旧版 Worker 自动兼容与完成态一次性输出探测（[`internal/jasna/media_probe.go`](internal/jasna/media_probe.go)、[`scheduler.go`](internal/jasna/scheduler.go)）**：当在线节点运行旧版 `colab-worker (<= 2.7.3)` 未上报扩展字段时，`ProbeMedia` 自动使用 `python3` 探测分辨率与码率，且仅在活跃任务新完成切换为 `StateSucceeded` 时执行一次性编码产物路径探测（不扫描回填旧历史记录）。
  - **Web 与 iOS 任务详情同屏对照与精简排版（[`JasnaTaskDetailModal.tsx`](web/src/components/JasnaTaskDetailModal.tsx)、[`jasna.ts`](web/src/constants/jasna.ts)、[`types/index.ts`](web/src/types/index.ts)、[`JasnaModels.swift`](ios/ColabManager/Core/Models/JasnaModels.swift)、[`JasnaTaskPoolModels.swift`](ios/ColabManager/Core/Models/JasnaTaskPoolModels.swift)、[`JasnaManagedTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaManagedTaskDetailSheet.swift)、[`JasnaTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaTaskDetailSheet.swift)）**：详情模态框与批处理/目录明细逐条新增分辨率与码率展示，并在拥有编码产物元数据时同步渲染「源视频信息 / 统计」与「编码后视频 / 统计」6 项完整指标；同步移除任务详情顶部 `Key:` 徽章与正文 `授权 Key:` 字段，并补充 Worker 与服务端单元测试。
- **共享路径与节点本地任务自动探测视频文件大小、时长、帧数与 FPS 并在模态框展示（Worker `2.7.3` + 服务端 + Web + iOS）**：
  - **零算力容器头探测（[`cmd/colab-worker/media_probe.go`](cmd/colab-worker/media_probe.go)、[`internal/jasna/media_probe.go`](internal/jasna/media_probe.go)、[`task.go`](cmd/colab-worker/task.go)、[`queue.go`](cmd/colab-worker/queue.go)、[`scheduler.go`](internal/jasna/scheduler.go)）**：`colab-worker` 升级至 `2.7.3` 并新增 `probe-media` 子命令（同步为未升级节点提供 `python3` 只读文件头兜底），对通过 **共享路径 (`shared_path`)**、**节点单视频 (`remote`)**、**节点多视频 (`batch`)** 与 **节点目录 (`dir`)** 添加的任务在发布入队及节点执行阶段通过单次 `os.Stat` + 容器头 `ffprobe` 毫秒级获取并持久化每个视频的 **文件大小**、**视频时长**、**帧数量** 与 **FPS**，自动汇总多视频/目录队列统计并在远端状态同步期间持久保留。
  - **Web 与 iOS 任务详情模态框展示（[`JasnaTaskDetailModal.tsx`](web/src/components/JasnaTaskDetailModal.tsx)、[`jasna.ts`](web/src/constants/jasna.ts)、[`JasnaManagedTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaManagedTaskDetailSheet.swift)、[`JasnaTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaTaskDetailSheet.swift)）**：在详情页时间与路径卡片中展示单视频信息或批量/目录汇总统计（文件大小 + 时长 + 帧数 + FPS），并在多部明细与排队明细中逐条显示各视频的 4 项媒体指标。

### 功能与体验优化

- **修复 iOS 任务详情页滚动回弹并重构原生分组视觉（[`JasnaManagedTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaManagedTaskDetailSheet.swift)、[`JasnaTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaTaskDetailSheet.swift)）**：移除 `ScrollView` 内嵌套的 `LazyVGrid` 与路径 `.textSelection(.enabled)`（改为快捷复制按钮与长按菜单），消除向上滚动时触发动态刷新导致的自动弹回底部问题；合并状态/阶段卡与参数标签为统一概览卡、将操作栏固定停靠于底部，并将「时间与视频」（3 列干净指标网格，取代高饱和彩虹胶囊）、「文件路径」、「任务参数」与「调度执行记录」全部重构为 Apple 原生无嵌套分组列表布局（iOS 状态字段全面中文化）。
- **批量部署 Jasna 与公共配置自动排除已部署节点（[`JasnaBatchDeployModal.tsx`](web/src/components/JasnaBatchDeployModal.tsx)、[`JasnaBatchDeploySheet.swift`](ios/ColabManager/Features/Jasna/JasnaBatchDeploySheet.swift)）**：Web 与 iOS 批量部署弹窗自动过滤所有已安装 Jasna 的算力节点（不再展示在可选列表或被默认回退勾选，并实时剔除刚完成部署的节点），同步移除冗余的「仅选未部署」与「同步检查更新 (`update`)」开关；当所有节点均已部署时展示明确提示，并继续支持右侧/下方修改参数后点击「仅保存为默认配置」。
- **移除 Web 侧边栏及移动端抽屉中的节点切换器（[`Layout.tsx`](web/src/components/Layout.tsx)、[`App.tsx`](web/src/App.tsx)）**：清理左侧边栏顶部冗余的「全部算力节点」下拉切换器，并在初始化时自动重置残留的 `provider:*` 筛选缓存（保留导航栏独立「算力节点」与「Colab 账号」入口以及顶栏状态栏中的账号切选能力）。
- **调度等待状态移除 Key 名额已满提示（[`scheduler.go`](internal/jasna/scheduler.go)）**：任务排队等待原因（`wait_reason` / 调度状态）不再展示各节点 Key 名额已满或「或 Key 满载」信息（仍保留内部 Key 并发上限控制与 15 分钟冷却状态）。
- **重排 Web 与 iOS 任务详情「路径与时间」及「本地持久化参数」卡片布局（[`JasnaTaskDetailModal.tsx`](web/src/components/JasnaTaskDetailModal.tsx)、[`JasnaManagedTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaManagedTaskDetailSheet.swift)、[`JasnaTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaTaskDetailSheet.swift)）**：Web 端将「时间与路径」拆分为「4 格时间概览瓦片 → 左对齐源/编码后 6 项视频指标胶囊 → 带一键复制按钮的独立路径行 → 紧凑运行元信息底栏」；iOS 端将「路径与时间」重排为「2 列时间概览瓦片（格式化本地短时间与可读耗时）→ 源/编码后 6 项视频指标流式胶囊（`JasnaMediaMetricPills`）→ 带一键复制按钮的独立路径区块」，并将「本地持久化参数」升级为 2 列内嵌参数瓦片网格与紧凑底栏。
- **统一 Jasna 任务断点恢复操作命名（Web + iOS + 服务端）**：将所有推理/编码任务恢复相关的「续传 / 断点续传 / 原节点续传」按钮及提示文案统一更名为语义更清晰的「**恢复编码**」（队列图标提示同步调整为「原节点恢复编码」，计数徽章调整为「已恢复 N 次」），彻底避免与文件上传（`传GD / 重试上传`）混淆；直链下载与模型权重传输场景的「断点续传」表述保持不变。
- **收紧历史与详情页「传GD / 重试上传」按钮展示条件（[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaTaskDetailModal.tsx`](web/src/components/JasnaTaskDetailModal.tsx)、[`JasnaTaskCardView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCardView.swift)、[`JasnaTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaTaskDetailSheet.swift)、[`JasnaManagedTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaManagedTaskDetailSheet.swift)）**：仅对已完成（`succeeded`）或在上传阶段失败/重试中（`uploading`）的正式任务展示「传GD / 重试上传」入口，避免已取消或在推理阶段失败的未完成任务误显上传按钮。
- **Jasna 推理与文件上传/归档流水线解耦（Worker `2.7.2` + 服务端调度器 + 进度聚合）**：
  - **批量模式（`batch`）与目录模式（`dir`）后台异步上传/归档（[`task.go`](cmd/colab-worker/task.go)、[`upload.go`](cmd/colab-worker/upload.go)、[`main.go`](cmd/colab-worker/main.go)）**：`colab-worker` 升级至 `2.7.2`；`post-export-hook` 新增 `--async-upload` 与 `--dir-exports` 异步上报，rclone 上传、Google Drive 挂载拷贝与本地归档全部转入后台 FIFO 协程执行，不再阻塞下一部视频的下载与 Jasna 编码；当批量/目录任务全部推理完成后立即切换为纯上传态并提前释放算力与 Key 并发槽位，节点等待队列及多节点任务池调度器可在上传未结束前立即启动下一个任务。
  - **单任务源视频提前清理与多子进程可中断取消（[`task.go`](cmd/colab-worker/task.go)、[`upload.go`](cmd/colab-worker/upload.go)）**：单任务在 Jasna 推理完成后立即释放租约并清理临时拉取的源视频，尽早腾出磁盘空间；上传重试退避期始终保留 `last_stage=uploading` 防止误占算力槽位；支持并发子进程统一中断及上下文取消。
  - **服务端多卡调度与流水线进度聚合适配（[`scheduler.go`](internal/jasna/scheduler.go)、[`parser.go`](internal/jasna/parser.go)）**：修复多卡节点在任务池状态同步前误计纯上传任务 GPU 占用的竞态，完善外部任务进入纯上传态后的即时唤醒调度，并优化 `ComputeBatchProgress` 在后台上传与前台推理并行时准确追踪当前计算项并保留后台上传项进度贡献，同步补充单元测试。

## [0.9.35] - 2026-12-09

### 新增特性

- **Web 与 iOS 文件管理器支持从视频文件单选/多选快捷创建并发布 Jasna 任务（[`JasnaCreateTaskModal.tsx`](web/src/components/JasnaCreateTaskModal.tsx)、[`FileManagerPanel.tsx`](web/src/components/FileManagerPanel.tsx)、[`RcloneFilesPanel.tsx`](web/src/components/RcloneFilesPanel.tsx)、[`UnifiedFileWorkspace.tsx`](web/src/components/UnifiedFileWorkspace.tsx)、[`App.tsx`](web/src/App.tsx)、[`JasnaPublishTaskSheet.swift`](ios/ColabManager/Features/Jasna/JasnaPublishTaskSheet.swift)、[`FileManagerView.swift`](ios/ColabManager/Features/More/Files/FileManagerView.swift)、[`RcloneFilesPanelView.swift`](ios/ColabManager/Features/More/Files/RcloneFilesPanelView.swift)）**：
  - 在节点本地文件列表与 rclone 云盘文件列表中均新增视频文件快捷「创建任务」行内按钮（iOS 同步加入长按上下文菜单）及多选工具栏「创建任务 (N)」入口（自动过滤目录与非视频文件并保留列表显示顺序，上限 50 个）；
  - 点击后直接拉起 Jasna 任务发布弹窗/表单并自动预填对应输入源与路径：节点单文件自动切换为指定节点 + `节点文件 (remote)`、多选自动切换为 `节点多文件 (batch)`、云盘单选/多选自动切换为 `rclone 路径`。
- **Jasna Key 池管理器与全局 3 并发进程配额调度（Worker + 后端 + Web + iOS）**：
  - **Worker 零密钥文件落地与安全脱敏（[`cmd/colab-worker`](cmd/colab-worker/main.go)、[`nvidia_jasna.go`](cmd/colab-worker/nvidia_jasna.go)、[`task.go`](cmd/colab-worker/task.go)、[`queue.go`](cmd/colab-worker/queue.go)）**：`colab-worker` 升级至 `2.7.1`；节点侧仅执行标准 `config-online` 在线激活并将所有输出中的激活码自动脱敏，不在远端节点写入任何明文激活码、`.jasna-key-meta.json`、`key_id` 或代码指纹，彻底避免节点泄漏 Key；并将单节点并发手动上限放开至 `24`。
  - **服务端 Key 关联管控与按名额核减（[`keys_store.go`](internal/jasna/keys_store.go)、[`keys_manager.go`](internal/jasna/keys_manager.go)、[`manager.go`](internal/jasna/manager.go)、[`scheduler.go`](internal/jasna/scheduler.go)、[`config.go`](internal/config/config.go)）**：所有激活码及设备绑定关系仅保存在服务端本地；支持为每个 Key 手动配置**剩余可用并发名额（`0~3`）**以扣除外部占用；同一 Key 可部署激活超过 3 台设备，服务端按各已激活节点上实时在跑的 Jasna 正式任务数及异常退出后的 15 分钟冷却占位名额统筹全局并发配额（`<= max_slots`）；当 Colab 设备被手动释放、自动释放或外部回收离线后，服务端自动清理激活绑定并保留未过期的 15 分钟残余名额冷却租约直至自然释放。
  - **服务端 Key 管理 API、实时 SSE 与部署期选 Key 激活（[`handlers_jasna_keys.go`](internal/server/handlers_jasna_keys.go)、[`handlers_jasna.go`](internal/server/handlers_jasna.go)、[`handlers_task_pool.go`](internal/server/handlers_task_pool.go)、[`events.go`](internal/server/events.go)）**：新增 Key 增删改查、批量导入、单节点激活及 `jasna_keys` 全局 SSE 实时推送；批量部署支持 `auto_activate` 与 `preferred_key_ids`，在部署与节点激活阶段配置或均衡分配 Key，不在发布任务时暴露 Key 选择。
  - **Web 控制台与 iOS SwiftUI 客户端适配（[`JasnaKeyManagerModal.tsx`](web/src/components/JasnaKeyManagerModal.tsx)、[`JasnaBatchDeployModal.tsx`](web/src/components/JasnaBatchDeployModal.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaKeyManagerSheet.swift`](ios/ColabManager/Features/Jasna/JasnaKeyManagerSheet.swift)、[`JasnaBatchDeploySheet.swift`](ios/ColabManager/Features/Jasna/JasnaBatchDeploySheet.swift)、[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift)）**：新增紧凑型「Key 管理」面板（展示 `并行 X/Y`、冷却占位与 `已激活 N 台`，移除 `已满载` 徽章与 `0600` 提示文字，删除 Key 需二次确认），修复 iOS Key 列表行与详情页中的「已绑定」文案为「已激活」并去除重复设备计数与右侧冗余 `X/3` 胶囊、放宽节点名两行展示防止文字截断；支持单个/批量导入与快捷调整可用次数（`0~3`）、多卡节点追加 Key；在批量部署与单节点激活中支持选择特定 Key 或自动均衡分配，并从任务发布弹窗/表单中移除 Key 配置项，同步补充 Worker、服务端、调度器及 iOS 解码单元测试。

### 功能与体验优化

- **统一 Web 与 iOS 任务创建及输入来源命名与操作文案（[`jasna.ts`](web/src/constants/jasna.ts)、[`JasnaCreateTaskModal.tsx`](web/src/components/JasnaCreateTaskModal.tsx)、[`RemoteVideoPickerModal.tsx`](web/src/components/RemoteVideoPickerModal.tsx)、[`JasnaKeyManagerModal.tsx`](web/src/components/JasnaKeyManagerModal.tsx)、[`JasnaModels.swift`](ios/ColabManager/Core/Models/JasnaModels.swift)、[`JasnaTaskPoolModels.swift`](ios/ColabManager/Core/Models/JasnaTaskPoolModels.swift)、[`JasnaPublishTaskSheet.swift`](ios/ColabManager/Features/Jasna/JasnaPublishTaskSheet.swift)、[`RemoteVideoPickerSheet.swift`](ios/ColabManager/Features/Jasna/RemoteVideoPickerSheet.swift)）**：
  - 统一 Web 与 iOS 端 6 种输入来源标签、选择器标题与任务来源徽章命名（`URL 直链` / `rclone 路径` / `共享路径` / `节点单视频` / `节点多视频` / `节点目录`）；
  - 对齐手动添加按钮为 `添加`、视频选择按钮为 `选择视频` / `多选视频` / `选择目录`、选择器标题为 `选择节点视频` / `多选节点视频` / `选择节点目录`、多视频处理方式为 `拆分为独立任务` / `合并为单节点批处理`、执行模式为 `正式修复` / `试用测速`，以及 Web Key 激活下拉的 `追加 Key` 文案。
- **调整服务端本地持久化存储目录至项目 `data/` 目录（[`config.go`](internal/config/config.go)、[`main.go`](cmd/jasna-studio/main.go)、[`handlers_settings.go`](internal/server/handlers_settings.go)、[`.gitignore`](.gitignore)）**：
  - 将服务端默认存储目录从 `~/.config/colab-web` 统一切换为当前项目/可执行文件同级 `data/` 目录（支持通过 `-data-dir` 启动参数或 `JASNA_STUDIO_DATA_DIR` 环境变量自定义，同时在 `/api/settings` 中返回 `data_dir`），所有持久化配置、Key 池、任务池/历史日志、事件日志、运行时告警及托管账号凭据与 SSH 密钥均存放于 `data/` 下，并将 `/data/` 加入 `.gitignore`；
  - 不对旧 `~/.config/colab-web` 目录执行自动迁移或读取；当检测到用户手动迁入 `data/config.json` 中残留 `.config/colab-web/...` 历史绝对路径时自动在内存重定位至当前 `data/` 目录，避免仍误读写旧目录。
- **彻底移除前后端与 Worker 的 Jasna Key 解绑/反激活残留代码，并修正 15 分钟在线授权冷却计时与名额占位模型（Go + Web + iOS，[`keys_store.go`](internal/jasna/keys_store.go)、[`keys_manager.go`](internal/jasna/keys_manager.go)、[`scheduler.go`](internal/jasna/scheduler.go)、[`handlers_jasna_keys.go`](internal/server/handlers_jasna_keys.go)、[`JasnaKeyManagerModal.tsx`](web/src/components/JasnaKeyManagerModal.tsx)、[`JasnaKeyManagerSheet.swift`](ios/ColabManager/Features/Jasna/JasnaKeyManagerSheet.swift)）**：
  - 鉴于 Jasna 在线激活不支持客户端解绑或吊销，完全移除 `DELETE /api/sessions/{name}/jasna/keys/{keyId}`、服务端 `DeactivateNodeKey` / `RemoveBinding`、Worker `deactivate-key` 子命令以及 Web/iOS 对应 API 客户端方法；
  - 将 15 分钟在线授权冷却计时锚定为 **Jasna 视频任务启动时间（`jasnaStartedAt + 15 分钟`）**：当异常终止（`failed` / `cancelled` / 远端状态丢失 / 节点离线或回收）发生时仅在运行未满 15 分钟的剩余窗口内占用 1 个冷却名额，已运行满 15 分钟的任务直接豁免并支持立即原地重试（正常 `succeeded` 完成与 `trial` 模式任务同样不产生冷却占位）；
  - 精简调度器冷却/配额阻断/Colab 剩余时间不足提示文案（如 `激活码冷却中（剩 XX）`），并将 Web 任务拖拽分配节点时的悬浮提示条改为自适应换行展示（[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)），解决长原因文本被单行 `...` 截断的问题；
- **统一 iOS VM 视频/目录选择器的加载与切换动画并清理文件列表冗余提示（[`RemoteVideoPickerSheet.swift`](ios/ColabManager/Features/Jasna/RemoteVideoPickerSheet.swift)、[`FileManagerView.swift`](ios/ColabManager/Features/More/Files/FileManagerView.swift)）**：
  - 为 `RemoteVideoPickerSheet`（单选/多选 VM 视频与目录选择）及 `RemoteDirectoryPickerSheet`（移动/复制目录选择）接入与主文件管理器一致的顶部 `FileLoadingProgressStrip` 进度流光条、`FileSkeletonRow` 骨架屏、轻触感反馈及前进/后退方向滑动淡入动画（适配减弱动态效果）；
  - 清理 `FileManagerView` 文件列表底部的冗余说明 footer 文案；
  - 将冷却控制从单次失败整机硬锁改造成 Key 级残余名额占位模型：支持同任务 ID 跨持久化/调度器/远端概览去重及多任务异常叠加占位，在 Key 仍有空闲并发名额时允许继续调度或 15 秒原地重试，仅当全局 `运行中 + 调度中 + 冷却占位 >= max_slots` 时阻断并仅在任务等待原因/状态栏中反馈限制与倒计时，同时支持在仅剩冷却占位而无运行中任务时删除 Key；
  - 新增**运行时 3 设备 / 15 分钟授权限制自动识别防护层**（[`parser.go`](internal/jasna/parser.go)、[`task.go`](cmd/colab-worker/task.go)）：当未在系统登记外部占用的 Key 在任意节点运行中触发官方 `in use on three devices` / `in use on 3 devices` / `wait 15 minutes` 等限制报错时，Worker 优先保留该报错并直接等待满 15 分钟避让，服务端同步识别（含 `retrying` / `failed` 及独立任务）、持久化 `limit_blocked_until` 至 Key 级别并立即拦截同 Key 下其余节点的派发；同时清理 Web 与 iOS Key 管理器及算力节点卡片/选择器中的冷却倒计时与限制文案，将所有 15 分钟限制与倒计时通知收敛至任务本身。
- **优化 Key 管理器已激活机器展示、移除解绑/吊销 `×` 按钮与「一键激活」功能（Web + iOS，[`JasnaKeyManagerModal.tsx`](web/src/components/JasnaKeyManagerModal.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaKeyManagerSheet.swift`](ios/ColabManager/Features/Jasna/JasnaKeyManagerSheet.swift)、[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)、[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift)）**：
  - 将 Web Key 管理器中原本带 `×` 按钮的绑定芯片改版为整洁的双列只读已激活机器状态行（展示节点在线状态、运行进程数/调度中/空闲及冷却倒计时）；
  - 由于激活码在节点激活后无法吊销，移除 Web 与 iOS 端 Key 管理器和节点环境管理中的全部 `×` /「解绑」操作入口；
  - 移除 Web 与 iOS Key 管理器顶部工具栏/概览中的「一键激活」按钮及相关批量激活预演界面。
- **隐藏任务中心算力节点与运行中任务卡片上的 `Key` 标识，并迁移至任务详情模态框展示（Web + iOS，[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)、[`JasnaTaskDetailModal.tsx`](web/src/components/JasnaTaskDetailModal.tsx)、[`JasnaManagedTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaManagedTaskDetailSheet.swift)）**：
  - 移除 Web「算力节点概览」与「运行中的任务」卡片上的 `Key: ...` 及 Key 配额上限阻断提示徽章，保持卡片视觉简洁（Key 绑定标识与操作保留在节点环境管理页内）；
  - 在 Web「任务详情」模态框及 iOS `JasnaManagedTaskDetailSheet` 的头部标签、元数据摘要与调度执行记录（Attempts）中补充授权 Key 标识展示。
- **优化 iOS 节点环境卡片停用状态与底部操作栏布局并移除操作系统徽章（[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)）**：
  - 移除状态标签区中冗余的操作系统版本徽章（如 `Ubuntu 24.04.3 LTS`）及重复的「已停用派发」小胶囊；
  - 将「启用」绿色快捷操作内聚到「已停用派发」提示条右侧同行，消除底部的通栏大绿按钮与多行主次按钮冲突；未部署且启用状态下平衡排版「一键部署 Jasna LTX」与次级操作行（`环境预检` + `停用节点`）。
- **统一优化 Web「历史推理与下载记录」列表项视觉一致性与亮暗色对比度（[`VideoDownloadPanel.tsx`](web/src/components/VideoDownloadPanel.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)）**：
  - 为 `DownloadBatchRow` 新增扁平 `list` 视图模式并移除历史列表外层冗余内边距与卡片框，对齐左右边界及操作按钮基线；
  - 为下载行补齐与推理行一致的「下载 / 并发 N」前置标签、任务 ID、完成计数、`MM-DD HH:MM:SS · 用时` 及着色目标目录行，收敛已结束下载记录的静态满条进度条（仅运行中展示），并修复浅色模式下部分文字与标签对比度偏淡的问题。
- **Web 与 iOS 文件管理列表支持交叉识别 Jasna 任务状态（[`fileTaskMatch.ts`](web/src/utils/fileTaskMatch.ts)、[`FileManagerPanel.tsx`](web/src/components/FileManagerPanel.tsx)、[`RcloneFilesPanel.tsx`](web/src/components/RcloneFilesPanel.tsx)、[`FileTaskMatchHelper.swift`](ios/ColabManager/Features/More/Files/FileTaskMatchHelper.swift)、[`FileManagerView.swift`](ios/ColabManager/Features/More/Files/FileManagerView.swift)、[`RcloneFilesPanelView.swift`](ios/ColabManager/Features/More/Files/RcloneFilesPanelView.swift)）**：
  - 在节点本地文件与 rclone 云盘文件列表中（含终端分屏及 Jasna Studio 磁盘浏览弹窗），基于任务池输入路径、批量子项、目录及输出/归档路径自动匹配并展示 **修复中**（含进度百分比与呼吸圆点）、**队列中**、**已完成** 状态徽章，支持 Colab Drive 挂载目录（`/content/drive/MyDrive/...`）与 rclone 云盘路径双向交叉识别（优先显示更高优先级状态，忽略失败与取消状态）；
  - 处于「修复中」或「队列中」的文件会自动禁用行内重复「创建 Jasna 任务」按钮，而「已完成」文件仍保留点击重新发起能力。
- **创建 Jasna 任务自动忽略完全重复的路径与链接（Go + Web + iOS，[`pool_models.go`](internal/jasna/pool_models.go)、[`publish_dedupe.go`](internal/jasna/publish_dedupe.go)、[`scheduler.go`](internal/jasna/scheduler.go)、[`JasnaCreateTaskModal.tsx`](web/src/components/JasnaCreateTaskModal.tsx)、[`JasnaPublishTaskSheet.swift`](ios/ColabManager/Features/Jasna/JasnaPublishTaskSheet.swift)）**：
  - 发布任务前由调度器串行原子比对等待队列（`pending`/`paused`）、运行中任务（`dispatching`/`running`）、外部运行中任务（含目录任务与批量任务中未终态的子项）以及单次提交内部的输入项，严格匹配归一化后完全相同的 URL（忽略大小写域名、默认端口与 `#fragment`，保留精确路径与参数）、rclone 路径、本地/共享路径及批处理目录，自动忽略重复项，同时允许已结束（`succeeded`/`failed`/`cancelled`）或不同 URL/不同目录的任务正常创建；
  - API 返回 `skipped_duplicates` 与 `skipped_items` 明细，Web 与 iOS 端在部分或全部忽略时均给出清晰的状态提示。
- **统一优化 Web「Jasna LTX 视频修复控制台」顶部标题栏与双模式工具栏排版，并移除 Web 与 iOS 端「自动监听」开关（[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)、[`NodeSelect.tsx`](web/src/components/NodeSelect.tsx)、[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift)）**：
  - 将「多节点任务中心」与「节点环境管理」二级工具栏统一收整进同高度 `h-8` / 同圆角卡片容器内，去除任务中心与页面副标题重复的冗余文字，收紧为就绪节点徽章与核心计数条；
  - 移除 Web 端「自动监听」按钮与 iOS 端菜单中的「暂停/开启实时监听」选项并始终保持实时持续监听；修复 `NodeSelect` 组件因 `py-2` 与固定 `h-8` 冲突导致下拉文字底部被裁切的显示问题，引入原生 `size="sm" | "md"` 尺寸规范；次级功能按钮收敛为统一中性底色，并在主操作按钮前加入分隔线。
- **重构 Web「独立批量视频下载」弹窗与表单排版并新增用户习惯记忆（[`VideoDownloadPanel.tsx`](web/src/components/VideoDownloadPanel.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)）**：
  - 将弹窗收敛为 `2xl` 紧凑宽度并将说明移入标题副标题，拆分为「视频下载链接」与「远端保存目录及并发校验」两组清晰卡片，将并发下拉升级为 `1x~4x` 分段按钮并整理底部「取消 / 开始批量下载」操作行；
  - 接入基于 `localStorage`（`colab_video_download_prefs_v1`）的用户习惯持久化，自动记忆各节点最后保存目录、最近使用的 4 个自定义目录快捷标签、并发线程数、「跳过已存在文件」与「校验视频流 (ffprobe)」选项，并过滤相对路径默认值（如 `inputs`）避免提交校验失败。
- **移除 Web 新建/发布任务弹窗顶部冗余「高级参数」按钮（[`JasnaCreateTaskModal.tsx`](web/src/components/JasnaCreateTaskModal.tsx)）**：仅保留弹窗底部「高级编码 / LTX / 超分参数」右侧展开入口，减少标题栏冗余按钮。
- **Web 与 iOS「文件管理」改为与实时终端一致的默认不加载设备模式（[`App.tsx`](web/src/App.tsx)、[`Files.tsx`](web/src/pages/Files.tsx)、[`Terminal.tsx`](web/src/pages/Terminal.tsx)、[`FileManagerView.swift`](ios/ColabManager/Features/More/Files/FileManagerView.swift)）**：
  - 直接进入文件管理页面时默认不自动连接或拉取任何节点目录，而是展示选节点启动卡片（「打开文件 / 打开文件管理」）；从设备卡片、总览或 Jasna 面板显式点击进入指定节点文件/云盘时仍自动直达加载；
  - Web 端同步提供「关闭」当前设备视图按钮，并限制实时终端在未打开任何子终端标签时不提前通过右侧文件分屏触发目录请求。
- **清理 Web 硬件遥测冗余「Colab 官网直达」卡片并紧凑化总览预警横幅与终端空状态（[`Devices.tsx`](web/src/pages/Devices.tsx)、[`Dashboard.tsx`](web/src/pages/Dashboard.tsx)、[`NodeSelect.tsx`](web/src/components/NodeSelect.tsx)、[`Terminal.tsx`](web/src/pages/Terminal.tsx)）**：
  - 移除「设备硬件遥测」右侧面板与左侧设备卡片重复的「Colab 官网直达」区块；
  - 将总览页「设备剩余使用时间预警」及低余额预警横幅收紧为同行横向布局，设备明细展示为紧凑胶囊，右侧操作按钮与内容同行垂直居中对齐；
  - 将终端空状态收整为居中启动卡片，节点选择器与「创建终端」按钮等高对齐，节点来源与账号标签规整置于选择器上方行。
- **为 Web 与 iOS 端 GPU「负载」与「显存」指标补充识别图标（[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`Devices.tsx`](web/src/pages/Devices.tsx)、[`StatusBadge.swift`](ios/ColabManager/Components/StatusBadge.swift)、[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)、[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)、[`DeviceDetailView.swift`](ios/ColabManager/Features/Devices/DeviceDetailView.swift)、[`JasnaPreflightSheet.swift`](ios/ColabManager/Features/Jasna/JasnaPreflightSheet.swift)）**：分别为 GPU 负载与显存标签统一添加仪表盘（`Gauge` / `gauge.with.dots.needle.67percent`）和显存芯片（`MemoryStick` / `memorychip`）图标，增强监控条目的视觉辨识度。
- **重构 Web「编辑账号配置」弹窗排版设计（[`EditAccountModal.tsx`](web/src/components/EditAccountModal.tsx)）**：
  - 将弹窗宽度由 `4xl` 收敛为更紧凑协调的 `2xl` 并开启保存期间防误关保护（`busy={saving}`），将操作栏移入弹窗原生 `footer` 固定底栏；
  - 将上方散落字段整合为「基础信息」分组卡片：对齐双栏「显示名称」与带 `CU` 单位后缀的「低余额预警阈值」、统一「备注」输入框高度、为「标签色标」增加边框条与实时 `AccountBadge` 预览，并将「启用该账号」升级为带 `已启用 / 已停用` 状态徽章的 `SwitchToggle` 开关行；同步统一「独立代理覆盖」卡片底色。
- **区分 Web 与 iOS 节点环境状态胶囊可点击态样式（[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`StatusBadge.swift`](ios/ColabManager/Components/StatusBadge.swift)、[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)）**：为支持点击交互的状态胶囊（如「待激活」、「Drive 已挂载 / 传输配置」及可解绑 Key 胶囊）添加清晰外圈描边，不可点击的纯状态展示胶囊（如 `Worker`、`已激活`、`驱动不兼容`、`等待`、`并发`）统一保持无边框底色样式。
- **简化 Web 与 iOS 已激活节点的 Key 状态展示（[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)）**：移除已激活设备上多余的「旧版激活」标签及 `+ Key`（含 iOS 双加号）按钮；托管激活展示已绑定 Key 胶囊，直接激活仅展示已激活状态，不再区分新旧版本。
- **统一 iOS 端左滑删除 / 停止 / 释放 / 解绑操作按钮为红色警示配色（[`DevicesView.swift`](ios/ColabManager/Features/Devices/DevicesView.swift)、[`JasnaKeyManagerSheet.swift`](ios/ColabManager/Features/Jasna/JasnaKeyManagerSheet.swift)、[`ServerProfilesView.swift`](ios/ColabManager/Features/More/Settings/ServerProfilesView.swift)）**：为全局所有列表 `.swipeActions` 中的删除、停止、释放及节点解绑按钮统一显式指定 `.tint(.red)`，提升危险操作辨识度（避免受全局橙/琥珀主题色影响）。
- **Web 端「算力节点概览」与「运行中的任务」新增双向悬停联动高亮（[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)）**：
  - 鼠标悬停运行中任务或存在运行中任务的算力节点卡片时，均统一使用柔和浅绿色微亮风格同步标识目标节点与关联任务，并轻度柔化无关卡片。
- **新增系统设置「运行 Jasna 任务时禁止释放 Colab 设备」开关（Go + Web + iOS，[`config.go`](internal/config/config.go)、[`manager.go`](internal/jasna/manager.go)、[`handlers_settings.go`](internal/server/handlers_settings.go)、[`handlers_sessions.go`](internal/server/handlers_sessions.go)、[`Settings.tsx`](web/src/pages/Settings.tsx)、[`Devices.tsx`](web/src/pages/Devices.tsx)、[`Dashboard.tsx`](web/src/pages/Dashboard.tsx)、[`SettingsView.swift`](ios/ColabManager/Features/More/Settings/SettingsView.swift)、[`DevicesView.swift`](ios/ColabManager/Features/Devices/DevicesView.swift)、[`DeviceDetailView.swift`](ios/ColabManager/Features/Devices/DeviceDetailView.swift)）**：
  - 在系统设置 Colab 配置中新增 `colab_block_stop_when_jasna_running`（默认关闭）；
  - **开启时**：Web 与 iOS 节点停止/释放按钮在节点有运行中或调度中 Jasna 任务时直接禁用并给出原因提示，服务端 `POST /api/sessions/{name}/stop` 同步返回 `409 Conflict` 拦截；**关闭时**：保持原有双重高危确认弹窗提示；同步补充服务端与调度器单元测试（[`manager_test.go`](internal/jasna/manager_test.go)、[`server_test.go`](internal/server/server_test.go)）。
- **算力节点「停止并释放 Colab」增加运行中 Jasna 任务二次强制确认提示（Web + iOS，[`jasnaNodeTasks.ts`](web/src/utils/jasnaNodeTasks.ts)、[`Devices.tsx`](web/src/pages/Devices.tsx)、[`Dashboard.tsx`](web/src/pages/Dashboard.tsx)、[`AppStore.swift`](ios/ColabManager/Core/State/AppStore.swift)、[`DevicesView.swift`](ios/ColabManager/Features/Devices/DevicesView.swift)、[`DeviceDetailView.swift`](ios/ColabManager/Features/Devices/DeviceDetailView.swift)）**：
  - 结合节点会话运行标签、`taskPool` 活跃任务列表与算力节点槽位状态，在用户点击「停止并释放 Colab」首次确认后若检测到当前节点仍有 Jasna 任务正在运行或调度中，自动弹出红色二次高危确认提示（展示运行中任务数量与任务名称预览），确认「强制停止并释放」后才执行释放，避免误停运行中的修复任务。
- **按原生 iOS 交互规范重构「Jasna Key 管理器」（[`JasnaKeyManagerSheet.swift`](ios/ColabManager/Features/Jasna/JasnaKeyManagerSheet.swift)）**：
  - 采用标准 `.insetGrouped` 列表与层次推入导航（`NavigationLink` 进入独立 Key 详情页调整本机可用次数、编辑名称备注、绑定/解绑节点与删除），移除列表行内拥挤的操作小图标，将「启用 / 禁用」与「删除」移入原生右端左滑操作（`.swipeActions`）及长按上下文菜单（`.contextMenu`）；
  - 将添加单个 Key、批量导入与一键激活预览方案拆分为右上角「+」菜单与原生 `.sheet` 表单，支持下拉刷新（`.refreshable`），并修复可用额度为 `0/3` 时进度条误显示满格的问题。
- **文件管理器「移动到 / 复制到」升级为可视化目录选择器，并重构 Web 行内与「更多」菜单分层（Web + iOS，[`RemoteDirPicker.tsx`](web/src/components/RemoteDirPicker.tsx)、[`FloatingMenu.tsx`](web/src/components/ui/FloatingMenu.tsx)、[`FileManagerPanel.tsx`](web/src/components/FileManagerPanel.tsx)、[`RcloneFilesPanel.tsx`](web/src/components/RcloneFilesPanel.tsx)、[`FileManagerView.swift`](ios/ColabManager/Features/More/Files/FileManagerView.swift)）**：
  - Web 与 iOS 端节点文件管理器的「移动到...」（含 iOS「复制到...」）从纯文本路径输入框升级为可视化远程目录浏览器：支持逐层进入子目录、面包屑与返回上级、快捷目录切换、当前位置新建子文件夹、手动输入路径点击「定位」同步跳转，以及移动时自动屏蔽/拦截源目录及其子目录；
  - Web 端节点与 Rclone 文件列表的 `...`「更多操作」弹窗改为基于 `document.body` Portal 全局浮层定位并自动上下翻转，彻底避免被列表滚动容器裁切；同时重新划分高频与低频操作，行外保留传云盘、插路径到终端、下载、复制路径与删除，行外与 `...` 菜单之间完全去重。
- **文件管理器支持文件夹一键「打包 ZIP 并下载」（后端 + Web + iOS，[`service.go`](internal/filesvc/service.go)、[`service.go`](internal/colab/service.go)、[`handlers_files.go`](internal/server/handlers_files.go)、[`FileManagerPanel.tsx`](web/src/components/FileManagerPanel.tsx)、[`FileManagerView.swift`](ios/ColabManager/Features/More/Files/FileManagerView.swift)）**：
  - 后端 `/api/sessions/{name}/files/download` 新增 `archive=zip` 模式：针对本机、SSH 与 Colab 节点的指定目录（含空子目录），在临时目录打包 ZIP 后直接流式下发 `<目录名>.zip`，并在传输完成或中断后自动清理临时压缩包，不污染原目录；同步补充服务端 ZIP 流式下载单元测试（[`handlers_files_test.go`](internal/server/handlers_files_test.go)）；
  - Web 与 iOS 端文件管理器在文件夹行与菜单中提供统一下载图标及「打包 ZIP 并下载」入口，点击即可自动打包并下载到本地或调用系统分享。
- **文件管理器限制仅常见文本格式可在线打开，其余文件禁止打开并仅提供下载（Web + iOS，[`FileManagerPanel.tsx`](web/src/components/FileManagerPanel.tsx)、[`FileModels.swift`](ios/ColabManager/Core/Models/FileModels.swift)、[`FileManagerView.swift`](ios/ColabManager/Features/More/Files/FileManagerView.swift)）**：
  - 统一 Web 与 iOS 端节点文件管理器的可编辑文本白名单（支持 `.txt`、`.json`、`.srt`、`.ass`、`.vtt`、`.md`、`.log`、`.yaml`/`.yml`、`.toml`、`.ini`、`.conf`、常见脚本与源码等，明确排除 `.ts` 视频与二进制格式）；
  - 非文本文件禁止在线打开与编辑，Web 行内与 iOS 列表行统一使用纯下载图标操作（保持整列对齐），右键/长按菜单同步隐藏在线编辑入口并仅保留下载与文件管理操作。
- **文件管理器新增选择文件批量「复制路径」功能（Web + iOS，[`FileManagerPanel.tsx`](web/src/components/FileManagerPanel.tsx)、[`RcloneFilesPanel.tsx`](web/src/components/RcloneFilesPanel.tsx)、[`FileManagerView.swift`](ios/ColabManager/Features/More/Files/FileManagerView.swift)、[`RcloneFilesPanelView.swift`](ios/ColabManager/Features/More/Files/RcloneFilesPanelView.swift)）**：
  - Web 与 iOS 端的节点文件管理器和 Rclone 云盘文件管理器在多选工具栏均新增「复制路径」按钮：按当前列表显示顺序提取已选条目完整路径，多选时以换行符分隔批量写入系统剪贴板（Web 同步补充非 HTTPS 局域网剪贴板兜底与桌面端行内快捷复制按钮；iOS 为批量工具栏补充横向平滑滚动避免小屏按钮换行），方便直接粘贴到 Jasna 批量任务输入或终端中使用。
- **重构 Web「批量部署 Jasna」弹窗部署选项卡片排版（[`JasnaBatchDeployModal.tsx`](web/src/components/JasnaBatchDeployModal.tsx)）**：
  - 将原双栏并排导致高度不齐且文字折行的「预下载 LTX 模型权重」与「同步检查升级」选项调整为单列统一分组卡片，拆分主标题与说明副标题，将「下载引擎」下拉选择器对齐至右侧同行，并增加图标、选中高亮底色与 `update` 状态徽章。

### 问题修复

- **切换 iOS CI 构建 Runner 至 macOS 27（`xcode-27`）以解决 `macos-15` 资源紧张失败的问题（[`ios-unsigned-ipa.yml`](.github/workflows/ios-unsigned-ipa.yml)）**：针对 GitHub Actions `macos-15` 执行机排队超时/分配失败问题，将 `Build iOS Unsigned IPA` workflow 的 `runs-on` 切换为 GitHub Actions 官方 macOS 27（Arm64）镜像标签 `xcode-27`。
- **修复 iOS 云盘文件面板编译报错导致 GitHub Actions `Build iOS Unsigned IPA` 构建失败的问题（[`RcloneFilesPanelView.swift`](ios/ColabManager/Features/More/Files/RcloneFilesPanelView.swift)）**：新增 `isArchiveEntry(_:)` 辅助判断方法并修复 `entryIcon(_:)` 中遗漏声明局部变量 `lower` 导致的 Swift `cannot find 'lower' in scope` 编译错误。
- **修复 iOS「新建视频任务」表单「影片输入源」行样式错乱与按钮拥挤的问题（[`JasnaPublishTaskSheet.swift`](ios/ColabManager/Features/Jasna/JasnaPublishTaskSheet.swift)）**：
  - 将「节点多文件」中原本挤在同一行的手动输入与「添加 / 浏览多选」拆分为规范输入行（胶囊式「添加」按钮 + 回车提交）与全宽「从节点浏览并多选视频」原生入口行，为单文件/目录「浏览」按钮补充胶囊样式与 `.buttonStyle(.borderless)` 防误触，并对齐各行 `.listRowSeparatorLeading` 分隔线；
  - 为已添加文件列表增加「清空」快捷按钮、文件名与父目录分层展示、序号徽章、`chevron.up/down` 排序与红色移除/左滑删除。
- **修复 iOS 端「多选 VM 视频 / 选择远程文件」右侧空白区域点击无反应的问题（[`RemoteVideoPickerSheet.swift`](ios/ColabManager/Features/Jasna/RemoteVideoPickerSheet.swift)）**：为目录行与视频行的 `.plain` 按钮标签补充 `.frame(maxWidth: .infinity, alignment: .leading)` 与 `.contentShape(Rectangle())`，确保整行任意横向位置均可正常触发进入目录或勾选切换。
- **修复 Web 模态框 / 抽屉开启时鼠标滚轮仍滚动主界面滚动条的问题（[`useScrollLock.ts`](web/src/utils/useScrollLock.ts)、[`Modal.tsx`](web/src/components/ui/Modal.tsx)、[`Layout.tsx`](web/src/components/Layout.tsx)、[`TerminalModal.tsx`](web/src/components/TerminalModal.tsx)、[`LogCenterDrawer.tsx`](web/src/components/LogCenterDrawer.tsx)）**：
  - 新增支持嵌套计数的全局滚动锁 Hook `useScrollLock`，在弹窗/抽屉或移动端侧栏开启时锁定 `html`/`body` 与主内容区 `[data-app-scroll-container="true"]` 滚动并自动补偿滚动条宽度，防止页面横向抖动；
  - 将 `Modal`、`TerminalModal` 与 `LogCenterDrawer` 统一通过 `createPortal(..., document.body)` 挂载到顶层 DOM，并为遮罩层与内部滚动区添加 `overscroll-none` / `overscroll-contain`，彻底阻断滚轮与触摸滚动事件穿透到主界面。
- **修复 Web 新建任务弹窗「参数预设」栏选中预设后「删除」按钮溢出外框的问题（[`JasnaCreateTaskModal.tsx`](web/src/components/JasnaCreateTaskModal.tsx)）**：收窄左侧预设下拉占比并移除右侧 `sm:flex-nowrap` 强制不换行及过宽输入框最小宽度，同步优化浅色主题按钮文字对比度，确保「保存新预设 / 更新 / 删除」三按钮完整容纳在容器内。

## [0.9.34] - 2026-12-09

### 问题修复

- **修复任务日志归档重复保存 `pool_*.log` 与 `node_*.log` 两份相同文件的问题（[`task_log_store.go`](internal/jasna/task_log_store.go)、[`task_logs_sync.go`](internal/jasna/task_logs_sync.go)、[`task_store.go`](internal/jasna/task_store.go)、[`manager.go`](internal/jasna/manager.go)）**：
  - 将 `TaskLogStore` 统一为单份规范归档：任务池任务仅保存 `pool_<managedTaskID>.log`，节点独立任务/外部任务及旧重试记录仅保存 `node_<sessionHash>_<remoteTaskID>.log`，管理端与节点端日志查询/流式接口均通过任务归属解析统一读取对应归档，避免写入双份完全相同的日志内容；
  - 在 `Manager` 启动初始化及任务同步阶段增加自动去重迁移逻辑（`deduplicateArchivedTaskLogs` / `PromoteSessionToManaged`），自动清理磁盘上已存在的重复 `node_*` 副本并将孤立的 `node_*` 日志迁移为 `pool_*` 归档，并补充覆盖启动去重、外部任务与跨节点重试场景的单元测试（[`task_log_store_test.go`](internal/jasna/task_log_store_test.go)、[`task_logs_sync_test.go`](internal/jasna/task_logs_sync_test.go)）。

## [0.9.33] - 2026-12-09

### 新增特性

- **Telegram 导出与上传实时进度看板（后端 + Web + iOS）**：
  - **全局单条原地刷新看板（[`telegram_progress.go`](internal/notify/telegram_progress.go)、[`telegram.go`](internal/notify/telegram.go)、[`events.go`](internal/server/events.go)、[`handlers_settings.go`](internal/server/handlers_settings.go)、[`main.go`](cmd/jasna-studio/main.go)）**：新增 `notify_task_progress`（默认开启）与 `task_progress_interval_sec`（默认 `15` 秒，允许 `5~300` 秒）配置项（[`config.go`](internal/config/config.go)）；当任务中心存在处于 `exporting`（合成导出）或 `uploading`（上传影片，含上传重试）阶段的任务时，发送一条全局汇总消息并按间隔调用 `editMessageText` 原地刷新任务池统计总览（总数/运行/排队/完成/失败/导出中/上传中）、10 格进度条、阶段精确百分比（`StageProgress`）及上传目标/速率/ETA 等指标，归零 3 秒防抖后原地收尾汇总并保留原有终态通知。
  - **限流保护与异常自愈**：支持内容指纹去重、`message is not modified` 容错、消息不可编辑时自动重建看板、`HTTP 429` `retry_after` 退避，且常规周期刷新不刷屏审计记录。
  - **阶段精确进度与多端设置适配（[`models.go`](internal/jasna/models.go)、[`pool_models.go`](internal/jasna/pool_models.go)、[`manager.go`](internal/jasna/manager.go)、[`scheduler.go`](internal/jasna/scheduler.go)、[`Settings.tsx`](web/src/pages/Settings.tsx)、[`SettingsView.swift`](ios/ColabManager/Features/More/Settings/SettingsView.swift)）**：新增 `StageProgress` 字段在批量任务中保留当前文件导出/上传精确百分比；同步在 Web 与 iOS 设置页补充「导出与上传实时进度看板」开关与刷新间隔配置，并补充 Go（[`telegram_test.go`](internal/notify/telegram_test.go)、[`config_test.go`](internal/config/config_test.go)、[`server_test.go`](internal/server/server_test.go)）与 iOS（[`ModelDecodingTests.swift`](ios/ColabManagerTests/ModelDecodingTests.swift)）单元测试。

### 功能与体验优化

- **精简 Jasna 任务完成与上传推送消息，消除重复推送与冗余路径字段（[`telegram.go`](internal/notify/telegram.go)、[`scheduler.go`](internal/jasna/scheduler.go)、[`manager.go`](internal/jasna/manager.go)、[`Settings.tsx`](web/src/pages/Settings.tsx)）**：
  - 正式任务完成且已自动上传时，将原本同时触发的「视频修复完成」与「成品已自动上传/归档」合并为单条 `jasna.done` 事件日志与 Telegram 完成推送（仅当用户关闭「视频修复完成」通知而开启「影片上传完成」时，保留独立上传推送兜底），同步消除 Web/iOS 端重复 Toast 弹窗与日志条目；
  - 已上传成品的完成通知与日志明细仅保留「上传目录」并隐藏本地「输出文件 / 输出目录」（仅保留本地未上传任务仍完整展示本地输出路径与红色警示），同时在 `formatJasnaDetailHTML` 中增加单行结构化字段识别与冗余本地输出路径过滤，并更新 Web 设置页订阅开关说明及对应单元测试（[`telegram_test.go`](internal/notify/telegram_test.go)、[`scheduler_test.go`](internal/jasna/scheduler_test.go)、[`downloads_test.go`](internal/jasna/downloads_test.go)）。

### 既有变更摘要

- fix: 修复 iOS 外观同步与列表缩进并稳定就绪概览排序
- feat(jasna): 重构高级参数区为可折叠头部并内联摘要预览
- fix(colab): HTTP 412 配额或活跃会话上限时停止自动重试

## [0.9.32] - 2026-12-09

### 功能与体验优化

- **优化 iOS「Jasna LTX」分段标签栏随滚动分段吸顶交互（[`JasnaTaskCenterView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterView.swift)、[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift)）**：
  - 将「任务中心」与「节点管理」重构为单层 `ScrollView` + `LazyVStack(pinnedViews: [.sectionHeaders])` 两段式吸顶布局：浏览上方概览与算力节点区域时「任务中心 / 节点管理」常驻顶部，向下滚动进入下方任务或历史列表区域时，由「活跃队列 / 历史记录」（或节点管理内的「全部 / 历史推理 / 下载任务」）平滑顶替并常驻顶部，无需滚回上方即可直接切换页签。
- **优化「算力节点就绪概览」排序稳定性，消除随显存/GPU 利用率刷新引起的顺序抖动（后端 + Web + iOS）**：
  - 移除同状态节点按实时 GPU 评分（`Score`）排序的逻辑（仅保留用于自动任务派发选节点），并将 Colab 剩余时长计算精度由 0.01 小时调整为 1 秒粒度（[`scheduler.go`](internal/jasna/scheduler.go)），避免节点卡片顺序在轮询刷新时频繁跳动；
  - 统一后端快照与 `/api/jasna/nodes/readiness` 接口（[`manager.go`](internal/jasna/manager.go)）、Web（[`jasna.ts`](web/src/constants/jasna.ts)）及 iOS（[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)）的同状态排序规则：优先按任务当前进度（部署中按部署进度）降序排列，其次对包含 Colab 时长的设备按剩余可用时间升序排列（剩余越短越靠前），随后按槽位与自然名称确定性兜底，并补充 Go / iOS 单元测试（[`scheduler_test.go`](internal/jasna/scheduler_test.go)、[`JasnaTaskCenterTests.swift`](ios/ColabManagerTests/JasnaTaskCenterTests.swift)）。
- **支持在 Web 任务中心将队列卡片直接拖拽到就绪节点卡片以指定目标节点（[`jasna.ts`](web/src/constants/jasna.ts)、[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)）**：
  - 拖拽本地待调度队列（含仅剩 1 条任务时）支持同时拖放到上方「算力节点就绪概览」中符合条件的就绪节点卡片上，松手后仅将任务调度模式更新为指定该节点（`dispatch.mode = "pinned"`，不会立即启动）；拖放至节点时自动取消队列顺序变更防止误重排，并支持窗口边缘自动滚动；
  - 拖拽过程中实时校验节点就绪状态与节点本地输入限制，对可分配、已分配与不可分配节点及悬浮卡片展示明确的高亮提示与原因说明。

- **优化 Colab 创建设备遇到 HTTP 412（活跃会话/配额上限）时自动停止重试（[`runner.go`](internal/colab/runner.go)、[`manager.go`](internal/jobs/manager.go)、[`ColabDeviceCreateForm.tsx`](web/src/components/ColabDeviceCreateForm.tsx)、[`parser_test.go`](internal/colab/parser_test.go)、[`manager_test.go`](internal/jobs/manager_test.go)）**：
  - 将 `HTTP 412` / `Allocation refused (precondition failed)` / `too many active` 从可自动重试错误移除，保留创建前及失败后的孤儿实例自动对账纳管逻辑，未匹配到孤儿实例时立即停止重试并输出明确的配额上限提示与调度日志；同步更新 Web 创建设备表单的自动重试说明文案。

### 问题修复

- **修复 iOS 亮色/暗色外观切换状态栏配色不同步及「系统设置 → Colab 配置」对比度与控件样式问题（[`ColabManagerApp.swift`](ios/ColabManager/App/ColabManagerApp.swift)、[`SettingsView.swift`](ios/ColabManager/Features/More/Settings/SettingsView.swift)）**：
  - 将应用内外观模式同步应用到 `UIWindow.overrideUserInterfaceStyle`，修复切换至浅色模式时顶部状态栏仍显示白色文字及导航/系统控件外观不同步的问题；
  - 重构 `Colab 配置` 中「派发保护与空闲自动释放」表单行视觉与亮/暗色对比度：移除 `空闲自动释放` 开关在禁用态下的叠加透明度避免浅色背景下「白底白开关」不可见，为设备类型徽章、停发状态胶囊、清空按钮与时/分下拉选择芯片接入 `AppTheme.readableTint` / `insetBackground` / `hairlineBorder` 自适应令牌，并将上限预警提示改为紧凑内联圆角横幅。
- **修复 iOS「发布多节点任务 → 编码与高级参数」展开区域左侧缩进过大与推荐方案卡片左侧被裁切错位的问题（[`JasnaPublishTaskSheet.swift`](ios/ColabManager/Features/Jasna/JasnaPublishTaskSheet.swift)）**：
  - 将 `DisclosureGroup` 替换为 `Form` `Section` 内直接可展开的标题行与条件子行，消除原生 `DisclosureGroup` 附加的整体左侧缩进，并将「推荐配套参数方案」图标与文字改为紧凑 `HStack` 对齐；
  - 将推荐方案横向卡片、快捷 `CQ` 与编码参数预设 `ScrollView(.horizontal)` 提升为 `Section` 直接子行并配置贴边 `listRowInsets` 与内边距，彻底修复首张卡片左侧文字被裁切的问题。
- **修复 Jasna 部署阶段遇到设备重启或网络断开时状态长期卡在「正在部署」且无恢复操作入口的问题（Worker + 后端 + Web + iOS）**：
  - **Worker 死进程对账、信号安全与网络超时保护（[`nvidia_jasna.go`](cmd/colab-worker/nvidia_jasna.go)、[`overview.go`](cmd/colab-worker/overview.go)、[`queue.go`](cmd/colab-worker/queue.go)、[`rclone.go`](cmd/colab-worker/rclone.go)、[`ltx_weights.go`](cmd/colab-worker/ltx_weights.go)、[`ltx_weights_download.go`](cmd/colab-worker/ltx_weights_download.go)、[`main.go`](cmd/colab-worker/main.go)、[`worker_test.go`](cmd/colab-worker/worker_test.go)）**：
    - `overview` 与 `task-logs`（`deploy`）新增部署 `tmux` 存活对账逻辑（带 5s 启动宽限期）：当设备重启或后台进程意外退出时自动清理残留会话并将 `deploy/status.json` 收敛为 `failed`（保留已完成阶段并标记当前阶段可重试），同时记录恢复提示到 `deploy.log`；
    - 新增 `deploy-cancel` 子命令（Worker 升级至 `2.6.11`）支持优雅中断并清理 `cw_jasna_deploy`、回写中断状态及唤醒待执行队列；修复 `cmdDeployStart` 启动失败状态回滚、`cmdDeployRun` 信号捕获与异常退出兜底；
    - 为 `wget`（`--connect-timeout=20 --read-timeout=30 --tries=3`）、`apt-get`、`rclone` 下载与连接校验补充超时控制，并为官方原生与 `hf-cli` 权重下载进程新增 90s 无输出防卡死看门狗；
  - **后端状态兜底对账与取消部署接口（[`manager.go`](internal/jasna/manager.go)、[`handlers_jasna.go`](internal/server/handlers_jasna.go)、[`server.go`](internal/server/server.go)、[`manager_test.go`](internal/jasna/manager_test.go)、[`handlers_task_pool_test.go`](internal/server/handlers_task_pool_test.go)）**：
    - `hydrateRawOverview` 增加服务端死部署对账（兼容尚未升级的旧版 Worker），`GetPendingDeploy` 增加 `queued` 状态超时清理，`cloneOverviewWithQuotaLocked` 将批量排队态透传至节点视图；
    - 新增 `POST /api/sessions/{name}/jasna/deploy/cancel` 接口及 `Manager.CancelDeploy` 方法，在线时终止远端部署（兼容旧版 Worker），远端离线或断网时自动强制重置本地缓存与 `install_locked` 状态并通过 SSE 广播；
  - **Web 与 iOS 端「停止部署」交互控制（[`client.ts`](web/src/api/client.ts)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)、[`APIClient.swift`](ios/ColabManager/Core/Network/APIClient.swift)、[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)、[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift)、[`JasnaTaskLogsSheet.swift`](ios/ColabManager/Features/Jasna/JasnaTaskLogsSheet.swift)、[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)、[`JasnaTaskCenterView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterView.swift)）**：
    - 在节点状态栏、部署进度横幅、部署日志弹窗及多节点任务中心卡片（覆盖 `deploying` 与 `queued` 阶段）均提供「停止部署」/「停止」按钮，支持随时终止卡住的部署或强制重置本地状态，释放后即可直接「从失败阶段继续」或重新部署。

## [0.9.31] - 2026-12-09

### 功能与体验优化

- **支持在节点未部署 Jasna 时提前于「环境节点管理」创建任务并展示待派发队列（Web + iOS）**：
  - 节点环境管理页在未安装或正在部署 Jasna 时不再禁用「新建任务」与 GPU「用此卡创建」入口，允许提前配置任务参数并暂存为锁定当前节点的待派发任务（[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaCreateTaskModal.tsx`](web/src/components/JasnaCreateTaskModal.tsx)、[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift)、[`JasnaPublishTaskSheet.swift`](ios/ColabManager/Features/Jasna/JasnaPublishTaskSheet.swift)）；
  - 节点环境页新增「本节点待派发队列」区块展示已锁定当前节点的本地排队任务及等待原因（如未部署/部署中），部署与在线激活完成后自动调度执行，并补充后端调度单元测试（[`scheduler_test.go`](internal/jasna/scheduler_test.go)）。
- **简化「环境节点管理」入口的新建任务表单（Web + iOS）**：
  - 从具体工作节点的「环境节点管理」视图点击「新建任务」（或 GPU 卡片「用此卡创建」）时，隐藏「算力节点分配策略 / 节点调度」区块及多节点就绪统计，标题与提交按钮精简为当前节点语义（多 GPU 节点保留目标 GPU 选择，单卡节点直接隐藏），提交时自动锁定派发到当前选定节点（`dispatch.mode = "pinned"`）。

### 问题修复

- **修复未开启超分（`none`）时任务参数与详情错误显示为 `none (1080p)` 的语义误导（后端 + Web + iOS）**：
  - **详情与表单展示（[`JasnaTaskDetailModal.tsx`](web/src/components/JasnaTaskDetailModal.tsx)、[`JasnaCreateTaskModal.tsx`](web/src/components/JasnaCreateTaskModal.tsx)、[`JasnaManagedTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaManagedTaskDetailSheet.swift)、[`JasnaPublishTaskSheet.swift`](ios/ColabManager/Features/Jasna/JasnaPublishTaskSheet.swift)、[`JasnaTaskPoolModels.swift`](ios/ColabManager/Core/Models/JasnaTaskPoolModels.swift)）**：当超分算法为 `none` 时，任务详情固定展示 `none (原分辨率)`（兼容历史已落盘的 `upscale_height: 1080` 任务），创建/编辑弹窗在 `none` 状态下将目标高度占位展示为「保持原分辨率」且提交时置 `upscale_height = 0`，同时保留切换回超分算法时恢复原目标高度及配套方案高亮匹配；
  - **后端落盘与变更判定（[`scheduler.go`](internal/jasna/scheduler.go)、[`manager.go`](internal/jasna/manager.go)、[`scheduler_test.go`](internal/jasna/scheduler_test.go)）**：`Publish`、`UpdateTask` 与 `SubmitTask` 在 `upscale == "none"` 时将任务 `UpscaleHeight` 规范化为 `0` 且不覆写全局默认超分高度，`taskExecutionSpecChanged` 在双方均为 `none` 时忽略历史高度差异避免误重置进度，并新增单元测试覆盖。
- **修复未分配节点的排队任务（自动分配 / 自定义节点池）启用「按节点配置」自动上传时误显示「仅保留本地」的问题（后端 + Web + iOS）**：
  - **后端上传策略解析与缓存清理（[`scheduler.go`](internal/jasna/scheduler.go)、[`scheduler_test.go`](internal/jasna/scheduler_test.go)）**：`enrichManagedTaskUploadTarget` 在任务尚未分配具体执行节点且采用动态节点上传策略（`spec.upload_mode == ""`、非 `pinned` 指定节点）时，不再回退读取全局默认配置（避免全局为 `none` 时被误判为「仅保留本地」），而是保持 `effective_upload_mode = ""` 待派发到实际节点后再解析生效；同时补全 `PublishTasks` 返回前补全、`UpdateTask` 变更上传配置或调度模式时的旧值清理，以及 `resetManagedTaskForRequeue` 重入队时的生效上传信息清空，并新增单元测试覆盖。
  - **Web 与 iOS 详情展示（[`JasnaTaskDetailModal.tsx`](web/src/components/JasnaTaskDetailModal.tsx)、[`JasnaManagedTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaManagedTaskDetailSheet.swift)）**：对于未指定单节点且等待派发的动态上传任务，顶部路径区显示「上传策略: 按执行节点配置（派发后随分配设备生效）」而非「仅保留本地」或「未配置路径」，并在静态节点/路径提示中统一覆盖 `pool` 与 `auto` 两种多节点调度模式。
- **移除 Google Drive 直连自动监听授权状态并恢复两步手动确认模式（后端 + Web + iOS）**：清理后端 `awaiting_auth` 阶段 `credentials-propagation` 自动轮询探测与 `?probe=1` 唤醒逻辑（[`drivemount.go`](internal/colab/drivemount.go)、[`service.go`](internal/colab/service.go)、[`handlers_sessions.go`](internal/server/handlers_sessions.go)、[`drivemount_test.go`](internal/colab/drivemount_test.go)），并将 Web 与 iOS 端恢复为「`1. 打开授权页` → `2. 已完成授权，继续挂载` / `2. 我已授权`」手动确认流程（[`types/index.ts`](web/src/types/index.ts)、[`client.ts`](web/src/api/client.ts)、[`DriveMountWidget.tsx`](web/src/components/DriveMountWidget.tsx)、[`FileModels.swift`](ios/ColabManager/Core/Models/FileModels.swift)、[`APIClient.swift`](ios/ColabManager/Core/Network/APIClient.swift)、[`DriveMountSection.swift`](ios/ColabManager/Components/DriveMountSection.swift)）。

## [0.9.30] - 2026-12-09

### 功能与体验优化

- **优化「高级编码 / LTX / 超分参数」说明信息、兼容性提示与推荐配套方案（Web + iOS）**：
  - **结构化参数元数据与校验顾问（[`jasna.ts`](web/src/constants/jasna.ts)、[`JasnaModels.swift`](ios/ColabManager/Core/Models/JasnaModels.swift)、[`JasnaTaskCenterTests.swift`](ios/ColabManagerTests/JasnaTaskCenterTests.swift)）**：新增编码器（`hevc` / `h264` / `av1`）、动态 CQ 推荐区间与 3 项等宽快捷档位、Overlap 重叠帧（`17`–`49`）、VAE `auto/full/half/max` 真实语义（明确 `max` 为极速模式且展示当前模型下 `auto` 解析结果）、超分算法（`none` / `span` / `realplksr` / `rtx-super-res`）与目标高度说明，以及 `--encoder-settings` 无空格格式校验与动态硬件/模型配套提示；
  - **防裁剪 Tooltip 气泡与 6 套推荐配套方案卡片（[`HelpTooltip.tsx`](web/src/components/ui/HelpTooltip.tsx)、[`DesignSystem.swift`](ios/ColabManager/Components/DesignSystem.swift)、[`JasnaCreateTaskModal.tsx`](web/src/components/JasnaCreateTaskModal.tsx)、[`JasnaPublishTaskSheet.swift`](ios/ColabManager/Features/Jasna/JasnaPublishTaskSheet.swift)）**：将 9 项高级参数字段的内联说明收敛为 Web Portal 悬停气泡与 iOS `HelpTooltipButton` 弹出卡片，顶部「参数预设」改为紧凑下拉菜单选择，「推荐配套参数方案」保留卡片网格一键套用，并统一快捷 CQ、Overlap/VAE 对齐布局以消除切换选项时的动态换行与截断。
- **实现右侧可展开式分栏模态框与桌面端宽模态框多列重排（[`Modal.tsx`](web/src/components/ui/Modal.tsx)、[`JasnaCreateTaskModal.tsx`](web/src/components/JasnaCreateTaskModal.tsx)、[`JasnaBatchDeployModal.tsx`](web/src/components/JasnaBatchDeployModal.tsx)、[`ColabDeviceCreateForm.tsx`](web/src/components/ColabDeviceCreateForm.tsx)、[`EditAccountModal.tsx`](web/src/components/EditAccountModal.tsx)、[`LocalNodeForm.tsx`](web/src/components/LocalNodeForm.tsx)、[`SSHNodeModal.tsx`](web/src/components/SSHNodeModal.tsx)、[`JasnaTaskDetailModal.tsx`](web/src/components/JasnaTaskDetailModal.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx) 等）**：
  - 为通用 `Modal` 新增 `7xl` 宽度档位、提升默认宽度至 `3xl`（`max-h-[92dvh]`），并支持 `sidePanel` / `sidePanelOpen` 平滑宽度扩展；「发布多节点视频任务」与「批量部署 Jasna」在基础设定下保持紧凑 `3xl`，展开高级参数/公共部署配置时从右侧扩展至 `7xl`；
  - 按内容密度分级加宽全站业务弹窗与日志通知抽屉（`max-w-xl`），并将各表单内部原本整行堆叠的控件重排为 2–4 列紧凑网格。

## [0.9.29] - 2026-12-08

### 功能与体验优化

- **调整 Colab 创建设备默认以设备类型开头命名（后端 + Web + iOS）**：
  - **后端自动命名（[`manager.go`](internal/jobs/manager.go)、[`manager_test.go`](internal/jobs/manager_test.go)）**：`StartNewSession` 在未传入自定义名称时按所选硬件前缀（如 `g4-xxx`、`l4-xxx`、`t4-xxx`、`a100-xxx`、`v6e1-xxx`、`cpu-xxx`）结合随机短后缀生成名称并避开当前在线/活跃重名，显式传入名称则原样保留，并新增单元测试；
  - **Web 端（[`ColabDeviceCreateForm.tsx`](web/src/components/ColabDeviceCreateForm.tsx)）**：设备会话名称提示与占位符随当前所选硬件规格动态显示（如 `g4-xxx`）；
  - **iOS 端（[`ColabDeviceCreateFormView.swift`](ios/ColabManager/Features/Devices/ColabDeviceCreateFormView.swift)）**：`ColabDeviceCreateDraft` 初始默认名称与未手动修改前切换硬件规格时自动同步为 `<设备类型>-xxx`（如 `g4-a3f`），且不会覆盖用户手工输入的自定义名称。
- **优化 Web 端 Google Drive 挂载就绪卡片单行布局（[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)）**：将「`/content/drive` 挂载盘直连挂载已就绪」提示条与「查看 / 重新挂载」按钮整合为紧凑单行左右对齐展示。
- **优化任务「总剩」时间与 Colab 回收时间精度展示及风险分层预警（Web + iOS）**：
  - 缩短 10 小时内 Colab 回收剩余时长至小时+分钟粒度（如 `1h 5m`，[`runtime.ts`](web/src/utils/runtime.ts)、[`SessionModels.swift`](ios/ColabManager/Core/Models/SessionModels.swift)），避免与任务总剩时间对比产生歧义；
  - 在任务总剩时间与所属 Colab 节点剩余回收时长之间实时比对，按余量分层高亮「总剩 / 剩余」文字及图标：当「回收剩余时间 < 任务总剩时间」时标红提示完成前被回收风险，当「余量不足 20 分钟（0 ≤ 回收剩余时间 - 任务总剩时间 < 20 分钟）」时标橙预警（[`jasna.ts`](web/src/constants/jasna.ts)、[`TaskStageProgress.tsx`](web/src/components/TaskStageProgress.tsx)、[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaTaskDetailModal.tsx`](web/src/components/JasnaTaskDetailModal.tsx)、[`JasnaModels.swift`](ios/ColabManager/Core/Models/JasnaModels.swift)、[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)、[`JasnaTaskCardView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCardView.swift)）。
- **移除 iOS「更多功能 → 应用更新」行副标题冗余版本号（[`MoreHubView.swift`](ios/ColabManager/Features/More/MoreHubView.swift)）**：仅保留右侧版本号展示。
- **修复 Colab Google Drive 直连挂载部分场景下长期卡在「正在连接设备并检测授权状态」且无法取消的问题（后端 + Web + iOS）**：
  - **后端超时防卡死与远端内核中断（[`drivemount.go`](internal/colab/drivemount.go)、[`state.go`](internal/colab/state.go)、[`service.go`](internal/colab/service.go)、[`proc_other.go`](internal/colab/proc_other.go)、[`proc_windows.go`](internal/colab/proc_windows.go)、[`drivemount_test.go`](internal/colab/drivemount_test.go)）**：为 `starting`（90 秒）与 `mounting`（120 秒）阶段增加独立超时中止及远端内核中断保护；`CancelDriveMount`、停止设备及重启内核联动中断远端 Colab 内核并清理 `sessions.json` 中残留的 `automation(drivemount)` 标记，新发起挂载前主动检测并中断残留堵塞内核；完善 Unix `-pgid` 进程组强杀并屏蔽无头环境下 `webbrowser` 阻塞，旧任务退场不覆写新任务 `yield` 与取消态；
  - **Web 与 iOS 取消竞态修复与反馈增强（[`DriveMountWidget.tsx`](web/src/components/DriveMountWidget.tsx)、[`DriveMountSection.swift`](ios/ColabManager/Components/DriveMountSection.swift)）**：引入轮询代数校验防止取消后过期状态响应覆写 UI，补充「取消中...」状态与显式错误提示、等待计时及最新 CLI 输出单行展示。

## [0.9.28] - 2026-12-08

### 功能优化与缺陷修复

- **统一以节点工作目录（`work_dir`）为锚点的默认路径体系与系统设置默认路径入口（后端 + Worker + Web + iOS）**：
  - 规范 `jasna_root` 默认值为 `/root/jasna-pipeline`，`work_dir` 默认值为 `~/jasna-work`（本机 / SSH）及固定 `/content`（Colab），`download_dir`（默认 `inputs`）、`output_dir`（默认 `outputs`）、`local_copy_dir`（默认 `jasna-archive`）默认保存为相对子目录以自动继承各节点 `work_dir`（自动将历史持久化配置中的 `~/jasna-work/inputs`、`~/jasna-work/outputs`、`~/jasna-archive`、`/content/jasna-inputs` 归一为对应相对子目录，保留用户自定义完整路径）；
  - 在系统设置（「程序配置 → 默认文件路径配置」及 `PUT /api/settings` `jasna_defaults`）支持集中配置与实时预览全局默认路径，批量部署打开时同步读取系统设置作为默认值，节点环境管理按节点读取配置并在调整 `work_dir` 时实时预览派生路径（[`nodes.go`](internal/config/nodes.go)、[`config.go`](internal/config/config.go)、[`accounts.go`](internal/config/accounts.go)、[`registry.go`](internal/nodes/registry.go)、[`handlers_settings.go`](internal/server/handlers_settings.go)、[`handlers_jasna.go`](internal/server/handlers_jasna.go)、[`Settings.tsx`](web/src/pages/Settings.tsx)、[`JasnaBatchDeployModal.tsx`](web/src/components/JasnaBatchDeployModal.tsx)、[`SettingsView.swift`](ios/ColabManager/Features/More/Settings/SettingsView.swift)）。
- **全链路主动目录检测与自动创建（含 Google Drive 挂载安全保护）**：
  - 在 Google Drive 直连挂载完成后自动创建配置的输出子目录（[`handlers_sessions.go`](internal/server/handlers_sessions.go)、[`handlers_nodes.go`](internal/server/handlers_nodes.go)），并为 Colab 会话补齐 `EnsureDirs` / `ListFilesWithAutoCreate`（[`service.go`](internal/colab/service.go)、[`filesvc/service.go`](internal/filesvc/service.go)）；
  - 在 `colab-worker` 新增 `ensureDirReady` 与挂载防护逻辑，涵盖部署、环境预检、批量下载、任务提交与推理解析、本地归档拷贝、Drive 直连拷贝及 rclone 拉取本地目录创建，禁止在 `/content/drive` 未挂载时向其下创建子目录，并修复普通文件同名路径导致 `checkDirWritable` 误判的问题（[`main.go`](cmd/colab-worker/main.go)、[`preflight.go`](cmd/colab-worker/preflight.go)、[`nvidia_jasna.go`](cmd/colab-worker/nvidia_jasna.go)、[`queue.go`](cmd/colab-worker/queue.go)、[`task.go`](cmd/colab-worker/task.go)、[`download.go`](cmd/colab-worker/download.go)、[`upload.go`](cmd/colab-worker/upload.go)、[`rclone_transfer.go`](cmd/colab-worker/rclone_transfer.go)）。

## [0.9.27] - 2026-12-08

### 新增功能

- **支持在「节点环境管理」与「任务中心」手动启用/停用算力节点（后端 + Web + iOS）**：
  - **后端持久化与调度拦截（[`pool_models.go`](internal/jasna/pool_models.go)、[`task_pool_store.go`](internal/jasna/task_pool_store.go)、[`scheduler.go`](internal/jasna/scheduler.go)、[`manager.go`](internal/jasna/manager.go)、[`server.go`](internal/server/server.go)、[`handlers_task_pool.go`](internal/server/handlers_task_pool.go)）**：新增 `POST /api/jasna/nodes/dispatch-state` 接口，在 `TaskPoolStore` 中持久化 `disabled_nodes` 并在调度评价与 `DispatchNow` 手动派发阶段拦截已停用节点（停止接收新任务，已运行中任务不受影响），同步补充存储、调度与 HTTP 单元测试；
  - **Web 端环境管理与任务中心（[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)、[`JasnaCreateTaskModal.tsx`](web/src/components/JasnaCreateTaskModal.tsx)、[`constants/jasna.ts`](web/src/constants/jasna.ts)、[`client.ts`](web/src/api/client.ts)、[`types/index.ts`](web/src/types/index.ts)）**：在「节点环境管理」头部及任务中心节点卡片新增「停用节点 / 启用节点」操作按钮与「已停用」警示状态显示；
  - **iOS 端同步接入（[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift)、[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)、[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)、[`JasnaTaskCenterView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterView.swift)、[`JasnaPublishTaskSheet.swift`](ios/ColabManager/Features/Jasna/JasnaPublishTaskSheet.swift)、[`JasnaTaskPoolModels.swift`](ios/ColabManager/Core/Models/JasnaTaskPoolModels.swift)、[`APIClient.swift`](ios/ColabManager/Core/Network/APIClient.swift)、[`ModelDecodingTests.swift`](ios/ColabManagerTests/ModelDecodingTests.swift)）**：环境卡片操作栏新增启停按钮与停用提示横幅，任务中心节点卡片支持长按快捷菜单及状态气泡提示，并补充解码单元测试。

### 界面优化

- **精简 Jasna 历史任务卡片路径展示（Web + iOS）**：
  - **Web 端（[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)）**：历史任务卡片存在上传目录（`remote_path`）时仅显示「上传目录」并隐藏「输出路径」，仅当未配置或无上传目录时回退显示「输出路径」（或本地保留提示），同时保留点击进入任务详情弹窗查看完整输出路径与诊断信息。
  - **iOS 端（[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)、[`JasnaTaskCardView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCardView.swift)）**：`HistoryManagedTaskCard` 与已完成正式修复任务卡片同步改为存在 `remotePath` 时仅显示「上传目录」，无上传目录时仅显示「输出路径」。
- **将 iOS 端「应用更新」移出系统设置并优化保存按钮可用状态（[`AppUpdateView.swift`](ios/ColabManager/Features/More/Settings/AppUpdateView.swift)、[`MoreHubView.swift`](ios/ColabManager/Features/More/MoreHubView.swift)、[`SettingsView.swift`](ios/ColabManager/Features/More/Settings/SettingsView.swift)、[`NavigationTabModels.swift`](ios/ColabManager/Core/Models/NavigationTabModels.swift)、[`AppUpdateSheet.swift`](ios/ColabManager/Features/More/Settings/AppUpdateSheet.swift)）**：
  - 拆分出独立的「应用更新」页面 `AppUpdateView` 并常驻收纳于「更多功能 → 应用更新」分区（整合版本展示、手动检查更新、自动检查开关、GitHub 仓库/镜像加速前缀与忽略版本恢复），同时移除「系统设置」内的更新分区与「有更新」徽标；
  - 在 `SettingsView` 中新增 `initialConfig` / `initialProxyDraft` 基线比对（`hasUnsavedRemoteChanges`），仅当后端配置、代理或清除 Token 选项实际发生变更时才允许点击右上角「保存配置」按钮。

## [0.9.26] - 2026-12-08

### 架构调整与缺陷修复

- **Colab 任务派发下限与空闲自动释放重构为按账号订阅等级自动识别（后端 + Web + iOS）**：
  - **后端配置、调度与自动释放（[`config.go`](internal/config/config.go)、[`accounts.go`](internal/config/accounts.go)、[`handlers_settings.go`](internal/server/handlers_settings.go)、[`handlers_accounts.go`](internal/server/handlers_accounts.go)、[`scheduler.go`](internal/jasna/scheduler.go)、[`auto_release.go`](internal/server/auto_release.go)）**：从账号个人配置中移除独立阈值字段，改为全局系统设置下按套餐档位分层的分钟级策略（`colab_dispatch_min_remaining_minutes_pro` / `_pro_plus` 与 `colab_auto_release_idle_devices_pro` / `_pro_plus`）；通过 `ResolveColabPolicyTier` 根据设备所属账号订阅等级自动匹配「Pro+ / Ultra」或「Pro 及其他」规则，同步更新对应配置、服务端、调度器与自动释放单元测试（[`config_test.go`](internal/config/config_test.go)、[`server_test.go`](internal/server/server_test.go)、[`auto_release_test.go`](internal/server/auto_release_test.go)、[`scheduler_test.go`](internal/jasna/scheduler_test.go)）。
  - **Web 系统设置分级配置与账号页精简（[`Settings.tsx`](web/src/pages/Settings.tsx)、[`App.tsx`](web/src/App.tsx)、[`types/index.ts`](web/src/types/index.ts)、[`client.ts`](web/src/api/client.ts)、[`EditAccountModal.tsx`](web/src/components/EditAccountModal.tsx)、[`Accounts.tsx`](web/src/pages/Accounts.tsx)）**：在「系统设置 → Colab 配置」直接提供「Pro+ / Ultra 档位」与「Pro 及其他档位」切换卡片及 6 机型分钟级下限 / 空闲自动释放开关与上限警告，并移除账号编辑弹窗和卡片中的独立阈值配置。
- **修复 GitHub Actions iOS Unsigned IPA 编译报错并同步系统设置 UI（[`AccountModels.swift`](ios/ColabManager/Core/Models/AccountModels.swift)、[`SettingsModels.swift`](ios/ColabManager/Core/Models/SettingsModels.swift)、[`SettingsView.swift`](ios/ColabManager/Features/More/Settings/SettingsView.swift)、[`EditAccountSheet.swift`](ios/ColabManager/Features/More/Accounts/EditAccountSheet.swift)、[`AccountsView.swift`](ios/ColabManager/Features/More/Accounts/AccountsView.swift)、[`ModelDecodingTests.swift`](ios/ColabManagerTests/ModelDecodingTests.swift)）**：
  - 从 `AccountSummary`、`OAuthExchangeRequest`、`CreateAccountRequest` 与 `UpdateAccountRequest` 移除多余字段（修复 `AddAccountSheet.swift` 在 `xcodebuild` 中的缺失参数编译失败），并在 `SettingsModels` / `SettingsView` 补齐按套餐等级分档的分钟级派发保护与空闲自动释放控制及解码单元测试。

## [0.9.25] - 2026-12-08

### 界面与体验优化

- **Colab 任务派发下限与空闲自动释放改为按账号独立配置并支持分钟级精度（后端 + Web + iOS）**：
  - **后端配置、调度与自动释放（[`config.go`](internal/config/config.go)、[`accounts.go`](internal/config/accounts.go)、[`handlers_settings.go`](internal/server/handlers_settings.go)、[`handlers_accounts.go`](internal/server/handlers_accounts.go)、[`pool_models.go`](internal/jasna/pool_models.go)、[`scheduler.go`](internal/jasna/scheduler.go)、[`auto_release.go`](internal/server/auto_release.go)）**：移除全局 `colab_dispatch_min_remaining_hours` 与 `colab_auto_release_idle_devices`，在各 `AccountProfile` 下新增按机型分钟精度存储的 `colab_dispatch_min_remaining_minutes`（`0–4320` 分钟，最小步进 1 分钟）与 `colab_auto_release_idle_devices`；调度器与空闲自动释放均按设备所属账号精确查找策略（不跨账号回退），避免 Ultra 账号的 4 小时 G4 回收策略误伤 Pro 账号新创建的 4 小时上限设备；
  - **Web 账号配置与设置页联动（[`EditAccountModal.tsx`](web/src/components/EditAccountModal.tsx)、[`Accounts.tsx`](web/src/pages/Accounts.tsx)、[`Settings.tsx`](web/src/pages/Settings.tsx)、[`hardware.ts`](web/src/constants/hardware.ts)、[`runtime.ts`](web/src/utils/runtime.ts)、[`types/index.ts`](web/src/types/index.ts)、[`client.ts`](web/src/api/client.ts)、[`App.tsx`](web/src/App.tsx)）**：在「编辑账号配置」弹窗中集成 6 机型「小时 + 分钟」双输入控制与「空闲自动释放」开关，实时校验并提示是否已达当前账号回收上限；在账号卡片摘要条展示已启用策略，并将「Colab 设置」原全局区域改为跳转「账号管理」引导卡片；
  - **iOS 账号编辑与设置页同步（[`EditAccountSheet.swift`](ios/ColabManager/Features/More/Accounts/EditAccountSheet.swift)、[`AccountsView.swift`](ios/ColabManager/Features/More/Accounts/AccountsView.swift)、[`SettingsView.swift`](ios/ColabManager/Features/More/Settings/SettingsView.swift)、[`AccountModels.swift`](ios/ColabManager/Core/Models/AccountModels.swift)、[`SettingsModels.swift`](ios/ColabManager/Core/Models/SettingsModels.swift)、[`SessionModels.swift`](ios/ColabManager/Core/Models/SessionModels.swift)、[`JasnaTaskPoolModels.swift`](ios/ColabManager/Core/Models/JasnaTaskPoolModels.swift)）**：同步支持按账号选择小时/分钟精度阈值与回收上限警告提示，并更新后端与 iOS 单元测试（[`config_test.go`](internal/config/config_test.go)、[`auto_release_test.go`](internal/server/auto_release_test.go)、[`server_test.go`](internal/server/server_test.go)、[`scheduler_test.go`](internal/jasna/scheduler_test.go)、[`ModelDecodingTests.swift`](ios/ColabManagerTests/ModelDecodingTests.swift)）。
- **优化任务完成通知与历史任务上传目录展示，突出「仅保留本地」红色警示与提醒（后端 + Web + iOS）**：
  - **后端通知与事件日志（[`telegram.go`](internal/notify/telegram.go)、[`scheduler.go`](internal/jasna/scheduler.go)、[`manager.go`](internal/jasna/manager.go)、[`telegram_test.go`](internal/notify/telegram_test.go)、[`scheduler_test.go`](internal/jasna/scheduler_test.go)）**：任务完成明细明确区分「输出文件 / 输出目录」与「上传目录」；未上传云端的正式任务使用 `done_local_only` 通知与 `warning` 级 `jasna.done` 日志，在标题添加 `⚠️ [仅保留本地]` / `🔴 [仅保留本地 · 未上传]` 特殊标识并附带节点类型对应的防丢失提醒（Colab 节点提醒设备回收后将丢失）。
  - **Web 历史任务、详情与通知高亮（[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaTaskDetailModal.tsx`](web/src/components/JasnaTaskDetailModal.tsx)、[`LogEntryCard.tsx`](web/src/components/LogEntryCard.tsx)、[`Toast.tsx`](web/src/components/Toast.tsx)）**：任务中心与单节点历史记录、任务详情弹窗、日志中心卡片及 Toast 弹窗均补充红色「仅保留本地」徽标与红色 `上传目录: 仅保留本地（未上传云端）` 高亮文案，并将节点状态栏与配置弹窗的 `本地保留 (不上传)` / `仅节点本地保留` 徽标调整为红色提示。
  - **iOS 历史任务、详情与日志中心同步（[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)、[`JasnaManagedTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaManagedTaskDetailSheet.swift)、[`JasnaTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaTaskDetailSheet.swift)、[`JasnaTaskCardView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCardView.swift)、[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)、[`JasnaConfigSheet.swift`](ios/ColabManager/Features/Jasna/JasnaConfigSheet.swift)、[`LogCenterView.swift`](ios/ColabManager/Features/More/Logs/LogCenterView.swift)）**：同步为仅保留本地的已完成任务、节点状态徽标与日志详情行添加红色 `仅保留本地` / `本地保留 (不上传)` 警示徽标与 `上传目录` 红色文字展示。
- **Google Drive 直连挂载自动监听授权状态、修复状态同步转圈并在挂载完成后自动返回上一张配置卡片（后端 + Web + iOS）**：
  - **后端自动监听与跨平台无 TTY 确认（[`drivemount.go`](internal/colab/drivemount.go)、[`service.go`](internal/colab/service.go)、[`runner.go`](internal/colab/runner.go)、[`proc_other.go`](internal/colab/proc_other.go)、[`proc_windows.go`](internal/colab/proc_windows.go)、[`drivemount_test.go`](internal/colab/drivemount_test.go)）**：为 `drivemount` 子进程启用 Unix 独立会话去控制终端（确保标准输入可编程确认），并在 `awaiting_auth` 阶段后台定期探测 `credentials-propagation` 授权结果（支持直连 OAuth HTTP 与 Python keyring 回退）；检测到用户在浏览器完成授权后自动触发继续挂载，并兼容 `already mounted at` 与任务超时收敛，无需强制手动点击确认。
  - **Web 挂载组件与向导自动返回（[`DriveMountWidget.tsx`](web/src/components/DriveMountWidget.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)）**：进入组件恢复活跃挂载阶段时自动重启轮询并与实时 `mounted` 状态协调对齐，避免已挂载就绪后按钮仍持续转圈；优化授权等待区展示实时自动监听状态并保留手动检测兜底按钮；挂载完成后自动关闭直连挂载向导弹窗并返回上一张节点配置卡片。
  - **iOS 挂载组件与配置向导同步（[`DriveMountSection.swift`](ios/ColabManager/Components/DriveMountSection.swift)、[`JasnaConfigSheet.swift`](ios/ColabManager/Features/Jasna/JasnaConfigSheet.swift)）**：同步修复重新打开页面恢复活跃阶段未继续轮询的问题，增加授权自动监听提示，并在挂载完成后自动收起挂载向导返回节点配置界面。

## [0.9.24] - 2026-12-08

### 缺陷修复

- **补齐 iOS 端算力节点、节点详情与总览页的 Colab 回收时间显示（[`AppStore.swift`](ios/ColabManager/Core/State/AppStore.swift)、[`DevicesView.swift`](ios/ColabManager/Features/Devices/DevicesView.swift)、[`DeviceDetailView.swift`](ios/ColabManager/Features/Devices/DeviceDetailView.swift)、[`DashboardView.swift`](ios/ColabManager/Features/Dashboard/DashboardView.swift)）**：
  - 在 `AppStore` 中新增 `resolvedMaxRuntimeHours(for:)`，按会话 `maxRuntimeHours`、账号订阅等级与全局 Pro/Pro+ 时长配置统一解析 Colab 运行上限；
  - 在「算力节点」列表页（在线算力节点与孤立实例）为 Colab 设备新增 `DeviceReclaimRuntimeView`，实时展示剩余使用时间、预计回收时间点及颜色进度条；在「节点详情」的「节点元数据」分区同步展示剩余使用时间进度条、预计回收时间与创建时间，并在「总览」在线算力节点行补齐 `ColabReclaimTimeBadge`。
- **修复 iOS 端提示气泡文案截断及等待调度胶囊文案误判（[`DesignSystem.swift`](ios/ColabManager/Components/DesignSystem.swift)、[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)）**：
  - 抽取自适应高度与固定宽度的 `PopoverTooltipCard`，按节点分号自动折行并对超长说明启用局部纵向滚动，修复 `.popover` 弹出后因宽度收缩重排导致的上下内容裁剪问题；
  - 调整 `QueuedTaskCard.shortWaitReasonLabel(_:isErrorPaused:)` 匹配优先级，当等待原因属于「暂无可用节点」但节点附带「暂停派发新任务」说明时正确显示为「暂无可用节点」，避免误标为「失败已暂停」。

## [0.9.23] - 2026-12-08

### 新增功能与体验优化

- **已完成任务持久化日志本地同步与离线可查（[`task_log_store.go`](internal/jasna/task_log_store.go)、[`task_logs_sync.go`](internal/jasna/task_logs_sync.go)、[`manager.go`](internal/jasna/manager.go)、[`stream.go`](internal/jasna/stream.go)、[`scheduler.go`](internal/jasna/scheduler.go)、[`handlers_sessions.go`](internal/server/handlers_sessions.go)、[`handlers_nodes.go`](internal/server/handlers_nodes.go)、[`auto_release.go`](internal/server/auto_release.go)）**：
  - 新增本地持久化任务日志仓库 `TaskLogStore`（落盘至 `<ConfigDir>/jasna-task-logs/`，采用跨平台安全文件名与原子写入，单任务完整日志上限 4 MiB、最多保留 1200 份，并同步回填 `ManagedTask.LogExcerpt` 精简尾部摘要）。
  - 任务进入终态（成功 / 失败 / 取消）、巡检发现未归档的已完成任务以及停机/删除设备或自动释放前均会自动将远端完整日志同步至本地，并在重跑、续传、删除或历史淘汰时联动清理过期归档。
  - 更新任务日志 HTTP 与 SSE 流接口（`GetManagedTaskLogs`、`SubscribeManagedTaskLogs`、`GetTaskLogs`、`SubscribeTaskLogs`）：设备被移除、离线或远端 `/tmp` 重置后，Web 与 iOS 仍可直接按指定行数或全部日志查看历史输出（并补充单元测试与 HTTP/SSE 集成测试 [`task_log_store_test.go`](internal/jasna/task_log_store_test.go)、[`task_logs_sync_test.go`](internal/jasna/task_logs_sync_test.go)、[`handlers_task_pool_test.go`](internal/server/handlers_task_pool_test.go)）。

## [0.9.22] - 2026-12-07

### 界面与体验优化

- **记忆「创建 Colab 设备」表单中的加速器规格与重试参数偏好（Web + iOS）**：
  - **Web（[`ColabDeviceCreateForm.tsx`](web/src/components/ColabDeviceCreateForm.tsx)、[`CreateDeviceModal.tsx`](web/src/components/CreateDeviceModal.tsx)、[`SetupWizardModal.tsx`](web/src/components/SetupWizardModal.tsx)）**：通过 `localStorage`（`colab_create_device_prefs_v1`）持久化用户主动选择的 `hardware`、`retryInterval` 与 `maxRetries`，在新建设备弹窗与引导向导打开时自动校验钳制并回填，同时确保账号权限受限触发的自动回退不会覆盖已记忆的规格偏好。
  - **iOS（[`ColabDeviceCreateFormView.swift`](ios/ColabManager/Features/Devices/ColabDeviceCreateFormView.swift)）**：通过 `UserDefaults`（`colab.create.hardwarePresetID`、`colab.create.retryIntervalSec`、`colab.create.maxRetries`）持久化与回填对应偏好，自动作用于新建设备页与引导向导，并同样隔离账号受限回退对记忆值的覆盖。

## [0.9.21] - 2026-12-07

### 缺陷修复

- **修复 Jasna 巡检链路在持有 `Manager.mu` 时发生同协程重入死锁的问题（[`manager.go`](internal/jasna/manager.go)、[`service.go`](internal/colab/service.go)、[`registry.go`](internal/nodes/registry.go)、[`events.go`](internal/server/events.go)）**：
  - `pollOnlineSessions` 此前在持有 `m.mu` 时调用 `CanTrustColabRemovalForNode` → `HasWarmColabSnapshot` → `CachedSessions` → `resolveSessionActivity` → `SessionActivity`，导致同一协程重入 `m.mu` 引发服务端永久卡死；现新增纯只读无回调的 `HasCachedSessions()` 供预热检查使用，并在 `pollOnlineSessions` 中改为先锁外完成离线 Colab 会话可信度判定再持锁清理，同时补充防回归单测（[`scheduler_test.go`](internal/jasna/scheduler_test.go)、[`service_cache_test.go`](internal/colab/service_cache_test.go)）。
- **消除 `kernelTaskBridge` 重试调度持锁回调外部钩子的隐患（[`kernel_bridge.go`](internal/colab/kernel_bridge.go)、[`kernel_bridge_test.go`](internal/colab/kernel_bridge_test.go)）**：在调用 `hasBackgroundTask` 前释放 `b.mu`，仅在确认需要调度重试时短暂重新加锁设置定时器。
- **加固 Windows 下本地 `sessions.json` 并发写入的瞬时空读容错（[`state.go`](internal/colab/state.go)）**：`ListLocalSessionNamesStrict` 遇到短暂空内容或半写 JSON 时等待 `50ms` 重读一次，避免被误判为设备消失。
- **全代码库防整体锁死专项加固（[`console_windows.go`](cmd/jasna-studio/console_windows.go)、[`service.go`](internal/colab/service.go)、[`manager.go`](internal/jasna/manager.go)、[`downloads.go`](internal/jasna/downloads.go)、[`worker_client.go`](internal/jasna/worker_client.go)、[`collector.go`](internal/telemetry/collector.go)、[`pool.go`](internal/sshpool/pool.go)、[`config.go`](internal/config/config.go)、[`orphan.go`](internal/colab/orphan.go)、[`scheduler.go`](internal/jasna/scheduler.go)、[`proc_windows.go`](internal/colab/proc_windows.go)）**：
  - 启动时自动禁用 Windows 控制台 QuickEdit（快速编辑）模式，防止误点控制台文本选中导致 `os.Stdout` / `slog` 内部锁阻塞全部 HTTP 请求；
  - 为全部 9 处单飞（singleflight / inflight）路径补充 `defer` 异常清理兜底，确保即便发生被中间件恢复的 panic 也不会永久卡住 `inflight` 映射或阻塞 `<-done` 等待协程（含 `config_test` / `transport_test` / `service_cache_test` / `pool_test` 回归单测）；
  - 为 `config.Store.Update` 与 `orphan.ReconcileProvisionedSession` 全局锁补充作用域化 `defer Unlock()` 及无期限上下文 `20s` 兜底超时，并将 `scheduler.executeDispatch` 中的 `requireOnlineSession` 移出 `poolStore.UpdateIfExists` 锁外；
  - 在 `config.Store` 中池化复用并限制 `*http.Transport` 空闲连接与 `IdleConnTimeout`（同步覆盖 SOCKS5 桥接、Telegram 通知与代理连通性测试），并在关闭或代理变更时释放空闲连接，防止长时间运行累积套接字与系统句柄；
  - 修复 `sshpool.Pool.Exec` / `ProbeSSHClientWithSudo` 超时取消时对缓冲区的并发读写竞态及 `overflowLease` 计数泄漏，并补齐 Windows `taskkill /T /F` 整树终止溢出子进程（清理残余 `python.exe`）。

### 性能优化

- **优化 `colab.log` 系统日志尾部读取为从文件末尾分块逆向扫描（[`history.go`](internal/colab/history.go)、[`history_test.go`](internal/colab/history_test.go)）**：`ReadColabLog` 不再每次从第 0 字节全量扫描数百 MB 日志文件，显著降低 `/api/system/logs` 延迟。
- **对齐 `ListSessionsWithOptions` 缓存窗口与后台刷新周期（[`service.go`](internal/colab/service.go)）**：将后台刷新周期从 `25s` 缩短至 `20s` 并把单账号新鲜度判定放宽至 `30s`，消除原 `15s` TTL 与 `25s` 轮询之间的周期性同步卡顿。

## [0.9.20] - 2026-12-07

### 缺陷修复

- **修复目录批处理模式（`dir`）未将 `output_format`（`.mp4` / `.mkv`）透传至 Jasna 的问题（[`task.go`](cmd/colab-worker/task.go)、[`parser.go`](internal/jasna/parser.go)、[`main.go`](cmd/colab-worker/main.go)、[`worker_linux_amd64.gz`](internal/workerbin/worker_linux_amd64.gz)）**：
  - 升级 `colab-worker` 至 `2.6.10` 并重建内嵌 Linux Worker 二进制；新增 `resolveDirOutputPattern` 将目标容器后缀拼入 `--output-pattern`（如 `{original}-LTX.mkv`），并统一同步 `computeSpecSignature`、`buildJasnaArgs` 与 `scanDirItems`，同时防止模板中已显式携带 `.mp4`/`.mkv` 时在 `dir` 与 `batch` 模式下重复追加扩展名。
- **移除 `UITabBar` 多余的 `compactAppearance` 配置**：清理 iOS 底部导航栏冗余外观配置，保持与 `0.9.19` 透明穿透修复一致。

## [0.9.19] - 2026-12-07

### 缺陷修复

- **修复 iOS 底部导航栏透明穿透问题（[`ColabManagerApp.swift`](ios/ColabManager/App/ColabManagerApp.swift)、[`MainTabView.swift`](ios/ColabManager/App/MainTabView.swift)、[`FileManagerView.swift`](ios/ColabManager/Features/More/Files/FileManagerView.swift)）**：全局配置 `UITabBarAppearance` 不透明背景色与滚动边缘外观（`standardAppearance` / `scrollEdgeAppearance`），并为全部 Tab 视图、`NavigationStack` 内层根视图以及独立文件管理页面统一启用 `.toolbarBackground(AppTheme.cardBackground, for: .tabBar)` 与 `.toolbarBackground(.visible, for: .tabBar)`，消除「远程文件」等页面滚动内容穿透底部导航栏的问题。

### 界面与体验优化

- **优化 Web 与 iOS Jasna 在线激活为后台非阻塞执行（[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`AppStore.swift`](ios/ColabManager/Core/State/AppStore.swift)、[`APIClient.swift`](ios/ColabManager/Core/Network/APIClient.swift)、[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift)、[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)）**：提交激活码后立即关闭弹窗/Sheet 并转入后台异步校验，不再长时间锁定占用界面；对应节点状态徽标实时显示「激活中...」，校验完成后自动弹出结果 Toast 并刷新节点与任务池状态（同时将客户端 `jasnaActivate` 超时调整为 `130` 秒与后端对齐）。
- **重新设计 iOS 文件管理目录切换动效与点击反馈（[`FileManagerView.swift`](ios/ColabManager/Features/More/Files/FileManagerView.swift)、[`RcloneFilesPanelView.swift`](ios/ColabManager/Features/More/Files/RcloneFilesPanelView.swift)）**：
  - 移除本地 `List` 行叠加在原生按压态之上的 `FileRowPressStyle` 缩放与圆角蓝框，云盘列表行统一改为贴合整行、无缩放的 `FileFlatRowButtonStyle`。
  - 移除目录切换时的「正在打开...」「.. 正在返回上一级...」「返回中...」及面包屑文字加载胶囊，改为带空间方向感（进子目录向右、返上级向左）的临界阻尼弹簧过渡动画与呼吸光效骨架屏 `FileSkeletonRow`，配合顶部 2pt 渐变流动进度条与面包屑自动滚动。
- **精简顶栏「后台创建任务」浮层卡片布局（[`TopbarStatusPopovers.tsx`](web/src/components/TopbarStatusPopovers.tsx)）**：移除冗余的 `第 xx 次（已重试 xx 次）` 摘要行与底部按钮行，将精简版次数徽标（`第 N 次` / `{remainSec}s · 第 N 次`）以及纯图标「立即重试」「取消」按钮收拢到标题行右侧同排显示，并压缩卡片内边距提升列表紧凑度。

## [0.9.18] - 2026-12-07

### 界面与体验优化

- **空闲设备临近回收自动释放改为按设备类型独立开关并复用停发阈值（后端 + Web + iOS）**：
  - **后端配置与自动释放逻辑（[`config.go`](internal/config/config.go)、[`handlers_settings.go`](internal/server/handlers_settings.go)、[`auto_release.go`](internal/server/auto_release.go)、[`collector.go`](internal/telemetry/collector.go)）**：移除全局开关 `colab_auto_release_idle_enabled` 与全局时间阈值 `colab_auto_release_idle_hours`，替换为按机型映射的 `colab_auto_release_idle_devices`；新增遥测缓存 GPU 型号辅助查询并仅对已设置正数「停止派发新任务」剩余时长且开启对应机型「空闲自动释放」开关的完全闲置设备触发释放。
  - **Web 与 iOS 设置页面（[`Settings.tsx`](web/src/pages/Settings.tsx)、[`types/index.ts`](web/src/types/index.ts)、[`SettingsModels.swift`](ios/ColabManager/Core/Models/SettingsModels.swift)、[`SettingsView.swift`](ios/ColabManager/Features/More/Settings/SettingsView.swift)）**：移除底部全局开关与全局时长输入，在 `G4`、`L4`、`T4`、`A100`、`H100`、`V100` 各机型卡片/行内直接集成独立的「空闲自动释放」开关（需先配置停发时长方可开启，清空或设为 0 时自动关闭），并同步更新配置与服务端单元测试（[`config_test.go`](internal/config/config_test.go)、[`auto_release_test.go`](internal/server/auto_release_test.go)、[`server_test.go`](internal/server/server_test.go)、[`ModelDecodingTests.swift`](ios/ColabManagerTests/ModelDecodingTests.swift)）。

## [0.9.17] - 2026-12-07

### 性能优化

- **全面排查并优化 iOS App 列表滚动卡顿问题**：
  - **恢复长列表懒加载虚拟化**：消除 [`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift) 与 [`JasnaTaskCenterView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterView.swift) 中的双层嵌套 `LazyVStack` 与中间非懒加载 `VStack` 包裹；将 [`LogCenterView.swift`](ios/ColabManager/Features/More/Logs/LogCenterView.swift)、[`DashboardView.swift`](ios/ColabManager/Features/Dashboard/DashboardView.swift) 与 [`RcloneFilesPanelView.swift`](ios/ColabManager/Features/More/Files/RcloneFilesPanelView.swift) 升级为 `LazyVStack` 按需渲染；对 [`JasnaTaskLogsSheet.swift`](ios/ColabManager/Features/Jasna/JasnaTaskLogsSheet.swift) 与 CLI 日志长文本按 40 行分块渲染，并将 [`FileManagerView.swift`](ios/ColabManager/Features/More/Files/FileManagerView.swift) 目录排序提前至加载完成时单次执行。
  - **消除离屏渲染与多轮布局开销**：在 [`DesignSystem.swift`](ios/ColabManager/Components/DesignSystem.swift) 中将浅色模式阴影下沉至背景实色层并按需裁剪圆角，新增 `RoundedCornerShape` 供云盘列表逐行按需裁剪；移除 [`LogCenterView.swift`](ios/ColabManager/Features/More/Logs/LogCenterView.swift) 已读日志整卡半透明合成；为 `FlowLayout` 与 `EqualHeightHStack` 实现 `Layout` 尺寸缓存；使用轻量 `ProgressCapsuleFillShape` 替换 `LinearProgressTrack` 与 `StageSegmentBar`（[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)）中的 `GeometryReader`；[`RefreshableSupport.swift`](ios/ColabManager/Components/RefreshableSupport.swift) 在 iOS 16.4+ 跳过冗余 `UIViewRepresentable` 并缓存查找到的 `UIScrollView`。
  - **缓存主线程格式化器与正则对象**：[`SystemModels.swift`](ios/ColabManager/Core/Models/SystemModels.swift) 中的 `DateFormatters` 改为线程安全复用 `RelativeDateTimeFormatter`、`ByteCountFormatter` 与 `DateFormatter` 并缓存 ISO8601 解析结果；[`JasnaModels.swift`](ios/ColabManager/Core/Models/JasnaModels.swift) 预编译 `JasnaHelpers` 全部常量正则并用纯 Swift 匹配替代动态文件名正则；同步清理 [`RcloneFilesPanelView.swift`](ios/ColabManager/Features/More/Files/RcloneFilesPanelView.swift) 与 [`RemoteVideoPickerSheet.swift`](ios/ColabManager/Features/Jasna/RemoteVideoPickerSheet.swift) 的临时格式化器创建，消除卡片渲染重复解析。
  - **抑制无效全局重绘与优化 SSE 解析**：为 `TaskPoolSnapshot` 增加忽略 `updatedAt` 的内容比对 [`JasnaTaskPoolModels.swift`](ios/ColabManager/Core/Models/JasnaTaskPoolModels.swift)，配合 [`AppStore.swift`](ios/ColabManager/Core/State/AppStore.swift) 赋值守卫与 [`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift) 在任务中心模式下暂停单节点后台流，避免无关状态刷新打断滚动；[`SSEClient.swift`](ios/ColabManager/Core/Network/SSEClient.swift) 由逐字节异步迭代改为基于 `URLSessionDataDelegate` 的分块解析。
  - **补充单元测试**：在 [`ModelDecodingTests.swift`](ios/ColabManagerTests/ModelDecodingTests.swift) 与 [`JasnaTaskCenterTests.swift`](ios/ColabManagerTests/JasnaTaskCenterTests.swift) 中新增 `DateFormatters`、`JasnaHelpers` 与 `TaskPoolSnapshot.hasSameContent(as:)` 单元测试。

## [0.9.16] - 2026-12-07

### 界面与体验优化

- **任务详情中的「当前上传路径」完整展示目标文件名（后端 + Web + iOS）**：
  - **后端透传生效后缀（[`pool_models.go`](internal/jasna/pool_models.go)、[`task_pool_store.go`](internal/jasna/task_pool_store.go)、[`scheduler.go`](internal/jasna/scheduler.go)）**：`ManagedTask` 新增 `effective_upload_suffix` 字段并在 `SyncNodeOverview` 与 `enrichManagedTaskUploadTarget` 中实时同步。
  - **Web 与 iOS 完整路径拼接（[`JasnaTaskDetailModal.tsx`](web/src/components/JasnaTaskDetailModal.tsx)、[`types/index.ts`](web/src/types/index.ts)、[`JasnaTaskPoolModels.swift`](ios/ColabManager/Core/Models/JasnaTaskPoolModels.swift)、[`JasnaManagedTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaManagedTaskDetailSheet.swift)、[`JasnaTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaTaskDetailSheet.swift)）**：单视频任务的「当前上传路径」自动拼接与「实际输出路径」一致的输出文件名并应用当前生效的重命名后缀（如 `.zip`/`.bin`），`batch`/`dir` 批量任务保留目标目录展示。

### 缺陷修复

- **修复运行中/满载的 Colab 节点因剩余时间低于派发下限而误显示为「未就绪」及底部黄色警告的问题（后端 + Web + iOS）**：
  - **后端调度与状态分离（[`scheduler.go`](internal/jasna/scheduler.go)、[`scheduler_test.go`](internal/jasna/scheduler_test.go)）**：先计算基础可用槽位与 GPU/显存过载状态，仅当节点处于空闲且未冷却、未过载时才将低剩余时间标记为 `colab_dispatch_blocked`（暂停派发）；任务运行中或插槽满/GPU 显存过载的节点保持 `eligible_for_run = true` 与 `free_slots = 0`（展示为「满负荷」），同时保留 `checkNodeEligibleForTaskWithForce` 对低剩余时间节点的兜底派发拦截。
  - **Web 节点状态徽标与悬停提示（[`jasna.ts`](web/src/constants/jasna.ts)、[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)）**：明确区分「满负荷 / 暂停 / 未就绪 / 未激活 / 未部署 / 已就绪」6 种状态徽标与排序；移除卡片底部「剩余时间不足」黄色提示行，改为悬停「暂停 / 未就绪 / 满负荷」徽标时通过浮层显示完整原因。
  - **iOS 节点模型解码与徽标弹窗（[`JasnaTaskPoolModels.swift`](ios/ColabManager/Core/Models/JasnaTaskPoolModels.swift)、[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)、[`JasnaTaskCenterTests.swift`](ios/ColabManagerTests/JasnaTaskCenterTests.swift)）**：新增 `license_cooldown_until` 与 `colab_dispatch_*` 字段解码，统一 6 种就绪徽标状态；「暂停」卡片底部不再显示黄色警告，改为点击「暂停」徽标弹出原因说明，并新增节点状态单测。
- **「运行中的任务」排序调整为新派发/新启动任务排在最后（Web + iOS）**：[`jasna.ts`](web/src/constants/jasna.ts)、[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)、[`JasnaTaskCenterView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterView.swift)、[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift) 统一按派发/启动时间升序排列运行中任务（先运行在前、新派发在后）。
- **进度条配色调整**：仅在整任务总剩余时间上保留蓝色高亮（[`TaskStageProgress.tsx`](web/src/components/TaskStageProgress.tsx)、[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)）。

## [0.9.15] - 2026-12-07

### 缺陷修复

- **解耦文件上传/复制阶段与 GPU 算力槽位占用（后端 + Worker `2.6.9` + Web + iOS）**：
  - **Worker `2.6.9` 上传前释放算力锁（[`main.go`](cmd/colab-worker/main.go)、[`task.go`](cmd/colab-worker/task.go)、[`queue.go`](cmd/colab-worker/queue.go)、[`overview.go`](cmd/colab-worker/overview.go)、[`worker_linux_amd64.gz`](internal/workerbin/worker_linux_amd64.gz)）**：推理结束进入纯上传/拷贝阶段时先写入 `uploading` 状态并立即释放 `slot-N.lock`、触发节点等待队列自动派发；`listComputeJasnaSessions`、`activeJasnaCount`、`collectActiveTaskGPUCounts` 与概览自动派发均排除纯上传任务（保留多视频 `batch`/`dir` 仍有待推理项的槽位占位，且保持快速日志监听）。
  - **服务端概览与调度器释放算力槽位（[`manager.go`](internal/jasna/manager.go)、[`scheduler.go`](internal/jasna/scheduler.go)）**：`recomputeOverviewTaskStats` 与 `buildNodeCandidates` 不再将纯上传任务计入 `ActiveTaskCount`、`ActiveSlots`、`BusyGPUs` 与并发上限，`FreeSlots` 即时恢复并可立即接收下一任务（同时对旧版 Worker 仍持有的 `Env.ActiveSlots` 保持兼容，并在 `computeSessionActivityLocked` 中以「Jasna 上传中」保护节点不被自动回收）；`SyncNodeOverview` 在任务转入纯上传时立即触发快照刷新与调度唤醒。
  - **Web 与 iOS 槽位显示同步（[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaCreateTaskModal.tsx`](web/src/components/JasnaCreateTaskModal.tsx)、[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)）**：节点卡片运行数与 GPU 并发计数不再计入纯上传任务，确保上传期间即可直观看到空闲算力槽位并支持继续派发。
- **彻底修复任务输出目录使用 `~/` 导致上传重命名报 `no such file or directory` 无限重试的问题（后端 + Worker `2.6.8` + Web + iOS）**：
  - **服务端路径展开（[`registry.go`](internal/nodes/registry.go)、[`manager.go`](internal/jasna/manager.go)）**：新增 `ResolveNodeHome` 与 `sessionNodeHome`，修复 Colab 会话及无 `nodeReg` 回退分支下 `ResolveNodePathsFull` / `SubmitTask` / `RetryUpload` 未对 `output_dir`、`download_dir`、`jasna_root` 与 `local_copy_dir` 展开 `~/` 的问题，避免任务清单携带未展开的 `~/...` 路径。
  - **Worker `2.6.8` 加固与接管恢复（[`main.go`](cmd/colab-worker/main.go)、[`task.go`](cmd/colab-worker/task.go)、[`upload.go`](cmd/colab-worker/upload.go)、[`worker_linux_amd64.gz`](internal/workerbin/worker_linux_amd64.gz)）**：使 `renameFileWithSuffix` 在目标后缀文件已存在时保持幂等、消除 `runSingleMode` 首轮上传重复阶段日志并补全 `resolveLocalOutput` 兜底及 `reloadTaskUploadConfig` / `applyUploadUpdateToTasks` / `cmdPostExportHook` 的路径展开；同时支持 `cmdRetryUploadStart` 接管卡在 `stage=retrying && last_stage=uploading` 的旧会话并重编内嵌 Worker 二进制。
  - **Web 与 iOS 立即重传入口（[`JasnaTaskDetailModal.tsx`](web/src/components/JasnaTaskDetailModal.tsx)、[`types/index.ts`](web/src/types/index.ts)、[`JasnaTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaTaskDetailSheet.swift)、[`JasnaManagedTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaManagedTaskDetailSheet.swift)）**：任务处于上传重试循环（`retrying` + `uploading`）时开放「重试上传」按钮，可直接切换新 Worker 立即完成上传。

## [0.9.14] - 2026-12-07

### 界面与体验优化

- **优化算力节点卡片的磁盘信息与上传盘 / 存储盘容量展示（后端 + Web + iOS）**：
  - **后端透传上传策略（[`pool_models.go`](internal/jasna/pool_models.go)、[`scheduler.go`](internal/jasna/scheduler.go)、[`rclone_quota_cache_test.go`](internal/jasna/rclone_quota_cache_test.go)）**：`NodeScheduleCandidate` 新增 `auto_upload` 与 `upload_mode` 字段，精确反映节点当前是否启用自动上传及目标上传通道。
  - **磁盘图标与总空间展示（[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)、[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)、[`JasnaBatchDeploySheet.swift`](ios/ColabManager/Features/Jasna/JasnaBatchDeploySheet.swift)）**：将节点卡片上的「磁盘」文字替换为硬盘图标，移除 `(N盘)` / `(N块)` 硬盘数量文本，并将节点摘要容量调整为展示磁盘总空间（悬停提示仍保留分盘详情）。
  - **按上传配置动态切换下方容量条（[`storage.ts`](web/src/utils/storage.ts)、[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)、[`JasnaTaskPoolModels.swift`](ios/ColabManager/Core/Models/JasnaTaskPoolModels.swift)、[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)）**：当节点启用上传且存在可用上传盘目标时继续展示 `上传盘` 容量条；当节点配置为不上传或无可用上传盘时，自动回退展示输出目录对应的 `存储盘` 容量与进度条。
- **节点环境管理支持点击每个磁盘直接弹出文件管理器模态框（Web + iOS）**：
  - **Web（[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`Modal.tsx`](web/src/components/ui/Modal.tsx)、[`FileManagerPanel.tsx`](web/src/components/FileManagerPanel.tsx)、[`RcloneFilesPanel.tsx`](web/src/components/RcloneFilesPanel.tsx)）**：节点环境管理面板中的每个本地挂载盘（如 `/`、`/kaggle/input` 等）与每个上传盘（`GD 直连` / `local_dir` / `rclone`）均可直接点击，以模态框弹出对应路径的文件管理器；内部操作弹窗提升为 `z-[60]` 保证层级正确，挂载单文件非目录路径时自动回退并定位至上级目录。
  - **iOS（[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)、[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift)、[`FileManagerView.swift`](ios/ColabManager/Features/More/Files/FileManagerView.swift)）**：为每个本地磁盘与上传盘行接入 `.sheet` 模态文件管理器入口并自动定位目标路径，同步支持非目录挂载文件上级回退与模态关闭按钮。
- **调整任务进度条中「本阶段剩」与「总剩」的配色区分（[`TaskStageProgress.tsx`](web/src/components/TaskStageProgress.tsx)、[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)）**：取消「本阶段剩」的蓝色高亮与图标，仅对包含整任务「总剩 / 整任务剩余」的信息保留蓝色高亮展示。
- **修复 iOS 端 `Jasna LTX` 页面向上滚动时大标题无法缩小居中并持续占用顶部空间的问题（[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift)、[`JasnaTaskCenterView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterView.swift)）**：将顶层固定 `VStack` 分段栏重构为单一根 `ScrollView` 内联布局（与 `总览` 页一致），使 `NavigationStack` 原生大标题在向上滚动时可平滑折叠居中。
- **新增 Colab 按机型剩余时长派发下限与空闲设备自动释放配置（后端 + Web + iOS）**：
  - **配置与校验（[`config.go`](internal/config/config.go)、[`handlers_settings.go`](internal/server/handlers_settings.go)、[`config_test.go`](internal/config/config_test.go)、[`server_test.go`](internal/server/server_test.go)）**：新增 `colab_dispatch_min_remaining_hours`（支持为 `G4`、`L4`、`T4`、`A100`、`H100`、`V100` 等设备分别配置剩余时长下限）、`colab_auto_release_idle_enabled` 开关与 `colab_auto_release_idle_hours` 阈值（`0.1–72` 小时）。
  - **调度拦截与空闲自动释放（[`pool_models.go`](internal/jasna/pool_models.go)、[`scheduler.go`](internal/jasna/scheduler.go)、[`manager.go`](internal/jasna/manager.go)、[`auto_release.go`](internal/server/auto_release.go)、[`events.go`](internal/server/events.go)）**：当 Colab 设备剩余回收时长低于对应机型下限时，调度器暂停向其派发新任务并给出原因说明；开启空闲自动释放且设备完全空闲（无运行中/派发中任务、无下载、无活跃终端或部署且 GPU 空闲）并低于阈值时自动释放设备并记录日志。
  - **Web 与 iOS 设置页面（[`Settings.tsx`](web/src/pages/Settings.tsx)、[`types/index.ts`](web/src/types/index.ts)、[`SettingsModels.swift`](ios/ColabManager/Core/Models/SettingsModels.swift)、[`SettingsView.swift`](ios/ColabManager/Features/More/Settings/SettingsView.swift)、[`ModelDecodingTests.swift`](ios/ColabManagerTests/ModelDecodingTests.swift)）**：在「Colab 设置」新增 6 机型剩余时长派发下限配置及「空闲设备临近回收自动释放」开关与小时数调节。

## [0.9.13] - 2026-12-07

### 缺陷修复

- **修复 Colab 设备因网络抖动暂未刷新出来被误判为「设备已移除」并优化回队排序（后端）**：
  - **防网络抖动误判（[`state.go`](internal/colab/state.go)、[`service.go`](internal/colab/service.go)、[`registry.go`](internal/nodes/registry.go)、[`manager.go`](internal/jasna/manager.go)、[`scheduler.go`](internal/jasna/scheduler.go)）**：多账号部分失败时强制将聚合缓存标为 stale 并保留每账号 `SessionError` 状态，且对 `sessions` 返回空而 `status` 报错且本地仍有 `sessions.json` 的异常场景判定为瞬时失败；新增 `CanTrustColabRemovalForNode` 与 `ListLocalSessionNamesStrict` 保护 `pollOnlineSessions` 与调度器；若本地 `sessions.json` 仍存在对应会话，调度器需连续缺失至少 3 个周期且持续超过 90 秒才确认移除，避免因单次网络抖动触发任务回队或被其他账号的空闲设备抢占。
  - **回队任务排在队尾（[`scheduler.go`](internal/jasna/scheduler.go)）**：在 `resetManagedTaskForRequeue` 重置 `Priority` 并在 `handleNodeOffline` 与 GPU 过载回退时分配 `NextQueueOrder()`（同一节点回退的多任务按原顺序依次追加至等待队列末尾），不再插队到队首；并在 [`service_cache_test.go`](internal/colab/service_cache_test.go) 与 [`scheduler_test.go`](internal/jasna/scheduler_test.go) 补充完整回归单测。

### 新增与改进

- **iOS App 支持底部导航栏自定义排序（[`NavigationTabModels.swift`](ios/ColabManager/Core/Models/NavigationTabModels.swift)、[`AppPreferences.swift`](ios/ColabManager/Core/Storage/AppPreferences.swift)、[`AppStore.swift`](ios/ColabManager/Core/State/AppStore.swift)、[`MainTabView.swift`](ios/ColabManager/App/MainTabView.swift)、[`MoreHubView.swift`](ios/ColabManager/Features/More/MoreHubView.swift)、[`TabOrderEditorView.swift`](ios/ColabManager/Features/More/TabOrderEditorView.swift)）**：
  - 在「更多功能」顶部新增「底部导航栏排序」自定义入口与实时 5 槽位底栏预览，将原有主标签页及「远程文件管理」「系统设置与偏好」「日志中心」「服务器连接管理」与 Colab 扩展功能统一纳入拖拽排序并持久化存储。
  - 严格保证底部导航栏始终展示 **5** 个入口（用户排序列表前 4 位直达标签 + 固定第 5 位「更多」），第 5 位及之后的功能按排序收入「更多功能」，同时适配所有内嵌导航栈与程序化跳转逻辑，并在 [`TabOrderTests.swift`](ios/ColabManagerTests/TabOrderTests.swift) 中补充排序规范化、隐藏项保留及持久化单元测试。
- **支持在「设置 -> Colab 设置」手动配置各套餐 Colab 设备回收时长（后端 + Web + iOS）**：
  - **后端配置与告警（[`config.go`](internal/config/config.go)、[`handlers_settings.go`](internal/server/handlers_settings.go)、[`models.go`](internal/colab/models.go)、[`service.go`](internal/colab/service.go)、[`orphan.go`](internal/colab/orphan.go)、[`telegram.go`](internal/notify/telegram.go)、[`events.go`](internal/server/events.go)）**：新增 `colab_runtime_hours_pro_plus`（Pro+ / Ultra，默认 `24` 小时）与 `colab_runtime_hours_pro`（Pro 及其他套餐，默认 `4` 小时）配置项，支持 `0.5`～`72` 小时小数输入（如 `3.5` 小时）；`SessionInfo.MaxRuntimeHours`、`RuntimeAlertEvent.MaxRuntimeHours` 升级为 `float64` 并基于当前配置动态计算剩余时长与临近回收预警文案。
  - **Web（[`Settings.tsx`](web/src/pages/Settings.tsx)、[`runtime.ts`](web/src/utils/runtime.ts)、[`App.tsx`](web/src/App.tsx)、[`Dashboard.tsx`](web/src/pages/Dashboard.tsx)、[`Devices.tsx`](web/src/pages/Devices.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)）**：在「设置 -> Colab 设置」新增「Pro+ / Ultra 回收时长」与「Pro 及其他回收时长」配置，并将 4 个阈值输入框整合为单行紧凑 4 列布局（内嵌 `小时` / `CU` 单位，将说明文字收敛为 `HelpTooltip` 悬浮提示）；移除整数截断，全端同步展示小数时长与预计回收时间；同时将「算力节点就绪概览」与「运行中的任务」回收徽章精简为满 1 小时仅显示小时（如 `20h`）、不足 1 小时显示分钟（如 `45m`），完整精确时长保留在悬停提示中。
  - **iOS（[`SessionModels.swift`](ios/ColabManager/Core/Models/SessionModels.swift)、[`SettingsModels.swift`](ios/ColabManager/Core/Models/SettingsModels.swift)、[`AppStore.swift`](ios/ColabManager/Core/State/AppStore.swift)、[`SettingsView.swift`](ios/ColabManager/Features/More/Settings/SettingsView.swift)、[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift)、[`JasnaTaskCenterView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterView.swift)、[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)、[`JasnaTaskCardView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCardView.swift)、[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)）**：同步支持 `Double` 精度配置与 0.5h 步进调节，并在 [`config_test.go`](internal/config/config_test.go)、[`tier_test.go`](internal/colab/tier_test.go)、[`telegram_test.go`](internal/notify/telegram_test.go)、[`server_test.go`](internal/server/server_test.go) 与 [`ModelDecodingTests.swift`](ios/ColabManagerTests/ModelDecodingTests.swift) 中补充默认 24h/4h 及小数（3.5h）场景单测。

## [0.9.12] - 2026-12-07

### 缺陷修复

- **修复 `JasnaManagedTaskDetailSheet` 编译报错（`liveTask.dispatch.mode == "auto"`）**：
  - [`JasnaManagedTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaManagedTaskDetailSheet.swift)：`DispatchPolicy.mode` 字段类型为 `String`，将 `liveTask.dispatch.mode == .auto` 修正为 `liveTask.dispatch.mode == "auto"`。

## [0.9.11] - 2026-12-07

### 缺陷修复

- **修复 iOS Release 编译时 `JasnaManagedTaskDetailSheet` `Group` 泛型推断失败问题**：
  - [`JasnaManagedTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaManagedTaskDetailSheet.swift)、[`JasnaTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaTaskDetailSheet.swift)：将任务详情卡片内上传路径文案与颜色逻辑抽离为纯计算属性 `uploadPathDisplay`，避免在 SwiftUI `@ViewBuilder` `Group` / `VStack` 内混合局部 `let` 绑定与立即执行闭包触发 Xcode 16.4 `Group.init`（`TableRowBuilder<R>`）重载推断报错。

## [0.9.10] - 2026-12-07

### 新增与改进

- **为 Colab 设备运行中任务及节点环境管理展示简易剩余回收时长（Web + iOS）**：
  - **Web（[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)）**：在任务中心「运行中的任务」卡片、算力节点概览卡片以及「节点环境管理」标题栏与单节点运行中任务卡片中，为 Colab 设备新增「垃圾桶图标 + 简易剩余回收时长」徽章（无进度条与多余文案，支持按剩余比例/最后 30m 预警变色及悬停查看预计回收时刻）。
  - **iOS（[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)、[`JasnaTaskCenterView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterView.swift)、[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)、[`JasnaTaskCardView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCardView.swift)、[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift)）**：新增轻量 `ColabReclaimTimeBadge` 组件，在运行中任务卡片、算力节点状态卡片及节点环境管理卡片顶部统一展示垃圾桶图标与剩余回收时长。
- **为每个 Colab 设备（含孤立实例）添加官网地址直达与一键复制（后端 + Web + iOS）**：
  - **后端（[`registry.go`](internal/nodes/registry.go)、[`nodes_test.go`](internal/nodes/nodes_test.go)）**：在 `normalizeColabSessions` 中为缺少 `connect_url` 但具备 `endpoint` 的 Colab 会话兜底回填 `colab.BuildConnectURL("", endpoint)`，并补充 `TestNormalizeColabSessionsBackfillsConnectURL` 单元测试。
  - **Web（[`AccountBadge.tsx`](web/src/components/AccountBadge.tsx)、[`Devices.tsx`](web/src/pages/Devices.tsx)、[`Dashboard.tsx`](web/src/pages/Dashboard.tsx)、[`Workbench.tsx`](web/src/pages/Workbench.tsx)、[`Terminal.tsx`](web/src/pages/Terminal.tsx)）**：新增共享辅助函数 `getColabConnectURL` 与 `getColabConnectTooltip`；在节点管理列表（常规与孤立实例）与右侧详情面板（含一键复制直达地址与所属账号提示）、总览算力节点矩阵、Notebook 工作台及终端页面工具栏均增加「Colab 官网 / 官网」直达入口。
  - **iOS（[`SessionModels.swift`](ios/ColabManager/Core/Models/SessionModels.swift)、[`DeviceDetailView.swift`](ios/ColabManager/Features/Devices/DeviceDetailView.swift)、[`DevicesView.swift`](ios/ColabManager/Features/Devices/DevicesView.swift)、[`DashboardView.swift`](ios/ColabManager/Features/Dashboard/DashboardView.swift)、[`WorkbenchView.swift`](ios/ColabManager/Features/More/Workbench/WorkbenchView.swift)、[`TerminalContainerView.swift`](ios/ColabManager/Features/Terminal/TerminalContainerView.swift)、[`ModelDecodingTests.swift`](ios/ColabManagerTests/ModelDecodingTests.swift)）**：新增 `supportsColabURL` / `resolvedColabConnectURLString` / `colabConnectURL` 计算属性与单元测试；在设备详情页快捷操作区（支持打开与复制）、设备列表右滑与长按菜单、孤立实例操作胶囊、总览设备行右侧 Safari 入口、工作台目标设备区及终端菜单中统一提供 Colab 官网直达，本机与 SSH 节点自动隐藏。

## [0.9.9] - 2026-12-07

### 缺陷修复

- **修复任务进入上传阶段后持续卡在 0% 并导致同任务被重放的问题（Worker `2.6.7` + 调度器）**：
  - [`cmd/colab-worker/nvidia_jasna.go`](cmd/colab-worker/nvidia_jasna.go)、[`cmd/colab-worker/main.go`](cmd/colab-worker/main.go)、[`cmd/colab-worker/task.go`](cmd/colab-worker/task.go)、[`cmd/colab-worker/upload.go`](cmd/colab-worker/upload.go)、[`cmd/colab-worker/queue.go`](cmd/colab-worker/queue.go)、[`cmd/colab-worker/overview.go`](cmd/colab-worker/overview.go)：为 `expandHomeTilde` 增加 `os/user.Current()` 与 root 兜底，并在任务提交、运行、重命名后缀（`renameFileWithSuffix`）、上传（`uploadOneFile` / `resolveLocalOutput` / `rcloneUpload` / `copyToDriveMount`）及断点缓存扫描中统一展开 `~/` 路径，解决节点工作目录配置为 `~/...` 时上传前重命名报 `no such file or directory` 并在 0% 反复重试的问题；同时在 `cmdTaskSubmit` 补充同节点活跃 `pool_task_id` 去重防呆校验并重建内嵌 [`internal/workerbin/worker_linux_amd64.gz`](internal/workerbin/worker_linux_amd64.gz)。
  - [`internal/jasna/scheduler.go`](internal/jasna/scheduler.go)：修复 `runDispatchCycle` 对 Worker 侧原地重试中（`RemoteTaskID` 非空或 `TmuxAlive == true` 且阶段为 `retrying`）的任务误判为调度器停泊重试并重复下发第二份并发任务的问题。
  - [`internal/jasna/manager.go`](internal/jasna/manager.go)：概览水合在 `retrying` 阶段无日志进度覆盖时保留 Worker 上报的 `ProgressText`（包含上传失败原因与倒计时），避免界面仅显示「执行中...」。

### 体验优化与改进

- **任务详情展示当前生效上传路径（后端 + Web + iOS）**：
  - [`pool_models.go`](internal/jasna/pool_models.go)、[`scheduler.go`](internal/jasna/scheduler.go)、[`manager.go`](internal/jasna/manager.go)：为 `ManagedTask` 新增 `effective_upload_mode` 与 `effective_upload_dest` 字段，在 `BuildSnapshot`、`GetManagedTask`、`UpdateTask`、`SyncNodeOverview` 及 `SyncActiveTasksUploadConfig` 中按执行节点与任务实时配置解析并同步当前上传目标，并在 [`scheduler_test.go`](internal/jasna/scheduler_test.go) 补充测试。
  - [`JasnaTaskDetailModal.tsx`](web/src/components/JasnaTaskDetailModal.tsx)、[`JasnaManagedTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaManagedTaskDetailSheet.swift)、[`JasnaTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaTaskDetailSheet.swift)：在「路径与时间」详情区域展示「当前上传路径」（区分 `rclone` / `Drive 挂载` / `本机归档` 或「不自动上传」），上传完成后显示「已上传路径」。
- **精简日志弹窗操作并优化日志行数切换栏响应式显示（Web + iOS）**：
  - [`JasnaTaskLogsSheet.swift`](ios/ColabManager/Features/Jasna/JasnaTaskLogsSheet.swift)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)：移除 App 与网页任务日志弹窗顶部的「停止任务」按钮，避免查看日志时误触中断任务（停止入口仍保留在任务卡片与详情操作栏中）。
  - [`Modal.tsx`](web/src/components/ui/Modal.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`VideoDownloadPanel.tsx`](web/src/components/VideoDownloadPanel.tsx)：为弹窗标题区与右侧操作区增加自适应换行（`flex-wrap`）及 `whitespace-nowrap`，确保窄屏下 `200行 / 500行 / 1000行 / 全部` 切换栏不会被标题或多余按钮挤出可视范围。

## [0.9.8] - 2026-12-07

### 缺陷修复与改进

- **修复文件管理复制 / 移动 / 创建目录在高负载或远端操作时频繁失败的问题（后端）**：
  - [`internal/colab/service.go`](internal/colab/service.go)：将 Colab `runFileOpPython`（覆盖 `MovePaths` / `CopyPaths` / `DeletePaths` / `ExtractArchive` / `CompressPaths` / `ChmodPath`）、`MakeDir` 与 `RemoveFile` 统一升级为**优先走 SSH 复用通道 (`python3 -`)**，仅在 SSH 传输未就绪时调用 `YieldKernelBridge` 退回 `colab exec`；对远端文件系统错误直接返回而不再无效重试，并将长耗时文件操作超时提升至 120s–600s。
  - [`internal/filesvc/service.go`](internal/filesvc/service.go)：SSH 节点 `MovePaths` / `CopyPaths` 优先使用 `python3 -` 返回结构化结果并保持与 Colab 一致的同目录 `_copy` 自动重命名及自目录/子目录防呆校验，shell 降级路径修复未转义引号及空错误信息返回；本机节点同步修复同目录复制 `_copy`、同名重命名覆盖自身、自目录/子目录保护及跨挂载点移动（`EXDEV`）回退，并在 [`files_test.go`](internal/colab/files_test.go) 与 [`service_test.go`](internal/filesvc/service_test.go) 补充完整单元测试。
- **优化 iOS App 文件管理交互与网络延迟等待反馈（iOS）**：
  - [`FileManagerView.swift`](ios/ColabManager/Features/More/Files/FileManagerView.swift)、[`RcloneFilesPanelView.swift`](ios/ColabManager/Features/More/Files/RcloneFilesPanelView.swift)：为文件夹点击、`.. 返回上一级`、面包屑路径切换、工具栏刷新与云盘「上级/根目录」新增轻量触觉反馈、行按压高亮、目标行内嵌 `ProgressView` 与「正在打开...」提示、面包屑顶部流光进度条及加载胶囊提示，并通过 `loadGeneration` 防乱序覆盖；新建/重命名/移动/复制/删除/解压/改权限均展示顶部内联状态横幅。

## [0.9.7] - 2026-12-07

### 缺陷修复与改进

- **Worker 执行日志明确记录完整 `jasna` 命令（Worker `2.6.6`）**：
  - [`cmd/colab-worker/task.go`](cmd/colab-worker/task.go)、[`cmd/colab-worker/main.go`](cmd/colab-worker/main.go) 规范化 `manifest.mode`（默认 `run`），在启动 `jasna` 前向 `task.log` 与 `latest.log` 输出 `[jasna-studio] 执行命令 (mode=...): ...`（含 `CUDA_VISIBLE_DEVICES`、可执行文件路径及 `--ltx-trial` 等完整参数），重建内嵌 [`internal/workerbin/worker_linux_amd64.gz`](internal/workerbin/worker_linux_amd64.gz)，并补充 [`TestFormatJasnaCommandForLog`](cmd/colab-worker/worker_test.go) 与阶段解析防回归测试 [`TestWorkerCommandLogIgnoredByStageParser`](internal/jasna/manager_test.go)。
- **修复编辑任务将「试用测速」改为「正式修复」后的状态与续传一致性（后端 + Web + iOS）**：
  - [`internal/jasna/scheduler.go`](internal/jasna/scheduler.go)：`UpdateTask` 规范化并校验 `Mode / Model / OutputFormat / UploadMode` 及 `trial` 约束；当核心执行规格变更时自动清空旧 `RemoteTaskID / Resumable / HasResumeCache / Stages / OutputPath`，防止「原节点续传」误复用旧 `trial` 远端 `manifest.json`；`canAdoptActiveRemoteAttempt` 与 `canAdoptSucceededRemoteAttempt` 禁止跨模式误认领，`SyncNodeOverview` 同步活跃任务的实际远端运行模式，`executeDispatch` 事件日志补充 `执行模式` 字段，并新增 [`TestUpdateManagedTaskTrialToRunDispatchesRunAndClearsStaleRemote`](internal/jasna/scheduler_test.go)。
  - Web（[`JasnaCreateTaskModal.tsx`](web/src/components/JasnaCreateTaskModal.tsx)、[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)）与 iOS（[`JasnaPublishTaskSheet.swift`](ios/ColabManager/Features/Jasna/JasnaPublishTaskSheet.swift)、[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)）：编辑或复用 `trial` 任务切回「正式修复」时自动按全局默认配置恢复 `autoUpload` 开关；运行中任务卡片同步展示「试用测速 / 正式修复」模式徽章。

## [0.9.6] - 2026-12-07

### 新增与改进

- **处理日志与下载日志新增「全部」行数查看选项（Worker 2.6.5 + 后端 + Web + iOS）**：
  - 在 Web（[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`VideoDownloadPanel.tsx`](web/src/components/VideoDownloadPanel.tsx)、[`jasna.ts`](web/src/constants/jasna.ts)）与 iOS（[`JasnaTaskLogsSheet.swift`](ios/ColabManager/Features/Jasna/JasnaTaskLogsSheet.swift)）的日志行数切换器中于 `1000行` 之后新增「全部」选项，透传 `-1` / `?tail=all`。
  - 升级 `colab-worker` 至 `2.6.5`（[`queue.go`](cmd/colab-worker/queue.go)、[`download.go`](cmd/colab-worker/download.go)、[`watch.go`](cmd/colab-worker/watch.go)）并同步更新后端（[`parser.go`](internal/jasna/parser.go)、[`manager.go`](internal/jasna/manager.go)、[`downloads.go`](internal/jasna/downloads.go)、[`stream.go`](internal/jasna/stream.go) 与 HTTP 路由），支持返回全部历史日志并限制单次安全字节上限（4 MiB）以避免超长日志阻塞传输。

## [0.9.5] - 2026-12-07

### 新增与改进

- **支持 Jasna 任务运行期间动态更新并应用设备最新上传路径（Worker + 后端）**：
  - **Worker 热更新与动态重载（[`main.go`](cmd/colab-worker/main.go)、[`upload.go`](cmd/colab-worker/upload.go)、[`task.go`](cmd/colab-worker/task.go)、[`overview.go`](cmd/colab-worker/overview.go)）**：升级 `colab-worker` 至 `2.6.4` 并重建内嵌二进制 [`worker_linux_amd64.gz`](internal/workerbin/worker_linux_amd64.gz)；新增 `task-update-upload` 子命令同步改写节点上活跃与排队中的正式任务 `manifest.json`（保留 `trial` 任务与终态任务不变）。在单视频模式（`runSingleMode`）、批量队列（`runBatchMode`）、目录导出回调（`cmdPostExportHook`）及上传重试等待（`runUploadWithRetry`）前均重新读取 `manifest.json`，检测到上传配置变更后立即唤醒重试并按最新 `rclone` / `drive_mount` / `local_dir` / `none` 通道与目录执行上传。
  - **服务端配置同步与事件通知（[`manager.go`](internal/jasna/manager.go)、[`task_store.go`](internal/jasna/task_store.go)、[`scheduler.go`](internal/jasna/scheduler.go)、[`handlers_jasna.go`](internal/server/handlers_jasna.go)、[`handlers_nodes.go`](internal/server/handlers_nodes.go)、[`handlers_task_pool.go`](internal/server/handlers_task_pool.go)）**：新增 `resolveEffectiveSessionUpload`（同步兜底 `RetryUpload` 的本地归档默认目录与非 Colab 限制）与 `SyncActiveTasksUploadConfig`；在修改节点/会话配置、本机/SSH 节点配置、全局默认配置及批量部署应用配置时，自动向在线节点运行中/排队任务同步新上传目标、刷新缓存并补充任务事件与通知触发；在 [`worker_test.go`](cmd/colab-worker/worker_test.go) 与 [`manager_test.go`](internal/jasna/manager_test.go) 中补充完整单元测试。
  - 含前序提交：展示 Colab 内核状态与空闲回收风险、修复停用账号死锁并新增任务期间内核桥接保活。

## [0.9.4] - 2026-12-06

### 新增与改进

- **按 Colab 账号订阅等级动态区分单次运行时长上限与剩余使用时间（后端 + 通知 + Web + iOS）**：
  - **后端模型与会话注入（[`models.go`](internal/colab/models.go)、[`tier.go`](internal/colab/tier.go)、[`service.go`](internal/colab/service.go)、[`orphan.go`](internal/colab/orphan.go)）**：新增 `MaxRuntimeHoursForTier` 与 `SessionInfo.account_subscription_tier` / `max_runtime_hours` 字段，统一约定 **Pro+ / Ultra（含 `SUBSCRIPTION_TIER_ULTRA`）为 24 小时**、**Pro 及其他账号（含未探测兜底）为 12 小时**；在拉取会话列表时并发预热等级缓存并在 `enrichSessionWithActivity`、状态查询及对账/纳管路径中自动注入，等级变更时即时推送快照。
  - **运行时长与回收预警（[`telegram.go`](internal/notify/telegram.go)、[`events.go`](internal/server/events.go)）**：`CheckSessionRuntimes` 与事件日志按设备对应的 `12h / 24h` 上限计算预计回收时间、按比例缩放 `warning`（1/2 上限）与 `critical`（1/4 上限）阈值，并在通知标题与建议文案中准确展示当前上限小时数。
  - **Web 与 iOS 剩余时间展示（[`runtime.ts`](web/src/utils/runtime.ts)、[`Dashboard.tsx`](web/src/pages/Dashboard.tsx)、[`Devices.tsx`](web/src/pages/Devices.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`App.tsx`](web/src/App.tsx)、[`Settings.tsx`](web/src/pages/Settings.tsx)、[`SessionModels.swift`](ios/ColabManager/Core/Models/SessionModels.swift)、[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)、[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift)）**：按会话等级（回退关联账号等级）动态计算剩余时长、进度条百分比、预警状态及上限提示（标注 `12h` / `24h` 上限），并补充 Go 与 iOS 单元测试。

### 缺陷修复

- **修复 iOS 创建 Colab 设备后自动弹出日志界面的问题（iOS）**：[`CreateDeviceSheet.swift`](ios/ColabManager/Features/Devices/CreateDeviceSheet.swift) 在提交创建任务并刷新后台任务列表后直接关闭弹窗返回上一层，不再强制弹出 `JobLogSheet`（需要查看日志时仍可在设备页/总览的后台任务卡片点击进入）。
- **修复停用 Colab 账号导致整个服务端卡死的重入锁死锁问题（后端）**：
  - 移除 [`handleUpdateAccount`](internal/server/handlers_accounts.go) 在持有 `config.Store` 写锁的回调内重入调用 `EnabledAccounts()`（获取读锁导致 `sync.RWMutex` 永久卡死）的问题，改在 [`Store.UpdateAccount`](internal/config/accounts.go) 写锁内原子校验「至少保留一个启用账号」，并在 [`InvalidateAccount`](internal/colab/service.go) 与处理器中同步过滤已停用账号的缓存会话并推送快照；补充配置与服务端防回归测试。

## [0.9.3] - 2026-12-06

### 界面与交互优化

- **任务卡片顶部去胶囊化并统一进度指标内联展示（Web + iOS）**：
  - 移除运行中任务卡片顶部的剩余时间与推理速率胶囊徽章，新增并复用 `TaskProgressMetricsLine`（[`TaskStageProgress.tsx`](web/src/components/TaskStageProgress.tsx)、[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)）与 `TaskProgressMetricsLineView`（[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)、[`JasnaTaskCardView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCardView.swift)），在进度条下方统一以轻量内联样式展示步数进度、速率、已用时长及本阶段/总剩余时间，消除冗余重复信息。
- **优化算力节点就绪概览排序、区分「满负荷」状态并隐藏槽位显示（后端 + Web + iOS）**：
  - 在 Go 后端（[`scheduler.go`](internal/jasna/scheduler.go)）、Web（[`jasna.ts`](web/src/constants/jasna.ts)、[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)）与 iOS（[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)、[`JasnaTaskCenterView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterView.swift)）统一按「修复中 > 已就绪空闲 > 满负荷 > 未就绪 > 未激活 > 部署/探测中 > 未部署 > 离线」稳定排序。
  - 环境已就绪但因 GPU 使用率过高/显存不足或容量占满导致无空闲容量（`free_slots <= 0`）的节点，统一显示琥珀色/橙色「满负荷」徽章并隐藏矛盾的「空闲」标签，在卡片底部展示具体过载原因，并同步适配任务创建与发布弹窗（[`JasnaCreateTaskModal.tsx`](web/src/components/JasnaCreateTaskModal.tsx)、[`JasnaPublishTaskSheet.swift`](ios/ColabManager/Features/Jasna/JasnaPublishTaskSheet.swift)）。
  - 隐藏任务中心概览栏、节点卡片及发布弹窗中的「槽位 / 空闲槽位」数字与进度条显示，节点卡片首行直接统一展示 GPU 型号与磁盘余量，同时保留底层容量判断与「满负荷」提示。

### 缺陷修复

- **修复后台设备创建队列「立即重试」按钮在重试期间及点击后不消失的问题（后端 + Web + iOS）**：
  - 在 [`manager.go`](internal/jobs/manager.go) 中，使 `RetryNow` 持锁同步切换状态为 `running`、递增尝试次数、清空 `NextRetryAt` 并广播状态与列表变更（拒绝并发重复触发）；将 `launchWithRetry` 中状态切为 `running` 与 `fireListChanged()` 提前至 `tryReconcile()` 对账之前，并在进入等待重试前清理遗留唤醒信号。
  - Web（[`Devices.tsx`](web/src/pages/Devices.tsx)、[`TopbarStatusPopovers.tsx`](web/src/components/TopbarStatusPopovers.tsx)）与 iOS（[`JobLogSheet.swift`](ios/ColabManager/Components/JobLogSheet.swift)）同步优化点击即时隐藏与列表刷新，并在 [`manager_test.go`](internal/jobs/manager_test.go) 中补充回归单元测试。
- **修正 `ltx-undistilled` 推荐显卡文案错误（Web + iOS）**：
  - 将 [`jasna.ts`](web/src/constants/jasna.ts) 与 [`JasnaModels.swift`](ios/ColabManager/Core/Models/JasnaModels.swift) 中 `LTX Top Quality (ltx-undistilled)` 的说明由「推荐 G4 / H100」修正为「推荐 G4 / L4」（H100 无硬件 NVENC 编码器，不支持 Jasna 硬件编码）。

## [0.9.2] - 2026-12-06

### 新增与改进

- **彻底移除旧版 `scripts/jasna-colab/` 脚本及相关兼容代码，统一使用 `colab-worker`（Worker + 后端 + Web + iOS）**：
  - 删除 `scripts/jasna-colab/`（含 `jasna.sh`、`download.sh`、`upload.sh`、`jasna.conf`、`drive.conf`、`job.conf`、`README.md`）。
  - 升级 `colab-worker` 至 `2.6.0`，移除 [`upgrade.go`](cmd/colab-worker/upgrade.go)、[`queue.go`](cmd/colab-worker/queue.go)、[`proc_detect.go`](cmd/colab-worker/proc_detect.go)、[`task.go`](cmd/colab-worker/task.go) 与 [`overview.go`](cmd/colab-worker/overview.go) 中的旧脚本探测、`queue_dispatch.py` 桥接、`run_task.sh` 补丁、兼容模式与任务迁移逻辑，统一以 `manifest.json` + `colab-worker` 执行与升级管理。
  - 清理 Go 后端（[`models.go`](internal/jasna/models.go)、[`worker_client.go`](internal/jasna/worker_client.go)、[`manager.go`](internal/jasna/manager.go)、[`scheduler.go`](internal/jasna/scheduler.go)、[`stream.go`](internal/jasna/stream.go)）、Web 前端（[`types/index.ts`](web/src/types/index.ts)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)）与 iOS 客户端（[`JasnaModels.swift`](ios/ColabManager/Core/Models/JasnaModels.swift)、[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)）中的 `scripts_ready`、`control_mode`、`legacy_running_tasks`、`legacy_waiting_tasks`、`script_dir` 及旧脚本 `/proc` 进程扫描，保留 `colab-worker` 原生二进制升级与 `queue.lock` 并发保护。
- **分阶段 Jasna 部署流水线、部署期官方程序模型权重预下载与环境预检权重检查（Worker + 后端 + Web + iOS）**：
  - **三阶段可断点续装部署与单阶段独立重试（[`nvidia_jasna.go`](cmd/colab-worker/nvidia_jasna.go)、[`ltx_weights.go`](cmd/colab-worker/ltx_weights.go)、[`ltx_weights_download.go`](cmd/colab-worker/ltx_weights_download.go)、[`sys_linux.go`](cmd/colab-worker/sys_linux.go)、[`task.go`](cmd/colab-worker/task.go)、[`main.go`](cmd/colab-worker/main.go)、[`manager.go`](internal/jasna/manager.go)、[`models.go`](internal/jasna/models.go)、[`parser.go`](internal/jasna/parser.go)、[`handlers_task_pool.go`](internal/server/handlers_task_pool.go)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaBatchDeployModal.tsx`](web/src/components/JasnaBatchDeployModal.tsx)）**：升级 `colab-worker` 至 `2.6.2`，将一键部署拆分为 `runtime`（Jasna 运行时）→ `rclone`（远程上传组件）→ `weights`（LTX 模型权重，默认开启并在批量部署中可选关闭）三个独立持久化阶段。新增多引擎权重预下载调度（`auto` / `chunked` / `aria2c` / `hf_cli` / `official`）及前端下载方式切换器：默认优先使用内置 64 MiB × 8 并发独立 TCP 连接的 HTTP Range 分段引擎绕过单连接约 450 MB 限速、具备单分片卡顿/低速看门狗换线与 `.chunks.json` 分片级断点续传和 SHA256 校验，并支持自动回退 `aria2c`、`hf-cli` 与官方 `jasna` CLI；前后均通过隔离空 `XDG_CONFIG_HOME` 的官方程序探测完成文件清单识别与最终规格验收，绝不占用激活码；同时修复 Linux PTY 启动时 `Setsid` 与 `Setpgid` 冲突及 `streamProcessWithPTY` 失败回退复用已启动 `Cmd` 触发 `exec: already started` 的问题。任一阶段失败均保留已完成阶段状态，支持「仅重试权重下载」「仅重试当前阶段」或「从失败阶段继续（`resume`）」。
  - **环境预检权重缓存检查与独立预下载入口（[`preflight.go`](cmd/colab-worker/preflight.go)、[`PreflightPanel.tsx`](web/src/components/PreflightPanel.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaBatchDeployModal.tsx`](web/src/components/JasnaBatchDeployModal.tsx)、[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)、[`JasnaPreflightSheet.swift`](ios/ColabManager/Features/Jasna/JasnaPreflightSheet.swift)）**：`preflight` 新增 `LTX 模型权重缓存`（`weights`）检查项，识别官方校验就绪（`.official-verified.json`）、缺失及可续传 `.part` 分片；在未激活状态下即可通过环境预检卡片、部署失败横幅或阶段重试按钮单独触发或续传官方权重下载。

### 缺陷修复

- **增强任务进度信息与推理速率结构化识别（Web + iOS）**：
  - 在 Web（[`jasna.ts`](web/src/constants/jasna.ts)、[`TaskStageProgress.tsx`](web/src/components/TaskStageProgress.tsx)、[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)）与 iOS（[`JasnaModels.swift`](ios/ColabManager/Core/Models/JasnaModels.swift)、[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)、[`JasnaTaskCardView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCardView.swift)）中新增 `parseTaskProgressMetrics`，自动从 `tqdm` 进度文本（如 `进度 2960/9675 | 1:00:22<1:45:41, 1.06step/s, run 7:30:28 left`）提取步数进度、推理/传输速率（`step/s`、`s/step`、`it/s`、`fps`、`MiB/s`）、阶段耗时/剩余与整任务剩余，并在任务标签栏高亮展示实时速率徽章，同时以防折行分段替代原始 `left` 孤立断行文本。
- **修复 iOS 任务卡片标签换行重叠与统一上传阶段文案（后端 + Web + iOS）**：
  - 在 [`DesignSystem.swift`](ios/ColabManager/Components/DesignSystem.swift) 中统一 `FlowLayout.sizeThatFits` 与 `placeSubviews` 为共享布局计算并加入亚像素容差，解决标签胶囊实际换行后高度未计入导致 `LTX Top Quality` 与阶段进度条重叠的问题。
  - 将后端（[`parser.go`](internal/jasna/parser.go)）、Web（[`TaskStageProgress.tsx`](web/src/components/TaskStageProgress.tsx)、[`jasna.ts`](web/src/constants/jasna.ts)、[`Settings.tsx`](web/src/pages/Settings.tsx)）及 iOS（[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)、[`SettingsView.swift`](ios/ColabManager/Features/More/Settings/SettingsView.swift)）中写死的「上传 GD / 上传 Google Drive」文案统一调整为「上传影片」（适配多云盘与本地目录等多种目标存储）。
- **仅在任务失败后才显示节点 15 分钟激活码冷却倒计时（调度器）**：
  - 在 [`scheduler.go`](internal/jasna/scheduler.go) 的 `EvaluateNodes` 与 `reconcileSucceededRemoteTasksForNode` 中跳过运行中（`isRemoteTaskActive`）与正常完成的任务，仅在任务异常失败/取消且距 `JasnaStartedAt` 不足 15 分钟时才计算并展示 `激活码冷却中` 与 `未就绪` 原因，避免任务正常运行时节点卡片误显示冷却倒计时造成误解。
- **修复对账自动纳管与外部纳管 Colab 设备缺失「剩余使用时间」展示与 24 小时回收预警的问题（后端）**：
  - 在 [`history.go`](internal/colab/history.go)、[`service.go`](internal/colab/service.go) 与 [`orphan.go`](internal/colab/orphan.go) 中新增幂等的 `AppendSessionCreatedEvent` 与 `recordSessionCreatedAt`，使设备创建异常/超时后触发 `ReconcileProvisionedSession` 自动纳管时同步写入 `session_created` 创建时间记录，不再因 `colab-cli` 未写出 `history/*.jsonl` 而导致前端与通知模块缺失 `created_at`。
  - 在 [`collector.go`](internal/telemetry/collector.go)、[`events.go`](internal/server/events.go) 与 [`handlers_sessions.go`](internal/server/handlers_sessions.go) 中接入遥测 `uptime_sec` 观察钩子（`SetUptimeHook` → `BackfillSessionCreatedAtFromUptime`），当缺少 `session_created` 历史记录（包含既有的对账设备与手动纳管的孤立设备）时自动依据 VM 运行时长反推并持久化创建时间，同时保留已有权威创建时间不被覆盖，并在会话缓存叠加层中即时生效。
- **修复 Jasna 在线激活成功后状态仍显示「待激活」的问题（Worker 2.6.3 + 后端 + Web + iOS）**：
  - Worker（[`nvidia_jasna.go`](cmd/colab-worker/nvidia_jasna.go)、[`overview.go`](cmd/colab-worker/overview.go)）：`cmdActivate` 激活成功后立即写入含激活状态的探测缓存（`Activated: true`）；`--activation-status` 探测超时放宽至 25s 并通过 `isJasnaActivationPositive` 综合解析命令输出与退出码，且探测超时时不再覆盖已验证的环境缓存，同时补充兜底迁移 `~/.config/jasna` 凭证目录。
  - 后端与客户端（[`manager.go`](internal/jasna/manager.go)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift)）：`ActivateOnline` 激活成功后立即更新并推送 `Env.Activated = true`，Web 与 iOS 客户端同步乐观更新并强制绕过概览缓存实时刷新。
- **多云盘配置完成后自动关闭管理弹窗（Web + iOS）**：
  - 在 [`RcloneRemoteManagerModal.tsx`](web/src/components/RcloneRemoteManagerModal.tsx) 与 [`RcloneRemoteManagerSheet.swift`](ios/ColabManager/Features/More/Files/RcloneRemoteManagerSheet.swift) 中，OAuth 授权并验证通过、表单保存/保存并测试通过以及保存 `rclone.conf` 后自动关闭配置弹窗（若连通性验证未通过或清空配置则保留页面便于排查），避免配置完成后表单重置导致用户误以为未成功而重复配置。
- **精简环境部署进度展示（Web + iOS）**：
  - 在 Web（[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)）与 iOS（[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)）的环境部署横幅中移除大面积分阶段卡片与阶段标签徽章，改为紧凑的状态标题搭配 `x/y` 步骤计数胶囊、单行进度日志与细进度条，大幅压缩纵向空间占用，同时保留失败重试与交互确认按钮。
- **优化硬件规格选择器消耗额度与详情展示（Web + iOS）**：
  - Web（[`HardwareSelector.tsx`](web/src/components/HardwareSelector.tsx)）：移除底部独立的「参考消耗」信息卡片，将「当前余额 ≈ 可运行时长」合并至上方已选硬件触发卡片右上角并保留参考美元估价；下拉列表通过 Portal 视口定位独立弹出以避免模态框裁剪与双重滚动条，选项卡片右上角展示 `CU/hr` 与预计可运行时长（`≈ ... 小时`）并移除多余勾选图标，详情与免责声明收纳至右上角 Portal 悬浮 Tooltip。
  - iOS（[`ColabDeviceCreateFormView.swift`](ios/ColabManager/Features/Devices/ColabDeviceCreateFormView.swift)）：重构表单内硬件规格选择模块，收敛为紧凑的已选触发卡片（含余额与可运行时长、参考美元估价）+ 独立规格选择弹窗；选项卡片采用橙色高亮边框标识选中状态（移除多余勾选图标），在右上角展示 `CU/hr` 与预计可运行时长，并将美元估价、场景说明、NVENC/等级受限提示与费率声明收纳至 `(i)` 详情弹窗中。
- **重构任务失败/原地重试/设备移除回队策略与启动前 LTX 模型权重预下载机制（Worker + 后端 + Web + iOS）**：
  - **严格区分失败边界与设备归属（[`scheduler.go`](internal/jasna/scheduler.go)、[`parser.go`](internal/jasna/parser.go)、[`task.go`](cmd/colab-worker/task.go)）**：仅视频拉取（`downloading`）阶段失败才直接将任务抛弃为终态 `failed` 移入本地持久化历史（不进入等待队列）并立即释放设备派发下一个任务；Jasna 运行及上传过程中出现任何异常均保留任务绑定当前设备并原地自动重试（严格遵守自 `jasna` 进程实际启动起算的 15 分钟激活码冷却限制），既不抛弃也不回队；仅当算力设备被删除、过期或回收移除时才将未完成任务退回等待队列等待新设备调度，临时掉线保持原设备归属。
  - **LTX 权重启动前断点续传预下载与跨版本复用（[`ltx_weights.go`](cmd/colab-worker/ltx_weights.go)、[`nvidia_jasna.go`](cmd/colab-worker/nvidia_jasna.go)、[`main.go`](cmd/colab-worker/main.go)、[`jasna.ts`](web/src/constants/jasna.ts)、[`JasnaModels.swift`](ios/ColabManager/Core/Models/JasnaModels.swift)）**：升级 `colab-worker` 至 `2.5.8`，在启动 `jasna` 与记录 `jasna_started_at` 之前自动校验并从 `huggingface.co` / `hf-mirror.com` 分片断点续传下载所需 `.safetensors.enc` 权重至共享缓存（`<jasna_root>/model_weights/ltx-restore/<branch>`）及 `.size` 校验并链接到当前发行目录，权重下载失败时退避续传重试、绝不启动 `jasna` 或占用 15 分钟激活码；同步新增 `downloading_weights` 与 `retrying` 活动阶段展示。
- **稳定持久化 Jasna `--online` 在线激活凭证目录，并统一 Web 终端环境变量（Worker + 后端）**：
  - **激活目录与 `jasna_root` 解耦及自动迁移（[`nvidia_jasna.go`](cmd/colab-worker/nvidia_jasna.go)、[`overview.go`](cmd/colab-worker/overview.go)、[`task.go`](cmd/colab-worker/task.go)、[`main.go`](cmd/colab-worker/main.go)、[`manager.go`](internal/jasna/manager.go)）**：升级 `colab-worker` 至 `2.5.7`，将 `XDG_CONFIG_HOME` 统一固定至规范目录 `$HOME/.jasna-studio/config-online`（`0700`），并在该目录为空时自动无损迁移既有 `<jasna_root>/config-online`（或默认根目录）凭证，确保同节点修改 `jasna_root` 安装路径时不丢失在线激活状态；同时在 `$JASNA_ROOT/bin/jasna` 生成 CLI 包装脚本。
  - **Web 终端自动继承一致的激活与可执行环境（[`bridge.go`](internal/terminal/bridge.go)、[`colab_fallback.go`](internal/terminal/colab_fallback.go)）**：本地 PTY、私有 SSH、Colab SSH/Jupyter PTY 及 `colab exec` 兼容终端会话均自动导出与 Worker 完全一致的 `XDG_CONFIG_HOME`、`JASNA_ROOT` 与 `PATH`（含 `tmux` 会话级环境变量注入），消除网页终端手动执行 `./jasna --activation-status` 提示未激活的偏差。
- **修复交互式终端（`term-*` / 任务终端）无法上下滚动历史内容的问题（后端 + Worker + Web）**：
  - **开启 `tmux` 鼠标滚轮支持与全局历史行数上限（[`bridge.go`](internal/terminal/bridge.go)、[`main.go`](cmd/colab-worker/main.go)、[`bridge_test.go`](internal/terminal/bridge_test.go)）**：将交互终端与后台任务 `tmux` 会话的 `mouse` 选项由 `off` 调整为 `on`，并移至每次 attach（含既有会话与 `jasna_*`/`dl_*` 任务标签）前统一执行；在新建 `tmux` 会话前通过 `start-server \; set-option -g history-limit 50000` 让初始窗格实际继承 50,000 行滚动历史，同时开启 `set-clipboard on` 与 `terminal-features ',xterm*:clipboard'`，修复在 `tmux` 备用屏幕下鼠标滚轮只输出上下方向键而无法回滚输出历史的问题。
  - **补齐前端触控滚动、翻页快捷键与 OSC 52 UTF-8 剪贴板支持（[`TerminalPane.tsx`](web/src/components/TerminalPane.tsx)、[`TerminalModal.tsx`](web/src/components/TerminalModal.tsx)）**：在启用鼠标追踪模式下补充单指触控纵向滚动与 `Shift+PageUp/PageDown`（发送 SGR 滚轮序列），设置 `scrollback: 10000` 与 `macOptionClickForcesSelection: true`，注册支持 UTF-8 解码的 OSC 52 剪贴板处理器并保留 `Ctrl/Cmd+C`（无选区时仍发送中断）与按住 `Shift` 原生选中复制体验。
- fix(colab-worker): 支持从 Base64 封装中提取 rclone OAuth Token
- **修复 Jasna LTX 缺失模型权重无法在 PTY 中自动下载，以及 15 分钟激活冷却期内仍派发新任务顶替原任务的问题（Worker + 后端 + Web）**：
  - **Worker 真 PTY 执行与权重下载自动确认（[`sys_linux.go`](cmd/colab-worker/sys_linux.go)、[`task.go`](cmd/colab-worker/task.go)、[`main.go`](cmd/colab-worker/main.go)）**：升级 `colab-worker` 至 `2.5.6`，通过 Linux PTY（`/dev/ptmx` + `/dev/pts/*` + `Setsid/Setctty` + `os.Stdin` 转发）启动 `jasna` 子进程，避免因无交互终端报 `LTX model files missing ... Run jasna in a terminal to download them`，并在检测到缺失权重交互下载确认提示时自动回复 `y`，同时准确记录 `jasna_started_at`。
  - **节点级 15 分钟激活码冷却与原任务队首优先重试（[`scheduler.go`](internal/jasna/scheduler.go)、[`pool_models.go`](internal/jasna/pool_models.go)、[`JasnaCreateTaskModal.tsx`](web/src/components/JasnaCreateTaskModal.tsx)、[`scheduler_test.go`](internal/jasna/scheduler_test.go)）**：从 `jasna` 进程实际启动时间（`jasna_started_at`）起算 15 分钟激活冷却并绑定到节点（含失败/取消/丢失/短时完成场景），在冷却期内严格禁止同节点启动第二个 `jasna` 进程；同时失败回队不再把原任务挪到队尾，并支持非本地输入的固定节点任务默认自动重试，确保冷却解除后优先重试原任务而不是被新任务顶替。

## [0.9.1] - 2026-12-06

### 界面与交互优化

- **优化 LTX 试用模式（8 阶段双轮迭代）与正式模式（4 阶段）任务进度识别与阶段徽章反馈（后端 + Web + iOS）**：
  - **识别 `LTX speed test 1/4..4/4` 与 `LTX speed 4/4 compose` 双轮阶段（[`models.go`](internal/jasna/models.go)、[`parser.go`](internal/jasna/parser.go)、[`manager_test.go`](internal/jasna/manager_test.go)）**：扩展 `reLTXStage` 与 `StageStep.speed_test` 字段，准确识别 LTX 试用模式第 1 轮 `LTX speed test 1/4 scan / 2/4 encode / 3/4 denoise / 4/4 compose` 与第 2 轮 `LTX 1/4 scan / 2/4 encode / 3/4 denoise / LTX speed 4/4 compose`（及正式模式 4 阶段）；修复试用模式下 `compose` 被强制回退为 `denoising` 且 `denoising` 被误显示为「试用」的问题，新增 `TestLTXTrialEightStageTwoRoundLifecycle` 单元测试覆盖双轮切换不回退。
  - **固定 4 组阶段徽章数量并用橙色区分测速轮次（[`TaskStageProgress.tsx`](web/src/components/TaskStageProgress.tsx)、[`jasna.ts`](web/src/constants/jasna.ts)、[`JasnaModels.swift`](ios/ColabManager/Core/Models/JasnaModels.swift)、[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)）**：卡片进度条保持 `[拉取 >] 检测 > 编码 > 修复 > 合成 [> 上传]` 徽章数量不变；第 1 轮 `test` 测速阶段采用橙色徽章与橙色进度条，进入第 2 轮（及正式模式）后按 4 阶段从头迭代并恢复默认阶段配色。

- **统一重构 Web 端提示卡片与向导面板中的“文字 + 操作按钮”布局（Web）**：
  - 调整 [`RcloneRemoteManagerModal.tsx`](web/src/components/RcloneRemoteManagerModal.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`Dashboard.tsx`](web/src/pages/Dashboard.tsx)、[`Accounts.tsx`](web/src/pages/Accounts.tsx)、[`Settings.tsx`](web/src/pages/Settings.tsx)、[`SetupWizardModal.tsx`](web/src/components/SetupWizardModal.tsx)、[`SSHConfigModal.tsx`](web/src/components/SSHConfigModal.tsx) 与 [`JasnaCreateTaskModal.tsx`](web/src/components/JasnaCreateTaskModal.tsx) 中的提示横幅、rclone 凭证/挂载状态卡片及交互式 OAuth 授权步骤区：将说明文字独立成块置顶展示，操作按钮独立成行并统一靠右对齐（`justify-end`），避免不同网盘名称或提示文案长度差异导致按钮被挤压换行并左右飘移。

- **为主流 OAuth 网盘新增网页与移动端交互式登录授权，并升级多云盘图形化编辑（Worker + 后端 + Web + iOS）**：
  - **Worker 与后端节点端交互式 OAuth 桥接（[`rclone_oauth.go`](cmd/colab-worker/rclone_oauth.go)、[`sys_linux.go`](cmd/colab-worker/sys_linux.go)、[`main.go`](cmd/colab-worker/main.go)、[`rclone_transfers.go`](internal/jasna/rclone_transfers.go)、[`handlers_jasna.go`](internal/server/handlers_jasna.go)）**：升级 `colab-worker` 至 `2.5.5`，新增 `rclone-oauth-start / daemon / complete / cancel` 子命令与 `/api/sessions/{name}/jasna/rclone/oauth/*` 接口，并通过独立 `tmux` 会话（`cw_rclone_oauth`）、`SIGHUP` 忽略与保活 `stdin` 管道避免 `rclone authorize` 在短命令退出后被回收导致回调 `connection refused`，同时兼容解析带 Base64 封装的 `{"token":...}` JSON 输出与提前退出日志诊断；直接在节点侧生成官方登录授权链接、接收浏览器回调网址并自动换取写入 OAuth Token（Google Drive 支持自定义 `client_id` / `client_secret`，OneDrive 自动查询补全 `drive_id` / `drive_type`），完成后即时验证连通性。
  - **主流网盘交互式向导与现有远端图形化编辑（[`RcloneRemoteManagerModal.tsx`](web/src/components/RcloneRemoteManagerModal.tsx)、[`RcloneRemoteManagerSheet.swift`](ios/ColabManager/Features/More/Files/RcloneRemoteManagerSheet.swift)、[`JasnaConfigSheet.swift`](ios/ColabManager/Features/Jasna/JasnaConfigSheet.swift)）**：Web 与 iOS 端「主流网盘 (OAuth)」（Google Drive、OneDrive、Dropbox、Box、pCloud、Yandex）均改为 3 步交互式浏览器登录授权，用户无需自行寻找命令或提取 JSON Token；「对象存储 (S3 / B2)」与「协议与网盘 (账号/密码)」保持原有简洁表单并新增已有远端图形化编辑（保留加密密码）、重命名及一键重连授权，同步新增 `rclone_oauth_test.go` 等回归测试。

- **优化日志通知中心与全局日志中心卡片展示与默认折叠行为（Web + iOS）**：
  - **默认收起日志详情**：Web 端 [`LogCenterDrawer.tsx`](web/src/components/LogCenterDrawer.tsx)、[`Logs.tsx`](web/src/pages/Logs.tsx) 与 iOS 端 [`LogCenterView.swift`](ios/ColabManager/Features/More/Logs/LogCenterView.swift) 统一改为默认收起所有日志详情（含未读失败日志），关闭抽屉后自动重置展开状态，并修复 iOS 端未读失败日志无法手动收起的问题。
  - **移除冗余级别文字徽章**：[`LogEntryCard.tsx`](web/src/components/LogEntryCard.tsx) 与 [`LogCenterView.swift`](ios/ColabManager/Features/More/Logs/LogCenterView.swift) 移除标签行内重复的「成功 / 失败 / 警告 / 信息」文字徽章，由左侧状态图标（补充 `title` / 无障碍标签）与未读圆点承担状态指示，让分类、账号与设备标签更清爽。
  - **优化通知抽屉筛选与长详情交互**：[`LogCenterDrawer.tsx`](web/src/components/LogCenterDrawer.tsx) 补充「信息」快捷筛选页签并按日志级别着色，有展开项时提供「收起全部」快捷按钮并精简副标题避免挤压；[`LogEntryCard.tsx`](web/src/components/LogEntryCard.tsx) 与 [`LogCenterView.swift`](ios/ColabManager/Features/More/Logs/LogCenterView.swift) 支持直接点击折叠摘要展开详情、超短单行摘要自动隐藏无意义的「详情」按钮，并展示多行详情行数提示。

## [0.9.0] - 2026-12-06

### 新增与改进

- **顶栏「余额」与「后台创建中」胶囊支持点击展开明细面板（Web）**：
  - 新增 [`TopbarStatusPopovers.tsx`](web/src/components/TopbarStatusPopovers.tsx) 并接入 [`Layout.tsx`](web/src/components/Layout.tsx) 与 [`App.tsx`](web/src/App.tsx)：点击「余额」胶囊可展开多账号余额与每小时扣款速率、计费实例数、运行显卡规格及预计可用时长明细（支持点击切换账号范围或快捷跳转管理/充值）；点击「后台创建中」胶囊可展开查看每个创建任务所属账号、设备创建标题、各自已重试/尝试次数、重试倒计时与错误信息，并支持就地触发「立即重试」或「取消」。

- **优化一键部署 Jasna 与环境预检中的 rclone 组件检查与自动安装（Worker + 后端 + Web + iOS）**：
  - **一键部署全面内置 `rclone` 组件安装（[`nvidia_jasna.go`](cmd/colab-worker/nvidia_jasna.go)）**：升级 `colab-worker` 至 `2.5.2`；无论当前节点上传通道配置为何（含本地保存等非 `rclone` 模式），一键部署 Jasna 时均自动检查并一并安装 `rclone` 与 CA 证书等所需组件；若 Jasna 已是最新版本但缺失 `rclone` 也会自动补装，方便随时启用云盘上传。
  - **环境预检新增 `rclone` 专项与 CA 证书检查（[`preflight.go`](cmd/colab-worker/preflight.go)、[`models.go`](internal/jasna/models.go)、[`PreflightPanel.tsx`](web/src/components/PreflightPanel.tsx)）**：环境预检新增 `远程上传组件 (rclone)` 检查项，汇报 `rclone` 安装状态、版本号、可执行路径及 `rclone.conf` 远端解析情况，并同步检查系统 CA 证书包（`ca-certificates`）；在部署或变更 `rclone` 配置后自动失效预检缓存。
  - **统一单机与批量配置的 `rclone` 通道门控、按需安装与错误提示（[`rclone.go`](cmd/colab-worker/rclone.go)、[`manager.go`](internal/jasna/manager.go)、[`handlers_jasna.go`](internal/server/handlers_jasna.go)、[`handlers_task_pool.go`](internal/server/handlers_task_pool.go)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaBatchDeployModal.tsx`](web/src/components/JasnaBatchDeployModal.tsx)、[`JasnaBatchDeploySheet.swift`](ios/ColabManager/Features/Jasna/JasnaBatchDeploySheet.swift)、[`JasnaConfigSheet.swift`](ios/ColabManager/Features/Jasna/JasnaConfigSheet.swift)）**：修复节点保存为 `rclone` 上传通道时未自动检查/部署 `rclone` 的问题，严格限制仅当启用 `rclone` 上传通道时才允许下发/同步 `rclone.conf`，并在单机连通测试遇到 Google Drive `invalid_grant` / token 过期时输出清晰的中文重新授权提示。

- **重构本地文件管理与 rclone 云盘管理为统一双栏互通工作台（Worker + 后端 + Web + iOS）**：
  - **Worker 双向异步传输引擎与完整云盘操作（[`cmd/colab-worker`](cmd/colab-worker/rclone_transfer.go)）**：升级 `colab-worker` 至 `2.4.0`，新增 `rclone-mkdir`、`rclone-rename`、批量 `rclone-delete` 以及独立后台传输进程管理（`rclone-transfer-submit` / `run` / `list` / `cancel` / `delete` / `logs`），支持节点本地与 rclone 云盘之间（`local_to_rclone`、`rclone_to_local`、`rclone_to_rclone`）文件与文件夹的复制/移动、同名覆盖或跳过、实时进度/速度/ETA 解析与取消/重试。
  - **后端 REST API 扩展（[`internal/jasna`](internal/jasna/rclone_transfers.go)、[`internal/server`](internal/server/handlers_jasna.go)）**：新增云盘建目录、重命名、批量删除以及异步传输任务的提交、列表查询、取消、记录清理与日志读取接口，并补充参数安全校验单元测试。
  - **Web 端双栏对照工作台（[`UnifiedFileWorkspace.tsx`](web/src/components/UnifiedFileWorkspace.tsx)、[`TransferQueuePanel.tsx`](web/src/components/TransferQueuePanel.tsx)）**：将原先割裂的「文件管理」与「rclone 云盘」整合进 [`Files.tsx`](web/src/pages/Files.tsx)「文件与云盘」统一视图（支持 `仅节点本地` / `双栏对照` / `仅 rclone 云盘` 一键切换），打通 [`FileManagerPanel.tsx`](web/src/components/FileManagerPanel.tsx) 与 [`RcloneFilesPanel.tsx`](web/src/components/RcloneFilesPanel.tsx) 的跨栏一键复制/移动、跨栏剪贴板粘贴、跨栏拖拽复制与云盘多选/新建目录/重命名/批量删除，并在底部提供实时传输队列与完成后自动刷新目标目录/配额。
  - **iOS 端本地 ↔ 云盘双向传输与目录管理（[`FileManagerView.swift`](ios/ColabManager/Features/More/Files/FileManagerView.swift)、[`RcloneFilesPanelView.swift`](ios/ColabManager/Features/More/Files/RcloneFilesPanelView.swift)、[`RcloneTransferSheet.swift`](ios/ColabManager/Features/More/Files/RcloneTransferSheet.swift)）**：打通节点文件与 rclone 云盘当前路径感知，补齐云盘多选、新建目录、重命名与批量删除，支持单选/多选双向复制或移动及实时传输进度条与队列管理抽屉。
- **全面扩展 rclone 多云盘支持（Worker + 后端 + Web + iOS）**：
  - **Worker 通用化改造（[`rclone.go`](cmd/colab-worker/rclone.go)、[`upload.go`](cmd/colab-worker/upload.go)、[`nvidia_jasna.go`](cmd/colab-worker/nvidia_jasna.go)）**：升级 `colab-worker` 至 `2.5.0`，解析各远端类型与服务商标签（`remote_details`），按云盘类型动态匹配分块参数（不再对非 GD 云盘强传 `--drive-chunk-size`）；上传校验兼容 MD5 / SHA1 / SHA256 及无标准哈希网盘（S3 分片 ETag、WebDAV、SFTP、FTP、SMB、Dropbox、MEGA、PikPak 等）的字节数校验；`rclone about` 不支持配额查询时优雅降级；连接测试兼容多云盘与存储桶路径回退探测。
  - **后端多云盘配置管理与密码混淆（[`rclone_providers.go`](internal/jasna/rclone_providers.go)、[`handlers_jasna.go`](internal/server/handlers_jasna.go)）**：内置标准 rclone AES-256-CTR `obscure` 加密，新增单远端增删、整份配置读写与远端连通测试接口（支持 Google Drive、OneDrive、Dropbox、Box、pCloud、Yandex、Cloudflare R2、阿里云 OSS、腾讯云 COS、AWS S3、MinIO、Backblaze B2、WebDAV/AList/坚果云、SFTP、FTP、SMB、MEGA、PikPak 及任意自定义 INI）；当节点仅配置其他云盘时自动以其首个远端作为默认浏览目录。
  - **Web 与 iOS 可视化多云盘管理（[`RcloneRemoteManagerModal.tsx`](web/src/components/RcloneRemoteManagerModal.tsx)、[`rcloneProviders.ts`](web/src/constants/rcloneProviders.ts)、[`RcloneRemoteManagerSheet.swift`](ios/ColabManager/Features/More/Files/RcloneRemoteManagerSheet.swift)）**：在「文件与云盘」面板与 Jasna 配置向导内新增多云盘管理弹窗，支持按分类可视化添加、OAuth 授权命令快捷切换复制、明文密码自动加密写入、单远端连接测试与移除。

### 缺陷修复

- **修复 OAuth2 独立托管账号（及并发创建时）设备已分配却沦为孤立会话并反复重试 `412` 的问题（后端 + CLI 调度器）**：
  - 排查确认当 `POST /tun/m/assign` 因慢速 GPU（如 `G4`）分配超过 `120s` 触发读超时但服务端实际已完成实例创建时，`colab-cli` 内部二次重试直接遭遇 `HTTP 412` 并跳过本地 `sessions.json` 写入，进而被后台调度器视为失败并无限循环重试。
  - 在 [`accounts.go`](internal/config/accounts.go) 默认为 `colab` 子进程注入 `COLAB_CLI_REQUEST_TIMEOUT=300`（若外部未显式设置），避免过早读超时；并在 [`runner.go`](internal/colab/runner.go) 新增 `RunOptions.EnvOverrides`，由 [`jobs.Manager`](internal/jobs/manager.go) 在启用自动重试时下发 `COLAB_CLI_ASSIGN_RETRIES=0`，统一由后台调度器接管重试周期。
  - 在 [`orphan.go`](internal/colab/orphan.go) 与 [`state.go`](internal/colab/state.go) 新增 `SnapshotAccountAssignmentEndpoints` / `ReconcileProvisionedSession`：任务发起前先记录账号服务端活跃端点基线，在每次创建失败后、下一轮重试发起前以及 CLI 正常返回但本地文件缺失时自动与服务端对账；发现本次新建且规格匹配的新增孤立实例后自动以目标/CLI 生成名写入该账号的 `sessions.json`、标记任务成功并立即终止后续重复申请，同时通过任务取消放行与基线隔离防止误纳管既有孤立设备。

- **修复文件浏览「最近历史」每次进入目录即自动记录导致刷屏的问题（Web + iOS）**：
  - 移除 [`FileManagerPanel.tsx`](web/src/components/FileManagerPanel.tsx)、[`RemoteVideoPickerModal.tsx`](web/src/components/RemoteVideoPickerModal.tsx) 与 iOS [`RemoteVideoPickerSheet.swift`](ios/ColabManager/Features/Jasna/RemoteVideoPickerSheet.swift) 在被动浏览目录、进入默认目录、面包屑或返回上级时的自动历史写入；改为仅在发生实质文件操作（编辑、下载、上传、粘贴、新建、移动、解压、跨栏传输、复制路径、终端 `cd` 或选择器确认选定）时记录当前工作目录。
  - 在 [`quickDirs.ts`](web/src/utils/quickDirs.ts)、[`QuickDirBar.tsx`](web/src/components/QuickDirBar.tsx) 与 [`RemoteVideoPickerSheet.swift`](ios/ColabManager/Features/Jasna/RemoteVideoPickerSheet.swift) 中将最近历史保留上限收紧至 6 条，自动排除根目录 `/`、`~` 及已存在于「快捷目录」/已收藏列表中的路径（收藏历史项时同步移出历史），并将长路径紧凑展示为尾部目录（`…/父目录/当前目录`），悬停保留完整路径提示。
- **修复未配置 rclone 的设备仍常驻显示 rclone 云盘控件的问题（Web + iOS）**：
  - Web [`UnifiedFileWorkspace.tsx`](web/src/components/UnifiedFileWorkspace.tsx)、[`Files.tsx`](web/src/pages/Files.tsx) 与 iOS [`FileManagerView.swift`](ios/ColabManager/Features/More/Files/FileManagerView.swift) 结合节点 `rclone_configured` 状态及静默实时配置探测判断节点是否已配置云盘：未配置节点自动默认单栏本地文件模式，隐藏布局切换桥接栏、`rclone 云盘目录` 面板、传输队列与本地文件行内云盘传输操作，仅保留轻量的「关联云盘」按需配置入口；节点配置远端后即时解锁双栏与云盘功能，清空全部远端后即时收回。
- **修复活跃写入文件（如实时日志）流式下载失败的缺陷（后端）**：
  - [`handleDownloadFile`](internal/server/handlers_files.go) 移除固定 `Content-Length` 头改为分块流式传输（参考字节数迁移至 `X-File-Size`），并在发送 `200 OK` 前预读首块以返回真实权限/IO 错误；中途中止流时通过 `http.ErrAbortHandler` 通知浏览器中断（并在 [`recoveryMiddleware`](internal/server/middleware.go) 透传该异常），避免截断文件被误判为下载成功。
  - [`OpenReadStream`](internal/sshpool/pool.go) 与 [`openLocalReadStream`](internal/transport/local_linux.go) 对非空常规文件分别通过 `head -c <size>` 与 `io.LimitReader` 锁定打开时刻快照上限，兼顾高吞吐持续写入日志与 `/proc` 等虚拟文件，并补齐 SSH 读权限检查、上下文取消联动与退出码校验，同时在 [`handlers_files_test.go`](internal/server/handlers_files_test.go) 和 [`pool_read_stream_test.go`](internal/sshpool/pool_read_stream_test.go) 新增多场景回归测试。
- **修复试用测速任务跑完或节点配置更新后被误判重排/重新派发的问题（Worker + Go 调度器）**：
  - 修复默认 Colab 账号会话键名（`default::<name>` 与 `<name>`）在 [`pollOnlineSessions`](internal/jasna/manager.go) 与 [`handleUpdateSessionJasnaConfig`](internal/server/handlers_jasna.go) 不一致导致存活节点被误判离线并触发误回队重派的问题，并在确认节点离线 [`handleNodeOffline`](internal/jasna/scheduler.go) 时清理陈旧缓存、防止陈旧快照在 [`canAdoptActiveRemoteAttempt`](internal/jasna/scheduler.go) 引发震荡。
  - 新增 [`reconcileSucceededRemoteTasksForNode`](internal/jasna/scheduler.go) / `canAdoptSucceededRemoteAttempt` 在 [`SyncNodeOverview`](internal/jasna/scheduler.go) 与调度循环前同步认领远端已 `succeeded` 的任务为已完成终态；修正 [`isRemoteTaskActive`](internal/jasna/scheduler.go) 禁止终态任务在 tmux 退出瞬间仍被视作活跃，并细分「Jasna 试用测速完成」通知文案。
  - 修复 Worker [`overview.go`](cmd/colab-worker/overview.go) 状态扫描与任务结束落盘竞态，防止刚完成的任务被误写为 `failed` 触发自动重派；修复 [`task.go`](cmd/colab-worker/task.go) 对 `~/...` 输出目录创建时的波浪线展开；同步升级 `colab-worker` 至 `2.5.1` 并重建嵌入式 `linux/amd64` 二进制与回归单元测试。
- **修复正式/试用任务日志记录与 Telegram 推送中的文案、节点归属及去重问题**：
  - 在 [`telegram.go`](internal/notify/telegram.go)、[`scheduler.go`](internal/jasna/scheduler.go) 与 [`manager.go`](internal/jasna/manager.go) 中为试用测速任务新增独立的 `trial_done` / `trial_failed` 推送事件、试用完成/失败事件日志与不生成成品文件说明（复用 `NotifyJasnaDone` / `NotifyJasnaFailed` 开关，并阻止 `trial` 任务误触发上传日志或推送），同步将上传推送标题通用化为「Jasna 成品已自动上传/归档」。
  - 修复 [`sessionAccountLabel`](internal/notify/telegram.go)、[`enrichLogEntry`](cmd/jasna-studio/main.go) 与 [`recordSessionEvent`](internal/server/handlers_logs.go) 将 `ssh::*` / `local::host` 节点误关联为默认 Colab 账号的问题，统一事件去重键 [`canonicalSessionKey`](internal/jasna/task_store.go) 并修正 [`task.go`](cmd/colab-worker/task.go) 试用模式结尾日志文案与单元测试。

## [0.8.7] - 2026-12-05

### 新增与改进

- **紧凑化 Web 账号管理卡片布局**：
  - 将 [`Accounts.tsx`](web/src/pages/Accounts.tsx) 账号卡片网格调整为自适应多列（`minmax(min(100%,375px),1fr)`），收紧卡片内边距与字号、将邮箱与认证方式合并为单行副标题（悬浮提示保留账号 ID）、移除与操作栏重复的「活跃设备」徽标、将备注内联至状态信息条，并将卡片内联操作按钮文案精简为「创建设备」（保留云朵图标、琥珀色样式及悬停完整提示）。
- **移除总览页诊断卡会员等级旁的来源文本**：
  - 在 Web [`Dashboard.tsx`](web/src/pages/Dashboard.tsx)「Colab 身份与权限诊断」卡片中移除会员等级徽标旁的 `sourceLabel`（如 `ccu-info 推断`）文本，仅保留会员等级徽标。
- **移除设备卡片与详情页的 Colab 官方网页附着按钮（Web + iOS）**：
  - 清理 Web [`Dashboard.tsx`](web/src/pages/Dashboard.tsx)、[`Devices.tsx`](web/src/pages/Devices.tsx) 中的「官方网页」及外链图标按钮，并移除 iOS [`DeviceDetailView.swift`](ios/ColabManager/Features/Devices/DeviceDetailView.swift) 中的「在浏览器中附着官方 Colab 页面」按钮与关联 Safari 状态。
- **统一全端「创建 Colab 设备」文案、云朵图标与琥珀色按钮风格（Web + iOS）**：
  - 将总览、算力节点、账号管理、空状态引导、创建设备弹窗与初始化向导中的 Colab 设备创建入口统一收敛为 **`创建 Colab 设备`** 与云朵图标（Web [`hardware.ts`](web/src/constants/hardware.ts)、[`Dashboard.tsx`](web/src/pages/Dashboard.tsx)、[`Devices.tsx`](web/src/pages/Devices.tsx)、[`Accounts.tsx`](web/src/pages/Accounts.tsx)、[`NodeRequiredEmptyState.tsx`](web/src/components/NodeRequiredEmptyState.tsx)、[`ColabDeviceCreateForm.tsx`](web/src/components/ColabDeviceCreateForm.tsx)、[`CreateDeviceModal.tsx`](web/src/components/CreateDeviceModal.tsx)、[`SetupWizardModal.tsx`](web/src/components/SetupWizardModal.tsx) 与 iOS [`SessionModels.swift`](ios/ColabManager/Core/Models/SessionModels.swift)、[`CreateDeviceSheet.swift`](ios/ColabManager/Features/Devices/CreateDeviceSheet.swift)、[`DevicesView.swift`](ios/ColabManager/Features/Devices/DevicesView.swift)、[`AccountsView.swift`](ios/ColabManager/Features/More/Accounts/AccountsView.swift)、[`NodeRequiredEmptyStateView.swift`](ios/ColabManager/Components/NodeRequiredEmptyStateView.swift)、[`SetupWizardSheet.swift`](ios/ColabManager/Features/Onboarding/SetupWizardSheet.swift)），并将账号管理页原绿色入口按钮统一为标准琥珀色主/辅按钮样式。
- **在加速器规格选择器中主动提示无 NVENC 硬件编码器的 GPU（Web + iOS）**：
  - 在 Web [`hardware.ts`](web/src/constants/hardware.ts)、[`HardwareSelector.tsx`](web/src/components/HardwareSelector.tsx) 与 iOS [`SessionModels.swift`](ios/ColabManager/Core/Models/SessionModels.swift)、[`ColabDeviceCreateFormView.swift`](ios/ColabManager/Features/Devices/ColabDeviceCreateFormView.swift) 中为无 NVENC 单元的 `A100` / `H100` 规格新增红色 **`无 NVENC`** 徽标及行内说明提示（仍保留可选，推荐用于 Jasna HEVC 编码任务时选用 `L4` / `T4` / `G4`），并补充 [`ModelDecodingTests.swift`](ios/ColabManagerTests/ModelDecodingTests.swift) 单元测试。
- **修复 Web 端编辑任务保存后误跳转详情弹窗的问题**：
  - 在 [`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx) 中区分新建与编辑保存回调：编辑任务保存后直接关闭编辑窗口并刷新队列返回当前页面，不再打开任务详情弹窗。
- **精简调度策略显示文案（Web + iOS）**：
  - 将任务队列、详情与新建表单中的调度策略名称统一精简为 **「自动分配」**（原系统自动分配）、**「自定义池」**（原自定义节点池）与 **「单节点」**（原指定节点 / 指定单节点），涉及 Web [`jasna.ts`](web/src/constants/jasna.ts)、[`JasnaCreateTaskModal.tsx`](web/src/components/JasnaCreateTaskModal.tsx) 与 iOS [`JasnaModels.swift`](ios/ColabManager/Core/Models/JasnaModels.swift)、[`JasnaTaskPoolModels.swift`](ios/ColabManager/Core/Models/JasnaTaskPoolModels.swift)。
- **精简总览余额卡与侧边栏账号切换器展示（Web + iOS）**：
  - 移除 Web [`Dashboard.tsx`](web/src/pages/Dashboard.tsx) 与 iOS [`DashboardView.swift`](ios/ColabManager/Features/Dashboard/DashboardView.swift) 总计算单元余额卡片上的单一会员等级徽标（多账号混合权益汇总余额不应绑定单个等级展示，独立账号行仍保留各自等级徽标）。
  - 移除 Web [`AccountSwitcher.tsx`](web/src/components/AccountSwitcher.tsx) 侧边栏切换器当前选中区与下拉账号项中的邮箱文本，未启用账号改为行内紧凑展示「已停用」。
- **统一 Web 端弹窗与抽屉遮罩背景视觉规范**：
  - 在 [`Modal.tsx`](web/src/components/ui/Modal.tsx) 提取共享常量 `OVERLAY_BACKDROP_CLASS`（`bg-black/65` 纯半透明暗色，无毛玻璃模糊），并同步应用到 [`TerminalModal.tsx`](web/src/components/TerminalModal.tsx)、[`LogCenterDrawer.tsx`](web/src/components/LogCenterDrawer.tsx) 与 [`Layout.tsx`](web/src/components/Layout.tsx) 移动端抽屉遮罩，统一全部弹窗与抽屉的暗色半透明背景。
- **节点环境卡片改为点击「待激活」徽标弹出激活窗并精简 iOS 冗余文案（Web + iOS）**：
  - Web 端 [`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx) 移除节点卡片内的常驻内联激活码输入框与按钮，点击「Jasna ... · 待激活」徽标时弹出独立「Jasna 在线激活」模态框。
  - iOS 端 [`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift) 移除底部独立的「在线激活」按钮与「任务运行中暂不可更新 Jasna 版本」提示文本，改为直接点击环境徽标栏中的「Jasna ... · 待激活」徽标打开激活输入弹窗；同时移除 [`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift) 算力节点状态卡片副标题中的总剩余磁盘展示。
- **优化运行中任务卡片宽度、设备名称前置与阶段徽标换行（Web + iOS）**：
  - 将 [`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx) 中「跨节点运行中」「本地待调度队列」与「历史调度记录」三栏卡片网格统一设为最小宽度 `380px`（`grid gap-2.5 [grid-template-columns:repeat(auto-fill,minmax(min(100%,380px),1fr))]`），并将 [`TaskStageProgress.tsx`](web/src/components/TaskStageProgress.tsx) `compact` 模式下的 `TaskStageStepper` 箭头微调并由横向滚动截断改为自动换行（`flex-wrap gap-y-1`），保证三栏卡片宽度完全一致且不截断阶段徽标。
  - 在 Web [`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx) 与 iOS [`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)（`RunningManagedTaskCard`）中将运行中任务的执行设备名称徽标前置到影片名称之前展示，方便跨节点并发时快速识别所属设备。
- **基于 `/tun/m/ccu-info` 精细化区分付费算力等级（Go + Web + iOS）**：
  - 后端 [`resolveTierFromProbe`](internal/colab/tier.go) 在回退至 `ccu-info` 时不再将全部付费账号统一归类为 `paid`：具备 `H100` 权限（且不在 `ineligible_gpus`）推断为 `pro_plus`（展示为 **`Pro+ / Ultra`**），不含 `H100` 权限但具备付费算力/高阶加速器或正余额时推断为 `pro`（展示为 **`Pro / 付费`**），仅正余额且无硬件列表时兜底为 `paid`（`付费算力`）；官方 API 来源维持 `Colab Pro+` / `Colab Pro`。
  - Go 设备限制校验提示（[`SubscriptionTierDisplayLabelWithSource`](internal/colab/tier.go)）、Web 端（[`AccountBadge.tsx`](web/src/components/AccountBadge.tsx)、[`hardware.ts`](web/src/constants/hardware.ts)）与 iOS 端（[`AccountBadgeView.swift`](ios/ColabManager/Components/AccountBadgeView.swift)）同步区分徽章、悬浮说明与受限文案，并更新 [`tier_test.go`](internal/colab/tier_test.go) 与 [`ModelDecodingTests.swift`](ios/ColabManagerTests/ModelDecodingTests.swift) 测试覆盖。

- **优化 Web 侧边栏账号切换器的会员/算力等级徽标展示**：
  - 在 [`AccountBadge.tsx`](web/src/components/AccountBadge.tsx) 为 `SubscriptionTierBadge` 新增 `iconOnly` 模式并在 [`AccountSwitcher.tsx`](web/src/components/AccountSwitcher.tsx) 启用，窄幅下拉菜单项中仅展示紧凑圆形等级图标（悬停可查看完整说明）而不再挤压账号名称。
- **修复 iOS 任务中心卡片点击「编辑调度策略」后点取消误入任务详情的问题**：
  - 在 [`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift) 中将待调度队列卡片 `QueuedManagedTaskCard` 与历史记录卡片 `HistoryManagedTaskCard` 右上角 `...` `Menu` 拆出父级 `.onTapGesture(perform: onOpenDetail)` 容器（改为 `.buttonStyle(.borderless)`），避免点击菜单按钮时穿透触发详情选中状态；同步在 [`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift) 弹出发布/编辑/复用/日志弹窗时互斥清理 `selectedManagedTask`。
- **全栈历史代码、死符号与冗余 API 接口清理（Go + Worker + Web + iOS + 构建脚本）**：
  - 后端路由与 Handler 收敛（[`server.go`](internal/server/server.go)、[`handlers_sessions.go`](internal/server/handlers_sessions.go)、[`handlers_jasna.go`](internal/server/handlers_jasna.go)、[`handlers_nodes.go`](internal/server/handlers_nodes.go)、[`handlers_accounts.go`](internal/server/handlers_accounts.go)）：移除重复死路由 `GET /api/sessions/{name}/jasna/preflight` 与已废弃的 `POST /api/sessions/{name}/jasna/tasks`，`handleListSessions` 统一委托给 `handleListNodes`，清理因零继承重构后闲置的 `rclone_config` / `clear_license_code` / `extractRcloneRemotes` 空壳字段与不可达分支；同步删除重复死文件 `internal/terminal/pipeconn.go`、[`executor.go`](internal/transport/executor.go) 无用占位语句及 [`service.go`](internal/colab/service.go)、[`worker_client.go`](internal/jasna/worker_client.go)、[`stream.go`](internal/jasna/stream.go)、[`downloads.go`](internal/jasna/downloads.go)、[`scheduler.go`](internal/jasna/scheduler.go)、[`registry.go`](internal/nodes/registry.go)、[`dial_ssh.go`](internal/sshpool/dial_ssh.go) 与 [`cmd/colab-worker`](cmd/colab-worker/main.go) 中零引用死函数，并重建嵌入 `worker_linux_amd64.gz`。
  - Web 端清理（[`client.ts`](web/src/api/client.ts)、[`AccountBadge.tsx`](web/src/components/AccountBadge.tsx)、[`FormControls.tsx`](web/src/components/ui/FormControls.tsx)、[`storage.ts`](web/src/utils/storage.ts)、[`router.ts`](web/src/utils/router.ts)、[`types/index.ts`](web/src/types/index.ts)）：移除 `listNodes`、`sessionURL`、`uploadFiles`、`deleteFile`、`jasnaSubmitTask`、`getManagedTask`、`jasnaNodesReadiness` 等 7 个未调用 API 封装、3 处死导出符号与已废弃类型字段，并对齐默认路由兜底至 `/dashboard`。
  - iOS 端清理（[`APIClient.swift`](ios/ColabManager/Core/Network/APIClient.swift)、[`FileManagerView.swift`](ios/ColabManager/Features/More/Files/FileManagerView.swift)、[`JasnaModels.swift`](ios/ColabManager/Core/Models/JasnaModels.swift)、[`JasnaTaskPoolModels.swift`](ios/ColabManager/Core/Models/JasnaTaskPoolModels.swift)、[`AppStore.swift`](ios/ColabManager/Core/State/AppStore.swift)、[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift)、[`project.yml`](ios/project.yml)）：单文件删除统一走 `batchDeleteFiles`，`listSessions` 仅在 404 时回退 `/api/sessions`（不再吞掉鉴权/网络错误），移除 `jasnaSubmitTask` / `JasnaSubmitTaskRequest` / `ManagedTask.asJasnaTaskStatus()` / `NodeReadinessResponse` 等死 DTO 与只写不读状态，并精简 `project.yml` 重复签名配置与无用 `LSApplicationQueriesSchemes`。
  - 工程化清理：修正 [`Makefile`](Makefile) `.PHONY` 目标名并移除 [`bump_version.py`](scripts/bump_version.py) 中未使用的 `_sync_regex`；修复 [`scheduler.go`](internal/jasna/scheduler.go) 冷启动期间 `EvaluateNodes` 触发异步预热导致的 Colab 状态判定竞态。
- **按账号会员等级与可用加速器限制可创建的 Colab 设备（Go + Web + iOS）**：
  - 后端新增 [`ValidateCreateSessionForTier`](internal/colab/tier.go) 校验并在 [`POST /api/sessions`](internal/server/handlers_sessions.go) 拦截受当前账号等级或 `eligible_gpus` / `ineligible_gpus` / `eligible_tpus` / `ineligible_tpus` 限制的 GPU、TPU 与免费版高内存规格（`High-RAM`）创建请求，返回明确原因与 `403` 状态码（当等级尚未探测完成时保持宽松放行；新增 [`tier_test.go`](internal/colab/tier_test.go) 与 [`session_tier_limit_test.go`](internal/server/session_tier_limit_test.go) 测试覆盖）。
  - Web 端（[`hardware.ts`](web/src/constants/hardware.ts)、[`HardwareSelector.tsx`](web/src/components/HardwareSelector.tsx)、[`ColabDeviceCreateForm.tsx`](web/src/components/ColabDeviceCreateForm.tsx)）与 iOS 端（[`AccountBadgeView.swift`](ios/ColabManager/Components/AccountBadgeView.swift)、[`ColabDeviceCreateFormView.swift`](ios/ColabManager/Features/Devices/ColabDeviceCreateFormView.swift)、[`CreateDeviceSheet.swift`](ios/ColabManager/Features/Devices/CreateDeviceSheet.swift)、[`SetupWizardSheet.swift`](ios/ColabManager/Features/Onboarding/SetupWizardSheet.swift)、[`ModelDecodingTests.swift`](ios/ColabManagerTests/ModelDecodingTests.swift)）同步禁用受限硬件选项与高内存开关、展示等级受限原因并在切换账号时自动回退至允许的规格。
- **修复 iOS 任务中心节点状态卡片高度不统一、运行阶段框未撑满及构建参数缺失**：
  - 在 [`DesignSystem.swift`](ios/ColabManager/Components/DesignSystem.swift) 新增基于 SwiftUI `Layout` 协议的 `EqualHeightHStack`，并在 [`JasnaTaskCenterView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterView.swift) 与 [`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift) 中将「算力节点状态」横向卡片栏统一拉伸至同行最高卡片高度并保持内容顶部对齐，解决无上传盘进度条的节点卡片悬浮居中、高度参差的问题；同时修复 [`JasnaTaskCardView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCardView.swift) 中运行中阶段详情框未设置全宽导致文字较短时卡片缩窄的问题。
  - 修复 [`DeviceDetailView.swift`](ios/ColabManager/Features/Devices/DeviceDetailView.swift) 与 [`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift) 中单盘兜底构造 `DiskMountInfo` 时缺少 `device` / `fsType` 参数导致的 iOS 编译失败（同步自前一修复提交 `6f92273`）。
- **优化 iOS 亮色模式（Light Mode）视觉对比度（保持暗色模式不变）**：
  - 在 [`DesignSystem.swift`](ios/ColabManager/Components/DesignSystem.swift) 新增仅在亮色模式生效的 `AppTheme.readableTint`，加深橙、绿、青、蓝、灰等语义前景色与分隔边框，并在亮色下为卡片增加更清晰的边框与轻微投影、为带色/中性按钮补充边框与进度条轨道对比度。
  - 升级 [`StatusBadge.swift`](ios/ColabManager/Components/StatusBadge.swift)、[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)（节点卡片指标、上传盘徽标、阶段进度条与运行中百分比）与 [`JasnaManagedTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaManagedTaskDetailSheet.swift)（补齐分组画布背景 `canvasBackground` 与导航栏 `toolbarBackground`，提升路径时间文本和告警/百分比文字在亮色底下的可读性）。
- **精简「在线算力节点」列表展示（Web + iOS）**：
  - 移除总览与算力节点页面「在线算力节点」列表卡片中的「上传盘」信息行（涉及 iOS [`DashboardView.swift`](ios/ColabManager/Features/Dashboard/DashboardView.swift)、[`DevicesView.swift`](ios/ColabManager/Features/Devices/DevicesView.swift) 与 Web [`Dashboard.tsx`](web/src/pages/Dashboard.tsx)、[`Devices.tsx`](web/src/pages/Devices.tsx)），保留 Jasna 任务中心节点概览及设备详情面板中的上传盘容量展示。
- **精简总览与账号卡片的可用硬件摘要（Web + iOS）**：
  - 移除总览与账号管理页中「可用 GPU/TPU 加速器」文本摘要（涉及 iOS [`DashboardView.swift`](ios/ColabManager/Features/Dashboard/DashboardView.swift)、[`AccountsView.swift`](ios/ColabManager/Features/More/Accounts/AccountsView.swift) 与 Web [`Dashboard.tsx`](web/src/pages/Dashboard.tsx)、[`Accounts.tsx`](web/src/pages/Accounts.tsx)），保留会员等级徽标及创建 Colab 设备页中的硬件可用性检验与展示。
- **修复新建 Colab 设备误继承旧设备 `rclone` 配置与提前显示上传盘的问题（Go + Worker）**：
  - 在 [`config.go`](internal/config/config.go) 与 [`accounts.go`](internal/config/accounts.go) 新增按 Colab 会话隔离的 `ColabSessionOverrides` 及 `ResolveColabSessionJasnaConfig` / `UpdateColabSessionJasnaOverride` / `DeleteColabSessionJasnaOverride`，[`handlers_jasna.go`](internal/server/handlers_jasna.go) 保存单台 Colab 节点配置时仅写入对应会话键而不再污染所属 `AccountProfile.JasnaOverride`，并在 [`handlers_sessions.go`](internal/server/handlers_sessions.go) 停止或批量释放设备时清理残留会话覆盖。
  - 重构 [`cmd/colab-worker/rclone.go`](cmd/colab-worker/rclone.go) 中的只读空间探测 `cmdRcloneAbout` 为临时配置文件 + 自动清理（禁止自动安装 `rclone` 与持久化写入 `rclone.conf`），并在 [`storage_targets.go`](internal/jasna/storage_targets.go)、[`manager.go`](internal/jasna/manager.go) 与 [`scheduler.go`](internal/jasna/scheduler.go) 中屏蔽未完成首次探测或正在部署中的新节点提前展示或触发后台 `rclone` 探测；同步重建嵌入 `worker_linux_amd64.gz` 二进制并补充单元测试。
- **修复孤立 Colab 设备（`[?]`）无法配置、无法使用、无法释放/删除的问题（Go + Web + iOS）**：
  - 后端新增 [`ParseOrphanSessionKey`](internal/colab/session_ref.go)、原子写入本地 `sessions.json`（[`state.go`](internal/colab/state.go)）、[`AdoptOrphanSession`](internal/colab/orphan.go) 与 [`StopOrphanSession`](internal/colab/orphan.go)（调用 Colab `/tun/m/assignments` 与 `/tun/m/unassign/{endpoint}`，支持纯 Go HTTP 与 `colab-cli` keyring 双鉴权路径），同时在 [`StopSession`](internal/colab/service.go) 中兼容孤立会话 Key，并在 [`server.go`](internal/server/server.go) 与 [`handlers_sessions.go`](internal/server/handlers_sessions.go) 新增 `POST /api/sessions/orphan/adopt` 与 `POST /api/sessions/orphan/stop`；同步补全 [`NodeCapabilities`](internal/colab/models.go) 中 `supports_*` 能力字段与 [`orphan_test.go`](internal/colab/orphan_test.go)、[`handlers_sessions_orphan_test.go`](internal/server/handlers_sessions_orphan_test.go) 单元测试。
  - Web 端（[`client.ts`](web/src/api/client.ts)、[`Devices.tsx`](web/src/pages/Devices.tsx)、[`Dashboard.tsx`](web/src/pages/Dashboard.tsx)）修复选中孤立行被自动切走的问题，在列表行、总览卡片及右侧检查面板提供「纳管启用」（支持自定义设备名，纳管后即成为完整可配置/可用节点）、「官方网页打开」与直接「释放/删除」操作。
  - iOS 端（[`SessionModels.swift`](ios/ColabManager/Core/Models/SessionModels.swift)、[`APIClient.swift`](ios/ColabManager/Core/Network/APIClient.swift)、[`DevicesView.swift`](ios/ColabManager/Features/Devices/DevicesView.swift)）为孤立会话分组提供行内「纳管启用」与「释放」按钮及左右滑动手势，并将孤立实例停止流程路由至 `/api/sessions/orphan/stop`。
- **修复 iOS「Colab 账号管理 -> 编辑配置（代理 / 颜色）」点击无响应或延迟弹出问题**：
  - 将 [`AccountsView.swift`](ios/ColabManager/Features/More/Accounts/AccountsView.swift) 中挂在同一 `List` 上的 4 个独立 `.sheet(...)` 合并为单个 `ActiveSheet` 路由枚举，并将 `Menu` 拆出卡片左侧 `.onTapGesture` 之外、补充 `.buttonStyle(.borderless)`，同时将菜单触发弹窗/确认框的展示延迟调优至 `300ms`（完整避开 UIKit `UIContextMenuInteraction` 收起动画期），解决之前菜单未收起完就赋状态导致 `.sheet` 被系统吞掉/延迟数秒才弹出的问题。
  - 改进 [`EditAccountSheet.swift`](ios/ColabManager/Features/More/Accounts/EditAccountSheet.swift)：直接在 `init(account:)` 初始化所有表单状态，并在表单顶部直接内联显示校验与保存错误信息。
- **移除 Colab 账号级的 Jasna / Drive 覆盖配置（Go + Web + iOS）**：
  - 所有 Jasna 路径与上传通道配置统一收敛到「批量配置下发（默认策略）」与「单节点配置（`ColabSessionOverrides` / 本地与 SSH 节点覆盖）」：[`accounts.go`](internal/config/accounts.go)、[`config.go`](internal/config/config.go)、[`handlers_accounts.go`](internal/server/handlers_accounts.go) 与 [`manager.go`](internal/jasna/manager.go) 在加载和保存时自动清理账号级遗留 `jasna_override`，`ResolveAccountJasnaConfig` / `ResolveColabSessionJasnaConfig` 不再合并账号级 Jasna 覆盖；Web [`EditAccountModal.tsx`](web/src/components/EditAccountModal.tsx) / [`Accounts.tsx`](web/src/pages/Accounts.tsx) 与 iOS [`EditAccountSheet.swift`](ios/ColabManager/Features/More/Accounts/EditAccountSheet.swift) / [`AccountsView.swift`](ios/ColabManager/Features/More/Accounts/AccountsView.swift) / [`MoreHubView.swift`](ios/ColabManager/Features/More/MoreHubView.swift) 同步移除账号编辑页与列表中的 Jasna Drive 覆盖配置与角标。
- **彻底落实 `rclone.conf` 与 Jasna 激活码（`license_code`）单次下发、零继承机制（Go + Worker + Web + iOS）**：
  - 配置与持久化层（[`config.go`](internal/config/config.go)、[`accounts.go`](internal/config/accounts.go)、[`nodes.go`](internal/config/nodes.go)）：彻底移除全局、账号、本机/SSH 及 Colab 会话配置中 `rclone_config` 的落盘与继承（并将遗留 `config.json` 中的 `rclone_config` / `license_code` 在启动加载时自动清理），且不再将全局或批量部署的 `upload_mode = "rclone"` 继承到新节点，新设备默认保持干净未配置状态。
  - 远端与管理端（[`cmd/colab-worker`](cmd/colab-worker/rclone.go)、[`manager.go`](internal/jasna/manager.go)、[`storage_targets.go`](internal/jasna/storage_targets.go)、[`handlers_jasna.go`](internal/server/handlers_jasna.go)、[`handlers_task_pool.go`](internal/server/handlers_task_pool.go)）：Worker 升级至 `2.3.8`，新增 `sync-rclone`、`read-rclone` 命令与 `rclone_remotes` 实时上报（已重建嵌入 `worker_linux_amd64.gz`），支持在节点配置向导实时回显、复制与修改目标节点磁盘上的 `rclone.conf`（`GET /api/sessions/{name}/jasna/rclone/config`）；Jasna 激活码仅在单设备节点环境面板中在线激活（同步清理 Web [`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx) 与 iOS [`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift) 切换设备时残留的未提交输入）。
  - Web 端（[`JasnaBatchDeployModal.tsx`](web/src/components/JasnaBatchDeployModal.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)）与 iOS 端（[`JasnaModels.swift`](ios/ColabManager/Core/Models/JasnaModels.swift)、[`JasnaBatchDeploySheet.swift`](ios/ColabManager/Features/Jasna/JasnaBatchDeploySheet.swift)、[`JasnaConfigSheet.swift`](ios/ColabManager/Features/Jasna/JasnaConfigSheet.swift)）移除“继承共享 `rclone.conf`”提示与默认勾选，以目标节点磁盘实际探测状态为准，并同步更新后端多包单元测试。

## [0.8.6] - 2026-12-05

### 新增功能

- **Colab 账户会员等级与可用加速器自动探测及全端展示（Go + Web + iOS）**：
  - 后端新增 [`tier.go`](internal/colab/tier.go) 与 [`AccountTierInfo`](internal/colab/models.go)（含 [`tier_test.go`](internal/colab/tier_test.go) 单元测试）：优先探测官方 `colaboratory.googleapis.com/v1beta/subscription` 与 `colab.pa.googleapis.com/v1/user-info` 获取精确会员等级（`free` / `pro` / `pro_plus`），当受限于公共 OAuth 客户端配额项目权限返回 `403` 时自动降级查询 `/tun/m/ccu-info` 提取可用/受限 GPU/TPU 列表并推断 `paid`（付费算力）或 `free`（免费版），经 [`service.go`](internal/colab/service.go) 与 [`handlers_accounts.go`](internal/server/handlers_accounts.go) 缓存并透传至账户列表、用量汇总与 `whoami` 诊断接口。
  - Web 端（[`AccountBadge.tsx`](web/src/components/AccountBadge.tsx)、[`Accounts.tsx`](web/src/pages/Accounts.tsx)、[`Dashboard.tsx`](web/src/pages/Dashboard.tsx)、[`AccountSwitcher.tsx`](web/src/components/AccountSwitcher.tsx)、[`ColabDeviceCreateForm.tsx`](web/src/components/ColabDeviceCreateForm.tsx)、[`HardwareSelector.tsx`](web/src/components/HardwareSelector.tsx)）与 iOS 端（[`AccountModels.swift`](ios/ColabManager/Core/Models/AccountModels.swift)、[`SystemModels.swift`](ios/ColabManager/Core/Models/SystemModels.swift)、[`AppStore.swift`](ios/ColabManager/Core/State/AppStore.swift)、[`AccountBadgeView.swift`](ios/ColabManager/Components/AccountBadgeView.swift)、[`AccountsView.swift`](ios/ColabManager/Features/More/Accounts/AccountsView.swift)、[`DashboardView.swift`](ios/ColabManager/Features/Dashboard/DashboardView.swift)、[`ColabDeviceCreateFormView.swift`](ios/ColabManager/Features/Devices/ColabDeviceCreateFormView.swift)、[`ModelDecodingTests.swift`](ios/ColabManagerTests/ModelDecodingTests.swift)）同步展示会员等级徽标、可用 GPU/TPU 列表与创建设备时的硬件可用性标识。

## [0.8.5] - 2026-12-05

### 修复与改进

- **修复多节点任务池失败通知死循环与并发重复派发（Go 调度器）**：
  - 修复 [`SyncNodeOverview`](internal/jasna/scheduler.go) 中 `remoteByPoolID` 在同节点存在多次尝试时被旧失败记录覆盖的问题，优先匹配非 `LocalOnly`、活跃且创建时间最新的远端任务，并禁止在 `StateDispatching` 尚未写回 `RemoteTaskID` 或已持有新 `RemoteTaskID` 时误匹配历史失败尝试。
  - 修复节点已在执行某任务池任务（如 `mt_*`），本地记录仍停留在 `StatePending`（等待调度）或 `StatePaused` 时未能认领同步导致「跨节点运行中 (0)」且队列卡在待调度的分裂问题：[`SyncNodeOverview`](internal/jasna/scheduler.go)、[`runDispatchCycle`](internal/jasna/scheduler.go) 与 [`BuildSnapshot`](internal/jasna/scheduler.go) 统一调用 `reconcileActiveRemoteTasksForNode` / `reconcileCachedActiveRemoteTasks` 自动将活跃远端任务认领并恢复为 `StateRunning`（解析可读节点名/提供方并续接 `Attempts` 防止误回拉陈旧失败帧，同时防止调度循环重复派发），并在 [`mergePrevTiming`](internal/jasna/task_store.go) 与 [`FindByRemote`](internal/jasna/task_pool_store.go) 补充 `PoolTaskID`、`GPUIndex` 保留与规范化 Key + `Attempts` 兜底匹配。
  - 修复失败/取消任务恢复为 `StateRunning` 时未同步更新 `RemoteTaskID` 导致 `StateFailed ↔ StateRunning` 每轮轮询来回震荡并持续触发失败告警与耗时增长的死循环；禁止已成功任务和刚手动取消任务被陈旧实时帧错误回拉，并为 `notifyManagedTerminal` 增加按尝试次序的终态通知去重及精确耗时计算。
- **取消任务日志降级与三端单条已读（Go + Web + iOS）**：
  - 将 `jasna.task_cancelled` 与 `download.cancelled` 日志级别由 `warning` 调整为 `info`，并在加载历史日志时自动归正旧记录（[`store.go`](internal/eventlog/store.go)、[`handlers_task_pool.go`](internal/server/handlers_task_pool.go)、[`handlers_jasna.go`](internal/server/handlers_jasna.go)、[`handlers_downloads.go`](internal/server/handlers_downloads.go)）。
  - 后端新增稀疏单条已读列表 `read_seqs`（支持连续已读自动并入水位线 `last_read_seq`、持久化与 SSE `logs_read`/`logs_cleared` 实时同步，[`POST /api/logs/read`](internal/server/handlers_logs.go) 新增 `single: true` 支持），Web 通知抽屉/日志中心与 iOS 日志中心均接入单条「已读」按钮与跨端状态同步。
- **全端区分「系统盘 / 工作盘 / 存储盘 / 上传盘」四类磁盘徽标并展示 GD 直连 / rclone / 本地归档容量（Go + Web + iOS）**：
  - 后端新增 [`storage_targets.go`](internal/jasna/storage_targets.go) 与 `StorageTargetCapacity` 模型（[`models.go`](internal/colab/models.go)、[`models.go`](internal/jasna/models.go)、[`pool_models.go`](internal/jasna/pool_models.go)、[`collector.go`](internal/telemetry/collector.go)），按节点有效配置自动采集并缓存 **GD 直连**（`drive_mount`，严格校验已真实挂载而非 `/content` 系统 overlay）、**rclone**（`rclone about`）与 **移动目标 / 本地归档**（`local_dir`，优先前缀匹配已挂载磁盘并后台 `df` 精确探测）三种上传目标的已用/总容量/剩余空间，经 [`manager.go`](internal/jasna/manager.go)、[`scheduler.go`](internal/jasna/scheduler.go)、[`events.go`](internal/server/events.go) 与 [`handlers_sessions.go`](internal/server/handlers_sessions.go) 实时同步至任务池、会话列表、硬件遥测与环境总览接口。
  - Web（[`storage.ts`](web/src/utils/storage.ts)、[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)、[`Dashboard.tsx`](web/src/pages/Dashboard.tsx)、[`Devices.tsx`](web/src/pages/Devices.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaBatchDeployModal.tsx`](web/src/components/JasnaBatchDeployModal.tsx)）与 iOS（[`JasnaModels.swift`](ios/ColabManager/Core/Models/JasnaModels.swift)、[`JasnaTaskPoolModels.swift`](ios/ColabManager/Core/Models/JasnaTaskPoolModels.swift)、[`SessionModels.swift`](ios/ColabManager/Core/Models/SessionModels.swift)、[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)、[`DashboardView.swift`](ios/ColabManager/Features/Dashboard/DashboardView.swift)、[`DevicesView.swift`](ios/ColabManager/Features/Devices/DevicesView.swift)、[`DeviceDetailView.swift`](ios/ColabManager/Features/Devices/DeviceDetailView.swift)、[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)、[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift)、[`JasnaBatchDeploySheet.swift`](ios/ColabManager/Features/Jasna/JasnaBatchDeploySheet.swift)）同步统一：默认输出目录 `output_dir` 所在磁盘在详情磁盘列表标注为「**存储盘**」（普通额外挂载盘不再标注），**`local_dir` / GD 直连 / `rclone`** 统一标注为「**上传盘**」并展示在算力节点概览卡片与详情面板；仅在 `upload_mode=local_dir`（归档到本地节点）时才默认使用 `~/jasna-archive` 并展示本地归档上传盘，彻底解耦 `output_dir` 与 `local_copy_dir`（不再互为回退）。
- **移除终端空状态冗余的节点选择器（Web + iOS）**：
  - 未打开任何终端标签页时隐藏顶部工具栏/导航栏重复的节点下拉选择器（Web [`Terminal.tsx`](web/src/pages/Terminal.tsx) 同时收起顶部重复「创建终端」按钮，iOS [`TerminalContainerView.swift`](ios/ColabManager/Features/Terminal/TerminalContainerView.swift) 仅在已有活跃终端时显示左上角节点菜单），避免与居中引导卡片重复。
- **统一双端 GPU 负载与显存进度条排序及文案（Web + iOS）**：
  - 将算力节点硬件遥测、多卡/单卡状态条、预检面板、终端概览与节点选择器统一调整为「负载（`负载` / `GPU 负载`）在前、显存（`显存`）在后」的排布顺序，并统一消除「核心利用率 / GPU 利用率 / 显存占用」等不一致文案（涉及 [`Devices.tsx`](web/src/pages/Devices.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`Terminal.tsx`](web/src/pages/Terminal.tsx)、[`jasna.ts`](web/src/constants/jasna.ts)、[`JasnaCreateTaskModal.tsx`](web/src/components/JasnaCreateTaskModal.tsx)、[`DeviceDetailView.swift`](ios/ColabManager/Features/Devices/DeviceDetailView.swift)、[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)、[`JasnaPreflightSheet.swift`](ios/ColabManager/Features/Jasna/JasnaPreflightSheet.swift)）。
- **统一双端任务卡片任务类型与模型等级徽标展示（Web + iOS）**：
  - Web 任务中心（[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)）、节点管理任务卡（[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)）与 iOS 任务中心/节点管理任务卡（[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)、[`JasnaTaskCardView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCardView.swift)）为排队与历史卡片统一补齐「试用测速 / 正式修复」任务类型与可读模型等级（如 `LTX Top Quality`）徽标（运行中卡片仅展示模型等级，避免与阶段条重复），并将 Web 历史卡片的「尝试次数」与时间移至徽标行下方展示。
  - 为 `runDispatchCycle` 增加并发串行锁 `dispatchMu`，并在 [`EvaluateNodes`](internal/jasna/scheduler.go) 中合并统计 `poolStore` 内尚未被远端状态快照反映的 `StateRunning` / `StateDispatching` 任务及规范化 `inFlight` 计数，彻底杜绝陈旧状态帧导致单卡节点被连续自动派发多个任务；同时对刚派发任务增加 15 秒陈旧状态宽限期避免误判掉线重排。
  - **单卡默认单任务、多独立 GPU 一卡一任务、手动推送最多 3 并发**：
    - 自动调度严格按每张独立 GPU 最多 1 个任务且单节点不超过 3 个并发（单卡节点/Colab 固定自动并发 `1`，多卡设备按 `min(3, GPUCount)` 自动分配空闲独立 GPU 索引并透传至 `GPUIndex`）。
    - 用户通过「立即派发」手动指定目标节点时允许突破单卡默认并发限制，最多同时运行 `3` 个任务（超出 3 个明确拦截报错），Web（[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)）与 iOS（[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)）同步展示「余 N 槽 / 手动并行 X/3 / 已满 3/3」。
  - **下发前 GPU 负载与剩余显存双阈值校验**：
    - 在 [`scheduler.go`](internal/jasna/scheduler.go) 与 [`manager.go`](internal/jasna/manager.go) 为自动调度选点、多卡 GPU 挑选、手动指定派发及直连 `SubmitTask` 增加派发前校验：当目标 GPU 负载 `> 80%` **且** 剩余显存 `< 8 GB` 时拒绝向该卡/设备下发任务并提示明确负载与剩余显存原因；多卡设备自动避开过载卡并仅统计与使用健康卡槽位。
- **多节点任务池失败最多自动重试 3 次后自动暂停，并明确阶段与报错原因（Go + Worker + Web + iOS）**：
  - 在 [`parser.go`](internal/jasna/parser.go)、[`manager.go`](internal/jasna/manager.go) 与 [`overview.go`](cmd/colab-worker/overview.go) 新增 `StageDisplayNameCN`、`ExtractFailureReasonFromLog`、`FormatTaskFailureReason`：自动识别失败所处阶段（如下载阶段、AI 推理阶段、VAE 编码阶段、上传成品阶段、派发阶段等）并从日志尾部提取具体根因（如 HTTP 403/404/401/429/5xx、DNS/网络超时、CUDA OOM/SIGKILL、磁盘满、NVENC/驱动异常、授权异常等），避免仅显示笼统的「后台 tmux 进程意外退出」。
  - 在 [`scheduler.go`](internal/jasna/scheduler.go) 将自动调度默认最大重试次数调整并封顶为 3 次，并精细化重试策略：
    - **下载阶段错误分级**：识别 `HTTP 404 / 401 / 403`、无效链接/视频格式、缺失 `rclone` 配置等不可重试错误，**不重试直接停止并暂停本次任务**（`StatePaused`）同时立即调度其他任务；对网络断开、连接超时、DNS 异常、`HTTP 429` 限流及 `HTTP 5xx` 等瞬态错误最多重试 3 次，失败后暂停并继续调度其他任务。
    - **Jasna 处理阶段 15 分钟激活码冷却**：当检测（`scanning`）、编码（`encoding`）、推理（`denoising`）、导出（`exporting`）等阶段异常停止时，自动校验从任务启动到停止的时长；已满 15 分钟直接允许立即重试，不足 15 分钟则设置 `retry_after` 冷却至满 15 分钟后再自动重试，期间优先调度队列中其他任务。
    - 重试任务会移至队列末尾并优先避开先前失败节点；连续重试 3 次仍报错后自动转为 `StatePaused`（「重试失败已暂停」），立即触发调度其他任务并推送一次完整阶段+原因告警；手动恢复、立即调度或重派时自动清零重试次数与冷却时间。
  - 在 Web（[`JasnaCreateTaskModal.tsx`](web/src/components/JasnaCreateTaskModal.tsx)、[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)）与 iOS（[`JasnaPublishTaskSheet.swift`](ios/ColabManager/Features/Jasna/JasnaPublishTaskSheet.swift)、[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)）同步默认最大重试 3 次，并在任务卡片高亮展示「重试失败已暂停 / 失败已暂停」标签及具体报错阶段与原因。
  - **双端 UI 与 Worker 优化（累积改动）**：
    - 统一双端任务中心徽章图标、进度文案与剩余时间徽标展示；重构 `ActionButtonChrome` 与无描边按钮样式，修复 iOS 详情页单行排布、历史 Tab 切换及终端节点选择器宽度截断问题。
    - **rclone 配置与上传链路按需自动下载部署**：新增 [`rclone.go`](cmd/colab-worker/rclone.go) 托管检索与自动安装（免 root 优先从官方静态包拉取并部署至 `<jasnaRoot>/bin/rclone`，支持代理转发，失败时兜底系统包管理器）；当节点此前仅以本地模式部署好 Jasna，后续在面板保存/测试 `rclone` 通道或执行 `rclone` 拉取/上传时若缺失会自动下载部署，不再报「缺少 rclone，请先点击一键部署」；同步更新 Worker 至 `2.3.4`（`linux/amd64` 嵌入式二进制已重新生成）并将 `TestUpload` 服务端/iOS 端超时放宽至 90/95 秒。
    - **修复保存 rclone 配置后网页/App 未即时显示「rclone 就绪」的问题**：[`TestUpload`](internal/jasna/manager.go) 在 `rclone` / `drive_mount` 校验通过后立即乐观更新缓存并推送 SSE（配合 `overviewEpoch` 代际锁屏蔽配置写入前的陈旧并发探测覆盖），Web 端 [`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx) 与 iOS 端 [`JasnaConfigSheet.swift`](ios/ColabManager/Features/Jasna/JasnaConfigSheet.swift) / [`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift) 在保存/测试成功后同步刷新环境状态，无需手动刷新即可切为「rclone 就绪」。
    - **纯 API rclone 云盘空间查询与文件管理（无需 FUSE 挂载，Web + iOS 全端同步支持）**：
      - Worker（升级至 `2.3.5`）在 [`rclone.go`](cmd/colab-worker/rclone.go) 新增 `rclone-about`、`rclone-list`、`rclone-delete` 子命令并重新生成嵌入式 `linux/amd64` 二进制；后端 [`manager.go`](internal/jasna/manager.go) 与 [`handlers_jasna.go`](internal/server/handlers_jasna.go) 提供 60 秒带代际失效缓存的 `GET /api/sessions/{name}/jasna/rclone/about`、`GET /rclone/files` 与 `DELETE /rclone/files` 接口（禁止删除远端根目录，兼容尚未创建的输出目录）。
      - 将云盘容量直接整合进节点状态栏的**硬盘空间区域**（Web [`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx) 与 iOS [`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift) 同步与本地磁盘挂载条并排展示「已用/总量 (剩余) + 进度条」，单盘节点配置了 `rclone` 时同样完整展示，并移除状态栏冗余的「云盘文件」badge 按钮）。
      - 将全部 `rclone` 云盘目录浏览、远端切换、空间刷新、面包屑导航、默认输出目录跳转、文件过滤、复制路径与确认删除功能收口至**文件管理器**内部选项卡（Web 新增 [`RcloneFilesPanel.tsx`](web/src/components/RcloneFilesPanel.tsx) 并接入 [`Files.tsx`](web/src/pages/Files.tsx)，iOS 新增 [`RcloneFilesPanelView.swift`](ios/ColabManager/Features/More/Files/RcloneFilesPanelView.swift) 并接入 [`FileManagerView.swift`](ios/ColabManager/Features/More/Files/FileManagerView.swift) 分段选择器）；点击节点硬盘区的云盘条或 Jasna 配置页「在文件管理器查看云盘」可直接跳转至对应节点的云盘视图。
    - **放开不影响运行中任务的远端 Worker 升级控制（`colab-worker v2.3.6` + Go 后端 + Web + iOS）**：
      - 调整 Worker 升级防冲突边界：仅拦截正在运行的旧版脚本任务（`jasna.sh` / `run_task.sh` / `run_batch_queue.py` / `run_download.py` / `run_deploy.sh`），允许正在运行原生 `colab-worker` 任务（推理/部署/批量下载/重试上传等）的节点直接进行原子热替换升级与调度；并将安装替换时的 `queue.lock` 抢占改为最多 5 秒有界等待序列化，避免短暂队列操作触发误拦截；同步修复本机 Linux 节点（`local`）缺失 `$SB` 与原子替换竞态窗口。
      - 更新实时流 [`stream.go`](internal/jasna/stream.go) 与调度器 [`scheduler.go`](internal/jasna/scheduler.go) 判断条件，仅在 `LegacyRunningTasks` 非空时延后自动升级与限制 staging 支持；Web 端 [`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx) 与 iOS 端 [`JasnaModels.swift`](ios/ColabManager/Core/Models/JasnaModels.swift) / [`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift) 的「升级 Worker」按钮同步放开为仅在存在运行中遗留脚本任务时禁用（保留「更新 Jasna 版本」的忙碌保护不变）。
    - **全平台算力节点视图同步展示 rclone 云盘容量（Go 后端 + Web + iOS）**：
      - 后端在 [`colab.RcloneQuota`](internal/colab/models.go)、[`SessionInfo`](internal/colab/models.go)、[`EnvStatus`](internal/jasna/models.go)、[`NodeScheduleCandidate`](internal/jasna/pool_models.go) 与 [`DeviceTelemetry`](internal/telemetry/collector.go) 统一透传 `rclone_quota` / `rclone_configured`；[`Manager`](internal/jasna/manager.go) 新增非阻塞缓存读取（`CachedRcloneQuota`）、并发去重与失败退避的后台预热（`WarmRcloneQuotaAsync`）及配置变更失效同步钩子（[`events.go`](internal/server/events.go) / [`scheduler.go`](internal/jasna/scheduler.go)）。
      - 将已配置 rclone 的云盘已用/总容量/剩余空间及进度条覆盖至全部算力节点展示模块：Web 端与 iOS 端的总览节点矩阵（[`Dashboard.tsx`](web/src/pages/Dashboard.tsx)、[`DashboardView.swift`](ios/ColabManager/Features/Dashboard/DashboardView.swift)）、算力节点列表与硬件遥测详情（[`Devices.tsx`](web/src/pages/Devices.tsx)、[`DevicesView.swift`](ios/ColabManager/Features/Devices/DevicesView.swift)、[`DeviceDetailView.swift`](ios/ColabManager/Features/Devices/DeviceDetailView.swift)）、Jasna 任务中心节点卡（[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)、[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)）与 Jasna 控制台（[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift)），并支持点击跳转至对应节点的云盘文件浏览器。

## [0.8.4] - 2026-12-04

### 新增功能与体验优化

- **App 更新日志结构化展示与发布链路升级（CI + iOS）**：
  - GitHub Actions [`ios-unsigned-ipa.yml`](.github/workflows/ios-unsigned-ipa.yml) 发布流程新增 `Generate Release Notes` 步骤（tag 发布优先提取 `CHANGELOG.md` 对应章节，分支构建自动收集上一 tag 至 `HEAD` 的提交摘要），同步规整 `### 构建信息`，不再生成仅有 `Full Changelog` 对比 URL 的空正文。
  - iOS [`AppUpdateService.swift`](ios/ColabManager/Core/Update/AppUpdateService.swift) 新增 `AppUpdateNotesParser` 与 GitHub Compare API 兜底（自动解析历史仅含 compare 链接的 Release 并拉取提交摘要）；[`AppUpdateSheet.swift`](ios/ColabManager/Features/More/Settings/AppUpdateSheet.swift) 精简更新页冗余信息，以分组圆点条目展示更新内容，并将次要操作收口到右上角 `...` 菜单。
- **iOS Jasna 任务卡片、进度条与节点管理交互全面优化**：
  - [`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)、[`JasnaTaskCardView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCardView.swift)、[`JasnaTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaTaskDetailSheet.swift) 与 [`JasnaManagedTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaManagedTaskDetailSheet.swift) 新增分段实际进度条 `StageSegmentBar`（按各阶段自身进度比例填充），并在存在多阶段条时隐藏冗余的总进度条，补充任务剩余时间展示。
  - 消除 iOS 任务卡片全黄视觉疲劳，按运行/排队/失败状态语义着重着色；将 `暂无可用节点`、`waitReason` 与节点不可调度原因升级为弹窗气泡 `InfoTooltipBadge`；移除算力节点卡片与顶部 badge 重复的底层状态文字。
  - 待调度队列卡片（[`JasnaTaskCenterView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterView.swift)）移除上下排序箭头与拉手图标，支持「原地长按弹菜单 + 拖动调序」并借助 `QueuedDragItemProvider` 加固松手/取消时的样式自动复位；单节点卡片操作按钮靠右对齐并将 `查看日志` 置于危险操作之前。
  - 修复「节点管理」页面右上角工具栏按钮过多导致系统折叠 `...` 失效的问题（[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift)），收敛为 `+` 发布与显式 `ellipsis.circle` 菜单；[`JasnaTaskCardView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCardView.swift) 精简模型名、将 `片段试用` 等徽章与进度百分比提至首行；[`JasnaManagedTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaManagedTaskDetailSheet.swift) 将执行节点徽章上移至「运行中」首行。
- **终端节点选择器与 SSH 添加表单优化（Web + iOS）**：
  - 修复 iOS 终端空态页节点选择器 [`NodePickerMenu.swift`](ios/ColabManager/Components/NodePickerMenu.swift) 宽度过窄截断节点名的问题（新增 `fullWidth` 撑满对齐）；移除 [`SSHNodeEditorSheet.swift`](ios/ColabManager/Features/Devices/SSHNodeEditorSheet.swift) 与 Web [`SSHNodeModal.tsx`](web/src/components/SSHNodeModal.tsx) 中冗余的 Jasna 目录字段（留待 Jasna 环境配置阶段管理）。
- **网页端队列拖拽与界面交互对齐（Web）**：
  - [`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx) 与 [`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx) 统一使用指针拖拽调整队列顺序，移除冗余上下箭头按钮；补齐环境状态条中 Worker、存储模式与等待计数徽章图标；提取 `formatCompactModelLabel` 精简冗长模型名称括号后缀、提取 `stripStagePrefix`（双端联动 [`JasnaModels.swift`](ios/ColabManager/Core/Models/JasnaModels.swift)）消除已识别阶段下的重复 `[阶段名]` 进度前缀及重复文件名行；统一 tmux 关闭按钮与任务中心按钮尺寸、修复暗色下拉对比度并补齐取消/删除二次确认。
- **iOS 底部导航栏角标策略重构**（[`MainTabView.swift`](ios/ColabManager/App/MainTabView.swift)、[`AppStore.swift`](ios/ColabManager/Core/State/AppStore.swift)、[`TerminalContainerView.swift`](ios/ColabManager/Features/Terminal/TerminalContainerView.swift)）：
  - `节点` 标签仅在创建 Colab 远端实例时显示创建中数量；`Jasna` 标签显示当前运行/派发中任务数；`终端` 标签在已连接状态显示连接数量；`更多` 标签移除未读日志角标，仅保留新版本 `"新"` 提示。
- **iOS 按钮体系重设计、详情操作区单行排布与历史记录 Tab 修复**（[`DesignSystem.swift`](ios/ColabManager/Components/DesignSystem.swift)、[`JasnaManagedTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaManagedTaskDetailSheet.swift)、[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)、[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift)、[`JasnaTaskCenterView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterView.swift)、[`TerminalModalSheet.swift`](ios/ColabManager/Features/Terminal/TerminalModalSheet.swift)）：
  - 移除按钮灰底渐变外描边，重做为原生 iOS 无描边纯色圆角矩形（`8pt`/`10pt`）并新增 `.mini` 尺寸档，与胶囊 `StatusBadge` 清晰区隔；托管任务详情页恢复单行 4 按钮等宽排布、补齐按钮图标，对齐环境卡未部署操作按钮高度并修复无效图标；将「历史推理与下载记录」筛选栏改为原生分段控件 `Picker(.segmented)` 解决无法点击切换问题，并同步去除任务中心历史筛选条嵌套横向滚动。
- **多节点调度与 `colab-worker` 增强**：
  - 支持 `trial` 模式多视频自动拆分为独立任务（[`scheduler.go`](internal/jasna/scheduler.go) 等）、下载目录与源文件复用索引，并修复超长 `\r` 进度日志流导致的解析线索丢失问题。

### 工程化与构建修复

- **版本号单一数据源与自动化校验**：新增根目录 `VERSION`、统一同步与检查脚本 [`bump_version.py`](scripts/bump_version.py)、`Makefile` 版本目标（`bump-patch`/`bump-minor`/`version-sync`/`version-check`）、Web Vite `__APP_VERSION__` 注入、CI 自动校验与持久化规范 [`AGENTS.md`](AGENTS.md)。
- **修复 iOS CI 编译与单测耗时**：为 `ColabDeviceCreateDraft.syncDefaultAccount` 补齐 `@MainActor` 标注，统一 `formatCompactDiskGB` 标准四舍五入，并精简 [`ColabManagerTests`](ios/ColabManagerTests) 与优化 CI 测试触发条件。

## [0.8.3] - 2026-12-04

### 新增功能与体验优化

- **模态框终端与文件管理器同屏重构（Web + iOS）**：
  - Web [`TerminalModal.tsx`](web/src/components/TerminalModal.tsx) 与 iOS [`TerminalModalSheet.swift`](ios/ColabManager/Features/Terminal/TerminalModalSheet.swift) 默认并排开启文件管理器（Web 支持右侧分屏拖拽调宽并记忆宽度，iOS 支持嵌入模式 [`FileManagerView.swift`](ios/ColabManager/Features/More/Files/FileManagerView.swift) `分屏` / `终端` / `文件` 切换与发送 `cd`/路径到终端，并适配嵌套子弹窗 `z-index` 层级）；禁用点击背景遮罩或下拉手势误触关闭，避免误关正在交互的终端。
  - Web [`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx) 与 iOS [`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift) 将 Jasna 工作室全量终端入口统一改为模态框打开，移除「更新 Jasna 版本」旁冗余终端入口，并将「+ 新建终端」迁入「设备并行后台会话 (tmux)」栏。
- **远端后台 tmux 终端会话主动关闭（Go 后端 + Web + iOS）**：
  - 后端 [`manager.go`](internal/jasna/manager.go)、[`handlers_jasna.go`](internal/server/handlers_jasna.go) 与 [`server.go`](internal/server/server.go) 新增 `DELETE /api/sessions/{name}/jasna/tmux/{tabId}`（`KillTmuxSession`），终止远端 `cw_<tabId>` 会话后即时更新 `overviewCache` 与推送 SSE。
  - 双端在「设备并行后台会话 (tmux)」中为每条会话卡片新增仅图标关闭按钮与二次确认弹窗（关联任务或下载批次时自动衔接对应任务停止确认）。
- **账号管理卡片紧凑化与不撑高错误展示（Web + iOS）**：
  - Web [`Accounts.tsx`](web/src/pages/Accounts.tsx) 将主操作按钮改为紧凑尺寸、次级管理按钮统一为仅图标按钮配即时悬停提示，并对齐同排卡片底部操作栏。
  - 双端（[`Accounts.tsx`](web/src/pages/Accounts.tsx) / [`AccountsView.swift`](ios/ColabManager/Features/More/Accounts/AccountsView.swift)）移除卡片内联超长报错区块，改为标题栏交互式错误徽章（Web 支持悬停摘要预览，双端均支持点击打开完整错误详情弹窗、一键复制与重新刷新诊断）。

### 交互约束与缺陷修复

- **Google Drive 挂载盘前置门禁与按通道渐进配置（Go 后端 + Web + iOS）**：
  - [`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)、[`JasnaConfigSheet.swift`](ios/ColabManager/Features/Jasna/JasnaConfigSheet.swift) 与账号编辑弹窗（[`EditAccountModal.tsx`](web/src/components/EditAccountModal.tsx) / [`EditAccountSheet.swift`](ios/ColabManager/Features/More/Accounts/EditAccountSheet.swift)）按所选 `upload_mode` 动态显隐通道参数：选择「仅保留在节点本地」或「归档到节点本地目录」时不显示任何 Google Drive 与 `rclone` 参数；选择 `rclone` 但未配置凭证或选择 `drive_mount` 但未完成 `/content/drive` 挂载时自动弹出对应的独立配置/直连挂载向导（也可通过引导按钮再次打开），完成凭证配置后再基于后端 [`handlers_jasna.go`](internal/server/handlers_jasna.go) 解析的 `rclone_remotes` 通过下拉选单与常用目录预设填充，完成直连挂载后再固定 `/content/drive` 根路径仅允许配置后续扩展目录（如 `/MyDrive/Jasna/output`）。
- **修复节点存储配置「保存并同步测试」后状态徽章不刷新（Web + iOS）**：
  - 修复点击「保存并同步测试」后未及时回写节点独立配置 `sessionCfgMeta` 导致卡片徽章仍显示旧存储模式（需刷新页面才更新）的问题；双端统一按当前生效 `upload_mode` 优先判定状态徽章（`本地保留` / `本地目录归档` / `rclone` / `Drive 挂载`）。

## [0.8.2] - 2026-12-04

### 新增功能与体验统一

- **Web 与 iOS 跨端配置控件及入口全面统一**：
  - **Web 共享 UI 原语与全站确认弹窗统一**：新增 [`Modal.tsx`](web/src/components/ui/Modal.tsx)、[`ConfirmDialog.tsx`](web/src/components/ui/ConfirmDialog.tsx)（`ConfirmProvider` + `useConfirm()`）、[`FormControls.tsx`](web/src/components/ui/FormControls.tsx) 与 [`urlList.ts`](web/src/utils/urlList.ts)，全站移除原生 `window.confirm()` 调用并修正 Toast 叠层与浅色模式对比度。
  - **核心创建表单、节点配置与账号控件双向对齐**：双端抽离并统一 Colab 创建表单（默认硬件 `T4`、重试间隔 `15s` 与快捷预设 `[10, 15, 30, 60]`、最大重试 `0`、单形态硬件禁用 `High-RAM` 并说明）、本机 Linux GPU 表单（[`LocalNodeForm.tsx`](web/src/components/LocalNodeForm.tsx) / [`LocalNodeEditorSheet.swift`](ios/ColabManager/Features/Devices/LocalNodeEditorSheet.swift)，并在系统设置与设备页固定保留入口）、代理内联测速（[`ProxyConfigFields.tsx`](web/src/components/ProxyConfigFields.tsx) / [`ProxyConfigSection.swift`](ios/ColabManager/Components/ProxyConfigSection.swift)）、青色 `SSH` 节点来源徽章及账号色标选择器；iOS [`SettingsView.swift`](ios/ColabManager/Features/More/Settings/SettingsView.swift) 与 [`SettingsModels.swift`](ios/ColabManager/Core/Models/SettingsModels.swift) 补齐全部 11 项 Telegram 通知开关、3 套快捷预设及 `runtime_alert_interval_hours`。
  - **工作区共享选择器、Drive 挂载与日志中心收敛**：Web 新增 [`NodeSelect.tsx`](web/src/components/NodeSelect.tsx)、[`DriveMountWidget.tsx`](web/src/components/DriveMountWidget.tsx)、[`QuickDirBar.tsx`](web/src/components/QuickDirBar.tsx) 与 [`LogEntryCard.tsx`](web/src/components/LogEntryCard.tsx)，iOS 新增 [`NodePickerMenu.swift`](ios/ColabManager/Components/NodePickerMenu.swift) 与 [`DriveMountSection.swift`](ios/ColabManager/Components/DriveMountSection.swift)，统一设备选择器、Google Drive 一键挂载、设置页直达 CLI 日志子标签及 iOS 日志 `.txt`/`.json` 导出分享。
  - **Jasna 任务发布与托管详情对齐**：iOS [`JasnaPublishTaskSheet.swift`](ios/ColabManager/Features/Jasna/JasnaPublishTaskSheet.swift) 修正超分选项为后端实际支持值（`none` / `span` / `realplksr` / `rtx-super-res`）并对齐 `cq` / `ltxOverlap` / `upscaleHeight` / `vae` 参数，合并原独立创建表单的任务预设管理、模型说明、`trial` 限制、`uploadSuffix` 快捷标签校验及 50 条 URL/批处理上限控制，同时删除冗余的 `JasnaCreateTaskSheet.swift`；双端托管任务详情补齐「远程终端」入口，iOS 补齐「确认 (Y) / 拒绝 (N)」与「重试上传」。
- **多磁盘遥测与节点就绪概览精简**：
  - `colab-worker` 与后端遥测新增多磁盘挂载采集、去重与宿主机 `libcuda` / `nvidia-smi` CUDA 检测；同步精简 Web（[`JasnaTaskCenterPanel.tsx`](web/src/components/JasnaTaskCenterPanel.tsx)）与 iOS（[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)）的「算力节点就绪概览」卡片，移除冗杂的逐盘路径/分盘容量标签与输出目录路径行，仅保留顶部简洁磁盘剩余概述。

### 性能优化与修复

- **修复 Jasna 多节点任务中心设备与状态刷新延迟**：
  - Go 后端 [`registry.go`](internal/nodes/registry.go)、[`scheduler.go`](internal/jasna/scheduler.go)、[`manager.go`](internal/jasna/manager.go)、[`events.go`](internal/server/events.go) 与 [`handlers_task_pool.go`](internal/server/handlers_task_pool.go) 将 `EvaluateNodes` 改为非阻塞读取缓存节点并异步预热（`EnsureWarmAsync()`），启动预热延迟缩短至 `200ms` 并在完成后立即广播；修复未部署节点首次探测完成时不推送 `task_pool` SSE 的漏推问题；节点列表变更联动广播 `task_pool` 快照，并支持 `GET /api/jasna/tasks?refresh=1`。
  - Web（[`App.tsx`](web/src/App.tsx)、[`JasnaStudio.tsx`](web/src/pages/JasnaStudio.tsx)）与 iOS（[`AppStore.swift`](ios/ColabManager/Core/State/AppStore.swift)、[`JasnaStudioView.swift`](ios/ColabManager/Features/Jasna/JasnaStudioView.swift)）将全量刷新改为渐进式就绪更新（不被 `usage` 等慢接口阻塞），并在切入任务中心、返回前台及存在探测中节点时主动触发刷新与短周期兜底轮询。
- **修复批量部署默认配置保存缺陷与 Colab 认证/日志细节**：
  - 修复 Web [`JasnaBatchDeployModal.tsx`](web/src/components/JasnaBatchDeployModal.tsx) 与 iOS [`JasnaBatchDeploySheet.swift`](ios/ColabManager/Features/Jasna/JasnaBatchDeploySheet.swift) 在仅保存批量部署默认配置时误清空许可证（`clear_license_code`）与 GPU 索引（`gpu_index`）的问题。
  - 修复 Colab ADC 凭证写入 `scopes` 导致刷新失败的问题，移除事件日志重复写入，并细化 Colab `runtime-proxy` SSH 通道 `401`/`403`/`404` 错误提示。

## [0.8.1] - 2026-12-04

### 新增功能与体验优化

- **iOS 端 Jasna 控制台「任务中心」模块重设计**（[`JasnaTaskCenterComponents.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterComponents.swift)、[`JasnaTaskCenterView.swift`](ios/ColabManager/Features/Jasna/JasnaTaskCenterView.swift)、[`JasnaManagedTaskDetailSheet.swift`](ios/ColabManager/Features/Jasna/JasnaManagedTaskDetailSheet.swift)）：
  - **顶部 4 等宽 KPI 仪表盘与节点条**：移除重复入口按钮，以等宽数字展示运行中、待调度、空闲槽位与已完成/失败统计，存在在线未部署节点时展示一键批量部署提醒条；算力节点就绪条支持按状态排序与一键折叠/展开。
  - **活跃队列 / 历史记录双分页工作区**：运行中卡片补齐多阶段胶囊进度条（`TaskCenterStageStrip`）、子阶段进度与耗时；待调度卡片将高频操作收敛至底部 3 项，支持「立即派发」下拉直接指定就绪节点，低频操作收纳进 `...` 与长按菜单；历史记录新增状态胶囊筛选、执行节点筛选与关键词搜索；所有停止、取消与删除操作均接入原生 `.confirmationDialog` 二次确认。
- **节点配置与批量部署路径表单升级（Go 后端 + Web + iOS）**：
  - **永久标签路径输入框**：iOS 端新增共享 `JasnaLabeledField` 组件，彻底解决「节点凭证与 Jasna 配置」及「批量部署」中路径字段填值后占位符消失、无法区分字段归属的问题，常驻中文标题、等宽配置键胶囊（如 `work_dir`、`jasna_root`、`download_dir`、`output_dir`）、生效默认值提示与一键重置按钮。
  - **批量部署补齐「节点工作目录 (`work_dir`)」与「默认下载 / 输入目录 (`download_dir`)」**：Go 后端（`config.go`、`nodes.go`、`handlers_task_pool.go`）、Web 端（`JasnaBatchDeployModal.tsx`）与 iOS 端（`JasnaBatchDeploySheet.swift`）全栈支持配置并下发两项目录，修复后端 `normalizeConfig` 原先误重置 `~/` 家目录路径的问题并自动异步预创建目录。
- **全端补齐 Jasna GPU 负载与显存使用率进度条（Web + iOS）**：
  - 为 iOS 多 GPU 设备状态卡片（[`JasnaEnvCardView.swift`](ios/ColabManager/Features/Jasna/JasnaEnvCardView.swift)）、环境预检弹窗（[`JasnaPreflightSheet.swift`](ios/ColabManager/Features/Jasna/JasnaPreflightSheet.swift)）以及 Web / iOS 任务中心算力节点卡片统一补齐 `GPU 负载` 与 `显存` 使用率进度条。

### 修复与改进

- **清理 iOS 节点管理冗余按钮**：移除「运行环境与 GPU」标题栏及未部署提示卡中重复的「环境预检」与「一键部署 Jasna LTX」按钮，收敛为环境卡片底部单一控制区（并将简写 `"预检"` 统一为 `"环境预检"`）。
- **修复 iOS 批量部署快捷勾选行误触**：将 SwiftUI `Form` 内无样式 4 按钮行改为横向可滚动 `ActionPillButton` 胶囊条（`仅选未部署` / `全选在线` / `全选` / `清空`），并按待部署节点优先排序、展示 GPU 摘要与剩余磁盘预警。

## [0.8.0] - 2026-12-03

### 新增功能

- **跨节点任务池调度中心（`colab-worker` + 后端 + Web + iOS）**：
  - 支持跨算力节点统一创建、队列调度与实时追踪 Jasna LTX 视频修复任务；支持在发布任务时将候选算力节点按「就绪 > 已安装 > 未部署」自动排序、禁用未部署 Jasna 的节点并清晰提示不可选原因。
  - 新增 `StageDir` 清单字段与 `resolveTaskStageDir`，允许将任务输入暂存目录分配至独立磁盘空间（未配置时回退至 `work_dir` 同级 `inputs` 目录）。
- **Web 端设备并行后台会话交互式终端弹窗**：
  - 新增 [`TerminalModal`](web/src/components/TerminalModal.tsx) 组件并接入 [`JasnaStudio`](web/src/pages/JasnaStudio.tsx)，在后台会话卡片点击「终端」直接打开模态终端交互而不再跳转至独立实时终端页面。
  - 内置连接状态徽标、快捷键发送（`Ctrl+C`、`y`、清屏、重连）、窗口最大化与切换「实时终端页」入口；关闭弹窗仅断开当前终端视图，远端 `tmux` 后台任务会话持续运行。

### 性能优化

- **解除 SSH 直连与本机节点沿用 Colab 受限监听策略（`colab-worker v2.3.0` + 后端全链路）**：
  - **SSH 连接池泳道隔离与横向扩容**：保留 Google Colab 节点单一 `1/1` 多路复用隧道与 `90s` 闲置回收保护；`ssh::` 直连节点改为 `control` 与 `data`（交互终端、文件读写流）双泳道隔离（`10m` 闲置回收），并发通道达到上限（`6`）或 `NewSession` 受拒时自动扩容溢出连接。同时后端接口与 iOS 详情页统一仅限 Colab 节点展示连接池状态。
  - **本机 Linux 节点二进制直执行**：新增 `OpenBinaryStream` 与 `ExecBinary`，直接派生本机 `colab-worker` 进程，跳过 `bash -lc` 登录 shell 加载开销。
  - **常驻持久化 `watch` 流与快速探测**：为已启用的 `local::` / `ssh::` 节点常驻后台 `watch` 长连接（活跃 `1000ms`、空闲 `2000ms`、离线重连退避封顶 `30s`），无订阅者不断流，收到 `overview` 帧时自动续期下载缓存并同步至 `nodes.Registry.MergeLiveProbe`；健康流期间跳过短连接轮询与 45 秒内 SSH 重复探测，并将 SSH 节点并发探测上限提升至 `min(n, 16)`；新增或更新启用节点后立即触发持久流。
  - **遥测零开销合成与 Worker 帧采集减负**：`telemetry.Collector` 优先复用健康 `watch` 实况快照与 10 分钟静态环境缓存直接合成 `DeviceTelemetry` 与 `CachedBusyGPU`，消除每 20 秒执行 `python3 + import torch` 的进程风暴；`colab-worker v2.3.0` 单帧内以单次 `tmux list-sessions` 替代 N+1 `tmux has-session` 派生，跳过 `cw_jasna_` / `cw_dl_` 冗余 `capture-pane`，并对 OS/Arch/用户名/工具存在性加入 60 秒静态缓存。

### 修复与改进

- **iOS 客户端稳定性与终端体验修复**：
  - 修复 `FlowLayout` 在超大建议宽度下返回极大值导致启动连接服务器首页及存在新版本时点击「检查应用更新」崩溃闪退的问题。
  - 修复亮色模式下终端页面底部导航栏变黑显示异常，并取消进入终端页及切换设备时自动连接终端的行为（改为手动点击「连接并打开终端」触发）。
  - 合并 iOS 算力集群总览为单组自适应筛选栏并修复点击响应；修复 `managedTaskLogsStreamRequest` 参数调用与 Swift 编译问题，更新 `SSEParserTests` 并优化 GitHub Actions 模拟器串行构建测试（`macos-15`）。
- **节点目录与会话缓存健壮性**：
  - 修复 `MkdirAll` 创建目录失败被静默忽略的问题，改为立即透传带路径的错误；为 Colab 会话缓存引入代数与陈旧兜底标记避免刷新期间列表闪空，并优化新任务完成后的孤儿会话补偿刷新时机。

## [0.7.1] - 2026-12-03

### 新增功能与优化修复

- **日志中心跨端已读状态实时同步与未读计数修正（Go 后端 + Web + iOS）**：
  - 后端 `internal/eventlog` 将全局已读游标 `last_read_seq` 持久化到 `event-logs.json`，随 `GET /api/logs` 及全局 SSE `logs_snapshot` / `logs_cleared` 返回；新增 `POST /api/logs/read` 接口并在推进游标时通过 SSE 广播 `logs_read` 事件；清空全部日志时自动推进已读游标。
  - Web 与 iOS 全面接入服务端已读游标与 `logs_read` 实时同步：网页端或 App 任意一端标为已读后，其余在线客户端立即同步清零未读角标；iOS 从后台切回前台（`scenePhase == .active`）时自动刷新最近日志并在断流时重连 SSE；修正序号存在间隔或清空后未读数虚高的问题。
- **iOS 显示细节与构建稳定性修复**：
  - 修复 iOS 设备列表/徽章长文本溢出与 SSH 端口号千分位逗号显示问题，移除「私有 SSH」冗余来源徽章，并修复 `SettingsView.swift` 非可选 `publicKey` 链式访问导致的 GitHub Actions 编译失败。
- **项目更名与源码路径整理**：
  - 完成 Go 模块路径（`jasna-studio`）、入口目录（`cmd/jasna-studio`）、可执行产物（`jasna-studio` / `jasna-studio.exe`）与未签名 IPA（`JasnaStudio-v<version>-unsigned.ipa`）的统一更名。

## [0.7.0] - 2026-12-02

### 新增功能

- **多算力节点统一架构（本机 Linux GPU + 私有 SSH 服务器 + 可选 Google Colab 扩展）**：
  - 将执行、文件、终端与 Jasna 调度统一抽象为 `internal/transport` 与 `internal/nodes` 多节点注册中心，支持接入 **本机 Linux GPU (`local::host`)**、**私有 Ubuntu/Debian SSH GPU 服务器 (`ssh::<id>`)** 与 **Google Colab 云端实例**，并在 `/api/health` 新增 `colab_ready_account_count` 就绪账号统计。
  - 新增 **主机环境预检 (`Preflight`)**（检查 OS/发行版、Kernel、NVIDIA 驱动、CUDA/NVENC 编码能力、sudo 权限与依赖完整性）、**多卡默认 GPU 索引选择 (`gpu_index`)**、**SSH 托管 Ed25519 公钥一键推送 (`installSSHNodeKey`)** 与 **TOFU 主机指纹固定**。
  - **SSH 主机 `sudo -i` 提权至 root（非 root 用户全链路支持）**：支持在私有 SSH 节点（Web + iOS 表单与向导）开启「使用 `sudo -i` 提权到 root 权限」并可选配置独立 sudo 密码（支持免密 `NOPASSWD`、专属 sudo 密码 via `SUDO_ASKPASS` 或自动回退 SSH 登录密码），全链路覆盖远端命令、流式文件读写、目录自动创建、主机探测与 Web/iOS 交互式终端。
  - **算力节点配置目录自动创建**：保存/启用 SSH 或本机节点时后台异步预创建 `work_dir` / `jasna_root` / `download_dir` / `output_dir`；在文件浏览、写入/上传、交互终端启动（`mkdir -p "$WORKDIR"`）及磁盘遥测探针访问缺失的配置目录时按需自动创建，杜绝「路径不存在」报错。
- **跨端算力节点创建向导与引导体系（Go 后端 + Web + iOS）**：
  - Web（`SetupWizardModal`）与 iOS（`SetupWizardSheet`）上线分路径创建向导：明确区分 **本机 Linux GPU / 私有 SSH**（启用或保存测试后直接成为算力节点）与 **Google Colab**（两步流：先开启扩展并登录 Google 账号，再创建实例成为节点）。
  - 重构默认落地与空态门禁：已有节点时默认进入 **系统总览**；0 节点且无创建任务时落到 **算力节点** 并支持可记忆关闭的首次引导弹窗；「Jasna 工作室 / 文件管理 / 实时终端」在 0 节点时保留可点击、展示柔和 **「待接入」** 角标并在页内呈现统一引导空态（`NodeRequiredEmptyState` / `NodeRequiredEmptyStateView`）；Jasna 控制台在节点未部署 Jasna LTX 环境时禁用「新建任务」并前置引导「环境预检」与「一键部署」。

### 优化与修复

- **修复 Web 端高 GPU 占用问题（模态框与常驻合成）**：
  - 移除全站模态框、抽屉、粘性顶底栏与 Toast 的 `backdrop-blur-*` 实时高斯模糊合成，清除侧栏/状态点与进度条的常驻 `animate-pulse` 重绘，并在切换标签或浏览器页面隐藏（`visibilitychange`）时自动暂停 `xterm` 光标闪烁。
- **统一 SSH 节点表单、色标与全局向导入口**：
  - Web 抽离共享 `SSHNodeForm`、iOS 抽离共享 `SSHNodeFormView`，让「创建向导 -> 配置并接入节点」与「直接添加/编辑 SSH 服务器」共用完全一致的表单控件、目录/代理高级设置与标签颜色选择器（`AccountColorPicker` / `AccountColorPalette`）。
  - 移除侧边菜单与切换器内重复的向导入口，统一保留全局顶栏「创建向导」；本机算力节点在未手动添加前默认关闭且在各端界面隐藏，与私有 SSH 保持一致。
- **重构「系统设置」为三大独立分组（Web + iOS）**：
  - 将原先堆叠在同一长页面的设置拆分为 **「程序配置」**（自动轮询、全局子进程代理与 Telegram 通知，iOS 含客户端偏好与巨魔更新）、**「SSH 配置」**（托管 Ed25519 密钥、公钥复制与已启用本机 GPU 节点配置）与 **「Colab 配置」**（扩展开关、CLI/认证配置、余额/24h 运行告警及 `colab.log` 日志查看）；服务器节点的增删改与向导接入统一保留在顶栏「创建向导」与「算力节点」页，不再混入系统设置。
- **重构「系统总览」与「算力节点 / Jasna 控制台」细节体验**：
  - 「系统总览」提升「活跃算力节点矩阵」至全宽主区域（桌面 3 列网格），彻底解决长 GPU 型号名称挤压节点标题与 `私有 SSH` 徽章纵向折行问题；将 Colab 多账号配额与权限诊断收拢到次级双栏区。
  - 「算力节点」页在选中非孤立节点时自动拉取设备硬件遥测，筛选栏首项更名为 **「全部分组」** 并补齐 **「私有 SSH」** 与 **「本机 GPU」** 分组标签；「Jasna 控制台」「文件管理」「实时终端」「软件包」「工作台」等页面的服务器选择器统一精简为纯节点名称展示（重名时追加账号/来源区分）。
  - **构建与打包产物及文案更名**：主程序构建产物统一更名为 `jasna-studio` / `jasna-studio.exe`（`--version` 同步输出 `jasna-studio`），GitHub Actions 导出的未签名 iOS 安装包更名为 `JasnaStudio-v<version>-unsigned.ipa`（保持原 Bundle ID 以兼容覆盖升级）；同步将 Web、iOS、Telegram 测试通知、日志导出文件名及远程 Worker 日志前缀 `[colab-web]` 统一调整为 `Jasna Studio` / `[jasna-studio]`。
- **iOS 与 Jasna 稳定性修复**：
  - 优化 iOS 下拉刷新可靠性（`reliableRefreshable`）并抑制未变化的状态重复发布，减少列表滚动与切换抖动；修复 Jasna 在线激活始终正确传递 `--license-code` 参数并完善超时提示。

## [0.6.3] - 2026-12-02

### 新增功能

- **iOS 总览多账号「账号与凭据」聚合诊断与日志中心应用更新提示**：
  - 接入 `/api/whoami?all=1`（`APIClient.whoamiAll`、`AppStore.whoamiAccounts` 与 `filteredWhoamiAccounts`），总览页「账号与凭据」完整展示全部已启用账号的身份与凭据状态，支持随顶部账号筛选联动与手动「重新检测」（兼容旧后端单账号回退）。
  - 日志中心顶部新增 App 新版本更新卡片（点击直接打开 `AppUpdateSheet` 进行巨魔安装）；当无未读日志但存在未忽略更新时，顶部铃铛 `LogBellButton` 同步展示蓝色「新」角标提示。
- **iOS 远程文件管理显式设备选择栏**：
  - 在 `FileManagerView` 路径面包屑上方新增 `deviceSelectorBar`，复用紧凑双行设备胶囊切换目标设备并将「传相册」固定在顶栏右侧，同时响应会话与账号筛选变化自动同步设备。

### 优化与修复

- **修复设备运行任务时「设备与运行时管理」仍显示 `IDLE` 的问题**：
  - **后端多源活跃状态实时聚合**：统一聚合 Jasna 运行/排队任务与部署、批量视频下载、`cw_*` tmux 非空闲前台命令、工作台代码执行/依赖安装（`JobExec` / `JobInstall`）、交互式 Google Drive 挂载以及 90s 内 `GPU >= 15%` 负载兜底，并在原始 CLI 会话缓存外层实时叠加，任务开始立即显示 `BUSY (任务摘要)`、任务结束即刻回落 `IDLE`，同时绕过 `colab status` 轮询延迟与 `sessions.json` 并发覆写竞态。
  - **状态切换即时推送与活跃高频巡检**：在 `jobs`、`jasna`、`telemetry`、`drivemount` 状态切换时零 CLI 开销即时触发全局 SSE `sessions` 推送；存在活跃任务或终端/GPU 负载时将远端巡检间隔缩短至 6 秒；`JobExec` / `JobInstall` 结束时同步失效并刷新会话缓存。
  - **加固「一键释放闲置设备 (`StopIdleSessions`)」防误杀保护**：复用多源忙碌判定，并在停机前对缓存超过 8 秒的候选 `IDLE` 设备并发发起 6 秒超时实时 `overview` / `downloads` 二次复核，防止误停正在运行任务的 VM；补充全链路单元测试。
- **修复网页端 Web SSH 交互终端保留已删除设备且无法关闭的问题**：
  - 会话列表加载完成后自动清理指向已删除/已回收设备的僵尸终端子标签，并平滑切换至其他活跃设备或重置为空白待选状态、同步清理路由。
  - 解除单个终端标签无法关闭的限制，关闭离线/失效设备标签无需二次确认，并在离线提示卡片内新增「关闭该终端」快捷按钮；同时修复新建终端沿用失效会话名与离线状态下仍可点击「本地 SSH / VS Code」按钮的问题。
- **合并 Jasna 版本与激活状态为单一徽标（Web + iOS）**：
  - 将 Jasna 版本号与「已激活 / 待激活」两个独立徽标融合为统一三态徽标（`Jasna 未部署` / `Jasna <版本> · 待激活` / `Jasna <版本> · 已激活`），对齐双端配色与图标，并补充 iOS 端 Worker 徽标状态图标。
- **优化 iOS 与 Web 端顶栏、日志中心及空态交互细节**：
  - 移除 iOS 总览顶栏与 Web 全局顶栏中的「新建设备」按钮，精简全局入口。
  - `ToolbarPillLabel` 支持紧凑双行排版（主行设备名、副行账号色展示账号名），保留设备来源辨识度并避免挤压中间导航标题；统一 Jasna、终端与文件管理器的设备选择器空态文案为「设备」。
  - 精简 iOS 日志中心：移除「导出纯文本 / 导出 JSON」入口，将「全部分类」与「仅看当前账号」移入右上角 `...` 菜单，内联筛选栏收紧为紧凑级别胶囊组与「仅看未读」；修复设备页无设备时账号筛选栏居中错位并补充下拉刷新，居中精简 Jasna 无推理任务空态卡片。

## [0.6.2] - 2026-12-02

### 新增功能

- **远端 Worker 自动升级开关与最低版本强制升级策略（Go 后端 + Web + iOS）**：
  - 在 Jasna 配置中新增 `auto_upgrade_worker`（自动升级远端 `colab-worker`，默认开启）：关闭后，满足最低兼容版本要求（`>= 1.3.0`）的远端 Worker 将不再自动覆盖，而是展示「Worker 待升级」并由用户随时点击「升级 Worker」手动完成更新。
  - 保留强制升级兜底：当远端缺失 Worker、远端版本低于最低必需版本（`1.3.0`）或某功能调用返回 `unknown subcommand` 时，即便已关闭自动升级仍会自动强制升级（且在检测到运行中 Jasna 任务时继续严格延后至空闲后执行，绝不中断当前任务）。

### 优化与修复

- **修复获取 Jasna 状态 `context deadline exceeded` 超时问题（`colab-worker v1.3.3`）**：
  - **并发化 Worker 环境探针**：将远端 `jasna --version`（10s）与 `jasna --activation-status`（12s）改为并发执行并保留 `current` 软链版本回退，最坏耗时由 35s 降至 12s 以内。
  - **SSH 连接池超时检测与僵尸连接驱逐**：为 `watchEntry` 的 `keepalive@openssh.com` 增加 10s 超时监听，为 `Pool.Exec` 的 `NewSession()` 与 `sess.Run()` 补充超时中断与 3s `keepalive` 探活，一旦无响应立即主动驱逐半开隧道。
  - **保留 SSH Worker 超时约束与错误链**：`execWorker` 的 SSH 分支应用 `timeoutSec` 上下文超时控制，并在标准输出/错误为空时原样透传或 `%w` 包装错误以保留 `context.DeadlineExceeded` 错误链。
  - **Overview 探测扩容、单飞重试与缓存降级**：将后台刷新与前台/Worker 探测超时分别扩展至 55s 与 45s；支持合并等待 `overviewInflight` 超时后自动重发一次前台探测及非强制刷新时降级返回缓存数据，并统一输出可读的中文超时提示；补充 `TestGetOverviewTimeoutFallsBackToCacheAndTranslatesError` 单元测试。
- **加固 `colab-worker` 自动升级防冲突保护**：扩展 SSH 与 `colab exec` 双通道忙碌检测，覆盖 `env` 包装命令、`colab-worker post-export-hook`/`queue-dispatch`、`run_deploy.sh`、`jasna` 全量任务参数以及 `queue.lock`/`install.lock`/`slot_*.lock` 内核 `flock` 文件锁检查；在升级覆盖替换（`mv -f` / `os.replace`）前加锁并二次复核消除 TOCTOU 竞态，防止运行中的 Jasna 任务因自动升级 Worker 受影响；补充防 TOCTOU 与全量探针单元测试。

## [0.6.1] - 2026-12-02

### 新增功能

- **iOS 应用内检查更新与更新提示**：接入 GitHub Releases 检查与版本比对，在设置页与启动阶段自动提示新版未签名 IPA 下载更新。
- **Jasna 版本更新前语义版本比对去重（`colab-worker v1.3.2` + `jasna.sh` + Web/iOS）**：触发 Jasna 更新或指定版本安装前，先实时检测本地已安装版本再查询 GitHub Releases 版本；若已一致（或未指定固定版本且本地不低于最新正式版），直接返回 `__DEPLOY_UP_TO_DATE__` 跳过 `apt-get`、80 GiB 空间检查与重复分卷下载解压，Web / iOS 端直接 Toast 提示无需重复更新。
- **展示 Worker 版本并统一状态徽标顺序**：在 Jasna 控制台与 iOS 设备卡片展示当前 `colab-worker` 版本并统一状态徽标排列。

### 优化与修复

- **修复更新 Jasna 后控制台版本与激活状态短暂丢失问题**：更新/跳过更新时改为预热并保留 `env_probe_cache.json` 新指纹缓存（不再暴力删除）；`colab-worker watch` 改为单飞异步环境探针并在 `current` 软链切换期间按软链目录与 `config-online` 指纹平滑回填版本号与激活态，消除 15–35 秒同步探针卡顿与状态闪烁。
- **避免将 `jasna` 只读探针误判为运行中任务（`colab-worker v1.3.1`）**：采集 `/proc` 进程树快照排除自身祖先进程与 `--version`/`--activation-status`/`status` 等只读探针及其子进程，为 `jasna` 进程挂载进程组终止清理。
- **收紧新建 Jasna 视频任务交互与校验**：移除 Web 端「新建 Jasna 视频任务」弹窗中冗余的内联在线激活入口（统一使用主界面在线激活）；未激活状态下全链路（Web / iOS / 后端 / Worker）禁止创建「正式修复 (`run`)」任务、仅允许创建「试用测速 (`trial`)」；限制「试用测速 (`trial`)」仅支持单个视频，禁用多视频队列与目录批处理。
- **优化日志中心已读展示与状态栏精简**：完整日志中心（Web & iOS）对已读日志进行视觉淡化并默认折叠已读失败详情；日志通知中心抽屉与 iOS 铃铛弹层全部已读后自动隐藏已读信息；精简运行时指标展示并合并剩余时长网格项，同时移除「自动监听」旁的「实时流 · 1s」状态徽标。

## [0.6.0] - 2026-12-02

### 新增功能

- **全栈持久化日志中心（Go 后端 + Web 控制台 + SwiftUI iOS 全端支持）**：
  - **后端统一事件日志存储与 SSE 实时推送 (`internal/eventlog`)**：新增线程安全、原子落盘（`<ConfigDir>/event-logs.json`，默认保留最近 1,000 条）的事件日志存储引擎，提供 `GET /api/logs`（多维筛选、统计计数与游标分页）、`DELETE /api/logs` 及 `GET /api/logs/export`（`.txt` / `.json` 导出），并在 `/api/events/stream` 建连推送 `logs_snapshot`、实时广播 `log_entry` 与 `logs_cleared`。
  - **全链路业务事件与异步状态解耦接入**：设备创建与抢卡重试里程碑、代码执行与包安装、Jasna LTX 推理完成/上传 Drive/失败、批量视频下载完成/部分失败/失败、文件操作、账号操作、运行时长/低余额预警、Telegram 推送审计与系统异常均统一入库（未开启 Telegram 同样完整留存，并对代理凭据与密钥严格脱敏）。
  - **Web 控制台双入口零遗漏交互**：顶栏与侧边栏新增通知铃铛及未读/失败脉动角标（`localStorage` 持久化已读游标），点击滑出快捷抽屉 [`LogCenterDrawer`](web/src/components/LogCenterDrawer.tsx)；新增独立「日志中心」页面（`/logs`），集成操作事件统计卡片、分类/状态/未读/多账号筛选、关键词搜索、失败详情默认展开、导出/清空与 `colab.log` 原始日志标签页；增强 `Toast`（支持 `warning` 及「查看日志」快捷入口）并为后台异步终态自动弹窗提醒。
  - **iOS 客户端原生日志中心**：新增 `ActivityLogModels`、`/api/logs*` 客户端与全局 SSE `logs_snapshot` / `log_entry` / `logs_cleared` 解析；`AppStore` 按服务器配置隔离持久化已读游标并驱动顶栏 `LogBellButton`、「更多」Tab 角标及可点击跳转的 Toast；新增 `LogCenterView`（操作事件与 `colab.log` 双视图、筛选、搜索、导出分享与清空）。

## [0.5.0] - 2026-12-01

### 新增功能

- **多账户管理（Go 后端 + Web 控制台 + SwiftUI iOS 全栈支持）**：
  - **多账号凭据与状态完全隔离**：零迁移兼容原有单账户配置（保留 `default` 系统默认账号与裸会话名），支持在同一服务实例下同时托管多个 Google Colab 账号；独立账号在 `<config_dir>/accounts/<id>/` 下隔离 `GOOGLE_APPLICATION_CREDENTIALS` 与 `--config sessions.json`，通过复合会话键（`<account_id>::<session_name>`）贯穿设备列表、算力配额并发聚合、SSH 连接池、硬件遥测、Jasna LTX 调度、后台任务、WebSocket 终端与 SSH Config 生成，不同账号下同名设备互不冲突。
  - **内置 Google OAuth2 远程授权与 JSON 导入**：基于 Go 标准库实现 PKCE (S256) 授权流程与 `tokeninfo` 校验，支持在无桌面浏览器环境通过复制链接/回填回调 URL 或授权码远程绑定与重新授权，并兼容 ADC / Service Account JSON 导入。
  - **按账号独立覆盖与通知隔离**：每个账号支持独立的代理配置（留空回退全局，提供 `/api/accounts/{id}/test-proxy` 连通性测试）、低配额告警阈值、Jasna Drive 上传通道覆盖（`upload_mode` / `drive_dest` / `drive_mount_dir` / `rclone_config` / `upload_suffix`），以及附带来源账号标识和独立告警冷却时间的 Telegram 通知。
  - **全端管理与过滤交互**：后端新增 `/api/accounts/*` 全套接口、`?account=` 过滤参数与全局 SSE `accounts` 实时广播；Web 控制台与 iOS 客户端全面接入账号管理页、侧边/顶部全局作用域切换器、来源颜色徽标、创建设备目标账号选择器以及按账号身份与权限诊断。
- **Jasna LTX 任务详情页与预设目录增强**：
  - 新增独立的 Jasna 任务详情页并清洗阶段进度文案展示，支持任务预设（`task_presets`）配置默认输入/输出目录并严格归一化字段。
- **iOS 远程文件管理器交互重构**：
  - 重构 iOS 文件列表与菜单交互，支持单文件或目录的移动、复制与压缩操作。

### 变更与移除

- **完全移除「一次性任务 (`colab run`)」功能及相关逻辑**：
  - 移除服务端 `POST /api/jobs/run` 接口、`jobs.Manager.StartRun`/`RunParams`/`JobRun`、`TelegramConfig.notify_run_done` 配置项及对应 Telegram 通知分支，并在 `ExecRunner` 安全策略中无条件拦截直接调用 `colab run`。
  - 移除 Web 控制台 `EphemeralJobs` 页面、导航入口、路由（`/jobs`、`/ephemeral`）及提示文案，同步清理 iOS 客户端 `EphemeralJobsView`、`RunEphemeralRequest` 与对应设置开关。

### 优化与修复

- **Jasna 任务详情布局优化**：调整任务详情底部操作栏布局并固定导航栏背景，提升小屏与滚动浏览体验。
- **iOS Swift 编译器类型推断修复**：拆分 `JasnaStudioView.body` 修饰符链，解决 Swift 编译器类型推断超时问题。

## [0.4.0] - 2026-12-01

### 新增功能

- **端到端 SSE 实时流式传输体系（Jasna LTX 与全局控制台）**：
  - 远端原生 `colab-worker` 升级至 `v1.3.0`，新增 `watch`（活跃 1s / 空闲 3s 推送 NDJSON，`0ms` CPU 差值采样、增量日志线索扫描、活跃期惰性断点缓存检测）与 `logs-watch`（`500ms` 差异推送）子命令，监听 `stdin` EOF 自动退出避免残留进程。
  - `internal/sshpool` 新增 `OpenCommandStream` 单隧道多路复用长连接流式通道；`internal/jasna` 新增 `SessionStreamHub`，实现单条远端流向多客户端扇出、提交/启动/取消/排序等变更操作乐观即时广播（`<100ms`）、旧版 Worker 或无 SSH 密钥场景无缝自动降级为兼容推送，并在「释放共享 SSH 管道」时联动暂停避让，确保不抢占用户释放给 VS Code 的 Colab 1/1 SSH 槽位。
  - 服务端新增 4 个实时 SSE 接口：`GET /api/events/stream`（全局 `sessions` / `jobs` / `usage`）、`GET /api/sessions/{name}/jasna/stream`、`GET /api/sessions/{name}/jasna/tasks/{taskId}/logs/stream`、`GET /api/sessions/{name}/downloads/{batchId}/logs/stream`（完整保留既有 REST 接口兼容，活跃缓存 TTL 同步缩短至 `1.5s`）。
  - Web 前端（`JasnaStudio`、`VideoDownloadPanel`、`Terminal` 监控条、`App` 全局事件流）与 iOS 客户端（`SSEClient`、`AppStore`、`JasnaStudioView`、`JasnaTaskLogsSheet`，支持前后台 `scenePhase` 自动暂停/重连及指数退避重连）全栈接入 SSE 实时流并新增传输状态徽章（`实时流 · 1s` / `兼容推送` / `SSH 已释放` / `重连中`）。
- **原生 Linux 控制程序 `colab-worker` 与队列管理升级**：
  - 远端 Jasna 部署、任务队列调度、断点续传、批量下载及主机 CPU/RAM/磁盘/GPU 遥测全面迁移为内嵌交叉编译的原生 Go Linux 二进制 `colab-worker`，支持原子部署、运行中任务延后升级保护及手动触发升级。
  - 独立批量视频下载支持向活跃队列融合追加任务、同 URL/同路径自动去重与严格并发控制。
  - 支持可复用 Jasna 任务预设（`task_presets`）、等待队列拖拽调序、历史记录单项删除，以及 iOS 端统一设计系统组件与独立批量下载表单/卡片视图。

### 优化与修复

- **消除多端轮询叠加与缓存截断延迟**：移除 Web 与 iOS 多视图的固定周期轮询（以及终端监控条 6s 重复拉取），显著降低远端 SSH 通道频繁建连与进程 fork 开销，LTX 推理进度条与实时日志刷新更流畅。
- **优化等待队列拖拽排序交互稳定性**：拖拽调整等待任务顺序期间暂缓实时流覆盖列表状态，避免卡片位置跳动。

## [0.3.1] - 2026-12-01

### 优化与修复

- **编码导出拆分为独立任务阶段 (`exporting`)**：
  - 将「编码导出」从原先的 `推理编码` 子阶段拆分为顶层独立阶段（后端解析 `ParseTaskStageAndProgressFromLog`、Web UI `TaskStageProgress` / `JasnaStudio` 与 iOS 端 `JasnaModels` / `JasnaStudioView` 全栈同步），`processing` 阶段更名为「推理修复」并仅追踪检测/AI 推理/超分进度，「编码导出」独立展示 0–99% 进度、专属青色主题与状态标签。
- **移除任务进度条中的「下载视频」徽章**：
  - 由于当前所有修复任务均直接加载设备本地已有视频，移除任务阶段步骤条的 `下载视频`（`downloading`）徽章，并在本地任务持久化加载与前端渲染时自动过滤历史遗留的下载阶段徽章（独立批量视频下载面板保持不变）。
- **修复目录批处理活跃子项状态显示「排队」的问题**：
  - 同步 `dir_helper.py` 与 `ComputeBatchProgress` 的子项阶段状态，当前正在处理或编码导出的视频不再停留在 `排队` 徽章，实时展示为 `推理中` / `编码导出` / `上传中`。

## [0.3.0] - 2026-12-01

### 新增功能

- **独立批量视频下载模块 (`POST/GET /api/sessions/{name}/downloads`)**：
  - 与 Jasna GPU 推理任务完全解耦，可在未安装 Jasna 时直接运行；基于远端独立 `tmux` 会话（`cw_dl_*`）执行，不占用 3 并发推理与激活名额。
  - 支持一次提交最多 50 条 HTTP/HTTPS 直链（`1-4` 线程并发下载），支持 `URL | 自定义文件名` 语法，自动处理同批重名去重（`_2` / `_3`）并下载到用户指定的任意远端目录（含 Google Drive 挂载目录）。
  - 支持 `.part` 断点续传、跳过已存在文件、可选 FFprobe 视频流校验（`download.sh --skip-probe`）、单条与整批实时进度/速度/ETA 解析、日志与终端实时查看、失败项一键重试与中途取消。
  - 在「Jasna LTX」控制台以按需模态框形式打开（不常驻占用页面空间），下载任务与推理任务统一汇聚在「设备任务历史与状态记录」（支持 `全部 / 推理任务 / 下载任务` 筛选、日志模态框查看与单文件 `设为修复输入`），同时继续在「文件管理 -> 批量下载」标签页提供独立完整视图。

### 架构与交互调整

- **新建视频任务仅允许设备本地或上传的视频**：
  - 移除“新建视频任务”中的直接“视频下载 URL”入口及任务期远端直链下载流程，仅保留 `VM 本地路径`（含目录选择器）与 `上传本地视频`。
  - 后端 `ValidateSubmitRequest` 与默认配置同步收紧，确保下载与 GPU 推理彻底解耦。

## [0.2.0] - 2026-12-01

### 新增功能

- **Jasna LTX 视频修复控制台**：
  - 集成一键部署流程：自动注册 Colab `/usr/lib64-nvidia` 驱动库至 `/usr/lib64/nvidia` 与 `ldconfig`，校验 NVENC 编码能力并安装 `rclone` / `jq`。
  - 基于远端持久化 `tmux` 会话执行任务，支持本地浏览器断线保活、实时 GPU 利用率与显存/温度/功耗遥测、实时日志尾部与屏幕快照查看，以及交互式 `[y/N]` 确认响应。
- **单隧道 SSH 多路复用连接池 (`internal/sshpool`)**：
  - Web 终端、大文件流式传输、硬件遥测与 Jasna 任务监听统一复用单条共享 SSH 隧道（默认自动降级回 `colab exec`），支持一键释放管道给 VS Code Remote-SSH 使用。
- **大文件流式传输与 VM 本地视频选择器**：
  - 远程文件上传与下载升级为流式传输，避免大视频内存溢出，支持实时上传进度显示。
  - 新增可视化 VM 本地视频选择器弹窗，支持浏览 Colab 远端目录快速选取输入视频。
- **Jasna 多任务并发调度（默认且最高 3 并发）**：
  - 通过 `slot-1..3.lock`、`activate.lock` 与 `job.lock` 实现并发槽位互斥与单任务输出目录隔离，匹配 Jasna 官方单激活码最多同时 3 个在线设备名额的限制。
- **任务计时与本地 JSON 持久化**：
  - 全链路跟踪并展示每个任务的开始时间、结束时间与总耗时，自动持久化到本地 `<ConfigDir>/jasna-tasks.json`，即使 Colab VM 重置后仍可保留历史记录存档。
- **新建任务可复用参数自动保存**：
  - 在“新建视频任务”中调整运行模式、输入来源标签页、处理模型、输出格式、编码参数、LTX 参数、超分参数及 Google Drive 上传设置时，支持 600ms 防抖自动保存（并可点击“保存参数”立即保存），严格排除视频下载 URL、VM 本地路径及自定义输出路径。
- **Google Drive 自动上传与 `.bin` 重命名**：
  - 支持 `rclone` 无头上传与 `/content/drive` 挂载目录拷贝（含拷贝后 SHA256 校验），上传前自动将输出文件后缀重命名为 `.bin`，并在上传阶段提供实时进度、速率与 ETA 解析。
- **Telegram 通知与统一版本管理**：
  - 支持设备就绪、失败、重试、配额预警及 Jasna 任务完成/失败/已上传通知推送。
  - 新增 `colab-web --version` 命令行参数、`/api/health` 返回 `app_version` 字段以及控制台侧边栏版本号徽章。

### 优化与修复

- **在线激活流程与安全性重构**：
  - 对齐官方 `Kruk2/jasna` `--online` 规范：单机首次通过 `--online` 完成激活后，凭证持久保存在远端 `$JASNA_ROOT/config-online` 目录，后续所有部署与推理任务自动复用凭证，不再重复调用 `--online`。
  - 本地程序不再保存 Jasna 激活码：激活成功后自动清空前端输入与远端临时环境变量文件，并在启动加载配置时自动清理旧版本遗留的 `license_code` 字段。
- **激活 UI 紧凑化与阶段条精准展示**：
  - 已激活状态在左侧环境状态栏以紧凑 `已激活` 徽章展示，不在表单中占用独立行；未激活时表单提供行内密码输入框与 `在线激活` 按钮一键触发 `--online`。
  - 任务阶段进度条仅在实际运行过在线激活行为时才展示“在线激活”步骤，常规已激活设备的 LTX 任务精简展示 `下载视频 / 推理编码 / 上传 GD`。
- **多子阶段平滑进度解析与展示优化**：
  - 对场景检测、AI 推理修复、超分与编码导出等多子阶段按权重单调映射总百分比（避免阶段切换时百分比归零），支持 `step/s` 速率与 `0.1%` 精度；修复初始化参数日志中 `vae_encoder` / `post-export` 触发阶段误判的问题。
  - 将子阶段序号整合到阶段徽章上（如 `推理编码(2/3)`），移除详情行重复前缀；消除卡片重复进度显示与重复“进行中”文案，修复长文本与长输出路径截断问题。
- **输出文件名与模型命名规范化**：
  - 默认输出文件名统一为 `<原始视频名>-LTX.<mp4|mkv>`（试用模式为 `<原始视频名>-LTX-trial.<mp4|mkv>`），支持用户切换 `.mp4` / `.mkv` 后缀。
  - 模型名称统一为官方 Jasna LTX 命名规范（例如 `LTX Top Quality (ltx-undistilled)`、`LTX High Quality (ltx-8step)` 等）。
- **远端状态探测缓存与环境隔离**：
  - 为 `jasna --version` 与 `--activation-status` 探测增加基于 `current` 与 `config-online` 元数据指纹的远端缓存（`env_probe_cache.json`），清理 `PYTHONPATH`/`PYTHONHOME`/`LD_PRELOAD`/`LD_LIBRARY_PATH` 并放宽超时至 12s，避免高负载时轮询耗时过大与误判“待激活”。
- **更新脚本/版本防误触保护**：
  - 点击“更新脚本/版本”增加二次确认弹窗，并在当前设备存在运行中任务时通过前端禁用与后端 `tmux` 会话拦截双重禁止执行。
- **手机竖屏移动端适配**：
  - 重构全局导航为桌面侧边栏与移动端抽屉菜单 + 底部快捷导航栏，适配 `viewport-fit=cover` 安全区与 `dvh` 视口高度，并优化 Jasna 控制台表单、监控卡片、终端页面及各模态弹窗在手机竖屏下的响应式排版。

## [0.1.0] - 2026-11-30

### 新增功能

- 首个可用版本：基于 Go 1.27 + React 19 + TypeScript + Tailwind CSS 构建单二进制 Google Colab CLI (`google-colab-cli 0.8.0+`) Web 控制台。
- 实现总览仪表盘、设备全生命周期管理（创建/重启/停止/遥测）、代码与 Notebook 工作台 (`colab exec`)、一次性任务编排 (`colab run`)、远程文件管理与在线编辑、跨平台 Web SSH 终端 (`xterm.js`)、Python 包管理与自动化、历史记录多格式导出及系统设置。
