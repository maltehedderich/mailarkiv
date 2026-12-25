package intake

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io/fs"
	"net"
	"path/filepath"
	"slices"
	"testing"
	"time"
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
