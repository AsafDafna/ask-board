package inbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

type Address struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Session string `json:"session,omitempty"`
	Name    string `json:"name,omitempty"`
	Link    string `json:"link,omitempty"`
}

func ParseAddress(s string) (Address, error) {
	kind, id, found := strings.Cut(s, ":")
	if !found || kind != "t3" {
		return Address{}, errors.New("address must look like t3:<id>")
	}
	if id == "" || strings.HasPrefix(id, "-") || len(id) > maxID ||
		strings.ContainsFunc(id, func(r rune) bool { return notInLine(r) || unicode.IsSpace(r) }) {
		return Address{}, errors.New("address has an empty or invalid id")
	}
	return Address{Kind: kind, ID: id}, nil
}

func (a Address) String() string { return a.Kind + ":" + a.ID }

func (a Address) Same(b Address) bool { return a.Kind == b.Kind && a.ID == b.ID }

type Delivery struct {
	To       Address   `json:"to"`
	Copy     bool      `json:"copy"`
	Status   string    `json:"status"`
	FirstTry time.Time `json:"firstTry,omitzero"`
	LastTry  time.Time `json:"lastTry,omitzero"`
	Reason   string    `json:"reason,omitempty"`
}

type Message struct {
	Author     string     `json:"author"`
	Kind       string     `json:"kind"`
	Option     int        `json:"option,omitempty"`
	Text       string     `json:"text,omitempty"`
	At         time.Time  `json:"at"`
	Deliveries []Delivery `json:"deliveries,omitempty"`
}

type File struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Size int    `json:"size"`
}

type Draft struct {
	To      string `json:"to,omitempty"`
	Subject string `json:"subject,omitempty"`
	Text    string `json:"text,omitempty"`
	Files   []File `json:"files,omitempty"`
	Version int    `json:"version"`
}

type Question struct {
	ID          int       `json:"id"`
	Title       string    `json:"title"`
	Body        string    `json:"body"`
	Draft       *Draft    `json:"draft,omitempty"`
	Options     []string  `json:"options,omitempty"`
	Recommended int       `json:"recommended,omitempty"`
	SVG         string    `json:"svg,omitempty"`
	Project     string    `json:"project"`
	Asker       Address   `json:"asker"`
	CopyTo      *Address  `json:"copyTo,omitempty"`
	State       string    `json:"state"`
	CreatedAt   time.Time `json:"createdAt"`
	ClosedAt    time.Time `json:"closedAt,omitzero"`
	Messages    []Message `json:"messages,omitempty"`
	Silenced    bool      `json:"silenced,omitempty"`
}

type Subscription struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
}

type State struct {
	NextID        int            `json:"nextId"`
	Questions     []Question     `json:"questions"`
	Subscriptions []Subscription `json:"subscriptions,omitempty"`
}

func Load(path string) (State, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return State{NextID: 1}, nil
	}
	if err != nil {
		return State{}, err
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return State{}, fmt.Errorf("state file %s does not parse: %w", path, err)
	}
	return s, nil
}

func Save(path string, s State) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, data)
}

func writeFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	fail := func(err error) error {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		return fail(err)
	}
	if _, err := f.Write(data); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func (s *State) Prune(now time.Time) {
	cutoff := now.Add(-30 * 24 * time.Hour)
	kept := s.Questions[:0]
	for _, q := range s.Questions {
		if q.State == "closed" && q.ClosedAt.Before(cutoff) {
			continue
		}
		q.dropOldFiles(now)
		kept = append(kept, q)
	}
	s.Questions = kept
}
