package inbox

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func draftFile(t *testing.T, in *Inbox, id, i int) string {
	t.Helper()
	name, f, err := in.OpenDraftFile(id, question(t, in, id).Draft.Files[i].ID)
	must(t, err)
	defer f.Close()
	data, err := io.ReadAll(f)
	must(t, err)
	return name + "=" + string(data)
}

func filesOnDisk(t *testing.T, path string) int {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(filepath.Dir(path), "files"))
	must(t, err)
	return len(entries)
}

func draftRequest(text string, files ...Upload) *DraftRequest {
	return &DraftRequest{To: "office@example.org", Subject: "מחירים", Text: text, Files: files}
}

func TestNewDraftReplacesTheOldOne(t *testing.T) {
	in, path := openInbox(t)
	prices, manual := Upload{"מחירים.csv", []byte("a,b")}, Upload{"manual.pdf", []byte("%PDF-1")}
	r := request()
	r.Draft = draftRequest("v1\r\n1. one", prices, manual)
	id := mustAsk(t, in, r)
	r.Draft = draftRequest("other", manual)
	other := mustAsk(t, in, r)

	d := question(t, in, id).Draft
	if d.Text != "v1\n1. one" || d.To != r.Draft.To || d.Subject != r.Draft.Subject || d.Version != 1 {
		t.Fatalf("draft %+v", d)
	}
	if got := draftFile(t, in, id, 0); got != "מחירים.csv=a,b" {
		t.Fatalf("file %q", got)
	}
	info, err := os.Stat(filepath.Join(filepath.Dir(path), "files", d.Files[0].ID))
	must(t, err)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v, want 0600", info.Mode())
	}

	_, err = in.Reply(id, "no new draft", nil, t0)
	must(t, err)
	if d := question(t, in, id).Draft; d.Version != 1 || len(d.Files) != 2 {
		t.Fatalf("a reply without a draft changed it: %+v", d)
	}

	old := d.Files[1].ID
	_, err = in.Reply(id, "shorter", draftRequest("v2"), t0)
	must(t, err)
	if d := question(t, in, id).Draft; d.Text != "v2" || d.Version != 2 || len(d.Files) != 0 {
		t.Fatalf("draft after a new version %+v", d)
	}
	if _, _, err := in.OpenDraftFile(id, old); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a file of the old version still opens: %v", err)
	}
	if got := draftFile(t, in, other, 0); got != "manual.pdf=%PDF-1" {
		t.Fatalf("the other question's file %q", got)
	}
	if n := filesOnDisk(t, path); n != 1 {
		t.Fatalf("%d files on disk, want 1", n)
	}
}

func TestDraftFilesGoWithTheirQuestion(t *testing.T) {
	in, path := openInbox(t)
	r := request()
	r.Draft = draftRequest("", Upload{"a.pdf", []byte("a")})
	id := mustAsk(t, in, r)
	must(t, in.CloseByAgent(id, "", t0))
	for _, name := range []string{strings.Repeat("ab", 32), ".state-1.tmp", "not-ours.txt"} {
		must(t, os.WriteFile(filepath.Join(filepath.Dir(path), "files", name), nil, 0o600))
	}

	again, err := Open(path, t0)
	must(t, err)
	if got := draftFile(t, again, id, 0); got != "a.pdf=a" || filesOnDisk(t, path) != 2 {
		t.Fatalf("after a restart: file %q, %d on disk, want 2", got, filesOnDisk(t, path))
	}
	must(t, again.Prune(t0.Add(31*24*time.Hour)))
	if n := filesOnDisk(t, path); n != 1 {
		t.Fatalf("%d files on disk after the prune, want 1", n)
	}
}

func TestOldDraftFilesGo(t *testing.T) {
	in, path := openInbox(t)
	ask := func(name string) int {
		r := request()
		r.Draft = draftRequest("text", Upload{name, []byte(name)})
		return mustAsk(t, in, r)
	}
	waiting, later, answered, closed := ask("waiting"), ask("later"), ask("answered"), ask("closed")
	must(t, in.Later(later, t0))
	must(t, in.Answer(answered, 1, "", 1, t0))
	must(t, in.CloseByAgent(closed, "", t0))

	must(t, in.Prune(t0.Add(6*24*time.Hour)))
	if n := filesOnDisk(t, path); n != 4 {
		t.Fatalf("%d files after 6 days, want 4", n)
	}
	must(t, in.Prune(t0.Add(8*24*time.Hour)))
	for id, want := range map[int]int{waiting: 1, later: 1, answered: 0, closed: 0} {
		if d := question(t, in, id).Draft; len(d.Files) != want || d.Text != "text" {
			t.Errorf("question %d after 8 days: draft %+v, want %d files", id, d, want)
		}
	}
	if n := filesOnDisk(t, path); n != 2 {
		t.Fatalf("%d files after 8 days, want 2", n)
	}
}
