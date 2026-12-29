package server

import (
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ask-board/internal/faketool"
	"ask-board/internal/inbox"
	"ask-board/internal/push"
)

type fixture struct {
	in     *inbox.Inbox
	s      *Server
	h      http.Handler
	ts     http.Handler
	t3     string
	pushes func() int
}

func newFixture(t *testing.T, t3Rules []faketool.Rule, change ...func(*Config)) *fixture {
	t.Helper()
	sender, sub, pushes := pushService(t, http.StatusCreated)
	f := &fixture{in: openInbox(t), t3: faketool.Write(t, "t3", t3Rules)}
	if err := f.in.Subscribe(sub); err != nil {
		t.Fatal(err)
	}
	c := config()
	c.T3Path, c.Push = f.t3, sender
	for _, ch := range change {
		ch(&c)
	}
	f.s = New(f.in, c)
	f.h = f.s.LocalHandler()
	f.ts = f.s.TailscaleHandler()
	t.Cleanup(f.s.Wait)
	f.pushes = func() int {
		f.s.Wait()
		return int(pushes.Load())
	}
	return f
}

// pushService is a fake push service that answers every push with status, and a subscription to it.
func pushService(t *testing.T, status int) (*push.Sender, inbox.Subscription, *atomic.Int32) {
	t.Helper()
	pushes := new(atomic.Int32)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pushes.Add(1)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return &push.Sender{Key: key, Client: srv.Client()}, subscription(t, srv.URL+"/device"), pushes
}

func subscription(t *testing.T, endpoint string) inbox.Subscription {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	return inbox.Subscription{Endpoint: endpoint, P256dh: enc(k.PublicKey().Bytes()), Auth: enc(make([]byte, 16))}
}

// subscriptionJSON is what the page posts: PushSubscription.toJSON().
func subscriptionJSON(sub inbox.Subscription) string {
	b, _ := json.Marshal(map[string]any{
		"endpoint": sub.Endpoint, "expirationTime": nil,
		"keys": map[string]string{"p256dh": sub.P256dh, "auth": sub.Auth},
	})
	return string(b)
}

func t3Thread(id, title, status string) faketool.Rule {
	return faketool.Rule{
		Args: []string{"thread", "show", id, "--json"},
		Stdout: fmt.Sprintf(`{"thread":{"threadId":%q,"title":%q,"status":%q,"link":"https://app.t3.codes/threads/e/%s"},"messages":[{"role":"user","text":"hi"}]}`,
			id, title, status, id),
	}
}

// anyActiveSession answers for every session id, for tests that do not check the session.
var anyActiveSession = faketool.Rule{Args: []string{"thread", "show"}, Stdout: `{"thread":{"title":"t","status":"running"}}`}

type countingPusher struct{ calls atomic.Int32 }

func (p *countingPusher) Send(context.Context, inbox.Subscription, push.Alert) (bool, error) {
	p.calls.Add(1)
	return false, nil
}

func askJSON(title, asker, copyTo string) string {
	b, _ := json.Marshal(map[string]any{
		"title": title, "body": "Which **one**?", "options": []string{"SQLite", "Redis"}, "recommended": 1,
		"project": "p", "asker": asker, "copyTo": copyTo,
	})
	return string(b)
}

func agentPost(h http.Handler, target, body string) *httptest.ResponseRecorder {
	return do(h, agentRequest(target, body))
}

func (f *fixture) pagePost(target, body string) *httptest.ResponseRecorder {
	return do(f.ts, pageRequest("POST", target, strings.NewReader(body)))
}

func (f *fixture) ask(t *testing.T, title, asker, copyTo string) int {
	t.Helper()
	w := agentPost(f.h, "/api/agent/ask", askJSON(title, asker, copyTo))
	var got struct {
		ID int `json:"id"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.ID == 0 {
		t.Fatalf("ask: status %d, body %q", w.Code, w.Body.String())
	}
	return got.ID
}

func (f *fixture) question(t *testing.T, id int) inbox.Question {
	t.Helper()
	for _, q := range f.in.Snapshot().Questions {
		if q.ID == id {
			return q
		}
	}
	t.Fatalf("no question %d", id)
	return inbox.Question{}
}

func questionURL(id int, action string) string {
	return "/api/questions/" + strconv.Itoa(id) + "/" + action
}

func agentURL(id int, action string) string {
	return "/api/agent/questions/" + strconv.Itoa(id) + "/" + action
}

func wantEmpty(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != "{}" {
		t.Fatalf("status %d, body %q: want 200 and {}", w.Code, w.Body.String())
	}
}

func wantError(t *testing.T, w *httptest.ResponseRecorder, status int, text string) {
	t.Helper()
	var e map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || w.Code != status || len(e) != 1 || e["error"] != text {
		t.Fatalf("status %d, body %q: want %d and error %q", w.Code, w.Body.String(), status, text)
	}
}

func wantCalls(t *testing.T, path string, want ...[]string) {
	t.Helper()
	var got [][]string
	for _, c := range faketool.Calls(t, path) {
		got = append(got, c.Args)
	}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("calls %q, want %q", got, want)
	}
}

func TestAskStoresQuestionAndNames(t *testing.T) {
	// A session to copy to only has to exist, so an ended one is fine.
	f := newFixture(t, []faketool.Rule{t3Thread("T1", "Cache work", "running"), t3Thread("T2", "api-lead", "completed")})

	id := f.ask(t, "Which cache?", "t3:T1", "t3:T2")

	q := f.question(t, id)
	if want := (inbox.Address{Kind: "t3", ID: "T1", Name: "Cache work", Link: "t3code://threads/e/T1"}); q.Asker != want {
		t.Fatalf("asker %+v, want %+v", q.Asker, want)
	}
	if want := (inbox.Address{Kind: "t3", ID: "T2", Name: "api-lead", Link: "t3code://threads/e/T2"}); q.CopyTo == nil || *q.CopyTo != want {
		t.Fatalf("copy %+v, want %+v", q.CopyTo, want)
	}
	if q.Title != "Which cache?" || q.Body != "Which **one**?" || q.Project != "p" || q.Recommended != 1 || !slices.Equal(q.Options, []string{"SQLite", "Redis"}) {
		t.Fatalf("question %+v", q)
	}
	wantCalls(t, f.t3, []string{"thread", "show", "T1", "--json"}, []string{"thread", "show", "T2", "--json"})
}

func TestAskNamesDropControlCharacters(t *testing.T) {
	f := newFixture(t, []faketool.Rule{
		{Args: []string{"thread", "show", "T1", "--json"}, Stdout: `{"thread":{"title":"Cache\u001b[201~\nwork\u2028\u202e","status":"running"}}`},
		{Args: []string{"thread", "show", "T2", "--json"}, Stdout: `{"thread":{"title":"api\u0003-lead\r","status":"running"}}`},
	})

	id := f.ask(t, "Which cache?", "t3:T1", "t3:T2")

	q := f.question(t, id)
	if q.Asker.Name != "Cache[201~work" || q.CopyTo == nil || q.CopyTo.Name != "api-lead" {
		t.Fatalf("asker %+v, copy %+v: want the names without control characters", q.Asker, q.CopyTo)
	}
}

func notActive(id string) string {
	return "session " + id + " is not an active T3 session. Get your own id from T3's orchestrator_capabilities tool (the parentThreadId field) and ask again."
}

func TestAskNeedsActiveSession(t *testing.T) {
	cases := []struct {
		name  string
		rules []faketool.Rule
		ok    bool
	}{
		{"preparing", []faketool.Rule{t3Thread("x", "t", "preparing")}, true},
		{"starting", []faketool.Rule{t3Thread("x", "t", "starting")}, true},
		{"running", []faketool.Rule{t3Thread("x", "t", "running")}, true},
		{"waiting", []faketool.Rule{t3Thread("x", "t", "waiting")}, true},
		{"completed", []faketool.Rule{t3Thread("x", "t", "completed")}, false},
		{"unknown to T3", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, c.rules)
			w := agentPost(f.h, "/api/agent/ask", askJSON("Which cache?", "t3:x", ""))
			qs := f.in.Snapshot().Questions
			if !c.ok {
				wantError(t, w, 400, notActive("x"))
				if len(qs) != 0 {
					t.Fatalf("questions %+v, want none", qs)
				}
				return
			}
			if w.Code != 200 || len(qs) != 1 || qs[0].Asker.ID != "x" {
				t.Fatalf("status %d, body %q, questions %+v; want 200 and the question", w.Code, w.Body.String(), qs)
			}
		})
	}
}

func TestAppLink(t *testing.T) {
	for in, want := range map[string]string{
		"https://app.t3.codes/threads/env-1/mcp%3Athread-1": "t3code://threads/env-1/mcp%3Athread-1",
		"https://example.com/threads/e/x":                   "",
		"https://app.t3.codes/threads/e":                    "",
		"https://app.t3.codes/threads/e/x#y":                "",
		"":                                                  "",
	} {
		if got := appLink(in); got != want {
			t.Errorf("appLink(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAskAlertWiring(t *testing.T) {
	f := newFixture(t, []faketool.Rule{t3Thread("T1", "Cache work", "running")})

	f.ask(t, "Which cache?", "t3:T1", "")
	f.ask(t, "Which queue?", "t3:T1", "")

	if n := f.pushes(); n != 1 {
		t.Fatalf("%d alerts, want 1", n)
	}
}

func TestReplyAlertAfterOwnerAnswer(t *testing.T) {
	f := newFixture(t, []faketool.Rule{t3Thread("T1", "Cache work", "running")})
	id := f.ask(t, "Which cache?", "t3:T1", "")

	wantEmpty(t, f.pagePost(questionURL(id, "answer"), `{"option":0,"text":"Why not Redis?"}`))
	wantEmpty(t, agentPost(f.h, agentURL(id, "reply"), `{"text":"Redis needs a server."}`))
	wantEmpty(t, agentPost(f.h, agentURL(id, "reply"), `{"text":"And one more thing."}`))

	if n := f.pushes(); n != 2 {
		t.Fatalf("%d alerts, want 2", n)
	}
	if ms := f.question(t, id).Messages; len(ms) != 3 || ms[1].Text != "Redis needs a server." || ms[1].Author != "agent" {
		t.Fatalf("messages %+v", ms)
	}
}

func TestPushGoneRemovesSubscription(t *testing.T) {
	sender, sub, pushes := pushService(t, http.StatusGone)
	in := openInbox(t)
	if err := in.Subscribe(sub); err != nil {
		t.Fatal(err)
	}
	c := config()
	c.T3Path, c.Push = faketool.Write(t, "t3", []faketool.Rule{anyActiveSession}), sender
	s := New(in, c)

	if w := agentPost(s.LocalHandler(), "/api/agent/ask", askJSON("Which cache?", "t3:T1", "")); w.Code != 200 {
		t.Fatalf("ask: status %d, body %q", w.Code, w.Body.String())
	}
	s.Wait()

	if n, subs := pushes.Load(), in.Snapshot().Subscriptions; n != 1 || len(subs) != 0 {
		t.Fatalf("%d pushes, subscriptions %+v; want 1 and none", n, subs)
	}
}

func TestSubscribeRoute(t *testing.T) {
	sender, sub, _ := pushService(t, http.StatusCreated)
	in := openInbox(t)
	c := config()
	c.Push, c.PushKey = sender, push.PublicKey(sender.Key)
	h := New(in, c).TailscaleHandler()
	view := func() inbox.View {
		t.Helper()
		var v inbox.View
		w := do(h, pageRequest("GET", "/api/state", nil))
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != 200 {
			t.Fatalf("state: status %d, body %q", w.Code, w.Body.String())
		}
		return v
	}
	noDevice := "No device gets alerts yet. On the iPhone, open the page from its Home Screen icon and tap Turn on alerts."
	if v := view(); v.AlertsOff != noDevice || v.PushKey != push.PublicKey(sender.Key) {
		t.Fatalf("before: alertsOff %q, pushKey %q", v.AlertsOff, v.PushKey)
	}

	bad := sub
	bad.Endpoint = "http://push.example/device"
	if w := do(h, pageRequest("POST", "/api/push/subscribe", strings.NewReader(subscriptionJSON(bad)))); w.Code != 400 {
		t.Fatalf("an http endpoint: status %d, want 400", w.Code)
	}
	if subs := in.Snapshot().Subscriptions; len(subs) != 0 {
		t.Fatalf("subscriptions %+v after a bad body, want none", subs)
	}

	wantEmpty(t, do(h, pageRequest("POST", "/api/push/subscribe", strings.NewReader(subscriptionJSON(sub)))))
	if subs := in.Snapshot().Subscriptions; len(subs) != 1 || subs[0] != sub {
		t.Fatalf("subscriptions %+v, want %+v", subs, sub)
	}
	if v := view(); v.AlertsOff != "" {
		t.Fatalf("after: alertsOff %q, want none", v.AlertsOff)
	}
}

func TestAnswerOnClosedIs409(t *testing.T) {
	f := newFixture(t, []faketool.Rule{t3Thread("T1", "Cache work", "running")})
	id := f.ask(t, "Which cache?", "t3:T1", "")

	wantEmpty(t, agentPost(f.h, agentURL(id, "close"), `{"note":"Found it myself."}`))
	w := f.pagePost(questionURL(id, "answer"), `{"option":1,"text":""}`)

	wantError(t, w, 409, "the question is closed")
	q := f.question(t, id)
	if len(q.Messages) != 1 || q.Messages[0].Kind != "close" || q.Messages[0].Text != "Found it myself." || q.State != "closed" {
		t.Fatalf("question %+v", q)
	}
}

func TestListShowsAskerAndCopy(t *testing.T) {
	f := newFixture(t, []faketool.Rule{anyActiveSession})
	own := f.ask(t, "Which cache?", "t3:T1", "")
	copied := f.ask(t, "Which queue?", "t3:T2", "t3:T1")
	f.ask(t, "Not ours", "t3:T3", "")
	closed := f.ask(t, "Closed one", "t3:T1", "")
	wantEmpty(t, f.pagePost(questionURL(own, "answer"), `{"option":2,"text":"Keep it small."}`))
	wantEmpty(t, agentPost(f.h, agentURL(closed, "close"), `{"note":""}`))

	w := do(f.h, localRequest("GET", "/api/agent/list?address="+url.QueryEscape("t3:T1"), nil))

	type latest struct{ Author, Kind, Text string }
	type item struct {
		ID      int
		Title   string
		State   string
		Waiting bool
		Role    string
		Latest  *latest
	}
	var got []item
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 {
		t.Fatalf("status %d, body %q", w.Code, w.Body.String())
	}
	want := []item{
		{ID: own, Title: "Which cache?", State: "open", Waiting: false, Role: "asker", Latest: &latest{"owner", "text", "Option 2: Redis\nKeep it small."}},
		{ID: copied, Title: "Which queue?", State: "open", Waiting: true, Role: "copy"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		g, wn := got[i], want[i]
		if g.ID != wn.ID || g.Title != wn.Title || g.State != wn.State || g.Waiting != wn.Waiting || g.Role != wn.Role ||
			(g.Latest == nil) != (wn.Latest == nil) || g.Latest != nil && *g.Latest != *wn.Latest {
			t.Fatalf("item %d: got %+v (latest %+v), want %+v (latest %+v)", i, g, g.Latest, wn, wn.Latest)
		}
	}

	w = do(f.h, localRequest("GET", "/api/agent/list?address="+url.QueryEscape("t3:T8"), nil))
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("no questions: status %d, body %q, want []", w.Code, w.Body.String())
	}
}

func TestResendAndDismiss(t *testing.T) {
	f := newFixture(t, []faketool.Rule{anyActiveSession})
	id := f.ask(t, "Which cache?", "t3:T1", "")
	wantEmpty(t, f.pagePost(questionURL(id, "answer"), `{"option":1,"text":""}`))
	status := func() string { return f.question(t, id).Messages[0].Deliveries[0].Status }
	fail := func() {
		if err := f.in.MarkDelivery(id, 0, 0, "failed", "Thread T1 was not found.", t0); err != nil {
			t.Fatal(err)
		}
	}

	fail()
	wantEmpty(t, f.pagePost(questionURL(id, "resend"), `{"message":0}`))
	if s := status(); s != "pending" {
		t.Fatalf("after resend: %q, want pending", s)
	}

	fail()
	wantEmpty(t, f.pagePost(questionURL(id, "dismiss"), `{"message":0}`))
	if s := status(); s != "dismissed" {
		t.Fatalf("after dismiss: %q, want dismissed", s)
	}
}

func TestPageLaterAndClose(t *testing.T) {
	f := newFixture(t, []faketool.Rule{anyActiveSession})
	later := f.ask(t, "Which cache?", "t3:T1", "")
	closed := f.ask(t, "Which queue?", "t3:T1", "")

	wantEmpty(t, f.pagePost(questionURL(later, "later"), `{}`))
	wantEmpty(t, f.pagePost(questionURL(closed, "close"), `{"note":"Not needed."}`))

	if q := f.question(t, later); q.State != "later" || q.Messages[0].Author != "owner" || q.Messages[0].Kind != "later" {
		t.Fatalf("later: %+v", q)
	}
	if q := f.question(t, closed); q.State != "closed" || q.Messages[0].Author != "owner" || q.Messages[0].Text != "Not needed." {
		t.Fatalf("close: %+v", q)
	}
}

func TestErrorStatuses(t *testing.T) {
	f := newFixture(t, []faketool.Rule{t3Thread("T1", "Cache work", "running")})
	id := f.ask(t, "Which cache?", "t3:T1", "")

	cases := []struct {
		name   string
		w      *httptest.ResponseRecorder
		status int
		text   string
	}{
		{"ask with bad JSON", agentPost(f.h, "/api/agent/ask", `{"title":`), 400, "the request body is not valid JSON"},
		{"ask with a bad asker", agentPost(f.h, "/api/agent/ask", askJSON("T", "slack:x", "")), 400, "address must look like t3:<id>"},
		{"ask with a bad copy address", agentPost(f.h, "/api/agent/ask", askJSON("T", "t3:T1", "t3:")), 400, "address has an empty or invalid id"},
		{"ask without a title", agentPost(f.h, "/api/agent/ask", askJSON("", "t3:T1", "")), 400, "title must be 1 to 200 characters"},
		{"ask with a copy session unknown to T3", agentPost(f.h, "/api/agent/ask", askJSON("T", "t3:T1", "t3:T8")), 400, "session T8 to copy to was not found in T3"},
		{"reply on an unknown question", agentPost(f.h, agentURL(99, "reply"), `{"text":"x"}`), 404, "no such question"},
		{"reply on a non-numeric id", agentPost(f.h, "/api/agent/questions/x/reply", `{"text":"x"}`), 404, "no such question"},
		{"list with a bad address", do(f.h, localRequest("GET", "/api/agent/list?address=nope", nil)), 400, "address must look like t3:<id>"},
		{"answer with bad JSON", f.pagePost(questionURL(id, "answer"), `[]`), 400, "the request body is not valid JSON"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wantError(t, c.w, c.status, c.text)
		})
	}
	if n := len(f.in.Snapshot().Questions); n != 1 {
		t.Fatalf("%d questions, want 1", n)
	}
}

func TestAskRefusedWhenT3Hangs(t *testing.T) {
	in := openInbox(t)
	c := config()
	c.T3Path = filepath.Join(t.TempDir(), "t3")
	if err := os.WriteFile(c.T3Path, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	h := New(in, c).LocalHandler()

	start := time.Now()
	w := agentPost(h, "/api/agent/ask", askJSON("Which cache?", "t3:T1", ""))

	if elapsed := time.Since(start); elapsed >= 12*time.Second {
		t.Fatalf("answered after %v, want well before the tool's client gives up at 15 seconds", elapsed)
	}
	wantError(t, w, 504, "T3 did not answer in time, so the question was not asked. Ask it again.")
	if qs := in.Snapshot().Questions; len(qs) != 0 {
		t.Fatalf("questions %+v, want none", qs)
	}
}

func TestMacAlertSlowListener(t *testing.T) {
	f := newFixture(t, []faketool.Rule{t3Thread("T1", "Cache work", "running")})
	// Never read and never removed: a blocked send would also block the removal.
	alerts, _ := f.s.macs.subscribe(macBuffer)

	id := f.ask(t, "Which cache?", "t3:T1", "")
	replyAlert := func() *httptest.ResponseRecorder {
		wantEmpty(t, f.pagePost(questionURL(id, "answer"), `{"option":0,"text":"Why?"}`))
		return agentPost(f.h, agentURL(id, "reply"), `{"text":"Because."}`)
	}
	for range macBuffer - 1 {
		wantEmpty(t, replyAlert())
	}
	if n := len(alerts); n != macBuffer {
		t.Fatalf("%d alerts wait, want a full buffer of %d", n, macBuffer)
	}

	done := make(chan *httptest.ResponseRecorder)
	go func() { done <- replyAlert() }()
	select {
	case w := <-done:
		wantEmpty(t, w)
	case <-time.After(time.Second):
		t.Fatal("a reply did not finish within 1 second while a Mac alert listener's buffer was full")
	}
}

func TestPhoneOnlyWhenIdle(t *testing.T) {
	cases := []struct {
		name   string
		app    bool
		idle   time.Duration
		err    error
		pushes int32
	}{
		{"Mac in use", true, 10 * time.Second, nil, 0},
		{"Mac in use, but its alert app is not connected", false, 10 * time.Second, nil, 1},
		{"Mac idle", true, 4 * time.Minute, nil, 1},
		{"idle time unknown", true, 0, errors.New("ioreg output has no HIDIdleTime"), 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := new(countingPusher)
			f := newFixture(t, []faketool.Rule{t3Thread("T1", "Cache work", "running")}, func(cfg *Config) {
				cfg.Push = p
				cfg.Idle = func() (time.Duration, error) { return c.idle, c.err }
			})
			if c.app {
				f.s.macs.subscribe(macBuffer)
			}

			f.ask(t, "Which cache?", "t3:T1", "")
			f.s.Wait()

			if n := p.calls.Load(); n != c.pushes {
				t.Fatalf("%d phone alerts, want %d", n, c.pushes)
			}
		})
	}
}

func TestDraftFiles(t *testing.T) {
	f := newFixture(t, []faketool.Rule{anyActiveSession})
	files := []struct{ name, data, contentType, policy, disposition string }{
		{"הוראות (1).pdf", "%PDF-1.7", "application/pdf", wantPDFPolicy, "inline; filename*=UTF-8''%D7%94%D7%95%D7%A8%D7%90%D7%95%D7%AA%20%281%29.pdf"},
		{"a.png", "\x89PNG\r\n\x1a\n", "image/png", wantFilePolicy, "inline; filename*=UTF-8''a.png"},
		{"a.csv", "שם,מחיר", "text/plain; charset=utf-8", wantFilePolicy, "inline; filename*=UTF-8''a.csv"},
		{"page.pdf", "<!DOCTYPE html><script>alert(1)</script>", "application/octet-stream", wantFilePolicy, "attachment; filename*=UTF-8''page.pdf"},
		{"a.svg", `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"/>`, "application/octet-stream", wantFilePolicy, "attachment; filename*=UTF-8''a.svg"},
		{"a.docx", "PK\x03\x04", "application/octet-stream", wantFilePolicy, "attachment; filename*=UTF-8''a.docx"},
	}
	uploads := []map[string]any{}
	for _, file := range files {
		uploads = append(uploads, map[string]any{"name": file.name, "data": []byte(file.data)})
	}
	body, _ := json.Marshal(map[string]any{"title": "Send it?", "asker": "t3:T1", "draft": map[string]any{"text": "שלום", "files": uploads}})
	if w := agentPost(f.h, "/api/agent/ask", string(body)); w.Code != 200 {
		t.Fatalf("ask: status %d, body %q", w.Code, w.Body.String())
	}
	other := f.ask(t, "Which cache?", "t3:T1", "")

	draft := f.question(t, 1).Draft
	for i, file := range files {
		w := do(f.ts, pageRequest("GET", questionURL(1, "files/"+draft.Files[i].ID), nil))
		h := w.Header()
		if w.Code != 200 || w.Body.String() != file.data {
			t.Errorf("%s: status %d, body %q", file.name, w.Code, w.Body.String())
		}
		if h.Get("Content-Type") != file.contentType || h.Get("Content-Security-Policy") != file.policy ||
			h.Get("Content-Disposition") != file.disposition || h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: headers %v", file.name, h)
		}
	}
	for _, target := range []string{questionURL(other, "files/"+draft.Files[0].ID), questionURL(1, "files/state.json"), questionURL(1, "files/..%2Fstate.json")} {
		wantError(t, do(f.ts, pageRequest("GET", target, nil)), 404, "no such file on this question")
	}

	if w := agentPost(f.h, agentURL(1, "reply"), `{"text":"shorter","draft":{"text":"v2"}}`); w.Code != 200 {
		t.Fatalf("reply: status %d, body %q", w.Code, w.Body.String())
	}
	if d := f.question(t, 1).Draft; d.Text != "v2" || d.Version != 2 {
		t.Fatalf("draft after the reply %+v", d)
	}
	wantError(t, f.pagePost(questionURL(1, "answer"), `{"text":"ok","draftVersion":1}`), 400, "The draft changed meanwhile. Read the new version, then answer.")
	wantEmpty(t, f.pagePost(questionURL(1, "answer"), `{"text":"ok","draftVersion":2}`))
}
