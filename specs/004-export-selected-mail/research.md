# Research: Export Selected Mail

Each section records a decision, why it was made, and what else was weighed. Facts about Go's ZIP writer come from the Go 1.27.4 source on the development host (`src/archive/zip/writer.go`). Facts about MailArkiv come from the code at commit `a2d1237`.

## Delivery

### How the file reaches the browser

**Decision**: Two requests. `POST /api/exports` checks the selection, reads the snapshot the manifest needs, and answers with an export ID. The page then clicks a hidden `<a download>` that points at `GET /api/exports/{id}/file`, and the browser saves the answer as it arrives, in its own download list. The page follows the export through `GET /api/exports/{id}`.

**Rationale**:

- FR-015 needs checks before the download and a page that names the messages that failed them. Only a `fetch` can read a refusal and stay on the page.
- The browser's download writes to disk as bytes arrive. Slice 1's downloads hold the whole file in the page until the last byte, which works for one original of at most 150,000,000 bytes and not for an export of several gigabytes.
- The click comes after the POST answers, not straight from the Export press. Browsers may block or ask about a download that a page starts without a recent click; Chromium asks before a second automatic download from one site. Chromium keeps a click's activation for 5 seconds, so the POST must answer well inside that. It stats each original and reads catalog rows, and quickstart scenario 9 measures it at 10,000 messages. A browser that still holds the download back, or a user who answers its prompt late, gives Not started after 60 seconds (FR-017), so the page never waits forever. Firefox and Safari weren't checked.

**Alternatives considered**:

- A form POST straight from the click into the download. The download would start from the click itself, but a refused check would either replace the page or land in a hidden frame the page can't read, so FR-015's named failures and its offer to export the others couldn't show. Every MailArkiv answer also carries `frame-ancestors 'none'`.
- Fetching the ZIP into the page and saving a `Blob`, as Slice 1 does. The page would hold the whole export in memory.
- A service worker that streams into a download. It reaches the same browser download through a second component that the page would have to install, update, and test.
- The File System Access API. Chromium only.

### A second way to download

**Decision**: ADR 0011, `docs/adr/0011-exports-use-the-browser-download.md`, written in step 1, records that exports use the browser's own download while one original and one attachment keep Slice 1's in-page download. The rule: a single file of at most 150,000,000 bytes, whose failure the page reports in a toast, goes through the page; an export goes to the browser. To converge, a later structural change moves single downloads onto the export's two requests: a check that answers why it failed, then a browser download. It then removes the in-page buffer. It is separate work because it changes Slice 1 and 3 behavior that has its own tests, and this slice should first prove the two requests in the end-to-end suite.

**Rationale**: Constitution principle I requires an ADR and a plan to converge for a second way to do something. The in-page path exists so the page can say why a file wasn't saved, and the export's check before the download gives the same answer without buffering.

**Alternatives considered**: Moving single downloads in this slice, which widens it into Slice 1 and 3 screens and tests. Keeping both paths with no plan to converge, which principle I doesn't allow.

### A cut transfer never passes for complete

**Decision**: The answer has no `Content-Length`, so HTTP/1.1 sends it chunked. After the headers, any failure ends the handler with `panic(http.ErrAbortHandler)`, as `internal/web/download.go` does, so the connection closes without the final chunk. `manifest.json` is the last entry, and the ZIP's central directory follows it.

**Rationale**:

- The length depends on which originals fail their check during the export, so it isn't known when the headers go out.
- Chromium fails a chunked download that ends without its last chunk. Other browsers weren't checked, so the file's own structure is the second signal.
- A file cut before the manifest's last byte has no complete manifest, as FR-018 requires. A file cut after it, inside the central directory, has a complete manifest but no end of central directory record. `unzip` and Go's reader read that record first and refuse the file. `bsdtar` 3.8.5 doesn't: it falls back to reading entries from the start, stops at the central directory, and lists and extracts every entry with exit code 0, the manifest included. Any reader that extracts entry by entry from the start does the same. The central directory takes about 130 bytes per message, about 1.3 MB for 10,000, so this window is small but real. The operator guide says that a ZIP file that doesn't open is incomplete, whatever it holds, and SC-006's cut points gain one inside the central directory.

**Alternatives considered**: A `Content-Length` computed up front, which breaks whenever an original is left out during the export. A trailing marker entry after the manifest, which only moves the window, because the ZIP format puts the central directory last.

### Progress and outcome

**Decision**: Each export is a record in memory. The page polls `GET /api/exports/{id}` every second while the export waits for the browser or sends, and keeps the record's ID in the tab's `sessionStorage`, so the export toast survives moving between screens and reloading. When a poll gets no answer from MailArkiv, the toast says it can't show the export's progress, and polling continues at 1, 2, 5, then every 10 seconds.

- An export becomes Sent or Incomplete only after its handler has written the last byte of the ZIP file and the flush returned. Go writes the final chunk after the handler returns, and the handler can't see whether that write failed, so a connection that breaks in that moment shows Sent while the browser shows failed. The operator guide already makes the browser's download list the authority on what was saved.
- Records live until the server stops. Of the finished ones, the server keeps the newest 1,000. A poll that gets 404 for the tab's own export means MailArkiv restarted, because records otherwise outlive any tab that follows them. The page shows Stopped and says so (FR-020).
- Any signed-in administrator who knows an export's ID can read its state. FR-021 asks for a signed-in administrator, and FR-024 binds only the file to the starting session. A tab whose session expired during an export can sign in again and read the outcome instead of guessing it.

**Alternatives considered**: Server-sent events or a WebSocket, a second kind of connection that proxies treat differently, for an update that a one-second poll serves. An instance ID in each answer to detect a restart, which only matters once records can vanish another way.

## Export run

### Snapshot at the start

**Decision**: `POST /api/exports` reads, in one read transaction in `archive`, each selected message's content hash, size, first archive time, and every history entry, oldest first, ordered by the list's order. It then reads the labels of every folder the entries name through `collect.Labeler`, in one call. The export keeps this snapshot in memory and writes the manifest from it (FR-012).

**Rationale**: Entries captured during the export and a source renamed after the start then stay out of the manifest, as the spec's edge cases require. The label read is a second query in another module, so a source renamed between the two reads shows its new name. The two reads are milliseconds apart, after the request starts and before the export's start time is set.

The snapshot passes the selected IDs as one JSON array parameter to SQLite's `json_each`, so 10,000 IDs need no list of 10,000 placeholders. It holds no content, only hashes, sizes, times, and history.

### Check before the download

**Decision**: After the snapshot, `archive` stats each original's file. A missing file is Stored original missing; a file whose size differs from the catalog's is Stored original damaged. Each records a failure event, as Slice 1's checks do, and the POST answers 409 with the messages and reasons. Nothing is hashed at this point.

**Rationale**: The spec's assumption. At 10,000 messages a stat each is fast, and hashing every original first would delay a 1 GB export by many seconds and a large one by minutes, past the click's activation and past a proxy's patience.

### Check of each original during the export

**Decision**: Before writing an entry, the export opens the original through `archive.OpenVerified`, which hashes the whole file and returns it at its start. The same pass now also computes the CRC-32 that the ZIP header needs. A missing or mismatched original is left out, its failure event recorded by `OpenVerified`, and the export goes on (FR-016). A read that fails while the entry is being sent can't be taken back, because its header and some bytes are already out. The export then stops with the reason `read_failed`, records Stored original damaged through `archive.RecordDamaged`, and ends the connection, as a single download does.

**Rationale**: The same check as a single download, and the same file handle for the check and the send, so the bytes sent are the bytes checked. Each original is read twice, once to check and once to send. The second read normally comes from the page cache.

**Alternatives considered**: Hashing while sending, with a data descriptor after the bytes, which reads once but can't leave out an original that fails, because its bytes are already in the file.

### Stopping

**Decision**:

| Cause | How the export sees it | Reason |
| ----- | ---------------------- | ------ |
| The browser cancels, or the connection drops | A write fails | `transfer_broke` |
| No progress for 60 seconds | A write fails with `os.ErrDeadlineExceeded`, because each write first moves the deadline 60 seconds ahead, as `stallWriter` does | `no_progress` |
| The session ends | `identity.SessionActive` is false before the next entry, including `SHA256SUMS` and `manifest.json` | `session_ended` |
| The server shuts down | `http.Server.RegisterOnShutdown` calls the export module's `Stop`, which cancels every running export and sets its write deadline to now | `server_stopped` |
| An original fails after its check | A read fails partway through an entry | `read_failed` |

**Rationale**: `server.Shutdown` waits for handlers and doesn't cancel their contexts, so without `Stop` an export would run until the 5-second grace ends and `Close` cuts it. `Stop` ends it at once and logs the outcome. A write blocked by a reader that stopped reading doesn't see a cancelled context, so `Stop` also moves the connection's write deadline to now, which `net.Conn` allows from another goroutine. Checking the session before each entry costs one indexed read on the catalog's reader pool, 10,002 for the largest export. Because the check runs between entries, a session that ends while an entry is being written stops the export when that entry is done, so the file always ends at an entry's edge for this cause.

### The 60-second windows

**Decision**: The POST arms a timer for 60 seconds. If the browser hasn't fetched the file by then, the export ends Not started with the reason `browser_did_not_fetch`. A file request claims the export once: it must come from the session that started it, inside the 60 seconds, and before any other claim (FR-024). Every other request gets 404 `not_found` and no byte.

**Rationale**: One rule answers a second fetch, another session's fetch, a late fetch, and an unknown ID, so a direct request learns nothing about which case it hit. The timer uses the injected clock, so `testing/synctest` checks it without waiting.

### Order

**Decision**: The server sorts the selected messages into the list's order: list date, then first archive time, then ID, newest first. Entries, `SHA256SUMS` lines, and manifest entries follow it.

**Rationale**: Search answers in list order too, so the order is the same for a selection from the list and one from a search, whatever order the page sent the IDs in. A second export of the same selection then has the same `.eml` files and the same `SHA256SUMS` (User Story 1 scenario 12).

### Session binding

**Decision**: `identity.Session` gains `Key`, the SHA-256 of the session's token, which is already the `session` table's key. The export stores the key of the session that started it. `identity` gains `SessionActive(ctx, key)`, which reads the row and its expiry.

**Rationale**: The export never holds the token itself, and the check is the same one `LookupSession` makes.

## ZIP file

### Entries with sizes and CRC-32 in their headers

**Decision**: Every entry is stored without compression and written with `zip.Writer.CreateRaw`. The header carries the CRC-32 and both sizes, and flag bit 3 stays clear. `SHA256SUMS` is built in memory first, so its CRC-32 and size are known too. `manifest.json` is encoded twice, one message at a time: once for its CRC-32 and size, then into the file. Encoded whole, the 1 MB manifest of 2,001 messages took 12 MB of allocations, and the heap in use rose 8.5 MB during the export. `TestExportStreams` caught it; streamed, the rise is under 4 MB.

**Rationale**:

- `CreateHeader` always sets bit 3 and writes a data descriptor after the bytes, with zero sizes in the local header. `CreateRaw` with bit 3 clear writes no data descriptor (`writeHeader`, `noDataDescriptor`), so every local header holds the real sizes. Tools that read local headers, and readers that stream, need nothing else.
- No entry needs ZIP64 in its local header, because no original is larger than 150,000,000 bytes. Past 4 GiB, `Close` adds a ZIP64 extra field with the offset to each central directory entry beyond it, and writes the ZIP64 end records. 10,000 entries stay under the 65,535 entries a plain end record can count.
- Deflate's compressed size isn't known before the entry is written, which brings back data descriptors or a buffer of up to 150 MB per message. Stored entries cost no CPU, and each entry's size equals its original's. The file is as large as the originals.

**Alternatives considered**: `CreateHeader` with Store, which puts zero sizes in every local header and leaves a streaming reader to find each entry's end from its data descriptor. Deflate.

### Attributes, times, and names

**Decision**: Names are ASCII, `messages/<hash>.eml`, with no directory entry. No Unix mode is set, so the creator stays MS-DOS and `unzip` applies the umask. Internal attributes stay 0, which marks an entry as binary, so no tool converts line endings unless asked, as with `unzip -a`. Each entry's modified time is the export's start time in UTC, with the extended timestamp field Go writes.

**Rationale**: Names from content hashes can't collide, carry no text from mail, and can't form a path. Nothing about an entry invites a tool to change its bytes.

### Checking real tools

**Decision**: Go tests extract every complete export they produce with `unzip` and `bsdtar` and run `sha256sum -c` and `shasum -a 256 -c`. `TestZip64Layout` writes more than 4 GiB of generated entries through the export's writer into a sink that keeps only the first and last megabyte, then reads the central directory and end records from the tail. Extracting a real file over 4 GiB with `unzip`, `bsdtar`, Windows 11, and macOS is quickstart scenario 10.

**Rationale**: The tool checks run on every export the tests make. A real file over 4 GiB needs about 9 GB of disk for the file and its extraction, too much for every CI run. The layout test checks Go's ZIP64 output on every run.

## Manifest

### Format

**Decision**: JSON, format version 1, in [contracts/export-file.md](contracts/export-file.md). ADR 0012, `docs/adr/0012-export-file-format.md`, written in step 1, records the file's layout and the version rule, because recipients and later slices depend on them. Slice 7 adds journal envelopes to it.

**Rationale**: The spec's assumptions choose JSON over CSV. The layout and the version rule outlast this slice and constrain Slices 5 and 7, which makes them ADR material under the constitution's governance.

### Exact values

**Decision**: Strings go into the manifest as they are recorded. `encoding/json` escapes control characters and writes the rest as UTF-8, so a reader gets back the same string. The encoder has `SetEscapeHTML(false)`, so `<`, `>`, and `&` stay readable. Every value is valid UTF-8 by construction: account addresses come from `identity.ParseAddress`, import file names must be valid UTF-8 (`archive.ImportMeta`), and source names, user names, and folder names are checked when collect stores them (`internal/collect/input.go`). The snapshot checks each string anyway, because `encoding/json` would silently replace invalid bytes. A failed check is an internal error before the download starts.

### MailArkiv version

**Decision**: `debug.ReadBuildInfo().Main.Version`. Since Go 1.24, `go build` stamps the main module's version from version control: a tag such as `v0.4.0`, or a pseudo-version with the commit, plus `+dirty` for uncommitted changes. A build without version control gives `(devel)`.

**Rationale**: No new build flag or variable. The sizing tool already reads the same build information.

## Selection

### Where it lives

**Decision**: In the tab's `sessionStorage`, as the scope and a map from message ID to size. The scope is the full list, or one search's words and filters in a canonical form. The store clears when the scope changes, when Clear is pressed, and on sign-out. It holds at most 10,000 entries, about 200 KB as JSON.

**Rationale**: FR-002's rules match the tab's lifetime, and `sessionStorage` survives a reload. Sizes are kept so the page can show the total without asking the server.

### Selecting all

**Decision**: `POST /api/search/ids` takes a search's fields without `page` and answers with every matching message's ID and size, up to 10,000, through one call to the search process with offset 0 and limit 10,000. The search process allows up to 100,050 (`MAX_RESULTS`), so the Rust program doesn't change. When the search has no terms, which is the full list, and for `GET /api/messages/ids`, `archive` reads IDs and sizes in list order. More than 10,000 answers 409 with the total. The words stay in the body, as Slice 3 requires.

**Rationale**: Offering Select all only up to 10,000 results needs the total, which the page already has. The server checks again, because results can grow between the page's last search and the press. The answer is about 200 KB of JSON. The limit is a parameter of `search.MatchingIDs` and `archive.ListSizes`, because it is the export's rule and neither module may import `export`; their tests pass a limit of 3. Quickstart scenario 9 checks 10,000 and 10,001 results and times SC-011's 3 seconds, because importing 10,000 messages takes too long for the default suite.

## Log

**Decision**: Two `slog` lines per export, `export started` and `export ended`, each with `export_id` and `account_id`. The start line adds `selected`. The end line adds `selected`, `exported`, `left_out`, `bytes_sent`, `outcome`, `reason`, and `left_out_ids`. A request refused for its syntax isn't an export and isn't logged. A selection refused by the check before the download logs both lines, with `outcome=not_started`, `reason=originals_unavailable`, and the failed IDs as `left_out_ids`. Failure events go to the log and status screen through `opstatus`, as before.

**Rationale**: FR-026. Everything in the two lines is an internal ID, a count, or a closed word. A list of 10,000 IDs makes a line of about 80 KB, which journald splits at its 48 KB line limit; the failure events carry each ID on a line of its own as well.
