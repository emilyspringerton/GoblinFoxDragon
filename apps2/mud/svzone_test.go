package main

import (
	"dragonsnshit/server/idunaclient"
	"bufio"
	"bytes"
	"fmt"
	"strconv"
	"os"
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/cartography"
	"dragonsnshit/server/homepoint"
	"dragonsnshit/server/mob"
	"dragonsnshit/server/status"
)

// svzone_test.go: founder 2026-11-30 -- "when you zone into the next zone it like teleports you into the center i want there to
// be a natural zone transfer just like world of warcraft ... also there are issues when you respawn it doesnt always sync you up
// with where you really are in the server and then zoning totally breaks".

func svZoneWorld(t *testing.T) (*player, *bytes.Buffer) {
	t.Helper()
	wd, _ := os.Getwd()
	if err := os.Chdir("../.."); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(wd) })
	oldGW := gw
	gw = initWorld()
	t.Cleanup(func() { gw = oldGW })
	p := newTestPlayer()
	p.slot, p.name, p.zoneID = "sv", "Runner", 0
	p.homePoint = homepoint.NewState(0)
	p.atlas = cartography.NewAtlas()
	p.combat = &mob.PlayerCombat{}
	out := &bytes.Buffer{}
	p.w = bufio.NewWriter(out)
	gw.players = map[string]*player{p.slot: p}
	_ = gw.zoneMgr.Transfer(p.slot, 0)
	return p, out
}

func svFlush(p *player, out *bytes.Buffer) string { p.w.Flush(); s := out.String(); out.Reset(); return s }

func TestSVZone_WalkingOffTheWestEdgeArrivesOnTheEastEdgeNotTheCentre(t *testing.T) {
	p, out := svZoneWorld(t)
	t0 := time.Now()
	cmdSVPos(p, []string{"0", "0"}, t0)
	// run to the west edge, 12 GFD units off the centre line
	for i := 1; i <= 10; i++ {
		cmdSVPos(p, []string{"-" + strconv.Itoa(i*40), "120"}, t0.Add(time.Duration(i)*time.Second))
	}
	if p.pos.X != -40 || p.pos.Z != 12 {
		t.Fatalf("at the edge: (%v,%v), want (-40,12)", p.pos.X, p.pos.Z)
	}
	svFlush(p, out)
	cmdGo(p, "west")
	got := svFlush(p, out)
	if p.zoneID != 10 {
		t.Fatalf("west from the Meadow is zone 10, at %d", p.zoneID)
	}
	if p.pos.X != 38 || p.pos.Z != 12 {
		t.Fatalf("arrival (%v,%v), want just inside the east edge with z kept: (38,12)", p.pos.X, p.pos.Z)
	}
	i := strings.Index(got, "SVZONE 1 10 380.0 120.0")
	if i < 0 {
		t.Fatalf("expected SVZONE 1 10 380.0 120.0, got:\n%s", got)
	}
	if j := strings.Index(got, "Fledgling Field"); j >= 0 && j < i {
		t.Fatal("SVZONE must come before the room text the client rebuilds the scene from")
	}
	if !strings.Contains(got, "SVMOBS 10 ") {
		t.Fatal("the new zone's mobs come with the arrival")
	}
}

func TestSVZone_StaleReportsFromTheOldZoneAreDropped(t *testing.T) {
	p, out := svZoneWorld(t)
	t0 := time.Now()
	cmdSVPos(p, []string{"0", "0"}, t0)
	p.pos.X, p.pos.Z = -40, 5
	cmdGo(p, "west")
	svFlush(p, out)
	// still in flight: the old zone's west edge, tagged with the old epoch (0) -- or untagged from a client that has not heard
	cmdSVPos(p, []string{"-400", "50", "0"}, t0.Add(1100*time.Millisecond))
	if p.pos.X != 38 || p.pos.Z != 5 {
		t.Fatalf("an old-epoch report moved the hero to (%v,%v)", p.pos.X, p.pos.Z)
	}
	if got := svFlush(p, out); strings.Contains(got, "SVPOS") {
		t.Fatalf("an old-epoch report must be dropped silently, got %q", got)
	}
	// the client's first report in the new epoch, a step on from the arrival point
	cmdSVPos(p, []string{"370", "50", "1"}, t0.Add(1350*time.Millisecond))
	if p.pos.X != 37 || p.pos.Z != 5 {
		t.Fatalf("new-epoch report: (%v,%v), want (37,5)", p.pos.X, p.pos.Z)
	}
	if got := svFlush(p, out); strings.Contains(got, "SVPOS") {
		t.Fatalf("an honest step after arriving needs no correction, got %q", got)
	}
}

func TestSVZone_ARespawnTellsTheClientWhereEvenInTheSameZone(t *testing.T) {
	p, out := svZoneWorld(t)
	t0 := time.Now()
	cmdSVPos(p, []string{"0", "0"}, t0)
	cmdSVPos(p, []string{"30", "-40"}, t0.Add(time.Second))
	p.homePoint.IsKO = true
	p.hp = 0
	svFlush(p, out)
	// KO'd, the server refuses moves: this is what broke zoning when the client restarted a run without releasing
	cmdGo(p, "west")
	if p.zoneID != 0 || !strings.Contains(svFlush(p, out), "KO'd") {
		t.Fatal("a KO'd hero must not walk out")
	}
	performHomeRespawn(p) // what the client's `home` (sent on a new run after a KO) does
	got := svFlush(p, out)
	z0, _ := gw.zoneMgr.Get(0)
	want := "SVZONE 1 0 " + ftoa1(gfdToSV(z0.SpawnX)) + " " + ftoa1(gfdToSV(z0.SpawnZ))
	if !strings.Contains(got, want) {
		t.Fatalf("respawn in the same zone: want %q in\n%s", want, got)
	}
	if p.homePoint.IsKO {
		t.Fatal("released")
	}
	cmdGo(p, "west")
	if p.zoneID != 10 {
		t.Fatalf("after the release the edges work again: zone %d", p.zoneID)
	}
}

func TestSVZone_ATravelArrivalStillPlacesTheHero(t *testing.T) {
	p, out := svZoneWorld(t)
	cmdSVPos(p, []string{"0", "0"}, time.Now())
	svFlush(p, out)
	// a MUD move that does not call svArrive itself (travel, telecrystal, dungeon): the next tick does
	p.zoneID = 10
	p.pos = mob.Pos{X: 3, Z: 4}
	svBroadcastMobs()
	got := svFlush(p, out)
	if !strings.Contains(got, "SVZONE 1 10 30.0 40.0") || strings.Count(got, "SVMOBS 10 ") != 1 {
		t.Fatalf("tick arrival: %q", got)
	}
}

func ftoa1(v float64) string { return fmt.Sprintf("%.1f", v) }

// founder 2026-11-30: "when you go to your home point it should spawn you full health removing threat from any mobs and also
// it should remove debuffs like poison also if the player was resting when they die they will not be resting when they
// respawn also when you zone you are not resting anymore"
func TestHomeRespawn_FullHealthNoThreatNoPoisonNotResting(t *testing.T) {
	p, out := svZoneWorld(t)
	p.maxHP, p.hp = 240, 0
	p.isResting = true
	p.homePoint.IsKO = true
	now := time.Now()
	p.statFX.Apply(status.Effect{Kind: status.Poison, Potency: 10, ExpiresAt: now.Add(30 * time.Second)})
	reg := gw.mobRegs[0]
	if err := reg.Spawn(mob.Mob{ID: "angry-1", Kind: "worm", HP: 50, MaxHP: 50, SceneID: 0, AggroSlot: p.slot, State: mob.StatePursuing}); err != nil {
		t.Fatal(err)
	}
	cmdHome(p)
	svFlush(p, out)
	if p.hp != 240 {
		t.Fatalf("hp after the Home Point = %d, want full (240)", p.hp)
	}
	if p.statFX.Has(status.Poison) {
		t.Fatal("still poisoned after respawning")
	}
	if p.isResting {
		t.Fatal("still resting after respawning")
	}
	if m, _ := reg.Get("angry-1"); m.AggroSlot != "" || m.State == mob.StatePursuing {
		t.Fatalf("the mob still has threat on the hero: aggro %q state %v", m.AggroSlot, m.State)
	}
}

func TestZoning_StandsYouUp(t *testing.T) {
	p, out := svZoneWorld(t)
	p.isResting = true
	cmdGo(p, "west")
	svFlush(p, out)
	if p.zoneID != 10 || p.isResting {
		t.Fatalf("zone %d resting %v: zoning must stand the player up", p.zoneID, p.isResting)
	}
}

// a page that reloaded starts at epoch 0 while the server is past it: it must be told the current epoch, not ignored forever
func TestSVZone_AReloadedPageIsResynced(t *testing.T) {
	p, out := svZoneWorld(t)
	t0 := time.Now()
	cmdSVPos(p, []string{"0", "0", "0"}, t0)
	if got := svFlush(p, out); !strings.Contains(got, "SVZONE 1 0 0.0 0.0") {
		t.Fatalf("a fresh stream is told its epoch (a new one) and the server's place: %q", got)
	}
	p.pos.X = -40
	cmdGo(p, "west") // epoch 2
	svFlush(p, out)
	// the page reloads: epoch 0 again, wherever it thinks it is
	cmdSVPos(p, []string{"100", "0", "0"}, t0.Add(3*time.Second))
	got := svFlush(p, out)
	if !strings.Contains(got, "SVZONE 2 10 380.0 0.0") {
		t.Fatalf("a stale-epoch report gets the current epoch and position back: %q", got)
	}
	cmdSVPos(p, []string{"100", "0", "0"}, t0.Add(3100*time.Millisecond))
	if got := svFlush(p, out); strings.Contains(got, "SVZONE") {
		t.Fatalf("at most every 2 s: %q", got)
	}
	cmdSVPos(p, []string{"375", "0", "2"}, t0.Add(3300*time.Millisecond))
	if p.pos.X != 37.5 {
		t.Fatalf("with the epoch learned, reports land again: x %v", p.pos.X)
	}
}


// founder 2026-12-03: "PERSISTANCE PLEASE WHEN I LOG IN I ... AM SPAWNED ON TOP OF WORM KING": a page that just loaded reports its
// Meadow spawn; the server keeps the hero where it was and sends the page there
func TestSVZone_LoginKeepsTheServersPlace(t *testing.T) {
	p, out := svZoneWorld(t)
	p.zoneID = 10
	p.pos = mob.Pos{X: 12, Z: -7}
	cmdSVPos(p, []string{"0", "0", "0"}, time.Now())
	got := svFlush(p, out)
	if p.zoneID != 10 || p.pos.X != 12 || p.pos.Z != -7 {
		t.Fatalf("the page's spawn overwrote the hero: zone %d pos %v", p.zoneID, p.pos)
	}
	if !strings.Contains(got, "SVZONE 1 10 120.0 -70.0") {
		t.Fatalf("the page is sent to the hero's zone and spot: %q", got)
	}
	cmdSVPos(p, []string{"0", "0", "0"}, time.Now().Add(100*time.Millisecond))
	if p.pos.X != 12 {
		t.Fatalf("a stale report from the spawn (old epoch) must not drag the hero back: %v", p.pos)
	}
}

// founder 2026-12-03: "it always spawns me in meadow still" -- the connect path now reads the saved place back
func TestRestoreSavedPlace(t *testing.T) {
	p, _ := svZoneWorld(t)
	restoreSavedPlace(p, &idunaclient.Character{SceneID: 10, PosX: 12, PosY: 2, PosZ: -7})
	if p.zoneID != 10 || p.pos.X != 12 || p.pos.Z != -7 {
		t.Fatalf("saved place not restored: zone %d pos %v", p.zoneID, p.pos)
	}
	// a row saved before the z fix (z = zone*1000): the zone, at its spawn
	restoreSavedPlace(p, &idunaclient.Character{SceneID: 10, PosX: 12, PosY: 2, PosZ: 10000})
	z10, _ := gw.zoneMgr.Get(10)
	if p.zoneID != 10 || p.pos.X != z10.SpawnX || p.pos.Z != z10.SpawnZ {
		t.Fatalf("bad saved z: want zone 10's spawn, got zone %d pos %v", p.zoneID, p.pos)
	}
	// an unknown zone: left as it was
	restoreSavedPlace(p, &idunaclient.Character{SceneID: 99999, PosX: 1, PosZ: 1})
	if p.zoneID != 10 {
		t.Fatalf("unknown zone changed the hero's zone to %d", p.zoneID)
	}
}
