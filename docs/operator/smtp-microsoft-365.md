# Connect Microsoft 365

This page has Exchange Online send MailArkiv a [journal report](journal-reports.md) about every message, straight over SMTP. Read it to archive new mail from Microsoft 365, or when its reports don't arrive. You create two DNS records and a source, and run a few commands in Exchange Online PowerShell.

Releases after 2026.12.9 show these steps in MailArkiv too. To follow them there, [turn intake on](smtp.md#turn-intake-on), open **Sources → Add a mail server**, choose **Fill in for Microsoft 365**, and save. The source's page then has all the other steps. Enter your domain in the first one, and the commands contain it and the source's address.

Exchange Online delivered reports this way from a real tenant on 2026-12-29, most of them within seconds. The reports cover mail from the day you create the rule. For older mail, and for a server that Exchange Online can't reach, see [Microsoft 365](bring-mail-in.md#microsoft-365).

## What you need

- **SMTP intake on port 25,** reachable from the internet. Exchange Online can't use another port. See [Turn intake on](smtp.md#turn-intake-on).
- **A domain that you use for nothing else,** such as `archive.example.test`, and access to its DNS. Don't add it to Microsoft 365: Exchange Online keeps mail for its own domains instead of sending it out.
- **A mailbox outside Microsoft 365** for reports that can't be delivered, on a server that doesn't depend on MailArkiv. Use it for nothing else, because Microsoft [doesn't journal](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/journaling) messages that people send to it.
- **An account with compliance admin permissions,** to sign in to [Exchange Online PowerShell](https://learn.microsoft.com/en-us/powershell/exchange/connect-to-exchange-online-powershell). Journaling is part of [every plan that Microsoft lists](https://learn.microsoft.com/en-us/office365/servicedescriptions/exchange-online-service-description/exchange-online-service-description).

## Point the domain to MailArkiv

Give MailArkiv's host a name, and make it the mail server of the domain. Replace both names, and `192.0.2.20` with the host's public address:

```text
smtp.archive.example.test.  A   192.0.2.20
archive.example.test.       MX  10 smtp.archive.example.test.
```

- **IPv6:** add an `AAAA` record only if MailArkiv sees the real IPv6 addresses. [In a container](smtp.md#real-addresses-in-a-container) it may not.
- **Certificate:** Exchange Online accepts the temporary certificate that MailArkiv makes. Nothing in this setup has it check a certificate, so [your own](smtp-certificate.md) protects no better here. Publish no `TLSA` record and no MTA-STS policy for the domain, because both tell a sender to check.

Open port 25 in your firewall to everyone for now. MailArkiv turns away every network that no source allows. Then connect from a machine outside your network:

```sh
nc smtp.archive.example.test 25
```

The answer is `421 4.7.1 Not accepted from this network. Try again later.` If there's none, a firewall or your hosting provider blocks port 25, or the name doesn't lead to MailArkiv yet.

**In a container,** also open the status screen. Under **SMTP intake**, **Latest from** must be the address of the machine that you connected from. If it's the address of Docker's gateway, fix [the container's network](smtp.md#real-addresses-in-a-container) before you go on.

## Add the source

This lists the networks that Microsoft uses for port 25:

```sh
curl -sS "https://endpoints.office.com/endpoints/worldwide?ServiceAreas=Exchange&clientrequestid=$(uuidgen)" |
  jq -r '.[] | select(.tcpPorts == "25") | .ips[]'
```

On 2026-12-29 these were:

```text
40.92.0.0/15
40.107.0.0/16
52.100.0.0/14
104.47.0.0/17
2a01:111:f400::/48
2a01:111:f403::/48
```

[Add a mail server](smtp.md#add-the-mail-server) with these networks, and check **Sends journal reports**. In releases after 2026.12.9, **Fill in for Microsoft 365** does both, with the networks that Microsoft listed on 2026-12-30. Then limit port 25 in your firewall to the same networks. Microsoft [announces changes 30 days ahead](https://learn.microsoft.com/en-us/microsoft-365/networking/urls-and-ip-address-ranges), and MailArkiv doesn't follow them by itself.

**Keep the source's address secret.** Every Microsoft 365 customer sends from these networks, so anyone among them who learns the address could put a made-up report in your archive. If it leaks, [replace it](smtp.md#changing-the-address).

## Set the mailbox for undeliverable reports

Exchange Online refuses a journal rule until the tenant has this mailbox: "Before you create a journal rule, you must specify an email account to receive journal reports that can't be delivered to the journal destination." The setting applies to the whole tenant, so look at what is there first:

```powershell
Get-TransportConfig | Format-List JournalingReportNdrTo
```

An unset value is empty or `<>`. If you see a mail address instead, the undeliverable reports of every journal rule in the tenant go there. If that mailbox is outside Microsoft 365 and you can open it, keep it, and skip the next command. If not, ask whoever set it up before you replace it.

Set the address of your mailbox in place of `UNDELIVERED-MAILBOX`:

```powershell
Set-TransportConfig -JournalingReportNdrTo "UNDELIVERED-MAILBOX"
```

If Exchange Online asks for `Enable-OrganizationCustomization`, [run that once](https://learn.microsoft.com/en-us/powershell/module/exchangepowershell/enable-organizationcustomization) and try again. Then run the first command again, which must now show your address.

## Create the journal rule

Replace `ADDRESS` with the address from the source's page, and `archive.example.test` with your domain:

```powershell
New-JournalRule -Name "MailArkiv" -JournalEmailAddress "ADDRESS@archive.example.test" -Scope Global -Enabled $true
```

The rule covers everyone in the tenant. To journal only some people, add `-Recipient` with the address of one mailbox or distribution group.

You need no connector. Exchange Online finds MailArkiv by the `MX` record, and encrypts the connection because MailArkiv offers it.

## Check that reports arrive

Send a message from one mailbox in the tenant to another, with a third one in Bcc. Within a minute or so, **Messages** shows it, and its page lists the Bcc recipient.

Until the first report arrives, the source's page says **No delivery yet** and when it was added, or **Quiet** after 24 hours. Releases up to 2026.12.10 say **Nothing delivered yet**. In releases after 2026.12.9, the page also lists [refused deliveries](smtp.md#wait-for-the-first-delivery) while it waits, and shows the first report without a reload.

If the report doesn't arrive, look at **SMTP intake** and **Problems** on [the status screen](status.md), and at what Exchange Online says about it:

```powershell
Get-MessageTraceV2 -RecipientAddress "ADDRESS@archive.example.test" | Get-MessageTraceDetailV2 | Format-List Date, Event, Detail
```

- **Connections turned away,** and **Latest from** is one of Microsoft's addresses: the source doesn't allow that network. Compare its networks with Microsoft's list.
- **`Encryption is required` in the trace,** and **No encryption** under **Problems:** the report came without encryption. If **Encryption failed** is listed too, a TLS handshake failed, and the `error` beside `tls_failed` in [MailArkiv's log](logs.md) says why.
- **Unknown address** under **Problems:** the address in the rule isn't the source's. Copy it again from the source's page, and set it with `Set-JournalRule "MailArkiv" -JournalEmailAddress "ADDRESS@archive.example.test"`.
- **The trace has the report, and the status screen shows nothing:** Exchange Online doesn't reach MailArkiv. Check the DNS records. Then open port 25 to everyone again while you repeat the test with `nc`, because the limit in your firewall blocks that test, and also any network that Microsoft has added since.
- **The trace is empty:** Exchange Online has sent no report. `Get-JournalRule` must show the rule as enabled, with the right address.
- **The message itself came back with `550 5.7.708`:** Microsoft [doesn't accept mail from the tenant yet](https://learn.microsoft.com/en-us/troubleshoot/exchange/email-delivery/ndr/fix-error-codes-550-5-7-703-550-5-7-705-550-5-7-708-550-5-7-750), which happens to new trial tenants. Ask Microsoft Support for an exception.

You don't have to send anything again after you fix the cause. Exchange Online tries a waiting report again after about 15 minutes, once more about 18 minutes later, and then about every hour. [Avoid losing mail in an outage](smtp-outages.md) says how long it goes on, and what to do with a report that it gave up on.

## What the reports list

- **A message to people inside and outside the tenant** can come as two reports, which [Microsoft does by design](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/journaling). Each lists only its own recipients, so **Messages** shows two rows, and only both together name everyone.
- **A message to a Microsoft 365 group** lists the group's address and none of its members.
- **A message from outside** lists its recipient as **Type unknown**, without To, Cc, or Bcc.
