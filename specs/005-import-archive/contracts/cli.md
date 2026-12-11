# Command line changes

This adds one command to [the Slice 1 command line](../../001-import-browse-retrieve/contracts/cli.md) and [the Slice 2 changes](../../002-imap-incremental-archive/contracts/cli.md). `--data-dir` stays required on every command, and exit codes 1 and 2 keep their meaning.

## `mailarkiv import`

```text
mailarkiv import --data-dir DIR --source LABEL FILE
```

Imports every regular `.eml` entry of the tar, tar.gz, or ZIP file `FILE` into the archive in `DIR`, with `LABEL` in each history entry. It runs while a server uses `DIR`, or while none does. It takes no lock.

The usage text gains two lines:

```text
  mailarkiv import --data-dir DIR --source LABEL FILE
```

```text
  --source LABEL   Label for an import's history entries, such as the archiver's name.
```

### Arguments

Flags parse as the `account` commands' do. Any of these prints the usage text on stderr and exits 2:

- An unknown flag, or a flag without its value.
- No `--data-dir`.
- No `--source`, or `--source ""`.
- No FILE, or more than one.

### Before reading entries

The command checks these in order. Each refusal is one line on stderr, and the command exits 1 with nothing changed.

| Step | Refusal | When |
| ---- | ------- | ---- |
| 1. Label | `Source labels must have 1 to 100 characters and no control characters.` | The label isn't valid UTF-8, or after trimming whitespace, U+200B, and U+FEFF at both ends it is empty, longer than 100 characters, or holds a control character |
| 2. Data directory | `That data directory holds no archive.` | `DIR` doesn't exist. The command never creates it |
| | `The data directory couldn't be read: <cause>` | `DIR` exists but can't be read |
| | `The data directory's owner couldn't be read.` | The system gives no owner for `DIR` |
| | `Run this as the user that owns the data directory.` | The current user isn't `DIR`'s owner. Root is refused too, as in the `account` commands |
| | `That data directory holds no archive.` | `DIR` holds no `catalog.db` |
| 3. Archive file | `The archive file couldn't be opened: <cause>` | `FILE` doesn't exist or can't be opened or read |
| | `That file isn't a tar, tar.gz, or ZIP file.` | `FILE` isn't a regular file, or its content matches none of the formats below |
| | `That ZIP file can't be read. Its end is missing or damaged.` | `FILE` starts as a ZIP, and its central directory can't be read |
| 4. tar.gz check | `The archive ends early or is damaged. Nothing was imported.` | `FILE` is a tar.gz, and reading it to its end finds it cut short, a damaged tar or deflate stream inside, a wrong gzip checksum or length, or bytes after it that aren't another gzip member |
| | `The archive file couldn't be read: <cause>` | Reading `FILE` failed during the check |
| 5. Catalog | `The catalog couldn't be opened: <cause>` | `catalog.db` can't be opened or its migrations fail |
| | `The data directory couldn't be prepared: <cause>` | `tmp/` or `blobs/` can't be created |

Before step 4, the command prints `Checking the archive file…` on stderr. The check reads the file through the same readers the import uses: every tar header and every entry's stored bytes, then the gzip stream to its end. gzip's checksum covers the whole stream, so without the check, damage near the end would show only after entries were stored from damaged bytes. A plain tar has no checksum to check, and a ZIP's entries each have their own. A signal during the check ends the process the default way. Nothing is stored before the check passes.

Opening the catalog applies pending migrations, as `serve` does. Run the same MailArkiv version as the server.

### Formats

The first bytes decide, never the name:

| Starts with | Format | Then |
| ----------- | ------ | ---- |
| `PK\x03\x04`, or `PK\x05\x06` for an empty ZIP | ZIP | The central directory is read from the file's end |
| `1f 8b` | gzip | The decompressed stream must start with a tar header, or the file is refused as not a tar, tar.gz, or ZIP file |
| `ustar` at byte 257 | tar | |

A tar with only its end blocks has no header, so it is refused. So are other compressions, such as xz, bzip2, and zstd.

### Entries

Entries are read in archive order.

| Entry | Counts as |
| ----- | --------- |
| Folder | Not counted |
| Symbolic link, hard link, device, FIFO, or any other entry that isn't a regular file | Ignored |
| GNU sparse file: type `S`, or any PAX record whose key starts with `GNU.sparse.` | Ignored |
| Regular file whose name doesn't end in `.eml`, ignoring case | Ignored |
| Regular `.eml` file whose bytes are new | Imported |
| Regular `.eml` file whose bytes are already archived | Duplicate |
| Regular `.eml` file that capture or the ZIP reader refuses | Rejected, with a reason below |

At most 150,000,001 bytes of an entry are read, whatever its header says.

### Progress

While entries are read, after an entry, if 10 seconds passed since the start or the last progress line, this line goes to stderr:

```text
So far: imported 1200, duplicates 3, rejected 2, ignored 5.
```

The words don't change with the numbers.

### Report

Once entries started being read, the report goes to stdout exactly once, whether the import finished or stopped. Numbers are plain digits:

```text
Imported:   1200
Duplicates: 3
Rejected:   2
Ignored:    5
```

When `Rejected` isn't 0, an empty line and the rejected entries follow, in archive order, each indented by two spaces:

```text

Rejected entries:
  ab/cd/0001.eml: empty
  ab/cd/0002.eml: no header line
```

Only the first 1,000 rejected entries are listed. When more were rejected, one more line follows the list, with the number not listed in plain digits:

```text
  …and 1234 more.
```

`Rejected` always counts every rejected entry.

| Reason | Words |
| ------ | ----- |
| `empty` | `empty` |
| `no_mail_header` | `no header line` |
| `too_large` | `larger than 150,000,000 bytes` |
| `damaged` | `damaged or cut short`. ZIP only |
| `unsupported` | `compressed or encrypted in a way MailArkiv can't read`. ZIP only |

### Stop

When the import stops before the last entry, these lines go to stderr after the report:

```text
The import stopped: <words>.
It stopped at <entry path>.
Run the same command again to continue. Entries already imported count as duplicates.
```

The second line appears only when an entry was in progress.

| Reason | Words | When |
| ------ | ----- | ---- |
| `archive_damaged` | `the archive ends early or is damaged` | A tar ends early or is damaged, or a tar.gz that passed its check is damaged when read again, because the file changed in between |
| `read_failed` | `the archive file couldn't be read: <cause>` | Reading `FILE` failed |
| `storage_full` | `the data directory's disk is full` | Capture found the disk full |
| `storage_write_failed` | `a stored original couldn't be written` | Capture couldn't write, sync, or rename an original, including when a server start removed its temp file |
| `catalog_write_failed` | `the catalog couldn't be written` | Capture's commit failed |
| `catalog_read_failed` | `the catalog couldn't be read` | Capture couldn't read the catalog |
| `interrupted` | `it was interrupted` | SIGINT or SIGTERM. The entry in progress finished first |

A first SIGINT or SIGTERM stops the import after the entry in progress. A second ends the process the default way, with no report.

### Exit codes

| Exit | Output | When |
| ---- | ------ | ---- |
| 0 | Report | Every entry was read, and none was rejected |
| 3 | Report with rejected entries | Every entry was read, and at least one was rejected |
| 1 | Report, then the stop lines | The import stopped |
| 1 | One refusal line, after `Checking the archive file…` for a tar.gz that fails its check | Refused before reading entries |
| 1 | Report, then `The catalog couldn't be closed: <cause>` | The catalog failed to close after the import |
| 2 | Usage text | Wrong arguments |

### Escaping

Every entry path, and every system error in a `<cause>`, prints through one rule:

| Character | Prints as |
| --------- | --------- |
| `\` | `\\` |
| A control character: U+0000 to U+001F, U+007F, U+0080 to U+009F | `\u` and four uppercase hex digits, such as `\u001B` for ESC and `\u000D` for CR |
| U+061C, U+200E, U+200F, U+202A to U+202E, U+2066 to U+2069 | The same, such as `\u202E` |
| U+2028, U+2029 | The same |
| Anything else, U+FFFD included | As is |

The entry path printed is its recorded form: invalid UTF-8 replaced by U+FFFD, and at most 1,000 characters, the first 499 and the last 500 around `…`.

### Log

The command's stderr also carries JSON lines from capture and its own status, as `serve` writes them, such as `{"level":"ERROR","msg":"import failed",…}` and `{"level":"ERROR","msg":"failure","category":"storage_full",…}`. They hold no entry path, archive file name, label, or message content. The command adds no log lines of its own, and the server's log and status screen get nothing from an import.
