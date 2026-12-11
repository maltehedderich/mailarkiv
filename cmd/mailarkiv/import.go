package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/bulkimport"
	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// Import refusal messages are written to stderr.
const (
	msgSourceLabel = "Source labels must have 1 to 100 characters and no control characters."
	msgNoArchive   = "That data directory holds no archive."
	msgNotArchive  = "That file isn't a tar, tar.gz, or ZIP file."
	msgZIPEnd      = "That ZIP file can't be read. Its end is missing or damaged."
	msgDamaged     = "The archive ends early or is damaged. Nothing was imported."
)

// exitRejected is an import that read every entry and rejected at least one.
const exitRejected = 3

// importArchive runs beside a server, so it takes no lock: SQLite orders the
// catalog writes, and capture is safe against concurrent captures of the
// same bytes.
func importArchive(args []string) int {
	flags := flag.NewFlagSet("import", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dataDir := flags.String("data-dir", "", "")
	source := flags.String("source", "", "")
	if err := flags.Parse(args); err != nil {
		return badArgs()
	}
	if *dataDir == "" || *source == "" || flags.NArg() != 1 {
		return badArgs()
	}
	label, err := bulkimport.ParseSourceLabel(*source)
	if err != nil {
		return refuse(msgSourceLabel)
	}
	if refusal := checkImportDataDir(*dataDir); refusal != "" {
		return refuse(refusal)
	}

	file, err := bulkimport.Open(flags.Arg(0))
	switch {
	case errors.Is(err, bulkimport.ErrNotArchive):
		return refuse(msgNotArchive)
	case errors.Is(err, bulkimport.ErrZIPEndDamaged):
		return refuse(msgZIPEnd)
	case err != nil:
		return refuse("The archive file couldn't be opened: " + terminalSafe(err.Error()))
	}
	// Opened for reading only, so closing it can't lose anything.
	defer file.Close()
	// Before the signal handler, so a signal during the check ends the
	// process at once. Nothing is stored yet.
	if file.NeedsCheck() {
		fmt.Fprintln(os.Stderr, "Checking the archive file…")
		err := file.Check()
		switch {
		case errors.Is(err, bulkimport.ErrDamaged):
			return refuse(msgDamaged)
		case err != nil:
			return refuse("The archive file couldn't be read: " + terminalSafe(err.Error()))
		}
	}

	db, err := sqlitedb.Open(filepath.Join(*dataDir, "catalog.db"))
	if err != nil {
		return refuse("The catalog couldn't be opened: " + terminalSafe(err.Error()))
	}
	code := importInto(*dataDir, db, file, label)
	if err := db.Close(); err != nil {
		return refuse("The catalog couldn't be closed: " + terminalSafe(err.Error()))
	}
	return code
}

// checkImportDataDir returns the refusal for a data directory the import
// can't use, or "". The import never creates one, so a mistyped path can't
// start a second, empty archive.
func checkImportDataDir(dataDir string) string {
	info, err := os.Stat(dataDir)
	if errors.Is(err, fs.ErrNotExist) {
		return msgNoArchive
	}
	if err != nil {
		return "The data directory couldn't be read: " + terminalSafe(err.Error())
	}
	if refusal := ownerRefusal(info); refusal != "" {
		return refusal
	}
	_, err = os.Stat(filepath.Join(dataDir, "catalog.db"))
	if errors.Is(err, fs.ErrNotExist) {
		return msgNoArchive
	}
	if err != nil {
		return "The data directory couldn't be read: " + terminalSafe(err.Error())
	}
	return ""
}

func importInto(dataDir string, db *sqlitedb.DB, file *bulkimport.File, label bulkimport.SourceLabel) int {
	// Capture's diagnostic lines, as serve writes them. They hold no names.
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	originals, err := archive.Open(dataDir, db, opstatus.New(logger, time.Now), logger, time.Now)
	if err != nil {
		return refuse("The data directory couldn't be prepared: " + terminalSafe(err.Error()))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// The first signal stops the import after the entry in progress. Without
	// the handler, a second one ends the process the default way.
	context.AfterFunc(ctx, stop)

	report := bulkimport.Run(ctx, originals, file, label, time.Now, func(counts bulkimport.Counts) {
		fmt.Fprintf(os.Stderr, "So far: imported %d, duplicates %d, rejected %d, ignored %d.\n",
			counts.Imported, counts.Duplicates, counts.Rejected, counts.Ignored)
	})

	writeReport(os.Stdout, report)
	switch {
	case report.Stop != nil:
		fmt.Fprint(os.Stderr, formatStop(*report.Stop))
		return exitFailed
	case report.Counts.Rejected > 0:
		return exitRejected
	default:
		return 0
	}
}

// writeReport writes the report for stdout: the counts in plain digits, then
// the rejected entries the import kept and how many more there were.
func writeReport(w io.Writer, report bulkimport.Report) {
	fmt.Fprintf(w, "Imported:   %d\nDuplicates: %d\nRejected:   %d\nIgnored:    %d\n",
		report.Imported, report.Duplicates, report.Counts.Rejected, report.Ignored)
	if report.Counts.Rejected == 0 {
		return
	}
	fmt.Fprint(w, "\nRejected entries:\n")
	for _, rejection := range report.Rejected {
		fmt.Fprintf(w, "  %s: %s\n", terminalSafe(rejection.EntryPath), rejectionWords(rejection.Reason))
	}
	if more := report.Counts.Rejected - len(report.Rejected); more > 0 {
		fmt.Fprintf(w, "  …and %d more.\n", more)
	}
}

// formatStop is what stderr says when the import stopped.
func formatStop(stop bulkimport.Stop) string {
	var out strings.Builder
	fmt.Fprintf(&out, "The import stopped: %s.\n", stopWords(stop))
	if stop.EntryPath != nil {
		fmt.Fprintf(&out, "It stopped at %s.\n", terminalSafe(*stop.EntryPath))
	}
	out.WriteString("Run the same command again to continue. Entries already imported count as duplicates.\n")
	return out.String()
}

func rejectionWords(reason bulkimport.RejectReason) string {
	switch reason {
	case bulkimport.Empty:
		return "empty"
	case bulkimport.NoMailHeader:
		return "no header line"
	case bulkimport.TooLarge:
		return "larger than 150,000,000 bytes"
	case bulkimport.Damaged:
		return "damaged or cut short"
	case bulkimport.Unsupported:
		return "compressed or encrypted in a way MailArkiv can't read"
	default:
		panic(fmt.Sprintf("unknown rejection %q", reason))
	}
}

func stopWords(stop bulkimport.Stop) string {
	switch stop.Reason {
	case bulkimport.ArchiveDamaged:
		return "the archive ends early or is damaged"
	case bulkimport.ReadFailed:
		return "the archive file couldn't be read: " + terminalSafe(stop.Err.Error())
	case bulkimport.StorageFull:
		return "the data directory's disk is full"
	case bulkimport.StorageWriteFailed:
		return "a stored original couldn't be written"
	case bulkimport.CatalogWriteFailed:
		return "the catalog couldn't be written"
	case bulkimport.CatalogReadFailed:
		return "the catalog couldn't be read"
	case bulkimport.Interrupted:
		return "it was interrupted"
	default:
		panic(fmt.Sprintf("unknown stop %q", stop.Reason))
	}
}

// terminalSafe escapes what a terminal could act on in text from an archive
// file or the system: control characters, bidirectional controls, and line
// and paragraph separators print as \u and four hex digits. A backslash
// prints doubled, so an escape can't be forged. Invalid UTF-8 prints as
// U+FFFD.
func terminalSafe(s string) string {
	var out strings.Builder
	for _, r := range s {
		switch {
		case r == '\\':
			out.WriteString(`\\`)
		case unicode.IsControl(r), isBidiControl(r), r == 0x2028, r == 0x2029:
			fmt.Fprintf(&out, `\u%04X`, r)
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

// isBidiControl reports the characters that change the direction of the
// text around them: ALM, LRM, RLM, the embeddings and overrides, and the
// isolates.
func isBidiControl(r rune) bool {
	return r == 0x061C || r == 0x200E || r == 0x200F || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069)
}
