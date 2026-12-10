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
)

// Conn is the connection a file goes out on: web's response and its
// http.ResponseController.
type Conn interface {
	io.Writer
	Flush() error
	SetWriteDeadline(time.Time) error
}

// Send writes a claimed export's file to conn: each original in list order,
// checked against its hash just before it is written, then SHA256SUMS, then
// manifest.json, then the central directory. The export is Sent only once the
// last byte was written and flushed. An error means it stopped and conn holds
// a cut file, so the caller must end the connection rather than finish the
// answer.
func (m *Module) Send(ctx context.Context, e *Export, conn Conn) error {
	e.mu.Lock()
	items, history, state := e.items, e.history, e.state
	e.mu.Unlock()
	if state != Sending {
		return fmt.Errorf("send export %s in state %s: it wasn't claimed", e.ID, state)
	}

	out := &progressWriter{conn: conn, export: e}
	z := newZipWriter(out, e.StartedAt)
	messages := make([]manifestMessage, 0, len(items))
	for i, item := range items {
		if err := m.sendOriginal(ctx, z, out, item); err != nil {
			return m.stop(ctx, e, out, err)
		}
		messages = append(messages, exportedMessage(item, history[i]))
		e.mu.Lock()
		e.done++
		e.exported++
		e.mu.Unlock()
	}

	manifest, err := encodeManifest(e.manifest(messages))
	if err != nil {
		return m.stop(ctx, e, out, fmt.Errorf("encode the manifest: %w", err))
	}
	if err := z.finish(manifest); err != nil {
		return m.stop(ctx, e, out, err)
	}
	if err := out.flush(); err != nil {
		return m.stop(ctx, e, out, err)
	}
	e.end(Sent, nil)
	return nil
}

// sendOriginal checks one original and writes it as the file's next entry.
func (m *Module) sendOriginal(ctx context.Context, z *zipWriter, out *progressWriter, item archive.Item) error {
	original, err := m.config.Archive.OpenVerified(ctx, item.MessageID)
	if err != nil {
		return fmt.Errorf("check message %d: %w", item.MessageID, err)
	}
	// Opened for reading only, so closing it can't lose anything.
	defer original.File.Close()

	err = z.addOriginal(original.ContentHash, original.Size, original.CRC32, original.File)
	if err != nil && out.err == nil && ctx.Err() == nil {
		// The original failed after its check, including one that got shorter.
		m.config.Logger.LogAttrs(ctx, slog.LevelError, "read a stored original",
			slog.Int64("message_id", item.MessageID),
			slog.String("error", err.Error()),
		)
		m.config.Archive.RecordDamaged(original)
	}
	return err
}

// stop ends the export as Stopped with the reason cause points to.
func (m *Module) stop(ctx context.Context, e *Export, out *progressWriter, cause error) error {
	reason := StopReadFailed
	switch {
	case errors.Is(out.err, os.ErrDeadlineExceeded):
		reason = StopNoProgress
	// A request whose client left has its context cancelled, which can fail
	// a catalog read before any write does.
	case out.err != nil || ctx.Err() != nil:
		reason = StopTransferBroke
	}
	e.end(Stopped, reason)
	return fmt.Errorf("export %s stopped with %s: %w", e.ID, reason, cause)
}

// end moves the export to a final state and drops its snapshot and history.
func (e *Export) end(state State, reason Reason) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.state = state
	e.reason = reason
	e.items = nil
	e.history = nil
}

func exportedMessage(item archive.Item, history []historyEntry) manifestMessage {
	path := emlPath(item.ContentHash)
	return manifestMessage{
		Path:            &path,
		SHA256:          item.ContentHash,
		Size:            item.Size,
		MessageID:       item.MessageID,
		FirstArchivedAt: manifestTime(item.FirstArchivedAt),
		Status:          "exported",
		History:         history,
	}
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
	if err := w.conn.SetWriteDeadline(time.Now().Add(NoProgress)); err != nil {
		w.err = fmt.Errorf("set the write deadline: %w", err)
		return 0, w.err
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
	if err := w.conn.Flush(); err != nil {
		w.err = err
		return err
	}
	return nil
}
