# ADR 0026: Record who did what in the catalog

**Status:** Adopted, 2026-12-30. Extends the hook from [ADR 0021](0021-sign-in-routes-from-another-program.md) and [ADR 0024](0024-provider-sign-in-and-account-links.md).

## Context

Every administrator sees the whole archive, and nothing shows who opened a message, downloaded it, or searched. Organizations have to answer two questions: what did this person do, and who saw this message? Deletions leave a record in the catalog, but reading it takes SQL on a stopped server.

The enterprise edition will offer an access log. The table and the screen belong here, because ADR 0021 keeps migrations and the interface in this repository.

## Decision

**Records are rows in the catalog, and a screen shows them.** Every administrator can open it, filter by person, message, action, and period, and download the result as CSV. The module `internal/accesslog` owns the tables. Backups include them.

**Only another program turns it on.** `cli.Additions` gets a field for the access log. It holds how many days records stay, and a function that says whether the screen is open right now. `cmd/mailarkiv` passes nothing, so the public program records nothing and doesn't show the screen. The enterprise edition reads the days, 1 to 3650, from `MAILARKIV_ACCESS_LOG_DAYS`. When its license ends, it closes the screen and the CSV, and recording goes on, so the log has no gap.

**No record, no access.** The server saves the record before it does what was asked. If the record can't be saved within 5 seconds, the request is refused with 503 `access_not_recorded`, and nothing is shown, sent, or changed. Signing out is the one exception: it goes ahead without a record, and the server log then says that the record is missing.

**A record never holds content.** It has no subject, file name, address, or search words, only IDs. The screen looks up a person's address in `account`, whose rows are never deleted.

### What is recorded

| Actor | Action | About |
| ----- | ------ | ----- |
| Person | `sign_in_password`, `sign_in_provider`, `sign_out` | |
| Person | `search`, for each page of results and for **Select all** on them | |
| Person | `message_open`, `original_download`, `attachment_download` | The message |
| Person | `export_download`, `message_delete`, `processing_retry` | Every selected message |
| Person | `message_import` | The message, once it's stored |
| Person | `imap_source_` with `add`, `edit`, `pause`, `resume`, `sync`, or `remove` | The IMAP source |
| Person | `imap_source_sign_in`, for each finished sign-in at Google ([ADR 0025](0025-oauth-sign-in-to-mailboxes.md)) | The IMAP source, if it was connected again |
| Person | `oauth_client_save`, when they save the Google client | |
| Person | `smtp_source_` with `add`, `edit`, `replace_address`, or `remove` | The SMTP source |
| Person | `integrity_check_start`, `search_rebuild_start` | |
| Person | `account_create`, when they set up the archive's first account | The account |
| Person | `access_log_open`, `access_log_download` | |
| Host | `account_create`, `account_set_password`, `account_disable`, `account_enable` | The account |
| Server | `account_blocked`, after 10 wrong passwords | The account |
| Server | `recording_on`, `recording_off` | |

The host is whoever runs a `mailarkiv account` command. MailArkiv can't tell who that is. Whoever sets up the first account in the browser counts as the person who gets it, and their sign-in is the next record.

Not recorded: message lists, the status screen, reading a source, checking a mailbox's connection, starting a sign-in at Google, progress polling, and mail that arrives without a person. A single wrong password isn't recorded either, because strangers could fill the table. An export is recorded when the browser fetches the file, because no mail leaves before that. The record names the whole selection, including messages the file then leaves out.

### Tables

```sql
CREATE TABLE access_log_state (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    -- 1 while records are kept. Every new record depends on it.
    recording INTEGER NOT NULL CHECK (recording IN (0, 1))
) STRICT;
INSERT INTO access_log_state VALUES (1, 0);

CREATE TABLE access_record (
    -- Never reused, so a removed record can't be taken for a newer one.
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    recorded_at      INTEGER NOT NULL,
    actor            TEXT NOT NULL CHECK (actor IN ('person', 'host', 'server')),
    account_id       INTEGER REFERENCES account (id),
    -- accesslog checks the name, so a new action needs no migration.
    action           TEXT NOT NULL,
    outcome          TEXT NOT NULL CHECK (outcome IN ('unknown', 'done', 'refused', 'failed', 'cut')),
    -- The account that the host or the server changed.
    about_account_id INTEGER REFERENCES account (id),
    -- As the request gave them, so they may name no source.
    imap_source_id   INTEGER,
    smtp_source_id   INTEGER,
    CHECK ((actor = 'person') = (account_id IS NOT NULL))
) STRICT;
CREATE INDEX access_record_by_time ON access_record (recorded_at);
CREATE INDEX access_record_by_account ON access_record (account_id, id);

CREATE TABLE access_record_message (
    -- No reference, because records outlive a deleted message.
    message_id INTEGER NOT NULL,
    record_id  INTEGER NOT NULL REFERENCES access_record (id),
    PRIMARY KEY (message_id, record_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX access_record_message_by_record ON access_record_message (record_id);
```

### How a request is recorded

**Each entry in the route table names its action or says that it isn't recorded.** An entry with neither answers 403 to everyone, like one without an access rule. A new route therefore can't be forgotten.

**The guard saves the record with the outcome `unknown`, runs the handler, and then sets the outcome:** `done`, `refused` for a 4xx answer, `failed` for a 5xx one, or `cut` when a transfer broke off. After a crash it stays `unknown`.

**What only the body or the result names is added by the handler.** Messages in a body, and those of an export, are added before anything happens to them, or the request is refused. An imported message or a new source has its ID only once it's stored. If that ID can't be added, the import stands, and the server log says that the record is incomplete.

**Opening a message counts once.** The interface asks for its details, history, and body separately. Requests of one session for the same message within a minute share a record, and its outcome is `done` if any of them succeeded. The same goes for the pages of the access log.

**Sign-ins, account changes, and blocks are recorded in the transaction that makes them,** in `internal/identity`. That covers every way to start a session or create an account. If the transaction fails, so does the sign-in or the command, with the errors they already had. A block is written by the same statements whether or not the address has an account, so the answer gives nothing away.

**The state is in the catalog, because the `account` commands see neither the setting nor the license.** `serve` sets it at each start. A start that changes it adds `recording_on` or `recording_off`, so a reader can tell a quiet week from one without recording. The public program does this too, which can only turn recording off.

**Old records are removed at the start and once a day,** in transactions of at most 100 records or 1,000 message rows, so the catalog's one writer stays free for incoming mail.

**A wrong setting stops the start with cause `access_log`.** The hook wraps `cli.ErrAccessLog` for a value it can't read, and `serve` checks the number of days itself. Every other error from the hook keeps the cause `sign_in`.

### How the log is read

**The filter is in the address,** so Back, a reload, and a link show the same records. It holds an account ID, a message ID, an action, and days, and nothing private. A message's history links to the log about that message.

- **Person** finds what that person did. What the host or the server did to their account has another actor, and is found by its action.
- **Message** finds every action about it, also when it was one of many in an export.
- **Period** is whole days in the reader's time zone, which the interface turns into instants.

**The CSV file holds every matching record from before the download,** newest first, in UTC. The server reads 500 records at a time, because one long read would keep the catalog's write-ahead log growing while a slow client downloads. If a read fails partway, the transfer breaks off, so nobody takes a part for the whole.

**An action about several messages takes a row for each,** all with the same `record_id`, so a spreadsheet can filter by message. Listing them in one cell would go past the 32,767 characters that Excel allows. A file about one message has only that message's rows, and the column `messages` says how many there were.

**The file is made for spreadsheets.** It starts with a byte order mark, without which Excel misreads letters such as `ü`. Its times have no zone, because a spreadsheet would take them for text, so the column is called `recorded_at_utc`. A name that starts like a formula gets an apostrophe in front, because administrators choose the names of sources.

We rejected:

- **A file with one JSON line per action.** It suits a system that collects logs, but it has no screen, isn't in a backup, and needs rotation.
- **Lines in the server log.** The [operator guide](../operator/logs.md#what-the-log-leaves-out) promises that successful requests aren't logged, and logs are often sent to other systems.
- **Saving records after the answer, or in the background.** A crash or a full disk would then lose the record of mail that was already shown.
- **Recording search words.** They can be as private as the mail, and they would be in every backup.
- **An index for each filter.** Every index costs a write for each record, and the filters are fast enough without more of them.
- **The client's IP address, for now.** Behind a reverse proxy the server sees only the proxy. Trusting a forwarded address needs a setting that names the proxy.

**Exception to principle I of the constitution:** the new field in `cli.Additions` has one caller, in another repository, for the reason in ADR 0021.

## Checks on 2026-12-30

The tables above were created in SQLite 3.53.1. With recording off, the insert that depends on `access_log_state` added nothing. The checks refused a person without an account and a host with one. The filters by person and by message used their indexes.

A recorded request adds two durable commits, one before the handler and one after. Two servers held the same 150 messages, one with recording on. Each message was opened once on each server, in random order, on a Mac with an SSD. These are the medians for the content and the HTML body together:

| Commit | Recording off | Recording on |
| ------ | ------------- | ------------ |
| The system has the data (`fsync` on macOS) | 1.7 ms | 2.3 ms |
| The drive has the data (`PRAGMA fullfsync`) | 1.7 ms | 7.8 ms |

A download took 0.4 ms longer, or 5.8 ms longer when the drive had to have the data. Linux always waits for the drive, so the second row is the closer one for a server. A slow disk costs more.

Removing 100,000 old records with 200,000 message rows took 2.6 s, or 7.8 s when the drive had to have the data. Another write in that time waited 0.14 s at most, or 0.08 s in the second case.

In a log with a million records, the slowest filter took 0.2 s for a page and its total: an action that nobody took, which has to look at every record. Reading the whole log for the CSV file took 2 s.

## Consequences

- With a full disk, nobody can read mail while recording is on.
- Administrators see what their colleagues did. Before turning it on, the operator may have to tell people or ask a works council.
- Turning recording off keeps the old records and hides the screen. Without the setting, the server doesn't know how long to keep them.
- A restore brings back the access log as it was at the backup. Later records are lost.
- It isn't tamper-proof. Whoever can write to the data directory can change it, like the rest of the archive.
- The deletion record in `problem_operation` stays. It also drives the cleanup, and it exists in both editions.
- The log can grow by 10,000 rows with one export, because each message is a row.
- A change to the new field can break the private build, and this repository's CI won't notice.
