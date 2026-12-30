# flowd — Thermo-Nuclear Code Quality Audit

**Date:** 2026-07-09 · **Scope:** entire repo (Go daemon/CLI, Svelte dashboard, nvim plugin, build system) · **Bar:** structural regressions, performance bugs, correctness bugs, abstraction quality.

Every finding below marked **[FIXED]** was changed in this audit and verified with `go vet`, `go test ./...`, `pnpm run build`, and live smoke tests against a real DB. Findings marked **[NOTE]** are documented but deliberately not changed (low risk / needs a product decision).

---

## 1. Critical bugs (found & fixed)

### 1.1 SQLite DSN silently ignored — DB never ran in WAL mode **[FIXED]**

`internal/fw/db.go` used **mattn/go-sqlite3** DSN syntax with the **modernc.org/sqlite** driver:

```
?_journal_mode=WAL&_busy_timeout=5000&_loc=UTC     ← silently ignored by modernc
```

Verified empirically: the DB was running with `journal_mode=delete` and `busy_timeout=0`.

Consequences before the fix:
- **No WAL.** Every `fw dashboard` / `fw status` / `fw summary` invocation while the daemon was mid-write could fail instantly with `database is locked` (busy_timeout = 0, no retry).
- `PRAGMA wal_checkpoint(TRUNCATE)` calls in the daemon and `PruneEvents` were silent no-ops.
- The `.gitignore` entries for `flowd.db-wal` / `flowd.db-shm` guarded files that never existed.

Fix: `?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)`. Verified post-fix: `PRAGMA journal_mode` → `wal`, `busy_timeout` → `5000`.

(`_loc=UTC` was dropped entirely — it was never honored, and correctness never depended on it: timestamps are stored as UTC `time.Time` and read back through `parseDBTime`.)

### 1.2 Dashboard frontend build broken — undefined `periodLabel` **[FIXED]**

Commit `482bbfa` ("rename view to periodLabel") renamed three **usages** in `dashboard/src/App.svelte` but never renamed the **declaration** (`let view = $state(...)`). Result: `pnpm run build` failed with a reference error, meaning **the embedded dashboard could not be regenerated at all** — the committed `internal/fw/static/dashboard.html` was a stale artifact from before the rename.

Fix: completed the rename (`view` → `period` state, `periodLabel` derived). Build verified: 122.9 kB single-file output, `__FLOWD_PAYLOAD_JSON__` placeholder intact, embedded artifact regenerated.

### 1.3 AI session ingestion silently dropped data — `bufio.Scanner: token too long` **[FIXED]**

`internal/ai_sessions/service.go` scanned JSONL transcripts with a `bufio.Scanner` capped at 1 MB per line. pi sessions embedding images/large tool output exceed that. On the first oversized line the Scanner **aborts the entire file**, silently discarding every subsequent message.

Measured on this machine: **2,061 messages (≈4%) were being lost** (50,212 rows ingested before the fix vs 52,273 after).

Fix: replaced `bufio.Scanner` with `bufio.Reader.ReadBytes('\n')`, which has no token limit and never aborts the file. Zero warnings on re-ingest.

---

## 2. Performance bugs (found & fixed)

### 2.1 Full re-read of every AI transcript every 30 minutes **[FIXED]**

The ingestion watermark was **line-count based**, so knowing where to resume still required reading and splitting every byte of every `.jsonl` file — hundreds of files, tens of MB — on every 30-minute daemon sync and every `fw scan-ai`.

Fix: store `file_size` alongside the watermark (schema + `ALTER TABLE` migration for existing DBs). Transcripts are append-only, so an unchanged size ⇒ no new lines ⇒ the file is skipped without being opened.

Measured: warm re-sync went from **1.8 s → 16 ms** (~110× faster). This runs inside the daemon every 30 minutes for the life of the process.

### 2.2 Double scan of every transcript file **[FIXED]**

`processFile` read line 1 (for pi's session cwd), then **seeked back to 0 and re-scanned the whole file** with a second scanner. The cwd extraction now happens inline at `currentOffset == 1` in the single pass. Removed the seek, the second scanner, and a defensive byte-copy.

### 2.3 Row-by-row autocommit inserts during ingestion **[FIXED]**

`saveStats` executed each `INSERT` as its own implicit transaction — thousands of fsync-bound commits on first import. Now one transaction per file, committed together with the watermark update. This is both faster and **more atomic**: stats and watermark can no longer diverge on a mid-file crash.

### 2.4 `fw dashboard` ran 12 overlapping DB queries **[FIXED]**

`cmdDashboard` looped over 6 periods (`today`…`all`) issuing `LoadBlocks` + `loadAIRows` per period. Every period is a strict sub-range of `all`, so the same rows were loaded, parsed, and JSON-unmarshalled up to 6 times.

Fix: load `all` once, slice in memory with a small generic `filterRange` helper. 12 queries → 2, with identical output (block timestamps are absolute instants; UTC-vs-local comparison is safe).

### 2.5 One redundant subprocess per poll tick **[FIXED]**

The tracker ran `tmux list-sessions` (`TmuxRunning()`) before every poll, then `tmux list-clients` inside the poll — but `AttachedSession()` already returns `""` when the server is gone. The per-tick check was pure overhead: **1 of ~3 subprocesses per 3-second tick eliminated** for the life of the daemon.

Also reordered `ScreenClosed()` (an `ioreg` subprocess on macOS) to run **after** the session check, so it no longer fires when tmux is detached or absent.

### 2.6 Unbounded standup cache growth in the daemon **[FIXED]**

`standupCache` was a `map[string]*Standup` keyed by a hash that includes a 30-minute time bucket — so a long-running daemon accumulated ~48 new entries per active day, forever. Replaced with a single-entry cache (`lastKey` + `lastValue`); the access pattern only ever needs the most recent standup.

### 2.7 `aggregateAISessions` O(tools × sessions) scan **[FIXED]**

For each tool, the code iterated the **entire** sessions map, filtering by tool. Now sessions are grouped per tool during the first pass (`sessionOrder`), making assembly linear and the iteration order deterministic (map-range order was previously nondeterministic; sessions were re-sorted afterwards, so output was stable, but the scan was still wasted work).

### 2.8 `BuildBlock` buffered all events before processing **[FIXED]**

Events were scanned into a `[]ev` slice, then iterated — including a `value` column that was fetched and never used. Now streams directly from `rows.Next()` and selects only the two columns it reads.

### 2.9 `filepath.Walk` → `filepath.WalkDir` **[FIXED]**

`Walk` stats every entry; `WalkDir` avoids the per-entry `os.Stat`. Matters for `~/.claude/projects` trees with hundreds of files.

---

## 3. Other bugs (found & fixed)

### 3.1 Self-update overwrote the running binary in place **[FIXED]**

`fw update` downloaded to `$TMPDIR` and **copied over** the live executable (`O_TRUNC` + write). Writing into a running binary's inode can crash the process, and on macOS invalidates the code signature of a partially-written file. It also risked a half-written binary on failure (the code did remove it, but only when the copy itself errored).

Fix: download into the **same directory** as the target and `os.Rename` — atomic on the same filesystem, never leaves a torn executable. Falls back to `$TMPDIR` + `sudo mv` when the target dir isn't writable. The `copyFile`/`replaceBinary` helpers (one of which was an identity wrapper) were deleted.

### 3.2 Standup could attribute commits to the wrong repo **[FIXED]**

`commitsForBlocks` resolved the repo root from `b.Project` — which is the block's **top cwd overall**, not necessarily a cwd inside the repo being summarised. A block spanning two repos could list repo A's commits under repo B's heading. Now guarded: the resolved root's base name must match the repo being summarised.

### 3.3 `repoSet` string-concat pseudo-set in `BuildBlock` **[FIXED]**

Repo→cwd association was encoded as `repo + "\x00" + cwd` keys in a `map[string]struct{}`, then split back apart, collected into `map[string][]string` — of which **only element `[0]` was ever used** (nondeterministically, per map order). Replaced with a plain `map[string]string` (repo → any cwd inside it). Same behavior, three data structures and a string-splitting round-trip deleted.

### 3.4 gofmt violations in 9 files **[FIXED]**

`ai_sessions.go, block.go, block_test.go, config.go, dashboard.go, init.go, standup.go, tmux.go, track.go` all failed `gofmt -l` (manual column alignment inside function bodies, which gofmt does not support). Entire tree now gofmt-clean; `go vet` clean.

---

## 4. Structure & modularity

### 4.1 Layout verdict: sound

```
cmd/fw            5 LOC entrypoint → internal/fw.Run()
internal/fw       daemon, tracker, blocks, journal, git, dashboard build, CLI
internal/ai_sessions  transcript ingestion (Processor interface: pi, claude)
dashboard/        Svelte 5 + Vite → single-file HTML, embedded via go:embed
plugin/flowd.lua  nvim filetype reporter (synced copy embedded in binary)
```

No file exceeds 500 lines (largest: `dashboard.go` at ~470). Frontend components are all < 170 lines. No 1k-line threshold concerns anywhere. The `Processor` interface in `ai_sessions` is a genuinely earned abstraction (two real implementations, third trivially addable). The event → block → journal → dashboard pipeline is a clean layered design and each layer is separately testable.

### 4.2 Boundary fixes applied

- **`hasGitRemote` lived in `dashboard.go`** but is git/daemon logic — moved to `git.go` and reduced to a two-line expression over the canonical runner. **[FIXED]**
- **`git.go` had two competing subprocess styles**: the "canonical" `runGit` (no timeout) plus four bespoke `exec.CommandContext` call sites each re-implementing the 5-second timeout. Extracted `gitQuery(dir, args...)` — one timeout, one error convention — and collapsed `RepoRoot`, `CurrentBranch`, `RecentCommits`, `DiffStat`, `hasGitRemote` onto it. Net deletion of ~30 lines of duplicated ceremony. **[FIXED]**
- **Dead export `ai_sessions.GetProcessors()`** — no callers. Deleted. **[FIXED]**

### 4.3 Remaining notes (no change made)

- **[NOTE]** `classifyCommand`'s `"runtime"` case list (track.go) and the `interpreters` map (proctree.go) overlap but are separately maintained (`perl` is an interpreter but not a "runtime"; `go`/`cargo` are runtimes but not interpreters). They encode different questions ("what category is this?" vs "could an AI CLI hide beneath this?"), so merging them would be false unification — but a cross-reference comment would help future editors.
- **[NOTE]** The `ai_sessions` package's tables are created by `fw`'s schema (`db.go`). Acceptable coupling for a two-package app; if a third consumer appears, ownership of the watermark/raw tables should move into `ai_sessions`.
- **[NOTE]** `ai_sessions_watermark.tool` column actually stores `tool + "\x00" + filepath`. Works, but the name lies. Renaming the column requires a table rebuild in SQLite; not worth it now — documented here instead.
- **[NOTE]** `buildHeatmap` overloads `hourBucket.Hour` to mean "half-hour bucket index 0–47" for the today view, and the frontend compensates (`Math.floor(c.hour / 2)`). It works and is commented on both sides, but if this struct grows again, split the today/week payloads properly.

---

## 5. Correctness notes (reviewed, judged OK or left deliberately)

- **`QueryStreak`** — traced the today-may-be-missing edge case; logic is correct (first-row grace for an unfinished day, strict consecutive matching after).
- **`dayFromHeading`** — year-0 parse trick for intra-month ordering is correct, including Feb 29 (year 0 is a leap year in Go's proleptic calendar); commented in-source.
- **`rebuildMonthFile` / `splitIntoSections`** — regenerating only the current day and preserving other sections verbatim is the right call; covered by `journal_test.go`.
- **`LoadBlocks` legacy fallbacks** — the `if b.X == zero` column fallbacks look redundant but guard genuinely old rows with empty `data` JSON; keep until a data migration retires them.
- **[FIXED]** The scheduler's `blockStart` was only persisted when a block completed, so a daemon restart before the first-ever block forgot in-progress focus time. Now persisted at scheduler startup.
- **[FIXED]** `fw status` ignored `Scan` errors on the count queries — now surfaces them.
- **[FIXED]** PID file moved from world-writable `/tmp/fw.pid` to the user-owned data dir (`$XDG_DATA_HOME/flowd/fw.pid`, mode 0600). The legacy path is still read so `fw stop`/`fw status` work across an upgrade (verified live against a pre-upgrade daemon). The three copy-pasted read-pidfile/parse/signal-0 blocks in `start`/`stop`/`status` were collapsed into one `daemonPID()` helper.
- **[FIXED]** `fw update` now verifies a SHA256 sidecar (`fw-<os>-<arch>.sha256`) published by the release workflow; releases predating checksums are skipped with a notice. `install.sh` performs the same verification.
- **[NOTE]** `WriteReadme` regenerates the journal README from *this machine's* DB only; on multi-machine journals the last pusher wins. By design per docs, but worth knowing.
- **[FIXED]** `RunSync` now takes a context and stops between files on cancellation, so daemon shutdown is never blocked by a sync in progress.

---

## 6. Frontend review (Svelte 5 / TypeScript)

- Components are small, typed, and rune-idiomatic (`$props`, `$state`, `$derived`, `$effect`). No `any`-laundering; `RawPayload` → `transform()` → typed `Data` is a clean boundary that also centralizes all null/absence handling in one place — good design.
- `transform` recomputes on every period switch; payload sizes make this irrelevant (< 1 ms).
- Build pipeline (`vite-plugin-singlefile` → `mv index.html dashboard.html` → `go:embed`) is simple and self-contained. The Go side validates the `__FLOWD_PAYLOAD_JSON__` placeholder before substituting — good defensive check.
- **[ADDRESSED]** `internal/fw/static/dashboard.html` is a committed build artifact — a deliberate trade-off (Go-only builds work without node). The release workflow refreshes it automatically, and a new `ci.yml` now compiles the dashboard on every push/PR, so bug-1.2-style silent frontend breakage can no longer land on main.
- **[NOTE]** Google Fonts are loaded from the network in an otherwise local-first, offline-capable HTML file. Falls back gracefully; inline the fonts if offline purity matters.

## 7. nvim plugin & docs

- `plugin/flowd.lua` and the embedded `internal/fw/lua/flowd.lua` are byte-identical (verified) — the `make sync-plugin` contract holds.
- ADRs (`docs/adr/`) accurately describe the process-tree AI detection, plugin file contract, and embedded-dashboard decisions; `CONTEXT.md`'s vocabulary matches the code (`Block`, `Event`, `Roll-up`, etc.). Documentation quality is genuinely above average.

---

## 8. Verification matrix

| Check | Result |
|---|---|
| `gofmt -l .` | clean (was: 9 files failing) |
| `go vet ./...` | clean |
| `go test ./...` | all pass |
| `go build ./...` | ok |
| `pnpm run build` (dashboard) | ok (was: **broken**, undefined `periodLabel`) |
| WAL mode live check | `journal_mode=wal`, `busy_timeout=5000` (was: `delete` / `0`) |
| AI ingest, cold | 52,273 rows, 0 warnings (was: 50,212 rows + token-too-long aborts) |
| AI ingest, warm | 16 ms (was: 1.8 s) |
| `fw dashboard --no-open` smoke | renders, payload injected |
| `fw status` / migration on fresh DB | ok, `file_size` column present |
| `install.sh` | `bash -n` clean, checksum verification added |
| Legacy pidfile fallback | verified against live pre-upgrade daemon |

## 9. Files changed in this audit

```
.github/workflows/ci.yml       NEW: gofmt/vet/test/build + dashboard compile on push/PR
.github/workflows/release.yml  sha256 sidecar per release binary
install.sh                     checksum verification
internal/fw/daemon.go          pidfile → user data dir (+legacy fallback), daemonPID() helper,
                               blockStart persisted at startup, status error handling
internal/fw/config.go          shared XDG-aware dataDir()
internal/fw/nvim.go            nvimStateDir reuses dataDir()
internal/fw/db.go              DSN fix, file_size column + migration
internal/ai_sessions/service.go  single-pass read, size-skip, per-file tx, ReadBytes, WalkDir,
                               context-cancellable RunSync
internal/ai_sessions/ai_sessions.go  dead export removed
internal/fw/commands.go        dashboard: load-once + filterRange
internal/fw/standup.go         single-entry cache, repo-match guard
internal/fw/block.go           streamed events, repoCwd map
internal/fw/dashboard.go       hasGitRemote moved out, linear session grouping
internal/fw/git.go             gitQuery canonical runner, hasGitRemote home
internal/fw/update.go          atomic rename replace, wrappers deleted, sha256 verification
internal/fw/track.go           per-tick TmuxRunning removed, ScreenClosed reordered
dashboard/src/App.svelte       periodLabel fix (completes commit 482bbfa)
internal/fw/static/dashboard.html  regenerated from fixed source
+ gofmt across 9 files
```

**Verdict:** architecture is healthy and honestly sized; the serious problems were three latent correctness bugs (DSN, frontend build, transcript truncation) and a cluster of daemon-lifetime performance leaks — all fixed and verified above. A follow-up production-hardening pass added CI, release checksums, a user-owned pidfile, and shutdown-safe ingestion; the two remaining `[NOTE]` items (multi-machine README ownership, watermark column name) are documented design trade-offs.

> **Upgrade note:** a daemon started from a pre-fix binary still holds the DB in delete-journal mode. After installing the new build, run `fw stop && fw start` to pick up WAL mode and the new pid file location.
