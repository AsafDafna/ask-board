package key

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func Ensure(path string) (string, error) {
	k, err := Read(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return k, err
	}
	b := make([]byte, 32)
	rand.Read(b)
	k = hex.EncodeToString(b)
	f, err := os.CreateTemp(filepath.Dir(path), ".key-*.tmp")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(k)
	if err == nil {
		err = f.Chmod(0o600)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	// A link, unlike a rename, never replaces a key that another process put in place meanwhile.
	if err := os.Link(f.Name(), path); errors.Is(err, fs.ErrExist) {
		return Read(path)
	} else if err != nil {
		return "", err
	}
	return k, nil
}

func Read(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	k := strings.TrimSuffix(string(data), "\n")
	if b, err := hex.DecodeString(k); err != nil || len(b) != 32 {
		return "", fmt.Errorf("%s does not hold a key of 64 hex characters", path)
	}
	return k, nil
}
