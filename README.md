# MailArkiv

A self-hosted email archive for Linux, designed to help you keep, find, and export email on your own server.

MailArkiv is for individuals, small businesses, and IT teams who want a searchable archive with little infrastructure to maintain.

> **Status:** MailArkiv imports `.eml` files, collects mail from IMAP mailboxes, receives copies from a mail server over SMTP, searches and previews it, exports selected messages, and backs up and restores the archive. Search has been measured at 5,000,000 messages, but IMAP collection has been tested only against Dovecot 2.4.2, SMTP only with Postfix, and journal reports only with synthetic ones, not with real ones from Exchange or Microsoft 365. The operator guide lists [what this version doesn't promise](docs/OPERATIONS.md#what-this-version-doesnt-promise).

To collect from IMAP, start the server with its [password key](docs/OPERATIONS.md#the-key), then choose **Sources → Add a mailbox**. To have a mail server send a copy of every message, follow [Receive mail over SMTP](docs/OPERATIONS.md#receive-mail-over-smtp).

## Start here

- To run MailArkiv, follow the [operator guide](docs/OPERATIONS.md). It covers the container image, the Linux archives, the build from source, accounts, HTTPS, the export file, [backup and restore](docs/OPERATIONS.md#backup-and-restore), the [integrity check](docs/OPERATIONS.md#check-integrity), and what this version doesn't promise.
- To work on it, follow the [development guide](docs/DEVELOPMENT.md). It covers setup, running MailArkiv locally, and a local IMAP source. [AGENTS.md](AGENTS.md) says which checks a change needs.
- Read the [product scope](docs/PRODUCT.md) for user journeys, first-release requirements, and candidates for later releases.
- Read the [architecture principles](docs/ARCHITECTURE.md) for the design, storage model, and reliability rules.
- Read the [architecture decision records](docs/adr/) for adopted dependencies and their versions.

## Deployment

MailArkiv runs as a single application container, `ghcr.io/maltehedderich/mailarkiv`, for Linux on amd64 and arm64. The web interface is built in, the archive lives in a local volume, and it needs no separate database or search server. Releases are named by year and month, such as `2026.12.0`.

Each [release](https://github.com/maltehedderich/mailarkiv/releases) after `2026.12.2` comes with:

- `compose.yaml`, which [runs that release's image](docs/OPERATIONS.md#run-the-container-image).
- A Linux archive for amd64 and one for arm64, with the same two programs as the image and a systemd unit, to [run without containers](docs/OPERATIONS.md#install-a-release-without-containers).
- `mailarkiv.service`, the systemd unit on its own.

You can also [build from source](docs/OPERATIONS.md#build-from-source).

## Scope

MailArkiv stores archive copies alongside your existing mail service. Sending email, spam filtering, and everyday mailbox management remain with your mail server and email client.

The first release does not collect Microsoft 365 mailboxes, restore messages into a mailbox, or give access to anyone other than administrators. These may follow if users need them. Microsoft 365 can still send its journal reports over SMTP, which hasn't been tested yet. Legal holds, guaranteed immutable retention, and regulatory compliance certification are also outside the first release.

## Contributing

Read [how to contribute](CONTRIBUTING.md) before you open a pull request. It covers bug reports, which changes to ask about first, and the terms for contributions.

## License

MailArkiv is licensed under the [Functional Source License 1.1](LICENSE) (FSL-1.1-ALv2). You can use, change, and share it for any purpose except offering it to others in a commercial product or service that competes with MailArkiv. Each version also becomes available under the [Apache License 2.0](https://www.apache.org/licenses/LICENSE-2.0) two years after it's published.

Operators keep mail for years, so MailArkiv shouldn't depend on one maintainer: if it were ever abandoned, anyone could carry it on once those two years pass, hosted or not. The Elastic License we used before never becomes open source.

Releases up to 2026.12.2 stay under the [Elastic License 2.0](https://github.com/maltehedderich/mailarkiv/blob/2026.12.2/LICENSE).
