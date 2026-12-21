# Contract: Status & Integrity Check HTTP API and UI

**Feature**: [spec.md](../spec.md)

All routes below require a valid `__Host-mailarkiv_session` cookie (`access: signedIn`). State-changing routes (`POST`) are protected by Go's `http.NewCrossOriginProtection()` (`403` `{"error":"cross_origin"}`). Every response sets `MailArkiv-Response: 1` and `Cache-Control: no-store`. No response field carries message content, addresses, names, or file names.

---

## 1. `GET /api/status`

**Auth**: `signedIn` (`401` `{"error":"no_session"}` if unauthenticated).

### Response `200 OK`

```json
{
  "started_at": "2026-12-21T12:00:00.000Z",
  "archive": {
    "captured": 1284,
    "indexed": 1280,
    "unreadable": 2
  },
  "processing": {
    "cleanup_failures": 0,
    "pending_deletions": 0,
    "not_processed": 1,
    "processed_with_problems": 3
  },
  "search": {
    "state": "available",
    "next_start_at": null,
    "needs_rebuild": null,
    "restarts": 0,
    "indexing": {
      "state": "up_to_date",
      "waiting": 0,
      "done": null,
      "to_do": null,
      "free_bytes": 53687091200,
      "pause_below_bytes": 2147483648,
      "resume_at_bytes": 3221225472
    },
    "rebuild": null
  },
  "integrity": {
    "state": "finished",
    "started_at": null,
    "checked": null,
    "total": null,
    "last_finished_at": "2026-12-21T12:15:30.000Z",
    "stopped_at": null,
    "stop_cause": null,
    "counts": {
      "missing_original": 1,
      "damaged_original": 0,
      "unreferenced_original": 1,
      "catalog_damaged": 0
    }
  },
  "recovery": {
    "finished_at": "2026-12-21T12:00:00.410Z",
    "temp_files_removed": 0,
    "temp_files_not_removed": 0,
    "unreferenced_found": 0
  },
  "sources": [],
  "unreferenced_total": 1,
  "unreferenced": [
    {
      "content_hash": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
      "size": 4096
    }
  ],
  "missing_original_total": 1,
  "damaged_original_total": 0,
  "failures": [
    {
      "at": "2026-12-21T12:15:29.500Z",
      "category": "stored_original_missing",
      "message_id": 42,
      "captured_at": "2026-12-20T09:10:00.000Z",
      "size": 8192,
      "content_hash": "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210",
      "restored": false,
      "repeats": 1,
      "last_at": "2026-12-21T12:15:29.500Z"
    }
  ]
}
```

### Field Rules & Breaking/Evolution Changes (Updated Together in Go + Frontend)

- **`archive`** (new top-level object):
  - `captured`: integer `>= 0` (messages in `message`, excluding pending deletions).
  - `indexed`: integer `>= 0` or `null`. **Must be `null`** whenever `search.state` is `"unavailable"` or `"needs_rebuild"`.
  - `unreadable`: integer `>= 0` (moved out of `processing` so it is not repeated).
- **`processing`**:
  - Keeps `cleanup_failures` (omitempty), `pending_deletions` (omitempty), `not_processed`, `processed_with_problems`. Removes `unreadable` (now on `archive`).
- **`integrity`** (new top-level object):
  - `state`: `"not_run" | "running" | "finished" | "stopped"`.
  - While `state == "running"`: `started_at` (RFC 3339), `checked` (`>= 0`), `total` (`>= 0`, `checked <= total`) are non-null; `last_finished_at` stays non-null if a previous check finished.
  - While `state != "running"`: `started_at`, `checked`, `total` are `null`.
  - When `state == "stopped"`: `stopped_at` (RFC 3339) and `stop_cause` (`"permission_denied" | "storage_unreadable" | "storage_error"`) are non-null.
  - `counts`: `{ "missing_original", "damaged_original", "unreferenced_original", "catalog_damaged" }` — exact counts from the latest finished check (all `0` before the first finish; live-decremented when findings are resolved by delete or re-import).
- **`unreferenced_total`**, **`missing_original_total`**, **`damaged_original_total`**:
  - Exact active counts across both startup recovery / runtime reads and the latest finished integrity check (deduplicated by `message_id`).
- **`failures` & `unreferenced` display cap**:
  - Adds `"catalog_damaged"` to the closed `FailureCategory` union.
  - Adds optional `captured_at` (RFC 3339) and `size` (integer `>= 0`) to `FailureEvent` for `stored_original_missing` and `stored_original_damaged`.
  - Combined displayed active integrity findings (`catalog_damaged` + active unrestored `stored_original_missing` + active unrestored `stored_original_damaged` + `unreferenced`) are capped at **100** items. Non-integrity failures remain uncapped.

---

## 2. `POST /api/integrity/check`

Starts a background integrity check if none is running, or returns the running check's state without starting a second check.

- **Auth**: `signedIn` (`401` `{"error":"no_session"}`)
- **CSRF**: `http.NewCrossOriginProtection()` (`403` `{"error":"cross_origin"}`)
- **Request body**: empty

### Responses

- **`202 Accepted`** (a new check started):
  ```json
  {
    "integrity": {
      "state": "running",
      "started_at": "2026-12-21T12:20:00.000Z",
      "checked": 0,
      "total": 1284,
      "last_finished_at": null,
      "stopped_at": null,
      "stop_cause": null,
      "counts": {
        "missing_original": 0,
        "damaged_original": 0,
        "unreferenced_original": 0,
        "catalog_damaged": 0
      }
    }
  }
  ```
- **`200 OK`** (a check was already running; no second check started): same JSON shape with current `checked`/`total` progress.

---

## 3. `GET /api/session`

Unchanged JSON shape: `{ "problem_count": int, "expires_in": int64 }`.

- `problem_count` includes exact deduplicated counts for active unreferenced originals, active unrestored missing/damaged originals, catalog damage (0 or 1), other failure events (with repeats), problem sources, search unavailable/needs-rebuild (+1), and indexing paused (+1).
- The navigation badge renders `999+` visibly when `problem_count > 999`, while screen-reader text announces the exact count (`"1,234 problems"`) and Status displays exact totals.

---

## 4. Unified UI Copy & Interaction Contract (`frontend/`)

- **Top section (`Archive`)**: Opens `/status` with `Captured`, `Indexed` (`"Unknown"` when `null`), and `Couldn't be read` (`tabular-nums`, no "healthy" verdict). `Couldn't be read` is removed from `Processing`; the `Processing problems` link still renders when `processing.processedWithProblems > 0 || archive.unreadable > 0`.
- **Unified Problems names, details, and next steps**:
  - `stored_original_missing` → **`Missing original`**, link `Message {id}` to `/?open={id}` (message sheet with **Delete** and **History**), capture date, size, `<FullHash>`. Next step: `"Import the original again, for example by extracting the file named by the hash from an older backup, or delete the message if it was deleted on purpose, such as during a backup."`
  - `stored_original_damaged` → **`Damaged original`**, same details, link `/?open={id}`, and next step.
  - `unreferenced` → **`Unreferenced original`** / **`Unreferenced originals`**, size and `<FullHash>`. Next step: `"None needed. Importing the same file again uses it."`
  - `catalog_damaged` → **`Catalog damaged`**. Next step: `"Stop the server and restore the latest backup."`
  - When total active integrity findings exceed the displayed items (`100`), show a quiet note with exact displayed vs total count and that the server log lists up to 1,000 findings.
- **Integrity section (`Integrity`)**:
  - Displays current state (`Not run since the server started`, `Checking` with `<checked> of <total> originals checked` + progress bar + optional `Last finished at <time>`, `No problems found` or per-kind counts + `Finished at <time>`, or `Stopped` with cause + `Stopped at <time>`).
  - Button `Check integrity` stays in place (disabled reading `Checking…` while running).
  - Auto-refreshes every 1 second while `state === "running"` via SvelteKit `invalidate`, never moving keyboard focus; announces state transitions in a visually hidden `role="status"` region and refreshes session data on finish so the nav badge updates.
  - Works by keyboard alone and fits 360 px viewport without horizontal scrolling.
