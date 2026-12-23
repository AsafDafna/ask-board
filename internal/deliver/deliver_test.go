package deliver

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"ask-board/internal/faketool"
	"ask-board/internal/inbox"
)

var (
	t0      = time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	t3Addr  = inbox.Address{Kind: "t3", ID: "T1"}
	oldAddr = inbox.Address{Kind: "old", ID: "p1", Session: "s1"}
	t3Send  = []string{"thread", "send", "T1", "-"}
	t3OK    = []faketool.Rule{{Args: t3Send, Stdout: "Queued.\n"}}
	t3Gone  = []faketool.Rule{{Args: t3Send, Stdout: "Thread T1 was not found.\n", Exit: 1}}
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func openInbox(t *testing.T) (*inbox.Inbox, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.json")
	must(t, inbox.Save(path, inbox.State{NextID: 12}))
	in, err := inbox.Open(path, t0)
	must(t, err)
	return in, path
}

func ask(t *testing.T, in *inbox.Inbox, asker inbox.Address) int {
	t.Helper()
	id, _, err := in.Ask(inbox.AskRequest{
		Title: "Which database for the cache?", Body: "body", Options: []string{"SQLite", "Redis"}, Project: "p", Asker: asker,
	}, t0)
	must(t, err)
	return id
}

func config(t *testing.T, t3 []faketool.Rule) (Config, string) {
	t3Path := faketool.Write(t, "t3", t3)
	return Config{T3Path: t3Path, RetryInterval: time.Minute, RetryWindow: 30 * time.Minute, Owner: "Dana"}, t3Path
}

func delivery(t *testing.T, in *inbox.Inbox, id, msg int) inbox.Delivery {
	t.Helper()
	for _, q := range in.Snapshot().Questions {
		if q.ID == id {
			return q.Messages[msg].Deliveries[0]
		}
	}
	t.Fatalf("question %d not found", id)
	return inbox.Delivery{}
}

func checkCalls(t *testing.T, path string, want []faketool.Call) {
	t.Helper()
	if got := faketool.Calls(t, path); !reflect.DeepEqual(got, want) {
		t.Errorf("calls:\n%q\nwant:\n%q", got, want)
	}
}

func TestDeliverIsByteExact(t *testing.T) {
	const answer = "\"$(touch x)\" 'q' `id`\nעברית"
	const want = "[ask-board] Dana answered your question 12 \"Which database for the cache?\":\n\"$(touch x)\" 'q' `id`\nעברית\n" +
		"Continue your current work. When you have acted on this answer, call close_question with number 12. Call reply_on_question only if you need more."
	in, _ := openInbox(t)
	id := ask(t, in, t3Addr)
	must(t, in.Answer(id, 0, answer, 0, t0))
	c, t3 := config(t, t3OK)
	New(in, c).Pass(t0)
	checkCalls(t, t3, []faketool.Call{{Args: t3Send, Stdin: want}})
	if d := delivery(t, in, id, 0); d.Status != "sent" {
		t.Errorf("status %q, want sent", d.Status)
	}
}

func TestDeliverOldKindFailsAtOnce(t *testing.T) {
	in, _ := openInbox(t)
	id := ask(t, in, oldAddr)
	must(t, in.Answer(id, 1, "", 0, t0))
	c, t3 := config(t, t3OK)
	New(in, c).Pass(t0)
	if d := delivery(t, in, id, 0); d.Status != "failed" || d.Reason != "old is no longer supported" {
		t.Errorf("delivery %+v, want failed with the no-longer-supported reason", d)
	}
	if n := len(faketool.Calls(t, t3)); n != 0 {
		t.Errorf("%d calls to t3, want none", n)
	}
}

func TestDeliverRetriesThenFails(t *testing.T) {
	in, _ := openInbox(t)
	id := ask(t, in, t3Addr)
	must(t, in.Answer(id, 1, "", 0, t0))
	c, t3 := config(t, t3Gone)
	d := New(in, c)

	d.Pass(t0)
	want := inbox.Delivery{To: t3Addr, Status: "pending", FirstTry: t0, LastTry: t0, Reason: "Thread T1 was not found."}
	if got := delivery(t, in, id, 0); !reflect.DeepEqual(got, want) {
		t.Fatalf("after the first try: %+v, want %+v", got, want)
	}
	d.Pass(t0.Add(30 * time.Second))
	if n := len(faketool.Calls(t, t3)); n != 1 {
		t.Fatalf("%d calls before a minute passed, want 1", n)
	}
	for i := 1; i <= 30; i++ {
		if got := delivery(t, in, id, 0); got.Status != "pending" {
			t.Fatalf("status %q before the try at minute %d, want pending", got.Status, i)
		}
		d.Pass(t0.Add(time.Duration(i) * time.Minute))
	}
	if got := delivery(t, in, id, 0); got.Status != "failed" || got.Reason != "Thread T1 was not found." {
		t.Errorf("after 30 minutes: %+v, want failed with the t3 reason", got)
	}
	if n := len(faketool.Calls(t, t3)); n != 31 {
		t.Errorf("%d calls, want 31", n)
	}
}

func TestDeliverResumesAfterRestart(t *testing.T) {
	in, path := openInbox(t)
	id := ask(t, in, t3Addr)
	must(t, in.Answer(id, 1, "", 0, t0))
	c, t3 := config(t, t3Gone)
	New(in, c).Pass(t0)

	restart := t0.Add(31 * time.Minute)
	restarted, err := inbox.Open(path, restart)
	must(t, err)
	New(restarted, c).Pass(restart)
	if got := delivery(t, restarted, id, 0); got.Status != "failed" || got.Reason != "Thread T1 was not found." {
		t.Errorf("after the restart: %+v, want failed", got)
	}
	if n := len(faketool.Calls(t, t3)); n != 2 {
		t.Errorf("%d calls, want 1 before and 1 after the restart", n)
	}
}

func TestUnsavedStatusSendsOnce(t *testing.T) {
	readOnly := func(t *testing.T, path string) (writable func()) {
		dir := filepath.Dir(path)
		must(t, os.Chmod(dir, 0o500))
		t.Cleanup(func() { os.Chmod(dir, 0o700) })
		return func() { must(t, os.Chmod(dir, 0o700)) }
	}
	minute := func(i int) time.Time { return t0.Add(time.Duration(i) * time.Minute) }

	t.Run("sent", func(t *testing.T) {
		in, path := openInbox(t)
		id := ask(t, in, t3Addr)
		must(t, in.Answer(id, 1, "", 0, t0))
		must(t, in.Answer(id, 2, "", 0, t0))
		c, t3 := config(t, t3OK)
		d := New(in, c)
		writable := readOnly(t, path)
		for i := range 5 {
			d.Pass(minute(i))
		}
		if n := len(faketool.Calls(t, t3)); n != 1 {
			t.Fatalf("%d sends while the status could not be saved, want 1", n)
		}
		writable()
		d.Pass(minute(5))
		if n := len(faketool.Calls(t, t3)); n != 2 {
			t.Fatalf("%d sends after the save works again, want 2", n)
		}
		if a, b := delivery(t, in, id, 0), delivery(t, in, id, 1); a.Status != "sent" || !a.LastTry.Equal(t0) || b.Status != "sent" {
			t.Fatalf("deliveries %+v and %+v, want the first sent at its first try and the second sent", a, b)
		}
	})
	t.Run("retry window", func(t *testing.T) {
		in, path := openInbox(t)
		id := ask(t, in, t3Addr)
		must(t, in.Answer(id, 1, "", 0, t0))
		c, t3 := config(t, t3Gone)
		d := New(in, c)
		writable := readOnly(t, path)
		for i := range 36 {
			d.Pass(minute(i))
		}
		if n := len(faketool.Calls(t, t3)); n != 31 {
			t.Fatalf("%d sends in 35 minutes, want 31: the window closes at minute 30", n)
		}
		writable()
		d.Pass(minute(36))
		if got := delivery(t, in, id, 0); got.Status != "failed" || got.Reason != "Thread T1 was not found." || len(faketool.Calls(t, t3)) != 31 {
			t.Fatalf("after the save works again: %+v, want failed with no new send", got)
		}
	})
}

func TestDeliverKeepsOrderPerAddress(t *testing.T) {
	in, _ := openInbox(t)
	id := ask(t, in, t3Addr)
	must(t, in.Answer(id, 1, "", 0, t0))
	must(t, in.Answer(id, 2, "", 0, t0))
	c, t3 := config(t, t3Gone)
	d := New(in, c)
	d.Pass(t0)
	d.Pass(t0.Add(10 * time.Second))
	checkCalls(t, t3, []faketool.Call{{Args: t3Send,
		Stdin: "[ask-board] Dana answered your question 12 \"Which database for the cache?\":\nOption 1: SQLite.\n" +
			"Continue your current work. When you have acted on this answer, call close_question with number 12. Call reply_on_question only if you need more."}})
	if got := delivery(t, in, id, 1); got.Status != "pending" || !got.LastTry.IsZero() {
		t.Errorf("second answer %+v, want pending and never tried", got)
	}
}

func TestDeliverCloseMessage(t *testing.T) {
	in, _ := openInbox(t)
	id := ask(t, in, t3Addr)
	must(t, in.CloseByOwner(id, "", t0))
	c, t3 := config(t, t3OK)
	New(in, c).Pass(t0)
	checkCalls(t, t3, []faketool.Call{{Args: t3Send,
		Stdin: "[ask-board] Dana closed your question 12 \"Which database for the cache?\". No answer will come. Continue your current work."}})
	if got := delivery(t, in, id, 0); got.Status != "sent" {
		t.Errorf("status %q, want sent", got.Status)
	}
}

func TestRunSendsOnChangeAndStops(t *testing.T) {
	in, _ := openInbox(t)
	id := ask(t, in, t3Addr)
	must(t, in.Answer(id, 1, "", 0, t0))
	c, _ := config(t, t3OK)
	c.RetryInterval = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		New(in, c).Run(ctx)
		close(done)
	}()

	waitSent(t, in, id, 0)
	must(t, in.Answer(id, 2, "", 0, t0))
	waitSent(t, in, id, 1)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

func waitSent(t *testing.T, in *inbox.Inbox, id, msg int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for delivery(t, in, id, msg).Status != "sent" {
		if time.Now().After(deadline) {
			t.Fatalf("message %d was not sent", msg)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
