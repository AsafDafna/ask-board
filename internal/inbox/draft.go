package inbox

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxDraftFiles = 20 << 20 // bytes, all files of one draft together
	maxFiles      = 9
	maxRecipients = 1000
)

type DraftRequest struct {
	To, Subject, Text string
	Files             []Upload
}

type Upload struct {
	Name string
	Data []byte
}

func (d *DraftRequest) check() error {
	if d == nil {
		return nil
	}
	if strings.TrimSpace(d.Text) == "" && len(d.Files) == 0 {
		return invalid("a draft needs text or a file")
	}
	if utf8.RuneCountInString(d.To) > maxRecipients {
		return invalid("draft to is over %d characters", maxRecipients)
	}
	if err := checkOneLine("draft to", d.To); err != nil {
		return err
	}
	if utf8.RuneCountInString(d.Subject) > maxLine {
		return invalid("draft subject is over %d characters", maxLine)
	}
	if err := checkOneLine("draft subject", d.Subject); err != nil {
		return err
	}
	if err := checkText(newLines(d.Text)); err != nil {
		return err
	}
	if err := checkDirection("draft text", d.Text); err != nil {
		return err
	}
	if len(d.Files) > maxFiles {
		return invalid("at most %d files", maxFiles)
	}
	total := 0
	for _, f := range d.Files {
		if err := checkLine("file name", f.Name); err != nil {
			return err
		}
		total += len(f.Data)
	}
	if total > MaxDraftFiles {
		return invalid("the files are over %d MB together", MaxDraftFiles>>20)
	}
	return nil
}

// saveDraft runs inside change, before the state is saved, so a saved question never names a missing file.
func (in *Inbox) saveDraft(r *DraftRequest, version int) (*Draft, error) {
	if r == nil {
		return nil, nil
	}
	d := &Draft{To: r.To, Subject: r.Subject, Text: newLines(r.Text), Version: version}
	for _, f := range r.Files {
		sum := sha256.Sum256(f.Data)
		id := hex.EncodeToString(sum[:])
		if err := writeFile(filepath.Join(in.filesDir(), id), f.Data); err != nil {
			return nil, err
		}
		d.Files = append(d.Files, File{ID: id, Name: f.Name, Size: len(f.Data)})
	}
	return d, nil
}

func (in *Inbox) OpenDraftFile(qid int, fileID string) (name string, f *os.File, err error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	q := in.state.find(qid)
	if q == nil || q.Draft == nil {
		return "", nil, ErrNotFound
	}
	i := slices.IndexFunc(q.Draft.Files, func(f File) bool { return f.ID == fileID })
	if i < 0 {
		return "", nil, ErrNotFound
	}
	f, err = os.Open(filepath.Join(in.filesDir(), fileID))
	return q.Draft.Files[i].Name, f, err
}

// Draft files can hold a client's data, so they go a week after the last word on an answered or closed question.
func (q *Question) dropOldFiles(now time.Time) {
	if q.Draft == nil || q.State == "later" || Waiting(*q) {
		return
	}
	if q.Messages[len(q.Messages)-1].At.Before(now.Add(-7 * 24 * time.Hour)) {
		d := *q.Draft
		d.Files = nil
		q.Draft = &d
	}
}

func (in *Inbox) filesDir() string { return filepath.Join(filepath.Dir(in.path), "files") }

func (s State) fileIDs() []string {
	var ids []string
	for _, q := range s.Questions {
		if q.Draft != nil {
			for _, f := range q.Draft.Files {
				ids = append(ids, f.ID)
			}
		}
	}
	return ids
}

// A file that cannot be removed stays until the next start, so it does not fail the change.
func (in *Inbox) removeUnused(ids []string, s State) {
	used := s.fileIDs()
	for _, id := range ids {
		if slices.Contains(used, id) {
			continue
		}
		if err := os.Remove(filepath.Join(in.filesDir(), id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("removing an unused draft file: %v", err)
		}
	}
}

// sweepFiles removes what a crash or a failed save left behind.
func (in *Inbox) sweepFiles() {
	entries, err := os.ReadDir(in.filesDir())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("reading the draft files folder: %v", err)
	}
	var names []string
	for _, e := range entries {
		sum, err := hex.DecodeString(e.Name())
		if err == nil && len(sum) == sha256.Size || strings.HasPrefix(e.Name(), ".state-") {
			names = append(names, e.Name())
		}
	}
	in.removeUnused(names, in.state)
}
