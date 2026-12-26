package intake

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"
)

// ErrCertificate means the operator's certificate files can't be used.
var ErrCertificate = errors.New("the SMTP certificate can't be used")

// temporaryCertificate makes a certificate for this start. It keeps mail
// unreadable on the way, but a mail server can't check it, because nobody
// vouches for it. No file holds it or its key.
func temporaryCertificate(now time.Time) (*tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("create the temporary SMTP certificate: %w", err)
	}
	template := &x509.Certificate{
		Subject:  pkix.Name{CommonName: "mailarkiv"},
		DNSNames: []string{"mailarkiv"},
		// The clock of the mail server may be behind.
		NotBefore: now.Add(-24 * time.Hour),
		// Longer than any run of the server.
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return nil, fmt.Errorf("create the temporary SMTP certificate: %w", err)
	}
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

// certificateFiles is the operator's certificate. A renewal replaces the files
// while the server runs, so each new connection and each report looks at them
// again.
type certificateFiles struct {
	certPath, keyPath string
	logger            *slog.Logger
	now               func() time.Time

	mu sync.Mutex
	// current is the pair that loaded last.
	current *tls.Certificate
	// tried is how the files looked when they were last loaded or failed to.
	tried [2]fileState
	// failingSince is when the files stopped being usable, or nil while
	// current is what they hold.
	failingSince *time.Time
}

// fileState tells a changed file from the one before. It is zero for a file
// that can't be looked at, such as a deleted one.
type fileState struct {
	size int64
	// changed is the modification time in Unix nanoseconds.
	changed int64
}

func openCertificateFiles(certPath, keyPath string, logger *slog.Logger, now func() time.Time) (*certificateFiles, error) {
	f := &certificateFiles{certPath: certPath, keyPath: keyPath, logger: logger, now: now}
	f.tried = f.look()
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCertificate, err)
	}
	f.current = &pair
	return f, nil
}

func (f *certificateFiles) look() [2]fileState {
	var states [2]fileState
	for i, path := range []string{f.certPath, f.keyPath} {
		// Loading the file reports why it can't be looked at.
		if info, err := os.Stat(path); err == nil {
			states[i] = fileState{size: info.Size(), changed: info.ModTime().UnixNano()}
		}
	}
	return states
}

// certificate returns what the files hold now, or the last pair that worked
// when they can't be used, as while a renewal has replaced only one of them.
func (f *certificateFiles) certificate() *tls.Certificate {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refresh()
	return f.current
}

// report looks at the files and returns since when they can't be used, or nil
// while they can, and the expiry of the certificate that connections get, or
// nil while its renewal isn't overdue.
func (f *certificateFiles) report() (problemSince *time.Time, expiry *CertificateExpiry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refresh()
	return f.failingSince, overdueExpiry(f.current.Leaf, f.now())
}

// CertificateExpiry is when the operator's certificate expires or expired.
type CertificateExpiry struct {
	At      time.Time
	Expired bool
}

// maxExpiryNotice is enough to renew a certificate of a year or more by hand.
const maxExpiryNotice = 30 * 24 * time.Hour

// overdueExpiry returns nil while more than a quarter of the certificate's
// lifetime is left, or more than maxExpiryNotice. Programs that renew
// certificates do it when a third is left or earlier, so less than a quarter
// means that a renewal failed. A fixed number of days would always warn about
// certificates that are valid for only a few.
func overdueExpiry(certificate *x509.Certificate, now time.Time) *CertificateExpiry {
	notice := min(certificate.NotAfter.Sub(certificate.NotBefore)/4, maxExpiryNotice)
	if now.Before(certificate.NotAfter.Add(-notice)) {
		return nil
	}
	return &CertificateExpiry{At: certificate.NotAfter, Expired: now.After(certificate.NotAfter)}
}

// refresh loads the files again if they changed or failed. The caller holds
// mu.
func (f *certificateFiles) refresh() {
	// Before loading, so files that change in between look changed next time.
	found := f.look()
	changed := found != f.tried
	// Files that failed are tried again even if they look the same, because
	// correcting only their permissions changes neither size nor time.
	if !changed && f.failingSince == nil {
		return
	}
	f.tried = found
	pair, err := tls.LoadX509KeyPair(f.certPath, f.keyPath)
	if err == nil {
		f.current, f.failingSince = &pair, nil
		return
	}
	if f.failingSince == nil {
		f.failingSince = new(f.now())
	}
	if changed {
		f.logger.Error("certificate not loaded", "error", err.Error())
	}
}

// Certificate returns the certificate for a new encrypted connection.
func (i *Intake) Certificate() (*tls.Certificate, error) {
	switch {
	case i.files != nil:
		return i.files.certificate(), nil
	case i.temporary != nil:
		return i.temporary, nil
	default:
		return nil, ErrOff
	}
}
