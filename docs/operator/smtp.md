# Receive mail over SMTP

A mail server can send MailArkiv a copy of every message it handles, so no mailbox has to hold those copies. This page covers turning SMTP intake on, adding the mail server as a source, and changing its secret address. Start here before you set up Postfix, Exchange Server, or Microsoft 365.

For Microsoft 365, turn intake on and then follow [Connect Microsoft 365](smtp-microsoft-365.md), which has the other steps in its own order. For Postfix and Exchange Server, it takes five steps:

1. [Turn intake on](#turn-intake-on), and set up [a certificate](smtp-certificate.md) if the copies cross a network you don't control.
2. [Add the mail server](#add-the-mail-server) as a source. MailArkiv makes up a secret address for it.
3. Have the mail server send its copies there. See [Postfix](smtp-postfix.md) and [Exchange Server](smtp-exchange.md).
4. Send yourself a message, and look for it in **Messages**. If it doesn't arrive, look at [the source's page](#wait-for-the-first-delivery), at **Problems** and **SMTP intake** on [the status screen](status.md), then at the mail server's queue and log.
5. Read [Avoid losing mail in an outage](smtp-outages.md). With Exchange Server, you need one more mailbox.

**[Collecting over IMAP](imap.md) is simpler** if a mailbox already receives the copies or reports, or if your mail server can't reach MailArkiv. It needs no open port, and mail waits in the mailbox while MailArkiv is down. See [Collecting from a journal mailbox](journal-reports.md#collecting-from-a-journal-mailbox).

## Turn intake on

MailArkiv listens for mail only when `serve` has `--smtp-listen` with an address and port. Without it, no SMTP port opens. Mail servers added earlier then stay listed, and none can be added. SMTP needs no [key file](key.md), but the shipped systemd unit and Compose file name one, and the server doesn't start when that file is missing.

**With the systemd unit,** put this in a [drop-in](linux-service.md#changing-the-service) and restart the service. Port 25 is reserved for programs with the capability in the second line. If you run without a key, leave out `--key-file` and its path:

```ini
[Service]
AmbientCapabilities=CAP_NET_BIND_SERVICE
ExecStart=
ExecStart=/usr/local/bin/mailarkiv serve --data-dir /var/lib/mailarkiv --key-file /etc/mailarkiv/mailarkiv.key --smtp-listen :25
```

If a mail server already uses port 25 on this host, choose another port, such as `:2525`, and leave out the `AmbientCapabilities` line. Exchange Online can only use port 25, so for Microsoft 365 use a host where it's free.

**With the shipped Compose file,** put this in a file `compose.override.yaml` beside `compose.yaml`, and run `docker compose up -d`. Compose reads both files. Your `command` replaces the image's, so this one repeats it and adds the last line. Your `ports` and `volumes` are added to the shipped ones:

```yaml
services:
  mailarkiv:
    command:
      - serve
      - --data-dir=/data
      - --listen=:8080
      - --smtp-listen=:2525
    ports:
      - "25:2525"
```

The startup log then has a line `smtp listening` with the address in `addr`. MailArkiv turns away every network that no source allows, before it reads anything from it. Open the port in your firewall for your mail servers only, all the same. For Microsoft 365, open it to everyone at first: [its steps](smtp-microsoft-365.md#point-the-domain-to-mailarkiv) test the port from outside, and then limit it.

## Add the mail server

Open **Sources → Add a mail server**. If that button is missing, [turn intake on](#turn-intake-on) first. Enter:

- **Name:** what the source list and each message's history call it.
- **Networks:** the IP addresses the mail server connects from, one per line. A line can also be a range, such as `192.0.2.0/24` or `2001:db8::/64`. For a single address, leave out the slash: MailArkiv saves `10.0.0.5/24` as `10.0.0.0/24`, which allows 256 addresses. After 2026.12.10, the form says so above **Save**. In a container, first check that MailArkiv [sees the real addresses](#real-addresses-in-a-container).
- **Sends journal reports:** check it for a server that wraps every message in a [journal report](journal-reports.md): Exchange Server, Exchange Online, or AWS WorkMail. Leave it off for Postfix or Google Workspace, which send plain copies. MailArkiv trusts what a report from a marked source says, so check it only if nobody else can send through the networks you allow. Microsoft 365 is the exception: all its customers share the same networks, and the secret address keeps the others out.

The page that opens shows the address MailArkiv made up, without a domain. Add an `@` and a domain that you use for nothing else, such as `archive.example.test`. The domain needs no DNS record, because you tell the mail server where to deliver. Only [Microsoft 365](smtp-microsoft-365.md#point-the-domain-to-mailarkiv) needs one.

Keep the address secret. Together with the allowed networks, it decides who can put mail into the archive. A journal report can name it in its `To` header, so it can also be in downloads and exports of the reports.

## Wait for the first delivery

Until the first message arrives, the source's page says **No delivery yet** and when it was added, or **Quiet** after 24 hours. Releases up to 2026.12.10 say **Nothing delivered yet**. In releases after 2026.12.9, the page shows the first delivery without a reload.

While it waits, **Refused deliveries** on the same page lists why MailArkiv refused a delivery from an allowed network, such as **Unknown address** or **No encryption**, with the latest time and what to do. MailArkiv often can't tell which mail server a refused delivery came from, so every waiting source shows those, and another mail server may be the cause. A reason stays listed after you fix it, until the first delivery or a restart. Compare its time with the time of your change.

If nothing is listed, look at **Connections turned away** on [the status screen](status.md). If **Latest from** is your mail server's address, add it to the source's networks. It shows only the latest connection, which can be a scanner's, so look right after your mail server has tried. Otherwise, search [the log](logs.md) for `delivery refused`, because a few reasons are only there, and look at the mail server's own queue and log.

## Real addresses in a container

MailArkiv allows networks by the address a connection comes from. Some container setups replace it with the address of Docker's gateway, such as `172.18.0.1`: [rootless Docker](https://docs.docker.com/engine/security/rootless/troubleshoot/#docker-run--p-does-not-propagate-source-ip-addresses), and [IPv6 connections](https://docs.docker.com/engine/network/port-publishing/) to a network that has only IPv4.

Check it before you add the source. Connect from the mail server to MailArkiv's port:

```sh
nc 192.0.2.20 25
```

The answer is `421 4.7.1 Not accepted from this network. Try again later.` Then open the status screen. Under **SMTP intake**, **Latest from** must be the mail server's own address.

If it's the gateway's address, don't allow that one. Every connection from anywhere would seem to come from it, so the source would be open to everyone who learns its address. Fix the container's network first, or use the [systemd unit](linux-service.md#install-a-release-without-containers).

## Changing the address

**Replace address** on the source's page makes up a new address at once and stops accepting the old one. Use it when the old one has leaked. The mail server's copies are refused until you enter the new address there, and copies already queued for the old one are refused until the mail server gives up on them.

To change the address without a gap:

1. Add a second source with the same networks and the same **Sends journal reports** setting.
2. Enter its address in the mail server.
3. Wait until nothing is queued for the old address. In Postfix, `postqueue -p` lists it.
4. Remove the first source. Its messages and their history stay.
