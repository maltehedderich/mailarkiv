# Review deletion from the message sheet

Use this guide once the feature is implemented. Use a disposable archive and synthetic mail only. The [plan](plan.md#required-checks) lists the automated checks. Run `mise run check` for the implementation.

## Prepare a fresh archive

On a configured development checkout, use a free port 8080. Run these commands from the repository root in one terminal. Keep the shell open for the audit check.

```sh
mise run build
work=$(mktemp -d)
mkdir -m 700 "$work/archive"
bin/mailarkiv account create --data-dir "$work/archive" admin@example.test
printf 'From: anna@example.test\r\nTo: archive@example.test\r\nSubject: Erase me\r\n\r\nquickerase1z\r\n' > "$work/erase.eml"
printf 'From: ben@example.test\r\nTo: archive@example.test\r\nSubject: Keep me\r\n\r\nquickkeep1z\r\n' > "$work/keep.eml"
echo "$work"
bin/mailarkiv serve --data-dir "$work/archive"
```

Sign in at <http://localhost:8080> and import both files from the printed directory. Wait until both marker words are searchable.

## Confirm and follow one deletion

1. Select both messages. Open **Erase me** and save its link. Use the keyboard to open Delete. Verify the identity, permanence, backup and reimport warnings. Press Escape with Cancel focused. Both messages must remain selected.
2. Confirm deletion of **Erase me**. Check that focus returns to the list and only **Keep me** remains selected. The notification may go directly to Deleted on a fast machine. No second confirmation should be possible during submission.
3. After completion, open the saved link and search for `quickerase1z`. Neither should reveal the message. Search for `quickkeep1z` and compare the downloaded original with `keep.eml`.
4. Stop the server. Open `sqlite3 -cmd 'PRAGMA query_only = ON;' "$work/archive/catalog.db"` and run the [audit query](data-model.md#audit). `sqlite3 -readonly` can't open a catalog whose server stopped cleanly. Expect one row for the signed-in account, acceptance time and old message ID. Verify cleanup separately.

```sql
SELECT stage, outcome, blob IS NULL AS hash_cleared
FROM problem_item;
```

In this fresh archive the only row should read `done|deleted|1`. Restart with the same serve command and import `erase.eml` again. The new ID must differ and the download must match the imported bytes. The old link stays unavailable.

## Exercise failure paths

Use deterministic fixtures in the server and browser suites for timing-sensitive cases.

| Arrange | Verify |
| --- | --- |
| Start a retry and a deletion from Processing problems and a deletion from the sheet, one at a time | For each action, read `GET /api/operations/{id}` with its request key. Expect the matching snapshot for the initiating account and 404 `unknown_operation` for a second account. |
| Hold index removal, then reload the tab | Deleting resumes. Status shows pending work. Search and Select all cannot return stale results. Release the indexer and verify completion. |
| Delay storage cleanup after index removal | Search works without the message. Progress remains incomplete. Reimport the same bytes and verify that cleanup preserves the new owner's file. |
| Drop the start response after commit | The client looks up the original key. A second audit entry is never written. |
| Start an export first, then reverse the order | An active export blocks deletion. A stale selection cannot download a partial export. The administrator can review missing IDs and export the remainder. |
| Repair a selected problem message before a bulk action | Both problem actions reject the stale selection. The sheet can still delete the repaired message. |
| Open a direct link with a failed preview at 360 px | Identify the message from capture details, cancel and confirm by keyboard, and check announcements and horizontal fit. |

Use the [existing crash tests](../../cmd/mailarkiv/index_crash_test.go) for the shared cleanup boundaries. Check the [success criteria](spec.md#success-criteria) before marking the feature complete.
