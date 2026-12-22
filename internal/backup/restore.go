package backup

import (
	"archive/tar"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/fault"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

var (
	// ErrTargetSymlink refuses a restore target that is a symbolic link.
	ErrTargetSymlink = errors.New("the restore target is a symbolic link")
	// ErrTargetNotDir refuses a restore target that exists and isn't a
	// directory.
	ErrTargetNotDir = errors.New("the restore target isn't a directory")
	// ErrTargetNotEmpty refuses a directory that holds anything, so a restore
	// never mixes with or replaces an archive.
	ErrTargetNotEmpty = errors.New("the restore target isn't empty")
	// ErrTargetParentMissing refuses a target whose parent doesn't exist.
	ErrTargetParentMissing = errors.New("the restore target's parent directory doesn't exist")
)

// markerNotice is what .restore-in-progress says to someone who finds it.
const markerNotice = "MailArkiv is restoring a backup into this directory.\n" +
	"If no restore is running, it stopped before it finished: remove this directory and restore again.\n"

// RestoreOptions configure Restore.
type RestoreOptions struct {
	DataDir string
	Input   io.Reader
	// Progress is called about every ten seconds.
	Progress func(RestoreProgress)
	Now      func() time.Time
}

// RestoreProgress is how far a restore has got.
type RestoreProgress struct {
	OriginalsRestored int64
	BytesWritten      int64
}

// RestoreResult describes a finished restore.
type RestoreResult struct {
	MessagesInCatalog int64
	OriginalsRestored int64
	OriginalsOmitted  int64
	BytesWritten      int64
	Duration          time.Duration
}

// CheckRestoreTarget refuses a target a restore can't fill: a symbolic link,
// a file, another user's directory, an unfinished restore, a directory that
// holds anything, or a path whose parent is missing. It changes nothing and
// reports whether the target exists.
func CheckRestoreTarget(dir string) (bool, error) {
	dir = filepath.Clean(dir)
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		parent, err := os.Stat(filepath.Dir(dir))
		if errors.Is(err, fs.ErrNotExist) || (err == nil && !parent.IsDir()) {
			return false, ErrTargetParentMissing
		}
		if err != nil {
			return false, fmt.Errorf("read the restore target's parent: %w", err)
		}
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the restore target: %w", err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return false, ErrTargetSymlink
	}
	if !info.IsDir() {
		return false, ErrTargetNotDir
	}
	if err := checkOwner(info); err != nil {
		return false, err
	}
	if err := archive.CheckNotRestoring(dir); err != nil {
		return false, err
	}
	handle, err := os.Open(dir)
	if err != nil {
		return false, fmt.Errorf("read the restore target: %w", err)
	}
	// Opened for reading only, so closing it can't lose anything.
	defer handle.Close()
	names, err := handle.Readdirnames(1)
	if len(names) > 0 {
		return false, ErrTargetNotEmpty
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("read the restore target: %w", err)
	}
	return true, nil
}

// Restore unpacks the backup read from opts.Input into opts.DataDir, an empty
// or new directory, and checks every byte against the backup's records. It
// reads the header before it creates or changes the directory, then writes
// .restore-in-progress and removes it last, once everything is checked and
// durable. On any error or cancellation, the marker stays, and every command
// refuses the directory.
func Restore(ctx context.Context, opts RestoreOptions) (RestoreResult, error) {
	started := opts.Now()
	opts.DataDir = filepath.Clean(opts.DataDir)
	exists, err := CheckRestoreTarget(opts.DataDir)
	if err != nil {
		return RestoreResult{}, err
	}
	stream := &tarStream{r: bufio.NewReaderSize(stoppableReader{ctx, opts.Input}, inputBuffer)}
	reader := tar.NewReader(stream)
	headerJSON, err := readHeader(stream, reader)
	if err != nil {
		return RestoreResult{}, err
	}
	if err := prepareTarget(opts.DataDir, exists); err != nil {
		return RestoreResult{}, err
	}
	if err := fault.At("restore-after-marker"); err != nil {
		return RestoreResult{}, err
	}
	run := &restoreRun{opts: opts, dir: opts.DataDir, stream: stream, reader: reader, digest: newOriginalsDigest(), lastProgress: started}
	sealed, err := run.unpack(ctx)
	if err != nil {
		return RestoreResult{}, err
	}
	if err := run.verify(ctx, headerJSON, sealed); err != nil {
		return RestoreResult{}, err
	}
	if err := finish(opts.DataDir); err != nil {
		return RestoreResult{}, err
	}
	return RestoreResult{
		MessagesInCatalog: sealed.MessagesInCatalog,
		OriginalsRestored: run.restored,
		OriginalsOmitted:  sealed.OriginalsOmitted,
		BytesWritten:      run.written,
		Duration:          opts.Now().Sub(started),
	}, nil
}

// readHeader reads the first entry, which must be backup-header.json in a
// format this binary reads, and returns its bytes.
func readHeader(stream *tarStream, reader *tar.Reader) ([]byte, error) {
	entry, err := reader.Next()
	if err != nil || entry.Typeflag != tar.TypeReg || entry.Name != headerName || entry.Size > maxRecordSize {
		return nil, stream.errorOr(ErrNotBackup)
	}
	raw, err := io.ReadAll(reader)
	if err != nil {
		return nil, stream.errorOr(ErrNotBackup)
	}
	if _, err := decodeHeader(raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// prepareTarget creates the target, or sets an empty one to 0o700, and
// writes the marker durably.
func prepareTarget(dir string, exists bool) error {
	if exists {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("set the restore target's permissions: %w", err)
		}
	} else {
		if err := os.Mkdir(dir, 0o700); err != nil {
			return fmt.Errorf("create the restore target: %w", err)
		}
		if err := syncDir(filepath.Dir(dir)); err != nil {
			return fmt.Errorf("create the restore target: %w", err)
		}
	}
	marker, err := os.OpenFile(filepath.Join(dir, archive.RestoreInProgressFile), os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return fmt.Errorf("mark the restore as unfinished: %w", err)
	}
	_, err = marker.WriteString(markerNotice)
	if err == nil {
		err = marker.Sync()
	}
	if err := errors.Join(err, marker.Close()); err != nil {
		return fmt.Errorf("mark the restore as unfinished: %w", err)
	}
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("mark the restore as unfinished: %w", err)
	}
	return nil
}

type restoreRun struct {
	opts   RestoreOptions
	dir    string
	stream *tarStream
	reader *tar.Reader

	digest        originalsDigest
	restored      int64
	written       int64
	catalogSHA256 string
	catalogSize   int64
	lastProgress  time.Time
}

// damaged wraps ErrDamaged with why. No reason names an entry, because names
// carry content hashes.
func damaged(reason string) error { return fmt.Errorf("%w: %s", ErrDamaged, reason) }

type phase int

const (
	originalsPhase phase = iota
	afterCatalogPhase
	sealedPhase
)

// unpack writes every entry after the header, in one pass, and returns the
// completion record. It accepts only regular files with the format's names,
// in the format's order.
func (r *restoreRun) unpack(ctx context.Context) (completion, error) {
	current := originalsPhase
	var sealed completion
	lastHash := ""
	for {
		if err := ctx.Err(); err != nil {
			return completion{}, err
		}
		entry, err := r.reader.Next()
		if errors.Is(err, io.EOF) {
			if r.stream.cutInBlock() {
				return completion{}, damaged("it ends partway through a tar block")
			}
			break
		}
		if err != nil {
			return completion{}, r.readError()
		}
		if current == sealedPhase {
			return completion{}, damaged("an entry follows the completion record")
		}
		if entry.Typeflag != tar.TypeReg {
			return completion{}, damaged("an entry isn't a regular file")
		}
		for key := range entry.PAXRecords {
			if strings.HasPrefix(key, "GNU.sparse.") {
				return completion{}, damaged("an entry is a sparse file")
			}
		}
		kind, contentHash := parseEntryName(entry.Name)
		switch kind {
		case blobEntry:
			if current != originalsPhase {
				return completion{}, damaged("an original follows the catalog")
			}
			if contentHash <= lastHash {
				return completion{}, damaged("the originals are out of order or repeated")
			}
			if err := r.writeOriginal(contentHash, entry.Size); err != nil {
				return completion{}, err
			}
			lastHash = contentHash
		case catalogEntry:
			if current != originalsPhase {
				return completion{}, damaged("it holds a second catalog")
			}
			if err := r.writeCatalog(entry.Size); err != nil {
				return completion{}, err
			}
			current = afterCatalogPhase
			if err := fault.At("restore-after-catalog"); err != nil {
				return completion{}, err
			}
		case completionEntry:
			if current != afterCatalogPhase {
				return completion{}, damaged("the completion record comes before the catalog")
			}
			if entry.Size > maxRecordSize {
				return completion{}, damaged("the completion record is too large")
			}
			raw, err := io.ReadAll(r.reader)
			if err != nil {
				return completion{}, r.readError()
			}
			if sealed, err = decodeCompletion(raw); err != nil {
				return completion{}, err
			}
			current = sealedPhase
		default:
			return completion{}, damaged("an entry has a name no backup uses")
		}
		r.reportProgress()
	}
	switch current {
	case originalsPhase:
		return completion{}, damaged("it has no catalog, so it was cut short")
	case afterCatalogPhase:
		return completion{}, damaged("it has no completion record, so it was cut short or never finished")
	}
	return sealed, nil
}

// readError keeps an error reading the input and calls anything else, such
// as a cut entry or a broken tar header, damage.
func (r *restoreRun) readError() error {
	return r.stream.errorOr(damaged("its tar structure is broken"))
}

func (r *restoreRun) reportProgress() {
	if r.opts.Progress == nil {
		return
	}
	now := r.opts.Now()
	if now.Sub(r.lastProgress) < progressInterval {
		return
	}
	r.lastProgress = now
	r.opts.Progress(RestoreProgress{OriginalsRestored: r.restored, BytesWritten: r.written})
}

func (r *restoreRun) writeOriginal(contentHash string, size int64) error {
	if size > archive.MaxSize {
		return damaged("an original is larger than any MailArkiv stores")
	}
	dir := filepath.Join(r.dir, "blobs", contentHash[0:2], contentHash[2:4])
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create a blob directory: %w", withoutPath(err))
	}
	if err := fault.At("restore-blob-write"); err != nil {
		return err
	}
	sum, n, err := r.writeFile(filepath.Join(dir, contentHash), false)
	if err != nil {
		return err
	}
	if n != size || sum != contentHash {
		return damaged("an original doesn't match its content hash")
	}
	r.digest.add(contentHash, n)
	r.restored++
	r.written += n
	return nil
}

func (r *restoreRun) writeCatalog(size int64) error {
	sum, n, err := r.writeFile(filepath.Join(r.dir, catalogName), true)
	if err != nil {
		return err
	}
	if n != size {
		return damaged("the catalog was cut short")
	}
	r.catalogSHA256, r.catalogSize = sum, n
	r.written += n
	return nil
}

// writeFile copies the current entry to a new file at path and returns its
// SHA-256 and length. O_EXCL refuses a second entry for the same file.
func (r *restoreRun) writeFile(path string, sync bool) (string, int64, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return "", 0, damaged("it holds a file twice")
	}
	if err != nil {
		return "", 0, fmt.Errorf("create a restored file: %w", withoutPath(err))
	}
	sum := sha256.New()
	n, err := io.Copy(file, io.TeeReader(r.reader, sum))
	if err == nil && sync {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		if r.stream.err != nil || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, tar.ErrHeader) {
			return "", 0, r.readError()
		}
		return "", 0, fmt.Errorf("write a restored file: %w", withoutPath(err))
	}
	if closeErr != nil {
		return "", 0, fmt.Errorf("write a restored file: %w", withoutPath(closeErr))
	}
	return hex.EncodeToString(sum.Sum(nil)), n, nil
}

// verify checks the completion record against what was unpacked and the
// restored catalog.
func (r *restoreRun) verify(ctx context.Context, headerJSON []byte, sealed completion) error {
	headerSum := sha256.Sum256(headerJSON)
	switch {
	case sealed.HeaderSHA256 != hex.EncodeToString(headerSum[:]):
		return damaged("the header doesn't match the completion record")
	case sealed.CatalogSHA256 != r.catalogSHA256 || sealed.CatalogSize != r.catalogSize:
		return damaged("the catalog doesn't match the completion record")
	case sealed.OriginalsIncluded != r.restored || sealed.OriginalsDigest != r.digest.sum():
		return damaged("the originals don't match the completion record")
	case sealed.OriginalsOmitted != sealed.OmittedByReason.Total():
		return damaged("the omitted originals don't add up")
	case sealed.MessagesInCatalog != sealed.OriginalsIncluded+sealed.OriginalsOmitted:
		return damaged("the message count doesn't add up")
	}
	db, _, err := sqlitedb.OpenReadOnly(ctx, filepath.Join(r.dir, catalogName))
	if err != nil {
		return catalogError(err)
	}
	// Reading only, so closing it can't lose anything.
	defer db.Close()
	var messages int64
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM message").Scan(&messages); err != nil {
		return catalogError(err)
	}
	if messages != sealed.MessagesInCatalog {
		return damaged("the catalog doesn't hold the messages the completion record counts")
	}
	return ctx.Err()
}

// catalogError keeps an error reading the restored catalog, such as a
// cancellation, and calls it damage only when SQLite found the file broken.
func catalogError(err error) error {
	if sqlitedb.IsDamaged(err) {
		return damaged("the catalog can't be read")
	}
	return fmt.Errorf("read the restored catalog: %w", err)
}

// finish makes everything durable, then removes the marker and makes that
// durable too.
func finish(dir string) error {
	if err := syncTree(dir); err != nil {
		return fmt.Errorf("make the restored files durable: %w", withoutPath(err))
	}
	if err := fault.At("restore-before-unmark"); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, archive.RestoreInProgressFile)); err != nil {
		return fmt.Errorf("remove the unfinished restore's marker: %w", withoutPath(err))
	}
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("make the restored directory durable: %w", withoutPath(err))
	}
	return fault.At("restore-after-unmark")
}

// withoutPath drops the path from a file system error, because a restored
// file's path holds its content hash.
func withoutPath(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return fmt.Errorf("%s: %w", pathErr.Op, pathErr.Err)
	}
	return err
}

// tarStream counts the bytes the tar reader takes and keeps the input's own
// error. Go's tar reader reports io.EOF, the archive's end, for a stream that
// ends inside the padding after an entry's data, which only a cut backup
// does. A stream that ends where a header would start counts as the end, as
// GNU tar and libarchive accept.
type tarStream struct {
	r      io.Reader
	offset int64
	ended  bool
	err    error
}

const tarBlockSize = 512

func (s *tarStream) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	s.offset += int64(n)
	if errors.Is(err, io.EOF) {
		s.ended = true
	} else if err != nil {
		s.err = err
	}
	return n, err
}

// errorOr returns the input's own error, or otherwise if it had none.
func (s *tarStream) errorOr(otherwise error) error {
	if s.err != nil {
		return fmt.Errorf("read the backup: %w", s.err)
	}
	return otherwise
}

// cutInBlock reports whether the stream ended partway through a tar block.
func (s *tarStream) cutInBlock() bool {
	return s.ended && s.offset%tarBlockSize != 0
}
