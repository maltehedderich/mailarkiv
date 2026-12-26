-- SMTP intake. Times are integer Unix milliseconds in UTC, as in 0001. The
-- runner turns foreign keys off around this file and checks every reference
-- before the commit, because source_observation is rebuilt below.

-- This table marks only IMAP sources, and its name now says so. The rows stay.
ALTER TABLE journal_source RENAME TO imap_journal_source;

-- Mail servers that deliver to MailArkiv.
CREATE TABLE smtp_source (
    -- Rows are never deleted, so IDs are never reused.
    id          INTEGER PRIMARY KEY,
    -- 1 to 100 characters, counted as Unicode code points, after trimming
    -- spaces. intake enforces it.
    name        TEXT NOT NULL,
    -- The 26 lowercase characters before the @ of the source's address. It
    -- works like a password, and stays readable because an administrator must
    -- see it again. NULL exactly when removed_at is set.
    address_key TEXT UNIQUE,
    created_at  INTEGER NOT NULL,
    removed_at  INTEGER,
    CHECK ((address_key IS NULL) = (removed_at IS NOT NULL))
) STRICT;

-- The networks a source accepts deliveries from.
CREATE TABLE smtp_source_network (
    source_id INTEGER NOT NULL REFERENCES smtp_source (id),
    -- A canonical prefix, such as 192.0.2.0/24 or 2001:db8::1/128. intake
    -- enforces it.
    network   TEXT NOT NULL,
    PRIMARY KEY (source_id, network)
) STRICT;

-- SMTP sources marked as sending journal reports, whose reports are trusted.
-- A removed source keeps its row.
CREATE TABLE smtp_journal_source (
    smtp_source_id INTEGER PRIMARY KEY REFERENCES smtp_source (id)
) STRICT;

-- A source has no row until its first delivery.
CREATE TABLE smtp_source_delivery (
    smtp_source_id   INTEGER PRIMARY KEY REFERENCES smtp_source (id),
    -- Messages with an entry from this source.
    messages         INTEGER NOT NULL,
    -- The latest confirmed delivery, also of a message the source had
    -- delivered before.
    last_delivery_at INTEGER NOT NULL
) STRICT;

-- Widen source_observation to hold deliveries. SQLite can't change a CHECK in
-- place, so the table is rebuilt. Every row keeps its ID, so
-- message.latest_observation_id still names the same entry, and keeps its
-- reference text, which then names the new table.
CREATE TABLE source_observation_new (
    id              INTEGER PRIMARY KEY,
    message_id      INTEGER NOT NULL REFERENCES message (id),
    source_type     TEXT NOT NULL CHECK (source_type IN (
        'manual_import', 'imap_collection', 'archive_import', 'smtp_delivery')),
    -- Import time, collection time, archive import time, or the time of the
    -- first delivery.
    observed_at     INTEGER NOT NULL,
    -- Imports only: the account's lowercase address, copied when the import
    -- is recorded.
    account_email   TEXT,
    -- Imports only. NULL means no name was supplied. Stored as received, in
    -- valid UTF-8.
    file_name       TEXT,
    imap_source_id  INTEGER REFERENCES imap_source (id),
    imap_folder_id  INTEGER REFERENCES imap_folder (id),
    -- Collections only. NULL when the server reported no INTERNALDATE.
    received_at     INTEGER,
    -- Archive imports only. 1 to 100 characters with no control characters,
    -- after trimming. bulkimport enforces it. Compared exactly, so labels
    -- that differ only in case are two labels.
    source_label    TEXT,
    -- Archive imports only: the archive file's name and the entry's path
    -- inside it. Valid UTF-8, 1 to 1,000 characters. bulkimport enforces it.
    archive_name    TEXT,
    entry_path      TEXT,
    smtp_source_id  INTEGER REFERENCES smtp_source (id),
    -- Deliveries only. NULL means that the sender gave none. In valid UTF-8,
    -- which intake enforces.
    envelope_sender TEXT,
    CHECK ((source_type = 'manual_import') = (account_email IS NOT NULL)),
    CHECK ((source_type = 'imap_collection') = (imap_source_id IS NOT NULL)),
    CHECK ((source_type = 'imap_collection') = (imap_folder_id IS NOT NULL)),
    CHECK ((source_type = 'archive_import') = (source_label IS NOT NULL)),
    CHECK ((source_type = 'archive_import') = (archive_name IS NOT NULL)),
    CHECK ((source_type = 'archive_import') = (entry_path IS NOT NULL)),
    CHECK ((source_type = 'smtp_delivery') = (smtp_source_id IS NOT NULL)),
    CHECK (file_name IS NULL OR source_type = 'manual_import'),
    CHECK (received_at IS NULL OR source_type = 'imap_collection'),
    CHECK (envelope_sender IS NULL OR source_type = 'smtp_delivery')
) STRICT;

INSERT INTO source_observation_new (
    id, message_id, source_type, observed_at, account_email, file_name, imap_source_id, imap_folder_id, received_at,
    source_label, archive_name, entry_path)
SELECT id, message_id, source_type, observed_at, account_email, file_name, imap_source_id, imap_folder_id, received_at,
    source_label, archive_name, entry_path
FROM source_observation;

DROP TABLE source_observation;
ALTER TABLE source_observation_new RENAME TO source_observation;

CREATE INDEX source_observation_by_message ON source_observation (message_id, id);

-- At most one entry per folder and message, so collecting a message again
-- adds nothing.
CREATE UNIQUE INDEX source_observation_once_per_folder
    ON source_observation (imap_folder_id, message_id) WHERE imap_folder_id IS NOT NULL;

-- Whether an entry is a source's first for a message, for the per-source count.
CREATE INDEX source_observation_by_source
    ON source_observation (imap_source_id, message_id) WHERE imap_source_id IS NOT NULL;

-- At most one entry per label and message, so importing the same bytes again
-- under a label adds nothing.
CREATE UNIQUE INDEX source_observation_once_per_label
    ON source_observation (source_label, message_id) WHERE source_label IS NOT NULL;

-- At most one entry per SMTP source and message, so a repeated delivery adds
-- nothing.
CREATE UNIQUE INDEX source_observation_once_per_smtp_source
    ON source_observation (smtp_source_id, message_id) WHERE smtp_source_id IS NOT NULL;
