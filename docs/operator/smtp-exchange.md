# Connect Exchange Server

This page sets up Exchange Server to send MailArkiv a journal report about every message. Read it after you have [turned SMTP intake on](smtp.md#turn-intake-on). You run the commands on the Exchange side, and they create a send connector, a contact, and a journal rule.

These steps follow Microsoft's documentation on [journaling](https://learn.microsoft.com/en-us/exchange/policy-and-compliance/journaling/journaling) and [send connectors](https://learn.microsoft.com/en-us/powershell/module/exchange/new-sendconnector). Add the source with **Sends journal reports** checked, then run this in the Exchange Management Shell:

```powershell
New-SendConnector -Name "MailArkiv" -Custom -AddressSpaces "archive.example.test" -DNSRoutingEnabled $false -SmartHosts "192.0.2.20" -SmartHostAuthMechanism None -RequireTLS $true -TlsAuthLevel EncryptionOnly -MaxMessageSize 140MB -SourceTransportServers "MAILBOX01"
New-MailContact -Name "MailArkiv journal" -ExternalEmailAddress "ADDRESS@archive.example.test"
Set-MailContact "MailArkiv journal" -HiddenFromAddressListsEnabled $true
Set-TransportConfig -JournalingReportNdrTo "journal-failures@example.test"
New-JournalRule -Name "MailArkiv" -JournalEmailAddress "MailArkiv journal" -Scope Global -Enabled $true
```

- **The connector** sends mail for the made-up domain to MailArkiv, encrypted and without checking the certificate. Name your own Mailbox servers in `-SourceTransportServers`, and allow their addresses in the source. The size limit is 25 MB by default, and a report is larger than the message in it.
- **Checking the certificate:** once MailArkiv uses [your own certificate](smtp-certificate.md), run `Set-SendConnector "MailArkiv" -TlsAuthLevel DomainValidation -TlsDomain "smtp.archive.example.test"`, and replace `smtp.archive.example.test` with its host name. Exchange then also checks whether the certificate was revoked, so the Mailbox servers must be able to download the authority's revocation list.
- **The rule** journals every message. A rule is premium journaling, which needs Enterprise client access licenses. Without them, journal each mailbox database: `Set-MailboxDatabase "Mailbox Database 01" -JournalRecipient "MailArkiv journal"`.
- **`-JournalingReportNdrTo`** names the alternate journaling mailbox, which you need. See [Avoid losing mail in an outage](smtp-outages.md).

Then send a message, and look for it in **Messages**. If it doesn't arrive, look at **Problems** and **SMTP intake** on [the status screen](status.md), and at what waits on the Exchange side. Run this on each server from `-SourceTransportServers`, because [`Get-Queue`](https://learn.microsoft.com/en-us/powershell/module/exchange/get-queue) lists only the queues of the server it runs on:

```powershell
Get-Queue | Format-List Identity, NextHopDomain, Status, MessageCount, LastError
```

`LastError` says why the latest try failed. After you fix the cause, `Retry-Queue -Filter "Status -eq 'Retry'"` [makes Exchange try again at once](https://learn.microsoft.com/en-us/exchange/mail-flow/queues/queue-procedures).
