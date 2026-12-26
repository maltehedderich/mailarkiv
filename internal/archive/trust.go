package archive

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// trusted is the SQL condition that message m may be shown as the message
// inside it when it is a journal report: at least one entry in its history is
// an import, which an administrator chose, a collection from a source marked
// as a journal mailbox, or a delivery from an SMTP source marked as sending
// journal reports. Anyone can send a crafted report to any other mailbox, and
// a mail server that sends plain copies passes it on, so entries from other
// sources don't count.
const trusted = `EXISTS (SELECT 1 FROM source_observation o
 WHERE o.message_id = m.id AND (o.source_type IN ('manual_import', 'archive_import')
  OR o.imap_source_id IN (SELECT imap_source_id FROM imap_journal_source)
  OR o.smtp_source_id IN (SELECT smtp_source_id FROM smtp_journal_source)))`

// Trusted reports whether a message is trusted now. It is never stored,
// because the history and the sources' settings can change. A message that
// doesn't exist isn't trusted.
func (a *Archive) Trusted(ctx context.Context, id int64) (bool, error) {
	is, err := isTrusted(ctx, a.db.Reader, id)
	if err != nil {
		return false, fmt.Errorf("read whether message %d is trusted: %w", id, err)
	}
	return is, nil
}

// rowQuerier is a database or a transaction.
type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func isTrusted(ctx context.Context, db rowQuerier, id int64) (bool, error) {
	var is bool
	err := db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM message m WHERE m.id = ? AND "+trusted+")", id).Scan(&is)
	return is, err
}

// journalSetting holds the statements for one kind of source's journal report
// setting. IMAP and SMTP sources have separate IDs and tables. Every statement
// but list takes the source's ID.
type journalSetting struct {
	kind     string
	isMarked string
	mark     string
	unmark   string
	// messages selects the IDs of the source's messages.
	messages string
	// list selects the marked sources among a list of IDs that follows it.
	list string
}

var (
	imapJournal = journalSetting{
		kind:     "IMAP",
		isMarked: "SELECT EXISTS (SELECT 1 FROM imap_journal_source WHERE imap_source_id = ?)",
		mark:     "INSERT INTO imap_journal_source (imap_source_id) VALUES (?)",
		unmark:   "DELETE FROM imap_journal_source WHERE imap_source_id = ?",
		messages: "SELECT message_id FROM source_observation WHERE imap_source_id = ?",
		list:     "SELECT imap_source_id FROM imap_journal_source WHERE imap_source_id IN ",
	}
	smtpJournal = journalSetting{
		kind:     "SMTP",
		isMarked: "SELECT EXISTS (SELECT 1 FROM smtp_journal_source WHERE smtp_source_id = ?)",
		mark:     "INSERT INTO smtp_journal_source (smtp_source_id) VALUES (?)",
		unmark:   "DELETE FROM smtp_journal_source WHERE smtp_source_id = ?",
		messages: "SELECT message_id FROM source_observation WHERE smtp_source_id = ?",
		list:     "SELECT smtp_source_id FROM smtp_journal_source WHERE smtp_source_id IN ",
	}
)

// SetIMAPJournalSource marks or unmarks an IMAP source as a journal mailbox.
// It works in the caller's transaction, so the setting, the source, and the
// queue commit together. Each of the source's messages whose trust this
// changes is queued to be read again. One without a result isn't, because its
// first reading uses the trust it has then. Saving the setting a source
// already has changes nothing.
func (a *Archive) SetIMAPJournalSource(ctx context.Context, tx *sql.Tx, sourceID int64, journal bool) error {
	return imapJournal.set(ctx, tx, sourceID, journal)
}

// SetSMTPJournalSource marks or unmarks an SMTP source as sending journal
// reports, as SetIMAPJournalSource does for a mailbox.
func (a *Archive) SetSMTPJournalSource(ctx context.Context, tx *sql.Tx, sourceID int64, journal bool) error {
	return smtpJournal.set(ctx, tx, sourceID, journal)
}

func (s journalSetting) set(ctx context.Context, tx *sql.Tx, sourceID int64, journal bool) error {
	var marked bool
	if err := tx.QueryRowContext(ctx, s.isMarked, sourceID).Scan(&marked); err != nil {
		return fmt.Errorf("read whether %s source %d sends journal reports: %w", s.kind, sourceID, err)
	}
	if marked == journal {
		return nil
	}
	// The messages that aren't trusted while the source is unmarked are the
	// ones its setting decides, so both ways queue them in that state.
	queue := `
INSERT OR IGNORE INTO reread (message_id)
SELECT m.id FROM message m
WHERE m.id IN (` + s.messages + `)
  AND m.processing_state <> 'not_processed' AND NOT ` + trusted
	steps := []string{queue, s.mark}
	if !journal {
		steps = []string{s.unmark, queue}
	}
	for _, step := range steps {
		if _, err := tx.ExecContext(ctx, step, sourceID); err != nil {
			return fmt.Errorf("set whether %s source %d sends journal reports: %w", s.kind, sourceID, err)
		}
	}
	return nil
}

// IMAPJournalSources returns whether each IMAP source is marked as a journal
// mailbox. Every ID asked for is in the map.
func (a *Archive) IMAPJournalSources(ctx context.Context, sourceIDs []int64) (map[int64]bool, error) {
	return imapJournal.read(ctx, a.db.Reader, sourceIDs)
}

// SMTPJournalSources returns whether each SMTP source is marked as sending
// journal reports. Every ID asked for is in the map.
func (a *Archive) SMTPJournalSources(ctx context.Context, sourceIDs []int64) (map[int64]bool, error) {
	return smtpJournal.read(ctx, a.db.Reader, sourceIDs)
}

func (s journalSetting) read(ctx context.Context, db *sql.DB, sourceIDs []int64) (map[int64]bool, error) {
	journal := make(map[int64]bool, len(sourceIDs))
	if len(sourceIDs) == 0 {
		return journal, nil
	}
	args := make([]any, len(sourceIDs))
	for i, id := range sourceIDs {
		journal[id] = false
		args[i] = id
	}
	rows, err := db.QueryContext(ctx, s.list+"(?"+strings.Repeat(", ?", len(sourceIDs)-1)+")", args...)
	if err != nil {
		return nil, fmt.Errorf("read which %s sources send journal reports: %w", s.kind, err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("read which %s sources send journal reports: %w", s.kind, err)
		}
		journal[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read which %s sources send journal reports: %w", s.kind, err)
	}
	return journal, nil
}
