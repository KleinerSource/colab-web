# Repository Engineering & Release Rules

## Single Source of Truth Versioning
- Root `VERSION` (`X.Y.Z`) is the sole canonical version source across Go backend (`internal/version/version.go`), iOS (`ios/project.yml` -> `MARKETING_VERSION`), Web (`web/package.json` -> `__APP_VERSION__`), CI (`.github/workflows/ios-unsigned-ipa.yml`), and `README.md`.
- Never manually edit version strings in individual target files; always update via `python scripts/bump_version.py <patch|minor|major|X.Y.Z>` or `python scripts/bump_version.py --sync`.

## Automatic Version & Changelog Maintenance
- Before finishing any user-facing feature batch, UI overhaul, bugfix milestone, or release preparation when commits or changes have accumulated since the latest `CHANGELOG.md` version:
  1. Run `python scripts/bump_version.py patch --init-changelog` (or `minor` for major feature milestones, or update the unreleased bump if `VERSION` was already bumped in the current dirty/unreleased batch).
  2. Summarize the user-facing additions, UX optimizations, and bugfixes concisely in `CHANGELOG.md` under `## [<version>] - YYYY-MM-DD`.
  3. Verify full alignment with `python scripts/bump_version.py --check` (must exit `0`).
- Do not create git commits or push to remotes unless the user explicitly asks.
