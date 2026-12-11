# Implementation Plan: Export Selected Mail

**Branch**: `004-export-selected-mail` | **Date**: 2026-12-06 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/004-export-selected-mail/spec.md`

## Summary

An administrator selects messages in the list or in search results, presses Export, and the browser saves one ZIP file: each original as `messages/<hash>.eml`, then `SHA256SUMS`, then `manifest.json` with each message's hash and history. The worst failures are a file that passes for complete when it is cut short or lacks messages, an `.eml` whose bytes differ from the archived original, and an export that another site, another session, or a direct request can start or fetch.

One new Go package, `export`, holds exports in memory and writes the file. A POST checks the selection, stats every original, and reads a snapshot of hashes, sizes, and history in one read transaction, so the manifest describes the archive as it was at the start. The page then clicks a hidden `<a download>`, and the browser saves the file itself as MailArkiv writes it; the server stores nothing. Each original is hashed before its entry is written, as a single download already is, and one that fails is left out and named in the manifest. Entries are stored, not compressed, with CRC-32 and sizes in their local headers, so no data descriptor is needed and Go's ZIP64 records cover files past 4 GiB. The answer has no length. Any failure after the headers ends the connection without the final chunk, which Chromium marks as a failed download. `manifest.json` comes last, so a file cut before its end has no complete manifest, and one cut after it lacks the ZIP's end records and won't open. The page follows the export by polling and keeps it across screens and reloads in `sessionStorage`. No table, migration, dependency, or change to the search process is needed.

## Technical Context

**Language/Version**: Go 1.27.3 in `go.mod`, built with the 1.27.4 toolchain on the development host. TypeScript 6.0.3 and Svelte 5.57.3. The Rust search process doesn't change.

**Primary Dependencies**: None new. Go's `archive/zip`, `hash/crc32`, `encoding/json`, `crypto/rand`, and `runtime/debug`. The tests run `unzip`, `bsdtar` from `libarchive-tools`, `sha256sum`, and `shasum`.

**Storage**: No migration and no table. Exports are records in the server's memory, and their snapshot is read from `message` and `source_observation` through `archive`, and from `imap_folder` and `imap_source` through `collect.Labeler`. The server writes nothing to disk for an export. [data-model.md](data-model.md) has the details.

**Testing**: `go test -race` against real SQLite, real originals, the real search process, and real sessions. `testing/synctest` and the injected clock for both 60-second windows. The `faults` Go build with four new points: `export-before-entry`, `export-mid-entry`, `export-mid-manifest`, and `export-read`. Every complete export a Go test makes is extracted with `unzip` and `bsdtar` and checked with `sha256sum -c` and `shasum -a 256 -c`. Vitest for the selection's rules and the export's states and polling. Playwright in Chromium with real downloads, a proxy that cuts the file transfer, and axe.

**Target Platform**: Linux on amd64 and arm64, with macOS for development, as [ADR 0010](../../docs/adr/0010-platforms.md) decides. Current browsers, tested in Chromium. Export files must open in Windows 11's and macOS's built-in tools, checked by hand.

**Project Type**: Web service with an embedded single-page interface.

**Performance Goals**: SC-007: at 10,000 messages and 1 GB, saving starts within 5 s of Export, the file is sent within 2 minutes, and server memory rises by under 100 MB. SC-011: Select all on a search with 10,000 results in under 3 s.

**Constraints**: Originals and history are only read. Nothing is written to the server's disk. 1 to 10,000 messages per export. The file request must come within 60 s of the start, from the starting session, once. A transfer with no progress for 60 s stops. Logs and the status screen get internal IDs, counts, and closed words only.

**Scale/Scope**: One new Go package, five routes, two frontend modules (`selection`, `export`), a selection bar, a row control, an export toast, two ADRs, and an operator guide section.

## Constitution Check

*Gate result: passes before research and again after design. The exceptions are in [Complexity Tracking](#complexity-tracking). Version 1.0.0.*

| Principle | How this plan complies |
| --------- | ---------------------- |
| I. User value, YAGNI | Scope matches the spec's. No option or setting: every bound is a constant from the spec or [the data model](data-model.md#bounds). No table, because an export lasts only while it runs. The limit is a parameter of `search.MatchingIDs` and `archive.ListSizes` only because neither may import `export`. The browser's download is a second way to download, so ADR 0011, written in step 1, records it with a plan to converge; see Complexity Tracking |
| II. Modular architecture | `export` is a module above `archive`, `collect`, and `identity`, because the manifest needs history from `archive` and labels from `collect`, and `collect` already imports `archive`. It owns no table. `web` holds only routes, headers, deadlines, and the abort. `archtest` gains its imports |
| III. Explicit contracts and failures | Export states, stop reasons, left-out reasons, and the manifest's `status` are closed sets. The POST body is parsed once, in full, before anything is read. Every failure after the headers ends the connection so the browser can't take it for a whole file. Failed originals record failure events and reach the log. The snapshot refuses a string that isn't valid UTF-8 instead of letting JSON replace it. The export file is a versioned contract with a rule for change |
| IV. Security and privacy | Every route is `SignedIn` and denies by default. The POST passes `CrossOriginProtection`. The file goes only to the starting session, once, within 60 s, from the same origin. IDs are 128 random bits. Frames are refused by the global policy. File names come from hashes, so no recorded name becomes a path. The log and status screen hold no names or content. No new dependency |
| V. Test according to risk | Failures are ranked below, each with a check at the lowest layer that catches it. Real catalog, originals, search process, and sessions. Doubles only for time and for the network between browser and server |
| VI. Small batches | The [delivery order](#delivery-order) starts with a walking skeleton from a row's control to a checked ZIP file. Exports are reachable while the slice is built; the exception is in Complexity Tracking |
| Governance | The spec defines scope. This plan names each check and its layer. ADR 0011 covers the second download path, and ADR 0012 the export file, a lasting contract. `AGENTS.md` gains `unzip` and `bsdtar` in step 1 |

## Credible failures

Ranked by harm first, then likelihood. Expected values come from the spec and [the export file contract](contracts/export-file.md).

| # | Failure | Likelihood | Harm | Check | Layer |
| --- | ------- | ---------- | ---- | ----- | ----- |
| 1 | A cut or short file passes for complete: the browser marks it saved, or it holds a complete `manifest.json` | Medium | Critical | The [cut matrix](#cut-matrix). `TestCutFileHasNoManifest` reads every partial file the matrix makes with a streaming reader and with `unzip -t`. `export-cut.spec.ts` checks Chromium's download state for each cause | Integration, process, end to end |
| 2 | An `.eml` differs from the archived bytes: line endings, encoding, truncation, or the wrong file under a hash | Low | Critical | `TestExportRoundTrip` exports SC-001's set, imported and collected from the test IMAP server, including the 150,000,000-byte file. Each file extracted by `unzip` and `bsdtar` matches its input's SHA-256, its name, its `SHA256SUMS` line, and its manifest entry. Re-importing gives Already archived. `export.spec.ts` does the same for a browser download | Integration, end to end |
| 3 | A request without a valid session, from another site, from another session, repeated, or late gets any byte of mail or manifest; or a malformed, repeated, or unknown ID starts an export | Medium | Critical | `TestEveryRouteDeniesWithoutSession` reads the route table. `TestFileClaim` covers no session, expired, signed out, another session, a second fetch, after 60 s, and each `Sec-Fetch-Site` value. `TestExportRequestRefused` sends every malformed body and 10,001 IDs and expects no record and no log line. `access.spec.ts` submits from another origin, navigates to a file address from it, and frames one | Integration, end to end |
| 4 | A missing or damaged original goes into the file, or the file claims Complete without it | Medium | Critical | `TestCheckBeforeDownload` removes one original and resizes another before the POST. `TestLeftOutDuringExport` damages one between the POST and its turn. `TestReadFailsMidEntry` uses `export-read=EIO` and expects Stopped with `read_failed` and a Stored original damaged event | Integration, process |
| 5 | The manifest's history is wrong: entries missing or out of order, entries recorded after the start, a renamed source's new name, or values cleaned the way screens clean them | Medium | High | `TestManifestHistory` builds SC-002's set: repeated imports, an import without a file name, two sources and two folders, a removed source, and an unknown received time, and compares every entry with the history drawer's answer. `TestManifestSnapshot` captures the same bytes and renames a source after the POST. `TestManifestExactValues` round-trips control and bidirectional characters, HTML, and `../` | Integration |
| 6 | An export keeps sending after its session ends or after shutdown starts | Medium | High | `TestExportStopsWhenSessionEnds` signs out, sets a new password, and lets the session expire on the injected clock, each while a 150,000,000-byte entry is being written. `TestShutdownStopsExport` sends SIGTERM while a reader has stopped reading and expects the handler gone within the 5 s grace | Integration, process |
| 7 | A file over 4 GiB doesn't open in common or built-in tools | Medium | High | `TestZip64Layout` writes 4.5 GB of generated entries through the export's writer into a sink that keeps the first and last megabyte, and reads the ZIP64 records and the last entries' offsets. Quickstart scenario 10 on Linux, Windows 11, and macOS | Unit, manual |
| 8 | Server memory grows with the number or size of messages | Medium | High | `TestExportStreams` exports one 150,000,000-byte original and 2,000 small ones and expects the peak heap in use during the run to stay under 8 MB above a reading taken after `Start`. It measures memory in use, not bytes allocated: hashing each original allocates a 32 KB copy buffer, so 2,000 originals allocate about 64 MB in total while the heap in use stays flat. Quickstart scenario 9 measures memory at 10,000 messages and 1 GB | Integration, manual |
| 9 | Mail content, names, or search words reach the log or the status screen | Medium | High | `TestNoMarkersInLogOrStatus` gains exports ending in each state and a Select all on a search, with markers in subjects, addresses, bodies, file names, source, server, user, and folder names, account addresses, and search words | Process |
| 10 | The browser doesn't start a download that follows a check, or the page waits for it forever | Medium | Medium | `export.spec.ts` presses Export and expects Chromium's download within the test. `TestNotStartedAfter60s` with `synctest`. Firefox and Safari aren't tested | End to end, integration |
| 11 | The selection is wrong: lost on paging, back, or reload, kept when the search changes, past 10,000, missing unopened pages, or joined by mail archived later | High | Medium | `selection.test.ts` for every rule in [the data model](data-model.md#selection). `TestSelectAll` for 312 results, `not_included`, `full_list`, a limit of 3, and a message archived after the answer. `selection.spec.ts` across pages, back, and reload. Quickstart scenario 9 at 10,000 and 10,001 | Unit, integration, end to end, manual |
| 12 | The page shows Sent without hearing it, loses an export on another screen or after a reload, or misreports a restart | Medium | Medium | `export/poll.test.ts` for backoff, 404 as a restart, and no final state without an answer. `export-state.spec.ts` moves to Status and reloads while sending, and restarts the server | Unit, end to end |
| 13 | A broken transfer counts as a failure, or a failed original isn't recorded | Medium | Medium | `TestExportFailureEvents` for each cause | Integration |
| 14 | Two exports at once interfere | Low | Medium | `TestTwoExportsAtOnce`, from two sessions and from one | Integration |
| 15 | The log misses an export or a field | Medium | Low | `TestExportLogLines` expects exactly two lines per export with every field in [the data model](data-model.md#log), for each outcome | Integration |
| 16 | Selection or an export state fails keyboard, screen reader, or 360 px use | Medium | Medium | Playwright keyboard, width, and axe checks on the list, results, selection bar, and each export state, in both themes. Announcements checked through the live region's text. A manual screen reader pass | End to end, manual |
| 17 | The 10,000-message targets are missed | Medium | Medium | Quickstart scenario 9 | Manual |

### Cut matrix

The server can't tell a dropped connection from a cancelled download: both fail a write. The layout gives exact offsets for each point.

- **Connection drops:** integration tests use the real handler with a client that closes after a given number of bytes. Both ends shrink their socket buffers to 8 KiB, or the kernel absorbs the end of a small file and the server sees no failed write.
- **Server stops:** process tests run the `faults` server binary.
- **Session ends:** tests in package `export` use a `Conn` that pauses at a byte offset while the session ends. Over a real socket, a few KB of `SHA256SUMS` fit in the kernel's buffers, so a sign-out while it is written can't be timed. Every row expects Stopped with the reason shown, the end of the body without its last chunk, a partial file that `unzip -t` refuses, and no failure event.

| Cut point | Connection drops | Server stops | Session ends |
| --------- | ---------------- | ------------ | ------------ |
| Inside an `.eml` entry | Client closes at the entry's middle: `transfer_broke` | `export-mid-entry=hang`, then SIGTERM: `server_stopped`. `export-mid-entry=kill`: no end line | Sign-out while the entry is written: the file ends after that entry, `session_ended` |
| Between entries | Client closes at an entry's last byte | `export-before-entry=hang`, then SIGTERM | Sign-out between two entries |
| Inside `manifest.json` | Client closes at the manifest's middle | `export-mid-manifest=hang`, then SIGTERM | Sign-out while `SHA256SUMS` is written: the file ends before the manifest |
| Inside the central directory | Client closes there. The partial file holds a complete manifest. `unzip -t` and Go's reader refuse it; `bsdtar` reads every entry from the start and accepts it, the known gap | Not tested: no point there | Not reachable: the session is checked before entries only |

The session is checked before each entry, so this cause always cuts at an entry's edge ([research](research.md#stopping)). `export-cut.spec.ts` runs one row per cause in Chromium, plus a cancel from the download list, and checks the download's failure and the toast.

## Required checks

The commands in `AGENTS.md` stay. Step 1 changes them, with `AGENTS.md` in the same change:

| Command | Runs for this slice | Layer |
| ------- | ------------------- | ----- |
| `mise run lint` | Unchanged | Static |
| `mise run typecheck` | Unchanged | Static |
| `mise run audit` | Unchanged; no dependency is added | Static, needs network |
| `mise run search:test` | Unchanged; the search process doesn't change | Unit, integration |
| `mise run server:test` | `export` with the real catalog, originals, and sessions, the new `archive`, `identity`, and `search` reads, the routes, the cut matrix and shutdown with the `faults` build, markers, and `archtest`. Needs `unzip`, `bsdtar`, and, on Linux, `strace` | Unit, integration, process |
| `mise run frontend:test` | `selection` and `export` modules | Unit |
| `mise run test:e2e` | `export`, `export-cut`, `export-state`, and `selection` specs, and new cases in `access` and `screens`. Needs `unzip` | End to end |
| `mise run test` | The four test tasks | |
| `mise run check` | `lint`, `typecheck`, `test`, `audit`. CI gates on this | |

On Linux, `mise run setup` checks for `unzip` and `bsdtar` and says to run `sudo apt-get install unzip libarchive-tools`. Every CI part runs `mise run setup`, so `.github/workflows/check.yml` installs `unzip` and `libarchive-tools` in the one install step all parts share, beside `strace` and `musl-tools`. `dev/linux/Dockerfile` installs them too, for `mise run linux:check`. macOS has both.

This planning change adds only documents under `specs/004-export-selected-mail/`. Per `AGENTS.md`, its check is a review against the constitution and of local links.

## Project Structure

### Documentation (this feature)

```text
specs/004-export-selected-mail/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── http-api.md
│   └── export-file.md
├── checklists/requirements.md
└── tasks.md             # Created by /speckit-tasks
```

### Source Code (repository root)

```text
cmd/mailarkiv/           # serve builds export and registers its Stop on shutdown
                         # Process tests: cut matrix, shutdown, markers
internal/
├── export/              # New. Records and states, the POST's checks, the run, the ZIP writer,
│                        # SHA256SUMS, the manifest, the 60 s timer, the log lines
├── archive/             # Snapshot, CheckStored, ListSizes, Sizes. CRC-32 in OpenVerified
├── identity/            # Session.Key, SessionActive
├── search/              # MatchingIDs
├── web/                 # exports.go: the five routes, the file answer's headers and deadlines
├── exporttest/          # New, test support. Extracts export files with unzip and bsdtar and checks them
└── archtest/            # export's and exporttest's imports
frontend/src/
├── lib/
│   ├── selection/       # The selection's store in sessionStorage, its scope and limit
│   ├── export/          # Start, the download click, polling, states, words
│   ├── components/      # SelectionBar.svelte, the row control in MessageRow and MessageTable,
│   │                    # the export toast in Toasts
│   └── toasts/          # The export toast kind
└── routes/(app)/+page.svelte   # Selection on the list and on results
frontend/tests/e2e/      # export, export-cut, export-state, selection specs; support/exportgate.ts
docs/OPERATIONS.md, docs/adr/0011-*.md, docs/adr/0012-*.md, README.md, frontend/DESIGN.md
```

**Structure Decision**: The same Go module and frontend package. Allowed imports change as follows, and `archtest` enforces them:

- `export` uses `archive`, `collect`, `identity`, and `fault`. No package but `web` and `cmd/mailarkiv` imports it.
- `web` and `cmd/mailarkiv` add `export`.
- `exporttest` imports no module. Only test files import it.
- `archive`, `collect`, `identity`, and `search` are unchanged.

`tableOwners` doesn't change.

## Delivery order

Each step ends in behavior that tests can check and merges to `main` with `mise run check` passing. Exports are reachable from step 1.

| Step | Delivers | Verified by |
| ---- | -------- | ----------- |
| 1. Walking skeleton | `unzip` and `bsdtar` in `mise run setup`, CI, and `AGENTS.md`. ADR 0011 and ADR 0012, and the ARCHITECTURE lines. `identity.Session.Key` and `SessionActive`. `archive.Snapshot` without labels, `CheckStored` without failure events, and CRC-32 in `OpenVerified`. `export` with Waiting, Sending, and Sent only, the claim rules, stored entries through `CreateRaw`, `SHA256SUMS`, and a manifest with every top-level field and entries without history. The three export routes, with every rule for the POST's body, because the body is the trust boundary and is parsed once. `exporttest`, the ZIP checks every Go test uses. A row control on the current page, a bar with the count, size, and Export, the download click, and a toast that polls until Sent | User Story 1 scenarios 2 to 4. `TestExportRoundTrip` on the plain samples. `TestFileClaim`. `TestExportRequestRefused`. `export.spec.ts`. Risks 2, 3, 10 |
| 2. Manifest | History with labels in the snapshot, oldest first, the UTF-8 check, `mailarkiv_version`, `status`, and SC-001's and SC-002's sets, imported and collected | User Story 1 scenarios 5 to 8 and 12. SC-001 to SC-003. Risks 2, 5 |
| 3. Selection | Selection across pages in `sessionStorage` with its scope and clear rules, the page control, the 10,000 limit and its message, Clear, sign-out. `GET /api/messages/ids`, `POST /api/search/ids`, `search.MatchingIDs`, `archive.ListSizes` and `Sizes`. The selection pattern in `frontend/DESIGN.md` | User Story 1 scenarios 1, 9 to 11. User Story 4. Risk 11 |
| 4. Incomplete and stopped | The 409 for failed originals with rows, the offer, and its removal. Failure events from the check. Leaving out during the run, and Incomplete. `read_failed`. Every stop reason, and `Stop` on shutdown, which ends Waiting exports as well as Sending ones and logs each end line itself, because a run blocked in a write may never return to log one. Not started at 60 s. The page's states, restart, can't reach, and its place across screens and reloads. The log lines. The four fault points | User Story 2. SC-005, SC-006. The cut matrix. Risks 1, 4, 6, 12 to 15 |
| 5. Access | Direct requests for every route and case, from no session, an expired or signed-out one, another administrator, and another site. `Sec-Fetch-Site` and frames | User Story 3. SC-004. Risk 3 |
| 6. Scale | `TestZip64Layout`, `TestExportStreams`, and quickstart scenarios 9 and 10, with the numbers in the pull request | SC-007, SC-008, SC-011. Risks 7, 8, 17 |
| 7. Completion | Keyboard, 360 px, axe, announcements, the marker test across states, the operator guide's export section, the README | SC-009, SC-010. FR-027, FR-028. Risks 9, 16 |

## Changes to other documents

| Document | Change | When |
| -------- | ------ | ---- |
| `docs/adr/0011-exports-use-the-browser-download.md` (new) | Exports go to the browser's own download through a check and a single-use address; single originals and attachments stay in the page. The rule between them, and the plan to converge | Step 1 |
| `docs/adr/0012-export-file-format.md` (new) | Stored entries named by hash with sizes in their headers, `SHA256SUMS`, `manifest.json` last, JSON, format version 1, and the rule for changing it | Step 1 |
| `docs/ARCHITECTURE.md` | Rule 11 names stored entries, names from hashes, and the manifest last, and links ADRs 0011 and 0012. The document has no general list of ADRs | Step 1 |
| `AGENTS.md` | `server:test` needs `unzip` and `bsdtar`, and `test:e2e` needs `unzip`. `setup` checks for both on Linux. Every CI part installs `unzip` and `libarchive-tools` | Step 1 |
| `mise.toml`, `.github/workflows/check.yml`, `dev/linux/Dockerfile` | The `setup` check, and the two packages in CI's install step and in the Linux container | Step 1 |
| `frontend/DESIGN.md` | Selection: the row control, the page control, and the selection bar. The export toast's states. Each added before the screen that first needs it | Steps 1, 3, 4 |
| `docs/OPERATIONS.md` | Exports (FR-028): the file's name, layout, and order, every manifest field, format version 1, checking with `SHA256SUMS` on Linux, macOS, and Windows, recognizing an incomplete export, the 10,000 limit, what an export guarantees and doesn't, protecting an export, untrusted values, and importing an exported message again | Step 7 |
| `README.md` | Status: Slice 4 of 7 works, with export | Step 7 |

## Remaining risks

- The end-to-end suite runs Chromium only. Whether Firefox and Safari start a download that follows a check, and whether they mark a chunked transfer without its last chunk as failed, isn't known. Not started after 60 s and the manifest's place are the backstops.
- Only Linux has opened a file over 4 GiB. `unzip` and `bsdtar` extracted the 4.5 GB file of quickstart scenario 10, and every sum matched. Whether Windows 11's Extract All and macOS's Archive Utility read its ZIP64 records isn't known.
- A cut inside the ZIP's central directory, about 130 bytes per message, leaves a complete `manifest.json` in a file that `unzip` and Go's reader refuse. `bsdtar`, and any reader that extracts entry by entry, pulls out every entry and the manifest. The operator guide says a file that doesn't open is incomplete.
- Go writes the final chunk after the handler returns. A connection that breaks in that moment shows Sent while the browser marks the download failed.
- A reverse proxy that buffers the answer makes progress run ahead of what the browser saved, and one that ends a cut answer cleanly would let the browser mark a cut file as saved. The manifest's place still shows it.
- Progress and Sent count what MailArkiv handed to the network, and the server's send buffer runs ahead of the browser even without a proxy. Linux grows it up to `tcp_wmem`'s limit, 32 MiB on the quickstart host. In quickstart scenario 6, a 4.4 MB export showed Sent 4 seconds after Export while the browser, at 75 KB/s, was still receiving it. Cancelling the download then left the toast at Sent and the download marked failed. The operator guide says so.
- A server that crashes, instead of stopping, logs no `export ended` line for its running exports. After the restart, the page shows Stopped.
- A poll that gets 404 after 1,000 newer exports have finished shows MailArkiv restarted, though it didn't.
- A list of more than about 5,000 left-out IDs makes an `export ended` line longer than journald's 48 KB, which splits it. Each ID also has its own failure event line.
- Entry times are in UTC in the MS-DOS field, which Windows shows as local time.
- The screen reader pass reads Chromium's accessibility tree, as in Slice 3. No real screen reader has read the new controls. The toasts sit in a polite live region, and Sending's count changes about once a second, so a screen reader may read every count.
- A session that ends some other way than this tab's Sign out, through expiry, a password change, or Sign out in another tab, leaves this tab's selection and export toasts for its next sign-in. Another administrator signing in on that tab sees them. In quickstart scenario 6, after Sign out in a second tab, signing in again and repeating the search showed the 200 messages still selected. The selection holds only message IDs and sizes.
- Under Playwright, Chromium's network throttling and request blocking through the DevTools protocol didn't reach the download. Quickstart scenarios 5 to 7 ran through a rate-limited TCP proxy and a blocked click on the page's hidden download link instead. Whether the developer tools' own throttling reaches it wasn't checked.
- As in earlier slices, no check cuts power.

## Complexity Tracking

| Rule | Present need | Alternative rejected |
| ---- | ------------ | -------------------- |
| I: a second way to do something needs an ADR and a plan to converge | An export can be gigabytes, so it can't wait in the page as Slice 1's downloads do. ADR 0011 records the rule between the two paths. Converging, by moving single downloads onto the export's check and browser download, is a separate structural change after this slice, because it changes Slice 1 and 3 screens and tests | Exports through the in-page buffer, which holds the whole file in memory. Converging in this slice, which widens it into earlier slices' behavior |
| VI: isolate unreleased behavior | The owner confirmed on 2026-11-13 that MailArkiv is a greenfield application with no users. Selection and Export are reachable while the slice is built | A flag and hidden controls add a code path to test without protecting any current users. Keep the required checks and deliver in small steps |

The VI exception is the fourth in a row; Slices 1 to 3 recorded it too. The constitution says a recurring exception should become an amendment. Because the constitution is shared, an amendment is the owner's decision, so this plan records the exception once more.
