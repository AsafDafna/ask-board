package server

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ask-board/internal/faketool"
	"ask-board/internal/settings"
)

const testAlertKey = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"

var cacheAlert = macAlert{Title: "New question · p", Body: "Which cache?", Link: "t3code://threads/e/T1"}

func inUse() (time.Duration, error) { return 10 * time.Second, nil }

func ownersMac() Config {
	c := config()
	c.AlertKey, c.Idle = testAlertKey, inUse
	return c
}

func alertRequest(a macAlert) *http.Request {
	body, _ := json.Marshal(a)
	r := tsRequest("POST", "/api/alert", bytes.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+testAlertKey)
	return r
}

func waiting(alerts <-chan macAlert) []macAlert {
	var got []macAlert
	for len(alerts) > 0 {
		got = append(got, <-alerts)
	}
	return got
}

func TestAlertFromOtherMac(t *testing.T) {
	const (
		thread  = "t3code://threads/e/T1"
		here    = `{"here":true}`
		away    = `{"here":false}`
		badLink = `{"error":"the link is not a T3 thread"}`
	)
	cases := []struct {
		name   string
		link   string
		idle   time.Duration
		err    error
		app    int // the alert app's buffer; -1 is no app, and at 0 it takes nothing
		status int
		answer string
		shown  int
	}{
		{"owner at the Mac", thread, 10 * time.Second, nil, 1, 200, here, 1},
		{"no link", "", 10 * time.Second, nil, 1, 200, here, 1},
		{"no recent input", thread, 4 * time.Minute, nil, 1, 200, away, 1},
		{"idle time unknown", thread, 0, errors.New("ioreg output has no HIDIdleTime"), 1, 200, away, 1},
		{"no alert app", thread, 10 * time.Second, nil, -1, 200, away, 0},
		{"a full buffer", thread, 10 * time.Second, nil, 0, 200, away, 0},
		{"a web link", "https://app.t3.codes/threads/e/T1", 10 * time.Second, nil, 1, 400, badLink, 0},
		{"another T3 link", "t3code://threads/e", 10 * time.Second, nil, 1, 400, badLink, 0},
		{"a link that fills T3's message box", thread + "?prompt=run%20this", 10 * time.Second, nil, 1, 400, badLink, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := ownersMac()
			cfg.Idle = func() (time.Duration, error) { return c.idle, c.err }
			s := New(openInbox(t), cfg)
			var app <-chan macAlert
			if c.app >= 0 {
				app, _ = s.macs.subscribe(c.app)
			}
			want := macAlert{Title: cacheAlert.Title, Body: cacheAlert.Body, Link: c.link}

			w := do(s.TailscaleHandler(), alertRequest(want))

			if got := strings.TrimSpace(w.Body.String()); w.Code != c.status || got != c.answer {
				t.Errorf("status %d, body %s; want %d and %s", w.Code, got, c.status, c.answer)
			}
			if shown := waiting(app); len(shown) != c.shown || c.shown == 1 && shown[0] != want {
				t.Errorf("the alert app got %+v, want %d of %+v", shown, c.shown, want)
			}
		})
	}
}

func TestAlertRouteRefuses(t *testing.T) {
	const (
		browser = "the alert route refuses requests from a browser"
		noKey   = "the alert key is missing or wrong"
	)
	set := func(name, value string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(name, value) }
	}
	cases := []struct {
		name   string
		key    string
		change func(*http.Request)
		status int
		text   string
	}{
		{"another host", testAlertKey, func(r *http.Request) { r.Host = "127.0.0.1:8721" }, 403, "this host name is not allowed"},
		{"another login", testAlertKey, set("Tailscale-User-Login", "someone@github"), 403, "this Tailscale login is not allowed"},
		{"the page's own Origin", testAlertKey, set("Origin", "https://"+tsHost), 403, browser},
		{"an empty Origin", testAlertKey, set("Origin", ""), 403, browser},
		{"no key", testAlertKey, func(r *http.Request) { r.Header.Del("Authorization") }, 401, noKey},
		{"the page's key", testAlertKey, set("Authorization", "Bearer "+testKey), 401, noKey},
		{"the page's cookie", testAlertKey, func(r *http.Request) {
			r.Header.Del("Authorization")
			r.Header.Set("Cookie", "ask_board="+testKey)
		}, 401, noKey},
		{"a server without an alert key, given an empty key", "", set("Authorization", "Bearer "), 401, noKey},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := ownersMac()
			cfg.AlertKey = c.key
			s := New(openInbox(t), cfg)
			app, _ := s.macs.subscribe(1)
			r := alertRequest(cacheAlert)
			c.change(r)

			wantError(t, do(s.TailscaleHandler(), r), c.status, c.text)

			if shown := waiting(app); len(shown) != 0 {
				t.Fatalf("the alert app got %+v, want nothing", shown)
			}
		})
	}
}

func TestAlertKeyOpensNothingElse(t *testing.T) {
	in := openInbox(t)
	id := ask(t, in, "")
	s := New(in, ownersMac())
	page := func(method, target, body string) *http.Request {
		r := pageRequest(method, target, strings.NewReader(body))
		r.Header.Set("Cookie", "ask_board="+testAlertKey)
		r.Header.Set("Authorization", "Bearer "+testAlertKey)
		return r
	}
	agent := agentRequest("/api/agent/ask", askJSON("Which queue?", "t3:T1", ""))
	agent.Header.Set("Authorization", "Bearer "+testAlertKey)
	cases := []struct {
		name string
		h    http.Handler
		r    *http.Request
		text string
	}{
		{"the page's data", s.TailscaleHandler(), page("GET", "/api/state", ""), "this browser has no key"},
		{"an answer", s.TailscaleHandler(), page("POST", questionURL(id, "answer"), `{"option":0,"text":"x"}`), "this browser has no key"},
		{"the page's login", s.TailscaleHandler(), page("POST", "/api/login", `{"key":"`+testAlertKey+`"}`), "that key is wrong"},
		{"an agent route", s.LocalHandler(), agent, "the key is missing or wrong"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { wantError(t, do(c.h, c.r), 401, c.text) })
	}
	if qs := in.Snapshot().Questions; len(qs) != 1 || len(qs[0].Messages) != 0 {
		t.Fatalf("questions %+v, want the first one without an answer", qs)
	}
}

func trusting(ts *httptest.Server) *OtherMac {
	o := NewOtherMac(settings.Mac{Address: ts.URL, Key: testAlertKey})
	o.client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: ts.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs}
	return o
}

func TestAlertGoesToOtherMac(t *testing.T) {
	answer := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			io.WriteString(w, body)
		}
	}
	phoneOff := func(c *Config) { c.Push = nil }
	ownMacInUse := func(c *Config) { c.Idle = inUse }
	distrust := func(c *Config) { c.OtherMac = NewOtherMac(c.OtherMac.mac) }
	cases := []struct {
		name   string
		other  http.HandlerFunc
		change func(*Config)
		got    int
		pushes int32
	}{
		{"owner away from both", answer(200, `{"here":false}`), nil, 1, 1},
		{"owner at this Mac", answer(200, `{"here":false}`), ownMacInUse, 1, 0},
		{"phone alerts off", answer(200, `{"here":false}`), phoneOff, 1, 0},
		{"an error", answer(500, `{"here":true}`), nil, 1, 1},
		{"an answer cut short", answer(200, `{"here":true`), nil, 1, 1},
		{"a redirect", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/api/alert", http.StatusTemporaryRedirect)
		}, nil, 1, 1},
		{"no answer", func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, nil, 1, 1},
		{"a certificate that this Mac does not trust", answer(200, `{"here":true}`), distrust, 0, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := make(chan macAlert, macBuffer)
			ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var a macAlert
				if err := json.NewDecoder(r.Body).Decode(&a); err != nil || r.Method != "POST" || r.URL.Path != "/api/alert" || r.Header.Get("Authorization") != "Bearer "+testAlertKey {
					t.Errorf("%s %s, headers %v, %v; want the alert with the alert key", r.Method, r.URL, r.Header, err)
				}
				got <- a
				c.other(w, r)
			}))
			t.Cleanup(ts.Close)
			p := new(countingPusher)
			f := newFixture(t, []faketool.Rule{t3Thread("T1", "Cache work", "running")}, func(cfg *Config) {
				cfg.Push, cfg.OtherMac = p, trusting(ts)
				if c.change != nil {
					c.change(cfg)
				}
			})
			f.s.macs.subscribe(macBuffer)

			f.ask(t, "Which cache?", "t3:T1", "")
			start := time.Now()
			f.s.Wait()

			if took := time.Since(start); took > 3*time.Second {
				t.Errorf("the phone's turn came after %v, want about 2 seconds at most", took)
			}
			if n := p.calls.Load(); n != c.pushes {
				t.Errorf("%d phone alerts, want %d", n, c.pushes)
			}
			alerts := waiting(got)
			if len(alerts) != c.got || c.got == 1 && alerts[0] != cacheAlert {
				t.Errorf("the other Mac got %+v, want %d of %+v", alerts, c.got, cacheAlert)
			}
		})
	}
}

func TestAlertBetweenTwoBoards(t *testing.T) {
	ts := httptest.NewUnstartedServer(nil)
	cfg := ownersMac()
	cfg.TailscaleHost = ts.Listener.Addr().String()
	other := New(openInbox(t), cfg)
	app, _ := other.macs.subscribe(macBuffer)
	// Tailscale itself adds this header.
	ts.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Tailscale-User-Login", login)
		other.TailscaleHandler().ServeHTTP(w, r)
	})
	ts.StartTLS()
	t.Cleanup(ts.Close)
	p := new(countingPusher)
	f := newFixture(t, []faketool.Rule{t3Thread("T1", "Cache work", "running")}, func(c *Config) {
		c.Push, c.OtherMac = p, trusting(ts)
	})

	f.ask(t, "Which cache?", "t3:T1", "")
	f.s.Wait()

	if shown := waiting(app); len(shown) != 1 || shown[0] != cacheAlert || p.calls.Load() != 0 {
		t.Fatalf("the other Mac's app got %+v and the phone %d alerts; want %+v and none", shown, p.calls.Load(), cacheAlert)
	}
}
