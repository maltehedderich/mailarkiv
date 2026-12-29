# Use your own SMTP certificate

MailArkiv receives mail over SMTP only on encrypted connections, with a certificate that it makes itself or with yours. Read this page when copies cross a network you don't control and you want a certificate from Let's Encrypt or another authority, or when the status screen says that your certificate wasn't loaded or expires soon.

Mail servers must connect with `STARTTLS` and TLS 1.2 or 1.3. MailArkiv refuses a delivery without encryption.

By default, MailArkiv makes a temporary certificate at each start. It encrypts the connection, and the settings for [Postfix](smtp-postfix.md) and [Exchange Server](smtp-exchange.md) accept it. It doesn't prove who answers, so someone who can redirect the connection can take the copies.

If the copies cross a network you don't control, use your own certificate:

1. Get one for the host name that the mail server connects to, from an authority that the mail server trusts. [Certbot](#get-a-certificate-with-certbot) gets one from Let's Encrypt and renews it.
2. Add its two PEM files to the `serve` command that [turned intake on](smtp.md#turn-intake-on). `--smtp-cert` is the certificate followed by its chain, and `--smtp-key` its private key:

   ```sh
   --smtp-cert /etc/mailarkiv/smtp/fullchain.pem --smtp-key /etc/mailarkiv/smtp/privkey.pem
   ```

   In a container, [mount their directory](#mount-the-files-in-a-container) and use the paths inside the container.

3. Restart MailArkiv with `sudo systemctl restart mailarkiv`, or with `docker compose up -d` in a container. The startup log then has a line `smtp listening` with `certificate` set to `files`. If the server exits with cause `smtp_certificate` instead, the line's `error` says what is wrong with the files.
4. Have [Postfix](smtp-postfix.md) or [Exchange Server](smtp-exchange.md) check the certificate. Unless they do, your own protects no better than the temporary one.

## Get a certificate with Certbot

Run these steps on the host that runs MailArkiv, also when MailArkiv runs in a container.

**Replace `smtp.archive.example.test` with your own host name each time it appears below.** It's an example, and no authority issues a certificate for it. It's in the DNS record, in the script, and in several commands.

You need:

- **[Certbot](https://certbot.eff.org/instructions)** on the host.
- **A domain of your own** whose DNS records you can change.
- **Port 80 open to the internet,** now and for every renewal. Let's Encrypt connects to it to check that the host name is yours, and can't use port 25 for that. If the internet can't reach the host, use one of Certbot's [DNS plugins](https://eff-certbot.readthedocs.io/en/stable/using.html#dns-plugins) in step 2 instead. They need no open port.

1. Choose the host name. If the [web interface](https.md) has one that is in public DNS and leads to this host, you can use that one. Otherwise add an `A` record at your DNS provider, which leads from the new name to this host's public IPv4 address. Replace both the name and the address:

   ```text
   smtp.archive.example.test.  A  192.0.2.20
   ```

   Add an `AAAA` record only if the host also answers on that IPv6 address, because Let's Encrypt [tries IPv6 first](https://letsencrypt.org/docs/ipv6-support/). You need no `MX` record, because you tell the mail server where to deliver. The made-up domain of the [secret address](smtp.md#add-the-mail-server) needs no record at all. Only [Microsoft 365](smtp-microsoft-365.md#point-the-domain-to-mailarkiv) needs both.

   Then look the name up from another machine:

   ```sh
   dig +short smtp.archive.example.test
   ```

   It must print the address from your record. If it prints nothing, wait a few minutes and try again, because a new record can take a while to show up.

2. Get the certificate:

   ```sh
   sudo certbot certonly --standalone -d smtp.archive.example.test
   ```

   If it says `Could not bind TCP port 80`, another program uses that port. If that's nginx, have Certbot answer through it. With Debian's or Ubuntu's Certbot, this needs the package `python3-certbot-nginx`:

   ```sh
   sudo certbot certonly --nginx -d smtp.archive.example.test
   ```

   When it worked, Certbot prints `Successfully received certificate` and where it saved the files.

3. Only root can read Certbot's directories, so a script has to copy the files for MailArkiv. Save this one as `/etc/letsencrypt/renewal-hooks/deploy/mailarkiv`. **Put your own host name in the `host=` line.** If MailArkiv runs in a container, also change the `owner=` line to `owner=65532`:

   ```sh
   #!/bin/sh
   set -e
   # Replace this example with your own host name:
   host=smtp.archive.example.test
   # In a container, use 65532:
   owner=mailarkiv

   [ "$RENEWED_LINEAGE" = "/etc/letsencrypt/live/$host" ] || exit 0
   install -d -o "$owner" -g "$owner" -m 0700 /etc/mailarkiv/smtp
   install -o "$owner" -g "$owner" -m 0400 \
     "$RENEWED_LINEAGE/fullchain.pem" "$RENEWED_LINEAGE/privkey.pem" /etc/mailarkiv/smtp/
   ```

4. Make it executable, and run it once for the certificate you just got. Certbot runs it after each renewal:

   ```sh
   sudo chmod +x /etc/letsencrypt/renewal-hooks/deploy/mailarkiv
   sudo RENEWED_LINEAGE=/etc/letsencrypt/live/smtp.archive.example.test /etc/letsencrypt/renewal-hooks/deploy/mailarkiv
   ```

5. Check that both files are there:

   ```sh
   sudo ls -l /etc/mailarkiv/smtp
   ```

   It must list `fullchain.pem` and `privkey.pem`. If it says `cannot access` instead, the script copied nothing, because the host name in its `host=` line isn't the one in the command from step 4. If the script itself said `cannot stat`, that name isn't the one of the certificate's directory. `sudo certbot certificates` shows the directory. Use its name in both places.

6. Check that Certbot can renew the certificate:

   ```sh
   sudo certbot renew --dry-run
   ```

   Most Certbot packages come with a timer that renews certificates, and the script then copies the new files. `systemctl list-timers` must show one with `certbot` in its name. If it doesn't, [set up the renewal](https://eff-certbot.readthedocs.io/en/stable/using.html#setting-up-automated-renewal).

Then go on with step 2 at the top of this page.

## Permissions, renewal, and expiry

- **Permissions:** the server's user must be able to read both files: `mailarkiv` with the systemd unit, 65532 in the container. Nobody else should be able to read the key.
- **Renewal:** MailArkiv looks at both files at each connection and picks up new ones without a restart. While they can't be used, for example because only one has been replaced, it keeps the earlier certificate, logs `certificate not loaded`, and shows **Certificate not loaded** on the status screen. At startup there's no earlier one, so the server exits with cause `smtp_certificate`.
- **Expiry:** the status screen shows **Certificate expires soon** when less than a quarter of the certificate's lifetime is left, and never more than 30 days ahead. Certbot renews earlier than that, so look for a renewal or a copy that failed. An expired certificate stays in use, and only mail servers that check it stop delivering.

## Mount the files in a container

**Mount the directory that holds the files,** never the files themselves. A file mounted alone, as the shipped Compose file mounts the key, keeps its old content after a renewal replaces it on the host, and MailArkiv can't notice. If the files are symbolic links, as in Certbot's `live` directory, mount the directories they lead to as well. With the copies from Certbot's script, `compose.override.yaml` becomes:

```yaml
services:
  mailarkiv:
    command:
      - serve
      - --data-dir=/data
      - --listen=:8080
      - --smtp-listen=:2525
      - --smtp-cert=/smtp/fullchain.pem
      - --smtp-key=/smtp/privkey.pem
    ports:
      - "25:2525"
    volumes:
      - /etc/mailarkiv/smtp:/smtp:ro
```
