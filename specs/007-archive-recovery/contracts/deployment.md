# Contract: Deployment Units & Release Artifacts

**Feature**: [spec.md](../spec.md)

---

## 1. Repository Files

| Path | Purpose |
| --- | --- |
| `deploy/mailarkiv.service` | Shipped systemd service unit for Linux host installations. |
| `deploy/compose.yaml` | Shipped Docker Compose file (repo copy targets `:latest`; release copy pins `:<VERSION>`). |

---

## 2. `deploy/mailarkiv.service` Contract (FR-022)

Must satisfy every rule below:
- Runs as `User=mailarkiv`, `Group=mailarkiv`.
- `ExecStart=/usr/local/bin/mailarkiv serve --data-dir /var/lib/mailarkiv --key-file /etc/mailarkiv/mailarkiv.key` (matches `docs/OPERATIONS.md`).
- `Restart=always`, `RestartSec=5s`, `TimeoutStopSec=15s` — restarts automatically after any exit (including `SIGKILL`, crash, or exit `0`), stays stopped after `systemctl stop`.
- Filesystem & privilege hardening:
  - `ProtectSystem=strict`
  - `ProtectHome=true`
  - `ReadWritePaths=/var/lib/mailarkiv`
  - `PrivateTmp=true` (private `/tmp` and `/var/tmp` for SQLite temporary space)
  - `NoNewPrivileges=true`
- `After=network-online.target`, `Wants=network-online.target`, `WantedBy=multi-user.target`.

---

## 3. `deploy/compose.yaml` Contract (FR-023)

Must preserve all container hardening from `docs/OPERATIONS.md` and restart after any exit except `docker compose stop`:
- Image: `ghcr.io/maltehedderich/mailarkiv:latest` in repository; rewritten to `ghcr.io/maltehedderich/mailarkiv:<VERSION>` in each GitHub Release's attached `compose.yaml`.
- `ports: ["127.0.0.1:8080:8080"]`
- `volumes: ["mailarkiv-data:/data"]` (`mailarkiv-data` declared `external: true`)
- `secrets: ["mailarkiv_key"]` backed by `/etc/mailarkiv/mailarkiv.key`, `environment: { MAILARKIV_KEY_FILE: /run/secrets/mailarkiv_key }`
- `read_only: true`, `cap_drop: [ALL]`, `security_opt: ["no-new-privileges:true"]`
- `restart: unless-stopped`

---

## 4. GitHub Release Assets Contract (FR-024)

Each GitHub Release (`YYYY.M.N`, created by `.github/workflows/release.yml` only after `image:test` passes on both `amd64` and `arm64`) attaches four assets:

| Asset Filename | Contents & Source |
| --- | --- |
| `mailarkiv-<VERSION>-linux-amd64.tar.gz` | Root directory `mailarkiv-<VERSION>-linux-amd64/` containing `mailarkiv` (`0755`), `mailarkiv-search` (`0755`) extracted from the exact tested `linux/amd64` container image digest, and `mailarkiv.service` (`0644`). |
| `mailarkiv-<VERSION>-linux-arm64.tar.gz` | Root directory `mailarkiv-<VERSION>-linux-arm64/` containing `mailarkiv` (`0755`), `mailarkiv-search` (`0755`) extracted from the exact tested `linux/arm64` container image digest, and `mailarkiv.service` (`0644`). |
| `mailarkiv.service` | Identical to `deploy/mailarkiv.service`. |
| `compose.yaml` | Generated from `deploy/compose.yaml` with `image: ghcr.io/maltehedderich/mailarkiv:<VERSION>` pinned. |
