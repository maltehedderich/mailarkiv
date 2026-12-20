# Repository Guidelines

## Engineering Policy

Read [the engineering constitution](.specify/memory/constitution.md) before planning or implementing changes. MailArkiv adopted **version 1.0.0, approved and ratified on 2026-11-06**, as its authoritative engineering policy. It overrides conflicting repository guidance. Check changes against its principles and record exceptions in the plan's Complexity Tracking section.

## Frontend design

Read [the design guide](frontend/DESIGN.md) before you build or change a screen. Exact values live in [the tokens](frontend/src/lib/styles/tokens.css). A screen's own layout and measurements live in its code, not in the guide.

## Required checks

`mise run` is the only interface, so CI, docs, and people all use these commands. Run `mise run setup` first on a new clone, `mise run e2e:setup` to install Chromium for the browser tests, and `mise run hooks:setup` to install the Git hooks. On Linux, `search:build` and `search:build:faults` check for `musl-gcc` (`sudo apt-get install musl-tools`), `server:test` checks for `unzip` and `bsdtar` (`sudo apt-get install unzip libarchive-tools`) and also needs `strace`, and `test:e2e` checks for `unzip`. Each stops with the matching hint when a checked tool is missing.

| Command | Runs | Layer |
| ------- | ---- | ----- |
| `mise run lint` | `gofmt -l`, `go vet`, `staticcheck`, `prettier --check`, `cargo fmt --check`, and `cargo clippy --locked --all-targets -- -D warnings` with and without `--features faults` | Static |
| `mise run typecheck` | `svelte-kit sync`, `svelte-check --fail-on-warnings` | Static |
| `mise run audit` | `govulncheck ./...`, `bun audit --ignore=GHSA-gcqx-w48m-w2h4`, `cargo audit` in `mailarkiv-search/` | Static, needs network |
| `mise run search:test` | `cargo test --locked`, then `cargo test --locked --features faults --test faults --test output`, in `mailarkiv-search/` | Unit, integration |
| `mise run server:test` | Builds `bin/mailarkiv-search` and `bin/faults/mailarkiv-search` first, then `go test -race ./...`, including process-level crash, syscall, and marker tests, then `go test -run '^$' -fuzz FuzzBoundaryScanner -fuzztime 10s ./internal/mailparse`. Needs `unzip` and `bsdtar`, and on Linux `strace` | Unit, integration, process, fuzz |
| `mise run frontend:test` | `vitest run` | Unit |
| `mise run test:e2e` | Builds `bin/mailarkiv`, `bin/mailarkiv-search`, and `bin/faults/mailarkiv-search`, and `go build` of `bin/faults/mailarkiv` (with `-tags faults`), `bin/imaptestserver`, the test IMAP server, and `bin/imagehost`, the test HTTPS image host that records requests, then `playwright test` against the built binaries and those servers. Search fault tests run a copy of `bin/faults/mailarkiv` beside `bin/faults/mailarkiv-search`, and the missing-search test runs `bin/mailarkiv` with no search program. Needs Chromium (`mise run e2e:setup`) and `unzip` | End to end |
| `mise run test` | The four test tasks above | |
| `mise run check` | `lint`, `typecheck`, `test`, `audit`. CI gates on this | |
| `mise run image:build` | `docker build` of the release image from `Dockerfile`, tagged `mailarkiv:dev`, with `MAILARKIV_VERSION` as its version when set. Not part of `check`; needs Docker | Container |
| `mise run image:test [image]` | `scripts/smoke-test-image.sh` on `mailarkiv:dev` or the image given: an account on a fresh data volume and a read-only secret key file via `MAILARKIV_KEY_FILE`, then `serve` with a read-only root file system and no capabilities. Checks that the `listening` line reports `MAILARKIV_VERSION`, or `(devel)` without it, that collection and search are available, that `/` and sign-in answer, and that SIGTERM ends it with code 0. Not part of `check`; needs Docker and curl | Container |
| `mise run sizing` | Builds `bin/mailarkiv-search` and `bin/sizing`, then `bin/sizing seed` of 5,000,000 synthetic messages into a fresh `.data/sizing` and `bin/sizing measure`, which appends search times, rebuild time, peak memory, and index size to `docs/research/search-sizing/README.md`. Not part of `check`. Takes most of a day and about 80 GB of disk; run it on a host with 4 cores and 8 GiB of memory | Performance, manual |

Other tasks are `setup`, `e2e:setup`, `hooks:setup`, `dev`, `dev:account`, `build`, `frontend:build`, `server:build`, `search:build`, `search:build:faults`, `format`, and `clean`. `search:build` builds the search program at `bin/mailarkiv-search`, beside the server: a static musl binary for the machine's architecture on Linux, or a binary for the Mac on macOS. `search:build:faults` builds it with test fault points at `bin/faults/mailarkiv-search`, for the process and browser tests. `.github/workflows/check.yml` runs the tasks of `mise run check` in four parts, each on its own Ubuntu 24.04 amd64 runner, because the suites starve each other on one: `static` runs `lint`, `typecheck`, and `audit`; `unit` runs `search:test` and `frontend:test`; `server` runs `server:test`; `e2e` runs `test:e2e`. `unit` and `server` also run on an arm64 runner. Each part caches Go and cargo builds and runs `mise run setup` first; `server` installs `strace`, `musl-tools`, `unzip`, and `libarchive-tools`, and `e2e` installs `musl-tools`, `unzip`, Chromium (`mise run e2e:setup`), and its system libraries. A job named `image` builds the release image with `docker/build-push-action` on an amd64 and an arm64 runner, then runs `mise run image:test` with `MAILARKIV_VERSION` set to `check-<commit>`, so `main` stays releasable on both. A last job named `check`, which the `main` ruleset requires, passes only when every part and both `image` jobs pass. A task added to `check` must join a part. The image tasks stay out of `check`, so development on Linux needs no Docker.

`.github/workflows/release.yml` publishes a release when someone runs it from the Actions tab on `main` ([ADR 0014](docs/adr/0014-container-image-and-calendar-versions.md)). It works out the next calendar version, such as `2026.12.0`, builds both platforms with `docker/github-builder`, and pushes them to `ghcr.io/maltehedderich/mailarkiv` under that version. It then runs `image:test` on the pushed image on each platform, and only after both pass moves `latest` and creates the git tag and the GitHub Release.

The Git hooks run prek with the hooks in `prek.toml` ([ADR 0013](docs/adr/0013-git-hooks-with-prek.md)). Before each commit, on staged files: fixers for trailing whitespace, final newlines, and line endings; checks for conflict markers, invalid YAML, TOML, and JSON, large files, case-only name clashes, and private keys; and `mise run format` when Go, Rust, or frontend files are staged. When a hook changes a file, the commit stops; stage the fix and commit again. Before each push: `mise run lint ::: typecheck`. `testdata/` folders and `.eml` files are excluded, because fixtures are exact bytes. CI doesn't run prek. `git commit --no-verify` skips the commit hooks, and `SKIP=lint git push` skips the push check.

Dependabot proposes updates as `.github/dependabot.yml` sets ([ADR 0016](docs/adr/0016-dependency-updates-with-dependabot.md)): weekly for Go modules, crates, frontend packages, and GitHub Actions, and monthly for the base images in `Dockerfile`. Minor and patch updates share one pull request per ecosystem and wait 7 days after release. Tantivy updates come alone. Security updates open when an advisory is published, except for indirect frontend packages: GitHub doesn't read `bun.lock`, so only `audit` checks those. `.github/workflows/audit.yml` runs `mise run setup` and `mise run audit` on `main` every Monday at 05:17 UTC, so an advisory for code already on `main` fails a run even when no pull request is open. That includes those frontend packages and the Go standard library, which Dependabot doesn't cover. Dependabot can't read `mise.toml`, so the tools there, and the mise image the Dockerfile copies, are updated by hand.

MailArkiv runs on Linux, on amd64 and arm64, and is developed on macOS ([ADR 0010](docs/adr/0010-platforms.md)). Code that needs Linux, such as `Pdeathsig`, sits in a `_linux.go` file with an `_other.go` fallback. Tests that need Linux, such as those that read `/proc`, run `strace`, or open a terminal device, sit in `_linux_test.go` files or skip on other systems. On macOS they count as not run until they pass on Linux in CI.

- For documentation-only changes, review affected text against the constitution, check local links, and verify that scope and acceptance behavior agree across documents. These checks are sufficient while runtime behavior is unchanged.
- When adding tooling, document its exact required check commands here in the same change. Feature plans must identify the checks that apply and the layer each runs at.
- Report checks run and any that could not run, with the reason and remaining risk. Do not report an unconfigured check as passed.

## Code comments

Use clear names and simple code. Comment only on non-obvious decisions, constraints, invariants, safety rules, or public contracts. Keep comments short and self-contained; put longer rationale in maintained documentation. Update or delete stale comments when changing the code.

Do not reference feature specs, plans, task lists, or their numbered requirements and scenarios in code comments (including tests). Those documents may be deleted, and identifiers such as `FR-003` are reused across features. State the relevant behavior or reason directly. Links to maintained documentation or external standards may supplement an explanation, but must not replace it.

## Writing

These rules apply to everything you write: docs, UI copy, comments, commit messages, and replies.

- Write for a specific reader and put the main point first, so it lands on the first read.
- Use ordinary words, short sentences, and concrete nouns. Use a technical term only when it adds needed precision.
- Back claims with names, numbers, examples, comparisons, or observed behavior from the source material. Never invent specifics or hide missing substance behind vague language.
- Cut throat-clearing, stacked hedges, empty adjectives, repetition, and clever phrasing. Stop when the work is done, without a summary, moral, or generic closing.
- Keep a human voice: no corporate tone, platform formulas, motivational filler, or repetitive AI-style sentence patterns.
- Tighten every non-trivial draft before you return it. Cut words that don't change the meaning, and keep the author's intent and useful nuance.

Commit messages follow Conventional Commits with a scope, such as `fix(frontend): …`.
