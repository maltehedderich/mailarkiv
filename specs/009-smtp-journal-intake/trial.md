# Trial: Microsoft 365 delivers journal reports to MailArkiv

For the person who runs the trial with a real tenant (T077 and T078). [Set up](#set-up) is also the draft of the guide's section on Microsoft 365. Until the trial has passed, the guide doesn't call direct delivery supported.

Nothing here has been tried with a tenant. The steps come from Microsoft's documentation as it was on 2026-12-25. An expectation without a link is our guess. The `tshark` commands have run against MailArkiv's image, and the other shell commands and `compare.py` on synthetic reports.

## What you need

- **A tenant that you may change,** with at least two mailboxes, the Exchange Administrator role, and permission from the people whose mail is journaled. It must send from its own domain: mail from an `onmicrosoft.com` domain is [limited to 100 external recipients a day](https://learn.microsoft.com/en-us/office365/servicedescriptions/exchange-online-service-description/exchange-online-limits), and we found nothing on whether journal reports count.
- **A Linux host with a public IPv4 address** that takes connections on port 25, running this branch from [the operator guide](../../docs/OPERATIONS.md#build-from-source) with an empty archive.
- **A domain whose DNS you control.** This page uses `archive.example.test`.
- **A mailbox outside Exchange Online** for reports that can't be delivered.
- **`jq`, `tshark`, and Python 3** on the host.
- **At least four days:** one to set up and run the short tests, one full day of mail, and an outage of 30 hours with time to check what came of it.

## Keep personal data out

The results go to `docs/research/microsoft-365-journal/README.md`, which is public. Write down counts, sizes, times, header names, and yes or no. Leave out:

- names, mail addresses, domains, subjects, and message text
- tenant IDs and names. Exchange puts them into header values, so record a header's name and not its value
- the source's address, and the host's name and IP address. Microsoft's own addresses are fine

Exports, message traces, and downloaded reports stay outside the repository. Delete them after the trial.

## Set up

### 1. DNS

Give the host a name, and point the archive's domain to it:

```text
mail.archive.example.test.  A   192.0.2.20
archive.example.test.       MX  10 mail.archive.example.test.
```

- Add an `AAAA` record only if MailArkiv sees real IPv6 addresses. [In a container](../../docs/OPERATIONS.md#real-addresses-in-a-container) it may not.
- Don't add the domain to Microsoft 365. Exchange Online keeps mail for its own domains instead of sending it out.
- Publish no `TLSA` record and no MTA-STS policy for it. They tell the sender to [check the certificate](https://learn.microsoft.com/en-us/exchange/security-and-compliance/how-dane-secures-email).

### 2. Port 25

Exchange Online connects to port 25, and its connectors have no setting for another one. [Turn intake on](../../docs/OPERATIONS.md#turn-intake-on) on that port, without certificate files at first.

For the trial, open port 25 to everyone. MailArkiv turns strangers away before it reads anything, and a firewall that lets in only Microsoft's published networks would hide a report that comes from another one. Afterwards, limit it to the networks of step 3.

Check from outside with `nc mail.archive.example.test 25`. The answer is `421 4.7.1 Not accepted from this network. Try again later.` No answer means that a firewall or the provider blocks the port.

### 3. The source and its networks

Add a mail server under **Sources**, check **Sends journal reports**, and allow the networks that Microsoft lists for port 25:

```sh
curl -sS "https://endpoints.office.com/endpoints/worldwide?ServiceAreas=Exchange&clientrequestid=$(uuidgen)" |
  jq -r '.[] | select(.tcpPorts == "25") | .ips[]'
```

On 2026-12-25 (list version `2026113000`), these were:

```text
40.92.0.0/15
40.107.0.0/16
52.100.0.0/14
104.47.0.0/17
2a01:111:f400::/48
2a01:111:f403::/48
```

Microsoft [announces changes 30 days ahead](https://learn.microsoft.com/en-us/microsoft-365/networking/urls-and-ip-address-ranges), and MailArkiv doesn't follow them by itself.

**The secret address is what keeps others out.** Every tenant sends from these networks, so any Microsoft 365 customer who learns the address could deliver a forged report, and MailArkiv would show the message in it as archived mail. The DNS records make the host easy to find, but not the address.

### 4. The alternate journaling mailbox

Exchange Online sends a report there after it has given up on MailArkiv. The mailbox [can't be in Exchange Online](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/configure-journaling), and it must not depend on MailArkiv's host. If it refuses the report too, the report is lost.

The setting applies to the whole tenant, so look at what is there first. In [Exchange Online PowerShell](https://learn.microsoft.com/en-us/powershell/exchange/connect-to-exchange-online-powershell):

```powershell
Get-TransportConfig | Format-List JournalingReportNdrTo
Get-JournalRule | Format-Table Name, JournalEmailAddress, Recipient, Enabled
Set-TransportConfig -JournalingReportNdrTo "journal-failures@example.test"
```

### 5. The journal rule

Replace `ADDRESS` with the address from the source's page:

```powershell
New-JournalRule -Name "MailArkiv" -JournalEmailAddress "ADDRESS@archive.example.test" -Recipient "journal-trial@example.test" -Scope Global -Enabled $true
```

`-Recipient` takes one mailbox or a distribution group, and Exchange then journals what its members send and receive. For the trial, use a group of the mailboxes whose owners agreed. Without `-Recipient`, the rule covers everyone. The same settings are in the Microsoft Purview portal under **Data lifecycle management → Exchange (legacy) → Journal rules**.

No connector is needed: without one, Exchange Online finds the host by the `MX` record and encrypts when the server offers it.

## Watch the port

Run both commands on the host for the whole trial. MailArkiv doesn't log where a connection came from or which TLS version it used. If intake runs in a container, this still works, because the host sees port 25.

Each new connection, with its time and address:

```sh
sudo tshark -l -i any -f 'tcp dst port 25' -Y 'tcp.flags.syn == 1 && tcp.flags.ack == 0' \
  -T fields -e frame.time -e ip.src -e ipv6.src > connections.txt
```

Each TLS handshake, with one line for what the sender offers and one for what MailArkiv chose:

```sh
sudo tshark -l -i any -f 'tcp port 25' -Y 'tls.handshake.type == 1 || tls.handshake.type == 2' \
  -T fields -e tls.handshake.type -e tls.handshake.extensions.supported_version \
  -e tls.handshake.ciphersuite -e tls.handshake.sig_hash_alg > handshakes.txt
```

The columns are the kind of line, the TLS versions, the cipher suites, and the signature algorithms. A line that starts with `1` is the sender's offer, and one that starts with `2` is MailArkiv's choice. `0x0304` is TLS 1.3 and `0x0303` TLS 1.2. A choice without a version is TLS 1.2. The ECDSA suites for TLS 1.2 that MailArkiv takes are `0xc02b`, `0xc02c`, and `0xcca9`, and the RSA ones `0xc02f`, `0xc030`, and `0xcca8`.

Scanners appear only in the first file, because MailArkiv turns them away before TLS.

Refusals, with their times:

```sh
journalctl -u mailarkiv -o cat |
  jq -rR 'fromjson? | select(.msg == "delivery refused") | [.time, .reason, .source_id] | @tsv'
```

With Compose, replace the first line with `docker compose logs --no-log-prefix mailarkiv |`.

## Run it

### A. First reports

Send four messages from a journaled mailbox, each with its own subject:

1. To a colleague.
2. To an address outside the tenant, with another colleague in Bcc.
3. To a distribution group.
4. To a colleague and an address outside the tenant together. Microsoft says that such a message [is split](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/journaling) and can be journaled twice.

Then send one from outside to a journaled mailbox. For each message, note how long the report took. Check that **Messages** shows the message inside the report, that its page lists the Bcc recipient and the group's members, and that nothing is on **Processing problems**.

**If nothing arrives,** compare `connections.txt` with the allowed networks. Reports may come from one of Microsoft's [separate delivery pools](https://learn.microsoft.com/en-us/defender-office-365/outbound-spam-high-risk-delivery-pool-about). Mail that it relays for others leaves from a pool that isn't published, reportedly [`40.95.0.0/16`](https://learn.microsoft.com/en-us/answers/questions/466225/new-outbound-relay-pool). All its non-delivery reports, and mail whose sender's domain has no `A` or `MX` record, leave from another. If a report comes from such a pool, allow that network, and write it down.

### B. Certificates

Send one message with each, and look at the new lines in `handshakes.txt`:

1. **The temporary certificate,** which is ECDSA and signed by nobody.
2. **An RSA certificate** from a public authority.
3. **An ECDSA certificate** from the same authority, Certbot's default.
4. **The RSA certificate again, with a connector that checks it:**

   ```powershell
   New-OutboundConnector -Name "MailArkiv" -ConnectorType Partner -RecipientDomains "archive.example.test" -UseMXRecord $true -TlsSettings DomainValidation -TlsDomain "mail.archive.example.test"
   ```

   Then remove `--smtp-cert` and `--smtp-key`, so that MailArkiv uses a temporary certificate, and send another message. It must not arrive. If it does, Exchange Online doesn't use connectors for journal reports. Go back to the RSA certificate, and check that the held message arrives.

Remove the connector before the next run.

Certbot can get both certificates when port 80 is open and free:

```sh
sudo certbot certonly --standalone --cert-name mailarkiv-rsa --key-type rsa -d mail.archive.example.test
sudo certbot certonly --standalone --cert-name mailarkiv-ecdsa --key-type ecdsa -d mail.archive.example.test
```

[The guide](../../docs/OPERATIONS.md#the-certificate) says how to copy the files and set them. MailArkiv picks up the second pair without a restart.

### C. Temporary refusals

Each kind takes 4 hours, enough to see the waits between tries. Send one message at the start of each.

1. **Turned away at connection:** edit the source and allow only `192.0.2.1`. Each try is a line in `connections.txt`.
2. **Refused by address:** also add a second source with Microsoft's networks, and leave **Sends journal reports** off. MailArkiv now lets Exchange Online connect and refuses the address. Each try is a line in the log with `network_not_allowed`.

Restore the first source's networks, and remove the second source. Note when each report arrives, and check that it's there once. While it's held, look at what an administrator sees:

```powershell
Get-MessageTraceV2 -RecipientAddress "ADDRESS@archive.example.test" | Get-MessageTraceDetailV2 | Format-List Date, Event, Detail
```

### D. A message over the limit

MailArkiv takes 150,000,000 bytes. Exchange Online allows up to 150 MB between mailboxes of one tenant [when an administrator raises the limits](https://learn.microsoft.com/en-us/office365/servicedescriptions/exchange-online-service-description/exchange-online-limits), and 35 MB by default. Raise them for two mailboxes, and send a file of 112 MB from Outlook. Encoded for mail, it is about 160,000,000 bytes.

```powershell
Set-Mailbox "anna@example.test" -MaxSendSize 150MB -MaxReceiveSize 150MB
```

Look for `too_large` in the log, and for the report in the alternate journaling mailbox. That mailbox may have a lower limit of its own. Then set the limits back.

### E. A day of mail

Leave everything running for a full day, midnight to midnight in UTC. Wait a few hours, then list the day's mail for the journaled mailboxes:

```powershell
$day = @{ StartDate = "2027-01-12"; EndDate = "2027-01-13"; ResultSize = 5000 }
$users = "anna@example.test", "ben@example.test"
@(Get-MessageTraceV2 @day -SenderAddress $users) + @(Get-MessageTraceV2 @day -RecipientAddress $users) |
  Where-Object RecipientAddress -NotLike "*@archive.example.test" |
  Select-Object MessageId, Status | Export-Csv trace.csv -NoTypeInformation
```

If either query returns 5,000 lines, split the day. In MailArkiv, export every message, and compare the two by Message-ID:

```sh
python3 compare.py mailarkiv-export-20270113T060000Z.zip trace.csv
```

This is `compare.py`:

```python
import csv, sys, zipfile
from collections import Counter
from email import message_from_bytes, policy

archived = Counter()
with zipfile.ZipFile(sys.argv[1]) as export:
    for name in export.namelist():
        if name.startswith("messages/"):
            report = message_from_bytes(export.read(name), policy=policy.default)
            for part in report.walk():
                if part.get_content_type() == "message/rfc822":
                    archived[str(part.get_payload(0)["Message-ID"]).strip()] += 1
                    break

traced = {}
with open(sys.argv[2], newline="", encoding="utf-8-sig") as trace:
    for row in csv.DictReader(trace):
        traced.setdefault(row["MessageId"].strip(), set()).add(row["Status"])

missing = {i: s for i, s in traced.items() if i not in archived}
print(len(traced), "in the trace,", len(traced) - len(missing), "of them archived")
print("missing, by status:", dict(Counter("+".join(sorted(s)) for s in missing.values())))
print("in more than one report:", sum(n > 1 for n in archived.values()))
for message_id in missing:
    print(message_id, file=sys.stderr)
```

Find out why each missing message is missing. Mail that a mail flow rule quarantines is [journaled only when it's released](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/journaling). A delivered message that is missing without a reason fails the trial.

### F. An outage longer than the retries

Do this last. Stop MailArkiv for 30 hours, and send ten messages: some in the first hour, some in the last six. Don't go beyond two days. Microsoft [disables a rule](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/configure-journaling) whose journaling mailbox still fails two days after it contacted the tenant.

1. Note when reports arrive in the alternate mailbox, counted from when each message was sent.
2. Start MailArkiv, and note when the later reports arrive without any help.
3. Import the reports from the alternate mailbox by following [the guide](../../docs/OPERATIONS.md#when-copies-cant-be-delivered), with several mail programs if you can. The guide says to save the attached report as an `.eml` file. Check that this works, and that **Messages** then shows the message inside.
4. Check that all ten messages are in the archive, that `Get-JournalRule` still shows the rule as enabled, and that **Quiet** showed on Sources and went away.

Save one of the non-delivery messages as well, and list its parts:

```sh
python3 -c 'import email, sys
for part in email.message_from_binary_file(sys.stdin.buffer).walk(): print(part.get_content_type())' < undelivered.eml
```

## What to record

Extract the export of run E, and run these in its folder. How often each header name appears in the reports:

```sh
for f in messages/*.eml; do sed '/^\r*$/q' "$f" | grep -o '^[A-Za-z0-9-]*:'; done | sort | uniq -c
```

The tenant's domain, which stays out of the results. Only the report's own header counts, because the message in it can have one too:

```sh
for f in messages/*.eml; do sed '/^\r*$/q' "$f" | grep -i '^X-OriginatorOrg:'; done | sort | uniq -c
```

The sizes in bytes:

```sh
jq '[.messages[].size] | sort | {count: length, smallest: .[0], median: .[length / 2 | floor], largest: .[-1]}' manifest.json
```

| Record | How | What we expect |
| ------ | --- | -------------- |
| **Envelope sender:** empty or not. If not, the form of the part before the `@`, whether the domain is the tenant's, and whether that domain has an `MX` or `A` record | The message's history, and `dig` | Unknown |
| **Header names** of the reports | The first command | `X-MS-Journal-Report` on each, or MailArkiv doesn't recognize the report |
| **`X-OriginatorOrg`:** on every report or not, and whether it's always the same domain of the tenant | The second command | Present. Microsoft describes it [for mail from Exchange Online](https://techcommunity.microsoft.com/blog/exchange/advanced-office-365-routing-locking-down-exchange-on-premises-when-mx-points-to-/609238), but not for reports |
| **The source's address** in the report's `To` header | Open one report | Yes. [ADR 0020](../../docs/adr/0020-smtp-journal-intake-inside-the-server.md#consequences) accepts it |
| **Networks** the reports came from, and any that Microsoft doesn't list for port 25 | `connections.txt` | Only listed ones |
| **TLS:** versions and cipher suites offered, whether an ECDSA suite is among those for TLS 1.2, and what was chosen for each certificate | `handshakes.txt`, run B | TLS 1.3 with either kind. Microsoft's [list](https://learn.microsoft.com/en-us/purview/technical-reference-details-about-encryption) has only RSA suites for TLS 1.2, but says that Exchange Online uses TLS 1.3 with other servers |
| **Certificate check:** whether the temporary one was accepted, and whether the connector made Exchange Online refuse it | Run B | Accepted without the connector, refused with it |
| **Report sizes:** count, smallest, median, and largest. How much larger a report is than the message in it | The third command, and a few downloads | A few kilobytes larger |
| **Over the limit:** whether Exchange Online connected at all, and where the report went | Run D | To the alternate journaling mailbox |
| **After a temporary refusal,** for each kind: the time to the second try, the waits after that, when the report arrived, and what the message trace says | Run C | Tries for [up to 24 hours](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/journaling), and one copy in the archive |
| **After the outage:** when Exchange Online gave up, the parts of the non-delivery message, whether the import worked, and whether the rule stayed enabled | Run F | The report attached as it was. Give up after 24 hours |
| **The day:** what `compare.py` prints, without the Message-IDs, and the reason for each missing message | Run E | None missing without a reason |
| **Refusals and problems** over the whole trial, by reason, and any `too_many_connections` | The log and Status | Only those that runs B to D caused |

Also write down the dates, MailArkiv's commit, the tenant's Microsoft 365 plan, and how many mailboxes were journaled.

## The trial passes if

- every message of the day is in the archive, or the reason it isn't is known and in the guide,
- the archive shows the Bcc recipient,
- every report held by a refusal arrived once afterwards, and
- every report that Exchange Online gave up on could be archived from the alternate mailbox by following the guide.

Anything else that differs from what we expected goes into a new task with its test (T079).

## Afterwards

If the archive doesn't go on collecting this mail:

```powershell
Remove-JournalRule "MailArkiv"
```

Set `JournalingReportNdrTo` back to its earlier value, or to `$null` if it had none. Remove the source and the DNS records, close port 25, and delete the exports, traces, and saved reports, `connections.txt`, and `handshakes.txt`.
