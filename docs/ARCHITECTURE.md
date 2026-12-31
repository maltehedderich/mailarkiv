# Architecture principles

The [engineering constitution](../.specify/memory/constitution.md) governs these choices. This document applies it to email capture, storage, and recovery.

## Shape of the system

Use a **Go modular monolith** that runs an HTTP API, ingestion connectors, and background jobs. Compile the SvelteKit frontend to static assets and serve it from the same Go application. Keep metadata and job state in **SQLite**, the search index in a Tantivy helper process that the server starts, and raw message files on local persistent storage.

No required Node.js process at runtime, no required Redis/message broker, and no required external search service. Operators install no search service, because the release includes the helper. Single-node operation is a deliberate v1 constraint.

## Conceptual components

| Responsibility      | What it owns                                                                    |
| ------------------- | ------------------------------------------------------------------------------- |
| Source adapters     | SMTP intake, IMAP synchronization, manual imports                               |
| Durable capture     | Safely persisting the original message and recording the ingestion attempt      |
| Catalog             | Message metadata, source observations, and processing state                     |
| Processing          | MIME parsing, attachment extraction, derived metadata, bounded background work  |
| Search              | Indexing and queries; an entirely rebuildable projection of catalog and content |
| Retrieval, deletion | Viewing, original-byte export, integrity verification, permanent deletion       |
| Policy and identity | Authentication, authorization, audit trail                                      |

The constitution's rules for modules apply. `internal/testkit/archtest` checks two of them: which modules each module may import, and that only a table's owning module writes to it. A new module or table needs an entry there. HTTP, ingestion, CLI, and job adapters reuse the owning module's business operations and authorization rules.

## Non-negotiable data model concepts

- **Raw message:** The exact RFC 5322/MIME bytes as received, with a content hash. Do not rewrite the source file to normalize headers or encodings.
- **Source observation:** Where and when that message was seen (the source and envelope sender of an SMTP delivery, mailbox and source ID, or import). One raw blob may have multiple observations.
- **Derived content:** Parsed fields, extracted text, previews, and search documents. For a journal report, also the message inside it and the report's envelope. Safe to regenerate.
- **Processing status:** Explicit, typed capture and processing states with defined transitions. Record retry attempts separately so retry history does not obscure the current state.

`Message-ID` is useful for display and correlation, **not** a reliable unique identifier. Deduplicate identical raw bytes without discarding distinct source observations or their source context. Any future cross-organization deduplication needs explicit isolation analysis.

A journal report is the raw message. Exchange Server, Exchange Online, and AWS WorkMail send the same envelope format, [MS-XJRNL](https://learn.microsoft.com/en-us/openspecs/exchange_server_protocols/ms-xjrnl/1972c2c4-edcc-467c-a3ee-199ff0a2342d): a text part listing the envelope sender and recipients, Bcc included, and the journaled message attached unaltered as `message/rfc822`. Processing, not capture, reads both, so a report that fails to parse can't affect the captured bytes. The list, preview, and search show the journaled message when the report's history makes it trusted ([ADR 0019](adr/0019-journal-report-trust.md)), and the report as received otherwise. Download and export return the report.

## Reliability rules

Prefer observable correctness over ingestion throughput, and a supported recovery path with reproducible tests over a successful demo.

1. **SMTP:** Acknowledge with `250` only after the raw message is durably persisted. Temporary storage failure returns a transient SMTP error so the upstream can retry.
2. **IMAP:** Persist the message before advancing the durable checkpoint. Reconnects and retries must be idempotent.
3. **Crash consistency:** File storage and SQLite are not one atomic transaction, so capture always follows this order: write a temp file on the same filesystem, fsync it, rename it to its content-addressed path, fsync the directory, commit to SQLite, then acknowledge. A crash leaves at most an unreferenced blob, and a retry of the same bytes reuses it. Startup recovery removes temp files and never deletes a blob; it and Check integrity list unreferenced ones. SQLite runs in WAL mode with `synchronous=FULL` and one writer connection, because with `NORMAL` a commit can roll back after power loss and break rule 1.
4. **Parsing failures:** A broken MIME part or attachment can fail processing but cannot remove an already captured raw message.
5. **Index failures:** Search is never the archive's source of truth. Index data is versioned and rebuildable; the UI makes lag/failure visible.
6. **Verification:** Check integrity, started from the status screen, reads every original that a message references and compares it with its hash, lists missing and damaged originals and unreferenced blobs, and runs SQLite's own consistency checks on the catalog. Before it reports an original, it looks again: at the message's row for a missing or damaged one, and under the exclusive lock on the blobs directory for an unreferenced one, so a capture or deletion beside it causes no finding. It doesn't check the search index, which can be rebuilt.
7. **No overclaiming:** Hashes alone do not provide immutable/WORM compliance, and mailbox polling cannot guarantee capture of messages deleted before synchronization.
8. **Network and jobs:** Every network call has a timeout. Define failure, retry, and recovery behavior at network and asynchronous boundaries. Retried operations must be idempotent wherever duplicates would be harmful.
9. **Deletion:** Administrators can permanently delete one message in any processing state, or a selection from Processing problems; both share one operation. A waiting or running export protects its messages. One SQLite transaction verifies eligibility (the message exists, or every selected ID still has processing problems), removes all source observations, enqueues pending cleanup, and writes an audit entry holding only the administrator ID, timestamp, and message ID, with no message content. Only pending cleanup retains the blob hash. Cleanup runs in order and resumes on restart: the indexer serializes removal with writes to active and building generations and waits for commit and reload (while search rejects answers overlapping a pending removal) before releasing originals. Capture holds a shared lock on the blobs directory through its catalog commit, including during host imports; cleanup takes the exclusive lock, verifies no new capture claimed the hash, unlinks the unclaimed file, and fsyncs its directory before marking the item complete. Backups keep their copy until rotation expires it, and re-delivering the same bytes archives them as a new message.

   Retrying a message, or reading it again after an upgrade or a change of trust, replaces its derived summary, list date, state, and problems atomically and queues the search index updates it needs, while preserving monotonic processing sequence numbers across deleted rows.

10. **Backup:** `mailarkiv backup` writes one plain tar file beside a running server ([ADR 0018](adr/0018-backup-archive-format.md)): a header naming the format, every original the catalog snapshot references, each checked against its hash as it's read, a `VACUUM INTO` copy of the catalog without sessions, sign-in limits, or index state, and a completion record of checksums and counts. The snapshot can't reference a blob added later; an original deleted during the backup is left out and counted. The index isn't backed up, and the restored server builds it. `mailarkiv restore` fills only a new or empty directory, checks every entry against the completion record, and keeps `.restore-in-progress` there until everything is checked and durable, so every command refuses an unfinished restore.
11. **Export:** Export a ZIP of byte-exact `.eml` files with a manifest of SHA-256 hashes and source metadata. mbox escapes `From ` lines, so it can't keep the bytes exact. Entries are stored, not compressed, and named by their content hash, and `manifest.json` comes last, so a file cut short has no complete manifest ([ADR 0012](adr/0012-export-file-format.md)). The file goes to the browser's own download while the server writes it ([ADR 0011](adr/0011-exports-use-the-browser-download.md)).

## Search index

[ADR 0007](adr/0007-tantivy-search-process.md) records this decision and [its measurements](https://github.com/maltehedderich/mailarkiv/blob/f61d6a1/docs/research/search-benchmark/README.md). The batch, rebuild, and disk rules come from the production failures in [ADR 0001](adr/0001-embedded-bleve-for-search.md).

- Run Tantivy in a Rust helper process that the Go server starts and supervises. The server talks to it over pipes on its standard input and output, so it has no address another process could connect to. The server enforces authorization before every call and gives each call a timeout.
- A helper crash stops search and indexing, not capture. The server restarts the helper with a backoff and shows search as unavailable. After repeated crashes, mark the index failed and rebuild it. Releases still ship a systemd unit and a container restart policy for the server itself.
- Turn off automatic merges, which report failure only through a `log` warning. The server asks the helper for maintenance after 50 commits or 10 minutes, but not while indexing is paused for low disk space, because a merge writes its new segment before the old files go. Each run returns the merges that failed. After three failed runs in a row, mark the index as needing a rebuild.
- Index in bounded batches. Mark a message indexed, for that index version, only after the helper confirms `commit` returned.
- Tantivy has no primary key, so `add_document` alone creates a duplicate. In each batch, delete a document's ID before adding it, so re-indexing is harmless and a rebuild can resume from the marks.
- Keep one writer open for the helper's lifetime, and run `garbage_collect_files` after each maintenance run, because a failed merge can leave unreferenced files behind.
- Rebuild in a new directory and swap when done, so the old index keeps serving.
- Stop indexing when free disk space falls below a set threshold, so the index can't use up the space capture needs.
- Deleting a document hides it from search after the next commit, but its text stays in segment files until a merge rewrites them. Normal index maintenance handles merging. Deletion does not force a full merge. A full merge at 5 million messages took 8 minutes and wrote 5.4 GiB.
- Index message text, sender, recipients, date, subject, and attachment filenames. Do not extract attachment contents.
- Analyze text with lowercasing only, without stemming or stop words, and query with prefix matching. Mail mixes languages, and a wrong choice costs one rebuild.
- Keep search within these targets at 5,000,000 messages on a host with 4 cores and 8 GiB of memory: a 95th percentile under 1 second for newest-first searches, prefix terms included, a full rebuild within 8 hours, and under 1 GiB allocated by search. [The sizing test](research/search-sizing/README.md) met all three on 2026-11-26, with 461 ms across all searches with prefix words. A 2-character prefix alone took 2.1 s. `mise run sizing` repeats the test.

## Technology direction

| Area            | Choice                                                                                                     | Revisit when                                                |
| --------------- | ---------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------- |
| HTTP/API        | Go `net/http`                                                                                              | Routing or client-contract needs justify additional tooling |
| UI              | SvelteKit + TypeScript, static output                                                                      | Dedicated SSR service only with a proven need               |
| Metadata/jobs   | SQLite via `modernc.org/sqlite`, with migrations and durable job claims                                    | PostgreSQL if true multi-node operation is needed           |
| Search          | Tantivy in a supervised Rust helper process                                                                | Tantivy misses measured search, memory, or rebuild targets  |
| Raw storage     | Local filesystem, SHA-256 content-addressed blobs at `blobs/ab/cd/<hash>`, plain files without compression | Users require object storage or retention guarantees        |
| Email protocols | Our own SMTP server ([ADR 0022](adr/0022-own-smtp-receiver.md)), `go-imap/v2`, `enmime/v2`                 | A current source requires another protocol or provider      |

The [architecture decision records](adr/) explain why each dependency was adopted. Current pinned versions live in `go.mod`, `mailarkiv-search/Cargo.toml`, `frontend/package.json`, and `mise.lock`; `mise run audit` checks them for known vulnerabilities.

## Security and privacy from the first slice

- Require authentication for archived content. Enforce authorization server-side on every operation and deny by default, including direct API requests. Limit administration and source ingestion separately, and give credentials only the permissions they need.
- Whoever opens a new archive first creates its first account, in the browser and without proving that they run the server. The archive is empty then, and the server listens only on the loopback address unless the operator changes that. The operator can set a code that setup asks for. Setup closes for good once there is an account or mail.
- Every account is an administrator's and sees the whole archive. Source observations already record the source, so per-source access can come later with an index rebuild.
- People sign in with a password or, in the enterprise edition, through an OpenID Connect provider. That edition is a second program, which adds the provider through a hook ([ADR 0021](adr/0021-sign-in-routes-from-another-program.md)). It proves who someone is, and `internal/identity` decides which account that opens. Both ways store the session through one function, which refuses disabled accounts ([ADR 0024](adr/0024-provider-sign-in-and-account-links.md)).
- The enterprise edition can turn on an access log. The server then saves who asks for what before it reads anything for the request, and refuses the request when it can't. A record holds IDs and no content. Every route says what it records, and one that doesn't say answers 403 ([ADR 0026](adr/0026-access-log-in-the-catalog.md)).
- Parse untrusted API and protocol input into precise types at the boundary. Treat email headers, HTML, attachments, and filenames as untrusted content. Preserve raw bytes even when content parsing fails.
- Unwrap a journal report only when it came from an import, or from an IMAP or SMTP source that an administrator marked as sending journal reports ([ADR 0019](adr/0019-journal-report-trust.md)). An ordinary mailbox receives mail from anyone, a mail server that sends plain copies passes it on, and the message attached to a crafted report never passed the SPF, DKIM, and DMARC checks the receiving server ran, while its envelope can list invented Bcc recipients.
- Serve HTML previews from their own endpoint with CSP `sandbox` and `default-src 'none'`, and show them in a sandboxed iframe. The browser then blocks scripts and remote content, so the first release needs no HTML sanitizer library. The CSP may allow three more things and nothing else:
  - Inline styles.
  - `data:` images, so the server can replace `cid:` references with the message's own embedded images. The CSP, not that rewrite, keeps the preview off the network, so a rewrite bug can hide an image but can't cause a request.
  - `https:` images, only in a preview requested after an administrator chooses to load images for that one message.
- Send previews with `Referrer-Policy: no-referrer`, so loaded images don't reveal the preview's address. The browser loads remote images directly. The server never fetches addresses found in mail, because that would let mail reach hosts on the server's network.
- Accept SMTP deliveries only over TLS, from the networks an administrator allowed for a source, and to that source's secret address. Drop every other network before reading from it. Serve at most 50 connections at once, each for at most 1 hour and 5 minutes of silence, and take at most 150,000,000 bytes per message and 100 recipients per delivery.
- Keep secrets and personal data out of the repository, logs, error reports, and analytics. This includes message bodies, subjects, addresses, and attachment filenames containing personal data. Use synthetic mail fixtures and diagnostics that explain failures without copying private content.
- Disk encryption is the operator's job, and the documentation says so. The app encrypts only what signs in to mailboxes, with a key kept outside the data directory, so a stolen backup alone doesn't expose it. That is IMAP passwords, and Google's refresh tokens and client secret ([ADR 0025](adr/0025-oauth-sign-in-to-mailboxes.md)). Operators back up that key separately.
