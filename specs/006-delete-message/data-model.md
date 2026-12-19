# Deletion records

Use [migration 0006](../../internal/sqlitedb/migrations/0006_problem_operations.sql) unchanged. The archive owns the records and the [transaction and cleanup code](../../internal/archive/operations.go). No new tables, triggers, locks or in-memory registries are needed.

## Eligibility

| Entry point | Target at the time of the write |
| --- | --- |
| Message sheet | One existing message in any processing state |
| Processing problems, delete or retry | Every selected ID must still be a message with processing problems |

An outstanding operation on the target blocks a new one. Check eligibility inside the existing transaction. Resolve a replay first so the same key, account, action and target can return the accepted operation after its message has gone. A conflicting key cannot start work. Use the existing export guard around either deletion path.

## Lifecycle

| Durable state | Meaning |
| --- | --- |
| No accepted operation | A refusal or rollback leaves the message unchanged. |
| `remove` | One transaction wrote the operation and item, removed the message and dependent rows including `mime_recheck`, and updated source counts. Searches are guarded until index removal finishes. |
| `unlink` | The indexer acknowledged removal. Cleanup takes the exclusive blob lock and checks for a new owner. It unlinks an unclaimed original and syncs its directory. A missing file is harmless. A failed cleanup stays queued. |
| `done` with outcome `deleted` | The item no longer holds a blob hash or retry time. The operation and item remain for audit and progress reads. |

Recovery resumes from the durable stage. Pending hashes keep recovery from listing an original as unreferenced. The existing processing counter protects search cursors when the newest message disappears.

## Audit

Read accepted deletions, including pending work, from the existing rows. The audit fields are internal IDs and Unix time in milliseconds. Use this projection for operator instructions. A pending item's temporary blob reference is private cleanup data.

```sql
SELECT o.account_id, o.started_at, i.message_id
FROM problem_operation AS o
JOIN problem_item AS i ON i.operation_id = o.id
WHERE o.action = 'delete'
ORDER BY o.started_at, i.message_id;
```

The operation key is supplied by the client. Never put message data in it or include it in audit output. The application preserves the actor, time and target through cleanup. This provides an application history without a tamper-proof storage guarantee.
