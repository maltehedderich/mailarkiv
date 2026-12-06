# Feature Specification: Export Selected Mail

**Feature Branch**: `004-export-selected-mail` (not created yet; this repository has no branch hook)

**Created**: 2026-12-06

**Status**: Draft

**Input**: User description: `/speckit-specify` with no text, run right after reading [issue #5](https://github.com/maltehedderich/mailarkiv/issues/5), "Slice 4: Export selected mail". The issue stays the record of scope and completion requirements.

## Scope

An administrator selects messages in the message list or in search results and exports them. The browser saves one ZIP file with each message's original bytes, a checksum file, and a manifest that lists each message's hash and where MailArkiv got it. If anything is missing from the file, the administrator is told before they rely on it. This is MVP slice 4 of 7. It reuses the Slice 1 check of each original against its content hash and the history that Slices 1 and 2 record, and it changes nothing in the archive.

**In scope**

- Selecting messages in the message list and in search results, across pages, up to 10,000 per export.
- Selecting every result of a search, up to the same limit.
- One ZIP file per export: each original as an `.eml` file named by its content hash, a `SHA256SUMS` file, and a `manifest.json` file with hashes and each message's history.
- Checks of every original before and during the export, and the export's progress and outcome on the page.
- The same access rules as the rest of MailArkiv, including for direct requests.
- Originals found missing or damaged during an export on the status screen, in the problem count, and in the server log, and a log entry for each export.
- Operator documentation of the export file, its manifest, and what it guarantees.

**Excluded**

| Excluded from this slice                                                                        | Where it belongs       |
| ----------------------------------------------------------------------------------------------- | ---------------------- |
| mbox export, which escapes `From ` lines and so can't keep the bytes exact                      | Not planned            |
| Deleting messages, and what happens to a selection or a running export when one is deleted      | Slice 5 (#13)          |
| Integrity scan of the whole archive, backup and restore                                         | Slice 6 (#8)           |
| SMTP journal capture, and journal envelopes in the manifest                                     | Slice 7 (#2)           |
| Restoring mail into a mailbox                                                                   | Future (#6)            |
| Limiting exports to the sources an administrator may see                                        | Future (#7)            |
| Audit entries for exports, and signed or externally anchored manifests                          | Future (#10)           |
| PST and mbox import                                                                             | Future (#12)           |
| Importing an export, or several `.eml` files, in one step                                       | No issue owns this yet |
| More than 10,000 messages in one export, and resuming a broken transfer                         | No issue owns this yet |
| Exports kept on the server for later, scheduled, or sent anywhere but the browser               | No issue owns this yet |
| A list of subjects, senders, and dates in the export, or file names made from them              | No issue owns this yet |
| Password-protected or encrypted ZIP files                                                       | No issue owns this yet |
| Exporting from the command line                                                                 | No issue owns this yet |
| Exporting single attachments, or mail as PDF                                                    | No issue owns this yet |

## User Scenarios & Testing *(mandatory)*

All four stories are required before this slice is done. Priorities set the build order.

An **administrator** is anyone with a local account. An **operator** runs the server and can use its host. The **selection** is the set of messages an administrator has chosen for the next export. An **export** is one run that sends one ZIP file to the administrator's browser. A message's **history** is the list of imports and collections that Slices 1 and 2 record for it, as its history drawer shows them.

### User Story 1 - Export selected messages with where they came from (Priority: P1)

An administrator selects messages, presses Export, and the browser saves a ZIP file. Each message in it is byte for byte the archived original, and the manifest says where and when MailArkiv got it.

**Why this priority**: This is what the slice promises. An archive that can't hand its mail back, with proof that the bytes are unchanged and where they came from, can't serve a legal request, an audit, or a move to another system.

**Independent Test**: Import synthetic messages, import one again under another name, and collect others from a test IMAP server in two folders. Select messages on two pages, export them, and extract the file with a common ZIP tool. Compare each file's SHA-256 with the input, run `sha256sum -c SHA256SUMS`, and compare the manifest with the expected histories.

**Acceptance Scenarios**:

1. **Given** the message list, **When** the administrator selects 3 messages on page 1 and 2 on page 2, **Then** the page shows 5 selected, their total size, Clear, and Export.
2. **Given** 5 selected messages, **When** the administrator presses Export, **Then** the browser saves `mailarkiv-export-<time>.zip` without leaving the page, and the page shows the export's progress and then Sent with 5 messages.
3. **Given** that file, **When** it is extracted, **Then** it holds `messages/` with 5 `.eml` files named by content hash, each with exactly the archived bytes, and `SHA256SUMS` and `manifest.json` beside it.
4. **Given** that file, **When** `sha256sum -c SHA256SUMS` or `shasum -a 256 -c SHA256SUMS` runs in the extracted folder, **Then** every file passes.
5. **Given** a message imported twice under different names and collected from one folder, **When** it is exported, **Then** its manifest entry lists all three history entries, oldest first: each import with its time, account email address, and file name, and the collection with its time, source name, server, user name, folder, and the time the mail server received it.
6. **Given** a message whose source was removed, **When** it is exported, **Then** its collection entries still name the source, server, user name, and folder.
7. **Given** messages that are Not processed yet or Couldn't be read, **When** they are exported, **Then** their originals are in the file like any other.
8. **Given** an exported `.eml` file, **When** it is imported into the same archive, **Then** the result is Already archived, and when it is imported into a new installation, its content hash is the same.
9. **Given** a selection, **When** the administrator moves to another page, opens a message and goes back, or reloads the tab, **Then** the selection is unchanged.
10. **Given** a selection, **When** the administrator changes the search's words or filters, presses Clear, or signs out, **Then** the selection is empty.
11. **Given** 10,000 selected messages, **When** the administrator selects one more, **Then** it isn't selected, and the page says that one export holds at most 10,000 messages.
12. **Given** an export that finished, **When** the administrator presses Export again, **Then** the selection is still there, and a second file with the same `.eml` files and the same `SHA256SUMS` is saved.

---

### User Story 2 - Know when an export is incomplete (Priority: P1)

An export that is missing messages, or whose transfer broke off, never passes for a complete one. The page says what happened, and the file itself shows it.

**Why this priority**: An export is often handed to someone else and kept as the record. A file that quietly lacks messages is worse than no file, because nobody looks for what they think they have.

**Independent Test**: Remove or damage stored originals before Export is pressed and while an export runs. Cut transfers at several points by dropping the connection, cancelling the download, stopping the server, and ending the session. For each case, check the page, the browser's download state, the file, the manifest, the status screen, and the log.

**Acceptance Scenarios**:

1. **Given** a selected message whose stored original is missing, or has another size than recorded, **When** the administrator presses Export, **Then** nothing downloads, and the page names that message with the reason and offers to export the others.
2. **Given** that offer, **When** the administrator accepts it, **Then** the named messages leave the selection, the file holds every other message, and the outcome is Sent.
3. **Given** an export that started, **When** a selected original is damaged before the export reaches it, **Then** the file holds every other message, `SHA256SUMS` doesn't list the damaged one, the manifest's result is Incomplete and lists the message as left out because its stored original is damaged, and the page shows Incomplete with the number left out.
4. **Given** a message left out of an export, **When** an administrator opens the status screen, **Then** it lists Stored original missing or Stored original damaged with the message's internal ID, and the problem count includes it.
5. **Given** an export in progress, **When** the connection drops, the browser's download is cancelled, the server stops, or the session ends, **Then** the browser marks the download as failed, the page shows Stopped, and the partial file has no complete `manifest.json`.
6. **Given** an export whose browser stops reading, **When** 60 seconds pass without progress, **Then** the export stops, and the page shows Stopped.
7. **Given** an export in progress, **When** the administrator moves to another screen in MailArkiv, **Then** the export's progress and outcome still show.
8. **Given** the server restarted during an export, **When** the page reaches MailArkiv again, **Then** it shows Stopped and says that MailArkiv restarted.
9. **Given** an export prepared but never fetched, **When** the browser hasn't started the download within 60 seconds, **Then** the page shows Not started and says that the browser didn't start the download.
10. **Given** any export, **When** the operator reads the log, **Then** it has one entry when the export starts and one when it ends, with the time, the export's ID, the administrator's internal account ID, the counts, the bytes sent, the outcome, and the internal IDs of messages left out, and no message content.

---

### User Story 3 - Keep exports closed to anyone not signed in (Priority: P1)

Only a signed-in administrator can start an export, download it, or follow its progress, including through direct requests. A request can't add a message to an export that the requester couldn't download alone.

**Why this priority**: An export moves many messages at once. A gap here exposes more of the archive than any other single request.

**Independent Test**: Send direct requests that start an export, download one, and read its progress with no session, an expired session, a signed-out session, another administrator's session, and a request forged from another website. Send export requests with malformed, repeated, and unknown message IDs, with none, and with 10,001. Check that each is denied and returns no byte of mail or manifest.

**Acceptance Scenarios**:

1. **Given** no session, or an expired or signed-out one, **When** a direct request starts an export, downloads one, or reads its progress, **Then** it is denied and returns no mail data.
2. **Given** a signed-in administrator's browser visiting another website, **When** that site submits an export or opens an export's download address, **Then** it is rejected and nothing downloads.
3. **Given** an export started in one session, **When** another session requests its file, or the same session requests it a second time, **Then** no byte is sent.
4. **Given** a direct request naming a message ID that is malformed, repeated, or not in the archive, or naming no messages or more than 10,000, **When** it arrives, **Then** it is refused as a whole and nothing downloads.
5. **Given** two administrators, **When** either exports any message, **Then** the export is allowed, because every administrator sees the whole archive.
6. **Given** another website, **When** it embeds an export address in a frame, **Then** the browser refuses to show it.

---

### User Story 4 - Select every result of a search (Priority: P2)

An administrator selects all results of a search at once, including those on pages they haven't opened.

**Why this priority**: Most export requests describe mail by sender, recipient, or date, such as "all mail with this customer in 2025". Ticking 50 rows per page across many pages is slow and error-prone.

**Independent Test**: Import synthetic messages with known senders and dates. Run searches with 1, 312, 10,000, and 10,001 results, select all, and compare the selection with the expected set.

**Acceptance Scenarios**:

1. **Given** a search with 312 results, **When** the administrator selects all results, **Then** all 312 are selected, including those on pages not opened, and the page shows the count and total size.
2. **Given** results that say some messages can't be included yet, **When** the administrator selects all results, **Then** the page says that those messages aren't selected.
3. **Given** a search with more than 10,000 results, **When** the administrator looks for Select all, **Then** it isn't offered, and the page says to narrow the search to 10,000 results or fewer.
4. **Given** all results selected, **When** a message that matches the search is archived afterward, **Then** it isn't added to the selection.
5. **Given** all results selected, **When** the administrator clears one row, **Then** every other result stays selected.
6. **Given** the full message list with 10,000 messages or fewer, **When** the administrator selects all, **Then** every message in the archive is selected.
7. **Given** search is Unavailable, **When** the administrator uses the message list, **Then** selecting rows and exporting still work, and Select all for a search isn't offered.

### Edge Cases

- **One message**: Exported like any selection, as a ZIP file with one `.eml` file.
- **A message of 150,000,000 bytes**: Exported in full.
- **An export over 4 GiB**: Opens and extracts in the built-in ZIP tools of Windows and macOS and in common Linux tools.
- **Same bytes archived again while an export runs**: The file is unchanged. The manifest shows the history as it was when the export started, so the new entry isn't in it.
- **Source renamed after selection**: The manifest shows the name it had when the export started.
- **File names, folder names, and user names with control or bidirectional characters, HTML, or `../`**: Kept exactly as recorded in the manifest, as text. They never become a path in the ZIP file, because files are named by content hash.
- **Two exports at once**, from two tabs or two administrators: Both run. Each has its own progress and outcome.
- **Tab closed during an export**: The browser keeps saving the file. The page's report is lost, and the manifest still records the result.
- **MailArkiv can't be reached while an export runs**: The page says that progress can't be shown and keeps trying. It never shows Sent without hearing it from MailArkiv.
- **The browser blocks or asks about the download**: If the browser hasn't fetched the file within 60 seconds, the outcome is Not started, and the page says the browser didn't start the download.
- **Session ends during an export**: The export stops before its next message, and the sign-in page opens as Slice 1 sets out.
- **Disk nearly full on the server**: The export writes nothing to the server's disk, so it can't take space from capture.
- **Search Unavailable**: Rows in the message list can still be selected and exported. Selecting all results of a search needs search.
- **A message selected in the full list and found again in a search**: The selection belongs to one list or one search, so changing to the search clears it first.

## Requirements *(mandatory)*

### Functional Requirements

**Selection**

- **FR-001**: Every row in the message list and in search results MUST have a control that selects it. A control MUST select or clear every row on the current page. While messages are selected, the page MUST show how many and their total size, with Clear and Export.
- **FR-002**: The selection MUST belong to one list or one search in one tab. It MUST last across pages of that list or search, opening a message and going back, going back to the list from another screen, and reloading the tab. Pressing Clear, changing the search's words or filters, and signing out MUST empty it. Exporting MUST NOT empty it.
- **FR-003**: One export MUST hold at least 1 and at most 10,000 messages. The interface MUST NOT let a selection pass 10,000 and MUST say why when an action would.
- **FR-004**: Administrators MUST be able to select every result of a search, and every message in the full list, when there are 10,000 or fewer. Selecting all MUST take the messages that match at that moment, and messages archived later MUST NOT join the selection. When a search has more than 10,000 results, the page MUST say to narrow it to 10,000 or fewer. When results can't include some messages yet, the page MUST say that those aren't selected.

**Export file**

- **FR-005**: An export MUST produce one ZIP file named `mailarkiv-export-<YYYYMMDD>T<HHMMSS>Z.zip`, from the time the export started in UTC. Its entries MUST come in this order: each exported original as `messages/<content hash>.eml`, in the list's order; then `SHA256SUMS`; then `manifest.json`, last.
- **FR-006**: Each `.eml` file MUST hold exactly the stored original's bytes, with no change to line endings, encoding, or anything else. Extracting the file with common ZIP tools in their default settings MUST give those bytes. Each message MUST appear at most once.
- **FR-007**: `SHA256SUMS` MUST list each exported file's SHA-256 in lowercase hex and its path within the file, one per line, in the format that `sha256sum -c` and `shasum -a 256 -c` check. It MUST list exactly the `.eml` files in the ZIP file.
- **FR-008**: `manifest.json` MUST record the manifest format version, the MailArkiv version, the time the export started, the exporting administrator's email address, the result (Complete or Incomplete), the numbers of messages selected, exported, and left out, and one entry for each selected message, in the list's order.
- **FR-009**: Each manifest entry MUST record the message's path in the file, or none when it was left out; its SHA-256; its size in bytes; its MailArkiv message ID; when MailArkiv first archived it; whether it was exported or left out, and why; and its history, oldest first.
- **FR-010**: Each history entry in the manifest MUST record its kind and when MailArkiv recorded it. An import MUST also record the account's email address and the supplied file name, or none. A collection MUST also record the source name, server, user name, folder, and the time the mail server reports receiving the message, or unknown. These MUST match what the message's history drawer shows.
- **FR-011**: Manifest values MUST be the recorded values exactly, without the neutralizing that screens apply to untrusted text. Times MUST be in UTC with the offset written, to the millisecond. The operator documentation MUST describe every field of format version 1. A later change MUST either keep every version 1 field readable as documented or raise the version.
- **FR-012**: The manifest MUST describe the archive as it was when the export started. History entries recorded later MUST NOT appear in it.
- **FR-013**: A file over 4 GiB MUST open in the built-in ZIP tools of Windows and macOS and in common Linux tools.

**Delivery and outcome**

- **FR-014**: Pressing Export MUST start the browser's own download of the file once the checks in FR-015 pass, without leaving the page. MailArkiv MUST send the file as it writes it and MUST NOT store the file or a copy of any message on the server.
- **FR-015**: Before the download starts, the system MUST check that every selected message is in the archive and that its stored original exists with its recorded size. If any doesn't, nothing MUST download, and the page MUST name those messages with the reason, Stored original missing or Stored original damaged, and offer to export the others. Accepting MUST remove the named messages from the selection and export the rest.
- **FR-016**: As the export reaches each message, the system MUST check its stored original against its content hash before adding it, as Slice 1 does for a download. An original that is missing or doesn't match MUST be left out, the export MUST continue with the next message, and the manifest MUST list the message as left out with the reason. The result MUST then be Incomplete.
- **FR-017**: Every export MUST be in one of these states, and the page MUST show it:

| State       | When                                                                                                                                        | What the administrator is told                                                                                     |
| ----------- | ------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------ |
| Not started | The selection was refused, an original failed the check before the download, or the browser didn't fetch the file within 60 seconds       | Why. For failed originals, which messages, and a way to export the others                                           |
| Sending     | MailArkiv is sending the file                                                                                                               | Messages sent out of messages in the export                                                                        |
| Sent        | MailArkiv sent the whole file, and it holds every selected message                                                                          | The number of messages and the size, and that the browser's download list shows when the file is saved             |
| Incomplete  | MailArkiv sent the whole file, but left out messages whose originals failed their check during the export                                   | How many were left out and why, and that the manifest lists them                                                   |
| Stopped     | The transfer broke off: the connection dropped, the download was cancelled, no progress for 60 seconds, the server stopped, or the session ended | The file is incomplete and can't be used. Export again                                                             |

- **FR-018**: A transfer that breaks off MUST end so that the browser marks the download as failed and never as complete. Because `manifest.json` comes last, a file cut short MUST NOT contain a complete manifest.
- **FR-019**: A transfer with no progress for 60 seconds MUST stop. When the session that started an export ends, through sign-out, expiry, or a password change, the export MUST stop before its next message. When the server shuts down, an export MUST stop within the shutdown grace period.
- **FR-020**: The page MUST show an export's state from Export until the administrator dismisses its outcome, including after moving to another screen in MailArkiv. When the page can't reach MailArkiv, it MUST say that it can't show the export's progress and keep trying, and MUST NOT show Sent or Incomplete without hearing it from MailArkiv. When MailArkiv restarted during an export, the page MUST show Stopped and say so.

**Access**

- **FR-021**: Starting an export, downloading its file, and reading its state MUST require a signed-in administrator, deny by default, and reject requests forged from another website, under the Slice 1 rules. Other websites MUST NOT be able to embed an export address in a frame.
- **FR-022**: Every message in an export MUST pass the same access rule as downloading that message alone. Every administrator MUST be able to export every message, because every administrator sees the whole archive.
- **FR-023**: A request with no message, more than 10,000 messages, or a message ID that is malformed, repeated, or not in the archive MUST be refused as a whole, and nothing MUST download.
- **FR-024**: An export's file MUST be sent at most once, only to the session that started the export, and only if requested within 60 seconds of the start. Any other request for it MUST receive no byte of mail or manifest.

**Status and log**

- **FR-025**: An original found missing or damaged by an export MUST be recorded under the Slice 1 categories Stored original missing or Stored original damaged, with the message's internal ID. It MUST show on the status screen and count in the problem count. A transfer the browser or network broke off MUST NOT count as a failure, because the administrator sees Stopped, as Slice 1 does for a dropped upload.
- **FR-026**: Every export MUST go to the server log when it starts and when it ends, with the time, the export's ID, the administrator's internal account ID, the numbers of messages selected, exported, and left out, the bytes sent, the outcome, and the internal IDs of messages left out. The log and the status screen MUST NOT contain subjects, message addresses, account email addresses, file names, source names, server names, user names, folder names, or search words.

**All screens**

- **FR-027**: Selection, Export, and the export's states MUST meet the Slice 1 rules for accessibility (WCAG 2.2 AA, keyboard alone), width (360 px with no horizontal page scrolling), and data that can't be loaded (a message and Try again, never an empty list or a zero count). Changes to the selection count and every export state MUST be announced to screen readers.

**Documentation**

- **FR-028**: Operator documentation MUST describe the export file: its name, its layout and order, every manifest field and the format version, and how to check the files with `SHA256SUMS` on Linux, macOS, and Windows. It MUST explain how to recognize an incomplete export: the ZIP file doesn't open, `manifest.json` is missing or cut short, or the manifest's result is Incomplete. It MUST state the 10,000-message limit and what an export guarantees: the original bytes and their hashes, as archived. It MUST say what an export doesn't guarantee: the manifest isn't signed, so it can't prove that nobody changed the file after it left MailArkiv. It MUST say that an export holds the mail it contains and needs the same protection, that manifest values come from importers, mail servers, and IMAP folders and must be treated as untrusted, and how to import an exported message again.

### Key Entities *(include if feature involves data)*

- **Selection**: The messages chosen for the next export, by internal message ID, in one tab, for one list or search. At most 10,000. It holds no message content.
- **Export**: One run from Export to its outcome: who started it, in which session, when, the messages in it, its state, the messages sent so far, the bytes sent, and the messages left out with reasons. It lasts only while the server runs.
- **Export file**: The ZIP file one export sends: the originals, `SHA256SUMS`, and `manifest.json`, in that order.
- **Manifest**: The export's record of itself: format version, MailArkiv version, start time, exporting administrator, result, counts, and one entry per selected message.
- **Manifest entry**: One message's path, SHA-256, size, MailArkiv ID, first archive time, whether it was exported and why not, and its history.
- **History entry**: As in Slices 1 and 2, one import or collection of a message. The manifest copies what the history drawer shows.
- **Failure event**: As in Slice 1. Exports add no categories; they record Stored original missing and Stored original damaged.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: For every sample in the Slice 1 test set (valid mail, broken MIME, non-UTF-8 text, no `Message-ID`, mixed line endings, NUL bytes, no final line break, and a file of exactly 150,000,000 bytes), both imported and collected over IMAP, the exported file's SHA-256 equals the input's, its name, its `SHA256SUMS` line, and its manifest entry. Importing it again shows Already archived, and importing it into a new installation gives the same content hash.
- **SC-002**: For a fixed set of messages with single and repeated imports, imports without a file name, collections from two sources and two folders, a removed source, and an unknown received time, every manifest entry lists exactly the expected history, in the expected order.
- **SC-003**: For every complete export the tests produce, `sha256sum -c SHA256SUMS` passes in the extracted folder, and every hash in the manifest equals the hash of its file.
- **SC-004**: None of the requests without a valid session (no session, expired, signed out, forged cross-site), from another session, repeated, or later than 60 seconds returns any byte of mail or manifest. None of the requests with a malformed, repeated, or unknown ID, with no ID, or with 10,001 IDs downloads anything.
- **SC-005**: When an original is removed or damaged before Export is pressed, no download starts and the page names the message. When it is damaged after the check and before its turn, the file leaves it out, the manifest's result is Incomplete and names it, the page shows Incomplete, and the status screen and log record it by the next page refresh.
- **SC-006**: When a transfer is cut inside a message, between messages, and inside the manifest, by a dropped connection, a cancelled download, a server stop, and the session ending, in every browser the end-to-end suite runs, the browser marks the download as failed, the page shows Stopped, and no partial file contains a complete `manifest.json`.
- **SC-007**: On a host with 4 cores and 8 GiB of memory, an export of 10,000 messages totalling 1 GB starts saving within 5 seconds of pressing Export, MailArkiv sends it within 2 minutes over a local connection, and the server's memory use rises by under 100 MB during it.
- **SC-008**: An export over 4 GiB extracts byte for byte with the built-in ZIP tools of Windows 11 and macOS and with `unzip` and `bsdtar` on Linux.
- **SC-009**: With marker strings in subjects, addresses, bodies, file names, source names, server names, user names, folder names, account email addresses, and search words, no marker appears in the log or on the status screen after exports that end in each state.
- **SC-010**: Selecting messages on two pages, exporting them, and reading the outcome can be done by keyboard alone, and at 360 px wide with no horizontal page scrolling.
- **SC-011**: Selecting all results of a search with 10,000 results takes under 3 seconds, and the selection equals the search's results.

### Issue #5 acceptance criteria

| Issue criterion                                                           | Requirements                   | Outcome                |
| ------------------------------------------------------------------------- | ------------------------------ | ---------------------- |
| Export preserves original message bytes and useful source metadata        | FR-006, FR-008 to FR-012       | SC-001, SC-002         |
| Imported/exported samples round-trip correctly                            | FR-006, FR-028                 | SC-001                 |
| Unauthorized messages cannot enter an export through a direct API request | FR-021 to FR-024               | SC-004                 |
| Partial or failed exports are reported as incomplete                      | FR-015 to FR-020, FR-025       | SC-005, SC-006         |
| Manifest hashes match the exported files                                  | FR-007, FR-009                 | SC-001, SC-003         |
| A user can complete the workflow through the UI                           | FR-001, FR-004, FR-014, FR-017 | SC-010, SC-011         |

## Assumptions

Each choice below fills a gap in the issue. The numbers are starting values chosen for this spec, not measurements. None is configurable until someone needs it to be.

- **Decided design**: Issue #5 and rule 11 of [the architecture principles](../../docs/ARCHITECTURE.md) fix the format: a ZIP file of byte-exact `.eml` files with a manifest of SHA-256 hashes and source metadata. mbox was rejected because it escapes lines that start with `From `. The plan carries this, and this spec states the behavior it must produce.
- **File names**: Each `.eml` file is named by its content hash, as a single download already is. Names can't collide, carry no text from mail or importers, and let anyone check a file against its own name.
- **Manifest format**: JSON. A CSV file would open in a spreadsheet, but a subject, file name, or folder name that starts with `=` or `+` would run there as a formula, and the usual guard changes the value. JSON keeps exact values and holds a message's whole history in one entry. `SHA256SUMS` lets a recipient check every file with a tool their computer already has, without reading JSON.
- **What the manifest holds**: Everything the history drawer shows, because that is the provenance MailArkiv records. This is the issue's riskiest assumption. Known gaps: the IMAP UID isn't recorded, so the manifest can't name a message's position in its folder; journal envelopes arrive with Slice 7; and subjects and senders stay in the `.eml` files, because they are read from the message, not recorded about it. The manifest names administrators, IMAP user names, and server names. The export already holds the mail itself, which is more sensitive, and a recipient needs these names to trace where a message came from.
- **Manifest last**: Writing it last means its presence marks a file that arrived whole. Some ZIP tools list the entries of a file that was cut short, so a missing manifest is the signal that works everywhere.
- **Selecting all results**: Chosen by the user on 2026-12-06. Most export requests describe mail by sender, recipient, or date, and ticking 50 rows per page doesn't scale to them. The selection takes the messages that match when the administrator selects all, so the export holds what they saw counted, and search words never travel with the export.
- **Selection limit**: 10,000 messages is about 5 months of one person's mail at the product's estimate of 100 messages per working day. One transfer can't resume, so a larger request becomes several exports split by date.
- **Selection lifetime**: The selection belongs to one list or search and empties when the search changes, as in common mail clients. Building one export from several searches would need a view of everything selected, so that nothing selected earlier is exported by mistake. Without OR in search, an administrator who needs two senders exports twice.
- **Check before the download**: Before the download starts, MailArkiv checks only that each original exists with its recorded size. Hashing every original first would delay a large export by minutes, and a reverse proxy can give up on an answer that slow. Each original's hash is checked as the export reaches it.
- **Leaving out a damaged original**: The export continues without it instead of stopping, so the administrator gets every other message and the manifest names the missing one. Stopping would fail the same way on every retry until someone restored the original.
- **Session end stops the export**: Setting a new password is how an operator shuts out a departed administrator, and an export that ran on would keep sending mail to them.
- **Log entry, no audit entry**: Each export goes to the server log with internal IDs. Audit entries that administrators can read belong with the governance work in #10, as Slice 1 decided for downloads.
- **Download in the browser**: Chosen by the user on 2026-12-06. The file goes straight to the browser's own download, so MailArkiv stores no second copy of the mail, can't fill its disk with exports, and has nothing to remove when Slice 5 deletes a message. The cost is that a broken transfer starts over. The page's progress shows what MailArkiv sent; a reverse proxy may still hold part of it, so only the browser's download list shows what was saved.
- **API**: As in earlier slices, the server's request interface serves the web interface and is not a published contract. The web interface meets the issue's "UI or documented API" condition. Direct requests are still tested, because they are the path an attacker would use. The export file and its manifest are a published contract, documented for operators and recipients.
- **Visual design**: `frontend/DESIGN.md` owns the visual system. Each screen's own layout and control labels live in its code. This spec sets behavior and the wording of states and failures.
- **Plan inputs**: The plan ranks credible failures by likelihood and harm and names each required check and its layer. Credible failures to check include: a browser that blocks a download started after a check instead of straight from the click; a browser or proxy that saves a cut transfer as complete; a ZIP tool that changes line endings; ZIP files over 4 GiB in the built-in tools; memory growing with the number or size of messages; a session that ends during a long export; and the race between the check before the download and a change to an original. Slice 1 saves a download in the page once every byte has arrived, and exports go to the browser's own download because they can be gigabytes. That is a second way to download, so constitution principle I needs an ADR and a plan for how the two relate. The export format is a lasting contract, so the plan records it in the contracts and decides whether it needs an ADR. Tests use the real catalog and storage and synthetic mail only. Behavior stays behind a flag or unrouted until the slice is complete, or the plan records the exception to constitution VI as earlier slices did.
