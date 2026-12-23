# MailArkiv

A self-hosted email archive for Linux, designed to help you keep, find, and export email on your own server.

MailArkiv is for individuals, small businesses, and IT teams who want a searchable archive with little infrastructure to maintain.

> **Status:** MailArkiv signs in local administrators, imports `.eml` files in the browser or a tar, tar.gz, or ZIP archive of them on the server, collects mail from IMAP mailboxes, lists messages by sender, subject, and date, searches them by words, sender, recipient, subject, attachment name, and date, reads each one in a preview that runs no script and loads nothing from the internet unless you ask for its images, saves attachments, downloads exact originals, exports up to 10,000 selected messages as one ZIP file with `SHA256SUMS` and a manifest, permanently deletes individual messages, and retries or deletes selected messages on Processing problems. A journal report from Exchange Server, Exchange Online, or AWS WorkMail shows as the message inside it, with its envelope recipients, Bcc included, when you import it or collect it from a mailbox you marked for journal reports. `mailarkiv backup` writes the whole archive to one tar file while the server runs, and `mailarkiv restore` checks such a file and unpacks it into a new data directory. **Check integrity** on the status screen reads every stored original and lists the missing and damaged ones. Search has been measured at 5,000,000 messages. IMAP collection has been tested against Dovecot 2.4.2, not against hosted providers, and journal reports with synthetic ones, not with real ones from Exchange. Releases ship as a [container image](docs/OPERATIONS.md#run-the-container-image) and as [Linux archives](docs/OPERATIONS.md#install-a-release-without-containers), and you can also build from source.

To collect from IMAP, start the server with its [password key](docs/OPERATIONS.md#the-key), then choose **Sources → Add a source**.

## Start here

- To run MailArkiv, follow the [operator guide](docs/OPERATIONS.md). It covers the container image, the Linux archives, the build from source, accounts, HTTPS, the export file, [backup and restore](docs/OPERATIONS.md#backup-and-restore), the [integrity check](docs/OPERATIONS.md#check-integrity), and what this version doesn't promise.
- To work on it, install [mise](https://mise.jdx.dev), and on Linux `musl-tools`, `unzip`, `libarchive-tools`, and `strace`, then run `mise trust`, `mise install`, `mise run setup`, `mise run e2e:setup`, `mise run hooks:setup`, and `mise run check`. [AGENTS.md](AGENTS.md) lists every check.
- Read the [product scope](docs/PRODUCT.md) for user journeys, first-release requirements, and candidates for later releases.
- Read the [architecture principles](docs/ARCHITECTURE.md) for the design, storage model, and reliability rules.
- Read the [architecture decision records](docs/adr/) for adopted dependencies and their versions.

## Local development

Run `mise run dev:account admin@example.test` once to create a local account, then
`mise run dev` and open `http://localhost:5173`.

For a local IMAP source with Dovecot 2.4.2, follow the
[local development guide](docs/DEVELOPMENT.md#local-imap-source-dovecot). When
`.data/ca.pem` exists, `mise run dev` uses it to verify the mailbox server's
certificate unless `SSL_CERT_FILE` is already set. Restart `mise run dev` after
creating or replacing `.data/ca.pem`.

## Planned features

This feature remains for the first release:

- Receive archive copies from a mail server through SMTP journaling.

## Deployment

MailArkiv runs as a single application container, `ghcr.io/maltehedderich/mailarkiv`, for Linux on amd64 and arm64. The web interface is built in, the archive lives in a local volume, and it needs no separate database or search server. Releases are named by year and month, such as `2026.12.0`.

Each [release](https://github.com/maltehedderich/mailarkiv/releases) after `2026.12.2` comes with:

- `compose.yaml`, which [runs that release's image](docs/OPERATIONS.md#run-the-container-image).
- A Linux archive for amd64 and one for arm64, with the same two programs as the image and a systemd unit, to [run without containers](docs/OPERATIONS.md#install-a-release-without-containers).
- `mailarkiv.service`, the systemd unit on its own.

You can also [build from source](docs/OPERATIONS.md#build-from-source).

## Scope

MailArkiv stores archive copies alongside your existing mail service. Sending email, spam filtering, and everyday mailbox management remain with your mail server and email client.

The first release does not collect Microsoft 365 mailboxes, restore messages into a mailbox, or give access to anyone other than administrators. These may follow if users need them. Microsoft 365 can still send its journal reports through SMTP journaling. Legal holds, guaranteed immutable retention, and regulatory compliance certification are also outside the first release.

## Contributing

Before proposing or implementing changes, read the [engineering constitution](.specify/memory/constitution.md) and [repository guidelines](AGENTS.md). The constitution is the project's authoritative engineering policy.

Keep changes focused on the [product scope](docs/PRODUCT.md). For documentation changes, check local links and confirm that requirements and expected behavior agree across the affected documents. Use synthetic email examples; keep credentials and personal data out of the repository.

## License

MailArkiv is licensed under the [Functional Source License 1.1](LICENSE) (FSL-1.1-ALv2). You can use, change, and share it for any purpose except offering it to others in a commercial product or service that competes with MailArkiv. Each version also becomes available under the [Apache License 2.0](https://www.apache.org/licenses/LICENSE-2.0) two years after it's published.

Operators keep mail for years, so MailArkiv shouldn't depend on one maintainer: if it were ever abandoned, anyone could carry it on once those two years pass, hosted or not. The Elastic License we used before never becomes open source.

Releases up to 2026.12.2 stay under the [Elastic License 2.0](https://github.com/maltehedderich/mailarkiv/blob/2026.12.2/LICENSE).
