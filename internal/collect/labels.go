package collect

import (
	"context"
	"fmt"
	"strings"
)

// SourceLabel names a source. A removed source keeps its labels.
type SourceLabel struct {
	ID       int64
	Name     string
	Host     string
	UserName string
	Removed  bool
}

// Label names a folder and its source.
type Label struct {
	Folder string
	Source SourceLabel
}

// Labels returns the label of each folder ID that exists, in one query.
func (c *Collector) Labels(ctx context.Context, folderIDs []int64) (map[int64]Label, error) {
	labels := make(map[int64]Label, len(folderIDs))
	if len(folderIDs) == 0 {
		return labels, nil
	}
	args := make([]any, len(folderIDs))
	for i, id := range folderIDs {
		args[i] = id
	}
	rows, err := c.deps.DB.Reader.QueryContext(ctx, `
SELECT f.id, f.name, s.id, s.name, s.host, s.user_name, s.removed_at IS NOT NULL
FROM imap_folder f
JOIN imap_source s ON s.id = f.source_id
WHERE f.id IN (?`+strings.Repeat(", ?", len(folderIDs)-1)+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("read folder labels: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var label Label
		if err := rows.Scan(&id, &label.Folder, &label.Source.ID, &label.Source.Name, &label.Source.Host,
			&label.Source.UserName, &label.Source.Removed); err != nil {
			return nil, fmt.Errorf("read folder labels: %w", err)
		}
		labels[id] = label
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read folder labels: %w", err)
	}
	return labels, nil
}

// SourceLabels returns the label of each source ID that exists, removed or
// not, in one query.
func (c *Collector) SourceLabels(ctx context.Context, sourceIDs []int64) (map[int64]SourceLabel, error) {
	labels := make(map[int64]SourceLabel, len(sourceIDs))
	if len(sourceIDs) == 0 {
		return labels, nil
	}
	args := make([]any, len(sourceIDs))
	for i, id := range sourceIDs {
		args[i] = id
	}
	rows, err := c.deps.DB.Reader.QueryContext(ctx,
		"SELECT id, name, host, user_name, removed_at IS NOT NULL FROM imap_source WHERE id IN (?"+strings.Repeat(", ?", len(sourceIDs)-1)+")", args...)
	if err != nil {
		return nil, fmt.Errorf("read source labels: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var label SourceLabel
		if err := rows.Scan(&label.ID, &label.Name, &label.Host, &label.UserName, &label.Removed); err != nil {
			return nil, fmt.Errorf("read source labels: %w", err)
		}
		labels[label.ID] = label
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read source labels: %w", err)
	}
	return labels, nil
}
