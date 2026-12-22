package opstatus

// chunkBits is how many IDs one chunk covers.
const chunkBits = 4096

// bitset is a set of message IDs, one bit each in chunks of 512 bytes. IDs
// grow from 1 without gaps worth mentioning, so all 5 million messages of the
// largest supported archive take about 625 KiB. Its zero value is empty.
type bitset struct {
	chunks map[int64]*[chunkBits / 64]uint64
	count  int
}

func (b *bitset) Has(id int64) bool {
	chunk := b.chunks[id/chunkBits]
	return chunk != nil && chunk[id%chunkBits/64]&(1<<(id%64)) != 0
}

func (b *bitset) Set(id int64) {
	if b.Has(id) {
		return
	}
	chunk := b.chunks[id/chunkBits]
	if chunk == nil {
		if b.chunks == nil {
			b.chunks = map[int64]*[chunkBits / 64]uint64{}
		}
		chunk = new([chunkBits / 64]uint64)
		b.chunks[id/chunkBits] = chunk
	}
	chunk[id%chunkBits/64] |= 1 << (id % 64)
	b.count++
}

// AddAfter adds each ID in from that is higher than last.
func (b *bitset) AddAfter(last int64, from *bitset) {
	for n := range from.chunks {
		for id := max(n*chunkBits, last+1); id < (n+1)*chunkBits; id++ {
			if from.Has(id) {
				b.Set(id)
			}
		}
	}
}

// Clear takes the ID out, and frees its chunk when that empties it.
func (b *bitset) Clear(id int64) {
	if !b.Has(id) {
		return
	}
	chunk := b.chunks[id/chunkBits]
	chunk[id%chunkBits/64] &^= 1 << (id % 64)
	b.count--
	if *chunk == [chunkBits / 64]uint64{} {
		delete(b.chunks, id/chunkBits)
	}
}

// Count is how many IDs the set holds.
func (b *bitset) Count() int { return b.count }
