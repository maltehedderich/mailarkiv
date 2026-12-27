# The search index

MailArkiv answers searches from an index that it builds from the archive, so the index can be rebuilt or deleted without losing mail. Read this page when search shows Unavailable or Needs rebuild, when indexing shows Paused, or before you rebuild or delete the index.

The index lives in `<data-dir>/index/`, one directory per index. It holds the words of every message's subject, addresses, bodies, and attachment names, so it needs the same protection as the rest of the data directory. The server creates it readable only by its user.

The archive stays the source of truth. [Backups](backup.md) leave `index/` out, because the server builds a missing index at start.

## The automatic build

When the server starts without an index, it builds one without anyone acting. The status screen shows Building with messages done out of messages to do. Search answers from what's built so far, and results say how many messages they can't include yet.

## Rebuild

On the status screen, under **Search**, press **Rebuild index** and confirm. Search answers from the current index until the new one is complete. Then the new one replaces it in one step, and the old one's files are removed. Messages captured during the rebuild are searchable once it finishes. A restart continues the rebuild from its last saved batch, and only one runs at a time. At 5,000,000 messages, a rebuild took 2 hours 44 minutes on the [sizing host](requirements.md#supported-size).

Both indexes exist until the switch, so a rebuild starts only when free space where the index lives is above 2 GiB plus the current index's size. A refused rebuild says how much space it needs and how much is free.

## Deleting the index

Stop the server first. Deleting the index while the server runs isn't supported. Then remove `index/` and start again, which starts the automatic build:

```sh
sudo systemctl stop mailarkiv
sudo -u mailarkiv rm -rf /var/lib/mailarkiv/index
sudo systemctl start mailarkiv
```

This is also the recovery when a damaged index crashes the search process at every start, which keeps a rebuild from running.

## Low disk space

The index shares the disk with the archive. When free space where the index lives falls below 2 GiB, indexing and rebuilding pause, and the status screen shows Paused with the free space. Capture continues, and search keeps answering. Indexing and rebuilding resume once 3 GiB is free. MailArkiv reads free space before each batch and every 30 seconds.

## The search process

`mailarkiv-search` holds the index. The server starts it, without arguments, with the data directory as its working directory. They talk only over pipes. The search process has no network address and no socket, so no other account on the host can connect to it. It ends when the server does.

If it stops, the server starts it again after 1 second, doubling the wait after each further failure up to 60 seconds. The wait drops back to 1 second once it has run for 10 minutes. While it's down, search shows Unavailable with the next start time, and capture, the list, previews, and downloads keep working. After a restart, indexing continues where it stopped, with no message lost or indexed twice.

MailArkiv has the search process merge the index's files after every 50 commits, or after 10 minutes, whichever comes first.

## Needs rebuild

MailArkiv marks the index Needs rebuild and stops indexing after:

- 5 search process crashes within 30 minutes,
- 3 failed merges of index files in a row, or
- an index whose files exist but can't be opened.

Search keeps answering when it can, with a notice that results may be incomplete. The mark survives a restart. A finished rebuild clears it, and so does the build that follows [deleting the index](#deleting-the-index). Until that build finishes, the status screen still shows Needs rebuild with indexing Stopped.
