// Package secrets stores connector tokens (DESIGN §8.1). The DB keeps only a
// reference: a macOS Keychain item name, an env var name, or a value sealed
// with XChaCha20-Poly1305 under a master key (ATLAS_MASTER_KEY, or
// <DATA_DIR>/master.key created 0600). Tokens are never returned to the
// browser; Hint shows the last 4 characters only.
package secrets

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/crypto/chacha20poly1305"

	"github.com/forgen-team/atlas/internal/id"
)

// Storage kinds, as in credentials.storage.
const (
	Keychain   = "keychain"
	FileSealed = "file_sealed"
	Env        = "env"
)

const keychainService = "atlas"

// Store resolves and saves credentials for one data folder.
type Store struct {
	DataDir string
	// Getenv is os.Getenv unless a test replaces it.
	Getenv func(string) string
	// UseKeychain is true on macOS unless disabled (containers have no keychain).
	UseKeychain bool
}

// New returns a store that prefers the macOS Keychain when available.
func New(dataDir string) *Store {
	_, err := exec.LookPath("security")
	return &Store{DataDir: dataDir, Getenv: os.Getenv, UseKeychain: runtime.GOOS == "darwin" && err == nil}
}

// Credential is a credentials row without the secret.
type Credential struct {
	ID, Kind, Label, Storage string
	Hint                     string // last 4 chars, for the screen
}

// Save stores secret and inserts the credentials row. envVar, when not
// empty, records a reference to an environment variable instead.
func (s *Store) Save(ctx context.Context, db *sql.DB, kind, label, secret, envVar string) (Credential, error) {
	c := Credential{ID: id.New(), Kind: kind, Label: label, Hint: Hint(secret)}
	var ref string
	switch {
	case envVar != "":
		c.Storage, ref, c.Hint = Env, envVar, Hint(s.Getenv(envVar))
	case secret == "":
		return c, errors.New("secrets: empty secret")
	case s.UseKeychain:
		c.Storage, ref = Keychain, "atlas-"+c.ID
		if err := keychainSet(ctx, ref, secret); err != nil {
			return c, err
		}
	default:
		sealed, err := s.seal(secret)
		if err != nil {
			return c, err
		}
		c.Storage, ref = FileSealed, sealed
	}
	_, err := db.ExecContext(ctx, `INSERT INTO credentials (id, kind, label, storage, ref, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		c.ID, kind, label, c.Storage, ref, id.Now())
	return c, err
}

// Resolve returns the secret for a credential id (connector.SecretResolver).
func (s *Store) Resolve(ctx context.Context, db *sql.DB, credentialID string) (string, error) {
	var storage, ref string
	if err := db.QueryRowContext(ctx, `SELECT storage, ref FROM credentials WHERE id = ?`, credentialID).Scan(&storage, &ref); err != nil {
		return "", fmt.Errorf("secrets: credential %s: %w", credentialID, err)
	}
	switch storage {
	case Env:
		v := s.Getenv(ref)
		if v == "" {
			return "", fmt.Errorf("secrets: environment variable %s is empty", ref)
		}
		return v, nil
	case Keychain:
		return keychainGet(ctx, ref)
	case FileSealed:
		return s.open(ref)
	}
	return "", fmt.Errorf("secrets: unknown storage %q", storage)
}

// Delete removes the row and the keychain item.
func (s *Store) Delete(ctx context.Context, db *sql.DB, credentialID string) error {
	var storage, ref string
	if err := db.QueryRowContext(ctx, `SELECT storage, ref FROM credentials WHERE id = ?`, credentialID).Scan(&storage, &ref); err != nil {
		return err
	}
	if storage == Keychain {
		if err := exec.CommandContext(ctx, "security", "delete-generic-password", "-s", keychainService, "-a", ref).Run(); err != nil {
			return fmt.Errorf("secrets: keychain delete: %w", err)
		}
	}
	_, err := db.ExecContext(ctx, `DELETE FROM credentials WHERE id = ?`, credentialID)
	return err
}

// Hint is the last four characters, or "" for short secrets.
func Hint(secret string) string {
	if len(secret) < 8 {
		return ""
	}
	return "…" + secret[len(secret)-4:]
}

func keychainSet(ctx context.Context, account, secret string) error {
	// -U updates an existing item; the secret goes through argv only to the
	// local security binary (no shell).
	cmd := exec.CommandContext(ctx, "security", "add-generic-password", "-U", "-s", keychainService, "-a", account, "-w", secret)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("secrets: keychain add: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func keychainGet(ctx context.Context, account string) (string, error) {
	out, err := exec.CommandContext(ctx, "security", "find-generic-password", "-s", keychainService, "-a", account, "-w").Output()
	if err != nil {
		return "", fmt.Errorf("secrets: keychain read %s: %w", account, err)
	}
	return strings.TrimRight(string(out), "\n"), nil
}

func (s *Store) masterKey() ([]byte, error) {
	if v := s.Getenv("ATLAS_MASTER_KEY"); v != "" {
		key, err := hex.DecodeString(v)
		if err != nil || len(key) != chacha20poly1305.KeySize {
			return nil, errors.New("secrets: ATLAS_MASTER_KEY must be 64 hex characters")
		}
		return key, nil
	}
	path := filepath.Join(s.DataDir, "master.key")
	if b, err := os.ReadFile(path); err == nil {
		return hex.DecodeString(strings.TrimSpace(string(b)))
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key := make([]byte, chacha20poly1305.KeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(s.DataDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(key)), 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

func (s *Store) seal(secret string) (string, error) {
	key, err := s.masterKey()
	if err != nil {
		return "", err
	}
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(aead.Seal(nonce, nonce, []byte(secret), nil)), nil
}

func (s *Store) open(sealed string) (string, error) {
	key, err := s.masterKey()
	if err != nil {
		return "", err
	}
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return "", err
	}
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil || len(raw) < aead.NonceSize() {
		return "", errors.New("secrets: sealed value is corrupt")
	}
	plain, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], nil)
	if err != nil {
		return "", errors.New("secrets: cannot open sealed value (wrong master key?)")
	}
	return string(plain), nil
}
