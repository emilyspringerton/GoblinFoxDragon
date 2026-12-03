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
	want := "SVMOBS 0 worm-1,100.0,0.0,40,50,0,worm;worm-10,0.0,200.0,50,50,0,worm\r\nSVDROPS 0 \r\nSVTGT - 30.0 0\r\nSVPEERS 0"
	if !strings.HasPrefix(got, want) {
		t.Fatalf("arrival snapshot\n got %q\nwant prefix %q", got, want)
	}
	// actor_view.go adds the zone's read-only actor snapshot after the existing lines.
	if !strings.Contains(got, "SVACTORS 0 0/1 ") {
		t.Fatalf("arrival is missing the actor view:\n%s", got)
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
	// SVZONE (svArrive), not a bare SVPOS: it carries the epoch that makes the old zone's in-flight reports drop
	if !strings.Contains(got, "SVZONE 1 1 0.0 0.0") || !strings.Contains(got, "SVMOBS 1 rabbit-0,150.0,50.0,20,20,0,rabbit") {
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

// Founder 2026-11-29: "when you right click a mob it runs up and when in range it stops and starts auto firing ... via the GFD
// server". The server targets and tells the client the reach; it never moves the hero.
func TestCmdAttack_SurvivalHeroIsNotMovedAndGetsTheReach(t *testing.T) {
	p, out, _ := svWorld(t)
	cmdSVPos(p, []string{"0", "0"}, time.Now())
	out.Reset()
	cmdAttack(p, "worm-1")
	if p.combat.TargetMobID != "worm-1" {
		t.Fatalf("target = %q, want worm-1 (not worm-10)", p.combat.TargetMobID)
	}
	if p.pos.X != 0 || p.pos.Z != 0 {
		t.Fatalf("hero moved to (%v,%v): the client runs in, the server must not teleport", p.pos.X, p.pos.Z)
	}
	got := out.String()
	if strings.Contains(got, "SVPOS") {
		t.Fatalf("attack sent a position: %q", got)
	}
	if !strings.Contains(got, "SVTGT worm-1 30.0 0") { // unarmed: fists, 3 GFD units = 30 SURVIVAL units
		t.Fatalf("no SVTGT with the fists' reach: %q", got)
	}
	if p.combat.MeleeRange != 3.0+svReachSlack {
		t.Fatalf("server reach = %v", p.combat.MeleeRange)
	}
}

func TestSVAutoAttack_OutOfReachWaitsThenSwingsInReach(t *testing.T) {
	p, out, reg := svWorld(t)
	cmdSVPos(p, []string{"0", "0"}, time.Now())
	cmdAttack(p, "worm-1")
	now := time.Now()
	if _, err := reg.ReadyToSwing(p.combat, p.pos, p.zoneID, now); err != mob.ErrOutOfRange {
		t.Fatalf("10 units away with fists: err = %v, want out of range", err)
	}
	p.pos.X = 7.2 // the client ran the hero to 28 SURVIVAL units short (inside 30)
	id, err := reg.ReadyToSwing(p.combat, p.pos, p.zoneID, now)
	if err != nil || id != "worm-1" {
		t.Fatalf("in reach: id %q err %v", id, err)
	}
	out.Reset()
	svSwing(p, id, 7, true)
	svSwing(p, id, -1, false)
	got := out.String()
	if !strings.Contains(got, "SVSWING worm-1 7 1") || !strings.Contains(got, "SVSWING worm-1 -1 0") {
		t.Fatalf("swings not told: %q", got)
	}
	if strings.Count(got, "SVMOBS") != 1 {
		t.Fatalf("a hit (not a miss) sends a fresh snapshot: %q", got)
	}
}

func TestSVTarget_ClearedByAnyPathIsToldOnTheNextTick(t *testing.T) {
	p, out, _ := svWorld(t)
	cmdSVPos(p, []string{"0", "0"}, time.Now())
	cmdAttack(p, "worm-1")
	p.combat.TargetMobID = "" // killed / gone / KO: 24 places clear it
	out.Reset()
	svBroadcastMobs()
	if !strings.Contains(out.String(), "SVTGT - 30.0 0") {
		t.Fatalf("cleared target not told: %q", out.String())
	}
	out.Reset()
	svBroadcastMobs()
	if strings.Contains(out.String(), "SVTGT") {
		t.Fatalf("told twice: %q", out.String())
	}
}

func TestSVWeaponReach_KindsAndRanges(t *testing.T) {
	for _, c := range []struct {
		wt    string
		reach float64
		kind  int
	}{{weaponTypeH2H, 3, 0}, {"dagger", 3, 1}, {"sword", 3.5, 1}, {"greatsword", 4, 1}, {"bow", 25, 2}, {"mystery", playerMeleeRng, 1}} {
		r, k := svWeaponReach(c.wt)
		if r != c.reach || k != c.kind {
			t.Errorf("%s: reach %v kind %d, want %v %d", c.wt, r, k, c.reach, c.kind)
		}
	}
}

func TestCmdAttack_TextPlayerStillClosesTheDistance(t *testing.T) {
	p, _, _ := svWorld(t)
	cmdAttack(p, "worm-1")
	if p.pos.X != 10 {
		t.Fatalf("a text player has no client to run in: hero at %v, want on the worm", p.pos.X)
	}
}
