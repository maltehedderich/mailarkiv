# Processing

MailArkiv stores a message first and reads it afterwards, in the background. This page explains the states Not processed yet, Processed with problems, and Couldn't be read, what to do about them, and why messages are read again after an upgrade.

After each capture, MailArkiv reads the message in the background: sender, recipients, subject, date, bodies, and attachments. Messages that [the import command](import-archive.md) stores are found within 5 seconds while processing is idle. After an upgrade, messages archived by an earlier version are read the same way. Until a message is read, its row shows the capture data and Not processed yet. At 5,000,000 messages, reading everything and building the first index took 6 hours on the [sizing host](requirements.md#supported-size).

After processing, each message has one of three states.

| State                   | What it means                                                                                                                               |
| ----------------------- | ------------------------------------------------------------------------------------------------------------------------------------------- |
| Processed               | Every part was read                                                                                                                         |
| Processed with problems | Some parts couldn't be read, or a bound below was reached. The rest shows and is searchable                                                 |
| Couldn't be read        | The header couldn't be read, or reading passed its time limit. The row keeps the capture data, and no search with words or filters finds it |

A message whose stored original is missing or damaged stays Not processed yet. It's tried again at the next start, and after a browser import restores the original. When the import command restores it, it's tried at the next start.

The status screen counts the messages in each state and links to **Processing problems**, the list of messages Processed with problems or Couldn't be read. They don't add to the problem count: malformed mail, mostly spam, is common and permanent, and counting it would hide real failures.

MailArkiv ignores empty MIME parts with no headers. It also accepts a redundant boundary on successfully decoded text and a downloadable attachment with both a name and a filename but no media type. These cases alone no longer put a message on **Processing problems**. Real files keep their original part numbers, including files that are empty.

MailArkiv also recognizes a single sender such as `Anna Schmidt <anna@example.test >` with spaces or tabs before the closing `>`. You can search for the full address or its domain in **From**. A missing mailbox name before `@` still raises a warning.

Processing never changes, moves, or deletes an original or a history entry, and it never delays or refuses a capture.

## Reading messages again after an upgrade

When a new version reads some mail differently, the server reads the affected messages again from their stored originals. You don't need to import or collect them again, or rebuild search.

| Catalog upgrade | Messages read again                                                                                                                                  |
| --------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------- |
| To version 7    | Every imported message with an attachment, because it could be a [journal report](journal-reports.md)                                                  |
| To version 5    | Messages with a warning about their structure, about a part's header, or about a sender without an address. MailArkiv no longer raises some of these |

This runs in the background, after new captures and newest message first, and continues after a restart. Until its turn comes, a message keeps its earlier result. The new result then replaces all of it at once, and search follows.

On the status screen, **Waiting to be read again** counts the messages left. They don't add to the problem count. The count can stop above 0. When a stored original is missing or damaged, or a worker stops on the message, the earlier result stays and the message keeps waiting. It's tried again at the next start, and after a browser import restores an original. The log names each such message in a `processing skipped` or `reread skipped` line.

A message with a journal report's header but no attachment at all isn't read again. It already shows as received, but it doesn't appear on **Processing problems** as it would if you imported it now.

## Retry processing or permanently delete messages

On **Processing problems**, select individual messages, a page, or **Select all** for up to 10,000 messages. **Retry processing** reads the stored originals again. It leaves capture history intact. Messages that clear leave the list and selection. Review the remaining selection before taking another action. If a worker stops or an original is unavailable, the previous result stays. Restore a missing or damaged original before retrying.

**Delete** permanently removes the selected messages. You can skip retrying. For multiple messages, type the exact count. Confirm with **Permanently delete**. Every selected message must still have processing problems when MailArkiv accepts the deletion. If a retry repaired one, or it was deleted, since you selected it, nothing is deleted. Review the refreshed selection and confirm again. To delete a repaired message, open it and press **Delete** there.

Both kinds of deletion follow the same steps and limits. [Delete messages](delete.md) describes them.

## Parse workers

Mail is read in worker processes, so a hostile message can't hang or crash the server. A worker is the server's own binary, started as `mailarkiv parse-worker`. It reads only what the server sends it and opens no file or connection. Don't run it yourself.

| Bound                                 | Value                                                                                      |
| ------------------------------------- | ------------------------------------------------------------------------------------------ |
| Time per message                      | 60 seconds. The worker is killed, and the message becomes Couldn't be read                 |
| Parts per message                     | 1,000. Later parts are left out                                                            |
| Nesting depth                         | 20 levels. Deeper parts are left out                                                       |
| Text and HTML bodies                  | The first 2,000,000 bytes of each are searched and shown. The rest is only in the original |
| Workers                               | 2 for background processing and 2 for opening messages and attachments                     |
| Wait for a worker when opening a view | 30 seconds. Then the view says both workers are busy                                       |

A worker that dies on a message is replaced, and the message is tried once more in a new worker. If that one dies too, the message becomes Couldn't be read. Each worker that dies or passes 60 seconds logs `processing_worker_stopped` with `message_id` and `exit`.

Workers have no memory limit. A 150 MB original can make a worker allocate several times that, so leave memory free for it. The kernel's out-of-memory killer normally picks the largest process, which is then the worker.
