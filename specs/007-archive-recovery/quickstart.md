# Quickstart Validation Guide: Know the Archive Can Be Recovered

**Feature**: [spec.md](spec.md) | **Plan**: [plan.md](plan.md)

This guide lists runnable validation scenarios that verify all five user stories end-to-end against [data-model.md](data-model.md) and [contracts/](contracts/).

---

## Prerequisites

- Repo dependencies installed: `mise run setup`
- Browser tests ready (for E2E): `mise run e2e:setup`
- Built binaries: `mise run build` (produces `bin/mailarkiv` and `bin/mailarkiv-search`)
- Linux-only validations (strace syscall order, systemd restart, 5M-message sizing) run on Linux; Docker validations require Docker with Compose v2.

---

## Scenario 1 — Live Backup, Restore, and Automatic Index Rebuild (US1, SC-001, SC-002)

1. Start a test archive in a scratch directory `/tmp/ma-orig` with a key file `/tmp/ma.key`, create an admin account, and ingest messages via browser import, `mailarkiv import`, and IMAP collection (including identical bytes from two sources).
2. While the server stays running and collecting:
   - File backup:
     ```sh
     bin/mailarkiv backup --data-dir /tmp/ma-orig --output /tmp/ma-backup.tar
     ```
     **Expect**: exit `0`, file mode `0600`, stdout lists `Messages in catalog`, `Originals backed up`, `Bytes written`, `Time taken`. `tar -tf /tmp/ma-backup.tar` shows `backup-header.json` first, `blobs/...`, `catalog.db`, and `backup-complete.json` last, with no `index/` entries.
   - Streaming backup through compression:
     ```sh
     bin/mailarkiv backup --data-dir /tmp/ma-orig --stdout | gzip > /tmp/ma-backup.tar.gz
     ```
     **Expect**: exit `0`, progress and final report on stderr only, stdout contains pure tar bytes.
3. Capture an additional message after the backup finishes.
4. Restore each backup into a fresh empty directory:
   ```sh
   bin/mailarkiv restore --data-dir /tmp/ma-restored-1 --input /tmp/ma-backup.tar
   gzip -dc /tmp/ma-backup.tar.gz | bin/mailarkiv restore --data-dir /tmp/ma-restored-2 --stdin
   ```
   **Expect**: exit `0`, directories mode `0700`, no `.restore-in-progress` file left behind, no `index/` directory.
5. Start `bin/mailarkiv serve --data-dir /tmp/ma-restored-1 --listen 127.0.0.1:8091` (without `--key-file`, as in a production-host restore drill):
   - **Expect**: automatic first search index build runs cleanly with no `Needs rebuild` mark and no rebuild failure.
   - Sign in with the backup-time password (old sessions do not work).
   - Verify every message from backup time has the same ID, identical downloaded bytes, identical history, and is found by search; verify the post-backup message is absent and **Check integrity** reports 0 findings.
   - Run **Rebuild index** and confirm it completes cleanly.
6. Verify refusal & interruption safety (see [contracts/cli.md](contracts/cli.md)):
   - Truncate `/tmp/ma-backup.tar` or flip a byte in an original or `catalog.db` → `mailarkiv restore` exits `1` and leaves `.restore-in-progress` in the target directory.
   - Attempting `serve`, `account`, `import`, or `backup` on that directory fails with exit `1` without creating `catalog.db`.

---

## Scenario 2 — Integrity Check, Damage Detection & Unified Clearing (US2, US3, SC-003, SC-004)

1. In a test archive:
   - Flip one byte in one original under `blobs/`.
   - Delete another original under `blobs/`.
   - Place an unreferenced 64-hex regular file at a valid `blobs/ab/cd/<hash>` path.
   - Separately, in a copy, corrupt bytes in `catalog.db`.
2. Open `/status`:
   - **Expect**: Opens with **Archive** counts (`Captured`, `Indexed`, `Couldn't be read`), without repeating `Couldn't be read` under **Processing**.
   - **Expect**: **Integrity** shows not run since start with **Check integrity** button.
   - While search is `Unavailable` or `Needs rebuild`, confirm **Indexed** shows `Unknown`.
3. Press **Check integrity**:
   - **Expect**: Live progress updates automatically without moving keyboard focus; pressing **Check integrity** from a second tab does not start a second check.
   - **Expect**: Problems lists **Missing original**, **Damaged original**, **Unreferenced original**, and (on the damaged-catalog copy) **Catalog damaged**, each counted once with its unified next step from [contracts/http-api.md](contracts/http-api.md).
4. Click the **Missing original** message link (`/?open=<id>`):
   - **Expect**: Message sheet opens with **Delete** and **History** available, and the problem count does not increase.
   - Click **Delete** → finding and any runtime missing-original failure disappear immediately; badge drops accordingly; re-running **Check integrity** reports none.
5. Re-import the matching `.eml` for the **Damaged original** (or extract it from a backup with `tar -xf backup.tar blobs/<ab>/<cd>/<hash>`):
   - **Expect**: Finding clears immediately.
6. Run **Check integrity** on a healthy archive while imports and deletions run concurrently → **Expect** 0 findings.
7. Verify keyboard-only operation and zero horizontal scroll at 360 px viewport width, including a compact `999+` nav badge when problem count exceeds 999.

---

## Scenario 3 — Crash Recovery Under Systemd & Compose (US4, SC-005)

- **Compose**:
  1. Start MailArkiv with `deploy/compose.yaml` and a configured test IMAP source.
  2. Kill the container's server process from the host: `sudo kill -9 $(docker inspect -f '{{.State.Pid}}' <container>)`. Don't use `docker kill`: Docker counts it as an operator's stop and doesn't restart the container.
  3. Deliver a new message to the IMAP mailbox.
  4. **Expect**: Container restarts automatically and answers HTTP within 30 seconds; new message is archived within 6 minutes.
  5. Run `docker compose -f deploy/compose.yaml stop` → **Expect** container stays stopped.
- **Systemd** (Linux host):
  1. Install `deploy/mailarkiv.service` with `mailarkiv` user, `/var/lib/mailarkiv`, and `/etc/mailarkiv/mailarkiv.key`; start via `systemctl start mailarkiv`.
  2. Kill the process with `sudo kill -9 $(systemctl show -p MainPID --value mailarkiv)`.
  3. **Expect**: systemd restarts it within 30 seconds and IMAP collection resumes within 6 minutes.
  4. Run `sudo systemctl stop mailarkiv` → **Expect** it stays stopped.
- **Read-only container backup**:
  - Run `mise run image:build && mise run image:test` — smoke test runs `mailarkiv backup --data-dir /data --stdout` inside the hardened `--read-only` container and verifies restore via `--stdin`.

---

## Scenario 4 — Release Linux Archives & Tagged Compose (US5)

1. From a GitHub Release (or local packaging verification), unpack `mailarkiv-<VERSION>-linux-<arch>.tar.gz`.
2. **Expect**: Contains `mailarkiv`, `mailarkiv-search` (matching the container image's exact tested binaries), and `mailarkiv.service`.
3. Install to `/usr/local/bin/`, start via systemd, confirm `listening` log reports `<VERSION>` and search is `Available`.
4. Confirm release `compose.yaml` names `ghcr.io/maltehedderich/mailarkiv:<VERSION>` (not `:latest`).

---

## Scenario 5 — Automated Checks & 5,000,000-Message Sizing (SC-006, SC-007)

- **Required CI checks**:
  ```sh
  mise run lint
  mise run typecheck
  mise run search:test
  mise run server:test
  mise run frontend:test
  mise run test:e2e
  mise run audit
  ```
- **Container check** (Docker):
  ```sh
  mise run image:build
  mise run image:test
  ```
- **Sizing check** (manual, on 4-core / 8 GiB Linux sizing host with seeded `.data/sizing`):
  ```sh
  mise run sizing:recovery
  ```
  **Expect**: Integrity check, backup, and restore each finish within 4 hours on 5,000,000 messages and append results to `docs/research/search-sizing/README.md`.
- **Docs review (SC-007)**: Verify `docs/OPERATIONS.md`, `docs/ARCHITECTURE.md`, `docs/adr/0018-backup-archive-format.md`, and `README.md` cover FR-025/FR-026/FR-027 with no broken local links and no outdated statements claiming backup or integrity verification is missing or checks search-index checksums.
