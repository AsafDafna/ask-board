package inbox

import (
	"reflect"
	"testing"
	"time"
)

func vq(id int, project string, a Address, created time.Time, state string, msgs ...Message) Question {
	return Question{ID: id, Title: "t", Project: project, Asker: a, State: state, CreatedAt: created, Messages: msgs}
}

func idString(qs []QuestionView) string {
	s := ""
	for _, q := range qs {
		s += string(rune('0' + q.ID))
	}
	return s
}

func waitingRows(v View) []string {
	var rows []string
	for _, g := range v.Groups {
		for _, sg := range g.Sessions {
			rows = append(rows, g.Project+"|"+sg.Address+"|"+sg.Name+"|"+idString(sg.Questions))
		}
	}
	return rows
}

func answeredRows(v View) []string {
	var rows []string
	for _, g := range v.Answered {
		rows = append(rows, g.Project+"|"+idString(g.Questions))
	}
	return rows
}

func TestBuildViewGroupsAndOrders(t *testing.T) {
	a1 := Address{Kind: "t3", ID: "a1", Name: "alpha"}
	a2 := Address{Kind: "old", ID: "p1", Session: "s1"}
	a2new := Address{Kind: "old", ID: "p1", Session: "s2"}
	m := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Minute) }
	s := State{Questions: []Question{
		vq(1, "beta", a2, m(5), "open"),
		vq(2, "alpha", a1, m(3), "open"),
		vq(3, "beta", a2new, m(1), "open"),
		vq(4, "alpha", a1, m(2), "open"),
		vq(5, "alpha", a1, m(0), "later"),
		vq(6, "alpha", a1, m(0), "closed"),
	}}
	v := BuildView(s, "", t0)

	if got := waitingRows(v); !reflect.DeepEqual(got, []string{
		"beta|old:p1|old:p1|3",
		"beta|old:p1|old:p1|1",
		"alpha|t3:a1|alpha|42",
	}) {
		t.Fatalf("groups = %v", got)
	}
	if len(v.Later) != 1 || v.Later[0].ID != 5 {
		t.Fatalf("later = %+v", v.Later)
	}
	if v.NotSent == nil || v.Answered == nil {
		t.Fatal("NotSent and Answered must be empty slices, not nil")
	}
	if v.Groups[0].Sessions[0].Questions[0].Options == nil || v.Groups[0].Sessions[0].Questions[0].Messages == nil {
		t.Fatal("Options and Messages must be empty slices, not nil")
	}
}

func TestBuildViewWaitingOnly(t *testing.T) {
	answer := Message{Author: "owner", Kind: "text", Text: "ok", At: t0}
	agent := Message{Author: "agent", Kind: "text", Text: "why?", At: t0.Add(5 * time.Minute)}
	s := State{Questions: []Question{
		vq(1, "done", asker, t0, "open", answer),
		vq(2, "p", asker, t0.Add(time.Minute), "open", answer, agent),
		vq(3, "p", asker, t0.Add(2*time.Minute), "open"),
	}}
	v := BuildView(s, "", t0)

	if got := waitingRows(v); !reflect.DeepEqual(got, []string{"p|t3:a1|thread|23"}) {
		t.Fatalf("groups = %v", got)
	}
	if got := answeredRows(v); !reflect.DeepEqual(got, []string{"done|1"}) {
		t.Fatalf("answered = %v", got)
	}
	if v.Unfold != 2 {
		t.Fatalf("Unfold = %d, want 2", v.Unfold)
	}
	qs := v.Groups[0].Sessions[0].Questions
	if !qs[0].WaitingAt.Equal(agent.At) || !qs[1].WaitingAt.Equal(qs[1].CreatedAt) {
		t.Fatalf("waitingAt = %v, %v; want the agent's message time, then createdAt", qs[0].WaitingAt, qs[1].WaitingAt)
	}
}

func TestBuildViewAnsweredGroupsByProjectNewestFirst(t *testing.T) {
	m := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Minute) }
	answered := func(id int, project string, created, last time.Time) Question {
		return vq(id, project, asker, created, "open", Message{Author: "owner", Kind: "text", Text: "ok", At: last})
	}
	closed := vq(5, "alpha", asker, m(4), "closed", Message{Author: "agent", Kind: "close", At: m(30)})
	closed.ClosedAt = m(30)
	s := State{Questions: []Question{
		answered(1, "beta", m(0), m(40)),
		answered(2, "alpha", m(1), m(5)),
		answered(3, "alpha", m(2), m(50)),
		answered(4, "beta", m(3), m(20)),
		closed,
	}}
	v := BuildView(s, "", m(60))

	if got := answeredRows(v); !reflect.DeepEqual(got, []string{"alpha|352", "beta|14"}) {
		t.Fatalf("answered = %v", got)
	}
	q := v.Answered[0].Questions[0]
	if !q.LastAt.Equal(m(50)) || q.Project != "alpha" || q.Session != "thread" {
		t.Fatalf("first row: lastAt %v, project %q, session %q", q.LastAt, q.Project, q.Session)
	}
	if len(v.Groups) != 0 {
		t.Fatalf("groups = %v, want none", waitingRows(v))
	}
}

func TestBuildViewKeepsClosedForADay(t *testing.T) {
	now := t0.Add(48 * time.Hour)
	closed := func(id int, at time.Time, author, note string) Question {
		q := vq(id, "p", asker, t0, "closed", Message{Author: author, Kind: "close", Text: note, At: at})
		q.ClosedAt = at
		return q
	}
	s := State{Questions: []Question{
		closed(1, now.Add(-23*time.Hour), "agent", "Moved the cache to SQLite."),
		closed(2, now.Add(-25*time.Hour), "agent", "old"),
		closed(3, now.Add(-time.Hour), "owner", "a<b"),
	}}
	v := BuildView(s, "", now)

	if got := answeredRows(v); !reflect.DeepEqual(got, []string{"p|31"}) {
		t.Fatalf("answered = %v", got)
	}
	byOwner, byAgent := v.Answered[0].Questions[0], v.Answered[0].Questions[1]
	if byAgent.CloseNote != "Moved the cache to SQLite." || byAgent.ClosedBy != "agent" || !byAgent.ClosedAt.Equal(now.Add(-23*time.Hour)) {
		t.Fatalf("agent close: note %q, by %q, at %v", byAgent.CloseNote, byAgent.ClosedBy, byAgent.ClosedAt)
	}
	if byOwner.CloseNote != "a<b" || byOwner.ClosedBy != "owner" {
		t.Fatalf("the owner's close: note %q, by %q", byOwner.CloseNote, byOwner.ClosedBy)
	}
}

func TestBuildViewUnfoldsOldestWaiting(t *testing.T) {
	ask := func(id int, at time.Time, msgs ...Message) Question {
		return vq(id, "p", asker, at, "open", msgs...)
	}
	answer := Message{Author: "owner", Kind: "text", Text: "ok", At: t0}
	agent := Message{Author: "agent", Kind: "text", Text: "q", At: t0}
	s := State{Questions: []Question{
		ask(3, t0.Add(3*time.Minute)),
		ask(1, t0, agent, answer),
		ask(2, t0.Add(time.Minute), answer, agent),
	}}
	if got := BuildView(s, "", t0).Unfold; got != 2 {
		t.Fatalf("Unfold = %d, want 2", got)
	}
	s.Questions = []Question{ask(1, t0, agent, answer)}
	if got := BuildView(s, "", t0).Unfold; got != 0 {
		t.Fatalf("Unfold = %d, want 0", got)
	}
}

func TestBuildViewEscapesOwnerText(t *testing.T) {
	s := State{Questions: []Question{vq(1, "p", asker, t0, "open",
		Message{Author: "owner", Kind: "text", Text: "a<b>\nc", At: t0},
		Message{Author: "agent", Kind: "text", Text: "**x**", At: t0},
		Message{Author: "owner", Kind: "later", At: t0},
		Message{Author: "owner", Kind: "close", Text: "<i>", At: t0},
	)}}
	msgs := BuildView(s, "", t0).Answered[0].Questions[0].Messages
	want := []string{"a&lt;b&gt;<br>c", "<p><strong>x</strong></p>", "Marked Later.", "Closed. &lt;i&gt;"}
	for i, w := range want {
		if msgs[i].HTML != w {
			t.Errorf("message %d html = %q, want %q", i, msgs[i].HTML, w)
		}
	}
}

func TestBuildViewEscapesDraft(t *testing.T) {
	q := vq(1, "p", Address{Kind: "t3", ID: "a"}, t0, "open")
	q.Draft = &Draft{Text: "**a** <img src=x>", Version: 1}
	got := BuildView(State{Questions: []Question{q}}, "", t0).Groups[0].Sessions[0].Questions[0].Draft
	if got.HTML != "<p><strong>a</strong> &lt;img src=x&gt;</p>" || got.Text != "a <img src=x>" {
		t.Fatalf("draft %+v", got)
	}
}

func TestBuildViewNotSentPerMessage(t *testing.T) {
	in, _ := openInbox(t)
	named := Address{Kind: "t3", ID: "c1", Name: "copy thread"}
	withCopy := request()
	withCopy.CopyTo = &named
	answered := mustAsk(t, in, request())
	later := mustAsk(t, in, withCopy)
	closed := mustAsk(t, in, request())

	must(t, in.Answer(answered, 2, "", 0, t0))
	must(t, in.MarkDelivery(answered, 0, 0, "failed", "app closed", t0))
	must(t, in.Dismiss(answered, 0, t0))
	must(t, in.Answer(answered, 1, "keep it local", 0, t0))
	must(t, in.MarkDelivery(answered, 1, 0, "failed", "app closed", t0.Add(3*time.Minute)))
	must(t, in.Later(later, t0))
	must(t, in.MarkDelivery(later, 0, 0, "sent", "", t0.Add(time.Minute)))
	must(t, in.MarkDelivery(later, 0, 1, "failed", "t3:x is no longer supported", t0.Add(time.Minute)))
	must(t, in.CloseByOwner(closed, "not <needed>", t0))
	must(t, in.MarkDelivery(closed, 0, 0, "failed", "app closed", t0.Add(2*time.Minute)))

	title := request().Title
	failed := SendView{To: "t3:a1", ToName: "thread", Status: "failed", Reason: "app closed"}
	want := []NotSentView{
		{ID: later, Title: title, Project: "p", Session: "thread", Message: 0, Text: "Marked Later.",
			Failed:    []SendView{{To: "t3:c1", ToName: "copy thread", Copy: true, Status: "failed", Reason: "t3:x is no longer supported"}},
			CanResend: false, FailedAt: t0.Add(time.Minute)},
		{ID: closed, Title: title, Project: "p", Session: "thread", Message: 0, Text: "Closed. not <needed>",
			Failed: []SendView{failed}, CanResend: true, FailedAt: t0.Add(2 * time.Minute)},
		{ID: answered, Title: title, Project: "p", Session: "thread", Message: 1, Text: "SQLite\nkeep it local",
			Failed: []SendView{failed}, CanResend: true, FailedAt: t0.Add(3 * time.Minute)},
	}

	v := BuildView(in.Snapshot(), "", t0.Add(time.Hour))
	if !reflect.DeepEqual(v.NotSent, want) {
		t.Fatalf("notSent\n got %+v\nwant %+v", v.NotSent, want)
	}
	q := answeredRow(t, v, answered)
	if !q.NotSent || q.Messages[1].Sends[0].Reason != "app closed" {
		t.Fatalf("answered row = %+v", q)
	}

	must(t, in.Dismiss(answered, 1, t0))
	v = BuildView(in.Snapshot(), "", t0.Add(time.Hour))
	if len(v.NotSent) != 2 || answeredRow(t, v, answered).NotSent {
		t.Fatalf("after dismiss: notSent %+v, answered row notSent %v", v.NotSent, answeredRow(t, v, answered).NotSent)
	}
}

func answeredRow(t *testing.T, v View, id int) QuestionView {
	t.Helper()
	for _, g := range v.Answered {
		for _, q := range g.Questions {
			if q.ID == id {
				return q
			}
		}
	}
	t.Fatalf("question %d is not in Answered: %v", id, answeredRows(v))
	return QuestionView{}
}

func TestBuildViewLaterReply(t *testing.T) {
	later := Message{Author: "owner", Kind: "later", At: t0}
	agent := Message{Author: "agent", Kind: "text", Text: "ok", At: t0}
	s := State{Questions: []Question{
		vq(1, "p", asker, t0.Add(time.Minute), "later", agent, later),
		vq(2, "p", asker, t0, "later", later, agent),
	}}
	v := BuildView(s, "", t0)

	if idString(v.Later) != "21" {
		t.Fatalf("later = %s, want 21", idString(v.Later))
	}
	if !v.Later[0].LaterReply || v.Later[1].LaterReply {
		t.Fatalf("laterReply = %v, %v; want true, false", v.Later[0].LaterReply, v.Later[1].LaterReply)
	}
}
