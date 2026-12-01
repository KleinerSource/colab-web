package jasna

const runBatchQueuePyScript = `#!/usr/bin/env python3
import datetime
import hashlib
import json
import os
import re
import signal
import subprocess
import sys
import time

TASK_DIR = os.path.dirname(os.path.abspath(__file__))
MANIFEST_PATH = os.path.join(TASK_DIR, "manifest.json")
STATUS_PATH = os.path.join(TASK_DIR, "status.json")
LOG_PATH = os.path.join(TASK_DIR, "task.log")

cancel_requested = False
current_proc = None

FATAL_PATTERNS = (
    "尚未完成 Jasna 在线激活",
    "GPU 无法访问",
    "NVENC 编码测试失败",
    "LTX 运行时验证或推理失败",
    "could not verify this library or module",
)


def utc_now():
    return datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def log_both(line_text):
    if not line_text.endswith("\n"):
        line_text += "\n"
    try:
        sys.stdout.write(line_text)
        sys.stdout.flush()
    except Exception:
        pass
    try:
        with open(LOG_PATH, "a", encoding="utf-8") as lf:
            lf.write(line_text)
    except Exception:
        pass


def handle_signal(signum, frame):
    global cancel_requested
    cancel_requested = True
    log_both(f"[colab-web] 收到停止信号 ({signum})，正在优雅中断当前视频以保留断点缓存...")
    if current_proc is not None and current_proc.poll() is None:
        try:
            current_proc.send_signal(signal.SIGINT)
        except Exception:
            pass


signal.signal(signal.SIGTERM, handle_signal)
signal.signal(signal.SIGINT, handle_signal)


def load_status():
    with open(STATUS_PATH, "r", encoding="utf-8") as f:
        return json.load(f)


def save_status(data):
    data["updated_at"] = utc_now()
    tmp = STATUS_PATH + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(data, f, ensure_ascii=False)
    os.replace(tmp, STATUS_PATH)


def recompute_counts(data):
    items = data.get("items", [])
    completed = sum(1 for it in items if it.get("stage") == "succeeded")
    failed = sum(1 for it in items if it.get("stage") in ("failed", "cancelled"))
    data["total_items"] = len(items)
    data["completed_items"] = completed
    data["failed_items"] = failed


def set_stage(data, stage, rc=0, err="", rpath="", outp=""):
    if stage in ("downloading", "activating", "processing", "uploading"):
        log_both(f"=== [COLAB_STAGE:{stage}] ===")
    data["stage"] = stage
    if stage in ("downloading", "activating", "processing", "uploading"):
        data["last_stage"] = stage
        if not data.get("started_at"):
            data["started_at"] = utc_now()
    data["exit_code"] = rc
    if err is not None and err != "":
        data["error"] = err
    elif stage in ("queued", "processing", "uploading", "succeeded"):
        data["error"] = ""
    if rpath:
        data["remote_path"] = rpath
    if outp:
        data["output_path"] = outp
    if stage in ("succeeded", "failed", "cancelled"):
        data["finished_at"] = utc_now()
    else:
        data["finished_at"] = ""
    recompute_counts(data)
    save_status(data)


def run_cmd_stream(cmd, env=None):
    global current_proc
    proc = subprocess.Popen(
        cmd,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        bufsize=0,
        env=env,
    )
    current_proc = proc
    tail_lines = []
    buf = bytearray()

    def flush_chunk(raw_bytes, sep_byte):
        txt = raw_bytes.decode("utf-8", errors="replace")
        try:
            sys.stdout.write(txt + ("\r" if sep_byte == 13 else "\n"))
            sys.stdout.flush()
        except Exception:
            pass
        try:
            with open(LOG_PATH, "a", encoding="utf-8") as lf:
                lf.write(txt + ("\r" if sep_byte == 13 else "\n"))
        except Exception:
            pass
        clean = txt.strip()
        if clean and sep_byte == 10:
            tail_lines.append(clean[:300])
            if len(tail_lines) > 12:
                del tail_lines[0]

    try:
        while True:
            ch = proc.stdout.read(256) if proc.stdout else b""
            if not ch:
                break
            for b in ch:
                if b in (10, 13):
                    if buf:
                        flush_chunk(bytes(buf), b)
                        buf.clear()
                else:
                    buf.append(b)
        if buf:
            flush_chunk(bytes(buf), 10)
            buf.clear()
        rc = proc.wait()
    finally:
        current_proc = None
    return rc, tail_lines


def normalize_suffix(raw):
    s = (raw or "").strip()
    if not s:
        return ""
    return s if s.startswith(".") else "." + s


def rename_with_suffix(file_path, upload_suffix):
    suf = normalize_suffix(upload_suffix)
    if not suf:
        return file_path
    d = os.path.dirname(file_path)
    base = os.path.basename(file_path)
    if base != suf and base.endswith(suf):
        new_base = base
    elif base.startswith(".") and "." not in base[1:]:
        new_base = base + suf
    elif "." in base:
        new_base = os.path.splitext(base)[0] + suf
    else:
        new_base = base + suf
    new_path = os.path.join(d, new_base)
    if file_path != new_path:
        os.replace(file_path, new_path)
        log_both(f"[colab-web] 上传 Google Drive 前已重命名后缀为 {suf}: {new_path}")
    return new_path


def copy_to_drive_mount(src, dst):
    total = os.path.getsize(src)
    h_src = hashlib.sha256()
    done = 0
    t0 = time.monotonic()
    last_emit = 0.0
    tmp_dst = dst + ".part"

    def emit(force=False):
        nonlocal last_emit
        now = time.monotonic()
        if not force and (now - last_emit) < 1.0:
            return
        last_emit = now
        elapsed = max(0.01, now - t0)
        speed = done / elapsed / (1024 * 1024)
        pct = (done * 100.0 / total) if total > 0 else 100.0
        rem = int((total - done) / max(1.0, done / elapsed)) if done > 0 and total > done else 0
        eta = f"{rem}s" if rem < 60 else f"{rem // 60}m{rem % 60}s"
        log_both(f"[DRIVE_COPY] {pct:.1f}% | {done / (1024*1024):.1f} MB / {total / (1024*1024):.1f} MB | {speed:.1f} MB/s | ETA {eta}")

    with open(src, "rb") as rf, open(tmp_dst, "wb") as wf:
        while True:
            chunk = rf.read(16 * 1024 * 1024)
            if not chunk:
                break
            wf.write(chunk)
            h_src.update(chunk)
            done += len(chunk)
            emit(False)
        wf.flush()
        os.fsync(wf.fileno())
    emit(True)

    h_dst = hashlib.sha256()
    with open(tmp_dst, "rb") as vf:
        while True:
            c = vf.read(16 * 1024 * 1024)
            if not c:
                break
            h_dst.update(c)
    if h_src.hexdigest() != h_dst.hexdigest():
        try:
            os.remove(tmp_dst)
        except Exception:
            pass
        raise RuntimeError("Drive 拷贝 SHA256 校验失败")
    os.replace(tmp_dst, dst)


def find_existing_output(expected_path, upload_suffix=""):
    if expected_path and os.path.isfile(expected_path) and os.path.getsize(expected_path) > 0:
        return expected_path
    if expected_path:
        stem = os.path.splitext(expected_path)[0]
        for cand_ext in (normalize_suffix(upload_suffix), ".bin"):
            if cand_ext:
                cand = stem + cand_ext
                if os.path.isfile(cand) and os.path.getsize(cand) > 0:
                    return cand
    return ""


def main():
    with open(MANIFEST_PATH, "r", encoding="utf-8") as mf:
        m = json.load(mf)

    data = load_status()
    env = dict(os.environ)
    env["JASNA_ROOT"] = m["jasna_root"]
    env["JASNA_MAX_CONCURRENT"] = os.environ.get("JASNA_MAX_CONCURRENT") or str(m.get("max_concurrent", 3))

    try:
        _run_queue(m, data, env)
    finally:
        dispatch_py = "/tmp/colab-web-jasna/queue_dispatch.py"
        if os.path.isfile(dispatch_py):
            tmux_sess = data.get("tmux_session") or ("cw_" + os.path.basename(TASK_DIR))
            try:
                subprocess.run(
                    [
                        sys.executable,
                        dispatch_py,
                        "dispatch",
                        "--exclude-session",
                        tmux_sess,
                        "--max-conc",
                        env["JASNA_MAX_CONCURRENT"],
                        "--jasna-root",
                        m["jasna_root"],
                    ],
                    capture_output=True,
                )
            except Exception:
                pass


def _run_queue(m, data, env):

    jasna_sh = os.path.join(m["script_dir"], "jasna.sh")
    upload_sh = os.path.join(m["script_dir"], "upload.sh")
    mode = m.get("mode", "run")
    model = m.get("model", "ltx-undistilled")
    auto_upload = bool(m.get("auto_upload", False)) and mode == "run"
    upload_mode = m.get("upload_mode", "rclone")
    upload_suffix = m.get("upload_suffix", ".bin")
    drive_dest = m.get("drive_dest", "gdrive:Jasna/output")
    work_dir = m["work_dir"]
    output_dir = m.get("output_dir", "")
    if output_dir:
        os.makedirs(output_dir, exist_ok=True)
    os.makedirs(work_dir, exist_ok=True)

    if mode == "run" and model.startswith("ltx"):
        chk = subprocess.run([jasna_sh, "status"], env=env, capture_output=True, text=True)
        if chk.returncode != 0:
            msg = "当前设备尚未完成 Jasna 在线激活，请先在控制台输入激活码完成一次性在线激活"
            log_both(f"[colab-web] 错误：{msg}")
            set_stage(data, "failed", 1, msg)
            sys.exit(1)
        env["JASNA_ACTIVATION_CHECKED"] = "1"

    items = data.get("items", [])
    total = len(items)
    log_both(f"[colab-web] 开始顺序队列处理: 共 {total} 部视频 (模型: {model}, 模式: {mode})")

    for idx, it in enumerate(items):
        if cancel_requested:
            it["stage"] = "cancelled"
            it["error"] = "用户手动取消"
            it["finished_at"] = utc_now()
            save_status(data)
            break

        if it.get("stage") == "succeeded":
            log_both(f"[colab-web] [{idx + 1}/{total}] 已完成，跳过: {it.get('input_path')}")
            continue

        in_path = it["input_path"]
        out_path = it["output_path"]
        stem_name = os.path.basename(in_path)
        data["current_item_index"] = idx
        data["current_item_name"] = stem_name
        it["stage"] = "processing"
        it["error"] = ""
        it["progress"] = 0.0
        it["detail"] = f"准备处理 {stem_name}"
        if not it.get("started_at"):
            it["started_at"] = utc_now()
        it["finished_at"] = ""
        set_stage(data, "processing", 0, "", data.get("remote_path", ""), output_dir or out_path)

        log_both(f"[colab-web] [{idx + 1}/{total}] 开始处理: {in_path} -> {out_path}")

        infer_marker = os.path.join(TASK_DIR, f"infer_done_{idx}")
        existing_out = find_existing_output(out_path, upload_suffix) if os.path.isfile(infer_marker) else ""

        if existing_out:
            out_path = existing_out
            it["output_path"] = out_path
            log_both(f"[colab-web] [{idx + 1}/{total}] 检测到已完成推理输出 ({out_path})，跳过推理直接进入后续阶段")
        else:
            cmd = [
                jasna_sh,
                mode,
                in_path,
                out_path,
                "--model", model,
                "--codec", m.get("codec", "hevc"),
                "--cq", str(m.get("cq", 20)),
                "--work-dir", work_dir,
            ]
            if model.startswith("ltx"):
                cmd.append("--fast" if m.get("ltx_fast") else "--no-fast")
                if m.get("ltx_large_canvas"):
                    cmd.append("--large-canvas")
                cmd.extend([
                    "--overlap", str(m.get("ltx_overlap", 17)),
                    "--vae-encoder", m.get("ltx_vae_encoder", "auto"),
                    "--vae-decoder", m.get("ltx_vae_decoder", "auto"),
                    "--seed", str(m.get("ltx_seed", 20260923)),
                ])
            upscale = m.get("upscale", "none")
            if upscale and upscale != "none":
                cmd.extend(["--upscale", upscale, "--height", str(m.get("upscale_height", 1080))])
            enc_settings = m.get("encoder_settings", "")
            if enc_settings:
                cmd.extend(["--encoder-settings", enc_settings])

            rc, tail = run_cmd_stream(cmd, env=env)
            if cancel_requested:
                it["stage"] = "cancelled"
                it["error"] = "用户手动取消"
                it["finished_at"] = utc_now()
                set_stage(data, "cancelled", rc or 130, "用户手动取消")
                sys.exit(rc or 130)

            if rc != 0:
                err_msg = " | ".join(tail[-3:]) if tail else f"退出码 {rc}"
                it["stage"] = "failed"
                it["error"] = err_msg[:400]
                it["detail"] = it["error"]
                it["finished_at"] = utc_now()
                recompute_counts(data)
                save_status(data)
                log_both(f"[colab-web] [{idx + 1}/{total}] 失败: {err_msg}")
                if any(pat in err_msg for pat in FATAL_PATTERNS):
                    set_stage(data, "failed", rc, f"致命环境错误 ({stem_name}): {err_msg}")
                    sys.exit(rc)
                continue

            if mode == "run":
                with open(infer_marker, "w", encoding="utf-8") as mk:
                    mk.write("ok\n")

        if auto_upload:
            it["stage"] = "uploading"
            it["detail"] = "正在上传 Google Drive..."
            set_stage(data, "uploading", 0, "", data.get("remote_path", ""), output_dir or out_path)
            try:
                up_file = rename_with_suffix(out_path, upload_suffix)
                it["output_path"] = up_file
                if upload_mode == "drive_mount":
                    if not (os.path.isdir("/content/drive/MyDrive") or os.path.isdir("/content/drive")):
                        raise RuntimeError("/content/drive 未挂载，无法拷贝到 Google Drive")
                    os.makedirs(drive_dest, exist_ok=True)
                    dst_target = os.path.join(drive_dest, os.path.basename(up_file))
                    copy_to_drive_mount(up_file, dst_target)
                    remote_path = dst_target
                    log_both(f"[colab-web] [{idx + 1}/{total}] 已备份到 Google Drive 挂载目录: {remote_path}")
                else:
                    rc_up, up_tail = run_cmd_stream([upload_sh, "upload", up_file, drive_dest, "--no-rename"], env=env)
                    if rc_up != 0:
                        err_up = " | ".join(up_tail[-3:]) if up_tail else f"上传退出码 {rc_up}"
                        raise RuntimeError(err_up)
                    remote_path = up_tail[-1].strip() if up_tail else ""
                    log_both(f"[colab-web] [{idx + 1}/{total}] Google Drive 上传完成: {remote_path}")
                it["remote_path"] = remote_path
                if remote_path:
                    data["remote_path"] = remote_path
            except Exception as exc:
                it["stage"] = "failed"
                it["error"] = str(exc)[:400]
                it["detail"] = it["error"]
                it["finished_at"] = utc_now()
                recompute_counts(data)
                save_status(data)
                log_both(f"[colab-web] [{idx + 1}/{total}] 上传失败: {exc}")
                continue

        it["stage"] = "succeeded"
        it["progress"] = 100.0
        it["error"] = ""
        it["detail"] = "已完成" + (f" -> {it.get('remote_path')}" if it.get("remote_path") else "")
        it["finished_at"] = utc_now()
        recompute_counts(data)
        save_status(data)
        log_both(f"[colab-web] [{idx + 1}/{total}] 完成: {it.get('output_path')}")

    recompute_counts(data)
    completed = data.get("completed_items", 0)
    failed = data.get("failed_items", 0)
    if cancel_requested:
        set_stage(data, "cancelled", 130, f"用户手动取消（已完成 {completed}/{total}）")
        sys.exit(130)
    if failed == 0:
        set_stage(data, "succeeded", 0, "", data.get("remote_path", ""), output_dir)
        log_both(f"[colab-web] 顺序队列全部完成！共 {completed}/{total} 部成功")
    else:
        err_summary = f"已完成 {completed}/{total} 部，{failed} 部失败，可点击「断点续传」仅重跑未完成项"
        set_stage(data, "failed", 1, err_summary, data.get("remote_path", ""), output_dir)
        log_both(f"[colab-web] {err_summary}")
        sys.exit(1)


if __name__ == "__main__":
    main()
`

const dirHelperPyScript = `#!/usr/bin/env python3
import datetime
import json
import os
import sys

TASK_DIR = os.path.dirname(os.path.abspath(__file__))
STATUS_PATH = os.path.join(TASK_DIR, "status.json")
LOG_PATH = os.path.join(TASK_DIR, "task.log")
VIDEO_EXTS = {
    ".mp4", ".mkv", ".mov", ".avi", ".webm", ".flv", ".m4v",
    ".ts", ".m2ts", ".wmv", ".mpg", ".mpeg", ".3gp", ".ogv", ".rmvb", ".vob",
}


def utc_now():
    return datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def load_status():
    with open(STATUS_PATH, "r", encoding="utf-8") as f:
        return json.load(f)


def save_status(data):
    data["updated_at"] = utc_now()
    tmp = STATUS_PATH + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(data, f, ensure_ascii=False)
    os.replace(tmp, STATUS_PATH)


def append_log(msg):
    with open(LOG_PATH, "a", encoding="utf-8") as f:
        f.write(msg.rstrip("\n") + "\n")


def recompute(data):
    items = data.get("items", [])
    completed = sum(1 for it in items if it.get("stage") == "succeeded")
    failed = sum(1 for it in items if it.get("stage") in ("failed", "cancelled"))
    data["total_items"] = len(items)
    data["completed_items"] = completed
    data["failed_items"] = failed


def find_item(items, in_path):
    norm = os.path.realpath(in_path) if os.path.exists(in_path) else in_path
    for it in items:
        ip = it.get("input_path", "")
        if ip == in_path or (os.path.exists(ip) and os.path.realpath(ip) == norm):
            return it
    base = os.path.basename(in_path)
    for it in items:
        if os.path.basename(it.get("input_path", "")) == base:
            return it
    return None


def cmd_scan(args):
    in_dir, out_dir, pattern, out_fmt = args[0], args[1], args[2], args[3]
    data = load_status()
    prev_map = {it.get("input_path"): it for it in data.get("items", []) if it.get("input_path")}
    files = []
    if os.path.isdir(in_dir):
        for name in sorted(os.listdir(in_dir)):
            full = os.path.join(in_dir, name)
            if not os.path.isfile(full):
                continue
            ext = os.path.splitext(name)[1].lower()
            if ext in VIDEO_EXTS:
                files.append(full)
    items = []
    for idx, full in enumerate(files):
        if full in prev_map:
            it = dict(prev_map[full])
            it["index"] = idx
            if it.get("stage") in ("failed", "cancelled"):
                it["stage"] = "pending"
                it["error"] = ""
            items.append(it)
        else:
            stem = os.path.splitext(os.path.basename(full))[0]
            pat = pattern or "{original}-LTX"
            out_name = pat.replace("{original}", stem) if "{original}" in pat else f"{stem}-{pat}"
            items.append({
                "index": idx,
                "input_path": full,
                "output_path": os.path.join(out_dir, f"{out_name}.{out_fmt}"),
                "stage": "pending",
                "progress": 0.0,
            })
    data["items"] = items
    if items:
        for idx, it in enumerate(items):
            if it.get("stage") != "succeeded":
                data["current_item_index"] = idx
                data["current_item_name"] = os.path.basename(it["input_path"])
                if it.get("stage") == "pending":
                    it["stage"] = "processing"
                    if not it.get("started_at"):
                        it["started_at"] = utc_now()
                break
    recompute(data)
    save_status(data)


def cmd_is_done(args):
    in_path = args[0]
    data = load_status()
    it = find_item(data.get("items", []), in_path)
    if it and it.get("stage") == "succeeded":
        if not data.get("auto_upload") or data.get("mode") != "run" or it.get("remote_path"):
            print("DONE")
            return
    print("TODO")


def cmd_item_uploading(args):
    in_path, out_path = args[0], args[1]
    data = load_status()
    items = data.get("items", [])
    it = find_item(items, in_path)
    if it is None:
        it = {"index": len(items), "input_path": in_path, "stage": "uploading", "progress": 85.0}
        items.append(it)
        data["items"] = items
    it["output_path"] = out_path
    it["stage"] = "uploading"
    it["progress"] = max(float(it.get("progress", 0.0) or 0.0), 85.0)
    it["detail"] = "正在上传 Google Drive..."
    data["current_item_index"] = it.get("index", 0)
    data["current_item_name"] = os.path.basename(in_path)
    data["stage"] = "uploading"
    data["last_stage"] = "uploading"
    append_log("=== [COLAB_STAGE:uploading] ===")
    recompute(data)
    save_status(data)


def cmd_item_done(args):
    in_path, out_path = args[0], args[1]
    remote_path = args[2] if len(args) > 2 else ""
    data = load_status()
    items = data.get("items", [])
    it = find_item(items, in_path)
    if it is None:
        it = {"index": len(items), "input_path": in_path}
        items.append(it)
        data["items"] = items
    it["output_path"] = out_path
    if remote_path:
        it["remote_path"] = remote_path
        data["remote_path"] = remote_path
    it["stage"] = "succeeded"
    it["progress"] = 100.0
    it["error"] = ""
    it["detail"] = "已完成" + (f" -> {remote_path}" if remote_path else "")
    it["finished_at"] = utc_now()
    for cand_idx in range(it.get("index", 0) + 1, len(items)):
        cand = items[cand_idx]
        if cand.get("stage") != "succeeded":
            data["current_item_index"] = cand_idx
            data["current_item_name"] = os.path.basename(cand.get("input_path", ""))
            if cand.get("stage") == "pending":
                cand["stage"] = "processing"
                if not cand.get("started_at"):
                    cand["started_at"] = utc_now()
            break
    data["stage"] = "processing"
    data["last_stage"] = "processing"
    append_log("=== [COLAB_STAGE:processing] ===")
    recompute(data)
    save_status(data)


def cmd_finalize(args):
    data = load_status()
    items = data.get("items", [])
    for it in items:
        if it.get("stage") in ("pending", "scanning", "encoding", "denoising", "processing", "upscaling", "exporting"):
            outp = it.get("output_path", "")
            if outp and os.path.isfile(outp) and os.path.getsize(outp) > 0:
                it["stage"] = "succeeded"
                it["progress"] = 100.0
                it["finished_at"] = it.get("finished_at") or utc_now()
    recompute(data)
    save_status(data)


def main():
    if len(sys.argv) < 2:
        sys.exit(1)
    op = sys.argv[1]
    rest = sys.argv[2:]
    if op == "scan":
        cmd_scan(rest)
    elif op == "is-done":
        cmd_is_done(rest)
    elif op == "item-uploading":
        cmd_item_uploading(rest)
    elif op == "item-done":
        cmd_item_done(rest)
    elif op == "finalize":
        cmd_finalize(rest)


if __name__ == "__main__":
    main()
`

