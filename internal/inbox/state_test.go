package inbox

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestLoadMissingFileStartsFresh(t *testing.T) {
	s, err := Load(filepath.Join(t.TempDir(), "none", "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if s.NextID != 1 || len(s.Questions) != 0 {
		t.Fatalf("got NextID=%d questions=%d", s.NextID, len(s.Questions))
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "state.json")
	at := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	copyTo := Address{Kind: "old", ID: "p1", Session: "s1", Name: "tab"}
	want := State{NextID: 2, Questions: []Question{{
		ID: 1, Title: "t", Body: "b", Options: []string{"x", "y"}, Recommended: 2,
		SVG: "<svg/>", Project: "p", Asker: Address{Kind: "t3", ID: "a1", Name: "thread"},
		CopyTo: &copyTo, State: "open", CreatedAt: at,
		Messages: []Message{
			{Author: "agent", Kind: "text", Text: "hi", At: at},
			{Author: "owner", Kind: "text", Option: 1, Text: "go", At: at, Deliveries: []Delivery{
				{To: Address{Kind: "t3", ID: "a1"}, Status: "failed", FirstTry: at, LastTry: at, Reason: "Thread a1 was not found."},
				{To: copyTo, Copy: true, Status: "sent", FirstTry: at, LastTry: at},
			}},
		},
	}}}
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip differs:\n got %+v\nwant %+v", got, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v", info.Mode().Perm())
	}
	dir, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if dir.Mode().Perm() != 0o700 {
		t.Fatalf("folder mode %v", dir.Mode().Perm())
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("temporary file left behind: %v", entries)
	}
	opened, err := Open(path, at)
	if err != nil {
		t.Fatalf("a state file with an address of an old kind does not open: %v", err)
	}
	if got := opened.Snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("opened state differs:\n got %+v\nwant %+v", got, want)
	}
}

func TestOpenBadJSONFailsAndKeepsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path, time.Now()); err == nil {
		t.Fatal("expected an error")
	}
	b, _ := os.ReadFile(path)
	if string(b) != "{not json" {
		t.Fatalf("file changed: %q", b)
	}
}

func TestPruneKeepsRecentClosed(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	s := State{Questions: []Question{
		{ID: 1, State: "closed", ClosedAt: now.Add(-31 * day)},
		{ID: 2, State: "closed", ClosedAt: now.Add(-29 * day)},
		{ID: 3, State: "open", CreatedAt: now.Add(-60 * day)},
	}}
	s.Prune(now)
	var ids []int
	for _, q := range s.Questions {
		ids = append(ids, q.ID)
	}
	if !reflect.DeepEqual(ids, []int{2, 3}) {
		t.Fatalf("kept %v", ids)
	}
}

func TestParseAddress(t *testing.T) {
	ok := []struct{ in, kind, id string }{
		{"t3:abc", "t3", "abc"},
		{"t3:mcp:00000000-0000-4000-8000-000000000001", "t3", "mcp:00000000-0000-4000-8000-000000000001"},
		{"t3:" + strings.Repeat("a", 200), "t3", strings.Repeat("a", 200)},
	}
	for _, c := range ok {
		a, err := ParseAddress(c.in)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if a.Kind != c.kind || a.ID != c.id || a.String() != c.in {
			t.Errorf("%q: got %+v, string %q", c.in, a, a.String())
		}
	}
	refused := []string{
		"", "t3:", "slack:x", "t3", "t3:--help",
		"t3:lead\nFAKE LOG LINE", "t3:p 1", "t3:a\tb", "t3:a\x1b[201~", "t3:p\u2028", "t3:a\u00a0b",
		"t3:" + strings.Repeat("a", 201),
	}
	for _, in := range refused {
		if _, err := ParseAddress(in); err == nil {
			t.Errorf("%q: expected an error", in)
		}
	}
}

func TestParseAddressOldKindRefused(t *testing.T) {
	if _, err := ParseAddress("old:p1"); err == nil || err.Error() != "address must look like t3:<id>" {
		t.Fatalf("got %v, want the t3-only error", err)
	}
}

func TestAddressSameIgnoresSessionAndName(t *testing.T) {
	a := Address{Kind: "old", ID: "p1", Session: "s1", Name: "x"}
	if !a.Same(Address{Kind: "old", ID: "p1"}) {
		t.Error("same kind and id must match")
	}
	if a.Same(Address{Kind: "t3", ID: "p1"}) || a.Same(Address{Kind: "old", ID: "p2"}) {
		t.Error("different kind or id must not match")
	}
}
