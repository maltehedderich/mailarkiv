# Implementation Plan: Receive journal mail over SMTP

**Branch**: `smtp-journal` | **Date**: 2026-12-23 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/009-smtp-journal-intake/spec.md`

## Summary

A mail server delivers copies of its mail straight to MailArkiv, which answers `250` only once a copy is safely stored. The server opens an SMTP port when it starts with `--smtp-listen`. It takes a delivery only from an allowed network to a source's secret address.

Three choices shape the work:

- **Our own receive-only SMTP server** on the standard library, instead of `go-smtp`. The newest `go-smtp` stores some cut messages as complete and never accepts others ([research 1](research.md#1-our-own-receive-only-smtp-server-instead-of-go-smtp)).
- **The capture code we have.** A delivery is a third kind beside import and collection. Message, history entries, counts, and last delivery times commit together ([research 6](research.md#6-storing-a-delivery)).
- **SMTP sources beside IMAP sources,** in their own tables and under `/api/sources/smtp`, because they share little besides a name. Only the list, `GET /api/sources`, holds both ([contract](contracts/http-api.md#the-source-list)).

## Technical Context

**Language/Version**: Go 1.27, TypeScript with Svelte 5. The Rust search program doesn't change.

**Primary Dependencies**: None new. `crypto/tls`, `crypto/rand`, and `net/netip` from the standard library.

**Storage**: SQLite catalog, version 7 to 8 with migration `0008`, and the content-addressed originals. See [data-model.md](data-model.md).

**Testing**: `go test -race` and a fuzz run, Vitest, Playwright, and a new Postfix test in containers.

**Target Platform**: Linux server on amd64 and arm64, with systemd or Docker. Development on macOS.

**Project Type**: Web service with a static web interface, in one repository.

**Performance Goals**: A backlog of 5,000 messages within 1 hour (SC-008). Deliveries work again within 1 minute after the process dies (SC-006).

**Constraints**: No confirmed message is ever lost. The stored bytes are the sent bytes. 150,000,000 bytes per message, 50 connections, and [the time limits](research.md#5-limits-on-connections-and-time).

**Scale/Scope**: Two new Go modules, one migration, five new API routes, new fields in the answers for sources, Status, and message history, one new page, two new drawers, and changes to the Sources, Status, and history screens.

Nothing is left to clarify. Exchange Online's behavior stays unknown until the trial, and only story 5 depends on it.

## Constitution Check

Checked before the research and again after the design.

| Principle | Result | How the plan meets it |
| --------- | ------ | --------------------- |
| I. User value and YAGNI | Pass | Limits are constants. No pausing, alerts, or certificate requests. Environment variables were left out because nothing needs them |
| II. Modules | Pass | `smtpserver` holds only the protocol. `intake` owns sources and refusals. `archive` alone writes history, counts, and trust. The API and Status call the same operations |
| III. Contracts and failures | Pass | Closed sets of refusal reasons and replies. Networks are parsed once into `netip.Prefix`. Every read and write has a deadline. Retried deliveries add nothing |
| IV. Security and privacy | Pass, with one entry below | No new dependency. The address stays out of logs, the manifest, and list answers. Every API route needs a session |
| V. Tests by risk | Pass | See [Risks and checks](#risks-and-checks). The archive and the database are real in tests, and only the clock and the sender are test doubles |
| VI. Small batches | Pass | Six slices, each verifiable. Without `--smtp-listen`, nothing listens |

## Risks and checks

| What could go wrong | Harm | Check | Layer |
| ------------------- | ---- | ----- | ----- |
| `250` for a message that isn't stored | Lost for good | Kill the server and fail storage at each step, then retry and compare hashes | Go, server process |
| A cut message is stored as complete | Damaged evidence | Cut the connection at each stage, with and without an orderly TLS close | Go, `smtpserver` |
| Bytes change on the way | Damaged evidence | Dots at line starts, bare `CR` and `LF`, 8-bit bytes, long lines, and a fuzz run that compares input and output | Go, `smtpserver` |
| One message hides a second (smuggling) | Forged mail | Every line ending around the final dot, checked against the one valid form | Go, `smtpserver` |
| Mail from a stranger, or to a wrong address, is stored | Forged mail | Each combination of network, address, and encryption, for IPv4 and IPv6 | Go, `intake` |
| A made-up report is unwrapped | Forged mail | The same report through a marked and an unmarked source, and after the mark changes | Go, `archive` and `processing` |
| A failure gets a permanent refusal | Lost for good | Reply for each failure, including commands sent ahead | Go, `smtpserver` and `intake` |
| The upgrade damages the history | Damaged evidence | Upgrade a version 7 catalog with every kind of entry, and compare | Go, `archive` |
| The address reaches a log or manifest | Leaked credential | Search the log and an export after a full run | Go, server process |
| Silence isn't noticed | Late loss | Test clock across 24 hours and a restart | Go, `intake` and `web` |
| Our server and a real sender disagree | No mail arrives | Postfix in a container: delivery, outage, backlog | `mise run postfix:test` |
| The setup can't be done from the screens | Feature unusable | Add a source, deliver, see the message, history, and Status | Playwright |

Wording and layout rely on the existing screen, contrast, and 360 px checks, extended to the new page and drawers.

`mise run postfix:test` needs Docker, so it stays outside `check`, like `image:test`. CI runs it in the image job with 200 messages. The run with 5,000 messages happens once before the merge.

## Slices

Slices 1 to 5 merge together, because intake isn't safe without stories 1 to 3 and isn't usable without the guide. Slice 6 follows the trial.

1. **A copy arrives (story 1).** ADR 0022. Migration, `smtpserver` with a temporary certificate, `StoreDelivered`, `--smtp-listen`, adding a source, its page, the list, and the entry in the history drawer and the manifest. **Verified by** a delivery with Go's own SMTP client, compared by hash, and one Playwright journey.
2. **Everyone else stays out (story 2).** Turning away unlisted networks, the identical refusal, journal report setting and trust, editing, replacing the address, removing. **Verified by** the network and address combinations and the crafted report.
3. **Nothing gets lost (story 3).** Limits and deadlines, the reply for each failure, stopping, certificate files and their renewal. **Verified by** the crash matrix, the full disk, and cut connections.
4. **Silence shows (story 4).** Quiet sources, refusals, turned-away connections, and the certificate problem on Status. **Verified by** the test clock, one refusal of each reason, and a message over the limit that is logged but not listed.
5. **An operator can run it.** The guide, including where a message over the limit shows, the unit and Compose instructions, the Postfix test, and the changed documents. **Verified by** following the guide on Linux with Postfix, for SC-001, SC-006, and SC-008.
6. **Microsoft 365 directly (story 5).** The trial first, then the guide's section.

## Screens

These follow [the design guide](../../frontend/DESIGN.md) and reuse its components.

- **Sources** lists both kinds, from one request. Its buttons become **Add a mailbox** (primary) and **Add a mail server**. With intake off, a notice says how to turn it on, and the second button is gone. Mail servers don't need the key file, so they can be added without it.
- **Add a mail server** is a drawer with one step: name, networks (one per line), and the journal report box with its warning. Saving opens the source's page.
- **The source's page** (`/sources/smtp/3`) shows the address with a copy button, the last delivery, the message count, and the networks, with **Edit**, **Replace address**, and **Remove**. The last two ask first.
- **Status** gets the quiet sources and refusals under Problems, each reason with its next step, and an **SMTP intake** section with the turned-away connections.

## Project Structure

### Documentation (this feature)

```text
specs/009-smtp-journal-intake/
├── spec.md
├── plan.md
├── research.md
├── data-model.md
├── quickstart.md
├── contracts/
│   ├── http-api.md      # API, status, and manifest
│   └── smtp.md          # Replies, serve settings, log lines
├── checklists/
└── tasks.md             # Later, from /speckit-tasks
```

### Source Code (repository root)

```text
internal/
├── smtpserver/                      # New: the protocol, without knowledge of the archive
├── intake/                          # New: sources, who may deliver, refusals, quiet, certificate
├── archive/                         # StoreDelivered, delivery entries and counts, trust, deletion
├── sqlitedb/migrations/0008_smtp_intake.sql
├── web/                             # Routes, history entries, status, problem count
├── export/                          # The manifest's new history kind
├── cli/serve.go                     # Flags, startup causes, stopping. Crash tests beside it
└── testkit/archtest/                # Rules for the new modules and tables

frontend/
├── src/lib/api/                     # smtp-sources.ts (new), sources.ts, messages.ts, status.ts
├── src/lib/sources/, status/, format/row.ts
├── src/lib/components/              # AddMailServer, EditMailServer (new), HistoryDrawer, EntryName,
│                                    # MessageHeader, DeleteMessage, RemoveSource
├── src/routes/(app)/sources/        # The list, and smtp/[id]/ (new)
├── src/routes/(app)/status/
└── tests/e2e/                       # smtp-sources.spec.ts (new), support/smtp.ts (new)

scripts/postfix-test.sh              # New, with a mise task and a step in check.yml's image job
docs/adr/0022-own-smtp-receiver.md   # New
docs/adr/0003, 0019, 0020            # The server choice, the trust rule, the envelope
docs/ARCHITECTURE.md, PRODUCT.md, OPERATIONS.md, README.md
```

**Structure Decision**: Two modules instead of one, so the parser of untrusted input has no access to the archive or the catalog and can be tested and fuzzed alone. `intake` implements what `smtpserver` asks: may this network connect, may this recipient receive, and store this message. `web` and `export` read sources through `intake`, as they read mailboxes through `collect`.

## Complexity Tracking

| Exception | Why Needed | Simpler Alternative Rejected Because |
| --------- | ---------- | ------------------------------------ |
| Our own SMTP server, although principle IV names protocol handling as a reason for a dependency, and ADR 0003 and ADR 0020 chose `go-smtp` | FR-013 and FR-014: no message may be lost or changed | `go-smtp` v0.26.0 stores a cut `BDAT` message as complete and never finishes a message ending in `\r\r\n`. Its backend can't prevent either, and a patched fork wouldn't reach the enterprise build ([research 1](research.md#1-our-own-receive-only-smtp-server-instead-of-go-smtp)) |
