// Package passwordkey creates and loads the key file that seals IMAP
// passwords and the secrets of OAuth sign-ins, and seals and opens them. ADR 0008
// records the format and the cipher. It imports no other module.
package passwordkey

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	prefix  = "mailarkiv-key-v1:"
	keySize = 32
	// maxFileSize bounds what Load reads. A valid file is 61 to 63 bytes
	// (62 bytes as Create writes it).
	maxFileSize = 1024

	// Each starts the data a seal is bound to, so one kind of secret never
	// opens as another. What the secret belongs to follows, each part after a
	// zero byte.
	passwordData     = "mailarkiv-imap-password-v1"
	refreshTokenData = "mailarkiv-oauth-refresh-token-v1"
	clientSecretData = "mailarkiv-oauth-client-secret-v1"
)

// Load returns an error matching exactly one of these.
var (
	ErrMissing    = errors.New("no key file exists at that path")
	ErrUnreadable = errors.New("the key file can't be read")
	// ErrInvalid never carries the file's content, so it can reach the log.
	ErrInvalid = errors.New("the file isn't a MailArkiv key")
)

// ErrPasswordUnreadable means a sealed password or other secret didn't open:
// another key, another owner, or damaged bytes.
var ErrPasswordUnreadable = errors.New("the password doesn't open with this key")

// Key seals and opens passwords and the secrets of OAuth sign-ins. It is safe
// for concurrent use.
type Key struct {
	aead cipher.AEAD
}

// Generate returns a new random key line in the canonical file format:
// "mailarkiv-key-v1:", 32 random bytes in standard padded base64, and "\n".
func Generate() (string, error) {
	raw := make([]byte, keySize)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("make a key: %w", err)
	}
	return prefix + base64.StdEncoding.EncodeToString(raw) + "\n", nil
}

// Create writes a new random key to path with mode 0600. It never replaces
// a file: an existing one gives an error matching fs.ErrExist and stays as
// it was. It doesn't create a missing parent directory.
func Create(path string) error {
	line, err := Generate()
	if err != nil {
		return err
	}

	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(line)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		// A partial key would fail Load later, far from this cause.
		return errors.Join(err, os.Remove(path))
	}
	// The directory entry must be durable too, or a crash can lose the file
	// after this reports success.
	return syncDir(filepath.Dir(path))
}

func syncDir(dir string) error {
	handle, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = handle.Sync()
	return errors.Join(err, handle.Close())
}

// Load reads the key at path. The file must hold one key line in the format
// Create writes, with an optional trailing "\n" or "\r\n".
func Load(path string) (*Key, error) {
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: %w", ErrMissing, withoutPath(err))
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreadable, withoutPath(err))
	}
	defer file.Close()

	// One byte past the limit tells a file at the limit from a longer one.
	content, err := io.ReadAll(io.LimitReader(file, maxFileSize+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreadable, withoutPath(err))
	}
	raw, ok := parse(content)
	if !ok {
		return nil, ErrInvalid
	}
	return newKey(raw)
}

// withoutPath drops the file path from an fs.PathError while keeping its
// underlying error, so a misconfigured key path (such as a pasted key value)
// never reaches logs or error messages.
func withoutPath(err error) error {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	return err
}

// parse returns the key bytes of a key line. A single trailing "\n" or "\r\n"
// is optional, so keys stored in container secret managers load as written.
// It re-encodes what it decoded and compares, because the decoder skips line
// breaks and so would otherwise accept internal breaks or a second line.
func parse(content []byte) ([]byte, bool) {
	if len(content) > maxFileSize {
		return nil, false
	}
	encoded, found := bytes.CutPrefix(content, []byte(prefix))
	if !found {
		return nil, false
	}
	if trimmed, ok := bytes.CutSuffix(encoded, []byte("\r\n")); ok {
		encoded = trimmed
	} else if trimmed, ok := bytes.CutSuffix(encoded, []byte("\n")); ok {
		encoded = trimmed
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(string(encoded))
	if err != nil || len(raw) != keySize || base64.StdEncoding.EncodeToString(raw) != string(encoded) {
		return nil, false
	}
	return raw, true
}

func newKey(raw []byte) (*Key, error) {
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, fmt.Errorf("prepare the key: %w", err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, fmt.Errorf("prepare the key: %w", err)
	}
	return &Key{aead: aead}, nil
}

// Seal encrypts password and binds it to host and userName, ignoring case,
// so it opens only for that source. The result holds a random nonce, the
// ciphertext, and the tag.
func (k *Key) Seal(password, host, userName string) []byte {
	return k.seal(password, boundTo(passwordData, strings.ToLower(host), strings.ToLower(userName)))
}

// Open returns the password sealed for host and userName, or an error
// matching ErrPasswordUnreadable.
func (k *Key) Open(sealed []byte, host, userName string) (string, error) {
	return k.open(sealed, boundTo(passwordData, strings.ToLower(host), strings.ToLower(userName)))
}

// SealRefreshToken is Seal for the OAuth refresh token that signs in in place
// of a password.
func (k *Key) SealRefreshToken(token, host, userName string) []byte {
	return k.seal(token, boundTo(refreshTokenData, strings.ToLower(host), strings.ToLower(userName)))
}

// OpenRefreshToken returns the token sealed for host and userName, or an error
// matching ErrPasswordUnreadable.
func (k *Key) OpenRefreshToken(sealed []byte, host, userName string) (string, error) {
	return k.open(sealed, boundTo(refreshTokenData, strings.ToLower(host), strings.ToLower(userName)))
}

// SealClientSecret is Seal for the secret of the OAuth client clientID.
func (k *Key) SealClientSecret(secret, clientID string) []byte {
	return k.seal(secret, boundTo(clientSecretData, clientID))
}

// OpenClientSecret returns the secret sealed for clientID, or an error
// matching ErrPasswordUnreadable.
func (k *Key) OpenClientSecret(sealed []byte, clientID string) (string, error) {
	return k.open(sealed, boundTo(clientSecretData, clientID))
}

func (k *Key) seal(secret string, additional []byte) []byte {
	return k.aead.Seal(nil, nil, []byte(secret), additional)
}

func (k *Key) open(sealed, additional []byte) (string, error) {
	secret, err := k.aead.Open(nil, nil, sealed, additional)
	if err != nil {
		return "", ErrPasswordUnreadable
	}
	return string(secret), nil
}

// boundTo is the additional data for a kind of secret and its owner. The
// input rules allow no zero byte in a host, user name, or client ID, so the
// parts can't run together.
func boundTo(kind string, owner ...string) []byte {
	return []byte(kind + "\x00" + strings.Join(owner, "\x00"))
}

// Inside reports whether path is dataDir or lies under it, after making
// both absolute and resolving symbolic links. A path that doesn't exist yet
// resolves through its longest existing parent. A hard link isn't detected.
func Inside(dataDir, path string) (bool, error) {
	resolvedDir, err := resolve(dataDir)
	if err != nil {
		return false, fmt.Errorf("resolve the data directory: %w", err)
	}
	resolvedPath, err := resolve(path)
	if err != nil {
		return false, fmt.Errorf("resolve the key path: %w", withoutPath(err))
	}
	relative, err := filepath.Rel(resolvedDir, resolvedPath)
	if err != nil {
		return false, err
	}
	outside := relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator))
	return !outside, nil
}

// resolve makes path absolute and resolves its symbolic links. The parts
// that don't exist yet are joined back on unchanged.
func resolve(path string) (string, error) {
	current, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	var missing []string
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			return filepath.Join(append([]string{resolved}, missing...)...), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", err
		}
		missing = append([]string{filepath.Base(current)}, missing...)
		current = parent
	}
}
