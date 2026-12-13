package main

import (
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/mob"
	"dragonsnshit/server/party"
)

func TestXPLevel_ImpliedLevelsFitTheWorld(t *testing.T) {
	for _, c := range []struct {
		hp, want int
	}{{mob.RabbitHP, 2}, {mob.WormHP, 4}, {mob.SkeletonHP, 6}, {244, 9}, {433, 14}, {600, 17}} {
		if got := mobImpliedLevel(&mob.Mob{MaxHP: c.hp}); got != c.want {
			t.Errorf("%d HP: Lv%d, want Lv%d", c.hp, got, c.want)
		}
	}
}

func TestXPLevel_FalloffAndTooWeak(t *testing.T) {
	if xpLevelFactor(4, 4) != 1 || xpLevelFactor(3, 6) != 1 {
		t.Fatal("an even or higher mob keeps all its experience")
	}
	if f := xpLevelFactor(6, 4); f < 0.48 || f > 0.50 {
		t.Fatalf("two levels down: %v, want 0.49", f)
	}
	if xpLevelFactor(14, 4) != 0 || xpLevelFactor(13, 4) == 0 {
		t.Fatal("ten levels down teaches nothing; nine still something")
	}
}

func killWorm(t *testing.T, level int) int {
	t.Helper()
	p, _ := nmWorld(t, 0)
	p.charXP.Level, p.charXP.CurrentXP = level, 0
	reg := gw.mobRegs[0]
	var w *mob.Mob
	for _, id := range reg.All() {
		if m, _ := reg.Get(id); m != nil && m.MaxHP == mob.WormHP && !strings.HasPrefix(id, "nm-") {
			w = m
			break
		}
	}
	if w == nil {
		t.Fatal("no worm in the Meadow")
	}
	w.HP, w.State = 0, mob.StateDead
	p.w.Flush()
	before := p.charXP.CurrentXP
	resolveKill(p, w, reg, time.Now())
	p.w.Flush()
	return p.charXP.CurrentXP - before
}

func TestXPLevel_AWormIsWorthLessToAHigherHero(t *testing.T) {
	even, six, twenty := killWorm(t, 4), killWorm(t, 6), killWorm(t, 20)
	if even <= 0 || six <= 0 || six >= even*6/10 || twenty != 0 {
		t.Fatalf("worm XP at Lv4 %d, Lv6 %d (want under 60%%), Lv20 %d (want 0)", even, six, twenty)
	}
}

func TestXPLevel_APartyIsJudgedByItsLowestMember(t *testing.T) {
	p, _ := nmWorld(t, 0)
	p.charXP.Level = 20
	low := newTestPlayer()
	low.slot, low.zoneID = "low", 0
	low.charXP.Level = 3
	gw.players[low.slot] = low
	gw.playerParty[p.slot], gw.playerParty[low.slot] = "pt", "pt"
	pt := party.New(p.slot)
	if err := pt.Invite(p.slot, low.slot); err != nil {
		t.Fatal(err)
	}
	gw.parties["pt"] = pt
	if got := killXPReferenceLevel(p); got != 3 {
		t.Fatalf("reference Lv%d, want the lowest member's 3", got)
	}
	low.zoneID = 1
	if got := killXPReferenceLevel(p); got != 20 {
		t.Fatalf("a member in another zone does not count: Lv%d, want 20", got)
	}
}
