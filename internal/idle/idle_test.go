package idle

import (
	"testing"
	"time"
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
