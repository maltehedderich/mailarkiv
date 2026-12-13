# Feature Specification: Permanently Delete a Message

**Feature Branch**: `006-delete-message`

**Created**: 2026-12-12

**Status**: Draft

**Input**: User description: `/speckit-specify` with no text, run right after reading [issue #13](https://github.com/maltehedderich/mailarkiv/issues/13), "Slice 5: Permanently delete a message". The issue stays the record of scope and completion requirements.

## Scope

An administrator permanently deletes one message from its message sheet, to answer a request to erase personal data. MailArkiv removes the message from the catalog, the search index, and storage, records who deleted it and when without keeping any of its content, and finishes the job after a crash. It never says Deleted before the job is done. This is MVP slice 5 of 7. It builds on the capture, catalog, and search of Slices 1 to 3 and on the selection and export of Slice 4, and it comes before backup and verification (#8), which must treat a deleted message as gone.

**In scope**

- A Delete action on the message sheet, behind a confirmation, for one message in any state.
- Removal of the message's history entries, processing result, search entry, and stored original, and of the message from every count.
- One audit entry for each deletion, holding the administrator, the time, and the internal message ID, and nothing from the message.
- Finishing an interrupted deletion, at startup and while the server runs, and showing one that hasn't finished on the status screen, in the problem count, and in the log.
- What happens when a deletion meets a capture of the same bytes, processing, indexing, a rebuild, an export, or a selection.
- Removing the notices that say mail can't be removed.
- Operator documentation of what a deletion removes, what it leaves, and where the audit entries are.

**Excluded**

| Excluded from this slice                                                                                         | Where it belongs               |
| ---------------------------------------------------------------------------------------------------------------- | ------------------------------ |
| Retention policies and legal holds                                                                               | Future (#10)                   |
| Reading, searching, or exporting audit entries in the web interface, and audit entries for anything but deletion | Future (#10)                   |
| Backup and restore, rotation, deleting again after a restore, and an integrity scan of the whole archive         | Slice 6 (#8)                   |
| Roles, or limiting who can delete                                                                                | Future (#7)                    |
| Deleting several messages at once, or everything from a sender, source, or search                                | No issue owns this yet         |
| Refusing to archive the same bytes again after a deletion                                                        | No issue owns this yet         |
| A trash that can restore a deleted message                                                                       | Not planned                    |
| Deleting the message from the mail server. Collection never changes a mailbox                                    | Not planned in the MVP         |
| Overwriting the disk space a deleted message used                                                                | The operator's disk encryption |
| Removing a deleted message's words from the search index files before a rebuild                                  | A rebuild (Slice 3)            |
| Removing an account, or an account's address from history                                                        | No issue owns this yet         |

## User Scenarios & Testing *(mandatory)*

All five stories are required before this slice is done. Priorities set the build order.

An **administrator** is anyone with a local account. An **operator** runs the server and can use its host. A **deletion** is one run from the administrator's confirmation to its outcome. Its **catalog change** is the first step: the message leaves the catalog. After it, the **search entry** and the **stored original** are removed. A deletion is **unfinished** while either is still there. An **audit entry** is the catalog's record that a deletion took place. The **message sheet** is the view that opens over the list when an administrator opens a message.

### User Story 1 - Delete a message so nothing can reach it (Priority: P1)

An administrator opens a message, presses Delete, confirms, and the message is gone from the list, search, preview, attachments, download, history, export, and storage.

**Why this priority**: This is what the slice promises. Today an operator who gets a request to erase someone's mail can only edit the catalog and the files by hand, and a hand edit can miss a copy or break the archive.

**Independent Test**: Archive synthetic messages with unique marker words: one processed, with an attachment and an embedded image; one Not processed yet; one Couldn't be read; one imported twice; one collected over IMAP from two folders; one from an archive file; and one of exactly 150,000,000 bytes. Delete each in turn. Request it by every route, through the page and by direct request. Look in the catalog, the data directory, and search for its ID, hash, and markers.

**Acceptance Scenarios**:

1. **Given** a message sheet, **When** the administrator presses Delete, **Then** a confirmation opens that identifies the message, says the deletion is permanent and can't be undone, says that backups made earlier keep a copy until their rotation expires it, and says that a source that delivers the same bytes again archives them again. Nothing has changed, and Cancel has focus.
2. **Given** that confirmation, **When** the administrator presses Cancel or Escape, **Then** it closes, and the message and everything recorded about it are unchanged.
3. **Given** that confirmation, **When** the administrator confirms, **Then** the confirmation shows that the deletion is running and can't be confirmed twice. Then the page shows Deleted, the sheet closes, and the list no longer holds the message and counts one fewer.
4. **Given** a deleted message, **When** anyone requests its sheet, its history, its preview with or without images, an attachment, its download, or an export of it, through the page or directly, **Then** each answers that the message isn't in the archive and returns none of its bytes or fields.
5. **Given** words that found the message before, **When** the administrator searches for them, **Then** the results don't include it, and their total doesn't count it.
6. **Given** a message imported twice and collected from two folders, **When** it is deleted, **Then** all its history entries are gone, and the count of messages collected drops by one for each source that held it.
7. **Given** a message that is Not processed yet or Couldn't be read, or whose stored original is missing or damaged, **When** the administrator deletes it, **Then** the deletion works the same way.
8. **Given** a finished deletion, **When** the operator looks in the data directory and the catalog, **Then** no file is named by the message's hash, and the catalog holds nothing about the message except its audit entry.
9. **Given** a finished deletion, **When** the same bytes are imported again, **Then** the import says Archived, not Already archived, and the message appears with a new internal ID and one history entry.

---

### User Story 2 - Finish every deletion, and never say Deleted early (Priority: P1)

Once the catalog change commits, the deletion finishes whatever happens next. MailArkiv says Deleted only when it has.

**Why this priority**: The catalog, the search index, and storage can't change in one step, so a crash between them will happen. A half-deleted message that is reported as deleted is the failure an erasure request can't afford.

**Independent Test**: An automated check stops the server at each step of a deletion, starts it again, and compares what the archive holds with what the administrator was told. Other checks make search unavailable, make storage unwritable, and cut the connection.

**Acceptance Scenarios**:

1. **Given** the server stopped before the catalog change committed, **When** it starts again, **Then** the message is listed and downloads byte for byte with all its history, no audit entry exists, and the administrator never saw Deleted.
2. **Given** the server stopped after the catalog change and before the search entry was removed, **When** it starts again, **Then** the message is still out of reach, and the search entry and the stored original are removed without anyone acting.
3. **Given** the server stopped after the search entry was removed and before the stored original was, **When** it starts again, **Then** the same holds.
4. **Given** the server stopped after the stored original was removed and before the deletion was marked finished, **When** it starts again, **Then** nothing else is removed, and no failure is recorded.
5. **Given** a start after each of those stops, **When** an administrator opens the status screen, **Then** the message isn't listed as an unreferenced original, isn't reported as missing or damaged, and doesn't raise the problem count once the deletion has finished.
6. **Given** search is Unavailable, **When** the administrator confirms and the catalog change commits, **Then** the outcome is Finishing, not Deleted, and the message can't be reached. The status screen lists the deletion as waiting for search. When search returns, the entry is removed and the deletion leaves the list.
7. **Given** a stored original that can't be removed, such as through denied permissions, **When** the deletion runs, **Then** the outcome is Finishing, the status screen lists it as waiting for the stored original, and MailArkiv tries again every minute and at each start until it works.
8. **Given** the connection drops after the administrator confirms, **When** the page has no answer, **Then** it shows Unconfirmed, and the list and the status screen show the truth. Deleting the message again changes nothing and is safe.
9. **Given** the catalog change fails, such as through a full disk, **When** the deletion ends, **Then** the outcome is Not deleted, nothing was removed, the message is still listed and readable, and the status screen and log show the failure.
10. **Given** a deletion that hasn't finished after 30 seconds, **When** the answer is due, **Then** the outcome is Finishing, and the deletion carries on.

---

### User Story 3 - Keep deletion closed to anyone not signed in (Priority: P1)

Only a signed-in administrator can delete a message, including through direct requests that bypass the web interface.

**Why this priority**: A deleted message can't be brought back. A request that deletes without authority does more harm than one that reads.

**Independent Test**: Send direct delete requests with no session, an expired session, a signed-out session, and a request forged from another website. Send requests with malformed, missing, repeated, several, and unknown IDs. Check that each is refused and that the archive and the audit entries are unchanged.

**Acceptance Scenarios**:

1. **Given** no session, or an expired or signed-out one, **When** a direct request tries to delete a message, **Then** it is denied, returns no mail data, and changes nothing.
2. **Given** a signed-in administrator's browser visiting another website, **When** that site submits a delete to MailArkiv, **Then** it is rejected and nothing is deleted.
3. **Given** a request that only reads, such as a link, a prefetch, or the delete address opened in a tab, **When** it arrives, **Then** nothing is deleted.
4. **Given** two administrators, **When** either deletes any message, **Then** the deletion is allowed, because every administrator sees the whole archive.
5. **Given** a request whose message ID is malformed, missing, or repeated, or that names several messages, **When** it arrives, **Then** it is refused as a whole and nothing is deleted.
6. **Given** a request naming a message that isn't in the archive, **When** it arrives, **Then** it is refused, nothing changes, and no audit entry is written.

---

### User Story 4 - Keep a record without keeping the mail (Priority: P1)

Each deletion leaves one audit entry that says who deleted which message and when, and holds nothing from the message. The log and the status screen hold no more than that.

**Why this priority**: An operator who honors an erasure request needs to show that it happened, and a record that keeps the erased content defeats the request.

**Independent Test**: Sign in to an account whose email address is a unique marker, and archive messages with unique markers in the subject, addresses, body, attachment name, file name, source name, server, user name, and folder. Delete them, with kills at each step, and read the audit entries, the log, and the status screen for the markers.

**Acceptance Scenarios**:

1. **Given** a deletion, **When** it has committed, **Then** exactly one audit entry holds the administrator's internal account ID, the time in UTC to the millisecond, and the internal message ID, and nothing else.
2. **Given** a stop at the catalog change, **When** the server starts again, **Then** the audit entry exists exactly when the message has left the catalog, never one without the other.
3. **Given** a deletion confirmed twice, or by two administrators at once, **When** both finish, **Then** one deletion took place and one audit entry exists.
4. **Given** restarts and later activity, **When** an operator reads the audit entries, **Then** they are unchanged, and nothing in MailArkiv edits or removes them.
5. **Given** a message deleted and the same bytes archived afterward, **When** the new message is listed, **Then** its internal ID differs from the ID in every audit entry.
6. **Given** a deletion, **When** the operator reads the log, **Then** it has one entry when the catalog change commits and one when the deletion finishes, each with the time, the administrator's internal account ID, and the internal message ID.
7. **Given** any deletion outcome, **When** the audit entries, the log, and the status screen are read, **Then** what the deletion wrote holds no subject, message address, body, attachment name, file name, source name, server, user name, folder name, account email address, or content hash.

---

### User Story 5 - Delete while other work touches the message (Priority: P2)

Capture, processing, indexing, a rebuild, an export, and a selection can overlap with a deletion. None of them brings the message back, loses newly archived mail, or flags a problem that isn't one.

**Why this priority**: These run all day. A deletion that loses a race leaves a message that can still be found, a newly archived message with no stored original, or a false alarm that sends an operator looking for a missing file.

**Independent Test**: Deleting at each step while a browser import, IMAP collection, and the import command (a separate process) store the same bytes; while the message waits for processing, is being processed, and is being indexed; during the first index build and a rebuild; during an export that includes it; and with it selected.

**Acceptance Scenarios**:

1. **Given** a deletion that has committed and not finished, **When** the same bytes arrive by browser import, IMAP collection, or the import command, **Then** a new message is archived with a new internal ID, and it is listed and downloads byte for byte. The unfinished deletion never removes its stored original.
2. **Given** a message waiting for processing, or being processed or indexed, **When** it is deleted, **Then** its result is dropped without a failure, and it never appears in search.
3. **Given** the first index build or a rebuild running, **When** a message is deleted, **Then** the finished index doesn't hold it.
4. **Given** a message that is part of an export that hasn't ended, **When** an administrator deletes it, **Then** the outcome is Refused with the reason, nothing changes, and no audit entry is written. Deleting it after the export ends works.
5. **Given** a deleted message among selected messages, **When** it was deleted from the sheet in this tab, **Then** it is no longer selected.
6. **Given** a selection that includes a message deleted elsewhere, **When** the administrator presses Export, **Then** nothing downloads, the page names the deleted messages, removes them from the selection, and offers to export the others. Accepting exports every other message.
7. **Given** a download or preview reading the message when it is deleted, **When** the stored original disappears under it, **Then** the request either finishes with the exact original it had opened or answers that the message isn't in the archive, and no Stored original missing failure is recorded.
8. **Given** two administrators deleting the same message at once, **When** both confirm, **Then** one deletion takes place, the other is Refused as not in the archive, and one audit entry exists.
9. **Given** a message sheet open in another tab, **When** its message is deleted, **Then** the next action in that tab says the message isn't in the archive, and the tab stays usable.

### Edge Cases

- **A message of 150,000,000 bytes**: Deleted like any other.
- **The last message in the archive**: The list shows its empty state. Sources stay, with a count of zero.
- **A message the search index doesn't hold yet**: Nothing to remove from search, and processing and indexing never add it afterward.
- **Indexing paused for low disk space**: Pausing doesn't hold back the removal of a search entry.
- **Search marked Needs rebuild**: The removal waits. A rebuild that finishes after the catalog change ends the wait, because the new index is built without the message.
- **Session ends during a deletion**: Before the catalog change, nothing is deleted. After it, the deletion carries on, because it doesn't depend on the session.
- **Server stops during Finishing**: A graceful stop tries to finish within its shutdown grace period. Anything left finishes at the next start.
- **Messages deleted one after another**: Each runs on its own. A slow one doesn't hold back the next.
- **A message exported earlier**: The ZIP file and its manifest keep it. A deletion can't reach a copy that left MailArkiv.
- **Failure events recorded earlier**: A failure that names the deleted message leaves the status screen and the problem count. The log keeps its line, which holds only the internal ID and, for some failures, the content hash.
- **A source that delivers the same bytes again**: It archives them again, as a new message. IMAP collection does this when a folder is renumbered, when the same message sits in another chosen folder not yet collected, and when a source is added again.
- **A message sheet or preview already on screen**: What the browser shows can't be taken back. Its next request is refused.
- **The mailbox**: Deleting a collected message leaves it on the mail server.

## Requirements *(mandatory)*

### Functional Requirements

**The Delete action**

- **FR-001**: The message sheet MUST offer Delete for every message, whatever its processing state and whether its stored original is present, damaged, or missing. The message list, search results, and history drawer MUST NOT offer it.
- **FR-002**: Delete MUST open a confirmation before anything changes. The confirmation MUST identify the message: for a processed message its subject, sender, date, and size; for any other its capture data as the list shows it. It MUST say that the deletion is permanent and can't be undone, that backups made earlier keep a copy until their rotation expires it, and that a source that delivers the same bytes again archives them again. Cancel MUST take focus first, and Cancel and Escape MUST change nothing. [`frontend/DESIGN.md`](../../frontend/DESIGN.md) sets how a confirmation looks and behaves.
- **FR-003**: One confirmation MUST delete one message. The page MUST NOT allow a second confirmation while one is running.
- **FR-004**: A deletion MUST NOT read or check the stored original, so it works when the original is missing or damaged.

**What a deletion removes**

- **FR-005**: The catalog change MUST be one all-or-nothing step. It removes the message, every history entry it has (imports, archive imports, and collections), its processing result and problems, and its part in every count, and it writes the audit entry and records what is left to remove. If it fails, nothing MUST change.
- **FR-006**: From the moment the catalog change commits, nothing MUST reach the message: not the list, search results and their totals, the sheet, the history, the preview, an attachment, the download, or an export. This holds before the search entry is removed.
- **FR-007**: After the catalog change, the system MUST remove the message's search entry and its stored original, each retried until done. A message with no search entry yet has nothing to remove there, and a stored original that is already gone counts as removed. Neither step MUST wait for the other.
- **FR-008**: Internal message IDs MUST never be reused. Bytes archived after the catalog change MUST become a new message with a new ID and one history entry.
- **FR-009**: A deletion MUST NOT change any other message, any source, or any mailbox.

**Outcome and finishing**

- **FR-010**: Every deletion MUST end in exactly one of these outcomes, and the page MUST show it:

| Outcome     | When                                                                                                                                       | What the administrator is told                                                                                                         |
| ----------- | ------------------------------------------------------------------------------------------------------------------------------------------ | -------------------------------------------------------------------------------------------------------------------------------------- |
| Deleted     | The catalog no longer holds the message, search no longer holds its entry, and its stored original is gone                                 | The message is deleted, and backups, exports, and downloads made earlier still hold it                                                 |
| Finishing   | The catalog no longer holds the message, but its search entry or stored original is still there, or no final answer came within 30 seconds | The message can't be reached any more. MailArkiv keeps removing the rest, also after a restart, and the status screen shows what waits |
| Not deleted | The catalog change failed, so nothing was removed                                                                                          | The message is still archived, why, and that deleting again is safe                                                                    |
| Refused     | The message isn't in the archive, or is part of an export that hasn't ended                                                                | The reason, and that nothing changed                                                                                                   |
| Unconfirmed | The browser has no answer from MailArkiv, such as after a dropped connection or a proxy timeout                                            | The message may be deleted. Check the list and the status screen. Deleting again is safe                                               |

- **FR-011**: MailArkiv MUST NOT report Deleted until the catalog change has committed, search no longer holds the entry, and the stored original is gone.
- **FR-012**: The server MUST answer a delete request within 30 seconds, with Finishing when the deletion isn't done by then.
- **FR-013**: Once the catalog change has committed, the deletion MUST finish whatever happens to the browser, the session, or the server. The system MUST try an unfinished deletion again at least every minute while the server runs, when the search process returns, and at each start before the server accepts requests. A start MUST finish what it can, and one it can't finish MUST NOT stop the server from starting. Running this again after an interruption MUST give the same result.
- **FR-014**: A request for a message that isn't in the archive MUST be Refused, MUST change nothing, and MUST write no audit entry. Deleting a message again after Unconfirmed or Finishing is therefore safe.
- **FR-015**: The web interface MUST recognize responses that didn't come from MailArkiv, as it does for imports. A dropped connection and a proxy's HTTP 502 or 504 MUST show as Unconfirmed.
- **FR-016**: Every outcome MUST show on the page and be announced to screen readers. Every outcome except Deleted MUST stay until the administrator dismisses it.

**Audit, log, and status**

- **FR-017**: Each deletion MUST write one audit entry in the catalog change, holding the administrator's internal account ID, the time in UTC to the millisecond, and the internal message ID. It MUST NOT hold a subject, a message address, a file name, a source name, a content hash, or any part of the message. A message MUST have at most one entry. Nothing in MailArkiv MUST change or remove an audit entry.
- **FR-018**: Each deletion MUST go to the server log when its catalog change commits and when it finishes, with the time, the administrator's internal account ID, and the internal message ID.
- **FR-019**: Every failure of a deletion MUST use one of these categories, with its time and the internal message ID, on the status screen and in the log:

| Category          | What happened                                                      | Next step                                                                                                                               |
| ----------------- | ------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------- |
| Delete not saved  | The catalog change failed, so nothing was removed                  | Check the disk and the server log, then delete the message again                                                                        |
| Delete unfinished | A deleted message's search entry or stored original is still there | MailArkiv tries again every minute and at each start. If it repeats, check the search state and the permissions on the storage location |

- **FR-020**: The status screen MUST list each unfinished deletion by internal message ID, what it waits for (the search entry, the stored original, or both), and since when. The problem count MUST include each one. A deletion that finishes within the 30 seconds of its request, or during a start, isn't listed. A finished deletion leaves the list and the count at the next page load.
- **FR-021**: A deleted message MUST NOT appear as an unreferenced original, a missing or damaged original, or any other problem, at any step of its deletion. Failure events on the status screen that name the message MUST leave the screen and the problem count when it is deleted. Counts on the list, the status screen, and each source MUST include only messages still in the archive.
- **FR-022**: What a deletion writes to the log and the status screen MUST NOT contain subjects, message addresses, bodies, attachment names, file names, source names, server names, user names, folder names, search words, account email addresses, or the message's content hash. Slice 1's rules for all other failure reports stand.

**Access**

- **FR-023**: Deleting MUST require a signed-in administrator, deny by default, and reject requests forged from another website, under the Slice 1 rules. A request that only reads MUST NOT delete. Every administrator MUST be able to delete every message.
- **FR-024**: A delete request MUST name exactly one message by a valid internal ID. A request with no ID, a malformed or repeated ID, or several IDs MUST be refused as a whole and change nothing.

**Overlapping work**

- **FR-025**: Bytes that arrive after the catalog change, by any path (a browser import, IMAP collection, or the import command, which runs as a separate process), MUST become a new message that is stored and readable. An unfinished deletion MUST NOT remove the stored original that such a message uses.
- **FR-026**: After the catalog change, processing MUST NOT process the message, indexing MUST NOT index it, and no first build or rebuild MUST add it, including one running at that moment. A result for a message that was deleted meanwhile MUST be dropped without a failure.
- **FR-027**: A deletion of a message that is part of an export that hasn't ended MUST be Refused. An export has not ended while it is Sending, or prepared and waiting up to 60 seconds for the browser. An export MUST NOT include a message whose catalog change has committed.
- **FR-028**: Deleting a message from its sheet MUST remove it from the selection of that tab. When Export is pressed with a selected message that was deleted since, nothing MUST download. The page MUST name those messages, remove them from the selection, and offer to export the others, as Slice 4 does for an original that is missing. A direct export request that names a message that isn't in the archive MUST still be refused as a whole.
- **FR-029**: A request that finds the stored original gone because of a deletion MUST answer that the message isn't in the archive, MUST NOT send a partial or unchecked original, and MUST NOT record a Stored original missing failure. A download that had already opened the original MAY finish with its exact bytes.
- **FR-030**: Two deletions of one message at the same time MUST result in one deletion, one audit entry, and a Refused outcome for the other.

**All screens and notices**

- **FR-031**: The notices that say mail can't be removed MUST go: on the import screen (Slice 1), and on the add-source screen and the add-folder action (Slice 2). The two-step import stays. No screen MUST say that deletion is unavailable.
- **FR-032**: Delete, its confirmation, and its outcomes MUST meet the Slice 1 rules for accessibility (WCAG 2.2 AA, keyboard alone), width (360 px with no horizontal page scrolling), and data that can't be loaded (a message and Try again, never an empty list or a zero count).

**Documentation**

- **FR-033**: Operator documentation MUST say how to delete a message and what the confirmation says. It MUST list what a deletion removes: the message's history, processing result, search entry, and stored original, and its part in every count. It MUST list what it leaves:
  - backups made earlier, until their rotation expires them, so that restoring one brings the message back and it must be deleted again;
  - exports, downloads, and saved attachments made earlier, and copies in browsers;
  - the message in the mailbox on the mail server, which MailArkiv never changes;
  - the message's words in the search index files, until a rebuild rewrites them, with how to start one;
  - log lines from before the deletion that name its internal ID or, for some failures, its content hash;
  - the disk space the files used, until the disk overwrites it, which is the operator's disk encryption to cover.
- **FR-034**: Operator documentation MUST say that a source that delivers the same bytes again archives them again, with the ways it happens: importing the same file again, an IMAP source that collects the message again after its folder is renumbered or from another chosen folder, and a source added again. It MUST say that a deletion can't be undone, explain each outcome and what the status screen shows for an unfinished deletion, and say where the audit entries are and what they hold. It MUST say that the web interface doesn't show audit entries. It MUST drop the statement that nothing can be deleted, and say in the recovery section that a start finishes unfinished deletions.

### Changes to earlier slices

| Earlier requirement                                                              | Change                                                                                                                                        |
| -------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------- |
| Slice 1 FR-024 and FR-025: recovery never deletes a stored original              | Recovery also removes the stored original of a deletion whose catalog change committed, and nothing else                                      |
| Slice 1 FR-027, FR-038, FR-039: status screen, failure categories, problem count | Add unfinished deletions, the two categories in FR-019, and their part in the problem count                                                   |
| Slice 1 FR-034, Slice 2 FR-007: notices that mail can't be removed               | Removed (FR-031)                                                                                                                              |
| Slice 1 FR-031 and the operator guide: no deletion                               | Replaced by FR-033 and FR-034                                                                                                                 |
| Slice 3 FR-001, FR-034: processing and indexing                                  | A deleted message is never processed, indexed, or added to a build (FR-026)                                                                   |
| Slice 4 FR-015, FR-023: export checks before the download                        | A selected message deleted since is named, and the others can be exported (FR-028). A direct request is still refused as a whole              |
| Slice 4: manifest format 1                                                       | Unchanged. A deletion is refused while an export holds the message (FR-027), so no manifest is written for a message after its catalog change |

### Key Entities *(include if feature involves data)*

- **Deletion**: One run from confirmation to outcome: the message, the administrator, the time, and which steps are done.
- **Unfinished deletion**: A deletion whose catalog change committed and whose search entry or stored original is still there. It lasts until both are gone, across restarts. It holds the internal message ID and what it needs to find the stored original, and no message content.
- **Audit entry**: The record that a deletion took place: administrator's internal account ID, time, internal message ID. It has no reference to the message's content and outlives the message.
- **Deleted message ID**: An internal ID that only an audit entry still holds. It is never given to another message.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: For every message in the Story 1 test set, after Deleted, every route to it (list, search, sheet, history, preview with and without images, attachment, download, export, and selection), by the page and by direct request, returns none of its bytes or fields and says it isn't in the archive. The catalog holds nothing about it except its audit entry, and no file in the data directory is named by its hash. No other message, history entry, or source changed, and the test mail server's mailbox is as it was.
- **SC-002**: Stopping the server at each of these points, then starting it again: before the catalog change commits; after it, before the search entry is removed; after that, before the stored original is removed; after that, before the deletion is marked finished; and after that, before the answer is sent. In each run the archive is either exactly as before or fully deleted, and the administrator was never shown Deleted while any part remained.
- **SC-003**: None of the delete requests without a valid session (none, expired, signed out, forged cross-site), that only read, or that carry a malformed, missing, repeated, several, or unknown ID deletes a message, writes an audit entry, or returns mail data.
- **SC-004**: Each deletion in the tests, including repeated, simultaneous, and interrupted ones, leaves exactly one audit entry with the three fields in FR-017. With marker strings in subjects, addresses, bodies, file names, source names, servers, user names, folder names, and account email addresses, no marker appears in the audit entries, the log, or the status screen after deletions that end in each outcome.
- **SC-005**: With the same bytes arriving at each point of an unfinished deletion, by browser import, IMAP collection, and the import command, the new message is listed with a new internal ID and downloads byte for byte, and no run leaves it without a stored original.
- **SC-006**: For a message deleted while waiting for processing, being processed, being indexed, during the first index build, and during a rebuild, no search for its marker words returns it once the deletion and the build have finished, and no failure is recorded.
- **SC-007**: At every step of every run in SC-002, the deleted message isn't listed as an unreferenced original or a missing or damaged original. Every unfinished deletion shows on the status screen and in the problem count by the next page load, and leaves both when finished.
- **SC-008**: In 100 runs that start an export and a deletion of a message in it at random offsets of up to one second, each run ends with the message still archived and in the export, or deleted and named by the page. No export that starts after Deleted holds the message.
- **SC-009**: With 10,000 messages archived and search Available, a deletion reports Deleted within 5 seconds.
- **SC-010**: Opening a message, deleting it, and reading the outcome can be done by keyboard alone and at 360 px wide with no horizontal page scrolling, and every outcome is announced to screen readers.
- **SC-011**: No screen or document says that mail can't be removed. The operator guide holds each statement in FR-033 and FR-034.

### Issue #13 acceptance criteria

| Issue criterion                                                                                                | Requirements                       | Outcome                |
| -------------------------------------------------------------------------------------------------------------- | ---------------------------------- | ---------------------- |
| Unreachable through list, search, preview, attachment access, download, or export; blob gone                   | FR-005 to FR-008, FR-026 to FR-029 | SC-001, SC-006, SC-008 |
| A restart at any step finishes the delete, and success isn't reported early                                    | FR-010 to FR-014                   | SC-002                 |
| Integrity verification doesn't report a deleted message as missing                                             | FR-021, FR-025, FR-029             | SC-007                 |
| Direct API requests without administrator authorization can't delete mail                                      | FR-023, FR-024                     | SC-003                 |
| The audit entry records administrator, time, and internal message ID, with no subject, address, or body        | FR-017, FR-018, FR-022             | SC-004                 |
| Documentation states that backups keep a deleted message until rotation, and that the same bytes archive again | FR-033, FR-034                     | SC-011                 |

## Assumptions

Each choice below fills a gap in the issue. The numbers are starting values chosen for this spec, not measurements. None is configurable until someone needs it to be.

- **Decided design**: Issue #13 and rule 9 of [the architecture principles](../../docs/ARCHITECTURE.md) fix the order: one all-or-nothing catalog change that also records what is left to remove and writes the audit entry, then the search entry and the stored original, with an interrupted deletion finishing at startup. The plan carries this, and this spec states the behavior it must produce.
- **Delete lives on the message sheet only**: It is the one place that shows which message the administrator is about to remove, and the issue excludes bulk delete. A control on list rows would make a wrong click on the wrong row cheap.
- **A confirmation, not a password prompt**: [The design guide](../../frontend/DESIGN.md) already asks first before a destructive action. Retyping a password would add friction to a rare action without protecting against a stolen session, which could reach the same page.
- **Wait for the whole job, up to 30 seconds**: The issue says success isn't reported early, so the answer waits for all three steps. 30 seconds stays under the 60-second timeout of common reverse proxies. A job that needs longer, such as one waiting for a search process that is restarting, answers Finishing and carries on.
- **Retry every minute**: A failed removal has no fixed cause. A minute is short enough that a restarted search process isn't waited for long, and long enough that a denied permission doesn't fill the log.
- **A deletion waits for an export that holds the message**: This is the default chosen here, and the main choice to confirm. The other design lets the deletion go ahead and the export leave the message out. Its manifest was written from the archive as it was when the export started (Slice 4 FR-012), so it would either keep the deleted message's history, with file names and account addresses in it, or change manifest format 1. Refusing costs a wait: an export stops after 60 seconds without progress, but one that keeps moving can run for minutes. The refusal names the reason, and deleting again after the export ends works.
- **The search index keeps the words until a rebuild**: This is the choice [the architecture principles](../../docs/ARCHITECTURE.md) left to this slice. Removing the search entry hides the message at once, and its words stay in the index files until a merge rewrites the segment that holds them. The index's own merges may never rewrite an old, large segment. A merge forced by each deletion would take minutes and gigabytes at the target size (a full merge of 5,000,000 messages took 8 minutes and wrote 5.4 GiB), for a request that comes rarely. A rebuild does remove the words, takes 2 hours 44 minutes at that size, and already exists. The documentation says so and says how to start one. If an operator needs the words gone at once, a later slice can add a merge of the affected segment; this spec doesn't promise it.
- **Remains on the disk**: Deleting a file or a catalog row doesn't overwrite the disk blocks or database pages it used. Disk encryption is the operator's job, as [the architecture principles](../../docs/ARCHITECTURE.md) say for all stored mail, and the documentation says it again here. The spec doesn't ask for overwriting.
- **The audit entry names the account by internal ID**: The issue says the entry holds no address. Accounts can't be removed, so the ID always names one. The entry sits in the catalog and the web interface doesn't show it. Reading, searching, and exporting audit entries belong with the governance work in #10. The operator reads them from the catalog, and the documentation says how.
- **Failure events leave with the message**: A failure that names a message is moot once the message is gone, and the status screen would otherwise keep a content hash of mail someone asked to erase. The log is a record of what happened and keeps its line.
- **No block on archiving the same bytes again**: The issue excludes it. A source that delivers them again archives them again, and the documentation says so.
- **IDs are never reused**: The catalog already guarantees this, so a stale ID in a log or an audit entry can't name another message. The audit entry's meaning depends on it, so it is a requirement here.
- **API**: As in earlier slices, the server's request interface serves the web interface and is not a published contract. The web interface meets the issue's "UI or documented API" condition. Direct requests are still tested, because they are the path an attacker would use.
- **Visual design**: `frontend/DESIGN.md` owns the visual system. Each screen's own layout and control labels live in its code. This spec sets behavior and the wording of outcomes and failures.
- **Plan inputs**: The plan ranks credible failures by likelihood and harm and names each required check and its layer. Credible failures to check include: a crash between any two steps; the same bytes archived again while a deletion is unfinished, especially from the import command, which runs as a separate process without the server's lock (a removal that doesn't check can unlink the stored original of the new message); a first build, a rebuild, or a batch already in flight adding a deleted message back to the index; a read that opens the stored original just after its removal and records a false Stored original missing; an export starting while its message is deleted; a recovery that lists a stored original awaiting removal as unreferenced; and a removal retried after the stored original of a new message took its place. The audit entry has to be written in the catalog change, so the plan decides which module owns the audit table and how the catalog change reaches it, and records the answer under Constitution II. The plan decides whether the unfinished-deletion record and the rule that a deletion waits for an export are lasting decisions that need an ADR, and keeps the behavior behind a flag or unrouted until the slice is complete, or records the exception to Constitution VI as earlier slices did. Tests use the real catalog and storage, the shipped search process with its fault points, and synthetic mail only.
