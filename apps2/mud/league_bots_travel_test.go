package main

import (
	"math"
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/homepoint"
	"dragonsnshit/server/mob"
)

func travelBot(t *testing.T) (*player, time.Time) {
	t.Helper()
	p, _ := svZoneWorld(t)
	t.Cleanup(func() { leagueBotTrips = map[string]*leagueBotTrip{} })
	leagueBotTrips = map[string]*leagueBotTrip{}
	b := spawnPlayerActor(t, p, "headless:moss", "MossBot", 0)
	b.homePoint = homepoint.NewState(0)
	b.pos = mob.Pos{}
	return b, time.Now()
}

func TestBotTravel_WalksToAFarMobBeforeAttacking(t *testing.T) {
	b, now := travelBot(t)
	reg := gw.mobRegs[0]
	reg.Spawn(mob.Mob{ID: "far-worm", Kind: "worm", SceneID: 0, HP: 90, MaxHP: 90, Pos: mob.Pos{X: 30}, HomePos: mob.Pos{X: 30}})
	if cmd := leagueBotPlanTrip(b, "attack far-worm", now); cmd != "" {
		t.Fatalf("a far mob should be walked to, not attacked at once: %q", cmd)
	}
	if !leagueBotTraveling(b) || b.pos.X != 0 {
		t.Fatal("planning a trip must not move the bot")
	}
	arrived := leagueBotsStep(now.Add(time.Second))
	if len(arrived) != 0 || math.Abs(b.pos.X-leagueBotWalkSpeed) > 0.01 {
		t.Fatalf("after 1 s the bot should have walked %.0f units: at %.2f, arrivals %v", leagueBotWalkSpeed, b.pos.X, arrived)
	}
	var got []leagueBotArrival
	for i := 2; i <= 10 && len(got) == 0; i++ {
		got = leagueBotsStep(now.Add(time.Duration(i) * time.Second))
	}
	if len(got) != 1 || got[0].cmd != "attack far-worm" || got[0].charID != "moss" {
		t.Fatalf("on arrival the attack runs: %+v", got)
	}
	if d := planarDist(b.pos, mob.Pos{X: 30}); d > mob.DefaultPlayerMeleeRange {
		t.Fatalf("arrived %.2f away, outside melee range", d)
	}
	// a near mob is attacked at once
	if cmd := leagueBotPlanTrip(b, "attack far-worm", now); cmd != "attack far-worm" {
		t.Fatalf("a mob in reach is attacked at once: %q", cmd)
	}
}

func TestBotTravel_WalksToTheEdgeToLeaveAZone(t *testing.T) {
	b, now := travelBot(t)
	if cmd := leagueBotPlanTrip(b, "go north", now); cmd != "" {
		t.Fatalf("`go` should start a walk to the edge: %q", cmd)
	}
	var got []leagueBotArrival
	secs := 0
	for secs = 1; secs <= 20 && len(got) == 0; secs++ {
		got = leagueBotsStep(now.Add(time.Duration(secs) * time.Second))
	}
	if len(got) != 1 || got[0].cmd != "go north" || got[0].side != 1 || b.pos.Z < 38 {
		t.Fatalf("the bot reaches the north edge and then goes: %+v at %+v", got, b.pos)
	}
	if secs < 6 {
		t.Fatalf("39 units at %.0f/s took only %d s", leagueBotWalkSpeed, secs)
	}
}

func TestBotTravel_AKnockOutEndsTheTrip(t *testing.T) {
	b, now := travelBot(t)
	leagueBotPlanTrip(b, "go east", now)
	b.homePoint.IsKO = true
	if got := leagueBotsStep(now.Add(time.Second)); len(got) != 0 || leagueBotTraveling(b) {
		t.Fatal("a knocked-out bot stops travelling")
	}
}

func TestBotTravel_AnEasyTargetSendsTheBotToABetterZone(t *testing.T) {
	b, _ := travelBot(t)
	b.charXP.Level = 9
	reg := gw.mobRegs[0]
	reg.Spawn(mob.Mob{ID: "tiny-rabbit", Kind: "rabbit", SceneID: 0, HP: 45, MaxHP: 45, Pos: mob.Pos{X: 5}})
	hills := gw.mobRegs[1]
	for i := 0; i < 30; i++ {
		hills.Spawn(mob.Mob{ID: "test-clerk-" + string(rune('a'+i)), Kind: "clerk", SceneID: 1, HP: 244, MaxHP: 244})
	}
	if got := leagueBotMoveOn(b, "attack tiny-rabbit"); got != "go north" {
		t.Fatalf("a Lv9 bot facing a Lv2 rabbit should head for the Hills' Lv9 mobs: %q", got)
	}
	b.charXP.Level = 2
	if got := leagueBotMoveOn(b, "attack tiny-rabbit"); got != "attack tiny-rabbit" {
		t.Fatalf("an even fight is taken: %q", got)
	}
	if got := leagueBotMoveOn(b, "rest"); !strings.HasPrefix(got, "rest") {
		t.Fatalf("other commands pass through: %q", got)
	}
}
