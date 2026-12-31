-- How much mail a source downloaded in each hour of the last day. collect
-- keeps it only for a mail server that limits how much one mailbox may
-- download in a day.
CREATE TABLE imap_download (
    source_id INTEGER NOT NULL REFERENCES imap_source (id),
    -- Whole hours since the Unix epoch.
    hour      INTEGER NOT NULL,
    bytes     INTEGER NOT NULL CHECK (bytes > 0),
    PRIMARY KEY (source_id, hour)
) STRICT, WITHOUT ROWID;

-- When a source that stopped at the daily limit goes on. NULL once another
-- sync has ended in any other way.
ALTER TABLE imap_source ADD COLUMN resume_at INTEGER;
