package inbox

import (
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	ErrNotFound = errors.New("no such question")
	ErrClosed   = errors.New("the question is closed")
)

type InvalidError struct{ Msg string }

func (e *InvalidError) Error() string { return e.Msg }

func invalid(format string, a ...any) error {
	return &InvalidError{Msg: fmt.Sprintf(format, a...)}
}

const (
	maxLine    = 200
	maxID      = 200 // bytes
	maxOptions = 9
	maxText    = 64 << 10
	maxSVG     = 256 << 10
	maxNote    = 2000
	maxURL     = 2048

	maxUnseen    = 3
	unseenWindow = 10 * time.Minute
)

type AskRequest struct {
	Title, Body string
	Draft       *DraftRequest
	Options     []string
	Recommended int
	SVG         string
	Project     string
	Asker       Address
	CopyTo      *Address
}

type Pending struct {
	QID, Msg, Del int // question id, message index, delivery index
	Q             Question
	M             Message
	D             Delivery
}

type Inbox struct {
	mu        sync.Mutex
	path      string
	state     State
	callbacks []func()
}

func Open(path string, now time.Time) (*Inbox, error) {
	s, err := Load(path)
	if err != nil {
		return nil, err
	}
	s.NextID = max(s.NextID, 1)
	for _, q := range s.Questions {
		s.NextID = max(s.NextID, q.ID+1)
	}
	s.Prune(now)
	if err := Save(path, s); err != nil {
		return nil, err
	}
	in := &Inbox{path: path, state: s}
	in.sweepFiles()
	return in, nil
}

func (in *Inbox) OnChange(f func()) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.callbacks = append(in.callbacks, f)
}

func (in *Inbox) change(apply func(s *State) error) error {
	callbacks, err := in.commit(apply)
	if err != nil {
		return err
	}
	for _, f := range callbacks {
		f()
	}
	return nil
}

func (in *Inbox) commit(apply func(s *State) error) ([]func(), error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	next := in.state.clone()
	if err := apply(&next); err != nil {
		return nil, err
	}
	if err := Save(in.path, next); err != nil {
		return nil, err
	}
	in.removeUnused(in.state.fileIDs(), next)
	in.state = next
	return in.callbacks, nil
}

func (in *Inbox) Ask(r AskRequest, now time.Time) (id int, alert bool, err error) {
	r.Body = newLines(r.Body)
	if err := r.check(); err != nil {
		return 0, false, err
	}
	err = in.change(func(s *State) error {
		draft, err := in.saveDraft(r.Draft, 1)
		if err != nil {
			return err
		}
		var silenced bool
		alert, silenced = mayAlert(s.Questions, r.Asker, now)
		id = s.NextID
		s.NextID++
		s.Questions = append(s.Questions, cloneQuestion(Question{
			ID: id, Title: r.Title, Body: r.Body, Options: r.Options,
			Recommended: r.Recommended, SVG: r.SVG, Project: r.Project, Asker: r.Asker,
			CopyTo: r.CopyTo, State: "open", CreatedAt: now, Draft: draft, Silenced: silenced,
		}))
		return nil
	})
	if err != nil {
		return 0, false, err
	}
	return id, alert, nil
}

// mayAlert also silences a session that asks and closes in a loop, so it cannot flood the devices. A question that
// the owner wrote on does not count, so each question of a quick exchange with them alerts.
func mayAlert(qs []Question, asker Address, now time.Time) (alert, silenced bool) {
	unseen := 0
	for _, q := range qs {
		if !q.Asker.Same(asker) {
			continue
		}
		seen := slices.ContainsFunc(q.Messages, func(m Message) bool { return m.Author == "owner" })
		if Waiting(q) && (seen || !q.Silenced) {
			return false, false
		}
		if !seen && now.Sub(q.CreatedAt) < unseenWindow {
			unseen++
		}
	}
	return unseen < maxUnseen, unseen >= maxUnseen
}

func (r AskRequest) check() error {
	if err := checkLine("title", r.Title); err != nil {
		return err
	}
	if len(r.Body) > maxText {
		return invalid("body is over 64 KiB")
	}
	if err := checkLines("body", r.Body); err != nil {
		return err
	}
	if err := checkDirection("body", r.Body); err != nil {
		return err
	}
	if utf8.RuneCountInString(r.Project) > maxLine {
		return invalid("project is over %d characters", maxLine)
	}
	if err := checkOneLine("project", r.Project); err != nil {
		return err
	}
	if len(r.Options) > maxOptions {
		return invalid("at most %d options", maxOptions)
	}
	for _, o := range r.Options {
		if err := checkLine("option", o); err != nil {
			return err
		}
	}
	if r.Recommended < 0 || r.Recommended > len(r.Options) {
		return invalid("recommended must be 0 or an option number")
	}
	if r.SVG != "" {
		if len(r.SVG) > maxSVG {
			return invalid("svg is over 256 KiB")
		}
		if !strings.Contains(r.SVG, "<svg") {
			return invalid("svg must contain <svg")
		}
	}
	return r.Draft.check()
}

func checkLine(name, s string) error {
	if n := utf8.RuneCountInString(s); n < 1 || n > maxLine {
		return invalid("%s must be 1 to %d characters", name, maxLine)
	}
	return checkOneLine(name, s)
}

func checkOneLine(name, s string) error {
	if err := checkDirection(name, s); err != nil {
		return err
	}
	if strings.ContainsFunc(s, notInLine) {
		return invalid("%s must be one line without control characters", name)
	}
	return nil
}

func checkLines(name, s string) error {
	if strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
		return invalid("%s may hold new lines and tabs, but no other control characters", name)
	}
	return nil
}

// checkDirection refuses characters that can make the owner read other words than the stored ones.
// It is for an agent's text only: the owner's own text may hold them.
func checkDirection(name, s string) error {
	for _, r := range s {
		if unicode.Is(unicode.Bidi_Control, r) {
			return invalid("%s has the hidden text direction character %U; remove every such character", name, r)
		}
	}
	return nil
}

// notInLine reports a rune that a one-line field refuses. A session's terminal
// would act on the control characters and line ends on T3's stdin.
func notInLine(r rune) bool {
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Bidi_Control, r)
}

func CleanLine(s string) string {
	return strings.Map(func(r rune) rune {
		if notInLine(r) {
			return -1
		}
		return r
	}, s)
}

func checkText(text string) error {
	if len(text) > maxText {
		return invalid("text is over 64 KiB")
	}
	return checkLines("text", text)
}

func checkNote(note string) error {
	if utf8.RuneCountInString(note) > maxNote {
		return invalid("note is over %d characters", maxNote)
	}
	return checkLines("note", note)
}

func newLines(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// Reply adds the agent's text. A draft replaces the question's draft, files included; nil keeps it.
func (in *Inbox) Reply(id int, text string, draft *DraftRequest, now time.Time) (alert bool, err error) {
	text = newLines(text)
	if err := draft.check(); err != nil {
		return false, err
	}
	err = in.change(func(s *State) error {
		q, err := s.editable(id)
		if err != nil {
			return err
		}
		if err := checkText(text); err != nil {
			return err
		}
		if err := checkDirection("text", text); err != nil {
			return err
		}
		if strings.TrimSpace(text) == "" {
			return invalid("a reply needs text")
		}
		if draft != nil {
			version := 1
			if q.Draft != nil {
				version = q.Draft.Version + 1
			}
			if q.Draft, err = in.saveDraft(draft, version); err != nil {
				return err
			}
		}
		if n := len(q.Messages); n > 0 {
			last := q.Messages[n-1]
			alert = last.Author == "owner" && last.Kind == "text"
		}
		q.Messages = append(q.Messages, Message{Author: "agent", Kind: "text", Text: text, At: now})
		return nil
	})
	if err != nil {
		return false, err
	}
	return alert, nil
}

// Answer refuses a draftVersion that is not the current one: a page that was asleep can still show an old draft,
// and an approval there must not count for the new one. A question without a draft ignores it.
func (in *Inbox) Answer(id, option int, text string, draftVersion int, now time.Time) error {
	text = newLines(text)
	if strings.TrimSpace(text) == "" {
		text = ""
	}
	return in.change(func(s *State) error {
		q, err := s.editable(id)
		if err != nil {
			return err
		}
		if err := checkText(text); err != nil {
			return err
		}
		if option == 0 && text == "" {
			return invalid("an answer needs an option or text")
		}
		if option < 0 || option > len(q.Options) {
			return invalid("question %d has no option %d", id, option)
		}
		if q.Draft != nil && q.Draft.Version != draftVersion {
			return invalid("The draft changed meanwhile. Read the new version, then answer.")
		}
		q.Messages = append(q.Messages, ownerMessage(q, "text", option, text, now))
		q.State = "open"
		return nil
	})
}

func (in *Inbox) Later(id int, now time.Time) error {
	return in.change(func(s *State) error {
		q, err := s.editable(id)
		if err != nil {
			return err
		}
		q.Messages = append(q.Messages, ownerMessage(q, "later", 0, "", now))
		q.State = "later"
		return nil
	})
}

func (in *Inbox) CloseByOwner(id int, note string, now time.Time) error {
	note = newLines(note)
	return in.change(func(s *State) error {
		q, err := s.editable(id)
		if err != nil {
			return err
		}
		if err := checkNote(note); err != nil {
			return err
		}
		for i := range q.Messages {
			dismissFailed(&q.Messages[i])
		}
		q.Messages = append(q.Messages, ownerMessage(q, "close", 0, note, now))
		q.State, q.ClosedAt = "closed", now
		return nil
	})
}

func (in *Inbox) CloseByAgent(id int, note string, now time.Time) error {
	note = newLines(note)
	return in.change(func(s *State) error {
		q, err := s.editable(id)
		if err != nil {
			return err
		}
		if err := checkNote(note); err != nil {
			return err
		}
		if err := checkDirection("note", note); err != nil {
			return err
		}
		q.Messages = append(q.Messages, Message{Author: "agent", Kind: "close", Text: note, At: now})
		q.State, q.ClosedAt = "closed", now
		return nil
	})
}

func ownerMessage(q *Question, kind string, option int, text string, now time.Time) Message {
	m := Message{
		Author: "owner", Kind: kind, Option: option, Text: text, At: now,
		Deliveries: []Delivery{{To: q.Asker, Status: "pending"}},
	}
	if q.CopyTo != nil {
		m.Deliveries = append(m.Deliveries, Delivery{To: *q.CopyTo, Copy: true, Status: "pending"})
	}
	return m
}

func dismissFailed(m *Message) {
	for i := range m.Deliveries {
		if m.Deliveries[i].Status == "failed" {
			m.Deliveries[i].Status = "dismissed"
		}
	}
}

func (in *Inbox) Resend(id, msg int, _ time.Time) error {
	return in.change(func(s *State) error {
		m, err := s.message(id, msg)
		if err != nil {
			return err
		}
		for i, d := range m.Deliveries {
			if d.Status == "failed" {
				m.Deliveries[i] = Delivery{To: d.To, Copy: d.Copy, Status: "pending"}
			}
		}
		return nil
	})
}

func (in *Inbox) Dismiss(id, msg int, _ time.Time) error {
	return in.change(func(s *State) error {
		m, err := s.message(id, msg)
		if err != nil {
			return err
		}
		dismissFailed(m)
		return nil
	})
}

func (in *Inbox) MarkDelivery(qid, msg, del int, status, reason string, at time.Time) error {
	return in.change(func(s *State) error {
		m, err := s.message(qid, msg)
		if err != nil {
			return err
		}
		if del < 0 || del >= len(m.Deliveries) {
			return invalid("message %d of question %d has no delivery %d", msg, qid, del)
		}
		d := &m.Deliveries[del]
		d.Status, d.Reason, d.LastTry = status, reason, at
		if d.FirstTry.IsZero() {
			d.FirstTry = at
		}
		return nil
	})
}

func (in *Inbox) Prune(now time.Time) error {
	return in.change(func(s *State) error {
		s.Prune(now)
		return nil
	})
}

func (in *Inbox) Subscribe(sub Subscription) error {
	sub.P256dh = strings.TrimRight(sub.P256dh, "=")
	sub.Auth = strings.TrimRight(sub.Auth, "=")
	if err := sub.check(); err != nil {
		return err
	}
	return in.change(func(s *State) error {
		if i := slices.IndexFunc(s.Subscriptions, func(x Subscription) bool { return x.Endpoint == sub.Endpoint }); i >= 0 {
			s.Subscriptions[i] = sub
		} else {
			s.Subscriptions = append(s.Subscriptions, sub)
		}
		return nil
	})
}

func (in *Inbox) Unsubscribe(endpoint string) error {
	return in.change(func(s *State) error {
		s.Subscriptions = slices.DeleteFunc(s.Subscriptions, func(x Subscription) bool { return x.Endpoint == endpoint })
		return nil
	})
}

func (sub Subscription) check() error {
	if u, err := url.Parse(sub.Endpoint); err != nil || u.Scheme != "https" || u.Host == "" || len(sub.Endpoint) > maxURL {
		return invalid("endpoint must be an https URL of at most %d characters", maxURL)
	}
	if b, err := base64.RawURLEncoding.DecodeString(sub.P256dh); err != nil {
		return invalid("p256dh must be base64url")
	} else if _, err := ecdh.P256().NewPublicKey(b); err != nil {
		return invalid("p256dh must be an uncompressed P-256 public key")
	}
	if b, err := base64.RawURLEncoding.DecodeString(sub.Auth); err != nil || len(b) != 16 {
		return invalid("auth must be 16 bytes in base64url")
	}
	return nil
}

func (in *Inbox) For(a Address) []Question {
	in.mu.Lock()
	defer in.mu.Unlock()
	var qs []Question
	for _, q := range in.state.Questions {
		if q.State != "closed" && (q.Asker.Same(a) || q.CopyTo != nil && q.CopyTo.Same(a)) {
			qs = append(qs, cloneQuestion(q))
		}
	}
	return qs
}

func (in *Inbox) Snapshot() State {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.state.clone()
}

func (in *Inbox) Pending() []Pending {
	in.mu.Lock()
	defer in.mu.Unlock()
	var ps []Pending
	for _, q := range in.state.Questions {
		for mi, m := range q.Messages {
			for di, d := range m.Deliveries {
				if d.Status == "pending" {
					ps = append(ps, Pending{QID: q.ID, Msg: mi, Del: di, Q: cloneQuestion(q), M: cloneMessage(m), D: d})
				}
			}
		}
	}
	slices.SortStableFunc(ps, func(a, b Pending) int { return a.M.At.Compare(b.M.At) })
	return ps
}

func Waiting(q Question) bool {
	if q.State != "open" {
		return false
	}
	n := len(q.Messages)
	return n == 0 || q.Messages[n-1].Author == "agent"
}

func (s *State) find(id int) *Question {
	for i := range s.Questions {
		if s.Questions[i].ID == id {
			return &s.Questions[i]
		}
	}
	return nil
}

func (s *State) editable(id int) (*Question, error) {
	q := s.find(id)
	if q == nil {
		return nil, ErrNotFound
	}
	if q.State == "closed" {
		return nil, ErrClosed
	}
	return q, nil
}

func (s *State) message(id, msg int) (*Message, error) {
	q := s.find(id)
	if q == nil {
		return nil, ErrNotFound
	}
	if msg < 0 || msg >= len(q.Messages) {
		return nil, invalid("question %d has no message %d", id, msg)
	}
	return &q.Messages[msg], nil
}

func (s State) clone() State {
	s.Subscriptions = slices.Clone(s.Subscriptions)
	s.Questions = slices.Clone(s.Questions)
	for i := range s.Questions {
		s.Questions[i] = cloneQuestion(s.Questions[i])
	}
	return s
}

func cloneQuestion(q Question) Question {
	q.Options = slices.Clone(q.Options)
	if q.CopyTo != nil {
		c := *q.CopyTo
		q.CopyTo = &c
	}
	if q.Draft != nil {
		d := *q.Draft
		d.Files = slices.Clone(d.Files)
		q.Draft = &d
	}
	q.Messages = slices.Clone(q.Messages)
	for i := range q.Messages {
		q.Messages[i] = cloneMessage(q.Messages[i])
	}
	return q
}

func cloneMessage(m Message) Message {
	m.Deliveries = slices.Clone(m.Deliveries)
	return m
}
