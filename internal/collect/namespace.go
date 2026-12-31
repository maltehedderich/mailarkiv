package collect

import (
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
)

// namespaces are the prefixes under which a server lists folders (RFC 2342):
// the mailbox's own, and those that other people or everybody share with it.
type namespaces struct{ own, shared []string }

// namespaces asks for the server's namespaces, and waits at most wait for the
// answer. It returns none without an answer that go-imap can read. The
// connection may be closed afterwards, so nothing can follow this command.
func (s *session) namespaces(wait time.Duration) namespaces {
	timer := time.AfterFunc(wait, func() { s.conn.Close() })
	defer timer.Stop()
	var data *imap.NamespaceData
	if err := s.do(func() error {
		var err error
		data, err = s.client.Namespace().Wait()
		return err
	}); err != nil {
		return namespaces{}
	}
	return namespaces{own: prefixesOf(data.Personal), shared: prefixesOf(slices.Concat(data.Other, data.Shared))}
}

func prefixesOf(spaces []imap.NamespaceDescriptor) []string {
	names := make([]string, len(spaces))
	for i, space := range spaces {
		names[i] = space.Prefix
	}
	return names
}

// among returns which of the listed folders others share with the mailbox.
func (n namespaces) among(listed []*imap.ListData) func(*imap.ListData) bool {
	// If every folder were shared, the mailbox would have nothing to collect.
	if !slices.ContainsFunc(listed, func(data *imap.ListData) bool { return opens(data) && !n.shares(data) }) {
		return func(*imap.ListData) bool { return false }
	}
	return n.shares
}

// shares reports whether the longest prefix of a folder's name is a shared one.
// The mailbox's own prefix wins if both are as long, and INBOX and the folders
// below it are the mailbox's own under every prefix up to INBOX.
func (n namespaces) shares(data *imap.ListData) bool {
	name := data.Mailbox
	if data.Delim != 0 {
		// A prefix ends with the delimiter, and the folder it names doesn't.
		name += string(data.Delim)
	}
	own := longestPrefix(name, n.own)
	switch {
	case isInbox(segments(data)[0]):
		own = max(own, len("INBOX/"))
	case len(n.own) == 0:
		// Without a prefix of the mailbox's own, an empty shared one would take
		// in every folder.
		own = 0
	}
	return longestPrefix(name, n.shared) > own
}

// longestPrefix returns the length of name's longest prefix, or -1.
func longestPrefix(name string, prefixes []string) int {
	longest := -1
	for _, prefix := range prefixes {
		if strings.HasPrefix(name, prefix) {
			longest = max(longest, len(prefix))
		}
	}
	return longest
}
