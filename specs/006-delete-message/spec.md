# Permanently delete a message

**Branch** `006-delete-message` · **Draft** · Created 2026-12-12 · Revised 2026-12-18

## Scope

An administrator can permanently delete one message from its sheet, whatever its processing state. [Issue #13](https://github.com/maltehedderich/mailarkiv/issues/13) extends the deletion already available on [Processing problems](../../docs/OPERATIONS.md#retry-processing-or-permanently-delete-messages). Both entry points give the same guarantees about access, recovery and audit.

Keep bulk deletion and retry limited to Processing problems. This feature adds no trash, undo, retention rules, roles, audit browser, mailbox changes, backup management, secure overwriting or block on collecting the same bytes again.

## User stories and acceptance criteria

### 1. Delete one message

As an administrator answering an erasure request, I can verify which message I am deleting, even when I cannot preview it.

- **FR-001** Offer Delete on the message sheet, including when opened from search or a direct link. It works before processing, after successful processing, with processing problems and for unreadable mail. A damaged or missing original cannot prevent deletion. Do not add a general list or selection action.
- **FR-002** Identify the message by subject, sender, date and size where available. Use capture details for missing information. Explain that deletion is permanent, earlier backups keep copies until rotation and the same bytes can be archived again. Focus Cancel first. Cancel and Escape change nothing. Prevent duplicate submission.
- **FR-003** Require a signed-in administrator and the existing protection against cross-site requests. Read requests, invalid or multiple targets, and unknown messages cannot start a deletion or create an audit entry. Refuse a message held by a waiting or sending export or an unfinished retry. Preserve the existing all-or-nothing selection check on Processing problems, including when a message has since been repaired.
- **FR-004** On acceptance close the sheet, return focus to the list, refresh results and remove the ID from the selection. If another tab misses the update, an export containing a deleted ID must download nothing. Identify unavailable IDs, remove them and let the administrator choose whether to export the remainder. Never silently export a subset.

### 2. Finish deletion safely

As an administrator, I can rely on an accepted deletion to survive a lost connection, sign-out or server restart.

- **FR-005** In one indivisible change, remove the message, its history across all sources, processing data and contribution to counts. Record the work left and one audit entry with the administrator's internal ID, time in UTC and message ID. A failed change leaves everything intact. Concurrent requests or a repeated submission cannot produce a second deletion or audit entry.
- **FR-006** Once accepted, fresh reads cannot return the message through lists, history, preview, attachments, download, selection or export. Search and Select all may pause while index removal is pending. Never return stale hits or totals. A download that already opened the original may finish. Discard late processing results. A deleted message must never reappear after indexing or a rebuild.
- **FR-007** Remove the search entry from every applicable index, then remove the original unless another message owns it. A missing original counts as removed. Retry unfinished work after interruption and on restart. Never report the deleted message as missing, damaged or unreferenced. A later import or collection of identical bytes gets a new ID and a readable original. Leave other mail, sources and mailboxes intact.
- **FR-008** Keep audit history after completion. Store no message content, addresses, filenames or hashes in the audit record. Clear the temporary storage reference on completion. Deletion logs and status reports must disclose no mail content, paths, hashes or personal details.

### 3. Understand the outcome

As an administrator, I can leave the page while cleanup runs and tell whether I need to act.

- **FR-009** Acknowledge acceptance as soon as the catalog change commits. Show **Deleting** while work remains and **Deleted** only after both cleanup steps finish. If already complete, show Deleted directly. Resume progress after a same-tab reload when browser storage is available. If progress stalls, point to Status for search or storage failures.
- **FR-010** Show **Couldn't delete** and the reason for a confirmed refusal or rollback. Explain when to retry. If the answer is lost or uncertain, check the original operation and avoid claiming either success or failure without evidence. If it cannot be found, ask the administrator to refresh and review the message before retrying.
- **FR-011** Follow the [design guide](../../frontend/DESIGN.md). Announce outcomes, support keyboard-only use and fit a 360 px viewport without horizontal scrolling. Replace notices that limit deletion to Processing problems. Keep the two-step import and the warning that removing a source or folder leaves archived mail intact.
- **FR-012** Explain both deletion paths, progress, blocked exports, recovery, audit access and the search pause in the operator guide. Explain that earlier backups can restore deleted mail until rotation, existing downloads and exports remain, and the mailbox is unchanged. Reimport or renewed collection can archive the bytes again. Index segments may retain words until a merge or rebuild. Deletion does not overwrite disk blocks or erase earlier logs.

## Success criteria

| Issue #13 outcome | Evidence required |
| --- | --- |
| Message inaccessible and original removed | Exercise all four states and missing or damaged originals. Check every access path in FR-006, counts, storage and an unaffected control message. |
| No early success, including after a crash | Interrupt before commit and at each cleanup boundary. Observe an intact message or one recoverable deletion. No pending operation shows Deleted. |
| No false integrity warning | Inspect recovery before and after cleanup. Reimport the same bytes during cleanup and compare the new download byte for byte. |
| Unauthorized requests cannot delete | Exercise FR-003 directly. Verify unchanged mail and audit history after each refusal. |
| One content-free audit record | Race two requests and replay a lost response. Verify one record, correct actor, time and target, and no private markers in deletion reports. |
| Administrators understand the result | Complete the keyboard and narrow-screen journeys, including a stalled operation and reload. Check the operator guide and notices against FR-011 and FR-012. |
