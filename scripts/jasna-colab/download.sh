#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
log(){ printf '[%s] %s\n' "$(date '+%F %T')" "$*" >&2; }
die(){ log "错误：$*"; exit 1; }
usage(){ cat <<'HELP'
独立视频下载工具（HTTP/HTTPS 直链）
用法：./download.sh URL [输出文件] [-o 输出文件] [-d 下载目录]
示例：
  ./download.sh 'https://example.com/video.mp4'
  ./download.sh 'https://example.com/file?id=123' -o ./input.mp4
  ./download.sh 'https://example.com/video.mp4' -d /content/videos
默认保存到当前目录，文件名从 URL 路径提取（忽略查询参数）。
支持重试、断点续传、FFprobe 视频检查；完成后在标准输出打印绝对路径。
不自动覆盖已有文件，不支持网页解析、HLS 清单下载或需要登录的网页。
依赖：curl、ffprobe、flock（Colab 通常已安装）。
HELP
}
[[ $# -gt 0 && $1 != --help && $1 != -h && $1 != help ]] || { usage; exit 0; }
url=$1; shift; output=; dir=.; skip_probe=0
[[ $url == http://* || $url == https://* ]] || die '只支持 HTTP 或 HTTPS 视频直链。'
while (($#)); do case $1 in
  -o|--output) (($#>=2)) || die '缺少输出路径。'; output=$2; shift 2;;
  -d|--dir) (($#>=2)) || die '缺少下载目录。'; dir=$2; shift 2;;
  --skip-probe) skip_probe=1; shift;;
  -*) die '未知参数。';; *) [[ -z $output ]] || die '只能指定一个输出文件。'; output=$1; shift;;
esac; done
for cmd in curl ffprobe flock; do command -v "$cmd" >/dev/null || die "缺少 $cmd，请安装 curl ffmpeg util-linux。"; done
if [[ -z $output ]]; then
  path=${url%%\?*}; path=${path%%\#*}; path=${path#*://}; if [[ $path == */* ]]; then path=${path#*/}; else path=; fi; name=${path##*/}
  [[ $name =~ ^[^[:cntrl:]/]+\.[A-Za-z0-9]{1,8}$ && $name != .* ]] || name=video.mp4
  output="$dir/$name"
fi
output=$(realpath -m -- "$output"); mkdir -p -- "$(dirname -- "$output")"
part="$output.part"; meta="$part.url.sha256"
exec 9>"$output.download.lock"; flock -n 9 || die '文件正在下载。'
[[ ! -e $output ]] || die "目标文件已存在：$output"
[[ ! -L $part && ! -L $meta ]] || die '拒绝使用符号链接临时文件。'
sig=$(printf '%s' "$url" | sha256sum | cut -d' ' -f1)
if [[ -e $part ]]; then [[ -f $meta && $(cat "$meta") == "$sig" ]] || die '下载来源已变化，请使用另一文件名或移除旧 .part 文件。'; fi
printf '%s\n' "$sig" > "$meta"
args=(--fail --location --retry 4 --retry-delay 2 --connect-timeout 20 --proto '=http,https' --proto-redir '=http,https' --output "$part")
log '开始下载视频。'
rc=0; curl "${args[@]}" --continue-at - -- "$url" || rc=$?
if ((rc==33)); then log '服务器不支持续传，从头下载。'; rm -f -- "$part"; rc=0; curl "${args[@]}" -- "$url" || rc=$?; fi
((rc==0)) || die "下载失败（退出码 $rc），保留临时文件。"
if ((skip_probe == 0)); then
  log '下载传输完成，正在校验视频流...'
  codec=$(ffprobe -v error -select_streams v:0 -show_entries stream=codec_name -of csv=p=0 "$part") || die '下载内容不是有效视频。'
  [[ -n $codec && -s $part ]] || die '下载文件没有视频流。'
else
  [[ -s $part ]] || die '下载文件为空。'
fi
mv -n -- "$part" "$output"; [[ ! -e $part ]] || die '目标文件已被其他进程创建。'
rm -f -- "$meta"; log "下载完成：$output"; printf '%s\n' "$output"
