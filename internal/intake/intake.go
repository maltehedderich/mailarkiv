// Package intake decides which mail servers may deliver over SMTP, and stores
// what they deliver in the archive. Each one is a source with an address of
// its own, which works like a password.
package intake

import (
	"context"
	"crypto/tls"
	"database/sql"
	"fmt"
	"log/slog"
	"net/netip"
	"sync"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// Deps are what an intake works with.
type Deps struct {
	DB      *sqlitedb.DB
	Archive *archive.Archive
	Logger  *slog.Logger
	Now     func() time.Time
	// Listening is set when serve has an SMTP listen address. Without one,
	// sources can be listed but not added.
	Listening bool
	// CertFile and KeyFile hold the certificate for the SMTP port and its key
	// in PEM. Both are empty for a temporary certificate.
	CertFile, KeyFile string
}

// Intake holds the sources that may deliver now. It is safe for concurrent
// use.
type Intake struct {
	deps Deps
	// files or temporary is the certificate. Both are nil when the intake
	// isn't listening.
	files     *certificateFiles
	temporary *tls.Certificate

	// changes is held for writing while a source changes, and for reading from
	// the last check of a delivery's recipients until the message is stored.
	// It is taken before mu.
	changes sync.RWMutex

	mu     sync.RWMutex
	active []activeSource

	refusals refusals
}

// activeSource is what decides on a delivery.
type activeSource struct {
	id       int64
	address  string
	networks []netip.Prefix
}

// Open loads the sources that weren't removed. It returns ErrCertificate when
// the certificate files can't be used.
func Open(ctx context.Context, deps Deps) (*Intake, error) {
	i := &Intake{deps: deps}
	err := sqlitedb.InTx(ctx, deps.DB.Reader, func(tx *sql.Tx) error {
		var err error
		i.active, err = loadActive(ctx, tx)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("load the SMTP sources: %w", err)
	}
	switch {
	case !deps.Listening:
	case deps.CertFile != "":
		i.files, err = openCertificateFiles(deps.CertFile, deps.KeyFile, deps.Logger, deps.Now)
	default:
		i.temporary, err = temporaryCertificate(deps.Now())
	}
	if err != nil {
		return nil, err
	}
	return i, nil
}

func loadActive(ctx context.Context, tx *sql.Tx) ([]activeSource, error) {
	networks, err := loadNetworks(ctx, tx, "", nil)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id, address_key FROM smtp_source WHERE removed_at IS NULL ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var active []activeSource
	for rows.Next() {
		var source activeSource
		if err := rows.Scan(&source.id, &source.address); err != nil {
			return nil, err
		}
		source.networks = networks[source.id]
		active = append(active, source)
	}
	return active, rows.Err()
}

// Listening reports whether serve has an SMTP listen address, without which
// no source can be added and nothing is delivered.
func (i *Intake) Listening() bool { return i.deps.Listening }
