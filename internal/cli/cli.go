package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"ask-board/internal/key"
)

var pbcopyPath = "/usr/bin/pbcopy"

func Main(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || args[0] != "key" {
		fmt.Fprintln(stderr, "usage: ask-board key")
		return 2
	}
	if err := copyKey(); err != nil {
		fmt.Fprintln(stderr, "ask-board: "+err.Error())
		return 1
	}
	fmt.Fprintln(stdout, "ask-board: the key is in the clipboard. Paste it into the key box on the page.")
	return 0
}

func copyKey() error {
	k, err := readKey()
	if err != nil {
		return err
	}
	cmd := exec.Command(pbcopyPath)
	cmd.Stdin = strings.NewReader(k)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("pbcopy failed: %v", err)
	}
	return nil
}

func readKey() (string, error) {
	path := os.Getenv("ASK_BOARD_KEY_FILE")
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("cannot read the key: %v", err)
		}
		path = filepath.Join(home, "Library", "Application Support", "ask-board", "key")
	}
	k, err := key.Read(path)
	if err != nil {
		return "", fmt.Errorf("cannot read the key: %v", err)
	}
	return k, nil
}
