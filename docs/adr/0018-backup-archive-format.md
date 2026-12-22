# ADR 0018: Back up the archive as one plain tar file

**Status:** Adopted, 2026-12-21

## Context

An archive is a catalog (`catalog.db`, SQLite in WAL mode), originals named by their SHA-256 under `blobs/`, and a search index under `index/` that can be built again from the other two. Operators need a backup they can take while the server runs, send through their own compression, encryption, and transport, and restore on another host. A backup taken during a crash, a full disk, or Ctrl-C must never restore as if it were whole. At 5,000,000 messages the catalog can pass 8 GiB, and the shipped container runs with a read-only root file system, so `/tmp` can't hold a copy.

## Decision

**A host command:** `mailarkiv backup --data-dir DIR --output PATH` or `--stdout` writes the backup, and `mailarkiv restore --data-dir DIR --input FILE` or `--stdin` reads one. Both check that they run as the data directory's owner, as `import` does. Backup takes no lock, so it runs beside a server.

**One uncompressed POSIX tar, in a fixed order:** `archive/tar` with `tar.FormatPAX`, so a catalog larger than 8 GiB fits. Each entry is a regular file with mode `0600`, owner 0, no owner names, and a UTC time in whole seconds, so headers stay plain ustar unless a file needs PAX records. The entries come in this order:

1. `backup-header.json`: the format name `mailarkiv-backup`, `format_version` 1, the binary's version, the catalog's schema version, and the time.
2. `blobs/<h[0:2]>/<h[2:4]>/<hash>`: every original the catalog snapshot lists, by content hash. Each is read once and checked against its hash before it's written; one larger than 256 KiB is checked, then copied while it's hashed again. An original that is gone, changed, or unreadable is left out and counted as `missing`, `damaged`, or `deleted_during_backup` (its message was deleted after the snapshot).
3. `catalog.db`: a `VACUUM INTO` copy made in one read transaction, then stripped of sessions, sign-in failures and blocks, and search generations, rebuilds, and the Needs rebuild mark, with `secure_delete` on so their bytes are zeroed. The copy and SQLite's temp files sit in the data directory's `tmp/` as `backup-<hex>.*` beside a lock file the backup holds, so a server that starts during the backup leaves them alone.
4. `backup-complete.json`: the SHA-256 of the header and the catalog, the catalog's size, the counts of messages, included originals, and omitted originals by reason, and a digest of `"<hash> <size>\n"` for every included original in archive order.

**No search index:** a restored server builds a new one at its start.

**A streaming restore into a new or empty directory:** restore reads the header first and refuses anything else, such as a compressed file or a newer format, before it creates or changes the directory. It then writes `.restore-in-progress`, fsyncs it and the directory, and unpacks in one pass. It accepts only regular files with the format's names in the format's order, opens each with `O_EXCL`, and checks every original against its hash, the catalog against the completion record, every count and digest, and the restored catalog's message count. Only after `syncfs` (or an fsync of each file) does it remove the marker. `serve`, `account`, `import`, `backup`, and restore itself refuse a directory that holds the marker.

We rejected:

- **ZIP**, as exports use ([ADR 0012](0012-export-file-format.md)): its central directory comes last, so a restore from a pipe couldn't check the archive as it reads, and Unix backup pipes expect tar.
- **Plain ustar:** it can't hold a file of 8 GiB or more.
- **Built-in compression or encryption:** operators pipe `--stdout` through `zstd`, `age`, or `ssh` and back into `--stdin`, with the tools and keys they already manage.
- **SQLite's Online Backup API:** it copies WAL pages and free space, so the copy would need a `VACUUM` anyway. `VACUUM INTO` compacts and writes a standalone file in one pass.
- **`sqlitedb.Open` for the backup's read:** it creates a missing catalog, switches the journal mode, and migrates. Backup opens the catalog read-only and refuses one a newer binary migrated.
- **Staging the copy in `/tmp`:** the container's root file system is read-only.
- **An fsync per original during restore:** 5,000,000 serial fsyncs cost hours, and the marker already keeps an unfinished restore from being used.
- **Deleting the target when a restore fails:** it may be a mount point or a container volume, and a killed process or a power loss can't clean up. The marker covers every way a restore can stop.

## Consequences

- A backup that stops early, for any reason, lacks `backup-complete.json`, and restore refuses it. `tar -tf backup.tar | tail -1` tells a finished backup from an unfinished one.
- `tar -xf backup.tar blobs/ab/cd/<hash>` extracts one original without MailArkiv.
- A backup holds no IMAP password key. Operators keep the key apart and pass it to `serve` after a restore.
- A restore brings back no session and no sign-in limit: everyone signs in again with the password the account had at the backup.
- A restore brings back messages deleted after the backup, and older backups keep deleted messages until their rotation ends.
- A backup taken while a message is deleted counts that original as `deleted_during_backup`. The restored catalog still lists the message, and Check integrity reports its original as missing.
- A killed backup leaves its snapshot in `tmp/`. The kernel releases its lock, and the next server start removes the files.
- Format 1 can change only by a new `format_version`, which older binaries refuse by name.
