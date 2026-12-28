package idle

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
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

// Since returns how long ago the last input was. HIDIdleTime does not count sleep,
// so input from before the last wake counts as endlessly long ago.
func Since(ioregPath, sysctlPath string) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	now := time.Now()
	out, err := exec.CommandContext(ctx, ioregPath, "-c", "IOHIDSystem", "-d", "4").Output()
	if err != nil {
		return 0, fmt.Errorf("ioreg: %w", err)
	}
	idle, err := Parse(out)
	if err != nil {
		return 0, err
	}
	out, err = exec.CommandContext(ctx, sysctlPath, "-n", "kern.waketime").Output()
	if err != nil {
		return 0, fmt.Errorf("sysctl: %w", err)
	}
	var sec, usec int64
	if _, err := fmt.Sscanf(string(out), "{ sec = %d, usec = %d }", &sec, &usec); err != nil {
		return 0, fmt.Errorf("sysctl kern.waketime %q: %w", out, err)
	}
	if now.Add(-idle).Before(time.UnixMicro(sec*1e6 + usec)) {
		return math.MaxInt64, nil
	}
	return idle, nil
}
