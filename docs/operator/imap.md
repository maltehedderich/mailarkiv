# Collect mail over IMAP

MailArkiv can sign in to an IMAP mailbox, archive the messages in the folders you choose, and keep checking for new ones. This page covers adding a mailbox, what each sync does, and what to do when a mailbox shows **Retrying**, **Needs attention**, or a problem.

## What you need

- **The key:** collection works only while the server runs with [the key](key.md), which encrypts the mailbox's password.
- **A user name and a password,** for a mailbox on your own server or at a hosted provider. MailArkiv is tested with Dovecot 2.4.2 and mailbox.org. Gmail and Google Workspace [have their own page](google-mailboxes.md), because the owner signs in at Google instead. MailArkiv can't sign in to Exchange Online mailboxes, which need Microsoft's OAuth 2.0. [Microsoft 365 can send its mail over SMTP](smtp-microsoft-365.md).
- **An encrypted connection:** TLS, usually on port 993, or STARTTLS, usually on port 143, with TLS 1.2 or later. MailArkiv never signs in without encryption.
- **A certificate that MailArkiv trusts:** it must be valid for the server name you enter and come from an authority that the system trusts. See [Trust another certificate authority](#trust-another-certificate-authority) if yours doesn't.

## Add a mailbox

1. Open **Sources → Add a mailbox**. After 2026.12.10, the button opens a menu once you have a source: choose **IMAP mailbox**. Enter the server, the connection security, the port, and the mailbox's own user name and password, not those of your MailArkiv account. After 2026.12.10, the form warns you when the server belongs to Google or Microsoft, because neither accepts a mailbox's own password, and says what to do instead.
2. Press **Connect**. MailArkiv signs in and lists the mailbox's folders. Nothing is saved yet.
3. Choose the folders. Releases up to 2026.12.10 check only INBOX at first. Later ones check all of them, except these:
   - **Trash, Spam, and the folders in them.** MailArkiv recognizes the two by the mail server's marks. If the server marks none, it goes by common names, such as "Papierkorb" and "Junk Email", so look through the list for one that it got wrong.
   - **Folders that others share with the mailbox,** such as a colleague's or a public one. Check one only if everyone who signs in to MailArkiv may read its mail. MailArkiv leaves these folders unchecked if the mail server says which ones they are. Not every server does, so look through the list and uncheck the rest yourself.

   If one of the mailbox's own folders holds all mail, as at Gmail, only that one is checked. The form names the folders that it left out, but not those inside a folder that it names. It cuts a long list short, as in "and 4 more", so look through the checkboxes too.

4. Check **Journal mailbox** only for a mailbox that receives nothing but [journal reports](journal-reports.md) from your own mail server. See [Collecting from a journal mailbox](journal-reports.md#collecting-from-a-journal-mailbox).
5. Press **Save**. The first sync starts at once. If you have more mailboxes on the same server, press **Save and add another** instead (after 2026.12.10). The form then keeps the server, the connection security, and the port for the next one.

A mailbox can be added only once. **Edit** on the source's page changes its name, connection security, port, password, folders, and **Journal mailbox**. The server and the user name can't change. MailArkiv signs in with a new port, connection security, or password before it saves them. If that fails, nothing changes. A Google mailbox has no port, connection security, or password to change.

If you uncheck a folder, its messages stay in the archive. Check it again later, and collection goes on where it stopped.

MailArkiv doesn't collect a folder that someone creates in the mailbox later until you press **Edit** and check it.

## What a sync does

- **The first sync** archives every message in the chosen folders, old ones included.
- **After a sync that worked,** the next one starts 5 minutes after it ended.
- **After a failed sync,** MailArkiv waits 1 minute. Each further failure doubles the wait, up to 1 hour.
- **After the server starts,** every source syncs at once, except one that is paused or needs attention.
- **An interrupted sync** loses nothing. The next one continues after the last message that was archived.

MailArkiv never changes the mailbox. It opens folders read-only, so messages aren't marked as read, moved, or deleted.

**It archives only what it finds.** A message that someone deletes from the mailbox before a sync isn't archived. To get every message, have the mail server send copies [over SMTP](smtp.md) or to a [journal mailbox](journal-reports.md#collecting-from-a-journal-mailbox).

**When the mail server renumbers a folder,** which means that it reports a new UIDVALIDITY, MailArkiv can't tell which messages it has already collected. It then collects the whole folder again. Messages that are already archived aren't stored twice, and they get no second history entry for that folder. The source's page shows when this happened, as "Renumbered by the server" with the time.

## States

| State               | What it means                                                                                                                                                              |
| ------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Waiting             | No sync has failed since the last one that worked. The time of the next sync shows beside it                                                                               |
| Syncing             | A sync is running. It shows how many messages it found and how many of them are archived. After a failed sync, its [problem](#problems) stays beside it (after 2026.12.10) |
| Retrying            | The last sync failed. The [problem](#problems) and the time of the next attempt show beside it                                                                             |
| Daily limit reached | Only for Google, after 2026.12.10: MailArkiv [stopped for the day](google-mailboxes.md#the-daily-limit). The time when it goes on shows beside it                          |
| Needs attention     | MailArkiv stopped, because [another try wouldn't help](#mailarkiv-stops-until-you-act). It collects nothing until you act                                                  |
| Paused              | Someone pressed **Pause**. It collects nothing until someone presses **Resume**, even after a restart                                                                      |

The source's page has these buttons:

- **Sync now** starts a sync without waiting for the next one. After a rejected sign-in, it tries the saved password again. It's off while the source is paused or at Google's daily limit.
- **Pause** stops a running sync and every later one. What was archived until then stays.
- **Resume** ends the pause and syncs at once, unless the source needs attention.

## Problems

The source's page shows what happened, since when, how many attempts failed, and the mail server's reply if there was one. [The status screen](status.md) lists each source with a problem. The log names the problem by the `category` in the second column.

### MailArkiv stops until you act

Repeated wrong sign-ins can lock an account on the mail server, so MailArkiv doesn't repeat one by itself. For a Google mailbox, [connect it again](google-mailboxes.md#connect-a-mailbox-again) instead of saving a password.

Releases up to 2026.12.10 call the second problem "Password can't be read".

| Problem                      | `category`            | What happened                                                                                                                        | What to do                                                                                                                                                     |
| ---------------------------- | --------------------- | ------------------------------------------------------------------------------------------------------------------------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Sign-in rejected             | `sign_in_rejected`    | The mail server refused the user name or password. Some providers also answer this way when IMAP is off or they want an app password | Press **Enter new password**, or **Edit** in releases up to 2026.12.10, and save the mailbox's current password. If the saved one is right, press **Sync now** |
| Stored sign-in can't be read | `password_unreadable` | The server runs without the key, or the saved password was encrypted with another key                                                | Start the server with the right [key](key.md), or save the password again                                                                                      |

### MailArkiv tries the sync again

| Problem                  | `category`                 | What happened                                                                                                                            | What to do                                                                                        |
| ------------------------ | -------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------- |
| Server not reachable     | `server_not_reachable`     | The server's name couldn't be resolved, or the connection was refused or found no route                                                  | Check the server's address and the network                                                        |
| Secure connection failed | `secure_connection_failed` | The TLS handshake failed, the certificate isn't trusted, has expired, or names another server, or the mail server doesn't offer STARTTLS | Fix the mail server's certificate, or [trust its authority](#trust-another-certificate-authority) |
| Timed out                | `timed_out`                | Connecting took more than 30 seconds, or the mail server then sent nothing for 60 seconds                                                | If it repeats, check the network and the mail server                                              |
| Server error             | `server_error`             | The mail server answered with an error or something unexpected, or closed the connection                                                 | Read the server's reply on the source's page. If it repeats, check the mail server                |
| Storage full             | `storage_full`             | The disk that holds the archive is full                                                                                                  | Free disk space                                                                                   |
| Storage write failed     | `storage_write_failed`     | MailArkiv couldn't write to the data directory                                                                                           | Fix the data directory, such as its permissions                                                   |
| Catalog write failed     | `catalog_write_failed`     | MailArkiv couldn't write to the catalog                                                                                                  | If it repeats, check the rest of the log                                                          |

### The rest of the mailbox goes on

These problems concern one folder or one message. MailArkiv collects everything else. The source's page lists the messages under **Waiting for retry** and **Not archived**, by folder, size, and time.

| Problem                        | `category`            | What happened                                                                                      | What to do                                                             |
| ------------------------------ | --------------------- | -------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------- |
| Folder unavailable             | `folder_unavailable`  | A chosen folder doesn't exist any more or can't be opened. Each sync tries it again                | Press **Edit**. Check the folder's new name, or uncheck the folder     |
| Message unavailable            | `message_unavailable` | The mail server didn't return a message. Each sync asks for it again                               | None if it passes. If it repeats, check the message on the mail server |
| Message too large              | `message_too_large`   | The message is over 150,000,000 bytes. It stays in the mailbox, and MailArkiv doesn't try it again | Keep it in the mailbox, or save it elsewhere                           |
| Removed before it was archived | `message_removed`     | A message that waited for a retry was deleted from the mailbox                                     | None. The archive doesn't have it                                      |

## Trust another certificate authority

MailArkiv trusts the authorities that its system trusts. If the mail server's certificate comes from another one, such as your company's own, add that authority's certificate as a PEM file. MailArkiv reads these files only once, so restart it afterwards.

**On a Debian or Ubuntu host,** the file's name must end in `.crt`:

```sh
sudo install -m 0644 imap-ca.pem /usr/local/share/ca-certificates/imap-ca.crt
sudo update-ca-certificates
sudo systemctl restart mailarkiv
```

**In the container,** the host's authorities don't count, because the image has its own. Put the file beside them:

```sh
sudo install -o 65532 -g 65532 -m 0444 imap-ca.pem /etc/mailarkiv/imap-ca.pem
```

Mount it in a file `compose.override.yaml` beside `compose.yaml`, then run `docker compose up -d`:

```yaml
services:
  mailarkiv:
    volumes:
      - /etc/mailarkiv/imap-ca.pem:/etc/ssl/certs/imap-ca.pem:ro
```

If you already have a `compose.override.yaml`, add the `volumes` line to it.

## Stop collecting a mailbox

**Remove** on the source's page stops collection and deletes the saved password, or the access to a Google mailbox. The messages stay in the archive, and their history still names the source. To remove them too, [delete them](delete.md).

You can add the same mailbox again later. MailArkiv then collects it from the start and stores no message twice.

## In the log

`source_id` is the number at the end of the source's page address, such as `/sources/3`. No line has a mail address, a folder name, or the mail server's reply.

| `level` | `msg`                          | Fields besides `source_id`                                                    | When                                                                           |
| ------- | ------------------------------ | ----------------------------------------------------------------------------- | ------------------------------------------------------------------------------ |
| INFO    | `daily limit reached`          | `archived` and `next_sync_at`                                                 | A sync stopped at [Google's daily limit](google-mailboxes.md#the-daily-limit)  |
| WARN    | `sync failed`                  | `category`, `failed_attempts`, and `next_attempt_at` unless MailArkiv stopped | A sync failed                                                                  |
| WARN    | `password unreadable`          | `category`                                                                    | At the server's start or at a sync                                             |
| WARN    | `folder unavailable`           | `folder_id`, `category`                                                       | Each sync that can't open a folder                                             |
| WARN    | `message unavailable`          | `folder_id`, `category`                                                       | Each time the mail server doesn't return a message                             |
| WARN    | `message not archived`         | `folder_id`, `category`: `message_too_large` or `message_removed`             | Once for each message that will never be archived                              |
| ERROR   | `collected message not stored` | `category` and `error`, without `source_id`                                   | A message couldn't be stored. The `sync failed` line after it names the source |
