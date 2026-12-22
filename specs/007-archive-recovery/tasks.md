---

description: "Task list for Know the Archive Can Be Recovered"
---

# Tasks: Know the Archive Can Be Recovered

**Input**: Design documents from `specs/007-archive-recovery/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md), [data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: Included. The [constitution](../../.specify/memory/constitution.md) (Principle V) requires automated tests for data integrity, irreversible actions, and public contracts, and plan.md names the test files. Write each story's tests first and confirm they fail before implementing.

**Organization**: One phase per user story, in spec priority order. Plan slices map onto stories: Slices 1–2 → US1, Slice 4 and the integrity UI from Slice 5 → US2, Slice 3 → US3, the `deploy/` files from Slice 6 → US4, release packaging from Slice 6 → US5. Plan Slice 7 is split: the ADR and each document section land with the story they describe (Principle VI), and sizing lands in Polish.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependency on an unfinished task in the same phase)
- **[Story]**: The user story the task belongs to (US1–US5)

## Path Conventions

- Go server and host commands: `cmd/mailarkiv/`, `internal/<module>/` at the repository root
- Frontend: `frontend/src/`, browser tests in `frontend/tests/e2e/`
- Shipped service files: `deploy/`
- Documentation: `docs/`, `README.md`, `AGENTS.md`

## Rules That Apply to Every Task

- Code comments state behavior or reasons directly. They never name this spec, its plan, task IDs, or requirement IDs such as `FR-003` (AGENTS.md, "Code comments").
- No log line, report line, API field, or finding holds message content, addresses, names, or file names.
- When a task changes an existing test because the specified behavior changed, the commit message says so (constitution Principle V).
- Commit messages follow Conventional Commits with a scope, such as `feat(backup): …`.

---

## Phase 1: Setup (Shared Infrastructure)

**Purpose**: Declare the one new Go module so the architecture check accepts it.

- [X] T001 Create `internal/backup/doc.go` holding only the package comment (backup and restore of a data directory as one uncompressed tar; output never holds mail content, addresses, names, or file names). In `internal/testkit/archtest/archtest_test.go`, add `"internal/backup": {"internal/archive", "internal/buildinfo", "internal/fault", "internal/identity", "internal/search", "internal/sqlitedb"}` to `allowedImports`, add `"internal/backup"` to the `"cmd/mailarkiv"` list, and add `"internal/backup"` to the module list in `TestCheckerCatchesAWriteToEachTable` so a table write from backup fails the check. Run `go test ./internal/testkit/archtest/`.

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: Work that blocks every story.

None. No code is shared by all five stories, so each story's prerequisites sit in its own phase. US1, US2, and US3 edit some of the same files (`internal/web/status.go`, `frontend/src/lib/api/status.ts`, `frontend/src/routes/(app)/status/+page.svelte`, `cmd/mailarkiv/markers_test.go`, `docs/OPERATIONS.md`), so build them in priority order rather than side by side. See [Dependencies](#dependencies--execution-order).

**Checkpoint**: Setup done. User story work can begin.

---

## Phase 3: User Story 1 - Back up and restore the archive (Priority: P1) 🎯 MVP

**Goal**: `mailarkiv backup` writes a consistent, verifiable tar of the catalog and every referenced original while the server runs. `mailarkiv restore` verifies and unpacks it into an empty directory, and the server starts on it with a clean automatic index build. Unfinished backups and restores are recognizable and refused.

**Independent Test**: Fill an archive through browser import, an archive file import, and IMAP collection, including the same bytes from two sources. Back up to a file and through `--stdout` while collection and imports continue. Restore each (from the file and through `--stdin`) into a new directory, start a server there, and compare every original's bytes and every message's history with the archive at backup time (spec US1, SC-001, SC-002).

### Tests for User Story 1 (write first, confirm they fail)

- [X] T002 [P] [US1] Write format tests in `internal/backup/format_test.go`: `backup-header.json` and `backup-complete.json` round-trip as two-space-indented JSON ending in `\n` with the exact keys in [contracts/backup-format.md](contracts/backup-format.md); entry path validation accepts exactly `backup-header.json`, `blobs/<h[0:2]>/<h[2:4]>/<hash>` where `<hash>` matches `^[0-9a-f]{64}$` and both shard parts match the hash, `catalog.db`, and `backup-complete.json`, and refuses `..`, a leading `/`, `\`, NUL, uppercase hex, and mismatched shard prefixes; completion parsing uses `DisallowUnknownFields()` and refuses trailing JSON tokens; header parsing refuses `format` other than `"mailarkiv-backup"` and `format_version` `< 1` or `> 1`; `originals_digest` for zero blobs equals the SHA-256 of empty input, and for blobs equals the SHA-256 of `"<hash> <size>\n"` lines in archive order.
- [X] T003 [P] [US1] Write catalog helper tests: in `internal/identity/identity_test.go`, `ClearEphemeral(ctx, tx)` deletes every `session`, `sign_in_failure`, and `sign_in_block` row and keeps `account`; in `internal/search/generation_test.go`, `ClearIndexState(ctx, tx)` deletes every `search_generation`, `search_rebuild`, and `search_needs_rebuild` row with foreign keys on, and succeeds on a catalog migrated only through `0002_imap_collection.sql` (which has none of those tables); in `internal/sqlitedb/sqlitedb_test.go`, `SchemaVersion()` returns `6`, and `OpenForBackup` opens an existing catalog read-only without changing its `journal_mode`, `user_version`, file size, or modification time, returns an error for a missing path without creating it, and returns an error wrapping `ErrNewerDatabase` when `user_version` is `SchemaVersion()+1`.
- [X] T004 [P] [US1] Write marker and recovery tests in `internal/archive/recovery_test.go`: `CheckNotRestoring(dataDir)` returns `ErrRestoreInProgress` when `<dataDir>/.restore-in-progress` exists and nil otherwise; `CheckStorage` returns that error before creating `tmp/` or `blobs/`; `Recover` keeps `tmp/backup-<hex>.db` and `tmp/backup-<hex>.lock` while another open file holds `LOCK_EX` on the lock file, and removes both once no lock is held (the state a killed backup leaves).
- [X] T005 [P] [US1] Write backup unit tests in `internal/backup/backup_test.go` against a real catalog from `sqlitedb.Open` in `t.TempDir()` and real blobs: entries come in the order `backup-header.json`, blobs by `content_hash ASC`, `catalog.db`, `backup-complete.json`, all `tar.TypeReg`, PAX format, mode `0o600`, `Uid`/`Gid` 0, empty `Uname`/`Gname`, UTC `ModTime`; the archived `catalog.db` has zero rows in `session`, `sign_in_failure`, `sign_in_block`, `search_generation`, `search_rebuild`, `search_needs_rebuild`, keeps `account`, `message`, `source_observation`, `imap_source`, `imap_folder`, `problem_item`, and `sqlite_sequence`, and a seeded session token hash and sign-in failure key appear nowhere in the archive bytes; nothing from `index/`, `tmp/`, `lock`, `catalog.db-wal`, `catalog.db-shm`, an unreferenced blob, or a blob held only by a pending deletion (`problem_item` row with `stage` `remove` or `unlink`) is in the archive; a removed blob is omitted as `missing`, a blob with one changed byte as `damaged`, and a blob whose message row and file are deleted after the snapshot (through an unexported hook that runs between snapshot and blob walk) as `deleted_during_backup`, each counted in `omitted_by_reason` and listed with its message ID; a data directory holding `.restore-in-progress`, one without `catalog.db`, and one whose `user_version` is newer than the binary are refused with every file name, size, and mtime unchanged; a stopped catalog that left `catalog.db-wal` without `catalog.db-shm` still backs up without touching the live files; no `tmp/backup-*` file remains after success, failure, or context cancellation; a writer returning `syscall.EPIPE` stops the backup with an error and no `backup-complete.json`.
- [X] T006 [P] [US1] Write restore unit tests in `internal/backup/restore_test.go`: a backup from T005's fixture restores with identical blob bytes, `message` rows, `source_observation` rows, and `sqlite_sequence`; the target ends with mode `0o700`, files `0o600`, and no `.restore-in-progress`; pre-flight refusals leave the target absent or still empty (target is a file, a symlink, a non-empty directory, a directory holding `.restore-in-progress` (the refusal names the unfinished restore), a path whose parent is missing; input is gzip bytes, zstd magic bytes, a plain tar whose first entry isn't `backup-header.json`, `format` other than `mailarkiv-backup`, `format_version` 0 or 2); an existing empty directory owned by the user is accepted and set to `0o700`; once unpacking starts, each of these fails and leaves `.restore-in-progress` in place: truncation mid-blob, mid-tar-block, before `catalog.db`, and before `backup-complete.json`; one flipped byte in a blob, in `catalog.db`, and in the header; a dropped, duplicated, reordered, or extra blob entry; a blob after `catalog.db`; any entry after `backup-complete.json`; symlink, hardlink, directory, character device, block device, and FIFO entries; path traversal; a wrong `messages_in_catalog`, `originals_included`, `catalog_sha256`, `catalog_size`, or `originals_digest`; an unknown JSON field; a backup with omitted originals restores and reports the omitted count; a backup whose `catalog_schema_version` is newer than the binary but whose `format_version` is 1 still restores.
- [X] T007 [P] [US1] Write backup command process tests in a new `cmd/mailarkiv/backup_test.go`, following `cmd/mailarkiv/import_test.go`: exit 2 without touching the filesystem for both `--output` and `--stdout`, neither, a positional argument, and an unknown flag; exit 1 before writing for a missing data directory, a directory with no `catalog.db`, one holding `.restore-in-progress`, an `--output` that exists as a file, directory, symlink, or dangling symlink, an `--output` inside the data directory (directly and through a symlinked parent), a missing `--output` parent, and a newer catalog; `--output` creates a `0o600` file and prints `Messages in catalog`, `Originals backed up`, `Originals omitted`, `Bytes written`, `Time taken` on stdout with exit 0; `--stdout` writes only a parseable tar to stdout and puts the report on stderr; a removed blob gives exit 3 with `Omitted originals (showing 1 of 1):` and `  message <id>: missing`; 1,001 removed blobs print 1,000 lines and `... and 1 more omitted originals.`; a message deleted during the backup is reported as `deleted during backup` with exit 3 (hold the backup by reading the first bytes of its `--stdout` pipe and then not reading, delete the message with the highest content hash with `POST /api/messages/{id}/delete` on the running server, wait for its cleanup, then drain the pipe; use originals of about 200 KiB so the pipe buffer fills before the backup reaches that hash); a backup taken while `serve` runs with an import and IMAP collection in progress exits 0 and the server answers requests throughout.
- [X] T008 [P] [US1] Write restore command and round-trip process tests in a new `cmd/mailarkiv/restore_test.go`: exit 2 for both `--input` and `--stdin`, neither, a positional argument, and an unknown flag; exit 1 with nothing written for each pre-flight refusal in [contracts/cli.md](contracts/cli.md); restore through `--input` and through `--stdin` exits 0 and prints `Messages in catalog`, `Originals restored`, `Originals omitted`, `Bytes written`, `Time taken`, plus the Check integrity reminder line only when omitted is nonzero; on an archive filled through `POST /api/imports`, `mailarkiv import` of a tar, and IMAP collection from `internal/testkit/imaptest` (including the same bytes from two sources), `serve` on each restored directory gives every message the same ID, a byte-identical `GET /api/messages/{id}/original`, and the same `GET /api/messages/{id}` history sources, folders, labels, and times; search finds every message once the automatic build finishes, with no `needs_rebuild` and no `rebuild_failed` event, and a later Rebuild index finishes; backups taken during a running rebuild and while Needs rebuild is set restore the same way; a message captured after the snapshot is absent from the restored catalog and its blob is absent from the restored `blobs/`; old sessions are refused after restore and the backup-time password signs in; `serve`, `account create`, `account set-password`, `import`, and `backup` on a directory holding `.restore-in-progress` exit 1 without creating `catalog.db`, `lock`, or `tmp/`, and `serve` logs `startup failed` with `cause` `storage`.
- [X] T009 [P] [US1] Add backup and restore crash cases to `cmd/mailarkiv/crash_test.go` using `bin/faults/mailarkiv` and `MAILARKIV_FAULTS`: `kill` at `backup-after-snapshot`, `backup-blob-write`, and `backup-before-completion` leaves an output without `backup-complete.json` that `mailarkiv restore` refuses with exit 1; `ENOSPC` and `EIO` at `backup-blob-write` exit 1 and leave no `tmp/backup-*` file; SIGINT and SIGTERM during a held `--stdout` backup exit 1 and leave no `tmp/backup-*` file; closing the reader of `--stdout` early (EPIPE) exits 1 with the reason on stderr; `kill` at `restore-after-marker`, `restore-blob-write`, `restore-after-catalog`, and `restore-before-unmark` leaves `.restore-in-progress` and `serve` refuses the directory; `ENOSPC` at `restore-blob-write` exits 1 and leaves the marker; a `kill` after the marker is removed leaves a directory `serve` starts on.
- [X] T010 [P] [US1] Add Linux durability-order tests to `cmd/mailarkiv/syscall_linux_test.go` with `strace`, next to `TestImportSyscallOrder`: for `backup --output`, the output file's `fsync` and its parent directory's `fsync` both come before the final report write and exit; for `restore`, the `.restore-in-progress` write, its `fsync`, and the target directory `fsync` come before the first blob `openat`, and `syncfs` (or the per-file `fsync` fallback) comes before the `unlink` of `.restore-in-progress`, which is followed by a directory `fsync`.
- [X] T011 [P] [US1] Extend `cmd/mailarkiv/markers_test.go` so backup and restore stdout and stderr, including progress lines and the omitted list, are checked for the marker subjects, addresses, names, and file names on an archive seeded with them.

### Implementation for User Story 1

- [X] T012 [P] [US1] In `internal/sqlitedb/sqlitedb.go`, add `SchemaVersion() int`, the highest migration number embedded in the binary, and `OpenForBackup(ctx context.Context, path string) (*sql.DB, int, error)`, which opens `file:<path>?mode=ro` with `_pragma=busy_timeout(5000)`, sets no `journal_mode` or `query_only`, runs no migration, never creates a missing file, reads `PRAGMA user_version`, and returns an error wrapping `ErrNewerDatabase` when it is greater than `SchemaVersion()`. Make T003's sqlitedb tests pass.
- [X] T013 [P] [US1] In `internal/identity/identity.go`, add `ClearEphemeral(ctx context.Context, tx *sql.Tx) error`, deleting all rows from `session`, `sign_in_failure`, and `sign_in_block`. Make T003's identity test pass.
- [X] T014 [P] [US1] In `internal/search/generation.go`, add `ClearIndexState(ctx context.Context, tx *sql.Tx) error`, deleting all rows from `search_generation`, then `search_rebuild`, then `search_needs_rebuild`, skipping each table that `sqlite_master` doesn't list. Make T003's search test pass.
- [X] T015 [US1] In `internal/archive/archive.go`, add `RestoreInProgressFile = ".restore-in-progress"`, `ErrRestoreInProgress` (message names an unfinished restore and says to remove the directory and restore again), and `CheckNotRestoring(dataDir string) error`. In `internal/archive/recovery.go`, call it first in `CheckStorage`, and change `removeTempFiles` to skip a `backup-<hex>.db` or `backup-<hex>.lock` pair whose lock file it can't lock with `LOCK_EX|LOCK_NB`, and remove the pair when it can. Make T004 pass.
- [X] T016 [US1] Create `internal/backup/format.go`: `FormatName = "mailarkiv-backup"`, `FormatVersion = 1`, `Header` and `Completion` structs with the JSON keys and rules in [data-model.md](data-model.md) §1.1 and §1.4, `OmittedReason` as a closed type with `OmittedMissing` (`missing`), `OmittedDamaged` (`damaged`), and `OmittedDeletedDuringBackup` (`deleted_during_backup`), `OmittedCounts`, `OmittedOriginal{MessageID int64, ContentHash string, Reason OmittedReason}`, header and completion encoders (two-space indent, trailing `\n`, at most 64 KiB), strict decoders, entry path validation, blob path construction, and the `originals_digest` accumulator. Make T002 pass.
- [X] T017 [P] [US1] Create `internal/backup/path.go` (`insideDir(dir, path string)` resolving symlinks through the longest existing parent, the exact-UID owner check against `os.Geteuid()` using the same wording as `ownerRefusal` in `cmd/mailarkiv/account.go`, and `syncDir`), `internal/backup/sync_linux.go` (`syncTree(dir)` calling `unix.Syncfs` on a directory descriptor, falling back to the recursive walk on `ENOSYS` or `EPERM`), and `internal/backup/sync_other.go` (`syncTree(dir)` that `fsync`s every file and directory under `dir`, bottom up).
- [X] T018 [US1] Create `internal/backup/snapshot.go` implementing the catalog snapshot from [research.md](research.md) §2: check the data directory exists, is owned by the current user, passes `archive.CheckNotRestoring`, and holds `catalog.db`; open it with `sqlitedb.OpenForBackup` and refuse a newer schema before creating anything; then create `tmp/` (mode `0o700`) if missing, take `LOCK_EX` on `tmp/backup-<random hex>.lock`, and on one `*sql.Conn` run `PRAGMA temp_store_directory = '<absolute tmp path>'` and `VACUUM INTO '<tmp/backup-<hex>.db>'`; open the snapshot with `journal_mode=DELETE`, `synchronous=OFF`, `foreign_keys=ON`, `secure_delete=ON` and call `identity.ClearEphemeral` and `search.ClearIndexState` in one transaction; when the read-only open fails with `SQLITE_READONLY_CANTINIT`, copy `catalog.db` and `catalog.db-wal` into `tmp/` and snapshot the copy instead; remove the snapshot, any copies, and the lock file on every return path.
- [X] T019 [US1] Create `internal/backup/backup.go` with `Run(ctx context.Context, opts Options) (Result, error)`, where `Options` holds the data directory, an `io.Writer`, and a progress callback, and `Result` holds messages in catalog, originals included, omitted counts, the first 1,000 `OmittedOriginal`s, bytes written, and duration. Write the header, then stream `SELECT id, content_hash, size FROM message ORDER BY content_hash` from the snapshot: originals up to 256 KiB are read once into a reused buffer, checked (regular file, length, SHA-256), and written from the buffer; larger ones are hashed, rewound, and copied while hashed again, and a second-pass mismatch fails the backup; on `fs.ErrNotExist`, look the ID up in the live catalog and classify `deleted_during_backup` or `missing`; any other read failure, non-regular file, or mismatch is `damaged`. Then write `catalog.db` and `backup-complete.json` and close the `tar.Writer` (`tar.FormatPAX`, entry metadata per [contracts/backup-format.md](contracts/backup-format.md) §1). Add `fault.At` points `backup-after-snapshot`, `backup-blob-write`, and `backup-before-completion`, and add backup and restore to the package comment in `internal/fault/fault_faults.go`. Make T005 pass.
- [X] T020 [US1] Create `internal/backup/restore.go` with `Restore(ctx context.Context, opts RestoreOptions) (RestoreResult, error)` per [research.md](research.md) §4: check the target (absent with an existing parent directory, or an empty directory owned by the current user, never a symlink) and read and validate `backup-header.json` before creating or changing the target; then create or `chmod 0o700` the target, write `.restore-in-progress` (`0o600`, plain-text notice), `fsync` it and the target; unpack in one pass through a reader that refuses a stream ending mid-block, accepting only `tar.TypeReg` at valid paths in phase order, opening each file with `O_CREATE|O_EXCL|O_WRONLY` and `0o600`, and checking each blob's length and SHA-256 against its name; check `catalog.db` and every `backup-complete.json` field, and check `SELECT COUNT(*) FROM message` on the restored catalog opened `mode=ro`; `fsync` `catalog.db`, run `syncTree`, remove `.restore-in-progress`, and `syncDir` the target. Leave the marker on any error or cancellation. Add `fault.At` points `restore-after-marker`, `restore-blob-write`, `restore-after-catalog`, and `restore-before-unmark`. Make T006 pass.
- [X] T021 [US1] Create `cmd/mailarkiv/backup.go` with `backupArchive(args []string) int`: parse `--data-dir`, `--output`, `--stdout` with `newFlagSet` (exit 2 on bad arguments as in [contracts/cli.md](contracts/cli.md)); run the `--output` checks (exists via `os.Lstat`, inside the data directory, parent missing) before calling `backup.Run`; open `--output` with `O_CREATE|O_EXCL|O_WRONLY` and `0o600`; on `--stdout`, call `signal.Ignore(syscall.SIGPIPE)`; cancel the context on the first SIGINT or SIGTERM and leave a partial `--output` file in place (it lacks `backup-complete.json`, so restore refuses it); print `So far: <backed up> of <total> originals backed up, <omitted> omitted (<bytes>).` to stderr every 10 seconds; after a successful `--output` run, `Sync` and close the file and `fsync` its parent before printing the final report; print the report in the contract's format (stdout for `--output`, stderr for `--stdout`), with every OS-derived string passed through `terminalSafe`; exit 0, 3, or 1. Make T007 pass.
- [X] T022 [US1] Create `cmd/mailarkiv/restore.go` with `restoreArchive(args []string) int`: parse `--data-dir`, `--input`, `--stdin` (exit 2 on bad arguments); refuse an `--input` that isn't a readable regular file; cancel on the first SIGINT or SIGTERM and print the reason; print `So far: <restored> originals restored (<bytes>).` to stderr every 10 seconds; after `backup.Restore` returns, print the final report from [contracts/cli.md](contracts/cli.md) on stdout, with the reminder `This backup omitted <N> originals. Start MailArkiv and run Check integrity on the Status screen to review them.` only when N > 0; exit 0 or 1. Make T008 pass.
- [X] T023 [US1] In `cmd/mailarkiv/main.go`, route `backup` to `backupArchive` and `restore` to `restoreArchive`, move the exit code 3 constant (`exitRejected` in `cmd/mailarkiv/import.go`) next to `exitFailed` and `exitBadArgs`, renaming it if a name covering both commands reads better, and use it for backup's exit 3, and add both synopses and the `--output PATH`, `--input FILE`, and `--stdin` options to `usage` (extend the `--stdout` line to cover backup).
- [X] T024 [US1] Call `archive.CheckNotRestoring` before anything touches the data directory: in `cmd/mailarkiv/serve.go` before `loadKey`, `takeLock`, and `archive.CheckStorage`, logging `startup failed` with `cause` `storage` and exiting 1; in `cmd/mailarkiv/account.go` before the catalog opens for `account create` and `account set-password`; and in `checkImportDataDir` in `cmd/mailarkiv/import.go`. Make the refusal cases in T008 pass.
- [X] T025 [US1] Extend `scripts/smoke-test-image.sh`: while the hardened `--read-only` container serves, run `docker exec <container> mailarkiv backup --data-dir /data --stdout > "$work/backup.tar"` and check exit 0 and that `tar -tf` lists `backup-header.json` first and `backup-complete.json` last; then `docker run --rm -i` with a fresh volume, `--read-only`, and `--cap-drop ALL` running `mailarkiv restore --data-dir /data --stdin < "$work/backup.tar"`, check exit 0, start `serve` on the restored volume, and check that sign-in answers. Remove the extra volume on exit.
- [X] T026 [P] [US1] Write `docs/adr/0018-backup-archive-format.md` in the format of `docs/adr/0012-export-file-format.md` and `0015-bulk-import-runs-as-a-host-command.md`: the uncompressed PAX tar with leading header, blobs at hash paths, stripped `VACUUM INTO` catalog, and trailing completion record; no search index; single-pass streaming restore with `.restore-in-progress`; and the rejected alternatives from [research.md](research.md) §1, §2, and §4 (ZIP, USTAR, built-in compression or encryption, Online Backup API, staging in `/tmp`, per-blob `fsync`, deleting the target on failure).
- [X] T027 [US1] Update `docs/OPERATIONS.md` for backup and restore: replace "MailArkiv has no built-in backup yet…" (the section near line 909) and the "No built-in backup yet." limit with sections on running `mailarkiv backup` to a file and through `--stdout` piped to `zstd`, `age`, or `ssh` on a host install and in the read-only container (`docker exec … --stdout`); the report and exit codes, and how a script or systemd timer treats exit 3 (finished, review the omitted list) versus exit 1 (no usable backup); telling a finished backup from an unfinished one (`tar -tf backup.tar | tail -1` shows `backup-complete.json`); extracting one original with `tar -xf backup.tar blobs/ab/cd/<hash>`; running `mailarkiv restore` from a file and through `--stdin` on a host and into a container volume; recognizing and clearing an unfinished restore (`.restore-in-progress`); a restore drill into a scratch directory or volume on another port without the key; what a restore doesn't bring back (messages captured after the backup, sessions, sign-in lockouts, passwords set since) and that messages deleted after the backup come back; that the IMAP password key needs its own backup kept apart from archive backups; that disk encryption is the operator's job; that older backups keep deleted messages until rotation expires them. Remove "and built-in backup" from the opening paragraph's not-built list.
- [X] T028 [P] [US1] In `docs/ARCHITECTURE.md`, rewrite rule 10 (Backup) to describe the tar archive: header, referenced originals checked against their hashes, stripped `VACUUM INTO` catalog snapshot, completion record, no index, and restore into an empty directory guarded by `.restore-in-progress`, with a link to ADR 0018.
- [X] T029 [US1] Run `mise run lint`, `mise run typecheck`, `mise run server:test`, `mise run image:build`, and `mise run image:test`. Record which Linux-only tests (`syscall_linux_test.go`, `strace`) were skipped on macOS so they're confirmed in CI on amd64 and arm64.
  - Run on macOS on 2026-12-22: `lint`, `typecheck`, `server:test`, `image:build`, and `image:test` passed. Not run there: `TestBackupSyscallOrder` and `TestRestoreSyscallOrder` in `cmd/mailarkiv/syscall_linux_test.go` (Linux and `strace`), and restore's `syncfs` path in `internal/backup/sync_linux.go` (macOS takes the fsync fallback). They compile for Linux; CI on amd64 and arm64 confirms them.

**Checkpoint**: Backup and restore work end to end from the host and the read-only container. US1 can ship on its own.

---

## Phase 4: User Story 2 - Find damage with an integrity check (Priority: P1)

**Goal**: An administrator presses **Check integrity** on the status screen. A background check reads every referenced original and the catalog and lists Missing, Damaged, and Unreferenced originals and Catalog damaged in Problems, each once, with one name and one next step shared with runtime failures.

**Independent Test**: In a test archive, change one byte of one original, remove another, add an unreferenced file, and damage the catalog in a copy. Run the check on each and compare the findings with the planted damage. Run it on a healthy archive while imports and deletions continue and expect no findings (spec US2, SC-003, SC-004).

### Tests for User Story 2 (write first, confirm they fail)

- [X] T030 [P] [US2] Write `internal/opstatus/bitset_test.go`: set, clear, has, and count across 4,096-ID chunk boundaries and up to ID 5,000,000; clearing the last ID in a chunk frees the chunk; 5,000,000 set IDs use at most 1,221 chunks of 512 bytes.
- [X] T031 [P] [US2] Extend `internal/opstatus/opstatus_test.go`: update `TestEntitiesHoldOnlyTheAllowedFields` for `CapturedAt` and `Size` on `FailureEvent` and the new `IntegrityCheck`, `IntegrityCounts`, and `IntegrityFinding` types (a specified behavior change); `ResolveRestoredOriginal` with `wasUnreferenced` lowers `unreferenced_total` even for a hash beyond the stored entries; state transitions `not_run` → `running` → `finished` or `stopped` → `running`; `StartIntegrityCheck` returns `started == false` while one runs; previous findings and `LastFinishedAt` stay visible while a new check runs; `FinishIntegrityCheck` replaces startup recovery's unreferenced list and the previous check's findings; a message recorded as missing at runtime and found missing by the check counts once in `ProblemCount`; `ResolveDeletedMessages` clears missing and damaged findings and runtime failure events for those IDs, including IDs resolved while a check runs (the finish drops them); `ResolveRestoredOriginal` clears a missing, damaged, or unreferenced finding for that message or hash; displayed findings stop at 100 in the order catalog damaged, missing, damaged, unreferenced, while totals stay exact with 5,000,000 findings added one at a time through `AddIntegrityFinding`, and the run keeps at most 1,000 finding details in memory; the log has `integrity check started`, `integrity check finished` with exact per-kind counts and duration, at most 1,000 `integrity finding` lines, and `omitted_findings` when capped.
- [X] T032 [P] [US2] Write `internal/archive/integrity_test.go` against a real archive: one changed byte gives a Damaged original and a removed blob a Missing original, each with message ID, `CapturedAt`, size, and hash; a valid extra file at `blobs/ab/cd/<hash>` gives an Unreferenced original with hash and size; a copy whose `catalog.db` pages are overwritten gives Catalog damaged; a blob held only by a pending deletion gives no finding; `chmod 000` on one `blobs/ab` directory stops the check with `permission_denied`, a removed `blobs/` with `storage_unreadable`; on a healthy archive with captures, imports, and deletions running in goroutines during the check, it finishes with no findings; a capture whose blob is renamed into place but not yet committed when the walk reaches it isn't reported (the `LOCK_EX` recheck); `checked` and `total` advance, and `total` rises when captures add messages; cancelling the context ends the check without publishing findings.
- [X] T033 [P] [US2] Extend `internal/archive/retrieve_test.go` and `internal/archive/snapshot_test.go` so missing and damaged failure events from `OpenVerified`, `RecordDamaged`, and `CheckStored` carry the message's `CapturedAt` (`first_archived_at`) and `Size`.
- [X] T034 [P] [US2] Extend `internal/archive/operations_test.go` and `internal/archive/capture_test.go`: committing a delete calls `ResolveDeletedMessages` with the deleted IDs, so a missing-original finding and its runtime failure event disappear; importing the matching bytes of a missing, damaged, or unreferenced original clears that finding; an import that finds an unnoticed missing or damaged original still records `Restored: true` as before.
- [X] T035 [P] [US2] Extend `internal/web/status_test.go`: `POST /api/integrity/check` answers 202 with `state` `running`, then 200 with the same running check while it runs, 401 without a session, and 403 `cross_origin` from another origin; `GET /api/status` has the `integrity` object in each state with the null rules in [contracts/http-api.md](contracts/http-api.md) §1, `catalog_damaged` failures, `unreferenced_total`, `missing_original_total`, `damaged_original_total`, `captured_at` and `size` on missing and damaged failures, and at most 100 displayed findings with exact totals; `GET /api/session` `problem_count` counts a message found missing at runtime and by the check once.
- [X] T036 [P] [US2] Extend `TestNoMarkersInLogOrStatus` in `cmd/mailarkiv/markers_test.go`: run Check integrity on an archive seeded with marker subjects, addresses, names, and file names and with one missing, one damaged, and one unreferenced original, and check that no marker appears in the log or in `GET /api/status`.
- [X] T037 [P] [US2] Add a process test to `cmd/mailarkiv/restore_test.go` for spec US1 scenario 4 and US2 scenario 5 (SC-004): back up while a message is deleted mid-backup (hold the `--stdout` pipe as in T007), restore, start `serve`, run Check integrity, and expect exactly one Missing original for that ID and no finding for a message captured after the snapshot; `GET /api/messages/{id}` still answers for that ID; `POST /api/messages/{id}/delete` clears the finding and leaves no `stored_original_missing` failure, and a second check reports none.
- [X] T038 [P] [US2] Extend `frontend/src/lib/api/status.test.ts` for the `integrity` object, the `catalog_damaged` category, the three totals, and `captured_at` and `size` on failures (a specified behavior change), and add tests for `startIntegrityCheck()` resolving on 202 and 200 and failing on 401 and 403 through the existing `http.ts` error handling.
- [X] T039 [P] [US2] Write `frontend/src/lib/status/integrity.test.ts`: state words (`Not run since the server started`, `Checking`, `<checked> of <total> originals checked`, `No problems found`, `Finished at <time>`, `Stopped`, `Stopped at <time>`), stop cause words for `permission_denied`, `storage_unreadable`, `storage_error`, and per-kind count summaries with singular and plural.
- [X] T040 [P] [US2] Extend `frontend/src/lib/status/groups.test.ts` for the new names and next steps (`Missing original`, `Damaged original`, `Unreferenced original(s)`, `Catalog damaged`), and add a test for the nav badge formatter (`999` stays `999`, `1000` shows `999+`, the hidden text keeps the exact count).
- [X] T041 [US2] Extend `frontend/tests/e2e/status.spec.ts` with the check journey, planting damage with `blobPath` from `frontend/tests/e2e/support/app.ts`: the Integrity section starts at `Not run since the server started` with **Check integrity**; pressing it shows live progress that refreshes while focus stays on the button; a second tab's press doesn't start a second check; the finished check lists Missing original, Damaged original, and Unreferenced original with their next steps, each counted once; the Missing original link opens `/?open=<id>` with **Delete** and **History**; Delete clears the finding and lowers the nav badge; a second check reports none; the page passes the `wcag.ts` check and `expectNoSidewaysScroll` at 360 px with keyboard-only use via `tabTo`; after writing 1,000 valid unreferenced files with `blobPath` and running the check, the nav badge shows `999+` and Status shows the exact total.
- [X] T042 [US2] Update existing browser tests that assert the old copy (a specified behavior change): `Stored original missing` and `Stored original damaged` become `Missing original` and `Damaged original`, with the new next steps, in `frontend/tests/e2e/problems.spec.ts`, `frontend/tests/e2e/export.spec.ts`, `frontend/tests/e2e/screens.spec.ts`, `frontend/tests/e2e/download.spec.ts`, and `frontend/tests/e2e/delete-message.spec.ts`; the status screen's message links change from the history-only `?message=<id>` link to `/?open=<id>`; add a case to `delete-message.spec.ts` that deleting a message with a missing original leaves no missing-original failure on Status.

### Implementation for User Story 2

- [X] T043 [P] [US2] Create `internal/opstatus/bitset.go`: a chunked bitset, `map[int64]*[64]uint64` keyed by `id / 4096`, with `Set`, `Clear`, `Has`, `Count` (kept as a running total so it's O(1)), and ordered iteration for display, freeing a chunk when it empties. Make T030 pass.
- [X] T044 [US2] Extend `internal/opstatus/opstatus.go` per [data-model.md](data-model.md) §3: add `CatalogDamaged = Category{name: "catalog_damaged"}`; add `CapturedAt *time.Time` and `Size *int64` to `FailureEvent`; add the closed `IntegrityState` (`not_run`, `running`, `finished`, `stopped`) and `IntegrityStopCause` (`permission_denied`, `storage_unreadable`, `storage_error`) types, `IntegrityCounts`, and `IntegrityCheck`; add `IntegrityFinding{Category, MessageID *int64, CapturedAt *time.Time, Size int64, ContentHash string}`, `StartIntegrityCheck(total int64) (IntegrityCheck, bool)`, `IntegrityProgress(checked, total int64)`, `AddIntegrityFinding(f IntegrityFinding)`, `FinishIntegrityCheck(catalogDamaged bool)`, `StopIntegrityCheck(cause IntegrityStopCause)`, `ResolveDeletedMessages(ids []int64)`, and `ResolveRestoredOriginal(messageID int64, contentHash string, wasUnreferenced bool)`; a running check collects its findings in run-scoped bitsets, an exact unreferenced count, and at most the first 1,000 details, so memory stays bounded at millions of findings, and `FinishIntegrityCheck` swaps the run's state in; keep missing and damaged message IDs in two bitsets so runtime events and check findings for the same ID count once; keep `unreferencedTotal` exact while storing at most 100 unreferenced entries (replacing the unbounded `unreferenced` slice and keeping `AddUnreferenced`/`RemoveUnreferenced` working for recovery and capture); track IDs and hashes resolved while a check runs and drop them at finish; apply the 100 display cap and 1,000 log cap with `MaxDisplayedFindings` and `MaxLoggedFindings`; extend `Snapshot` with the integrity state and the exact totals; rewrite `ProblemCount` as `unreferencedTotal + missing.Count() + damaged.Count() + catalogDamaged + repeats of all other events`. Make T031 pass.
- [X] T045 [P] [US2] In `internal/archive/retrieve.go` and `internal/archive/snapshot.go`, set `CapturedAt` from `message.first_archived_at` and `Size` from `message.size` on every `StoredOriginalMissing` and `StoredOriginalDamaged` event. Make T033 pass.
- [X] T046 [US2] In `internal/archive/operations.go`, call `a.status.ResolveDeletedMessages(ids)` right after a delete transaction commits; in `internal/archive/capture.go`, call `a.status.ResolveRestoredOriginal(messageID, contentHash, wasUnreferenced)` where it now calls `RemoveUnreferenced` (`wasUnreferenced` is true when the commit claimed a blob that was already on disk with no row), keeping the `Restored: true` event when the import found an unnoticed missing or damaged original. Make T034 pass.
- [X] T047 [US2] Create `internal/archive/integrity.go` with `(a *Archive) StartIntegrityCheck(ctx context.Context) (opstatus.IntegrityCheck, bool)` that starts at most one background check, per [research.md](research.md) §6: read `SELECT COUNT(*) FROM message` as the starting total (0 if the catalog can't answer), call `opstatus.StartIntegrityCheck(total)`, and return without starting when one already runs; in the goroutine, run `PRAGMA integrity_check(1)` and `PRAGMA foreign_key_check` on `a.db.Reader` and record catalog damage on any non-`ok` row or error; page through `message` with `WHERE id > ? ORDER BY id LIMIT 1000`, one short read per page, checking each blob with the same single-read or streaming SHA-256 check that `openMatching` uses; on a mismatch or missing file, recheck that the row still exists and skip it if it doesn't, else send the finding to `AddIntegrityFinding`; report progress after each page; walk `blobs/` with `filepath.WalkDir`, stopping with the closed cause on any directory read error; for each valid blob name run the lookup `findUnreferenced` uses, and only when it finds nothing take `lockBlobs(LOCK_EX)`, confirm the file still exists and the lookup still finds nothing, and release the lock (the lookup's `problem_item` arm already keeps blobs held by pending deletions out); finish through `opstatus.FinishIntegrityCheck`. The goroutine ends when `ctx` is cancelled. Make T032 pass.
- [X] T048 [US2] Wire the check into the server: in `cmd/mailarkiv/serve.go`, give the integrity check a context that lives as long as the server and that shutdown cancels (pass it through `web.Deps` or to the `Archive`, never the request's context), and wait for the check in the shutdown sequence; in `internal/web/web.go`, register `{method: http.MethodPost, path: "/api/integrity/check", access: signedIn, handler: startIntegrityCheck}`; in `internal/web/status.go`, add `integrityJSON` per [contracts/http-api.md](contracts/http-api.md) §1–2 (202 when started, 200 when already running), add `captured_at` and `size` to `failureJSON`, add `unreferenced_total`, `missing_original_total`, and `damaged_original_total`, and serve the capped lists. Make T035, T036, and T037 pass.
- [X] T049 [P] [US2] In `frontend/src/lib/api/status.ts`, extend the Valibot `StatusSchema` with the `integrity` object, `catalog_damaged` in the failure category union, the three totals, and optional `captured_at` and `size`; add `startIntegrityCheck()` posting to `/api/integrity/check` and parsing `{ integrity }`. Make T038 pass.
- [X] T050 [P] [US2] Unify the copy in `frontend/src/lib/status/categories.ts`: `stored_original_missing` named `Missing original` and `stored_original_damaged` named `Damaged original`, both with the next step `Import the original again, for example by extracting the file named by the hash from an older backup, or delete the message if it was deleted on purpose, such as during a backup.`; unreferenced named `Unreferenced original` / `Unreferenced originals` with `UNREFERENCED_NEXT_STEP` = `None needed. Importing the same file again uses it.`; add `catalog_damaged` named `Catalog damaged` with `Stop the server and restore the latest backup.` Check that `frontend/src/lib/toasts/words.ts` and `frontend/src/lib/message/words.ts`, which reuse these entries, still read correctly. Create `frontend/src/lib/status/integrity.ts` with the state words, stop cause words, and count summaries. Make T039 and T040 pass.
- [X] T051 [US2] In `frontend/src/routes/(app)/status/+page.ts`, call `depends(STATUS_DATA)` (a new key exported next to the status API, like `SOURCES_DATA`). In `frontend/src/routes/(app)/status/+page.svelte`: add an **Integrity** section with the state line, a progress bar while running, the **Check integrity** button (disabled and reading `Checking…` while running, kept in place), and a visually hidden `role="status"` region announcing state changes; refresh with `setTimeout(() => void invalidate(STATUS_DATA), 1000)` while `integrity.state === "running"` as `sources/+page.svelte` does, without moving focus, and call `invalidateAll()` when a check finishes so the nav badge updates; list Missing and Damaged originals with a `Message <id>` link to `/?open=<id>` instead of `historyHref`, capture date, size, and the full hash through the existing hash display, list Catalog damaged, and show a quiet note when displayed findings are fewer than the totals, saying the server log lists up to 1,000. Follow [frontend/DESIGN.md](../../frontend/DESIGN.md) and `frontend/src/lib/styles/tokens.css`.
- [X] T052 [US2] In `frontend/src/routes/(app)/+layout.svelte`, show `999+` in the nav problem-count pill above 999 and keep the exact count with the `problem`/`problems` word in the visually hidden text, using the formatter tested in T040. Make T041 and T042 pass.
- [X] T053 [US2] Update `docs/OPERATIONS.md` for the check: a section on Check integrity (what it reads, that it runs in the background, how long it takes, each finding's meaning and next step, that results stay until the next check or a restart and that the log keeps them, and running it after a restore); remove "archive-wide integrity verification" from the opening paragraph's not-built list.
- [X] T054 [P] [US2] In `docs/ARCHITECTURE.md`, rewrite rule 6 (Verification) to describe the integrity check (referenced originals against their hashes, unreferenced files, and the catalog's own consistency, with no search-index checks), delete the line "For rule 6, verification runs Tantivy's `validate_checksum`, which took 17 s at 5 million messages.", and change rule 3's "the integrity report lists unreferenced ones" to name startup recovery and Check integrity.
- [X] T055 [US2] Run `mise run lint`, `mise run typecheck`, `mise run server:test`, `mise run frontend:test`, and `mise run test:e2e`.
  - Run on macOS on 2026-12-22: `lint`, `typecheck`, `server:test`, `frontend:test` (1,159 tests), and `test:e2e` (148 passed, 1 skipped) passed. Not run there: the Linux-only tests in `cmd/mailarkiv/syscall_linux_test.go` and `internal/search/supervisor_linux_test.go`, and the browser test "a killed search process is listed with its time and counted". This phase adds no Linux-only test; CI on amd64 and arm64 runs these.

**Checkpoint**: The check finds planted damage, unifies it with runtime failures, and clears findings on delete and re-import.

---

## Phase 5: User Story 3 - See the archive's health at a glance (Priority: P2)

**Goal**: The status screen opens with Captured, Indexed, and Couldn't be read. Indexed reads Unknown while search is Unavailable or Needs rebuild.

**Independent Test**: Build an archive with known numbers of processed, unprocessed, unreadable, and not-yet-indexed messages and compare the three counts with them while search is Available, Unavailable, and Needs rebuild (spec US3). Scenario 3 (the Integrity section's not-run state) is delivered by US2's T051.

### Tests for User Story 3 (write first, confirm they fail)

- [X] T056 [P] [US3] Extend `internal/archive/processed_test.go`: `ProcessingCounts` returns `Captured` equal to the `message` row count, excluding messages whose deletion is pending; `CountIndexedThrough(ctx, cursor)` returns processed messages with `processed_seq <= cursor` minus unreadable ones with `processed_seq <= cursor`, for cursors 0, mid-range, and the highest; an `EXPLAIN QUERY PLAN` check shows both counting queries use `message_by_processed_seq` or `message_with_problems` and never a full `SCAN message`.
- [X] T057 [P] [US3] Write a new `internal/search/report_test.go`: `Report` sets `Indexed` to nil while `State.Search` is `SearchUnavailable` or `SearchNeedsRebuild`; while available, it uses the active generation's cursor, or the building generation's cursor during a first build, or 0 when no generation exists.
- [X] T058 [P] [US3] Extend `internal/web/status_test.go` (a specified behavior change): `GET /api/status` has `archive` with `captured`, `indexed`, and `unreadable`; `indexed` is `null` when search is unavailable or needs a rebuild; `processing` no longer has `unreadable`.
- [X] T059 [P] [US3] Extend `frontend/src/lib/api/status.test.ts` for the `archive` object (`indexed` as a non-negative integer or `null`) and `processing` without `unreadable` (a specified behavior change).
- [X] T060 [US3] Extend `frontend/tests/e2e/status.spec.ts` and update `frontend/tests/e2e/problems.spec.ts` (a specified behavior change): the page opens with an **Archive** section showing Captured, Indexed, and Couldn't be read with known counts; Indexed reads `Unknown` while search is unavailable (stop the search program as existing status tests do); Couldn't be read no longer appears under Processing; the `Processing problems` link still shows when only unreadable messages exist; the section fits 360 px.

### Implementation for User Story 3

- [X] T061 [US3] In `internal/archive/processed.go`, add `Captured int` to `ProcessingCounts`, filled by `SELECT COUNT(*) FROM message` in the same read transaction, and add `(a *Archive) CountIndexedThrough(ctx context.Context, cursor int64) (int64, error)` computing both counts in one read transaction with the query shapes T056 accepts. Make T056 pass.
- [X] T062 [US3] In `internal/search/report.go`, add `Indexed *int64` to `Report` and fill it in `Report(ctx)` from `archive.CountIndexedThrough` with the cursor rule in [data-model.md](data-model.md) §2, leaving it nil unless `SearchAvailable`. Make T057 pass.
- [X] T063 [US3] In `internal/web/status.go`, add `archiveJSON{Captured, Indexed *int64, Unreadable}` as `archive` in the status response, and remove `Unreadable` from `processingJSON`. Make T058 pass.
- [X] T064 [US3] In `frontend/src/lib/api/status.ts`, add `archive` to `StatusSchema` and remove `unreadable` from `processing`; in `frontend/src/routes/(app)/status/+page.svelte`, add the **Archive** section first with Captured, Indexed (`Unknown` when `null`), and Couldn't be read in `tabular-nums` and no health verdict, remove Couldn't be read from Processing, and show the `Processing problems` link when `processing.processedWithProblems > 0 || archive.unreadable > 0`. Fix any other reader of `processing.unreadable` that `mise run typecheck` reports. Make T059 and T060 pass.
- [X] T065 [US3] Describe the three counts and when Indexed reads Unknown in the status screen part of `docs/OPERATIONS.md`, then run `mise run lint`, `mise run typecheck`, `mise run server:test`, `mise run frontend:test`, and `mise run test:e2e`.

**Checkpoint**: The status screen opens with the three counts in every search state.

---

## Phase 6: User Story 4 - Come back after a crash (Priority: P2)

**Goal**: The shipped systemd unit and Compose file restart a killed server, and collection carries on. An operator's stop stays stopped.

**Independent Test**: Run the server under the shipped unit, and separately under the shipped Compose file, with an IMAP source. Kill the server with SIGKILL, deliver a message, and wait for it to be archived (spec US4, SC-005). This runs by hand on a Linux host with systemd and Docker Compose, as plan.md's verification matrix states; restart policy is stable configuration that the systemd and Docker defaults enforce, so no automated test is added.

### Implementation for User Story 4

- [X] T066 [P] [US4] Create `deploy/mailarkiv.service` per [contracts/deployment.md](contracts/deployment.md) §2: `[Unit]` with `Description`, `After=network-online.target`, `Wants=network-online.target`; `[Service]` with `User=mailarkiv`, `Group=mailarkiv`, `ExecStart=/usr/local/bin/mailarkiv serve --data-dir /var/lib/mailarkiv --key-file /etc/mailarkiv/mailarkiv.key`, `Restart=always`, `RestartSec=5s`, `TimeoutStopSec=15s`, `ProtectSystem=strict`, `ProtectHome=true`, `ReadWritePaths=/var/lib/mailarkiv`, `PrivateTmp=true`, `NoNewPrivileges=true`; `[Install]` with `WantedBy=multi-user.target`. Check it with `systemd-analyze verify` on a Linux host.
- [X] T067 [P] [US4] Create `deploy/compose.yaml` per [contracts/deployment.md](contracts/deployment.md) §3 with the image `ghcr.io/maltehedderich/mailarkiv:latest`, `ports: ["127.0.0.1:8080:8080"]`, the external `mailarkiv-data` volume at `/data`, the `mailarkiv_key` secret from `/etc/mailarkiv/mailarkiv.key` with `MAILARKIV_KEY_FILE: /run/secrets/mailarkiv_key`, `read_only: true`, `cap_drop: [ALL]`, `security_opt: ["no-new-privileges:true"]`, and `restart: unless-stopped`. Copy every hardening option from the Compose or `docker run` example in `docs/OPERATIONS.md` so nothing is lost. Check it with `docker compose -f deploy/compose.yaml config`.
- [X] T068 [US4] Update `docs/OPERATIONS.md`: host setup creates the `mailarkiv` user, `/var/lib/mailarkiv`, and the key with `mailarkiv key create` before the service starts (matching the container setup), and says how to drop `--key-file` from the unit when not using IMAP; installing `deploy/mailarkiv.service` and enabling it; starting with `deploy/compose.yaml`; that both restart after a crash and stay stopped after `systemctl stop` or `docker compose stop`; that repeated `startup failed` restarts show their cause in `journalctl -u mailarkiv` or `docker compose logs`. Replace inline unit and Compose examples with references to the `deploy/` files.
- [ ] T069 [US4] Run quickstart.md Scenario 3 by hand on a Linux host: SIGKILL the server under `deploy/mailarkiv.service` and under `deploy/compose.yaml` with an `internal/testkit/imaptest` or Dovecot source, deliver a message during the outage, and record the time to answer HTTP (target 30 s) and to archive the message (target 6 min), and that `systemctl stop` and `docker compose stop` stay stopped. Record the results in the pull request.

**Checkpoint**: The repository ships a unit and a Compose file that restart the server.

---

## Phase 7: User Story 5 - Install a release without building it (Priority: P3)

**Goal**: Each release attaches a Linux archive per architecture with the exact tested binaries and the unit, the unit itself, and a Compose file pinned to the release's image.

**Independent Test**: From a release, unpack the amd64 and arm64 archives on matching hosts, follow the guide, start the service, and check search is Available. Start the release's Compose file and check the version in the `listening` line (spec US5).

### Implementation for User Story 5

- [X] T070 [US5] In `.github/workflows/release.yml`, in the per-architecture `test` job (runners `ubuntu-24.04` and `ubuntu-24.04-arm`) after the image test passes: create a container from `$IMAGE` (the job's tested digest), `docker cp` `/usr/local/bin/mailarkiv` and `/usr/local/bin/mailarkiv-search` out of it, start the extracted `mailarkiv serve` on a scratch data directory and a local port, check that its `listening` line reports `$MAILARKIV_VERSION` and that search reaches Available, stop it with SIGTERM, then pack `mailarkiv-$MAILARKIV_VERSION-linux-<arch>/` holding both programs (`0755`) and `deploy/mailarkiv.service` (`0644`) into `mailarkiv-$MAILARKIV_VERSION-linux-<arch>.tar.gz` and upload it with `actions/upload-artifact`. The job needs `actions/checkout` for `deploy/mailarkiv.service`, which it already has.
- [X] T071 [US5] In the `publish` job of `.github/workflows/release.yml`, add `actions/checkout` (with `persist-credentials: false`) and `actions/download-artifact` for both tarballs, generate `compose.yaml` from `deploy/compose.yaml` with the image set to `ghcr.io/maltehedderich/mailarkiv:$VERSION` and fail the job unless that line is present and `:latest` is absent, and pass the two tarballs, `deploy/mailarkiv.service`, and the generated `compose.yaml` to `gh release create`.
- [X] T072 [US5] Update `docs/OPERATIONS.md` with installing from a release: download the archive for the host's architecture, unpack it, install both programs to `/usr/local/bin/`, install `mailarkiv.service`, and continue with the host setup from T068; and using the release's `compose.yaml`. Update the deployment section of `README.md` to point at the release assets.
- [ ] T073 [US5] After the first release that includes T070–T071, run quickstart.md Scenario 4: unpack each architecture's archive on a matching host, start the service, confirm the version in the `listening` line and that search is Available, and confirm the release `compose.yaml` names `:<VERSION>`. Record the result in the release notes or a follow-up issue.

**Checkpoint**: A Linux operator installs MailArkiv from a release without mise, Go, Rust, or `musl-gcc`.

---

## Phase 8: Polish & Cross-Cutting Concerns

**Purpose**: Sizing at 5,000,000 messages, the remaining documentation, and the full check run.

- [X] T074 [P] Add `sizing recovery --data-dir DIR --results FILE` to `internal/sizing/cmd/sizing/main.go` and implement it in a new `internal/sizing/cmd/sizing/recovery.go`: on an already seeded archive, time Check integrity (through `archive.StartIntegrityCheck` and the opstatus result), `backup.Run` to `.data/sizing-backup.tar`, and `backup.Restore` into `.data/sizing-restored`, record peak memory and sizes, delete the backup and restored copy, and append the timings and the 4-hour targets to the results file in the existing `appendResults` style. Add `"internal/backup"` to the `"internal/sizing/cmd/sizing"` list in `internal/testkit/archtest/archtest_test.go`. Add a 50-message recovery measurement test to `internal/sizing/cmd/sizing/sizing_test.go`.
- [X] T075 Add a `[tasks."sizing:recovery"]` task to `mise.toml` that refuses to run without a seeded `.data/sizing`, builds `bin/mailarkiv-search` and `bin/sizing`, and runs `bin/sizing recovery --data-dir .data/sizing --results docs/research/search-sizing/README.md`. Add a `mise run sizing:recovery` row to the checks table and its name to the "Other tasks" list in `AGENTS.md` (manual, not part of `check`, needs the seeded sizing archive and about 120 GB of disk).
- [ ] T076 Run `mise run sizing:recovery` on the 4-core, 8 GiB Linux sizing host and record integrity check, backup, and restore times against the 4-hour targets in `docs/research/search-sizing/README.md` and in the backup section of `docs/OPERATIONS.md` (SC-006). If any target is missed, open an issue with the measurement rather than changing the target.
- [X] T077 [P] Update `README.md`: the status paragraph names backup, restore, and Check integrity; remove delivered items from Planned features.
- [X] T078 Review `docs/OPERATIONS.md`, `docs/ARCHITECTURE.md`, `docs/adr/0018-backup-archive-format.md`, and `README.md` against FR-025, FR-026, FR-027, and SC-007: every required statement is present, no text says backup or integrity verification is missing, no text says verification checks search-index checksums, and every local link resolves.
- [X] T079 Run `mise run check` (`lint`, `typecheck`, `test`, `audit`) and `mise run image:build` plus `mise run image:test`, then walk through quickstart.md Scenarios 1, 2, and 5 by hand. Report each check run, any that couldn't run with the reason, and the Linux-only tests that only CI confirmed.

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: No dependencies.
- **Foundational (Phase 2)**: Empty.
- **US1 (Phase 3)**: Depends on T001.
- **US2 (Phase 4)**: Code depends only on Setup. T037 needs US1's backup and restore commands, and T036, T053 edit files US1 also edits, so start US2 after US1.
- **US3 (Phase 5)**: Code is independent of US2, but T058–T064 edit `internal/web/status.go`, `status_test.go`, `frontend/src/lib/api/status.ts`, `status.test.ts`, `status/+page.svelte`, and `status.spec.ts` after US2 has changed them. Start after US2.
- **US4 (Phase 6)**: Independent of US1–US3 except for `docs/OPERATIONS.md` (T068). Can run alongside US2 or US3 if the docs edit is merged last.
- **US5 (Phase 7)**: Depends on US4 (T066, T067 are packaged) and on the release image from US1's smoke test (T025).
- **Polish (Phase 8)**: T074–T076 depend on US1 and US2. T077–T079 depend on all stories.

### Within User Story 1

- T002–T011 (tests) before T012–T024.
- T012, T013, T014 before T018. T015 before T018 and T024. T016, T017 before T018–T020.
- T018 before T019. T019 before T021. T020 before T022. T021, T022 before T023.
- T025 after T023 (the image must contain the commands).
- T026–T028 any time after T016 fixes the format; T029 last.

### Within User Story 2

- T030–T042 (tests) before T043–T052.
- T043 before T044. T044 before T045–T048. T047 before T048.
- T049, T050 before T051. T051 before T052.
- T053, T054 any time after T047; T055 last.

### Within User Story 3

- T056–T060 before T061–T064. T061 before T062 before T063 before T064. T065 last.

### Within User Stories 4 and 5

- T066, T067 before T068 and T069. T070 before T071. T072 after T070–T071. T073 after a release ships.

---

## Parallel Examples

### User Story 1

```text
# Tests, all in different files:
T002 internal/backup/format_test.go
T003 internal/identity/identity_test.go, internal/search/generation_test.go, internal/sqlitedb/sqlitedb_test.go
T004 internal/archive/recovery_test.go
T005 internal/backup/backup_test.go
T006 internal/backup/restore_test.go
T007 cmd/mailarkiv/backup_test.go
T008 cmd/mailarkiv/restore_test.go
T009 cmd/mailarkiv/crash_test.go
T010 cmd/mailarkiv/syscall_linux_test.go
T011 cmd/mailarkiv/markers_test.go

# Then the owning-module helpers:
T012 internal/sqlitedb/sqlitedb.go
T013 internal/identity/identity.go
T014 internal/search/generation.go
T017 internal/backup/path.go, sync_linux.go, sync_other.go
```

### User Story 2

```text
# Tests:
T030 internal/opstatus/bitset_test.go
T031 internal/opstatus/opstatus_test.go
T032 internal/archive/integrity_test.go
T033 internal/archive/retrieve_test.go, snapshot_test.go
T034 internal/archive/operations_test.go, capture_test.go
T035 internal/web/status_test.go
T038 frontend/src/lib/api/status.test.ts
T039 frontend/src/lib/status/integrity.test.ts
T040 frontend/src/lib/status/groups.test.ts

# After T044, backend and frontend work in parallel:
T045 internal/archive/retrieve.go, snapshot.go
T049 frontend/src/lib/api/status.ts
T050 frontend/src/lib/status/categories.ts, integrity.ts
```

### User Story 3

```text
T056 internal/archive/processed_test.go
T057 internal/search/report_test.go
T058 internal/web/status_test.go
T059 frontend/src/lib/api/status.test.ts
```

### User Story 4

```text
T066 deploy/mailarkiv.service
T067 deploy/compose.yaml
```

---

## Implementation Strategy

### MVP First (User Story 1)

1. Phase 1: T001.
2. Phase 3: US1 tests, then implementation, then T029.
3. **Stop and validate**: quickstart.md Scenario 1. Backup and restore are useful on their own, and `main` stays releasable.

### Incremental Delivery

The spec needs all five stories before the feature is done. Each phase still ends green and releasable:

1. US1: backup and restore (MVP).
2. US2: Check integrity, which also verifies a restore.
3. US3: the three counts.
4. US4: unit and Compose file.
5. US5: release archives.
6. Polish: sizing at 5,000,000 messages, README, full checks.

### One Developer, Parallel Side Work

US4 (T066–T069) touches only `deploy/` and one docs section, so it can run alongside US2 or US3. Merge its `docs/OPERATIONS.md` change last to avoid conflicts.

---

## Notes

- [P] tasks touch different files and depend on no unfinished task in the same phase.
- Tests from T029, T055, T065, T079 that skip on macOS (`*_linux_test.go`, `strace`, `/proc`) count as not run until they pass in CI on amd64 and arm64.
- T069, T073, and T076 need a Linux host, a published release, or the sizing host. Report them as not run until done.
- Commit after each task or logical group, with a scope such as `feat(backup)`, `feat(status)`, `docs(operations)`, or `ci(release)`.
