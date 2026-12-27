# ADR 0016: Update dependencies with Dependabot

**Status:** Adopted, 2026-12-11 (amended 2026-12-19: renumbered from duplicate ADR 0014; docker updater moved to root `Dockerfile`; amended 2026-12-26: the docs site has its own `bun` entry)

## Context

`mise run audit` runs only on pull requests and on pushes to `main`. When an advisory is published for a dependency already on `main`, nobody hears about it until the next pull request fails `check` for a reason unrelated to that pull request. Version updates happened only when someone thought of them. The constitution asks for versions with no known vulnerabilities, pinned.

## Decision

**Alerts and security updates** are on in the repository settings. An alert arrives on the day an advisory is published for a dependency on `main`. A security update opens a pull request with the fixed version, one per advisory, with no cooldown. The repository is public, so the dependency graph they need is always on. That graph reads every module in `go.mod`, every crate in `Cargo.lock`, and the workflow's actions. From the frontend and the docs site it reads only the packages `package.json` names, not the indirect ones in `bun.lock`, so only `bun audit` in `mise run audit` checks those.

**Weekly audit:** `.github/workflows/audit.yml` runs `mise run audit` on `main` every Monday at 05:17 UTC, against that week's advisories. It catches what alerts miss: indirect packages of the frontend and the docs site, and the Go standard library, which the dependency graph doesn't list. It can also be started from the Actions tab, and it runs on pull requests that change the workflow, because scheduled runs use only the copy on `main`. GitHub emails a failed scheduled run to whoever last changed its `cron` line.

**Version updates** come from `.github/dependabot.yml`:

| Ecosystem | Directory | Schedule | Group |
| --------- | --------- | -------- | ----- |
| `gomod` | `/` | weekly | `go`: minor and patch |
| `cargo` | `/mailarkiv-search` | weekly | `cargo`: minor and patch, without `tantivy` |
| `bun` | `/frontend` | weekly | `frontend`: minor and patch |
| `bun` | `/docs/site` | weekly | `docs-site`: minor and patch |
| `github-actions` | `/` | weekly | `actions`: every update |
| `docker` | `/` | monthly | none |

- **Groups:** each pull request runs all of CI, including the image build on both architectures, so minor and patch updates share one pull request per row of the table. Major updates come one per pull request, because they are the ones that break.
- **Cooldown:** 7 days for every ecosystem, instead of Dependabot's default of 3. A hijacked release is usually caught and pulled within that time, before Dependabot proposes it. Security updates ignore the cooldown.
- **Commit messages:** `build(deps): …`, `build(deps-dev): …` for the development dependencies of the frontend and the docs site, and `ci(deps): …` for actions, so they follow Conventional Commits with a scope.

**Exceptions:**

- **Tantivy** stays out of the `cargo` group, so each new version gets its own pull request. A new Tantivy can change the index on disk, and [ADR 0007](0007-tantivy-search-process.md) records the version and the checks behind it.
- **`@types/node`** gets no major updates, because `mise.toml` pins Node 26. The types move with Node, by hand.
- **`ubuntu`** gets no major or minor updates, because `Dockerfile`'s build stage matches CI's `ubuntu-24.04` runners and the two move together, by hand. New digests of 24.04 still arrive, alongside digest updates for `gcr.io/distroless/static-debian13:nonroot`.
- **Actions:** the workflow names them by major tag, such as `actions/checkout@v7`, so only major updates ever arrive. They share one pull request.
- **Docker** runs monthly. Base image digests move often, and each pull request runs all of CI, including building and testing the release image on amd64 and arm64.

**Not covered:** Dependabot can't read `mise.toml` or `mise.lock`. Its maintainers have put mise support on hold until a mise maintainer backs it ([dependabot-core#14500](https://github.com/dependabot/dependabot-core/pull/14500)). Go, Rust, Bun, Node, staticcheck, govulncheck, cargo-audit, and prek stay manual. So does the mise image in `Dockerfile`: Dependabot rewrites only `FROM` lines, and that image comes in through `COPY --from=`.

We rejected **Renovate**. It reads `mise.toml` and would cover the tools too. But it would be a second app with write access to the repository, while alerts and security updates come from Dependabot either way.

## Checks on 2026-12-11

- Before the change, `gh api repos/maltehedderich/mailarkiv/vulnerability-alerts` answered "Vulnerability alerts are disabled", and `dependabot_security_updates` was `disabled`. After `gh api -X PUT` on `vulnerability-alerts` and `automated-security-fixes`, `automated-security-fixes` returns `{"enabled":true,"paused":false}`.
- `uvx check-jsonschema --builtin-schema vendor.dependabot .github/dependabot.yml` passes. The same check rejects a misspelled `cooldown` key and an unknown ecosystem, so it checks both.
- The repository's SBOM from `gh api repos/maltehedderich/mailarkiv/dependency-graph/sbom` lists 34 Go modules, every entry in `go.mod`; 146 crates from `Cargo.lock`; 3 actions; and 17 npm packages, the 17 that `frontend/package.json` names. deepmerge, which `audit` ignores as GHSA-gcqx-w48m-w2h4, is an indirect frontend package and isn't listed. No package in it stands for the Go standard library.
- `uvx check-jsonschema --builtin-schema vendor.github-workflows .github/workflows/audit.yml` passes. On this branch, `govulncheck ./...` and `bun audit` found no vulnerabilities, and `cargo audit` found none in 147 crates.
- In dependabot-core, the Docker updater replaces image references only on lines that start with `FROM`. Group `update-types` compare the version's major, minor, and patch numbers.

## Consequences

Dependabot runs its own Go, Rust, and Bun, not the versions mise pins. If its Bun writes `bun.lock` in a different format than Bun 1.4, `bun install --frozen-lockfile` fails on its pull requests. Check the first pull request from each ecosystem.

Dependabot alerts match versions, while `govulncheck` reports only vulnerable code that MailArkiv calls. Some Go alerts will concern code MailArkiv never calls. Dismiss those with that reason.

An advisory for an indirect package of the frontend or the docs site, or for the Go standard library, raises no alert. It surfaces in the next Monday audit, or sooner if a pull request runs `audit` first.

GitHub turns off scheduled workflows in a public repository after 60 days without activity. If `main` stays that quiet, turn `audit` back on in the Actions tab. Failure emails then go to whoever turned it back on.

The tools in `mise.toml` fall behind unless someone updates them. If that becomes a problem, Renovate is the option that reads `mise.toml`.
