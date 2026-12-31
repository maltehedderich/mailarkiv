package imaptest

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"syscall"
)

// The system gives port 0 a free port from 32768 up on Linux and from 49152 up
// on macOS. A port below both isn't given to another process once the server
// stops, so connections to it stay refused.
const (
	firstPort = 20_000
	ports     = 12_000
)

func listen() (net.Listener, error) {
	for range 100 {
		listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", firstPort+rand.IntN(ports)))
		if !errors.Is(err, syscall.EADDRINUSE) {
			return listener, err
		}
	}
	return nil, errors.New("imaptest: 100 ports in a row are taken")
}
