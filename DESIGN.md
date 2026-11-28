# DESIGN.md — meatproxy architecture

## Goals

1. Find old coding-harness sessions by keyword, fast.
2. Bind each feature to one git worktree and one session, creating or reusing both automatically.
3. Keep subprocesses and local state bounded: no rogue processes, no unbounded disk growth.

Non-goals for v0: other harnesses, config files, worktree cleanup/merge, token-level search excerpts.

## Shape

```
main.go ──► indexer ──► oc ──► execx ──► opencode CLI
    │           │                          └──► git
    ├──► db (SQLite + FTS5)
    ├──► worktree
    └──► ui / logx
```

`internal/harness` defines the provider interface and registry. `internal/oc`, `internal/claude`, and `internal/codex` implement it and register on init. `internal/db` stores a `harness` discriminator on sessions and features, so adding another harness needs no schema rewrite.

- OpenCode is **scoped**: `session list` runs per project directory.
- Claude and Codex are **global**: their local JSONL transcripts are scanned once (`~/.claude/projects/**`, `~/.codex/sessions/**`), with `MEATPROXY_CLAUDE_DIR` / `MEATPROXY_CODEX_DIR` overrides for tests. Titles come from the first user prompt; body text from user/assistant messages.

New sessions use the default harness from `~/.meatproxy/config.json` (set via `meatproxy set`, `all` resets to OpenCode) or `--harness`. Existing sessions always resume in their recorded harness; `--harness` on `open` overrides that for one invocation. `list` searches all harnesses unless `--harness` filters it.

## Data model (`~/.meatproxy/meatproxy.db`)

- `sessions`: `oc_id`, `harness`, `title`, `project_dir`, created/updated (unix millis), `content_indexed`. Unique on `(harness, oc_id)`. Title sync writes the FTS title row immediately so sessions are searchable before body indexing finishes.
- `sessions_fts`: FTS5 virtual table (`title`, `body`), rowid = `sessions.id`. Body is the concatenation of user prompts and assistant text parts from `opencode session export` (reasoning parts skipped).
- `features`: `(slug, repo_root)` → worktree path, harness, linked `oc_session_id` (schema v4 adds `harness`). A legacy empty `branch` column is kept (schema v3) so older binaries can still read the table.
- `schema_migrations`: versioned, append-only migrations; applied on every open.

SQLite runs in WAL mode with a busy timeout so the index worker writes while commands read.

## Session discovery

`meatproxy list/open` runs `syncAndIndex`:
1. **Title sync (inline):** `opencode session list --format json` in cwd, git root, parent workspace, and every registered feature worktree. OpenCode scopes sessions per project directory, so multiple scopes are necessary. Upserts by `(harness, oc_id)`; still ~100ms total.
2. **Content indexing (detached):** `EnsureContent` spawns `meatproxy __index-worker` with its own process group and releases it immediately. The worker takes a non-blocking flock on `index.lock`, indexes up to 50 pending sessions per pass under a 5-minute deadline, then exits. A second worker exits immediately; WAL prevents read contention. Failures log and mark sessions indexed (no infinite retry).
3. **`--deep`:** runs the same worker loop inline and blocks — the only explicit wait.

Search: FTS5 prefix query, all keywords ANDed, newest-first ordering. No keywords lists recent sessions. Unindexed sessions are still discoverable by title and marked `(title-only)`.

## Worktree flow

`meatproxy new <feature>`:
- slugify name (`.worktrees/<slug>` path);
- ensure `.git/info/exclude` contains `.worktrees/` (never modify `.gitignore`);
- `git worktree add --detach` at the current HEAD — no branch is created;
- upsert feature mapping and launch a fresh `opencode` TUI in the worktree; after it exits, link the newest session found there (best effort). If the feature already has a session, `new` errors and points to `open`.

`meatproxy open <keywords>` resumes in the session's recorded `project_dir` — for feature sessions that is the worktree path. Returning to a feature always goes through `open`; `new` never resumes. The Go process execs the TUI; the calling shell's cwd is unchanged.

Outside a git repo, `new` skips worktree creation and runs a session in the current directory, tracking the feature there so a rerun resumes the same session. `list` and `open` work outside repos too (they search sessions synced from the current directory).

## Install and local state

Requires Go 1.26+ and `opencode` on `PATH` (no cgo toolchain). The module path is `github.com/jan25/meatproxy`, so `go install github.com/jan25/meatproxy@latest` works from anywhere. `install.sh` can be piped from GitHub raw: it detects that no local source is present and installs the published module, then builds into the first writable standard PATH directory (`/usr/local/bin`, `/opt/homebrew/bin`, `~/.local/bin`, `~/go/bin`), refreshes `~/go/bin/meatproxy` so older installs get the new binary, and symlinks `mp` next to the binary so it works without shell config, and adds `alias mp='meatproxy'` to the primary shell rc file if no `mp` alias exists in any common config. `MEATPROXY_INSTALL_DIR` overrides the target.

| Path | Contents |
|---|---|
| `~/.meatproxy/meatproxy.db` | sessions, FTS5 index, feature↔worktree↔session map |
| `~/.meatproxy/logs/meatproxy-YYYYMMDD.log` | command log (subprocess calls, timings, errors) |
| `~/.meatproxy/logs/index-worker-YYYYMMDD.log` | background indexer log |
| `~/.meatproxy/index.lock` | flock preventing concurrent index workers |

`meatproxy update` downloads the published `install.sh` (URL overridable with `MEATPROXY_INSTALL_URL`) and runs it from a temporary directory with a 5-minute timeout, so the CLI is refreshed from GitHub rather than a local checkout.

Logs older than 7 days, or oldest-first beyond 50MB total, are pruned on every start.

## Boundaries and safety

- `internal/execx` is the only place captured subprocesses are started: `context` timeouts (15s list, 60s export, 30s git), `Setpgid` + process-group kill on timeout, 1MB tail caps on stdout/stderr, and timed log entries. This is the defense against rogue processes.
- The TUI is deliberately outside `execx`: it owns the terminal with inherited stdio and no timeout.
- Logs: daily files in `~/.meatproxy/logs/`, `MEATPROXY_LOG` level control, pruned to 7 days / 50MB at startup.
- `~/.meatproxy` is user state; code and tests must never bulk-delete it.

## Known gaps / next work

- Claude provider (list/export/resume/launch) and generic provider interface.
- Cross-project discovery without multiple directory scopes (needs a harness CLI that lists all projects).
- Worse-case recall: FTS indexes full text but returns no snippets; results are session-level only.
- No config file; all defaults are constants in package code.
- `new` session linking is a heuristic (newest session in worktree after TUI exits); explicit session handoff would be more robust.
