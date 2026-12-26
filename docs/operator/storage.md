# Storage

The archive lives in the data directory. Keep the password key outside it:

| Path                                             | Holds                                                                                                   |
| ------------------------------------------------ | ------------------------------------------------------------------------------------------------------- |
| `catalog.db`, `catalog.db-wal`, `catalog.db-shm` | The catalog, in SQLite: accounts, sessions, sources, messages, and each message's import history        |
| `blobs/ab/cd/<hash>`                             | Each original's exact bytes, named by the SHA-256 of those bytes. `sha256sum` on a file prints its name |
| `tmp/`                                           | Imports in progress, and a running backup's catalog copy. Recovery removes anything left here           |
| `index/`                                         | The search index. Delete it only with the server stopped. See [The search index](search-index.md)     |
| `lock`                                           | Held by the running server                                                                              |

Only the owning user can read the directory and its files.

Keep the whole data directory on one local filesystem that honors flush requests. A network filesystem, a disk cache that drops flushes, or a mount option that skips them can lose a confirmed import in a power loss. Don't mount `tmp/` or `blobs/` separately: a finished import moves its file from `tmp/` into `blobs/`, and that move only works within one filesystem.

Back the archive up with [`mailarkiv backup`](backup.md). It runs beside the server and copies the catalog and the originals so they match.

## Space for an upgrade

The upgrade that adds SMTP sources, to catalog version 8, copies the table of history entries at the first start. Keep free space for it where the data directory is. Measured with 5,000,000 synthetic messages with one entry each:

| Entries from           | Catalog before | Free space needed | Growth that stays |
| ---------------------- | -------------- | ----------------- | ----------------- |
| An archive file import | 2.3 GB         | 1.7 GB            | 0.7 GB            |
| IMAP collection        | 2.3 GB         | 0.7 GB            | 0.3 GB            |

Either took under a minute on a laptop's SSD, and the server answers only afterwards. If the space runs out, the server doesn't start, with cause `catalog`, and the catalog stays at its old version. Free some space and start again.
