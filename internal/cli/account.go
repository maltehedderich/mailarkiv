package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/maltehedderich/mailarkiv/internal/identity"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// CLI refusal messages are written to stderr.
const (
	msgInvalidAddress   = "That email address isn't valid."
	msgAddressLong      = "Email addresses must be at most 1024 bytes."
	msgAccountExists    = "An account with that email address already exists."
	msgNoAccount        = "No account has that email address."
	msgNotDisabled      = "That account isn't disabled. Nothing changed."
	msgPasswordShort    = "Passwords must have at least 12 characters."
	msgPasswordLong     = "Passwords must be at most 4096 bytes."
	msgPasswordEncoding = "Passwords must contain valid UTF-8 text."
	msgNoMatch          = "The passwords don't match."
	msgNotOwner         = "Run this as the user that owns the data directory."
)

var (
	errNotOwner        = errors.New("not the data directory's owner")
	errPasswordsDiffer = errors.New("the passwords differ")
)

func account(args []string) int {
	if len(args) == 0 {
		return badArgs()
	}
	switch args[0] {
	case "create":
		return accountCreate(args[1:])
	case "set-password":
		return accountSetPassword(args[1:])
	case "disable":
		return accountDisable(args[1:])
	case "enable":
		return accountEnable(args[1:])
	default:
		return badArgs()
	}
}

func accountCreate(args []string) int {
	flags := newFlagSet("account")
	noPassword := flags.Bool("no-password", false, "")
	target, code := parseAccountTarget(flags, args, true)
	if code != 0 {
		return code
	}
	const failed = "The account wasn't created"
	if *noPassword {
		code = target.change(failed, func(id *identity.Identity) error {
			return id.CreateAccountWithoutPassword(context.Background(), target.address)
		})
		if code != 0 {
			return code
		}
		fmt.Printf("Created the account %s without a password. Until you set one, it can sign in only through a provider.\n", target.address)
		return 0
	}
	password, code := askPassword()
	if code != 0 {
		return code
	}
	code = target.change(failed, func(id *identity.Identity) error {
		return id.CreateAccount(context.Background(), target.address, password)
	})
	if code != 0 {
		return code
	}
	fmt.Printf("Created the account %s.\n", target.address)
	return 0
}

func accountSetPassword(args []string) int {
	target, code := parseAccountTarget(newFlagSet("account"), args, false)
	if code != 0 {
		return code
	}
	password, code := askPassword()
	if code != 0 {
		return code
	}
	var disabled bool
	code = target.change("The password wasn't set", func(id *identity.Identity) (err error) {
		disabled, err = id.SetPassword(context.Background(), target.address, password)
		return err
	})
	if code != 0 {
		return code
	}
	fmt.Printf("Set a new password for %s.\n", target.address)
	if disabled {
		fmt.Println("The account is still disabled. To undo that, run mailarkiv account enable.")
	}
	return 0
}

func accountDisable(args []string) int {
	target, code := parseAccountTarget(newFlagSet("account"), args, false)
	if code != 0 {
		return code
	}
	code = target.change("The account wasn't disabled", func(id *identity.Identity) error {
		return id.Disable(context.Background(), target.address)
	})
	if code != 0 {
		return code
	}
	fmt.Printf("Disabled the account %s. Its sessions have ended.\n", target.address)
	return 0
}

func accountEnable(args []string) int {
	target, code := parseAccountTarget(newFlagSet("account"), args, false)
	if code != 0 {
		return code
	}
	code = target.change("The account wasn't enabled", func(id *identity.Identity) error {
		return id.Enable(context.Background(), target.address)
	})
	if code != 0 {
		return code
	}
	fmt.Printf("Enabled the account %s. Its next provider sign-in is matched by address again.\n", target.address)
	return 0
}

// accountTarget is the account a command names and the data directory that
// holds it.
type accountTarget struct {
	dataDir string
	address string
}

// parseAccountTarget reads the arguments every account command takes, and
// checks that the command may use the data directory. A code other than 0 ends
// the command, which has then said why. flags holds what only this command
// takes.
//
// makeDataDir creates a missing data directory, because a first account can
// start an archive. The other commands can't, so they never make a second,
// empty archive from a mistyped path.
func parseAccountTarget(flags *flag.FlagSet, args []string, makeDataDir bool) (target accountTarget, code int) {
	dataDir := flags.String("data-dir", "", "")
	if err := flags.Parse(args); err != nil {
		return accountTarget{}, badArgs()
	}
	// The password is never an argument, so a second one is a usage error.
	if *dataDir == "" || flags.NArg() != 1 {
		return accountTarget{}, badArgs()
	}
	address, err := identity.ParseAddress(flags.Arg(0))
	if errors.Is(err, identity.ErrAddressTooLong) {
		return accountTarget{}, refuse(msgAddressLong)
	}
	if err != nil {
		return accountTarget{}, refuse(msgInvalidAddress)
	}

	if makeDataDir {
		if err := os.MkdirAll(*dataDir, 0o700); err != nil {
			return accountTarget{}, refuse(fmt.Sprintf("The data directory couldn't be created: %v", err))
		}
	}
	info, err := os.Stat(*dataDir)
	if err != nil {
		return accountTarget{}, refuse(fmt.Sprintf("The data directory couldn't be read: %v", err))
	}
	if refusal := ownerRefusal(info); refusal != "" {
		return accountTarget{}, refuse(refusal)
	}
	if refusal := restoreRefusalFor(*dataDir); refusal != "" {
		return accountTarget{}, refuse(refusal)
	}
	return accountTarget{dataDir: *dataDir, address: address}, 0
}

// askPassword reads the new password. A code other than 0 ends the command,
// which has then said why.
func askPassword() (password string, code int) {
	password, err := readPassword()
	if errors.Is(err, errPasswordsDiffer) {
		return "", refuse(msgNoMatch)
	}
	if err != nil {
		return "", refuse(fmt.Sprintf("The password couldn't be read: %v", err))
	}
	return password, 0
}

// change runs fn on the archive's accounts and returns the exit code. It says
// why fn failed. failed starts the line for an error without a message of its
// own.
func (target accountTarget) change(failed string, fn func(id *identity.Identity) error) int {
	db, err := sqlitedb.Open(filepath.Join(target.dataDir, "catalog.db"))
	if err != nil {
		return refuse(fmt.Sprintf("The catalog couldn't be opened: %v", err))
	}
	err = fn(identity.New(db, time.Now))
	if closeErr := db.Close(); err == nil && closeErr != nil {
		err = fmt.Errorf("close the catalog: %w", closeErr)
	}
	switch {
	case errors.Is(err, identity.ErrAccountExists):
		return refuse(msgAccountExists)
	case errors.Is(err, identity.ErrNoAccount):
		return refuse(msgNoAccount)
	case errors.Is(err, identity.ErrNotDisabled):
		return refuse(msgNotDisabled)
	case errors.Is(err, identity.ErrPasswordTooShort):
		return refuse(msgPasswordShort)
	case errors.Is(err, identity.ErrPasswordTooLong):
		return refuse(msgPasswordLong)
	case errors.Is(err, identity.ErrPasswordEncoding):
		return refuse(msgPasswordEncoding)
	case err != nil:
		return refuse(fmt.Sprintf("%s: %v", failed, err))
	}
	return 0
}

// ownerRefusal returns the refusal for a data directory that the current user
// doesn't own, or "".
func ownerRefusal(info os.FileInfo) string {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "The data directory's owner couldn't be read."
	}
	if err := checkOwner(stat.Uid, os.Geteuid()); err != nil {
		return msgNotOwner
	}
	return ""
}

// checkOwner allows only the data directory's owner. Root is refused on another
// user's directory too: sudo would leave root-owned catalog files behind that
// the service user can't open.
func checkOwner(dirUID uint32, currentUID int) error {
	if currentUID < 0 || uint32(currentUID) != dirUID {
		return errNotOwner
	}
	return nil
}

// readPassword asks twice with echo off on a terminal. Otherwise it reads one
// line from stdin, so scripts and tests can drive the command.
func readPassword() (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r"), nil
	}

	first, err := askHidden(fd, "Password: ")
	if err != nil {
		return "", err
	}
	second, err := askHidden(fd, "Repeat the password: ")
	if err != nil {
		return "", err
	}
	if !bytes.Equal(first, second) {
		return "", errPasswordsDiffer
	}
	return string(first), nil
}

func askHidden(fd int, prompt string) ([]byte, error) {
	fmt.Fprint(os.Stderr, prompt)
	password, err := term.ReadPassword(fd)
	// The terminal didn't echo the Enter key, so end the prompt's line here.
	fmt.Fprintln(os.Stderr)
	return password, err
}

func refuse(message string) int {
	fmt.Fprintln(os.Stderr, message)
	return exitFailed
}
