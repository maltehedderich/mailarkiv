# Phase 0 Research: Know the Archive Can Be Recovered

**Feature**: [spec.md](spec.md) | **Date**: 2026-12-21

This document resolves the technical choices for backup, restore, archive health counts, integrity checking, restart units, release archives, and 5,000,000-message sizing validation. Every decision uses existing dependencies and adheres to [the engineering constitution](../../.specify/memory/constitution.md) and [`internal/testkit/archtest/archtest_test.go`](../../internal/testkit/archtest/archtest_test.go).

---

## 1. Backup Archive Format & Streaming Layout

**Decision**: Write an uncompressed POSIX PAX tar archive (`archive/tar`, `tar.FormatPAX`) with a strict four-part sequential layout:

1. `backup-header.json` — leading format identifier (`"format": "mailarkiv-backup"`, `"format_version": 1`, `"mailarkiv_version"`, `"catalog_schema_version"`, `"created_at"`).
2. `blobs/<h[0:2]>/<h[2:4]>/<hash>` — every verified original referenced by the catalog snapshot, ordered by `content_hash ASC`.
3. `catalog.db` — point-in-time SQLite catalog copy with ephemeral tables stripped.
4. `backup-complete.json` — trailing completion record holding `header_sha256`, `catalog_sha256`, `catalog_size`, `messages_in_catalog`, `originals_included`, `originals_omitted`, `omitted_by_reason`, `originals_digest` (SHA-256 of `<hash> <size>\n` for every included blob in archive order), `completed_at`, `format`, `format_version`, and `mailarkiv_version`.

All tar entries are regular files (`tar.TypeReg`), mode `0o600`, UID/GID `0`, empty owner/group names (no host user metadata leaks), and UTC timestamps.

**Rationale**:
- **Single-pass streaming**: Placing `backup-header.json` first lets `mailarkiv restore` (`--input` or `--stdin`) refuse non-MailArkiv files, compressed files, and newer format versions before creating the target directory or writing any original. Placing `backup-complete.json` last guarantees that any backup cut short by `ENOSPC`, `EPIPE`, Ctrl-C, `SIGTERM`, or `SIGKILL` lacks the completion record and is rejected by `mailarkiv restore`.
- **Standard `tar` compatibility**: Storing originals at `blobs/ab/cd/<hash>` lets operators inspect archives with `tar -tf` or extract one original with `tar -xf backup.tar blobs/ab/cd/<hash>` without MailArkiv installed.
- **PAX over USTAR**: A 5,000,000-message `catalog.db` can exceed USTAR's 8 GiB single-file limit; PAX handles arbitrary file sizes and is supported natively by GNU `tar` and `bsdtar`.
- **End-to-end integrity in O(1) memory**: `originals_digest` cryptographically binds the exact ordered set of included blobs and sizes; `header_sha256` and `catalog_sha256` bind the header and catalog; every blob's content is checked against its SHA-256 path name. Any dropped, added, reordered, duplicated, or bit-flipped entry fails restore. Recording `omitted_by_reason` counts instead of listing omitted IDs inside `backup-complete.json` keeps the completion record bounded to a few hundred bytes even if millions of originals are missing.
- **`content_hash ASC` order**: Walks the 65,536 `blobs/ab/cd/` leaf directories in sorted order for maximum filesystem dentry and inode cache locality at 5,000,000 messages.

**Alternatives considered**:
- **ZIP archive** (like export's ADR 0012): Rejected because ZIP requires a trailing central directory that breaks single-pass sequential streaming on `--stdin`, and operators expect `tar` for Unix backup pipes (`mailarkiv backup --stdout | zstd | ssh ...`).
- **USTAR tar**: Rejected because `catalog.db` at 5,000,000 messages can approach or exceed 8 GiB.
- **Listing all omitted message IDs in `backup-complete.json`**: Rejected because an archive with an emptied `blobs/` directory would generate hundreds of megabytes of JSON; `catalog.db` plus Check integrity already identifies every missing message after restore, and the backup report prints the first 1,000 omitted IDs with reasons.
- **Built-in compression or encryption**: Excluded by spec; operators pipe `--stdout` through `zstd`, `age`, or `ssh` and pipe back into `--stdin`.

---

## 2. Non-Mutating Catalog Snapshot & Read-Only Container Support

**Decision**:
1. Before taking a snapshot, validate `dataDir` ownership (same exact-UID check as `account`/`import`), absence of `.restore-in-progress`, and presence of `catalog.db`.
2. Open `catalog.db` with `mode=ro` (no `journal_mode`, no `query_only`, no migrations, `_pragma=busy_timeout(5000)`). Read `PRAGMA user_version` and refuse if greater than `sqlitedb.SchemaVersion()` without modifying `dataDir`.
3. Stage the snapshot inside `<data-dir>/tmp/` under a random name `backup-catalog-<hex>.db` while holding an exclusive flock on a matching lock file `backup-catalog-<hex>.lock` (or on the snapshot file itself). Point SQLite's sorter temp space to `<data-dir>/tmp` via `PRAGMA temp_store_directory`.
4. Run `VACUUM INTO '<snapPath>'` on the `mode=ro` connection.
5. Open `<snapPath>` exclusively with `journal_mode=DELETE`, `synchronous=OFF`, `foreign_keys=ON`, and `PRAGMA secure_delete = ON`, then delete ephemeral rows in one transaction via owning-module helpers:
   - `identity.ClearEphemeral(ctx, tx)` (`session`, `sign_in_failure`, `sign_in_block`)
   - `search.ClearIndexState(ctx, tx)` (`search_generation`, `search_rebuild`, `search_needs_rebuild` — deleting `search_generation` before `search_rebuild` to honor the foreign key, and guarding with `sqlite_master` existence checks so pre-0003 catalogs also succeed)
6. Update `archive.Recover()` (`removeTempFiles`) so `backup-*` files in `tmp/` that currently hold an active `LOCK_EX` are skipped if `serve` restarts mid-backup, while orphaned `backup-*` files from a killed backup (whose flock the OS released) are removed cleanly.

**Rationale**:
- **`modernc.org/sqlite v1.64.0` (SQLite 3.54.1) behavior verified**: `_sqlite3RunVacuum` starts a read transaction (`wrflag = 0`) on `main` when `VACUUM INTO` runs, so concurrent capture, IMAP collection, processing, search, rebuilds, and deletions in `serve` are never blocked. `_sqlite3RunVacuum` clears `SQLITE_OPEN_READONLY` on the destination file, so `mode=ro` works while `query_only(ON)` does not.
- **Read-only container compatibility (FR-002)**: The shipped container runs with `--read-only` and no `/tmp` tmpfs; `/data` is the only writable mount. Furthermore, `modernc.org/libc v1.80.1` snapshots `os.Environ()` once into `Xenviron` via `sync.Once`, so calling `os.Setenv("SQLITE_TMPDIR", ...)` after any SQLite call has no effect. Setting `PRAGMA temp_store_directory` updates `Xsqlite3_temp_directory`, which SQLite checks first, guaranteeing `VACUUM INTO` never attempts to write to read-only `/tmp` or `/var/tmp`.
- **Fallback for stopped crashed WAL**: If `serve` crashed while stopped and left `catalog.db-wal` without `-shm`, SQLite `mode=ro` can return `SQLITE_READONLY_CANTINIT`. In that specific case, backup reads page 1's `user_version` or copies `catalog.db` + `-wal` into `tmp/` to inspect `user_version` before refusing or snapshotting, still leaving the live `catalog.db` unmodified on a newer-schema refusal.
- **Zero leaked credentials in freelist pages**: `PRAGMA secure_delete = ON` zeroes deleted `session.token_hash` and `sign_in_failure.address_key` bytes in place in milliseconds without needing a second multi-GB `VACUUM`.
- **Module ownership (`archtest`)**: `internal/identity` and `internal/search` execute the `DELETE` statements on their own tables, keeping `internal/testkit/archtest` green without exceptions.

**Alternatives considered**:
- **Calling `sqlitedb.Open` from `backup`**: Rejected because `sqlitedb.Open` creates missing databases, switches `journal_mode`, and applies migrations, violating FR-004 ("without modifying the data directory").
- **Second full `VACUUM` after stripping ephemeral tables**: Rejected because at 5,000,000 messages it would rewrite 3–5 GB twice and double peak temp disk usage, whereas `PRAGMA secure_delete = ON` zeroes the few deleted pages in milliseconds.
- **SQLite Online Backup API (`sqlite3_backup_*`)**: Considered because it copies pages directly without sorter temp files; rejected as primary path because it copies WAL-mode pages and unused freelist space (requiring a subsequent `VACUUM` to compact and convert to standalone rollback mode anyway), whereas `VACUUM INTO` compacts and produces a clean standalone database in one pass.
- **Staging snapshot in `os.TempDir()` (`/tmp`)**: Rejected because `/tmp` is read-only in the shipped container setup (`--read-only` without `--tmpfs /tmp`).

---

## 3. Fast Single-Read Blob Verification During Backup & Omission Classification

**Decision**:
- For each row `(id, content_hash, size)` streamed from the snapshot catalog (ordered by `content_hash ASC`):
  - For originals up to a reusable buffer threshold (`256 KiB`, covering >95% of messages at the 7.9 KiB sizing average): read the file once into the reusable buffer (`io.ReadFull` / `Read` until EOF), verify regular file + SHA-256 == `content_hash` + length == `size`, then write directly from the buffer into `tar.Writer` with zero second disk read.
  - For originals larger than `256 KiB` (up to 150 MB `MaxSize`): read the open `*os.File` once to verify SHA-256 == `content_hash` and length == `size`, `Seek(0, io.SeekStart)`, and copy `io.LimitReader(file, size)` into `tar.Writer` while computing a second SHA-256 pass on the streamed bytes. If the second pass mismatches (file modified mid-stream), fail the backup immediately with exit code 1 (leaving no completion record).
- If opening the blob fails with `fs.ErrNotExist`, query the live catalog (`SELECT EXISTS(SELECT 1 FROM message WHERE id = ?)`) to classify the omission as `deleted_during_backup` (row gone) versus `missing` (row still present). Any other open/read failure, non-regular file, size mismatch, or SHA-256 mismatch classifies as `damaged`.
- On `--stdout`, ignore `SIGPIPE` (`signal.Ignore(syscall.SIGPIPE)`) so a broken pipe returns `EPIPE` from `Write`, letting backup remove its temporary snapshot from `<data-dir>/tmp/`, report the failure on stderr, and exit 1 cleanly.
- On `--output PATH`, pre-check with `os.Lstat` and symlink-resolved `insideDir(dataDir, path)`, open with `O_CREATE|O_EXCL|O_WRONLY` (`0o600`), and before printing the final report flush buffers, close `tar.Writer`, `file.Sync()`, `file.Close()`, and `syncDir(filepath.Dir(path))`.

**Rationale**:
- Avoiding a second read/seek on small originals halves file I/O at 5,000,000 messages, keeping backup comfortably under SC-006's 4-hour target.
- Checking the live catalog on `fs.ErrNotExist` distinguishes `deleted_during_backup` from `missing` accurately for FR-003 without locking capture or deletion.
- Handling `EPIPE` prevents leaking a multi-GB catalog snapshot in `<data-dir>/tmp/` when a downstream pipe command (`zstd`, `ssh`, `head`) exits early.

**Alternatives considered**:
- **Always hashing then seeking and re-reading every file**: Rejected because 5,000,000 double reads waste I/O budget on the 7.9 KiB average size.
- **Buffering arbitrary messages up to 150 MB in RAM**: Rejected to keep backup memory flat (< 32 MiB RSS) on 8 GiB hosts.

---

## 4. Restore Validation, Unfinished Marker, Duplicate Prevention & Durability Barrier

**Decision**:
- **Pre-flight before touching `DIR`**: Validate target `DIR` (`os.Lstat`: must not exist, or must be an existing empty directory owned by `os.Geteuid()` and not a symlink; if missing, parent must exist as a directory) AND read + validate `backup-header.json` from the tar stream (`--input` or `--stdin`) BEFORE creating `DIR`, chmodding it, or writing `.restore-in-progress`.
- **Unfinished-restore marker**: Define `archive.RestoreInProgressFile = ".restore-in-progress"` and `archive.CheckNotRestoring(dataDir)` in `internal/archive`. Immediately after pre-flight passes, create or `chmod 0o700` `DIR`, write `.restore-in-progress` (`0o600`) with a plain-text explanation, `Sync()` it, and `syncDir(DIR)` before unpacking any originals or `catalog.db`.
- **Enforcement across all commands**: `serve` (before `loadKey`/`takeLock`/`CheckStorage`/`sqlitedb.Open`, logging `startup failed`, `cause: "storage"`), `account create`, `account set-password`, `import`, `backup`, and `archive.CheckStorage` all call `archive.CheckNotRestoring(dataDir)` and refuse with exit 1.
- **Strict single-pass unpack**:
  - Phase order: `backup-header.json` → zero or more `blobs/ab/cd/<hash>` → `catalog.db` → `backup-complete.json` → EOF (no mid-block truncation via `tarStream` wrapper).
  - Accept only `tar.TypeReg` at exact canonical paths (`blobs/<h[0:2]>/<h[2:4]>/<hash>` where `<hash>` matches `^[0-9a-f]{64}$`, `catalog.db`, `backup-complete.json`). Reject path traversal, leading `/`, symlinks, hardlinks, directories, special files, and unexpected paths.
  - Open every destination file with `O_CREATE|O_EXCL|O_WRONLY` (`0o600`), rejecting duplicate entries in O(1) memory without holding a 5M-entry map in RAM.
  - Verify every blob's exact length and SHA-256 against its path hash while unpacking, update `originalsDigest`, verify `catalog.db` length and SHA-256, verify all fields of `backup-complete.json` (strict JSON `DisallowUnknownFields`), and verify `SELECT COUNT(*) FROM message` on the unpacked `catalog.db` (opened `mode=ro`) matches `messages_in_catalog`.
- **Durability barrier before finalizing**:
  - Sync `catalog.db`, then flush all restored files and directories to stable storage before removing `.restore-in-progress`:
    - Linux (`sync_linux.go`): `unix.Syncfs(dirFd)` (single batched kernel writeback + error reporting on Linux 5.8+, falling back to recursive file/dir `fsync` if `ENOSYS`/`EPERM`).
    - Non-Linux / macOS (`sync_other.go`): recursive `fsync` of restored files and directories.
  - Remove `.restore-in-progress` and `syncDir(DIR)`.
  - On any error, signal (`SIGINT`/`SIGTERM`), or crash before `.restore-in-progress` is removed, leave `.restore-in-progress` in place so `DIR` is visibly unfinished and unstartable.

**Rationale**:
- Because nothing treats `DIR` as usable until `.restore-in-progress` is unlinked, per-blob serial `fsync()` is unnecessary; batching writeback with `syncfs(2)` on Linux avoids 5,000,000 serial journal barriers (saving hours on ext4/xfs at 5M messages for SC-006) while preserving full crash consistency: any power loss before `unlink(".restore-in-progress")` leaves the marker intact, and any power loss after `syncfs` has all blobs and `catalog.db` already durable.
- Using `O_CREATE|O_EXCL` for duplicate detection eliminates a ~300 MB hash set at 5M messages.
- Opening the restored `catalog.db` with `mode=ro` to verify `COUNT(*)` keeps older release schemas completely untouched until the server starts and migrates them, and allows a backup whose `format_version` is supported but whose `catalog_schema_version` is newer to unpack and fail at server start with `startup failed`, `cause: "catalog"` (matching spec edge cases).

**Alternatives considered**:
- **Per-blob `fsync()` during restore**: Rejected because 5,000,000 serial `fsync()` barriers risk breaching the 4-hour SC-006 target on standard Linux filesystems without improving crash safety over a pre-finalize `syncfs` barrier guarded by `.restore-in-progress`.
- **In-memory `map[[32]byte]struct{}` for duplicate entry detection**: Rejected because `O_CREATE|O_EXCL` into a verified empty directory enforces uniqueness at zero memory cost.
- **Deleting `DIR` on restore failure**: Rejected because `DIR` may be a pre-created mount point or container volume that cannot be unlinked, and an abrupt `SIGKILL` or power loss cannot run cleanup anyway; the durable `.restore-in-progress` marker works identically across soft errors, kills, power loss, and volume mounts (FR-009).

---

## 5. Health Counts & Efficient `Indexed` Query

**Decision**:
- Extend `archive.ProcessingCounts` (or add `archive.HealthCounts`) in one read transaction on `db.Reader`:
  - `Captured`: `SELECT COUNT(*) FROM message` (pending deletions are already removed from `message` when deleted).
  - `Unreadable` & `ProcessedWithProblems`: existing `GROUP BY` query on partial index `message_with_problems`.
  - `NotProcessed`: existing query on partial index `message_not_processed`.
- Compute `Indexed` in `search.Module.Report(ctx)`:
  - Whenever `State.Search != SearchAvailable` (`SearchUnavailable` or `SearchNeedsRebuild`), set `Indexed = nil` (JSON `null`, UI displays `"Unknown"`).
  - When `State.Search == SearchAvailable`, pick the searched generation's `cursor`: `active` if present, else `building` (0 if no generation row yet).
  - Query `archive.CountIndexedThrough(ctx, cursor)` in one read transaction:
    - `reached`: `SELECT COUNT(*) FROM message WHERE processed_seq IS NOT NULL AND processed_seq <= ?` (covering scan on partial index `message_by_processed_seq`).
    - `unreadableReached`: `SELECT COUNT(*) FROM message WHERE processing_state IN ('processed_with_problems', 'unreadable') AND processing_state = 'unreadable' AND processed_seq <= ?` — wait: verify with SQLite's query planner that `WHERE processing_state IN ('processed_with_problems', 'unreadable')` uses `message_with_problems`, or simply iterate/filter `unreadable` rows (`SELECT COUNT(*) FROM message WHERE processing_state IN ('processed_with_problems', 'unreadable') AND processing_state = 'unreadable' AND processed_seq <= ?`, or `SELECT COUNT(*) FROM (SELECT processed_seq FROM message WHERE processing_state IN ('processed_with_problems', 'unreadable') AND processing_state = 'unreadable') WHERE processed_seq <= ?`, or check `EXPLAIN QUERY PLAN` in a test!). `Indexed = reached - unreadableReached`.
  - During `IndexingUpToDate` (when `Waiting == 0`), `Indexed` is even simpler: `reached == Captured - NotProcessed`, so `Indexed == Captured - NotProcessed - Unreadable`! Using the `cursor`-based subtraction `reached - unreadableReached` works identically whether up-to-date, catching up, building, or rebuilding while active!

**Rationale**:
- Reuses catalog indexing progress with no new RPC to `mailarkiv-search` (as specified under Scope).
- Avoids a 5,000,000-row table lookup of `processing_state` on every `/api/status` call by using the covering `message_by_processed_seq` index minus the small `unreadable` subset.

**Alternatives considered**:
- **Querying `mailarkiv-search` for its Tantivy `num_docs`**: Explicitly excluded by spec Scope ("comes from the catalog's indexing progress rather than adding a new search-process query").
- **Single query `SELECT COUNT(*) FROM message WHERE processed_seq IS NOT NULL AND processed_seq <= ? AND processing_state IN ('processed', 'processed_with_problems')`**: Rejected without subtraction because `message_by_processed_seq` does not cover `processing_state`, forcing 5M main-table lookups on every status refresh.

---

## 6. Integrity Check Engine, Concurrency & Unified `opstatus` Model

**Decision**:
- **Placement**: Implement the background check runner in `internal/archive/integrity.go` (method/component on `*archive.Archive`, owning `blobs/`, `message`, `problem_item`, and `openMatching`), wired to server shutdown via `serve.go`'s `tasks`/shutdown hook. State, deduplication, and logging live in `internal/opstatus`.
- **Check algorithm**:
  1. `StartIntegrityCheck()` atomically transitions `opstatus` to `IntegrityRunning` (returning `started = false` if already running, so at most one check runs at a time). Previous findings and `LastFinishedAt` remain visible while running.
  2. Inside the background goroutine (cancellable on server shutdown):
     - **Step A (Catalog consistency)**: Run `PRAGMA integrity_check(1)` and `PRAGMA foreign_key_check` on `db.Reader`. Any non-`"ok"` result, FK violation, or SQLite error flags `catalogDamaged = true`.
     - **Step B (Readable originals scan)**: Read initial `total = SELECT COUNT(*) FROM message` (if unreadable due to damaged catalog, record `catalogDamaged = true` and finish with that finding). Paginate `message` in keyset batches (`WHERE id > ? ORDER BY id ASC LIMIT 1000`) so WAL checkpointing is never blocked during a multi-hour scan. For each message:
       - Verify blob with single-read buffer (<= 256 KiB) or streaming SHA-256 against `content_hash` + `size` + regular file check.
       - On `fs.ErrNotExist` or error/mismatch: re-query `SELECT 1 FROM message WHERE id = ?`. If gone (`sql.ErrNoRows`), the message was deleted concurrently — skip without recording a finding (FR-014). Otherwise record `MissingOriginal` or `DamagedOriginal` with `{MessageID, CapturedAt, Size, ContentHash}`.
       - Update `opstatus` progress (`checked`, raising `total = checked` if captures grew the archive during the scan).
     - **Step C (Unreferenced walk & directory readability)**: Walk `blobs/` via `filepath.WalkDir`.
       - If reading `blobs/` or listing any subdirectory fails (`EACCES`, `EIO`, `ENOENT`, etc.): stop immediately via `opstatus.StopIntegrityCheck(cause, err)` with a closed PII-free cause (FR-017).
       - For each valid regular blob file (`validBlobPath`): run fast query `SELECT 1 FROM message WHERE content_hash = ?1 UNION ALL SELECT 1 FROM problem_item WHERE blob = ?1`.
       - Only when absent from both (rare): acquire `lockBlobs(LOCK_EX)` briefly, verify the blob file still exists on disk and re-run the same SQL check, then release `LOCK_EX`. This closes the microsecond race between concurrent capture's blob rename and SQLite commit with zero lock contention on healthy archives (FR-014).
     - **Step D (Publish & log)**: Call `opstatus.FinishIntegrityCheck(result)`, which filters out any `messageID` or `contentHash` deleted or re-imported while the check ran, replaces startup recovery's unreferenced list and earlier check findings, reconciles active runtime missing/damaged entries, caps displayed findings at 100 across all 4 kinds (priority: `catalog_damaged`, `missing_original`, `damaged_original`, `unreferenced_original`), updates exact per-kind totals, logs `"integrity check finished"` with exact counts + duration, and logs up to 1,000 `"integrity finding"` lines (plus `omitted_findings` if capped), with zero mail content, addresses, names, or file names (FR-016, FR-018).
- **Unified problem deduplication & resolution in `internal/opstatus`**:
  - Add `CatalogDamaged = Category{name: "catalog_damaged"}` and optional `CapturedAt *time.Time`, `Size *int64` to `FailureEvent`.
  - Track active unrestored missing and damaged `MessageID`s in two compact chunked bitsets (`map[int64][64]uint64`, 512 bytes per 4,096 IDs = ~625 KiB at 5,000,000 messages) so runtime reads (`OpenVerified`, `CheckStored`, `RecordDamaged`) and Check integrity never double-count the same message ID, and `ProblemCount()` stays O(1) and exact at millions of findings.
  - Cap displayed `unreferenced` originals at 100 while preserving exact `unreferencedTotal`.
  - On permanent deletion (`archive.DeleteMessage` / `archive.StartOperation(..., Delete, ...)` commit): call `status.ResolveDeletedMessages(ids)` to clear any active missing/damaged finding and runtime failure for those IDs immediately (FR-017, SC-004).
  - On matching re-import (`archive.capture` commit): call `status.ResolveRestoredOriginal(message.ID, contentHash, wasUnreferenced)` to clear any active missing/damaged or unreferenced finding immediately. Keep recording `Restored: true` when an import discovers a previously unnoticed missing/damaged original (preserving existing tests and silent-corruption visibility), while logging restoration without re-adding a problem count when it resolved an already-active finding.
- **HTTP & Frontend**:
  - Add `POST /api/integrity/check` (`access: signedIn`, CSRF-protected by existing `http.NewCrossOriginProtection`): returns `202` `{ "integrity": ... }` when started, `200` `{ "integrity": ... }` when already running.
  - Extend `GET /api/status` with `archive: { captured, indexed, unreadable }` (moving `unreadable` out of `processing`), `integrity: { state, checked, total, started_at, last_finished_at, stopped_at, stop_cause, counts }`, `unreferenced_total`, `missing_original_total`, `damaged_original_total`, and `captured_at`/`size` on missing/damaged failure items.
  - Unify status copy in `frontend/src/lib/status/categories.ts`: `"Missing original"`, `"Damaged original"`, `"Unreferenced original(s)"`, `"Catalog damaged"`, with FR-013 next steps, `<FullHash>` on missing/damaged items, and links to `/?open={id}` (opening `MessageSheet`, where Delete and History are available).
  - Auto-refresh `/status` every 1 s while `integrity.state === "running"` using SvelteKit `depends`/`invalidate` (matching `sources/+page.svelte`), announcing state changes in a visually hidden `role="status"` region without moving focus, and invalidating session data on completion so the nav badge updates.
  - Format the nav problem-count pill in `(app)/+layout.svelte` as `999+` above 999 while keeping exact counts in visually hidden screen-reader text and on Status.

**Rationale**:
- Chunked bitsets solve exact deduplication and live deletion/re-import clearing across 5,000,000 findings in < 1 MiB RAM without dropping accuracy beyond the first 100 displayed items.
- Keyset batch pagination prevents long-lived SQLite read transactions from stalling WAL checkpoints during a multi-hour integrity check.
- `lockBlobs(LOCK_EX)` only on candidate unreferenced blobs gives mathematically race-free concurrency with zero overhead on healthy blobs.
- Unifying missing/damaged/catalog-damaged directly through `opstatus` preserves existing log contracts, marker tests, and `crash_test.go`/`export_test.go` assertions while eliminating double-counting and broken history-only links.

**Alternatives considered**:
- **Single long-lived SQLite read transaction for the entire integrity check**: Rejected because holding a read tx open for up to 4 hours at 5M messages blocks WAL checkpointing and can fill the disk with `catalog.db-wal`.
- **Separate parallel problem list for check findings vs runtime failures**: Rejected because FR-013 and FR-016 explicitly require one unified category, one next step, and zero double-counting.
- **Unbounded in-memory slices for findings and unreferenced blobs**: Rejected because millions of findings would OOM the server or produce multi-hundred-MB `GET /api/status` responses.

---

## 7. Systemd Unit, Compose File & Multi-Arch Release Packaging

**Decision**:
- Ship `deploy/mailarkiv.service` and `deploy/compose.yaml` in the repository and attach them to every GitHub Release.
- **`deploy/mailarkiv.service`**:
  - `User=mailarkiv`, `Group=mailarkiv`, `ExecStart=/usr/local/bin/mailarkiv serve --data-dir /var/lib/mailarkiv --key-file /etc/mailarkiv/mailarkiv.key`.
  - `Restart=always`, `RestartSec=5s`, `TimeoutStopSec=15s` (restarts after any exit including SIGKILL or exit 0, stays stopped after `systemctl stop`).
  - Hardening: `ProtectSystem=strict`, `ProtectHome=true`, `ReadWritePaths=/var/lib/mailarkiv`, `PrivateTmp=true`, `NoNewPrivileges=true`.
- **`deploy/compose.yaml`**:
  - Preserves all current hardening from `docs/OPERATIONS.md` (`read_only: true`, `cap_drop: [ALL]`, `security_opt: [no-new-privileges:true]`, `127.0.0.1:8080:8080`, external `mailarkiv-data` volume, read-only `mailarkiv_key` secret via `MAILARKIV_KEY_FILE`, `restart: unless-stopped`).
  - Repo copy references `ghcr.io/maltehedderich/mailarkiv:latest`; release copy rewrites the image tag to `ghcr.io/maltehedderich/mailarkiv:<VERSION>`.
- **Linux release archives (`release.yml`)**:
  - In `.github/workflows/release.yml`, extract `/usr/local/bin/mailarkiv` and `/usr/local/bin/mailarkiv-search` from the **exact tested container image digest** (`ghcr.io/${repo}@${digest}`) on each native platform runner (`ubuntu-24.04` for `amd64`, `ubuntu-24.04-arm` for `arm64`) during/after the `test` job, bundle them with `deploy/mailarkiv.service` into `mailarkiv-${VERSION}-linux-${arch}.tar.gz`, verify the extracted binaries run natively and report `${VERSION}`, and attach both tarballs plus `mailarkiv.service` and the release-tagged `compose.yaml` to `gh release create`.
- **Container smoke test (`scripts/smoke-test-image.sh`)**:
  - Extend `smoke-test-image.sh` (which runs on every PR in CI for both `amd64` and `arm64`) to also run `docker exec` `mailarkiv backup --data-dir /data --stdout` inside the hardened `--read-only` container and `docker run` `mailarkiv restore --data-dir /data --stdin` into a fresh volume, verifying FR-002 end-to-end on both architectures.

**Rationale**:
- Extracting `mailarkiv` and `mailarkiv-search` directly from the tested release container image guarantees FR-024 ("the exact server and search programs from the tested release build, the same binaries as the container image") with zero duplicate compilation time and zero risk of version or musl-linking drift.
- `Restart=always` (systemd) and `restart: unless-stopped` (Compose) satisfy US4 and FR-022/FR-023 identically: automatic recovery from any crash or exit, permanent stop on operator stop.

**Alternatives considered**:
- **Rebuilding Go and Rust binaries a second time outside Docker for release tarballs**: Rejected because it duplicates ~20 minutes of CI build time per release and risks shipping binaries that differ from the tested container image.
- **`Restart=on-failure` in systemd**: Rejected because FR-022 explicitly requires restarting after *any* exit except `systemctl stop`.

---

## 8. 5,000,000-Message Sizing Validation (SC-006) & ADR 0018

**Decision**:
- Add `sizing recovery --data-dir DIR --results FILE` to `internal/sizing/cmd/sizing/` and a `sizing:recovery` task in `mise.toml` (documented in `AGENTS.md`) that runs integrity check, backup to `.data/sizing-backup.tar`, and restore to `.data/sizing-restored` on an existing seeded `.data/sizing` archive, cleans up the temporary backup and restored copy, and appends the timed results and 4-hour target checks to `docs/research/search-sizing/README.md`.
- Write `docs/adr/0018-backup-archive-format.md` following the repository's ADR format (`0012`/`0014`/`0015`).

**Rationale**:
- Reusing the already-seeded `.data/sizing` directory avoids re-running 6+ hours of seeding and indexing when measuring backup, restore, and integrity check, and cleans up the backup and restored copy immediately afterward.

**Alternatives considered**:
- **Running backup/restore/check inside `mise run check`**: Excluded by spec Assumptions and impractical (takes hours and ~120+ GB disk).
