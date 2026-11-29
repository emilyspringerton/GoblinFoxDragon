package main

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/homepoint"
	"dragonsnshit/server/mob"
)

// svmobs_test.go: founder 2026-11-29 -- "the server [must] be the one to do it not the client" and "when i switch zones i
// should see the mobs with their nameplates".

func svWorld(t *testing.T) (*player, *bytes.Buffer, *mob.Registry) {
	t.Helper()
	p := newTestPlayer()
	out := &bytes.Buffer{}
	p.w = bufio.NewWriter(out)
	p.slot = "s1"
	p.name = "Hero"
	p.homePoint = homepoint.NewState(0)
	p.zoneID = 0
	p.combat = &mob.PlayerCombat{}
	reg := mob.New()
	for _, m := range []mob.Mob{
		{ID: "worm-1", Kind: "worm", HP: 40, MaxHP: 50, Pos: mob.Pos{X: 10, Z: 0}, HomePos: mob.Pos{X: 10, Z: 0}, MeleeRange: 3},
		{ID: "worm-10", Kind: "worm", HP: 50, MaxHP: 50, Pos: mob.Pos{X: 0, Z: 20}, HomePos: mob.Pos{X: 0, Z: 20}, MeleeRange: 3},
		{ID: "nm-gob", Kind: "goblin", DisplayName: "Goblin, the Bold", HP: 0, MaxHP: 90, State: mob.StateDead, Pos: mob.Pos{X: 1, Z: 1}},
	} {
		if err := reg.Spawn(m); err != nil {
			t.Fatal(err)
		}
	}
	old := gw
	gw = &world{players: map[string]*player{p.slot: p}, mobRegs: map[int]*mob.Registry{0: reg}}
	t.Cleanup(func() { gw = old })
	return p, out, reg
}

func TestSVPos_ArrivalSendsTheZoneMobsInSurvivalUnits(t *testing.T) {
	p, out, _ := svWorld(t)
	cmdSVPos(p, []string{"0", "0"}, time.Now())
	got := strings.TrimSpace(out.String())
	want := "SVMOBS 0 worm-1,100.0,0.0,40,50,0,worm;worm-10,0.0,200.0,50,50,0,worm"
	if got != want {
		t.Fatalf("arrival snapshot\n got %q\nwant %q", got, want)
	}
	if !p.svSync || p.svZone != 0 {
		t.Fatal("svpos must turn the stream on for this zone")
	}
}

func TestSVPos_ATeleportingReportIsClampedAndCorrected(t *testing.T) {
	p, out, _ := svWorld(t)
	t0 := time.Now()
	cmdSVPos(p, []string{"0", "0"}, t0)
	out.Reset()
	cmdSVPos(p, []string{"400", "0"}, t0.Add(500*time.Millisecond)) // 40 GFD units in half a second
	// reach = slack 4 + speed 8 * 0.5 s = 8 GFD units = 80 SURVIVAL units
	if p.pos.X < 7.99 || p.pos.X > 8.01 || p.pos.Z != 0 {
		t.Fatalf("server position after a teleport claim = (%v,%v), want (8,0)", p.pos.X, p.pos.Z)
	}
	if !strings.Contains(out.String(), "SVPOS 80.0 0.0") {
		t.Fatalf("expected a SVPOS correction, got %q", out.String())
	}
}

func TestSVPos_AnHonestWalkIsAccepted(t *testing.T) {
	p, out, _ := svWorld(t)
	t0 := time.Now()
	cmdSVPos(p, []string{"0", "0"}, t0)
	out.Reset()
	cmdSVPos(p, []string{"20", "10"}, t0.Add(250*time.Millisecond))
	if p.pos.X != 2 || p.pos.Z != 1 {
		t.Fatalf("pos = (%v,%v), want (2,1)", p.pos.X, p.pos.Z)
	}
	if out.Len() != 0 {
		t.Fatalf("an honest step needs no reply, got %q", out.String())
	}
}

func TestSVBroadcast_ZoneChangeByCommandSendsPositionAndTheNewZone(t *testing.T) {
	p, out, _ := svWorld(t)
	cmdSVPos(p, []string{"0", "0"}, time.Now())
	hills := mob.New()
	_ = hills.Spawn(mob.Mob{ID: "rabbit-0", Kind: "rabbit", HP: 20, MaxHP: 20, Pos: mob.Pos{X: 15, Z: 5}})
	gw.mobRegs[1] = hills
	p.zoneID, p.pos = 1, mob.Pos{X: 0, Y: 2, Z: 0} // what cmdGo does
	out.Reset()
	svBroadcastMobs()
	got := out.String()
	if !strings.Contains(got, "SVPOS 0.0 0.0") || !strings.Contains(got, "SVMOBS 1 rabbit-0,150.0,50.0,20,20,0,rabbit") {
		t.Fatalf("after a zone change: %q", got)
	}
}

func TestSVBroadcast_TextPlayersNeverSeeTheStream(t *testing.T) {
	p, out, _ := svWorld(t)
	svBroadcastMobs()
	if out.Len() != 0 || p.svSync {
		t.Fatalf("a telnet player got %q", out.String())
	}
}

func TestSVMobs_ChasingStateAndNameSeparatorsAreSafe(t *testing.T) {
	p, _, reg := svWorld(t)
	m, _ := reg.Get("worm-1")
	m.State = mob.StatePursuing
	m.DisplayName = "Worm; the, Big"
	line := svMobsLine(p)
	if !strings.Contains(line, "worm-1,100.0,0.0,40,50,1,Worm  the  Big;") {
		t.Fatalf("line = %q", line)
	}
}

func TestCmdAttack_SurvivalHeroStopsAtMeleeRangeAndExactIDWins(t *testing.T) {
	p, out, _ := svWorld(t)
	cmdSVPos(p, []string{"0", "0"}, time.Now())
	out.Reset()
	cmdAttack(p, "worm-1")
	if p.combat.TargetMobID != "worm-1" {
		t.Fatalf("target = %q, want worm-1 (not worm-10)", p.combat.TargetMobID)
	}
	if p.pos.X != 7.5 || p.pos.Z != 0 {
		t.Fatalf("hero at (%v,%v), want 2.5 short of the worm at (7.5,0)", p.pos.X, p.pos.Z)
	}
	if !strings.Contains(out.String(), "SVPOS 75.0 0.0") {
		t.Fatalf("no SVPOS after the approach: %q", out.String())
	}
}
