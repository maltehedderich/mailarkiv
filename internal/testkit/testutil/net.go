package testutil

import (
	"errors"
	"net"
	"syscall"
)

// SmallBufferDialer returns a net.Dialer that sets SO_RCVBUF to bufSize on
// each socket before connecting, so a paused reader holds the server's writes
// after little data.
func SmallBufferDialer(bufSize int) *net.Dialer {
	return &net.Dialer{Control: func(_, _ string, raw syscall.RawConn) error {
		var setErr error
		err := raw.Control(func(fd uintptr) {
			setErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, bufSize)
		})
		return errors.Join(err, setErr)
	}}
}
