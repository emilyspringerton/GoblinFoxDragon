package main

import (
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/gameclock"
)

// useManualClock puts the game on a Manual clock reading start for the rest of the test.
func useManualClock(t *testing.T, start time.Time) *gameclock.Manual {
	t.Helper()
	m := gameclock.NewManual(start)
	t.Cleanup(gameclock.Set(m))
	return m
}

// TestTickAllReadsTheGameClock: tickAll's "now" is the game clock, not the wall clock, so a
// fast-forwarded clock expires timed effects without waiting for real time to pass.
func TestTickAllReadsTheGameClock(t *testing.T) {
	p, _, buf := kitWorld(t, WAR, 10)
	full := initWorld() // tickAll walks every world system, not just kitWorld's mobs
	full.players = gw.players
	gw = full
	realNow := time.Now()
	p.isInvisible, p.invisExpires = true, realNow.Add(time.Hour)
	p.isSneaking, p.sneakExpires = true, realNow.Add(time.Hour)

	clock := useManualClock(t, realNow)
	tickAll()
	if !p.isInvisible || !p.isSneaking {
		t.Fatalf("effects ended an hour early")
	}

	clock.Advance(2 * time.Hour)
	tickAll()
	p.w.Flush()
	if p.isInvisible || p.isSneaking {
		t.Fatalf("game clock is 2h on but Invisible/Sneak (1h) are still up:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), "Invisible fades") {
		t.Fatalf("no fade message:\n%s", buf.String())
	}
}
