package backup

import (
	"archive/tar"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/buildinfo"
	"github.com/maltehedderich/mailarkiv/internal/fault"
)

var (
	// ErrNoArchive refuses a data directory that doesn't exist, isn't a
	// directory, or holds no catalog.
	ErrNoArchive = errors.New("the data directory holds no archive")
	// ErrOutputExists refuses an output path where anything exists, even a
	// dangling symbolic link.
	ErrOutputExists = errors.New("the backup output path already exists")
	// ErrOutputInsideDataDir refuses an output path inside the data
	// directory, where a backup would back up itself or be removed with it.
	ErrOutputInsideDataDir = errors.New("the backup file can't be inside the data directory")
	// ErrOutputParentMissing refuses an output path whose directory doesn't
	// exist.
	ErrOutputParentMissing = errors.New("the backup output's directory doesn't exist")
)

// OmittedReason says why an original isn't in a backup. The set is closed.
type OmittedReason struct{ name string }

var (
	// OmittedMissing is an original whose file is gone.
	OmittedMissing = OmittedReason{"missing"}
	// OmittedDamaged is an original that isn't the bytes it was captured as,
	// or that can't be read.
	OmittedDamaged = OmittedReason{"damaged"}
	// OmittedDeletedDuringBackup is an original whose message was deleted
	// after the backup's snapshot.
	OmittedDeletedDuringBackup = OmittedReason{"deleted_during_backup"}
)

func (r OmittedReason) String() string { return r.name }

// OmittedOriginal names an original a backup left out.
type OmittedOriginal struct {
	MessageID   int64
	ContentHash string
	Reason      OmittedReason
}

// maxOmittedListed caps the omitted originals a Result names.
const maxOmittedListed = 1000

// Progress is how far a backup has got.
type Progress struct {
	MessagesInCatalog int64
	OriginalsIncluded int64
	OriginalsOmitted  int64
	BytesWritten      int64
}

// Options configure Run.
type Options struct {
	DataDir string
	// Open returns where the backup goes. Run calls it once the snapshot is
	// taken, so a refused data directory creates no output.
	Open func() (io.Writer, error)
	// Progress is called about every ten seconds.
	Progress func(Progress)
	Now      func() time.Time

	// afterSnapshot runs between the snapshot and the first original, so
	// tests can change the archive there.
	afterSnapshot func()
}

// Result describes a finished backup.
type Result struct {
	MessagesInCatalog int64
	OriginalsIncluded int64
	Omitted           OmittedCounts
	// OmittedOriginals names the first 1,000 omitted originals.
	OmittedOriginals []OmittedOriginal
	BytesWritten     int64
	Duration         time.Duration
}

const (
	progressInterval = 10 * time.Second
	// smallOriginal is the largest original read once into memory. A larger
	// one is checked, then copied while it's checked again.
	smallOriginal = 256 << 10
	outputBuffer  = 256 << 10
)

// CheckDataDir refuses a data directory that a backup can't read: one that
// doesn't exist, belongs to another user, holds an unfinished restore, or
// holds no catalog. It changes nothing.
func CheckDataDir(dataDir string) error {
	info, err := os.Stat(dataDir)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.IsDir()) {
		return ErrNoArchive
	}
	if err != nil {
		return fmt.Errorf("read the data directory: %w", err)
	}
	if err := checkOwner(info); err != nil {
		return err
	}
	if err := archive.CheckNotRestoring(dataDir); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dataDir, "catalog.db")); errors.Is(err, fs.ErrNotExist) {
		return ErrNoArchive
	} else if err != nil {
		return fmt.Errorf("read the catalog: %w", err)
	}
	return nil
}

// CheckOutput refuses an output path inside dataDir, in a directory that
// doesn't exist, or where anything already exists.
func CheckOutput(dataDir, path string) error {
	inside, err := insideDir(dataDir, path)
	if err != nil {
		return err
	}
	if inside {
		return ErrOutputInsideDataDir
	}
	parent, err := os.Stat(filepath.Dir(path))
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !parent.IsDir()) {
		return ErrOutputParentMissing
	}
	if err != nil {
		return fmt.Errorf("read the output's directory: %w", err)
	}
	if _, err := os.Lstat(path); err == nil {
		return ErrOutputExists
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read the output path: %w", err)
	}
	return nil
}

// Run writes a backup of the archive in opts.DataDir to the writer Open
// returns. It reads a consistent snapshot of the catalog, so a server can
// keep running. An original that can't be backed up as it was captured is
// left out and named in the Result. Run removes its temp files however it
// ends; on an error, the output holds no completion record.
func Run(ctx context.Context, opts Options) (Result, error) {
	started := opts.Now()
	if err := CheckDataDir(opts.DataDir); err != nil {
		return Result{}, err
	}
	dataDir, err := filepath.Abs(opts.DataDir)
	if err != nil {
		return Result{}, err
	}
	snap, err := takeSnapshot(ctx, filepath.Join(dataDir, "catalog.db"), filepath.Join(dataDir, "tmp"))
	if err != nil {
		return Result{}, err
	}
	run := &backupRun{opts: opts, dataDir: dataDir, snap: snap, created: opts.Now(), lastProgress: started}
	result, err := run.write(ctx)
	if closeErr := snap.close(); err == nil && closeErr != nil {
		err = fmt.Errorf("remove the catalog copy: %w", closeErr)
	}
	if err != nil {
		return Result{}, err
	}
	result.Duration = opts.Now().Sub(started)
	return result, nil
}

type backupRun struct {
	opts    Options
	dataDir string
	snap    *snapshot
	created time.Time

	out          *countingWriter
	tar          *tar.Writer
	result       Result
	digest       originalsDigest
	buffer       []byte
	lastProgress time.Time
}

func (r *backupRun) write(ctx context.Context) (Result, error) {
	if r.opts.afterSnapshot != nil {
		r.opts.afterSnapshot()
	}
	if err := r.snap.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM message").Scan(&r.result.MessagesInCatalog); err != nil {
		return Result{}, fmt.Errorf("count the catalog's messages: %w", err)
	}
	output, err := r.opts.Open()
	if err != nil {
		return Result{}, err
	}
	if err := fault.At("backup-after-snapshot"); err != nil {
		return Result{}, err
	}
	r.out = &countingWriter{w: newStoppableWriter(ctx, output)}
	buffered := bufio.NewWriterSize(r.out, outputBuffer)
	r.tar = tar.NewWriter(buffered)
	r.digest = newOriginalsDigest()

	headerJSON, err := encodeRecord(header{
		Format:               FormatName,
		FormatVersion:        FormatVersion,
		MailArkivVersion:     buildinfo.Version(),
		CatalogSchemaVersion: r.snap.version,
		CreatedAt:            timestamp{r.created},
	})
	if err != nil {
		return Result{}, err
	}
	if err := r.writeEntry(headerName, headerJSON); err != nil {
		return Result{}, err
	}
	if err := r.writeOriginals(ctx); err != nil {
		return Result{}, err
	}
	catalogSHA256, catalogSize, err := r.writeCatalog(ctx)
	if err != nil {
		return Result{}, err
	}
	if err := fault.At("backup-before-completion"); err != nil {
		return Result{}, err
	}
	headerSum := sha256.Sum256(headerJSON)
	completionJSON, err := encodeRecord(completion{
		Format:            FormatName,
		FormatVersion:     FormatVersion,
		MailArkivVersion:  buildinfo.Version(),
		CompletedAt:       timestamp{r.opts.Now()},
		HeaderSHA256:      hex.EncodeToString(headerSum[:]),
		CatalogSHA256:     catalogSHA256,
		CatalogSize:       catalogSize,
		MessagesInCatalog: r.result.MessagesInCatalog,
		OriginalsIncluded: r.result.OriginalsIncluded,
		OriginalsOmitted:  r.result.Omitted.Total(),
		OmittedByReason:   r.result.Omitted,
		OriginalsDigest:   r.digest.sum(),
	})
	if err != nil {
		return Result{}, err
	}
	if err := r.writeEntry(completionName, completionJSON); err != nil {
		return Result{}, err
	}
	if err := r.tar.Close(); err != nil {
		return Result{}, err
	}
	if err := buffered.Flush(); err != nil {
		return Result{}, err
	}
	r.result.BytesWritten = r.out.n
	return r.result, nil
}

func (r *backupRun) writeEntry(name string, body []byte) error {
	if err := r.tar.WriteHeader(entryHeader(name, int64(len(body)), r.opts.Now())); err != nil {
		return err
	}
	_, err := r.tar.Write(body)
	return err
}

// writeOriginals writes every original the snapshot lists, by content hash.
func (r *backupRun) writeOriginals(ctx context.Context) error {
	rows, err := r.snap.db.QueryContext(ctx, "SELECT id, content_hash, size FROM message ORDER BY content_hash")
	if err != nil {
		return fmt.Errorf("list the catalog's messages: %w", err)
	}
	// Reading only, so closing can't lose anything.
	defer rows.Close()
	for rows.Next() {
		var id, size int64
		var contentHash string
		if err := rows.Scan(&id, &contentHash, &size); err != nil {
			return fmt.Errorf("list the catalog's messages: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := r.writeOriginal(ctx, id, contentHash, size); err != nil {
			return err
		}
		r.reportProgress()
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("list the catalog's messages: %w", err)
	}
	return nil
}

func (r *backupRun) reportProgress() {
	if r.opts.Progress == nil {
		return
	}
	now := r.opts.Now()
	if now.Sub(r.lastProgress) < progressInterval {
		return
	}
	r.lastProgress = now
	r.opts.Progress(Progress{
		MessagesInCatalog: r.result.MessagesInCatalog,
		OriginalsIncluded: r.result.OriginalsIncluded,
		OriginalsOmitted:  r.result.Omitted.Total(),
		BytesWritten:      r.out.n,
	})
}

// writeOriginal writes one original, or records why it's left out. Only a
// failure to write the backup is returned.
func (r *backupRun) writeOriginal(ctx context.Context, id int64, contentHash string, size int64) error {
	if !validHash.MatchString(contentHash) {
		r.omit(id, contentHash, OmittedDamaged)
		return nil
	}
	path := filepath.Join(r.dataDir, "blobs", contentHash[0:2], contentHash[2:4], contentHash)
	// O_NONBLOCK keeps a FIFO in its place from blocking the open.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		r.omit(id, contentHash, r.missingReason(ctx, id))
		return nil
	}
	if err != nil {
		r.omit(id, contentHash, OmittedDamaged)
		return nil
	}
	// Opened for reading only, so closing it can't lose anything.
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != size {
		r.omit(id, contentHash, OmittedDamaged)
		return nil
	}

	if size <= smallOriginal {
		if cap(r.buffer) < int(size) {
			r.buffer = make([]byte, smallOriginal)
		}
		body := r.buffer[:size]
		if _, err := io.ReadFull(file, body); err != nil || !matches(sha256.New(), body, contentHash) {
			r.omit(id, contentHash, OmittedDamaged)
			return nil
		}
		if err := fault.At("backup-blob-write"); err != nil {
			return err
		}
		if err := r.tar.WriteHeader(entryHeader(blobEntryName(contentHash), size, r.opts.Now())); err != nil {
			return err
		}
		if _, err := r.tar.Write(body); err != nil {
			return err
		}
		r.included(contentHash, size)
		return nil
	}

	first := sha256.New()
	if n, err := io.Copy(first, io.LimitReader(file, size)); err != nil || n != size || hex.EncodeToString(first.Sum(nil)) != contentHash {
		r.omit(id, contentHash, OmittedDamaged)
		return nil
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		r.omit(id, contentHash, OmittedDamaged)
		return nil
	}
	if err := fault.At("backup-blob-write"); err != nil {
		return err
	}
	if err := r.tar.WriteHeader(entryHeader(blobEntryName(contentHash), size, r.opts.Now())); err != nil {
		return err
	}
	// The header is written, so a change from here on can't be left out:
	// it fails the backup.
	second := sha256.New()
	n, err := io.Copy(r.tar, io.TeeReader(io.LimitReader(file, size), second))
	if err != nil {
		return err
	}
	if n != size || hex.EncodeToString(second.Sum(nil)) != contentHash {
		return fmt.Errorf("message %d's original changed while it was backed up", id)
	}
	r.included(contentHash, size)
	return nil
}

func matches(h hash.Hash, body []byte, contentHash string) bool {
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil)) == contentHash
}

func (r *backupRun) included(contentHash string, size int64) {
	r.digest.add(contentHash, size)
	r.result.OriginalsIncluded++
}

func (r *backupRun) omit(id int64, contentHash string, reason OmittedReason) {
	switch reason {
	case OmittedMissing:
		r.result.Omitted.Missing++
	case OmittedDamaged:
		r.result.Omitted.Damaged++
	case OmittedDeletedDuringBackup:
		r.result.Omitted.DeletedDuringBackup++
	}
	if len(r.result.OmittedOriginals) < maxOmittedListed {
		r.result.OmittedOriginals = append(r.result.OmittedOriginals, OmittedOriginal{id, contentHash, reason})
	}
}

// missingReason tells a message deleted since the snapshot from one whose
// original was already gone. Without a live catalog, or when it can't be
// read, the original counts as missing.
func (r *backupRun) missingReason(ctx context.Context, id int64) OmittedReason {
	if r.snap.live == nil {
		return OmittedMissing
	}
	var exists bool
	err := r.snap.live.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM message WHERE id = ?)", id).Scan(&exists)
	if err == nil && !exists {
		return OmittedDeletedDuringBackup
	}
	return OmittedMissing
}

// writeCatalog writes the stripped catalog copy and returns its SHA-256 and
// size.
func (r *backupRun) writeCatalog(ctx context.Context) (string, int64, error) {
	if err := r.snap.closeCopy(); err != nil {
		return "", 0, fmt.Errorf("close the catalog copy: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	file, err := os.Open(r.snap.path)
	if err != nil {
		return "", 0, fmt.Errorf("open the catalog copy: %w", err)
	}
	// Opened for reading only, so closing it can't lose anything.
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", 0, fmt.Errorf("read the catalog copy: %w", err)
	}
	if err := r.tar.WriteHeader(entryHeader(catalogName, info.Size(), r.opts.Now())); err != nil {
		return "", 0, err
	}
	sum := sha256.New()
	n, err := io.Copy(r.tar, io.TeeReader(file, sum))
	if err != nil {
		return "", 0, err
	}
	if n != info.Size() {
		return "", 0, errors.New("the catalog copy changed while it was backed up")
	}
	return hex.EncodeToString(sum.Sum(nil)), n, nil
}

// countingWriter counts the bytes written through it.
type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// stoppableWriter returns from a write when ctx ends, even if the write
// itself blocks, as on a pipe nobody reads. Then the backup can remove its
// temp files and stop. The blocked write finishes or fails in the
// background, and nothing is written after it.
type stoppableWriter struct {
	ctx     context.Context
	w       io.Writer
	results chan writeResult
	stopped error
}

type writeResult struct {
	n   int
	err error
}

func newStoppableWriter(ctx context.Context, w io.Writer) *stoppableWriter {
	return &stoppableWriter{ctx: ctx, w: w, results: make(chan writeResult, 1)}
}

func (s *stoppableWriter) Write(p []byte) (int, error) {
	if s.stopped != nil {
		return 0, s.stopped
	}
	if err := s.ctx.Err(); err != nil {
		s.stopped = err
		return 0, err
	}
	// Nothing is written after a failed write, so the bytes in p stay as they
	// are while a write left running in the background uses them.
	go func() {
		n, err := s.w.Write(p)
		s.results <- writeResult{n, err}
	}()
	select {
	case result := <-s.results:
		return result.n, result.err
	case <-s.ctx.Done():
		s.stopped = s.ctx.Err()
		return 0, s.stopped
	}
}
