#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
SELF_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
log(){ printf '[%s] %s\n' "$(date '+%F %T')" "$*" >&2; }
die(){ log "错误：$*"; exit 1; }
usage(){ cat <<'HELP'
Google Drive 独立上传工具
用法：
  ./upload.sh install                       安装 rclone 和 jq
  ./upload.sh config [--config 文件]         配置 Google Drive OAuth 授权
  ./upload.sh test [远程名:]                 测试远程连接
  ./upload.sh upload 文件 [远程目录] [-c 配置文件] [-s 后缀 | --no-rename]
  ./upload.sh 文件 [远程目录]                上传简写
  ./upload.sh help
默认远程目录：gdrive:Jasna/output，可修改 drive.conf。
上传前默认将本地文件后缀重命名为 .bin（可通过 drive.conf 的 UPLOAD_SUFFIX 或 -s/--suffix 自定义，留空或 --no-rename 保持原后缀），再上传至 Google Drive 并验证远端大小和 MD5。
默认拒绝覆盖远端同名且内容不同的文件；不删除本地文件。
支持 rclone 配置文件复用；不会自动上传任何文件，须手动指定。
HELP
}
cmd=${1:-help}; case $cmd in help|--help|-h) usage; exit;; install|config|test|upload) shift;; *) cmd=upload;; esac
conf="$SELF_DIR/drive.conf"; explicit=0; pos=(); suffix_override=''; suffix_explicit=0
while (($#)); do case $1 in -c|--config) (($#>=2)) || die '缺少配置路径。'; conf=$2; explicit=1; shift 2;; -s|--suffix) (($#>=2)) || die '缺少上传后缀参数。'; suffix_override=$2; suffix_explicit=1; shift 2;; --no-rename) suffix_override=''; suffix_explicit=1; shift;; --help|-h) usage; exit;; -*) die '未知选项。';; *) pos+=("$1"); shift;; esac; done
DRIVE_DEST='gdrive:Jasna/output'; RCLONE_CONFIG_FILE=''; DRIVE_CHUNK_SIZE='64M'; DRIVE_TRANSFERS=1; UPLOAD_SUFFIX='.bin'
if [[ -f $conf ]]; then source "$conf"; elif ((explicit)); then die '找不到配置文件。'; fi
if ((suffix_explicit)); then UPLOAD_SUFFIX=$suffix_override; fi
if [[ $cmd == install ]]; then
  if [[ $(id -u) == 0 ]]; then prefix=(); else prefix=(sudo); fi
  "${prefix[@]}" apt-get update; "${prefix[@]}" apt-get install -y rclone jq
  exit
fi
command -v rclone >/dev/null || die '缺少 rclone，请先 ./upload.sh install。'
if [[ -n $RCLONE_CONFIG_FILE ]]; then
  RCLONE_CONFIG_FILE=$(realpath -m -- "$RCLONE_CONFIG_FILE"); mkdir -p -- "$(dirname -- "$RCLONE_CONFIG_FILE")"
  [[ ! -f $RCLONE_CONFIG_FILE ]] || chmod 600 "$RCLONE_CONFIG_FILE"
  export RCLONE_CONFIG="$RCLONE_CONFIG_FILE"
fi
if [[ $cmd == config ]]; then
  ((${#pos[@]}==0)) || die 'config 不接受位置参数。'
  log '进入 Rclone 配置：新建 remote，名称 gdrive，类型 drive，选择允许上传的权限。'
  log '无浏览器时选 n，在本地电脑执行向导给出的 rclone authorize 命令，将结果粘贴回这里。'
  rclone config
  rclone config file
  exit
fi
if [[ $cmd == test ]]; then
  ((${#pos[@]}<=1)) || die 'test 最多接受一个远程名。'
  remote=${pos[0]:-${DRIVE_DEST%%:*}:}; [[ $remote =~ ^[A-Za-z0-9_-]+:$ ]] || die '远程名应形如 gdrive:'
  rclone lsd "$remote"; log 'Google Drive 连接正常。'; exit
fi
((${#pos[@]}>=1 && ${#pos[@]}<=2)) || die '请指定要上传的本地文件和可选远程目录。'
file=${pos[0]}; dest=${pos[1]:-$DRIVE_DEST}
[[ -f $file && -s $file ]] || die '本地文件不存在或为空。'
file=$(realpath -- "$file")
[[ $dest =~ ^[A-Za-z0-9_-]+: ]] || die '远程目录应形如 gdrive:Jasna/output。'
[[ $DRIVE_CHUNK_SIZE =~ ^[1-9][0-9]*[MG]$ && $DRIVE_TRANSFERS =~ ^[1-9][0-9]*$ ]] || die '传输配置格式错误。'
command -v jq >/dev/null || die '缺少 jq，请先 ./upload.sh install。'
if [[ -n $UPLOAD_SUFFIX ]]; then
  [[ $UPLOAD_SUFFIX == .* ]] || UPLOAD_SUFFIX=".$UPLOAD_SUFFIX"
  [[ $UPLOAD_SUFFIX =~ ^\.[A-Za-z0-9][A-Za-z0-9._-]{0,31}$ && $UPLOAD_SUFFIX != *..* && $UPLOAD_SUFFIX != *. ]] || die '上传后缀格式无效。'
  file_dir=$(dirname -- "$file")
  file_base=$(basename -- "$file")
  if [[ $file_base != "$UPLOAD_SUFFIX" && $file_base == *"$UPLOAD_SUFFIX" ]]; then
    renamed_base="$file_base"
  elif [[ $file_base == .* && ${file_base#.} != *.* ]]; then
    renamed_base="${file_base}${UPLOAD_SUFFIX}"
  elif [[ $file_base == *.* ]]; then
    renamed_base="${file_base%.*}${UPLOAD_SUFFIX}"
  else
    renamed_base="${file_base}${UPLOAD_SUFFIX}"
  fi
  renamed_file="$file_dir/$renamed_base"
  if [[ $file != "$renamed_file" ]]; then
    log "上传前重命名文件后缀：$file -> $renamed_file"
    mv -f -- "$file" "$renamed_file"
    file="$renamed_file"
  fi
fi
remote=${dest%/}; [[ $remote == *: ]] || remote+=/; remote+=$(basename -- "$file")
local_md5=$(md5sum "$file" | cut -d' ' -f1); local_size=$(stat -c %s "$file")
log "正在上传至 $remote"
rclone copyto "$file" "$remote" --checksum --immutable --retries 5 --low-level-retries 10 --drive-chunk-size "$DRIVE_CHUNK_SIZE" --transfers "$DRIVE_TRANSFERS" --stats 2s --stats-one-line --stats-log-level NOTICE
info=$(rclone lsjson "$remote" --stat --hash)
jq -e --arg md5 "$local_md5" --argjson size "$local_size" '.Size == $size and ((.Hashes.MD5 // .Hashes.md5 // "") | ascii_downcase) == $md5' <<< "$info" >/dev/null || die '远端文件大小或 MD5 校验失败。'
log '上传成功，远端大小及 MD5 一致。'; printf '%s\n' "$remote"
