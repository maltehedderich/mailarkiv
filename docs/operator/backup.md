# Back up the archive

`mailarkiv backup` writes the whole archive to one tar file while the server keeps running. This page has the commands for a host and the container, a script for regular backups, and what each exit code means. Set up backups before you rely on the archive, and make one before every [upgrade](upgrade.md).

The file holds every original the catalog lists, checked against its hash, and a copy of the catalog. [`mailarkiv restore`](restore.md) unpacks it into a new or empty data directory and checks every byte before the directory can be used. [ADR 0018](../adr/0018-backup-archive-format.md) describes the format.

A backup leaves out:

- **The search index.** A restored server builds a new one at its start, and search answers once it's built.
- **Sessions and sign-in lockouts.** Everyone signs in again after a restore.
- **The IMAP password key.** Back up the key file apart from the archive backups, and keep the two apart: anyone who holds both can read the saved IMAP passwords and open the Google mailboxes. Without the key, a restored archive collects nothing until each source's password is saved again, or for a Google mailbox, until you enter the Google client again and [the owner has signed in again](google-mailboxes.md#connect-a-mailbox-again).

A backup contains the secret address of every [SMTP source](smtp.md#add-the-mail-server) in readable form. Anyone who can read it and connect from an allowed network can put mail into the archive. If a backup gets into the wrong hands, replace the addresses.

MailArkiv doesn't compress or encrypt backups. Pipe `--stdout` through tools you trust, and encrypt the disks that hold backups if you need that.

## Backing up

Run it as the user that owns the data directory, as for [the account commands](accounts.md):

```sh
sudo -u mailarkiv mailarkiv backup --data-dir /var/lib/mailarkiv --output /srv/backup/mailarkiv-2026-12-21.tar
```

- **`--output PATH`:** a new file, created with mode 0600. An existing path, even a dangling symbolic link, is refused, and so is a path inside the data directory.
- **`--stdout`:** writes the backup to standard output, for a pipe. The report goes to standard error.

```sh
sudo -u mailarkiv mailarkiv backup --data-dir /var/lib/mailarkiv --stdout | zstd > /srv/backup/mailarkiv.tar.zst
sudo -u mailarkiv mailarkiv backup --data-dir /var/lib/mailarkiv --stdout | age -r age1... > /srv/backup/mailarkiv.tar.age
sudo -u mailarkiv mailarkiv backup --data-dir /var/lib/mailarkiv --stdout | ssh backup@backuphost 'cat > mailarkiv.tar'
```

In the container, run it in the server's container with `--stdout`. `-T` keeps Compose from adding a terminal, which would change the bytes:

```sh
docker compose exec -T mailarkiv mailarkiv backup --data-dir /data --stdout > /srv/backup/mailarkiv.tar
```

The backup reads a copy of the catalog taken at its start, which it keeps in `tmp/` until it ends. The server keeps importing, collecting, and deleting meanwhile, and what it stores after that start isn't in the backup. Leave room in the data directory for the copy: about the size of `catalog.db`.

## The report

```text
Messages in catalog: 1200
Originals backed up: 1198
Originals omitted:   2
Bytes written:       9842176 (9.8 MB)
Time taken:          1.4s

Omitted originals (showing 2 of 2):
  message 42: deleted during backup
  message 91: damaged
```

An original is omitted when it can't be backed up as it was captured:

- **missing:** its file is gone.
- **damaged:** its bytes no longer match their hash, or it can't be read.
- **deleted during backup:** someone deleted the message after the backup's start.

If `blobs/` itself is gone, as when its disk drops out, the backup stops instead of omitting every original.

The list shows the first 1,000, then `... and <N> more omitted originals.` A restored archive still lists the message of an omitted original, without the original.

Every 10 seconds, standard error gets a progress line: `So far: 600 of 1200 originals backed up, 0 omitted (4.9 MB).`

## Exit codes

| Code | Meaning                                                                                |
| ---- | -------------------------------------------------------------------------------------- |
| 0    | The backup finished, with every original.                                              |
| 3    | The backup finished and restores, but it omitted originals. Review the list.           |
| 1    | Refused before writing, or stopped: there's no usable backup. Standard error says why. |
| 2    | Wrong arguments. Standard error shows the usage.                                       |

A script keeps the file on 0 and 3, and alerts someone on 3. The time in the name gives each run its own file, so a failed run never removes an earlier backup:

```sh
#!/bin/sh
out=/srv/backup/mailarkiv-$(date +%F-%H%M%S).tar
sudo -u mailarkiv mailarkiv backup --data-dir /var/lib/mailarkiv --output "$out"
case $? in
  0) ;;
  3) echo "MailArkiv backup omitted originals; see the report" >&2; exit 3 ;;
  *) rm -f "$out"; exit 1 ;;
esac
```

Run from a systemd timer, exit 3 marks the service failed, which is right if your monitoring watches failed units: someone should read the omitted list. `SuccessExitStatus=3` would hide it.

A backup stopped by a full disk, a closed pipe, Ctrl-C, SIGTERM, or a crash lacks its last entry, and restore refuses it. A finished backup ends with `backup-complete.json`:

```sh
tar -tf mailarkiv.tar | tail -1
```

Each original sits at `blobs/ab/cd/<hash>`, so `tar` extracts one without MailArkiv:

```sh
tar -xf mailarkiv.tar blobs/3a/c4/3ac4574181e9b8c40ad98316a789b9ec793d71ab1dae368f393fa2e325f1c9f8
```
