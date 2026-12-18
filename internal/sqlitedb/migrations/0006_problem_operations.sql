CREATE TABLE processing_counter (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    last_seq INTEGER NOT NULL
) STRICT;
INSERT INTO processing_counter SELECT 1, COALESCE(MAX(processed_seq), 0)
FROM message WHERE processed_seq IS NOT NULL;

CREATE TABLE problem_operation (
    id TEXT PRIMARY KEY,
    account_id INTEGER NOT NULL REFERENCES account (id),
    started_at INTEGER NOT NULL,
    action TEXT NOT NULL CHECK (action IN ('retry','delete'))
) STRICT;

-- Completed deletion rows and their parent are the audit record. Only pending
-- cleanup needs a hash. Message IDs are never reused.
CREATE TABLE problem_item (
    operation_id TEXT NOT NULL REFERENCES problem_operation (id),
    message_id INTEGER NOT NULL,
    stage TEXT NOT NULL CHECK (stage IN ('parse','refresh','remove','unlink','done')),
    outcome TEXT CHECK (outcome IN ('cleared','remaining','original','worker','deleted')),
    blob TEXT,
    retry_at INTEGER CHECK (retry_at IS NULL OR stage = 'unlink'),
    CHECK ((blob IS NOT NULL) = (stage IN ('remove','unlink'))),
    PRIMARY KEY (operation_id, message_id)
) STRICT;
CREATE UNIQUE INDEX problem_pending ON problem_item(message_id) WHERE stage <> 'done';
CREATE INDEX problem_queue ON problem_item(stage,message_id) WHERE stage <> 'done';
CREATE INDEX problem_blob ON problem_item(blob) WHERE blob IS NOT NULL;
CREATE INDEX problem_action ON problem_operation(action);
