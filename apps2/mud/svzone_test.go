package main

import (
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
