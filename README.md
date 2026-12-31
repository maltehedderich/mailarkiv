# MailArkiv

A self-hosted email archive for Linux, designed to help you keep, find, and export email on your own server.

MailArkiv is for individuals, small businesses, and IT teams who want a searchable archive with little infrastructure to maintain.

> **Status:** MailArkiv imports `.eml` files, collects mail from IMAP mailboxes, receives copies from a mail server over SMTP, searches and previews it, exports selected messages, and backs up and restores the archive. It is tested with Dovecot 2.4.2 and mailbox.org for IMAP, Postfix 3.8 and Exchange Online for SMTP, Chromium, and an archive of 5,000,000 messages for search.

To collect from a mailbox, follow [Collect mail over IMAP](docs/operator/imap.md), or for Google [Collect Gmail and Google Workspace mailboxes](docs/operator/google-mailboxes.md). To have a mail server send a copy of every message, follow [Receive mail over SMTP](docs/operator/smtp.md).

## Start here

- To run MailArkiv, read the [documentation](https://docs.mailarkiv.com), which describes the latest release. The same pages are in [`docs/operator/`](docs/operator/index.md), and each release's tag has the ones for its version. They cover the container image, the Linux archives, the build from source, accounts, HTTPS, the export file, [backup](docs/operator/backup.md) and [restore](docs/operator/restore.md), the [integrity check](docs/operator/integrity.md), and [what MailArkiv doesn't protect](docs/operator/security.md).
- To try MailArkiv, follow the [Quick start](docs/operator/quick-start.md).
- To work on it, follow the [development guide](docs/DEVELOPMENT.md). It covers setup, running MailArkiv locally, and a local IMAP source. [AGENTS.md](AGENTS.md) says which checks a change needs.
- Read the [product scope](docs/PRODUCT.md) for user journeys, first-release requirements, and candidates for later releases.
- Read the [architecture principles](docs/ARCHITECTURE.md) for the design, storage model, and reliability rules.
- Read the [architecture decision records](docs/adr/) for adopted dependencies and their versions.

## Deployment

MailArkiv runs as a single application container, `ghcr.io/maltehedderich/mailarkiv`, for Linux on amd64 and arm64. The web interface is built in, the archive lives in a local volume, and it needs no separate database or search server. Releases are named by year and month, such as `2026.12.9`.

Each [release](https://github.com/maltehedderich/mailarkiv/releases) comes with:

- `compose.yaml`, which [runs that release's image](docs/operator/container.md).
- A Linux archive for amd64 and one for arm64, with the same two programs as the image, a systemd unit, and the license texts, to [run without containers](docs/operator/linux-service.md#install-a-release-without-containers).
- `mailarkiv.service`, the systemd unit on its own.

You can also [build from source](docs/operator/build-from-source.md).

## Scope

MailArkiv stores archive copies alongside your existing mail service. Sending email, spam filtering, and everyday mailbox management remain with your mail server and email client.

The first release does not collect Microsoft 365 mailboxes, restore messages into a mailbox, or give access to anyone other than administrators. These may follow if users need them. Mail from Microsoft 365 can be archived from its [journal reports](docs/operator/journal-reports.md) instead. Legal holds, guaranteed immutable retention, and regulatory compliance certification are also outside the first release.

## Questions and bugs

- Ask a question in [Q&A](https://github.com/maltehedderich/mailarkiv/discussions/categories/q-a) on GitHub.
- Report a bug in an [issue](https://github.com/maltehedderich/mailarkiv/issues). Read [what to include, and what to leave out](CONTRIBUTING.md#report-a-bug-or-ask-a-question) first.

## Contributing

Read [how to contribute](CONTRIBUTING.md) before you open a pull request. It covers bug reports, which changes to ask about first, and the terms for contributions.

## License

MailArkiv is licensed under the [Functional Source License 1.1](LICENSE) (FSL-1.1-ALv2). You can use, change, and share it for any purpose except offering it to others in a commercial product or service that competes with MailArkiv. Each version also becomes available under the [Apache License 2.0](https://www.apache.org/licenses/LICENSE-2.0) two years after it's published.

Operators keep mail for years, so MailArkiv shouldn't depend on one maintainer: if it were ever abandoned, anyone could carry it on once those two years pass, hosted or not.

The software built into MailArkiv keeps its own licenses. Each release includes their texts, [in the Linux archives](docs/operator/linux-service.md#install-a-release-without-containers) and in the container image.
