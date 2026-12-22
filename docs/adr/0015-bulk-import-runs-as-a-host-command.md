# ADR 0015: Import archive files with a host command beside the server

**Status:** Adopted, 2026-12-11

## Context

An organization's mail history arrives as one export from its old archiver. The first is a MailArchiva `.tar.gz` of 30,444 `.eml` files, several gigabytes in all. Browser imports take one `.eml` at a time. The archive file is already on the host where MailArkiv runs.

## Decision

**A host command:** `mailarkiv import --data-dir DIR --source LABEL FILE` reads a tar, tar.gz, or ZIP file from the host's disk and stores each `.eml` entry through capture, the code that browser imports and IMAP collection use. Each entry gets capture's size limit, head check, and order of writes. The command checks that it runs as the data directory's owner, as the `account` commands do.

**No lock:** The server holds `<data-dir>/lock` so that two servers can't share a data directory. The command doesn't take it, so it runs while the server runs, while no server runs, and beside a second import. SQLite queues the catalog writes, and capture already handles two captures of the same bytes at once.

**Processing polls:** Processing woke only on captures in its own process. While idle, it now also looks for new messages every 5 seconds, so a running server processes and indexes what the command stores without a restart.

We rejected:

- **Upload in the browser:** a multi-gigabyte request body meets reverse proxy limits, such as nginx's 1 MiB default, and would carry a file that already sits beside the server.
- **Taking the lock:** the operator would have to stop the archive for as long as a large import runs.
- **File system notifications** (inotify, fsnotify) to wake processing: a dependency, or Linux-only code with a macOS fallback.
- **A socket or a signal from the command to the server:** a second interface between them, which does nothing when no server runs.
- **`PRAGMA data_version`:** it reports another connection's change per connection, and processing reads through a pool.

## Consequences

- A server that starts during an import runs recovery, which empties `tmp/` and so removes the temp file of the entry in progress. That entry fails with `storage_write_failed`, the import stops and names it, and running the same command again stores it.
- A server keeps its list of unreferenced originals in memory. If it listed an original at its start and an import then stores the same bytes, the status screen keeps listing it until the next integrity check or restart.
- A server keeps the messages it skipped as missing or damaged in memory, and a poll doesn't clear them. If an import restores such an original, the server processes the message after its next restart.
- The command's storage and catalog failures go to its own stderr, not to the server's status screen.
- The command opens the catalog as `serve` does and applies any pending migration. Operators run the same version as the server.
- Processing has two wake-ups: the in-process signal and the poll. They don't converge, because the poll alone would delay a browser import's processing by up to 5 seconds, and the signal can't reach another process.
