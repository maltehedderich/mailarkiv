// Command googletestserver runs the stand-ins for Google as a process, for the
// browser tests: the sign-in service, and one mailbox with an empty INBOX, an
// "All Mail" folder, and one message each in Trash and Spam. It prints its
// address on stdout in the form that MAILARKIV_TEST_GOOGLE takes, once the
// mailbox is filled and the CA is written. It runs until SIGTERM or SIGINT.
//
// A POST to /withdraw at the sign-in service's origin ends every access granted
// so far.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/maltehedderich/mailarkiv/internal/testkit/googletest"
	"github.com/maltehedderich/mailarkiv/internal/testkit/imaptest"
)

// The names depend on the account's language, so these aren't English.
const (
	allMail = "[Gmail]/Alle Nachrichten"
	trash   = "[Gmail]/Papierkorb"
	spam    = "[Gmail]/Spam"
)

func main() {
	caOut := flag.String("ca-out", "", "write the mail server's test CA here, for SSL_CERT_FILE")
	user := flag.String("user", "", "the account's address")
	clientID := flag.String("client-id", "", "the OAuth client's ID")
	clientSecret := flag.String("client-secret", "", "the OAuth client's secret")
	messages := flag.Int("messages", 0, "how many synthetic messages All Mail holds")
	flag.Parse()

	// Registered before the address is printed, so a signal sent as soon as
	// the address arrives still stops the servers cleanly.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)

	if err := run(*caOut, *user, *clientID, *clientSecret, *messages, os.Stdout, stop); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(caOut, user, clientID, clientSecret string, messages int, stdout io.Writer, stop <-chan os.Signal) (err error) {
	google, err := googletest.New(googletest.Options{
		ClientID: clientID, ClientSecret: clientSecret,
		Account: googletest.Account{Subject: "10769150350006150715113082367", Email: user},
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, google.Close()) }()
	mail, err := imaptest.New(imaptest.Options{Security: imaptest.ImplicitTLS, User: user, Bearer: google.Accepts})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, mail.Close()) }()

	if err := mail.WriteCA(caOut); err != nil {
		return fmt.Errorf("write the CA: %w", err)
	}
	// All Mail comes first, so its messages are numbered from 1.
	number := 0
	for _, folder := range []struct {
		name     string
		use      imap.MailboxAttr
		messages int
	}{
		{allMail, imap.MailboxAttrAll, messages},
		{trash, imap.MailboxAttrTrash, 1},
		{spam, imap.MailboxAttrJunk, 1},
	} {
		if err := mail.AddFolder(folder.name); err != nil {
			return err
		}
		mail.SetSpecialUse(folder.name, folder.use)
		for range folder.messages {
			number++
			body := fmt.Sprintf("From: sender@example.test\r\nTo: %s\r\nSubject: Synthetic Google message %d\r\n"+
				"Message-ID: <google-%d@example.test>\r\n\r\nSynthetic Google message %d.\r\n", user, number, number, number)
			if _, err := mail.AddMessage(folder.name, []byte(body), time.Time{}); err != nil {
				return fmt.Errorf("add message %d: %w", number, err)
			}
		}
	}
	origin := strings.TrimSuffix(google.Provider().Authorize, "/authorize")
	if _, err := fmt.Fprintf(stdout, "%s,%s\n", origin, mail.Addr()); err != nil {
		return fmt.Errorf("print the address: %w", err)
	}
	<-stop
	return nil
}
