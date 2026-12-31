package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/testkit/exporttest"
	"github.com/maltehedderich/mailarkiv/internal/testkit/imaptest"
	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

// An export carries each original byte for byte, whether or not it is
// well-formed mail, whether it was imported or collected, and whether or not
// processing could read it. Each exported file imports again as the same
// message.
func TestExportRoundTrip(t *testing.T) {
	t.Run("imported", func(t *testing.T) {
		h := newHarness(t, routes())
		h.createAccount(t, "admin@example.test")
		admin := h.signIn(t, "admin@example.test")
		inputs := map[string][]byte{}
		var ids []int64
		for _, sample := range roundTripSamples(t) {
			id := h.importMail(t, admin, sample.content, sample.name+".eml")
			if sample.name == journalReport {
				h.recordProcessed(t, id, unwrappedReport())
			}
			ids = append(ids, id)
			inputs[testutil.SHA256Hex(sample.content)] = sample.content
		}
		large := sha256.New()
		// The collected mail below brings the message at the size limit.
		stored := importForRoundTrip(t, h, admin, io.TeeReader(testutil.NewGenerated(1<<20), large), 1<<20)
		ids = append(ids, stored.Message.ID)
		// The harness runs no processing, so every message but the journal
		// report and this one is Not processed yet. This one couldn't be read.
		h.recordProcessed(t, ids[0], unreadable())
		_, list := h.do(t, http.MethodGet, "/api/messages", admin)
		if strings.Count(list, `"processing":"unreadable"`) != 1 || strings.Count(list, `"processing":"processed"`) != 1 ||
			strings.Count(list, `"processing":"not_processed"`) != len(ids)-2 {
			t.Fatalf("GET /api/messages = %s, want one message unreadable, one processed, and the rest not processed", list)
		}

		assertExportRoundTrip(t, h, admin, ids, inputs, hex.EncodeToString(large.Sum(nil)), 1<<20)
	})

	t.Run("collected", func(t *testing.T) {
		double := newMailbox(t)
		inputs := map[string][]byte{}
		for _, sample := range roundTripSamples(t) {
			// The in-memory server would rewrite some samples' headers.
			if _, err := double.AddRawMessage("INBOX", sample.content, testNow); err != nil {
				t.Fatal(err)
			}
			inputs[testutil.SHA256Hex(sample.content)] = sample.content
		}
		largeHash := addGenerated(t, double, maxImport)
		h, admin := started(t, double)
		body := sourceBody(t, double)
		body["folders"] = []string{"INBOX"}
		response, answer := h.send(t, http.MethodPost, "/api/sources", bytes.NewReader(encode(t, body)), admin)
		if response.StatusCode != http.StatusCreated {
			t.Fatalf("POST /api/sources = %d %s, want 201", response.StatusCode, answer)
		}
		h.waitUntilWaitingWithin(t, admin, createdID(t, answer), 2*time.Minute)

		byHash := h.messageIDs(t, admin)
		if len(byHash) != len(inputs)+1 {
			t.Fatalf("the source collected %d messages, want %d", len(byHash), len(inputs)+1)
		}
		var ids []int64
		for _, id := range byHash {
			ids = append(ids, id)
		}
		assertExportRoundTrip(t, h, admin, ids, inputs, largeHash, maxImport)
	})
}

// addGenerated adds a generated message of size bytes to the double's INBOX
// and returns its hash. The double keeps its own copy.
func addGenerated(t *testing.T, double *imaptest.Server, size int64) string {
	t.Helper()
	body := make([]byte, size)
	if _, err := io.ReadFull(testutil.NewGenerated(size), body); err != nil {
		t.Fatal(err)
	}
	if _, err := double.AddRawMessage("INBOX", body, testNow); err != nil {
		t.Fatal(err)
	}
	return testutil.SHA256Hex(body)
}

// assertExportRoundTrip exports ids: one message for each input, by its hash,
// and one generated message of largeSize bytes whose hash is largeHash. The
// large message is exported once. Importing a file again and the order of a
// second export don't depend on size, so they use the other messages.
func assertExportRoundTrip(t *testing.T, h *harness, session func(*http.Request), ids []int64, inputs map[string][]byte, largeHash string, largeSize int) {
	t.Helper()
	var hashes []string
	var small []int64

	// Each file is checked in its own subtest, so its extractions leave the
	// temporary folder, which may be in memory, before the next.
	t.Run("export", func(t *testing.T) {
		file := h.fetchExport(t, session, h.startExport(t, session, ids...))
		result := exporttest.Check(t, file)
		if len(result.Messages) != len(ids) {
			t.Fatalf("the file holds %d messages, want %d", len(result.Messages), len(ids))
		}
		left := hashSet(inputs)
		left[largeHash] = true
		for i, exported := range result.Messages {
			hash := testutil.SHA256Hex(exported)
			entry := result.Manifest.Messages[i]
			if entry.SHA256 != hash || entry.Path == nil || *entry.Path != "messages/"+hash+".eml" {
				t.Errorf("manifest entry %d names %s at %v, but the file holds bytes whose SHA-256 is %s", i, entry.SHA256, entry.Path, hash)
			}
			switch input, ok := inputs[hash]; {
			case ok && !bytes.Equal(exported, input):
				t.Errorf("messages/%s.eml differs from its input", hash)
			case !ok && hash != largeHash:
				t.Errorf("messages/%s.eml matches no input", hash)
			case hash == largeHash && len(exported) != largeSize:
				t.Errorf("the generated message has %d bytes, want %d", len(exported), largeSize)
			}
			delete(left, hash)
			hashes = append(hashes, hash)
			if hash != largeHash {
				small = append(small, entry.MessageID)
			}
		}
		if len(left) != 0 {
			t.Errorf("%d inputs are missing from the file", len(left))
		}

		other := newHarness(t, routes())
		other.createAccount(t, "admin@example.test")
		otherAdmin := other.signIn(t, "admin@example.test")
		for i, exported := range result.Messages {
			if hashes[i] == largeHash {
				continue
			}
			again := importAnswerOf(t, h, session, exported)
			if again.Outcome != "already_archived" || again.Message.ID != result.Manifest.Messages[i].MessageID {
				t.Errorf("importing messages/%s.eml again = %+v, want already_archived as message %d",
					hashes[i], again, result.Manifest.Messages[i].MessageID)
			}
			elsewhere := importAnswerOf(t, other, otherAdmin, exported)
			if elsewhere.Outcome != "archived" || elsewhere.Message.ContentHash != hashes[i] {
				t.Errorf("importing messages/%s.eml into a new installation = %+v, want archived with the same hash", hashes[i], elsewhere)
			}
		}
	})

	t.Run("export again in reverse order", func(t *testing.T) {
		order := func(file []byte) []string {
			result := exporttest.Check(t, file)
			order := make([]string, len(result.Messages))
			for i, exported := range result.Messages {
				order[i] = testutil.SHA256Hex(exported)
			}
			return order
		}
		first := h.fetchExport(t, session, h.startExport(t, session, small...))
		reversed := slices.Clone(small)
		slices.Reverse(reversed)
		second := h.fetchExport(t, session, h.startExport(t, session, reversed...))
		if got, want := order(second), order(first); !slices.Equal(got, want) {
			t.Errorf("the second file holds\n%v\nwant the first's order\n%v", got, want)
		}
		if got, want := zipEntry(t, second, "SHA256SUMS"), zipEntry(t, first, "SHA256SUMS"); !bytes.Equal(got, want) {
			t.Errorf("the second SHA256SUMS is\n%s\nwant the first's\n%s", got, want)
		}
	})
}

func hashSet(inputs map[string][]byte) map[string]bool {
	keys := make(map[string]bool, len(inputs))
	for hash := range inputs {
		keys[hash] = true
	}
	return keys
}

// importAnswerOf imports content through the route and returns its answer.
func importAnswerOf(t *testing.T, h *harness, session func(*http.Request), content []byte) storedResponse {
	t.Helper()
	response, body := h.send(t, http.MethodPost, "/api/imports", bytes.NewReader(content), both(session, withFileName("exported.eml")))
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusCreated {
		t.Fatalf("import = %d %s", response.StatusCode, body)
	}
	var answer storedResponse
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatalf("body isn't JSON: %q: %v", body, err)
	}
	return answer
}

// A message whose header can't be read, collected from a mailbox and marked
// unreadable with no parsed summary, exports byte for byte with a valid
// manifest entry.
func TestExportUnreadableWithoutHeaders(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", "mailparse", "testdata", "malformed", "unreadable-header.eml"))
	if err != nil {
		t.Fatal(err)
	}
	double := newMailbox(t)
	if _, err := double.AddRawMessage("INBOX", raw, testNow); err != nil {
		t.Fatal(err)
	}
	h, admin := started(t, double)
	body := sourceBody(t, double)
	body["folders"] = []string{"INBOX"}
	sourceID := h.addOverHTTP(t, admin, body)
	h.waitUntilWaiting(t, admin, sourceID)

	id := h.messageIDs(t, admin)[testutil.SHA256Hex(raw)]
	h.recordProcessed(t, id, unreadable())

	response, listBody := h.do(t, http.MethodGet, "/api/processing-problems/ids", admin)
	assertJSONResponse(t, response, listBody, http.StatusOK,
		`{"messages":`+sizesJSON([]sized{{id, len(raw)}})+`}`)

	file := h.fetchExport(t, admin, h.startExport(t, admin, id))
	result := exporttest.Check(t, file)
	if len(result.Messages) != 1 || !bytes.Equal(result.Messages[0], raw) {
		t.Fatalf("exported bytes = %q, want %q", result.Messages, raw)
	}
	entry := result.Manifest.Messages[0]
	wantPath := "messages/" + testutil.SHA256Hex(raw) + ".eml"
	if entry.MessageID != id || entry.SHA256 != testutil.SHA256Hex(raw) || entry.Size != int64(len(raw)) ||
		entry.Status != "exported" || entry.Path == nil || *entry.Path != wantPath || len(entry.History) != 1 {
		t.Fatalf("manifest entry = %+v, want exported message %d at %s with 1 history entry", entry, id, wantPath)
	}
}
