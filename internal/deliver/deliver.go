package deliver

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os/exec"
	"slices"
	"strings"
	"time"

	"ask-board/internal/inbox"
)

type Config struct {
	T3Path        string
	RetryInterval time.Duration
	RetryWindow   time.Duration
	Owner         string
}

type Deliverer struct {
	in *inbox.Inbox
	c  Config
	// unsaved holds finished sends whose status did not save, so they are not sent again;
	// firstTry holds the first try of retried sends whose status did not save, so the window still closes.
	unsaved  map[slot]mark
	firstTry map[slot]time.Time
}

type slot struct{ qid, msg, del int }

type mark struct {
	to             inbox.Address
	status, reason string
	at             time.Time
}

func New(in *inbox.Inbox, c Config) *Deliverer {
	return &Deliverer{in: in, c: c, unsaved: map[slot]mark{}, firstTry: map[slot]time.Time{}}
}

var errUnsupported = errors.New("is no longer supported")

func (d *Deliverer) Run(ctx context.Context) {
	wake := make(chan struct{}, 1)
	d.in.OnChange(func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	timer := time.NewTimer(d.c.RetryInterval)
	defer timer.Stop()
	for {
		d.Pass(time.Now())
		// Armed after the pass, so a timed pass never comes before LastTry + RetryInterval.
		timer.Reset(d.c.RetryInterval)
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-timer.C:
		}
	}
}

func (d *Deliverer) Pass(now time.Time) {
	var busy []inbox.Address
	for k, m := range d.unsaved {
		if err := d.save(k, m); err == nil || errors.Is(err, inbox.ErrNotFound) {
			delete(d.unsaved, k)
		} else {
			busy = append(busy, m.to)
		}
	}
	for _, p := range d.in.Pending() {
		to := p.D.To
		if slices.ContainsFunc(busy, to.Same) {
			continue
		}
		if !p.D.LastTry.IsZero() && now.Sub(p.D.LastTry) < d.c.RetryInterval {
			busy = append(busy, to)
			continue
		}
		k := slot{p.QID, p.Msg, p.Del}
		first := cmp.Or(d.firstTry[k], p.D.FirstTry, now)
		m := mark{to: to, at: now}
		m.status, m.reason = d.try(p, first, now)
		log.Printf("delivery: question %d message %d to %s: %s", p.QID, p.Msg, to, m.status)
		err := d.save(k, m)
		if m.status == "pending" {
			busy = append(busy, to)
			if err != nil {
				d.firstTry[k] = first
			}
			continue
		}
		delete(d.firstTry, k)
		if err != nil {
			busy = append(busy, to)
			d.unsaved[k] = m
		}
	}
}

func (d *Deliverer) save(k slot, m mark) error {
	err := d.in.MarkDelivery(k.qid, k.msg, k.del, m.status, m.reason, m.at)
	if err != nil {
		log.Printf("delivery: question %d message %d to %s: saving the status failed: %v", k.qid, k.msg, m.to, err)
	}
	return err
}

func (d *Deliverer) try(p inbox.Pending, first, now time.Time) (status, reason string) {
	err := d.send(p.D.To, Text(p.Q, p.M, p.D.Copy, d.c.Owner))
	if err == nil {
		return "sent", ""
	}
	if errors.Is(err, errUnsupported) || now.Sub(first) >= d.c.RetryWindow {
		return "failed", err.Error()
	}
	return "pending", err.Error()
}

func (d *Deliverer) send(to inbox.Address, text string) error {
	if to.Kind != "t3" {
		return fmt.Errorf("%s %w", to.Kind, errUnsupported)
	}
	return run(d.c.T3Path, strings.NewReader(text), "thread", "send", to.ID, "-")
}

func run(path string, stdin io.Reader, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Stdin = stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// Without it, a child process that keeps the pipes open would hold Wait past the timeout.
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 0 {
		return nil
	}
	if ctx.Err() != nil {
		return errors.New("no answer in 30 seconds")
	}
	return errors.New(failure(stdout.String(), stderr.String(), err))
}

func failure(stdout, stderr string, err error) string {
	lines := []string{lastLine(stdout), lastLine(stderr)}
	for _, l := range lines {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(l), &e) == nil && e.Error.Message != "" {
			return e.Error.Message
		}
	}
	for _, l := range lines {
		if l != "" {
			return l
		}
	}
	return err.Error()
}

func lastLine(s string) string {
	lines := strings.Split(s, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return ""
}
