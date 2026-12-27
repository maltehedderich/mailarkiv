# Use your own SMTP certificate

MailArkiv receives mail over SMTP only on encrypted connections, with a certificate that it makes itself or with yours. Read this page when copies cross a network you don't control, or when the status screen says that your certificate wasn't loaded or expires soon.

Mail servers must connect with `STARTTLS` and TLS 1.2 or 1.3. MailArkiv refuses a delivery without encryption.

By default, MailArkiv makes a temporary certificate at each start. It encrypts the connection, and the settings for [Postfix](smtp-postfix.md) and [Exchange Server](smtp-exchange.md) accept it. It doesn't prove who answers, so someone who can redirect the connection can take the copies.

If the copies cross a network you don't control, use your own certificate:

1. Get one for the host name that the mail server connects to, such as `mail.archive.example.test`, from an authority that the mail server trusts. Have it renewed automatically, for example by Certbot.
2. Name its two PEM files. `--smtp-cert` is the certificate followed by its chain, and `--smtp-key` its private key:

   ```sh
   --smtp-cert /etc/mailarkiv/smtp/fullchain.pem --smtp-key /etc/mailarkiv/smtp/privkey.pem
   ```

3. Have [Postfix](smtp-postfix.md) or [Exchange Server](smtp-exchange.md) check it. Unless they do, your own certificate protects no better than the temporary one.

What to know about the files:

- **Permissions:** the server's user must be able to read both: `mailarkiv` with the systemd unit, 65532 in the container. Nobody else should be able to read the key.
- **Renewal:** MailArkiv looks at both files at each connection and picks up new ones without a restart. While they can't be used, for example because only one has been replaced, it keeps the earlier certificate, logs `certificate not loaded`, and shows **Certificate not loaded** on the status screen. At startup there's no earlier one, so the server exits with cause `smtp_certificate`.
- **Expiry:** the status screen shows **Certificate expires soon** when less than a quarter of the certificate's lifetime is left, and never more than 30 days ahead. Certbot renews earlier than that, so look for a renewal or a copy that failed. An expired certificate stays in use, and only mail servers that check it stop delivering.
- **Certbot:** it can't use port 25 to prove that the host name is yours. Use a [DNS plugin](https://eff-certbot.readthedocs.io/en/stable/using.html#dns-plugins), which works without any open port, or port 80. Only root can read its `live` and `archive` directories, so copy each renewed certificate with a [deploy hook](https://eff-certbot.readthedocs.io/en/stable/using.html#renewing-certificates). Save this as `/etc/letsencrypt/renewal-hooks/deploy/mailarkiv` and make it executable:

  ```sh
  #!/bin/sh
  set -e
  [ "$RENEWED_LINEAGE" = /etc/letsencrypt/live/mail.archive.example.test ] || exit 0
  install -d -o mailarkiv -g mailarkiv -m 0700 /etc/mailarkiv/smtp
  install -o mailarkiv -g mailarkiv -m 0400 \
    "$RENEWED_LINEAGE/fullchain.pem" "$RENEWED_LINEAGE/privkey.pem" /etc/mailarkiv/smtp/
  ```

  Run it once by hand for the certificate you have: `sudo RENEWED_LINEAGE=/etc/letsencrypt/live/mail.archive.example.test /etc/letsencrypt/renewal-hooks/deploy/mailarkiv`. For the container, write `65532` instead of `mailarkiv` after `-o` and `-g`.

**In a container, mount the directory that holds the files,** never the files themselves. A file mounted alone, as the shipped Compose file mounts the key, keeps its old content after a renewal replaces it on the host, and MailArkiv can't notice. If the files are symbolic links, as in Certbot's `live` directory, mount the directories they lead to as well. With the copies from the hook, `compose.override.yaml` becomes:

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
