# System requirements

Check this page before you install MailArkiv. It lists the system, memory, and disk that MailArkiv needs, how large an archive it was tested with, and the browsers it's tested in. The measured search times, rebuild time, and index size help you choose a server.

- Linux on amd64 or arm64.
- Docker with Compose, to run the [container image](container.md), or systemd, to [install a release without containers](linux-service.md#install-a-release-without-containers). To [build from source](build-from-source.md) instead:
  - `git` and [mise](https://mise.jdx.dev). mise installs Go, Rust, bun, and Node for the build.
  - `musl-gcc`, which builds the search program. On Debian or Ubuntu, run `sudo apt-get install musl-tools`.
- A local filesystem for the archive that honors flush requests. See [The data directory](storage.md).
- HTTPS through a reverse proxy, unless people only use MailArkiv on the server itself. See [Set up HTTPS](https.md).
- For up to 5,000,000 messages, 4 cores and 8 GiB of memory. See [Supported size](#supported-size).

## Supported size

MailArkiv supports archives of up to 5,000,000 messages, on a host with 4 cores and 8 GiB of memory. The sizing test on 2026-11-26 ran MailArkiv's own import, processing, indexing, and search on 5,000,000 synthetic messages averaging 7.9 KB, on such a host, with 7.25 GiB of its memory visible to Linux:

| Measure                                      | Result             | Target         |
| -------------------------------------------- | ------------------ | -------------- |
| 95th percentile search, without prefix words | 211 ms             | Under 1 second |
| 95th percentile search, with prefix words    | 461 ms             | Under 1 second |
| Full rebuild                                 | 2 hours 44 minutes | Within 8 hours |
| Peak memory allocated by the search process  | 774 MiB            | Under 1 GiB    |
| Index size                                   | 2.43 GiB           |                |
| Processing and first index build             | 5 hours 59 minutes |                |

Every target held, so 5,000,000 is the supported size. The slowest single search was a 2-character prefix, which matches nearly every message: its 95th percentile was 2.1 seconds. [The sizing results](../research/search-sizing/README.md) have the method and every number.

## Browsers

MailArkiv is tested in Chromium, which Chrome and Edge are built on. The [preview](messages.md) relies on two web standards that the browser enforces, the iframe `sandbox` attribute and the Content Security Policy.

Safari may refuse the session cookie over plain HTTP on `localhost`. If signing in there brings you back to the sign-in page, use HTTPS or another browser.
