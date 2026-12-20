# ADR 0017: Parse API responses with Valibot

**Status:** Adopted, 2026-12-20

## Context

The frontend checked every JSON answer from the server with handwritten readers. Adding a field took four edits: the TypeScript type, the read of the key, the check of its value, and the mapping to the camelCase model. Several places read the same shapes. The list, search results, and import outcomes all show a message row, and an export record is read both from the API and from the exports a tab keeps across reloads, so changing one shape meant changing several readers.

## Decision

Parse every JSON answer with a Valibot schema before any screen sees it. Valibot is pinned exactly in `frontend/package.json`, at 1.6.0 when adopted. It sits in `devDependencies` with the rest of the build, because the binary ships only the built files.

- **The schema is the type.** Each answer's TypeScript type is inferred from its schema, so the check and the type can't disagree. The schema also renames the server's snake_case keys to the interface's camelCase models.
- **Shared formats are defined once.** Counts, times, and content hashes have one schema each, which every answer uses.
- **An error code counts only with its status.** Each call lists the HTTP status the server sends with each error code. A code that arrives with another status reads as an unexpected answer, not as that error.
- **Checks that depend on the request stay outside the schema,** in the call that sent it. For example, a deletion counts only when the operation and the removed message match the request.
- **A shape read in several places has one schema,** such as the message row and the export record.

**Why Valibot:** each schema and check is its own function, so the bundler keeps only the ones in use. In the measurement below, the same schema cost a third as much as with Zod Mini and a tenth as much as with Zod.

We rejected:

- **Keeping the handwritten readers:** every field stays four edits, with no type that follows from the checks.
- **Zod or Zod Mini:** they do the same job at 3 to 11 times the bundle cost.

## Checks on 2026-12-20

- Bundled with esbuild 0.25.12 `--minify`, one schema shaped like a message row (object, variant, picklist, nullable, array, regex, refinement, transform) came to:

  | Library | Raw | gzip |
  | ------- | --- | ---- |
  | Valibot 1.6.0 | 6,993 B | 2,401 B |
  | Zod 4.6.7, `zod/mini` | 24,899 B | 8,035 B |
  | Zod 4.6.7 | 93,373 B | 27,162 B |

- The npm package `valibot` comes from the `open-circle/valibot` repository, and its npm maintainer is fabian-hiller, Valibot's author. 1.6.0 was published on 2026-12-04, outside Dependabot's 7-day cooldown ([ADR 0016](0016-dependency-updates-with-dependabot.md)), with an npm provenance attestation. It has no dependencies, an MIT license, and a peer range of `typescript >=5`, which 6.0.3 meets.
- `bun audit --ignore=GHSA-gcqx-w48m-w2h4` found no vulnerabilities in 122 packages.
- The production build's JavaScript grew from 386,151 B to 387,755 B (+1,604 B), and gzipped from 142,095 B to 142,702 B (+607 B), across the same 41 files.
- All 397 tests of the handwritten readers pass against the schemas.

## Consequences

`v.object` drops keys it doesn't name. When every key is optional, it also accepts an array, so such a schema must refuse arrays before `v.object` runs.

`v.variant` picks an option by its discriminator and doesn't try another when that option fails. One bad field therefore makes the whole answer unreadable. A field the answer must survive without, such as the removed IDs on an `unknown_message` refusal, needs `v.fallback`.
