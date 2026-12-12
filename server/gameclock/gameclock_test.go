package gameclock

import (
	"testing"
	"time"
)

func TestDefaultIsRealTime(t *testing.T) {
	if _, ok := Get().(Real); !ok {
		t.Fatalf("default clock is %T, want Real", Get())
	}
	before := time.Now()
	got := Now()
	after := time.Now()
	if got.Before(before) || got.After(after) {
		t.Fatalf("Now() = %v, want between %v and %v", got, before, after)
	}
}

func TestSetInstallsAndRestores(t *testing.T) {
	start := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	m := NewManual(start)
	restore := Set(m)
	if !Now().Equal(start) {
		t.Fatalf("Now() = %v, want %v", Now(), start)
	}
	m.Advance(90 * time.Second)
	if got := Since(start); got != 90*time.Second {
		t.Fatalf("Since(start) = %v, want 90s", got)
	}
	if got := Until(start.Add(2 * time.Minute)); got != 30*time.Second {
		t.Fatalf("Until = %v, want 30s", got)
	}
	m.SetTime(start)
	if !Now().Equal(start) {
		t.Fatalf("SetTime did not move the clock")
	}
	restore()
	if _, ok := Get().(Real); !ok {
		t.Fatalf("after restore clock is %T, want Real", Get())
	}
}

func TestSetNilMeansReal(t *testing.T) {
	restore := Set(nil)
	defer restore()
	if _, ok := Get().(Real); !ok {
		t.Fatalf("Set(nil) installed %T, want Real", Get())
	}
}

func TestScaledRunsFaster(t *testing.T) {
	base := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	real := base
	s := newScaled(60, func() time.Time { return real })
	real = real.Add(time.Minute)
	if got := s.Now().Sub(base); got != time.Hour {
		t.Fatalf("one real minute at 60x = %v, want 1h", got)
	}
	if newScaled(0, func() time.Time { return real }).Scale() != 1 {
		t.Fatalf("scale 0 should mean 1")
	}
}
