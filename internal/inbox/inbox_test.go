package inbox

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	t0     = time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	asker  = Address{Kind: "t3", ID: "a1", Name: "thread"}
	copyTo = Address{Kind: "old", ID: "p1", Session: "s1"}
)

func openInbox(t *testing.T) (*Inbox, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.json")
	in, err := Open(path, t0)
	if err != nil {
		t.Fatal(err)
	}
	return in, path
}

func request() AskRequest {
	return AskRequest{Title: "Which database for the cache?", Body: "body", Options: []string{"SQLite", "Redis"}, Project: "p", Asker: asker}
}

func requestWithCopy() AskRequest {
	r := request()
	c := copyTo
	r.CopyTo = &c
	return r
}

func mustAsk(t *testing.T, in *Inbox, r AskRequest) int {
	t.Helper()
	id, _, err := in.Ask(r, t0)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func question(t *testing.T, in *Inbox, id int) Question {
	t.Helper()
	for _, q := range in.Snapshot().Questions {
		if q.ID == id {
			return q
		}
	}
	t.Fatalf("question %d not found", id)
	return Question{}
}

func isInvalid(err error) bool {
	var inv *InvalidError
	return errors.As(err, &inv)
}

func ids(qs []Question) []int {
	out := []int{}
	for _, q := range qs {
		out = append(out, q.ID)
	}
	return out
}

func TestOpenRefillsEmptyNextID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	must(t, os.WriteFile(path, []byte("{}"), 0o600))
	in, err := Open(path, t0)
	must(t, err)
	if id := mustAsk(t, in, request()); id != 1 {
		t.Fatalf("first question got id %d", id)
	}
}

func TestOpenRaisesNextIDAboveExistingIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	must(t, Save(path, State{NextID: 2, Questions: []Question{
		{ID: 5, State: "open", CreatedAt: t0},
		{ID: 3, State: "open", CreatedAt: t0},
	}}))
	in, err := Open(path, t0)
	must(t, err)
	if id := mustAsk(t, in, request()); id != 6 {
		t.Fatalf("new question got id %d, want 6", id)
	}
}

func TestAskAlertsOnlyWhenNothingWaitsFromThatSession(t *testing.T) {
	in, _ := openInbox(t)
	other := Address{Kind: "t3", ID: "a2"}
	ask := func(from Address, want bool) int {
		t.Helper()
		r := request()
		r.Asker = from
		id, alert, err := in.Ask(r, t0)
		must(t, err)
		if alert != want {
			t.Fatalf("question %d from %s: alert %v, want %v", id, from, alert, want)
		}
		return id
	}
	q1 := ask(asker, true)
	q2 := ask(asker, false)
	ask(other, true)
	must(t, in.Answer(q1, 1, "", 0, t0))
	q3 := ask(asker, false)
	must(t, in.Answer(q2, 1, "", 0, t0))
	must(t, in.Answer(q3, 1, "", 0, t0))
	ask(asker, true)
}

func TestAskAndCloseInALoopStopsAlerting(t *testing.T) {
	in, _ := openInbox(t)
	closed := func(id int) error { return in.CloseByAgent(id, "", t0) }
	answered := func(id int) error { return in.Answer(id, 1, "", 0, t0) }
	for _, c := range []struct {
		name, asker string
		after       time.Duration
		finish      func(id int) error
		want        int
	}{
		{"closed without an answer", "a1", 0, closed, 3},
		{"9 minutes later", "a1", 9 * time.Minute, closed, 0},
		{"another session", "a2", 9 * time.Minute, closed, 3},
		{"10 minutes after the last question", "a1", 19 * time.Minute, closed, 3},
		{"answered by the owner", "a3", 0, answered, 5},
	} {
		got := 0
		for range 5 {
			r := request()
			r.Asker.ID = c.asker
			id, alert, err := in.Ask(r, t0.Add(c.after))
			must(t, err)
			must(t, c.finish(id))
			if alert {
				got++
			}
		}
		if got != c.want {
			t.Errorf("%s: %d of 5 questions alerted, want %d", c.name, got, c.want)
		}
	}
}

func TestSilencedQuestionDoesNotHoldBackAlerts(t *testing.T) {
	in, path := openInbox(t)
	ask := func(after time.Duration, want bool) int {
		t.Helper()
		id, alert, err := in.Ask(request(), t0.Add(after))
		must(t, err)
		if alert != want {
			t.Errorf("question %d: alert %v, want %v", id, alert, want)
		}
		return id
	}
	for range 3 {
		must(t, in.CloseByAgent(ask(0, true), "", t0))
	}
	silenced := ask(0, false)
	in, err := Open(path, t0)
	must(t, err)
	alerted, held := ask(10*time.Minute, true), ask(10*time.Minute, false)

	// The reply alerts, so the question holds back later ones from then on.
	must(t, in.CloseByAgent(alerted, "", t0))
	must(t, in.CloseByAgent(held, "", t0))
	must(t, in.Answer(silenced, 0, "why?", 0, t0))
	_, err = in.Reply(silenced, "because", nil, t0)
	must(t, err)
	ask(30*time.Minute, false)
}

func TestReplyAlertsOnlyAfterOwnerText(t *testing.T) {
	in, _ := openInbox(t)
	id := mustAsk(t, in, request())
	step := 0
	reply := func(want bool) {
		t.Helper()
		step++
		alert, err := in.Reply(id, "more", nil, t0)
		must(t, err)
		if alert != want {
			t.Fatalf("reply %d: alert %v, want %v", step, alert, want)
		}
	}
	reply(false)
	must(t, in.Answer(id, 0, "why?", 0, t0))
	reply(true)
	reply(false)
	must(t, in.Later(id, t0))
	reply(false)
	must(t, in.Answer(id, 2, "", 0, t0))
	reply(true)
}

func TestWaiting(t *testing.T) {
	cases := []struct {
		name  string
		steps func(in *Inbox, id int) error
		want  bool
	}{
		{"new question", func(*Inbox, int) error { return nil }, true},
		{"after Answer", func(in *Inbox, id int) error { return in.Answer(id, 1, "", 0, t0) }, false},
		{"after Reply", func(in *Inbox, id int) error {
			if err := in.Answer(id, 0, "why?", 0, t0); err != nil {
				return err
			}
			_, err := in.Reply(id, "because", nil, t0)
			return err
		}, true},
		{"Later with the agent last", func(in *Inbox, id int) error {
			if err := in.Later(id, t0); err != nil {
				return err
			}
			_, err := in.Reply(id, "ok", nil, t0)
			return err
		}, false},
		{"closed by the agent", func(in *Inbox, id int) error { return in.CloseByAgent(id, "", t0) }, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in, _ := openInbox(t)
			id := mustAsk(t, in, request())
			must(t, c.steps(in, id))
			if got := Waiting(question(t, in, id)); got != c.want {
				t.Fatalf("Waiting %v, want %v", got, c.want)
			}
		})
	}
}

func TestOwnerMessagesDeliverToAskerAndCopy(t *testing.T) {
	t1 := t0.Add(time.Minute)
	toBoth := []Delivery{{To: asker, Status: "pending"}, {To: copyTo, Copy: true, Status: "pending"}}
	cases := []struct {
		name     string
		send     func(in *Inbox, id int) error
		want     Message
		state    string
		closedAt time.Time
	}{
		{"Answer", func(in *Inbox, id int) error { return in.Answer(id, 2, "keep it local", 0, t1) },
			Message{Author: "owner", Kind: "text", Option: 2, Text: "keep it local", At: t1, Deliveries: toBoth}, "open", time.Time{}},
		{"Answer with an option and blank text", func(in *Inbox, id int) error { return in.Answer(id, 1, " \n\t ", 0, t1) },
			Message{Author: "owner", Kind: "text", Option: 1, At: t1, Deliveries: toBoth}, "open", time.Time{}},
		{"Later", func(in *Inbox, id int) error { return in.Later(id, t1) },
			Message{Author: "owner", Kind: "later", At: t1, Deliveries: toBoth}, "later", time.Time{}},
		{"CloseByOwner", func(in *Inbox, id int) error { return in.CloseByOwner(id, "not needed", t1) },
			Message{Author: "owner", Kind: "close", Text: "not needed", At: t1, Deliveries: toBoth}, "closed", t1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in, _ := openInbox(t)
			id := mustAsk(t, in, requestWithCopy())
			must(t, c.send(in, id))
			q := question(t, in, id)
			if !reflect.DeepEqual(q.Messages, []Message{c.want}) {
				t.Fatalf("messages\n got %+v\nwant %+v", q.Messages, []Message{c.want})
			}
			if q.State != c.state || !q.ClosedAt.Equal(c.closedAt) {
				t.Fatalf("state %q closedAt %v", q.State, q.ClosedAt)
			}
		})
	}
	t.Run("no copy address", func(t *testing.T) {
		in, _ := openInbox(t)
		id := mustAsk(t, in, request())
		must(t, in.Answer(id, 1, "", 0, t1))
		got := question(t, in, id).Messages[0].Deliveries
		if !reflect.DeepEqual(got, []Delivery{{To: asker, Status: "pending"}}) {
			t.Fatalf("deliveries %+v", got)
		}
	})
}

func TestChangesOnClosedQuestionFail(t *testing.T) {
	in, _ := openInbox(t)
	id := mustAsk(t, in, request())
	t1 := t0.Add(time.Minute)
	must(t, in.CloseByAgent(id, "done here", t1))
	q := question(t, in, id)
	want := []Message{{Author: "agent", Kind: "close", Text: "done here", At: t1}}
	if q.State != "closed" || !q.ClosedAt.Equal(t1) || !reflect.DeepEqual(q.Messages, want) {
		t.Fatalf("after CloseByAgent: state %q closedAt %v messages %+v", q.State, q.ClosedAt, q.Messages)
	}
	changes := []struct {
		name string
		f    func() error
	}{
		{"Answer", func() error { return in.Answer(id, 1, "", 0, t1) }},
		{"Reply", func() error { _, err := in.Reply(id, "more", nil, t1); return err }},
		{"Later", func() error { return in.Later(id, t1) }},
		{"CloseByOwner", func() error { return in.CloseByOwner(id, "", t1) }},
		{"CloseByAgent", func() error { return in.CloseByAgent(id, "", t1) }},
	}
	for _, c := range changes {
		if err := c.f(); !errors.Is(err, ErrClosed) {
			t.Errorf("%s: %v, want ErrClosed", c.name, err)
		}
	}
	if n := len(question(t, in, id).Messages); n != 1 {
		t.Fatalf("%d messages, want 1", n)
	}
}

func TestResendAndDismissOnClosed(t *testing.T) {
	t1, t2 := t0.Add(time.Minute), t0.Add(2*time.Minute)
	in, _ := openInbox(t)

	id := mustAsk(t, in, requestWithCopy())
	must(t, in.CloseByOwner(id, "", t0))
	deliveries := func() []Delivery {
		t.Helper()
		return question(t, in, id).Messages[0].Deliveries
	}
	must(t, in.MarkDelivery(id, 0, 0, "pending", "first", t1))
	must(t, in.MarkDelivery(id, 0, 0, "failed", "Thread T1 was not found.", t2))
	must(t, in.MarkDelivery(id, 0, 1, "sent", "", t1))
	failed := Delivery{To: asker, Status: "failed", FirstTry: t1, LastTry: t2, Reason: "Thread T1 was not found."}
	if d := deliveries()[0]; !reflect.DeepEqual(d, failed) {
		t.Fatalf("after two marks: %+v", d)
	}
	must(t, in.Resend(id, 0, t2))
	if d := deliveries(); !reflect.DeepEqual(d[0], Delivery{To: asker, Status: "pending"}) || d[1].Status != "sent" {
		t.Fatalf("after Resend: %+v", d)
	}
	must(t, in.MarkDelivery(id, 0, 0, "failed", "x", t2))
	must(t, in.Dismiss(id, 0, t2))
	if d := deliveries(); d[0].Status != "dismissed" || d[1].Status != "sent" {
		t.Fatalf("after Dismiss: %+v", d)
	}

	id2 := mustAsk(t, in, requestWithCopy())
	must(t, in.Answer(id2, 1, "", 0, t0))
	must(t, in.MarkDelivery(id2, 0, 0, "failed", "x", t1))
	must(t, in.CloseByOwner(id2, "", t2))
	q := question(t, in, id2)
	var got []string
	for _, m := range q.Messages {
		for _, d := range m.Deliveries {
			got = append(got, d.Status)
		}
	}
	if want := []string{"dismissed", "pending", "pending", "pending"}; !slices.Equal(got, want) {
		t.Fatalf("statuses after CloseByOwner %v, want %v", got, want)
	}
}

func TestPendingOldestMessageFirst(t *testing.T) {
	in, _ := openInbox(t)
	q1 := mustAsk(t, in, requestWithCopy())
	q2 := mustAsk(t, in, request())
	must(t, in.Answer(q2, 1, "", 0, t0.Add(1*time.Minute)))
	must(t, in.Answer(q1, 1, "", 0, t0.Add(2*time.Minute)))
	must(t, in.CloseByOwner(q2, "", t0.Add(3*time.Minute)))
	must(t, in.MarkDelivery(q1, 0, 0, "sent", "", t0.Add(2*time.Minute)))

	var got [][3]int
	for _, p := range in.Pending() {
		got = append(got, [3]int{p.QID, p.Msg, p.Del})
		if p.Q.ID != p.QID || !reflect.DeepEqual(p.M, p.Q.Messages[p.Msg]) || !reflect.DeepEqual(p.D, p.M.Deliveries[p.Del]) {
			t.Errorf("entry %v does not match its indices", got[len(got)-1])
		}
	}
	if want := [][3]int{{q2, 0, 0}, {q1, 0, 1}, {q2, 1, 0}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("pending %v, want %v", got, want)
	}
}

func TestAskOverLimitChangesNothing(t *testing.T) {
	heb := func(n int) string { return strings.Repeat("א", n) }
	cases := []struct {
		name string
		edit func(r *AskRequest)
	}{
		{"empty title", func(r *AskRequest) { r.Title = "" }},
		{"title 201 chars", func(r *AskRequest) { r.Title = heb(201) }},
		{"title with a new line", func(r *AskRequest) { r.Title = "a\nb" }},
		{"title with a CR", func(r *AskRequest) { r.Title = "a\rb" }},
		{"title with ESC[201~", func(r *AskRequest) { r.Title = "a\x1b[201~b" }},
		{"title with ^C", func(r *AskRequest) { r.Title = "a\x03" }},
		{"title with U+2028", func(r *AskRequest) { r.Title = "a\u2028b" }},
		{"body 64 KiB + 1", func(r *AskRequest) { r.Body = strings.Repeat("a", 64<<10+1) }},
		{"body with ESC", func(r *AskRequest) { r.Body = "a\x1b[201~b" }},
		{"10 options", func(r *AskRequest) { r.Options = slices.Repeat([]string{"x"}, 10) }},
		{"an empty option", func(r *AskRequest) { r.Options = []string{"a", ""} }},
		{"an option of 201 chars", func(r *AskRequest) { r.Options = []string{"a", heb(201)} }},
		{"an option with a new line", func(r *AskRequest) { r.Options = []string{"a", "b\nc"} }},
		{"an option with ESC[13u", func(r *AskRequest) { r.Options = []string{"a", "b\x1b[13u"} }},
		{"an option with U+2029", func(r *AskRequest) { r.Options = []string{"a", "b\u2029c"} }},
		{"project 201 chars", func(r *AskRequest) { r.Project = heb(201) }},
		{"project with a new line", func(r *AskRequest) { r.Project = "p\nFAKE" }},
		{"Recommended 3 of 2", func(r *AskRequest) { r.Recommended = 3 }},
		{"Recommended -1", func(r *AskRequest) { r.Recommended = -1 }},
		{"SVG without <svg", func(r *AskRequest) { r.SVG = "<html></html>" }},
		{"an empty draft", func(r *AskRequest) { r.Draft = &DraftRequest{To: "a@b.c", Text: " \n"} }},
		{"draft to with a new line", func(r *AskRequest) { r.Draft = &DraftRequest{Text: "x", To: "a\nb"} }},
		{"draft subject 201 chars", func(r *AskRequest) { r.Draft = &DraftRequest{Text: "x", Subject: heb(201)} }},
		{"draft text 64 KiB + 1", func(r *AskRequest) { r.Draft = &DraftRequest{Text: strings.Repeat("a", 64<<10+1)} }},
		{"a draft file with no name", func(r *AskRequest) { r.Draft = &DraftRequest{Files: []Upload{{Data: []byte("x")}}} }},
		{"body with a direction character", func(r *AskRequest) { r.Body = "a\n\u202db" }},
		{"draft subject with a direction character", func(r *AskRequest) { r.Draft = &DraftRequest{Text: "x", Subject: "a\u2068b"} }},
		{"draft text with a direction character", func(r *AskRequest) { r.Draft = &DraftRequest{Text: "x\n\u2066y"} }},
		{"a draft file name that hides its type", func(r *AskRequest) { r.Draft = &DraftRequest{Files: []Upload{{Name: "x\u202efdp.command"}}} }},
		{"10 draft files", func(r *AskRequest) { r.Draft = &DraftRequest{Files: slices.Repeat([]Upload{{Name: "a"}}, 10)} }},
		{"draft files 20 MiB + 1", func(r *AskRequest) {
			r.Draft = &DraftRequest{Files: []Upload{{Name: "a", Data: make([]byte, 20<<20)}, {Name: "b", Data: []byte("x")}}}
		}},
		{"SVG 256 KiB + 1", func(r *AskRequest) { r.SVG = "<svg>" + strings.Repeat(" ", 256<<10-4) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in, _ := openInbox(t)
			r := request()
			c.edit(&r)
			if _, _, err := in.Ask(r, t0); !isInvalid(err) {
				t.Fatalf("err %v, want *InvalidError", err)
			}
			if s := in.Snapshot(); s.NextID != 1 || len(s.Questions) != 0 {
				t.Fatalf("NextID %d, %d questions", s.NextID, len(s.Questions))
			}
		})
	}
	accepted := []struct {
		name string
		edit func(r *AskRequest)
	}{
		{"at the limits", func(r *AskRequest) {
			r.Title = heb(200)
			r.Body = strings.Repeat("a", 64<<10-2) + "\n\t"
			r.Options = slices.Repeat([]string{heb(200)}, 9)
			r.Recommended = 9
			r.SVG = "<svg>" + strings.Repeat(" ", 256<<10-5)
			r.Project = heb(200)
		}},
		{"empty project", func(r *AskRequest) { r.Project = "" }},
	}
	for _, c := range accepted {
		t.Run(c.name, func(t *testing.T) {
			in, _ := openInbox(t)
			r := request()
			c.edit(&r)
			if _, _, err := in.Ask(r, t0); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRefusalNamesTheDirectionCharacter(t *testing.T) {
	in, _ := openInbox(t)
	for _, char := range "\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069\u200e\u200f\u061c" {
		r := request()
		r.Title = "a" + string(char) + "b"
		if _, _, err := in.Ask(r, t0); !isInvalid(err) || !strings.Contains(err.Error(), fmt.Sprintf("U+%04X", char)) {
			t.Errorf("err %v, want an *InvalidError that names U+%04X", err, char)
		}
	}
}

func TestDirectionCharactersFromOwnerAndDiskStay(t *testing.T) {
	const text = "a\u202eb"
	path := filepath.Join(t.TempDir(), "state.json")
	must(t, Save(path, State{Questions: []Question{{ID: 1, Title: text, Body: text, State: "open", CreatedAt: t0}}}))
	in, err := Open(path, t0)
	must(t, err)
	must(t, in.Answer(1, 0, text, 0, t0))
	must(t, in.CloseByOwner(1, text, t0))
	q := question(t, in, 1)
	if q.Title != text || q.Body != text || q.Messages[0].Text != text || q.Messages[1].Text != text {
		t.Fatalf("question %+v", q)
	}
}

func TestAnswerOptionOutOfRange(t *testing.T) {
	in, _ := openInbox(t)
	id := mustAsk(t, in, request())
	cases := []struct {
		name   string
		option int
		text   string
	}{
		{"option 3 of 2", 3, ""},
		{"option -1", -1, "x"},
		{"neither option nor text", 0, ""},
		{"no option and only spaces and new lines", 0, " \n "},
	}
	for _, c := range cases {
		if err := in.Answer(id, c.option, c.text, 0, t0); !isInvalid(err) {
			t.Errorf("%s: %v, want *InvalidError", c.name, err)
		}
	}
	if n := len(question(t, in, id).Messages); n != 0 {
		t.Fatalf("%d messages, want 0", n)
	}
}

func TestTextOutsideLimitsAddsNoMessage(t *testing.T) {
	in, _ := openInbox(t)
	id := mustAsk(t, in, request())
	text, note := strings.Repeat("a", 64<<10-2)+"\n\t", strings.Repeat("א", 1998)+"\n\t"
	changes := []struct {
		name string
		f    func() error
	}{
		{"Answer text", func() error { return in.Answer(id, 0, text+"a", 0, t0) }},
		{"Answer text with ESC[201~", func() error { return in.Answer(id, 0, "ok\x1b[201~", 0, t0) }},
		{"Reply text", func() error { _, err := in.Reply(id, text+"a", nil, t0); return err }},
		{"Reply with only spaces and new lines", func() error { _, err := in.Reply(id, " \n \n", nil, t0); return err }},
		{"Reply text with ^C", func() error { _, err := in.Reply(id, "a\x03b", nil, t0); return err }},
		{"Reply text with a direction character", func() error { _, err := in.Reply(id, "a\n\u202eb", nil, t0); return err }},
		{"Reply draft with a direction character", func() error { _, err := in.Reply(id, "v2", &DraftRequest{Text: "\u2067b"}, t0); return err }},
		{"CloseByOwner note", func() error { return in.CloseByOwner(id, note+"א", t0) }},
		{"CloseByOwner note with ESC[201~", func() error { return in.CloseByOwner(id, "a\n\x1b[201~", t0) }},
		{"CloseByAgent note", func() error { return in.CloseByAgent(id, note+"א", t0) }},
		{"CloseByAgent note with ^C", func() error { return in.CloseByAgent(id, "a\x03b", t0) }},
		{"CloseByAgent note with a direction character", func() error { return in.CloseByAgent(id, "a\u202eb", t0) }},
	}
	for _, c := range changes {
		if err := c.f(); !isInvalid(err) {
			t.Errorf("%s: %v, want *InvalidError", c.name, err)
		}
	}
	if n := len(question(t, in, id).Messages); n != 0 {
		t.Fatalf("%d messages, want 0", n)
	}
	must(t, in.Answer(id, 0, text, 0, t0))
	_, err := in.Reply(id, text, nil, t0)
	must(t, err)
	must(t, in.CloseByOwner(id, note, t0))
}

func TestMultiLineFieldsNormalizeLineEnds(t *testing.T) {
	const raw, want = "a\r\nb\rc\n", "a\nb\nc\n"
	cases := []struct {
		name string
		f    func(in *Inbox, id int) error
	}{
		{"Answer text", func(in *Inbox, id int) error { return in.Answer(id, 0, raw, 0, t0) }},
		{"Reply text", func(in *Inbox, id int) error { _, err := in.Reply(id, raw, nil, t0); return err }},
		{"CloseByOwner note", func(in *Inbox, id int) error { return in.CloseByOwner(id, raw, t0) }},
		{"CloseByAgent note", func(in *Inbox, id int) error { return in.CloseByAgent(id, raw, t0) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in, _ := openInbox(t)
			id := mustAsk(t, in, request())
			must(t, c.f(in, id))
			if got := question(t, in, id).Messages[0].Text; got != want {
				t.Fatalf("text %q, want %q", got, want)
			}
		})
	}
	t.Run("Ask body", func(t *testing.T) {
		in, _ := openInbox(t)
		r := request()
		r.Body = raw
		if got := question(t, in, mustAsk(t, in, r)).Body; got != want {
			t.Fatalf("body %q, want %q", got, want)
		}
	})
}

func TestAnswerOnLaterReopens(t *testing.T) {
	in, _ := openInbox(t)
	id := mustAsk(t, in, request())
	must(t, in.Later(id, t0))
	must(t, in.Answer(id, 1, "", 0, t0))
	if s := question(t, in, id).State; s != "open" {
		t.Fatalf("state %q, want open", s)
	}
}

func TestChangesPersistAndNotify(t *testing.T) {
	in, path := openInbox(t)
	var a, b int
	in.OnChange(func() {
		a++
		in.Snapshot()
	})
	in.OnChange(func() { b++ })
	id := mustAsk(t, in, request())
	must(t, in.Answer(id, 1, "go", 0, t0))
	if _, _, err := in.Ask(AskRequest{}, t0); err == nil {
		t.Fatal("an empty ask must fail")
	}
	if a != 2 || b != 2 {
		t.Fatalf("callbacks ran %d and %d times, want 2 and 2", a, b)
	}
	again, err := Open(path, t0)
	must(t, err)
	if got, want := again.Snapshot(), in.Snapshot(); !reflect.DeepEqual(got, want) || len(got.Questions[0].Messages) != 1 {
		t.Fatalf("reopened state\n got %+v\nwant %+v", got, want)
	}
}

func TestFailedSaveKeepsState(t *testing.T) {
	in, path := openInbox(t)
	r := request()
	r.Draft = draftRequest("v1", Upload{"a.pdf", []byte("a")})
	id := mustAsk(t, in, r)
	must(t, in.Answer(id, 1, "", 1, t0))
	before := in.Snapshot()
	calls := 0
	in.OnChange(func() { calls++ })
	dir := filepath.Dir(path)
	must(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { os.Chmod(dir, 0o700) })

	if err := in.MarkDelivery(id, 0, 0, "failed", "x", t0); err == nil {
		t.Fatal("MarkDelivery must fail when the save fails")
	}
	if err := in.Answer(id, 2, "", 1, t0); err == nil {
		t.Fatal("Answer must fail when the save fails")
	}
	if _, _, err := in.Ask(request(), t0); err == nil {
		t.Fatal("Ask must fail when the save fails")
	}
	if _, err := in.Reply(id, "shorter", draftRequest("v2"), t0); err == nil {
		t.Fatal("Reply must fail when the save fails")
	}
	if got := draftFile(t, in, id, 0); got != "a.pdf=a" {
		t.Fatalf("the kept draft's file %q", got)
	}
	if got := in.Snapshot(); !reflect.DeepEqual(got, before) || calls != 0 {
		t.Fatalf("state changed or callbacks ran (%d):\n got %+v\nwant %+v", calls, got, before)
	}
}

func TestPruneRemovesOldClosedAndSaves(t *testing.T) {
	later := t0.Add(31 * 24 * time.Hour)
	in, path := openInbox(t)
	q1 := mustAsk(t, in, request())
	q2 := mustAsk(t, in, request())
	must(t, in.CloseByAgent(q1, "", t0))
	must(t, in.Prune(later))
	if got := ids(in.Snapshot().Questions); !slices.Equal(got, []int{q2}) {
		t.Fatalf("after Prune: %v, want [%d]", got, q2)
	}
	again, err := Open(path, t0)
	must(t, err)
	if got := ids(again.Snapshot().Questions); !slices.Equal(got, []int{q2}) {
		t.Fatalf("reopened after Prune: %v, want [%d]", got, q2)
	}
	must(t, again.CloseByAgent(q2, "", t0))
	third, err := Open(path, later)
	must(t, err)
	if got := ids(third.Snapshot().Questions); len(got) != 0 {
		t.Fatalf("Open kept old closed questions %v", got)
	}
}

func TestForMatchesAskerAndCopy(t *testing.T) {
	in, _ := openInbox(t)
	other := Address{Kind: "t3", ID: "a2"}
	q1 := mustAsk(t, in, request())
	r2 := requestWithCopy()
	r2.Asker = other
	q2 := mustAsk(t, in, r2)
	q3 := mustAsk(t, in, request())
	must(t, in.Later(q2, t0))
	must(t, in.CloseByAgent(q3, "", t0))

	if got := ids(in.For(Address{Kind: "t3", ID: "a1"})); !slices.Equal(got, []int{q1}) {
		t.Errorf("For(asker of q1) = %v, want [%d]", got, q1)
	}
	if got := ids(in.For(Address{Kind: "old", ID: copyTo.ID})); !slices.Equal(got, []int{q2}) {
		t.Errorf("For(copy of q2) = %v, want [%d]", got, q2)
	}
}

func TestInboxSharesNoMemoryWithCallers(t *testing.T) {
	in, _ := openInbox(t)
	r := requestWithCopy()
	r.Draft = &DraftRequest{Files: []Upload{{Name: "a.pdf"}}}
	id := mustAsk(t, in, r)
	r.Options[0], r.CopyTo.ID = "changed", "changed"
	if q := question(t, in, id); q.Options[0] != "SQLite" || q.CopyTo.ID != copyTo.ID {
		t.Fatalf("Ask kept the caller's slice or pointer: %+v", q)
	}

	must(t, in.Answer(id, 1, "go", 1, t0))
	sub := subscription(t, "https://push.example/a")
	must(t, in.Subscribe(sub))
	s := in.Snapshot()
	sq := &s.Questions[0]
	sq.Draft.Text, sq.Draft.Files[0].Name = "x", "x"
	sq.Options[0], sq.CopyTo.ID, sq.Messages[0].Text, sq.Messages[0].Deliveries[0].Status = "x", "x", "x", "x"
	s.Subscriptions[0].Endpoint = "x"
	f := in.For(asker)
	f[0].Options[0], f[0].Messages[0].Deliveries[0].Status = "y", "y"
	p := in.Pending()
	p[0].Q.Options[0], p[0].M.Deliveries[0].Status = "z", "z"

	q := question(t, in, id)
	if q.Draft.Text != "" || q.Draft.Files[0].Name != "a.pdf" || q.Options[0] != "SQLite" || q.CopyTo.ID != copyTo.ID || q.Messages[0].Text != "go" || q.Messages[0].Deliveries[0].Status != "pending" {
		t.Fatalf("a returned value shares memory with the inbox: %+v", q)
	}
	if got := in.Snapshot().Subscriptions; len(got) != 1 || got[0] != sub {
		t.Fatalf("a snapshot shares its subscriptions with the inbox: %+v", got)
	}
}

func subscription(t *testing.T, endpoint string) Subscription {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	must(t, err)
	enc := base64.RawURLEncoding.EncodeToString
	return Subscription{Endpoint: endpoint, P256dh: enc(k.PublicKey().Bytes()), Auth: enc(make([]byte, 16))}
}

func TestSubscribe(t *testing.T) {
	in, path := openInbox(t)
	a := subscription(t, "https://push.example/a")
	b := subscription(t, "https://push.example/b")
	newA := subscription(t, a.Endpoint)
	padded := subscription(t, "https://push.example/padded")
	must(t, in.Subscribe(a))
	must(t, in.Subscribe(b))
	must(t, in.Subscribe(newA))
	must(t, in.Subscribe(Subscription{
		Endpoint: padded.Endpoint,
		P256dh:   base64.URLEncoding.EncodeToString(unb64(t, padded.P256dh)),
		Auth:     base64.URLEncoding.EncodeToString(unb64(t, padded.Auth)),
	}))
	want := []Subscription{newA, b, padded}

	enc := base64.RawURLEncoding.EncodeToString
	for _, c := range []struct {
		name string
		edit func(s *Subscription)
	}{
		{"an http endpoint", func(s *Subscription) { s.Endpoint = "http://push.example/c" }},
		{"an endpoint over 2048 characters", func(s *Subscription) { s.Endpoint = "https://push.example/" + strings.Repeat("c", 2048) }},
		{"a 64-byte p256dh", func(s *Subscription) { s.P256dh = enc(unb64(t, s.P256dh)[:64]) }},
		{"a 15-byte auth", func(s *Subscription) { s.Auth = enc(make([]byte, 15)) }},
	} {
		s := subscription(t, "https://push.example/c")
		c.edit(&s)
		if err := in.Subscribe(s); !isInvalid(err) {
			t.Errorf("%s: err %v, want an InvalidError", c.name, err)
		}
	}

	if got := in.Snapshot().Subscriptions; !slices.Equal(got, want) {
		t.Fatalf("subscriptions %+v, want %+v", got, want)
	}
	again, err := Open(path, t0)
	must(t, err)
	if got := again.Snapshot().Subscriptions; !slices.Equal(got, want) {
		t.Fatalf("reopened: subscriptions %+v, want %+v", got, want)
	}
}

func unb64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(s)
	must(t, err)
	return b
}

func TestUnknownQuestionOrMessage(t *testing.T) {
	in, _ := openInbox(t)
	id := mustAsk(t, in, request())
	must(t, in.Answer(id, 1, "", 0, t0))
	notFound := []struct {
		name string
		f    func() error
	}{
		{"Answer", func() error { return in.Answer(99, 1, "", 0, t0) }},
		{"Reply", func() error { _, err := in.Reply(99, "x", nil, t0); return err }},
		{"Later", func() error { return in.Later(99, t0) }},
		{"CloseByOwner", func() error { return in.CloseByOwner(99, "", t0) }},
		{"CloseByAgent", func() error { return in.CloseByAgent(99, "", t0) }},
		{"Resend", func() error { return in.Resend(99, 0, t0) }},
		{"Dismiss", func() error { return in.Dismiss(99, 0, t0) }},
		{"MarkDelivery", func() error { return in.MarkDelivery(99, 0, 0, "sent", "", t0) }},
	}
	for _, c := range notFound {
		if err := c.f(); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotFound", c.name, err)
		}
	}
	badIndex := []struct {
		name string
		f    func() error
	}{
		{"Resend message 1", func() error { return in.Resend(id, 1, t0) }},
		{"Dismiss message -1", func() error { return in.Dismiss(id, -1, t0) }},
		{"MarkDelivery delivery 1", func() error { return in.MarkDelivery(id, 0, 1, "sent", "", t0) }},
	}
	for _, c := range badIndex {
		if err := c.f(); !isInvalid(err) {
			t.Errorf("%s: %v, want *InvalidError", c.name, err)
		}
	}
}

func TestConcurrentChanges(t *testing.T) {
	in, _ := openInbox(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			id, _, err := in.Ask(request(), t0)
			if err != nil {
				t.Error(err)
				return
			}
			if err := in.Answer(id, 1, "", 0, t0); err != nil {
				t.Error(err)
			}
			in.Snapshot()
			in.Pending()
			in.For(asker)
		})
	}
	wg.Wait()
	s := in.Snapshot()
	if s.NextID != 9 || len(s.Questions) != 8 || len(in.Pending()) != 8 {
		t.Fatalf("NextID %d, %d questions, %d pending", s.NextID, len(s.Questions), len(in.Pending()))
	}
}
