package testutil

import (
	"bytes"
	"io"
)

// Generated reads as a mail-shaped message of exactly the size asked for, so a
// 150 MB original never sits in memory.
type Generated struct {
	size, offset int64
}

var generatedPattern = []byte("Subject: generated\r\n\r\n0123456789abcdefghijklmnopqrstuvwxyz\r\n")

// generatedRun repeats the pattern past 64 KiB, so a read copies runs of it. A
// loop over single bytes takes seconds for 150 MB under the race detector.
var generatedRun = bytes.Repeat(generatedPattern, 1<<16/len(generatedPattern)+2)

// NewGenerated returns a Generated of size bytes.
func NewGenerated(size int64) *Generated {
	return &Generated{size: size}
}

func (g *Generated) Read(p []byte) (int, error) {
	if g.offset >= g.size {
		return 0, io.EOF
	}
	p = p[:min(int64(len(p)), g.size-g.offset)]
	for n := 0; n < len(p); {
		start := (g.offset + int64(n)) % int64(len(generatedPattern))
		n += copy(p[n:], generatedRun[start:])
	}
	g.offset += int64(len(p))
	return len(p), nil
}
