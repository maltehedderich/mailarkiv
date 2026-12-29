# Connect Postfix

This page sets up Postfix to send MailArkiv a copy of every message it handles, incoming and outgoing. Read it after you have [added Postfix as a source](smtp.md#add-the-mail-server), or when Postfix logs `Encryption is required` or keeps copies in its queue.

Replace `ADDRESS` with the address from the source's page, and `192.0.2.20` with MailArkiv's IP address or host name. Keep the brackets, which stop Postfix from looking up a mail exchanger. Add this line to `/etc/postfix/transport`:

```text
archive.example.test  smtp:[192.0.2.20]:25
```

Then run:

```sh
sudo postmap hash:/etc/postfix/transport
sudo postconf -e 'transport_maps = hash:/etc/postfix/transport'
sudo postconf -e 'smtp_tls_security_level = may'
sudo postconf -e 'always_bcc = ADDRESS@archive.example.test'
sudo postfix reload
```

- **Earlier settings:** look at `postconf transport_maps smtp_tls_security_level always_bcc` first, because these commands replace them. If you have a transport table, add the line there. If `postconf -m` doesn't list `hash`, use `lmdb` instead.
- **Encryption:** Postfix before 3.11 [doesn't encrypt by default](https://www.postfix.org/postconf.5.html#smtp_tls_security_level), and MailArkiv then refuses every copy with `Encryption is required`. Some packages, such as Ubuntu's, set `may` themselves. `may` encrypts wherever the other side can. To set it for MailArkiv alone, use a [policy table](https://www.postfix.org/postconf.5.html#smtp_tls_policy_maps) instead. Its key is the destination exactly as in the transport table:

  ```text
  [192.0.2.20]:25  encrypt
  ```

  Save that line as `/etc/postfix/tls_policy`, run `sudo postmap hash:/etc/postfix/tls_policy`, and set `smtp_tls_policy_maps = hash:/etc/postfix/tls_policy`.

- **Checking the certificate:** once MailArkiv uses [your own certificate](smtp-certificate.md), put its host name in the transport table instead of the IP address. Replace `smtp.archive.example.test` with that name in both tables:

  ```text
  archive.example.test  smtp:[smtp.archive.example.test]:25
  ```

  Postfix checks the certificate only if a policy table asks for it. Without one, it sends the copies unchecked. Put this line in `/etc/postfix/tls_policy`, with [`secure`](https://www.postfix.org/TLS_README.html#client_tls_secure):

  ```text
  [smtp.archive.example.test]:25  secure
  ```

  Then load both tables, name the authorities that Postfix trusts, and have it log each encrypted connection. The `smtp_tls_CAfile` here is the one on Debian and Ubuntu. For an authority of your own, name the file with its root certificate:

  ```sh
  sudo postmap hash:/etc/postfix/transport hash:/etc/postfix/tls_policy
  sudo postconf -e 'smtp_tls_policy_maps = hash:/etc/postfix/tls_policy'
  sudo postconf -e 'smtp_tls_CAfile = /etc/ssl/certs/ca-certificates.crt'
  sudo postconf -e 'smtp_tls_loglevel = 1'
  sudo postfix reload
  ```

  Send yourself a message. Postfix's log must then say `Verified TLS connection established to` your host name. If it says `Trusted` or `Untrusted` there and the copy arrives all the same, Postfix didn't use the policy table. If the check fails, the copies wait in the queue, and `postqueue -p` shows `Server certificate not verified`. MailArkiv can't tell that Postfix hung up for this reason, so there the source only turns [quiet](smtp-outages.md) after 24 hours.

- **Content filters:** a filter that hands mail back to Postfix makes it copy each message twice, and both copies are archived. Set [`receive_override_options = no_address_mappings`](https://www.postfix.org/postconf.5.html#receive_override_options) on the service that takes mail before the filter.

**What a plain copy holds:** the message with the recipients its own headers name. The history adds the envelope sender. Bcc recipients and the members of a mailing list are only in [journal reports](journal-reports.md).

**Large messages:** MailArkiv takes up to 150,000,000 bytes per message, far more than Postfix's default `message_size_limit` of 10,240,000 bytes. If you raise that setting, keep it at 150,000,000 or below. Postfix drops a copy that is too large for MailArkiv, and only its own log shows it, as `status=bounced` with `size limit`.

## A mail relay in front

If the sender can't reach MailArkiv directly, a relay such as Postfix can take its mail and pass it on. Add the relay as the source. Two duties then move to the relay:

- **Check who sends to it.** MailArkiv sees only the relay's network. If the relay takes mail for the archive's domain from anyone, anyone who learns the address can put mail into the archive.
- **Keep the mail safe.** The relay answers before MailArkiv has the message. Until it passes the message on, its queue holds the only copy.

The relay adds a `Received` header, so the stored bytes are the relay's copy. In a journal report, the header goes on the report, and the message inside doesn't change.
