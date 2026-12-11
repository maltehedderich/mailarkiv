// Package bulkimport imports the .eml entries of a tar, tar.gz, or ZIP file
// through archive's capture, one entry at a time. Archive files are
// untrusted: an entry's name is only ever recorded, never used as a path, and
// no header's size is trusted.
package bulkimport

import (
	"archive/tar"
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/opstatus"
)

// progressInterval is how often Run reports its counts.
const progressInterval = 10 * time.Second

// zipEncrypted is the general purpose flag bit of an encrypted ZIP entry.
const zipEncrypted = 0x1

// maxRejectionsKept bounds Report.Rejected. A rejection keeps a name of up to
// about 4 KB, so without a bound a small tar.gz of empty entries with long
// names could take gigabytes of memory.
const maxRejectionsKept = 1000

// Counts are how the entries read so far ended. Directories aren't counted.
type Counts struct {
	Imported   int
	Duplicates int
	Rejected   int
	// Ignored counts entries that aren't regular files or whose names don't
	// end in .eml, and sparse files.
	Ignored int
}

// Report is how an import ended.
type Report struct {
	Counts
	// Rejected holds the first maxRejectionsKept rejections, in archive
	// order. Counts.Rejected is the total.
	Rejected []Rejection
	// Stop is nil when the import read every entry.
	Stop *Stop
}

// Rejection is an entry that wasn't stored. The import went on after it.
type Rejection struct {
	// EntryPath is the entry's name in its recorded form.
	EntryPath string
	Reason    RejectReason
}

// RejectReason is why an entry was rejected.
type RejectReason struct{ name string }

var (
	Empty        = RejectReason{"empty"}
	NoMailHeader = RejectReason{"no_mail_header"}
	TooLarge     = RejectReason{"too_large"}
	// Damaged is a ZIP entry whose data is cut short or fails its check.
	Damaged = RejectReason{"damaged"}
	// Unsupported is a ZIP entry that is encrypted or compressed with a
	// method other than store and deflate.
	Unsupported = RejectReason{"unsupported"}
)

func (r RejectReason) String() string { return r.name }

// Stop is why an import ended before reading every entry. Every entry
// counted before it stays stored, so running the import again continues it.
type Stop struct {
	Reason StopReason
	// EntryPath is the recorded name of the entry in progress, or nil when
	// the stop came between entries.
	EntryPath *string
	// Err is the cause, for ReadFailed, CatalogReadFailed, and ArchiveDamaged.
	Err error
}

// StopReason is why an import stopped.
type StopReason struct{ name string }

var (
	ArchiveDamaged     = StopReason{"archive_damaged"}
	ReadFailed         = StopReason{"read_failed"}
	StorageFull        = StopReason{"storage_full"}
	StorageWriteFailed = StopReason{"storage_write_failed"}
	CatalogWriteFailed = StopReason{"catalog_write_failed"}
	CatalogReadFailed  = StopReason{"catalog_read_failed"}
	Interrupted        = StopReason{"interrupted"}
)

func (r StopReason) String() string { return r.name }

// Run stores every regular entry of f whose name ends in .eml, in archive
// order, recording label, f's name, and the entry's name with each. A tar.gz
// file must have passed Check.
//
// Run checks ctx before each entry, so a cancelled ctx stops it with
// Interrupted once the entry in progress is stored. It reads now once before
// the first entry and once after each, and calls progress after an entry
// when progressInterval has passed since the start or the last call.
func Run(ctx context.Context, a *archive.Archive, f *File, label SourceLabel, now func() time.Time, progress func(Counts)) Report {
	if f.NeedsCheck() && !f.checked {
		panic("bulkimport: Run on a tar.gz file before a successful Check")
	}
	r := &importRun{
		archive:  a,
		file:     f,
		label:    label,
		now:      now,
		progress: progress,
		reported: now(),
	}
	if f.zip != nil {
		r.report.Stop = r.zipEntries(ctx)
	} else {
		r.report.Stop = r.tarEntries(ctx)
	}
	return r.report
}

type importRun struct {
	archive  *archive.Archive
	file     *File
	label    SourceLabel
	now      func() time.Time
	progress func(Counts)
	// reported is when progress was last called, or the start.
	reported time.Time
	report   Report
}

func (r *importRun) tarEntries(ctx context.Context) *Stop {
	stream := &tarStream{r: r.file.stream}
	entries := tar.NewReader(stream)
	for {
		if ctx.Err() != nil {
			return &Stop{Reason: Interrupted}
		}
		header, err := entries.Next()
		if errors.Is(err, io.EOF) && stream.cutInBlock() {
			return &Stop{Reason: ArchiveDamaged, Err: io.ErrUnexpectedEOF}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		// Names are only recorded, so a name that leaves its folder is harmless.
		if err != nil && !errors.Is(err, tar.ErrInsecurePath) {
			return streamStop(err)
		}
		// Go reports the old regular type '\x00' as TypeReg, or TypeDir for a
		// name ending in a slash. Hard links are never regular here.
		switch {
		case header.Typeflag == tar.TypeDir:
		case header.Typeflag != tar.TypeReg || isSparse(header) || !isEML(header.Name):
			r.report.Ignored++
		default:
			if stop := r.store(ctx, recordedName(header.Name), entries, r.tarDropped); stop != nil {
				return stop
			}
		}
		r.entryDone()
	}

	// The tar's end can come before the gzip stream's, whose checksum and
	// length are checked only at its end. Check has read this file once, but
	// it may have changed since.
	if r.file.gzip != nil {
		if _, err := io.Copy(io.Discard, r.file.gzip); err != nil {
			return streamStop(err)
		}
	}
	return nil
}

func (r *importRun) zipEntries(ctx context.Context) *Stop {
	for _, entry := range r.file.zip.File {
		if ctx.Err() != nil {
			return &Stop{Reason: Interrupted}
		}
		if stop := r.zipEntry(ctx, entry); stop != nil {
			return stop
		}
		r.entryDone()
	}
	return nil
}

func (r *importRun) zipEntry(ctx context.Context, entry *zip.File) *Stop {
	mode := entry.Mode()
	switch {
	case mode.IsDir():
		return nil
	case !mode.IsRegular() || !isEML(entry.Name):
		r.report.Ignored++
		return nil
	}

	path := recordedName(entry.Name)
	if entry.Flags&zipEncrypted != 0 {
		r.reject(path, Unsupported)
		return nil
	}
	body, err := entry.Open()
	switch {
	case errors.Is(err, zip.ErrAlgorithm):
		r.reject(path, Unsupported)
		return nil
	case isReadError(err):
		return &Stop{Reason: ReadFailed, EntryPath: &path, Err: err}
	case err != nil:
		r.reject(path, Damaged)
		return nil
	}
	// Closing a reader of a file opened for reading only can't lose anything.
	defer body.Close()
	return r.store(ctx, path, body, r.zipDropped)
}

// store captures one entry's bytes. dropped decides what a read error means.
func (r *importRun) store(ctx context.Context, path string, entry io.Reader, dropped func(path string, err error) *Stop) *Stop {
	body := &recorder{r: entry}
	// The entry in progress is stored even once ctx is cancelled.
	result, err := r.archive.StoreArchiveEntry(context.WithoutCancel(ctx), io.LimitReader(body, archive.MaxSize+1),
		archive.ArchiveImportMeta{SourceLabel: r.label.String(), ArchiveName: r.file.name, EntryPath: path})
	if err != nil {
		return &Stop{Reason: CatalogReadFailed, EntryPath: &path, Err: err}
	}

	switch result := result.(type) {
	case archive.Stored:
		if result.Outcome == archive.Archived {
			r.report.Imported++
		} else {
			// Already archived or restored: the bytes were there before.
			r.report.Duplicates++
		}
	case archive.Refused:
		r.reject(path, refusal(result.Reason))
	case archive.Dropped:
		return dropped(path, body.err)
	case archive.Failed:
		return &Stop{Reason: failure(result.Category), EntryPath: &path}
	default:
		panic(fmt.Sprintf("bulkimport: unknown capture result %T", result))
	}
	return nil
}

// tarDropped stops the import, because a tar stream can't be read past
// damage.
func (r *importRun) tarDropped(path string, err error) *Stop {
	stop := streamStop(err)
	stop.EntryPath = &path
	return stop
}

// zipDropped rejects the entry, because the central directory still locates
// the next one.
func (r *importRun) zipDropped(path string, err error) *Stop {
	if isReadError(err) {
		return &Stop{Reason: ReadFailed, EntryPath: &path, Err: err}
	}
	r.reject(path, Damaged)
	return nil
}

func streamStop(err error) *Stop {
	if isReadError(err) {
		return &Stop{Reason: ReadFailed, Err: err}
	}
	return &Stop{Reason: ArchiveDamaged, Err: err}
}

func (r *importRun) reject(path string, reason RejectReason) {
	if len(r.report.Rejected) < maxRejectionsKept {
		r.report.Rejected = append(r.report.Rejected, Rejection{EntryPath: path, Reason: reason})
	}
	r.report.Counts.Rejected++
}

func (r *importRun) entryDone() {
	if at := r.now(); at.Sub(r.reported) >= progressInterval {
		r.progress(r.report.Counts)
		r.reported = at
	}
}

func refusal(reason archive.Reason) RejectReason {
	switch reason {
	case archive.EmptyFile:
		return Empty
	case archive.NoMailHeader:
		return NoMailHeader
	case archive.TooLarge:
		return TooLarge
	default:
		panic(fmt.Sprintf("bulkimport: unknown refusal %q", reason))
	}
}

func failure(category opstatus.Category) StopReason {
	switch category {
	case opstatus.StorageFull:
		return StorageFull
	case opstatus.StorageWriteFailed:
		return StorageWriteFailed
	case opstatus.CatalogWriteFailed:
		return CatalogWriteFailed
	default:
		panic(fmt.Sprintf("bulkimport: unknown capture failure %q", category))
	}
}

// isSparse reports a GNU sparse file, in the old format or as PAX records.
// Go reads one back with zeros for its holes, at a size the header can set
// to anything, and gives the PAX form the regular type.
func isSparse(header *tar.Header) bool {
	if header.Typeflag == tar.TypeGNUSparse {
		return true
	}
	for key := range header.PAXRecords {
		if strings.HasPrefix(key, "GNU.sparse.") {
			return true
		}
	}
	return false
}

// isEML compares the extension ignoring case.
func isEML(name string) bool {
	const extension = ".eml"
	return len(name) >= len(extension) && strings.EqualFold(name[len(name)-len(extension):], extension)
}

// recorder keeps the first read error other than io.EOF, so a Dropped result
// can be traced to the archive file or to its content.
type recorder struct {
	r   io.Reader
	err error
}

func (r *recorder) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && r.err == nil {
		r.err = err
	}
	return n, err
}
