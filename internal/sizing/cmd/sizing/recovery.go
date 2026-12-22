package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/backup"
	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
)

// targetRecovery is how long an integrity check, a backup, and a restore may
// each take at the supported size.
const targetRecovery = 4 * time.Hour

// recoveryStep is one timed step. The peak is this process's, which runs
// every step itself.
type recoveryStep struct {
	name       string
	took       time.Duration
	memoryPeak int64
}

// recoveryFindings is what one recovery run found.
type recoveryFindings struct {
	messages      int64
	backupBytes   int64
	restoredBytes int64
	steps         []recoveryStep
	versions      versions
	host          string
}

// measureRecovery times an integrity check, a backup, and a restore of the
// data directory, and appends the results to o.results. The backup and the
// restored copy go beside the data directory, and are removed at the end.
func measureRecovery(ctx context.Context, o measureOptions) (err error) {
	root, err := repositoryRoot()
	if err != nil {
		return err
	}
	catalog := filepath.Join(o.dataDir, "catalog.db")
	if _, err := os.Stat(catalog); err != nil {
		return fmt.Errorf("run sizing seed first: %w", err)
	}
	backupPath := filepath.Clean(o.dataDir) + "-backup.tar"
	restoredDir := filepath.Clean(o.dataDir) + "-restored"
	for _, path := range []string{backupPath, restoredDir} {
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("remove %s first, which an earlier run left", path)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	defer func() {
		err = errors.Join(err, os.RemoveAll(backupPath), os.RemoveAll(restoredDir))
	}()

	result := recoveryFindings{host: hostDescription()}
	if result.versions, err = readVersions(ctx, filepath.Join(root, searchProgram), o.dataDir); err != nil {
		return err
	}
	db, err := sqlitedb.Open(catalog)
	if err != nil {
		return err
	}
	defer db.Close()
	status := opstatus.New(o.logger, time.Now)
	originals, err := archive.Open(o.dataDir, db, status, o.logger, time.Now)
	if err != nil {
		return err
	}

	for _, step := range []struct {
		name string
		run  func() error
	}{
		{"Check integrity", func() error { return checkIntegrity(ctx, originals, status, o.out) }},
		{"Backup", func() error {
			written, err := writeBackup(ctx, o.dataDir, backupPath, o.out)
			result.messages, result.backupBytes = written.MessagesInCatalog, written.BytesWritten
			return err
		}},
		{"Restore", func() error {
			restored, err := restoreBackup(ctx, backupPath, restoredDir, o.out)
			result.restoredBytes = restored.BytesWritten
			return err
		}},
	} {
		fmt.Fprintf(o.out, "%s started\n", step.name)
		measured, err := measureStep(step.name, step.run)
		if err != nil {
			return fmt.Errorf("%s: %w", step.name, err)
		}
		// A run that fails later still leaves this number.
		fmt.Fprintf(o.out, "%s took %s\n", step.name, formatDuration(measured.took))
		result.steps = append(result.steps, measured)
	}

	if err := appendSection(o.results, recoverySection(result)); err != nil {
		return err
	}
	fmt.Fprintf(o.out, "Appended the results to %s\n", o.results)
	return nil
}

// measureStep times run and reads this process's allocated memory every
// memoryEvery while it runs.
func measureStep(name string, run func() error) (recoveryStep, error) {
	// Memory an earlier step no longer uses would count towards this one.
	debug.FreeOSMemory()
	step := recoveryStep{name: name}
	pid := os.Getpid()
	var err error
	if step.memoryPeak, err = rssAnon(pid); err != nil {
		return step, err
	}

	finished := make(chan struct{})
	var sampleErr error
	var wg sync.WaitGroup
	wg.Go(func() {
		ticker := time.NewTicker(memoryEvery)
		defer ticker.Stop()
		for {
			select {
			case <-finished:
				return
			case <-ticker.C:
				bytes, err := rssAnon(pid)
				if err != nil {
					sampleErr = err
					return
				}
				step.memoryPeak = max(step.memoryPeak, bytes)
			}
		}
	})
	started := time.Now()
	err = run()
	step.took = time.Since(started)
	close(finished)
	wg.Wait()
	return step, errors.Join(err, sampleErr)
}

// checkIntegrity runs the check that the status screen starts. It fails on
// any finding, because numbers from a damaged archive don't describe a
// normal check.
func checkIntegrity(ctx context.Context, originals *archive.Archive, status *opstatus.Status, out io.Writer) error {
	running, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { originals.RunIntegrityChecks(running) })
	defer wg.Wait()
	defer stop()

	started := time.Now()
	originals.StartIntegrityCheck(ctx)
	err := waitUntil(ctx, status, out, func() (bool, error) {
		return status.Snapshot().Integrity.State != opstatus.IntegrityRunning, nil
	}, func() (string, error) {
		check := status.Snapshot().Integrity
		return fmt.Sprintf("Checked %d of %d originals after %s",
			check.Checked, check.Total, formatDuration(time.Since(started))), nil
	})
	if err != nil {
		return err
	}
	check := status.Snapshot().Integrity
	if check.State != opstatus.IntegrityFinished {
		return fmt.Errorf("the check stopped: %s", check.StopCause)
	}
	if check.Counts != (opstatus.IntegrityCounts{}) {
		return errors.New("the check found problems, so its numbers aren't valid; the log has the details")
	}
	return nil
}

// writeBackup backs the data directory up to path and flushes the file, as
// the backup command does before it reports success.
func writeBackup(ctx context.Context, dataDir, path string, out io.Writer) (backup.Result, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return backup.Result{}, err
	}
	printer := newProgressPrinter(out)
	result, err := backup.Run(ctx, backup.Options{
		DataDir: dataDir,
		Open:    func() (io.Writer, error) { return file, nil },
		Now:     time.Now,
		Progress: func(progress backup.Progress) {
			printer.printf("Backed up %d of %d originals", progress.OriginalsIncluded, progress.MessagesInCatalog)
		},
	})
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return backup.Result{}, err
	}
	if omitted := result.Omitted.Total(); omitted > 0 {
		return backup.Result{}, fmt.Errorf("the backup omitted %d originals, so its numbers aren't valid", omitted)
	}
	return result, nil
}

func restoreBackup(ctx context.Context, path, dir string, out io.Writer) (backup.RestoreResult, error) {
	file, err := os.Open(path)
	if err != nil {
		return backup.RestoreResult{}, err
	}
	// Opened for reading only, so closing it can't lose anything.
	defer file.Close()
	printer := newProgressPrinter(out)
	return backup.Restore(ctx, backup.RestoreOptions{
		DataDir: dir,
		Input:   bufio.NewReaderSize(file, 1<<20),
		Now:     time.Now,
		Progress: func(progress backup.RestoreProgress) {
			printer.printf("Restored %d originals", progress.OriginalsRestored)
		},
	})
}

// progressPrinter prints a line every progressEvery. Backup and restore
// report more often, which would fill the output of a run that takes hours.
type progressPrinter struct {
	out         io.Writer
	started     time.Time
	lastPrinted time.Time
}

func newProgressPrinter(out io.Writer) *progressPrinter {
	now := time.Now()
	return &progressPrinter{out: out, started: now, lastPrinted: now}
}

func (p *progressPrinter) printf(format string, args ...any) {
	if time.Since(p.lastPrinted) < progressEvery {
		return
	}
	p.lastPrinted = time.Now()
	fmt.Fprintf(p.out, "%s after %s\n", fmt.Sprintf(format, args...), formatDuration(time.Since(p.started)))
}

// recoverySection is the dated section a recovery run appends.
func recoverySection(f recoveryFindings) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }

	w("\n## Recovery run of %s\n\n", time.Now().UTC().Format(time.DateOnly))
	w("| Item | Value |\n| --- | --- |\n")
	w("| Messages | %s |\n", formatCount(int(f.messages)))
	w("| Host | %s |\n", f.host)
	w("| Versions | MailArkiv %s, %s, Tantivy %s |\n", f.versions.mailarkiv, f.versions.goVersion, f.versions.tantivy)
	w("| Backup file size | %s |\n", formatBytes(f.backupBytes))
	w("| Restored originals and catalog | %s |\n", formatBytes(f.restoredBytes))

	w("\n### Peak allocated memory by step\n\n")
	w("RssAnon of the sizing process, which runs each step itself, read every %d ms.\n\n", memoryEvery.Milliseconds())
	w("| Step | Peak |\n| --- | --- |\n")
	for _, step := range f.steps {
		w("| %s | %s |\n", step.name, formatBytes(step.memoryPeak))
	}

	w("\n### Targets\n\n| Target | Result | Met |\n| --- | --- | --- |\n")
	for _, step := range f.steps {
		w("| %s within %d hours | %s | %s |\n", step.name, int(targetRecovery.Hours()),
			formatDuration(step.took), yesNo(step.took <= targetRecovery))
	}
	return b.String()
}
