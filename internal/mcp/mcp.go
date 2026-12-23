package mcp

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"ask-board/internal/key"
	"ask-board/internal/socket"
)

type Config struct {
	Socket, KeyPath, PageURL string
	Getenv                   func(string) string
	Dir                      string
}

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolResult struct {
	Content []textContent `json:"content"`
	IsError bool          `json:"isError"`
}

type textContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type server struct {
	c    Config
	http *http.Client
}

func Serve(ctx context.Context, in io.Reader, out io.Writer, c Config) error {
	s := server{c: c, http: socket.Client(c.Socket, 15*time.Second)}
	r := bufio.NewReaderSize(in, 1<<20)
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	for {
		line, err := r.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			if resp := s.handle(ctx, line); resp != nil {
				if err := enc.Encode(resp); err != nil {
					return err
				}
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

var handlers = map[string]func(*server, context.Context, json.RawMessage) (string, error){
	"ask_owner":         (*server).ask,
	"reply_on_question": (*server).reply,
	"close_question":    (*server).close,
	"list_my_questions": (*server).list,
}

func (s *server) handle(ctx context.Context, line []byte) *response {
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		return &response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "parse error"}}
	}
	if req.ID == nil {
		return nil
	}
	resp := &response{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(req.Params, &p)
		resp.Result = map[string]any{
			"protocolVersion": p.ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]string{"name": "ask-board", "version": "2"},
			"instructions":    instructions,
		}
	case "ping":
		resp.Result = struct{}{}
	case "tools/list":
		resp.Result = map[string]any{"tools": tools}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			resp.Error = &rpcError{-32602, "invalid params"}
			break
		}
		call, ok := handlers[p.Name]
		if !ok {
			resp.Error = &rpcError{-32602, "unknown tool: " + p.Name}
			break
		}
		text, err := call(s, ctx, p.Arguments)
		if err != nil {
			text = err.Error()
		}
		resp.Result = toolResult{Content: []textContent{{"text", text}}, IsError: err != nil}
	default:
		resp.Error = &rpcError{-32601, "method not found: " + req.Method}
	}
	return resp
}

const maxFiles = 20 << 20 // bytes; the server refuses more (inbox.MaxDraftFiles)

type draftArgs struct {
	To      string   `json:"to"`
	Subject string   `json:"subject"`
	Text    string   `json:"text"`
	Files   []string `json:"files"`
}

type draftBody struct {
	To      string       `json:"to"`
	Subject string       `json:"subject"`
	Text    string       `json:"text"`
	Files   []uploadBody `json:"files"`
}

type uploadBody struct {
	Name string `json:"name"`
	Data []byte `json:"data"`
}

// load reads the files here, not in the server: macOS can refuse a launch agent folders such as Downloads.
func (a *draftArgs) load() (*draftBody, error) {
	if a == nil {
		return nil, nil
	}
	b := &draftBody{To: a.To, Subject: a.Subject, Text: a.Text, Files: []uploadBody{}}
	left := int64(maxFiles)
	for _, path := range a.Files {
		if !filepath.IsAbs(path) {
			return nil, fmt.Errorf(relativePath, path)
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("cannot read a draft file: %v", err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf(notAFile, path)
		}
		if left -= info.Size(); left < 0 {
			return nil, errors.New(filesTooBig)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("cannot read a draft file: %v", err)
		}
		b.Files = append(b.Files, uploadBody{filepath.Base(path), data})
	}
	return b, nil
}

func (s *server) ask(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		Title       string     `json:"title"`
		Body        string     `json:"body"`
		Draft       *draftArgs `json:"draft"`
		Options     []string   `json:"options"`
		Recommended int        `json:"recommended"`
		ImageSVG    string     `json:"image_svg"`
		CopyTo      string     `json:"copy_to"`
		Session     string     `json:"session"`
		Project     string     `json:"project"`
	}
	if err := arguments(raw, &a); err != nil {
		return "", err
	}
	session, proj := a.Session, a.Project
	if id := s.c.Getenv("T3CODE_THREAD_ID"); id != "" {
		session, proj = id, project(s.c.Dir)
	}
	if session == "" {
		return "", errors.New(noSession)
	}
	draft, err := a.Draft.load()
	if err != nil {
		return "", err
	}
	b := struct {
		Title       string     `json:"title"`
		Body        string     `json:"body"`
		Draft       *draftBody `json:"draft,omitempty"`
		Options     []string   `json:"options"`
		Recommended int        `json:"recommended"`
		SVG         string     `json:"svg"`
		Project     string     `json:"project"`
		Asker       string     `json:"asker"`
		CopyTo      string     `json:"copyTo"`
	}{a.Title, a.Body, draft, a.Options, a.Recommended, a.ImageSVG, proj, "t3:" + session, ""}
	if a.CopyTo != "" {
		b.CopyTo = "t3:" + a.CopyTo
	}
	var res struct {
		ID int `json:"id"`
	}
	if err := s.call(ctx, http.MethodPost, "/api/agent/ask", b, &res); err != nil {
		return "", err
	}
	return fmt.Sprintf(askResult, res.ID, s.c.PageURL), nil
}

func (s *server) reply(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		Number int        `json:"number"`
		Text   string     `json:"text"`
		Draft  *draftArgs `json:"draft"`
	}
	if err := arguments(raw, &a); err != nil {
		return "", err
	}
	draft, err := a.Draft.load()
	if err != nil {
		return "", err
	}
	b := struct {
		Text  string     `json:"text"`
		Draft *draftBody `json:"draft,omitempty"`
	}{a.Text, draft}
	path := fmt.Sprintf("/api/agent/questions/%d/reply", a.Number)
	if err := s.call(ctx, http.MethodPost, path, b, nil); err != nil {
		return "", err
	}
	return fmt.Sprintf(replyResult, a.Number), nil
}

func (s *server) close(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		Number int    `json:"number"`
		Note   string `json:"note"`
	}
	if err := arguments(raw, &a); err != nil {
		return "", err
	}
	path := fmt.Sprintf("/api/agent/questions/%d/close", a.Number)
	if err := s.call(ctx, http.MethodPost, path, map[string]string{"note": a.Note}, nil); err != nil {
		return "", err
	}
	return fmt.Sprintf(closeResult, a.Number), nil
}

func (s *server) list(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct {
		Session string `json:"session"`
	}
	if err := arguments(raw, &a); err != nil {
		return "", err
	}
	session := cmp.Or(s.c.Getenv("T3CODE_THREAD_ID"), a.Session)
	if session == "" {
		return "", errors.New(noSession)
	}
	var items []struct {
		ID                 int
		Title, State, Role string
		Waiting            bool
		Latest             *struct{ Author, Text string }
	}
	if err := s.call(ctx, http.MethodGet, "/api/agent/list?address="+url.QueryEscape("t3:"+session), nil, &items); err != nil {
		return "", err
	}
	if len(items) == 0 {
		return emptyList, nil
	}
	var b strings.Builder
	for _, it := range items {
		state := "answered"
		switch {
		case it.State == "later":
			state = "later"
		case it.Waiting:
			state = "waiting"
		}
		fmt.Fprintf(&b, "%d  %s  %s  %s\n", it.ID, state, it.Role, it.Title)
		if it.Latest != nil {
			fmt.Fprintf(&b, "    latest: %s:", it.Latest.Author)
			switch text := strings.TrimRight(it.Latest.Text, "\n"); {
			case text == "":
				b.WriteString("\n")
			case !strings.Contains(text, "\n"):
				b.WriteString(" " + text + "\n")
			default:
				b.WriteString("\n    " + strings.ReplaceAll(text, "\n", "\n    ") + "\n")
			}
		}
	}
	return b.String(), nil
}

func arguments(raw json.RawMessage, v any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("invalid arguments: %v", err)
	}
	return nil
}

func project(dir string) string {
	cmd := exec.Command("git", "rev-parse", "--path-format=absolute", "--git-common-dir")
	cmd.Dir = dir
	out, err := cmd.Output()
	if common := strings.TrimSuffix(string(out), "\n"); err == nil && common != "" {
		if strings.HasSuffix(common, "/.git") {
			return filepath.Base(filepath.Dir(common))
		}
		return strings.TrimSuffix(filepath.Base(common), ".git")
	}
	return filepath.Base(dir)
}

func (s *server) call(ctx context.Context, method, path string, in, out any) error {
	k, err := key.Read(s.c.KeyPath)
	if err != nil {
		return fmt.Errorf(noKey, err)
	}
	var body io.Reader
	if in != nil {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		// The server caps bodies; escaping each < and > in an SVG would multiply its size.
		enc.SetEscapeHTML(false)
		if err := enc.Encode(in); err != nil {
			return err
		}
		body = &buf
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+socket.Host+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+k)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return errors.New(notRunning)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return errors.New(notRunning)
	}
	if resp.StatusCode != http.StatusOK {
		var e struct{ Error string }
		if json.Unmarshal(data, &e) != nil || e.Error == "" {
			return fmt.Errorf(badStatus, resp.StatusCode)
		}
		return errors.New(e.Error)
	}
	if out != nil && json.Unmarshal(data, out) != nil {
		return errors.New(badAnswer)
	}
	return nil
}
