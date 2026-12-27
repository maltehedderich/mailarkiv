# Import from another archiver

To move mail from another archiver, run `mailarkiv import` on the server with the archiver's export. It reads one tar, tar.gz, or ZIP file and stores every `.eml` file in it with the same checks as a browser import. This page covers the command, its report, and what to do when an import stops.

The server keeps running, and the messages show up in the list, get processed, and become searchable without a restart.

```sh
sudo -u mailarkiv mailarkiv import --data-dir /var/lib/mailarkiv --source MailArchiva /srv/import/export.tar.gz
```

- **Which user:** the user that owns the data directory, as for [the account commands](accounts.md). Anyone else, including root, gets "Run this as the user that owns the data directory." That user must be able to read the archive file.
- **`--source`:** a label for where the mail came from, such as the old archiver's name. It goes into each message's history. 1 to 100 characters, with no control characters. Spaces at either end are dropped.
- **The data directory:** it must already hold an archive. The command never creates one, so a mistyped path gets "That data directory holds no archive."
- **The same version:** run the same MailArkiv version as the server. Like `serve`, the command updates the catalog's tables when it is newer, and an older server can't use them after its next restart.

## In the container

The archive file must be inside the container. Mount a host directory for it read-only, next to `/data` in `compose.yaml`:

```yaml
volumes:
  - mailarkiv-data:/data
  - /srv/mailarkiv/import:/import:ro
```

Create the directory for user 65532 and copy the file into it. `docker compose up -d` applies the change, which restarts the server once. Then run the import in the running container:

```sh
sudo install -d -o 65532 -g 65532 -m 0700 /srv/mailarkiv/import
sudo install -o 65532 -g 65532 -m 0600 export.tar.gz /srv/mailarkiv/import/
docker compose up -d
docker compose exec mailarkiv mailarkiv import --data-dir /data --source MailArchiva /import/export.tar.gz
```

`docker compose exec` runs the command inside the server's container, so the versions match.

## Formats

The command looks at the file's first bytes, not its name:

- **tar**, as written by GNU tar, bsdtar, or any POSIX tool.
- **tar.gz** or **.tgz**: a tar compressed with gzip.
- **ZIP**, including ZIP64 for files over 4 GiB, with entries stored or compressed with deflate.

Anything else is refused with "That file isn't a tar, tar.gz, or ZIP file." That includes `.tar.xz`, `.tar.bz2`, `.tar.zst`, `.7z`, and `.rar`: decompress them to `.tar` first, such as with `xz -d export.tar.xz`. A ZIP whose end is missing, such as one still being copied, is refused with "That ZIP file can't be read. Its end is missing or damaged."

A tar.gz is read once from start to end before anything is stored, because gzip's checksum covers the whole stream. The command prints `Checking the archive file…` while it does. A damaged or cut-short tar.gz is refused with "The archive ends early or is damaged. Nothing was imported." and exit code 1. For 30,444 messages in 154 MB, the check took under 4 seconds.

## What it imports

| Entry                                                                    | Counted as                       |
| ------------------------------------------------------------------------ | -------------------------------- |
| A folder                                                                 | Not counted                      |
| A symbolic link, hard link, device, FIFO, or anything not a regular file | Ignored, even when named `.eml`  |
| A sparse file, as `tar --sparse` writes one                              | Ignored, even when named `.eml`  |
| A regular file whose name doesn't end in `.eml`, in any capitals         | Ignored                          |
| A regular `.eml` file with new bytes                                     | Imported                         |
| A regular `.eml` file whose bytes are already archived, from any source  | Duplicate. No second copy        |
| A regular `.eml` file that is empty, too large, damaged, or not mail     | Rejected. Nothing stored. Listed |

Only the `.eml` ending matters: `ab/cd/<hash>.eml`, `INBOX/1.eml`, and `x.EML` are treated alike. Each `.eml` file must pass the same check as a browser import: at most 150,000,000 bytes, starting with a mail header line. A file over the limit is rejected after its first 150,000,001 bytes, whatever size the archive claims. Entry names are only recorded, never used as paths on the server, and links are never followed.

## Labels and history

Each imported or duplicate entry adds a history entry with the label, the archive file's name, the entry's path inside it, and the time. A message gets at most one entry per label: running the same import again adds nothing, and the first entry path found under a label stays. Importing the same mail under a second label adds one entry for that label. Labels compare exactly, so `MailArchiva` and `mailarchiva` are two labels.

The history drawer names the entry by its path, and shows the label as Imported from and the archive file's name as Archive. Until processing reads a message, its row shows the label and the entry path. In an [export's manifest](export-file.md#manifestjson), the entry has `kind` `archive_import`.

A name that isn't valid UTF-8, such as a ZIP name from an old Windows code page, is recorded with a replacement character for each bad run. A name over 1,000 characters keeps its first 499 and last 500 around `…`.

## The report

When the command finishes, it prints four counts on standard output:

```text
Imported:   30441
Duplicates: 1
Rejected:   2
Ignored:    0

Rejected entries:
  0a/1f/0a1f….eml: no header line
  7c/e2/7ce2….eml: larger than 150,000,000 bytes
```

The rejected entries follow in archive order, only when there are some. Only the first 1,000 are listed. When more were rejected, a last line such as `…and 1234 more.` says how many weren't listed, and `Rejected` still counts them all. Each reason:

| Words                                                   | What it means                                                                     |
| ------------------------------------------------------- | --------------------------------------------------------------------------------- |
| `empty`                                                 | The file has no bytes                                                             |
| `no header line`                                        | The file doesn't start with a mail header line. macOS `._` files land here        |
| `larger than 150,000,000 bytes`                         | Over the limit                                                                    |
| `damaged or cut short`                                  | ZIP only. The entry's data fails its checksum, ends early, or can't be unpacked   |
| `compressed or encrypted in a way MailArkiv can't read` | ZIP only. The entry is encrypted, or compressed with something other than deflate |

Every 10 seconds while it runs, a line on standard error shows the counts so far, such as `So far: imported 1200, duplicates 3, rejected 2, ignored 5.`

Printed paths can't change your terminal: `\` prints as `\\`, and control characters, bidirectional characters, and line and paragraph separators print as `\u` and four hex digits, such as `\u001B` for an escape.

## When it stops

The import stops early when it can't go on. The counts so far print as above, then these lines on standard error:

```text
The import stopped: the archive ends early or is damaged.
It stopped at 3f/a9/3fa9….eml.
Run the same command again to continue. Entries already imported count as duplicates.
```

The second line names the entry in progress, which isn't stored. It is missing when the import stopped between entries. Everything stored before stays.

| Words after "The import stopped:"            | What to do                                                                                                               |
| -------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------ |
| `the archive ends early or is damaged`       | A tar is cut short or damaged, or a tar.gz changed after its check. Get a good copy from the old archiver and run again  |
| `the archive file couldn't be read: <cause>` | Fix what the cause names, such as a disk error, then run again                                                           |
| `the data directory's disk is full`          | Free disk space, then run again                                                                                          |
| `a stored original couldn't be written`      | Fix the storage location, such as its permissions, then run again. A server that starts during the import also causes it |
| `the catalog couldn't be written`            | Run again. If it repeats, check the command's other lines                                                                |
| `the catalog couldn't be read`               | Run again. If it repeats, check the command's other lines                                                                |
| `it was interrupted`                         | Ctrl-C or SIGTERM. Run again to continue                                                                                 |

A damaged entry in a ZIP only rejects that entry, because a ZIP's directory says where the next one starts. A tar has no such directory, so damage stops the import.

Storage and catalog failures also print JSON lines on standard error, `"msg":"failure"` with a `category`, as the [log](logs.md) describes. They appear only there, not on the server's status screen.

## Exit codes

| Code | Meaning                                                           |
| ---- | ----------------------------------------------------------------- |
| 0    | Every entry was read, and none was rejected                       |
| 3    | Every entry was read, and at least one was rejected               |
| 1    | The import stopped, or the command refused before reading entries |
| 2    | The arguments were wrong. The usage text follows                  |

## Running it again, and stopping it

Run the same command again whenever you like. Entries already stored count as duplicates and change nothing, so a second run after a finished, stopped, or killed one stores only what is missing.

The first Ctrl-C stops the import after the entry in progress, then prints the report. A second Ctrl-C ends it at once. While a tar.gz is being checked, Ctrl-C ends the command at once, and nothing has been stored yet. Ending it at once, or killing it, can leave a file in `tmp/`, which the next server start removes. Two imports can run at the same time, even of the same file.

A server that starts while an import runs clears `tmp/` and so removes the file of the entry in progress. The import then stops with `a stored original couldn't be written`. Run it again.

## Importing a MailArkiv export

An [export](export.md) is a ZIP file, so the command reads it like any other. Each `messages/<hash>.eml` is imported or a duplicate, and `SHA256SUMS` and `manifest.json` count as ignored. The manifest's history isn't brought along: each message gets one history entry for the label you give, named `messages/<hash>.eml`.

## Limits of an archive file import

- **A plain tar isn't checked.** It has no checksum over its data, so changed bytes inside an entry are stored as they are, and a tar cut exactly between two entries reads as complete. Compare the file against a checksum from the old archiver, or ask it for a tar.gz or ZIP.
- **Some tars are refused.** An empty tar, which holds nothing but its end marker, and a tar from before POSIX, without `ustar` in its header, are refused as not tar files.
- **The server's status screen doesn't see the import.** Its failures print in the command's output only. An unreferenced, missing, or damaged original that the import then uses or restores stays listed until the next [integrity check](integrity.md) or restart.
- **A restored message waits for a restart.** When an import restores a missing or damaged original, the message is processed after the server's next start, not right away.
- **Only `.eml` files.** Folder layout, `manifest.json`, archives inside the archive, and anything else an archiver adds aren't read.

[ADR 0015](../adr/0015-bulk-import-runs-as-a-host-command.md) records why the import runs on the host beside the server.
