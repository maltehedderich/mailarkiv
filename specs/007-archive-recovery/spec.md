# Feature Specification: Know the Archive Can Be Recovered

**Feature Branch**: `slice-6-backup`

**Created**: 2026-12-20

**Status**: Draft

**Input**: [Issue #8](https://github.com/maltehedderich/mailarkiv/issues/8), "Slice 6: Know the archive can be recovered", specified with the simplest reasonable solution. The issue stays the record of scope and completion requirements.

## Scope

An operator can see whether the archive is healthy, check every stored original against the catalog, take a backup while MailArkiv keeps running, restore it, and get search back without extra steps. Releases ship a systemd unit and a Compose file that start a killed server again.

Four choices keep this small:

- **A backup is a single uncompressed tar file without the search index.** Operators write it to a file or stream it to standard output (for compression, encryption, or off-host transfer), and restore it into an empty data directory with `mailarkiv restore` before starting the server, which already builds a missing index. Standard `tar` tools can also inspect a backup or extract an individual original.
- **The integrity check is one button on the status screen.** It has no command-line form and no schedule.
- **Check findings join the status screen's existing Problems list** instead of adding a second problem system. Check state and findings stay in memory until the next check finishes, a finding is resolved, or the server restarts. The log keeps them.
- **The `Indexed` count comes from the catalog's indexing progress** rather than adding a new search-process query, and shows as unknown whenever search is Unavailable or Needs rebuild.

Startup recovery, the failure list, Rebuild index, Retry processing, and the search process's restarts exist from earlier slices. This feature reuses them.

**In scope**

- Three counts at the top of the status screen: captured, indexed, and couldn't be read (moving couldn't be read out of Processing so it isn't repeated).
- **Check integrity** on the status screen. It checks the catalog and every stored original, replaces startup recovery's unreferenced list with its fresher scan, and reports missing, damaged, or unreferenced originals and a damaged catalog in Problems, each with a next step.
- Two host commands: `mailarkiv backup --data-dir DIR (--output PATH | --stdout)`, which writes a consistent uncompressed tar archive of the catalog and every original it references (without the search index or ephemeral state) while the server runs, and `mailarkiv restore --data-dir DIR (--input FILE | --stdin)`, which verifies and unpacks a backup into an empty data directory. `mailarkiv restore` refuses an unfinished or damaged backup, and the server and host archive commands refuse an unfinished restore.
- Backup, restore, and restore-drill procedures in the operator guide, for both host and container setups.
- A systemd unit and a Compose file in the repository and on each release, and a Linux archive per architecture with both programs from the same tested build as the image and the unit.
- Operator guide and architecture doc updates, and one ADR on the backup format and design.

**Excluded**

| Excluded from this feature | Where it belongs |
| --- | --- |
| Scheduling, rotating, compressing, encrypting, or moving backups off the host | The operator's tools, such as a systemd timer, `zstd`, `age`, `ssh`, or object-storage upload piped from `--stdout` (and back into `--stdin`). The guide says so |
| Incremental backups and catalog-only snapshots for external backup tools (such as restic or borg) | Planned for a later iteration once measured needs call for it; this slice ships a self-contained tar backup with no extra tooling required |
| Restoring into a running server, overwriting an existing archive, or restoring selected messages | Not planned. Restore targets an empty data directory, and standard `tar` can extract an individual original by hash if needed |
| Restoring mail into a mailbox | A later candidate in [the product scope](../../docs/PRODUCT.md) |
| Backing up the IMAP password key | The operator's job. The guide says so |
| Backing up or checking the search index | It is rebuilt after a restore. Needs rebuild already covers a damaged index |
| Removing unreferenced originals, or repairing an original in place | Not planned. Importing the original again or deleting the message already resolves a finding |
| Running the integrity check from the command line, on a schedule, or against a backup without restoring it | No issue owns this yet |
| Keeping check results across a restart | No issue owns this yet. The log keeps them |
| Disk encryption | The operator's job. The guide says so |
| deb or rpm packages, Helm charts, Kubernetes manifests | Not planned |

## User Scenarios & Testing *(mandatory)*

All five stories are required before this feature is done. Priorities set the build order.

An **operator** runs MailArkiv and can use its host. An **administrator** is anyone with a local account. The **archive** is the data directory: the catalog and the originals. An **original** is a message's stored bytes, named by their SHA-256. A **backup** is the uncompressed tar archive the backup command writes. **Restoring** verifies and unpacks a backup into an empty data directory with the restore command. A **finding** is one problem the integrity check reports.

### User Story 1 - Back up and restore the archive (Priority: P1)

The operator runs one command while MailArkiv keeps collecting mail. Later they restore the backup into an empty data directory and start the server. Every message comes back with its exact bytes and its history, and search works again once the automatic index build finishes.

**Why this priority**: This is the issue's riskiest assumption. Without a backup that restores, every other guarantee ends at the first disk failure.

**Independent Test**: Fill an archive through browser import, an archive file import, and IMAP collection, including the same bytes from two sources. Run a backup to a file and separately via `--stdout` while collection and imports continue. Restore each into a new data directory (from the file and via `--stdin`), start a server there, and compare every original's bytes and every message's history with the archive at the moment of the backup.

**Acceptance Scenarios**:

1. **Given** a running server with N messages, **When** the operator runs `mailarkiv backup --data-dir DIR --output PATH` (or `--stdout`), **Then** the command exits 0, reports N messages in the catalog and N originals backed up, and capture, collection, and search keep working throughout.
2. **Given** that backup restored into an empty data directory with `mailarkiv restore --data-dir NEWDIR --input FILE` (or `--stdin`), **When** the server starts on it, **Then** every message has the same ID, its download matches the original byte for byte, and its history lists the same sources, folders, labels, and times.
3. **Given** the restored archive, which has no index, **When** the server starts, **Then** it starts a clean automatic index build with no spurious rebuild failures or leftover Needs rebuild mark, search then finds every message it found at the time of the backup, and a later **Rebuild index** also finishes.
4. **Given** a message captured after the backup took its catalog copy, **When** the backup is restored, **Then** that message is absent, and the integrity check reports no finding about it.
5. **Given** invalid inputs—for backup, a data directory that holds no archive or an `--output` path that already exists (file, directory, or symlink) or lies inside the data directory; for restore, a target that isn't an empty directory (non-empty directory, file, or symlink), a file that isn't a MailArkiv backup (such as a compressed file or another tar archive), or a backup format newer than the binary—**When** the operator runs the command, **Then** it refuses with exit code 1 before writing anything.
6. **Given** a backup stopped by a full disk, broken pipe, Ctrl-C, or a kill (written to `--output PATH` or captured from `--stdout`), or a backup file whose bytes changed after creation, **When** the operator runs `mailarkiv restore` on it, **Then** it is recognizable as unfinished or damaged and `mailarkiv restore` refuses it with exit code 1, leaving no startable archive.
7. **Given** a restore stopped by a full disk, Ctrl-C, or a kill, **When** the operator looks at the target directory or starts the server on it, **Then** they can tell from its contents alone that it is unfinished, and the server and host archive commands refuse that directory with a clear error instead of creating an empty catalog.

---

### User Story 2 - Find damage with an integrity check (Priority: P1)

An administrator presses **Check integrity** on the status screen. MailArkiv reads every original, compares it with the catalog, and lists what is missing, damaged, or unreferenced, each with what to do next.

**Why this priority**: A backup of damaged data is still damaged. The operator must learn about damage while a good backup still exists, and must be able to verify a restore.

**Independent Test**: In a test archive, change one byte of one original, remove another, add a file with no catalog entry, and damage the catalog in a copy. Run the check on each and compare the findings with the planted damage. Run it on a healthy archive while imports and deletions continue, and expect no findings.

**Acceptance Scenarios**:

1. **Given** an original whose bytes changed on disk, **When** the check finishes, **Then** Problems lists a **Damaged original** with the message's ID, capture date, size, and hash, a link that opens the message view, and the next step, and the problem count includes it once.
2. **Given** an original removed from disk, **When** the check finishes, **Then** Problems lists a **Missing original** with the same details and next step.
3. **Given** a file among the originals that no message references, **When** the check finishes, **Then** Problems lists an **Unreferenced original** with its hash and size, replacing any older startup-recovery list so it appears and counts once.
4. **Given** a damaged catalog, **When** the check finishes, **Then** Problems shows **Catalog damaged** with the next step to restore from a backup.
5. **Given** a backup during which an administrator permanently deleted a message, **When** that backup is restored and checked, **Then** the check lists that message by ID as a **Missing original**, its link opens the message view where **Delete** is available, and deleting that message clears the finding immediately and leaves no leftover missing-original failure on the status screen.
6. **Given** a healthy archive with imports, collection, and deletions running during the check, **When** the check finishes, **Then** it reports no findings.
7. **Given** a running check, **When** any administrator presses **Check integrity** again, **Then** no second check starts and the screen shows the running one's live progress.

---

### User Story 3 - See the archive's health at a glance (Priority: P2)

The status screen opens with how many messages are captured, how many search can find, and how many couldn't be read, and shows the integrity check's state and action.

**Why this priority**: The status screen already shows each part's state. The totals make a gap between captured and indexed mail visible without adding numbers up.

**Independent Test**: Build an archive with known numbers of processed, unprocessed, unreadable, and not-yet-indexed messages, and compare the three counts with them while search is Available, Unavailable, and Needs rebuild.

**Acceptance Scenarios**:

1. **Given** an archive with C messages, of which I readable messages have been indexed and U couldn't be read, **When** an administrator opens the status screen, **Then** it opens with Captured C, Indexed I, and Couldn't be read U, without repeating Couldn't be read in the Processing section.
2. **Given** search is Unavailable or Needs rebuild, **When** the status screen loads, **Then** Indexed says the count is unknown instead of showing 0 or an untrusted count.
3. **Given** no check has run since the server started, **When** the status screen loads, **Then** the integrity section says so and offers **Check integrity**.

---

### User Story 4 - Come back after a crash (Priority: P2)

The operator installs the shipped systemd unit or Compose file. When the server process is killed, it starts again by itself, and IMAP collection carries on.

**Why this priority**: The server already restarts the search process. Nothing restarts the server itself unless the operator copies the right settings from the guide.

**Independent Test**: Run the server under the shipped unit, and separately under the shipped Compose file, with an IMAP source. Kill the server process with SIGKILL, deliver a message to the mailbox, and wait for it to be archived.

**Acceptance Scenarios**:

1. **Given** the server runs under the shipped systemd unit with an IMAP source, **When** its process is killed, **Then** systemd starts it again, and a message delivered during the outage is archived without operator action.
2. **Given** the server runs under the shipped Compose file, **When** its process is killed from outside the container, **Then** Docker starts it again, and collection resumes the same way.
3. **Given** either setup, **When** the operator stops the server with `systemctl stop` or `docker compose stop`, **Then** it stays stopped.

---

### User Story 5 - Install a release without building it (Priority: P3)

An operator on Linux downloads the archive for their architecture from a release, installs the two programs and the unit, and runs MailArkiv as a service. A container operator downloads the release's Compose file.

**Why this priority**: The issue asks for simple Linux and container releases. Today a Linux install without containers needs mise, Go, Rust, and `musl-gcc`.

**Independent Test**: From a release, unpack the amd64 and arm64 archives on matching hosts, follow the guide, and start the service. Start the Compose file and check the version in the `listening` line.

**Acceptance Scenarios**:

1. **Given** a release, **When** the operator unpacks its Linux archive and follows the guide, **Then** the server starts under systemd and search is Available, because both programs come from the same build.
2. **Given** a release, **When** the operator starts its Compose file, **Then** it runs that release's image with a restart policy and the hardening the guide describes today.

---

### Edge Cases

- **An original is missing or damaged during the backup.** The backup includes everything else, names each such message and why its original wasn't included (missing, damaged, or deleted during the backup), finishes as a valid restorable archive, and exits 3. Restoring that backup exits 0, reports how many originals the backup omitted, and reminds the operator to run Check integrity after starting.
- **A deletion's cleanup is pending at the snapshot.** The original that only the pending deletion holds isn't included and isn't reported. After a restore, cleanup resumes and treats the missing original as removed.
- **A backup taken while an index rebuild runs or while search shows Needs rebuild.** Restoring the backup starts a clean automatic index build, with no Needs rebuild mark and no spurious rebuild failure.
- **Streaming backup and restore through pipes.** `mailarkiv backup --data-dir DIR --stdout` writes only archive bytes to standard output and puts progress and the final report on standard error, so operators can pipe it to compression, encryption, or remote transfer without staging a second full copy locally. `mailarkiv restore --data-dir DIR --stdin` restores a piped tar stream in one sequential pass.
- **Restore target already exists and is empty.** Common with container volumes and pre-created directories. `mailarkiv restore` accepts it when owned by the same user and restricts its permissions to owner-only before writing.
- **Backup file damaged after creation or wrong file passed to restore.** A non-MailArkiv tar, compressed file, or unsupported backup format version is refused immediately before writing originals. A bit flip in an original or the catalog, a missing or extra entry, or a truncated archive missing its completion record fails `mailarkiv restore` with exit code 1 and leaves no startable archive.
- **Crafted tar passed to restore.** Entries outside the expected archive layout, path traversal, symlinks, hardlinks, device nodes, and duplicate entries are refused with exit code 1 and leave no startable archive.
- **Two backups run at once, or a backup runs during an import, rebuild, deletion, or integrity check.** Each finishes consistently. Nothing waits for the backup.
- **The server is stopped during the backup.** The backup works the same.
- **A backup from an older release is restored into a newer one.** Restore unpacks it unchanged and the server updates the catalog at its first start, as with any upgrade. For a backup from a newer release, an older binary refuses a newer backup format version in `mailarkiv restore` (exit code 1), and refuses a newer catalog schema at start with the existing `startup failed`, cause `catalog`. Running `mailarkiv backup` with an older binary against a newer catalog refuses with exit code 1 without modifying the data directory.
- **A restored archive with IMAP sources but another key, or none.** Sources show Needs attention or explain that collection needs the key, as today. Archived messages stay available.
- **A restore drill on the production host.** The operator restores the backup into a scratch directory or volume and runs the drill server on another port without the key, so it doesn't collect from the same mailboxes.
- **Accounts after a restore.** Passwords are those at backup time. No session or temporary sign-in lockout survives a restore, so everyone signs in again.
- **Unreferenced originals in the live archive.** The backup doesn't include them, because no message references them. Recovery and the check still list them in the live archive.
- **The originals directory or one of its subdirectories can't be read.** The check stops and shows its failure with the cause instead of silently skipping part of the directory or listing every message as missing.
- **Millions of findings, such as after an emptied originals directory.** The screen counts every finding by kind and lists the first 100. The navigation badge stays compact enough for a 360 px screen. The log records the first 1,000 findings plus the exact totals so it doesn't flood host logs.
- **Re-running an integrity check while previous findings are on screen.** The integrity section shows the new check's live progress while the previous findings remain visible in Problems until the new check finishes and replaces them.
- **The server restarts during a check.** The check ends. The screen shows that no check has run since the start.
- **A missing or damaged original was already reported during a download or processing, then found by Check integrity (or vice versa).** It appears under one unified category and next step and counts once for that message. Opening the message to delete it does not leave a lingering runtime failure once the message is deleted.
- **The startup keeps failing under the unit or Compose.** The unit and Compose keep or stop retrying as systemd and Docker do by default, and the journal or container log shows `startup failed` with its cause.

## Requirements *(mandatory)*

### Functional Requirements

**Backup**

- **FR-001**: `mailarkiv backup --data-dir DIR --output PATH` MUST create `PATH`, readable only by its user, holding an uncompressed tar archive containing: a leading format header identifying it as a MailArkiv backup and its format version, every original referenced by a point-in-time copy of the catalog (at its standard hash path so standard `tar` can extract individual originals), that catalog copy, and a trailing completion record with integrity metadata. `mailarkiv backup --data-dir DIR --stdout` MUST stream the same archive to standard output. The backup MUST leave out the search index, saved search-index state (generations, running rebuilds, and any Needs rebuild mark), temporary files, the lock, sign-in sessions, temporary sign-in lockouts, and the key.
- **FR-002**: The backup MUST run whether or not the server runs, as the user that owns the data directory, with the same refusal as the account commands for anyone else. It MUST work in the shipped read-only container setup via `--stdout` without extra writable mounts, and MUST NOT stop, pause, or block capture, collection, processing, search, rebuilds, or deletions.
- **FR-003**: The backup MUST check every included original against its hash before writing it into the archive. An original that is missing, damaged, or removed by a deletion during the backup MUST NOT be written into the archive, and both the backup's report and its completion record MUST record the omission (with the report naming each message ID and reason). Everything else MUST still be backed up and the archive MUST finish as a restorable backup. Originals that only a pending deletion holds MUST NOT be included or reported.
- **FR-004**: Before writing anything, the backup MUST refuse: a data directory that doesn't exist, holds no archive, holds an unfinished restore, or has a catalog newer than the binary (without modifying the data directory); an `--output` path that already exists (file, directory, or symlink), whose parent directory doesn't exist, or that equals or lies inside the data directory (including through symlinks). Passing both `--stdout` and `--output`, passing neither, or passing unexpected positional arguments MUST exit with code 2.
- **FR-005**: When it finishes, the backup MUST print the messages in the catalog, the originals backed up, the bytes written, the time taken, and the first 1,000 originals it didn't include with their reasons and a count of the rest. While it runs, it MUST print progress on standard error every 10 seconds. With `--output`, the final report MUST go to standard output; with `--stdout`, both progress and the final report MUST go to standard error so standard output holds only archive bytes. Exit codes MUST follow the import command: 0 when every referenced original was included, 3 when some weren't, 1 when it stopped or refused, and 2 for wrong arguments. Printed text MUST NOT be able to change the terminal, as with the import command.
- **FR-006**: A backup that stops for a full disk, a broken pipe, a read or write error, Ctrl-C, SIGTERM, or a kill—whether written with `--output` or captured from `--stdout`—MUST be recognizable as unfinished from its contents alone (lacking its trailing completion record). Before reporting success when writing with `--output`, all written backup data and parent directory metadata MUST be flushed to durable storage.

**Restore**

- **FR-007**: `mailarkiv restore --data-dir DIR --input FILE` and `mailarkiv restore --data-dir DIR --stdin` MUST restore a finished backup into `DIR`, creating `DIR` or using an existing empty directory owned by the current user, restricted to owner-only permissions. Before writing originals, restore MUST refuse: a target `DIR` that is a file, symlink, non-empty directory, or owned by another user; an input that isn't a MailArkiv backup archive or has a backup format version newer than the binary. Passing both `--stdin` and `--input`, passing neither, or passing unexpected positional arguments MUST exit with code 2.
- **FR-008**: `mailarkiv restore` MUST stream the backup in a single sequential pass (supporting `--stdin`), accept only regular files at valid archive layout paths (refusing path traversal, unexpected paths, symlinks, hardlinks, special files, or duplicate entries), verify every restored original against its hash, verify the restored catalog and original count against the trailing completion record, and flush all written data and directory metadata to durable storage before finalizing `DIR`. While it runs, it MUST print progress on standard error every 10 seconds. When it finishes, it MUST print the messages in the catalog, the originals restored, how many originals were omitted by the backup (when nonzero, directing the operator to run Check integrity after starting), the bytes written, and the time taken, with exit code 0 (1 on refusal or failure, 2 for wrong arguments). Printed text MUST NOT be able to change the terminal.
- **FR-009**: A restore that stops for a full disk, a damaged or truncated backup, a read or write error, Ctrl-C, SIGTERM, or a kill MUST leave `DIR` recognizable as unfinished from its contents alone (when anything was written), and the server and host archive commands MUST refuse to start or operate on an unfinished restore directory with a clear error instead of creating an empty catalog.
- **FR-010**: A finished restore MUST start as an archive under the same or a later release with no other step. The restored archive MUST hold every message the backup's catalog holds, with the same ID, original bytes, and history. The server MUST start a clean automatic search index build (with no leftover Needs rebuild mark or spurious rebuild failure), resume pending deletion cleanup, and collect from IMAP sources from where the backup left off when given the same key.

**Integrity check**

- **FR-011**: The status screen MUST offer **Check integrity** to signed-in administrators, with the existing protection against cross-site requests. At most one check MUST run at a time.
- **FR-012**: The check MUST read every original that a message references and compare its bytes with its hash, find every file among the originals that no message references, and check the catalog's own consistency. Originals held only for a pending deletion's cleanup MUST NOT be reported as missing, damaged, or unreferenced.
- **FR-013**: The check MUST report four kinds of finding in the status screen's Problems section, unified with existing runtime missing/damaged and unreferenced reporting so each problem uses one name and one next step:
  - **Missing original** and **Damaged original**, with message ID, capture date, size, hash, and a link that opens the message view (where Delete and History are available). Next step: import the original again, for example by extracting the file named by the hash from an older backup, or delete the message if it was deleted on purpose, such as during a backup.
  - **Unreferenced original**, with hash and size. Next step: none needed. Importing the same file again uses it.
  - **Catalog damaged**. Next step: stop the server and restore the latest backup.
- **FR-014**: The check MUST NOT report a finding caused only by a capture, import, or deletion that ran during it.
- **FR-015**: While it runs, the check MUST show originals checked out of the total, and the status screen MUST refresh that progress automatically without moving keyboard focus. It MUST run in the background, so the administrator can leave the page, and capture, search, and the rest of the interface MUST keep working.
- **FR-016**: When a check finishes, it MUST replace startup recovery's unreferenced list and any earlier check's findings. The screen MUST show the finish time, a count per kind, and the first 100 findings. Each distinct finding MUST add to the problem count without double-counting an unreferenced original from recovery or a missing/damaged original already recorded for the same message. The navigation problem-count badge MUST stay compact on narrow screens (for example, `999+` above 999 while Status shows exact totals).
- **FR-017**: Results MUST stay until the next check finishes or the server restarts, except that permanently deleting a message MUST clear any missing- or damaged-original finding and runtime failure for that message, and re-importing a matching original MUST clear its finding. While a later check runs, previous findings stay visible until the new check finishes. If the check can't read the originals directory or list one of its subdirectories, it MUST stop and show the cause.
- **FR-018**: The log MUST record the check's start, its end with exact counts per kind, and one line per finding up to 1,000 findings per run (noting how many more were omitted if capped). Log lines and the screen MUST NOT contain message content, addresses, names, or file names.

**Health**

- **FR-019**: The status screen MUST open with three counts: Captured (messages in the archive, excluding pending deletions), Indexed (readable processed messages reached by the active search index, or the building index during a first build), and Couldn't be read (moved out of the Processing section so it is not repeated). Indexed MUST say it is unknown while search is Unavailable or Needs rebuild.
- **FR-020**: The status screen MUST show the integrity check's state: not run since the start, Checking with progress (alongside the last finish time if one already ran), finished at a time with no findings or with their count per kind, or stopped with a cause.
- **FR-021**: New screens and controls MUST follow [the design guide](../../frontend/DESIGN.md), work with the keyboard alone, announce state changes, and fit a 360 px viewport without horizontal scrolling.

**Restart and releases**

- **FR-022**: The repository and each release MUST ship a systemd unit that runs the server as the `mailarkiv` user with the data directory and key path from the guide, restarts it after any exit except an operator's stop (`systemctl stop`), and restricts writes to the data directory (plus private temporary space needed by the catalog engine).
- **FR-023**: The repository and each release MUST ship a Compose file that keeps today's hardening and restarts the server after any exit except an operator's stop (`docker compose stop`). Each release's copy MUST name that release's image tag.
- **FR-024**: Each release MUST attach a Linux archive for amd64 and for arm64 containing the exact server and search programs from the tested release build (the same binaries as the container image) and the systemd unit.

**Documentation**

- **FR-025**: The operator guide MUST describe:
  - creating the key before starting the service in host setup (matching the container setup, and noting how to omit it when not using IMAP),
  - running `mailarkiv backup` (to a file or via `--stdout`, including piping to compression, encryption, or off-host transfer) on a host install and in the container setup (where the container filesystem is read-only),
  - its report, exit codes, and how automated backup scripts and timers should handle exit code 3 versus exit code 1,
  - how to tell a finished backup from an unfinished one, and how to extract an individual original from a backup with `tar`,
  - running `mailarkiv restore` (from a file or via `--stdin`) for a host install and for the container, how to recognize and clear an unfinished restore, and a restore drill into a scratch directory or volume on another port without the key,
  - what a restore doesn't bring back (messages captured after the backup, sessions, sign-in lockouts, and passwords set since) and that messages deleted after the backup come back.
- **FR-026**: The operator guide MUST state that disk encryption is the operator's job, that the IMAP password key needs its own backup kept apart from archive backups, and that older backups keep deleted messages until rotation expires them. It MUST remove the statements that integrity verification and built-in backup aren't built. [The architecture guide](../../docs/ARCHITECTURE.md) MUST be updated to describe the tar backup archive and remove the outdated statement that verification checks the search index's checksums.
- **FR-027**: An ADR MUST record the backup archive format (an uncompressed tar containing a leading header, referenced originals, catalog snapshot, and trailing completion record, without the search index) and the streaming backup and restore design.

### Key Entities

- **Backup**: An uncompressed tar archive with a leading format header, every original referenced by the catalog snapshot (at its standard hash path), the catalog copy from one moment (stripped of sessions, lockouts, and search-index state), and a trailing completion record with integrity metadata. It is complete or unfinished, and the command's report lists any originals it couldn't include.
- **Restore**: One run of `mailarkiv restore`, verifying and unpacking a backup archive into an empty data directory. Until it finishes and flushes to durable storage, the target directory is unfinished and refused by the server and host archive commands.
- **Integrity check**: One run, started by an administrator. It is running with progress, finished with findings, or stopped with a cause. At most one runs at a time, and its results replace earlier check findings and startup recovery's unreferenced list until the next check finishes, individual findings are resolved, or the server restarts.
- **Finding**: One problem the check found. Its kind is missing original, damaged original, unreferenced original, or catalog damaged. It carries the message ID, capture date, hash, and size where they apply, and a next step unified with runtime status reporting.
- **Health counts**: Captured, Indexed, and Couldn't be read, computed when the status screen loads.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: In a restore drill on an archive filled by all three capture paths—tested both with a tar file and streamed via `--stdout` / `--stdin`—100% of originals match byte for byte and 100% of history entries match the archive at the moment of the backup.
- **SC-002**: After a restore (including from a backup taken during a rebuild or while Needs rebuild was set), the server starts a clean automatic index build with no spurious rebuild failures, search returns the same messages for the same queries as before the backup once the build finishes, and no operator step is needed after restoring and starting.
- **SC-003**: With one changed original, one removed original, one extra file, and a damaged catalog planted, the check reports exactly those four findings, each with its next step and without double-counting against startup recovery or runtime read failures. On a healthy archive with imports and deletions running during the check, it reports none.
- **SC-004**: A message deleted during a backup appears in that backup's report, and after the restore it appears as a named Missing original whose link opens the message view. Deleting that message clears the finding immediately, leaves no runtime missing-original failure behind, and stays absent at the next check.
- **SC-005**: After the server process is killed, the shipped unit and the shipped Compose file each have it answering requests again within 30 seconds, and a message delivered during the outage is archived within 6 minutes of the restart.
- **SC-006**: At 5,000,000 messages on the sizing host, a backup finishes within 4 hours, a restore within 4 hours, and an integrity check within 4 hours (using the existing 2 h 44 min full-rebuild measurement for the 8-hour post-restore index build target). The results join [the sizing results](../../docs/research/search-sizing/README.md) and the guide.
- **SC-007**: A review of the operator guide and architecture guide finds each statement FR-026 requires, and finds no claim that backup or integrity verification is missing or that verification checks search-index checksums.

## Assumptions

- Operators schedule, compress, encrypt, rotate, and copy backups off the host with their own tools (for example by piping `--stdout` through `zstd`, `age`, or `ssh`). One command run makes one full uncompressed tar backup.
- A full uncompressed tar per backup is acceptable at the supported size: about 40 GB of originals plus tar framing at the sizing test's 7.9 KB average (and operators who want smaller backups pipe `--stdout` through a compressor). Incremental or catalog-only backup support for external deduplicating tools is deferred to a later iteration.
- Taking a point-in-time catalog snapshot needs temporary space roughly equal to the catalog size (not the originals) and cleans it up when finished.
- The backup destination (when writing with `--output`) and the restore target directory honor flush requests like the data directory. Neither command checks free space ahead of time; each stops when the disk is full.
- "Failed" in the issue's captured, indexed, and failed counts means Couldn't be read. Processed with problems stays in the Processing section, and capture failures stay in the failure list.
- Unreferenced originals in the live archive are leftovers of captures that never confirmed, so a backup leaves them out.
- IMAP collection keeps its progress in the catalog, so a restored archive with the same key collects mail delivered since the backup while it is still in the mailbox.
- A backup holds the same personal data as the archive and needs the same protection. A backup written with `--output` gets owner-only permissions; protecting streamed copies and off-host copies is the operator's job.
- Every administrator sees the whole archive, so any administrator may start a check, as with Rebuild index.
- The sizing measurement in SC-006 runs with the existing manual `mise run sizing` task (or a sizing step reusing its seeded 5,000,000-message archive), not with `mise run check`.
