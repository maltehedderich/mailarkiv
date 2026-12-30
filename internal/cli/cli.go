// Package cli is the mailarkiv command line: serve, and the commands that work
// on an archive beside it.
package cli

import (
	"flag"
	"fmt"
	"io"
	"os"
	"syscall"

	"github.com/maltehedderich/mailarkiv/internal/processing"
	"golang.org/x/term"
)

const (
	exitFailed  = 1
	exitBadArgs = 2
	// exitPartial is a command that finished but left something out: an
	// import that rejected entries, or a backup that omitted originals.
	exitPartial = 3

	usage = `Usage:
  mailarkiv serve --data-dir DIR [--listen ADDR] [--key-file PATH]
                  [--smtp-listen ADDR [--smtp-cert PATH --smtp-key PATH]]
  mailarkiv account create --data-dir DIR EMAIL
  mailarkiv account create --no-password --data-dir DIR EMAIL
  mailarkiv account set-password --data-dir DIR EMAIL
  mailarkiv account disable --data-dir DIR EMAIL
  mailarkiv account enable --data-dir DIR EMAIL
  mailarkiv key create --data-dir DIR PATH
  mailarkiv key create --stdout
  mailarkiv import --data-dir DIR --source LABEL FILE
  mailarkiv backup --data-dir DIR --output PATH
  mailarkiv backup --data-dir DIR --stdout
  mailarkiv restore --data-dir DIR --input FILE
  mailarkiv restore --data-dir DIR --stdin

Options:
  --data-dir DIR      Directory that holds the archive. Required.
  --listen ADDR       Address to listen on. Default: ` + defaultListen + `
  --smtp-listen ADDR  Address to receive mail on over SMTP. Without it, no SMTP port opens.
  --smtp-cert PATH    Certificate chain for the SMTP port, in PEM. Without it, a temporary one is made at each start.
  --smtp-key PATH     Private key of that certificate, in PEM.
  --key-file PATH     Key file for stored IMAP passwords (or MAILARKIV_KEY_FILE). Required for collection.
  --stdout            Write a new key, or a backup, to standard output instead of a file.
  --source LABEL      Label for an import's history entries, such as the archiver's name.
  --output PATH       File to write a backup to. It must not exist.
  --input FILE        Backup file to restore.
  --stdin             Read a backup from standard input.

account create and account set-password ask for the password. Without a
terminal, they read one line from stdin. The password is never an argument.
With --no-password, account create asks for nothing, and until a password is
set, the account can sign in only through a provider.

The first account can also be created in the browser. If MAILARKIV_SETUP_CODE is
set, serve asks for that code there. Without it, whoever comes first can create
the account.

restore fills a new or empty data directory. A backup holds no IMAP password
key: keep the key file apart, and pass it to serve after a restore.
`
)

// Main runs the command line and exits. A program's main function calls it and
// does nothing else. extend is nil when the program adds nothing to serve.
func Main(extend Extend) {
	// First, so nothing this process creates is readable by other users.
	syscall.Umask(0o077)
	os.Exit(run(os.Args[1:], extend))
}

func run(args []string, extend Extend) int {
	if len(args) == 0 {
		return badArgs()
	}
	switch args[0] {
	case "serve":
		return serve(args[1:], extend)
	case "account":
		return account(args[1:])
	case "key":
		return key(args[1:])
	case "import":
		return importArchive(args[1:])
	case "backup":
		return backupArchive(args[1:])
	case "restore":
		return restoreArchive(args[1:])
	case "parse-worker":
		// Internal, so the usage text doesn't name it. The server starts it
		// with pipes; someone typing it at a terminal gets the usage text.
		if len(args) != 1 || term.IsTerminal(int(os.Stdin.Fd())) {
			return badArgs()
		}
		return processing.RunWorker(os.Stdin, os.Stdout)
	default:
		return badArgs()
	}
}

func newFlagSet(name string) *flag.FlagSet {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	return flags
}

func badArgs() int {
	fmt.Fprint(os.Stderr, usage)
	return exitBadArgs
}
