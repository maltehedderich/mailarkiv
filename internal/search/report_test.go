package search

import (
	"testing"

	"github.com/maltehedderich/mailarkiv/internal/archive"
)

// The catalog says how many messages the searched index holds: the readable
// ones up to the active generation's cursor, or up to the building one's
// while no index was complete yet. While search is Unavailable or Needs
// rebuild, the number can't be trusted, so there is none.
func TestReportIndexed(t *testing.T) {
	f := newFixture(t, "")
	// The second message couldn't be read, and the last one waits.
	for i, state := range []archive.ProcessingState{
		archive.Processed, archive.Unreadable, archive.Processed, archive.ProcessedWithProblems, archive.NotProcessed,
	} {
		id := f.importNote(i)
		if state == archive.NotProcessed {
			continue
		}
		result := archive.ProcessingResult{Trusted: true, State: state, ListDate: f.now()}
		if state != archive.Unreadable {
			result.Summary = &archive.Summary{}
		}
		if _, err := f.archive.RecordProcessed(t.Context(), id, result); err != nil {
			t.Fatal(err)
		}
	}

	n := func(count int64) *int64 { return &count }
	for _, tc := range []struct {
		name        string
		search      SearchState
		generations []generationRow
		want        *int64
	}{
		{"up to date", SearchAvailable, []generationRow{{1, roleActive, 4}}, n(3)},
		{"catching up", SearchAvailable, []generationRow{{1, roleActive, 1}}, n(1)},
		{"a rebuild behind the active index", SearchAvailable, []generationRow{{1, roleActive, 3}, {2, roleBuilding, 1}}, n(2)},
		{"the first build", SearchAvailable, []generationRow{{1, roleBuilding, 2}}, n(1)},
		{"no index yet", SearchAvailable, nil, n(0)},
		{"unavailable", SearchUnavailable, []generationRow{{1, roleActive, 4}}, nil},
		{"needs rebuild", SearchNeedsRebuild, []generationRow{{1, roleActive, 4}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := f.db.Writer.Exec("DELETE FROM search_generation"); err != nil {
				t.Fatal(err)
			}
			for _, row := range tc.generations {
				if _, err := f.db.Writer.Exec(
					"INSERT INTO search_generation (id, role, schema_version, cursor, created_at) VALUES (?, ?, 1, ?, 0)",
					row.id, row.role, row.cursor); err != nil {
					t.Fatal(err)
				}
			}
			// The module isn't running, so the state stays as set.
			f.module.state.Search = tc.search

			report, err := f.module.Report(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case (report.Indexed == nil) != (tc.want == nil):
				t.Errorf("Indexed is nil: %t, want %t", report.Indexed == nil, tc.want == nil)
			case tc.want != nil && *report.Indexed != *tc.want:
				t.Errorf("Indexed = %d, want %d", *report.Indexed, *tc.want)
			}
		})
	}
}
