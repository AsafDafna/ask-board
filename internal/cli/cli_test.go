package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ask-board/internal/faketool"
)

const testKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestKeyCopiesWithoutPrinting(t *testing.T) {
	keyFile := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(keyFile, []byte(testKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASK_BOARD_KEY_FILE", keyFile)
	pbcopy := faketool.Write(t, "pbcopy", []faketool.Rule{{}})
	saved := pbcopyPath
	pbcopyPath = pbcopy
	t.Cleanup(func() { pbcopyPath = saved })
	var out, errOut strings.Builder

	code := Main([]string{"key"}, &out, &errOut)

	want := "ask-board: the key is in the clipboard. Paste it into the key box on the page.\n"
	if code != 0 || out.String() != want || errOut.String() != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
	calls := faketool.Calls(t, pbcopy)
	if len(calls) != 1 || len(calls[0].Args) != 0 || calls[0].Stdin != testKey {
		t.Fatalf("pbcopy calls %+v, want one with the key alone on stdin", calls)
	}
}
