package settings

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ask-board/internal/faketool"
)

func fakeTailscale(t *testing.T, status string) string {
	t.Helper()
	return faketool.Write(t, "tailscale", []faketool.Rule{{Args: []string{"status", "--json"}, Stdout: status}})
}

func TestDetect(t *testing.T) {
	ts := fakeTailscale(t, `{"Self":{"DNSName":"mac.tail1.ts.net.","UserID":7},"User":{"7":{"LoginName":"dana@github","DisplayName":"Dana Levi"}}}`)
	host, login, owner, err := Detect(ts, 8445)
	if err != nil {
		t.Fatal(err)
	}
	if host != "mac.tail1.ts.net:8445" || login != "dana@github" || owner != "Dana" {
		t.Fatalf("got host %q, login %q, owner %q", host, login, owner)
	}
}

func TestDetectNoDisplayName(t *testing.T) {
	ts := fakeTailscale(t, `{"Self":{"DNSName":"mac.tail1.ts.net.","UserID":7},"User":{"7":{"LoginName":"dana@example.com","DisplayName":""}}}`)
	_, login, owner, err := Detect(ts, 8445)
	if err != nil {
		t.Fatal(err)
	}
	if login != "dana@example.com" || owner != "dana" {
		t.Fatalf("got login %q, owner %q", login, owner)
	}
}

func TestDetectSignedOut(t *testing.T) {
	ts := fakeTailscale(t, `{"Self":{"DNSName":"","UserID":7},"User":{"7":{"LoginName":"dana@github","DisplayName":"Dana Levi"}}}`)
	_, _, _, err := Detect(ts, 8445)
	if err == nil || !strings.Contains(err.Error(), "Tailscale") {
		t.Fatalf("got %v, want an error that names Tailscale", err)
	}
}

func TestDetectNoUser(t *testing.T) {
	ts := fakeTailscale(t, `{"Self":{"DNSName":"mac.tail1.ts.net.","UserID":7},"User":{}}`)
	_, _, _, err := Detect(ts, 8445)
	if err == nil || !strings.Contains(err.Error(), "no user") {
		t.Fatalf("got %v, want an error about the missing user", err)
	}
}

func TestMacFirstName(t *testing.T) {
	for _, c := range []struct{ stdout, want string }{
		{"dana levi\n", "Dana"},
		{"", ""},
	} {
		id := faketool.Write(t, "id", []faketool.Rule{{Args: []string{"-F"}, Stdout: c.stdout}})
		if got := MacFirstName(id); got != c.want {
			t.Errorf("full name %q: got %q, want %q", c.stdout, got, c.want)
		}
	}
	if got := MacFirstName(filepath.Join(t.TempDir(), "missing")); got != "" {
		t.Errorf("missing id tool: got %q, want empty", got)
	}
}

func TestSaveLoad(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	path := filepath.Join(dir, "settings.json")
	want := Settings{
		TailscaleHost: "mac.tail1.ts.net:8445",
		Login:         "dana@github",
		OwnerName:     "Dana",
		T3Path:        "/opt/t3/bin/t3",
		TailscalePath: "/usr/local/bin/tailscale",
	}
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for p, mode := range map[string]os.FileMode{dir: 0o700, path: 0o600} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != mode {
			t.Errorf("%s has mode %o, want %o", p, fi.Mode().Perm(), mode)
		}
	}
}

func TestLoadMissing(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "settings.json"))
	if err == nil || !strings.Contains(err.Error(), "run setup from the ask-board repo folder") {
		t.Fatalf("got %v, want an error that says run setup from the ask-board repo folder", err)
	}
}

func TestFindTool(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain")
	first := filepath.Join(dir, "first")
	second := filepath.Join(dir, "second")
	for path, mode := range map[string]os.FileMode{plain: 0o644, first: 0o755, second: 0o755} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), mode); err != nil {
			t.Fatal(err)
		}
	}
	got, err := FindTool("", filepath.Join(dir, "missing"), dir, plain, first, second)
	if err != nil {
		t.Fatal(err)
	}
	if got != first {
		t.Fatalf("got %q, want %q", got, first)
	}
	if _, err := FindTool("", plain); err == nil {
		t.Fatal("got no error when no candidate is executable")
	}
}

func TestLoadMacRefusesABadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "other-mac.json")
	if _, err := LoadMac(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("no file: %v, want fs.ErrNotExist", err)
	}
	for _, content := range []string{
		`{"address":`,
		`{"address":"http://mac.example.ts.net:8445","key":"k"}`,
		`{"address":"https://","key":"k"}`,
		`{"address":"https://mac.example.ts.net:8445/x","key":"k"}`,
		`{"address":"https://mac.example.ts.net:8445"}`,
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := LoadMac(path); err == nil || errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: %+v, %v; want an error about its content", content, got, err)
		}
	}
}
