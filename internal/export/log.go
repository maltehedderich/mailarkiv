package export

import (
	"context"
	"log/slog"

	"github.com/maltehedderich/mailarkiv/internal/archive"
)

// Every export logs one line when it starts and one when it ends. Both hold
// only internal IDs, counts, and closed words: never an address, a name, a
// subject, a file name, or search words.

func (m *Module) logStarted(ctx context.Context, e *Export) {
	m.config.Logger.LogAttrs(ctx, slog.LevelInfo, "export started",
		slog.String("export_id", e.ID),
		slog.Int64("account_id", e.AccountID),
		slog.Int("selected", e.selected),
	)
}

// logEnded writes the end line from the record as it ended.
func (m *Module) logEnded(e *Export, view View) {
	reason := ""
	if view.Reason != nil {
		reason = view.Reason.String()
	}
	ids := make([]int64, len(view.LeftOut))
	for i, message := range view.LeftOut {
		ids[i] = message.MessageID
	}
	m.config.Logger.LogAttrs(context.Background(), slog.LevelInfo, "export ended",
		slog.String("export_id", e.ID),
		slog.Int64("account_id", e.AccountID),
		slog.Int("selected", view.Selected),
		slog.Int("exported", view.Exported),
		slog.Int("left_out", len(view.LeftOut)),
		slog.Int64("bytes_sent", view.BytesSent),
		slog.String("outcome", view.State.String()),
		slog.String("reason", reason),
		slog.Any("left_out_ids", ids),
	)
}

// logRefused logs both lines for a selection whose originals failed the
// check before the download. No record is kept, so the ID names only these
// two lines.
func (m *Module) logRefused(ctx context.Context, accountID int64, selected int, unavailable []archive.Unavailable) {
	id := newID()
	ids := make([]int64, len(unavailable))
	for i, message := range unavailable {
		ids[i] = message.MessageID
	}
	m.config.Logger.LogAttrs(ctx, slog.LevelInfo, "export started",
		slog.String("export_id", id),
		slog.Int64("account_id", accountID),
		slog.Int("selected", selected),
	)
	m.config.Logger.LogAttrs(ctx, slog.LevelInfo, "export ended",
		slog.String("export_id", id),
		slog.Int64("account_id", accountID),
		slog.Int("selected", selected),
		slog.Int("exported", 0),
		slog.Int("left_out", len(ids)),
		slog.Int64("bytes_sent", 0),
		slog.String("outcome", NotStarted.String()),
		slog.String("reason", "originals_unavailable"),
		slog.Any("left_out_ids", ids),
	)
}
