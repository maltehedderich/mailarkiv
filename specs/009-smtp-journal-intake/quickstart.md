# Quickstart: check SMTP intake end to end

Use this after the build to see each story work. Replies and fields are in [contracts/smtp.md](contracts/smtp.md) and [contracts/http-api.md](contracts/http-api.md).

## Automated checks

| Command | What it proves here |
| ------- | ------------------- |
| `mise run lint`, `mise run typecheck` | Static checks, including module rules in `archtest` through `server:test` |
| `mise run server:test` | Protocol, storing, trust, limits, crash matrix, full disk, quiet sources, API, and the fuzz test of the `DATA` reader |
| `mise run frontend:test` | API parsing and words |
| `mise run test:e2e` | Add a source, deliver to it, and see the message, its history, and Status |
| `mise run image:build`, `mise run image:test` | The image still starts and stops. Needs Docker |
| `mise run postfix:test` | A real Postfix delivers to the image, keeps 200 messages during an outage, and delivers them afterwards. Needs Docker |

On macOS, the tests in `_linux_test.go` files don't run. Report them as not run until CI passes.

## By hand

Start a server with intake on:

```sh
mise run build
mkdir -p .data
bin/mailarkiv account create --data-dir .data/smtp admin@example.test
bin/mailarkiv serve --data-dir .data/smtp --smtp-listen 127.0.0.1:2525
```

**Expected:** a log line `smtp listening` with `"certificate":"temporary"`.

### Story 1: archive copies

1. On Sources, add a mail server with the network `127.0.0.1`. Its page shows an address and says that nothing has been delivered yet.
2. Deliver a message. Replace `ADDRESS` with the address:

   ```sh
   printf 'From: anna@example.test\r\nTo: ben@example.test\r\nSubject: Hello\r\n\r\nHi\r\n' > .data/hello.eml
   curl --ssl-reqd --insecure --url smtp://127.0.0.1:2525 \
     --mail-from anna@example.test --mail-rcpt ADDRESS@archive.example.test --upload-file .data/hello.eml
   ```

3. **Expected:** `Hello` is in the list. Its history names the source and `anna@example.test`. The download has the same SHA-256 hash as `.data/hello.eml`.
4. Deliver it again. **Expected:** still one entry, and a newer last delivery time.
5. Add a second source marked as sending journal reports, and deliver `internal/mailparse/testdata/journal/exchange.eml` to it. **Expected:** the list shows the message inside the report.
6. Restart without `--smtp-listen`. **Expected:** Sources says that SMTP intake is off and how to turn it on, and lists both sources. Port 2525 is closed.

### Story 2: keep others out

| Try | Expected |
| --- | -------- |
| Deliver to a made-up address | `451`, nothing stored, `unknown_address` on Status |
| Deliver without `--ssl-reqd` | `451`, nothing stored, `no_encryption` on Status |
| Deliver without `--insecure` | curl rejects the temporary certificate, nothing stored, `tls_failed` on Status |
| Deliver `exchange.eml` to the unmarked source of a new archive | It shows as received, with the message as an attachment |
| Replace the address and deliver to the old one | `451`. The new one works |
| Change the network of every source to `192.0.2.1` and deliver | `421`, and Status shows a connection turned away from `127.0.0.1` |

### Story 3: lose nothing

The crash matrix and the full disk run in `mise run server:test`. On a Linux host with the shipped unit, and again with the shipped Compose file, each set up from the guide:

1. Kill the server process with `kill -9`, by its process ID on the host. `docker kill` counts as a stop, so it doesn't test this.
2. **Expected:** deliveries work again within 1 minute, on an archive of 1,000 messages.

### Story 4: notice silence

The 24 hours run on a test clock in `mise run server:test`. By hand, check that Status lists the refusals from story 2 with a count, a time, and a next step.

### Story 5: Microsoft 365

Needs a real tenant, a public port 25, and a DNS record. Follow the guide's draft and record what FR-027 lists, without personal data. Until this has passed, the guide doesn't call it supported.

## Success criteria

| Criterion | Where it's checked |
| --------- | ------------------ |
| SC-001 | By hand once, with the guide and a Postfix server |
| SC-002, SC-003 | Crash matrix and full disk in `server:test` |
| SC-004, SC-009 | `server:test` |
| SC-005 | `server:test`, comparing a delivery with an import of the same file |
| SC-006 | By hand on Linux, as in story 3 |
| SC-007 | `server:test`, on a test clock and with a catalog opened again |
| SC-008 | `mise run postfix:test 5000`, once before the merge |
