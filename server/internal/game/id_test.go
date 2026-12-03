package game

import (
	"testing"
	"time"
)

func TestGameIDIsATimeOrderedUUIDv7(t *testing.T) {
	t0 := time.UnixMilli(1_790_000_000_000)
	a, b := NewGameID(t0), NewGameID(t0.Add(time.Millisecond))
	if a.String() >= b.String() {
		t.Fatalf("%s does not sort before the later %s", a, b)
	}
	if a[6]>>4 != 7 || a[8]>>6 != 0b10 {
		t.Fatalf("%s: version %d, variant bits %b", a, a[6]>>4, a[8]>>6)
	}
	back, err := ParseGameID(a.String())
	if err != nil || back != a {
		t.Fatalf("ParseGameID(%s) = %s, %v", a, back, err)
	}
	for _, bad := range []string{"", "not-a-uuid", a.String()[1:], "zz93a0c0-1234-7abc-8def-0123456789ab"} {
		if _, err := ParseGameID(bad); err == nil {
			t.Errorf("ParseGameID(%q) accepted", bad)
		}
	}
}
