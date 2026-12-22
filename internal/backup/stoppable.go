package backup

import (
	"context"
	"io"
)

// stoppable calls op, a Read or a Write, with p and returns when ctx ends,
// even if op blocks for good, as on a pipe whose other end hangs. Then the
// backup or restore can clean up and stop.
//
// An op that ctx cut off goes on in the background and still uses p, so
// nothing else may touch p after that. A bufio.Reader or bufio.Writer has to
// go around it: p is then its buffer, which it doesn't use again, because
// every later call fails before it starts an op. It also saves a goroutine
// for each small read or write.
func stoppable(ctx context.Context, op func([]byte) (int, error), p []byte) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	type result struct {
		n   int
		err error
	}
	// Buffered, so an op that was cut off can still finish.
	done := make(chan result, 1)
	go func() {
		n, err := op(p)
		done <- result{n, err}
	}()
	select {
	case r := <-done:
		return r.n, r.err
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

type stoppableReader struct {
	ctx context.Context
	r   io.Reader
}

func (s stoppableReader) Read(p []byte) (int, error) { return stoppable(s.ctx, s.r.Read, p) }

type stoppableWriter struct {
	ctx context.Context
	w   io.Writer
}

func (s stoppableWriter) Write(p []byte) (int, error) { return stoppable(s.ctx, s.w.Write, p) }
