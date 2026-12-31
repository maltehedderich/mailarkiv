# Security

MailArkiv leaves some protection to you. This page lists what it doesn't protect, encrypt, or check. Read it before you put confidential mail in the archive or rely on it as evidence.

- **A new archive:** whoever opens it first can create the account that sees everything. [Create the first account](accounts.md#create-the-first-account) before others can reach MailArkiv, or set a setup code.
- **Access to the files:** originals are plain files, and the catalog is a plain SQLite database. Anyone who can write to the data directory can change or delete them. A download or an [integrity check](integrity.md) finds a changed original.
- **Who read what:** everyone with an account sees the whole archive, and the public edition doesn't record what they open, search, or download. The enterprise edition can, in [the access log](access-log.md). Whoever can write to the data directory can change that too.
- **Encryption:** MailArkiv encrypts the saved IMAP passwords with [the key](key.md). For the archived mail, use disk encryption.
- **Retention:** mail stays until an administrator [deletes it](delete.md), and a deletion is permanent. There are no retention rules.
- **Senders:** rows show the From address as the message gives it, and anyone can forge one. MailArkiv doesn't read SPF, DKIM, or DMARC results.
