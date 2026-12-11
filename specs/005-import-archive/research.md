# Research: Import an Archive File

Each section records a decision, why it was made, and what else was weighed. Facts about Go's readers come from the Go 1.27.5 source on the development host (`src/archive/tar/reader.go`, `src/archive/zip/reader.go`). Facts about MailArkiv come from the code at commit `a0c1f01` and the branch's work in progress on 2026-12-11.

## Where the import runs

### A host command

**Decision**: `mailarkiv import --data-dir DIR --source LABEL FILE` runs on the host, reads the archive file from the host's disk, and stores each entry through the capture that browser imports and IMAP collection use. [ADR 0015](../../docs/adr/0015-bulk-import-runs-as-a-host-command.md) records it.

**Rationale**:

- The archive file is already on the host. The first one is a MailArchiva export of 30,444 messages, several gigabytes in all.
- Capture holds every rule that keeps an original safe: the limit, the head check, the temp file, the fsyncs, the rename, and the commit. Running each entry through it adds no second write path.
- The `account` commands set the pattern: a host command with `--data-dir`, the same ownership check, and output on stdout and stderr.

**Alternatives considered**:

- Upload in the browser. A multi-gigabyte body meets reverse proxy limits, such as nginx's 1 MiB default for `client_max_body_size`, and the browser would read a file that already sits beside the server. The issue excludes it.
- A server endpoint that reads a path on the host. It turns a signed-in session into a way to read any file the server's user can read.

### No lock

**Decision**: The command doesn't take `<data-dir>/lock`, so it runs while a server runs, and two imports can run at once.

**Rationale**:

- The lock keeps two servers off one data directory. The import doesn't process, index, or recover, so it needs none of what the lock protects.
- SQLite queues writes: `sqlitedb.Open` gives each process one writer connection that takes the lock at `BEGIN`, and its busy timeout waits up to 5 seconds for the other process's write. Each capture's transaction is short.
- Capture already handles two captures of the same bytes at once. Each writes its own temp file, the rename is atomic, and the catalog's unique hash decides which row is new. `TestConcurrentArchiveEntries` races two of them.
- Requiring the server to stop would make the operator choose between an import and a working archive for as long as a large one runs.

**Alternatives considered**: Taking the lock and refusing while a server runs. Sending the entries to the server over a socket, which adds an interface that fails when no server runs.

**Consequences across processes**: A server that starts during an import runs recovery, which removes everything in `tmp/`, including the temp file of the entry in progress. Capture then fails to rename it and reports `storage_write_failed`, so the import stops and names the entry, and a rerun stores it. The server's list of unreferenced originals and its set of skipped messages live in its memory, so an import changes neither: a listed original that the import then uses stays listed until the server's next restart, and an original restored for a message the server skipped is processed after that restart.

### Processing wakes every 5 seconds

**Decision**: When idle, processing looks for new messages every 5 seconds, beside the signal it gets from a capture in its own process. A poll doesn't clear the skipped set. This landed first, in commit `a0c1f01`.

**Rationale**: Processing woke only on its own process's captures, so a message the command stored waited for the next browser import, the next collection, or a restart. One query for the next unprocessed message every 5 seconds costs little. The search indexer follows processing, so it needs no change.

**Alternatives considered**:

- inotify or fsnotify on `blobs/` or the catalog. A dependency, or Linux-only code with a fallback for macOS.
- A socket or a signal from the command to the server. A second interface that does nothing when no server runs.
- `PRAGMA data_version`, which tells a connection that another one changed the database. It is per connection, and processing reads through a pool.
- 1 second. Five times the queries for little gain against an import that runs for minutes.

## Reading the archive file

### Format by content

**Decision**: The first bytes decide. `1f 8b` is gzip, and must hold a tar: after decompressing, the first header needs `ustar` at offset 257. `PK\x03\x04`, or `PK\x05\x06` for an empty ZIP, is ZIP. `ustar` at offset 257 is tar. Anything else is refused with `That file isn't a tar, tar.gz, or ZIP file.` A ZIP whose central directory can't be read is refused with `That ZIP file can't be read. Its end is missing or damaged.`

**Rationale**:

- Names lie: a `.zip` renamed `.tar.gz`, a `.tgz`, or a file with no ending.
- A gzip of one `.eml` would otherwise fail on the first header as a damaged tar, which reads as a stop when it is the wrong kind of file.
- ZIP reads its central directory from the file's end through `io.ReaderAt`, so it reads the `*os.File` directly. Tar streams.
- FILE must be a regular file. It is checked before opening, because opening a FIFO waits for a writer.

**Alternatives considered**: Trusting the name's ending. Running `file` or libmagic, a dependency for three formats.

**Limits**: An empty tar, holding only its two zero blocks, has no header, so it is refused. So is a tar from before POSIX, which lacks `ustar`. `.tar.xz`, `.tar.bz2`, `.tar.zst`, `.7z`, and `.rar` are refused; the operator decompresses to `.tar` first.

### Which entries count

**Decision**: Folders are skipped and not counted. An entry that isn't a regular file is ignored: symbolic and hard links, character and block devices, FIFOs, PAX global headers, GNU sparse files (type `S`, or any PAX record whose key starts with `GNU.sparse.`), and any other type. A regular file whose name doesn't end in `.eml`, ignoring case, is ignored. Every other entry is stored. Tar's regular type is `tar.TypeReg`, never `FileInfo().Mode()`. Go turns the old type `\0` into `TypeReg`, or `TypeDir` for a name ending in `/`. ZIP's regular type is `Mode().IsRegular()` and not a folder.

**Rationale**:

- Folders hold nothing. The `xx/yy` layout has up to 65,792 of them, and counting them would bury what the ignored count is for.
- Links point at other entries or at the host. Storing a link's target would follow it, and storing a hard link's bytes would need the entry it names.
- Go reads a sparse file back with zeros for its holes, at whatever size its header claims, up to 2^63 bytes, and gives the PAX form the regular type. Those zeros aren't the file's bytes, and a 200-byte tar.gz that claims 2^62 bytes would take years to read.
- The issue asks for every `.eml` file in any folder, so the layout and the file's own name carry no meaning.

**Alternatives considered**: Counting folders as ignored. Importing every regular file and letting capture's head check refuse what isn't mail, which would list `manifest.json` and `SHA256SUMS` as rejected and exit 3 for a clean MailArkiv export.

### Reading at most the limit plus one byte

**Decision**: An entry's bytes go to capture through `io.LimitReader(entry, archive.MaxSize+1)`. Capture rejects it as too large once the 150,000,001st byte arrives. The size in a tar or ZIP header is never read for this.

**Rationale**: Headers are written by whoever made the file. A ZIP header that claims 10 bytes for a 200 MB entry, or a tar header that claims more than the data that follows, must not change how much is read or what is stored.

### A damaged ZIP entry is rejected; a damaged tar stops

**Decision**: In a ZIP, an entry whose data fails its CRC, ends early, or won't decompress is rejected as `damaged or cut short`, and the import goes on. An encrypted entry, found by bit 0 of its flags before opening, and one with a method other than stored or deflate (`zip.ErrAlgorithm`) are rejected as `unsupported`. In a tar or tar.gz, any damage stops the import with `archive_damaged`. An error reading FILE itself, a `*fs.PathError`, stops with `read_failed` in both.

**Rationale**:

- A ZIP's central directory locates every entry, so damage in one doesn't hide the next. Its CRC is checked as the entry is read, before capture commits, so nothing of a damaged entry is stored.
- Tar entries follow one another with no index. After damage, the next header's place is unknown, and guessing could read message bytes as a header.
- A cut short tar entry is therefore the archive ending early. The issue's "cut short" rejection applies to ZIP entries.

### Checking a tar.gz before storing

**Decision**: Before storing anything from a tar.gz, the command reads it once from start to end through the same readers the import uses: every tar header and every entry's stored bytes, then the gzip stream to its end. The tar reader's `Next` reads past each entry's stored bytes and fails when they end early. The check never reads an entry through the tar reader, which would expand a sparse file to its claimed size. Any damage refuses the file with `The archive ends early or is damaged. Nothing was imported.` and exit 1. Then it rewinds the file and imports. After the tar's end, the import reads the gzip stream to its end again and stops with `archive_damaged` on an error there.

**Rationale**: Go checks gzip's CRC-32 and length only at the end of the stream. Checking only after the entries would store entries from damaged bytes first, with no way to say which. Reading the file twice costs little: 3.7 s of the 141 s measured run. The second check at the end catches a file that changed between the two reads.

**Alternatives considered**: Checking at the end only, and telling the operator to run `gzip -t` first: it leaves wrong bytes stored when the operator skips the advice. Hashing the file during the check and comparing during the import: it would catch a changed file earlier, but the end check already stops on one, and a file overwritten while an import reads it is the operator's mistake.

**Limit**: A plain tar has no checksum over entry data at all, so it isn't checked.

### Names

**Decision**: The archive file's name is FILE's last path element as typed. The entry path is `tar.Header.Name`, after PAX and GNU long names, or `zip.File.Name`. Both are recorded with each run of invalid UTF-8 replaced by U+FFFD and shortened to 1,000 characters: the first 499, `…`, and the last 500. The report prints the recorded form. No name is ever joined to a path. Go's `ErrInsecurePath` from either reader is ignored for the same reason.

**Rationale**:

- The catalog's columns and JSON hold valid UTF-8, and the snapshot refuses anything else.
- Tar's long names have no length limit. 1,000 characters keeps real paths whole, and `xx/yy/<hash>.eml` is far shorter. Keeping both ends keeps the folder and the file name, as `collect` does for long folder names.
- `shorten` is copied from `internal/collect/classify.go`. A shared package for one 8-line function adds a boundary for no second use.

**Alternatives considered**: Refusing an entry with a long or invalid name, which loses mail over a name. Storing raw bytes in a BLOB column, which every reader would then have to decode.

## Recording

### One history entry per label and message

**Decision**: A unique index on `(source_label, message_id)` for archive import rows, and `INSERT … ON CONFLICT DO NOTHING`. The message's latest entry moves only when a row was inserted. Labels compare exactly, so `MailArchiva` and `mailarchiva` are two labels.

**Rationale**:

- A rerun must add nothing, and a killed run that stored the original but not its row must add the row on the rerun. The index does both in the capture's own transaction.
- The first entry path for a label wins. The history then shows where the bytes were first found under that label.
- Folding case would need a rule for every script. The operator types the label, so typing it the same way each time is in their hands.

**Alternatives considered**: One entry per entry path, which grows with every duplicate in the file and makes reruns depend on the same paths. One entry per archive file name, which a renamed copy of the same export would double.

### Labels

**Decision**: Trim whitespace, U+200B, and U+FEFF at both ends, as source names are trimmed. Then require valid UTF-8, 1 to 100 characters, and no control characters.

**Rationale**: The same rules as an IMAP source's name, which the history shows in the same place.

### Restored counts as a duplicate

**Decision**: Capture's Restored, which replaces a missing or damaged stored original with the entry's bytes, counts as a duplicate.

**Rationale**: The message was archived before. The operator reads imported as new mail; a restore isn't new mail.

### Commits per entry

**Decision**: Each entry runs through capture alone: temp file, fsync, rename, directory fsyncs, and its own commit. No batching.

**Rationale**: The crash rules in [ARCHITECTURE.md](../../docs/ARCHITECTURE.md) hold per capture, and the crash matrix proves them per entry. Batching would need its own rules for an original renamed into place whose row isn't committed yet. The issue asks to measure before batching.

**Measured**: A synthetic `.tar.gz` of 30,444 entries in the `xx/yy/<hash>.eml` layout, from quickstart scenario 9.

30,444 entries of 2 to 20 KB plus one 48.5 MB entry, 388 MB in all, in a 154 MB `.tar.gz`. The data directory was on the host's disk, not tmpfs, so every fsync reached the disk. No server ran beside it. Host: 4 cores (AMD EPYC-Rome), 7 GB of memory.

| Run | Time | Entries per second | Peak memory |
| --- | ---- | ------------------ | ----------- |
| Into an empty archive | 141 s | 216 | 26.8 MB |
| The same file again, all duplicates | 125 s | 243 | 26.8 MB |
| The tar.gz check alone | 3.7 s | | |

A duplicate is barely faster than a new message: capture still writes the temp file, syncs it, and commits for each. Two and a half minutes for the first real archive needs no batching.

## Upgrade

### Rebuilding `source_observation`

**Decision**: Migration 0004 rebuilds the table, as 0002 did: create the new table, copy every row with its ID, drop the old one, rename, and recreate its indexes. The migration runner turns foreign keys off around it and runs `PRAGMA foreign_key_check` before the commit.

**Rationale**: SQLite can't change a CHECK constraint in place, and the `source_type` list and each column's tie to its type are CHECKs. Keeping IDs keeps `message.latest_observation_id` pointing at the same rows.

**Measured**: The migration's time on a catalog with 1,000,000 history entries.

10.0 to 11.4 s on a 310 MB catalog with 800,000 messages and 1,000,000 history entries, on disk, on the same 4-core host. The server or the first import after an upgrade waits this long once.

## Output

### Exit codes

**Decision**: 0 finished with nothing rejected, 3 finished with a rejection, 1 stopped or refused before reading entries, 2 wrong arguments.

**Rationale**: 1 and 2 already mean failed and bad arguments for every MailArkiv command. A script must tell a clean import from one that needs a look without parsing the report, and a finished import with rejections isn't a failure to retry.

### Escaping printed names

**Decision**: One function in `cmd/mailarkiv` escapes every name and system error the command prints. `\` prints as `\\`. Each control character (C0, DEL, C1), U+061C, U+200E, U+200F, U+202A to U+202E, U+2066 to U+2069, U+2028, and U+2029 prints as `\u` and four uppercase hex digits. Everything else, U+FFFD included, prints as is.

**Rationale**:

- An entry name with ESC can move the cursor, change the title, or hide lines. A carriage return can overwrite a line of the report. Bidirectional controls can make one path read as another.
- Doubling `\` means a name can't forge an escape.
- The web interface shows the same characters as codes such as `U+202E`. The terminal form follows JSON and Go, which operators already read.

**Alternatives considered**: Dropping the characters, which makes two names print the same. Go's `%q`, which wraps every name in quotes and escapes `"` too, so no name prints as the archive file gives it.

### Listing rejected entries

**Decision**: `bulkimport.Run` keeps the first 1,000 rejections. The report lists them, then `…and N more.` when more were rejected. `Rejected` counts them all. The command writes the report line by line.

**Rationale**: A rejection keeps its recorded name, up to 1,000 characters or about 4 KB, and building the report as one string copies every name again. Empty entries with long names compress far better than that. With every rejection kept, a 2.6 MB tar.gz of 80,000 empty entries, each named with 1,000 four-byte characters, made the import peak at 2.1 GB of memory: about 790 bytes per byte of the file, on a host the server shares. With the bound, the same file peaked at 30 MB. Past 1,000 rejections, the problem is the archive file as a whole, and the first 1,000 show what it is.

**Alternatives considered**: Writing each rejection to stderr or to a file as it happens. Memory stays bounded, but the list leaves the report, and the operator must find it in a second stream or file.

### Progress

**Decision**: After each entry, if 10 seconds passed since the start or the last progress line, print `So far: imported N, duplicates N, rejected N, ignored N.` on stderr. The clock is a parameter, for tests.

**Rationale**: A 30,444-entry import runs for minutes, and a silent terminal looks hung. Stderr keeps stdout for the report alone, so a script can capture it. Fixed words keep it parseable, and putting each number after its word avoids "1 duplicates".

### Interrupts

**Decision**: `signal.NotifyContext` on SIGINT and SIGTERM. The context is checked before each entry. Capture runs with `context.WithoutCancel`, so the entry in progress finishes, then the report and `The import stopped: it was interrupted.` print. After the first signal, the handler is removed, so a second ends the process the default way.

**Rationale**: Finishing the entry in progress gives a clean report and stores nothing in part. Capture is crash-safe, so the second signal's hard stop leaves at most a temp file, which the next server start removes.

### Failures stay with the command

**Decision**: The command builds its own `opstatus` with a JSON logger on its stderr. A storage or catalog failure during an import logs there and stops the import. The server's status screen doesn't show it.

**Rationale**: The status screen is the server's memory, and the command is another process. The operator who runs the import is watching its output.

**Alternatives considered**: Writing failures to the catalog for the server to show, which adds a table for one command's failures.

## History in the interface and the export

**Decision**: The API's history entry gains `source_type: "archive_import"` with `source_label`, `archive_name`, and `entry_path`. The history drawer names it by the entry path and shows Imported from and Archive. Rows and the message view name it by the label and the entry path, as they name a collection by source and folder. The export manifest gains `kind: "archive_import"` with the same three fields, and `format_version` stays 1.

**Rationale**:

- The entry path names the message inside its archive file, as a file name does for a browser import. The label says where the archive file came from, as a source name does for a collection.
- No release has shipped, so no reader outside this repository knows the two earlier kinds. The export file contract now says readers skip history entries of a kind they don't know, which makes later kinds compatible too.

**Alternatives considered**: Raising `format_version` to 2, which marks a breaking change where nothing breaks.
