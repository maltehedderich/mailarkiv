CREATE TABLE access_log_state (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    -- 1 while records are kept. Every new record depends on it.
    recording INTEGER NOT NULL CHECK (recording IN (0, 1))
) STRICT;
INSERT INTO access_log_state VALUES (1, 0);

-- Who did what. A record holds IDs and no content.
CREATE TABLE access_record (
    -- Never reused, so a removed record can't be taken for a newer one.
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    recorded_at      INTEGER NOT NULL,
    actor            TEXT NOT NULL CHECK (actor IN ('person', 'host', 'server')),
    account_id       INTEGER REFERENCES account (id),
    -- accesslog checks the name, so a new action needs no migration.
    action           TEXT NOT NULL,
    outcome          TEXT NOT NULL CHECK (outcome IN ('unknown', 'done', 'refused', 'failed', 'cut')),
    -- The account that the host or the server changed.
    about_account_id INTEGER REFERENCES account (id),
    -- As the request gave them, so they may name no source.
    imap_source_id   INTEGER,
    smtp_source_id   INTEGER,
    CHECK ((actor = 'person') = (account_id IS NOT NULL))
) STRICT;
CREATE INDEX access_record_by_time ON access_record (recorded_at);
CREATE INDEX access_record_by_account ON access_record (account_id, id);

CREATE TABLE access_record_message (
    -- No reference, because records outlive a deleted message.
    message_id INTEGER NOT NULL,
    record_id  INTEGER NOT NULL REFERENCES access_record (id),
    PRIMARY KEY (message_id, record_id)
) STRICT, WITHOUT ROWID;
CREATE INDEX access_record_message_by_record ON access_record_message (record_id);
