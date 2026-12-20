# ADR 0013: Run Git hooks with prek

**Status:** Adopted, 2026-12-11

## Context

Formatting slips, trailing whitespace, conflict markers, and broken YAML or TOML show up only in CI, after a push and a run that can take up to 30 minutes. Most of these are cheap to catch before a commit leaves the machine.

## Decision

**Tool:** prek, a Git hook runner with built-in hooks written in Rust, so they need no network and no Python. `mise.toml` requests prek by minor version, and `mise.lock` pins the exact release with each platform's checksum and GitHub attestation: 0.6 and 0.6.1 at adoption. `prek.toml` at the repository root holds the hooks.

**pre-commit,** on staged content only, because prek stashes unstaged changes while the hooks run:

- prek's built-in fixers for trailing whitespace, a missing final newline, and CRLF line endings, then checks for conflict markers, invalid YAML, TOML, and JSON, large files, file names that differ only in case, and private keys.
- `mise run format`, when a Go or Rust file, or a file under `frontend/`, is staged. It formats the whole tree, but `lint` keeps `main` formatted and prek stashes the rest, so in practice it changes only staged files. prek fails the hook when a file changed, and the developer stages the fix.

**pre-push:** `mise run lint ::: typecheck`, the static part of CI without `audit`, which needs the network.

The hooks call mise tasks rather than gofmt, prettier, or cargo, because mise tasks are the only interface ([ADR 0006](0006-frontend-and-task-tooling.md)) and copies would drift.

**Excluded:** `testdata/` folders and `.eml` files. Test fixtures are exact bytes, such as a cut-off message that ends without a final newline on purpose, and `testdata/fuzz` holds Go's fuzz corpus.

**Two settings the defaults get wrong:**

- `check-merge-conflict` gets `--assume-in-merge`. Without it, the hook looks only while a merge or rebase is in progress and misses the markers that `git stash pop` leaves.
- `trailing-whitespace`, `end-of-file-fixer`, and `check-added-large-files` declare their own stages, which `default_stages` doesn't override, so each sets `stages = ["pre-commit"]`. Otherwise the fixers would rewrite committed files during a push.

**Installation:** `mise run hooks:setup` runs `prek install --hook-command 'mise exec -- prek'`. The hooks start prek through mise, so they find the project's tools when a Git client runs outside a mise-activated shell. On Git 2.54 or later prek registers them in `.git/config` as `hook.prek-managed-pre-commit` and `hook.prek-managed-pre-push`. On older Git it writes scripts to `.git/hooks`. Run in the main checkout, it installs the hooks for the whole repository, and linked worktrees share them.

We rejected:

- **pre-commit:** it needs Python and fetches each hook repository over the network.
- **Installing the hooks in `setup`:** CI and the Linux container run `setup` and have no use for hooks, and a sandboxed agent session that keeps `.git` read-only couldn't finish it.
- **prek in `lint` or CI:** `lint` never writes files, so the fixers can't join it. A read-only prek step in CI would break `linux:check` from a worktree, because Git can't follow the worktree's `.git` file out of the container's mount, and prek writes to `~/.cache/prek`, which agent sandboxes block. `lint` already enforces gofmt, prettier, and cargo fmt in CI.

## Checks on 2026-12-11

- The v0.6.1 release of `j178/prek` was published on 2026-12-07 by the repository's release workflow, with attestations for its binaries. The repository lists no security advisories.
- `prek validate-config prek.toml` passes.
- The first `prek run --all-files` added the missing final newline to `.specify/workflows/workflow-registry.json`. The second passed in 2.7 s and changed nothing. No fixture changed.
- A throwaway file with trailing spaces, conflict markers, and no final newline: the two fixers rewrote it, and the conflict check failed with the line numbers.
- A staged Go file with extra spaces: `mise run format` rewrote it, and prek failed the hook because a file changed. The same file unstaged and untracked passed, because prek finds changes through `git diff`.
- `prek run --all-files --hook-stage pre-push` ran only `mise run lint ::: typecheck`, which passed in 22 s on an Apple silicon Mac with warm build caches.
- With Git 2.54.0, `mise run hooks:setup` registered both hooks in `.git/config`, each running `exec mise exec -- prek hook-impl`. From an environment whose `PATH` held only `/usr/bin`, `/bin`, and Homebrew's folder, `git hook run pre-push` started prek through mise and exited 0. Outside mise, that `PATH` holds no prek and finds Homebrew's Go instead of the pinned one.

## Consequences

The checks hold only where someone ran `mise run hooks:setup`. CI doesn't run them, so trailing whitespace, line endings, and invalid YAML, TOML, or JSON can still reach `main` from a clone without hooks. This deviates from the constitution's rule that tooling-checkable rules SHOULD be enforced in CI, for the reasons under prek in `lint` or CI.

`git commit --no-verify` skips the pre-commit hooks, and `SKIP=lint git push` skips the push check.

`hooks:setup` isn't in the shared mise task vocabulary yet, so that convention should gain it.
