package web

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/maltehedderich/mailarkiv/internal/exporttest"
)

// An export carries each original byte for byte, whether or not it is
// well-formed mail.
func TestExportRoundTrip(t *testing.T) {
	h := newHarness(t, Routes())
	h.createAccount(t, "admin@example.test")
	admin := h.signIn(t, "admin@example.test")
	var ids []int64
	inputs := map[string][]byte{}
	for _, sample := range roundTripSamples {
		ids = append(ids, h.importMail(t, admin, sample.content, sample.name+".eml"))
		inputs[hashOf(sample.content)] = sample.content
	}
	started := h.startExport(t, admin, ids...)

	response, body := h.do(t, http.MethodGet, started.FileAddress, admin)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d %s, want 200", response.StatusCode, body)
	}

	result := exporttest.Check(t, []byte(body))
	if len(result.Messages) != len(roundTripSamples) {
		t.Fatalf("the file holds %d messages, want %d", len(result.Messages), len(roundTripSamples))
	}
	for _, message := range result.Manifest.Messages {
		if message.Path == nil {
			t.Fatalf("message %d was left out", message.MessageID)
		}
	}
	for i, exported := range result.Messages {
		hash := result.Manifest.Messages[i].SHA256
		if !bytes.Equal(exported, inputs[hash]) {
			t.Errorf("messages/%s.eml holds %q, want %q", hash, exported, inputs[hash])
		}
		delete(inputs, hash)
	}
	if len(inputs) != 0 {
		t.Errorf("%d samples are missing from the file", len(inputs))
	}
}
