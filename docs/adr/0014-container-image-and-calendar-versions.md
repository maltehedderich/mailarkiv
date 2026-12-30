# ADR 0014: Release a container image with calendar versions

**Status:** Adopted, 2026-12-11 (amended 2026-12-13, 2026-12-19, 2026-12-22, 2026-12-27, 2026-12-30)

## Context

MailArkiv had no release packages. Operators built it from source with mise, and the README and the product scope planned "a single application container". A release needs a version that an operator can read in the log and in an export's manifest. Until now the manifest's `mailarkiv_version` came from Go's build information alone. An image build has no `.git`, so it would have reported `(devel)`.

## Decision

**Versions** are `YYYY.M.N`, such as `2026.12.0`, `2026.12.1`, then `2027.1.0`. N counts the month's releases from 0. MailArkiv makes no compatibility promise that semantic versions could express: the catalog updates itself and refuses an older binary, and the export format has its own `format_version`. A date tells an operator how old their version is. Tags have no leading `v`, so Go's version stamping ignores them.

**The version is set at link time.** `mise run server:build` sets it with `-ldflags -X` from `MAILARKIV_VERSION`. Without `MAILARKIV_VERSION`, the binary reports the version Go recorded, else `(devel)`. The manifest and the `listening` log line both report it. A wrong `-X` path fails silently, so `mise run image:test` checks the logged version.

**The image** comes from `Dockerfile` at the repository root, with `Dockerfile.dockerignore` as an allowlist:

- The build stages start from digest-pinned `ubuntu:24.04` (matching CI's runners) and digest-pinned `ghcr.io/jdx/mise`, and run `mise install` and the existing `search:build` and `server:build` tasks. `mise.lock` stays the one place that pins Go, Rust, bun, and Node, instead of one official image per language with its own version. `MISE_AUTO_INSTALL=false` keeps the lint and audit tools out.
- The search program builds in its own stage, so only a change under `mailarkiv-search/` repeats its LTO build.
- The final stage is `gcr.io/distroless/static-debian13:nonroot`, pinned by digest. Both binaries are static, so it needs only the CA certificates for IMAP over TLS, which it has. It has no shell and runs as uid 65532.
- `/data` is created owned by 65532 with mode 0700, so a new named volume starts out that way. The IMAP password key is mounted read-only as a secret file (referenced via `MAILARKIV_KEY_FILE` or `--key-file`) instead of stored in a second named volume. `CMD` runs `serve --data-dir /data --listen :8080`, because `serve`'s default address, `127.0.0.1`, can't be reached through a published port.
- There is no `HEALTHCHECK`: the image has no curl and the server has no health command.

**Each platform builds on its own runner**, `ubuntu-24.04` for amd64 and `ubuntu-24.04-arm` for arm64, as [ADR 0010](0010-platforms.md) requires.

**Pull requests** build and test the image in the `image` job of `check.yml` with `docker/setup-buildx-action` and `docker/build-push-action`, which can `load` the image into the runner's Docker for `mise run image:test`. The `check` job requires it.

**Releases** run `.github/workflows/release.yml` by hand on `main`, in this order:

1. `version` works out the next version from the git tags.
2. `build` calls Docker's reusable workflow `docker/github-builder` `build.yml`, which builds each platform on its own runner in an isolated BuildKit, pushes the image to `ghcr.io/maltehedderich/mailarkiv` under its version only, and signs SLSA provenance and an SBOM.
3. `test` pulls the pushed image by digest and runs `mise run image:test` on each platform. It then copies both programs out of that image, starts them without a container to check the version and search, and packs them with `deploy/mailarkiv.service` and the image's two license files into `mailarkiv-<version>-linux-<arch>.tar.gz`.
4. `publish` writes a `compose.yaml` that names the release's image instead of `latest`, and stops if `deploy/compose.yaml` no longer has the line it replaces. It moves `latest` to the tested digest with `docker buildx imagetools create`, then `gh release create` makes the git tag on the built commit and the GitHub Release with both archives, the unit, and `compose.yaml`.
5. `docs` calls `docs.yml`, which publishes the documentation site with the new version. If it fails, the release stands.

**The Linux archives** hold the programs from the tested image, so an install without containers runs the same files. Both are static and need nothing else on the host.

**License texts:** a release contains about 150 components from others, and most of their licenses ask that the text comes along with the compiled program. `mise run licenses` writes them all to one file, `THIRD-PARTY-LICENSES`. The image has it beside `LICENSE` in `/usr/share/doc/mailarkiv/`, and the Linux archives have both. The file isn't committed, because each dependency update would make it stale. `internal/licenses`, a Go program without dependencies, collects the texts:

- **Go:** the license, notice, and author files of every module that `go list -deps` finds for Linux, and Go's own.
- **Web interface:** the report that Vite's `build.license` writes. It leaves out the Lucide icons and Vite's own helper code, so the program adds those two.
- **Search program:** the same files of every crate that `cargo metadata` lists as a normal dependency, Rust's notices for its standard library, and musl's. Eight Tantivy crates are published without a license file and get the one from `tantivy`, which comes from the same repository. `htmlescape` has no file and no copyright notice anywhere, so it gets the text of the Apache License, one of the three it offers.

The program stops when a component has no text, or a license that `internal/licenses/approve.go` doesn't list. Go modules don't state their license, so it recognizes them by the wording of their `LICENSE` file. The texts for Lucide and musl are copies in `internal/licenses/texts/`, because no package we download has them.

The base image keeps the `copyright` files of its Debian packages in `/usr/share/doc/` and the licenses they refer to in `/usr/share/common-licenses/`.

A concurrency group keeps two runs from picking the same version. If `test` fails, the version tag exists in GHCR, but there is no git tag, no release, and `latest` doesn't move. A rerun works out the same version and overwrites that tag.

**The registry** is GHCR, pushed with the workflow's `GITHUB_TOKEN`, so the image needs no secret to manage. The `docs` job has one, a Cloudflare token ([ADR 0023](0023-docs-site.md)).

**New dependencies,** all from Docker and pinned: the actions `docker/setup-buildx-action@v4`, `docker/build-push-action@v7`, and `docker/login-action@v4`, the reusable workflow `docker/github-builder@v1`, and the base image `gcr.io/distroless/static-debian13:nonroot`. The archives pass from `test` to `publish` through GitHub's `actions/upload-artifact@v7` and `actions/download-artifact@v8`. Dependabot updates the `FROM` base images (`ubuntu:24.04` and distroless) and the GitHub Actions ([ADR 0016](0016-dependency-updates-with-dependabot.md)); the `mise` image enters through `COPY --from=` and stays manual.

We rejected:

- **QEMU or cross-compiling** for arm64: ADR 0010 builds each architecture on its own machine, and GitHub has arm64 runners.
- **Alpine:** it brings a shell and a package manager the server doesn't use. **scratch:** it lacks CA certificates and a non-root user, which the image would then have to copy in.
- **Releasing on every push to `main`:** a release should be a decision. The button on `main` keeps it one click.
- **github-builder alone:** it can't load an image into the runner's Docker, which the smoke test on pull requests needs. Both paths build the same `Dockerfile`.
- **Semantic versions:** see Versions above.
- **`cargo-about` 0.9.3** for the crates' licenses: when a crate has no license file, it prints a generic text with `Copyright (c) <year> <copyright holders>` and still exits with code 0, also with `--fail`. A setting can fetch the real text from GitHub, but a failed download ends the same way. It also left out the notice of `datasketches`, which the Apache License requires.
- **Building the programs again for the Linux archives:** it repeats the Go and Rust builds in each release, and the archive could differ from the tested image.

## Checks on 2026-12-11

- The latest releases were `docker/setup-buildx-action` v4.4.1, `docker/build-push-action` v7.4.0, `docker/login-action` v4.8.0, and `docker/github-builder` v1.21.0. `build.yml` at v1.21.0 takes `output`, `push`, `platforms`, `runner`, `build-args`, `cache`, `sbom`, the `meta-*` inputs, and the `registry-auths` secret, and returns `digest`.
- `docker/metadata-action` sets `org.opencontainers.image.licenses` from GitHub's license, which reads `NOASSERTION` for the Elastic License, and lets a custom label replace a generated one. The release passes `Elastic-2.0` as a custom label and annotation.
- On an Apple M2 with 8 CPUs, through Docker Desktop on arm64, a build without cache took 82 s for `search:build` and 35 s for `server:build`. The image is 48.6 MB: the server is 22.4 MB, the search program 5.1 MB.
- `docker build --check .` found no warnings. `docker image inspect` shows user `65532:65532`, the entrypoint and command above, `/data` as a volume, and the four labels. `docker export` shows `/data` and `/etc/mailarkiv` owned by 65532 with mode 0700.
- `mise run image:test` passed with `MAILARKIV_VERSION=2026.12.0-local` and, on an image built without a version, with `(devel)`. With `MAILARKIV_VERSION=2026.12.1` against the `2026.12.0-local` image, it failed with "the server doesn't report version 2026.12.1" and printed the server's log.
- The operator guide's steps ran as written on the arm64 image: `account create` and `key create` with `docker run`, then its `compose.yaml` with only the image and volume names changed. `GET /` answered 200, `account set-password` through `docker compose exec` worked while the server ran, sign-in with the new password answered 204, and `docker compose stop` ended the server with code 0.
- On a data volume that held a file and belonged to root, `serve` exited with `startup failed` and cause `lock`, and `account create` refused with "Run this as the user that owns the data directory." An empty volume doesn't show this, because Docker gives it the image's owner at the first mount.

## Checks on 2026-12-22

- The latest releases were `actions/upload-artifact` v7.0.2 and `actions/download-artifact` v8.0.2.
- The workflow's packaging steps ran on Docker Desktop (arm64) against an image built as `2026.12.99`, with the programs started in a plain `ubuntu:24.04` container as an ordinary user. Search was available within a second, SIGTERM ended the server with code 0, and the packed programs had the same SHA-256 as the image's.
- The operator guide's install commands ran as written on that archive in a Debian container running systemd, apart from the download. The service started, search was available, `GET /` answered 200, and sign-in answered 204. The amd64 archive and the upload to a release run only in the release workflow.
- The steps failed as intended with another expected version, without `mailarkiv-search`, and with a `deploy/compose.yaml` that already named a version.

## Checks on 2026-12-30

- `mise run licenses` on macOS and the image build on Linux (arm64) wrote the same file, byte for byte. It names Go and 33 modules, 8 parts of the web interface, and 115 crates with musl and Rust's standard library. It has 1.9 MB, or 98 KB compressed.
- Without the approval for OFL-1.1 and the text for `htmlescape`, the image build stopped and named both fonts and `htmlescape`.
- `mise run image:test` and `mise run postfix:test` passed. `image:test` failed on the image of `2026.12.8`, which has no such file, and on images whose file lacked `modernc.org/sqlite`, `svelte`, or `tantivy`.
- The release's packaging steps, run by hand on that image, gave an archive with both programs, the unit, `LICENSE`, and `THIRD-PARTY-LICENSES`. Release `2026.12.9` was the first with this change. On amd64 and arm64, its archive and its image hold the same two license files, byte for byte.
- In that image build, installing Rust a second time took 16 s and writing the file 12 s, both while the search program was still compiling, which took 74 s.
- `docker export` of the pinned base image shows a `copyright` file for each of its six Debian packages, and `/usr/share/common-licenses/`.

## Consequences

- A dependency update that brings a license nobody has approved fails `mise run licenses`, in the CI part `static` and in the image build. Someone has to read the license and add it to `internal/licenses/approve.go`.
- The copies for Lucide and musl don't update themselves. Compare musl's when Rust moves to another musl version, and Lucide's when its license changes.
- Operators can run MailArkiv with Docker alone, or on systemd from the Linux archive without mise, Go, Rust, or `musl-gcc`. Building from source still works as before.
- Each pull request spends two more runners on the image. With a warm cache, only changed stages rebuild.
- The first published package on GHCR is private. Its visibility must be set to public once in the package settings.
- The release's amd64 image is built and tested only in CI. On a Mac, `image:build` and `image:test` cover arm64.
- A failed release leaves a version tag in GHCR that nothing points to until a rerun overwrites it.
