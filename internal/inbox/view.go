package inbox

import (
	"cmp"
	"html"
	"slices"
	"strings"
	"time"

	"ask-board/internal/markdown"
)

type View struct {
	Version   string          `json:"version"`
	AlertsOff string          `json:"alertsOff,omitempty"`
	PushKey   string          `json:"pushKey,omitempty"`
	NotSent   []NotSentView   `json:"notSent"`
	Groups    []ProjectGroup  `json:"groups"`
	Answered  []AnsweredGroup `json:"answered"`
	Later     []QuestionView  `json:"later"`
	Unfold    int             `json:"unfold"`
}

type AnsweredGroup struct {
	Project   string         `json:"project"`
	Questions []QuestionView `json:"questions"`
}

type NotSentView struct {
	ID        int        `json:"id"`
	Title     string     `json:"title"`
	Project   string     `json:"project"`
	Session   string     `json:"session"`
	Message   int        `json:"message"`
	Text      string     `json:"text"`
	Failed    []SendView `json:"failed"`
	CanResend bool       `json:"canResend"`
	FailedAt  time.Time  `json:"failedAt"`
}

type ProjectGroup struct {
	Project  string         `json:"project"`
	Sessions []SessionGroup `json:"sessions"`
}

type SessionGroup struct {
	Address   string         `json:"address"`
	Name      string         `json:"name"`
	Questions []QuestionView `json:"questions"`
}

// DraftView carries the text twice: formatted in HTML, and without its marks in Text.
type DraftView struct {
	Draft
	HTML string `json:"html,omitempty"`
}

type QuestionView struct {
	ID          int           `json:"id"`
	Title       string        `json:"title"`
	BodyHTML    string        `json:"bodyHtml"`
	Draft       *DraftView    `json:"draft,omitempty"`
	Options     []string      `json:"options"`
	Recommended int           `json:"recommended"`
	HasImage    bool          `json:"hasImage"`
	Waiting     bool          `json:"waiting"`
	NotSent     bool          `json:"notSent"`
	State       string        `json:"state"`
	CopyTo      string        `json:"copyTo,omitempty"`
	CreatedAt   time.Time     `json:"createdAt"`
	Messages    []MessageView `json:"messages"`
	Project     string        `json:"project"`
	Session     string        `json:"session"`
	LaterReply  bool          `json:"laterReply"`
	ClosedAt    time.Time     `json:"closedAt,omitzero"`
	CloseNote   string        `json:"closeNote,omitempty"`
	ClosedBy    string        `json:"closedBy,omitempty"`
	WaitingAt   time.Time     `json:"waitingAt"`
	LastAt      time.Time     `json:"lastAt"`
}

type MessageView struct {
	Author string     `json:"author"`
	Kind   string     `json:"kind"`
	Option int        `json:"option"`
	HTML   string     `json:"html"`
	At     time.Time  `json:"at"`
	Sends  []SendView `json:"sends"`
}

type SendView struct {
	To     string `json:"to"`
	ToName string `json:"toName"`
	Copy   bool   `json:"copy"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

func BuildView(s State, alertsOff string, now time.Time) View {
	v := View{
		AlertsOff: alertsOff,
		NotSent:   []NotSentView{},
		Groups:    []ProjectGroup{},
		Answered:  []AnsweredGroup{},
		Later:     []QuestionView{},
	}
	qs := slices.Clone(s.Questions)
	slices.SortStableFunc(qs, func(a, b Question) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})

	type sessionKey struct{ kind, id, session string }
	projectAt := map[string]int{}
	sessionAt := map[string]map[sessionKey]int{}
	var answered []QuestionView
	for _, q := range qs {
		v.NotSent = append(v.NotSent, notSentViews(q)...)
		qv := questionView(q)
		switch {
		case q.State == "later":
			v.Later = append(v.Later, qv)
			continue
		case q.State == "closed":
			if q.ClosedAt.After(now.Add(-24 * time.Hour)) {
				answered = append(answered, qv)
			}
			continue
		case !qv.Waiting:
			answered = append(answered, qv)
			continue
		}
		if v.Unfold == 0 {
			v.Unfold = q.ID
		}
		pi, ok := projectAt[q.Project]
		if !ok {
			pi = len(v.Groups)
			projectAt[q.Project] = pi
			sessionAt[q.Project] = map[sessionKey]int{}
			v.Groups = append(v.Groups, ProjectGroup{Project: q.Project, Sessions: []SessionGroup{}})
		}
		key := sessionKey{q.Asker.Kind, q.Asker.ID, q.Asker.Session}
		si, ok := sessionAt[q.Project][key]
		g := &v.Groups[pi]
		if !ok {
			si = len(g.Sessions)
			sessionAt[q.Project][key] = si
			g.Sessions = append(g.Sessions, SessionGroup{Address: q.Asker.String(), Name: sessionName(q.Asker)})
		}
		g.Sessions[si].Questions = append(g.Sessions[si].Questions, qv)
	}

	slices.SortStableFunc(v.NotSent, func(a, b NotSentView) int { return a.FailedAt.Compare(b.FailedAt) })

	slices.SortStableFunc(answered, func(a, b QuestionView) int {
		return cmp.Or(b.LastAt.Compare(a.LastAt), cmp.Compare(b.ID, a.ID))
	})
	answeredAt := map[string]int{}
	for _, qv := range answered {
		i, ok := answeredAt[qv.Project]
		if !ok {
			i = len(v.Answered)
			answeredAt[qv.Project] = i
			v.Answered = append(v.Answered, AnsweredGroup{Project: qv.Project, Questions: []QuestionView{}})
		}
		v.Answered[i].Questions = append(v.Answered[i].Questions, qv)
	}
	return v
}

func questionView(q Question) QuestionView {
	qv := QuestionView{
		ID:          q.ID,
		Title:       q.Title,
		BodyHTML:    markdown.Render(q.Body),
		Draft:       draftView(q.Draft),
		Options:     append([]string{}, q.Options...),
		Recommended: q.Recommended,
		HasImage:    q.SVG != "",
		Waiting:     Waiting(q),
		State:       q.State,
		CreatedAt:   q.CreatedAt,
		Messages:    []MessageView{},
		Project:     q.Project,
		Session:     sessionName(q.Asker),
		ClosedAt:    q.ClosedAt,
		WaitingAt:   q.CreatedAt,
		LastAt:      q.CreatedAt,
	}
	if q.CopyTo != nil {
		qv.CopyTo = q.CopyTo.String()
	}
	lastLater := -1
	for i, m := range q.Messages {
		mv := MessageView{Author: m.Author, Kind: m.Kind, Option: m.Option, HTML: messageHTML(m), At: m.At, Sends: []SendView{}}
		for _, d := range m.Deliveries {
			mv.Sends = append(mv.Sends, sendView(d))
			if d.Status == "failed" {
				qv.NotSent = true
			}
		}
		qv.Messages = append(qv.Messages, mv)
		qv.LastAt = m.At
		switch m.Kind {
		case "later":
			lastLater = i
		case "close":
			qv.CloseNote, qv.ClosedBy = m.Text, m.Author
		}
		if m.Author == "agent" {
			qv.WaitingAt = m.At
		}
	}
	qv.LaterReply = q.State == "later" && lastLater >= 0 &&
		slices.ContainsFunc(q.Messages[lastLater+1:], func(m Message) bool { return m.Author == "agent" })
	return qv
}

func notSentViews(q Question) []NotSentView {
	var out []NotSentView
	for i, m := range q.Messages {
		ns := NotSentView{
			ID: q.ID, Title: q.Title, Project: q.Project, Session: sessionName(q.Asker),
			Message: i, Text: plainText(q.Options, m), CanResend: true,
		}
		for _, d := range m.Deliveries {
			if d.Status != "failed" {
				continue
			}
			ns.Failed = append(ns.Failed, sendView(d))
			if ns.FailedAt.IsZero() || d.LastTry.Before(ns.FailedAt) {
				ns.FailedAt = d.LastTry
			}
			// The reason comes from errUnsupported in internal/deliver; a resend fails the same way.
			if strings.Contains(d.Reason, "is no longer supported") {
				ns.CanResend = false
			}
		}
		if len(ns.Failed) > 0 {
			out = append(out, ns)
		}
	}
	return out
}

func sendView(d Delivery) SendView {
	return SendView{To: d.To.String(), ToName: sessionName(d.To), Copy: d.Copy, Status: d.Status, Reason: d.Reason}
}

func sessionName(a Address) string { return cmp.Or(a.Name, a.String()) }

func plainText(options []string, m Message) string {
	switch m.Kind {
	case "later":
		return "Marked Later."
	case "close":
		if m.Text == "" {
			return "Closed."
		}
		return "Closed. " + m.Text
	}
	var parts []string
	if m.Option > 0 && m.Option <= len(options) {
		parts = append(parts, options[m.Option-1])
	}
	if m.Text != "" {
		parts = append(parts, m.Text)
	}
	return strings.Join(parts, "\n")
}

func draftView(d *Draft) *DraftView {
	if d == nil {
		return nil
	}
	v := DraftView{Draft: *d, HTML: markdown.RenderDraft(d.Text)}
	v.Text = markdown.Plain(d.Text)
	return &v
}

func messageHTML(m Message) string {
	switch {
	case m.Kind == "later" || m.Kind == "close":
		return html.EscapeString(plainText(nil, m))
	case m.Author == "agent":
		return markdown.Render(m.Text)
	}
	return strings.ReplaceAll(html.EscapeString(m.Text), "\n", "<br>")
}
