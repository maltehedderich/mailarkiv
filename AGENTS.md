# Repository Guidelines

Read [the engineering constitution](.specify/memory/constitution.md) before planning or implementing changes. It overrides conflicting guidance here. Record exceptions in the plan's Complexity Tracking section.

Read [the design guide](frontend/DESIGN.md) before you build or change a screen. For the docs site, also read [what differs there](docs/site/DESIGN.md).

## Checks

`mise run` is the only interface, for CI and people alike. `mise tasks` lists every task, and [`mise.toml`](mise.toml) explains the unusual ones. [The development guide](docs/DEVELOPMENT.md) covers setup.

`mise run check` runs everything CI gates on, except the container image. While you work, run the parts your change affects:

| Change | Run |
| ------ | --- |
| Any code | `mise run lint` |
| Go | `mise run server:test` |
| Rust, in `mailarkiv-search/` | `mise run search:test` and `mise run server:test` |
| Frontend | `mise run typecheck` and `mise run frontend:test` |
| A user journey, or the API behind one | `mise run test:e2e` |
| A command, an option, an error message, or a log line | `mise run docs:check`, which compares the operator guide with the code |
| `docs/operator/` or `docs/site/` | `mise run docs:build` and `mise run docs:check`, and for the site's code also `mise run lint` and `mise run typecheck` |
| Dependencies | `mise run audit` and `mise run licenses`, which fails on a license nobody has approved |
| `internal/smtpserver/` | `mise run server:test`, then `mise run image:build` and `mise run postfix:test` |
| `Dockerfile`, `deploy/`, or `scripts/` | `mise run image:build`, `mise run image:test`, and `mise run postfix:test`, which need Docker and aren't part of `check` |
| Other documentation | `mise run docs:check`, which checks the links. Check yourself that scope and behavior agree across documents |

To run a single test without its task:

- Go tests start the search program from `bin/`, and `internal/cli` embeds `frontend/build/`. Git ignores both, so run `mise run build` and `mise run search:build:faults` first, and again after changing Rust code.
- Frontend tests expect `TZ=Europe/Berlin`.

Tests that need Linux sit in `_linux_test.go` files or skip on other systems ([ADR 0010](docs/adr/0010-platforms.md)). On macOS, report them as not run until CI passes.

## Specs

A spec under `specs/` lives until its feature merges. Then move what lasts into an ADR, the architecture document, or the [operator guide](#operator-guide), and delete the folder.

## Operator guide

`docs/operator/` is the operator guide. When a change alters what an operator sees or does, update the pages in the same pull request. Read [how to maintain the docs](docs/AGENTS.md) before you do.

## Code comments

Use clear names and simple code. Comment only on non-obvious decisions, constraints, invariants, safety rules, or public contracts. Keep comments short and self-contained, and update or delete stale ones when you change the code.

Don't mention specs, plans, task lists, or identifiers such as `FR-003` in code or test comments. Specs are deleted, and the numbers repeat across features. State the reason itself. A link to an ADR or an external standard can add to it, but not replace it.

## Writing

These rules apply to docs, UI copy, comments, commit messages, and replies.

- Write for a specific reader and put the main point first.
- Use ordinary words, short sentences, and concrete nouns. Use a technical term only when it adds needed precision.
- Back claims with names, numbers, examples, or observed behavior from the source material. Never invent specifics.
- Cut throat-clearing, stacked hedges, empty adjectives, repetition, and clever phrasing. Stop when the work is done, without a summary or moral.
- Keep a human voice: no corporate tone, motivational filler, or repetitive AI-style sentence patterns.
- State each fact in one document and link to it from the others.

Commit messages follow Conventional Commits with a scope, such as `fix(frontend): …`.
