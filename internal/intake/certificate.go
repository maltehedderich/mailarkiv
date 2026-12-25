package intake

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"time"
)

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

// Certificate returns the certificate for a new encrypted connection.
func (i *Intake) Certificate() (*tls.Certificate, error) {
	if i.certificate == nil {
		return nil, ErrOff
	}
	return i.certificate, nil
}
