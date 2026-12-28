package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"ask-board/internal/inbox"
	"ask-board/internal/push"
	"ask-board/internal/socket"
	"ask-board/web"
)

type Pusher interface {
	Send(ctx context.Context, sub inbox.Subscription, a push.Alert) (gone bool, err error)
}

type Config struct {
	Key           string
	AlertKey      string
	OtherMac      *OtherMac
	TailscaleHost string
	AllowedLogin  string
	T3Path        string
	Push          Pusher
	PushKey       string
	AlertsOff     string
	Idle          func() (time.Duration, error)
	IdleAfter     time.Duration
}

const (
	maxBody      = 512 << 10
	maxAgentBody = 28 << 20 // a draft's files arrive as base64, a third larger than inbox.MaxDraftFiles
	pingInterval = 25 * time.Second
	macBuffer    = 16
	cookieName   = "ask_board"
	pagePolicy   = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; manifest-src 'self'; worker-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
	imagePolicy  = "default-src 'none'; style-src 'unsafe-inline'; sandbox"
	filePolicy   = "default-src 'none'; style-src 'unsafe-inline'; img-src 'self'; frame-ancestors 'none'; sandbox"
	pdfPolicy    = "default-src 'none'; style-src 'unsafe-inline'; object-src 'self'; frame-ancestors 'none'"
	noFile       = "no such file on this question"
	noDevice     = "No device gets alerts yet. On the iPhone, open the page from its Home Screen icon and tap Turn on alerts."
)

var shownImages = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

type Server struct {
	in      *inbox.Inbox
	cfg     Config
	changes hub[struct{}]
	macs    hub[macAlert]
	alerts  sync.WaitGroup
}

type macAlert struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Link  string `json:"link"`
}

func New(in *inbox.Inbox, c Config) *Server {
	s := &Server{in: in, cfg: c}
	in.OnChange(func() { s.changes.send(struct{}{}) })
	return s
}

// Wait waits for alert sends. Call it only when no handler can run, after every Shutdown returned nil.
func (s *Server) Wait() { s.alerts.Wait() }

func (s *Server) LocalHandler() http.Handler {
	mux := http.NewServeMux()
	s.agentRoutes(mux)
	return guard(mux, maxAgentBody, func(w http.ResponseWriter, r *http.Request) bool {
		bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		switch {
		case !hostOK(r, socket.Host):
			writeError(w, http.StatusForbidden, "this host name is not allowed")
		case r.Header["Origin"] != nil:
			writeError(w, http.StatusForbidden, "agent routes refuse requests from a browser")
		case !ok || !s.keyOK(bearer):
			writeError(w, http.StatusUnauthorized, "the key is missing or wrong")
		default:
			return true
		}
		return false
	})
}

func (s *Server) TailscaleHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.index)
	mux.HandleFunc("GET /sw.js", s.serviceWorker)
	mux.Handle("GET /static/", http.FileServerFS(web.Static))
	mux.HandleFunc("GET /api/state", s.state)
	mux.HandleFunc("GET /api/events", s.events)
	mux.HandleFunc("GET /api/questions/{id}/image.svg", s.image)
	mux.HandleFunc("GET /api/questions/{id}/files/{file}", s.draftFile)
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/alert", s.alert)
	s.pageRoutes(mux)
	origin := "https://" + s.cfg.TailscaleHost
	return guard(mux, maxBody, func(w http.ResponseWriter, r *http.Request) bool {
		login := r.Method == http.MethodPost && r.URL.Path == "/api/login"
		switch {
		case !hostOK(r, s.cfg.TailscaleHost):
			writeError(w, http.StatusForbidden, "this host name is not allowed")
		case !s.loginOK(r):
			writeError(w, http.StatusForbidden, "this Tailscale login is not allowed")
		case r.Method == http.MethodPost && r.URL.Path == "/api/alert":
			return s.alertAllowed(w, r)
		case r.Method != http.MethodGet && r.Header.Get("Origin") != origin:
			writeError(w, http.StatusForbidden, "this origin is not allowed")
		case strings.HasPrefix(r.URL.Path, "/api/") && !login && !s.cookieOK(r):
			writeError(w, http.StatusUnauthorized, "this browser has no key")
		default:
			return true
		}
		return false
	})
}

func guard(next http.Handler, limit int64, checks func(http.ResponseWriter, *http.Request) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", pagePolicy)
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cache-Control", "no-cache")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		if !checks(w, r) {
			return
		}
		if r.ContentLength > limit {
			writeError(w, http.StatusRequestEntityTooLarge, errTooBig.Error())
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next.ServeHTTP(w, r)
	})
}

func hostOK(r *http.Request, host string) bool {
	return r.Host != "" && r.Host == host
}

func (s *Server) loginOK(r *http.Request) bool {
	return s.cfg.AllowedLogin != "" && r.Header.Get("Tailscale-User-Login") == s.cfg.AllowedLogin
}

func (s *Server) keyOK(presented string) bool {
	return s.cfg.Key != "" && subtle.ConstantTimeCompare([]byte(presented), []byte(s.cfg.Key)) == 1
}

func (s *Server) cookieOK(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	return err == nil && s.keyOK(c.Value)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Key string `json:"key"`
	}
	if err := decode(r, &b); err != nil {
		writeFailure(w, err)
		return
	}
	if !s.keyOK(strings.TrimSpace(b.Key)) {
		writeError(w, http.StatusUnauthorized, "that key is wrong")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: s.cfg.Key, Path: "/", MaxAge: 400 * 24 * 3600,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, http.StatusOK, struct{}{})
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	page, err := web.Static.ReadFile("static/index.html")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the page is missing")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(page)
}

// sw.js is served at the root, so its scope is the whole page.
func (s *Server) serviceWorker(w http.ResponseWriter, r *http.Request) {
	script, err := web.Static.ReadFile("static/sw.js")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "the service worker is missing")
		return
	}
	w.Header().Set("Content-Type", "text/javascript")
	w.Write(script)
}

func (s *Server) view() inbox.View {
	st := s.in.Snapshot()
	alertsOff := ""
	switch {
	case s.cfg.Push == nil:
		alertsOff = s.cfg.AlertsOff
	case len(st.Subscriptions) == 0:
		alertsOff = noDevice
	}
	v := inbox.BuildView(st, alertsOff, time.Now())
	v.PushKey, v.Version = s.cfg.PushKey, web.Version
	return v
}

func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.view())
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	wake, unsubscribe := s.changes.subscribe(1)
	defer unsubscribe()
	state := func(struct{}) string {
		data, _ := json.Marshal(s.view())
		return "event: state\ndata: " + string(data) + "\n\n"
	}
	stream(w, r, state(struct{}{}), wake, state)
}

// The ok comment goes out first, so the helper app sees the response before any alert exists.
func (s *Server) macAlerts(w http.ResponseWriter, r *http.Request) {
	alerts, unsubscribe := s.macs.subscribe(macBuffer)
	defer unsubscribe()
	stream(w, r, ": ok\n\n", alerts, func(a macAlert) string {
		data, _ := json.Marshal(a)
		return "data: " + string(data) + "\n\n"
	})
}

func stream[T any](w http.ResponseWriter, r *http.Request, first string, in <-chan T, event func(T) string) {
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	write := func(text string) error {
		if _, err := io.WriteString(w, text); err != nil {
			return err
		}
		return rc.Flush()
	}
	err := write(first)
	for err == nil {
		select {
		case <-r.Context().Done():
			return
		case v := <-in:
			err = write(event(v))
		case <-ping.C:
			err = write(": ping\n\n")
		}
	}
}

func (s *Server) image(w http.ResponseWriter, r *http.Request) {
	if id, err := strconv.Atoi(r.PathValue("id")); err == nil {
		for _, q := range s.in.Snapshot().Questions {
			if q.ID == id && q.SVG != "" {
				w.Header().Set("Content-Type", "image/svg+xml")
				w.Header().Set("Content-Security-Policy", imagePolicy)
				w.Write([]byte(q.SVG))
				return
			}
		}
	}
	writeError(w, http.StatusNotFound, "no image for this question")
}

// The type comes from the file's content and a fixed list, so a file such as HTML or SVG never runs on this origin.
func (s *Server) draftFile(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, noFile)
		return
	}
	name, f, err := s.in.OpenDraftFile(id, r.PathValue("file"))
	if err != nil {
		writeError(w, http.StatusNotFound, noFile)
		return
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	contentType, show := http.DetectContentType(head[:n]), "inline"
	policy := filePolicy
	switch {
	case contentType == "application/pdf":
		// A sandbox stops the browser's own PDF viewer.
		policy = pdfPolicy
	case strings.HasPrefix(contentType, "text/plain"), slices.Contains(shownImages, contentType):
	default:
		contentType, show = "application/octet-stream", "attachment"
	}
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Content-Security-Policy", policy)
	h.Set("Content-Disposition", show+"; filename*=UTF-8''"+strings.ReplaceAll(url.QueryEscape(name), "+", "%20"))
	http.ServeContent(w, r, "", time.Time{}, f)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, text string) {
	writeJSON(w, status, map[string]string{"error": text})
}

type hub[T any] struct {
	mu   sync.Mutex
	subs map[chan T]struct{}
}

func (h *hub[T]) subscribe(buffer int) (<-chan T, func()) {
	c := make(chan T, buffer)
	h.mu.Lock()
	if h.subs == nil {
		h.subs = map[chan T]struct{}{}
	}
	h.subs[c] = struct{}{}
	h.mu.Unlock()
	return c, func() {
		h.mu.Lock()
		delete(h.subs, c)
		h.mu.Unlock()
	}
}

// send must not block: it runs in the goroutine that made the change or asked the question.
// A listener whose buffer is full misses v.
func (h *hub[T]) send(v T) (taken bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.subs {
		select {
		case c <- v:
			taken = true
		default:
		}
	}
	return taken
}
