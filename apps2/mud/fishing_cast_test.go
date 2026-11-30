package main

import (
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/gather"
)

// fishing_cast_test.go: founder 2026-11-30 -- "In the MUD you can fish over and over with no cast time and skill up on every cast. ...
// Hamr World's cast delay is fine for now, so leave it as it is." Then: "unify the mud and the gui" -- one rule for both.

func fishWorld(t *testing.T) (*player, func() string) {
	p, out, _ := svWorld(t)
	gw.fishPts = map[int][]*gather.FishingPoint{0: gather.MeadowFishingPoints()}
	old := fishSchedule
	fishSchedule = func(time.Duration) {} // the tests drive fishTick themselves
	t.Cleanup(func() { fishSchedule = old })
	return p, func() string { p.w.Flush(); s := out.String(); out.Reset(); return s }
}

func TestFish_TheMUDWaitsForABite(t *testing.T) {
	p, read := fishWorld(t)
	t0 := time.Now()
	cmdFishAt(p, t0)
	if got := read(); !strings.Contains(got, "wait for a bite") || strings.Contains(got, "catch") {
		t.Fatalf("a cast must not resolve at once: %q", got)
	}
	cmdFishAt(p, t0.Add(time.Second))
	if got := read(); !strings.Contains(got, "already in the water") {
		t.Fatalf("a second cast while the line is out: %q", got)
	}
	fishTick(t0.Add(fishCastTime - time.Second))
	if got := read(); got != "" {
		t.Fatalf("no bite before the cast time: %q", got)
	}
	fishTick(t0.Add(fishCastTime))
	if got := read(); !strings.Contains(got, "catch") || !strings.Contains(got, "Fishing skill") {
		t.Fatalf("the bite resolves the cast: %q", got)
	}
	if !p.fishBiteAt.IsZero() {
		t.Fatal("the line is back in")
	}
}

func TestFish_ZoningReelsTheLineIn(t *testing.T) {
	p, read := fishWorld(t)
	t0 := time.Now()
	cmdFishAt(p, t0)
	read()
	fishCancel(p, "You reel in your line.")
	fishTick(t0.Add(fishCastTime))
	if got := read(); strings.Contains(got, "catch") {
		t.Fatalf("a reeled-in line catches nothing: %q", got)
	}
}

func TestFish_HamrWorldFishesTheSameWayAsTheMUD(t *testing.T) {
	p, read := fishWorld(t)
	p.svSync = true // a SURVIVAL (Hamr World) connection
	t0 := time.Now()
	cmdFishAt(p, t0)
	if got := read(); !strings.Contains(got, "wait for a bite") || strings.Contains(got, "catch") {
		t.Fatalf("Hamr World's cast waits for the bite too: %q", got)
	}
	cmdFishAt(p, t0.Add(time.Second))
	if got := read(); !strings.Contains(got, "already in the water") {
		t.Fatalf("spamming fish: %q", got)
	}
	fishTick(t0.Add(fishCastTime))
	if got := read(); !strings.Contains(got, "catch") {
		t.Fatalf("the bite resolves Hamr World's cast: %q", got)
	}
}

func TestFish_TheCastIsHamrWorldsPace(t *testing.T) {
	// PARENA sv_terrain.prn svt-cast!: the bobber is out 180 ticks at 60 fps = 3 s
	if fishCastTime != 3*time.Second {
		t.Fatalf("fishCastTime %v: keep it in step with Hamr World's bobber", fishCastTime)
	}
}

func TestFish_SkillUpIsAChance(t *testing.T) {
	p, read := fishWorld(t)
	old := fishSkillRoll
	t.Cleanup(func() { fishSkillRoll = old })
	t0 := time.Now()
	gains, catches := 0, 0
	for i := 0; i < 6; i++ {
		before := p.fishingSkill
		fishSkillRoll = func() float64 { return 0.99 } // every roll misses
		at := t0.Add(time.Duration(i) * fishCastTime)
		cmdFishAt(p, at)
		fishTick(at.Add(fishCastTime))
		got := read()
		if strings.Contains(got, "You catch") {
			catches++
		}
		if p.fishingSkill > before && !strings.Contains(got, "TROPHY") {
			gains++
		}
	}
	if catches == 0 {
		t.Skip("no ordinary catch in six casts with this seed")
	}
	if gains != 0 {
		t.Fatalf("a missed skill-up roll must not raise the skill (%d gains in %d catches)", gains, catches)
	}
}
