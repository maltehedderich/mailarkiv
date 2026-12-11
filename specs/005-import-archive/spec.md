# Feature Specification: Import an Archive File

**Feature Branch**: `005-import-archive`

**Created**: 2026-12-11

**Status**: Draft

**Input**: [Issue #31](https://github.com/maltehedderich/mailarkiv/issues/31), "Import a tar or ZIP archive of .eml files from the host". The issue stays the record of scope and completion requirements.

## Scope

An operator imports a whole archive file of `.eml` files from another archiver in one run on the host. The command reports how many entries were imported, were duplicates, were rejected, or were ignored, lists the rejected entries with their reasons, and can run again safely. A running server lists, processes, and indexes the new messages without a restart, and each message's history says which archive file and entry it came from.

This feature sits outside the seven MVP slices. Its first user is a MailArchiva export: a `.tar.gz` holding 30,444 `.eml` files at `xx/yy/<hash>.eml`, the largest 48.5 MB. Nothing in the import knows about MailArchiva. Folder layout and file names carry no meaning, and the source is a label the operator types.

**In scope**

- A host command, `mailarkiv import --data-dir DIR --source LABEL FILE`, that reads one `.tar`, `.tar.gz` or `.tgz`, or `.zip` file, recognized by its content.
- Every regular entry whose name ends in `.eml`, in any folder, stored through the same capture as an import in the browser.
- A history entry for each message with the label, the archive file's name, the entry path, and the time, at most one per label and message.
- A report with four counts and the first 1,000 rejected entries' paths and reasons, a reason when the import stops, and an exit code a script can read.
- Imported messages listed, processed, and indexed by a running server without a restart.
- The new history entry in the message list, the message view, the history drawer, and the export manifest.
- Operator documentation and an ADR.

**Excluded**

| Excluded from this feature | Where it belongs |
| -------------------------- | ---------------- |
| Uploading an archive file in the web interface. A multi-gigabyte upload meets reverse proxy limits, and the file already sits on the host | Not planned |
| Importing a plain folder of `.eml` files. `tar czf` packs one first | Not planned |
| mbox, PST, and Maildir | Future (#12) |
| Unwrapping journal reports inside the archive | Future (#32) |
| Reading `manifest.json` or any other archiver's metadata, including the history in a MailArkiv export | No issue owns this yet |
| Archives inside archives | No issue owns this yet |
| Other compressions, such as `.tar.xz`, `.tar.bz2`, `.tar.zst`, `.7z`, and `.rar` | No issue owns this yet; decompress to `.tar` first |
| Encrypted ZIP entries, and ZIP compression other than stored and deflate | No issue owns this yet |
| Undoing an import, or deleting what it imported | Slice 5 (#13) |
| An import's progress or failures on the status screen | No issue owns this yet |
| Batching commits to import faster | Not planned until a measured run needs it |

## User Scenarios & Testing *(mandatory)*

All five stories are required before this feature is done. Priorities set the build order.

An **operator** runs MailArkiv and can use its host. An **administrator** is anyone with a local account. An **archive file** is the tar, tar.gz, or ZIP file the operator names. An **entry** is one item in it, and its **entry path** is the name the archive file gives it, folders included. The **label** is the text the operator passes with `--source`, such as `MailArchiva`. Each `.eml` entry ends **imported** (new bytes), a **duplicate** (bytes already archived), or **rejected** (nothing stored). Other entries are **ignored**. An import that ends before the last entry has **stopped**.

### User Story 1 - Import an archive file (Priority: P1)

The operator runs one command on the host, and every message in the archive file is archived with its exact bytes and a history entry that says where it came from.

**Why this priority**: An organization's mail history arrives as one export with tens of thousands of files. Importing 30,444 files one at a time in the browser isn't practical.

**Independent Test**: Build a `.tar.gz` in the `xx/yy/<hash>.eml` layout from synthetic messages, import it with a label, and compare each entry's SHA-256 with its stored original and its download. Pack the same messages as `.tar` and as ZIP and import each into a new archive.

**Acceptance Scenarios**:

1. **Given** a `.tar.gz` holding N `.eml` files at `xx/yy/<hash>.eml`, **When** the operator runs `mailarkiv import --data-dir DIR --source MailArchiva FILE`, **Then** the report shows N imported, 0 duplicates, 0 rejected, and 0 ignored, and the command exits 0.
2. **Given** that import, **When** an administrator downloads any of the messages, **Then** its bytes equal the entry's bytes.
3. **Given** that import, **When** an administrator opens a message's history, **Then** it has one entry with the label MailArchiva, the archive file's name, the entry path, and the time.
4. **Given** the same messages packed as `.tar`, `.tgz`, and ZIP with stored and with compressed entries, **When** each is imported into a new archive, **Then** each gives the same result, whatever its file name ends in.
5. **Given** an archive file holding bytes already archived by a browser import or an IMAP collection, or holding the same bytes in two entries, **When** it is imported, **Then** those entries count as duplicates, no second copy is stored, and each message gains one history entry for the label.
6. **Given** an export ZIP from MailArkiv, **When** it is imported, **Then** each `messages/<sha256>.eml` entry is imported or a duplicate, and `SHA256SUMS` and `manifest.json` count as ignored.
7. **Given** an archive file with entries ending in `.EML`, files with other endings, and folders, **When** it is imported, **Then** the `.EML` entries are imported, the other files count as ignored, and folders aren't counted.
8. **Given** a file that isn't a tar, tar.gz, or ZIP file, such as one `.eml` compressed with gzip, or a ZIP whose end is missing, **When** the operator imports it, **Then** the command refuses it with one line, reads no entry, and exits 1.

---

### User Story 2 - Know which entries weren't imported, and why (Priority: P1)

The report names every entry that wasn't stored and why. A damaged archive file stops the import with the counts so far, and the exit code tells a script how it ended.

**Why this priority**: The operator must be able to tell the old archiver's owner which messages didn't arrive. An import that half-finishes without saying so leaves gaps nobody looks for.

**Independent Test**: Import archive files with an empty entry, an entry without a header line, an entry of 150,000,001 bytes, a ZIP with one damaged entry, and `.tar.gz` files cut at several points, and check the report, the stop lines, and the exit codes.

**Acceptance Scenarios**:

1. **Given** an archive file whose `.eml` entries include one empty entry, one without a header line, and one of 150,000,001 bytes, **When** it is imported, **Then** those three are rejected, every other entry is imported, the report lists each rejected entry path with `empty`, `no header line`, or `larger than 150,000,000 bytes` in archive order, and the command exits 3.
2. **Given** an entry of 150,000,001 bytes whose header claims a smaller or a larger size, **When** it is imported, **Then** it is rejected after at most 150,000,001 of its bytes were read. An entry of exactly 150,000,000 bytes is imported.
3. **Given** a ZIP file with one entry whose data is damaged or cut short, **When** it is imported, **Then** that entry is rejected as `damaged or cut short`, nothing of it is stored, and the import continues with the next entry.
4. **Given** a ZIP file with an encrypted entry, or one compressed with a method other than stored or deflate, **When** it is imported, **Then** that entry is rejected as `compressed or encrypted in a way MailArkiv can't read`, and the import continues.
5. **Given** a `.tar.gz` cut inside a header, inside an entry, or before its gzip trailer, or with a wrong gzip checksum, **When** it is imported, **Then** the command prints `Checking the archive file…` and then `The archive ends early or is damaged. Nothing was imported.` on stderr, stores nothing, prints no report, and exits 1. A plain tar cut inside a header or an entry imports the entries before the cut, then stops with `The import stopped: the archive ends early or is damaged.`, prints the counts so far, stores nothing of the entry cut short, and exits 1.
6. **Given** an import that stopped while an entry was in progress, **When** the operator reads the output, **Then** it names that entry and says that running the same command again continues.
7. **Given** a script that runs the command, **When** the import finishes with nothing rejected, finishes with a rejection, stops, is refused before reading entries, or gets wrong arguments, **Then** the exit code is 0, 3, 1, 1, or 2.
8. **Given** a long import, **When** 10 seconds pass, **Then** a progress line shows the four counts so far.

---

### User Story 3 - Run it again safely (Priority: P1)

The operator can run the same import again after it finished, stopped, or was killed, and the archive ends with every entry stored once and one history entry per message for the label.

**Why this priority**: A long run gets interrupted: a closed terminal, a full disk, a server restart. Running it again must be the whole recovery.

**Independent Test**: Import an archive file twice and compare the message and history counts. Kill the command at each capture point during an entry, then run it again. Run two imports of the same file at once.

**Acceptance Scenarios**:

1. **Given** a finished import, **When** the same command runs again, **Then** the report shows 0 imported and every stored entry as a duplicate, and the archive has no new message and no new history entry.
2. **Given** an import killed at any point, including partway through storing an entry, **When** the same command runs again, **Then** every entry is archived once, each message has exactly one history entry for that label, and the second run's imported and duplicate counts add up to the entries the first run would have stored.
3. **Given** an import in progress, **When** the operator presses Ctrl-C or the process gets SIGTERM, **Then** the entry in progress finishes, the report and `The import stopped: it was interrupted.` print, and the command exits 1. A second Ctrl-C ends the process at once.
4. **Given** an import in progress, **When** a server starts on the same data directory and its recovery removes the import's temp file, **Then** the import stops with `a stored original couldn't be written` and names the entry, and running the same command again stores it.
5. **Given** two imports of the same archive file with the same label at once, **When** both finish, **Then** every entry is archived once, each message has one history entry for the label, and the two imported counts add up to the number of messages stored.
6. **Given** an archive file imported under the label MailArchiva, **When** it is imported again under a second label, **Then** every entry counts as a duplicate, and each message gains one history entry for the second label.

---

### User Story 4 - Use imported mail in the running server (Priority: P2)

Messages appear in the list, get processed, and become searchable while the server runs, and their history shows the label, the archive file, and the entry path.

**Why this priority**: The import is only useful once its mail can be found. It is built after the import itself, which the first three stories prove.

**Independent Test**: With the server running, import a `.tar.gz` and wait without restarting. The list shows the messages, each becomes processed, search finds one by a unique word, and its history and export manifest show the archive import entry.

**Acceptance Scenarios**:

1. **Given** a running server, **When** an import stores messages, **Then** the list shows them on its next load, processing reads them, and search finds each by a word in it, with no restart.
2. **Given** a message from an import, **When** an administrator opens its history, **Then** its entry shows the entry path in full, Imported from with the label, and Archive with the archive file's name.
3. **Given** a message not processed yet whose latest entry is an archive import, **When** it shows in the list or in its own view, **Then** it is named by the label and the entry path, as a collected message is named by its source and folder.
4. **Given** a message with an archive import entry, **When** it is exported, **Then** its manifest history lists that entry with kind `archive_import`, the label, the archive file's name, the entry path, and the time, matching the history drawer.
5. **Given** no running server, **When** the import runs, **Then** it works the same, and the next server start processes and indexes the messages.

---

### User Story 5 - Keep the host, the terminal, and the log safe from an archive file (Priority: P1)

An archive file from elsewhere can hold any names, links, and sizes. None of it can write outside the archive, follow a link, change the operator's terminal, or put names or mail into the server log.

**Why this priority**: The archive file is untrusted input that the command reads with the data directory owner's rights.

**Independent Test**: Import archive files with entries named `../../x.eml` and `/abs/x.eml`, links and devices named `.eml`, and names holding escape sequences and bidirectional characters, with marker strings in the label, names, and content. Run the command as root. Check the file system, the output, the server log, and the status screen.

**Acceptance Scenarios**:

1. **Given** entries named `../../x.eml` and `/abs/x.eml`, **When** they are imported, **Then** they are stored by their bytes, their names are recorded as given, and nothing is created outside the data directory's `blobs/` and `tmp/`.
2. **Given** a symbolic link and a hard link named `.eml`, a device, and a FIFO, **When** the archive file is imported, **Then** each counts as ignored, and no link is followed.
3. **Given** the operator runs the command as root, or as any user that doesn't own the data directory, **When** it starts, **Then** it refuses with `Run this as the user that owns the data directory.` and changes nothing, as the `account` commands do.
4. **Given** entry names holding an escape sequence, a carriage return, U+202E, and `\`, **When** any of them is printed in the report or the stop lines, **Then** each control or bidirectional character prints as `\u` with four hex digits, and `\` as `\\`.
5. **Given** a running server during an import, **When** the operator reads the server log and the status screen, **Then** neither holds an entry path, archive file name, label, or message content. The command's own log lines hold no names and no content.
6. **Given** a label that is empty after trimming, longer than 100 characters, or holds a control character, **When** the command runs, **Then** it refuses with `Source labels must have 1 to 100 characters and no control characters.` before opening the archive file.

### Edge Cases

Entries:

- **A folder**: Skipped and not counted. A MailArchiva export in the `xx/yy` layout has tens of thousands of them, and counting them would bury the ignored count.
- **A symbolic link, hard link, character or block device, FIFO, PAX global header, GNU sparse file, or any other entry that isn't a regular file**: Ignored and counted, whatever its name ends in.
- **A regular file whose name doesn't end in `.eml`, ignoring case**: Ignored and counted. `manifest.json`, `index.txt`, and `message.eml.gz` are ignored.
- **A regular file ending in `.eml`, `.EML`, or `.Eml`**: Stored. It ends imported, a duplicate, or rejected.
- **Old tar headers that mark a regular file with type `\0`**: A regular file.
- **macOS metadata files**: Archives made on macOS can hold a `._<name>` file beside each file, under `__MACOSX/` in a ZIP from Finder. One named `._x.eml` holds Finder data, not mail, so it is rejected as `no header line`.
- **The same bytes in two entries of one file**: The first is imported and the second is a duplicate. The message keeps one history entry for the label, with the first entry's path.
- **The same entry path twice in one tar**: Each is handled by its own bytes.
- **Bytes already archived whose stored original is missing or damaged**: The entry replaces the stored original, as Restored does for a browser import, and counts as a duplicate.
- **An entry that is itself a tar or ZIP file**: Ignored when its name doesn't end in `.eml`. Its entries aren't read.

Names:

- **Names that aren't valid UTF-8**, such as a ZIP name in an old code page: Each run of bytes that isn't valid UTF-8 becomes U+FFFD in the recorded name.
- **Names over 1,000 characters**, which tar's long-name extensions allow: Recorded as the first 499 characters, `…`, and the last 500.
- **Control characters, bidirectional characters, HTML, and `../` in names**: Recorded as given, printed with codes in the terminal, and shown with codes in the web interface. No name is used as a file system path.
- **Labels that differ only in case**, such as `MailArchiva` and `mailarchiva`: Two labels. Each gets its own history entry.
- **A label with spaces, U+200B, or U+FEFF at either end**: Trimmed, as source names are.

Archive files:

- **An archive file with no `.eml` entries**: Every count but ignored is 0, and the command exits 0.
- **An empty ZIP file**: Four zeros, exit 0.
- **An empty tar, holding only its end blocks**: It has no header to recognize, so it is refused as not a tar file.
- **A tar from before POSIX, without `ustar` in its first header**: Refused as not a tar file.
- **A plain tar cut exactly where an entry begins**: A tar has no index and no checksum over its data, so it reads as complete. A `.tar.gz` cut anywhere is refused, because the check reads it to its end first.
- **Damaged data inside a plain tar entry**: Stored as read. Tar checks its headers, not its data.
- **A wrong gzip checksum**: The check finds it before any entry is stored, and the command refuses the file.
- **A tar.gz that changes after its check**, such as one overwritten while the import runs: the import reads the gzip stream to its end again after the last entry, so damage stops it there. Entries already stored stay, and the import can't tell which of them came from changed bytes.
- **A ZIP file over 4 GiB or with more than 65,535 entries**: Read through its ZIP64 records.
- **A file still being copied**: A ZIP is refused, because its end is missing. A `.tar.gz` is refused by its check. A plain tar may read as complete if the copy ends where an entry begins.
- **FILE is a folder, a device, or a FIFO**: Refused before any entry is read.

Running:

- **No server running**: The import works the same. The next server start processes, indexes, and runs recovery, which removes any temp file a killed import left in `tmp/`.
- **A server restart during an import**: The server's recovery may remove the temp file of the entry in progress. The import then stops with `a stored original couldn't be written`, and a rerun stores the entry.
- **A server that listed an unreferenced original at its start, which the import then uses**: The status screen keeps listing it until the server's next restart.
- **An import restores the original of a message the server had skipped as missing or damaged**: The server processes it after its next restart.
- **Two imports at once**: Both run. Catalog writes queue, each set of bytes is stored once, and a label gets one history entry per message.
- **The disk fills during an import**: It stops with `the data directory's disk is full`. Entries already imported stay.
- **An import from a newer MailArkiv than the running server**: The command updates the catalog's tables, as `serve` does after an upgrade, and the older server keeps running on tables it doesn't know. Run the same version as the server.

## Requirements *(mandatory)*

### Functional Requirements

**Command**

- **FR-001**: The system MUST provide a host command, `mailarkiv import --data-dir DIR --source LABEL FILE`, that imports one archive file into the data directory's archive. A missing `--data-dir`, a missing or empty `--source`, or anything other than exactly one FILE MUST print the usage text and exit 2.
- **FR-002**: Before reading any entry, the command MUST refuse, with one line and exit 1, when the label is invalid; the data directory doesn't exist, doesn't belong to the current user, or holds no archive; FILE can't be opened, isn't a regular file, or isn't a tar, tar.gz, or ZIP file; a ZIP file's central directory can't be read; or the catalog can't be opened. It MUST NOT create a data directory.
- **FR-003**: The command MUST refuse to run as any user that doesn't own the data directory, with the `account` commands' check and message.
- **FR-004**: The label MUST be trimmed of whitespace, U+200B, and U+FEFF at both ends, as source names are. It MUST then be valid UTF-8 with 1 to 100 characters and no control characters. Labels MUST compare exactly as stored.
- **FR-005**: The format MUST be recognized from the file's content, never its name: gzip holding a tar, ZIP (including an empty ZIP), or tar.
- **FR-006**: The command MUST run while a server uses the same data directory, without taking the server's lock and without stopping it, and while no server runs.

**Entries**

- **FR-007**: Entries MUST be read in archive order. Folders MUST be skipped and not counted. An entry that isn't a regular file MUST be counted as ignored. A regular file whose name doesn't end in `.eml`, compared ignoring case, MUST be counted as ignored. Folder layout and names MUST NOT change what happens to an entry.
- **FR-008**: Each regular `.eml` entry MUST be stored through the same capture as a browser import: the same 150,000,000-byte limit, the same check for a header line, the same crash-safe order of writes, and the same SHA-256 content hash. The stored original MUST be the entry's bytes, unchanged.
- **FR-009**: The command MUST NOT trust a size in an entry's header. It MUST read at most 150,000,001 bytes of an entry and reject the entry as too large when the 150,000,001st byte arrives.
- **FR-010**: An entry with new bytes MUST count as imported. An entry whose bytes are already archived, from any source or earlier in the same file, MUST count as a duplicate and store no second copy. An entry that is empty, has no header line, or is too large MUST be rejected. In a ZIP file, an entry whose data is damaged or cut short, or that is encrypted or compressed with a method other than stored or deflate, MUST be rejected. A rejected entry stores nothing, and the import MUST continue.
- **FR-011**: Each imported or duplicate entry MUST add a history entry with the label, the archive file's name, the entry path, and the time, unless the message already has one for that label. A label MUST have at most one history entry per message.
- **FR-012**: The archive file's name MUST be FILE's last path element as typed. The entry path MUST be the entry's name as the archive file gives it, after the tar format's long-name extensions. Both MUST be recorded with each run of invalid UTF-8 replaced by U+FFFD, and shortened to at most 1,000 characters by keeping the start and end around `…`. The report MUST print the recorded form. No name MUST ever be used as a file system path.

**Stops**

- **FR-013**: Before storing anything from a tar.gz file, the command MUST read it to its end, through every entry and its gzip checksum, and MUST refuse with `The archive ends early or is damaged. Nothing was imported.` when it is cut short or damaged anywhere. The import MUST stop, keeping every entry already stored, when a tar file ends early or is damaged, or a tar.gz file is damaged when read again after its check; when reading FILE fails; when the disk is full; when a stored original or the catalog can't be written; when the catalog can't be read; and when interrupted. An entry in progress when it stops MUST NOT be stored in part.
- **FR-014**: The first SIGINT or SIGTERM MUST stop the import after the entry in progress finishes. A second MUST end the process the default way.

**Output**

- **FR-015**: Once entries started being read, the command MUST print the four counts on stdout, then the path and reason of the first 1,000 rejected entries in archive order and, when more were rejected, how many more, whether or not the import stopped.
- **FR-016**: When the import stops, the command MUST print the reason on stderr, the entry in progress when there was one, and that running the same command again continues.
- **FR-017**: The exit code MUST be 0 when the import finished with nothing rejected, 3 when it finished with a rejection, 1 when it stopped or was refused before reading entries, and 2 for wrong arguments.
- **FR-018**: While entries are read, the command MUST print a progress line with the four counts at most every 10 seconds.
- **FR-019**: Every path the command prints MUST show `\` as `\\`, and each control character, each bidirectional formatting character, and U+2028 and U+2029 as `\u` with four uppercase hex digits.

**Running server**

- **FR-020**: A running server MUST list, process, and index the messages an import stored, without a restart. When idle, it MUST start processing them within 5 seconds.
- **FR-021**: A server whose startup recovery removes the temp file of an entry in progress MUST NOT make that entry vanish silently: the import stops, and a rerun stores the entry.

**History and export**

- **FR-022**: The history drawer MUST show an archive import entry with the entry path in full, Imported from with the label, and Archive with the archive file's name. A row and a message's view MUST name a message whose latest entry is an archive import by the label and the entry path wherever they name a collection by source and folder. Every name MUST show as untrusted text, with codes for control and bidirectional characters.
- **FR-023**: The export manifest MUST record an archive import entry with kind `archive_import`, its time, the label, the archive file's name, and the entry path, matching the history drawer. `format_version` MUST stay 1, and the export file contract MUST say that readers skip history entries whose kind they don't know.

**Privacy**

- **FR-024**: The server log and the status screen MUST NOT contain an entry path, archive file name, label, or message content from an import. The command's JSON log lines MUST NOT contain them either. Only the report and the stop lines print entry paths.

**Upgrade**

- **FR-025**: The catalog update MUST keep every existing history entry with its ID, so each message's latest entry still names the same one, and MUST keep every index and reference intact.

**Documentation**

- **FR-026**: The operator guide MUST describe the command: who may run it, including through the container image; the formats and how they are recognized; what is imported, ignored, and rejected; labels and their history entries; the report, every rejection and stop reason with its words, and the exit codes; running it beside the server; reruns and kills; importing a MailArkiv export; and the known limits.

### Key Entities *(include if feature involves data)*

- **Archive file**: The one tar, tar.gz, or ZIP file the operator names. Only read.
- **Entry**: One item in the archive file: a folder, a regular file, or another kind. Has an entry path and, for a regular file, bytes.
- **Label**: The operator's name for an import's source, such as `MailArchiva`. 1 to 100 characters.
- **Archive import entry**: A history entry of a new kind, beside imports and collections. Holds the time, the label, the archive file's name, and the entry path. One per label and message.
- **Report**: The four counts, the first 1,000 rejected entries in archive order, and the stop, if any.
- **Rejection**: An entry path and one of five reasons: empty, no header line, too large, damaged or cut short, or unsupported compression or encryption.
- **Stop**: One of seven reasons, the entry in progress if any, and the cause.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: For a `.tar.gz` in the `xx/yy/<hash>.eml` layout holding the Slice 1 samples (valid mail, broken MIME, non-UTF-8 text, no `Message-ID`, mixed line endings, NUL bytes, no final line break) and an entry of exactly 150,000,000 bytes, every entry is archived, and each stored original and each download has the entry's SHA-256. The same holds for `.tar` and for ZIP with stored and with deflate entries.
- **SC-002**: A second run of the same import reports 0 imported and every stored entry as a duplicate, and the numbers of messages and history entries don't change.
- **SC-003**: For a kill at each of the seven capture points, from before the temp file is created to after the commit, during the first entry, a run of the same command afterward leaves every entry archived once, one history entry per message for the label, and counts that add up.
- **SC-004**: Each damaged archive file in the test set ends as specified, with the counts so far and the exit code: a `.tar.gz` cut in a header, inside an entry, and before its gzip trailer, and one with a wrong gzip checksum, are refused with nothing stored; a plain tar cut inside an entry stops; a ZIP without its end is refused; a ZIP with one damaged entry rejects that entry and imports the rest.
- **SC-005**: An entry of 150,000,001 bytes is rejected with at most 150,000,001 bytes of it read, whether its header claims less or more. An entry of exactly 150,000,000 bytes is imported.
- **SC-006**: With the server running and idle, every message of an import shows in the list on its next load and starts processing within 5 seconds of being stored. Search finds each by a unique word within the 60 seconds the operator guide promises for a new message, with no restart.
- **SC-007**: For entries named `../../x.eml` and `/abs/x.eml`, links named `.eml`, and a device, no file appears outside `blobs/` and `tmp/`, and links and devices count as ignored.
- **SC-008**: Entry names with ESC, CR, U+202E, and `\` print as `\u001B`, `\u000D`, `\u202E`, and `\\`.
- **SC-009**: With marker strings in the label, the archive file's name, entry paths, and message content, and the server running, no marker appears in the server log or in the status screen, and no content marker appears in the command's stderr.
- **SC-010**: Each ending gives its exit code: finished 0, finished with a rejection 3, stopped 1, refused 1, wrong arguments 2.
- **SC-011**: A synthetic `.tar.gz` of 30,444 entries in the `xx/yy/<hash>.eml` layout imports in one run on a host with 4 cores and 8 GiB of memory, and its time and rate are recorded in [research.md](research.md).
- **SC-012**: A catalog with history entries of both earlier kinds keeps every entry, its ID, every message's latest entry, every index, and every reference between tables after the update. The update's time on 1,000,000 history entries is recorded in [research.md](research.md).

### Issue #31 acceptance criteria

| Issue criterion | Requirements | Scenarios and outcomes |
| --------------- | ------------ | ---------------------- |
| A synthetic `.tar.gz` laid out as `xx/yy/<hash>.eml` archives every entry, and each downloads byte-identical to the entry | FR-005, FR-007, FR-008 | US1 scenarios 1, 2, 4. SC-001 |
| Running the same import again reports 0 imported and every entry as a duplicate, and adds no message and no source observation | FR-010, FR-011 | US3 scenario 1. SC-002 |
| Killing the command at any point and running it again leaves every entry archived once, with one observation per message for that label | FR-008, FR-011, FR-014, FR-021 | US3 scenarios 2 to 5. SC-003 |
| An entry that is empty, has no header line, is cut short, or exceeds 150,000,000 bytes is rejected with its path and reason, and the import continues. An oversized entry is refused after reading at most the limit plus one byte | FR-009, FR-010, FR-015 | US2 scenarios 1 to 4. SC-005 |
| A truncated or damaged archive stops the import with the counts so far. The exit code says whether it finished, finished with rejections, or stopped | FR-013, FR-015 to FR-017 | US2 scenarios 5 to 7. SC-004, SC-010 |
| Symbolic links, hard links, devices, and other non-regular entries are ignored and counted. No entry path is used as a file system path | FR-007, FR-012 | US5 scenarios 1, 2. SC-007 |
| With the server running, imported messages are listed, processed, and searchable without a restart | FR-006, FR-020 | US4 scenario 1. SC-006 |
| The command refuses to run as a user that doesn't own the data directory | FR-003 | US5 scenario 3 |
| Printed entry paths have control characters escaped. The server log receives no entry paths or message content | FR-019, FR-024 | US5 scenarios 4, 5. SC-008, SC-009 |
| The history shows import entries with their label, archive name, and entry path (scope) | FR-022, FR-023 | US4 scenarios 2 to 4 |

"Cut short" rejects and continues only in a ZIP file, where the central directory locates the next entry. Tar entries follow one another with no index, so an entry cut short in a tar or tar.gz is the archive ending early, which stops the import under the fifth criterion.

## Assumptions

Each choice fills a gap in the issue. [research.md](research.md) has the reasons and the alternatives.

- **Host command**: The issue excludes upload in the browser. The command reuses capture unchanged, as the browser import and IMAP collection do. [ADR 0015](../../docs/adr/0015-bulk-import-runs-as-a-host-command.md) records the decision.
- **No lock**: The server holds `<data-dir>/lock` so that two servers can't share a data directory. The import runs beside it, as the `account` commands do. SQLite queues the catalog writes, and capture already handles two captures of the same bytes at once.
- **Processing wakes every 5 seconds**: Processing woke only on captures in its own process. When idle, it now also looks for new messages every 5 seconds, which covers captures by any other process.
- **One history entry per label and message**: The first entry for a label wins, so reruns add nothing and the history shows where the bytes were first found under that label.
- **Folders aren't counted**: They hold no content, and the `xx/yy` layout has tens of thousands.
- **Format by content**: A name can be wrong; the first bytes can't.
- **Rejecting a damaged ZIP entry but stopping on a damaged tar**: A ZIP's central directory locates every entry, so one damaged entry doesn't hide the next. In a tar, damage leaves no reliable place to resume.
- **Failures go to the command's output**: The command has its own status, so a storage or catalog failure during an import shows in its stderr, not on the server's status screen.
- **The same version**: The command opens the catalog as `serve` does and applies any pending update. Operators run the same version as the server, which `docker compose exec` does by itself.
- **No batched commits**: Each entry is committed and flushed before the next, which keeps the crash rules of [ARCHITECTURE.md](../../docs/ARCHITECTURE.md) rule 3. [research.md](research.md) has the measured run.
- **Export format version 1 stays**: No release has shipped, so no reader outside this repository relies on the two kinds that exist. The contract adds the rule that readers skip kinds they don't know.
- **API**: As in earlier slices, the request interface serves the web interface and isn't published. The export file is.
- **Visual design**: `frontend/DESIGN.md` owns the visual system. This spec sets which names show where.
