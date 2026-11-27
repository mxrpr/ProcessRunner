package main

import (
	"database/sql"
	"encoding/base64"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The base64 text of 32 bytes: two different keys.
const (
	testKeyA = "QUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUE="
	testKeyB = "QkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkI="
)

func TestSecretsAreEncrypted(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	putSecret(t, s, "a", "same-value-123", "a.example:1")
	putSecret(t, s, "b", "same-value-123", "b.example:2")
	want := map[string]Secret{"a": {"same-value-123", "a.example:1"}, "b": {"same-value-123", "b.example:2"}}
	if got, err := s.LoadSecrets(); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("secrets = %v (%v)", got, err)
	}
	rawA, rawB := rawSecret(t, s, "a"), rawSecret(t, s, "b")
	for _, raw := range []string{rawA, rawB} {
		b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(raw, "v1:"))
		// 12 bytes nonce + the value + 16 bytes tag
		if !strings.HasPrefix(raw, "v1:") || err != nil || len(b) != 12+len("same-value-123")+16 || strings.Contains(string(b), "same-value") {
			t.Errorf("stored value %q is not v1: + base64(nonce, ciphertext, tag)", raw)
		}
	}
	if rawA == rawB {
		t.Error("the same value was stored the same twice: the nonce is not random")
	}
	if s, err = NewStore(dir); err != nil { // a restart reads them with the key file
		t.Fatal(err)
	}
	if got, err := s.LoadSecrets(); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("secrets after a restart = %v (%v)", got, err)
	}

	// A value moved to another secret does not open there: the name is authenticated.
	if _, err := s.db.Exec(`UPDATE secrets SET value = ? WHERE name = 'b'`, rawA); err != nil {
		t.Fatal(err)
	}
	if got, err := s.LoadSecrets(); err == nil || !strings.Contains(err.Error(), "secret b cannot be decrypted") {
		t.Errorf("after the swap: secrets = %v, err = %v", got, err)
	}
	if _, err := NewStore(dir); err == nil || !strings.Contains(err.Error(), "secret b cannot be decrypted") {
		t.Errorf("start after the swap: err = %v", err)
	}
}

// The secrets of a database from before the encryption are encrypted by the first start.
func TestMigratePlaintextSecrets(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "runner.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(migrations[0] + migrations[1] + `; PRAGMA user_version = 2;
		INSERT INTO secrets(name, value, host) VALUES('k1', 'plain-one', 'a.example:443'), ('k2', 'v1:plain-two', 'https://b.example');
		INSERT INTO meta(key, value) VALUES('json_import', 'x');`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	want := map[string]Secret{"k1": {"plain-one", "a.example:443"}, "k2": {"v1:plain-two", "https://b.example"}}
	for _, start := range []string{"first", "second"} {
		s, err := NewStore(dir)
		if err != nil {
			t.Fatal(start, err)
		}
		if got, err := s.LoadSecrets(); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s start: secrets = %v (%v)", start, got, err)
		}
		for name := range want {
			if raw := rawSecret(t, s, name); !strings.HasPrefix(raw, "v1:") || strings.Contains(raw, "plain") {
				t.Errorf("%s start: stored value of %s = %q", start, name, raw)
			}
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "runner.db"))
	wal, _ := os.ReadFile(filepath.Join(dir, "runner.db-wal"))
	if err != nil || strings.Contains(string(b)+string(wal), "plain-one") {
		t.Errorf("runner.db still holds a plaintext value (%v)", err)
	}
}

func TestSecretKeyMissingOrWrong(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	putSecret(t, s, "a", "value-123", "a.example:1")
	keyPath := filepath.Join(dir, "secret.key")
	key, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("SECRET_KEY", testKeyB)
	if _, err := NewStore(dir); err == nil || !strings.Contains(err.Error(), "secret a cannot be decrypted") {
		t.Errorf("wrong SECRET_KEY: err = %v", err)
	}
	t.Setenv("SECRET_KEY", "")
	if err := os.Remove(keyPath); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStore(dir); err == nil || !strings.Contains(err.Error(), "their key is missing") {
		t.Errorf("no key: err = %v", err)
	}
	if _, err := os.Stat(keyPath); !os.IsNotExist(err) {
		t.Errorf("a new key file was created over encrypted secrets (%v)", err)
	}
	for _, bad := range []string{"", "not base64!", base64.StdEncoding.EncodeToString([]byte("sixteen bytes key"))} {
		if err := os.WriteFile(keyPath, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := NewStore(dir); err == nil || !strings.Contains(err.Error(), "secret.key must be the base64 text of 32 bytes") {
			t.Errorf("key file %q: err = %v", bad, err)
		}
		if b, _ := os.ReadFile(keyPath); string(b) != bad {
			t.Errorf("key file %q was replaced by %q", bad, b)
		}
	}
	// With the key back, and the same key in SECRET_KEY instead of the file, the secret is read again.
	if err := os.WriteFile(keyPath, key, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, viaEnv := range []bool{false, true} {
		if viaEnv {
			t.Setenv("SECRET_KEY", strings.TrimSpace(string(key)))
			if err := os.Remove(keyPath); err != nil {
				t.Fatal(err)
			}
		}
		s, err := NewStore(dir)
		if err != nil {
			t.Fatal(viaEnv, err)
		}
		if got, err := s.LoadSecrets(); err != nil || got["a"].Value != "value-123" {
			t.Errorf("env %v: secrets = %v (%v)", viaEnv, got, err)
		}
	}

	// Without any secret there is nothing a new key could lose: the start creates one.
	if err := s.DeleteSecret("a"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SECRET_KEY", "")
	if _, err := NewStore(dir); err != nil {
		t.Errorf("no key and no secret: %v", err)
	}
	if b, err := os.ReadFile(keyPath); err != nil || string(b) == string(key) || len(strings.TrimSpace(string(b))) != 44 {
		t.Errorf("new key file = %q (%v)", b, err)
	}
}

func TestSecretKeyEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SECRET_KEY", testKeyA+"\n") // a trailing newline, as from a file, is fine
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	putSecret(t, s, "a", "value-123", "a.example:1")
	if _, err := os.Stat(filepath.Join(dir, "secret.key")); !os.IsNotExist(err) {
		t.Errorf("a key file was created although SECRET_KEY is set (%v)", err)
	}
	if s, err = NewStore(dir); err != nil {
		t.Fatal(err)
	}
	if got, err := s.LoadSecrets(); err != nil || got["a"].Value != "value-123" {
		t.Errorf("secrets = %v (%v)", got, err)
	}
	for _, bad := range []string{"not base64!", "c2hvcnQ=", testKeyA + testKeyA} {
		t.Setenv("SECRET_KEY", bad)
		_, err := NewStore(dir)
		if err == nil || !strings.Contains(err.Error(), "SECRET_KEY must be the base64 text of 32 bytes") || strings.Contains(err.Error(), bad) {
			t.Errorf("SECRET_KEY %q: err = %v", bad, err)
		}
	}
}
