# What you need

Check this page before you install MailArkiv. It lists the system, memory, and disk that MailArkiv needs, and the browsers it's tested in.

- Linux on amd64 or arm64.
- Docker with Compose, to run the [container image](container.md), or systemd, to [install a release without containers](linux-service.md#install-a-release-without-containers). To [build from source](build-from-source.md) instead:
  - `git` and [mise](https://mise.jdx.dev). mise installs Go, Rust, bun, and Node for the build.
  - `musl-gcc`, which builds the search program. On Debian or Ubuntu, run `sudo apt-get install musl-tools`.
- A local filesystem for the archive that honors flush requests. See [Storage](storage.md).
- HTTPS through a reverse proxy, unless people only use MailArkiv on the server itself. See [HTTPS and the reverse proxy](https.md).
- For up to 5,000,000 messages, 4 cores and 8 GiB of memory. See [Supported size](supported-size.md).

## Browsers

MailArkiv is tested in Chromium, which Chrome and Edge are built on. The [preview](messages.md) relies on two web standards that the browser enforces, the iframe `sandbox` attribute and the Content Security Policy.

Safari may refuse the session cookie over plain HTTP on `localhost`. If signing in there brings you back to the sign-in page, use HTTPS or another browser.
