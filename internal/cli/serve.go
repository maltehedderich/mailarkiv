package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/maltehedderich/mailarkiv/frontend"
	"github.com/maltehedderich/mailarkiv/internal/accesslog"
	"github.com/maltehedderich/mailarkiv/internal/archive"
	"github.com/maltehedderich/mailarkiv/internal/buildinfo"
	"github.com/maltehedderich/mailarkiv/internal/collect"
	"github.com/maltehedderich/mailarkiv/internal/export"
	"github.com/maltehedderich/mailarkiv/internal/identity"
	"github.com/maltehedderich/mailarkiv/internal/intake"
	"github.com/maltehedderich/mailarkiv/internal/opstatus"
	"github.com/maltehedderich/mailarkiv/internal/passwordkey"
	"github.com/maltehedderich/mailarkiv/internal/processing"
	"github.com/maltehedderich/mailarkiv/internal/search"
	"github.com/maltehedderich/mailarkiv/internal/smtpserver"
	"github.com/maltehedderich/mailarkiv/internal/sqlitedb"
	"github.com/maltehedderich/mailarkiv/internal/web"
)

const (
	defaultListen = "127.0.0.1:8080"

	// msgListening is logged with the bound address and the version once the
	// server accepts connections. Tests start the server on port 0 and read
	// the port from it.
	msgListening = "listening"

	// msgSMTPListening is logged with the bound SMTP address before
	// msgListening, so whoever waits for that one can read both.
	msgSMTPListening = "smtp listening"

	// shutdownGrace is how long requests and SMTP deliveries in progress get
	// after SIGTERM.
	shutdownGrace = 5 * time.Second

	// searchProgram is found in the server binary's directory.
	searchProgram = "mailarkiv-search"

	// keyFileEnv holds a key file path when --key-file isn't given.
	keyFileEnv = "MAILARKIV_KEY_FILE"

	// setupCodeEnv holds the code that creating the first account in the
	// browser asks for. It has no option, because other users of the host can
	// read a program's arguments.
	setupCodeEnv = "MAILARKIV_SETUP_CODE"
)

// Startup causes, logged in the "cause" field when the server refuses to
// start, so the log names what failed.
const (
	causeLock            = "lock"
	causeStorage         = "storage"
	causeCatalog         = "catalog"
	causePort            = "port"
	causeSMTPPort        = "smtp_port"
	causeSMTPCertificate = "smtp_certificate"
	causeKey             = "key"
	causeSetupCode       = "setup_code"
	causeWorkers         = "workers"
	// causeSignIn is an error from a program built outside this repository
	// about the identity provider it signs people in through.
	causeSignIn = "sign_in"
	// causeAccessLog is a setting of the access log that such a program can't
	// use, or that serve can't.
	causeAccessLog = "access_log"
)

// serveOptions are serve's settings besides the data directory.
type serveOptions struct {
	listen string
	// smtpListen is empty when no SMTP port opens.
	smtpListen string
	// smtpCert and smtpKey are empty for a temporary certificate.
	smtpCert, smtpKey string
	// key is nil when neither --key-file nor MAILARKIV_KEY_FILE is set.
	key *passwordkey.Key
	// setupCode is nil when MAILARKIV_SETUP_CODE isn't set.
	setupCode *string
	// extend is nil in the public program.
	extend Extend
}

func serve(args []string, extend Extend) int {
	flags := newFlagSet("serve")
	dataDir := flags.String("data-dir", "", "")
	listen := flags.String("listen", defaultListen, "")
	smtpListen := flags.String("smtp-listen", "", "")
	smtpCert := flags.String("smtp-cert", "", "")
	smtpKey := flags.String("smtp-key", "", "")
	keyFile := flags.String("key-file", "", "")

	if err := flags.Parse(args); err != nil {
		return badArgs()
	}
	if *dataDir == "" || flags.NArg() != 0 {
		return badArgs()
	}
	// Half a certificate, or one without a port, is a mistake that would
	// otherwise show only as a certificate that mail servers don't accept.
	if (*smtpCert == "") != (*smtpKey == "") || *smtpCert != "" && *smtpListen == "" {
		return badArgs()
	}

	// JSON lines on stderr, for the journal or a container runtime to collect.
	// Password sign-ins and successful requests aren't logged. A program with
	// provider sign-in logs the ones that fail there.
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))

	// The umask set in Main makes this 0700 too. MkdirAll leaves an existing
	// directory as it is.
	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		return startupFailed(logger, causeStorage, err)
	}
	// Before anything else touches the directory: an unfinished restore
	// gets no lock, temp directory, or catalog.
	if err := archive.CheckNotRestoring(*dataDir); err != nil {
		return startupFailed(logger, causeStorage, err)
	}

	// Before the lock, so a bad key fails fast and touches nothing else.
	keyPath := os.Getenv(keyFileEnv)
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "key-file" {
			keyPath = *keyFile
		}
	})
	options := serveOptions{
		listen: *listen, smtpListen: *smtpListen, smtpCert: *smtpCert, smtpKey: *smtpKey, extend: extend,
	}
	if code, set := os.LookupEnv(setupCodeEnv); set {
		options.setupCode = &code
	}
	if keyPath != "" {
		loaded, reason, err := loadKey(*dataDir, keyPath)
		if err != nil {
			fields := []any{"cause", causeKey, "reason", reason}
			// An invalid file's error would describe its content, so the
			// log gets the reason alone.
			if reason != keyReasonInvalid {
				fields = append(fields, "error", err.Error())
			}
			logger.Error("startup failed", fields...)
			return exitFailed
		}
		options.key = loaded
	}

	lock, err := takeLock(*dataDir)
	if err != nil {
		return startupFailed(logger, causeLock, err)
	}
	// Closing it releases the lock, and exiting would too. It has nothing to flush.
	defer lock.Close()

	if err := archive.CheckStorage(*dataDir); err != nil {
		return startupFailed(logger, causeStorage, err)
	}

	db, err := sqlitedb.Open(filepath.Join(*dataDir, "catalog.db"))
	if err != nil {
		return startupFailed(logger, causeCatalog, err)
	}
	code := serveCatalog(logger, *dataDir, db, options)
	if err := db.Close(); err != nil {
		logger.Error("close the catalog", "error", err.Error())
		return exitFailed
	}
	return code
}

// takeLock holds <data-dir>/lock for as long as the returned file stays open, so
// a second server can't delete this one's temp files during recovery. The kernel
// releases it when the process ends, however it ends. The account commands don't
// take it, because they only touch the catalog, which SQLite protects.
func takeLock(dataDir string) (*os.File, error) {
	file, err := os.OpenFile(filepath.Join(dataDir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the lock file: %w", err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil, errors.Join(fmt.Errorf("take the data directory's lock, which another server may hold: %w", err), file.Close())
	}
	return file, nil
}

// serveCatalog builds the modules on the open catalog, runs recovery, and serves.
func serveCatalog(logger *slog.Logger, dataDir string, db *sqlitedb.DB, options serveOptions) int {
	files, err := fs.Sub(frontend.Build, "build")
	if err != nil {
		logger.Error("open the embedded interface", "error", err.Error())
		return exitFailed
	}
	status := opstatus.New(logger, time.Now)
	originals, err := archive.Open(dataDir, db, status, logger, time.Now)
	if err != nil {
		return startupFailed(logger, causeStorage, err)
	}
	if err := originals.Recover(context.Background()); err != nil {
		if errors.Is(err, archive.ErrCatalogUnusable) {
			return startupFailed(logger, causeCatalog, err)
		}
		return startupFailed(logger, causeStorage, err)
	}

	// A failure here leaves search unavailable but doesn't stop the server.
	prepareErr := search.Prepare(context.Background(), dataDir, db)

	if options.key == nil {
		logger.Info("collection unavailable", "reason", "no key file given")
	}
	// Nil roots trust the system's certificates, which SSL_CERT_FILE can
	// replace.
	collector, err := collect.Open(context.Background(), collect.Deps{
		DB:      db,
		Archive: originals,
		Status:  status,
		Key:     options.key,
		Logger:  logger,
		Now:     time.Now,
		Google:  googleProvider(),
	})
	if err != nil {
		return startupFailed(logger, causeCatalog, err)
	}

	receiver, err := intake.Open(context.Background(), intake.Deps{
		DB:        db,
		Archive:   originals,
		Logger:    logger,
		Now:       time.Now,
		Listening: options.smtpListen != "",
		CertFile:  options.smtpCert,
		KeyFile:   options.smtpKey,
	})
	if errors.Is(err, intake.ErrCertificate) {
		return startupFailed(logger, causeSMTPCertificate, err)
	}
	if err != nil {
		return startupFailed(logger, causeCatalog, err)
	}

	// Workers run this binary, and the search program sits beside it.
	executable, err := os.Executable()
	if err != nil {
		return startupFailed(logger, causeWorkers, err)
	}
	pool, err := processing.NewPool(processing.BackgroundWorkers, processing.MessageLimit, processing.WorkerCommand(executable), logger)
	if err != nil {
		return startupFailed(logger, causeWorkers, err)
	}
	// After listenAndServe, so nothing still sends work.
	defer pool.Close()
	processor := processing.New(originals, pool, logger)
	// The message view has its own workers, so a view doesn't queue behind
	// processing.
	interactive, err := processing.NewInteractivePool(processing.InteractiveWorkers, processing.MessageLimit,
		processing.InteractiveWait, processing.WorkerCommand(executable), logger)
	if err != nil {
		return startupFailed(logger, causeWorkers, err)
	}
	defer interactive.Close()
	searcher := search.New(search.Config{
		DataDir:   dataDir,
		Program:   filepath.Join(filepath.Dir(executable), searchProgram),
		DB:        db,
		Archive:   originals,
		Processor: processor,
		Status:    status,
		Logger:    logger,
		Now:       time.Now,
	})
	tasks := []func(context.Context){processor.Run, originals.RunIntegrityChecks}
	if prepareErr != nil {
		searcher.PrepareFailed(prepareErr)
	} else {
		tasks = append(tasks, searcher.Run)
	}

	accounts := identity.New(db, time.Now)
	exports := export.New(export.Config{
		Archive:  originals,
		Collect:  collector,
		Intake:   receiver,
		Identity: accounts,
		Logger:   logger,
		Now:      time.Now,
	})
	var added Additions
	if options.extend != nil {
		if added, err = options.extend(logger, accounts); err != nil {
			if errors.Is(err, ErrAccessLog) {
				return startupFailed(logger, causeAccessLog, err)
			}
			return startupFailed(logger, causeSignIn, err)
		}
	}
	// Checked before anything is removed or recorded.
	if log := added.AccessLog; log != nil && (log.Days < accesslog.MinDays || log.Days > accesslog.MaxDays) {
		return startupFailed(logger, causeAccessLog,
			fmt.Errorf("%w: records can stay from %d to %d days, not %d", ErrAccessLog, accesslog.MinDays, accesslog.MaxDays, log.Days))
	}
	// Setup makes an account with a password, which a server that takes no
	// passwords would refuse at the next sign-in.
	if added.Provider == nil || added.Provider.Passwords {
		if err := accounts.AllowSetup(options.setupCode, originals.HasMessages); err != nil {
			return startupFailed(logger, causeSetupCode, fmt.Errorf("%s: %w", setupCodeEnv, err))
		}
	}
	// Said at every start, also by a program that keeps no records, because the
	// catalog may have come from one that does.
	records := accesslog.New(db, time.Now)
	if err := records.SetRecording(context.Background(), added.AccessLog != nil); err != nil {
		return startupFailed(logger, causeCatalog, err)
	}
	var accessLog *web.AccessLog
	if added.AccessLog != nil {
		accessLog = &web.AccessLog{Records: records, Open: added.AccessLog.Open}
		tasks = append(tasks, func(ctx context.Context) { records.RemoveDaily(ctx, added.AccessLog.Days, logger) })
	}
	if added.Background != nil {
		tasks = append(tasks, added.Background)
	}
	if options.smtpListen != "" {
		listener, err := net.Listen("tcp", options.smtpListen)
		if err != nil {
			return startupFailed(logger, causeSMTPPort, err)
		}
		// The task closes it too. This is for a start that fails before it runs.
		defer listener.Close()
		certificate := "temporary"
		if options.smtpCert != "" {
			certificate = "files"
		}
		logger.Info(msgSMTPListening, "addr", listener.Addr().String(), "certificate", certificate)
		tasks = append(tasks, receiveMail(logger, listener, receiver))
	}
	return listenAndServe(logger, options.listen, web.New(web.Deps{
		Files:      files,
		Logger:     logger,
		Identity:   accounts,
		Archive:    originals,
		Status:     status,
		Collect:    collector,
		Intake:     receiver,
		Search:     searcher,
		Processing: processing.NewViewer(originals, interactive, logger),
		Export:     exports,
		Provider:   added.Provider,
		License:    added.License,
		AccessLog:  accessLog,
	}), collector, tasks, exports.Stop)
}

// receiveMail returns the task that serves the SMTP port. When it ends, it
// gives deliveries in progress the grace period, and returns once each one is
// stored or cut, so the catalog can close after it.
func receiveMail(logger *slog.Logger, listener net.Listener, receiver *intake.Intake) func(context.Context) {
	server := smtpserver.New(smtpserver.Config{Backend: receiver, Certificate: receiver.Certificate, Logger: logger})
	return func(ctx context.Context) {
		go server.Serve(listener)
		<-ctx.Done()
		server.Stop(shutdownGrace)
	}
}

// background runs tasks, each on its own goroutine, until stop.
type background struct {
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func startBackground(tasks []func(context.Context)) *background {
	ctx, cancel := context.WithCancel(context.Background())
	b := &background{cancel: cancel}
	for _, task := range tasks {
		b.wg.Go(func() { task(ctx) })
	}
	return b
}

// stop ends the tasks and waits for them. The search module returns within
// its own 5 s wait for the search process.
func (b *background) stop() {
	b.cancel()
	b.wg.Wait()
}

// listenAndServe serves until SIGTERM or SIGINT, then gives requests in
// progress the grace period. The collector and then the background tasks
// start once the port is bound, so a slow search process doesn't delay
// serving. All of them stop during the grace period.
func listenAndServe(logger *slog.Logger, listen string, handler http.Handler, collector *collect.Collector, tasks []func(context.Context), onShutdown func()) int {
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return startupFailed(logger, causePort, err)
	}
	collector.Start()
	running := startBackground(tasks)

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
	// Shutdown doesn't end the context of a request in progress, so a request
	// that waits on a slow reader needs onShutdown to end it within the grace.
	server.RegisterOnShutdown(onShutdown)

	signals, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stopSignals()

	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	logger.Info(msgListening, "addr", listener.Addr().String(), "version", buildinfo.Version())

	select {
	case err := <-served:
		logger.Error("the server stopped by itself", "error", err.Error())
		collector.Stop()
		running.stop()
		return exitFailed
	case <-signals.Done():
	}
	// A second signal now ends the process the default way.
	stopSignals()
	logger.Info("shutting down")

	// Stopping a sync closes its connection, so it ends well inside the grace.
	// Stopping the background tasks closes the search process's standard
	// input and kills it if it hasn't exited after 5 s.
	stopping := make(chan struct{})
	go func() {
		defer close(stopping)
		var wg sync.WaitGroup
		wg.Go(collector.Stop)
		wg.Go(running.stop)
		wg.Wait()
	}()

	grace, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	if err := server.Shutdown(grace); err != nil {
		logger.Warn("requests still running after the grace period were cut off", "error", err.Error())
		if err := server.Close(); err != nil {
			logger.Error("close the listener", "error", err.Error())
		}
	}
	<-stopping
	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		logger.Error("the server stopped", "error", err.Error())
		return exitFailed
	}
	logger.Info("stopped")
	return 0
}

func startupFailed(logger *slog.Logger, cause string, err error) int {
	logger.Error("startup failed", "cause", cause, "error", err.Error())
	return exitFailed
}
