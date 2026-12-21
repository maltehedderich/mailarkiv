# Contract: Backup Archive Format & Restore Marker

**Version**: Format 1 | **Feature**: [spec.md](../spec.md)

## 1. Archive Container

- **Format**: Uncompressed POSIX PAX tar (`archive/tar`, `tar.FormatPAX`).
- **Entry types allowed**: Regular files (`tar.TypeReg`) only. Directories, symlinks, hardlinks, FIFOs, character devices, and block devices are forbidden on write and refused on restore.
- **Entry metadata**: Mode `0o600`, `Uid: 0`, `Gid: 0`, `Uname: ""`, `Gname: ""`, UTC `ModTime`.
- **Standard `tar` extraction**: Any included original can be extracted directly with `tar -xf backup.tar blobs/<h[0:2]>/<h[2:4]>/<hash>`.

## 2. Exact Entry Order

| Position | Entry Path | Cardinality | Contents |
| --- | --- | --- | --- |
| 1 | `backup-header.json` | Exactly 1 (must be first) | Format header JSON (`<= 64 KiB`). |
| 2 | `blobs/<h[0:2]>/<h[2:4]>/<hash>` | `0..N` (ordered by `content_hash ASC`) | Exact original RFC 5322/MIME bytes whose SHA-256 equals `<hash>` (`^[0-9a-f]{64}$`). |
| 3 | `catalog.db` | Exactly 1 (after all blobs) | Point-in-time SQLite catalog snapshot in rollback-journal mode with `session`, `sign_in_failure`, `sign_in_block`, `search_generation`, `search_rebuild`, and `search_needs_rebuild` stripped using `PRAGMA secure_delete = ON`. |
| 4 | `backup-complete.json` | Exactly 1 (must be last, followed only by tar EOF) | Trailing completion and integrity record JSON (`<= 64 KiB`). |

Excluded from the backup: `index/`, `tmp/`, `lock`, `catalog.db-wal`, `catalog.db-shm`, unreferenced originals, pending-deletion-only originals, sign-in sessions, sign-in failure/block records, search generation/rebuild/needs-rebuild rows, and the IMAP password key.

## 3. JSON Schemas

Both JSON files are UTF-8, two-space indented, and end with `\n`.

### `backup-header.json`

```json
{
  "format": "mailarkiv-backup",
  "format_version": 1,
  "mailarkiv_version": "2026.12.0",
  "catalog_schema_version": 6,
  "created_at": "2026-12-21T13:45:00.000Z"
}
```

- Restore refuses before creating or writing to `DIR` if:
  - the stream is not an uncompressed tar archive (e.g. gzip, zstd, arbitrary bytes),
  - the first entry is not a regular file named `backup-header.json`,
  - `format != "mailarkiv-backup"`,
  - `format_version < 1` or `format_version > 1`.
- Unknown fields in `backup-header.json` are ignored only within compatible minor expectations; `format` and `format_version` are required.

### `backup-complete.json`

```json
{
  "format": "mailarkiv-backup",
  "format_version": 1,
  "mailarkiv_version": "2026.12.0",
  "completed_at": "2026-12-21T13:45:12.345Z",
  "header_sha256": "<64-hex>",
  "catalog_sha256": "<64-hex>",
  "catalog_size": 122880,
  "messages_in_catalog": 100,
  "originals_included": 99,
  "originals_omitted": 1,
  "omitted_by_reason": {
    "missing": 0,
    "damaged": 0,
    "deleted_during_backup": 1
  },
  "originals_digest": "<64-hex>"
}
```

- `originals_digest` is the lowercase hex SHA-256 of the byte stream formed by concatenating `"<content_hash> <size_bytes>\n"` for every `blobs/...` entry in exact tar order.
- Restore parses `backup-complete.json` with `DisallowUnknownFields()` and rejects trailing JSON tokens, trailing tar entries, or tar mid-block truncation.

## 4. Restore Validation Rules (Fail-Fast)

Restore rejects with exit code `1` (leaving `.restore-in-progress` in place if unpacking started) on any of:
- Non-regular entry type (`TypeSymlink`, `TypeLink`, `TypeDir`, `TypeChar`, `TypeBlock`, `TypeFifo`, etc.)
- Any path not matching `backup-header.json`, `blobs/<h[0:2]>/<h[2:4]>/<hash>`, `catalog.db`, or `backup-complete.json` (rejects `..`, leading `/`, `\`, NUL, mismatched shard prefixes, uppercase hex)
- Out-of-phase entry (e.g. blob after `catalog.db`, entry after `backup-complete.json`)
- Duplicate entry path (enforced atomically via `O_CREATE|O_EXCL` for blobs and phase flags for `catalog.db`/`backup-complete.json`)
- Blob byte count mismatch or SHA-256 mismatch against its path hash
- Missing `catalog.db` or missing `backup-complete.json` (truncated / unfinished backup)
- Any mismatch in `header_sha256`, `catalog_sha256`, `catalog_size`, `originals_included`, `originals_omitted`, `omitted_by_reason` sum, `originals_digest`, `messages_in_catalog == originals_included + originals_omitted`, or `SELECT COUNT(*) FROM message` on unpacked `catalog.db`

## 5. Unfinished Restore Marker

- **Path**: `<data-dir>/.restore-in-progress` (regular file, mode `0o600`).
- **Content**: Plain-text notice stating that a restore is in progress and that the directory is incomplete if no restore is running.
- **Durability**:
  1. Written, `fsync`'d, and parent `<data-dir>` `fsync`'d **before** unpacking any blob or `catalog.db`.
  2. Removed **only after** all blobs, `catalog.db`, and `backup-complete.json` verify and all written data and directory metadata are flushed to durable storage (`syncfs` on Linux with tree-fsync fallback; tree-fsync on macOS), followed by `fsync(<data-dir>)`.
- **Enforcement**: `serve`, `account create`, `account set-password`, `import`, `backup`, `restore`, and `archive.CheckStorage` all refuse a directory containing `.restore-in-progress`.
