package opstatus

import (
	"testing"
	"unsafe"
)

func TestBitset(t *testing.T) {
	var set bitset
	if set.Has(1) || set.Count() != 0 {
		t.Fatal("an empty set holds something")
	}
	set.Clear(1)

	// Both sides of a chunk's edges, and the largest supported archive.
	ids := []int64{1, 63, 64, 4095, 4096, 8191, 8192, 5_000_000}
	for i, id := range ids {
		set.Set(id)
		set.Set(id)
		if !set.Has(id) || set.Count() != i+1 {
			t.Fatalf("after Set(%d) twice: Has = %t, Count = %d; want true and %d", id, set.Has(id), set.Count(), i+1)
		}
	}
	for _, id := range []int64{0, 2, 62, 65, 4094, 4097, 8190, 8193, 4_999_999, 5_000_001} {
		if set.Has(id) {
			t.Errorf("Has(%d) = true, want false", id)
		}
	}
	for i, id := range ids {
		set.Clear(id)
		set.Clear(id)
		if want := len(ids) - i - 1; set.Has(id) || set.Count() != want {
			t.Fatalf("after Clear(%d) twice: Has = %t, Count = %d; want false and %d", id, set.Has(id), set.Count(), want)
		}
	}
}

// Clearing a chunk's last ID frees the chunk, and no ID before that does.
func TestBitsetFreesEmptyChunks(t *testing.T) {
	var set bitset
	for _, id := range []int64{4096, 5000, 8192} {
		set.Set(id)
	}
	if got := len(set.chunks); got != 2 {
		t.Fatalf("%d chunks for IDs in two of them, want 2", got)
	}
	set.Clear(4096)
	if got := len(set.chunks); got != 2 || !set.Has(5000) {
		t.Errorf("clearing one of a chunk's two IDs left %d chunks, want 2", got)
	}
	set.Clear(5000)
	if got := len(set.chunks); got != 1 {
		t.Errorf("clearing a chunk's last ID left %d chunks, want 1", got)
	}
	set.Clear(8192)
	if got := len(set.chunks); got != 0 {
		t.Errorf("an empty set keeps %d chunks, want 0", got)
	}
}

func TestBitsetAddAfter(t *testing.T) {
	var from, set bitset
	for _, id := range []int64{1, 4095, 4096, 4097, 9000} {
		from.Set(id)
	}
	set.Set(2)
	set.AddAfter(4096, &from)
	if !set.Has(2) || !set.Has(4097) || !set.Has(9000) || set.Count() != 3 {
		t.Errorf("the set holds %d IDs, want 2, 4097, and 9000", set.Count())
	}
}

// Every message of the largest supported archive fits in 1,221 chunks of
// 512 bytes.
func TestBitsetSize(t *testing.T) {
	const messages = 5_000_000
	var set bitset
	for id := int64(1); id <= messages; id++ {
		set.Set(id)
	}
	if set.Count() != messages {
		t.Errorf("Count = %d, want %d", set.Count(), messages)
	}
	if got := len(set.chunks); got > 1_221 {
		t.Errorf("%d chunks, want at most 1,221", got)
	}
	for _, chunk := range set.chunks {
		if got := unsafe.Sizeof(*chunk); got != 512 {
			t.Fatalf("a chunk takes %d bytes, want 512", got)
		}
		break
	}
}
