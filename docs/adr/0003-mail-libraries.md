# ADR 0003: Choose SMTP, IMAP, and MIME libraries

**Status:** Adopted, 2026-11-06. Amended 2026-12-11: journal reports no longer keep Microsoft 365 out of the first release. Amended 2026-12-25: our own SMTP server replaces `go-smtp`. Amended 2026-12-30: IMAP login is no longer password-only.

## Context

SMTP, IMAP, and MIME parsing are hard to get right, and all three handle untrusted input, so they justify dependencies. Each library must be maintained and pinned.

## Decision

| Need            | Library                          | Version adopted | Why                                                                                                                                          |
| --------------- | -------------------------------- | --------------- | -------------------------------------------------------------------------------------------------------------------------------------------- |
| SMTP intake     | None, our own server             | –               | `go-smtp`, our first choice, loses and damages mail ([amendment](#amendment-2026-12-25))                                                     |
| IMAP collection | `github.com/emersion/go-imap/v2` | v2.0.0-beta.8   | Development happens on v2. The v1 branch last changed in 2023                                                                                |
| MIME parsing    | `github.com/jhillyerd/enmime/v2` | v2.5.0          | Released on 2026-09-05. It collects part errors in `Envelope.Errors`, which fits our rule that a broken part can't remove a captured message |

We rejected `github.com/emersion/go-message` as our MIME parser because it has had no commit since February 2025. It stays in the build as an indirect dependency of `go-imap`.

### How we run enmime

We build enmime's parser with four options:

- `SkipMalformedParts(true)`, so a broken part becomes a problem on the message instead of ending the parse.
- `DisableTextConversion(true)`. Without it, enmime turns HTML into plain text when a message has no text part. We read text out of HTML ourselves, with the tokenizer the preview uses, so the index and the preview agree.
- `DisableCharacterDetection(true)`, so a declared character set is trusted instead of guessed over. An undeclared one is still guessed.
- `MaxMIMEParts(1000)`, as a backstop only.

`MaxMIMEParts` can't be the bound, because at the limit enmime fails the whole parse with `TooManyPartsError` and returns no parts. We want the parts before the bound to show and be searchable. enmime also has no depth limit, and its time grows with the square of the depth: 63 ms at 200 levels, 658 ms at 800, and no result within 300 s at 5,000.

So a boundary scanner of our own runs first. It reads only header blocks and delimiter lines, counts parts in document order, and tracks depth. At the 1,001st part, or a part 21 levels deep, it cuts the input and closes every boundary still open. enmime parses that shortened copy; the stored original never changes. The message gets "too many parts" or "nested too deeply" at the first part left out, and "message cut short" when the input ends with a boundary open. The scanner doesn't descend into `message/rfc822` parts, because enmime treats an attached message as one part. Every `mise run server:test` fuzzes it.

### What enmime brings

Importing enmime added 20 modules to `go.mod`, among them `inbucket/html2text`, `olekukonko/tablewriter` and its relatives, `fatih/color`, `goccy/go-json`, `cespare/xxhash`, `gogs/chardet`, `ssor/bom`, `cention-sany/utf7`, and `pkg/errors`. enmime imports `html2text` unconditionally, so all of them link into the binary even with text conversion off.

At adoption, enmime asked for `golang.org/x/net` v0.55.0, for which `govulncheck` reports GO-2026-6860. So `go.mod` requires newer `x/net`, `x/text`, and `x/sys` than enmime does, v0.62.0, v0.43.0, and v0.49.0 at adoption, and with those `govulncheck ./...` reported nothing. `mise run audit` keeps checking.

## Consequences

`go-imap/v2` is still a beta, and its API can change. We pin the exact version and accept the risk, since the alternative is a branch with no recent changes.

IMAP login is password-only in the first release. Microsoft 365 needs OAuth 2.0 for IMAP and sends journal mail as reports with the original attached, so it stays out of the first release ([#9](https://github.com/maltehedderich/mailarkiv/issues/9)). The [amendment](#amendment-2026-12-11) removes the second reason.

Raise the `x/net` pin when enmime's own version catches up, and drop it once enmime requires a fixed version.

Revisit `go-imap` when v2 reaches a stable release, and `enmime` if it stops being maintained or fails on real malformed mail.

## Amendment, 2026-12-11

The first release will show a journal report as the original message attached to it ([#32](https://github.com/maltehedderich/mailarkiv/issues/32)). Exchange Server, Exchange Online, and AWS WorkMail share the report format, so Microsoft 365 journal reports need only SMTP journal capture. Collecting Microsoft 365 mailboxes still needs OAuth 2.0 for IMAP and stays out of the first release.

## Amendment, 2026-12-25

This ADR first chose `github.com/emersion/go-smtp` v0.25.1 for SMTP intake. v0.26.0 passes on some cut messages as complete and never accepts others, so MailArkiv receives mail with its own server instead ([ADR 0022](0022-own-smtp-receiver.md)). `go-smtp` was never added to `go.mod`.

## Amendment, 2026-12-30

IMAP sources can sign in to Google with OAuth 2.0 ([ADR 0025](0025-oauth-sign-in-to-mailboxes.md)). `go-imap` takes a mechanism from `go-sasl`, which was an indirect dependency and is now a direct one. `go-sasl` doesn't have XOAUTH2, the only one that Google documents, so `internal/collect` has its own. Microsoft 365 mailboxes still can't be collected.

## Recoverable MIME parts

The parser checks three diagnostics against the decoded parts before recording problems. A blanket exception for malformed headers or structure would hide damaged mail.

- enmime reports a boundary on a text part against its parent. Ignore this diagnostic only when every report has a corresponding nonempty, error-free plain text or HTML leaf with no delimiter for that boundary in the decoded text.
- An empty nested leaf without headers or errors beyond the missing type is a placeholder. Skip it while keeping subsequent part numbers and counting it toward the part limit.
- A file can have a header such as `Content-Type: ; name="event.ics"`. Accept the missing type when the disposition is attachment with a filename, the decoded bytes are nonempty, and no other diagnostic affects the part. Keep the type unspecified regardless of the extension.

## Sender addresses

Go's `net/mail` rejects whitespace after a domain in `Anna Schmidt <anna@example.test >`. [RFC 5322 section 3.2.3](https://www.rfc-editor.org/rfc/rfc5322.html#section-3.2.3) permits it. If parsing fails on a single From field with one pair of angle brackets and an unquoted local part, remove only spaces and tabs immediately before `>`. Parse the entire field again and accept exactly one mailbox. This keeps the decoded name and prevents an address in the display name from standing in for a missing mailbox. Recipient fields use the original parser alone.

## Existing archives

The catalog stores broad problem kinds. Only rereading the original can distinguish these cases from damage. A catalog migration queues a [one-time recheck](../operator/processing.md) through the existing workers. This includes whole-message header warnings where the saved sender has a name but no address. A recovered sender triggers the same search update as a changed attachment mark.
