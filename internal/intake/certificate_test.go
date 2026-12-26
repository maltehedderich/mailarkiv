package intake

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/smtp"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/maltehedderich/mailarkiv/internal/testkit/testutil"
)

func TestTemporaryCertificate(t *testing.T) {
	f := newFixture(t)
	paths := func() []string {
		var found []string
		err := filepath.WalkDir(filepath.Dir(f.dataDir), func(path string, _ fs.DirEntry, err error) error {
			found = append(found, path)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	before := paths()

	first, err := f.intake.Certificate()
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.reopen(t, true).Certificate()
	if err != nil {
		t.Fatal(err)
	}

	if bytes.Equal(first.Certificate[0], second.Certificate[0]) {
		t.Error("two starts share a certificate")
	}
	if after := paths(); !slices.Equal(after, before) {
		t.Errorf("the data directory holds %v, want %v", after, before)
	}
	parsed, err := x509.ParseCertificate(first.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if key, ok := parsed.PublicKey.(*ecdsa.PublicKey); !ok || key.Curve != elliptic.P256() {
		t.Errorf("the certificate's key is %T, want ECDSA P-256", parsed.PublicKey)
	}
	if parsed.NotBefore.After(testNow) || parsed.NotAfter.Before(testNow.AddDate(5, 0, 0)) {
		t.Errorf("the certificate is valid from %s to %s, want it valid at %s and for years", parsed.NotBefore, parsed.NotAfter, testNow)
	}

	// Both TLS versions the server accepts work with it.
	for _, version := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
		client, server := net.Pipe()
		serverDone := make(chan error, 1)
		go func() {
			serverDone <- tls.Server(server, &tls.Config{Certificates: []tls.Certificate{*first}}).Handshake()
		}()
		client.SetDeadline(time.Now().Add(10 * time.Second))
		clientErr := tls.Client(client, &tls.Config{InsecureSkipVerify: true, MinVersion: version, MaxVersion: version}).Handshake()
		if serverErr := <-serverDone; clientErr != nil || serverErr != nil {
			t.Errorf("%s: the handshake gave %v and %v", tls.VersionName(version), clientErr, serverErr)
		}
		client.Close()
		server.Close()
	}
}

func TestNoCertificateWhileOff(t *testing.T) {
	f := newFixture(t)
	if certificate, err := f.reopen(t, false).Certificate(); !errors.Is(err, ErrOff) {
		t.Errorf("Certificate = %v, %v; want ErrOff", certificate, err)
	}
}

// certificateOnDisk is a certificate and its key in the files the operator
// names.
type certificateOnDisk struct {
	certPath, keyPath string
}

func newCertificateOnDisk(t *testing.T) certificateOnDisk {
	dir := t.TempDir()
	return certificateOnDisk{certPath: filepath.Join(dir, "cert.pem"), keyPath: filepath.Join(dir, "key.pem")}
}

// pemPair is a new certificate and its key, as the files hold them.
type pemPair struct{ cert, key []byte }

func newPair(t *testing.T) pemPair {
	t.Helper()
	made, err := temporaryCertificate(testNow)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(made.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	return pemPair{
		cert: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: made.Certificate[0]}),
		key:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}),
	}
}

func (p pemPair) der() []byte {
	block, _ := pem.Decode(p.cert)
	return block.Bytes
}

// replace puts content in a file's place at a time of its own, because two
// writes in a test can fall within one tick of the file system's clock.
func replace(t *testing.T, path string, content []byte, changed time.Time) {
	t.Helper()
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, changed, changed); err != nil {
		t.Fatal(err)
	}
}

// openWithFiles opens an intake with a certificate from files.
func (f *fixture) openWithFiles(files certificateOnDisk) (*Intake, error) {
	return Open(context.Background(), Deps{
		DB: f.db, Archive: f.archive, Logger: f.logger, Now: f.clock.Now, Listening: true,
		CertFile: files.certPath, KeyFile: files.keyPath,
	})
}

// A renewal replaces the files while the server runs. New connections use it
// as soon as both files belong together, and until then the earlier
// certificate, whatever is wrong with the files.
func TestCertificateRenewal(t *testing.T) {
	f := newFixture(t)
	files := newCertificateOnDisk(t)
	first, second, third := newPair(t), newPair(t), newPair(t)
	changed := testNow
	put := func(path string, content []byte) {
		t.Helper()
		changed = changed.Add(time.Minute)
		replace(t, path, content, changed)
	}
	put(files.certPath, first.cert)
	put(files.keyPath, first.key)
	intake, err := f.openWithFiles(files)
	if err != nil {
		t.Fatal(err)
	}

	steps := []struct {
		name   string
		change func()
		want   pemPair
		// logged is whether the change is a problem to log.
		logged bool
	}{
		{"the start", func() {}, first, false},
		{"a renewal", func() { put(files.certPath, second.cert); put(files.keyPath, second.key) }, second, false},
		{"the certificate of the next renewal", func() { put(files.certPath, third.cert) }, second, true},
		{"its key", func() { put(files.keyPath, third.key) }, third, false},
		{"a broken certificate", func() { put(files.certPath, []byte("-----BEGIN CERTIFICATE-----\n")) }, third, true},
		{"another broken certificate", func() { put(files.certPath, nil) }, third, true},
		{"its repair", func() { put(files.certPath, third.cert) }, third, false},
		{"a key that isn't one", func() { put(files.keyPath, []byte("private-marker")) }, third, true},
		{"a deleted key", func() {
			if err := os.Remove(files.keyPath); err != nil {
				t.Fatal(err)
			}
		}, third, true},
		{"the first pair again", func() { put(files.certPath, first.cert); put(files.keyPath, first.key) }, first, false},
	}
	failingSince := time.Time{}
	logged := 0
	for _, step := range steps {
		f.clock.Advance(time.Hour)
		step.change()
		if step.logged {
			logged++
			if failingSince.IsZero() {
				failingSince = f.clock.Now()
			}
		} else {
			failingSince = time.Time{}
		}

		// Many connections, and one line in the log at most.
		for range 5 {
			got, err := intake.Certificate()
			if err != nil {
				t.Fatalf("after %s: %v", step.name, err)
			}
			if !bytes.Equal(got.Certificate[0], step.want.der()) {
				t.Errorf("after %s, a connection got another certificate than expected", step.name)
			}
			f.clock.Advance(time.Minute)
		}

		if lines := f.log.Lines(t, "certificate not loaded"); len(lines) != logged {
			t.Errorf("after %s, the log has %v, want %d problems so far", step.name, lines, logged)
		}
		since := intake.files.failingSince
		if (since == nil) != failingSince.IsZero() || since != nil && !since.Equal(failingSince) {
			t.Errorf("after %s, the files have been failing since %v, want %v", step.name, since, failingSince)
		}
	}
	for _, line := range f.log.Lines(t, "certificate not loaded") {
		if line["level"] != "ERROR" || line["error"] == nil {
			t.Errorf("the log has %v, want ERROR with the error", line)
		}
	}
	if strings.Contains(f.log.String(), "private-marker") {
		t.Errorf("the log holds the key file's content:\n%s", f.log.String())
	}
}

// A renewed key that the server may not read becomes usable once its
// permissions are right, which changes neither its size nor its time.
func TestCertificatePermissionsCorrected(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read every file")
	}
	f := newFixture(t)
	files := newCertificateOnDisk(t)
	first, second := newPair(t), newPair(t)
	replace(t, files.certPath, first.cert, testNow)
	replace(t, files.keyPath, first.key, testNow)
	intake, err := f.openWithFiles(files)
	if err != nil {
		t.Fatal(err)
	}
	assert := func(name string, want pemPair) {
		t.Helper()
		got, err := intake.Certificate()
		if err != nil || !bytes.Equal(got.Certificate[0], want.der()) {
			t.Errorf("%s, a connection got another certificate than expected, %v", name, err)
		}
	}

	replace(t, files.certPath, second.cert, testNow.Add(time.Hour))
	replace(t, files.keyPath, second.key, testNow.Add(time.Hour))
	if err := os.Chmod(files.keyPath, 0); err != nil {
		t.Fatal(err)
	}
	assert("with an unreadable key", first)
	if err := os.Chmod(files.keyPath, 0o600); err != nil {
		t.Fatal(err)
	}
	assert("with the permissions corrected", second)
}

// Deliveries go on while the files are being renewed.
func TestDeliverDuringARenewal(t *testing.T) {
	f := newFixture(t)
	files := newCertificateOnDisk(t)
	first, second := newPair(t), newPair(t)
	replace(t, files.certPath, first.cert, testNow)
	replace(t, files.keyPath, first.key, testNow)
	var err error
	if f.intake, err = f.openWithFiles(files); err != nil {
		t.Fatal(err)
	}
	source := f.add(t, "Postfix", "192.0.2.1")
	listener := f.serve(t)
	listener.pick(allowedAddress)
	delivered := 0
	deliver := func(when string, want pemPair) {
		t.Helper()
		client, err := smtp.Dial(listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		if err := client.StartTLS(&tls.Config{InsecureSkipVerify: true}); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if state, _ := client.TLSConnectionState(); !bytes.Equal(state.PeerCertificates[0].Raw, want.der()) {
			t.Errorf("%s, the server showed another certificate than expected", when)
		}
		body, err := startMessage(client, testutil.SMTPAddress(source.Address))
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if _, err := body.Write([]byte("Subject: " + when + "\r\n\r\nBody\r\n")); err != nil {
			t.Fatal(err)
		}
		if err := body.Close(); err != nil {
			t.Errorf("%s, the delivery got %v", when, err)
		}
		delivered++
		if n := f.count(t, "SELECT COUNT(*) FROM message"); n != delivered {
			t.Errorf("%s, the archive holds %d messages, want %d", when, n, delivered)
		}
	}

	deliver("before the renewal", first)
	replace(t, files.certPath, second.cert, testNow.Add(time.Hour))
	deliver("with half of it", first)
	replace(t, files.keyPath, second.key, testNow.Add(time.Hour))
	deliver("after the renewal", second)
	if err := os.Remove(files.certPath); err != nil {
		t.Fatal(err)
	}
	deliver("with a deleted file", second)
}

func startMessage(client *smtp.Client, recipient string) (io.WriteCloser, error) {
	if err := client.Mail(""); err != nil {
		return nil, err
	}
	if err := client.Rcpt(recipient); err != nil {
		return nil, err
	}
	return client.Data()
}

func TestUnusableCertificateAtTheStart(t *testing.T) {
	f := newFixture(t)
	pair, other := newPair(t), newPair(t)
	for _, tt := range []struct {
		name      string
		cert, key []byte
	}{
		{"a missing key", pair.cert, nil},
		{"a missing certificate", nil, pair.key},
		{"another certificate's key", pair.cert, other.key},
		{"files that hold something else", []byte("private-marker"), []byte("private-marker")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := newCertificateOnDisk(t)
			if tt.cert != nil {
				replace(t, files.certPath, tt.cert, testNow)
			}
			if tt.key != nil {
				replace(t, files.keyPath, tt.key, testNow)
			}
			_, err := f.openWithFiles(files)
			if !errors.Is(err, ErrCertificate) {
				t.Fatalf("Open = %v, want ErrCertificate", err)
			}
			if strings.Contains(err.Error(), "private-marker") {
				t.Errorf("the error holds a file's content: %v", err)
			}
		})
	}
}
