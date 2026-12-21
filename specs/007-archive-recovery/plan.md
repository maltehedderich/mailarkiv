# Implementation Plan: Know the Archive Can Be Recovered

**Branch**: `007-archive-recovery` | **Date**: 2026-12-21 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/007-archive-recovery/spec.md`

## Summary

Deliver live consistent backup and verified restore (`mailarkiv backup`, `mailarkiv restore`), archive health counts (`Captured`, `Indexed`, `Couldn't be read`), an administrator-triggered background integrity check unified into the Status screen's Problems list, crash-restarting systemd and Docker Compose definitions, per-architecture Linux release archives containing the exact tested container binaries, ADR 0018, and updated operator and architecture documentation.

Backups use a single uncompressed POSIX PAX tar stream (`backup-header.json` → `blobs/ab/cd/<hash>` → stripped `VACUUM INTO` `catalog.db` → `backup-complete.json`) staged inside `<data-dir>/tmp/` with `PRAGMA temp_store_directory` and `PRAGMA secure_delete = ON` so `--stdout` works in the shipped `--read-only` container without extra mounts and never blocks capture, collection, processing, search, rebuilds, or deletions. Restore validates the tar in one sequential pass (`--input` or `--stdin`), guards incomplete directories with a durable `.restore-in-progress` marker refused by all archive commands and `serve`, flushes data and directory metadata before finalizing (`syncfs` on Linux, recursive `fsync` on macOS), and lets the server start a clean automatic index build. Integrity checks paginate `message`, validate `catalog.db` and every referenced original, close concurrent capture races via `blobs/` `LOCK_EX` only on candidate unreferenced files, and unify missing/damaged/unreferenced/catalog-damaged reporting in `internal/opstatus` with chunked-bitset deduplication and immediate clearing on permanent deletion or matching re-import.

## Technical Context

**Language/Version**: Go 1.27.3 (`go.mod`), TypeScript + SvelteKit (Svelte 5, Bun 1.4, Node 26), Rust 1.100.0 (`mailarkiv-search/`, unchanged)

**Primary Dependencies**: Go stdlib (`archive/tar`, `crypto/sha256`, `encoding/json`, `net/http`, `log/slog`, `syscall`), `modernc.org/sqlite v1.64.0` (SQLite 3.54.1), `golang.org/x/sys v0.51.0` (`unix.Syncfs` on Linux), Valibot, Lucide icons via `unplugin-icons` — **zero new dependencies**

**Storage**: Local filesystem (`blobs/ab/cd/<sha256>`, `tmp/`, `index/`, `.restore-in-progress`) and SQLite WAL catalog (`catalog.db`, `PRAGMA user_version = 6`, zero new schema migrations); integrity check state and findings live in memory in `internal/opstatus` and in structured JSON logs

**Testing**: `go test -race ./...` (including `internal/testkit/archtest`, `-tags faults` crash matrices, privacy marker tests, and Linux `strace` syscall ordering), `vitest run`, `playwright test` (Chromium, 360 px + desktop), `cargo test --locked`, `scripts/smoke-test-image.sh` (Docker container smoke test on amd64/arm64), and manual `mise run sizing:recovery` on the 5,000,000-message Linux sizing host

**Target Platform**: Linux (`amd64` and `arm64`) for production, container images, release tarballs, and systemd; macOS for development (platform-specific durability sync isolated in `sync_linux.go` / `sync_other.go`; Linux-only tests in `*_linux_test.go`)

**Project Type**: Go modular monolith with embedded static SvelteKit frontend, supervised Rust search helper binary, and host CLI commands

**Performance Goals**: At 5,000,000 messages (~40 GB originals, 4 cores, 8 GiB RAM): backup ≤ 4 h, restore ≤ 4 h, integrity check ≤ 4 h (SC-006); post-restore restart answers HTTP within 30 s and resumes IMAP within 6 min (SC-005); `GET /api/status` avoids 5M-row table lookups via indexed subtraction and caps displayed integrity findings at 100

**Constraints**: Must work in `--read-only` containers without `/tmp` tmpfs (FR-002); zero new runtime dependencies; `internal/testkit/archtest` strictly enforces module import rules and single-owner SQLite table writes; WCAG 2.2 AA light/dark contrast, keyboard-only operation, zero horizontal scroll at 360 px (`frontend/DESIGN.md`); zero PII in logs, findings, or CLI reports

**Scale/Scope**: Up to 5,000,000 messages per installation (~40 GB blobs + multi-GB catalog, requiring PAX tar past 8 GiB, chunked bitsets ≤ 625 KiB for 5M finding deduplication, O(1)-memory `O_CREATE|O_EXCL` duplicate detection on restore, 100-item UI display cap, 1,000-item CLI omitted/log finding caps, compact `999+` nav badge)

## Constitution Check

*Evaluated against [the engineering constitution](../../.specify/memory/constitution.md) (v1.0.0, ratified 2026-11-06) before Phase 0 research and re-checked after Phase 1 design.*

| Principle | Pre-Design Gate | Post-Design Gate | Notes |
| --- | --- | --- | --- |
| **I. User Value, YAGNI, Bounded Scope** | PASS | PASS | Strictly within spec scope. No scheduling, compression, encryption, incremental backups, CLI integrity check, or persisted check history. Reuses existing `opstatus`, `bulkimport` CLI conventions, `MessageSheet` `/?open={id}`, `sources` auto-refresh, `fault.At`, and `smoke-test-image.sh`. |
| **II. Modular Architecture** | PASS | PASS | Adds one cohesive module `internal/backup` (parallel to `internal/bulkimport` and `internal/export`), registered in `archtest_test.go`. Integrity check belongs in `internal/archive` + `internal/opstatus`. Snapshot table stripping delegates to owning modules (`identity.ClearEphemeral`, `search.ClearIndexState`) so every table keeps one writer. CLI (`cmd/mailarkiv`) and HTTP (`internal/web`) remain thin adapters. |
| **III. Explicit Contracts & Failures** | PASS | PASS | Closed enums for `OmittedReason`, `IntegrityState`, `IntegrityStopCause`, `CatalogDamaged`, exit codes (`0`/`1`/`2`/`3`). Strict trust-boundary validation on restore (regular files, canonical paths, `O_CREATE|O_EXCL`, SHA-256 + `originals_digest`, `DisallowUnknownFields`, tar mid-block check) and Valibot on frontend API responses. Backend and embedded frontend API changes ship together. |
| **IV. Security & Privacy by Default** | PASS | PASS | Zero new dependencies. `POST /api/integrity/check` requires session auth + `http.NewCrossOriginProtection`. `PRAGMA secure_delete = ON` zeroes session tokens and sign-in failure keys in backup snapshots. Exact-UID ownership check, `0o700`/`0o600` modes, `terminalSafe` CLI output, PII-free findings/logs verified by reflection and marker tests. Hardened systemd unit (`ProtectSystem=strict`, `PrivateTmp=true`) and Compose file (`read_only: true`, `cap_drop: [ALL]`). |
| **V. Test According to Risk** | PASS | PASS | High-risk paths (backup/restore fidelity, corruption/truncation/crafted tars, SIGKILL/`ENOSPC`/`EPIPE` crashes, `strace` durability order, concurrent check races, deletion/re-import clearing, 360 px a11y, read-only container backup) automated at the lowest effective layer. Existing test updates caused by intentional spec changes are explicitly listed below. |
| **VI. Small Batches, Fast Feedback** | PASS | PASS | Organized into 7 independent vertical slices below. Every required check from `AGENTS.md` is mapped to its layer. New `sizing:recovery` task will be documented in `AGENTS.md` in the same change. ADR 0018 records the lasting backup format decision. |

**Gate result**: **PASS** (no violations; Complexity Tracking table empty).

## Project Structure

### Documentation (this feature)

```text
specs/007-archive-recovery/
├── plan.md                      # This file
├── research.md                  # Phase 0 technical decisions and alternatives
├── data-model.md                # Entities, invariants, state transitions
├── quickstart.md                # Runnable end-to-end validation scenarios
├── contracts/
│   ├── backup-format.md         # Tar archive layout, JSON schemas, .restore-in-progress
│   ├── cli.md                   # mailarkiv backup & restore CLI contract
│   ├── http-api.md              # GET /api/status, POST /api/integrity/check, UI copy
│   └── deployment.md            # Systemd unit, Compose file, release asset contract
└── checklists/
    └── requirements.md          # Spec quality checklist
```

### Source Code (repository root)

```text
cmd/mailarkiv/
├── main.go                      # Register backup and restore subcommands + usage text
├── backup.go                    # [NEW] mailarkiv backup CLI adapter (flags, signals, progress, report)
├── restore.go                   # [NEW] mailarkiv restore CLI adapter (flags, signals, progress, report)
├── serve.go                     # Refuse unfinished restore early; wire integrity check shutdown
├── account.go                   # Refuse unfinished restore before opening catalog
├── import.go                    # Refuse unfinished restore in checkImportDataDir
├── backup_test.go               # [NEW] CLI backup/restore process, refusal, pipe, signal tests
├── crash_test.go                # Add backup & restore fault/SIGKILL crash matrices
├── markers_test.go              # Verify zero PII in integrity findings/logs & backup/restore output
└── syscall_linux_test.go        # Add Linux strace durability-order tests for backup & restore

internal/
├── backup/                      # [NEW] Cohesive backup & restore domain module
│   ├── backup.go                # Snapshot, single-read/stream verify, tar writer, omission classification
│   ├── restore.go               # Pre-flight, .restore-in-progress, single-pass verify/unpack, finalize
│   ├── format.go                # BackupHeader, BackupCompletion, OmittedReason, path & tar validation
│   ├── path.go                  # Symlink-aware insideDir & owner/target checks
│   ├── sync_linux.go            # unix.Syncfs with recursive fsync fallback
│   ├── sync_other.go            # Recursive file/dir fsync for non-Linux (macOS)
│   └── backup_test.go           # Unit tests: roundtrip, corruption, crafted tars, older/newer schemas
├── sqlitedb/
│   └── sqlitedb.go              # Export SchemaVersion() and non-mutating OpenForBackup() helper
├── identity/
│   └── identity.go              # Add ClearEphemeral(ctx, tx) owning session/sign_in_* deletion
├── search/
│   ├── generation.go            # Add ClearIndexState(ctx, tx) owning search_* deletion
│   └── report.go                # Compute Indexed count (nil when Unavailable or NeedsRebuild)
├── archive/
│   ├── archive.go               # Unfinished-restore marker constant & CheckNotRestoring(dataDir)
│   ├── integrity.go             # [NEW] Background Check integrity engine (catalog, blobs, unreferenced)
│   ├── integrity_test.go        # [NEW] Damage, concurrency (capture/delete/import), stop-cause tests
│   ├── recovery.go              # CheckNotRestoring in CheckStorage; flock-aware skip for live backup-* tmp
│   ├── capture.go               # Notify opstatus on re-import (ResolveRestoredOriginal)
│   ├── retrieve.go              # Include CapturedAt & Size on missing/damaged runtime events
│   ├── snapshot.go              # Include CapturedAt & Size on export CheckStored missing/damaged events
│   ├── operations.go            # Notify opstatus on deletion commit (ResolveDeletedMessages)
│   └── processed.go             # Add Captured count & CountIndexedThrough(ctx, cursor) query
├── opstatus/
│   ├── opstatus.go              # CatalogDamaged, IntegrityCheck state, bitset dedup, 100/1000 caps, clear hooks
│   ├── bitset.go                # [NEW] Compact chunked uint64 bitset for exact 5M-ID deduplication
│   └── opstatus_test.go         # Update allowed-fields reflection test; test dedup, caps, clear, logging
├── web/
│   ├── web.go                   # Register POST /api/integrity/check (access: signedIn)
│   ├── status.go                # Add archive counts, integrity state, totals, POST /api/integrity/check handler
│   └── status_test.go           # Update contract assertions; add integrity check & dedup HTTP tests
├── sizing/cmd/sizing/
│   ├── main.go                  # Add `sizing recovery --data-dir DIR --results FILE` subcommand
│   ├── recovery.go              # [NEW] Measure integrity check, backup, and restore at scale + appendResults
│   └── sizing_test.go           # Add 50-message recovery measurement test
└── testkit/archtest/
    └── archtest_test.go         # Declare internal/backup in allowedImports (+ sizing import)

frontend/
├── src/lib/
│   ├── api/
│   │   ├── status.ts            # Update StatusSchema (archive, integrity, totals, catalog_damaged) + startIntegrityCheck()
│   │   └── status.test.ts       # Update schema tests for new status & integrity check contract
│   └── status/
│       ├── categories.ts        # Unify Missing original, Damaged original, Unreferenced, Catalog damaged copy
│       ├── integrity.ts         # [NEW] Integrity state words, stop cause words, count summary helpers
│       └── integrity.test.ts    # [NEW] Unit tests for integrity state copy & summaries
├── src/routes/(app)/
│   ├── +layout.svelte           # Compact 999+ nav problem-count pill with exact visually hidden count
│   └── status/
│       ├── +page.ts             # depends(STATUS_DATA) for auto-refresh invalidation
│       └── +page.svelte         # Top Archive counts, unified Problems (/?open={id}, FullHash, cap note), Integrity section & live polling
└── tests/e2e/
    ├── status.spec.ts           # Update for top counts & unified copy; add Check integrity, dedup, delete/re-import clear, 999+ badge, 360 px keyboard tests
    └── problems.spec.ts         # Update for Couldn't be read moved to Archive section

deploy/                          # [NEW]
├── mailarkiv.service            # Hardened systemd service unit (Restart=always)
└── compose.yaml                 # Hardened Docker Compose file (restart: unless-stopped)

scripts/
└── smoke-test-image.sh          # Add read-only container backup --stdout & restore --stdin verification

.github/workflows/
└── release.yml                  # Extract tested binaries from image per arch, pack tarballs, attach unit & pinned compose.yaml

docs/
├── adr/0018-backup-archive-format.md  # [NEW] ADR on tar backup format, streaming, and snapshot design
├── OPERATIONS.md                # Host key-first setup, release archive install, backup/restore/drill guides, remove outdated claims
├── ARCHITECTURE.md              # Update backup rule 10 & rule 6; remove Tantivy validate_checksum claim
└── research/search-sizing/README.md  # Target for 5M recovery sizing measurements (SC-006)

README.md                        # Update status, deployment, and remove delivered items from Planned features
mise.toml                        # Add sizing:recovery task
AGENTS.md                        # Document sizing:recovery in required/manual checks table
```

**Structure Decision**: Preserve the existing Go modular monolith (`cmd/mailarkiv`, `internal/*`) + embedded SvelteKit (`frontend/`) layout. Introduce only two new directories with concrete present responsibilities: `internal/backup` (backup/restore domain logic, parallel to `internal/bulkimport` and `internal/export`) and `deploy/` (shipped `mailarkiv.service` and `compose.yaml`). Update `internal/testkit/archtest/archtest_test.go` to declare `internal/backup`'s exact allowed imports: `internal/archive`, `internal/buildinfo`, `internal/fault`, `internal/identity`, `internal/search`, `internal/sqlitedb`.

## Vertical Delivery Slices

Ordered by spec priority (P1 → P2 → P3) so each slice lands complete, tested, and releasable:

1. **Slice 1 — Backup & Restore Core (`internal/backup`, `sqlitedb`, `identity`, `search`, `archive` marker)**:
   - Non-mutating catalog check + `VACUUM INTO` in `tmp/` (`PRAGMA temp_store_directory`, `PRAGMA secure_delete = ON`, owning-module strip helpers, flock-safe `archive.Recover`).
   - PAX tar writer/reader (`contracts/backup-format.md`), single-read small-blob verification, omission classification, `.restore-in-progress` marker, `sync_linux.go`/`sync_other.go` durability barrier.
   - `archtest` rules updated and passing.
2. **Slice 2 — Host CLI & Crash/Syscall Hardening (`cmd/mailarkiv/backup.go`, `restore.go`, guards on `serve`/`account`/`import`)**:
   - `mailarkiv backup` (`--output` / `--stdout`) and `mailarkiv restore` (`--input` / `--stdin`), exit codes `0`/`1`/`2`/`3`, 10 s stderr progress, terminal-safe reports, `SIGPIPE`/`SIGINT`/`SIGTERM` handling.
   - Unfinished-restore refusal across `serve`, `account`, `import`, `backup`, `restore`.
   - Process tests, `fault.At` SIGKILL/`ENOSPC`/`EIO` crash matrix, Linux `strace` fsync/syncfs ordering test, older/newer schema tests.
3. **Slice 3 — Archive Health Counts & `Indexed` Query (`archive`, `search`, `web`, `frontend`)**:
   - `Captured`, `Indexed` (cursor-based subtraction; `null` when `Unavailable` or `NeedsRebuild`), `Unreadable` moved to `archive` in `GET /api/status` and top of `/status`.
   - Unit + web + E2E tests verifying counts across all processing and search states.
4. **Slice 4 — Unified Integrity Check Engine & API (`opstatus`, `archive/integrity.go`, `web`)**:
   - Chunked-bitset deduplication, `CatalogDamaged`, `IntegrityCheck` lifecycle, 100 display cap, 1,000 log cap, deletion & re-import clearing hooks in `archive/operations.go` and `archive/capture.go`.
   - Background integrity check (`PRAGMA integrity_check(1)`, `PRAGMA foreign_key_check`, paginated blob verification, race-free `LOCK_EX` unreferenced confirmation, unreadable directory stop).
   - `POST /api/integrity/check`, updated `GET /api/status`, marker privacy tests, concurrency tests.
5. **Slice 5 — Status Screen Integrity UI & Compact Badge (`frontend`)**:
   - Unified Problems copy (`Missing original`, `Damaged original`, `Unreferenced original(s)`, `Catalog damaged`), `<FullHash>`, `/?open={id}` message-view links, display-cap note.
   - **Integrity** section with **Check integrity** button, live progress bar, 1 s auto-refresh via SvelteKit `invalidate` (preserving focus + polite live region announcements), compact `999+` nav badge.
   - Vitest unit tests + Playwright E2E tests (desktop & 360 px keyboard-only, delete/re-import clearing, double-click deduplication, 999+ badge).
6. **Slice 6 — Systemd Unit, Compose File, Release Packaging & Container Smoke Test (`deploy/`, `.github/workflows/release.yml`, `scripts/smoke-test-image.sh`)**:
   - `deploy/mailarkiv.service` and `deploy/compose.yaml`.
   - Release workflow extracts tested `mailarkiv` and `mailarkiv-search` binaries from the pushed digest image per arch (`amd64`, `arm64`), verifies them, builds tarballs with `mailarkiv.service`, and attaches tarballs + unit + version-pinned `compose.yaml`.
   - Extend `scripts/smoke-test-image.sh` with `--read-only` container `backup --stdout` + `restore --stdin` verification.
7. **Slice 7 — ADR 0018, Documentation & 5M Sizing Support (`docs/`, `README.md`, `internal/sizing/`, `mise.toml`, `AGENTS.md`)**:
   - Write `docs/adr/0018-backup-archive-format.md`.
   - Update `docs/OPERATIONS.md`, `docs/ARCHITECTURE.md`, and `README.md` to satisfy FR-025, FR-026, and SC-007.
   - Add `sizing recovery` subcommand + `mise run sizing:recovery` task + `AGENTS.md` documentation + 50-message sizing unit test.

## Required Checks & Verification Matrix

Per Constitution Governance and `AGENTS.md`, every affected layer must pass its required checks:

| Command | Layer | Covers for This Feature | Platform Notes |
| --- | --- | --- | --- |
| `mise run lint` | Static | `gofmt`, `go vet`, `staticcheck`, `prettier`, `cargo fmt`/`clippy` (both normal and `--features faults`) | Runs on macOS and Linux CI |
| `mise run typecheck` | Static | `svelte-kit sync`, `svelte-check --fail-on-warnings` (validates updated Valibot & Status types) | Runs on macOS and Linux CI |
| `mise run server:test` | Unit, integration, process, fuzz | `archtest`, `internal/backup`, `internal/archive/integrity`, `internal/opstatus`, `internal/web/status`, `cmd/mailarkiv` CLI/crash/marker tests, Linux `strace` durability tests | `syscall_linux_test.go` & `/proc` sizing tests skip on macOS and MUST pass on Linux CI (`amd64` + `arm64`) |
| `mise run frontend:test` | Unit | `api/status.test.ts`, `status/integrity.test.ts`, `status/groups.test.ts` | Runs on macOS and Linux CI (`amd64` + `arm64`) |
| `mise run test:e2e` | End-to-end | `status.spec.ts`, `problems.spec.ts`, `delete-message.spec.ts` (Chromium desktop + 360 px keyboard) | Runs on macOS and Linux CI |
| `mise run search:test` | Unit, integration | Unchanged Rust search helper regression check | Runs on macOS and Linux CI |
| `mise run audit` | Static (network) | `govulncheck`, `bun audit`, `cargo audit` (zero new dependencies added) | Runs on macOS and Linux CI |
| `mise run image:build` + `mise run image:test` | Container | Distroless `--read-only` container `backup --stdout` + `restore --stdin` + start + SIGTERM | Runs in CI `image` job (`amd64` + `arm64`) and release workflow |
| Linux host manual/release verification | Ops / Acceptance | US4 SIGKILL restart under `deploy/mailarkiv.service` (systemd) & `deploy/compose.yaml`, US5 unpacked release tarball on amd64/arm64 | Requires Linux systemd host & Docker Compose |
| `mise run sizing:recovery` | Performance (manual) | SC-006: 5,000,000-message integrity check, backup, and restore each ≤ 4 h on 4-core / 8 GiB Linux host | Manual on sizing host; results recorded in `docs/research/search-sizing/README.md` & `docs/OPERATIONS.md` |

### Existing Tests Updated for Specified Behavior Changes (Constitution Principle V)

The following existing tests will be updated strictly to reflect intentional behavior changes defined in [spec.md](spec.md):
- `internal/opstatus/opstatus_test.go`: update `TestEntitiesHoldOnlyTheAllowedFields` for new PII-free `CapturedAt`/`Size` fields on `FailureEvent` and new `IntegrityCheck`/`IntegrityCounts` structs.
- `internal/web/status_test.go` and `frontend/src/lib/api/status.test.ts`: update expected `GET /api/status` JSON shape (`archive` counts with `unreadable` moved out of `processing`, `integrity` object, exact totals, `catalog_damaged` category).
- `frontend/tests/e2e/status.spec.ts` and `frontend/tests/e2e/problems.spec.ts`: update selectors/copy for `Couldn't be read` moving from Processing to the top Archive counts, unified `"Missing original"` / `"Damaged original"` names and next steps, and `/?open={id}` message-view links replacing history-only `?message={id}` links.

## Complexity Tracking

No constitutional violations. All principles are satisfied directly without exceptions.
