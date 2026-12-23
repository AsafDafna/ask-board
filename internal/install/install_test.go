package install

import (
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"ask-board/internal/faketool"
	"ask-board/internal/settings"
)

const helperInfo = "<plist>helper Info.plist</plist>\n"

// One fake behind named wrappers keeps one ordered call log across tools; rules in first win over the defaults.
// The home folder starts empty, so a test sees what Setup creates.
func newConfig(t *testing.T, first ...faketool.Rule) (Config, string) {
	t.Helper()
	fake := faketool.Write(t, "tool", append(first,
		faketool.Rule{Args: []string{"go", "build"}},
		faketool.Rule{Args: []string{"tailscale", "status", "--json"}, Stdout: `{"Self":{"DNSName":"mac.tail1.ts.net.","UserID":7},"User":{"7":{"LoginName":"dana@github","DisplayName":"DanaLevi"}}}`},
		faketool.Rule{Args: []string{"id", "-F"}, Stdout: "dana levi\n"},
		faketool.Rule{Args: []string{"sips"}},
		faketool.Rule{Args: []string{"swiftc"}},
		faketool.Rule{Args: []string{"codesign"}},
		faketool.Rule{Args: []string{"launchctl", "bootout"}, Stdout: "Boot-out failed: 3: No such process\n", Exit: 3},
		faketool.Rule{Args: []string{"launchctl", "print"}, Stdout: "Bad request.\n", Exit: 113},
		faketool.Rule{Args: []string{"launchctl", "bootstrap"}},
		faketool.Rule{Args: []string{"tailscale", "serve"}},
	))
	tools := t.TempDir()
	wrap := func(name string) string {
		path := filepath.Join(tools, name)
		script := "#!/bin/sh\nexec '" + fake + "' " + name + " \"$@\"\n"
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	repo := t.TempDir()
	for name, content := range map[string]string{
		"go.mod":              "module ask-board\n",
		"helper/main.swift":   "import AppKit\n",
		"helper/Info.plist":   helperInfo,
		"web/static/icon.png": "png",
	} {
		path := filepath.Join(repo, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sock := filepath.Join(faketool.ShortDir(t), "agent.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	home := t.TempDir()
	return Config{
		Repo:                repo,
		Binary:              filepath.Join(home, ".local", "bin", "ask-board"),
		KeyPath:             filepath.Join(home, "Library", "Application Support", "ask-board", "key"),
		Label:               "local.ask-board",
		HelperLabel:         "local.ask-board.alerts",
		PlistPath:           filepath.Join(home, "Library", "LaunchAgents", "local.ask-board.plist"),
		HelperPlistPath:     filepath.Join(home, "Library", "LaunchAgents", "local.ask-board.alerts.plist"),
		LogPath:             filepath.Join(home, "Library", "Logs", "ask-board.log"),
		HelperApp:           filepath.Join(home, "Applications", "Ask Board.app"),
		TailscaleCandidates: []string{wrap("tailscale")},
		T3Candidates:        []string{wrap("t3")},
		GoPath:              wrap("go"),
		SwiftcPath:          wrap("swiftc"),
		SipsPath:            wrap("sips"),
		CodesignPath:        wrap("codesign"),
		IDPath:              wrap("id"),
		LaunchctlPath:       wrap("launchctl"),
		HTTPSPort:           8445,
		Socket:              sock,
		BackendAddr:         "127.0.0.1:8721",
		UID:                 501,
		ReloadWait:          time.Second,
		StartWait:           time.Second,
	}, fake
}

// runConfig is the state Setup hands to Run: folders made, Tailscale found and read.
func runConfig(t *testing.T, first ...faketool.Rule) (Config, string) {
	t.Helper()
	c, fake := newConfig(t, first...)
	if err := os.MkdirAll(filepath.Dir(c.PlistPath), 0o755); err != nil {
		t.Fatal(err)
	}
	c.TailscalePath = c.TailscaleCandidates[0]
	c.PageURL = "https://mac.tail1.ts.net:8445/"
	return c, fake
}

func readPlist(t *testing.T, path string) map[string]any {
	t.Helper()
	if out, err := exec.Command("/usr/bin/plutil", "-lint", path).CombinedOutput(); err != nil {
		t.Fatalf("plutil -lint: %v: %s", err, out)
	}
	out, err := exec.Command("/usr/bin/plutil", "-convert", "json", "-o", "-", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestInstallWritesValidPlist(t *testing.T) {
	c, _ := runConfig(t)
	c.Binary = "/Users/test/a&b <c>/ask-board"
	if err := Run(c, io.Discard); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"Label":             "local.ask-board",
		"ProgramArguments":  []any{c.Binary, "serve"},
		"RunAtLoad":         true,
		"KeepAlive":         true,
		"StandardOutPath":   c.LogPath,
		"StandardErrorPath": c.LogPath,
	}
	if got := readPlist(t, c.PlistPath); !reflect.DeepEqual(got, want) {
		t.Errorf("plist:\n%v\nwant:\n%v", got, want)
	}
}

func TestHelperPlist(t *testing.T) {
	c, _ := runConfig(t)
	if err := Run(c, io.Discard); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"Label": "local.ask-board.alerts",
		"ProgramArguments": []any{
			filepath.Join(c.HelperApp, "Contents", "MacOS", "ask-board-alerts"),
			"--socket", c.Socket,
			"--key-file", c.KeyPath,
		},
		"RunAtLoad":         true,
		"KeepAlive":         true,
		"StandardOutPath":   c.LogPath,
		"StandardErrorPath": c.LogPath,
	}
	if got := readPlist(t, c.HelperPlistPath); !reflect.DeepEqual(got, want) {
		t.Errorf("plist:\n%v\nwant:\n%v", got, want)
	}
}

func TestInstallCallsInOrder(t *testing.T) {
	c, fake := runConfig(t)
	if err := Run(c, io.Discard); err != nil {
		t.Fatal(err)
	}
	want := []faketool.Call{
		{Args: []string{"launchctl", "bootout", "gui/501/local.ask-board.alerts"}},
		{Args: []string{"launchctl", "print", "gui/501/local.ask-board.alerts"}},
		{Args: []string{"tailscale", "serve", "--https=8445", "off"}},
		{Args: []string{"launchctl", "bootout", "gui/501/local.ask-board"}},
		{Args: []string{"launchctl", "print", "gui/501/local.ask-board"}},
		{Args: []string{"launchctl", "bootstrap", "gui/501", c.PlistPath}},
		{Args: []string{"tailscale", "serve", "--bg", "--https=8445", "http://127.0.0.1:8721"}},
		{Args: []string{"launchctl", "bootstrap", "gui/501", c.HelperPlistPath}},
	}
	if got := faketool.Calls(t, fake); !reflect.DeepEqual(got, want) {
		t.Errorf("calls:\n%q\nwant:\n%q", got, want)
	}
}

func TestRunPrintsSettingAndKeyStep(t *testing.T) {
	c, _ := runConfig(t)
	c.Binary = "/Users/test/.local/bin/ask-board"
	c.KeyPath = "/Users/test/Library/Application Support/ask-board/key"
	var out strings.Builder
	if err := Run(c, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "https://mac.tail1.ts.net:8445/") {
		t.Errorf("output has no page address:\n%s", out.String())
	}
	lines := strings.Split(out.String(), "\n")
	for _, want := range []string{
		`{"name":"ask-board","command":"/Users/test/.local/bin/ask-board","args":["mcp","--data","/Users/test/Library/Application Support/ask-board"]}`,
		"When you need the owner's decision and they are not in a live chat with you (background work runs, or they gave you a task and left), ask with the ask-board ask_owner tool and keep working. When a task leaves a choice to them, do not make it for them. In a live chat, ask in the chat, except for a text that they review before it goes out: that goes to the page as a draft.",
		"Next: run ~/.local/bin/ask-board key, then paste the key into the page in your side panel.",
	} {
		if !slices.Contains(lines, want) {
			t.Errorf("output has no line %q:\n%s", want, out.String())
		}
	}
}

func TestInstallWaitsForOldService(t *testing.T) {
	c, fake := runConfig(t, faketool.Rule{Args: []string{"launchctl", "print"}, Stdout: "gui/501/local.ask-board = {\n\tstate = running\n}\n"})
	var out strings.Builder
	err := Run(c, &out)
	if err == nil {
		t.Fatal("want an error while the old service still runs")
	}
	if !strings.Contains(out.String(), "can be off until setup finishes") {
		t.Errorf("output does not say what can be off:\n%s", out.String())
	}
	polls := 0
	for _, call := range faketool.Calls(t, fake) {
		switch call.Args[1] {
		case "print":
			polls++
		case "bootstrap", "serve":
			t.Errorf("called %q while the old service still runs", call.Args)
		}
	}
	if polls < 2 {
		t.Errorf("print called %d times, want it polled", polls)
	}
}

func TestInstallStopsWhenBootstrapFails(t *testing.T) {
	c, fake := runConfig(t, faketool.Rule{Args: []string{"launchctl", "bootstrap"}, Stdout: "Bootstrap failed: 5: Input/output error\n", Exit: 5})
	err := Run(c, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "bootstrap") {
		t.Fatalf("err = %v, want one that names bootstrap", err)
	}
	checkPageStaysOff(t, fake)
}

func TestInstallKeepsTheRuleOffWhenTheServerDoesNotStart(t *testing.T) {
	c, fake := runConfig(t)
	c.Socket += ".none"
	err := Run(c, io.Discard)
	if err == nil || !strings.Contains(err.Error(), c.LogPath) {
		t.Fatalf("err = %v, want one that names %s", err, c.LogPath)
	}
	checkPageStaysOff(t, fake)
}

func checkPageStaysOff(t *testing.T, fake string) {
	t.Helper()
	for _, call := range faketool.Calls(t, fake) {
		if slices.Contains(call.Args, "--bg") {
			t.Errorf("turned the page on after a failure: %q", call.Args)
		}
	}
}

func TestInstallWithoutAnOldRule(t *testing.T) {
	c, _ := runConfig(t, faketool.Rule{
		Args:   []string{"tailscale", "serve", "--https=8445", "off"},
		Stdout: "error: failed to remove web serve: handler does not exist\ntry `tailscale serve --help` for usage info\n",
		Exit:   1,
	})
	if err := Run(c, io.Discard); err != nil {
		t.Fatal(err)
	}
}

func TestInstallStopsWhenTheRuleStaysOn(t *testing.T) {
	c, fake := runConfig(t, faketool.Rule{
		Args:   []string{"tailscale", "serve", "--https=8445", "off"},
		Stdout: "error: failed to connect to local tailscaled\n",
		Exit:   1,
	})
	if err := Run(c, io.Discard); err == nil {
		t.Error("want an error when the page cannot be turned off")
	}
	for _, call := range faketool.Calls(t, fake) {
		if slices.Contains(call.Args, "gui/501/local.ask-board") {
			t.Errorf("touched the server while the page is on: %q", call.Args)
		}
	}
}

func TestSetupOutsideRepo(t *testing.T) {
	c, fake := newConfig(t)
	if err := os.Remove(filepath.Join(c.Repo, "helper", "main.swift")); err != nil {
		t.Fatal(err)
	}
	err := Setup(c, io.Discard)
	if err == nil || err.Error() != "run setup from the ask-board repo folder" {
		t.Fatalf("err = %v, want the repo folder error", err)
	}
	if calls := faketool.Calls(t, fake); len(calls) > 0 {
		t.Errorf("ran tools outside the repo: %q", calls)
	}
}

func TestSetupStopsFirstOnALongSocketPath(t *testing.T) {
	c, fake := newConfig(t)
	c.Socket = "/" + strings.Repeat("a", 103)
	err := Setup(c, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "too long for a socket file") {
		t.Errorf("err = %v, want the long path error", err)
	}
	if calls := faketool.Calls(t, fake); len(calls) > 0 {
		t.Errorf("ran tools before the path check: %q", calls)
	}
	if _, err := os.Stat(filepath.Dir(c.Binary)); err == nil {
		t.Error("made folders before the path check")
	}
}

func TestSetupBuildsAndSavesSettings(t *testing.T) {
	c, fake := newConfig(t)
	var out strings.Builder
	if err := Setup(c, &out); err != nil {
		t.Fatal(err)
	}

	contents := filepath.Join(c.HelperApp, "Contents")
	want := []faketool.Call{
		{Args: []string{"tailscale", "status", "--json"}},
		{Args: []string{"id", "-F"}},
		{Args: []string{"sips", "-z", "256", "256", "-s", "format", "icns", filepath.Join(c.Repo, "web", "static", "icon.png"), "--out", filepath.Join(contents, "Resources", "AppIcon.icns")}},
		{Args: []string{"swiftc", "-O", "-swift-version", "6", "-o", filepath.Join(contents, "MacOS", "ask-board-alerts"), filepath.Join(c.Repo, "helper", "main.swift"), filepath.Join(c.Repo, "helper", "stream.swift")}},
		{Args: []string{"codesign", "--force", "--sign", "-", c.HelperApp}},
		{Args: []string{"go", "build", "-C", c.Repo, "-o", c.Binary, "./cmd/ask-board"}},
	}
	calls := faketool.Calls(t, fake)
	if len(calls) <= len(want) || !reflect.DeepEqual(calls[:len(want)], want) || calls[len(want)].Args[0] != "launchctl" {
		t.Errorf("calls:\n%q\nwant them to start with:\n%q\nthen launchctl", calls, want)
	}

	data := filepath.Dir(c.KeyPath)
	got, err := settings.Load(filepath.Join(data, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	wantSettings := settings.Settings{
		TailscaleHost: "mac.tail1.ts.net:8445",
		Login:         "dana@github",
		OwnerName:     "Dana",
		T3Path:        c.T3Candidates[0],
		TailscalePath: c.TailscaleCandidates[0],
	}
	if got != wantSettings {
		t.Errorf("settings %+v, want %+v", got, wantSettings)
	}
	entries, err := os.ReadDir(data)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if !reflect.DeepEqual(names, []string{"settings.json"}) {
		t.Errorf("data folder holds %q, want only settings.json", names)
	}

	if info, err := os.ReadFile(filepath.Join(contents, "Info.plist")); err != nil || string(info) != helperInfo {
		t.Errorf("app Info.plist = %q, %v; want the repo's helper/Info.plist", info, err)
	}
	for _, dir := range []string{filepath.Dir(c.Binary), filepath.Dir(c.LogPath)} {
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			t.Errorf("folder %s not made: %v", dir, err)
		}
	}
	if !strings.Contains(out.String(), "https://mac.tail1.ts.net:8445/") {
		t.Errorf("output has no page address from Tailscale:\n%s", out.String())
	}
}
