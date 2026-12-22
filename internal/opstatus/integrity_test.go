package opstatus

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// testHash is a content hash that sorts by n, as a walk of blobs/ gives them.
func testHash(n int) string { return fmt.Sprintf("%064d", n) }

func missing(id int64) IntegrityFinding {
	return IntegrityFinding{Category: StoredOriginalMissing, MessageID: &id, CapturedAt: &startTime, Size: 10 * id, ContentHash: testHash(int(id))}
}

func damaged(id int64) IntegrityFinding {
	finding := missing(id)
	finding.Category = StoredOriginalDamaged
	return finding
}

func unreferenced(n int) IntegrityFinding {
	return IntegrityFinding{Category: OriginalUnreferenced, Size: int64(n), ContentHash: testHash(n)}
}

// runtimeFailure is what a failed read of a message's original records.
func runtimeFailure(category Category, id int64) FailureEvent {
	hash := testHash(int(id))
	return FailureEvent{Category: category, MessageID: &id, ContentHash: &hash, CapturedAt: &startTime, Size: pointer(10 * id)}
}

// check runs one whole check that finds these.
func (f *fixture) check(t *testing.T, catalogDamaged bool, findings ...IntegrityFinding) {
	t.Helper()
	if _, started := f.status.StartIntegrityCheck(10); !started {
		t.Fatal("the check didn't start")
	}
	for _, finding := range findings {
		f.status.AddIntegrityFinding(finding)
	}
	f.status.FinishIntegrityCheck(catalogDamaged)
}

// listed names the failures and unreferenced originals the screen shows, in
// order.
func (f *fixture) listed() []string {
	names := []string{}
	snapshot := f.status.Snapshot()
	for _, event := range snapshot.Failures {
		name := event.Category.String()
		if event.MessageID != nil {
			name += fmt.Sprint(" ", *event.MessageID)
		}
		if event.Restored {
			name += " restored"
		}
		names = append(names, name)
	}
	for _, original := range snapshot.Unreferenced {
		names = append(names, "unreferenced "+strings.TrimLeft(original.ContentHash, "0"))
	}
	return names
}

func (f *fixture) assertListed(t *testing.T, want ...string) {
	t.Helper()
	if got := f.listed(); !reflect.DeepEqual(got, append([]string{}, want...)) {
		t.Errorf("listed %v, want %v", got, want)
	}
}

func (f *fixture) assertProblemCount(t *testing.T, want int) {
	t.Helper()
	if got := f.status.ProblemCount(); got != want {
		t.Errorf("problem count = %d, want %d", got, want)
	}
}

// assertTotals checks the exact totals of missing, damaged, and unreferenced
// originals.
func (f *fixture) assertTotals(t *testing.T, missing, damaged, unreferenced int) {
	t.Helper()
	snapshot := f.status.Snapshot()
	got := [3]int{snapshot.MissingOriginalTotal, snapshot.DamagedOriginalTotal, snapshot.UnreferencedTotal}
	if want := [3]int{missing, damaged, unreferenced}; got != want {
		t.Errorf("missing, damaged, and unreferenced totals = %v, want %v", got, want)
	}
}

func (f *fixture) assertCounts(t *testing.T, want IntegrityCounts) {
	t.Helper()
	if got := f.status.Snapshot().Integrity.Counts; got != want {
		t.Errorf("the check's counts = %+v, want %+v", got, want)
	}
}

func TestIntegrityWords(t *testing.T) {
	for _, tt := range []struct {
		got  fmt.Stringer
		want string
	}{
		{CatalogDamaged, "catalog_damaged"},
		{OriginalUnreferenced, "unreferenced_original"},
		{IntegrityNotRun, "not_run"},
		{IntegrityRunning, "running"},
		{IntegrityFinished, "finished"},
		{IntegrityStopped, "stopped"},
		{StopCausePermissionDenied, "permission_denied"},
		{StopCauseStorageUnreadable, "storage_unreadable"},
		{StopCauseStorageError, "storage_error"},
	} {
		if tt.got.String() != tt.want {
			t.Errorf("String() = %q, want %q", tt.got.String(), tt.want)
		}
	}
	for _, closed := range []reflect.Type{reflect.TypeFor[IntegrityState](), reflect.TypeFor[IntegrityStopCause]()} {
		for field := range closed.Fields() {
			if field.IsExported() {
				t.Errorf("%s exports the field %s", closed.Name(), field.Name)
			}
		}
	}
}

func TestIntegrityCheckStates(t *testing.T) {
	f := newFixture(t)
	at := func(minutes int) time.Time { return startTime.Add(time.Duration(minutes) * time.Minute) }
	assertCheck := func(want IntegrityCheck) {
		t.Helper()
		if got := f.status.Snapshot().Integrity; !reflect.DeepEqual(got, want) {
			t.Fatalf("the check is %+v, want %+v", got, want)
		}
	}
	assertCheck(IntegrityCheck{State: IntegrityNotRun})

	f.now = at(1)
	check, started := f.status.StartIntegrityCheck(40)
	running := IntegrityCheck{State: IntegrityRunning, StartedAt: pointer(at(1)), Total: 40}
	if !started || !reflect.DeepEqual(check, running) {
		t.Fatalf("StartIntegrityCheck = %+v, %t; want %+v, true", check, started, running)
	}
	assertCheck(running)

	f.status.IntegrityProgress(30, 40)
	running.Checked = 30
	assertCheck(running)
	f.now = at(2)
	if check, started := f.status.StartIntegrityCheck(99); started || !reflect.DeepEqual(check, running) {
		t.Fatalf("a second StartIntegrityCheck = %+v, %t; want the running %+v, false", check, started, running)
	}
	// The archive grew while the check ran.
	f.status.IntegrityProgress(41, 40)
	running.Checked, running.Total = 41, 41
	assertCheck(running)

	f.now = at(3)
	f.status.FinishIntegrityCheck(true)
	assertCheck(IntegrityCheck{State: IntegrityFinished, LastFinishedAt: pointer(at(3)), Counts: IntegrityCounts{CatalogDamaged: 1}})

	f.now = at(4)
	f.status.StartIntegrityCheck(41)
	assertCheck(IntegrityCheck{
		State: IntegrityRunning, StartedAt: pointer(at(4)), Total: 41, LastFinishedAt: pointer(at(3)), Counts: IntegrityCounts{CatalogDamaged: 1},
	})
	f.now = at(5)
	f.status.StopIntegrityCheck(StopCausePermissionDenied)
	assertCheck(IntegrityCheck{
		State: IntegrityStopped, LastFinishedAt: pointer(at(3)), StoppedAt: pointer(at(5)),
		StopCause: StopCausePermissionDenied, Counts: IntegrityCounts{CatalogDamaged: 1},
	})

	f.now = at(6)
	if _, started := f.status.StartIntegrityCheck(41); !started {
		t.Fatal("no check starts after a stopped one")
	}
	assertCheck(IntegrityCheck{
		State: IntegrityRunning, StartedAt: pointer(at(6)), Total: 41, LastFinishedAt: pointer(at(3)), Counts: IntegrityCounts{CatalogDamaged: 1},
	})
}

// A finished check replaces what recovery, failed reads, and the check before
// it found. Until then, all of that stays.
func TestFinishedCheckReplacesEarlierFindings(t *testing.T) {
	f := newFixture(t)
	f.status.AddUnreferenced(UnreferencedOriginal{ContentHash: testHash(1), Size: 1})
	f.status.AddUnreferenced(UnreferencedOriginal{ContentHash: testHash(2), Size: 2})
	f.status.RecordFailure(FailureEvent{Category: StorageFull})
	f.status.RecordFailure(runtimeFailure(StoredOriginalDamaged, 7))
	before := []string{"storage_full", "stored_original_damaged 7", "unreferenced 1", "unreferenced 2"}
	f.assertListed(t, before...)

	f.now = later
	f.status.StartIntegrityCheck(10)
	f.status.AddIntegrityFinding(unreferenced(2))
	f.status.AddIntegrityFinding(damaged(5))
	f.status.AddIntegrityFinding(missing(6))
	f.assertListed(t, before...)
	f.assertProblemCount(t, 4)

	f.status.FinishIntegrityCheck(true)
	f.assertListed(t, "storage_full", "catalog_damaged", "stored_original_missing 6", "stored_original_damaged 5", "unreferenced 2")
	f.assertProblemCount(t, 5)
	f.assertTotals(t, 1, 1, 1)
	f.assertCounts(t, IntegrityCounts{MissingOriginal: 1, DamagedOriginal: 1, UnreferencedOriginal: 1, CatalogDamaged: 1})
	want := FailureEvent{
		At: later, LastAt: later, Repeats: 1, Category: StoredOriginalMissing,
		MessageID: pointer(int64(6)), ContentHash: pointer(testHash(6)), CapturedAt: &startTime, Size: pointer(int64(60)),
	}
	if got := f.status.Snapshot().Failures[2]; !reflect.DeepEqual(got, want) {
		t.Errorf("the finding is %+v, want %+v", got, want)
	}

	// A stopped check publishes nothing.
	f.status.StartIntegrityCheck(10)
	f.status.AddIntegrityFinding(missing(8))
	f.status.StopIntegrityCheck(StopCauseStorageError)
	f.assertProblemCount(t, 5)

	f.check(t, false)
	f.assertListed(t, "storage_full")
	f.assertProblemCount(t, 1)
	f.assertTotals(t, 0, 0, 0)
	f.assertCounts(t, IntegrityCounts{})
}

// A check that a damaged catalog ended early after message 10 replaces the
// findings up to there. The ones after it stay, each with its own time, unless
// something resolved them meanwhile.
func TestCheckEndedEarlyKeepsTheFindingsAfter(t *testing.T) {
	f := newFixture(t)
	f.check(t, false,
		missing(9), damaged(10), missing(11), damaged(12), missing(13), damaged(14), missing(15), damaged(16))

	f.now = later
	f.status.StartIntegrityCheck(20)
	f.status.AddIntegrityFinding(damaged(9))
	f.status.ResolveDeletedMessages([]int64{13})
	f.status.ResolveRestoredOriginal(14, testHash(14), false)
	f.status.RecordFailure(runtimeFailure(StoredOriginalDamaged, 11))
	f.status.KeepFindingsAfter(10)
	f.status.ResolveDeletedMessages([]int64{15})
	f.status.ResolveRestoredOriginal(16, testHash(16), false)
	f.status.FinishIntegrityCheck(true)

	f.assertListed(t, "catalog_damaged", "stored_original_damaged 9", "stored_original_damaged 11", "stored_original_damaged 12")
	f.assertTotals(t, 0, 3, 0)
	f.assertCounts(t, IntegrityCounts{DamagedOriginal: 3, CatalogDamaged: 1})
	failures := f.status.Snapshot().Failures
	if got := failures[len(failures)-1].At; !got.Equal(startTime) {
		t.Errorf("the finding of the check before is from %s, want %s", got, startTime)
	}

	// A check that got through the catalog replaces them all.
	f.check(t, false)
	f.assertListed(t)
	f.assertTotals(t, 0, 0, 0)
}

// The findings that stay count in full, and those past the first 1,000 have no
// details to keep.
func TestKeptFindingsBeyondTheStoredEntries(t *testing.T) {
	const found = MaxLoggedFindings + 500
	f := newFixture(t)
	var findings []IntegrityFinding
	for id := int64(1); id <= found; id++ {
		findings = append(findings, missing(id), damaged(found+id))
	}
	f.check(t, false, findings...)

	f.status.StartIntegrityCheck(2 * found)
	f.status.AddIntegrityFinding(damaged(1))
	f.status.KeepFindingsAfter(2)
	if got := f.status.run.stored(); got > MaxLoggedFindings {
		t.Errorf("the running check keeps %d details, want at most %d", got, MaxLoggedFindings)
	}
	f.status.FinishIntegrityCheck(true)

	f.assertTotals(t, found-2, found+1, 0)
	f.assertProblemCount(t, 2*found)
	f.status.ResolveDeletedMessages([]int64{found, 2 * found})
	f.assertTotals(t, found-3, found, 0)
	f.assertCounts(t, IntegrityCounts{MissingOriginal: found - 3, DamagedOriginal: found, CatalogDamaged: 1})
}

// One message counts once, however often and by whom its original was found
// missing or damaged. The newest finding decides which of the two it is.
func TestFindingAndFailedReadCountOnce(t *testing.T) {
	f := newFixture(t)
	for range 3 {
		f.status.RecordFailure(runtimeFailure(StoredOriginalMissing, 4))
	}
	f.assertListed(t, "stored_original_missing 4")
	f.assertProblemCount(t, 1)
	if got := len(f.logEntries(t)); got != 3 {
		t.Errorf("wrote %d log lines, want one per failed read, 3", got)
	}

	f.check(t, false, missing(4))
	f.assertListed(t, "stored_original_missing 4")
	f.assertProblemCount(t, 1)

	f.status.RecordFailure(runtimeFailure(StoredOriginalMissing, 4))
	f.assertProblemCount(t, 1)
	f.status.RecordFailure(runtimeFailure(StoredOriginalDamaged, 4))
	f.assertListed(t, "stored_original_damaged 4")
	f.assertTotals(t, 0, 1, 0)
	f.assertProblemCount(t, 1)
}

// A read that fails while a check runs may come after the check passed that
// message, so the finish keeps it.
func TestFailedReadDuringACheckStays(t *testing.T) {
	f := newFixture(t)
	f.status.StartIntegrityCheck(10)
	f.status.RecordFailure(runtimeFailure(StoredOriginalDamaged, 3))
	f.status.AddIntegrityFinding(damaged(3))
	f.assertListed(t, "stored_original_damaged 3")
	f.status.FinishIntegrityCheck(false)
	f.assertListed(t, "stored_original_damaged 3")
	f.assertProblemCount(t, 1)
}

func TestDeletionResolvesFindings(t *testing.T) {
	f := newFixture(t)
	f.check(t, false, missing(1), damaged(2), missing(3))
	f.status.RecordFailure(runtimeFailure(StoredOriginalMissing, 9))
	f.assertTotals(t, 3, 1, 0)
	f.assertCounts(t, IntegrityCounts{MissingOriginal: 2, DamagedOriginal: 1})

	// Message 9 failed after the check, so the check never counted it.
	f.status.ResolveDeletedMessages([]int64{1, 2, 9, 400})
	f.assertListed(t, "stored_original_missing 3")
	f.assertTotals(t, 1, 0, 0)
	f.assertCounts(t, IntegrityCounts{MissingOriginal: 1})
	f.assertProblemCount(t, 1)

	// IDs aren't used twice, so a read that was already under way when the
	// message went can't bring its failure back.
	f.status.RecordFailure(runtimeFailure(StoredOriginalMissing, 1))
	f.assertProblemCount(t, 1)
}

func TestReimportResolvesFindings(t *testing.T) {
	f := newFixture(t)
	f.check(t, false, unreferenced(11), unreferenced(12), missing(1), damaged(2), missing(3))
	f.assertProblemCount(t, 5)

	f.status.ResolveRestoredOriginal(1, testHash(1), false)
	f.status.ResolveRestoredOriginal(2, testHash(2), false)
	f.status.ResolveRestoredOriginal(40, testHash(11), true)
	f.assertListed(t, "stored_original_missing 3", "unreferenced 12")
	f.assertCounts(t, IntegrityCounts{MissingOriginal: 1, UnreferencedOriginal: 1})
	f.assertProblemCount(t, 2)

	// Neither a new message nor one whose original was fine changes anything.
	f.status.ResolveRestoredOriginal(41, testHash(41), false)
	f.assertProblemCount(t, 2)

	// An import that replaced a listed original resolves it. One that
	// replaced an original nobody had noticed lists that.
	restored := runtimeFailure(StoredOriginalMissing, 3)
	restored.Restored = true
	f.status.RecordFailure(restored)
	f.status.ResolveRestoredOriginal(3, testHash(3), false)
	f.assertListed(t, "unreferenced 12")
	unnoticed := runtimeFailure(StoredOriginalDamaged, 5)
	unnoticed.Restored = true
	f.status.RecordFailure(unnoticed)
	f.status.ResolveRestoredOriginal(5, testHash(5), false)
	f.assertListed(t, "stored_original_damaged 5 restored", "unreferenced 12")
	f.assertTotals(t, 0, 0, 1)
	f.assertProblemCount(t, 2)
}

// What a deletion or an import resolves while a check runs is gone from the
// screen at once and stays out of the check's result, whether the check
// reports it before or after.
func TestResolvedDuringACheck(t *testing.T) {
	f := newFixture(t)
	f.check(t, false, missing(1), damaged(2))

	f.status.StartIntegrityCheck(10)
	f.status.AddIntegrityFinding(unreferenced(11))
	f.status.AddIntegrityFinding(unreferenced(12))
	f.status.AddIntegrityFinding(missing(1))
	f.status.AddIntegrityFinding(missing(3))
	f.status.ResolveDeletedMessages([]int64{1, 4})
	f.status.ResolveRestoredOriginal(2, testHash(2), false)
	f.status.ResolveRestoredOriginal(3, testHash(3), false)
	f.status.ResolveRestoredOriginal(50, testHash(11), true)
	f.assertListed(t)
	f.assertProblemCount(t, 0)
	f.assertCounts(t, IntegrityCounts{})
	f.status.AddIntegrityFinding(damaged(2))
	f.status.AddIntegrityFinding(missing(4))
	f.status.AddIntegrityFinding(missing(5))
	f.status.FinishIntegrityCheck(false)

	f.assertListed(t, "stored_original_missing 5", "unreferenced 12")
	f.assertCounts(t, IntegrityCounts{MissingOriginal: 1, UnreferencedOriginal: 1})
	f.assertProblemCount(t, 2)
}

// An unreferenced original beyond the ones kept in detail still leaves the
// total when an import claims it, from the current findings and from those of
// a running check that has passed it.
func TestClaimBeyondTheStoredEntries(t *testing.T) {
	const found = MaxLoggedFindings + 500
	f := newFixture(t)
	f.status.StartIntegrityCheck(0)
	for n := 1; n <= found; n++ {
		f.status.AddIntegrityFinding(unreferenced(n))
	}
	f.status.ResolveRestoredOriginal(1, testHash(found), true)
	// The check hasn't reached this one, so it hasn't counted it.
	f.status.ResolveRestoredOriginal(2, testHash(found+7), true)
	f.status.FinishIntegrityCheck(false)
	f.assertTotals(t, 0, 0, found-1)

	f.status.ResolveRestoredOriginal(3, testHash(found-1), true)
	f.assertTotals(t, 0, 0, found-2)
	f.assertCounts(t, IntegrityCounts{UnreferencedOriginal: found - 2})
	// Its blob wasn't on disk before the import, so nobody had counted it.
	f.status.ResolveRestoredOriginal(4, testHash(found+9), false)
	f.assertTotals(t, 0, 0, found-2)
	f.assertProblemCount(t, found-2)
}

// The screen shows 100 findings, by kind: catalog damaged, missing, damaged,
// then unreferenced. Other failures don't count toward the cap, and findings
// further back move up as the first ones are resolved.
func TestDisplayCap(t *testing.T) {
	f := newFixture(t)
	f.status.RecordFailure(FailureEvent{Category: StorageFull})
	var findings []IntegrityFinding
	for n := range 60 {
		findings = append(findings, unreferenced(n+1))
	}
	for id := int64(1); id <= 60; id++ {
		findings = append(findings, damaged(100+id), missing(200+id))
	}
	f.check(t, true, findings...)

	assertShown := func(missing, damaged, unreferenced int) {
		t.Helper()
		shown := map[string]int{}
		for _, name := range f.listed() {
			kind, _, _ := strings.Cut(name, " ")
			shown[kind]++
		}
		want := map[string]int{"storage_full": 1, "catalog_damaged": 1, "stored_original_missing": missing, "stored_original_damaged": damaged}
		if unreferenced > 0 {
			want["unreferenced"] = unreferenced
		}
		if !reflect.DeepEqual(shown, want) {
			t.Errorf("shown %v, want %v", shown, want)
		}
	}
	assertShown(60, 39, 0)
	f.assertTotals(t, 60, 60, 60)
	f.assertProblemCount(t, 182)

	var ids []int64
	for id := int64(1); id <= 50; id++ {
		ids = append(ids, 100+id, 200+id)
	}
	f.status.ResolveDeletedMessages(ids)
	assertShown(10, 10, 60)
	f.assertTotals(t, 10, 10, 60)
}

// Five million findings, as after an emptied blobs/: the totals stay exact,
// and only the first 1,000 details are kept, shown, or logged.
func TestMillionsOfFindings(t *testing.T) {
	const total = 5_000_000
	f := newFixture(t)
	f.status.StartIntegrityCheck(total)
	f.status.AddIntegrityFinding(unreferenced(1))
	finding := damaged(1)
	for id := int64(1); id <= total; id++ {
		finding.MessageID = &id
		f.status.AddIntegrityFinding(finding)
	}
	// Missing goes first, even when it comes last.
	f.status.AddIntegrityFinding(missing(total + 1))
	if got := f.status.run.stored(); got != MaxLoggedFindings {
		t.Errorf("the running check keeps %d details, want %d", got, MaxLoggedFindings)
	}
	f.now = later
	f.status.FinishIntegrityCheck(false)

	f.assertTotals(t, 1, total, 1)
	f.assertProblemCount(t, total+2)
	if got := len(f.listed()); got != MaxDisplayedFindings {
		t.Errorf("listed %d, want %d", got, MaxDisplayedFindings)
	}
	if first := f.listed()[0]; first != fmt.Sprint("stored_original_missing ", total+1) {
		t.Errorf("the first listed is %s, want the missing original", first)
	}

	entries := f.logEntries(t)
	if len(entries) != MaxLoggedFindings+2 {
		t.Fatalf("wrote %d log lines, want the start, the finish, and %d findings", len(entries), MaxLoggedFindings)
	}
	for key, want := range map[string]any{
		"level": "INFO", "msg": "integrity check finished", "missing_original": 1.0, "damaged_original": float64(total),
		"unreferenced_original": 1.0, "catalog_damaged": 0.0, "omitted_findings": float64(total + 2 - MaxLoggedFindings),
		"duration_ms": float64(later.Sub(startTime).Milliseconds()),
	} {
		if got := entries[1][key]; got != want {
			t.Errorf("the finish logs %s = %v, want %v", key, got, want)
		}
	}
	for _, entry := range entries[2:] {
		if entry["msg"] != "integrity finding" {
			t.Fatalf("a log line after the finish is %v, want a finding", entry)
		}
	}
}

func TestCheckLog(t *testing.T) {
	f := newFixture(t)
	f.check(t, true, unreferenced(9), damaged(2), missing(1))
	f.status.StartIntegrityCheck(3)
	f.status.StopIntegrityCheck(StopCauseStorageUnreadable)

	captured := startTime.Format(time.RFC3339)
	want := []map[string]any{
		{"level": "INFO", "msg": "integrity check started", "total": 10.0},
		{"level": "INFO", "msg": "integrity check finished", "missing_original": 1.0, "damaged_original": 1.0,
			"unreferenced_original": 1.0, "catalog_damaged": 1.0, "duration_ms": 0.0},
		{"level": "ERROR", "msg": "integrity finding", "category": "catalog_damaged"},
		{"level": "ERROR", "msg": "integrity finding", "category": "stored_original_missing", "message_id": 1.0,
			"content_hash": testHash(1), "size": 10.0, "captured_at": captured},
		{"level": "ERROR", "msg": "integrity finding", "category": "stored_original_damaged", "message_id": 2.0,
			"content_hash": testHash(2), "size": 20.0, "captured_at": captured},
		{"level": "WARN", "msg": "integrity finding", "category": "unreferenced_original", "content_hash": testHash(9), "size": 9.0},
		{"level": "INFO", "msg": "integrity check started", "total": 3.0},
		{"level": "ERROR", "msg": "integrity check stopped", "cause": "storage_unreadable"},
	}
	entries := f.logEntries(t)
	for _, entry := range entries {
		delete(entry, "time")
	}
	if !reflect.DeepEqual(entries, want) {
		t.Errorf("the log holds\n%v\nwant\n%v", entries, want)
	}
}

// The catalog's own line counts toward the 1,000, too.
func TestLogCapCountsTheCatalog(t *testing.T) {
	f := newFixture(t)
	var findings []IntegrityFinding
	for id := int64(1); id <= MaxLoggedFindings; id++ {
		findings = append(findings, missing(id))
	}
	f.check(t, true, findings...)
	entries := f.logEntries(t)
	if got := len(entries) - 2; got != MaxLoggedFindings {
		t.Errorf("logged %d findings, want %d", got, MaxLoggedFindings)
	}
	if got := entries[1]["omitted_findings"]; got != 1.0 {
		t.Errorf("omitted_findings = %v, want 1", got)
	}
}
