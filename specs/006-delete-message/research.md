# Research: Permanently Delete a Message

Each section records a decision, why it was made, and what else was weighed. Facts about MailArkiv come from the code at commit `efa2d9d` on 2026-12-12. Facts about Tantivy come from the 0.27.0 source in the Cargo registry. No item from the technical context is left open.

## Where deletion lives

### `archive` owns it

**Decision**: `archive` gains the deletion: the catalog change, the removal of the stored original, the retry loop, and the export hold. It owns two new tables, `deletion_audit` and `deletion_pending`. `search` removes the index entry and tells `archive` when it has.

**Rationale**:

- The catalog change deletes rows from four tables that `archive` owns and lowers a fifth. The audit entry and the record of what is left have to commit in that same transaction.
- The removal of a stored original must agree with capture, which `archive` also owns.
- `search` and `export` already import `archive`. `archive` wakes `search` with a channel, as capture wakes processing today. No module gains an import, so `archtest` only gains the three new tables.
- Constitution II asks for one owner per table. The audit table records deletions only, so the module that deletes owns it. If #10 adds audit entries for other actions, it decides then whether an audit module takes the table over.

**Alternatives considered**:

- A `deletion` module above `archive`, `search`, and `export`. It owns no table, so it would call `archive` for every write and add a boundary that hides nothing.
- An `audit` module that owns the table. Its write would have to join `archive`'s transaction, so `archive` would pass a transaction across a module boundary, for one insert with one caller.

## The catalog change

### One transaction, on its own deadline

**Decision**: One write transaction removes the message and everything keyed to it, inserts the audit entry, and inserts the unfinished-deletion record. It runs on a context that the request's cancellation doesn't end, with a 10-second limit. [The data model](data-model.md#the-catalog-change) lists the statements.

**Rationale**:

- A request that is cancelled during a commit leaves the outcome unknown. A detached context makes the answer depend only on the catalog.
- If `COMMIT` returns an error anyway, the server reads the audit table for this message ID, account, and time. A row means the change committed.
- The limit keeps the answer inside the request's 25 seconds. A change that can't finish in 10 seconds rolls back, and the outcome is Not deleted.

### The session is checked again inside the transaction

**Decision**: The web handler passes a check, `identity.SessionActive`, that the catalog change runs after it has taken SQLite's write lock. A session that has ended gives `401 no_session` and changes nothing.

**Rationale**: The spec says that nothing is deleted when the session ends before the catalog change. Signing out and setting a password are writes, so neither can commit between this check and the deletion's commit. The check is one read on the reader pool.

**Alternatives considered**: Only the route guard, as every other route has. A session that ends while the request waits for the write lock would still delete.

### Messages that were never indexed need nothing from search

**Decision**: A message that is Not processed yet or Couldn't be read is recorded with the search step already done.

**Rationale**: Neither is ever sent to an index: the feed holds processed messages only, and an unreadable one has no document. So Deleted doesn't wait for search, even when search is down.

A processed message that no index has committed yet still waits for search. An uncommitted batch may hold it, and reading the cursors doesn't show that.

## The stored original

### Capture and removal lock the blob's directory

**Decision**: Capture takes a shared `flock` on the blob's leaf directory, `blobs/ab/cd/`, before it looks at the blob, and keeps it until its catalog commit. Removal takes an exclusive lock on the same directory, reads whether any message row has the hash, unlinks the file only if none does, fsyncs the directory, and releases.

**Rationale**:

- Without it, a newly archived message can lose its original. Capture finds the old blob and reuses it, removal sees no row and unlinks the file, and capture then commits a row that points at nothing.
- The import command is another process without the server's lock. The kernel's `flock` works across processes and ends when a process dies.
- Captures share the lock, so two captures don't wait for each other. Only captures and removals of hashes with the same first two bytes can wait, which is one in 65,536.
- With the lock held, a committed capture is visible to removal, and an uncommitted one stops removal from starting.
- Removal tries for the lock for up to 10 seconds and then leaves the step to the next retry, so a hung process can't pile up waiting goroutines.

**Alternatives considered**:

- Keep the temp file until after the commit, and rename it into place if the blob is gone. The row is visible before the file is back, so a read in between records a false Stored original missing. It also changes capture's order of fsync and commit.
- Unlink inside a SQLite write transaction. It orders the unlink against capture's commit, but not against capture's earlier look at the blob.
- One lock file for the whole `blobs/` tree. Overlapping shared locks can keep an exclusive waiter out, and a bulk import holds them all the time.

An import command from an earlier version doesn't take the lock. The operator guide already says to run the command and the server at one version.

### The two steps are independent

**Decision**: The request's goroutine starts the removal of the stored original right after the commit. The indexer removes the search entry. Each marks its own step, and whichever finishes second deletes the record.

**Rationale**: The spec says neither step waits for the other. A search process that is down must not keep the original on disk.

### Errors name a cause, never a path

**Decision**: A failed removal logs one of `permission_denied`, `no_space`, or `other`. The underlying error string is never logged.

**Rationale**: A Go file system error holds the path, and a blob's path holds the content hash. What a deletion writes must not hold it.

## The search entry

### The indexer removes it

**Decision**: At the top of each pass, the indexing loop reads the deletions that still need search, sends their IDs to every open index, commits, and marks the step done. It marks it only when the pass covered every row of `search_generation`.

**Rationale**:

- The loop is the only writer to the search process. A batch built before the deletion is sent before the next pass runs, so the pass removes what the batch added.
- A first build and a rebuild are generations too, so the pass reaches them.
- While search is marked Needs rebuild, the pass leaves the active index alone. The deletion stays unfinished until the rebuild replaces that index, as the spec says.
- The pass runs before the low-disk check, so a paused indexer still removes.
- With no index row at all, there is nothing to remove, and the step is done.

**Alternatives considered**: A delete call from the web request into the search module. It would be a second writer beside the loop and could be overtaken by a batch already read.

### Protocol 2: `remove` and `exclude`

**Decision**: The `index` request gains `remove`, a list of message IDs whose documents are deleted. The `search` request gains `exclude`, a list of IDs that neither hits nor the total count. The protocol version becomes 2. [The protocol contract](contracts/search-process.md) has the details.

**Rationale**:

- The search process already deletes a document by ID before it adds it, so removal reuses that call.
- The message must leave results and totals when the catalog change commits, which is before its entry is removed. Filtering hits in Go would leave the total wrong. A `TermSetQuery` on the indexed ID field, as `MustNot`, fixes both.
- The server refuses a search process whose greeting differs, so an old program can't ignore `remove` and report success.

**Alternatives considered**: A new `delete` operation. `index` already commits, saves the cursor, and reports write failures.

### `processed_seq` comes from a counter

**Decision**: A one-row table, `processing_sequence`, gives each processed message the next number. Numbers are never reused.

**Rationale**: Today the number is `MAX(processed_seq) + 1`. After the message with the highest number is deleted, the next processed message gets the same number. An index whose cursor already stands there never reads it, so the new message is never searchable. Deletion causes this bug, so this feature fixes it.

Two related changes follow from gaps in the numbers:

- A batch can now be empty, when the only messages above the cursor were deleted after the loop read the highest number. An empty batch must keep the feed's position. Today's code would set it to 0 and send the whole archive again.
- Four counts assume no gaps: messages not processed, messages a search doesn't include yet, messages waiting to be indexed, and build progress. They become `COUNT` queries.

The counts cost more. On the 4-core development host, with 5,000,000 synthetic rows in `modernc.org/sqlite` and a warm cache, counting every processed row took 180 ms, counting the last 1,000 took 53 µs, and today's `MAX` takes 21 µs. The 180 ms applies only while an index is far behind, during a first build, against a slowest measured search of 2.1 s at that size.

**Alternatives considered**: `max(MAX(processed_seq), highest cursor) + 1` would make `archive` read `search`'s tables. Keeping the subtraction would count deleted messages as waiting, against the rule that counts hold only messages still in the archive.

## Outcome and finishing

### The server answers within 25 seconds

**Decision**: The handler answers Finishing when the deletion isn't done 25 seconds after the request arrived.

**Rationale**: The spec allows 30 seconds. The server's `WriteTimeout` is 30 seconds, so an answer at 30 would be cut off, and the page's request timer is 30 seconds too. Either would show Unconfirmed for a deletion the server knows about.

**Alternatives considered**: Longer timeouts for this route. It adds two exceptions to get 5 more seconds that no case needs: a healthy deletion takes well under a second.

### Retry every minute, and at each start

**Decision**: A task in `archive` tries each unfinished removal of a stored original every minute, and wakes the indexer. It logs one `delete_unfinished` line for each deletion that is still unfinished. The indexer also runs its removal pass when a search process starts.

At start, recovery removes the stored originals of unfinished deletions before the server listens. It skips those hashes when it looks for unreferenced originals. A search entry is removed once the search process has started, which is after the server listens. Until then every search excludes the message.

**Rationale**: The server listens before it starts the search process, so a slow search process doesn't delay serving. Starting search first would hold the whole server for up to 10 seconds to finish a step that no request can observe.

This reads the spec's "at each start before the server accepts requests" as covering each step that can run then.

### A graceful stop

**Decision**: On shutdown, a waiting request answers Deleted if the deletion finishes within 4 seconds, and Finishing otherwise. The indexer makes one last removal pass, limited to 3 seconds, before it closes the search process.

**Rationale**: The grace period is 5 seconds. The search process stops at the same time as the server, so without a last pass a pending removal would always wait for the next start.

### Two log lines

**Decision**: `archive` logs `message deleted` when the catalog change commits and `deletion finished` when it removes the unfinished-deletion row, each with `message_id` and `account_id`. Only the statement that removes the row logs, so two steps that finish together log once.

**Rationale**: The spec asks for both, and these two points are where `archive` knows them to be true.

## Overlapping work

### Export holds its messages

**Decision**: `archive` keeps the IDs held by exports in memory. Export holds its IDs before it reads the snapshot and releases them when it reaches a final state. The catalog change takes the same mutex, refuses a held ID, and commits while it holds it.

**Rationale**: Taking the hold before the snapshot closes the gap in which a deletion could land between the read and the export's record. Holds need no table: exports live in memory and end when the server stops.

**Alternatives considered**: Ask `export` whether it holds the message. `export` imports `archive`, so `archive` would need a callback, and the answer could change before the commit.

### Reads that lose their file

**Decision**: When `OpenVerified` finds no file, it reads the row again. A row that is gone gives `ErrNotFound` and records nothing. Processing drops such a message, and indexing leaves it out of the batch.

**Rationale**: A read can fetch the hash just before the catalog change and open the file just after the removal. Without the second read it records a false Stored original missing, and processing logs an error.

### Failure events

**Decision**: When the catalog change commits, `opstatus` drops the listed events that name the message ID or its content hash. It also remembers the ID and drops later events that name it.

**Rationale**: The spec says the events leave the screen. A read that was in flight can record one after the commit. IDs are never reused, so remembering one is safe. An index write failure names a range of messages, not one, and stays.

## The interface

### Where each outcome shows

**Decision**: Deleted and Finishing close the confirmation and the sheet, reload the list, and show a toast, and focus goes to the list's heading. Not deleted, Refused, and Unconfirmed show as a line in the open confirmation. Unconfirmed also reloads the list behind it.

**Rationale**: [The design guide](../../frontend/DESIGN.md) keeps a confirmation open with a line below the buttons when its action fails, and moves focus to the result's heading when success removes the opener. Toasts are announced, have no timer, and have a Dismiss button, so each outcome stays until dismissed.

### Naming a message that was deleted elsewhere

**Decision**: When an export is refused for messages that no longer exist, the server returns their IDs, and the page names each as "Message 12".

**Rationale**: Nothing else about them remains, and the selection keeps only IDs and sizes.

**Alternatives considered**: Keep each selected message's subject in the browser to name it later. It would keep erased content in another tab for the sake of a label.

### What the confirmation shows when the original can't be read

**Decision**: `GET /api/messages/{id}` also returns the message's row.

**Rationale**: The confirmation must show a processed message's subject, sender, date, and size. When the original is missing or damaged, the content request fails, and today's history answer has no subject or sender.

## Records

### One ADR

**Decision**: ADR 0016, `docs/adr/0016-permanent-deletion.md`, written in the first delivery step, records the order of a deletion and the unfinished-deletion record, the directory lock shared by capture and removal, the rule that a deletion waits for an export, and the never-reused `processed_seq`.

**Rationale**: Each binds later work. Backup and verification (#8) must treat a deleted message as gone, and any new writer of blobs must take the lock.
