package install

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"ask-board/internal/settings"
	"ask-board/internal/socket"
)

const codexLine = "When you need the owner's decision and they are not in a live chat with you (background work runs, or they gave you a task and left), ask with the ask-board ask_owner tool and keep working. When a task leaves a choice to them, do not make it for them. In a live chat, ask in the chat, except for a text that they review before it goes out: that goes to the page as a draft."

type Config struct {
	Repo                                       string
	Binary                                     string
	KeyPath                                    string
	Label, HelperLabel                         string
	PlistPath, HelperPlistPath                 string
	LogPath                                    string
	HelperApp                                  string
	PageURL                                    string
	TailscaleCandidates, T3Candidates          []string
	GoPath, SwiftcPath, SipsPath, CodesignPath string
	IDPath, LaunchctlPath, TailscalePath       string
	HTTPSPort                                  int
	Socket, BackendAddr                        string
	UID                                        int
	ReloadWait, StartWait                      time.Duration
}

func Setup(c Config, stdout io.Writer) error {
	for _, name := range []string{"go.mod", filepath.Join("helper", "main.swift")} {
		if _, err := os.Stat(filepath.Join(c.Repo, name)); err != nil {
			return errors.New("run setup from the ask-board repo folder")
		}
	}
	if err := socket.CheckPath(c.Socket); err != nil {
		return err
	}
	for _, path := range []string{c.Binary, c.PlistPath, c.HelperPlistPath, c.LogPath, c.HelperApp} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
	}
	s, err := detect(c)
	if err != nil {
		return err
	}
	if err := settings.Save(filepath.Join(filepath.Dir(c.KeyPath), "settings.json"), s); err != nil {
		return err
	}
	if err := buildHelper(c); err != nil {
		return fmt.Errorf("build %s: %w", c.HelperApp, err)
	}
	// The installed tool goes last, so a failed build leaves the old one in place.
	if err := run(c.GoPath, "build", "-C", c.Repo, "-o", c.Binary, "./cmd/ask-board"); err != nil {
		return err
	}
	c.TailscalePath, c.PageURL = s.TailscalePath, "https://"+s.TailscaleHost+"/"
	return Run(c, stdout)
}

func detect(c Config) (settings.Settings, error) {
	tailscale, err := settings.FindTool(c.TailscaleCandidates...)
	if err != nil {
		return settings.Settings{}, fmt.Errorf("find tailscale: %w", err)
	}
	t3, err := settings.FindTool(c.T3Candidates...)
	if err != nil {
		return settings.Settings{}, fmt.Errorf("find t3: %w", err)
	}
	host, login, owner, err := settings.Detect(tailscale, c.HTTPSPort)
	if err != nil {
		return settings.Settings{}, err
	}
	if name := settings.MacFirstName(c.IDPath); name != "" {
		owner = name
	}
	return settings.Settings{TailscaleHost: host, Login: login, OwnerName: owner, T3Path: t3, TailscalePath: tailscale}, nil
}

func buildHelper(c Config) error {
	contents := filepath.Join(c.HelperApp, "Contents")
	for _, dir := range []string{"MacOS", "Resources"} {
		if err := os.MkdirAll(filepath.Join(contents, dir), 0o755); err != nil {
			return err
		}
	}
	info, err := os.ReadFile(filepath.Join(c.Repo, "helper", "Info.plist"))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), info, 0o644); err != nil {
		return err
	}
	// Without --out, sips converts the repo's icon.png in place.
	icon := filepath.Join(contents, "Resources", "AppIcon.icns")
	if err := run(c.SipsPath, "-z", "256", "256", "-s", "format", "icns", filepath.Join(c.Repo, "web", "static", "icon.png"), "--out", icon); err != nil {
		return err
	}
	if err := run(c.SwiftcPath, "-O", "-swift-version", "6", "-o", helperExecutable(c), filepath.Join(c.Repo, "helper", "main.swift"), filepath.Join(c.Repo, "helper", "stream.swift")); err != nil {
		return err
	}
	return run(c.CodesignPath, "--force", "--sign", "-", c.HelperApp)
}

func helperExecutable(c Config) string {
	return filepath.Join(c.HelperApp, "Contents", "MacOS", "ask-board-alerts")
}

func Run(c Config, stdout io.Writer) error {
	for path, content := range map[string][]byte{
		c.PlistPath:       plist(c.Label, c.LogPath, c.Binary, "serve"),
		c.HelperPlistPath: plist(c.HelperLabel, c.LogPath, helperExecutable(c), "--socket", c.Socket, "--key-file", c.KeyPath),
	} {
		if err := os.WriteFile(path, content, 0o644); err != nil {
			return err
		}
	}
	fmt.Fprintln(stdout, "The page, the Mac alerts and new questions can be off until setup finishes. If it stops early, run it again.")
	if err := stop(c, c.HelperLabel); err != nil {
		return err
	}
	// The page is off while the server is down: another program could take its port and get the key from a visit.
	err := run(c.TailscalePath, "serve", fmt.Sprintf("--https=%d", c.HTTPSPort), "off")
	if err != nil && !strings.Contains(err.Error(), "handler does not exist") {
		return err
	}
	if err := restartServer(c); err != nil {
		return err
	}
	// The helper starts last, so one that fails does not keep the page off.
	if err := start(c, c.HelperPlistPath); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Page (Mac and iPhone):", c.PageURL)
	fmt.Fprintln(stdout, "T3 tool setting, for the session to add with T3's tool:")
	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false)
	err = enc.Encode(struct {
		Name    string   `json:"name"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}{"ask-board", c.Binary, []string{"mcp", "--data", filepath.Dir(c.KeyPath)}})
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Codex line, for the session to add to ~/.codex/AGENTS.md after the owner's yes:")
	fmt.Fprintln(stdout, codexLine)
	fmt.Fprintln(stdout, "Next: run ~/.local/bin/ask-board key, then paste the key into the page in your side panel.")
	return nil
}

// restartServer turns the page on only when the server holds the page's port again.
func restartServer(c Config) error {
	if err := stop(c, c.Label); err != nil {
		return err
	}
	if err := start(c, c.PlistPath); err != nil {
		return err
	}
	deadline := time.Now().Add(c.StartWait)
	conn, err := net.Dial("unix", c.Socket)
	for ; err != nil; conn, err = net.Dial("unix", c.Socket) {
		if time.Now().After(deadline) {
			return fmt.Errorf("the server does not answer after %s (%v); its log is %s", c.StartWait, err, c.LogPath)
		}
		time.Sleep(250 * time.Millisecond)
	}
	conn.Close()
	return run(c.TailscalePath, "serve", "--bg", fmt.Sprintf("--https=%d", c.HTTPSPort), "http://"+c.BackendAddr)
}

func stop(c Config, label string) error {
	service := fmt.Sprintf("gui/%d/%s", c.UID, label)
	exec.Command(c.LaunchctlPath, "bootout", service).Run()
	// bootout returns before a slow job stops, and a bootstrap then fails with error 5.
	deadline := time.Now().Add(c.ReloadWait)
	for exec.Command(c.LaunchctlPath, "print", service).Run() == nil {
		if time.Now().After(deadline) {
			return fmt.Errorf("launchctl: %s still runs %s after bootout; run setup again", label, c.ReloadWait)
		}
		time.Sleep(250 * time.Millisecond)
	}
	return nil
}

func start(c Config, plistPath string) error {
	return run(c.LaunchctlPath, "bootstrap", fmt.Sprintf("gui/%d", c.UID), plistPath)
}

const plistTemplate = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
%s	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>StandardOutPath</key>
	<string>%s</string>
	<key>StandardErrorPath</key>
	<string>%s</string>
</dict>
</plist>
`

func plist(label, logPath string, args ...string) []byte {
	var lines strings.Builder
	for _, a := range args {
		fmt.Fprintf(&lines, "\t\t<string>%s</string>\n", escape(a))
	}
	return fmt.Appendf(nil, plistTemplate, escape(label), lines.String(), escape(logPath), escape(logPath))
}

func escape(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

func run(path string, args ...string) error {
	out, err := exec.Command(path, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", filepath.Base(path), args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}
