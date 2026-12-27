package diagnostics

import (
	"testing"
	"time"
)

func TestFixedGate(t *testing.T) {
	var g gate
	now := time.Now()
	if g.allow("invalid", now) {
		t.Fatal("invalid origin accepted")
	}
	for i := 0; i < 120; i++ {
		if !g.allow("2001:db8::5", now) {
			t.Fatal(i)
		}
	}
	if g.allow("2001:db8::6", now) || !g.allow("2001:db8::6", now.Add(time.Minute)) {
		t.Fatal("prefix rate limit")
	}
	g.total = 1800
	if g.allow("192.0.2.9", now.Add(time.Minute)) {
		t.Fatal("overall limit")
	}
}
