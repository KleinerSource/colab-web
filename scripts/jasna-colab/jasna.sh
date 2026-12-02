#!/usr/bin/env bash
# Jasna 官方发行版处理流程，不修改运行时或许可证验证。
set -Eeuo pipefail
umask 077
ROOT="${JASNA_ROOT:-/root/jasna-pipeline}"
ROOT="$(realpath -m -- "$ROOT")"
SELF_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
export XDG_CONFIG_HOME="$ROOT/config-online"
log(){ printf '[%s] %s\n' "$(date '+%F %T')" "$*" >&2; }
die(){ log "错误：$*"; exit 1; }
need(){ command -v "$1" >/dev/null || die "缺少命令 $1，请先执行 install。"; }
has_std_libcuda(){
  local cache
  cache=$(ldconfig -p 2>/dev/null || true)
  grep -Eq 'libcuda\.so\.1 .*=> (/usr/lib64/nvidia/|/usr/lib/x86_64-linux-gnu/|/usr/lib64/|/usr/local/nvidia/lib64/)' <<< "$cache"
}
ensure_colab_nvidia_libs(){
  [[ -e /usr/lib64-nvidia/libcuda.so.1 ]] || return 0
  if has_std_libcuda; then return 0; fi
  [[ $(id -u) == 0 ]] || die '检测到 Colab 非标准驱动路径 /usr/lib64-nvidia，需要 root 权限将其注册到 /usr/lib64/nvidia 与 ldconfig。'
  log '检测到 Colab 驱动目录 /usr/lib64-nvidia 未注册到系统库缓存，正在配置 /usr/lib64/nvidia 与 ldconfig...'
  mkdir -p /usr/lib64/nvidia
  chown root:root /usr/lib64/nvidia
  chmod 755 /usr/lib64/nvidia
  if ! mountpoint -q /usr/lib64/nvidia 2>/dev/null && [[ ! -e /usr/lib64/nvidia/libcuda.so.1 ]]; then
    if ! mount --bind /usr/lib64-nvidia /usr/lib64/nvidia 2>/dev/null; then
      log 'mount --bind 不可用，改用 cp -a 复制驱动库到 /usr/lib64/nvidia...'
      cp -a /usr/lib64-nvidia/. /usr/lib64/nvidia/
      chown -R root:root /usr/lib64/nvidia
      chmod 755 /usr/lib64/nvidia
    fi
  fi
  printf '/usr/lib64/nvidia\n' > /etc/ld.so.conf.d/00-nvidia-driver.conf
  chown root:root /etc/ld.so.conf.d/00-nvidia-driver.conf
  chmod 644 /etc/ld.so.conf.d/00-nvidia-driver.conf
  ldconfig >/dev/null 2>&1 || die '执行 ldconfig 失败。'
  has_std_libcuda || die '已配置 /usr/lib64/nvidia，但 ldconfig 缓存仍未找到 libcuda.so.1。'
  log '已将 Colab NVIDIA 驱动库注册到 /usr/lib64/nvidia 与 ldconfig。'
}
jasna(){
  local -a env_args=(-u PYTHONPATH -u PYTHONHOME -u LD_PRELOAD)
  if [[ -e /usr/lib64-nvidia/libcuda.so.1 && ${LD_LIBRARY_PATH:-} == *"/usr/lib64-nvidia"* ]] && has_std_libcuda; then
    env_args+=(-u LD_LIBRARY_PATH)
  fi
  (cd "$ROOT/current" && env "${env_args[@]}" ./jasna "$@")
}
probe(){ local codec; [[ -s "$1" ]] || return 1; codec=$(ffprobe -v error -select_streams v:0 -show_entries stream=codec_name -of csv=p=0 "$1") || return 1; [[ -n $codec ]]; }
encoder_test(){ (cd "$ROOT/current" && ./tools/ffmpeg -hide_banner -loglevel error -f lavfi -i testsrc2=duration=1:size=1280x720 -c:v "${1}_nvenc" -f null -); }
normalize_version_tag(){
  local raw=${1:-} ver
  ver=$(grep -Eo 'v?[0-9]+\.[0-9]+\.[0-9]+' <<< "$raw" | head -n1 || true)
  [[ -n $ver ]] || return 1
  ver=${ver#v}
  ver=${ver#V}
  printf 'v%s\n' "$ver"
}
installed_jasna_tag(){
  [[ -x "$ROOT/current/jasna" ]] || return 1
  local out tag='' target
  out=$(jasna --version 2>&1) || return 1
  tag=$(normalize_version_tag "$out" || true)
  if [[ -z $tag ]]; then
    target=$(readlink -f "$ROOT/current" 2>/dev/null || true)
    tag=$(normalize_version_tag "$(basename "$target")" || true)
  fi
  [[ -n $tag ]] || return 1
  printf '%s\n' "$tag"
}
semver_ge(){
  local a=${1#v} b=${2#v}
  [[ -n $a && -n $b ]] || return 1
  [[ "$(printf '%s\n%s\n' "$b" "$a" | sort -V | head -n1)" == "$b" ]]
}
install(){
  [[ $(id -u) == 0 ]] || die '请使用 root 用户执行 install（官方云端安装要求）。'
  [[ $(uname -m) == x86_64 ]] || die '需要 Linux x86_64 系统。'
  need nvidia-smi
  nvidia-smi --query-gpu=index,name,driver_version,memory.total --format=csv
  local drv; drv=$(nvidia-smi --query-gpu=driver_version --format=csv,noheader | head -n1)
  [[ ${drv%%.*} =~ ^[0-9]+$ ]] && (( ${drv%%.*} >= 580 )) || die '需要 NVIDIA 580 或以上版本驱动。'
  mkdir -p "$ROOT" "$XDG_CONFIG_HOME" "$ROOT/releases" "$ROOT/downloads"
  need flock
  exec 8>"$ROOT/install.lock"; flock -n 8 || die '已有安装任务正在运行。'
  ensure_colab_nvidia_libs
  if [[ -x "$ROOT/current/jasna" && ${JASNA_UPDATE:-0} != 1 && -z ${JASNA_VERSION:-} ]]; then
    jasna --version; encoder_test hevc; log '现有安装检查通过。'; return
  fi
  local endpoint tag dir stage asset installed_tag='' metadata=''
  endpoint='https://api.github.com/repos/Kruk2/jasna/releases/latest'
  if [[ -n ${JASNA_VERSION:-} ]]; then
    [[ $JASNA_VERSION =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || die 'JASNA_VERSION 必须采用 vX.Y.Z 格式。'
    endpoint="https://api.github.com/repos/Kruk2/jasna/releases/tags/$JASNA_VERSION"
  fi
  if [[ -x "$ROOT/current/jasna" ]]; then
    log '正在检查当前已安装的 Jasna 版本...'
    if installed_tag=$(installed_jasna_tag); then
      log "当前已安装 Jasna 版本：$installed_tag"
      if command -v curl >/dev/null && command -v jq >/dev/null; then
        log '正在检查 GitHub 发行版本...'
        metadata=$(curl -fsSL --retry 3 "$endpoint")
        tag=$(jq -er '.tag_name' <<< "$metadata")
        [[ $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || die '发行版本标签格式异常。'
        log "GitHub 目标发行版本：$tag"
        if [[ $installed_tag == "$tag" ]]; then
          encoder_test hevc
          log "当前已安装 Jasna $installed_tag 与 GitHub 目标版本 $tag 一致，无需重复更新。"
          return
        fi
        if [[ -z ${JASNA_VERSION:-} ]] && semver_ge "$installed_tag" "$tag"; then
          encoder_test hevc
          log "当前已安装 Jasna $installed_tag 高于 GitHub 最新版本 $tag，无需重复更新。"
          return
        fi
        log "检测到版本变更：$installed_tag -> $tag，开始更新..."
      fi
    else
      log '未获取到有效的已安装版本信息，将继续执行安装流程...'
    fi
  fi
  local free; free=$(df -Pk "$ROOT" | awk 'NR==2 {print $4}')
  (( free >= 80*1024*1024 )) || die '可用空间不足 80 GiB，请选择更大的本地磁盘。'
  apt-get update
  DEBIAN_FRONTEND=noninteractive apt-get install -y curl jq wget zstd tar libgl1 libglib2.0-0 ffmpeg util-linux ca-certificates
  if [[ -z $metadata ]]; then
    metadata=$(curl -fsSL --retry 3 "$endpoint")
    tag=$(jq -er '.tag_name' <<< "$metadata")
    [[ $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || die '发行版本标签格式异常。'
    if [[ -n $installed_tag ]]; then
      if [[ $installed_tag == "$tag" ]]; then
        encoder_test hevc
        log "当前已安装 Jasna $installed_tag 与 GitHub 目标版本 $tag 一致，无需重复更新。"
        return
      fi
      if [[ -z ${JASNA_VERSION:-} ]] && semver_ge "$installed_tag" "$tag"; then
        encoder_test hevc
        log "当前已安装 Jasna $installed_tag 高于 GitHub 最新版本 $tag，无需重复更新。"
        return
      fi
    fi
  fi
  dir="$ROOT/downloads/$tag"; mkdir -p "$dir"
  local -a assets=() parts=()
  mapfile -t assets < <(jq -r '.assets[] | select(.name | test("^jasna-linux-nvidia-.*\\.tar\\.zst\\.part[0-9]+$")) | [.name,.browser_download_url] | @tsv' <<< "$metadata" | sort -V)
  ((${#assets[@]} > 0)) || die '未找到官方 NVIDIA 发行包分卷。'
  local name url
  for asset in "${assets[@]}"; do
    IFS=$'\t' read -r name url <<< "$asset"
    [[ $name =~ ^jasna-linux-nvidia-[a-zA-Z0-9._-]+\.tar\.zst\.part[0-9]+$ ]] || die '发行包文件名异常。'
    log "正在下载 $name"
    wget -c -P "$dir" "$url"
    parts+=("$dir/$name")
  done
  stage=$(mktemp -d "$ROOT/releases/.extract.XXXXXX")
  cat "${parts[@]}" | zstd -dc | tar -xpf - --same-owner -C "$stage"
  local bin; bin=$(find "$stage" -maxdepth 3 -type f -name jasna -print -quit)
  [[ -n $bin && -x $bin ]] || die "在 $stage 中未找到可执行程序"
  local target="$ROOT/releases/$tag-$(date +%s)-$$"
  mv "$(dirname "$bin")" "$target"
  [[ -d $stage ]] && rmdir "$stage" 2>/dev/null || true
  (cd "$target" && ./jasna --version)
  (cd "$target" && ./tools/ffmpeg -hide_banner -loglevel error -f lavfi -i testsrc2=duration=1:size=1280x720 -c:v hevc_nvenc -f null -) || die 'NVENC 测试失败，当前环境无法进行 HEVC 硬件编码。'
  ln -sfn "$target" "$ROOT/current"
  rm -f -- "${parts[@]}"
  log "已安装 $tag。安装成功不代表 LTX 运行时兼容。"
}
usage(){ cat <<'HELP'
Jasna 视频处理工具（独立安装、试用、在线激活与推理）
用法：
  ./jasna.sh install [--version v0.12.3] [--update]
  ./jasna.sh run [输入文件] [输出文件] [选项]
  ./jasna.sh trial [输入文件] [输出文件] [选项]
  ./jasna.sh activate [--license-code 激活码] [--config 文件]
  ./jasna.sh status
  ./jasna.sh help

运行选项（命令行优先于配置文件）：
  -i, --input 路径           输入视频文件或包含视频的目录
  -o, --output 路径          输出视频文件或输出目录（默认原名-LTX.mp4；目录默认原目录-LTX）
  --output-pattern 模板      目录批处理输出命名模板（默认 {original}-LTX，试用 {original}-LTX-trial）
  -c, --config 文件          默认脚本目录下 jasna.conf
  --license-code 激活码      仅在线激活；推荐配置文件或环境变量避免历史记录
  --model 模型               ltx、ltx-basic、ltx-4step、ltx-8step、ltx-undistilled、basicvsrpp
  --device cuda:0            GPU 编号
  --codec hevc               hevc、h264、av1
  --cq 20                    编码质量（越低质量越高）
  --fast / --no-fast         NVFP4 加速（仅官方支持的设备）
  --large-canvas / --no-large-canvas  大画布模式
  --upscale 算法             none、span、realplksr、rtx-super-res
  --height 高度              1080、1440、2160
  --work-dir 目录            工作目录（默认输出旁 .jasna-work；同规格重跑自动断点续传）
  --overlap 帧数             17、25、33、41、49
  --vae-encoder 模式         auto、full、half、max
  --vae-decoder 模式         auto、full、half、max
  --seed 数字                LTX 随机种子
  --encoder-settings 参数    如 preset=p5,maxrate=16000000

示例：
  ./jasna.sh install
  ./jasna.sh trial ./input.mp4
  ./jasna.sh run ./input.mp4 ./output.mkv --model ltx-4step --cq 20
  ./jasna.sh run ./input_dir ./output_dir --output-pattern '{original}-LTX'
  ./jasna.sh run -c jasna.conf
  ./jasna.sh activate --license-code '你的激活码'

说明：
  JASNA_ROOT 默认 /root/jasna-pipeline，可复用旧版安装。
  在线激活专用目录为 $JASNA_ROOT/config-online，不复用旧版离线激活目录。
  激活码可由 --license-code、JASNA_LICENSE_CODE 环境变量或配置文件提供。
  Colab 默认驱动目录为 /usr/lib64-nvidia，本工具会自动将其注册到 /usr/lib64/nvidia 与 ldconfig（不修改运行时或许可证验证）。
  试用无需激活码，不会真正修复视频。处理失败不会自动切换模型。
  支持多任务并发运行，可通过 JASNA_MAX_CONCURRENT 控制最大并发数（默认且最高 3）。
  本脚本不负责下载输入视频，也不会上传结果。
HELP
}
load_config(){
  local explicit=0 conf="$SELF_DIR/jasna.conf" prev_env=${JASNA_LICENSE_CODE:-}
  local -a raw=("$@")
  while (($#)); do
    case $1 in -c|--config) (($#>=2)) || die '缺少配置文件路径。'; conf=$2; explicit=1; shift 2;; *) shift;; esac
  done
  INPUT_FILE= OUTPUT_FILE= OUTPUT_PATTERN= MODEL=ltx DEVICE=cuda:0 CODEC=hevc CQ=20
  LTX_FAST=0 LTX_LARGE_CANVAS=0 LTX_OVERLAP=17 LTX_VAE_ENCODER=auto LTX_VAE_DECODER=auto LTX_SEED=20260923
  UPSCALE=none UPSCALE_HEIGHT=1080 ENCODER_SETTINGS= WORK_DIR= JASNA_LICENSE_CODE=
  if [[ -f $conf ]]; then
    # 配置文件是可信的本地 Bash 代码，不可加载陌生文件。
    source "$conf"
    if [[ -n $JASNA_LICENSE_CODE && $(stat -c %a "$conf") != 600 && $(stat -c %a "$conf") != 400 ]]; then
      die '配置文件含激活码，请先 chmod 600 配置文件。'
    fi
  elif ((explicit)); then die '找不到指定配置文件。'; fi
  [[ -z $prev_env ]] || JASNA_LICENSE_CODE=$prev_env
  set -- "${raw[@]}"
  local -a pos=()
  while (($#)); do
    case $1 in
      -h|--help) usage; exit 0;;
      --fast) LTX_FAST=1; shift; continue;; --no-fast) LTX_FAST=0; shift; continue;;
      --large-canvas) LTX_LARGE_CANVAS=1; shift; continue;; --no-large-canvas) LTX_LARGE_CANVAS=0; shift; continue;;
      -c|--config|-i|--input|-o|--output|--output-pattern|--license-code|--model|--device|--codec|--cq|--upscale|--height|--work-dir|--overlap|--vae-encoder|--vae-decoder|--seed|--encoder-settings)
        (($#>=2)) || die "参数 $1 缺少值。"
        case $1 in
          -c|--config) :;; -i|--input) INPUT_FILE=$2;; -o|--output) OUTPUT_FILE=$2;;
          --output-pattern) OUTPUT_PATTERN=$2;;
          --license-code) JASNA_LICENSE_CODE=$2;; --model) MODEL=$2;; --device) DEVICE=$2;; --codec) CODEC=$2;; --cq) CQ=$2;;
          --upscale) UPSCALE=$2;; --height) UPSCALE_HEIGHT=$2;; --work-dir) WORK_DIR=$2;; --overlap) LTX_OVERLAP=$2;;
          --vae-encoder) LTX_VAE_ENCODER=$2;; --vae-decoder) LTX_VAE_DECODER=$2;; --seed) LTX_SEED=$2;; --encoder-settings) ENCODER_SETTINGS=$2;;
        esac; shift 2;;
      --) shift; pos+=("$@"); break;;
      -*) die "未知选项：$1";; *) pos+=("$1"); shift;;
    esac
  done
  ((${#pos[@]}<=2)) || die '最多指定输入和输出两个文件。'
  [[ ${#pos[@]} -lt 1 ]] || INPUT_FILE=${pos[0]}
  [[ ${#pos[@]} -lt 2 ]] || OUTPUT_FILE=${pos[1]}
}
prepare(){
  [[ -x "$ROOT/current/jasna" ]] || die '请先运行 ./jasna.sh install。'
  mkdir -p "$XDG_CONFIG_HOME"; chmod 700 "$XDG_CONFIG_HOME"
  need flock
  exec 8>"$ROOT/install.lock"; flock -s -n 8 || die '正在安装或更新，请稍后重试。'
  ensure_colab_nvidia_libs
}
acquire_process_slot(){
  local max=${JASNA_MAX_CONCURRENT:-3}
  [[ $max =~ ^[1-9][0-9]*$ ]] && ((max>=1 && max<=3)) || max=3
  mkdir -p "$ROOT/locks"
  local i slot
  for ((i=1; i<=max; i++)); do
    slot="$ROOT/locks/slot-$i.lock"
    exec 9>"$slot"
    if flock -n 9; then
      log "已获取并发执行槽位 $i/$max"
      return 0
    fi
    exec 9>&-
  done
  die "已达到最大并发任务数上限 ($max/$max)，请等待已有任务完成后再试。"
}
activate_online(){
  # 明确传入 --online。使用环境变量避免在子进程参数列表中暴露密钥。
  # 专用目录不继承旧版激活；若已有激活，状态可能复用，显式 activate 可重新提交码。
  local force_mode=${1:-}
  exec 7>"$ROOT/activate.lock"; flock -w 60 7 || die '等待在线激活锁超时。'
  if [[ $force_mode != force ]] && (unset JASNA_LICENSE_CODE; jasna --activation-status) >/dev/null 2>&1; then
    exec 7>&-
    return 0
  fi
  if [[ -z $JASNA_LICENSE_CODE ]]; then
    exec 7>&-
    [[ -t 0 ]] || die '请通过配置或环境变量提供激活码。'
    read -rsp '请输入 Jasna 在线激活码：' JASNA_LICENSE_CODE; printf '\n' >&2
    exec 7>"$ROOT/activate.lock"; flock -w 60 7 || die '等待在线激活锁超时。'
  fi
  if [[ -z $JASNA_LICENSE_CODE ]]; then
    exec 7>&-
    die '激活码不能为空。'
  fi
  log '正在请求官方在线激活，不申请离线绑定。'
  if (unset JASNA_LICENSE_CODE; jasna --activation-status) >/dev/null 2>&1; then
    # 官方环境变量仅在未激活时生效，显式重新激活须传 --license-code。
    JASNA_LICENSE_CODE= jasna --online --license-code "$JASNA_LICENSE_CODE"
  else
    export JASNA_LICENSE_CODE
    jasna --online
  fi
  unset JASNA_LICENSE_CODE
  exec 7>&-
}
process(){
  local mode=$1
  acquire_process_slot
  need ffprobe; need sha256sum
  [[ -n $INPUT_FILE && ( -f $INPUT_FILE || -d $INPUT_FILE ) ]] || die '请指定存在的本地输入视频或视频目录。'
  INPUT_FILE=$(realpath -- "$INPUT_FILE")
  local is_dir=0
  if [[ -d $INPUT_FILE ]]; then
    is_dir=1
    [[ -n $(find "$INPUT_FILE" -maxdepth 1 -type f -print -quit) ]] || die '输入目录为空，未找到任何文件。'
  else
    probe "$INPUT_FILE" || die '输入文件无法读取为视频。'
  fi
  [[ $MODEL =~ ^(basicvsrpp|ltx|ltx-basic|ltx-4step|ltx-8step|ltx-undistilled)$ ]] || die '模型名称无效。'
  [[ $DEVICE =~ ^cuda:[0-9]+$ && $CODEC =~ ^(hevc|h264|av1)$ ]] || die 'GPU 或编码格式无效。'
  local max=51; [[ $CODEC != av1 ]] || max=63
  [[ $CQ =~ ^[1-9][0-9]?$ ]] && ((CQ<=max)) || die 'CQ 超出有效范围。'
  [[ $LTX_FAST =~ ^[01]$ && $LTX_LARGE_CANVAS =~ ^[01]$ && $LTX_OVERLAP =~ ^(17|25|33|41|49)$ && $LTX_VAE_ENCODER =~ ^(auto|full|half|max)$ && $LTX_VAE_DECODER =~ ^(auto|full|half|max)$ && $LTX_SEED =~ ^[0-9]+$ ]] || die 'LTX 参数无效。'
  [[ $UPSCALE =~ ^(none|span|realplksr|rtx-super-res)$ && $UPSCALE_HEIGHT =~ ^(1080|1440|2160)$ ]] || die '超分参数无效。'
  if [[ $mode == trial && $MODEL != ltx* ]]; then die '试用仅支持 LTX 模型。'; fi
  if [[ $MODEL == ltx* && ( -d /content || -n ${COLAB_RELEASE_TAG:-} || -n ${COLAB_GPU:-} ) ]]; then
    log '提示：Colab 非官方支持环境（Issue #768），已确保驱动库注册到 /usr/lib64/nvidia 与 ldconfig，继续运行官方程序。'
  fi

  local key job sig
  if ((is_dir)); then
    if [[ -z $OUTPUT_PATTERN ]]; then
      if [[ $mode == trial ]]; then OUTPUT_PATTERN='{original}-LTX-trial'; else OUTPUT_PATTERN='{original}-LTX'; fi
    fi
    [[ ! $OUTPUT_PATTERN =~ [/\\] && $OUTPUT_PATTERN != *..* && $OUTPUT_PATTERN != *$'\n'* && $OUTPUT_PATTERN != *$'\r'* ]] || die '输出命名模板无效。'
    if [[ -z $OUTPUT_FILE ]]; then
      if [[ $mode == trial ]]; then OUTPUT_FILE="${INPUT_FILE%/}-LTX-trial"; else OUTPUT_FILE="${INPUT_FILE%/}-LTX"; fi
    fi
    OUTPUT_FILE=$(realpath -m -- "$OUTPUT_FILE")
    [[ $OUTPUT_FILE != "$INPUT_FILE" && ! -f $OUTPUT_FILE ]] || die '输出目录不能与输入目录相同，且不能是已存在的普通文件。'
    mkdir -p -- "$OUTPUT_FILE"
    WORK_DIR=$(realpath -m -- "${WORK_DIR:-$OUTPUT_FILE/.jasna-work}")
    key=$(printf 'dir:%s' "$OUTPUT_FILE" | sha256sum | cut -c1-24)
    job="$WORK_DIR/$key"; mkdir -p "$job/work"
    exec 10>"$job/job.lock"; flock -n 10 || die '该输出目录已有任务正在处理。'
    sig=$(printf '%s\0' "dir" "$mode" "$INPUT_FILE" "$OUTPUT_FILE" "$OUTPUT_PATTERN" "$MODEL" "$DEVICE" "$CODEC" "$CQ" "$LTX_FAST" "$LTX_LARGE_CANVAS" "$LTX_OVERLAP" "$LTX_VAE_ENCODER" "$LTX_VAE_DECODER" "$LTX_SEED" "$UPSCALE" "$UPSCALE_HEIGHT" "$ENCODER_SETTINGS" "$(readlink -f "$ROOT/current")" | sha256sum | cut -d' ' -f1)
    if [[ -f $job/spec ]]; then
      [[ $(cat "$job/spec") == "$sig" ]] || die '目录或处理规格已变化，请使用不同输出目录或新工作目录。'
      if [[ -n $(find "$job/work" -name '.jasna-resume' -print -quit 2>/dev/null) ]]; then
        log '检测到已有工作目录规格一致，启用目录断点续传模式...'
      fi
    else
      printf '%s\n' "$sig" > "$job/spec"
    fi
    if [[ -f $job/done.dir && ${JASNA_FORCE_RECHECK:-0} != 1 ]]; then
      log '目录批处理任务已完成，跳过重复推理。'; printf '%s\n' "$OUTPUT_FILE"; return
    fi
  else
    if [[ -z $OUTPUT_FILE ]]; then
      local stem=${INPUT_FILE%.*}; [[ $stem != "$INPUT_FILE" ]] || stem=$INPUT_FILE
      if [[ $mode == trial ]]; then OUTPUT_FILE="$stem-LTX-trial.mp4"; else OUTPUT_FILE="$stem-LTX.mp4"; fi
    fi
    OUTPUT_FILE=$(realpath -m -- "$OUTPUT_FILE")
    [[ $OUTPUT_FILE != "$INPUT_FILE" && $OUTPUT_FILE =~ \.(mkv|mp4)$ ]] || die '输出必须是不同于输入的 mkv 或 mp4 文件。'
    if [[ -e $OUTPUT_FILE && $OUTPUT_FILE -ef $INPUT_FILE ]]; then die '输出与输入指向同一文件。'; fi
    mkdir -p -- "$(dirname -- "$OUTPUT_FILE")"
    WORK_DIR=$(realpath -m -- "${WORK_DIR:-$(dirname -- "$OUTPUT_FILE")/.jasna-work}")
    key=$(printf '%s' "$OUTPUT_FILE" | sha256sum | cut -c1-24)
    job="$WORK_DIR/$key"; mkdir -p "$job/work"
    exec 10>"$job/job.lock"; flock -n 10 || die '该输出文件已有任务正在处理。'
    sig=$(printf '%s\0' "$mode" "$INPUT_FILE" "$(stat -c '%d:%i:%s:%y' "$INPUT_FILE")" "$OUTPUT_FILE" "$MODEL" "$DEVICE" "$CODEC" "$CQ" "$LTX_FAST" "$LTX_LARGE_CANVAS" "$LTX_OVERLAP" "$LTX_VAE_ENCODER" "$LTX_VAE_DECODER" "$LTX_SEED" "$UPSCALE" "$UPSCALE_HEIGHT" "$ENCODER_SETTINGS" "$(readlink -f "$ROOT/current")" | sha256sum | cut -d' ' -f1)
    if [[ -f $job/spec ]]; then
      [[ $(cat "$job/spec") == "$sig" ]] || die '输入或处理规格已变化，请使用不同输出文件或新工作目录（且输出不存在）。'
      if [[ -n $(find "$job/work" -name '.jasna-resume' -print -quit 2>/dev/null) ]]; then
        log '检测到已有工作目录规格一致，启用断点续传模式...'
      fi
    else
      [[ ! -e $OUTPUT_FILE ]] || die '输出文件已存在，拒绝覆盖。'
      printf '%s\n' "$sig" > "$job/spec"
    fi
    if [[ -f $job/done.sha256 ]]; then
      sha256sum -c "$job/done.sha256" >/dev/null && probe "$OUTPUT_FILE" || die '已完成的输出文件校验失败。'
      log '任务已完成，跳过重复推理。'; printf '%s\n' "$OUTPUT_FILE"; return
    fi
  fi

  need nvidia-smi
  nvidia-smi >/dev/null || die 'GPU 无法访问，先排查 NVIDIA 驱动。'
  # 使用指定 GPU 测试 NVENC。
  local gpu=${DEVICE#cuda:}
  (cd "$ROOT/current" && ./tools/ffmpeg -hide_banner -loglevel error -f lavfi -i testsrc2=duration=1:size=1280x720 -c:v "${CODEC}_nvenc" -gpu "$gpu" -f null -) || die 'NVENC 编码测试失败。'
  if [[ $mode == run && $MODEL == ltx* && ${JASNA_ACTIVATION_CHECKED:-0} != 1 ]]; then
    if ! (unset JASNA_LICENSE_CODE; jasna --activation-status) >/dev/null 2>&1; then
      activate_online
    fi
  fi
  unset JASNA_LICENSE_CODE
  local -a args=(--input "$INPUT_FILE" --output "$OUTPUT_FILE" --device "$DEVICE" --restoration-model-name "$MODEL" --codec "$CODEC" --cq "$CQ" --working-directory "$job/work" --log-level info)
  if ((is_dir)); then
    args+=(--output-pattern "$OUTPUT_PATTERN")
  fi
  if [[ $MODEL == ltx* ]]; then
    args+=(--ltx-overlap "$LTX_OVERLAP" --ltx-vae-encoder "$LTX_VAE_ENCODER" --ltx-vae-decoder "$LTX_VAE_DECODER" --ltx-seed "$LTX_SEED")
    [[ $LTX_FAST == 0 ]] || args+=(--ltx-fast)
    [[ $LTX_LARGE_CANVAS == 0 ]] || args+=(--ltx-large-canvas)
    [[ $mode != trial ]] || args+=(--ltx-trial)
  fi
  [[ $UPSCALE == none ]] || args+=(--upscale "$UPSCALE" --upscale-height "$UPSCALE_HEIGHT")
  [[ -z $ENCODER_SETTINGS ]] || args+=(--encoder-settings "$ENCODER_SETTINGS")
  export JASNA_SUCCESS_MARKER="$job/export.ok"
  rm -f -- "$JASNA_SUCCESS_MARKER"
  if ((is_dir)); then
    export JASNA_EXPORTED_TSV="$job/exported.tsv"
    cat > "$job/on_video_exported.sh" <<'HOOK'
#!/usr/bin/env bash
set -Eeuo pipefail
printf '%s\t%s\n' "$1" "$2" >> "$JASNA_EXPORTED_TSV"
touch "$JASNA_SUCCESS_MARKER"
echo "[jasna-batch] 视频导出完成: $2"
if [[ -n ${JASNA_POST_VIDEO_SCRIPT:-} && -x $JASNA_POST_VIDEO_SCRIPT ]]; then
  "$JASNA_POST_VIDEO_SCRIPT" "$1" "$2"
fi
HOOK
    chmod 700 "$job/on_video_exported.sh"
    args+=(--post-export-video-command "$job/on_video_exported.sh {input} {output}")
  else
    args+=(--post-export-video-command 'touch "$JASNA_SUCCESS_MARKER"')
  fi
  if [[ $mode == trial ]]; then log "开始试用测速，日志：$job/latest.log"; else log "开始正式处理，日志：$job/latest.log"; fi
  local rc=0
  jasna "${args[@]}" 2>&1 | tee "$job/latest.log" || rc=$?
  ((rc==0)) || die "Jasna 执行失败（退出码 $rc），请检查日志。"
  if grep -Eiq 'LTX worker could not start|LTX inference worker failed|could not verify this library or module|executable mapping policy was not enforced' "$job/latest.log"; then die 'LTX 运行时验证或推理失败。'; fi
  if [[ $mode == trial ]]; then
    log '试用结束（仅测速，不代表真实修复成功）。'; return
  fi
  if ((is_dir)); then
    if [[ ! -f $JASNA_SUCCESS_MARKER && ! -s $JASNA_EXPORTED_TSV ]]; then
      [[ -n $(find "$OUTPUT_FILE" -maxdepth 1 -type f \( -iname '*.mp4' -o -iname '*.mkv' -o -iname '*.mov' \) -size +0c -print -quit) ]] || die '未收到官方导出成功回调且输出目录无有效视频文件。'
    fi
    touch "$job/done.dir"
    log "目录批处理成功：$OUTPUT_FILE"
  else
    [[ -f $JASNA_SUCCESS_MARKER ]] || die '未收到官方导出成功回调。'
    probe "$OUTPUT_FILE" || die '输出视频校验失败。'
    sha256sum "$OUTPUT_FILE" > "$job/done.tmp"; mv "$job/done.tmp" "$job/done.sha256"
    log "正式处理成功：$OUTPUT_FILE"
  fi
}
cmd=${1:-help}; (($#==0)) || shift
case $cmd in
  install)
    while (($#)); do case $1 in --update) JASNA_UPDATE=1; shift;; --version) (($#>=2)) || die '缺少版本号。'; JASNA_VERSION=$2; shift 2;; -h|--help) usage; exit;; *) die '未知安装参数。';; esac; done
    unset JASNA_LICENSE_CODE; install;;
  run|trial|activate) if [[ ${1:-} == --help || ${1:-} == -h ]]; then usage; exit; fi; load_config "$@"; prepare; if [[ $cmd == activate ]]; then activate_online force; else process "$cmd"; fi;;
  status) unset JASNA_LICENSE_CODE; prepare; jasna --activation-status;;
  help|-h|--help) usage;; *) usage; exit 2;;
esac
