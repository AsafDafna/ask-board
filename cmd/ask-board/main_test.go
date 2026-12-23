package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"ask-board/internal/faketool"
	"ask-board/internal/key"
	"ask-board/internal/socket"
)

func TestLockStateRefusesASecondServe(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ask-board")
	path := filepath.Join(dir, "state.json")
	release, err := lockState(path)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(dir, "state.lock")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("lock file: %v, %v", info, err)
	}
	if _, err := lockState(path); err == nil || err.Error() != "another ask-board serve uses "+path {
		t.Fatalf("second lock: %v, want the other-serve error", err)
	}
	release()
	again, err := lockState(path)
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	again()
}

func build(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "ask-board")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

func TestServeAnswersOnTheSocket(t *testing.T) {
	bin, data := build(t), faketool.ShortDir(t)
	if err := os.WriteFile(filepath.Join(data, "settings.json"), []byte(`{"tailscaleHost":"mac.ts.net:8445","login":"dana@github","t3Path":"/usr/bin/false"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	serve := func(page string) (*exec.Cmd, *bytes.Buffer) {
		cmd := exec.CommandContext(ctx, bin, "serve", "--state", filepath.Join(data, "state.json"), "--tailscale", page, "--alerts=false")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			cancel()
			cmd.Wait()
		})
		return cmd, &stderr
	}
	sock := filepath.Join(data, "agent.sock")
	client := socket.Client(sock, 5*time.Second)
	get := func(bearer string) (int, error) {
		req, err := http.NewRequest("GET", "http://ask-board/api/agent/list?address=t3:T1", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+bearer)
		resp, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		resp.Body.Close()
		return resp.StatusCode, nil
	}

	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	page := held.Addr().String()
	blocked, stderr := serve(page)
	if blocked.Wait(); blocked.ProcessState.ExitCode() != 1 {
		t.Errorf("serve without the page's port: %v, want exit 1\n%s", blocked.ProcessState, stderr)
	}
	if _, err := os.Stat(sock); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("serve opened the socket without the page's port: %v", err)
	}

	held.Close()
	first, _ := serve(page)
	deadline := time.Now().Add(20 * time.Second)
	status, err := get("")
	for ; err != nil; status, err = get("") {
		if time.Now().After(deadline) {
			t.Fatalf("no answer on the socket: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if status != http.StatusUnauthorized {
		t.Errorf("without the key: %d, want 401", status)
	}
	k, err := key.Read(filepath.Join(data, "key"))
	if err != nil {
		t.Fatal(err)
	}
	if status, err := get(k); err != nil || status != http.StatusOK {
		t.Errorf("with the key: %d, %v; want 200", status, err)
	}

	second, stderr := serve("127.0.0.1:0")
	if second.Wait(); second.ProcessState.ExitCode() != 1 {
		t.Errorf("a second serve on the same state file: %v, want exit 1\n%s", second.ProcessState, stderr)
	}
	if status, err := get(k); err != nil || status != http.StatusOK {
		t.Errorf("after the second serve: %d, %v; want 200 from the first", status, err)
	}

	visit, err := net.Dial("tcp", page)
	if err != nil {
		t.Fatal(err)
	}
	defer visit.Close()
	io.WriteString(visit, "POST /api/login HTTP/1.1\r\nHost: mac.ts.net:8445\r\nOrigin: https://mac.ts.net:8445\r\nTailscale-User-Login: dana@github\r\nContent-Length: 9\r\nExpect: 100-continue\r\n\r\n")
	// The server asks for the body only when the page's handler waits for it.
	if line, err := bufio.NewReader(visit).ReadString('\n'); !strings.Contains(line, " 100 ") {
		t.Fatalf("slow visit: %q, %v; want 100 Continue", line, err)
	}
	first.Process.Signal(syscall.SIGTERM)
	deadline = time.Now().Add(3 * time.Second)
	for err = nil; err == nil; _, err = get(k) {
		if time.Now().After(deadline) {
			t.Fatal("a slow page visit keeps the socket open 3 seconds after a stop")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestMCPEmptyEnvironment(t *testing.T) {
	bin := build(t)
	data := t.TempDir()
	files := map[string]string{
		"key":           strings.Repeat("ab", 32) + "\n",
		"settings.json": `{"tailscaleHost":"mac.ts.net:8445"}`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(data, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "mcp", "--data", data)
	cmd.Env = []string{}
	cmd.Dir = t.TempDir()
	cmd.Stdin = strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"codex","version":"1"}}}` + "\n" +
			`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
			`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	out, err := cmd.Output()

	if err != nil {
		t.Fatalf("mcp: %v\nstderr: %s", err, stderr.String())
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("%d replies, want 2:\n%s", len(lines), out)
	}
	var init, list struct {
		ID     int
		Result struct {
			ServerInfo struct{ Name string } `json:"serverInfo"`
			Tools      []struct{ Name string }
		}
	}
	if json.Unmarshal([]byte(lines[0]), &init) != nil || init.ID != 1 || init.Result.ServerInfo.Name != "ask-board" {
		t.Fatalf("initialize reply %s", lines[0])
	}
	if json.Unmarshal([]byte(lines[1]), &list) != nil || list.ID != 2 || len(list.Result.Tools) != 4 {
		t.Fatalf("tools/list reply %s", lines[1])
	}
}
