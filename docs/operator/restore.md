# Restore a backup

`mailarkiv restore` unpacks a [backup](backup.md) into a new data directory. Read this page when an archive is lost or damaged, to move it to another host, or to go back to an older version. It also lists what to do again after a restore, and how to test a backup.

Restore into a directory that doesn't exist yet, or an empty one, as the user that will run the server. It never replaces an archive: a directory that holds anything is refused.

```sh
sudo install -d -o mailarkiv -g mailarkiv -m 0700 /var/lib/mailarkiv-restored
sudo -u mailarkiv mailarkiv restore --data-dir /var/lib/mailarkiv-restored --input /srv/backup/mailarkiv-2026-12-21.tar
zstd -dc /srv/backup/mailarkiv.tar.zst | sudo -u mailarkiv mailarkiv restore --data-dir /var/lib/mailarkiv-restored --stdin
```

Into a new container volume, which starts empty and belongs to user 65532. Replace `VERSION` with the release you run:

```sh
docker volume create mailarkiv-restored
docker run --rm -i -v mailarkiv-restored:/data \
  ghcr.io/maltehedderich/mailarkiv:VERSION restore --data-dir /data --stdin < /srv/backup/mailarkiv.tar
```

Then start the server on it, with the key. In `compose.yaml`, name the new volume. On a host, move the restored directory to the path the service uses:

```sh
sudo systemctl stop mailarkiv
sudo mv /var/lib/mailarkiv /var/lib/mailarkiv-old
sudo mv /var/lib/mailarkiv-restored /var/lib/mailarkiv
sudo systemctl start mailarkiv
```

On a new host there is no old directory to move. Restore's report:

```text
Messages in catalog: 1200
Originals restored:  1198
Originals omitted:   2
Bytes written:       9812400 (9.8 MB)
Time taken:          1.8s

This backup omitted 2 originals. Start MailArkiv and run Check integrity on the Status screen to review them.
```

Restore exits 0 when it finished, 1 when it refused or stopped, and 2 on wrong arguments. It refuses before it creates or changes the directory when the input isn't a MailArkiv backup (a compressed file needs decompressing first) or comes from a newer MailArkiv. A backup that is cut short or changed stops the restore partway.

Restore into the same MailArkiv version as the backup, or a newer one. A backup from a newer version restores, but an older server then refuses to start on it, with `startup failed` and cause `catalog`.

## After a restore

Run [Check integrity](integrity.md) once the server is up. It lists each message whose original the backup omitted, by ID.

The restored archive holds what the catalog held at the backup's start:

- Messages captured after the backup aren't there. Collection resumes from the backup's position, so mail still in the mailboxes comes back at the next sync. Re-import uploads and archive files from that time. Mail that a mail server delivered over SMTP doesn't come back, because the server has handed it over.
- SMTP sources have the addresses they had at the backup. If you replaced one since then, the old address works again, so replace it again and enter the new one in the mail server.
- Messages deleted after the backup are back. Delete them again.
- Passwords are the ones the accounts had at the backup. Passwords set since then don't work.
- Accounts disabled since the backup are enabled again, and their passwords work. [Disable](accounts.md) each of them again, best before you start the server on the restored archive.
- Links to [an identity provider](identity-provider.md) are the ones from the backup. If the log then refuses someone with `linked_to_another_identity`, disable and enable their account.
- [The access log](access-log.md) ends at the backup. What was recorded after it is lost.
- Older backups keep deleted messages until your rotation removes them.

## An unfinished restore

Restore writes `.restore-in-progress` into the directory before anything else and removes it last. If a restore stops for any reason, including a crash or a power loss, the marker stays, and `serve`, `account`, `import`, and `backup` refuse the directory with "That data directory holds an unfinished restore. Remove it and restore again." `serve` logs `startup failed` with cause `storage`.

Don't remove only the marker: the directory may lack originals or the catalog. Remove the directory, or empty the volume, and run the restore again.

## A restore drill

Test your backups now and then by restoring one into a scratch directory and starting a second server on another port, without the key, so it collects nothing:

```sh
sudo -u mailarkiv mailarkiv restore --data-dir /srv/drill --input /srv/backup/mailarkiv-2026-12-21.tar
sudo -u mailarkiv mailarkiv serve --data-dir /srv/drill --listen 127.0.0.1:8081
```

Sign in with an SSH tunnel to port 8081, check the message count and a search, and run [Check integrity](integrity.md). Then stop the server and remove `/srv/drill`. In containers, restore into a scratch volume and run it with `-p 127.0.0.1:8081:8080` and no key secret.
