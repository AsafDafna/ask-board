package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"ask-board/internal/faketool"
	"ask-board/internal/inbox"
	"ask-board/internal/socket"
	"ask-board/web"
)

const (
	tsHost   = "mac.example-tailnet.ts.net:8445"
	login    = "dana@github"
	testKey  = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	wrongKey = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"

	wantPagePolicy  = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; manifest-src 'self'; worker-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
	wantImagePolicy = "default-src 'none'; style-src 'unsafe-inline'; sandbox"
	wantFilePolicy  = "default-src 'none'; style-src 'unsafe-inline'; img-src 'self'; frame-ancestors 'none'; sandbox"
	wantPDFPolicy   = "default-src 'none'; style-src 'unsafe-inline'; object-src 'self'; frame-ancestors 'none'"
)

var t0 = time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)

func config() Config {
	return Config{
		Key:           testKey,
		TailscaleHost: tsHost,
		AllowedLogin:  login,
		Idle:          func() (time.Duration, error) { return time.Hour, nil },
		IdleAfter:     3 * time.Minute,
	}
}

func openInbox(t *testing.T) *inbox.Inbox {
	t.Helper()
	in, err := inbox.Open(filepath.Join(t.TempDir(), "state.json"), t0)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func ask(t *testing.T, in *inbox.Inbox, svg string) int {
	t.Helper()
	id, _, err := in.Ask(inbox.AskRequest{
		Title: "Which cache?", Body: "body", Project: "p", SVG: svg,
		Asker: inbox.Address{Kind: "t3", ID: "T1"},
	}, t0)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func localRequest(method, target string, body io.Reader) *http.Request {
	r := httptest.NewRequest(method, target, body)
	r.Host = socket.Host
	r.Header.Set("Authorization", "Bearer "+testKey)
	return r
}

func agentRequest(target, body string) *http.Request {
	r := localRequest("POST", target, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	return r
}

func tsRequest(method, target string, body io.Reader) *http.Request {
	r := httptest.NewRequest(method, target, body)
	r.Host = tsHost
	r.Header.Set("Tailscale-User-Login", login)
	return r
}

// pageRequest is what the unlocked page sends: the key cookie, and the page's Origin on a POST.
func pageRequest(method, target string, body io.Reader) *http.Request {
	r := tsRequest(method, target, body)
	r.AddCookie(&http.Cookie{Name: "ask_board", Value: testKey})
	if method != "GET" {
		r.Header.Set("Origin", "https://"+tsHost)
	}
	return r
}

func do(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestHostCheck(t *testing.T) {
	s := New(openInbox(t), config())
	cases := []struct {
		name    string
		handler http.Handler
		request func(string, string, io.Reader) *http.Request
		target  string
		host    string
		want    int
	}{
		{"local own host", s.LocalHandler(), localRequest, "/api/agent/list?address=t3:T1", "ask-board", 200},
		{"local other host", s.LocalHandler(), localRequest, "/api/agent/list?address=t3:T1", "evil.example", 403},
		{"tailscale own host", s.TailscaleHandler(), tsRequest, "/", tsHost, 200},
		{"tailscale given the backend address", s.TailscaleHandler(), tsRequest, "/", "127.0.0.1:8721", 403},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := c.request("GET", c.target, nil)
			r.Host = c.host
			if got := do(c.handler, r).Code; got != c.want {
				t.Fatalf("status %d, want %d", got, c.want)
			}
		})
	}
}

func TestTailscaleNeedsLogin(t *testing.T) {
	noLogin := config()
	noLogin.AllowedLogin = ""
	cases := []struct {
		name  string
		cfg   Config
		login string
		want  int
	}{
		{"no header", config(), "", 403},
		{"another account", config(), "someone@github", 403},
		{"owner", config(), login, 200},
		{"no allowed login configured, no header", noLogin, "", 403},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := New(openInbox(t), c.cfg).TailscaleHandler()
			r := tsRequest("GET", "/", nil)
			r.Header.Del("Tailscale-User-Login")
			if c.login != "" {
				r.Header.Set("Tailscale-User-Login", c.login)
			}
			if got := do(h, r).Code; got != c.want {
				t.Fatalf("status %d, want %d", got, c.want)
			}
		})
	}
}

func TestAgentRoutesLocalOnly(t *testing.T) {
	in := openInbox(t)
	s := New(in, config())

	w := do(s.TailscaleHandler(), pageRequest("POST", "/api/agent/ask", strings.NewReader(`{"title":"T","body":"b","project":"p","asker":"t3:T1"}`)))
	if w.Code != 404 || len(in.Snapshot().Questions) != 0 {
		t.Fatalf("tailscale: status %d, %d questions; want 404 and none", w.Code, len(in.Snapshot().Questions))
	}

	// 400 means the request passed every check and the handler refused the empty ask.
	if got := do(s.LocalHandler(), agentRequest("/api/agent/ask", "{}")).Code; got != 400 {
		t.Fatalf("no Origin: status %d, want 400", got)
	}
	r := agentRequest("/api/agent/ask", "{}")
	r.Header.Set("Origin", "http://ask-board")
	wantError(t, do(s.LocalHandler(), r), 403, "agent routes refuse requests from a browser")
}

func TestLocalServesAgentsOnly(t *testing.T) {
	h := New(openInbox(t), config()).LocalHandler()
	for _, target := range []string{"/", "/static/app.js", "/api/state"} {
		if got := do(h, localRequest("GET", target, nil)).Code; got != 404 {
			t.Errorf("GET %s: status %d, want 404", target, got)
		}
	}
}

func TestAgentRoutesNeedKey(t *testing.T) {
	in := openInbox(t)
	cfg := config()
	cfg.T3Path = faketool.Write(t, "t3", []faketool.Rule{anyActiveSession})
	h := New(in, cfg).LocalHandler()
	noKey := cfg
	noKey.Key = ""
	noKeyIn := openInbox(t)
	body := `{"title":"Which cache?","body":"b","project":"p","asker":"t3:T1"}`

	cases := []struct {
		name          string
		handler       http.Handler
		authorization string
	}{
		{"no Authorization", h, ""},
		{"a wrong key", h, "Bearer " + wrongKey},
		{"the key as Basic", h, "Basic " + testKey},
		{"a server without a key, given an empty key", New(noKeyIn, noKey).LocalHandler(), "Bearer "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := agentRequest("/api/agent/ask", body)
			r.Header.Del("Authorization")
			if c.authorization != "" {
				r.Header.Set("Authorization", c.authorization)
			}
			wantError(t, do(c.handler, r), 401, "the key is missing or wrong")
		})
	}
	if n, m := len(in.Snapshot().Questions), len(noKeyIn.Snapshot().Questions); n != 0 || m != 0 {
		t.Fatalf("%d and %d questions, want none", n, m)
	}
	if w := do(h, agentRequest("/api/agent/ask", body)); w.Code != 200 || len(in.Snapshot().Questions) != 1 {
		t.Fatalf("the right key: status %d, body %q; want 200 and one question", w.Code, w.Body.String())
	}
}

func TestPageAPINeedsKeyCookie(t *testing.T) {
	in := openInbox(t)
	id := ask(t, in, "<svg/>")
	if _, err := in.Reply(id, "a draft", &inbox.DraftRequest{Files: []inbox.Upload{{Name: "a.pdf", Data: []byte("%PDF-")}}}, t0); err != nil {
		t.Fatal(err)
	}
	h := New(in, config()).TailscaleHandler()
	later := "/api/questions/" + strconv.Itoa(id) + "/later"

	routes := []struct{ method, target, body string }{
		{"GET", "/api/state", ""},
		{"GET", "/api/events", ""},
		{"GET", "/api/questions/" + strconv.Itoa(id) + "/image.svg", ""},
		{"GET", "/api/questions/" + strconv.Itoa(id) + "/files/" + in.Snapshot().Questions[0].Draft.Files[0].ID, ""},
		{"POST", later, "{}"},
		{"POST", "/api/push/subscribe", subscriptionJSON(subscription(t, "https://push.example/device"))},
	}
	// An ended request ends the stream, so a missing check fails here instead of hanging.
	ended, end := context.WithCancel(context.Background())
	end()
	for _, rt := range routes {
		for name, cookie := range map[string]string{"no cookie": "", "a wrong cookie": wrongKey} {
			t.Run(rt.method+" "+rt.target+", "+name, func(t *testing.T) {
				r := pageRequest(rt.method, rt.target, strings.NewReader(rt.body)).WithContext(ended)
				r.Header.Del("Cookie")
				if cookie != "" {
					r.AddCookie(&http.Cookie{Name: "ask_board", Value: cookie})
				}
				wantError(t, do(h, r), 401, "this browser has no key")
			})
		}
	}
	if s := in.Snapshot(); s.Questions[0].State != "open" || len(s.Subscriptions) != 0 {
		t.Fatalf("state %q, %d subscriptions after refused requests; want open and none", s.Questions[0].State, len(s.Subscriptions))
	}

	for _, origin := range []string{"", "http://127.0.0.1:8721"} {
		r := pageRequest("POST", later, strings.NewReader("{}"))
		r.Header.Del("Origin")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		wantError(t, do(h, r), 403, "this origin is not allowed")
	}

	// The stream never ends in a recorder; TestEventsSendsStateOnConnectAndChange covers it with the cookie.
	for _, rt := range routes {
		if rt.target == "/api/events" {
			continue
		}
		if w := do(h, pageRequest(rt.method, rt.target, strings.NewReader(rt.body))); w.Code != 200 {
			t.Errorf("%s %s with the cookie: status %d, body %q", rt.method, rt.target, w.Code, w.Body.String())
		}
	}
	if q := in.Snapshot().Questions[0]; q.State != "later" {
		t.Fatalf("state %q, want later", q.State)
	}
}

func TestLogin(t *testing.T) {
	h := New(openInbox(t), config()).TailscaleHandler()
	login := func(handler http.Handler, origin, body string) *httptest.ResponseRecorder {
		r := tsRequest("POST", "/api/login", strings.NewReader(body))
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		return do(handler, r)
	}
	right := "https://" + tsHost

	w := login(h, right, `{"key":" `+testKey+"\\n\"}")
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != "{}" {
		t.Fatalf("right key: status %d, body %q", w.Code, w.Body.String())
	}
	want := "ask_board=" + testKey + "; Path=/; Max-Age=34560000; HttpOnly; Secure; SameSite=Strict"
	if got := w.Header().Values("Set-Cookie"); len(got) != 1 || got[0] != want {
		t.Fatalf("Set-Cookie %q, want %q", got, want)
	}

	noKey := config()
	noKey.Key = ""
	refused := []struct {
		name         string
		handler      http.Handler
		origin, body string
		status       int
		text         string
	}{
		{"a wrong key", h, right, `{"key":"` + wrongKey + `"}`, 401, "that key is wrong"},
		{"a server without a key, given an empty key", New(openInbox(t), noKey).TailscaleHandler(), right, `{"key":""}`, 401, "that key is wrong"},
		{"no Origin", h, "", `{"key":"` + testKey + `"}`, 403, "this origin is not allowed"},
		{"another site", h, "https://evil.example", `{"key":"` + testKey + `"}`, 403, "this origin is not allowed"},
	}
	for _, c := range refused {
		t.Run(c.name, func(t *testing.T) {
			w := login(c.handler, c.origin, c.body)
			wantError(t, w, c.status, c.text)
			if got := w.Header().Values("Set-Cookie"); len(got) != 0 {
				t.Fatalf("Set-Cookie %q, want none", got)
			}
		})
	}
}

func TestIndexSetsNoCookie(t *testing.T) {
	handler := New(openInbox(t), config()).TailscaleHandler()
	for _, c := range []struct{ target, file, contentType string }{
		{"/", "static/index.html", "text/html; charset=utf-8"},
		{"/sw.js", "static/sw.js", "text/javascript"},
	} {
		page, err := fs.ReadFile(web.Static, c.file)
		if err != nil {
			t.Fatal(err)
		}
		w := do(handler, tsRequest("GET", c.target, nil))
		h := w.Header()
		if w.Code != 200 || w.Body.String() != string(page) || h.Get("Content-Type") != c.contentType {
			t.Fatalf("GET %s without a key: status %d, type %q, body %q; want 200, %q and %s", c.target, w.Code, h.Get("Content-Type"), w.Body.String(), c.contentType, c.file)
		}
		if got := h.Values("Set-Cookie"); len(got) != 0 {
			t.Fatalf("GET %s: Set-Cookie %q, want none", c.target, got)
		}
		if got := h.Get("Content-Security-Policy"); got != wantPagePolicy {
			t.Fatalf("GET %s: CSP %q", c.target, got)
		}
		if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "no-referrer" {
			t.Fatalf("GET %s: headers %v", c.target, h)
		}
	}
}

func TestPageFilesAreNotKept(t *testing.T) {
	handler := New(openInbox(t), config()).TailscaleHandler()
	for _, target := range []string{"/", "/sw.js", "/static/app.js", "/static/style.css"} {
		if w := do(handler, tsRequest("GET", target, nil)); w.Code != 200 || w.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("GET %s: status %d, Cache-Control %q; want 200 and no-cache, so a reload gets the new page", target, w.Code, w.Header().Get("Cache-Control"))
		}
	}
}

func TestImageIsSandboxed(t *testing.T) {
	in := openInbox(t)
	svg := `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`
	withImage := ask(t, in, svg)
	without := ask(t, in, "")
	h := New(in, config()).TailscaleHandler()

	w := do(h, pageRequest("GET", "/api/questions/"+strconv.Itoa(withImage)+"/image.svg", nil))
	if w.Code != 200 || w.Body.String() != svg {
		t.Fatalf("status %d, body %q", w.Code, w.Body.String())
	}
	hd := w.Header()
	if hd.Get("Content-Type") != "image/svg+xml" || hd.Get("Content-Security-Policy") != wantImagePolicy {
		t.Fatalf("headers %v", hd)
	}
	if hd.Get("Cache-Control") != "no-store" || hd.Get("X-Content-Type-Options") != "nosniff" || hd.Get("Cross-Origin-Resource-Policy") != "same-origin" {
		t.Fatalf("headers %v", hd)
	}

	if got := do(h, pageRequest("GET", "/api/questions/"+strconv.Itoa(without)+"/image.svg", nil)).Code; got != 404 {
		t.Fatalf("question without an image: status %d, want 404", got)
	}
}

func TestBodyCap(t *testing.T) {
	cases := []struct {
		name      string
		padding   int
		chunked   bool
		want      int
		questions int
	}{
		{"over the cap with a length", 28 << 20, false, 413, 0},
		{"over the cap, chunked", 28 << 20, true, 413, 0},
		{"a full set of draft files, chunked", 27 << 20, true, 200, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := openInbox(t)
			cfg := config()
			cfg.T3Path = faketool.Write(t, "t3", []faketool.Rule{anyActiveSession})
			h := New(in, cfg).LocalHandler()
			// Leading whitespace keeps the JSON valid, so only the cap can stop this ask.
			body := strings.Repeat(" ", c.padding) + `{"title":"Cap test","body":"b","project":"p","asker":"t3:T1"}`
			r := agentRequest("/api/agent/ask", body)
			if c.chunked {
				r.ContentLength = -1
			}
			if got := do(h, r).Code; got != c.want {
				t.Fatalf("status %d, want %d", got, c.want)
			}
			if n := len(in.Snapshot().Questions); n != c.questions {
				t.Fatalf("%d questions, want %d", n, c.questions)
			}
		})
	}

	in := openInbox(t)
	answer := "/api/questions/" + strconv.Itoa(ask(t, in, "")) + "/answer"
	body := strings.Repeat(" ", 512<<10) + `{"text":"x"}`
	if got := do(New(in, config()).TailscaleHandler(), pageRequest("POST", answer, strings.NewReader(body))).Code; got != 413 {
		t.Fatalf("a page request over 512 KiB: status %d, want 413", got)
	}
}

func TestEventsSendsStateOnConnectAndChange(t *testing.T) {
	in := openInbox(t)
	base, stop := context.WithCancel(context.Background())
	defer stop()
	ts := httptest.NewUnstartedServer(New(in, config()).TailscaleHandler())
	ts.Config.BaseContext = func(net.Listener) context.Context { return base }
	ts.Start()
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", ts.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = tsHost
	req.Header.Set("Tailscale-User-Login", login)
	req.AddCookie(&http.Cookie{Name: "ask_board", Value: testKey})
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); resp.StatusCode != 200 || ct != "text/event-stream" {
		t.Fatalf("status %d, content type %q", resp.StatusCode, ct)
	}
	stream := bufio.NewReader(resp.Body)

	if v := readState(t, stream); len(v.Groups) != 0 || v.Version != web.Version {
		t.Fatalf("first state: groups %+v, version %q; want none and %q", v.Groups, v.Version, web.Version)
	}
	id := ask(t, in, "")
	v := readState(t, stream)
	if len(v.Groups) != 1 || v.Groups[0].Sessions[0].Questions[0].ID != id {
		t.Fatalf("second state %+v, want question %d", v.Groups, id)
	}

	stop()
	if _, err := io.ReadAll(stream); err != nil {
		t.Fatalf("stream did not end cleanly after the base context ended: %v", err)
	}
}

func TestMacAlertStream(t *testing.T) {
	f := newFixture(t, []faketool.Rule{t3Thread("T1", "Cache work", "running")}, func(c *Config) {
		c.Idle = func() (time.Duration, error) { return 10 * time.Second, nil }
	})
	base, stop := context.WithCancel(context.Background())
	defer stop()
	ts := httptest.NewUnstartedServer(f.h)
	ts.Config.BaseContext = func(net.Listener) context.Context { return base }
	ts.Start()
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", ts.URL+"/api/agent/mac-alerts", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = socket.Host
	req.Header.Set("Authorization", "Bearer "+testKey)
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); resp.StatusCode != 200 || ct != "text/event-stream" {
		t.Fatalf("status %d, content type %q", resp.StatusCode, ct)
	}
	stream := bufio.NewReader(resp.Body)
	if line, err := stream.ReadString('\n'); err != nil || line != ": ok\n" {
		t.Fatalf("first line %q, %v; want the ok comment", line, err)
	}

	f.ask(t, "Which cache?", "t3:T1", "")

	var data string
	for !strings.HasPrefix(data, "data: ") {
		if data, err = stream.ReadString('\n'); err != nil {
			t.Fatalf("reading the stream: %v", err)
		}
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(strings.TrimPrefix(data, "data: ")), &got); err != nil {
		t.Fatalf("data %q: %v", data, err)
	}
	if want := map[string]string{"title": "New question · p", "body": "Which cache?", "link": "t3code://threads/e/T1"}; !maps.Equal(got, want) {
		t.Fatalf("alert %v, want %v", got, want)
	}
}

func readState(t *testing.T, r *bufio.Reader) inbox.View {
	t.Helper()
	var event, data string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("reading the stream: %v", err)
		}
		line = strings.TrimSuffix(line, "\n")
		switch {
		case line == "" && event != "":
			if event != "state" {
				t.Fatalf("event %q, want state", event)
			}
			var v inbox.View
			if err := json.Unmarshal([]byte(data), &v); err != nil {
				t.Fatalf("data %q: %v", data, err)
			}
			return v
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data = strings.TrimPrefix(line, "data: ")
		}
	}
}
