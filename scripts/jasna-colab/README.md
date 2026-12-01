# Jasna Colab 独立脚本工具包

适用于 Linux x86_64 / Colab G4（Bash）。三个脚本独立运行，不会互相调用。

## 1. 解压及运行权限

```bash
unzip jasna-colab-split.zip
cd jasna-colab-split
chmod +x *.sh
chmod 600 jasna.conf
```

所有脚本都支持 `--help`，中文帮助。相对路径相对于当前终端目录。

## 2. 独立下载视频

```bash
./download.sh 'https://example.com/video.mp4'
./download.sh 'https://example.com/video.mp4?token=xxx' -o /content/input.mp4
./download.sh 'https://example.com/video.mp4' -d /content/videos
```

默认在当前目录保存从 URL 路径提取的文件名；无法提取时用 `video.mp4`。可指定输出文件名。支持 HTTP/HTTPS 文件直链，失败重试，使用 `.part` 断点续传（须为同一 URL 且源文件内容不变）。不解析网页、HLS 或需要额外认证的链接。FFprobe 检查是否存在视频流，并非全视频解码校验。不会覆盖已有文件。依赖 curl、ffprobe、flock，缺少时以 root 执行 `apt-get install -y curl ffmpeg util-linux`。

## 3. Jasna 安装及试用

```bash
./jasna.sh install
./jasna.sh install --update
# 或指定版本
./jasna.sh install --version v0.12.3
./jasna.sh trial /content/input.mp4
```

默认使用 `/root/jasna-pipeline/current`，可复用上一版安装，无须重新下载。使用 `JASNA_ROOT=/其他本地磁盘目录` 自定义目录（安装和运行均须使用同一路径）。安装要求 root、驱动 580+、新安装至少 80 GiB 空闲本地磁盘，不安装 NVIDIA 驱动。安装会测试 NVENC；安装或试用成功不保证正式 LTX 可用。

试用不需要激活码，默认输出原名 `-trial.mkv`，只测试速度，不真正修复。若 `jasna.conf` 中已指定输出文件，建议在 trial 命令中显式指定不同的试用文件，例如 `./jasna.sh trial /content/input.mp4 /content/test-trial.mkv`。不要把试用结果当作正式输出上传。

**Colab 兼容性限制：** Jasna 官方 Issue #768 指出 Colab 驱动挂载方式不受 LTX 运行时支持。脚本仅警告后继续，不修改运行时保护，不自动降级模型。如遇官方验证失败，需换用受支持的环境；BasicVSR++ 可手动选择。

## 4. 在线激活及正式运行

方式 A：直接携带参数：

```bash
./jasna.sh run /content/input.mp4 /content/output.mkv --license-code '你的激活码' --model ltx-4step --cq 20
```

方式 B：在 `jasna.conf` 中填写：

```bash
INPUT_FILE='/content/input.mp4'
OUTPUT_FILE='/content/output.mkv'
JASNA_LICENSE_CODE='你的激活码'
MODEL='ltx'
CODEC='hevc'
CQ=20
```

```bash
chmod 600 jasna.conf
./jasna.sh run -c jasna.conf
```

方式 C：隐藏式输入（不把激活码写进 Shell 历史）：

```bash
read -rsp '在线激活码：' JASNA_LICENSE_CODE; echo
export JASNA_LICENSE_CODE
./jasna.sh run /content/input.mp4 /content/output.mkv
unset JASNA_LICENSE_CODE
```

也可先激活再处理：

```bash
./jasna.sh activate --license-code '你的激活码'
./jasna.sh status
./jasna.sh run /content/input.mp4 /content/output.mkv
```

所有主动激活操作均使用官方 `--online`。新配置在 `$JASNA_ROOT/config-online`，不继承旧版 `$JASNA_ROOT/config` 的激活，不申请离线绑定。官方在线模式运行期间占用设备名额；异常退出可能需约 15 分钟释放。必须联网。脚本不会解除已经存在的离线绑定，也不会绕过许可证检查。初次激活采用 `JASNA_LICENSE_CODE` 环境变量；已激活状态下重新提交激活码使用官方 `--license-code`，进程参数可能短暂可见。命令行传码还可能进入 Shell 历史，不要在共享设备上公开密钥。激活码配置文件、授权目录均应妥善保管。

命令行参数覆盖配置文件；激活码优先级为命令行 > 环境变量 > 配置文件。默认 HEVC、CQ20、LTX Standard、不启用 Fast 或超分。首次运行可能提示下载模型，请按官方提示输入 y。PRO 6000 先保持 Fast 关闭。模型和工作进度存本机，不自动转移至 Google Drive。

输出目录旁 `.jasna-work` 保存任务参数、临时文件、日志和完成校验。相同命令可尝试恢复官方 LTX 任务。修改输入、规格或版本时应选择新输出文件。正式处理要求官方成功回调与 FFprobe 检查通过；已完成的输出会保存 SHA256。失败后请先看日志，不会自动上传。`--help` 查看其他参数。

## 5. Google Drive 独立上传

```bash
./upload.sh install
./upload.sh config
```

Rclone 授权向导（本身可能为英文）：

1. 新建 remote（`n`），名称输入 `gdrive`，存储类型选择 `drive`。
2. client_id / client_secret 如没有自建应用可留空；scope 选择允许上传的权限（例如 Full access）。
3. 无浏览器的 Colab 选择 `n`，按向导提示在 Windows 本地有浏览器的电脑运行 `rclone authorize "drive"` 或向导提供的完整命令。建议本地和远端使用相同版本。
4. 把本地授权结果粘贴回 Colab 的配置向导。普通个人盘不选择 Shared Drive；确认保存。
5. 执行 `./upload.sh test` 检查连接。

上传指定文件：

```bash
./upload.sh upload /content/output.mkv
./upload.sh upload /content/output.mkv 'gdrive:Videos/2026'
# 简写
./upload.sh /content/output.mkv 'gdrive:Videos/2026'
```

默认远程目录 `gdrive:Jasna/output`，上传前默认将本地文件后缀重命名为 `.bin`（可通过 `drive.conf` 的 `UPLOAD_SUFFIX` 或 `-s/--suffix` 自定义后缀，留空或传 `--no-rename` 保持原后缀），上传完成后验证大小和 MD5，不删除本地文件，拒绝覆盖内容不同的同名远程文件。脚本可以上传任意用户指定的文件，不要求 Jasna 完成标记；请自行确认不是试用或未完成的视频。若要改变默认远程目录或复用 OAuth 配置，修改 `drive.conf`。`./upload.sh config` 最后会显示 rclone 配置路径；安全备份该文件可在新 Colab 实例复用，不要公开。Google Drive 的 OAuth 配置包含访问凭证。

## 6. 三个独立命令示例

```bash
./download.sh 'https://example.com/video.mp4' -o /content/input.mp4
./jasna.sh run /content/input.mp4 /content/output.mkv
./upload.sh /content/output.mkv 'gdrive:Videos'
```

如果确实要按顺序自动运行，可使用 `&&` 连接，前一命令失败时停止。各脚本仍然独立。Colab 实例回收后，本地视频、模型和配置可能丢失，须自行备份并及时释放 GPU。

## 官方文档

- Jasna CLI：https://github.com/Kruk2/jasna/blob/main/docs/en/cli.md
- Colab 限制：https://github.com/Kruk2/jasna/issues/768
- 云 GPU：https://github.com/Kruk2/jasna/blob/main/docs/en/cloud.md
- Rclone 无浏览器授权：https://rclone.org/remote_setup/

第三方工具输出可能为英文。脚本不包含许可证、模型权重、OAuth 凭证，也不提供绕过官方验证的方法。
