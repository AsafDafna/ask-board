package idle

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"time"
)

func Parse(ioregOutput []byte) (time.Duration, error) {
	for line := range bytes.Lines(ioregOutput) {
		_, value, found := bytes.Cut(line, []byte(`"HIDIdleTime" = `))
		if !found {
			continue
		}
		value = bytes.TrimSpace(value)
		ns, err := strconv.ParseInt(string(value), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("ioreg HIDIdleTime %q is not a number", value)
		}
		return time.Duration(ns), nil
	}
	return 0, errors.New("ioreg output has no HIDIdleTime")
}

func Since(ioregPath string) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, ioregPath, "-c", "IOHIDSystem", "-d", "4").Output()
	if err != nil {
		return 0, fmt.Errorf("ioreg: %w", err)
	}
	return Parse(out)
}
