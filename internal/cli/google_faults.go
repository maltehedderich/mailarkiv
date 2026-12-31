//go:build faults

package cli

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/maltehedderich/mailarkiv/internal/oauth"
)

// googleProvider is Google, or in the build that tests make with -tags faults
// the stand-in that MAILARKIV_TEST_GOOGLE names: the origin of its sign-in
// service, a comma, and the address of its mail server. A mistake in it stops
// the process, because the test would otherwise reach the real Google.
func googleProvider() oauth.Provider {
	provider := oauth.Google
	setting := os.Getenv("MAILARKIV_TEST_GOOGLE")
	if setting == "" {
		return provider
	}
	origin, address, _ := strings.Cut(setting, ",")
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		panic(fmt.Sprintf("MAILARKIV_TEST_GOOGLE: %v", err))
	}
	if provider.IMAPPort, err = strconv.Atoi(port); err != nil {
		panic(fmt.Sprintf("MAILARKIV_TEST_GOOGLE: %v", err))
	}
	provider.IMAPHost = host
	provider.Authorize = origin + "/authorize"
	provider.Token = origin + "/token"
	return provider
}
