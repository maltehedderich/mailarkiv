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
| `mise run image:test [image]` | `scripts/smoke-test-image.sh` on `mailarkiv:dev` or the image given: an account on a fresh data volume and a read-only secret key file via `MAILARKIV_KEY_FILE`, then `serve` with a read-only root file system and no capabilities. Checks that the `listening` line reports `MAILARKIV_VERSION`, or `(devel)` without it, that collection and search are available, that `/` and sign-in answer, that `backup --stdout` through `docker exec` writes a finished backup that `restore --stdin` unpacks into a fresh volume under the same restrictions, where sign-in answers, and that SIGTERM ends it with code 0. Not part of `check`; needs Docker and curl | Container |
| `mise run sizing` | Builds `bin/mailarkiv-search` and `bin/sizing`, then `bin/sizing seed` of 5,000,000 synthetic messages into a fresh `.data/sizing` and `bin/sizing measure`, which appends search times, rebuild time, peak memory, and index size to `docs/research/search-sizing/README.md`. Not part of `check`. Takes most of a day and about 80 GB of disk; run it on a host with 4 cores and 8 GiB of memory | Performance, manual |
| `mise run sizing:recovery` | Builds `bin/mailarkiv-search` and `bin/sizing`, then `bin/sizing recovery` on the `.data/sizing` that `mise run sizing` seeded: an integrity check, a backup to `.data/sizing-backup.tar`, and a restore into `.data/sizing-restored`. Removes both and appends the times and peak memory to `docs/research/search-sizing/README.md`. Not part of `check`. Needs about 120 GB of free disk beside the seeded archive; run it on the same host | Performance, manual |

Other tasks are `setup`, `e2e:setup`, `hooks:setup`, `dev`, `dev:account`, `build`, `frontend:build`, `server:build`, `search:build`, `search:build:faults`, `format`, and `clean` (see [`mise.toml`](mise.toml)). `search:build` writes `bin/mailarkiv-search` beside the server (static musl on Linux, native on macOS); `search:build:faults` builds it with test fault points at `bin/faults/mailarkiv-search`.

[`.github/workflows/check.yml`](.github/workflows/check.yml) splits `mise run check` across `static`, `unit`, `server`, and `e2e` jobs (running `unit`, `server`, and `image` on both amd64 and arm64) and gates `main` on the final `check` job. Any task added to `check` must also join a part there. Image tasks stay out of `check` so Linux development needs no Docker. Manual releases run from [`.github/workflows/release.yml`](.github/workflows/release.yml) ([ADR 0014](docs/adr/0014-container-image-and-calendar-versions.md)), and weekly advisory checks run from [`.github/workflows/audit.yml`](.github/workflows/audit.yml).

[`prek.toml`](prek.toml) defines the pre-commit and pre-push Git hooks ([ADR 0013](docs/adr/0013-git-hooks-with-prek.md)); CI doesn't run prek. `git commit --no-verify` skips commit hooks, and `SKIP=lint git push` skips the push check. [`.github/dependabot.yml`](.github/dependabot.yml) configures automated dependency updates ([ADR 0016](docs/adr/0016-dependency-updates-with-dependabot.md)). `mise.toml` tools and the `mise` image copied in `Dockerfile` are updated by hand.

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
