# Quickstart: Validate Importing an Archive File

Use this guide to validate the feature. Automated checks cover most of it. The manual scenarios show a reviewer the command's real output, the running server picking up the mail, and the time for 30,444 entries. All mail here is synthetic, at `example.test`.

[The command line contract](contracts/cli.md), [the API](contracts/http-api.md), [the export file](contracts/export-file.md), and [the data model](data-model.md) hold the details. Risk numbers match the [plan](plan.md#credible-failures).

## Prerequisites

- Linux on amd64 or arm64, with [mise](https://mise.jdx.dev), `strace`, `musl-gcc`, `unzip`, and `bsdtar` installed, as for Slice 4. On macOS, `mise run linux:check` runs the automated checks on Linux.
- GNU `tar`, `gzip`, `sha256sum`, and `bash` for the manual scenarios. Scenario 9 needs about 2 GB of free disk.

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
| `mise run server:test` | `bulkimport` on generated tar, tar.gz, and ZIP files: formats, entries, names, rejections, stops, the size limit, and progress. `StoreArchiveEntry`, migration 0004, the poll, the web JSON, and the manifest. Process tests: exit codes, escaping, the crash matrix, reruns, two imports at once, a running server, and markers |
| `mise run frontend:test` | The `archive_import` parser cases and the entry names |
| `mise run test:e2e` | `archive-import.spec.ts`: a `.tar.gz` imported beside the running server, then the list, processing, search, the history drawer, and the download |

## Setup for the manual scenarios

Use two terminals in the repository root, in bash. Stop any development server on port 8080 first.

```bash
mise run build
mkdir -p -m 700 .data/arc
bin/mailarkiv account create --data-dir .data/arc admin@example.test
```

In the second terminal:

```bash
bin/mailarkiv serve --data-dir .data/arc 2>> .data/arc.log
```

Sign in at <http://localhost:8080>.

Back in the first terminal, write 200 messages in MailArchiva's `xx/yy/<hash>.eml` layout and pack them:

```bash
make_messages() { # make_messages DIR COUNT WORD
  mkdir -p "$1"
  for i in $(seq 1 "$2"); do
    printf 'From: sender%s@example.test\r\nTo: archive@example.test\r\nSubject: %s message %s\r\nMessage-ID: <%s-%s@example.test>\r\nDate: Fri, 11 Dec 2026 10:00:00 +0000\r\n\r\nThe word %s%sz appears only here.\r\n' \
      "$i" "$3" "$i" "$3" "$i" "$3" "$i" > "$1/new"
    h=$(sha256sum < "$1/new" | cut -c1-64)
    mkdir -p "$1/${h:0:2}/${h:2:2}"
    mv "$1/new" "$1/${h:0:2}/${h:2:2}/$h.eml"
  done
}
make_messages .data/src 200 quickstart
(cd .data/src && tar -czf ../export.tar.gz *)
```

## 1. Import while the server runs

```bash
bin/mailarkiv import --data-dir .data/arc --source MailArchiva .data/export.tar.gz; echo "exit $?"
```

Expected:

```text
Imported:   200
Duplicates: 0
Rejected:   0
Ignored:    0
exit 0
```

- Reload the list without restarting the server. It shows 200 messages. Within a few seconds they turn processed, without a restart.
- Search for `quickstart17z`. One message is found within 60 seconds.
- Download that message and compare it with its entry. The two sums match:

```bash
sha256sum <downloaded file>
grep -rl quickstart17z .data/src | xargs sha256sum
```

## 2. History

Open the message from scenario 1 and its history.

Expected: one entry. Its name is the entry path, such as `3f/a9/3fa9….eml`, in full. Imported from shows `MailArchiva`, and Archive shows `export.tar.gz`. Before processing reaches a message, its row shows `MailArchiva` and the entry path.

## 3. Run it again

```bash
bin/mailarkiv import --data-dir .data/arc --source MailArchiva .data/export.tar.gz; echo "exit $?"
bin/mailarkiv import --data-dir .data/arc --source 'Old server' .data/export.tar.gz; echo "exit $?"
```

Expected: both report `Imported: 0` and `Duplicates: 200`, and exit 0. The list still holds 200 messages. The message from scenario 2 now has two history entries: one for `MailArchiva` and one for `Old server`. A third run with either label adds nothing.

## 4. Rejected and ignored entries

```bash
mkdir -p .data/mixed/inbox && cd .data/mixed
: > inbox/empty.eml
printf 'hello, no header here\n' > inbox/no-header.eml
{ printf 'Subject: big\r\n\r\n'; head -c 150000000 /dev/zero; } > inbox/big.eml
printf 'Subject: upper case\r\n\r\nupper\r\n' > inbox/UPPER.EML
ln inbox/UPPER.EML inbox/hard.eml
ln -s UPPER.EML inbox/link.eml
printf 'not mail\n' > inbox/notes.txt
tar --sort=name -czf ../mixed.tar.gz inbox
cd - > /dev/null
bin/mailarkiv import --data-dir .data/arc --source MailArchiva .data/mixed.tar.gz; echo "exit $?"
```

Expected, with the rejected entries in the order `tar` packed them:

```text
Imported:   1
Duplicates: 0
Rejected:   3
Ignored:    3

Rejected entries:
  inbox/big.eml: larger than 150,000,000 bytes
  inbox/empty.eml: empty
  inbox/no-header.eml: no header line
exit 3
```

The folder `inbox` isn't counted. The hard link, the symbolic link, and `notes.txt` are ignored.

## 5. A damaged archive file

```bash
size=$(stat -c %s .data/export.tar.gz)
head -c $((size / 2)) .data/export.tar.gz > .data/cut.tar.gz
mkdir -p -m 700 .data/arc2
bin/mailarkiv account create --data-dir .data/arc2 admin@example.test
bin/mailarkiv import --data-dir .data/arc2 --source MailArchiva .data/cut.tar.gz; echo "exit $?"
```

Expected on stderr, with nothing on stdout and nothing stored in `.data/arc2`:

```text
Checking the archive file…
The archive ends early or is damaged. Nothing was imported.
exit 1
```

A plain tar has no checksum, so a cut one imports the entries before the cut and then stops:

```bash
(cd .data/src && tar -cf ../export.tar *)
size=$(stat -c %s .data/export.tar)
head -c $((size / 2 + 100)) .data/export.tar > .data/cut.tar
bin/mailarkiv import --data-dir .data/arc2 --source MailArchiva .data/cut.tar; echo "exit $?"
```

Expected: the report shows some imported and 0 rejected, then:

```text
The import stopped: the archive ends early or is damaged.
It stopped at <entry path>.
Run the same command again to continue. Entries already imported count as duplicates.
exit 1
```

The second line is missing when the cut fell between entries. A ZIP cut the same way is refused before any entry:

```bash
(cd .data/src && bsdtar --format zip -cf ../export.zip *)
head -c 1000 .data/export.zip > .data/cut.zip
bin/mailarkiv import --data-dir .data/arc2 --source MailArchiva .data/cut.zip; echo "exit $?"
```

Expected: `That ZIP file can't be read. Its end is missing or damaged.` and exit 1. Then import `.data/export.zip` whole into `.data/arc2`: the entries the cut tar stored are duplicates, the rest are imported, and the command exits 0.

## 6. Interrupt and kill, then run again

```bash
make_messages .data/src3 10000 interrupt
(cd .data/src3 && tar -czf ../three.tar.gz *)
bin/mailarkiv import --data-dir .data/arc --source MailArchiva .data/three.tar.gz; echo "exit $?"
```

Press Ctrl-C after a second. The check of 10,000 small messages ends well before that. A Ctrl-C during the check ends the command at once, with no report and nothing stored.

Expected: the report with the counts so far, `The import stopped: it was interrupted.`, and exit 1. An import that runs longer than 10 seconds prints lines such as `So far: imported 1200, duplicates 0, rejected 0, ignored 0.` before that.

Now kill it hard and run it again:

```bash
bin/mailarkiv import --data-dir .data/arc --source MailArchiva .data/three.tar.gz & sleep 2; kill -9 $!
bin/mailarkiv import --data-dir .data/arc --source MailArchiva .data/three.tar.gz; echo "exit $?"
bin/mailarkiv import --data-dir .data/arc --source MailArchiva .data/three.tar.gz; echo "exit $?"
```

Expected: the second run's imported and duplicates add up to 10,000, with exit 0. The third reports `Imported: 0` and `Duplicates: 10000`. `.data/arc/tmp/` may hold a file the kill left; restart the server, and it is gone.

## 7. Names that could change the terminal

```bash
mkdir -p .data/hostile && cd .data/hostile
: > $'\e[31mred.eml'
: > $'\u202Etxt.eml'
: > 'back\slash.eml'
tar --sort=name -czf ../hostile.tar.gz .
cd - > /dev/null
bin/mailarkiv import --data-dir .data/arc --source MailArchiva .data/hostile.tar.gz; echo "exit $?"
```

Expected: no colour change, no reversed text, and exit 3. The rejected entries print in this order:

```text
  ./\u001B[31mred.eml: empty
  ./back\\slash.eml: empty
  ./\u202Etxt.eml: empty
```

Run it again piped through `cat -v`. The output shows no `^[` and no `M-`, so it holds no escape or non-ASCII bytes.

## 8. Refusals

```bash
sudo bin/mailarkiv import --data-dir .data/arc --source MailArchiva .data/export.tar.gz; echo "exit $?"
bin/mailarkiv import --data-dir .data/missing --source MailArchiva .data/export.tar.gz; echo "exit $?"
bin/mailarkiv import --data-dir .data/arc --source ' ' .data/export.tar.gz; echo "exit $?"
gzip -c "$(find .data/src -name '*.eml' | head -1)" > .data/one.eml.gz
bin/mailarkiv import --data-dir .data/arc --source MailArchiva .data/one.eml.gz; echo "exit $?"
bin/mailarkiv import --data-dir .data/arc .data/export.tar.gz; echo "exit $?"
```

Expected, in order:

- `Run this as the user that owns the data directory.`, exit 1.
- `That data directory holds no archive.`, exit 1, and `.data/missing` isn't created.
- `Source labels must have 1 to 100 characters and no control characters.`, exit 1.
- `That file isn't a tar, tar.gz, or ZIP file.`, exit 1.
- The usage text, exit 2.

## 9. 30,444 entries

Write 30,444 messages of about 20 KB each and import them into a new archive. Generating the files takes several minutes.

```bash
make_big() { # 20 KB of text per message
  mkdir -p .data/big-src
  pad=$(head -c 15000 /dev/urandom | base64 -w 76)
  for i in $(seq 1 30444); do
    printf 'From: s%s@example.test\r\nSubject: Sizing %s\r\n\r\n%s\r\n%s\r\n' "$i" "$i" "$i" "$pad" > .data/big-src/new
    h=$(sha256sum < .data/big-src/new | cut -c1-64)
    mkdir -p ".data/big-src/${h:0:2}/${h:2:2}"
    mv .data/big-src/new ".data/big-src/${h:0:2}/${h:2:2}/$h.eml"
  done
}
make_big
(cd .data/big-src && tar -czf ../big.tar.gz *)
mkdir -p -m 700 .data/big
bin/mailarkiv account create --data-dir .data/big admin@example.test
time bin/mailarkiv import --data-dir .data/big --source MailArchiva .data/big.tar.gz
```

Expected: `Checking the archive file…`, then a progress line every 10 seconds, then `Imported: 30444` and exit 0. Record the host, the archive file's size, the elapsed time, and entries per second in [research.md](research.md#commits-per-entry). To time it beside a running server, repeat with a new `.data/big` while `serve` runs on it.

## 10. The migration at 1,000,000 history entries

Build a catalog at the version before this feature, with the sizing tool from commit `a0c1f01`, then open it with the new build. Seeding runs every message through capture and can take hours.

```bash
git worktree add .data/before a0c1f01
(cd .data/before && go run ./internal/sizing/cmd/sizing seed --data-dir "$PWD/../mig" --messages 1000000)
{ printf 'PK\x05\x06'; head -c 18 /dev/zero; } > .data/empty.zip
ls -l .data/mig/catalog.db
time bin/mailarkiv import --data-dir .data/mig --source Timing .data/empty.zip
ls -l .data/mig/catalog.db
git worktree remove .data/before
```

Expected: four zeros and exit 0. Record the time and the catalog's size before and after in [research.md](research.md#rebuilding-source_observation).

## 11. Import a MailArkiv export

Start the server on `.data/arc` again. Select 5 messages in the list, press Export, and save the file. Then:

```bash
bin/mailarkiv import --data-dir .data/arc --source 'MailArkiv export' <saved file>; echo "exit $?"
bin/mailarkiv import --data-dir .data/arc2 --source 'MailArkiv export' <saved file>; echo "exit $?"
```

Expected: the first reports `Duplicates: 5` and `Ignored: 2`, for `SHA256SUMS` and `manifest.json`, and exit 0. The second counts each of the 5 as imported or as a duplicate, by whether `.data/arc2` holds it already, and exits 0. Each message's history gains a `MailArkiv export` entry named `messages/<hash>.eml`. The export's own history isn't carried over.

Export one of them again from `.data/arc`. Its `manifest.json` lists the archive import entries with `"kind": "archive_import"`, `source_label`, `archive_name`, and `entry_path`, matching the history drawer.

## 12. Nothing private in the log

```bash
mkdir -p .data/marker/MARKER-PATH && printf 'Subject: MARKER-BODY\r\n\r\nMARKER-BODY\r\n' > .data/marker/MARKER-PATH/m.eml
(cd .data/marker && tar -czf ../MARKER-ARCHIVE.tar.gz MARKER-PATH)
bin/mailarkiv import --data-dir .data/arc --source MARKER-LABEL .data/MARKER-ARCHIVE.tar.gz 2> .data/import-stderr.log
grep -c MARKER .data/arc.log
grep -c MARKER-BODY .data/import-stderr.log
```

Expected: both counts are 0, and the status screen shows no marker. `TestNoMarkersInLogOrStatus` covers the same with every outcome.

## Clean up

Stop the server, then:

```sh
rm -rf .data/arc .data/arc2 .data/big .data/big-src .data/mig .data/src .data/src3 .data/mixed .data/hostile .data/marker \
  .data/*.tar.gz .data/*.zip .data/one.eml.gz .data/arc.log .data/import-stderr.log
```
