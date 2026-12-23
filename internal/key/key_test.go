package key

import (
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureCreatesPrivateKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "key")

	k, err := Ensure(path)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := hex.DecodeString(k); err != nil || len(b) != 32 {
		t.Fatalf("key %q: want 64 hex characters", k)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("key file: %v, %v; want mode 0600", info, err)
	}
	again, err := Ensure(path)
	if err != nil || again != k {
		t.Fatalf("second Ensure: %q, %v; want the same key", again, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("folder holds %v, %v; want only the key file", entries, err)
	}
}

func TestEnsureKeepsBadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(path, []byte("not-a-key"), 0o600); err != nil {
		t.Fatal(err)
	}

	if k, err := Ensure(path); err == nil {
		t.Fatalf("Ensure returned %q, want an error", k)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "not-a-key" {
		t.Fatalf("file holds %q, %v; want it unchanged", data, err)
	}
}

func TestReadNeverCreates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")

	if k, err := Read(path); err == nil {
		t.Fatalf("Read returned %q, want an error", k)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stat after Read: %v, want no file", err)
	}
}
