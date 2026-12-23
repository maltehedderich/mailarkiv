# ADR 0011: Exports use the browser's own download

**Status:** Adopted, 2026-12-06

## Context

Slice 1 downloads one original or one attachment by fetching it into the page and saving it as a `Blob`. The page holds the whole file until the last byte arrives, so it can say in a toast why a download failed instead of leaving a broken file in the download list. An original is at most 150,000,000 bytes, capture's size limit, so that buffer has a bound.

Slice 4 exports up to 10,000 selected messages as one ZIP file, which can reach several gigabytes. The page can't hold that. Before anything downloads, the page must still name each message whose stored original is missing or damaged, and offer to export the others.

Constitution principle I requires an ADR and a plan to converge for a second way to do something the code already does.

## Decision

An export reaches the browser in two requests:

1. `POST /api/exports` checks the selection, checks that every original exists with its recorded size, reads the snapshot the manifest needs, and answers with an export ID and a file address. A refusal comes back to the page as JSON, so the page can name the messages that failed.
2. The page clicks a hidden `<a download>` that points at `GET /api/exports/{id}/file`. The browser saves the answer as it arrives, in its own download list. The page follows the export by polling `GET /api/exports/{id}`.

The file address works once, for the session that started the export, from the same origin, within 60 seconds of the start. Every other request for it gets no byte of the file.

| Download | Path |
| -------- | ---- |
| One original or one attachment, at most 150,000,000 bytes, whose failure the page reports in a toast | Through the page, as in Slice 1 |
| An export | The browser's own download, after the check |

**Plan to converge** ([#69](https://github.com/maltehedderich/mailarkiv/issues/69)): a later structural change moves single downloads onto the export's two requests: a check that answers why the download would fail, then the browser's download. It then removes the in-page buffer. It is separate from Slice 4 because it changes Slice 1 and 3 screens and their tests, and the two requests should first prove themselves in the end-to-end suite.

We rejected:

- **A form POST straight into the download:** the download would start from the click itself, but a refused check would either replace the page or land in a hidden frame the page can't read. Every MailArkiv answer also carries `frame-ancestors 'none'`. The page couldn't name the failed messages or offer to export the others.
- **A `Blob` in the page, as Slice 1 does:** the page would hold the whole export in memory.
- **A service worker that streams into a download:** it reaches the same browser download through a second component that the page must install, update, and test.
- **The File System Access API:** Chromium only.

## Consequences

- The click comes after the POST answers, not straight from the Export press. Chromium keeps a click's activation for 5 seconds and asks before a second automatic download from one site, so the POST must answer well inside that. A browser that holds the download back, or a user who answers its prompt late, gives Not started after 60 seconds, so the page never waits forever. Firefox and Safari weren't checked.
- The answer has no `Content-Length`, because originals that fail their check during the export are left out. HTTP/1.1 then sends it chunked, and any failure after the headers ends the connection without the final chunk, which Chromium marks as a failed download. The file's own layout, in [ADR 0012](0012-export-file-format.md), is the second signal.
- The server can't tell a cancelled download from a dropped connection: both fail a write.
- Go writes the final chunk after the handler returns. A connection that breaks in that moment shows Sent on the page while the browser marks the download failed. The browser's download list is the record of what was saved.
- Until single downloads converge, MailArkiv has two download paths, each with its own tests.
