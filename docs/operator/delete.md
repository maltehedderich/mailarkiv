# Delete messages

Deletion removes a message for good: its stored original, its attachments, its search entry, and its history across every source. There is no trash or undo. Read this page before you delete, when MailArkiv refuses a deletion or doesn't finish it, or to find out who deleted a message.

If you need a copy, export the message first and wait for the export to finish.

- **One message, in any state.** Open it from Messages, search results, Processing problems, or a link, and press **Delete**. This works before and after processing, with processing problems, for mail that couldn't be read, and when the stored original is missing or damaged. The confirmation names the message by subject, sender, date, and size. When the message can't be shown, it names it from its history instead: the file name, or the source and folder, with the archive time. **Cancel** has focus first, and Cancel or Escape changes nothing. Press **Permanently delete** to confirm.
- **A selection on Processing problems.** See [Retry processing or permanently delete messages](processing.md#retry-processing-or-permanently-delete-messages). Messages and search results have no Delete for a selection.

## When MailArkiv refuses

When MailArkiv refuses a deletion, nothing changes, and the confirmation stays open with **Couldn't delete** and the reason:

| Reason                                                   | Next step                                                                                                                    |
| -------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------- |
| An export or processing is using this message            | An export that waits for the browser or is sending holds its messages, and so does an unfinished retry. Wait, then try again |
| Another deletion or retry from this tab is still running | A tab follows one at a time. Wait until its notification shows the outcome                                                   |
| This message is no longer in the archive                 | It was deleted already, for example in another tab. Close the message and review the list                                    |
| MailArkiv couldn't save the deletion                     | The catalog write failed and rolled back. Try again. If this repeats, check the server log                                   |

While another deletion or retry from this tab is running, the confirmation says so as it opens, and **Permanently delete** stays off until it ends. Once MailArkiv says the message is no longer in the archive, the confirmation offers only **Close**, and the sheet behind it shows that the message isn't in the archive.

A selection in another tab can still hold a deleted message. **Export** then downloads nothing and says how many selected messages are no longer in the archive. It removes only those from the selection and keeps the others selected. Press **Export** again to export them. MailArkiv never exports part of a selection without a new press of Export.

## Progress

MailArkiv accepts a deletion in one catalog transaction. From then on, no list, history, preview, attachment, download, selection, or export shows the message, though a download that had already started may finish. Cleanup then runs in order: search removes the message from the index, then MailArkiv removes the stored original, unless a message archived since then has the same bytes.

A notification follows the deletion on every screen:

| State               | What it means                                                                                                                                                                                 |
| ------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Unconfirmed         | No answer arrived, or the answer wasn't MailArkiv's, so the deletion may or may not have started. The page asks MailArkiv by the request key it saved before sending, and sends nothing again |
| Deleting            | MailArkiv accepted the deletion, and the message is gone from the archive. Its search entry or stored original is still being removed                                                         |
| Deleted             | The search entry and the stored original are gone too. A deletion that finished before its answer arrived shows Deleted at once                                                               |
| Deletion not found  | MailArkiv has no record of the deletion, so it may never have arrived. Refresh the page and check whether the message is still there before you delete it again                               |
| Operation not found | The same, after a reload, or for a deletion or retry of a selection on Processing problems                                                                                                    |

A deletion from the message sheet names the message in its notification. The tab keeps that name in memory only, so after a reload the notification counts the message instead.

While MailArkiv can't be reached, the notification keeps its state, says it can't show progress, and keeps asking. After a reload, the tab follows the same deletion again, unless the browser blocks site storage. Closing the tab, signing out, or restarting the server doesn't stop a deletion: the server finishes accepted work and resumes unfinished cleanup at the next start.

Until the index has removed the message, search and **Select all** on search results answer `Search is removing deleted messages.` instead of results, so they never show or count a deleted message. Once the index has removed it, search answers again, even while the original's removal waits.

The status screen's **Processing** section counts pending deletions. If a deletion stays at Deleting, it says why:

- `Check search and indexing if progress stops.`: the index hasn't removed the message. Search may be Unavailable or show Needs rebuild, or the search process may not answer. Fix that as [The search index](search-index.md) describes, and cleanup continues.
- `MailArkiv couldn't remove 1 stored original. Check storage permissions.`: the original's directory under `blobs/` isn't writable. Fix its permissions. Cleanup tries again every 30 seconds. An original that is already missing counts as removed.

## Audit

**Enterprise edition.** [The access log](access-log.md) shows who deleted which message, also when the deletion was refused. Choose "Deleted messages" under **Action**. It has nothing from before you turned it on, and removes records after the number of days you set.

In both editions, each accepted deletion, pending ones included, leaves a record in the catalog: the internal ID of the administrator who confirmed it, the time MailArkiv accepted it, and the deleted message's ID. The interface doesn't show this record. To read it, stop the server. In the data directory, as the user that owns it, open the catalog with writes turned off:

```sh
sqlite3 -cmd 'PRAGMA query_only = ON;' catalog.db
```

SQLite can leave `catalog.db-wal` and `catalog.db-shm` beside the catalog, and the server must be able to open them, so don't run this as another user. `sqlite3 -readonly` doesn't work here: after a clean stop it can't create `catalog.db-shm` and answers `unable to open database file`. Then run:

```sql
SELECT o.account_id, o.started_at, i.message_id
FROM problem_operation AS o
JOIN problem_item AS i ON i.operation_id = o.id
WHERE o.action = 'delete'
ORDER BY o.started_at, i.message_id;
```

- `account_id` is the `id` of a row in the `account` table, whose `email` is the administrator's address.
- `started_at` is the acceptance time in milliseconds since 1970-01-01 UTC. `datetime(o.started_at / 1000, 'unixepoch')` shows it as a UTC date and time.
- `message_id` is the ID the message had, as in a link such as `/?open=17`. MailArkiv never reuses an ID.

The record holds no subject, address, file name, hash, or message text. Select only these columns: the operation's `id` is a key the browser chose, and a pending item's `blob` holds the original's hash until cleanup clears it. Retries share these tables, so keep `action = 'delete'`.

The record is MailArkiv's own history, not tamper-proof storage. Anyone who can write to the data directory can change it, as they can the rest of the archive.

## What deletion doesn't remove

- Backups and copies of the data directory made before the deletion. They keep the message until you rotate them out, and restoring one brings it back.
- Files already downloaded or exported, and a download that had already started.
- The message in its source mailbox. MailArkiv never changes a mailbox. If a source delivers the same bytes again, or you import them again, MailArkiv archives them as a new message with a new ID.
- Words in index files. Search no longer finds the message, but its words can stay in the files until a merge or a [rebuild](search-index.md#rebuild) rewrites them.
- The disk blocks that held the original. Deletion removes the file without overwriting it. Use disk encryption if that matters.
- Its number in [the access log](access-log.md), with who opened, downloaded, or deleted it. Those records hold no content, and MailArkiv removes them after the number of days you set.
- Log lines written before the deletion. Like every log line, they hold no message content.
