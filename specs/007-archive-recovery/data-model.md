# Data Model: Know the Archive Can Be Recovered

**Feature**: [spec.md](spec.md) | **Date**: 2026-12-21

This feature adds **zero SQLite schema migrations** (`PRAGMA user_version` stays at `6`). All new state lives in the backup tar archive format, the temporary `.restore-in-progress` marker on disk, or in-memory `internal/opstatus` structures that reset on server restart.

---

## 1. Backup Archive Entities (`internal/backup`)

### 1.1 `BackupHeader` (`backup-header.json`, first tar entry)

| Field | Go Type | JSON Key | Rules |
| --- | --- | --- | --- |
| Format | `string` | `format` | Exact value `"mailarkiv-backup"`. |
| FormatVersion | `int` | `format_version` | Exact value `1`. Restore refuses `< 1` or `> 1` before creating or writing to `DIR`. |
| MailArkivVersion | `string` | `mailarkiv_version` | Non-empty `buildinfo.Version()` string (e.g. `"2026.12.0"` or `"(devel)"`). |
| CatalogSchemaVersion | `int` | `catalog_schema_version` | Snapshot's `PRAGMA user_version` (`>= 1`). Informational on restore; server enforces compatibility at start. |
| CreatedAt | `time.Time` | `created_at` | UTC RFC 3339 with milliseconds (`2006-01-02T15:04:05.000Z`). |

### 1.2 `OmittedReason` (closed enum)

| Value | Wire String | Meaning |
| --- | --- | --- |
| `OmittedMissing` | `missing` | Referenced by the catalog snapshot, absent on disk (`fs.ErrNotExist`), and still present in the live catalog's `message` table. |
| `OmittedDamaged` | `damaged` | Referenced by the catalog snapshot, but unreadable, non-regular, wrong size, or SHA-256 mismatch. |
| `OmittedDeletedDuringBackup` | `deleted_during_backup` | Referenced by the catalog snapshot, absent on disk (`fs.ErrNotExist`), and no longer present in the live catalog's `message` table. |

### 1.3 `OmittedOriginal` (in-memory report record, capped at 1,000 stored for CLI output)

| Field | Go Type | Rules |
| --- | --- | --- |
| MessageID | `int64` | Catalog `message.id` (`>= 1`). |
| ContentHash | `string` | 64-char lowercase hex SHA-256. |
| Reason | `OmittedReason` | One of the three closed reasons above. |

No mail subjects, addresses, bodies, or file names are stored or printed.

### 1.4 `BackupCompletion` (`backup-complete.json`, final tar entry)

| Field | Go Type | JSON Key | Verification Invariants on Restore |
| --- | --- | --- | --- |
| Format | `string` | `format` | Must equal `"mailarkiv-backup"`. |
| FormatVersion | `int` | `format_version` | Must equal `BackupHeader.FormatVersion`. |
| MailArkivVersion | `string` | `mailarkiv_version` | Non-empty string. |
| CompletedAt | `time.Time` | `completed_at` | Valid RFC 3339 timestamp. |
| HeaderSHA256 | `string` | `header_sha256` | Must equal SHA-256 of raw `backup-header.json` bytes read. |
| CatalogSHA256 | `string` | `catalog_sha256` | Must equal SHA-256 of unpacked `catalog.db`. |
| CatalogSize | `int64` | `catalog_size` | Must equal exact byte length of unpacked `catalog.db` (`> 0`). |
| MessagesInCatalog | `int64` | `messages_in_catalog` | Must equal `OriginalsIncluded + OriginalsOmitted` AND `SELECT COUNT(*) FROM message` on unpacked `catalog.db`. |
| OriginalsIncluded | `int64` | `originals_included` | Must equal exact count of `blobs/...` entries unpacked (`>= 0`). |
| OriginalsOmitted | `int64` | `originals_omitted` | Must equal `OmittedByReason.Missing + Damaged + DeletedDuringBackup` (`>= 0`). |
| OmittedByReason | `OmittedCounts` | `omitted_by_reason` | Object `{ "missing": int64, "damaged": int64, "deleted_during_backup": int64 }`, each `>= 0`. |
| OriginalsDigest | `string` | `originals_digest` | Must equal SHA-256 hex of `"<hash> <size>\n"` fed in exact archive order for every unpacked `blobs/...` entry (SHA-256 of empty input when `OriginalsIncluded == 0`). |

### 1.5 Catalog Snapshot Sanitization Rules

Tables preserved verbatim from the `VACUUM INTO` snapshot:
- `account` (`internal/identity`)
- `message`, `source_observation`, `collected_message_count`, `message_summary`, `message_problem`, `mime_recheck`, `processing_counter`, `problem_operation`, `problem_item` (`internal/archive`)
- `imap_source`, `imap_folder`, `imap_message_problem` (`internal/collect`)
- `sqlite_sequence` (preserves `message.id` monotonicity across deletions)

Tables cleared in one transaction with `PRAGMA secure_delete = ON` by their owning modules:
- `internal/identity.ClearEphemeral`: `session`, `sign_in_failure`, `sign_in_block`
- `internal/search.ClearIndexState`: `search_generation`, `search_rebuild`, `search_needs_rebuild` (in FK-safe order: `search_generation` before `search_rebuild`; table-existence guarded for older schemas)

### 1.6 Restore Directory Lifecycle

```text
[Empty or Absent DIR]
    │  pre-flight OK (DIR valid + backup-header.json valid)
    ▼
[DIR created / chmod 0700 + .restore-in-progress fsynced]
    │  unpack & verify blobs/* -> catalog.db -> backup-complete.json
    │  verify COUNT(message) on catalog.db
    │  flush catalog.db + syncAll(DIR) (Linux: syncfs; macOS: tree fsync)
    │
    ├── on any error / signal / crash ──▶ [.restore-in-progress remains]
    │                                     (refused by serve, account, import,
    │                                      backup, restore, archive.CheckStorage)
    │
    ▼  unlink(.restore-in-progress) + syncDir(DIR)
[Finished Restorable Archive]
    │  serve starts -> Recover() -> clean first search index build -> pending deletion cleanup
    ▼
[Running Archive]
```

---

## 2. Health Counts (`internal/archive` + `internal/search`)

Computed on demand for `GET /api/status` (no new tables):

| Field | Owner | Source Query / Rule |
| --- | --- | --- |
| `Captured` | `internal/archive` | `SELECT COUNT(*) FROM message` (pending deletions are already deleted from `message`). |
| `Indexed` | `internal/search` via `internal/archive` | `nil` (JSON `null` / UI `"Unknown"`) whenever `Search != SearchAvailable`. When `SearchAvailable`, let `cursor` be `active.cursor` if an active generation exists, else `building.cursor` (0 if none). Computed in one read tx as `COUNT(processed_seq IS NOT NULL AND processed_seq <= cursor) - COUNT(processing_state = 'unreadable' AND processed_seq <= cursor)`. |
| `Unreadable` | `internal/archive` | `COUNT(*) FROM message WHERE processing_state = 'unreadable'` (moved from `processing` to top-level `archive` counts in status API and UI). |

---

## 3. Integrity Check & Unified Problem State (`internal/opstatus`)

All fields are strictly PII-free (no message bodies, subjects, addresses, display names, or file names). Enforced by `TestEntitiesHoldOnlyTheAllowedFields` in `internal/opstatus/opstatus_test.go` and `cmd/mailarkiv/markers_test.go`.

### 3.1 `IntegrityState` (closed enum)

| Value | Wire String | Transitions From | Transitions To |
| --- | --- | --- | --- |
| `IntegrityNotRun` | `not_run` | Initial state on server start | `IntegrityRunning` |
| `IntegrityRunning` | `running` | `IntegrityNotRun`, `IntegrityFinished`, `IntegrityStopped` | `IntegrityFinished`, `IntegrityStopped` |
| `IntegrityFinished` | `finished` | `IntegrityRunning` | `IntegrityRunning` |
| `IntegrityStopped` | `stopped` | `IntegrityRunning` | `IntegrityRunning` |

### 3.2 `IntegrityStopCause` (closed enum)

| Value | Wire String | Meaning |
| --- | --- | --- |
| `StopCausePermissionDenied` | `permission_denied` | Permission denied reading `blobs/` or listing a subdirectory. |
| `StopCauseStorageUnreadable` | `storage_unreadable` | `blobs/` or a subdirectory is missing or cannot be opened/listed. |
| `StopCauseStorageError` | `storage_error` | Other filesystem I/O error while reading `blobs/` or a subdirectory. |

### 3.3 `IntegrityCounts` & `IntegrityCheck`

| Struct / Field | Go Type | Rules |
| --- | --- | --- |
| `IntegrityCounts.MissingOriginal` | `int` | Exact count of active missing-original findings (`>= 0`). |
| `IntegrityCounts.DamagedOriginal` | `int` | Exact count of active damaged-original findings (`>= 0`). |
| `IntegrityCounts.UnreferencedOriginal` | `int` | Exact count of active unreferenced originals from latest check (`>= 0`). |
| `IntegrityCounts.CatalogDamaged` | `int` | `0` or `1`. |
| `IntegrityCheck.State` | `IntegrityState` | Closed state above. |
| `IntegrityCheck.StartedAt` | `*time.Time` | Non-nil only while `State == IntegrityRunning`. |
| `IntegrityCheck.Checked` | `int64` | Originals checked so far while `running` (`0 <= Checked <= Total`). |
| `IntegrityCheck.Total` | `int64` | Total originals to check while `running` (raised to `Checked` if archive grows mid-run). |
| `IntegrityCheck.LastFinishedAt` | `*time.Time` | Persists across subsequent running or stopped checks until next finish or restart. |
| `IntegrityCheck.StoppedAt` | `*time.Time` | Non-nil only when `State == IntegrityStopped`. |
| `IntegrityCheck.StopCause` | `IntegrityStopCause` | Non-empty only when `State == IntegrityStopped`. |
| `IntegrityCheck.Counts` | `IntegrityCounts` | Per-kind exact counts of the latest finished check, live-decremented when individual findings are resolved by delete or re-import. |

### 3.4 Unified `FailureEvent` Additions & Exact Deduplication Structures

- New closed `opstatus.Category`: `CatalogDamaged = Category{name: "catalog_damaged"}` (non-search).
- Optional fields added to `opstatus.FailureEvent`:
  - `CapturedAt *time.Time` (`json:"captured_at,omitempty"`) — set for `StoredOriginalMissing` and `StoredOriginalDamaged` (`message.first_archived_at`).
  - `Size *int64` (`json:"size,omitempty"`) — set for `StoredOriginalMissing` and `StoredOriginalDamaged` (`message.size`).
- Internal deduplication & scaling invariants in `opstatus.Status`:
  - `missingIDs`, `damagedIDs`: chunked bitsets (`map[int64][64]uint64`, 512 bytes per 4,096 IDs; ~625 KiB at 5,000,000 IDs) holding every active unrestored missing/damaged `message_id`. Guarantees a `message_id` sits in at most one of the two sets and never double-counts across runtime reads and Check integrity.
  - `catalogDamaged bool`: whether the latest finished check reported catalog damage.
  - `unreferencedTotal int`: exact count of active unreferenced originals (from startup recovery initially, replaced when a check finishes, decremented on matching import).
  - **Display cap (`MaxDisplayedFindings = 100`)**: Combined displayed entries across active `CatalogDamaged`, active unrestored `StoredOriginalMissing`, active unrestored `StoredOriginalDamaged`, and `Unreferenced` are capped at 100 (priority order on check finish: `catalog_damaged` → `stored_original_missing` → `stored_original_damaged` → `unreferenced`). Exact totals remain accurate at all scales.
  - **Log cap (`MaxLoggedFindings = 1_000`)**: On `FinishIntegrityCheck`, emit `"integrity check finished"` with exact counts plus at most 1,000 `"integrity finding"` lines (noting `omitted_findings` when total exceeds 1,000).
  - **Concurrent run resolution tracking**: While `State == IntegrityRunning`, `ResolveDeletedMessages(ids)` and `ResolveRestoredOriginal(messageID, contentHash, wasUnreferenced)` update current visible state AND record the resolved IDs/hashes in a run-scoped map so `FinishIntegrityCheck` filters them out before publishing.
  - **`ProblemCount()`**:
    `unreferencedTotal + missingIDs.Count() + damagedIDs.Count() + btoi(catalogDamaged) + sum(f.Repeats for non-active-integrity failures)`
    (plus `len(problemSources) + (1 if search != available) + (1 if indexing == paused)` in `internal/web/status.go`).
