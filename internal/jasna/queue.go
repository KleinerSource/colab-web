package jasna

const (
	submitSentinel    = "__COLAB_WEB_JASNA_SUBMIT__"
	startSentinel     = "__COLAB_WEB_JASNA_START__"
	queueDispatchPath = jasnaStateBase + "/queue_dispatch.py"
)

const queueDispatchPyScript = `#!/usr/bin/env python3
import argparse
import datetime
import fcntl
import glob
import json
import os
import shutil
import subprocess
import sys

STATE_BASE = "/tmp/colab-web-jasna"
LOCK_PATH = os.path.join(STATE_BASE, "queue.lock")
DEPLOY_TMUX = "cw_jasna_deploy"


def utc_now():
    return datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def clamp_max_conc(val):
    try:
        v = int(val)
    except Exception:
        return 3
    if v <= 0:
        return 3
    if v > 3:
        return 3
    return v


def load_json(path):
    with open(path, "r", encoding="utf-8") as f:
        return json.load(f)


def save_json(path, data):
    tmp = path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(data, f, ensure_ascii=False)
    os.replace(tmp, path)


def append_log(task_dir, msg):
    log_path = os.path.join(task_dir, "task.log")
    with open(log_path, "a", encoding="utf-8") as lf:
        lf.write(msg.rstrip("\n") + "\n")


def tmux_alive(name):
    if not name or not shutil.which("tmux"):
        return False
    return subprocess.run(["tmux", "has-session", "-t", "=" + name], capture_output=True).returncode == 0


def ensure_tmux():
    if not shutil.which("tmux"):
        subprocess.run(
            ["bash", "-lc", "DEBIAN_FRONTEND=noninteractive apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq tmux"],
            check=True,
        )


def list_running_jasna(exclude_session=""):
    if not shutil.which("tmux"):
        return []
    ls = subprocess.run(["tmux", "list-sessions", "-F", "#{session_name}"], capture_output=True, text=True)
    if ls.returncode != 0:
        return []
    out = []
    for row in ls.stdout.splitlines():
        s = row.strip()
        if not s.startswith("cw_jasna_"):
            continue
        if s == DEPLOY_TMUX:
            continue
        if exclude_session and s == exclude_session:
            continue
        out.append(s)
    return out


def is_deploy_running():
    return tmux_alive(DEPLOY_TMUX)


def launch_tmux(tmux_name, run_sh, max_conc):
    subprocess.run(
        [
            "tmux",
            "new-session",
            "-d",
            "-s",
            tmux_name,
            "-x",
            "120",
            "-y",
            "34",
            "env",
            f"JASNA_MAX_CONCURRENT={max_conc}",
            "bash",
            run_sh,
        ],
        check=True,
    )
    subprocess.run(["tmux", "set-option", "-t", "=" + tmux_name, "status", "off"], check=False)
    subprocess.run(["tmux", "set-option", "-t", "=" + tmux_name, "history-limit", "50000"], check=False)
    subprocess.run(["tmux", "set-option", "-t", "=" + tmux_name, "mouse", "off"], check=False)


def check_jasna_binary(jasna_root):
    if not jasna_root:
        return
    bin_path = os.path.join(jasna_root, "current", "jasna")
    if not os.path.exists(bin_path):
        raise RuntimeError(f"尚未检测到 Jasna 运行时 ({bin_path})，请先点击「一键部署 Jasna LTX」完成安装")


def cmd_submit(task_id, jasna_root, max_conc):
    check_jasna_binary(jasna_root)
    tdir = os.path.join(STATE_BASE, task_id)
    st_path = os.path.join(tdir, "status.json")
    run_sh = os.path.join(tdir, "run_task.sh")
    if not os.path.isfile(st_path) or not os.path.isfile(run_sh):
        raise RuntimeError("任务文件未就绪，无法提交任务")

    st = load_json(st_path)
    tmux_name = st.get("tmux_session") or ("cw_" + task_id)
    running = list_running_jasna()
    deploying = is_deploy_running()
    now = utc_now()

    if len(running) == 0 and not deploying:
        ensure_tmux()
        st["stage"] = "queued"
        st["started_at"] = now
        st["updated_at"] = now
        st["finished_at"] = ""
        st["error"] = ""
        st["exit_code"] = 0
        save_json(st_path, st)
        launch_tmux(tmux_name, run_sh, max_conc)
        st["tmux_alive"] = True
    else:
        st["stage"] = "waiting"
        st["started_at"] = ""
        st["queued_at"] = st.get("queued_at") or now
        st["updated_at"] = now
        st["finished_at"] = ""
        st["error"] = ""
        st["exit_code"] = 0
        save_json(st_path, st)
        append_log(tdir, "[colab-web] 当前设备已有运行中任务，已加入等待队列（不占用并发槽位；前序任务结束后自动启动，也可手动点击「并行执行」）")
        st["tmux_alive"] = False

    print("__COLAB_WEB_JASNA_SUBMIT__" + json.dumps(st, ensure_ascii=False))


def cmd_start(task_id, jasna_root, max_conc):
    check_jasna_binary(jasna_root)
    tdir = os.path.join(STATE_BASE, task_id)
    st_path = os.path.join(tdir, "status.json")
    run_sh = os.path.join(tdir, "run_task.sh")
    if not os.path.isfile(st_path) or not os.path.isfile(run_sh):
        raise RuntimeError("远端任务工作状态已清理，无法并行启动（请重新提交任务）")

    st = load_json(st_path)
    tmux_name = st.get("tmux_session") or ("cw_" + task_id)
    if tmux_alive(tmux_name):
        raise RuntimeError("该任务已在运行中")
    if st.get("stage") != "waiting":
        raise RuntimeError("仅支持对等待队列中的任务执行并行启动，失败或已取消任务请使用断点续传")
    if is_deploy_running():
        raise RuntimeError("当前设备正在部署或更新 Jasna，请等待部署完成后再启动任务")

    running = list_running_jasna()
    if len(running) >= max_conc:
        raise RuntimeError(f"当前设备已有 {len(running)} 个运行中的 Jasna 任务，已达到最高并发上限 ({max_conc})（单激活码最多支持 3 个在线并发）")

    ensure_tmux()
    now = utc_now()
    st["stage"] = "queued"
    st["started_at"] = now
    st["updated_at"] = now
    st["finished_at"] = ""
    st["error"] = ""
    st["exit_code"] = 0
    save_json(st_path, st)
    append_log(tdir, f"[colab-web] 用户手动触发并行执行（当前并发 {len(running) + 1}/{max_conc}）")
    launch_tmux(tmux_name, run_sh, max_conc)
    st["tmux_alive"] = True

    print("__COLAB_WEB_JASNA_START__" + json.dumps(st, ensure_ascii=False))


def cmd_resume(task_id, jasna_root, max_conc):
    check_jasna_binary(jasna_root)
    tdir = os.path.join(STATE_BASE, task_id)
    st_path = os.path.join(tdir, "status.json")
    run_sh = os.path.join(tdir, "run_task.sh")
    if not os.path.isfile(st_path) or not os.path.isfile(run_sh):
        raise RuntimeError("远端任务工作状态已清理，无法原地续传（请重新提交任务）")

    st = load_json(st_path)
    tmux_name = st.get("tmux_session") or ("cw_" + task_id)
    if tmux_alive(tmux_name):
        raise RuntimeError("该任务当前仍在运行中，无需续传")
    if st.get("stage") == "succeeded":
        raise RuntimeError("已完成的任务无需续传")
    if st.get("stage") not in ("failed", "cancelled", "queued", "downloading", "activating", "scanning", "encoding", "denoising", "processing", "upscaling", "exporting", "uploading"):
        raise RuntimeError("当前任务状态不支持断点续传")

    now = utc_now()
    rcnt = int(st.get("resume_count", 0) or 0) + 1
    st["resume_count"] = rcnt
    st["error"] = ""
    st["finished_at"] = ""
    st["exit_code"] = 0
    st["updated_at"] = now
    st["resumable"] = False
    for it in st.get("items", []):
        if it.get("stage") in ("failed", "cancelled", "scanning", "encoding", "denoising", "processing", "upscaling", "exporting", "uploading"):
            it["stage"] = "pending"
            it["error"] = ""
            it["finished_at"] = ""
    st["failed_items"] = 0

    running = list_running_jasna()
    deploying = is_deploy_running()

    if len(running) == 0 and not deploying:
        ensure_tmux()
        st["stage"] = "queued"
        st["started_at"] = st.get("started_at") or now
        save_json(st_path, st)
        append_log(tdir, f"\n=== [COLAB_RESUME:#{rcnt}] 正在复用工作目录断点续传 ===")
        launch_tmux(tmux_name, run_sh, max_conc)
        st["tmux_alive"] = True
    else:
        st["stage"] = "waiting"
        st["started_at"] = ""
        st["queued_at"] = now
        save_json(st_path, st)
        append_log(tdir, f"\n=== [COLAB_RESUME:#{rcnt}] 断点续传已加入等待队列（前序任务结束后自动恢复，也可手动点击「并行执行」） ===")
        st["tmux_alive"] = False

    print("__COLAB_WEB_JASNA_RESUME__" + json.dumps(st, ensure_ascii=False))


def cmd_dispatch(exclude_session="", max_conc=3, jasna_root=""):
    if is_deploy_running():
        return
    if len(list_running_jasna(exclude_session=exclude_session)) > 0:
        return
    if jasna_root and not os.path.exists(os.path.join(jasna_root, "current", "jasna")):
        return

    candidates = []
    for st_path in glob.glob(os.path.join(STATE_BASE, "jasna_*", "status.json")):
        try:
            st = load_json(st_path)
        except Exception:
            continue
        if st.get("stage") != "waiting":
            continue
        tdir = os.path.dirname(st_path)
        tid = st.get("id") or os.path.basename(tdir)
        run_sh = os.path.join(tdir, "run_task.sh")
        if not os.path.isfile(run_sh):
            continue
        tmux_name = st.get("tmux_session") or ("cw_" + tid)
        if tmux_alive(tmux_name):
            continue
        sort_ts = st.get("queued_at") or st.get("created_at") or ""
        candidates.append((sort_ts, tid, tdir, st_path, run_sh, tmux_name, st))

    if not candidates:
        return

    candidates.sort(key=lambda item: (item[0], item[1]))
    _, tid, tdir, st_path, run_sh, tmux_name, st = candidates[0]

    ensure_tmux()
    now = utc_now()
    st["stage"] = "queued"
    st["started_at"] = now
    st["updated_at"] = now
    st["finished_at"] = ""
    st["error"] = ""
    st["exit_code"] = 0
    save_json(st_path, st)
    append_log(tdir, "[colab-web] 前序任务已结束，等待队列自动顺位启动")
    launch_tmux(tmux_name, run_sh, max_conc)
    print(f"__DISPATCHED__:{tid}")


def main():
    parser = argparse.ArgumentParser()
    sub = parser.add_subparsers(dest="cmd", required=True)

    p_sub = sub.add_parser("submit")
    p_sub.add_argument("task_id")
    p_sub.add_argument("jasna_root")
    p_sub.add_argument("max_conc", type=int, default=3)

    p_start = sub.add_parser("start")
    p_start.add_argument("task_id")
    p_start.add_argument("jasna_root")
    p_start.add_argument("max_conc", type=int, default=3)

    p_res = sub.add_parser("resume")
    p_res.add_argument("task_id")
    p_res.add_argument("jasna_root")
    p_res.add_argument("max_conc", type=int, default=3)

    p_disp = sub.add_parser("dispatch")
    p_disp.add_argument("--exclude-session", default="")
    p_disp.add_argument("--max-conc", type=int, default=3)
    p_disp.add_argument("--jasna-root", default="")

    args = parser.parse_args()
    os.makedirs(STATE_BASE, exist_ok=True)
    with open(LOCK_PATH, "w", encoding="utf-8") as lockf:
        fcntl.flock(lockf, fcntl.LOCK_EX)
        if args.cmd == "submit":
            cmd_submit(args.task_id, args.jasna_root, clamp_max_conc(args.max_conc))
        elif args.cmd == "start":
            cmd_start(args.task_id, args.jasna_root, clamp_max_conc(args.max_conc))
        elif args.cmd == "resume":
            cmd_resume(args.task_id, args.jasna_root, clamp_max_conc(args.max_conc))
        elif args.cmd == "dispatch":
            cmd_dispatch(args.exclude_session, clamp_max_conc(args.max_conc), args.jasna_root)


if __name__ == "__main__":
    main()
`
