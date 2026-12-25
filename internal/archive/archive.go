// Package archive owns capture, the catalog, and retrieval: the message and
// source_observation tables, and the tmp/ and blobs/ directories. Stored
// originals are files named by their SHA-256, so no supplied name ever
// chooses a path.
package archive

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// MaxSize is the largest file an import accepts, in bytes. A file of exactly
// this size is accepted.
const MaxSize = 150_000_000

// RestoreInProgressFile marks a data directory that a restore is still
// filling. Restore writes it before anything else and removes it last, so a
// directory that holds it is unfinished, however the restore ended.
const RestoreInProgressFile = ".restore-in-progress"

// ErrRestoreInProgress refuses a data directory that holds
// RestoreInProgressFile.
var ErrRestoreInProgress = errors.New("the data directory holds an unfinished restore: remove the directory and restore again")

// CheckNotRestoring returns ErrRestoreInProgress for a data directory that
// holds an unfinished restore. Every command that uses a data directory calls
// it first, so none creates a catalog in one.
func CheckNotRestoring(dataDir string) error {
	_, err := os.Lstat(filepath.Join(dataDir, RestoreInProgressFile))
	if err == nil {
		return ErrRestoreInProgress
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return fmt.Errorf("look for an unfinished restore: %w", err)
}

// Archive is safe for concurrent use.
type Archive struct {
	dataDir  string
	tmpDir   string
	blobsDir string
	db       *sqlitedb.DB
	status   *opstatus.Status
	logger   *slog.Logger
	now      func() time.Time
	// Tests wrap the real inspector to hold concurrent captures at this boundary.
	inspectBlob func(path, contentHash string) blobState
	// captured and restored hold at most one waiting signal each.
	deleting chan struct{}
	captured chan struct{}
	restored chan struct{}
	// checking passes a started integrity check, with the number of
	// originals to expect, to RunIntegrityChecks.
	checking chan int64
}

// Open prepares tmp/ and blobs/ in the data directory. status records failure
// events, and logger takes the details an operator needs to find their cause.
func Open(dataDir string, db *sqlitedb.DB, status *opstatus.Status, logger *slog.Logger, now func() time.Time) (*Archive, error) {
	a := &Archive{
		dataDir:     dataDir,
		tmpDir:      filepath.Join(dataDir, "tmp"),
		blobsDir:    filepath.Join(dataDir, "blobs"),
		db:          db,
		status:      status,
		logger:      logger,
		now:         now,
		inspectBlob: inspectBlob,
		deleting:    make(chan struct{}, 1), captured: make(chan struct{}, 1),
		restored: make(chan struct{}, 1),
		checking: make(chan int64, 1),
	}
	for _, dir := range []string{a.tmpDir, a.blobsDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create %s: %w", dir, err)
		}
	}
	return a, nil
}

// blobPath is where the original with this hash lives: blobs/ab/cd/<hash>.
func (a *Archive) blobPath(contentHash string) string {
	return filepath.Join(a.blobsDir, contentHash[0:2], contentHash[2:4], contentHash)
}

// Message is one distinct set of bytes as a list row shows it: its
// processing state, list date, summary, and latest history entry.
type Message struct {
	ID          int64
	ContentHash string // Lowercase hex SHA-256.
	Size        int64
	Latest      Entry
	// ObservationCount counts every entry of any kind.
	ObservationCount int
	Processing       ProcessingState
	ListDate         time.Time
	// ListDateIsArchiveTime is true when the list date is the first archive
	// time, for any reason.
	ListDateIsArchiveTime bool
	// Summary is nil until processing reads the message, and stays nil for
	// an unreadable one.
	Summary *Summary
}

// Entry is one sighting of a message's bytes. Its method is private, so the
// set is closed: ImportEntry, CollectionEntry, ArchiveImportEntry, and
// DeliveryEntry.
type Entry interface{ isEntry() }

// ImportEntry is one manual import.
type ImportEntry struct {
	ObservedAt time.Time
	// AccountEmail is the importing account's stored, lowercase address.
	AccountEmail string
	FileName     *string // Nil when none was supplied.
}

// CollectionEntry is one folder of a source where collection found the
// bytes. The web adapter asks collect for the source's and folder's labels.
type CollectionEntry struct {
	ObservedAt time.Time
	SourceID   int64
	FolderID   int64
	ReceivedAt *time.Time // Nil when the server reported no time.
}

// ArchiveImportEntry is one entry of an archive file that the import command
// found these bytes in. A label gets at most one entry per message: the first.
type ArchiveImportEntry struct {
	ObservedAt time.Time
	// SourceLabel is the label the operator gave the import, such as
	// "MailArchiva".
	SourceLabel string
	// ArchiveName is the archive file's name, without its folder.
	ArchiveName string
	// EntryPath is the entry's path inside the archive file.
	EntryPath string
}

// DeliveryEntry is an SMTP source that delivered these bytes. A source gets at
// most one entry per message: the first delivery. The web adapter asks intake
// for the source's label.
type DeliveryEntry struct {
	ObservedAt time.Time
	SourceID   int64
	// EnvelopeSender is nil when the sender gave none.
	EnvelopeSender *string
}

func (ImportEntry) isEntry()        {}
func (CollectionEntry) isEntry()    {}
func (ArchiveImportEntry) isEntry() {}
func (DeliveryEntry) isEntry()      {}

// ArchiveImportMeta is what an archive import records besides the bytes.
// bulkimport parses each field, so archive stores them as given.
type ArchiveImportMeta struct {
	// SourceLabel is 1 to 100 characters with no control characters.
	SourceLabel string
	// ArchiveName and EntryPath are valid UTF-8, 1 to 1,000 characters.
	ArchiveName string
	EntryPath   string
}

// ImportMeta is what an import records besides the bytes.
type ImportMeta struct {
	// AccountEmail is the importing account's stored, lowercase address.
	AccountEmail string
	// FileName is nil when none was supplied. It must be valid UTF-8.
	FileName *string
}

// Outcome is how an import that stored its bytes ended.
type Outcome struct{ name string }

var (
	Archived        = Outcome{"archived"}
	AlreadyArchived = Outcome{"already_archived"}
	Restored        = Outcome{"restored"}
)

// String returns the outcome's name, which the API shares.
func (o Outcome) String() string { return o.name }

// Reason is why the file check or the size limit refused a file.
type Reason struct{ name string }

var (
	EmptyFile    = Reason{"empty"}
	NoMailHeader = Reason{"no_mail_header"}
	TooLarge     = Reason{"too_large"}
)

// String returns the reason's name, which the API shares.
func (r Reason) String() string { return r.name }

// Result is how an import ended. Its method is private, so the set is closed:
// Stored, Refused, Failed, and Dropped.
type Result interface{ isResult() }

// Stored means the bytes and the catalog entry are durable.
type Stored struct {
	Outcome Outcome
	Message Message
}

// Refused means the file was refused and nothing was stored.
type Refused struct{ Reason Reason }

// Failed means the import didn't finish. Its failure event is recorded.
type Failed struct{ Category opstatus.Category }

// Dropped means the body ended early, as when the connection drops. Nothing
// was stored and no failure event is recorded, because no one is waiting for
// an answer.
type Dropped struct{}

func (Stored) isResult()  {}
func (Refused) isResult() {}
func (Failed) isResult()  {}
func (Dropped) isResult() {}
