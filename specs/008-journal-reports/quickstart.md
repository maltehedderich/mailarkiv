# Quickstart: Validate journal reports

Use this guide to check the finished feature. The automated checks cover most of it. The manual scenarios cover an upgrade from the last release, a large archive, and the real WorkMail report.

[The envelope contract](contracts/journal-envelope.md), [the API changes](contracts/http-api.md), and [the data model](data-model.md) hold the details. Test names match [the plan](plan.md#credible-failures).

## Prerequisites

- The setup in [the development guide](../../docs/DEVELOPMENT.md#prerequisites).
- `curl`, `jq`, and `sqlite3` for the manual scenarios.
- Scenario 3 needs the [local Dovecot source](../../docs/DEVELOPMENT.md#local-imap-source-dovecot), which needs Docker.

## Automated checks

```sh
mise run check
```

Expected: exit 0. `server:test` covers the envelope, trust, both queues, the migration, search, and markers. `frontend:test` covers the API schemas and words. `test:e2e` covers the pages.

## Setup for the manual scenarios

The synthetic reports are in `internal/mailparse/testdata/journal/`:

| File | Holds |
| ---- | ----- |
| `exchange.eml`, `workmail.eml` | One report with each marker, both around `journaled.eml`. The `Bcc`, expanded, and forwarded addresses appear only in the envelope |
| `journaled.eml` | The journaled message on its own, with an attachment. Its Message-ID starts with `<journaled@`, which scenario 6 replaces |
| `no-message.eml`, `two-messages.eml`, `unreadable-envelope.eml` | Reports that must show as received |
| `unknown-line.eml` | A report with an extra envelope line |

```sh
mise run build
mkdir -p .data
bin/mailarkiv account create --data-dir .data/journal admin@example.test
bin/mailarkiv serve --data-dir .data/journal
```

Sign in at <http://localhost:8080>.

## 1. Read and find a report

1. Import `exchange.eml`, `workmail.eml`, and `journaled.eml` in the browser.
2. Expect three rows with the same sender, subject, date, and attachment mark.
3. Open each one. Expect the same body and attachments. The two reports also say that the message came in a journal report, and show Envelope sender and Envelope recipients with the types and redirections from the file.
4. Search From for the reports' own sender address. Expect no results.
5. In To, search for the address on the `Bcc` line, one after `Expanded:`, and one after `Forwarded:`. Expect both reports each time, and not `journaled.eml`.
6. Download `exchange.eml` from its page and compare it with the file:

```sh
shasum -a 256 <downloaded file> internal/mailparse/testdata/journal/exchange.eml
```

Expected: the same hash twice (SC-002).

## 2. Broken reports

Import `no-message.eml`, `two-messages.eml`, `unreadable-envelope.eml`, and `unknown-line.eml`.

Expected: all four are on Processing problems. The first three show as received with Malformed journal report. The fourth shows its journaled message with Unknown line in the journal envelope.

## 3. A journal mailbox

1. Save `exchange.eml` into the Dovecot mailbox with `doveadm save`, as the development guide does for its messages.
2. On a fresh data directory, start the server with a key and the test CA. Add the mailbox as a source and leave Journal mailbox unchecked.
3. Expect the report as received, with State Processed.
4. Edit the source, check Journal mailbox, and save. Expect the journaled message in the list and in search within a few seconds, with no new sync.
5. Uncheck it and save. Expect the report as received again, and no result in To for the `Bcc` address.
6. Download the collected report and import that file in the browser. Expect the same row to show the journaled message, though the source isn't marked. `exchange.eml` itself won't do: IMAP sends CRLF line endings, so its bytes are another message.

## 4. Upgrade from the last release

Build release 2026.12.2, whose catalog is at version 5:

```sh
git worktree add ../mailarkiv-2026.12.2 2026.12.2
```

Run `mise trust`, `mise run setup`, and `mise run build` in that folder. With its binaries, create an account in a new data directory, import the archive file from [scenario 6](#6-scale), and wait until Status shows nothing left to process. Stop the server and copy the data directory, so the scenario can run again.

1. Start the new binary on the data directory. Expect Status to show Waiting to be read again with a falling count, while browsing, search, and imports work.
2. Stop the server partway, with Ctrl-C the first time and `kill -9` the second. Start it again. Expect the count to go on from about where it was.
3. When it reaches 0, expect every report to show its journaled message, and the number of messages to be unchanged.

Remove the worktree with `git worktree remove ../mailarkiv-2026.12.2`.

## 5. A report that can't be read

1. Mark a source that collected one report, as in scenario 3, but stop the server first and move the report's file out of `blobs/`. Start the server and then mark the source.
2. Expect the earlier result to stay, Status to show Stored original missing, and Waiting to be read again to stay at 1.
3. Put the file back and restart. Expect the journaled message and a count of 0.

## 6. Scale

This makes an archive file with 100,000 different reports:

```sh
uv run --no-project python - <<'E'
import io, pathlib, tarfile
report = pathlib.Path("internal/mailparse/testdata/journal/exchange.eml").read_bytes()
with tarfile.open(".data/reports.tar", "w") as tar:
    for n in range(100_000):
        body = report.replace(b"<journaled@", b"<%d@" % n)
        entry = tarfile.TarInfo(f"{n}.eml")
        entry.size = len(body)
        tar.addfile(entry, io.BytesIO(body))
E
bin/mailarkiv import --data-dir .data/journal --source Synthetic .data/reports.tar
```

Record on the pull request, with the host:

- How long the upgrade takes to start, which includes the migration, and to read every message again.
- How long saving takes when a source with 100,000 collected reports is marked and unmarked, while an import runs. The import must not fail.
- The peak memory of a worker that opens a 150,000,000-byte report.

There is no target for these in the spec. If saving takes more than about 2 seconds, look again at [the queue statement](research.md#catalog-cost): other writers give up after 5.

## 7. The real WorkMail report

Only the owner can run this (SC-007). Neither the report nor anything from it goes into the repository, the pull request, or a screenshot.

1. Import the report into a data directory outside the repository.
2. Compare the page with the report in a text editor: sender, subject, date, body, attachments, envelope sender, and every recipient.
3. Download it and compare SHA-256 hashes.
4. Record only that it passed, or the kind of difference, such as "an envelope line isn't recognized".
5. Delete the data directory.
