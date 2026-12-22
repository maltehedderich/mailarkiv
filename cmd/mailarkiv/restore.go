package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/backup"
)

// Restore refusal messages are written to stderr.
const (
	msgTargetSymlink  = "The restore target is a symbolic link. Name a new or empty directory."
	msgTargetNotDir   = "The restore target isn't a directory. Name a new or empty directory."
	msgTargetNotEmpty = "The restore target isn't empty. Name a new or empty directory."
	msgTargetNoParent = "The restore target's parent directory doesn't exist."
	msgInputNotFile   = "The backup file isn't a regular file."
	msgNotBackup      = "That isn't a MailArkiv backup."
	msgNewerFormat    = "That backup was made by a newer MailArkiv. Restore it with that version."
	msgRestoreAgain   = "Remove the data directory, then restore again."
)

// restoreArchive fills a new or empty data directory from a backup. No
// server can use the directory until it finishes, because every command
// refuses its marker.
func restoreArchive(args []string) int {
	flags := newFlagSet("restore")
	dataDir := flags.String("data-dir", "", "")
	inputPath := flags.String("input", "", "")
	fromStdin := flags.Bool("stdin", false, "")
	if err := flags.Parse(args); err != nil {
		return badArgs()
	}
	inputSet := isSet(flags, "input")
	if *dataDir == "" || flags.NArg() != 0 || inputSet == *fromStdin || (inputSet && *inputPath == "") {
		return badArgs()
	}
	if _, err := backup.CheckRestoreTarget(*dataDir); err != nil {
		if refusal := restoreRefusal(err); refusal != "" {
			return refuse(refusal)
		}
		return refuse("The restore target couldn't be read: " + terminalSafe(err.Error()))
	}

	input := io.Reader(os.Stdin)
	if inputSet {
		// Checked before the open, so a FIFO can't block it.
		info, err := os.Stat(*inputPath)
		if err != nil {
			return refuse("The backup file couldn't be opened: " + terminalSafe(err.Error()))
		}
		if !info.Mode().IsRegular() {
			return refuse(msgInputNotFile)
		}
		file, err := os.Open(*inputPath)
		if err != nil {
			return refuse("The backup file couldn't be opened: " + terminalSafe(err.Error()))
		}
		// Opened for reading only, so closing it can't lose anything.
		defer file.Close()
		input = file
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// The first signal stops the restore between entries. Without the
	// handler, a second one ends the process the default way.
	context.AfterFunc(ctx, stop)

	result, err := backup.Restore(ctx, backup.RestoreOptions{
		DataDir: *dataDir,
		Input:   bufio.NewReaderSize(input, 1<<20),
		Now:     time.Now,
		Progress: func(progress backup.RestoreProgress) {
			fmt.Fprintf(os.Stderr, "So far: %d originals restored (%s).\n", progress.OriginalsRestored, humanBytes(progress.BytesWritten))
		},
	})
	if err != nil {
		if refusal := restoreRefusal(err); refusal != "" {
			return refuse(refusal)
		}
		message := fmt.Sprintf("The restore stopped: %s.", stopReason(err, false))
		if _, statErr := os.Lstat(filepath.Join(*dataDir, archive.RestoreInProgressFile)); statErr == nil {
			message += "\n" + msgRestoreAgain
		}
		return refuse(message)
	}

	fmt.Printf("Messages in catalog: %d\nOriginals restored:  %d\nOriginals omitted:   %d\n",
		result.MessagesInCatalog, result.OriginalsRestored, result.OriginalsOmitted)
	fmt.Printf("Bytes written:       %d (%s)\nTime taken:          %s\n",
		result.BytesWritten, humanBytes(result.BytesWritten), result.Duration.Round(100*time.Millisecond))
	if result.OriginalsOmitted > 0 {
		fmt.Printf("\nThis backup omitted %d originals. Start MailArkiv and run Check integrity on the Status screen to review them.\n",
			result.OriginalsOmitted)
	}
	return 0
}

// restoreRefusal is the message for an error that refused the restore before
// it changed anything, or "".
func restoreRefusal(err error) string {
	switch {
	case errors.Is(err, backup.ErrTargetSymlink):
		return msgTargetSymlink
	case errors.Is(err, backup.ErrTargetNotDir):
		return msgTargetNotDir
	case errors.Is(err, archive.ErrRestoreInProgress):
		return msgUnfinishedRestore
	case errors.Is(err, backup.ErrTargetNotEmpty):
		return msgTargetNotEmpty
	case errors.Is(err, backup.ErrTargetParentMissing):
		return msgTargetNoParent
	case errors.Is(err, backup.ErrNotOwner):
		return msgNotOwner
	case errors.Is(err, backup.ErrNotBackup):
		return msgNotBackup
	case errors.Is(err, backup.ErrNewerFormat):
		return msgNewerFormat
	}
	return ""
}

// restoreRefusalFor returns the refusal for a data directory that holds an
// unfinished restore, or "".
func restoreRefusalFor(dataDir string) string {
	err := archive.CheckNotRestoring(dataDir)
	if errors.Is(err, archive.ErrRestoreInProgress) {
		return msgUnfinishedRestore
	}
	if err != nil {
		return "The data directory couldn't be read: " + terminalSafe(err.Error())
	}
	return ""
}
