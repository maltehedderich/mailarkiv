package export

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/fault"
)

// Conn is the connection a file goes out on: web's response and its
// http.ResponseController.
type Conn interface {
	io.Writer
	Flush() error
	SetWriteDeadline(time.Time) error
}

var (
	errSessionEnded = errors.New("the session that started the export ended")
	errReadFailed   = errors.New("a stored original failed after its check")
	// errEnded refuses a write once the export has its outcome, so a run that
	// Stop ended can't move the write deadline back.
	errEnded = errors.New("the export has ended")
)

// run is one claimed export being sent.
type run struct {
	module *Module
	export *Export
	ctx    context.Context
	out    *progressWriter
	zip    *zipWriter
}

// Send writes a claimed export's file to conn: each original in list order,
// checked against its hash just before it is written, then SHA256SUMS, then
// manifest.json, then the central directory. An original that fails its
// check is left out, and the export goes on. Before each entry the session
// that started the export must still be active.
//
// The export is Sent or Incomplete only once the last byte was written and
// flushed. An error means it stopped and conn holds a cut file, so the caller
// must end the connection rather than finish the answer.
func (m *Module) Send(ctx context.Context, e *Export, conn Conn) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	e.mu.Lock()
	if e.state != Sending || e.conn != nil {
		state := e.state
		e.mu.Unlock()
		return fmt.Errorf("send export %s in state %s: it wasn't claimed, or it ended", e.ID, state)
	}
	e.conn, e.cancel = conn, cancel
	items, history := e.items, e.history
	e.mu.Unlock()

	out := &progressWriter{conn: conn, export: e}
	r := &run{module: m, export: e, ctx: ctx, out: out, zip: newZipWriter(out, e.StartedAt)}
	messages := make([]manifestMessage, len(items))
	for i, item := range items {
		if err := r.beforeEntry(); err != nil {
			return r.stop(err)
		}
		message, err := r.sendOriginal(item, history[i])
		if err != nil {
			return r.stop(err)
		}
		messages[i] = message
	}

	if err := r.beforeEntry(); err != nil {
		return r.stop(err)
	}
	if err := r.zip.addSums(); err != nil {
		return r.stop(err)
	}
	manifest, err := encodeManifest(e.manifest(messages))
	if err != nil {
		return r.stop(fmt.Errorf("encode the manifest: %w", err))
	}
	if err := r.beforeEntry(); err != nil {
		return r.stop(err)
	}
	if err := r.zip.addManifest(manifest, func() error { return fault.At("export-mid-manifest") }); err != nil {
		return r.stop(err)
	}
	if err := r.zip.close(); err != nil {
		return r.stop(err)
	}
	if err := out.flush(); err != nil {
		return r.stop(err)
	}

	e.mu.Lock()
	outcome := Sent
	if len(e.leftOut) > 0 {
		outcome = Incomplete
	}
	e.mu.Unlock()
	if !m.finish(e, Sending, outcome, nil) {
		return fmt.Errorf("export %s ended before its last byte", e.ID)
	}
	return nil
}

// beforeEntry runs before each entry. It first hands the entries so far to
// the connection, so the session check comes after their last byte. A
// session that ended stops the export here, which ends the file at an
// entry's edge.
func (r *run) beforeEntry() error {
	if err := r.zip.flush(); err != nil {
		return err
	}
	// Not before the first entry: a file cut there would be empty, and an
	// empty file is an archive to some tools.
	if r.zip.entries > 0 {
		if err := fault.At("export-before-entry"); err != nil {
			return err
		}
	}
	active, err := r.module.config.Identity.SessionActive(r.ctx, r.export.SessionKey)
	if err != nil {
		return err
	}
	if !active {
		return errSessionEnded
	}
	return nil
}

// sendOriginal checks one original and writes it as the file's next entry,
// or leaves it out when it is missing or doesn't match its hash.
// OpenVerified records the failure event for a message left out.
func (r *run) sendOriginal(item archive.Item, history []historyEntry) (manifestMessage, error) {
	message := manifestMessage{
		SHA256:          item.ContentHash,
		Size:            item.Size,
		MessageID:       item.MessageID,
		FirstArchivedAt: manifestTime(item.FirstArchivedAt),
		History:         history,
	}
	original, err := r.module.config.Archive.OpenVerified(r.ctx, item.MessageID)
	switch {
	case errors.Is(err, archive.ErrOriginalMissing):
		r.export.leaveOut(item.MessageID, OriginalMissing)
		message.Status = "left_out_original_missing"
		return message, nil
	case errors.Is(err, archive.ErrOriginalDamaged):
		r.export.leaveOut(item.MessageID, OriginalDamaged)
		message.Status = "left_out_original_damaged"
		return message, nil
	case err != nil:
		return message, fmt.Errorf("check message %d: %w", item.MessageID, err)
	}
	// Opened for reading only, so closing it can't lose anything.
	defer original.File.Close()

	err = r.zip.addOriginal(original.ContentHash, original.Size, original.CRC32, originalReader{original.File},
		func() error { return fault.At("export-mid-entry") })
	if err != nil {
		if r.out.err != nil || r.ctx.Err() != nil {
			return message, err
		}
		// The original failed after its check, including one that got
		// shorter. Its entry is cut, so the export can't go on.
		r.module.config.Logger.LogAttrs(r.ctx, slog.LevelError, "read a stored original",
			slog.Int64("message_id", item.MessageID),
			slog.String("error", err.Error()),
		)
		r.module.config.Archive.RecordDamaged(original)
		return message, fmt.Errorf("%w: message %d: %w", errReadFailed, item.MessageID, err)
	}
	// A message counts as exported once its whole entry reached the
	// connection, not while part of it waits in the writer's buffer.
	if err := r.zip.flush(); err != nil {
		return message, err
	}
	path := emlPath(item.ContentHash)
	message.Path = &path
	message.Status = "exported"
	r.export.mu.Lock()
	r.export.done++
	r.export.exported++
	r.export.mu.Unlock()
	return message, nil
}

// originalReader reads a stored original. The faults build can fail a read
// here, the way a failing disk would after the check passed.
type originalReader struct{ file *os.File }

func (r originalReader) Read(p []byte) (int, error) {
	if err := fault.At("export-read"); err != nil {
		return 0, err
	}
	return r.file.Read(p)
}

func (e *Export) leaveOut(id int64, reason LeftOutReason) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.leftOut = append(e.leftOut, LeftOut{MessageID: id, Reason: reason})
	e.done++
}

// stop ends the export as Stopped with the reason cause points to, unless
// Stop ended it first.
func (r *run) stop(cause error) error {
	reason := StopReadFailed
	switch {
	case errors.Is(cause, errSessionEnded):
		reason = StopSessionEnded
		// The entries so far are whole, so the reader gets them all before the
		// connection ends. A failure here shows as the cut it is.
		_ = r.out.flush()
	case errors.Is(r.out.err, os.ErrDeadlineExceeded):
		reason = StopNoProgress
	// A request whose client left has its context cancelled, which can fail
	// a catalog read before any write does.
	case r.out.err != nil || r.ctx.Err() != nil:
		reason = StopTransferBroke
	}
	r.module.finish(r.export, Sending, Stopped, reason)
	return fmt.Errorf("export %s stopped with %s: %w", r.export.ID, reason, cause)
}

func (e *Export) manifest(messages []manifestMessage) manifest {
	e.mu.Lock()
	defer e.mu.Unlock()
	result := "complete"
	if len(e.leftOut) > 0 {
		result = "incomplete"
	}
	return manifest{
		Format:           formatName,
		FormatVersion:    formatVersion,
		MailarkivVersion: mailarkivVersion,
		ExportID:         e.ID,
		StartedAt:        manifestTime(e.StartedAt),
		ExportedBy:       e.AccountEmail,
		Result:           result,
		Counts:           manifestCounts{Selected: e.selected, Exported: e.exported, LeftOut: len(e.leftOut)},
		Messages:         messages,
	}
}

// progressWriter moves the write deadline NoProgress ahead before each write,
// as web's stallWriter does for one original, so an export that keeps moving
// takes as long as it needs and one that stalls ends. The deadline comes from
// the real clock, which governs the network, and not from Config.Now. The
// writer counts the bytes sent and keeps the first write error, so Send can
// tell a broken transfer from a failed read.
type progressWriter struct {
	conn   Conn
	export *Export
	err    error
}

func (w *progressWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	// Under the export's lock, so Stop's deadline can't come between the
	// check and the move.
	w.export.mu.Lock()
	err := errEnded
	if !w.export.state.final() {
		err = w.conn.SetWriteDeadline(time.Now().Add(NoProgress))
	}
	w.export.mu.Unlock()
	if err != nil {
		w.err = err
		return 0, err
	}
	n, err := w.conn.Write(p)
	w.export.mu.Lock()
	w.export.bytesSent += int64(n)
	w.export.mu.Unlock()
	if err != nil {
		w.err = err
	}
	return n, err
}

func (w *progressWriter) flush() error {
	if w.err != nil {
		return w.err
	}
	if err := w.conn.Flush(); err != nil {
		w.err = err
		return err
	}
	return nil
}
