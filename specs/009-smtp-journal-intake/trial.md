# Trial: Microsoft 365 delivers journal reports to MailArkiv

For the person who runs the trial with a real tenant (T077 and T078). The guide's page, [Connect Microsoft 365](../../docs/operator/smtp-microsoft-365.md), came out of [Set up](#set-up). Until run C has passed, that page must say that a long outage is untested (T080).

Runs A and B were done on 2026-12-29. [The results](../../docs/research/microsoft-365-journal/README.md) say what they showed and what is still open. The steps come from Microsoft's documentation as it was on 2026-12-25. An expectation without a link is our guess. The `tshark` commands have run against MailArkiv's image, and the commands that read reports on synthetic ones.

## What you need

- **A tenant without real users.** A [free trial](https://learn.microsoft.com/en-us/microsoft-365/commerce/try-or-buy-microsoft-365) of Microsoft 365 Business Basic lasts one month and [includes journaling](https://learn.microsoft.com/en-us/office365/servicedescriptions/exchange-online-service-description/exchange-online-service-description). It needs no domain of its own: mail from an `onmicrosoft.com` domain is [limited to 100 external recipients a day](https://learn.microsoft.com/en-us/office365/servicedescriptions/exchange-online-service-description/exchange-online-limits), and this trial sends about ten messages. We found nothing on whether journal reports count.
- **Two mailboxes outside Exchange Online.** One gets the reports that can't be delivered, and nothing else: Microsoft [doesn't journal](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/journaling) a message addressed to it. The other is the outside address for test messages.
- **A Linux host with a public IPv4 address** that takes connections on port 25, running `main` from [the operator guide](../../docs/operator/build-from-source.md) with an empty archive. T074 can use the same host, before or after the trial. Rent it only after the [tenant check](#check-the-tenant-first).
- **A domain whose DNS you control.** This page uses `archive.example.test`.
- **`jq`, `tshark`, and Python 3** on the host.
- **About two days,** most of it waiting for the 30-hour outage.

## Keep personal data out

The results go to `docs/research/microsoft-365-journal/README.md`, which is public. Write down counts, sizes, times, header names, and yes or no. Leave out:

- names, mail addresses, domains, subjects, and message text
- tenant IDs and names. Exchange puts them into header values, so record a header's name and not its value
- the source's address, and the host's name and IP address. Microsoft's own addresses are fine

Exports, message traces, and downloaded reports stay outside the repository. Delete them after the trial.

## Check the tenant first

This needs no host, DNS record, or open port. It shows whether the tenant can send at all, and whether MailArkiv understands a real report.

1. Start the trial. Turn off recurring billing under **Billing → Your products**, or it becomes a paid subscription. Create two mailboxes, here `anna` and `ben`.
2. In [Exchange Online PowerShell](https://learn.microsoft.com/en-us/powershell/exchange/connect-to-exchange-online-powershell), send the reports for now to the mailbox that later gets the undeliverable ones. Without `-Recipient`, the rule covers everyone:

   ```powershell
   Get-TransportConfig | Format-List JournalingReportNdrTo
   Set-TransportConfig -JournalingReportNdrTo "journal-failures@example.test"
   New-JournalRule -Name "MailArkiv" -JournalEmailAddress "journal-failures@example.test" -Scope Global -Enabled $true
   ```

   Keep this order. Without an address for undeliverable reports, Exchange Online refused the rule on 2026-12-29: "Before you create a journal rule, you must specify an email account to receive journal reports that can't be delivered".

   If a command asks for `Enable-OrganizationCustomization`, [run that once](https://learn.microsoft.com/en-us/powershell/module/exchangepowershell/enable-organizationcustomization) and try again.
3. As Anna, write to the outside address, with Ben in Bcc.
4. Download the report from `journal-failures@example.test` as an `.eml` file, and import it into MailArkiv on your own computer (`mise run dev`). **Messages** must show Anna's message, and its page must list Ben.

**If Anna's message comes back with `550 5.7.708`,** Microsoft doesn't accept mail from the tenant yet, which [happens to trial tenants](https://learn.microsoft.com/en-us/troubleshoot/exchange/email-delivery/ndr/fix-error-codes-550-5-7-703-550-5-7-705-550-5-7-708-550-5-7-750). Ask Microsoft Support for an exception. A license may not be enough: [one tenant with a paid plan](https://learn.microsoft.com/en-us/answers/questions/6047154/exchange-online-550-5-7-708-outbound-email-blocked) reported the same error. Don't set up the host before a message gets out.

## Set up

### 1. DNS

Give the host a name, and point the archive's domain to it:

```text
mail.archive.example.test.  A   192.0.2.20
archive.example.test.       MX  10 mail.archive.example.test.
```

- Add an `AAAA` record only if MailArkiv sees real IPv6 addresses. [In a container](../../docs/operator/smtp.md#real-addresses-in-a-container) it may not.
- Don't add the domain to Microsoft 365. Exchange Online keeps mail for its own domains instead of sending it out.
- Publish no `TLSA` record and no MTA-STS policy for it. They tell the sender to [check the certificate](https://learn.microsoft.com/en-us/exchange/security-and-compliance/how-dane-secures-email).

### 2. Port 25

Exchange Online connects to port 25, and its connectors have no setting for another one. [Turn intake on](../../docs/operator/smtp.md#turn-intake-on) on that port, without certificate files at first.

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

Set it before you create the rule, or Exchange Online refuses the rule. In the trial, it's set already. The setting applies to the whole tenant, so look at what is there first. In [Exchange Online PowerShell](https://learn.microsoft.com/en-us/powershell/exchange/connect-to-exchange-online-powershell):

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

`-Recipient` takes one mailbox or a distribution group, and Exchange then journals what its members send and receive. Without it, the rule covers everyone. The same settings are in the Microsoft Purview portal under **Data lifecycle management → Exchange (legacy) → Journal rules**.

In the trial, the rule exists already, so only change where it sends:

```powershell
Set-JournalRule "MailArkiv" -JournalEmailAddress "ADDRESS@archive.example.test"
```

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

Keep the temporary certificate, which is ECDSA. Send four messages as Anna, each with its own subject:

1. To Ben.
2. To the outside address, with Ben in Bcc.
3. To a distribution group with both mailboxes. A Microsoft 365 group, such as **All Company**, won't do: its report lists only the group's address.
4. To Ben and the outside address together. Microsoft says that such a message [is split](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/journaling) and can be journaled twice.

Then send one from outside to Anna. For each message, note how long the report took. Check that **Messages** shows the message inside the report, that its page lists the Bcc recipient and the group's members, and that nothing is on **Processing problems**.

**If nothing arrives,** compare `connections.txt` with the allowed networks. Reports may come from one of Microsoft's [separate delivery pools](https://learn.microsoft.com/en-us/defender-office-365/outbound-spam-high-risk-delivery-pool-about). Mail that it relays for others leaves from a pool that isn't published, reportedly [`40.95.0.0/16`](https://learn.microsoft.com/en-us/answers/questions/466225/new-outbound-relay-pool). All its non-delivery reports, and mail whose sender's domain has no `A` or `MX` record, leave from another. If a report comes from such a pool, allow that network, and write it down.

### B. An RSA certificate

Microsoft lists only RSA suites for TLS 1.2, so try one RSA certificate as well. It can be self-signed, because nothing in this setup tells Exchange Online to check it:

```sh
openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj "/CN=mail.archive.example.test" \
  -addext "subjectAltName=DNS:mail.archive.example.test" -keyout privkey.pem -out fullchain.pem
```

[The guide](../../docs/operator/smtp-certificate.md) says who must be able to read the files and how to set them. Restart MailArkiv, send one message, and compare the new lines in `handshakes.txt` with those of run A.

### C. An outage longer than the retries

For 30 hours, MailArkiv turns Exchange Online away. This shows how often it tries again, when it gives up, and whether a report that is still waiting arrives by itself.

1. Edit the source and allow only `192.0.2.1`. MailArkiv now answers each connection from Exchange Online with `421`, and each try is a line in `connections.txt`.
2. Send one message to Ben at once, and note the time. Don't add an outside recipient to this one or the next, or Exchange Online makes two reports of it.
3. Send Ben a second one 28 hours after the first.
4. While they're held, look at what an administrator sees:

   ```powershell
   Get-MessageTraceV2 -RecipientAddress "ADDRESS@archive.example.test" | Get-MessageTraceDetailV2 | Format-List Date, Event, Detail
   ```

5. After 30 hours, allow Microsoft's networks again. Don't go beyond two days: Microsoft [disables a rule](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/configure-journaling) whose journaling mailbox still fails two days after it contacted the tenant.

Then check:

- **The first report** is in the alternate mailbox. Note how many hours after sending it arrived. Import it by following [the guide](../../docs/operator/smtp-outages.md), which says to save the attached report as an `.eml` file. Check that this works, and that **Messages** then shows the message inside.
- **The second report** arrives without any help. Note when.
- Both messages are in the archive once, `Get-JournalRule` still shows the rule as enabled, and **Quiet** showed on Sources and went away.

Save the non-delivery message as well, and list its parts:

```sh
python3 -c 'import email, sys
for part in email.message_from_binary_file(sys.stdin.buffer).walk(): print(part.get_content_type())' < undelivered.eml
```

## What to record

After run C, search for the tenant's domain, and export the messages whose page says that they came in a journal report. The archive can hold other mail, and a copy collected over IMAP can match the search too. Extract the export, and run these in its folder. How often each header name appears in the reports:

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
| **TLS:** versions and cipher suites offered, whether an ECDSA suite is among those for TLS 1.2, and what was chosen for each certificate | `handshakes.txt`, runs A and B | TLS 1.3 with either kind. Microsoft's [list](https://learn.microsoft.com/en-us/purview/technical-reference-details-about-encryption) has only RSA suites for TLS 1.2, but says that Exchange Online uses TLS 1.3 with other servers |
| **Certificates:** whether Exchange Online accepted the temporary one and the self-signed RSA one | Runs A and B | Both accepted |
| **Report sizes:** count, smallest, median, and largest. How much larger a report is than the message in it | The third command, and a few downloads | A few kilobytes larger |
| **While it was turned away:** the time to the second try, the waits after that, and what the message trace says | Run C | Tries for [up to 24 hours](https://learn.microsoft.com/en-us/exchange/security-and-compliance/journaling/journaling) |
| **After the outage:** when Exchange Online gave up, the parts of the non-delivery message, whether the import worked, when the second report arrived, and whether the rule stayed enabled | Run C | Gives up after 24 hours, with the report attached as it was. One copy of each message in the archive |
| **Refusals and problems** over the whole trial, by reason, and any `too_many_connections` | The log and Status | None. Connections that run C or a scanner caused count only as turned away |

Also write down the dates, MailArkiv's commit, and the tenant's Microsoft 365 plan.

## The trial passes if

- every message of runs A and B is in the archive,
- the archive shows the Bcc recipient,
- the second report of run C arrived by itself, once, and
- the first one could be archived from the alternate mailbox by following the guide.

Anything else that differs from what we expected goes into a new task with its test (T079).

## What the trial leaves out

The guide's page on Microsoft 365 must say that these are untested:

- **A day of real mail compared with the archive.** A new tenant has none. The first user with a real tenant can do this. The commands and `compare.py` are in this file at commit `8202303`.
- **Whether Exchange Online can be made to check the certificate** for journal reports.
- **A message over MailArkiv's limit** of 150,000,000 bytes. By default, Exchange Online stops at 35 MB.
- **A host that doesn't answer at all,** or a refusal later in the delivery. Run C tests only the `421` at the start of a connection.

## Afterwards

If the archive doesn't go on collecting this mail:

```powershell
Remove-JournalRule "MailArkiv"
```

Set `JournalingReportNdrTo` back to its earlier value. If it had none, leave it: for Exchange Server, Microsoft says that it [can't go back to `$null`](https://learn.microsoft.com/en-us/exchange/policy-and-compliance/journaling/journaling-procedures). Remove the source and the DNS records, close port 25, and delete the exports, traces, and saved reports, `connections.txt`, and `handshakes.txt`.
