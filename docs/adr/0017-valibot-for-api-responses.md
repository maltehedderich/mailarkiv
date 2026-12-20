# ADR 0017: Parse API responses with Valibot

**Status:** Adopted, 2026-12-20

## Context

The frontend read every JSON answer with handwritten code in `frontend/src/lib/api.ts`, 2,601 lines. Adding a field meant four edits: the TypeScript interface, a `field(body, "key")` read, a check of the value, and the mapping to the camelCase model. The message row is read by the list, search results, and import outcomes, and the export record by the API and by the tab's saved exports, so one change touched several readers.

## Decision

**Valibot 1.6.0**, pinned exactly in `frontend/package.json`. It sits in `devDependencies` with the rest of the build, because the binary ships only the built files.

Each domain module under `frontend/src/lib/api/` defines its schemas and infers its types with `v.InferOutput`:

- `schema.ts` holds the shared values (`count`, `time`, `contentHash`) and `camel`, which renames the server's snake_case keys.
- An error body is a `v.variant("error", …)` with a table of the HTTP status for each code. `readError` accepts a code only with its status.
- Checks that depend on the request stay in the calling function. For example, a deletion counts only when the operation and the removed message match the request.
- Schemas stay private to their module. `MessageSchema` and `ExportRecordSchema` are exported through `#lib/api.js`, because import outcomes and saved exports reuse them.

**Why Valibot:** each schema and check is its own function, so the bundler keeps only those in use. Bundled with esbuild 0.25.12 `--minify`, the same message-like schema (object, variant, picklist, nullable, array, regex, refinement, transform) came to:

| Library | Raw | gzip |
| ------- | --- | ---- |
| Valibot 1.6.0 | 6,993 B | 2,401 B |
| Zod 4.6.7, `zod/mini` | 24,899 B | 8,035 B |
| Zod 4.6.7 | 93,373 B | 27,162 B |

**Package checks:** the npm package `valibot` comes from the `open-circle/valibot` repository and its npm maintainer is fabian-hiller, Valibot's author. 1.6.0 was published on 2026-12-04, outside Dependabot's 7-day cooldown ([ADR 0016](0016-dependency-updates-with-dependabot.md)), with an npm provenance attestation. It has no dependencies, an MIT license, and a peer range of `typescript >=5`, which 6.0.3 meets.

We rejected:

- **Keeping the handwritten readers:** every field stays four edits, with no type that follows from the checks.
- **Zod or Zod Mini:** they do the same job, at 3 to 11 times the bundle cost in the measurement above.

## Checks on 2026-12-20

- `bun audit --ignore=GHSA-gcqx-w48m-w2h4` found no vulnerabilities in 122 packages.
- The production build's JavaScript grew from 386,151 B to 387,755 B (+1,604 B), and gzipped from 142,095 B to 142,702 B (+607 B), across the same 41 files.
- All 397 tests from `api.test.ts` pass in the domain test files. Those that called `parseMessage` or `parseExport` now parse with the schemas.

## Consequences

`v.object` drops keys it doesn't name and, when every key is optional, accepts an array. The status screen's failure detail is the one such schema, so it refuses arrays first.

A variant whose matching option fails doesn't try a later one. Where an answer must stay readable with a bad field, as `unknown_message` with a malformed `removed_ids`, that field uses `v.fallback`.
