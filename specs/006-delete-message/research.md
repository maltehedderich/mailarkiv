# What changed since the first draft

[PR #54](https://github.com/maltehedderich/mailarkiv/pull/54) added permanent deletion for Processing problems after this feature was drafted. The revised plan uses the implementation at `f428e21` and [architecture rule 9](../../docs/ARCHITECTURE.md). The remaining change is who can select which message for deletion and how the sheet follows the result.

| Decision | Reason and cost |
| --- | --- |
| Separate single-message eligibility from the problem selection | Removing the problem filter everywhere could delete mail that was repaired after selection. A distinct route makes the single target explicit. Both paths use the same transaction. |
| Keep the existing operation and item rows | They already record the actor, time, target and outstanding work. A separate audit table would split the history. The pending item needs a hash until cleanup finishes. Audit readers must select only the audit fields. |
| Give message operations one progress route | A retry starts on Processing problems, but a deletion can also start on a healthy message. The operation has its own key and survives removal of the message. Moving the lookup requires updating the bundled client and server together. |
| Follow the operation after acceptance | The browser already remembers a request key, polls after a lost response and resumes after reload. Waiting in the handler would add another timeout and shutdown path. The current tracker follows one operation per tab. |
| Keep ordered cleanup and the existing search pause | The indexer already serializes writes and removals. A stalled index can delay both search and removal of the original. Status must expose the cause. Separate cleanup workers and per-query exclusion would add coordination to avoid this interruption. |
| Keep the shared lock on the blobs directory | Server and host imports already participate. Cleanup can wait behind captures. Consider finer locks only if contention is observed. |
| Preserve export protection | An accepted export has a fixed manifest. Refusing deletion until it ends keeps that manifest consistent. A stale selection needs a fresh choice before exporting the remaining mail. |

The old draft proposed a migration numbered 0005. Migrations 0005 and 0006 now exist. The latter already supplies the processing counter and durable operation records. No schema or search protocol change is planned.
