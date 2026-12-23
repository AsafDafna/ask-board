package socket

import (
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ask-board/internal/faketool"
)

func TestListenServesOnlyTheOwner(t *testing.T) {
	dir := faketool.ShortDir(t)
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "agent.sock")
	l, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]os.FileMode{dir: 0o700, path: 0o600} {
		if fi, err := os.Stat(name); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: mode %v, %v; want %v", name, fi.Mode().Perm(), err, want)
		}
	}

	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, r.Host+r.URL.Path)
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	resp, err := Client(path, 5*time.Second).Get("http://ask-board/x")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if body, err := io.ReadAll(resp.Body); err != nil || string(body) != "ask-board/x" {
		t.Errorf("the handler saw %q, %v; want ask-board/x", body, err)
	}
}

func TestListenReplacesALeftoverFile(t *testing.T) {
	path := filepath.Join(faketool.ShortDir(t), "agent.sock")
	old, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	old.SetUnlinkOnClose(false)
	old.Close()

	l, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
}

func TestListenNamesAPathThatIsTooLong(t *testing.T) {
	dir := faketool.ShortDir(t)
	fits := filepath.Join(dir, "א"+strings.Repeat("a", 103-len(dir)-len("/א")))
	l, err := Listen(fits)
	if err != nil {
		t.Fatalf("a path of %d bytes: %v", len(fits), err)
	}
	l.Close()

	_, err = Listen(fits + "a")
	want := "the folder path is too long for a socket file: " + fits + "a has 104 bytes, and macOS allows 103"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %s", err, want)
	}
}
