# Quickstart: Validate Slice 4

Use this guide to validate Slice 4. Automated checks cover most of it. The manual scenarios cover what they can't: a real browser's download list, real ZIP tools on Windows and macOS, a file over 4 GiB, and timing and memory at 10,000 messages. All mail here is synthetic.

[The API](contracts/http-api.md), [the export file](contracts/export-file.md), and [the data model](data-model.md) hold the details. Test names match the [plan](plan.md#credible-failures).

## Prerequisites

- Linux on amd64 or arm64, with [mise](https://mise.jdx.dev), `strace`, and `musl-gcc` installed, as for Slice 3. On macOS, `mise run linux:check` runs the automated checks on Linux, and scenarios 9 and 10 need a Linux machine.
- `unzip` and `bsdtar`, which the Go tests run on every export they make. On Debian or Ubuntu, run `sudo apt-get install unzip libarchive-tools` once in your own terminal. `mise run setup` stops with that hint when either is missing.
- `curl` and `jq` for the manual scenarios. Scenario 10 needs about 10 GB of free disk, and a Windows 11 and a macOS machine.

```sh
mise trust
mise install
mise run setup
```

## Automated checks

```sh
mise run check
```

Expected: exit 0.

| Command | Covers |
| ------- | ------ |
| `mise run server:test` | The export run, its checks, the ZIP layout and ZIP64, the manifest, `unzip`, `bsdtar`, `sha256sum -c`, and `shasum -a 256 -c` on every complete export, every stop, the 60-second windows, access and direct requests, Select all, the log, and markers |
| `mise run frontend:test` | The selection's rules and limit, state words, the poll's backoff, and the export toast's text |
| `mise run test:e2e` | Selecting across pages, Export to the browser's download, a cut transfer in Chromium's download list, failed originals, Select all, access from another site, keyboard, 360 px, axe |

## Setup for the manual scenarios

Use two terminals in the repository root. Stop any development server on port 8080 first.

```sh
mise run build
mkdir -p .data
chmod 700 .data
go run ./internal/sizing/cmd/sizing seed --data-dir .data/demo --messages 2000
bin/mailarkiv account create --data-dir .data/demo admin@example.test
```

In the second terminal:

```sh
bin/mailarkiv serve --data-dir .data/demo 2>> .data/demo.log
```

The log is appended to, so a restart in scenario 6 keeps the lines before it.

Sign in at <http://localhost:8080>. Scenarios 8 to 10 also need a session in the terminal. Replace the password:

```sh
curl -s -c .data/demo.cookies -H 'Content-Type: application/json' \
  -d '{"email":"admin@example.test","password":"<administrator password>"}' \
  http://localhost:8080/api/session
```

## 1. Export and check the file

1. On the message list, select 3 rows on page 1 and 2 on page 2.
2. Press Export.
3. Extract the saved file into `.data/x1` with `unzip`, and run the checks, replacing the file's path:

```sh
unzip -q <saved file> -d .data/x1
cd .data/x1 && sha256sum -c SHA256SUMS && shasum -a 256 -c SHA256SUMS && cd -
jq '{result, counts, first: .messages[0]}' .data/x1/manifest.json
```

Expected:

- The bar shows 5 selected, their total size, Clear, and Export. The browser saves `mailarkiv-export-<time>.zip`, and the page stays.
- The toast shows Sending, then Sent with 5 messages and the file's size.
- `messages/` holds 5 files named by hash. Both checks print `OK` five times.
- `result` is `complete`. Each entry's `history` matches the message's history drawer, oldest first.
- Press Export again. A second file saves. Its `SHA256SUMS` equals the first's.
- Import one of the `.eml` files. The answer is Already archived.

## 2. Selection rules

Expected, each from a fresh selection of a few rows:

- Moving to page 3, opening a message and closing it, opening Status and coming back, and reloading leave the selection unchanged.
- Changing the search's words or a filter, pressing Clear, or signing out empties it.
- After an export, the selection is still there.

## 3. Select all

1. Search for a sender in the fixed set, and select all results.
2. Import a new message, and select all results of a search for its sender right away, before processing reaches it.
3. Stop the search program with `pkill -f mailarkiv-search`, and use the list while it restarts.

Expected:

- Step 1 selects every result, including pages not opened, and shows the count and size.
- Step 2: the page says that messages not included yet aren't selected.
- Step 3: while search is unavailable, rows on the full list can still be selected and exported, and no Select all for a search is offered.

Scenario 9 checks the limit of 10,000 results.

## 4. A missing or damaged original before Export

1. Select 3 messages. Find one's content hash in its history drawer, then move its file away:

```sh
h=<content hash>
mv .data/demo/blobs/${h:0:2}/${h:2:2}/$h .data/moved-$h
```

2. Press Export, then accept the offer to export the others.
3. Move the file back. Select 3 messages again, append one byte to one of their originals with `printf x >> <path>`, and press Export.

Expected:

- Step 2: nothing downloads at first. The page names the message with Stored original missing and offers to export the others. Accepting removes it from the selection, saves a file with 2 messages, and shows Sent.
- Step 3: the page names the changed message with Stored original damaged.
- Status lists both with their internal IDs, and the problem count includes them. `.data/demo.log` has `export started` and `export ended` with `outcome=not_started reason=originals_unavailable` for each refused try.

Restore the original with `truncate -s -1 <path>` afterward.

## 5. An original damaged during the export

1. In the browser's developer tools, limit the network to a slow preset, so a 200-message export takes about a minute. Under Playwright, the DevTools protocol's throttling didn't reach the download. A rate-limited TCP proxy in front of the server did. Then use messages of about 200 KB, because the server's send buffer holds several megabytes before the transfer slows.
2. Select 200 messages and press Export. While the toast shows Sending, change one byte in the original of the selected message lowest in the list, which the export reaches last: `printf Q | dd of=<path> bs=1 seek=100 conv=notrunc`. Check that `sha256sum <path>` changed, because that byte may already have been `Q`.

Expected:

- The file saves. The toast shows Incomplete with 1 left out, and says the manifest lists it.
- `manifest.json` has `result` `incomplete`, and that entry has `path` null and `status` `left_out_original_damaged`. `SHA256SUMS` has no line for it, and both checks pass.
- Status lists Stored original damaged with its ID. The log's `export ended` line has `outcome=incomplete` and its ID in `left_out_ids`.

Restore the byte afterward.

## 6. Cut transfers

Keep the slow network from scenario 5, and start a 200-message export for each step:

1. Cancel the download in the browser's download list.
2. Stop the server with `Ctrl-C` in its terminal, then start it again.
3. Sign out in a second tab.

Expected, for each step:

- The browser's download list marks the download as failed.
- The toast shows Stopped and says the file can't be used. Step 2 also says MailArkiv restarted. Step 3 opens sign-in.
- The partial file, where the browser keeps one, fails `unzip -t` and holds no complete `manifest.json`.
- The log's `export ended` line has `outcome=stopped` with `reason` `transfer_broke`, `server_stopped`, and `session_ended`. No failure event is recorded.

A browser that stops reading for 60 seconds is covered by `TestExportStalls` and scenario 9's last step.

## 7. The browser doesn't start the download

1. In Chromium's developer tools, open Network request blocking and block `*/api/exports/*/file`. Under Playwright, the DevTools protocol's blocking didn't stop the download. Cancelling the click on the page's hidden `a[download]` link did.
2. Press Export and wait 61 seconds.

Expected: the toast shows Not started and says the browser didn't start the download. The log has `outcome=not_started reason=browser_did_not_fetch`.

A browser that asks where to save still fetches the file while its dialog is open, so it doesn't give Not started.

## 8. Direct requests

```sh
ids='{"message_ids":[1,2,3]}'
r=$(curl -s -b .data/demo.cookies -H 'Content-Type: application/json' -d "$ids" http://localhost:8080/api/exports)
file=$(echo "$r" | jq -r .export.file_address)
curl -s -o /dev/null -w 'no session %{http_code}\n' "http://localhost:8080$file"
curl -s -o /dev/null -w 'cross-site %{http_code}\n' -b .data/demo.cookies -H 'Sec-Fetch-Site: cross-site' "http://localhost:8080$file"
curl -s -o .data/x8.zip -w 'first %{http_code}\n' -b .data/demo.cookies "http://localhost:8080$file"
curl -s -o /dev/null -w 'second %{http_code}\n' -b .data/demo.cookies "http://localhost:8080$file"
for body in '{"message_ids":[]}' '{"message_ids":[1,1]}' '{"message_ids":["1"]}' '{"message_ids":[999999999]}'; do
  curl -s -w ' %{http_code}\n' -b .data/demo.cookies -H 'Content-Type: application/json' -d "$body" http://localhost:8080/api/exports
done
curl -s -o /dev/null -w 'forged POST %{http_code}\n' -b .data/demo.cookies -H 'Sec-Fetch-Site: cross-site' \
  -H 'Content-Type: application/json' -d "$ids" http://localhost:8080/api/exports
```

Expected: `no session 401`, `cross-site 403`, `first 200` with a ZIP that passes `unzip -t`, `second 404`. The four bodies answer `no_messages`, `repeated_message_id`, `bad_message_id`, and `unknown_message`. `forged POST 403`. Start another export and wait 61 seconds before fetching it: `404`.

## 9. Timing and memory at 10,000 messages

This uses its own data directory. Stop the demo server first. Create about 1 GB of synthetic mail, 10,000 files of about 103 KB:

```sh
mkdir -p .data/bulk
for i in $(seq -w 1 10000); do
  { printf 'From: bulk@example.test\r\nTo: admin@example.test\r\nSubject: Bulk %s\r\nMessage-ID: <bulk-%s@example.test>\r\nDate: Sun, 06 Dec 2026 12:00:00 +0000\r\n\r\n' "$i" "$i"
    head -c 75000 /dev/urandom | base64 -w 76 | sed 's/$/\r/'
  } > .data/bulk/$i.eml
done
```

Create an account on `.data/big`, serve it, sign in with `curl` as above, and import the files:

```sh
for f in .data/bulk/*.eml; do
  curl -s -o /dev/null -w '%{http_code}\n' -b .data/demo.cookies --data-binary @"$f" http://localhost:8080/api/imports
done | sort | uniq -c
```

On a host with 4 cores and 8 GiB of memory, record the server's memory every half second in one terminal:

```sh
pid=$(pgrep -f 'mailarkiv serve'); while sleep 0.5; do ps -o rss= -p "$pid"; done > .data/rss.txt
```

In another, export everything:

```sh
ids=$(curl -s -b .data/demo.cookies http://localhost:8080/api/messages/ids | jq -c '{message_ids: [.messages[].id]}')
curl -s -o .data/x9.json -w 'check %{time_total}s\n' -b .data/demo.cookies -H 'Content-Type: application/json' -d "$ids" http://localhost:8080/api/exports
curl -s -o .data/x9.zip -w 'first byte %{time_starttransfer}s, all %{time_total}s\n' -b .data/demo.cookies \
  "http://localhost:8080$(jq -r .export.file_address .data/x9.json)"
```

Then select all 10,000 in the browser, press Export, and note when the browser starts saving.

Expected (SC-007):

- `10000 201` from the import loop.
- `check` plus `first byte` is under 5 seconds, and the browser starts saving within 5 seconds of Export.
- `all` is under 120 seconds.
- The highest line of `.data/rss.txt` minus the first is under 102,400 KiB.

Search for `bulk` in the browser. It has exactly 10,000 results: Select all is offered and takes under 3 seconds (SC-011). Import one more file from a copy of `.data/bulk/00001.eml` with a new `Message-ID`, and search again: 10,001 results, no Select all, and the page says to narrow the search to 10,000 or fewer.

Last, stall a transfer: start an export of all 10,000 with `curl` as above, but end the fetch with `| sleep 75` instead of `-o .data/x9.zip`, so nothing reads it. The log's `export ended` line has `outcome=stopped reason=no_progress`.

Record the numbers, the host, and the commit in the pull request.

## 10. A file over 4 GiB

Create 30 originals of exactly 150,000,000 bytes, 4.5 GB in all, import them into `.data/big` as in scenario 9, select them, and export:

```sh
mkdir -p .data/huge
for i in $(seq -w 1 30); do
  { printf 'From: huge@example.test\r\nSubject: Huge %s\r\nMessage-ID: <huge-%s@example.test>\r\n\r\n' "$i" "$i"
    head -c 113000000 /dev/urandom | base64 -w 76
  } > .data/huge/$i.eml
  truncate -s 150000000 .data/huge/$i.eml
done
```

Expected (SC-008):

- On Linux, `unzip -t` and `bsdtar -tf` list 32 entries with no error. Extracting with each and running `sha256sum -c SHA256SUMS` passes.
- On Windows 11, Extract All in File Explorer gives 30 files, and in PowerShell in the extracted folder this prints nothing:

```powershell
Get-Content SHA256SUMS | ForEach-Object {
  $hash, $path = $_ -split '  ', 2
  if ((Get-FileHash -Algorithm SHA256 $path).Hash.ToLower() -ne $hash) { "FAILED $path" }
}
```

- On macOS, opening the file in Finder extracts it with Archive Utility, and `shasum -a 256 -c SHA256SUMS` passes.

## 11. Keyboard, width, and screen reader

Expected (SC-010):

- With the keyboard alone, select rows on two pages, export, and dismiss the outcome. Every control is reachable in order and shows focus.
- At 360 px wide, the list, the selection bar, and the toast need no sideways scrolling.
- A screen reader hears the selection count change and every export state.

## 12. Nothing private in the log or status

Import a message whose subject, sender, and file name hold `MARKER-4`, and run exports that end Sent, Incomplete, Stopped, and Not started, including a Select all on a search for `MARKER-4`. `TestNoMarkersInLogOrStatus` covers source, server, user, and folder names with a test IMAP server.

Expected: `grep -c MARKER-4 .data/demo.log` prints 0, and the status screen doesn't show it.

## Clean up

Stop the server, then:

```sh
rm -rf .data/demo .data/big .data/bulk .data/huge .data/x1 .data/x8.zip .data/x9.* .data/rss.txt .data/demo.cookies .data/moved-*
```
