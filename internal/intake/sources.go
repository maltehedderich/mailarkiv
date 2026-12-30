package intake

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// SourceInput is what an administrator enters for a new source.
type SourceInput struct {
	Name string
	// Networks are addresses and CIDR ranges.
	Networks []string
	// JournalReports marks a mail server that wraps every message in a journal
	// report, so its reports are trusted.
	JournalReports bool
}

// InvalidFieldsError names each field that broke an input rule, in the order
// SourceInput declares them, by the API's field names.
type InvalidFieldsError struct{ Fields []string }

func (e *InvalidFieldsError) Error() string {
	return "invalid fields: " + strings.Join(e.Fields, ", ")
}

var (
	// ErrOff means serve has no SMTP listen address.
	ErrOff = errors.New("SMTP intake is off")
	// ErrNotFound means no active source has the ID.
	ErrNotFound = errors.New("no SMTP source has that ID")
)

// Source is a mail server as the sources list shows it.
type Source struct {
	ID   int64
	Name string
	// Networks are in the order the administrator entered them.
	Networks       []netip.Prefix
	JournalReports bool
	CreatedAt      time.Time
	// Archived counts the distinct messages with an entry from this source.
	Archived int
	// LastDeliveryAt is nil before the first delivery.
	LastDeliveryAt *time.Time
	// QuietSince is the last delivery of a quiet source, or when it was added
	// if it has none. It is nil for a source that isn't quiet.
	QuietSince *time.Time
}

// SourceDetails is a source with its address. The address works like a
// password, so only the answers about that one source hold it.
type SourceDetails struct {
	Source
	// Address is the part before the @. Any domain that leads to this server
	// works after it.
	Address string
	// Refused is what may keep the source from its first delivery. It is nil
	// once there was one.
	Refused []WaitingRefusal
}

// Add saves a new source with a new address, and accepts deliveries for it
// from then on. It returns an *InvalidFieldsError or ErrOff, and saves
// nothing then.
func (i *Intake) Add(ctx context.Context, in SourceInput) (SourceDetails, error) {
	var broken []string
	name, ok := parseName(in.Name)
	if !ok {
		broken = append(broken, "name")
	}
	networks, ok := parseNetworks(in.Networks)
	if !ok {
		broken = append(broken, "networks")
	}
	if broken != nil {
		return SourceDetails{}, &InvalidFieldsError{Fields: broken}
	}
	if !i.deps.Listening {
		return SourceDetails{}, ErrOff
	}

	source := SourceDetails{
		Source: Source{
			Name:           name,
			Networks:       networks,
			JournalReports: in.JournalReports,
			CreatedAt:      time.UnixMilli(i.deps.Now().UnixMilli()).UTC(),
		},
		Address: newAddress(),
	}
	err := i.change(ctx, func(tx *sql.Tx) error {
		inserted, err := tx.ExecContext(ctx, "INSERT INTO smtp_source (name, address_key, created_at) VALUES (?, ?, ?)",
			source.Name, source.Address, source.CreatedAt.UnixMilli())
		if err != nil {
			return err
		}
		if source.ID, err = inserted.LastInsertId(); err != nil {
			return err
		}
		if err := insertNetworks(ctx, tx, source.ID, networks); err != nil {
			return err
		}
		return i.deps.Archive.SetSMTPJournalSource(ctx, tx, source.ID, source.JournalReports)
	})
	if err != nil {
		return SourceDetails{}, fmt.Errorf("save the SMTP source: %w", err)
	}
	return source, nil
}

// newAddress makes up the part of a source's address before the @: 26
// characters with at least 128 bits of randomness. Mail servers may change
// the letter case of an address, so it has only one.
func newAddress() string { return strings.ToLower(rand.Text()) }

// Sources returns every source that wasn't removed, by name, then ID, without
// the addresses.
func (i *Intake) Sources(ctx context.Context) ([]Source, error) {
	detailed, err := i.load(ctx, "", nil)
	if err != nil {
		return nil, err
	}
	sources := make([]Source, len(detailed))
	for n, source := range detailed {
		sources[n] = source.Source
	}
	return sources, nil
}

// Source returns one source, or ErrNotFound.
func (i *Intake) Source(ctx context.Context, id int64) (SourceDetails, error) {
	sources, err := i.load(ctx, "AND s.id = ?", []any{id})
	if err != nil {
		return SourceDetails{}, err
	}
	if len(sources) == 0 {
		return SourceDetails{}, ErrNotFound
	}
	source := sources[0]
	if source.LastDeliveryAt == nil {
		source.Refused = i.refusals.whileWaiting(source.ID, source.CreatedAt)
	}
	return source, nil
}

// load reads the sources that match filter, a condition on smtp_source s.
func (i *Intake) load(ctx context.Context, filter string, args []any) ([]SourceDetails, error) {
	var sources []SourceDetails
	err := sqlitedb.InTx(ctx, i.deps.DB.Reader, func(tx *sql.Tx) error {
		networks, err := loadNetworks(ctx, tx, filter, args)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `
SELECT s.id, s.name, s.address_key, s.created_at
FROM smtp_source s
WHERE s.removed_at IS NULL `+filter+`
ORDER BY s.name, s.id`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var source SourceDetails
			var createdAt int64
			if err := rows.Scan(&source.ID, &source.Name, &source.Address, &createdAt); err != nil {
				return err
			}
			source.CreatedAt = time.UnixMilli(createdAt).UTC()
			source.Networks = networks[source.ID]
			sources = append(sources, source)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("read the SMTP sources: %w", err)
	}

	ids := make([]int64, len(sources))
	for n, source := range sources {
		ids[n] = source.ID
	}
	deliveries, err := i.deps.Archive.DeliveryCounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	journal, err := i.deps.Archive.SMTPJournalSources(ctx, ids)
	if err != nil {
		return nil, err
	}
	now := i.deps.Now()
	for n := range sources {
		source := &sources[n]
		source.JournalReports = journal[source.ID]
		source.Archived = deliveries[source.ID].Messages
		source.LastDeliveryAt = deliveries[source.ID].LastAt
		source.QuietSince = quietSince(source.CreatedAt, source.LastDeliveryAt, now)
	}
	return sources, nil
}

// quietAfter is how long a source may deliver nothing before it is quiet. It
// is the shortest time a sender keeps trying: Exchange Online gives up on a
// message after a day.
const quietAfter = 24 * time.Hour

// quietSince works from stored times, so a restart doesn't hide a silence. A
// time in the future comes from a clock that was ahead and says nothing about
// when mail last arrived, so the source is quiet until its next delivery.
func quietSince(createdAt time.Time, lastDeliveryAt *time.Time, now time.Time) *time.Time {
	since := createdAt
	if lastDeliveryAt != nil {
		since = *lastDeliveryAt
	}
	if age := now.Sub(since); age >= 0 && age < quietAfter {
		return nil
	}
	return &since
}

// loadNetworks reads the networks of the sources that match filter, a
// condition on smtp_source s, in the order they were entered.
func loadNetworks(ctx context.Context, tx *sql.Tx, filter string, args []any) (map[int64][]netip.Prefix, error) {
	rows, err := tx.QueryContext(ctx, `
SELECT n.source_id, n.network
FROM smtp_source_network n
JOIN smtp_source s ON s.id = n.source_id
WHERE s.removed_at IS NULL `+filter+`
ORDER BY n.rowid`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	networks := map[int64][]netip.Prefix{}
	for rows.Next() {
		var id int64
		var text string
		if err := rows.Scan(&id, &text); err != nil {
			return nil, err
		}
		network, err := netip.ParsePrefix(text)
		if err != nil {
			return nil, fmt.Errorf("a network of source %d: %w", id, err)
		}
		networks[id] = append(networks[id], network)
	}
	return networks, rows.Err()
}

// SourceLabel names a source. A removed source keeps its label.
type SourceLabel struct {
	Name    string
	Removed bool
}

// Labels returns the label of each source ID that exists, removed or not, in
// one query.
func (i *Intake) Labels(ctx context.Context, sourceIDs []int64) (map[int64]SourceLabel, error) {
	labels := make(map[int64]SourceLabel, len(sourceIDs))
	if len(sourceIDs) == 0 {
		return labels, nil
	}
	args := make([]any, len(sourceIDs))
	for n, id := range sourceIDs {
		args[n] = id
	}
	rows, err := i.deps.DB.Reader.QueryContext(ctx,
		"SELECT id, name, removed_at IS NOT NULL FROM smtp_source WHERE id IN (?"+strings.Repeat(", ?", len(sourceIDs)-1)+")", args...)
	if err != nil {
		return nil, fmt.Errorf("read SMTP source labels: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var label SourceLabel
		if err := rows.Scan(&id, &label.Name, &label.Removed); err != nil {
			return nil, fmt.Errorf("read SMTP source labels: %w", err)
		}
		labels[id] = label
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read SMTP source labels: %w", err)
	}
	return labels, nil
}

// parseName trims name and checks what is left, by the same rules as for a
// mailbox's name.
func parseName(name string) (string, bool) {
	trimmed := trimField(name)
	length := utf8.RuneCountInString(trimmed)
	return trimmed, utf8.ValidString(name) && length >= 1 && length <= 100
}

// trimField removes the padding that comes with pasted text.
func trimField(value string) string {
	return strings.TrimFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || r == '\u200b' || r == '\ufeff'
	})
}
