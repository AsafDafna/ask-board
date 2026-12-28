package idle

import (
	"fmt"
	"math"
	"testing"
	"time"

	"ask-board/internal/faketool"
)

func TestParseIdle(t *testing.T) {
	out := []byte(`+-o Root  <class IORegistryEntry, id 0x100000100, retain 28>
  +-o IOResources  <class IOResources, id 0x100000117, registered, matched, active, busy 0 (0 ms), retain 81>
    | |   "HIDIdleTime" = 5123456789
    | |   "HIDIdleTime" = 9000000000
`)
	got, err := Parse(out)
	if want := 5123456789 * time.Nanosecond; err != nil || got != want {
		t.Fatalf("Parse: %v, %v; want %v", got, err, want)
	}

	if got, err := Parse([]byte("+-o Root  <class IORegistryEntry>\n")); err == nil {
		t.Fatalf("Parse without HIDIdleTime: %v, want an error", got)
	}
}

func TestSinceLeavesOutInputBeforeTheLastWake(t *testing.T) {
	const idle = 15 * time.Second
	wake := func(ago time.Duration) string {
		return fmt.Sprintf("{ sec = %d, usec = 123456 } Fri Jan  2 03:04:05 2026\n", time.Now().Add(-ago).Unix())
	}
	ioreg := faketool.Write(t, "ioreg", []faketool.Rule{{Stdout: fmt.Sprintf(`"HIDIdleTime" = %d`, idle)}})
	for _, c := range []struct {
		name, waketime string
		exit           int
		want           time.Duration
		fails          bool
	}{
		{"input after the wake", wake(time.Minute), 0, idle, false},
		{"input before the wake", wake(10 * time.Second), 0, math.MaxInt64, false},
		{"never slept", "{ sec = 0, usec = 0 } Thu Jan  1 00:00:00 1970\n", 0, idle, false},
		{"no wake time", "", 0, 0, true},
		{"a failed sysctl", wake(time.Minute), 1, 0, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			sysctl := faketool.Write(t, "sysctl", []faketool.Rule{{Args: []string{"-n", "kern.waketime"}, Stdout: c.waketime, Exit: c.exit}})
			if got, err := Since(ioreg, sysctl); got != c.want || (err != nil) != c.fails {
				t.Fatalf("Since: %v, %v; want %v, an error: %v", got, err, c.want, c.fails)
			}
		})
	}
}
