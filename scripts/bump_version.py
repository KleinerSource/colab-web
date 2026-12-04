#!/usr/bin/env python3
"""Single-source-of-truth version manager for Jasna Studio.

Reads/writes root `VERSION` and keeps all platform targets in sync:
- internal/version/version.go
- ios/project.yml (MARKETING_VERSION)
- web/package.json (version)
- README.md
- CHANGELOG.md (verified via --check, optionally scaffolded via --init-changelog)
"""

from __future__ import annotations

import argparse
import datetime as _dt
import json
import pathlib
import re
import subprocess
import sys

SEMVER_RE = re.compile(r"^(\d+)\.(\d+)\.(\d+)$")
ROOT = pathlib.Path(__file__).resolve().parent.parent


def read_version_file(root: pathlib.Path = ROOT) -> str:
    vf = root / "VERSION"
    if not vf.exists():
        raise FileNotFoundError(f"Missing VERSION file at {vf}")
    ver = vf.read_text(encoding="utf-8").strip()
    if not SEMVER_RE.match(ver):
        raise ValueError(f"Invalid semantic version in VERSION: {ver!r} (expected X.Y.Z)")
    return ver


def compute_next_version(current: str, target: str) -> str:
    m = SEMVER_RE.match(current)
    if not m:
        raise ValueError(f"Current version {current!r} is not X.Y.Z")
    major, minor, patch = int(m.group(1)), int(m.group(2)), int(m.group(3))
    if target == "patch":
        return f"{major}.{minor}.{patch + 1}"
    if target == "minor":
        return f"{major}.{minor + 1}.0"
    if target == "major":
        return f"{major + 1}.0.0"
    if SEMVER_RE.match(target):
        return target
    raise ValueError(f"Invalid target version/bump keyword: {target!r} (expected patch|minor|major|X.Y.Z)")


def _write_lf(path: pathlib.Path, content: str) -> None:
    path.write_bytes(content.replace("\r\n", "\n").encode("utf-8"))


def _sync_regex(path: pathlib.Path, pattern: str, repl: str, expected_desc: str, check_only: bool) -> list[str]:
    text = path.read_text(encoding="utf-8")
    m = re.search(pattern, text, flags=re.MULTILINE)
    if not m:
        return [f"{path.relative_to(ROOT)}: missing {expected_desc}"]
    current_val = m.group(1)
    if check_only:
        return []
    new_text = re.sub(pattern, repl, text, count=1, flags=re.MULTILINE)
    if new_text != text:
        _write_lf(path, new_text)
    return [current_val]


def sync_all(version: str, root: pathlib.Path = ROOT, write_version_file: bool = True) -> list[str]:
    changed: list[str] = []
    if write_version_file:
        vf = root / "VERSION"
        prev = vf.read_text(encoding="utf-8").strip() if vf.exists() else ""
        if prev != version:
            _write_lf(vf, f"{version}\n")
            changed.append("VERSION")

    # 1. internal/version/version.go
    go_file = root / "internal" / "version" / "version.go"
    go_text = go_file.read_text(encoding="utf-8")
    new_go = re.sub(
        r'^(var\s+Version\s*=\s*")([^"]+)(")',
        rf'\g<1>{version}\g<3>',
        go_text,
        count=1,
        flags=re.MULTILINE,
    )
    if new_go != go_text:
        _write_lf(go_file, new_go)
        changed.append("internal/version/version.go")

    # 2. ios/project.yml
    yml_file = root / "ios" / "project.yml"
    yml_text = yml_file.read_text(encoding="utf-8")
    new_yml = re.sub(
        r'^(\s*MARKETING_VERSION:\s*")([^"]+)(")',
        rf'\g<1>{version}\g<3>',
        yml_text,
        count=1,
        flags=re.MULTILINE,
    )
    if new_yml != yml_text:
        _write_lf(yml_file, new_yml)
        changed.append("ios/project.yml")

    # 3. web/package.json
    pkg_file = root / "web" / "package.json"
    pkg_text = pkg_file.read_text(encoding="utf-8")
    new_pkg = re.sub(
        r'^(\s*"version"\s*:\s*")([^"]+)(")',
        rf'\g<1>{version}\g<3>',
        pkg_text,
        count=1,
        flags=re.MULTILINE,
    )
    if new_pkg != pkg_text:
        _write_lf(pkg_file, new_pkg)
        changed.append("web/package.json")

    # 4. README.md
    readme_file = root / "README.md"
    readme_text = readme_file.read_text(encoding="utf-8")
    new_readme = re.sub(
        r'^(>\s*当前版本：\*\*v)([^\*]+)(\*\*\s*\|)',
        rf'\g<1>{version}\g<3>',
        readme_text,
        count=1,
        flags=re.MULTILINE,
    )
    if new_readme != readme_text:
        _write_lf(readme_file, new_readme)
        changed.append("README.md")

    return changed


def check_all(root: pathlib.Path = ROOT) -> list[str]:
    version = read_version_file(root)
    errors: list[str] = []

    checks = [
        (root / "internal" / "version" / "version.go", r'^var\s+Version\s*=\s*"([^"]+)"', "internal/version/version.go"),
        (root / "ios" / "project.yml", r'^\s*MARKETING_VERSION:\s*"([^"]+)"', "ios/project.yml"),
        (root / "README.md", r'^>\s*当前版本：\*\*v([^\*]+)\*\*', "README.md"),
    ]
    for path, pattern, label in checks:
        text = path.read_text(encoding="utf-8")
        m = re.search(pattern, text, flags=re.MULTILINE)
        if not m:
            errors.append(f"{label}: version pattern not found")
        elif m.group(1) != version:
            errors.append(f"{label}: expected {version!r}, found {m.group(1)!r}")

    pkg_data = json.loads((root / "web" / "package.json").read_text(encoding="utf-8"))
    pkg_ver = pkg_data.get("version")
    if pkg_ver != version:
        errors.append(f"web/package.json: expected {version!r}, found {pkg_ver!r}")

    changelog_text = (root / "CHANGELOG.md").read_text(encoding="utf-8")
    if not re.search(rf"^##\s+\[{re.escape(version)}\]", changelog_text, flags=re.MULTILINE):
        errors.append(f"CHANGELOG.md: missing heading '## [{version}]'")

    return errors


def init_changelog_entry(version: str, prev_version: str, root: pathlib.Path = ROOT) -> bool:
    cl_path = root / "CHANGELOG.md"
    text = cl_path.read_text(encoding="utf-8").replace("\r\n", "\n")
    if re.search(rf"^##\s+\[{re.escape(version)}\]", text, flags=re.MULTILINE):
        return False

    commits: list[str] = []
    try:
        base_rev = ""
        res = subprocess.run(
            ["git", "-C", str(root), "log", "-n", "1", "--format=%H", "-S", prev_version, "--", "CHANGELOG.md"],
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
        )
        if res.returncode == 0 and res.stdout.strip():
            base_rev = res.stdout.strip()
        log_cmd = ["git", "-C", str(root), "log", "--no-merges", "--pretty=format:%s"]
        if base_rev:
            log_cmd.append(f"{base_rev}..HEAD")
        else:
            log_cmd.extend(["-n", "15"])
        log_res = subprocess.run(log_cmd, capture_output=True, text=True, encoding="utf-8", errors="replace")
        if log_res.returncode == 0:
            seen: set[str] = set()
            for line in log_res.stdout.splitlines():
                subj = line.strip()
                if subj and subj not in seen:
                    seen.add(subj)
                    commits.append(f"- {subj}")
                    if len(commits) >= 15:
                        break
    except OSError:
        pass

    bullets = "\n".join(commits) if commits else "- 体验优化与问题修复"
    today = _dt.date.today().isoformat()
    entry = f"## [{version}] - {today}\n\n### 变更摘要\n\n{bullets}\n\n"

    marker = re.search(r"^##\s+\[", text, flags=re.MULTILINE)
    if marker:
        idx = marker.start()
        updated = text[:idx] + entry + text[idx:]
    else:
        updated = text.rstrip() + "\n\n" + entry
    _write_lf(cl_path, updated)
    return True


def main() -> int:
    parser = argparse.ArgumentParser(description="Manage repository semantic version from root VERSION.")
    parser.add_argument("target", nargs="?", help="patch | minor | major | X.Y.Z")
    parser.add_argument("--sync", action="store_true", help="Sync all target files to current VERSION")
    parser.add_argument("--check", action="store_true", help="Verify all files and CHANGELOG.md match VERSION")
    parser.add_argument(
        "--init-changelog",
        action="store_true",
        help="Scaffold a new CHANGELOG.md heading if missing for the target version",
    )
    args = parser.parse_args()

    if args.check:
        errors = check_all()
        if errors:
            for err in errors:
                print(f"ERROR: {err}", file=sys.stderr)
            return 1
        print(f"OK: all files and CHANGELOG.md match VERSION ({read_version_file()})")
        return 0

    current = read_version_file()
    if args.sync and not args.target:
        changed = sync_all(current, write_version_file=False)
        if args.init_changelog and init_changelog_entry(current, current):
            changed.append("CHANGELOG.md")
        print(f"Synced to {current}: {', '.join(changed) if changed else 'no file changes needed'}")
        return 0

    if not args.target:
        print(current)
        return 0

    next_ver = compute_next_version(current, args.target)
    changed = sync_all(next_ver, write_version_file=True)
    if args.init_changelog and init_changelog_entry(next_ver, current):
        changed.append("CHANGELOG.md")
    print(f"Version {current} -> {next_ver}: updated {', '.join(changed) if changed else 'nothing'}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
