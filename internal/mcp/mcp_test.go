package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"ask-board/internal/faketool"
	"ask-board/internal/socket"
)

const testKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

type hit struct {
	method, uri, auth string
	body              []byte
}

type fake struct {
	mu   sync.Mutex
	hits []hit
}

func (f *fake) all() []hit {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]hit(nil), f.hits...)
}

func (f *fake) body(t *testing.T, i int) map[string]any {
	t.Helper()
	hits := f.all()
	if len(hits) <= i {
		t.Fatalf("%d requests, want more than %d", len(hits), i)
	}
	var m map[string]any
	if err := json.Unmarshal(hits[i].body, &m); err != nil {
		t.Fatalf("request body %q: %v", hits[i].body, err)
	}
	return m
}

func newFake(t *testing.T, answer func(path string) (int, string)) (*fake, string) {
	t.Helper()
	f := &fake{}
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		uri := r.URL.Path
		if query, err := url.QueryUnescape(r.URL.RawQuery); err == nil && query != "" {
			uri += "?" + query
		}
		f.mu.Lock()
		f.hits = append(f.hits, hit{r.Method, uri, r.Header.Get("Authorization"), body})
		f.mu.Unlock()
		status, reply := http.StatusOK, "{}"
		if answer != nil {
			status, reply = answer(r.URL.Path)
		}
		w.WriteHeader(status)
		io.WriteString(w, reply)
	}))
	path := socket.Path(faketool.ShortDir(t))
	l, err := socket.Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	ts.Listener.Close()
	ts.Listener = l
	ts.Start()
	t.Cleanup(ts.Close)
	return f, path
}

func config(t *testing.T, sock, threadID string) Config {
	t.Helper()
	keyPath := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(keyPath, []byte(testKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "proj-x")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return Config{
		Socket:  sock,
		KeyPath: keyPath,
		PageURL: "https://mac.ts.net:8445/",
		Getenv: func(name string) string {
			if name == "T3CODE_THREAD_ID" {
				return threadID
			}
			return ""
		},
		Dir: dir,
	}
}

type reply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code int `json:"code"`
	} `json:"error"`
}

func serve(t *testing.T, c Config, lines ...string) []reply {
	t.Helper()
	var out bytes.Buffer
	if err := Serve(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out, c); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	var replies []reply
	for _, line := range strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n") {
		if line == "" {
			continue
		}
		var r reply
		if err := json.Unmarshal([]byte(line), &r); err != nil || r.JSONRPC != "2.0" {
			t.Fatalf("reply line %q: %v", line, err)
		}
		replies = append(replies, r)
	}
	return replies
}

func message(t *testing.T, id int, method string, params any) string {
	t.Helper()
	m := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		m["params"] = params
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func callTool(t *testing.T, c Config, name string, args map[string]any) (text string, isError bool) {
	t.Helper()
	replies := serve(t, c, message(t, 1, "tools/call", map[string]any{"name": name, "arguments": args}))
	if len(replies) != 1 || replies[0].Error != nil {
		t.Fatalf("replies %+v, want one result", replies)
	}
	var res struct {
		Content []struct{ Type, Text string }
		IsError bool
	}
	if err := json.Unmarshal(replies[0].Result, &res); err != nil || len(res.Content) != 1 || res.Content[0].Type != "text" {
		t.Fatalf("result %s: %v", replies[0].Result, err)
	}
	return res.Content[0].Text, res.IsError
}

func TestInitialize(t *testing.T) {
	replies := serve(t, config(t, "", ""), message(t, 1, "initialize", map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "1"},
	}))

	if len(replies) != 1 || string(replies[0].ID) != "1" {
		t.Fatalf("replies %+v", replies)
	}
	var res struct {
		ProtocolVersion string                     `json:"protocolVersion"`
		Capabilities    map[string]json.RawMessage `json:"capabilities"`
		ServerInfo      struct{ Name string }      `json:"serverInfo"`
		Instructions    string                     `json:"instructions"`
	}
	if err := json.Unmarshal(replies[0].Result, &res); err != nil {
		t.Fatal(err)
	}
	if res.ProtocolVersion != "2025-06-18" || res.Capabilities["tools"] == nil || res.ServerInfo.Name != "ask-board" ||
		res.Instructions != instructions {
		t.Fatalf("initialize result %s", replies[0].Result)
	}
}

func TestToolsList(t *testing.T) {
	replies := serve(t, config(t, "", ""), message(t, 1, "tools/list", nil))

	var res struct {
		Tools []struct {
			Name        string
			InputSchema struct{ Required []string } `json:"inputSchema"`
		}
	}
	if len(replies) != 1 || json.Unmarshal(replies[0].Result, &res) != nil {
		t.Fatalf("replies %+v", replies)
	}
	var names []string
	for _, tl := range res.Tools {
		names = append(names, tl.Name)
	}
	if want := []string{"ask_owner", "reply_on_question", "close_question", "list_my_questions"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("tools %v, want %v", names, want)
	}
	if !reflect.DeepEqual(res.Tools[0].InputSchema.Required, []string{"title"}) {
		t.Fatalf("ask_owner requires %v, want [title]", res.Tools[0].InputSchema.Required)
	}
}

func askAnswer(path string) (int, string) {
	if path == "/api/agent/ask" {
		return http.StatusOK, `{"id":7}`
	}
	return http.StatusNotFound, `{"error":"wrong path"}`
}

func TestAskWithEnvSession(t *testing.T) {
	f, sock := newFake(t, askAnswer)

	text, isError := callTool(t, config(t, sock, "abc"), "ask_owner", map[string]any{
		"title": "Which cache?", "body": "body **x**", "options": []string{"SQLite", "Redis"}, "recommended": 2,
		"image_svg": "<svg/>", "copy_to": "T2", "session": "other", "project": "ignored",
	})

	if isError || !strings.Contains(text, "Question 7 is open") || !strings.Contains(text, "https://mac.ts.net:8445/#q7") {
		t.Fatalf("result %q, isError %v", text, isError)
	}
	h := f.all()[0]
	if h.method != http.MethodPost || h.uri != "/api/agent/ask" || h.auth != "Bearer "+testKey {
		t.Fatalf("request %s %s, auth %q", h.method, h.uri, h.auth)
	}
	want := map[string]any{
		"title": "Which cache?", "body": "body **x**", "options": []any{"SQLite", "Redis"}, "recommended": 2.0,
		"svg": "<svg/>", "project": "proj-x", "asker": "t3:abc", "copyTo": "t3:T2",
	}
	if got := f.body(t, 0); !reflect.DeepEqual(got, want) {
		t.Fatalf("ask body %v, want %v", got, want)
	}
}

func TestAskWithParamSession(t *testing.T) {
	f, sock := newFake(t, askAnswer)

	text, isError := callTool(t, config(t, sock, ""), "ask_owner", map[string]any{"title": "Which cache?", "session": "thr", "project": "beta"})

	if isError || !strings.Contains(text, "Question 7 is open") {
		t.Fatalf("result %q, isError %v", text, isError)
	}
	if b := f.body(t, 0); b["asker"] != "t3:thr" || b["project"] != "beta" || b["copyTo"] != "" {
		t.Fatalf("ask body %v", b)
	}
}

func TestAskNoSession(t *testing.T) {
	f, sock := newFake(t, askAnswer)

	text, isError := callTool(t, config(t, sock, ""), "ask_owner", map[string]any{"title": "Which cache?", "project": "beta"})

	if !isError || !strings.Contains(text, "orchestrator_capabilities") {
		t.Fatalf("result %q, isError %v", text, isError)
	}
	if n := len(f.all()); n != 0 {
		t.Fatalf("%d requests reached the server", n)
	}
}

func TestServerError(t *testing.T) {
	_, sock := newFake(t, func(string) (int, string) { return http.StatusBadRequest, `{"error":"x"}` })

	text, isError := callTool(t, config(t, sock, "abc"), "ask_owner", map[string]any{"title": "Which cache?"})

	if !isError || text != "x" {
		t.Fatalf("result %q, isError %v", text, isError)
	}
}

func TestCannotReachServer(t *testing.T) {
	c := config(t, socket.Path(faketool.ShortDir(t)), "abc")
	if text, isError := callTool(t, c, "ask_owner", map[string]any{"title": "Which cache?"}); !isError || !strings.Contains(text, "not running") {
		t.Fatalf("server down: result %q, isError %v", text, isError)
	}

	f, sock := newFake(t, askAnswer)
	c = config(t, sock, "abc")
	c.KeyPath = filepath.Join(t.TempDir(), "key")
	if text, isError := callTool(t, c, "ask_owner", map[string]any{"title": "Which cache?"}); !isError || !strings.Contains(text, "key") {
		t.Fatalf("no key: result %q, isError %v", text, isError)
	}
	if n := len(f.all()); n != 0 {
		t.Fatalf("%d requests reached the server without a key", n)
	}
}

func TestReplyCloseList(t *testing.T) {
	list := `[
		{"id":1,"title":"Which cache?","state":"open","waiting":true,"role":"asker","latest":{"author":"agent","kind":"ask","text":""}},
		{"id":2,"title":"Copy me","state":"later","waiting":false,"role":"copy","latest":{"author":"agent","kind":"text","text":"one line"}},
		{"id":3,"title":"Which port?","state":"open","waiting":false,"role":"asker","latest":{"author":"owner","kind":"answer","text":"Option 2: 8080\nline two\n"}}
	]`
	f, sock := newFake(t, func(path string) (int, string) {
		if path == "/api/agent/list" {
			return http.StatusOK, list
		}
		return http.StatusOK, "{}"
	})
	c := config(t, sock, "abc")

	if text, isError := callTool(t, c, "reply_on_question", map[string]any{"number": 3, "text": "more"}); isError {
		t.Fatalf("reply: %q", text)
	}
	if text, isError := callTool(t, c, "close_question", map[string]any{"number": 3, "note": "done"}); isError {
		t.Fatalf("close: %q", text)
	}
	text, isError := callTool(t, c, "list_my_questions", map[string]any{})

	hits := f.all()
	if len(hits) != 3 || hits[0].uri != "/api/agent/questions/3/reply" || hits[1].uri != "/api/agent/questions/3/close" ||
		hits[2].method != http.MethodGet || hits[2].uri != "/api/agent/list?address=t3:abc" {
		t.Fatalf("requests %+v", hits)
	}
	if b := f.body(t, 0); !reflect.DeepEqual(b, map[string]any{"text": "more"}) {
		t.Fatalf("reply body %v", b)
	}
	if b := f.body(t, 1); !reflect.DeepEqual(b, map[string]any{"note": "done"}) {
		t.Fatalf("close body %v", b)
	}
	want := "1  waiting  asker  Which cache?\n    latest: agent:\n" +
		"2  later  copy  Copy me\n    latest: agent: one line\n" +
		"3  answered  asker  Which port?\n    latest: owner:\n    Option 2: 8080\n    line two\n"
	if isError || text != want {
		t.Fatalf("list %q, isError %v, want %q", text, isError, want)
	}
}

func TestLargeSVG(t *testing.T) {
	f, sock := newFake(t, askAnswer)
	svg := "<svg>" + strings.Repeat("<g/>", 300<<10/4) + "</svg>"

	if text, isError := callTool(t, config(t, sock, "abc"), "ask_owner", map[string]any{"title": "Diagram", "image_svg": svg}); isError {
		t.Fatalf("result %q", text)
	}

	if got := f.body(t, 0)["svg"]; got != svg {
		t.Fatalf("svg arrived with %d bytes, want %d", len(got.(string)), len(svg))
	}
	if n := len(f.all()[0].body); n > 512<<10 {
		t.Fatalf("request body is %d bytes, over the server's 512 KiB limit", n)
	}
}

func TestNotification(t *testing.T) {
	replies := serve(t, config(t, "", ""),
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		message(t, 2, "ping", nil))

	if len(replies) != 1 || string(replies[0].ID) != "2" || string(replies[0].Result) != "{}" {
		t.Fatalf("replies %+v, want only the ping's", replies)
	}
}

func TestBadInputKeepsServing(t *testing.T) {
	replies := serve(t, config(t, "", "abc"),
		`{not json`,
		message(t, 2, "resources/list", nil),
		message(t, 3, "tools/call", map[string]any{"name": "no_such_tool", "arguments": map[string]any{}}),
		message(t, 4, "tools/call", map[string]any{"name": "reply_on_question", "arguments": map[string]any{"number": "three"}}),
		message(t, 5, "ping", nil))

	if len(replies) != 5 {
		t.Fatalf("%d replies, want 5: %+v", len(replies), replies)
	}
	for i, want := range []int{-32700, -32601, -32602} {
		if replies[i].Error == nil || replies[i].Error.Code != want {
			t.Fatalf("reply %d: %+v, want error %d", i, replies[i], want)
		}
	}
	if !strings.Contains(string(replies[3].Result), `"isError":true`) {
		t.Fatalf("bad arguments: %s, want a tool error", replies[3].Result)
	}
	if string(replies[4].ID) != "5" || string(replies[4].Result) != "{}" {
		t.Fatalf("ping after bad input: %+v", replies[4])
	}
}

func TestProjectFromWorktree(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main", "alpha")
	git("-C", "alpha", "commit", "-q", "--allow-empty", "-m", "init")
	git("-C", "alpha", "worktree", "add", "-q", "../alpha-wt")
	f, sock := newFake(t, askAnswer)
	c := config(t, sock, "abc")
	c.Dir = filepath.Join(root, "alpha-wt")

	if text, isError := callTool(t, c, "ask_owner", map[string]any{"title": "Which cache?"}); isError {
		t.Fatalf("result %q", text)
	}

	if p := f.body(t, 0)["project"]; p != "alpha" {
		t.Fatalf("project %q, want alpha", p)
	}
}

func TestDraftSendsFileContent(t *testing.T) {
	f, sock := newFake(t, func(string) (int, string) { return http.StatusOK, `{"id":7}` })
	c := config(t, sock, "abc")
	path := filepath.Join(t.TempDir(), "מחירים.csv")
	if err := os.WriteFile(path, []byte("a,b"), 0o600); err != nil {
		t.Fatal(err)
	}
	draft := map[string]any{"to": "office@example.org", "subject": "מחירים", "text": "שלום", "files": []string{path}}

	if text, isError := callTool(t, c, "ask_owner", map[string]any{"title": "Send it?", "draft": draft}); isError {
		t.Fatalf("ask: %q", text)
	}
	if text, isError := callTool(t, c, "reply_on_question", map[string]any{"number": 7, "text": "shorter", "draft": draft}); isError {
		t.Fatalf("reply: %q", text)
	}
	want := map[string]any{"to": "office@example.org", "subject": "מחירים", "text": "שלום",
		"files": []any{map[string]any{"name": "מחירים.csv", "data": "YSxi"}}}
	for i := range 2 {
		if got := f.body(t, i)["draft"]; !reflect.DeepEqual(got, want) {
			t.Fatalf("request %d: draft %v, want %v", i, got, want)
		}
	}
}

func TestDraftFileThatCannotBeSentAsksNothing(t *testing.T) {
	f, sock := newFake(t, askAnswer)
	big := filepath.Join(t.TempDir(), "big.pdf")
	if err := os.WriteFile(big, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, 20<<20+1); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, path, want string }{
		{"a relative path", "manual.pdf", "needs an absolute path"},
		{"a missing file", big + ".old", "no such file"},
		{"a folder", filepath.Dir(big), "not a regular file"},
		{"over 20 MB", big, "over 20 MB"},
	} {
		text, isError := callTool(t, config(t, sock, "abc"), "ask_owner", map[string]any{"title": "Send it?", "draft": map[string]any{"files": []string{c.path}}})
		if !isError || !strings.Contains(text, c.want) {
			t.Errorf("%s: result %q, isError %v", c.name, text, isError)
		}
	}
	if n := len(f.all()); n != 0 {
		t.Fatalf("%d requests, want 0", n)
	}
}
