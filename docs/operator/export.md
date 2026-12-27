# Export messages

An export saves selected messages as one ZIP file, with each original's exact bytes, a checksum file, and a manifest of where each message came from. Read this page to make an export, to check that a file is complete and unchanged, or to find out why an export stopped.

## Exporting

Select rows in Messages, in search results, or on Processing problems, then press **Export**. The browser saves the file into its own download list, and the page stays where it is.

- One export holds 1 to 10,000 messages. The page refuses a selection past 10,000 and says why.
- **Select all** takes every message of Messages or Processing problems, or every result of a search, when there are 10,000 or fewer. It takes the messages that match at that moment. A search with more results says to narrow it. Messages that search results can't include yet aren't selected, and the page says so.
- The selection belongs to one list or search in one tab, so selections on Messages, search results, and Processing problems stay separate. It lasts across pages, opening a message, other screens, and a reload. Clear, a changed search, selecting in another list, and signing out empty it. Exporting doesn't.
- The file goes only to the session that started the export, once, and only if the browser asks for it within 60 seconds. MailArkiv writes the file as it sends it and keeps no copy.

Before the download starts, MailArkiv checks that each selected original exists with its recorded size. If any doesn't, nothing downloads. The page names those messages with Missing original or Damaged original, and offers to export the others. Each failed original also shows on the status screen, as it does for a download.

A notification follows the export on every screen, and after a reload, until you dismiss it:

| State       | What it means                                                                                                                                                                                                                |
| ----------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Sending     | MailArkiv is sending the file. The notification counts the messages sent                                                                                                                                                     |
| Sent        | MailArkiv sent the whole file with every selected message. The browser's download list shows when the file is saved                                                                                                          |
| Incomplete  | MailArkiv sent the whole file, but left out messages whose originals failed their check during the export. The manifest names them, and the status screen lists each failed original                                         |
| Stopped     | The transfer broke off: the connection dropped, the download was cancelled, it made no progress for 60 seconds, the session ended, the server stopped, or an original couldn't be read. The file can't be used. Export again |
| Not started | Nothing was sent: the selection was refused, an original failed the check before the download, or the browser didn't ask for the file within 60 seconds                                                                      |

When the page can't reach MailArkiv, it says it can't show the progress and keeps trying. A notification that shows Stopped because MailArkiv restarted says so.

The browser's download list is the record of what was saved. A download marked failed there is an incomplete file, whatever the notification says. The notification counts what MailArkiv has handed to the network, so it runs ahead of what the browser saved: by what the server's network buffers hold, which reached about 10 MB in tests on Linux, and by whatever a reverse proxy that buffers answers holds. On a slow connection, Sent can show before the download finishes.

## Checking an export

Extract the file, then check every `.eml` file against `SHA256SUMS` in the extracted folder. Each command prints `OK` for each file, or names the ones that fail.

On Linux:

```sh
unzip -q mailarkiv-export-20261206T140322Z.zip -d export
cd export && sha256sum -c SHA256SUMS
```

On macOS, open the file in Finder, which extracts it, then run `shasum -a 256 -c SHA256SUMS` in the extracted folder.

On Windows 11, choose Extract All in File Explorer, then run this in PowerShell in the extracted folder. It prints nothing when every file matches:

```powershell
Get-Content SHA256SUMS | ForEach-Object {
  $hash, $path = $_ -split '  ', 2
  if ((Get-FileHash -Algorithm SHA256 $path).Hash.ToLower() -ne $hash) { "FAILED $path" }
}
```

When every message was left out, `SHA256SUMS` is empty, and `sha256sum` and `shasum` say they found no checksum lines.

## An incomplete export

An export is complete only when all three hold:

1. The ZIP file opens. Test it with `unzip -t`. A file cut short anywhere lacks the ZIP's end records, so `unzip` refuses it. A file cut after `manifest.json`, in the ZIP's closing directory, still holds a complete manifest, and tools that read entry by entry, such as `bsdtar`, extract it without complaint. A file that `unzip -t` refuses is incomplete, whatever another tool extracts.
2. `manifest.json` is there and is valid JSON. A file cut before its last byte has none, or one cut short.
3. `result` is `complete`.

A file that fails 1 or 2 can't be used. Export again. A file that passes both with `result` `incomplete` holds every message whose `status` is `exported`, and names the others.

## What an export guarantees

The `.eml` files are the originals' bytes as archived, and their hashes are the ones MailArkiv checked them against as it wrote the file. The manifest isn't signed, so it can't show that nobody changed the file after it left MailArkiv. Keep your own record of the file's hash if you need to show that later.

An export holds the mail in it. Store, send, and delete it with the same care as the archive.

The manifest's names come from importers, mail servers, and IMAP folders. They can hold any character, including control and bidirectional characters, HTML, and `../`. Treat them as untrusted text, and never use one as a path or run it as code. They never form a path inside the ZIP.

## Importing an exported message again

Import an `.eml` file from an export on the Import screen like any other. Its bytes and content hash are unchanged, so the same MailArkiv answers Already archived and adds the import to the message's history. Another MailArkiv archives it under the same content hash, with a history that starts at that import. The manifest's history doesn't carry over. To import a whole export at once, see [Importing a MailArkiv export](import-archive.md#importing-a-mailarkiv-export).

## In the log

Every export logs two lines, without addresses, names, subjects, file names, or search words:

| `msg`            | Fields                                                                                                               |
| ---------------- | -------------------------------------------------------------------------------------------------------------------- |
| `export started` | `export_id`, `account_id`, `selected`                                                                                |
| `export ended`   | `export_id`, `account_id`, `selected`, `exported`, `left_out`, `bytes_sent`, `outcome`, `reason`, and `left_out_ids` |

`outcome` is `sent`, `incomplete`, `stopped`, or `not_started`. `reason` is set for `stopped`, as `transfer_broke`, `no_progress`, `session_ended`, `server_stopped`, or `read_failed`, and for `not_started`, as `browser_did_not_fetch` or `originals_unavailable`. `left_out_ids` lists the internal IDs of the messages left out. A selection the server refuses, such as one past 10,000 messages or with an unknown message, starts no export and logs nothing. A server that crashes logs no `export ended` line for the exports it was sending.

A broken transfer doesn't count as a failure. An original that fails its check does: it logs `stored_original_missing` or `stored_original_damaged` with its `message_id`, and shows on the status screen.
