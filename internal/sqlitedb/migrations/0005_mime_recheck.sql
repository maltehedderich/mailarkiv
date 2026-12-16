-- Only the original can distinguish harmless MIME quirks from damage.
CREATE TABLE mime_recheck (
    message_id INTEGER PRIMARY KEY REFERENCES message (id),
    stage TEXT NOT NULL CHECK (stage IN ('parse', 'index'))
) STRICT;
CREATE INDEX mime_recheck_stage ON mime_recheck (stage, message_id);

INSERT INTO mime_recheck (message_id, stage)
SELECT DISTINCT p.message_id, 'parse'
FROM message_problem p JOIN message m ON m.id = p.message_id
JOIN message_summary s ON s.message_id = m.id
WHERE m.processing_state = 'processed_with_problems' AND (
    (p.kind = 'malformed_structure' AND p.declared_type LIKE 'multipart/%')
    OR (p.kind = 'malformed_header' AND p.position <> '' AND p.declared_type IS NULL)
    OR (p.kind = 'malformed_header' AND p.position = ''
        AND s.sender_name IS NOT NULL AND s.sender_address IS NULL)
);
