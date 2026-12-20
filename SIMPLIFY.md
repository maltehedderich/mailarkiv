# Repository Simplification Plan

Working checklist for the `simplify-repo` branch. Each phase is an independent batch that keeps `main` releasable and ends with the required `mise run` checks passing.

## Before starting

- [x] **Sync `simplify-repo` with `origin/main`** (and sync again once PR #57 `006-delete-message` merges).
  - Fast-forwarded `simplify-repo` from `c18cdb0` (`2026.12.1`) to `origin/main` (`ff0b184`), then rebased `simplify-repo` onto `origin/main` (`979b1ce`, PR #57 `006-delete-message`) after Phases 1–2 and reconciled Phase 3's `internal/search/{search,matching}.go` with `979b1ce`'s post-catalog-read `SearchEpoch` check.
- [x] **Confirm three scope choices:**
  1. `dev/linux/`: **drop** `dev/linux/` and `linux:build`/`linux:check`/`linux:shell` (rely on CI's amd64/arm64 runners for the 8 `_linux_test.go` files, amend ADR 0010).
  2. `specs/001`–`006` (11,613 lines): **prune** completed specs after decoupling links from `README.md` and ADRs `0003`, `0006`, and `0012`.
  3. `.agents/skills/` vs `.claude/skills/`: **keep both**.

---

## Phase 1: Remove `dev/`, fix Docker & Dependabot drift, reconcile ADR 0014

Fixes active digest drift between `Dockerfile` and `dev/linux/Dockerfile`, puts the production `Dockerfile` under Dependabot, and resolves the duplicate ADR 0014 numbering.

- [x] Move `dev/image/smoke-test.sh` to `scripts/smoke-test-image.sh` (it is a release-gating CI test, not a dev helper).
  - Update `mise.toml` (`tasks."image:test"`), `AGENTS.md`, `scripts/smoke-test-image.sh` usage comment, and `docs/adr/0014-container-image-and-calendar-versions.md`.
- [x] Drop `dev/linux/`:
  - Delete `dev/linux/Dockerfile`, `dev/linux/Dockerfile.dockerignore`, and the `linux:build`/`linux:check`/`linux:shell` tasks + `linux_run` var in `mise.toml`; update `AGENTS.md` and amend `docs/adr/0010-platforms.md`.
- [x] Delete the empty `dev/` directory.
- [x] Sync the `ubuntu:24.04` digest in root `Dockerfile` (currently stale `562111b8` vs `168a88cc`).
- [x] Update `.github/dependabot.yml`:
  - Replace `directory: /dev/linux` with `directory: /` so Dependabot updates both `ubuntu:24.04` and `gcr.io/distroless/static-debian13:nonroot` in the shipped `Dockerfile`.
  - Keep `ubuntu` major/minor ignored so it stays aligned with CI's `ubuntu-24.04` runners.
  - Fix stale comments saying CI runs "six jobs" (it runs 9: 6 `part` + 2 `image` + 1 `check`).
- [x] Renumber `docs/adr/0014-dependency-updates-with-dependabot.md` to `docs/adr/0016-dependency-updates-with-dependabot.md`.
  - Update references in `AGENTS.md` and `.github/dependabot.yml`.
  - Amend `docs/adr/0014-container-image-and-calendar-versions.md` (line 38 still claims the repo has no Dependabot).
- [x] **Verify:**
  - `mise run image:build && mise run image:test` (if Docker is running — skipped locally: Docker daemon not running)
  - `mise run lint`
  - Validate `.github/dependabot.yml` (`uvx check-jsonschema --builtin-schema vendor.dependabot .github/dependabot.yml`)

---

## Phase 2: Speed up `mise.toml` and CI workflows

Stops non-E2E jobs and source builds from downloading Chromium, removes redundant `frontend:build` triggers, and stops running non-fault Rust suites twice.

- [x] Split Playwright browser installation out of `mise run setup`:
  - Move `bunx playwright install chromium` into a dedicated `e2e:setup` task (and run it in `check.yml`'s `e2e` job only).
  - Move the Linux `musl-gcc` check to `search:build` / `search:build:faults`, and `unzip`/`bsdtar` checks to `server:test` and `test:e2e`.
  - Update `.github/workflows/check.yml` (install `strace`/`musl-tools`/`unzip`/`libarchive-tools` only in parts that need them) and `.github/workflows/audit.yml` (remove unnecessary `apt-get` + Chromium download).
  - Update `AGENTS.md`, `docs/OPERATIONS.md`, and `README.md` (remove the caveat about `setup` downloading Chromium for source builds, and document `e2e:setup`).
- [x] Remove unnecessary `depends = ["frontend:build"]` from `tasks.typecheck` and `tasks."frontend:test"` in `mise.toml` (replaced with `wait_for` so parallel runs with `frontend:build` don't race on `.svelte-kit/`; kept `depends` on Go tasks that embed `frontend/build`).
- [x] Narrow the fault-feature pass in `mise.toml` (`tasks."search:test"`):
  - Change `cargo test --locked --features faults` to `cargo test --locked --features faults --test faults --test output` so the 5 non-fault integration suites and unit tests don't run twice on amd64 and arm64.
- [ ] **Verify:**
  - [x] `mise run lint`, `mise run typecheck`, `mise run search:test`, `mise run frontend:test` (plus `mise run setup`, `mise run search:build:faults`, `mise tasks validate`, and workflow YAML check)
  - [ ] Confirm `check.yml` and `audit.yml` pass on PR in CI.

---

## Phase 3: Rust search daemon & Go `internal/search/`

Simplifies the search IPC boundary, fixes two subtle edge cases (`stdout.Close()` race and unhandled `schema_mismatch`), and removes dead code and production test-fault leakage.

- [x] **Remove the `Size` RPC:**
  - Replace the IPC call in `internal/search/rebuild.go` with a direct `os.ReadDir` sum (`indexSize`) on `filepath.Join(m.config.DataDir, "index", ...)`.
  - Delete `Request::Size`, `Done::Sized`, `Control::Size`, `index::size`, and its test in `mailarkiv-search/src/{protocol,main,index}.rs` (and `tests/{maintenance,output,support/mod}.rs`).
  - Delete `sizeRequest`, `sizeAnswer`, `opstatus.OperationSize`, its `callLimit` case, and `"size"` from frontend `SEARCH_OPERATIONS` / `OPERATIONS` in `internal/search/{rebuild,client}.go`, `internal/opstatus/`, and `frontend/src/lib/{api.ts,status/detail.ts}`.
- [x] **Deduplicate `Search` and `MatchingIDs`:**
  - Extract shared `m.runSearch(ctx, q, offset, limit)` and `m.checkSearchEpoch(ctx, run.epoch)` helpers from `internal/search/search.go` and `internal/search/matching.go`, keeping the post-catalog-read epoch check introduced in `979b1ce`.
- [x] **Remove `MAILARKIV_SEARCH_FAULTS` plumbing from production Go builds:**
  - Gate `searchFaults` / `os.LookupEnv("MAILARKIV_SEARCH_FAULTS")` behind `//go:build faults` in `internal/search/supervisor_{faults,nofaults}.go` (matching `internal/fault/`). Build `bin/faults/mailarkiv` with `-tags faults` in `mise.toml` `test:e2e` and run it in `frontend/tests/e2e/support/server.ts` for search-fault E2E tests (keeping production `bin/mailarkiv` for normal and missing-search tests); updated `AGENTS.md`.
  - Migrate Go tests that only need canned hangs/failures/panics (`internal/search/limit_test.go`, `internal/search/matching_test.go`, `internal/search/supervisor_test.go`, `internal/web/search_test.go`, `internal/web/selectall_test.go`) from `bin/faults/mailarkiv-search` to fake search programs, and `internal/search/needs_rebuild_test.go` to real FS corruption (`meta.json`) and `chmod 0o500`. Kept `bin/faults/mailarkiv-search` only for true mid-commit fault points (`after-commit=fail`/`exit` in `internal/search/rebuild_test.go`).
- [x] **Fix the `stdout.Close()` race in `internal/search/supervisor.go`:**
  - Read the `hello` frame directly from `stdout`, pass `stdout` (`io.ReadCloser`) into `newClient`, wrap `bufio.NewReader(stdout)` and `defer stdout.Close()` in `c.read`, and wait on `<-p.client.done` in `supervise` instead of closing `stdout` from a separate goroutine on `<-p.exited`.
- [x] **Clean up Rust search internals (`mailarkiv-search/src/`):**
  - Remove the dead `if scoring` branch in `collector.rs` (added `debug_assert!(!self.inner.requires_scoring())`).
  - Reconcile `schema_mismatch`: handled `schema_mismatch` alongside `index_missing` in `internal/search/indexer.go` (replacing generations, closing/deleting old directories, and starting a new build; added `TestSchemaMismatchStartsANewBuild`).
  - Replace `Done::Indexed { committed: bool }` with `Done::Empty {}` (Go ignores `committed`).
  - Move `to_tantivy` / `add_address` from `index.rs` to `schema.rs` and introduce a `MailboxFields { words, address, domain }` struct (also used by `query.rs`).
  - Evaluated `directory.rs` (125 lines): **kept**. Go's `disk.go` checks only `statfs` free space, not permissions, quotas, or read-only filesystem remounts, and Tantivy's 2-thread `IndexWriter` turns mid-batch I/O errors into opaque `ErrorInThread(String)` without `RecordingDirectory`, which would break the documented `index_write_failed` `permission_denied` / `no_space` classification.
- [x] **Minor `internal/search/` cleanups:**
  - Group wire structs (`hello`, `wantHello`, `incoming`, `openRequest`, `indexRequest`, `document`, `address`, `searchRequest`, `searchAnswer`, `maintainRequest`, `maintainAnswer`, `closeRequest`) into `internal/search/protocol.go`.
  - Replace `regexp` log-level/target checks in `internal/search/client.go` with plain checks (`logLevelWord`, `logTargetWord`).
  - Replace `session.searchID` nested lock (`s.searching.Lock()` -> `s.mu.Lock()`) with `atomic.Int64`.
- [x] **Verify:**
  - `mise run lint`, `mise run typecheck`, `mise run search:test`, `mise run frontend:test`, `go test -race ./...` + `FuzzBoundaryScanner` (`server:test`), and Playwright E2E suite (`144 passed, 1 skipped` on macOS — Linux-only `_linux_test.go` and `/proc` E2E test still need CI on Linux).

---

## Phase 4: Go backend & test infrastructure

Removes cross-package test duplication, consolidates `cmd/mailarkiv/` test sprawl, deletes vestigial wiring, and closes two architecture-boundary leaks.

- [x] **Create `internal/testkit/testutil`** (keep blocked from production imports in `archtest`):
  - Move duplicated helpers there and remove package-local copies:
    - `LockedBuffer` (7 copies)
    - `SHA256Hex` / `contentHash` (7 copies)
    - `FakeClock` (3 copies)
    - `RepoRoot` / `SearchBinary` / `FaultsSearchBinary` (2–3 copies)
    - Tar/gzip fixture builders (`internal/bulkimport`, `cmd/mailarkiv`)
    - Small-buffer `SO_RCVBUF` HTTP dialer (`internal/web`, `cmd/mailarkiv`)
    - Parse-worker `TestMain` re-exec helper (`internal/processing`, `internal/search`, `internal/web`)
  - Expose a test-only fast-account helper (`SeedTestAccount` on `*identity.Identity`, blocked from production callers in `archtest`) so `internal/export` and `internal/web` tests stop importing `argon2` and writing raw SQL to `identity`'s `account` table.
- [x] **Consolidate `cmd/mailarkiv/` test harness & files (33 files -> 12):**
  - Unify 5 import helpers (`tryImport`, `postImport`, `importNamed`, `importFixture`, `importAll`) into `importMail` / `tryImport`.
  - Unify 5 server-launch helpers into `startServerWith(t, serverOpts{...})` (also replace inline `startWithoutSearch` in `search_test.go`).
  - Unify 4 CLI-runner helpers into `runCLI(t, cliOpts{...})`.
  - Group the 33 fragmented test files (including 7 small `_linux_test.go` files) by subsystem into 12 files: `process_test.go`, `serve_test.go`, `account_test.go`, `key_test.go`, `import_test.go`, `collect_test.go`, `search_test.go`, `export_test.go`, `crash_test.go`, `markers_test.go`, `syscall_linux_test.go`, and `search_process_other_test.go` (preserving all 63 `Test*` functions).
- [x] **Remove vestigial `collect.Labeler`:**
  - Move `Labels` and `SourceNames` onto `*collect.Collector` and delete `internal/collect/labels.go`'s `Labeler` / `NewLabeler`.
  - Remove the duplicate `Labels` wiring from `cmd/mailarkiv/serve.go`, `internal/web/web.go`, and `internal/export/export.go`.
- [x] **Fix boundary leaks and `archtest` drift:**
  - `internal/archive/operations.go`: return `archive.ErrNotFound` instead of `sql.ErrNoRows` (drop `database/sql` import from `internal/web/operations.go`), move HTTP JSON tags to `internal/web/`, and reuse `scanIDs` from `snapshot.go`.
  - `internal/testkit/archtest/archtest_test.go`: add the 4 missing tables from migrations `0005`–`0006` (`mime_recheck`, `processing_counter`, `problem_operation`, `problem_item`) to `tableOwners`, complete the `visited` package list, and replace the 186 lines of hand-mirrored import-rule tables with focused tests against `checkFile` + `allowedImports` (plus `TestTableOwnersCoversMigrations` and `TestCheckerCatchesSeedTestAccount`).
- [x] **Clean up `internal/web/` and minor Go redundancies:**
  - Unify the 5 `SetWriteDeadline` helpers into `s.setWriteDeadline(w, r, d)`.
  - Unify `{id}` path parsing (`messages.go`, `sources.go`, `operations.go`) and deduplicate regex `^[1-9][0-9]*$`.
  - Use `optionalTime` in `messages.go`, `search.go`, `status.go`; inline single-caller `problemSources` in `status.go`.
  - Deduplicate `UnknownMessagesError`/`ErrBusy` error mapping between `startOperation` and `deleteMessage` in `operations.go`.
  - Unexport internal web route symbols (`Static`, `Access`, `Undeclared`, `Public`, `SignedIn`, `Route`, `Routes`).
  - Standardize `errors.AsType` across `internal/web/` and `internal/collect/`.
  - `internal/processing/`: remove duplicate `htmlFlags`/`textFlags` structs (`worker.go` vs `read.go`).
  - `internal/export/export.go`: collapse `Reason` interface + `StopReason` + 1-value `NotStartedReason` into a single `Reason` value type.
  - `internal/archive/capture.go`: merge `syncFile` and `syncDir`; remove stale comment saying no operation deletes message rows.
  - `cmd/mailarkiv/`: add a shared `newFlagSet(name)` helper so `serve` and `key` handle flag errors like `account` and `import`.
- [x] **Verify:**
  - `mise run lint` and `mise run server:test` (`go test -race ./...` + `FuzzBoundaryScanner`) passed on macOS, and `GOOS=linux GOARCH=amd64 CGO_ENABLED=0` `go vet ./...` + `go test -c` on `./cmd/mailarkiv` and `./internal/search` succeeded (Linux `_linux_test.go` runtime execution still needs CI on Linux).

---

## Phase 5: Frontend (`frontend/`)

Consolidates HTTP transport, confirmation dialogs, drawers, list pages, CSS utilities, and Playwright E2E helpers.

- [x] **Consolidate API transport**
  - Extract shared HTTP handling from `getJSON`, `send`, `getView`, `signIn`, and `signOut` into `src/lib/api/http.ts`. Share timeout setup, response marker checks, disposal of unused bodies, and network error handling.
  - Preserve each call's timeout and status handling. A marked 401 means `invalid` on sign-in and `session_ended` on authenticated calls. An unmarked 401 means `unavailable`.
  - Test common transport failures once in `src/lib/api/http.test.ts`. Keep endpoint-specific assertions in `src/lib/api.test.ts`.
  - Keep `#lib/api.js` as the public entry point and leave response parsers and types in place. [Issue #58](https://github.com/maltehedderich/mailarkiv/issues/58) will split the API and its tests by domain, infer types from Valibot schemas, and remove unused exports in one PR.
- [x] **Consolidate the 5 confirmation dialogs:**
  - Extract shared `dialog.confirm` styles in `src/lib/styles/global.css` and/or a `ConfirmDialog.svelte` shell (handling `opener` focus restoration, Escape-while-busy prevention, `aria-disabled`, and `.problem` slot).
  - Migrate `DiscardSource.svelte`, `RemoveSource.svelte`, `RebuildConfirm.svelte`, `DeleteMessage.svelte`, and the inline bulk-delete dialog in `src/routes/(app)/problems/+page.svelte` (fixing its missing focus restoration and `disabled` vs `aria-disabled` drift).
- [x] **Extract shared CSS patterns and formatters:**
  - Move repeated CSS into `src/lib/styles/global.css`: `.button.swap` (6 components), `.view-header` / `.view-body` (7 files), and `.notice` (4 files).
  - Export one shared `formatCount` (`Intl.NumberFormat("en-US")`) from `src/lib/format/` and replace the 20 per-file/per-instance allocations.
- [x] **Deduplicate list pages and modal drawers:**
  - Extract shared list-page settlement, pager derivation, and `focusRow`/`closeSheet`/`closeHistory` logic from `src/routes/(app)/+page.svelte` and `src/routes/(app)/problems/+page.svelte` (plus shared load helper for their `+page.ts` files).
  - Extract shared modal-drawer lifecycle (`showModal`, `inert`, `aria-hidden`, `setModalOpen`, scrim click guard) from `AddSource.svelte`, `HistoryDrawer.svelte`, and `MessageSheet.svelte`.
  - Reuse `FailedLoad`'s retry/settle pattern in `routes/+error.svelte` and share the "focus `<h1>` after recovery" helper across list/sources/status pages.
- [x] **Consolidate Playwright E2E helpers (`frontend/tests/e2e/support/`):**
  - Create `support/app.ts` exporting shared credentials, `signIn`, `importFile`/`importMany`, `tabTo`, `expectNoSidewaysScroll`, `hold`, `blobPath`, and the 2 nav helpers from `support/views.ts`.
  - Delete `support/views.ts`, narrow `support/sources.ts` to IMAP/source helpers, and replace the duplicated local helpers across ~20 `.spec.ts` files.
- [x] **Minor frontend cleanups:**
  - Remove unused `retry` prop from `src/lib/components/HistoryDrawer.svelte`.
  - Remove broken `"#lib": "./src/lib/index.js"` export from `frontend/package.json`.
  - Inline tiny single-use wrappers: `PlainText.svelte`, `Standalone.svelte` (remove unused `title` branch), `ResultsHeader.svelte` (if thin), `download/original.ts`, `export/start.ts`, `import/step.ts`, and `format/entry.ts` + `format/file-name.ts` (drop redundant `NamePart` alias).
- [x] **Verify:**
  - `mise run lint`, `mise run typecheck`, `mise run frontend:test` (38 files, 1,114 tests), and Playwright E2E suite (`144 passed, 1 skipped` on macOS — Linux-only `/proc` E2E test still needs CI on Linux).

---

## Phase 6: Docs, brand assets, `specs/`, and repo hygiene

Removes unused assets, reconciles stale docs, and cleans up duplicated agent/tool files.

- [x] **Prune unused `docs/brand/` assets (~310 KB, 18 files):**
  - Deleted `docs/brand/ios/`, `docs/brand/android/`, `docs/brand/logo/png/`, and `docs/brand/favicon/favicon-{16,32,48}.png`.
  - Kept the 9 files checked by `frontend/src/lib/components/Logo.test.ts`, the 2 SVGs embedded in `docs/brand/README.md`, and the master SVGs in `docs/brand/logo/`, and updated `docs/brand/README.md`.
- [x] **Update stale docs and trim cross-doc duplication:**
  - `README.md` and `docs/OPERATIONS.md`: replaced "Slices 1 to 4" / "Slice 6" status text with current capabilities, narrowed `README.md`'s "Planned features" to unbuilt v1 items (moving permanent deletion and other shipped features into the status summary), and moved the Dovecot dev setup from `specs/002-imap-incremental-archive/quickstart.md` into `docs/DEVELOPMENT.md`.
  - `docs/ARCHITECTURE.md`: removed hardcoded patch versions (`Tantivy 0.27.0`, `go-imap`, `x/net`, Go 1.27.3) that drift from lockfiles/manifests, and tightened Reliability rule 9 (Deletion) to architectural contracts without endpoint-level notes.
  - `AGENTS.md`: trimmed prose duplicating `.github/workflows/*.yml`, `prek.toml`, and `.github/dependabot.yml` down to the check table and short pointers.
- [x] **Prune `specs/001`–`006` and clean up untracked tool state:**
  - Replaced the 3 ADR links into `specs/` (`docs/adr/0003-mail-libraries.md`, `0006-frontend-and-task-tooling.md`, `0012-export-file-format.md`) and updated `frontend/DESIGN.md`'s `specs/` link so maintained docs don't break without `specs/`.
  - Removed `specs/001`–`006`. [Issue #58](https://github.com/maltehedderich/mailarkiv/issues/58) links to all six HTTP contracts at `979b1ce` for the Valibot migration.
  - Kept both `.agents/skills/` and `.claude/skills/`.
  - Removed untracked `.claude/.cc-writes/`; left `.playwright-cli/` out of `.gitignore` as a personal local CLI tool directory (like `.impeccable/` and `.claude/.cc-writes/`, which belong in global gitignore).
- [x] **Verify:**
  - `mise run frontend:test` (38 files, 1,114 tests, including `Logo.test.ts`), `mise run lint`, and local markdown link + anchor verification across `README.md`, `AGENTS.md`, `frontend/DESIGN.md`, and `docs/` (132 links across 25 files, all valid).
