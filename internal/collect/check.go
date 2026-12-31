package collect

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/maltehedderich/mailarkiv/internal/passwordkey"
)

// ServerFolder is a folder the server lists.
type ServerFolder struct {
	Name string
	// Messages is nil when the server reported no count.
	Messages *int
	// AllMail is true for the folder the server marks as holding every message,
	// which at Google leaves out spam and trash. Its name depends on the
	// account's language.
	AllMail bool
	// Trash and Spam are true for the folder that holds deleted or junk mail,
	// and for each folder below it.
	Trash bool
	Spam  bool
	// Shared is true for a folder that another person or everybody shares with
	// the mailbox. It can also be Trash or Spam, such as another person's.
	Shared bool
}

// Check signs in with new details and lists the server's folders. It
// returns an *InvalidFieldsError, ErrNoKey, a *SourceExistsError, or a
// *CheckFailedError. A duplicate is refused before connecting. Signing in
// and listing have the check limit.
func (c *Collector) Check(ctx context.Context, in CheckInput) ([]ServerFolder, error) {
	box, err := parseCheck(in)
	if err != nil {
		return nil, err
	}
	if c.deps.Key == nil {
		return nil, ErrNoKey
	}
	if err := c.refuseDuplicate(ctx, c.deps.DB.Reader, box.host, strings.ToLower(box.userName)); err != nil {
		return nil, err
	}
	return c.listFolders(ctx, box)
}

// CheckSource is Check for a stored source, with the stored port, security,
// and password for each field change leaves out. It saves nothing. A stored
// password that doesn't open breaks the password rule, because the check
// needs one. A source that signs in with OAuth has no detail to change.
func (c *Collector) CheckSource(ctx context.Context, id int64, in MailboxChange) ([]ServerFolder, error) {
	change, err := parseChange(in)
	if err != nil {
		return nil, err
	}
	stored, err := c.loadStored(ctx, id)
	if err != nil {
		return nil, err
	}
	box, err := c.mailboxFor(stored, change)
	if err != nil {
		return nil, err
	}
	return c.listFolders(ctx, box)
}

// storedSource is a source's sign-in details as stored.
type storedSource struct {
	box    mailbox // Without the password or refresh token.
	sealed []byte
}

// open returns the mailbox with its password or refresh token, or
// errPasswordUnreadable. key is nil when serve has no key.
func (s storedSource) open(key *passwordkey.Key) (mailbox, error) {
	if key == nil {
		return mailbox{}, errPasswordUnreadable
	}
	box := s.box
	var err error
	if box.signIn == WithPassword {
		box.password, err = key.Open(s.sealed, box.host, box.userName)
	} else {
		box.refreshToken, err = key.OpenRefreshToken(s.sealed, box.host, box.userName)
	}
	if err != nil {
		return mailbox{}, errPasswordUnreadable
	}
	return box, nil
}

// loadStored reads an active source's sign-in details, or returns
// ErrNotFound.
func (c *Collector) loadStored(ctx context.Context, id int64) (storedSource, error) {
	var stored storedSource
	var security, signIn string
	err := c.deps.DB.Reader.QueryRowContext(ctx, `
SELECT host, port, security, user_name, sign_in, sealed_password
FROM imap_source WHERE id = ? AND removed_at IS NULL`, id).
		Scan(&stored.box.host, &stored.box.port, &security, &stored.box.userName, &signIn, &stored.sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return storedSource{}, ErrNotFound
	}
	if err != nil {
		return storedSource{}, fmt.Errorf("read source %d: %w", id, err)
	}
	if stored.box.security, err = parseSecurity(security); err != nil {
		return storedSource{}, fmt.Errorf("read source %d: %w", id, err)
	}
	if stored.box.signIn, err = parseSignInKind(signIn); err != nil {
		return storedSource{}, fmt.Errorf("read source %d: %w", id, err)
	}
	return stored, nil
}

// mailboxFor applies change to the stored details, with the stored password
// unless change has one. It returns ErrNoKey, or an *InvalidFieldsError when
// the stored password is needed and doesn't open, or when change has a detail
// that a source that signs in with OAuth doesn't.
func (c *Collector) mailboxFor(stored storedSource, change mailboxChange) (mailbox, error) {
	if c.deps.Key == nil {
		return mailbox{}, ErrNoKey
	}
	if err := refuseChange(stored.box, change); err != nil {
		return mailbox{}, err
	}
	box := stored.box
	if change.port != nil {
		box.port = *change.port
	}
	if change.security != nil {
		box.security = *change.security
	}
	if change.password != nil {
		box.password = *change.password
		return box, nil
	}
	opened, err := storedSource{box: box, sealed: stored.sealed}.open(c.deps.Key)
	if err != nil && box.signIn != WithPassword {
		return mailbox{}, checkFailed(err)
	}
	if err != nil {
		return mailbox{}, &InvalidFieldsError{Fields: []string{"password"}}
	}
	return opened, nil
}

// refuseChange returns an *InvalidFieldsError when change has a detail that
// can't change, because the OAuth provider decides it.
func refuseChange(stored mailbox, change mailboxChange) error {
	if stored.signIn == WithPassword {
		return nil
	}
	var r rules
	r.check(change.port == nil, "port")
	r.check(change.security == nil, "security")
	r.check(change.password == nil, "password")
	return r.err()
}

// listFolders signs in to box and lists its folders, within the check
// limit.
func (c *Collector) listFolders(ctx context.Context, box mailbox) ([]ServerFolder, error) {
	check, cancel := context.WithTimeout(ctx, c.cfg.check)
	defer cancel()
	session, err := c.signIn(check, box)
	if err != nil {
		return nil, checkFailed(err)
	}
	folders, err := session.folders(c.cfg.optional)
	if err != nil {
		session.close()
		return nil, checkFailed(err)
	}
	// The list is complete, which is all the check needs.
	_ = session.logout()
	return folders, nil
}

// folders lists every folder that can be opened, INBOX first, then in the
// server's order, each with its message count. The counts come with LIST
// when the server offers LIST-STATUS, and from STATUS otherwise. optional is
// the longest to wait for what the list can do without.
func (s *session) folders(optional time.Duration) ([]ServerFolder, error) {
	var caps imap.CapSet
	if err := s.do(func() error {
		var err error
		caps, err = s.client.Capability().Wait()
		return err
	}); err != nil {
		return nil, err
	}
	options := &imap.ListOptions{}
	listStatus := caps.Has(imap.CapListStatus)
	if listStatus {
		options.ReturnStatus = &imap.StatusOptions{NumMessages: true}
	}
	// A server may leave its marks out unless asked, and a server without the
	// extended LIST refuses to be asked.
	if listStatus || caps.Has(imap.CapListExtended) {
		options.ReturnSpecialUse = caps.Has(imap.CapSpecialUse)
	}
	var listed []*imap.ListData
	if err := s.do(func() error {
		var err error
		listed, err = s.client.List("", "*", options).Collect()
		return err
	}); err != nil {
		return nil, err
	}

	folders := []ServerFolder{}
	for _, data := range listed {
		if !opens(data) {
			continue
		}
		folder := ServerFolder{Name: data.Mailbox, AllMail: slices.Contains(data.Attrs, imap.MailboxAttrAll)}
		if listStatus {
			folder.Messages = messageCount(data.Status)
		} else {
			count, err := s.messageCount(data.Mailbox)
			if err != nil {
				return nil, err
			}
			folder.Messages = count
		}
		folders = append(folders, folder)
	}

	// The list is complete, so it doesn't matter if the connection breaks here.
	var spaces namespaces
	if caps.Has(imap.CapNamespace) {
		spaces = s.namespaces(optional)
	}
	uses := folderUses(listed, spaces.among(listed))
	for i := range folders {
		use := uses[folders[i].Name]
		folders[i].Trash, folders[i].Spam, folders[i].Shared = use.trash, use.spam, use.shared
	}
	// The sort keeps the server's order for the rest.
	slices.SortStableFunc(folders, func(a, b ServerFolder) int {
		return inboxFirst(a.Name) - inboxFirst(b.Name)
	})
	return folders, nil
}

// opens reports whether a listed folder can be opened.
func opens(data *imap.ListData) bool {
	return !slices.Contains(data.Attrs, imap.MailboxAttrNoSelect) && !slices.Contains(data.Attrs, imap.MailboxAttrNonExistent)
}

func inboxFirst(name string) int {
	if isInbox(name) {
		return 0
	}
	return 1
}

// messageCount asks STATUS for a folder's count. A server that refuses
// gives no count, which doesn't fail the check.
func (s *session) messageCount(name string) (*int, error) {
	var data *imap.StatusData
	err := s.do(func() error {
		var err error
		data, err = s.client.Status(name, &imap.StatusOptions{NumMessages: true}).Wait()
		if _, ok := errors.AsType[*imap.Error](err); ok {
			data = nil
			return nil
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return messageCount(data), nil
}

func messageCount(data *imap.StatusData) *int {
	if data == nil || data.NumMessages == nil {
		return nil
	}
	n := int(*data.NumMessages)
	return &n
}
