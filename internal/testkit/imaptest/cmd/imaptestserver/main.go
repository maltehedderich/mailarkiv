// Command imaptestserver runs the IMAP test double as a process, for the
// browser tests. It serves one mailbox over implicit TLS on 127.0.0.1, on a
// port the system picks, and prints the address on stdout once the mailbox
// is filled and the CA is written. SIGUSR1 releases the bodies it holds. It
// runs until SIGTERM or SIGINT.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/maltehedderich/mailarkiv/internal/testkit/imaptest"
)

const usage = `Usage: imaptestserver --ca-out PATH --user NAME --password PASSWORD [--folder NAME=COUNT]... [--trash NAME] [--spam NAME] [--shared PREFIX] [--message FOLDER=PATH]... [--hold-from N]

  --ca-out PATH          write the test CA's certificate here, for SSL_CERT_FILE
  --user NAME            the mailbox's user name
  --password PASSWORD    the password LOGIN accepts
  --folder NAME=COUNT    fill a folder with COUNT synthetic messages. Repeat it
                         for more folders. NAME may contain "=", because COUNT
                         follows the last one
  --trash NAME           mark a folder that --folder names as Trash. With this
                         or --spam, the server offers SPECIAL-USE. Without
                         both, it marks nothing, as some real servers do
  --spam NAME            mark a folder that --folder names as Spam
  --shared PREFIX        say that others share the folders whose names start
                         with PREFIX, such as "shared/". Without it, the
                         server doesn't offer NAMESPACE
  --message FOLDER=PATH  add the file at PATH to INBOX or a folder --folder
                         names, after the synthetic messages. BODY[] returns
                         its bytes unchanged, even with no header or LF line
                         ends. Repeat it for more. FOLDER can't contain "=",
                         because PATH follows the first one
  --hold-from N          hold body fetches of each folder's synthetic messages
                         from the Nth on, until SIGUSR1
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	options, err := parseArgs(args)
	if err != nil {
		fmt.Fprintf(stderr, "%v\n\n%s", err, usage)
		return 2
	}

	// Registered before the address is printed, so a signal sent as soon as
	// the address arrives still does what it says.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	release := make(chan os.Signal, 1)
	signal.Notify(release, syscall.SIGUSR1)

	namespaces := ""
	if options.shared != "" {
		namespaces = fmt.Sprintf(`(("" "/")) (("%s" "/")) NIL`, options.shared)
	}
	double, err := imaptest.New(imaptest.Options{
		Security:   imaptest.ImplicitTLS,
		User:       options.user,
		Password:   options.password,
		SpecialUse: options.trash != "" || options.spam != "",
		Namespaces: namespaces,
	})
	if err != nil {
		fmt.Fprintf(stderr, "start the server: %v\n", err)
		return 1
	}
	err = serve(double, options, stdout, stop, release)
	if closeErr := double.Close(); closeErr != nil {
		err = errors.Join(err, fmt.Errorf("close the server: %w", closeErr))
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

// serve fills the mailbox, writes the CA, prints the address, and waits for
// a signal.
func serve(double *imaptest.Server, options options, stdout io.Writer, stop, release <-chan os.Signal) error {
	if err := double.WriteCA(options.caOut); err != nil {
		return fmt.Errorf("write the CA: %w", err)
	}
	holds, err := fill(double, options.folders, options.holdFrom)
	if err != nil {
		return fmt.Errorf("fill the mailbox: %w", err)
	}
	if options.trash != "" {
		double.SetSpecialUse(options.trash, imap.MailboxAttrTrash)
	}
	if options.spam != "" {
		double.SetSpecialUse(options.spam, imap.MailboxAttrJunk)
	}
	for index, m := range options.messages {
		body, err := os.ReadFile(m.path)
		if err != nil {
			return fmt.Errorf("read message %d: %w", index+1, err)
		}
		if _, err := double.AddRawMessage(m.folder, body, time.Time{}); err != nil {
			return fmt.Errorf("add message %d: %w", index+1, err)
		}
	}
	if _, err := fmt.Fprintln(stdout, double.Addr()); err != nil {
		return fmt.Errorf("print the address: %w", err)
	}
	for {
		select {
		case <-stop:
			return nil
		case <-release:
			for _, hold := range holds {
				hold.Release()
			}
		}
	}
}

type options struct {
	caOut    string
	user     string
	password string
	folders  folderList
	// trash and spam are empty to mark no folder.
	trash string
	spam  string
	// shared is empty to offer no NAMESPACE.
	shared   string
	messages messageList
	// holdFrom is 0 to hold nothing.
	holdFrom int
}

func parseArgs(args []string) (options, error) {
	var o options
	flags := flag.NewFlagSet("imaptestserver", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&o.caOut, "ca-out", "", "")
	flags.StringVar(&o.user, "user", "", "")
	flags.StringVar(&o.password, "password", "", "")
	flags.Var(&o.folders, "folder", "")
	flags.StringVar(&o.trash, "trash", "", "")
	flags.StringVar(&o.spam, "spam", "", "")
	flags.StringVar(&o.shared, "shared", "", "")
	flags.Var(&o.messages, "message", "")
	flags.IntVar(&o.holdFrom, "hold-from", 0, "")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	switch {
	case flags.NArg() != 0:
		return options{}, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	case o.caOut == "":
		return options{}, errors.New("--ca-out is required")
	case o.user == "" || o.password == "":
		return options{}, errors.New("--user and --password are required")
	case o.holdFrom < 0:
		return options{}, errors.New("--hold-from can't be negative")
	case !o.folders.has(o.trash) || !o.folders.has(o.spam):
		return options{}, errors.New("--trash and --spam need a folder that --folder names")
	}
	return o, nil
}

type folder struct {
	name  string
	count int
}

// folderList collects each --folder in the order given. LIST answers sorted
// by name whatever this order is.
type folderList []folder

func (l *folderList) String() string { return "" }

// has reports whether name is empty or one of the folders.
func (l *folderList) has(name string) bool {
	return name == "" || slices.ContainsFunc(*l, func(f folder) bool { return f.name == name })
}

func (l *folderList) Set(value string) error {
	at := strings.LastIndex(value, "=")
	if at < 1 {
		return fmt.Errorf("%q isn't NAME=COUNT", value)
	}
	count, err := strconv.Atoi(value[at+1:])
	if err != nil || count < 0 {
		return fmt.Errorf("%q has no count of 0 or more", value)
	}
	*l = append(*l, folder{name: value[:at], count: count})
	return nil
}

type message struct {
	folder string
	path   string
}

// messageList collects each --message in the order given, which is the order
// of their UIDs.
type messageList []message

func (l *messageList) String() string { return "" }

func (l *messageList) Set(value string) error {
	folder, path, found := strings.Cut(value, "=")
	if !found || folder == "" || path == "" {
		return fmt.Errorf("%q isn't FOLDER=PATH", value)
	}
	*l = append(*l, message{folder: folder, path: path})
	return nil
}

// fill creates each folder and adds its messages. Every message has
// different bytes, so each is its own entry in the archive. It returns the
// holds on each folder's messages from holdFrom on.
func fill(double *imaptest.Server, folders folderList, holdFrom int) ([]*imaptest.Hold, error) {
	var holds []*imaptest.Hold
	for index, f := range folders {
		// The double starts with an INBOX.
		if !strings.EqualFold(f.name, "INBOX") {
			if err := double.AddFolder(f.name); err != nil {
				return nil, fmt.Errorf("add folder %d: %w", index+1, err)
			}
		}
		for n := 1; n <= f.count; n++ {
			body := fmt.Sprintf("From: sender@example.test\r\n"+
				"To: mailbox@example.test\r\n"+
				"Subject: Synthetic message %d in folder %d\r\n"+
				"Message-ID: <%d.%d@example.test>\r\n"+
				"\r\n"+
				"Synthetic message %d in folder %d.\r\n",
				n, index+1, n, index+1, n, index+1)
			uid, err := double.AddMessage(f.name, []byte(body), time.Time{})
			if err != nil {
				return nil, fmt.Errorf("add message %d to folder %d: %w", n, index+1, err)
			}
			if holdFrom > 0 && n >= holdFrom {
				holds = append(holds, double.HoldBody(f.name, uid))
			}
		}
	}
	return holds, nil
}
