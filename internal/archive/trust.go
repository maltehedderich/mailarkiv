package archive

import (
	"context"
	"fmt"
)

// trusted is the SQL condition that message m may be shown as the message
// inside it when it is a journal report: at least one entry in its history is
// an import, which an administrator chose. Anyone can send a crafted report
// to a mailbox, so a collection alone doesn't count.
const trusted = `EXISTS (SELECT 1 FROM source_observation o
 WHERE o.message_id = m.id AND o.source_type IN ('manual_import', 'archive_import'))`

// Trusted reports whether a message is trusted now. It is never stored,
// because the history can change. A message that doesn't exist isn't trusted.
func (a *Archive) Trusted(ctx context.Context, id int64) (bool, error) {
	var is bool
	err := a.db.Reader.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM message m WHERE m.id = ? AND "+trusted+")", id).Scan(&is)
	if err != nil {
		return false, fmt.Errorf("read whether message %d is trusted: %w", id, err)
	}
	return is, nil
}
