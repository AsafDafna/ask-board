package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"ask-board/internal/inbox"
	"ask-board/internal/push"
)

type askBody struct {
	Title       string              `json:"title"`
	Body        string              `json:"body"`
	Draft       *inbox.DraftRequest `json:"draft"`
	Options     []string            `json:"options"`
	Recommended int                 `json:"recommended"`
	SVG         string              `json:"svg"`
	Project     string              `json:"project"`
	Asker       string              `json:"asker"`
	CopyTo      string              `json:"copyTo"`
}

type listItem struct {
	ID      int     `json:"id"`
	Title   string  `json:"title"`
	State   string  `json:"state"`
	Waiting bool    `json:"waiting"`
	Role    string  `json:"role"`
	Latest  *latest `json:"latest"`
}

type latest struct {
	Author string `json:"author"`
	Kind   string `json:"kind"`
	Text   string `json:"text"`
}

type (
	answerBody struct {
		Option       int
		Text         string
		DraftVersion int
	}
	replyBody struct {
		Text  string
		Draft *inbox.DraftRequest
	}
	noteBody    struct{ Note string }
	messageBody struct{ Message int }
)

func (s *Server) agentRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/agent/ask", s.ask)
	mux.HandleFunc("POST /api/agent/questions/{id}/reply", questionRoute(func(id int, b replyBody) error {
		alerted, err := s.in.Reply(id, b.Text, b.Draft, time.Now())
		if err == nil && alerted {
			for _, q := range s.in.Snapshot().Questions {
				if q.ID == id {
					s.sendAlert(push.Reply, q)
				}
			}
		}
		return err
	}))
	mux.HandleFunc("POST /api/agent/questions/{id}/close", questionRoute(func(id int, b noteBody) error {
		return s.in.CloseByAgent(id, b.Note, time.Now())
	}))
	mux.HandleFunc("GET /api/agent/list", s.list)
	mux.HandleFunc("GET /api/agent/mac-alerts", s.macAlerts)
}

func (s *Server) pageRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/questions/{id}/answer", questionRoute(func(id int, b answerBody) error {
		return s.in.Answer(id, b.Option, b.Text, b.DraftVersion, time.Now())
	}))
	mux.HandleFunc("POST /api/questions/{id}/later", questionRoute(func(id int, _ struct{}) error {
		return s.in.Later(id, time.Now())
	}))
	mux.HandleFunc("POST /api/questions/{id}/close", questionRoute(func(id int, b noteBody) error {
		return s.in.CloseByOwner(id, b.Note, time.Now())
	}))
	mux.HandleFunc("POST /api/questions/{id}/resend", questionRoute(func(id int, b messageBody) error {
		return s.in.Resend(id, b.Message, time.Now())
	}))
	mux.HandleFunc("POST /api/questions/{id}/dismiss", questionRoute(func(id int, b messageBody) error {
		return s.in.Dismiss(id, b.Message, time.Now())
	}))
	mux.HandleFunc("POST /api/push/subscribe", s.subscribe)
}

func (s *Server) subscribe(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	err := decode(r, &b)
	if err == nil {
		err = s.in.Subscribe(inbox.Subscription{Endpoint: b.Endpoint, P256dh: b.Keys.P256dh, Auth: b.Keys.Auth})
	}
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

func questionRoute[T any](change func(id int, body T) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body T
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			err = inbox.ErrNotFound
		} else if err = decode(r, &body); err == nil {
			err = change(id, body)
		}
		if err != nil {
			writeFailure(w, err)
			return
		}
		writeJSON(w, http.StatusOK, struct{}{})
	}
}

func (s *Server) ask(w http.ResponseWriter, r *http.Request) {
	var b askBody
	if err := decode(r, &b); err != nil {
		writeFailure(w, err)
		return
	}
	req := inbox.AskRequest{
		Title: b.Title, Body: b.Body, Draft: b.Draft, Options: b.Options, Recommended: b.Recommended,
		SVG: b.SVG, Project: b.Project,
	}
	var err error
	if req.Asker, err = inbox.ParseAddress(b.Asker); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if b.CopyTo != "" {
		c, err := inbox.ParseAddress(b.CopyTo)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		req.CopyTo = &c
	}

	ctx, cancel := context.WithTimeout(r.Context(), lookupTimeout)
	defer cancel()
	if status, err := s.resolve(ctx, &req.Asker); ctx.Err() != nil {
		writeError(w, http.StatusGatewayTimeout, slowT3)
		return
	} else if err != nil || !slices.Contains(activeStates, status) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("session %s is not an active T3 session. Get your own id from T3's orchestrator_capabilities tool (the parentThreadId field) and ask again.", req.Asker.ID))
		return
	}
	if req.CopyTo != nil {
		if _, err := s.resolve(ctx, req.CopyTo); ctx.Err() != nil {
			writeError(w, http.StatusGatewayTimeout, slowT3)
			return
		} else if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("session %s to copy to was not found in T3", req.CopyTo.ID))
			return
		}
	}

	id, alerted, err := s.in.Ask(req, time.Now())
	if err != nil {
		writeFailure(w, err)
		return
	}
	if alerted {
		s.sendAlert(push.NewQuestion, inbox.Question{ID: id, Title: req.Title, Project: req.Project, Asker: req.Asker})
	}
	writeJSON(w, http.StatusOK, map[string]int{"id": id})
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	a, err := inbox.ParseAddress(r.URL.Query().Get("address"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	items := []listItem{}
	for _, q := range s.in.For(a) {
		it := listItem{ID: q.ID, Title: q.Title, State: q.State, Waiting: inbox.Waiting(q), Role: "asker"}
		if !q.Asker.Same(a) {
			it.Role = "copy"
		}
		if n := len(q.Messages); n > 0 {
			m := q.Messages[n-1]
			text := m.Text
			if m.Option > 0 && m.Option <= len(q.Options) {
				text = fmt.Sprintf("Option %d: %s", m.Option, q.Options[m.Option-1])
				if m.Text != "" {
					text += "\n" + m.Text
				}
			}
			it.Latest = &latest{Author: m.Author, Kind: m.Kind, Text: text}
		}
		items = append(items, it)
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) sendAlert(text func(inbox.Question) push.Alert, q inbox.Question) {
	a := text(q)
	mac := macAlert{Title: a.Title, Body: a.Body, Link: q.Asker.Link}
	taken := s.macs.send(mac)
	s.alerts.Go(func() {
		if s.atOtherMac(mac) || s.cfg.Push == nil || taken && !s.macIdle() {
			return
		}
		for _, sub := range s.in.Snapshot().Subscriptions {
			s.alerts.Go(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				gone, err := s.cfg.Push.Send(ctx, sub, a)
				if err == nil && gone {
					err = s.in.Unsubscribe(sub.Endpoint)
				}
				if err != nil {
					log.Printf("alert for question %d: %v", q.ID, err)
				}
			})
		}
	})
}

// macIdle counts a failed reading as idle, so the iPhone still alerts.
func (s *Server) macIdle() bool {
	d, err := s.cfg.Idle()
	if err != nil {
		log.Printf("reading the Mac's idle time: %v", err)
		return true
	}
	return d >= s.cfg.IdleAfter
}

const (
	lookupTimeout = 9 * time.Second // the tool's own HTTP client waits 15
	slowT3        = "T3 did not answer in time, so the question was not asked. Ask it again."
)

var activeStates = []string{"preparing", "starting", "running", "waiting"}

func (s *Server) resolve(ctx context.Context, a *inbox.Address) (status string, err error) {
	var show struct {
		Thread struct {
			Status string `json:"status"`
			Title  string `json:"title"`
			Link   string `json:"link"`
		} `json:"thread"`
	}
	if err := runJSON(ctx, &show, s.cfg.T3Path, "thread", "show", a.ID, "--json"); err != nil {
		log.Printf("t3 thread show %s: %v (time limit: %v)", a.ID, err, ctx.Err())
		return "", err
	}
	a.Name = inbox.CleanLine(show.Thread.Title)
	a.Link = appLink(show.Thread.Link)
	return show.Thread.Status, nil
}

const appThreads = "t3code://threads/"

func appLink(link string) string {
	path, ok := strings.CutPrefix(link, "https://app.t3.codes/threads/")
	if !ok || !isThread(path) {
		return ""
	}
	return appThreads + path
}

// isThread refuses ? and #, because T3 puts a link's prompt parameter into the thread's message box.
func isThread(path string) bool {
	env, id, found := strings.Cut(path, "/")
	return found && env != "" && id != "" && !strings.Contains(id, "/") && !strings.ContainsAny(path, "?#")
}

func runJSON(ctx context.Context, v any, path string, args ...string) error {
	cmd := exec.CommandContext(ctx, path, args...)
	// Without it, a child process that keeps stdout open would hold Wait past the timeout.
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		return fmt.Errorf("%w: %s", err, bytes.TrimSpace(exit.Stderr))
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(out, v)
}

var (
	errTooBig  = errors.New("the request body is too large")
	errBadJSON = errors.New("the request body is not valid JSON")
)

func decode(r *http.Request, v any) error {
	err := json.NewDecoder(r.Body).Decode(v)
	if tooBig := (*http.MaxBytesError)(nil); errors.As(err, &tooBig) {
		return errTooBig
	}
	if err != nil {
		return errBadJSON
	}
	return nil
}

func writeFailure(w http.ResponseWriter, err error) {
	var invalid *inbox.InvalidError
	switch {
	case errors.Is(err, errTooBig):
		writeError(w, http.StatusRequestEntityTooLarge, err.Error())
	case errors.Is(err, errBadJSON), errors.As(err, &invalid):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, inbox.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, inbox.ErrClosed):
		writeError(w, http.StatusConflict, err.Error())
	default:
		log.Printf("saving a change failed: %v", err)
		writeError(w, http.StatusInternalServerError, "the server could not save the change")
	}
}
