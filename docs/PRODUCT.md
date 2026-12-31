# Product scope

## What we are building

A self-hosted, searchable **archive of email**, not another mail server or a replacement email client. It should be straightforward for a small IT team to install, operate, search, and recover from on Linux.

**Primary audience:** individuals, small businesses, and IT administrators who want a dependable alternative to Windows-only archival products.

**Positioning:** lightweight first, enterprise-capable later. A small installation should not pay the operational cost of features it does not use.

## Core user journeys

1. **Capture:** Configure SMTP journaling or an IMAP source, or import another archiver's export; observe the first successfully archived messages.
2. **Find:** Search by text, sender, recipient, date, subject, and attachment filename; safely preview results.
3. **Recover:** Download an original EML or export selected messages.
4. **Operate:** See the last successful sync, pending indexing, retries, failures, and storage integrity status.
5. **Control access:** Sign in to an administrator account with a password or, in the enterprise edition, through the organization's identity provider. Nobody else can reach archived mail.

## MVP capabilities

- Raw `.eml` import, **SMTP journal capture**, and scheduled **IMAP collection** with password login, or with the owner's sign-in at Google for Gmail and Google Workspace mailboxes.
- Import of a `.tar`, `.tar.gz`, or `.zip` archive of `.eml` files from the host, such as another archiver's export, under a source name the operator chooses. Running it again stores nothing twice.
- Journal reports in Microsoft's envelope format, which Exchange Server, Exchange Online, and AWS WorkMail send, are listed, previewed, and searched as the original message inside them. The report stays the stored original, and its envelope recipients, Bcc included, stay visible and searchable. Reports are unwrapped only when they come from an import, or from an IMAP or SMTP source that an administrator marked as sending journal reports.
- Preservation of the exact original message bytes, source context, and capture history.
- Browse and search archived messages; preview text/HTML safely and inspect attachments. Search covers attachment filenames, not attachment contents.
- Administrator accounts that the operator creates and can disable, deny-by-default authorization, and restricted SMTP ingress. Every administrator sees the whole archive.
- In the [enterprise edition](adr/0021-sign-in-routes-from-another-program.md), sign-in through one OpenID Connect provider, such as Cloudflare Access. It opens existing accounts and never creates one, and passwords are off beside it unless the operator turns them on. [Sign in through an identity provider](operator/identity-provider.md) covers the setup.
- Also in the enterprise edition, an [access log](operator/access-log.md) of who opened, searched, downloaded, exported, or deleted mail, which every administrator can filter and download as CSV. It's off unless the operator turns it on.
- EML download and selected-message export as a ZIP of `.eml` files with a manifest.
- Administrators can permanently delete one message in any processing state from its own view. On Processing problems they can also retry processing or delete up to 10,000 selected messages. Messages and search results have no deletion for a selection.
- Visible job status, retry paths, index rebuilding, integrity verification, and documented backup/restore.
- Simple Linux/Docker distribution without mandatory external services.

Backup and restore of the archive itself are required for the MVP. Restoring mail into a mailbox is a later candidate.

**Target size:** 5 million messages in one installation, or about 4 years of mail for 50 people at 100 messages per working day. The 4 years are our estimate. The sizing test on 2026-11-26 confirmed the 5 million, so it is the [supported size](operator/requirements.md#supported-size).

## Not in the initial release

- Hosting or sending end-user email, spam filtering, or mailbox replacement.
- Multi-node clustering, horizontal scaling, or shared multi-tenant infrastructure.
- Enterprise eDiscovery, legal holds, automatic retention, WORM retention guarantees, or regulatory compliance certification.
- Collecting Microsoft 365 mailboxes, because Exchange Online's IMAP requires Microsoft's OAuth 2.0. Its [journal reports](operator/journal-reports.md) can be archived instead.
- Access for anyone other than administrators, including user roles and delegated access.
- Restoring mail into a mailbox.
- Searching the contents of attachments.
- Every importer and provider integration at once (e.g., PST and Microsoft Graph can follow).
- AI-powered search or analytics before dependable capture and ordinary search work well.

## Candidates for later releases

Consider these capabilities when user demand or measured workloads justify them:

- Provider adapters: Microsoft 365 (IMAP with OAuth 2.0, or Graph), a whole Google Workspace without a sign-in for each mailbox, PST/MBOX import.
- Recovery: restoring selected mail into a mailbox.
- Raw-message storage: S3-compatible or object-lock storage.
- Policy and governance: retention, legal holds, audit export, stronger tamper evidence.
- Identity and access: delegated users with per-source access, finer-grained permissions, organization isolation.
- Scaling: alternative metadata store, separate workers, high availability if workloads warrant it.

Preserve original evidence and source provenance now. These candidates do not justify configuration, plugin frameworks, or interchangeable backends in the current scope. Generalize when at least two current callers or variants need it.
