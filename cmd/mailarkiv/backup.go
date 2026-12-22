package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/backup"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// Backup and restore refusal messages are written to stderr.
const (
	msgUnfinishedRestore = "That data directory holds an unfinished restore. Remove it and restore again."
	msgOutputExists      = "The backup output path already exists."
	msgOutputInside      = "The backup file can't be inside the data directory."
	msgOutputDirMissing  = "The backup output's directory doesn't exist."
	msgNewerCatalog      = "That catalog was made by a newer MailArkiv. Back it up with that version."
)

// maxOmittedShown is how many omitted originals the backup report lists.
const maxOmittedShown = 1000

// backupArchive runs beside a server: it copies the catalog in one read
// transaction and takes no lock.
func backupArchive(args []string) int {
	flags := newFlagSet("backup")
	dataDir := flags.String("data-dir", "", "")
	output := flags.String("output", "", "")
	toStdout := flags.Bool("stdout", false, "")
	if err := flags.Parse(args); err != nil {
		return badArgs()
	}
	outputSet := isSet(flags, "output")
	if *dataDir == "" || flags.NArg() != 0 || outputSet == *toStdout || (outputSet && *output == "") {
		return badArgs()
	}
	if err := backup.CheckDataDir(*dataDir); err != nil {
		return refuse(backupRefusal(err))
	}
	if outputSet {
		if err := backup.CheckOutput(*dataDir, *output); err != nil {
			return refuse(backupRefusal(err))
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// The first signal stops the backup and removes its snapshot. Without the
	// handler, a second one ends the process the default way.
	context.AfterFunc(ctx, stop)

	report := os.Stdout
	var file *os.File
	open := func() (io.Writer, error) {
		if !outputSet {
			return os.Stdout, nil
		}
		var err error
		file, err = os.OpenFile(*output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		return file, err
	}
	if *toStdout {
		report = os.Stderr
		// A reader that goes away then fails the write with EPIPE, and the
		// backup stops with a reason, instead of the process dying silently.
		signal.Ignore(syscall.SIGPIPE)
	}

	result, err := backup.Run(ctx, backup.Options{
		DataDir: *dataDir,
		Open:    open,
		Now:     time.Now,
		Progress: func(progress backup.Progress) {
			fmt.Fprintf(os.Stderr, "So far: %d of %d originals backed up, %d omitted (%s).\n",
				progress.OriginalsIncluded, progress.MessagesInCatalog, progress.OriginalsOmitted, humanBytes(progress.BytesWritten))
		},
	})
	if err == nil && file != nil {
		err = finishOutput(file)
	} else if file != nil {
		// The file stays: it holds no completion record, so restore refuses
		// it. Closing it can't lose anything restore would accept.
		file.Close()
	}
	if err != nil {
		if refusal := backupRefusal(err); refusal != "" {
			return refuse(refusal)
		}
		return refuse(fmt.Sprintf("The backup stopped: %s.", stopReason(err, *toStdout)))
	}

	writeBackupReport(report, result)
	if result.Omitted.Total() > 0 {
		return exitPartial
	}
	return 0
}

func isSet(flags *flag.FlagSet, name string) bool {
	set := false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}

// finishOutput makes the backup file and its directory entry durable before
// the report says the backup is done.
func finishOutput(file *os.File) error {
	err := file.Sync()
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(file.Name()))
	if err != nil {
		return err
	}
	err = dir.Sync()
	return errors.Join(err, dir.Close())
}

// backupRefusal is the message for an error that refused the backup before it
// wrote anything, or "".
func backupRefusal(err error) string {
	switch {
	case errors.Is(err, backup.ErrNoArchive):
		return msgNoArchive
	case errors.Is(err, backup.ErrNotOwner):
		return msgNotOwner
	case errors.Is(err, archive.ErrRestoreInProgress):
		return msgUnfinishedRestore
	case errors.Is(err, backup.ErrOutputInsideDataDir):
		return msgOutputInside
	case errors.Is(err, backup.ErrOutputParentMissing):
		return msgOutputDirMissing
	case errors.Is(err, backup.ErrOutputExists):
		return msgOutputExists
	case errors.Is(err, sqlitedb.ErrNewerDatabase):
		return msgNewerCatalog
	}
	return ""
}

// stopReason says why a backup or restore stopped, for the stop line.
func stopReason(err error, toStdout bool) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "it was interrupted"
	case errors.Is(err, syscall.ENOSPC):
		return "the disk is full"
	case toStdout && errors.Is(err, syscall.EPIPE):
		return "standard output was closed"
	}
	return terminalSafe(err.Error())
}

// writeBackupReport writes the counts, then the omitted originals by message
// ID. It names no subject, address, or file.
func writeBackupReport(w io.Writer, result backup.Result) {
	fmt.Fprintf(w, "Messages in catalog: %d\nOriginals backed up: %d\nOriginals omitted:   %d\n",
		result.MessagesInCatalog, result.OriginalsIncluded, result.Omitted.Total())
	fmt.Fprintf(w, "Bytes written:       %d (%s)\nTime taken:          %s\n",
		result.BytesWritten, humanBytes(result.BytesWritten), result.Duration.Round(100*time.Millisecond))
	omitted := result.Omitted.Total()
	if omitted == 0 {
		return
	}
	shown := result.OmittedOriginals[:min(len(result.OmittedOriginals), maxOmittedShown)]
	fmt.Fprintf(w, "\nOmitted originals (showing %d of %d):\n", len(shown), omitted)
	for _, original := range shown {
		fmt.Fprintf(w, "  message %d: %s\n", original.MessageID, omittedWords(original.Reason))
	}
	if more := omitted - int64(len(shown)); more > 0 {
		fmt.Fprintf(w, "... and %d more omitted originals.\n", more)
	}
}

func omittedWords(reason backup.OmittedReason) string {
	switch reason {
	case backup.OmittedMissing:
		return "missing"
	case backup.OmittedDamaged:
		return "damaged"
	case backup.OmittedDeletedDuringBackup:
		return "deleted during backup"
	default:
		panic(fmt.Sprintf("unknown omission %q", reason))
	}
}

// humanBytes writes n in decimal units with one decimal: 9842176 is 9.8 MB.
func humanBytes(n int64) string {
	if n < 1000 {
		return fmt.Sprintf("%d B", n)
	}
	value := float64(n)
	for _, unit := range []string{"kB", "MB", "GB", "TB"} {
		value /= 1000
		if value < 999.95 || unit == "TB" {
			return fmt.Sprintf("%.1f %s", value, unit)
		}
	}
	panic("unreachable")
}
