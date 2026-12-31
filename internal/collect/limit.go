package collect

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

const (
	// googleDailyBytes is the most that a sync downloads from one Google
	// mailbox in 24 hours. Google suspends an account above 2,500 MB for up to
	// a day, so the owner couldn't sign in either. The rest is for the owner's
	// other mail programs, which count toward the same limit.
	googleDailyBytes = 2_000_000_000
	// limitHours is how many whole hours count beside the current one. An
	// hour's last byte is a day old only once that many have passed after it.
	limitHours = 24
)

// limitReachedError ends a sync before it downloads more than the mail server
// allows in a day. The next one goes on at resumeAt.
type limitReachedError struct{ resumeAt time.Time }

func (e *limitReachedError) Error() string { return "the daily download limit is reached" }

// allowance is what a mailbox may still download. Nil means no limit.
type allowance struct {
	limit int64
	// hours holds the bytes downloaded in each hour since the Unix epoch.
	hours map[int64]int64
}

func hourOf(at time.Time) int64 { return at.Unix() / 3600 }

// check returns a *limitReachedError when size more bytes would pass the
// limit. The error names the first hour in which they fit. A message larger
// than the limit fits once nothing else counts.
func (a *allowance) check(now time.Time, size int64) error {
	if a == nil {
		return nil
	}
	current := hourOf(now)
	maps.DeleteFunc(a.hours, func(hour, _ int64) bool { return hour < current-limitHours })
	var used int64
	for _, bytes := range a.hours {
		used += bytes
	}
	if used == 0 || used+size <= a.limit {
		return nil
	}
	resume := current
	for _, hour := range slices.Sorted(maps.Keys(a.hours)) {
		used -= a.hours[hour]
		resume = hour + limitHours + 1
		if used+size <= a.limit {
			break
		}
	}
	return &limitReachedError{resumeAt: time.Unix(resume*3600, 0)}
}

// loadAllowance returns what the source's mailbox may still download. It
// counts earlier sources of the same mailbox too, so adding a mailbox again
// doesn't start a new day. A source that already waits for its next day gets a
// *limitReachedError, so nothing connects before then.
func (c *Collector) loadAllowance(ctx context.Context, sourceID int64, box mailbox) (*allowance, error) {
	if box.host != c.deps.Google.IMAPHost {
		return nil, nil
	}
	now := c.deps.Now()
	first := hourOf(now) - limitHours
	allowed := &allowance{limit: c.cfg.googleDailyBytes, hours: map[int64]int64{}}
	var resumeAt sql.NullInt64
	err := sqlitedb.InTx(ctx, c.deps.DB.Reader, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT resume_at FROM imap_source WHERE id = ?", sourceID).Scan(&resumeAt); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `
SELECT d.hour, SUM(d.bytes)
FROM imap_source this
JOIN imap_source s ON s.host = this.host AND s.user_key = this.user_key
JOIN imap_download d ON d.source_id = s.id
WHERE this.id = ? AND d.hour BETWEEN ? AND ?
GROUP BY d.hour`, sourceID, first, hourOf(now))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var hour, bytes int64
			if err := rows.Scan(&hour, &bytes); err != nil {
				return err
			}
			allowed.hours[hour] = bytes
		}
		return rows.Err()
	})
	if err != nil {
		return nil, catalogFailure(fmt.Errorf("read source %d's downloads: %w", sourceID, err))
	}
	// Without a download that still counts, the clock was set back, and the
	// time to go on is wrong.
	if resume := time.UnixMilli(resumeAt.Int64); resumeAt.Valid && now.Before(resume) && len(allowed.hours) > 0 {
		return nil, &limitReachedError{resumeAt: resume}
	}
	return allowed, nil
}

// countDownload adds bytes to what the source downloaded in this hour.
func (c *Collector) countDownload(ctx context.Context, allowed *allowance, sourceID, bytes int64) error {
	if allowed == nil || bytes <= 0 {
		return nil
	}
	hour := hourOf(c.deps.Now())
	_, counted := allowed.hours[hour]
	allowed.hours[hour] += bytes
	err := sqlitedb.InTx(context.WithoutCancel(ctx), c.deps.DB.Writer, func(tx *sql.Tx) error {
		if !counted {
			if _, err := tx.Exec("DELETE FROM imap_download WHERE source_id = ? AND hour < ?", sourceID, hour-limitHours); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`
INSERT INTO imap_download (source_id, hour, bytes) VALUES (?, ?, ?)
ON CONFLICT (source_id, hour) DO UPDATE SET bytes = bytes + excluded.bytes`, sourceID, hour, bytes)
		return err
	})
	if err != nil {
		return catalogFailure(fmt.Errorf("count source %d's download: %w", sourceID, err))
	}
	return nil
}

// recordLimit records that the source stopped at the daily limit until
// resumeAt. Signing in and downloading worked, so earlier failures are over.
func (c *Collector) recordLimit(ctx context.Context, sourceID int64, resumeAt time.Time) error {
	_, err := c.deps.DB.Writer.ExecContext(ctx, `
UPDATE imap_source SET failed_attempts = 0, failing_since = NULL, last_failure_category = NULL,
       last_failure_at = NULL, last_server_reply = NULL, resume_at = ?
WHERE id = ?`, resumeAt.UnixMilli(), sourceID)
	if err != nil {
		return fmt.Errorf("record source %d's daily limit: %w", sourceID, err)
	}
	return nil
}
