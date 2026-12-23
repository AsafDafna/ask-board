package socket

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Host is the host name in requests over the socket.
const Host = "ask-board"

const maxPath = 103 // bytes; macOS refuses a longer one with "invalid argument"

func Path(data string) string { return filepath.Join(data, "agent.sock") }

func CheckPath(path string) error {
	if len(path) > maxPath {
		return fmt.Errorf("the folder path is too long for a socket file: %s has %d bytes, and macOS allows %d", path, len(path), maxPath)
	}
	return nil
}

// Listen replaces the file at path, so the caller must hold the state lock.
func Listen(path string) (net.Listener, error) {
	if err := CheckPath(path); err != nil {
		return nil, err
	}
	if err := os.Chmod(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

func Client(path string, timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		},
		// Each open session has its own client, and would hold a connection for good.
		DisableKeepAlives: true,
	}}
}
