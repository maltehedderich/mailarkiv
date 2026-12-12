# ADR 0012: The export file's format

**Status:** Adopted, 2026-12-06

## Context

An export is a ZIP file that leaves MailArkiv. Recipients open it with common tools, check its files, and import its messages elsewhere. Later slices add to it; Slice 7 adds journal envelopes. Its layout is a contract that outlasts Slice 4.

Three things shape it:

- Each `.eml` holds the stored original's bytes, unchanged. Rule 11 in [ARCHITECTURE.md](../ARCHITECTURE.md) rules out mbox for that reason.
- MailArkiv writes the file while the browser downloads it, and checks each original against its hash just before writing it. An original that fails is left out, so the file's length isn't known when its first byte goes out ([ADR 0011](0011-exports-use-the-browser-download.md)).
- A file cut short must not pass for complete.

## Decision

The file is named `mailarkiv-export-<YYYYMMDD>T<HHMMSS>Z.zip`, from the export's start time in UTC, and holds:

```text
messages/<sha256>.eml     one per exported message, in list order
SHA256SUMS
manifest.json             always last
```

| Rule | Value |
| ---- | ----- |
| Compression | None. Every entry is stored (method 0) |
| Local headers | Written with `zip.Writer.CreateRaw`, with the CRC-32 and both sizes filled in and flag bit 3 clear, so there are no data descriptors. `SHA256SUMS` is built in memory first, so its size is known too. `manifest.json` is encoded twice, one message at a time: once for its size and CRC-32, then into the file, so a manifest of 10,000 messages is never held whole |
| ZIP64 | Only past 4 GiB, where Go's `Close` adds it to the central directory and the end records. No original is larger than 150,000,000 bytes, so no local header needs it |
| Names | `messages/` and the original's SHA-256 in lowercase hex, which is its content hash. ASCII, no directory entries, and no text from mail |
| Attributes | Internal attributes 0, which marks every entry as binary. No Unix mode, so the creator stays MS-DOS |
| Modified time | The export's start time, in the MS-DOS field and the extended timestamp field |
| Order | Messages newest first by list date, then first archive time, then ID, whatever order the page sent them in. Then `SHA256SUMS`, then `manifest.json` |
| `SHA256SUMS` | One line per `.eml`, in the same order: the hash, two spaces, the path, and a line feed. `sha256sum -c` and `shasum -a 256 -c` read it |
| `manifest.json` | UTF-8 JSON, indented with two spaces, ending in a line feed. `format` is `mailarkiv-export` and `format_version` is `1`. It holds the MailArkiv build version, the export ID, the start time, the exporting administrator, `result` (`complete` or `incomplete`), the counts, and one entry per selected message with its path or null, hash, size, ID, first archive time, status, and history, oldest first. Times are RFC 3339 in UTC with milliseconds. Strings are the recorded values exactly, with `<`, `>`, and `&` unescaped |

[The slice's contract](../../specs/004-export-selected-mail/contracts/export-file.md) lists every field. The operator guide repeats it for readers outside the project.

**Version rule:** a change keeps every version 1 field readable as written, or raises `format_version`. Readers ignore fields they don't know and skip history entries whose `kind` they don't know, so adding a field or a history kind, such as `archive_import`, doesn't raise the version.

**A complete file:** the ZIP opens, `manifest.json` is present and valid JSON, and its `result` is `complete`. Because the manifest comes last, a file cut before its last byte has no complete manifest. A file cut after it lacks the ZIP's end records, which `unzip` and Go's reader read first. `bsdtar` and other readers that go entry by entry from the start don't need them.

We rejected:

- **Deflate:** an entry's compressed size isn't known until it is written, which brings back data descriptors or a buffer of up to 150 MB per message. Stored entries cost no CPU.
- **`CreateHeader` with data descriptors:** Go's `CreateHeader` always sets bit 3 and writes zero sizes in the local header, so a streaming reader must find each entry's end from the descriptor after it. It would let MailArkiv hash while sending, but an original that failed its check would already be in the file.
- **A CSV manifest:** a spreadsheet runs a subject, file name, or folder name that starts with `=` or `+` as a formula, and the usual guard changes the value. JSON keeps exact values and holds a message's whole history in one entry.
- **mbox:** it escapes `From ` lines, so the bytes don't stay exact.
- **A marker entry after the manifest:** it only moves the window for a cut file, because the ZIP format puts the central directory last.

## Consequences

- The file is as large as its originals together, plus headers and about 130 bytes of central directory per message.
- A cut inside the central directory leaves a complete `manifest.json` in a file that `unzip` and Go's reader refuse. `bsdtar` reads entries from the start, stops at the central directory, and extracts every entry, the manifest included, as any reader that extracts entry by entry would. The operator guide says a ZIP file that doesn't open is incomplete, whatever it holds.
- Each original is read twice: once to check its hash and compute its CRC-32, and once to send it. The second read normally comes from the page cache.
- Entry times are UTC in the MS-DOS field, which has no time zone. Windows shows them as local time.
- The manifest isn't signed. It can't show that nobody changed the file after it left MailArkiv.
