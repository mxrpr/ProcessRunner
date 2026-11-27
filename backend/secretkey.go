package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// sealPrefix is the format version of a stored secret value: "v1:" + base64(nonce | AES-256-GCM output).
const sealPrefix = "v1:"

// parseKey decodes a key as SECRET_KEY and the key file hold it; from names the source in the error.
func parseKey(s, from string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("%s must be the base64 text of 32 bytes (for example from: openssl rand -base64 32)", from)
	}
	return key, nil
}

// secretKey returns the key of the secret values: SECRET_KEY when set, else the content of dir/secret.key.
// With neither it creates the key file, but never when the database already holds encrypted values
// (encrypted): a new key could not read them, so that is an error.
func secretKey(dir string, encrypted bool) ([]byte, error) {
	if v := os.Getenv("SECRET_KEY"); v != "" {
		return parseKey(v, "SECRET_KEY")
	}
	path := filepath.Join(dir, "secret.key")
	b, err := os.ReadFile(path)
	if err == nil {
		return parseKey(string(b), path)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if encrypted {
		return nil, fmt.Errorf("runner.db holds encrypted secrets but their key is missing: set SECRET_KEY or restore %s", path)
	}
	key := make([]byte, 32)
	rand.Read(key) // crypto/rand.Read never returns an error since Go 1.24
	// O_EXCL: an existing key is never replaced. Synced (file and directory) before anything is encrypted
	// with it, because a power loss must not keep the encrypted values and lose their key.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	_, err = f.WriteString(base64.StdEncoding.EncodeToString(key) + "\n")
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return nil, fmt.Errorf("write %s: %w", path, err)
	}
	d, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err = errors.Join(d.Sync(), d.Close()); err != nil {
		return nil, fmt.Errorf("sync %s: %w", dir, err)
	}
	return key, nil
}

// initSecrets loads the key and leaves every stored secret value encrypted with it. The first start
// encrypts the plaintext values of older versions, in one transaction with the secrets_encrypted flag.
// Later starts check that the key opens every value, so a missing or wrong key stops the start instead
// of failing runs later.
func (s *Store) initSecrets() error {
	var n int
	var encrypted bool
	err := s.db.QueryRow(`SELECT (SELECT count(*) FROM secrets), EXISTS(SELECT 1 FROM meta WHERE key = 'secrets_encrypted')`).
		Scan(&n, &encrypted)
	if err != nil {
		return err
	}
	key, err := secretKey(s.dir, encrypted && n > 0)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	if s.aead, err = cipher.NewGCM(block); err != nil {
		return err
	}
	stored := map[string]string{}
	err = inTx(s.db, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT name, value FROM secrets`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var name, value string
			if err := rows.Scan(&name, &value); err != nil {
				return err
			}
			stored[name] = value
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for name, value := range stored {
			if encrypted {
				_, err = s.open(name, value)
			} else {
				_, err = tx.Exec(`UPDATE secrets SET value = ? WHERE name = ?`, s.seal(name, value), name)
			}
			if err != nil {
				return err
			}
		}
		if !encrypted {
			_, err = tx.Exec(`INSERT INTO meta(key, value) VALUES('secrets_encrypted', ?)`, nowUTC())
		}
		return err
	})
	if err != nil || encrypted || len(stored) == 0 {
		return err
	}
	// The pages with the plaintext values are still in the database file until the WAL is copied into it.
	var busy, logged, done int
	err = s.db.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logged, &done)
	if err != nil || busy != 0 {
		slog.Warn("secrets are encrypted, but their old plaintext stays in runner.db until its next checkpoint (a restart)", "err", err)
	}
	return nil
}

// seal encrypts the value of secret name with a fresh random nonce. The name is authenticated with it,
// so a value copied to another row does not open there.
func (s *Store) seal(name, value string) string {
	nonce := make([]byte, s.aead.NonceSize())
	rand.Read(nonce) // crypto/rand.Read never returns an error since Go 1.24
	return sealPrefix + base64.StdEncoding.EncodeToString(s.aead.Seal(nonce, nonce, []byte(value), []byte(name)))
}

// open decrypts the stored value of secret name.
func (s *Store) open(name, stored string) (string, error) {
	b64, ok := strings.CutPrefix(stored, sealPrefix)
	raw, err := base64.StdEncoding.DecodeString(b64)
	n := s.aead.NonceSize()
	if ok && err == nil && len(raw) >= n {
		var value []byte
		if value, err = s.aead.Open(nil, raw[:n], raw[n:], []byte(name)); err == nil {
			return string(value), nil
		}
	}
	return "", fmt.Errorf("secret %s cannot be decrypted: SECRET_KEY or secret.key is not the key it was encrypted with, or runner.db was changed", name)
}
