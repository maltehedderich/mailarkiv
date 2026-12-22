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
