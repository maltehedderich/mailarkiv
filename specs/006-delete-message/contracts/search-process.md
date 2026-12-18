# Search during deletion

Keep the existing protocol and [indexer](../../../internal/search/indexer.go). This feature adds no request fields, version change or search worker.

- The indexer orders removal after earlier writes and commits it to the active and building generations before releasing the original for cleanup.
- Search and Select all reject results that overlap a pending index removal, including a removal that finished while the query ran. Preserve the existing `503 deletion_pending` response. Never show an empty result or stale total in its place.
- An unavailable index can leave the operation at `remove`. Resume after recovery. Once index removal succeeds, storage cleanup alone does not pause search.
- A rebuild must not bring the message back. A merge or rebuild may be needed to remove residual words from index files.

Verify these behaviors through the existing search and server suites. See the [deletion stages](../data-model.md#lifecycle).
