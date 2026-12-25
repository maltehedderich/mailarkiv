-- This table marks only IMAP sources, and its name now says so. The rows stay.
ALTER TABLE journal_source RENAME TO imap_journal_source;
