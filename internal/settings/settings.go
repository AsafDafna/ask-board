package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

type Settings struct {
	TailscaleHost string `json:"tailscaleHost"`
	Login         string `json:"login"`
	OwnerName     string `json:"ownerName"`
	T3Path        string `json:"t3Path"`
	TailscalePath string `json:"tailscalePath"`
}

// Mac is what one Mac needs to send its alerts to another.
type Mac struct {
	Address string `json:"address"`
	Key     string `json:"key"`
}

func LoadMac(path string) (Mac, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Mac{}, err
	}
	var m Mac
	if err := json.Unmarshal(data, &m); err != nil {
		return Mac{}, fmt.Errorf("%s: %w", path, err)
	}
	u, err := url.Parse(m.Address)
	if err != nil || u.Host == "" || m.Address != "https://"+u.Host || m.Key == "" {
		return Mac{}, fmt.Errorf("%s needs an address such as https://mac.example.ts.net:8445 and a key", path)
	}
	return m, nil
}

func Load(path string) (Settings, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Settings{}, fmt.Errorf("%s is missing: run setup from the ask-board repo folder", path)
	}
	if err != nil {
		return Settings{}, err
	}
	var s Settings
	if err := json.Unmarshal(data, &s); err != nil {
		return Settings{}, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

func Save(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".settings-*.tmp")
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

func Detect(tailscalePath string, httpsPort int) (host, login, ownerName string, err error) {
	out, err := exec.Command(tailscalePath, "status", "--json").Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			err = fmt.Errorf("%v: %s", err, strings.TrimSpace(string(exitErr.Stderr)))
		}
		return "", "", "", fmt.Errorf("read Tailscale status: %w", err)
	}
	var status struct {
		Self struct {
			DNSName string
			UserID  int64
		}
		User map[string]struct{ LoginName, DisplayName string }
	}
	if err := json.Unmarshal(out, &status); err != nil {
		return "", "", "", fmt.Errorf("read Tailscale status: %w", err)
	}
	if status.Self.DNSName == "" {
		return "", "", "", errors.New("this Mac is not signed in to Tailscale: sign in, then run setup from the ask-board repo folder again")
	}
	user := status.User[strconv.FormatInt(status.Self.UserID, 10)]
	if user.LoginName == "" {
		return "", "", "", errors.New("Tailscale lists no user for this Mac: sign in to Tailscale, then run setup from the ask-board repo folder again")
	}
	ownerName, _, _ = strings.Cut(user.LoginName, "@")
	if words := strings.Fields(user.DisplayName); len(words) > 0 {
		ownerName = words[0]
	}
	host = strings.TrimSuffix(status.Self.DNSName, ".") + ":" + strconv.Itoa(httpsPort)
	return host, user.LoginName, ownerName, nil
}

// MacFirstName reads the Mac account's full name, because Tailscale display
// names are often one joined word such as "JaneDoe".
func MacFirstName(idPath string) string {
	out, err := exec.Command(idPath, "-F").Output()
	if err != nil {
		return ""
	}
	words := strings.Fields(string(out))
	if len(words) == 0 {
		return ""
	}
	r := []rune(words[0])
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

func FindTool(candidates ...string) (string, error) {
	var tried []string
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if fi, err := os.Stat(c); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 {
			return c, nil
		}
		tried = append(tried, c)
	}
	return "", fmt.Errorf("no executable file at %s", strings.Join(tried, ", "))
}
