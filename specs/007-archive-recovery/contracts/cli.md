# Contract: Host Backup & Restore CLI

**Feature**: [spec.md](../spec.md)

All commands run with `syscall.Umask(0o077)` and sanitize any untrusted or OS-derived strings with `terminalSafe` before writing to stdout or stderr.

---

## 1. `mailarkiv backup`

### Synopsis

```text
mailarkiv backup --data-dir DIR --output PATH
mailarkiv backup --data-dir DIR --stdout
```

### Flags & Argument Validation (Exit Code `2`)

- `--data-dir DIR` (required, non-empty).
- Exactly one of `--output PATH` (non-empty) or `--stdout` (boolean).
- Passing both `--output` and `--stdout`, passing neither, unknown flags, or any positional argument prints the unified `usage` to stderr and exits `2` without touching the filesystem.

### Pre-Flight Refusals (Exit Code `1`, Before Writing Anything)

Checked in order before taking a catalog snapshot or creating `--output`:
1. `DIR` does not exist or is not a directory → `"That data directory holds no archive."`
2. Current effective UID (`os.Geteuid()`) does not equal `DIR`'s UID (even for root) → `"Run this as the user that owns the data directory."`
3. `<DIR>/.restore-in-progress` exists → `"That data directory holds an unfinished restore. Remove it and restore again."`
4. `<DIR>/catalog.db` does not exist → `"That data directory holds no archive."`
5. When `--output PATH` is set:
   - `PATH` equals or lies inside `DIR` (resolving symlinks through the longest existing parent) → refuse (`"The backup file can't be inside the data directory."`).
   - Parent directory of `PATH` does not exist or is not a directory → refuse.
   - `PATH` already exists (`os.Lstat` finds a file, directory, or symlink, including a dangling symlink) → refuse (`"The backup output path already exists."`).
6. `catalog.db` has `PRAGMA user_version` newer than this binary (checked without modifying `DIR`) → refuse with `sqlitedb.ErrNewerDatabase`.

### Streams, Progress & Final Report

| Mode | Standard Output (`stdout`) | Standard Error (`stderr`) |
| --- | --- | --- |
| `--output PATH` | Final summary report | 10-second progress lines (`So far: ...`) + errors/warnings |
| `--stdout` | Raw tar archive bytes **only** | 10-second progress lines + final summary report + errors/warnings |

- **Progress (every 10 s, stderr)**:
  `So far: <backed_up> of <total> originals backed up, <omitted> omitted (<bytes>).`
- **Final report** (stdout with `--output`, stderr with `--stdout`):
  ```text
  Messages in catalog: 1200
  Originals backed up: 1198
  Originals omitted:   2
  Bytes written:       9842176 (9.8 MB)
  Time taken:          1.4s

  Omitted originals (showing 2 of 2):
    message 42: deleted during backup
    message 91: damaged
  ```
  - Lists up to the first **1,000** omitted originals with message ID and reason (`missing`, `damaged`, `deleted during backup`), followed by `"... and <N> more omitted originals."` when omitted exceeds 1,000.
  - Omits the omitted list block when `Originals omitted` is `0`.
  - Contains no subjects, addresses, bodies, or file names.

### Exit Codes & Durability

| Code | Meaning |
| --- | --- |
| `0` | Backup finished and every original referenced by the catalog snapshot was included. |
| `3` | Backup finished as a valid restorable archive, but one or more referenced originals were omitted (`missing`, `damaged`, or `deleted_during_backup`). |
| `1` | Refused at pre-flight, or stopped by I/O error, `ENOSPC`, `EPIPE`, `SIGINT`, or `SIGTERM` (no `backup-complete.json` written; temp snapshot cleaned up). |
| `2` | Invalid arguments or flags. |

- With `--output PATH`: creates `PATH` via `O_CREATE|O_EXCL|O_WRONLY` (`0o600`), and before printing the final report and exiting `0`/`3`, flushes the tar writer, `fsync`s `PATH`, closes it, and `fsync`s `filepath.Dir(PATH)`.

---

## 2. `mailarkiv restore`

### Synopsis

```text
mailarkiv restore --data-dir DIR --input FILE
mailarkiv restore --data-dir DIR --stdin
```

### Flags & Argument Validation (Exit Code `2`)

- `--data-dir DIR` (required, non-empty).
- Exactly one of `--input FILE` (non-empty) or `--stdin` (boolean).
- Passing both `--input` and `--stdin`, passing neither, unknown flags, or any positional argument prints the unified `usage` to stderr and exits `2` without touching the filesystem.

### Pre-Flight Refusals (Exit Code `1`, Before Creating `DIR` or Writing Originals)

1. Target `DIR`:
   - If `DIR` exists (`os.Lstat`): refuse if symlink, non-directory, owned by another UID (`ownerRefusal`), or non-empty (if `.restore-in-progress` is present, note specifically that `DIR` holds an unfinished restore).
   - If `DIR` does not exist: refuse if parent directory does not exist or is not a directory.
2. Input source:
   - With `--input FILE`: refuse if `FILE` cannot be opened or is not a regular file (or readable stream).
   - Read and validate `backup-header.json` as the first tar entry: refuse non-MailArkiv tar/compressed/garbage inputs and refuse `format_version > 1` (or `< 1`) with a clear message before creating `DIR` or writing anything.

### Streams, Progress & Final Report

- **Progress (every 10 s, stderr)**:
  `So far: <restored> originals restored (<bytes>).`
- **Final report (stdout, only after durability barrier and removal of `.restore-in-progress`)**:
  ```text
  Messages in catalog: 1200
  Originals restored:  1198
  Originals omitted:   2
  Bytes written:       9812400 (9.8 MB)
  Time taken:          1.8s

  This backup omitted 2 originals. Start MailArkiv and run Check integrity on the Status screen to review them.
  ```
  - When `Originals omitted` is `0`, omits the reminder line.

### Exit Codes & Signals

| Code | Meaning |
| --- | --- |
| `0` | Restore verified all entries, flushed data and metadata to durable storage, and finalized `DIR` (including when the backup had omitted originals). |
| `1` | Refused at pre-flight, backup damaged/truncated/crafted, I/O error, `ENOSPC`, `SIGINT`, or `SIGTERM`. If anything was written, `.restore-in-progress` remains in `DIR`. |
| `2` | Invalid arguments or flags. |

- First `SIGINT`/`SIGTERM` cancels unpack cleanly, leaves `.restore-in-progress` intact, prints stop reason to stderr, and exits `1`; second signal exits via default OS behavior.

---

## 3. Existing Host Commands & Server Refusal on Unfinished Restore

When `<data-dir>/.restore-in-progress` exists:

| Command | Behavior | Exit Code |
| --- | --- | --- |
| `mailarkiv serve --data-dir DIR` | Refuses before creating `lock`, `tmp/`, or `catalog.db`; logs JSON `{"level":"ERROR","msg":"startup failed","cause":"storage","error":"...unfinished restore..."}` to stderr. | `1` |
| `mailarkiv account create` / `set-password` | Refuses before opening SQLite; prints clear refusal to stderr. | `1` |
| `mailarkiv import` | Refuses before opening archive or SQLite; prints clear refusal to stderr. | `1` |
| `mailarkiv backup` | Refuses before opening SQLite or creating `--output`; prints clear refusal to stderr. | `1` |
| `mailarkiv restore` | Refuses because `DIR` is non-empty (names unfinished restore); touches nothing. | `1` |
