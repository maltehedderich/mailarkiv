# Review checklist for single-message deletion

Revised 2026-12-18 against [the spec](../spec.md) and [implementation plan](../plan.md).

## Specification review

- [x] Three user stories cover the six issue outcomes, including authorization, privacy, restart and documentation.
- [x] Single-message deletion accepts all processing states. Retry and bulk deletion still require a current problem selection.
- [x] Acceptance, completion, confirmed refusal and uncertain delivery have distinct observable behavior.
- [x] The [HTTP contract](../contracts/http-api.md), [cleanup stages](../data-model.md) and [search behavior](../contracts/search-process.md) agree on when mail becomes inaccessible and when cleanup finishes.
- [x] The plan reuses existing infrastructure and identifies checks by risk and layer.

## Implementation verification

- [ ] Verify all [success criteria](../spec.md#success-criteria) and [review scenarios](../quickstart.md) against the implemented feature.
- [ ] Check the operator guide, architecture, product scope and screen notices against the shipped behavior.
- [ ] Record required check results, including any Linux-only coverage still outstanding.
