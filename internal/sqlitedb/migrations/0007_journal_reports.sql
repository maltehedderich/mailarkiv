-- Journal reports. The runner turns foreign keys off around this file and
-- checks every reference before the commit, because message_problem is rebuilt
-- below.

-- 1 when the stored result describes the message inside a journal report
-- instead of the report. Everything that reads the original again follows it.
ALTER TABLE message_summary ADD COLUMN unwrapped INTEGER NOT NULL DEFAULT 0 CHECK (unwrapped IN (0, 1));

-- Two more kinds, for journal reports. SQLite can't change a CHECK in place,
-- so the table is rebuilt.
CREATE TABLE message_problem_new (
    message_id    INTEGER NOT NULL REFERENCES message (id),
    -- The part number, or an empty string for the whole message.
    position      TEXT NOT NULL,
    -- The part's declared media type, lowercased, without parameters. At
    -- most 255 characters. NULL when the part declares none.
    declared_type TEXT,
    kind          TEXT NOT NULL CHECK (kind IN (
        'unknown_charset', 'invalid_encoding', 'malformed_header', 'malformed_structure', 'cut_short',
        'too_many_parts', 'nested_too_deeply', 'body_cut', 'took_too_long',
        'malformed_journal_report', 'unknown_envelope_line')),
    PRIMARY KEY (message_id, position, kind)
) STRICT;

INSERT INTO message_problem_new (message_id, position, declared_type, kind)
SELECT message_id, position, declared_type, kind FROM message_problem;

DROP TABLE message_problem;
ALTER TABLE message_problem_new RENAME TO message_problem;

-- Two queues replace mime_recheck, whose single row per message could hold
-- only one of the two jobs. A message can now change again while its search
-- update waits, and neither job is lost.

-- Messages to parse again.
CREATE TABLE reread (
    message_id INTEGER PRIMARY KEY REFERENCES message (id)
) STRICT;

-- Messages whose search document no longer matches their result.
CREATE TABLE index_update (
    -- Never reused. A newer request for the same message replaces the row
    -- under a new ID, so finishing the older one can't remove it.
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    message_id INTEGER NOT NULL UNIQUE REFERENCES message (id)
) STRICT;

-- Work left from the version 5 upgrade.
INSERT INTO reread (message_id) SELECT message_id FROM mime_recheck WHERE stage = 'parse';
INSERT INTO index_update (message_id) SELECT message_id FROM mime_recheck WHERE stage = 'index' ORDER BY message_id;

DROP TABLE mime_recheck;
