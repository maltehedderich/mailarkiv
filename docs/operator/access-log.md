# Keep an access log

**Enterprise edition.** MailArkiv can record who opened, searched, downloaded, exported, or deleted mail, and show that to every administrator. Read this page to turn the access log on, to find out what a person did or who saw a message, or when MailArkiv refuses a request because it can't record it. The access log came after release 2026.12.9.

[Access log records](access-log-records.md) lists every action it records, what it leaves out, and every column of its CSV file.

## Before you turn it on

- **It shows what your colleagues do.** Everyone with an account can read the whole log. In many places you have to tell people first, or agree on it with a works council.
- **MailArkiv refuses what it can't record.** It saves the record before it shows, sends, or deletes anything. If the disk is full, nobody can open mail until you free some space.
- **It takes space in the catalog,** about 100 MB for a million records. An export or deletion adds a little for each message in it. Backups grow by the same amount.
- **It isn't tamper-proof.** Whoever can write to the data directory can change the records, like [the rest of the archive](security.md).

## Turn it on

You need the [enterprise edition's image](identity-provider.md) and a license file, here `mailarkiv.license`. If you already sign in through an identity provider, you have both, so only add the line with `MAILARKIV_ACCESS_LOG_DAYS` in step 2 and go on with step 4.

1. **Save the license on the server,** readable only by the container's user:

   ```sh
   sudo install -o 65532 -g 65532 -m 0400 mailarkiv.license /etc/mailarkiv/mailarkiv.license
   ```

2. **Add the settings.** Put this in a file `compose.override.yaml` beside `compose.yaml`. If you already have such a file, add these lines to it. The number says how many days a record stays, from 1 to 3650:

   ```yaml
   services:
     mailarkiv:
       environment:
         MAILARKIV_LICENSE_FILE: /run/secrets/mailarkiv_license
         MAILARKIV_ACCESS_LOG_DAYS: "365"
       secrets:
         - mailarkiv_license

   secrets:
     mailarkiv_license:
       file: /etc/mailarkiv/mailarkiv.license
   ```

3. **Change the image.** In `compose.yaml`, replace the `image` line. `VERSION` must be newer than 2026.12.9. If that's newer than the version you run now, it's also [an upgrade](upgrade.md):

   ```yaml
   image: ghcr.io/maltehedderich/mailarkiv-enterprise:VERSION
   ```

4. **Start the server** and look for the `access log` line:

   ```sh
   docker compose up -d
   docker compose logs mailarkiv
   ```

   ```text
   {"time":"2027-01-04T08:00:00.123456789Z","level":"INFO","msg":"access log","state":"on","days":365}
   ```

5. **Open MailArkiv.** The menu now has **Access log**. Its oldest record is "Recording turned on", because it has nothing from before that.

If the line has another `state`, its `reason` says why:

| `state`  | `reason`           | What it means                                                                                                                              |
| -------- | ------------------ | ------------------------------------------------------------------------------------------------------------------------------------------ |
| `off`    | `license_none`     | `MAILARKIV_LICENSE_FILE` isn't set. Nothing is recorded                                                                                    |
| `off`    | `license_rejected` | The license file can't be used, and [the `license` line](enterprise-license.md#put-the-new-license-in-place) says why. Nothing is recorded |
| `closed` | `license_expired`  | The license has ended. MailArkiv records, but [nobody can read the log](#when-the-license-ends)                                            |

If there is no `access log` line, the version is 2026.12.9 or older, or `MAILARKIV_ACCESS_LOG_DAYS` didn't reach the server. If the server doesn't start and logs `"cause":"access_log"`, the number is wrong.

## Find out what a person did

Open **Access log** and choose the person under **Person**. To narrow it further, add an **Action**, or a first and last day under **Date**, in your own time zone. The newest record is at the top, and pointing at a time shows its seconds and time zone.

This leaves out what an [account command](accounts.md#use-the-account-commands) did to their account. To find that, choose the action, such as "Disabled an account". The log then says "Command on the server" in place of a person.

## Find out who saw a message

Open the message, then its **History**, and follow **Who opened it**. The log then shows everything that was done with that message, also when it was one of many in an export.

A deleted message can't be opened, so type its number under **Message**. If you don't know the number, choose "Deleted messages" under **Action**. When several were deleted at once, only the [CSV file](#download-it-as-a-csv-file) names each of them.

The log has no subjects, so it can't tell you which of those numbers was the message you mean. A backup from before the deletion can: [restore it beside the server](restore.md#a-restore-drill), search for the message, and open it. Its number is in the address, as in `/?open=17`. The [manifest](export-file.md#manifestjson) of an earlier export has it too, as `message_id`.

The filters are part of the page's address, so you can keep a link to what you found. The link has no mail addresses in it.

## Download it as a CSV file

**Download CSV** saves every record that matches the filters, not only those on the page. The times in it are UTC. The download is recorded too, but isn't in the file itself.

An export or deletion of several messages takes one row for each message, all with the same `record_id`.

If Excel puts everything into one column, it expects semicolons, as with German settings. Import the file under **Data → From Text/CSV** instead of opening it with a double-click.

## When the license ends

After the license's last day, nobody can read or download the log. **Access log** says "The access log is closed, because the license has ended." MailArkiv still records, so nothing is missing once you've [renewed the license](enterprise-license.md#put-the-new-license-in-place).

If the server starts without a license, or with a file it can't use, it records nothing until you fix that and restart it. The log then shows the gap, from "Recording turned off" to "Recording turned on".

## When MailArkiv refuses a request

If MailArkiv can't save a record, it refuses the request and says so, as in "This message can't be shown, because MailArkiv couldn't record that you opened it." Nothing was shown, sent, or changed.

[The server log](logs.md#the-access-log) then has a `request failed` line, whose `error` usually starts with `record the access`. A full disk says `database or disk is full` there. `df -h /var/lib/docker` shows how full the disk with Docker's volumes is. Free some space outside MailArkiv's data directory, such as old backups that you also have elsewhere, and try again. The server needs no restart.

## Change how long records stay

Change `MAILARKIV_ACCESS_LOG_DAYS` and run `docker compose up -d`. The server removes records that are too old when it starts, and then once a day. After that, only [a backup](backup.md) still has them.

Each deletion of a message also leaves [a record of its own](delete.md#audit) in the catalog, in both editions. That one stays for good.

Backups hold the access log too. After a [restore](restore.md#after-a-restore), it ends where the backup was made.

## Turn it off

Remove the line with `MAILARKIV_ACCESS_LOG_DAYS`, and run `docker compose up -d`. **Access log** disappears from the menu. Going back to [the public edition](identity-provider.md#go-back-to-the-public-edition) does the same. Either way, the log gets a last record, "Recording turned off".

The records so far stay in the catalog, where nobody sees them and nothing removes them. If you turn the log on again, they're back, apart from those that are too old by then.

If they have to go, set `MAILARKIV_ACCESS_LOG_DAYS` to `"1"` and run `docker compose up -d` before you turn the log off. That removes every record older than a day. MailArkiv can't remove the newest ones or those in backups.
