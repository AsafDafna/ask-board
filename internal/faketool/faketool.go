package faketool

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type Rule struct {
	Args   []string // matches a call whose leading arguments are exactly these
	Stdout string
	Exit   int
}

type Call struct {
	Args  []string
	Stdin string
}

func Write(t *testing.T, name string, rules []Rule) (path string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), name)
	logDir := path + ".calls"
	if err := os.Mkdir(logDir, 0o700); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	fmt.Fprintf(&b, "log=%s\n", quote(logDir))
	b.WriteString(`n=0
while ! mkdir "$log/$n" 2>/dev/null; do [ -d "$log" ] || exit 99; n=$((n+1)); done
: > "$log/$n/args"
[ "$#" -eq 0 ] || printf '%s\000' "$@" > "$log/$n/args"
cat > "$log/$n/stdin"
`)
	for _, r := range rules {
		cond := []string{fmt.Sprintf(`[ "$#" -ge %d ]`, len(r.Args))}
		for i, a := range r.Args {
			cond = append(cond, fmt.Sprintf(`[ "${%d}" = %s ]`, i+1, quote(a)))
		}
		fmt.Fprintf(&b, "if %s; then printf '%%s' %s; exit %d; fi\n", strings.Join(cond, " && "), quote(r.Stdout), r.Exit)
	}
	b.WriteString(`printf 'Thread %s was not found.\n' "$3"` + "\nexit 1\n")
	if err := os.WriteFile(path, []byte(b.String()), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func Calls(t *testing.T, path string) []Call {
	t.Helper()
	var calls []Call
	for n := 0; ; n++ {
		dir := filepath.Join(path+".calls", strconv.Itoa(n))
		args, err := os.ReadFile(filepath.Join(dir, "args"))
		if errors.Is(err, fs.ErrNotExist) {
			return calls
		}
		if err != nil {
			t.Fatal(err)
		}
		stdin, err := os.ReadFile(filepath.Join(dir, "stdin"))
		if err != nil {
			t.Fatal(err)
		}
		c := Call{Stdin: string(stdin)}
		if len(args) > 0 {
			c.Args = strings.Split(strings.TrimSuffix(string(args), "\x00"), "\x00")
		}
		calls = append(calls, c)
	}
}

// ShortDir is for a socket file: a path in t.TempDir can be longer than macOS allows for one.
func ShortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ai")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
