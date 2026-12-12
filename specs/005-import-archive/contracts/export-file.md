# Export file changes

This changes [the export file contract, format version 1](../../004-export-selected-mail/contracts/export-file.md). `format_version` stays 1. Every field that version 1 defines keeps its meaning.

## Changed: history entry

`kind` gains a third value, `archive_import`, for an entry of an archive file imported on the host:

```json
{
  "kind": "archive_import",
  "recorded_at": "2026-12-11T15:20:41.907Z",
  "source_label": "MailArchiva",
  "archive_name": "export.tar.gz",
  "entry_path": "ab/cd/1234.eml"
}
```

| Field | Type | Meaning |
| ----- | ---- | ------- |
| `kind` | string | `import`, `collection`, or `archive_import` |
| `recorded_at` | time | When MailArkiv recorded it |
| `source_label` | string | Archive import only. The label the operator gave the import, such as the archiver's name |
| `archive_name` | string | Archive import only. The archive file's name, without its folder |
| `entry_path` | string | Archive import only. The entry's path inside the archive file, as the archive gave it |

`history` holds every import, collection, and archive import of these bytes up to `started_at`, oldest first.

`archive_name` and `entry_path` are MailArkiv's recorded form: invalid UTF-8 replaced by U+FFFD, and a name over 1,000 characters shortened to its first 499 and last 500 around `…`. Like every other name, they are untrusted text and never form a path in the ZIP.

## Changed: rule for readers

To the rule that a reader must ignore fields it doesn't know, this adds: a reader must skip a history entry whose `kind` it doesn't know, and read the rest of the manifest as usual. A later version can then add a kind without raising `format_version`.

## Why version 1 stays

No MailArkiv release has shipped, and the only reader of export files, the repository's export checks, changes with this feature. The new rule makes the next kind compatible for readers written from now on.
