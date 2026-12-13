# Quickstart: Validate Permanent Deletion

Use this guide to validate the feature. Automated checks cover most of it. The manual scenarios let a reviewer see the outcomes on the real screens, look at what is left on disk, and time one deletion. All mail here is synthetic, at `example.test`.

[The API](contracts/http-api.md), [the search protocol](contracts/search-process.md), and [the data model](data-model.md) hold the details. Risk numbers are those of the [plan](plan.md#credible-failures).

## Prerequisites

- Linux on amd64 or arm64, with [mise](https://mise.jdx.dev), `strace`, `musl-gcc`, `unzip`, and `bsdtar` installed, as for earlier slices. On macOS, `mise run linux:check` runs the automated checks on Linux.
- `sqlite3`, `sha256sum`, and `bash` for the manual scenarios.

```sh
mise trust
mise install
mise run setup
```

## Automated checks

```sh
mise run check
```

Expected: exit 0.

| Command | Covers |
| ------- | ------ |
| `mise run search:test` | `remove` and `exclude`, protocol 2, and a process stopped after a removal's commit |
| `mise run server:test` | The migration, the catalog change, the audit triggers, the blob lock, `processed_seq`, the indexer's removal pass, the export hold, the route, and the status. Process tests: a kill at each step, the import command beside the server, search unavailable, storage that refuses a removal, and markers |
| `mise run frontend:test` | The delete outcomes, the status and export parsers, and the removed notices |
| `mise run test:e2e` | `delete.spec.ts`: the confirmation, each outcome, the selection and export, the status screen, keyboard use, and 360 px |

## Setup for the manual scenarios

Use two terminals in the repository root, in bash. Stop any development server on port 8080 first.

```bash
mise run build
mkdir -p -m 700 .data/del
bin/mailarkiv account create --data-dir .data/del admin@example.test
```

In the second terminal:

```bash
bin/mailarkiv serve --data-dir .data/del 2>> .data/del.log
```

Sign in at <http://localhost:8080>. Then write two messages and import both through the Import screen:

```bash
printf 'From: anna@example.test\r\nTo: archive@example.test\r\nSubject: Erase me\r\nDate: Sat, 12 Dec 2026 10:00:00 +0000\r\n\r\nThe word quickerase1z appears only here.\r\n' > .data/erase.eml
printf 'From: ben@example.test\r\nTo: archive@example.test\r\nSubject: Keep me\r\nDate: Sat, 12 Dec 2026 10:05:00 +0000\r\n\r\nThe word quickkeep1z appears only here.\r\n' > .data/keep.eml
hash=$(sha256sum < .data/erase.eml | cut -c1-64)
```

## 1. Delete a message

Open "Erase me", note the number after `open=` in the address bar, and press Delete.

Expected: a confirmation that names the subject, sender, date, and size, says the deletion is permanent, that earlier backups keep a copy until rotation, and that a source delivering the same bytes archives them again. Cancel has focus. Escape closes it and changes nothing.

Press Delete again and confirm.

Expected within 5 seconds: the page shows Deleted, the sheet closes, and the list holds one message fewer. Searching `quickerase1z` finds nothing. `/?open=<id>` says the message isn't in the archive.

## 2. What is left

```bash
find .data/del -name "$hash"
sqlite3 -readonly .data/del/catalog.db 'SELECT message_id, account_id, deleted_at FROM deletion_audit'
sqlite3 -readonly .data/del/catalog.db 'SELECT count(*) FROM deletion_pending'
grep -E 'message deleted|deletion finished' .data/del.log
grep -cE "quickerase1z|Erase me|anna@example.test|$hash" .data/del.log
```

Expected: `find` prints nothing. One audit row with the noted ID and account 1. The pending count is 0. Two log lines, each with `message_id` and `account_id`. The last command prints 0.

## 3. The same bytes again

Import `.data/erase.eml` again.

Expected: Archived, not Already archived. The message has a new, higher ID and one history entry, and searching `quickerase1z` finds it within 60 seconds.

## 4. Search unavailable

Stop the server, move `bin/mailarkiv-search` aside, and start the server again. Delete "Erase me".

Expected: after at most 25 seconds the page shows Finishing. The message is gone from the list. The status screen lists the deletion with its ID, waiting for the search entry, and the problem count includes it.

Move the program back.

Expected: within 60 seconds the status screen no longer lists it, the problem count drops, and the log has `deletion finished`.

## 5. A stored original that can't be removed

Import `.data/erase.eml` once more, then take write permission from its directory:

```bash
dir=.data/del/blobs/${hash:0:2}/${hash:2:2}
chmod 500 "$dir"
```

Delete the message.

Expected: Finishing. The status screen lists it, waiting for the stored original. The log has a `delete_unfinished` failure line about once a minute, with no path and no hash.

```bash
chmod 700 "$dir"
```

Expected: within 60 seconds the file is gone and the deletion leaves the status screen.

## 6. Export and selection

Import `.data/erase.eml` again, so the list holds two messages, and select both. In a second browser tab, delete "Keep me". Press Export in the first tab.

Expected: nothing downloads. The page names the deleted message by its number, removes it from the selection, and offers to export the other. Accepting downloads a ZIP with one message.

## 7. Time at 10,000 messages

Import 10,000 small synthetic messages with [the archive import](../005-import-archive/quickstart.md#6-interrupt-and-kill-then-run-again)'s generator, wait until processing and indexing finish, and delete one. Record the time from confirming to Deleted in [research.md](research.md#the-server-answers-within-25-seconds).

Expected: under 5 seconds.

## Clean up

```bash
rm -rf .data/del .data/del.log .data/erase.eml .data/keep.eml
```
