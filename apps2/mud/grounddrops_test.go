package main

import (
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/mob"
)

// grounddrops_test.go: founder 2026-11-30 -- regular mobs drop an extra crystal into the world or nothing, anyone can pick it up by
// running over it, it can't be claimed twice; guns only from NMs.

func groundRolls(t *testing.T, rolls ...int) {
	old := groundRoll
	i := 0
	groundRoll = func(n int) int { r := rolls[i%len(rolls)]; i++; return r }
	t.Cleanup(func() { groundRoll = old })
}

func TestGroundDrops_ARegularMobLeavesACrystalOrNothing(t *testing.T) {
	p, out, reg := svWorld(t)
	p.svSync = true
	m, _ := reg.Get("worm-1")
	groundRolls(t, groundCrystalPercent) // a miss
	groundDropOnKill(p, m, time.Now())
	if len(gw.groundDrops[0]) != 0 {
		t.Fatal("a roll at the percent must leave nothing")
	}
	groundRolls(t, groundCrystalPercent-1)
	groundDropOnKill(p, m, time.Now())
	p.w.Flush()
	if l := gw.groundDrops[0]; len(l) != 1 || l[0].kind != groundKindCrystal || !strings.HasSuffix(l[0].item, "crystal") {
		t.Fatalf("want one crystal, got %+v", l)
	}
	if !strings.Contains(out.String(), "SVDROPS 0 gd-") || !strings.Contains(out.String(), ",1,100.0,0.0,0") {
		t.Fatalf("the zone must be told: %q", out.String())
	}
}

func TestGroundDrops_OnlyNMsDropGuns(t *testing.T) {
	p, _, _ := svWorld(t)
	groundRolls(t, 0, 77)
	nm := &mob.Mob{ID: "nm-king-worm", Kind: "Wyrmund the Worm King", Pos: mob.Pos{X: 5, Z: 5}}
	groundDropOnKill(p, nm, time.Now())
	if l := gw.groundDrops[0]; len(l) != 1 || l[0].kind != groundKindGun || l[0].arg != 77 {
		t.Fatalf("an NM's lucky roll must leave a gun with its loot roll: %+v", l)
	}
	gw.groundDrops = nil
	groundRolls(t, 0)
	worm := &mob.Mob{ID: "worm-3", Kind: "worm"}
	groundDropOnKill(p, worm, time.Now())
	if l := gw.groundDrops[0]; len(l) != 1 || l[0].kind != groundKindCrystal {
		t.Fatalf("a regular mob never leaves a gun: %+v", l)
	}
}

func TestGroundDrops_PickupGoesToTheAccountOnceOnly(t *testing.T) {
	p, out, reg := svWorld(t)
	p.svSync = true
	p.inventory = map[string]int{}
	m, _ := reg.Get("worm-1") // at GFD (10, 0)
	groundRolls(t, 0)
	groundDropOnKill(p, m, time.Now())
	id := gw.groundDrops[0][0].id
	item := gw.groundDrops[0][0].item

	p.pos = mob.Pos{X: 30, Z: 0}
	cmdSVPickup(p, []string{id})
	if p.inventory[item] != 0 || len(gw.groundDrops[0]) != 1 {
		t.Fatal("too far away: nothing happens")
	}
	p.pos = mob.Pos{X: 11, Z: 1}
	out.Reset()
	cmdSVPickup(p, []string{id})
	p.w.Flush()
	if p.inventory[item] != 1 || len(gw.groundDrops[0]) != 0 {
		t.Fatalf("picked up: inventory %v, drops %v", p.inventory, gw.groundDrops[0])
	}
	if !strings.Contains(out.String(), "You pick up:") || !strings.Contains(out.String(), "SVPICKED "+id+" 1 0") {
		t.Fatalf("told: %q", out.String())
	}
	cmdSVPickup(p, []string{id})
	if p.inventory[item] != 1 {
		t.Fatal("the same drop claimed twice")
	}
}

func TestGroundDrops_Expire(t *testing.T) {
	p, _, reg := svWorld(t)
	m, _ := reg.Get("worm-1")
	groundRolls(t, 0)
	t0 := time.Now()
	groundDropOnKill(p, m, t0)
	groundDropsExpire(t0.Add(groundDropTTL - time.Second))
	if len(gw.groundDrops[0]) != 1 {
		t.Fatal("expired too early")
	}
	groundDropsExpire(t0.Add(groundDropTTL))
	if len(gw.groundDrops[0]) != 0 {
		t.Fatal("did not expire")
	}
}
