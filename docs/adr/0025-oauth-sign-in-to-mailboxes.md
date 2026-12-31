# ADR 0025: Sign in to Google mailboxes with OAuth

**Status:** Adopted, 2026-12-30. Tested with a stand-in for Google. [What only a real account can confirm](#not-confirmed-yet) is still open.

## Context

IMAP collection signed in with a password only ([ADR 0003](0003-mail-libraries.md)). Google takes OAuth 2.0 or an app password over IMAP. Many Google Workspace organizations don't allow app passwords, and people have to create one for each mailbox.

MailArkiv is self-hosted, so there is no client ID that we could ship: its secret would be public, and Google would hold us responsible for every installation.

## Decision

**Each installation has its own OAuth client,** which an administrator creates at Google and saves in MailArkiv. **Each mailbox's owner signs in at Google once,** in the administrator's browser. MailArkiv keeps the refresh token.

**A Google mailbox is an IMAP source.** Only the sign-in differs, so checkpoints, retries, folders, and problems stay the same code. The mailbox is read over IMAP with XOAUTH2, and `internal/oauth` makes the token calls with the standard library.

**Names that are stored or shared say OAuth, not Google:** the table `oauth_client`, the columns `sign_in` and `oauth_subject`, the module, and the error codes. Another provider, such as Microsoft, can use them without a migration of what is there. There is no provider layer, because there is one provider. The routes and the screens say Google, because that is what they do.

**The way back from Google goes through a page.** The session cookie is `SameSite=Strict`, so a request that Google starts doesn't have it, as in [ADR 0024](0024-provider-sign-in-and-account-links.md). Google sends the browser to the static page `/sources/google`, which posts the code to the server with the cookie.

- The redirect address comes from the browser's `Origin` header, because only the browser knows the address behind a reverse proxy. Google refuses every address that isn't registered in the client.
- Each attempt has its own state and PKCE verifier, belongs to one session, works once, and ends after 15 minutes. Attempts stay in memory, so nothing about a mailbox is stored before someone chooses its folders.

**A source belongs to Google's account ID,** not to the address, which can change. **Connect again** accepts only the same ID.

**Secrets are encrypted with the key file** as in [ADR 0008](0008-imap-password-encryption.md). The API never returns them.

**Every sync gets a new access token** and stores none. That costs one request, and it finds withdrawn access within one sync. A sync that lasts longer signs in again 5 minutes before its token ends and goes on at the same message.

**Google's refusal stops the source. Everything else is retried.** A refusal is an OAuth error from the token endpoint, a rejected token, or an IMAP `NO` whose code says that the sign-in was refused. Another `NO` is retried, because Google also answers that for limits that pass.

**MailArkiv stops at 2,000 MB in any 24 hours,** for each mailbox on Google's mail server, also with an app password. Google [suspends an account](https://knowledge.workspace.google.com/admin/gmail/gmail-bandwidth-limits) above 2,500 MB, and its owner is then locked out of Gmail. The other 500 MB are for the owner's own mail programs, whose use MailArkiv can't see.

- The bytes of each message count in the hour in which it was downloaded, in the table `imap_download`. Google counts [the last 24 hours](https://developers.google.com/workspace/gmail/imap/imap-smtp), not a calendar day, so an hour stops counting only when all of it is a day old.
- The count belongs to the mailbox, not to the source. Neither a restart nor adding the mailbox again resets it, also not under the server's other name, `imap.googlemail.com`.
- Reaching the limit is a state of its own, `limit_reached`, and no failure. The source doesn't connect until it can download the next message.

We rejected:

- **The Gmail API.** Its narrower scope would only read. But it needs its own checkpoints, quotas, and way to fetch messages beside those for IMAP, and Google restricts that scope just the same. It isn't faster either: its bandwidth limits are ["equal to, but independent of, IMAP"](https://developers.google.com/workspace/gmail/api/guides/handle-errors). Above them it answers 429 with a time to retry, which is gentler than a suspension. Look at it again if the limit turns out to be a problem in practice.
- **Collecting the newest mail first,** so that new mail doesn't wait for days behind old mail. A folder's checkpoint is one number, up to which everything is handled, for every IMAP source.
- **A service account for a whole Workspace.** It needs no sign-in for each mailbox, but it can read every mailbox of the organization, and it doesn't work for Gmail. It can follow when someone needs it.
- **Revoking the access at Google when a source is removed.** Google then ends all access of that account to the client, which could be another source's. The dialog says that the owner can remove it.
- **A redirect to the server** in place of the page. It would need a second, weaker cookie.

## Exception to principle IV

The constitution gives credentials only the permissions they need. Google's IMAP takes only the scope `https://mail.google.com/`, which can also change and delete mail. We accept that: MailArkiv opens folders read-only, the token is encrypted, and the operator guide says what the access allows.

## Checks on 2026-12-30

- **Go tests** ran against `internal/testkit/googletest` and the IMAP test server. They cover a wrong, reused, and late sign-in, one from another session, missing access to mail, another account at **Connect again**, renewal during a sync without lost or doubled mail, outages, and a new client. They also cover the daily limit through a restart, **Sync now**, **Pause** and **Resume**, and adding the mailbox again. No token, code, or secret was in an answer, the log, or the catalog.
- **Browser tests** ran in Chromium with the stand-in on another site. They cover the client, the sign-in, a refusal, the folders, lost access, and **Connect again**.

Only the build with fault points can use the stand-in. A normal build always talks to Google.

## Seen at Google on 2026-12-31

A normal build on macOS collected one label of a Google Workspace mailbox, with the audience **Internal** and MailArkiv at `http://localhost:8080`.

- **The sign-in works,** and Google accepts PKCE from a web client that also has a secret.
- **The access can be renewed.** The first sync archived all 825 messages. After a restart of MailArkiv, the next one signed in again without the owner and archived nothing twice.
- **Withdrawn access stops the source.** After the owner removed MailArkiv at Google, the next scheduled sync failed with `sign_in_rejected`, and the source needed attention. **Connect again** repaired it, and nothing was archived twice.
- **An internal app can use `http://localhost`.**
- **An external app can't be published with `http://localhost`.** The Cloud console says that **In production** "is restricted to projects using HTTPS URLs only" and names the clients to change. Google's pages on [clients](https://support.google.com/cloud/answer/15549257) and on [the audience](https://support.google.com/cloud/answer/15549945) don't mention this. So for mailboxes outside the operator's own organization, MailArkiv needs HTTPS with a public domain name, or an app password. In **Testing**, `http://localhost` stays possible, with access for 7 days.

## Not confirmed yet

These come from Google's documentation or are our assumptions. Check them with a real account, then update this section:

- whether the Gmail API has to be enabled in the project for IMAP
- the exact words of the replies for withdrawn access, a deleted client, and IMAP turned off by an administrator
- that 2,000 MB of messages stay below Google's own count, which may include more than their bytes
- the reply above 2,500 MB, if the owner's other mail programs use up the rest
- that a session ends about when its access token does

## Consequences

- An operator has to create a project and a client at Google, which takes longer than an app password. [The operator guide](../operator/google-mailboxes.md) has the steps. App passwords go on working.
- An operator outside a Workspace organization can connect up to 100 accounts, and each owner sees a warning that Google hasn't verified the app.
- A lost key, or a new client ID, means that every owner signs in again.
- A second provider needs its endpoints, its XOAUTH2 details, its own form, and a `sign_in` value. Only then decide what the two share.
