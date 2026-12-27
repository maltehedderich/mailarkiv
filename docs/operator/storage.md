# The data directory

MailArkiv keeps the whole archive in one data directory. This page lists what each file in it is for and which filesystems are safe. Read it before you choose a disk, or move or delete anything in the directory.

Keep the [password key](key.md) outside the data directory, which holds:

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
