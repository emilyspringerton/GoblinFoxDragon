package main

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/mob"
)

// a second hero in the world, at GFD (x, z), in zone
func svPeer(t *testing.T, slot, name string, zone int, x, z float64) (*player, *bytes.Buffer) {
	t.Helper()
	o := newTestPlayer()
	out := &bytes.Buffer{}
	o.w = bufio.NewWriter(out)
	o.slot, o.name, o.zoneID, o.jobID = slot, name, zone, "RDM"
	o.pos = mob.Pos{X: x, Y: 2, Z: z}
	o.combat = &mob.PlayerCombat{}
	o.hp, o.maxHP = 50, 100
	gw.players[slot] = o
	return o, out
}

// founder 2026-12-01: two characters logged in each saw only themselves and the mobs
func TestSVPeers_EachHeroSeesTheOthersInItsZone(t *testing.T) {
	p, out, _ := svWorld(t)
	cmdSVPos(p, []string{"0", "0"}, time.Now())
	o, oout := svPeer(t, "s2", "Zzzvvi", 0, 3, 4)
	_, _ = svPeer(t, "s3", "Faraway", 1, 0, 0) // another zone: not shown
	o.combat.TargetMobID = "worm-1"
	o.castingSpell, o.castingCompletesAt = "cure", time.Now().Add(time.Second)
	cmdSVPos(o, []string{"30", "40"}, time.Now()) // o is a GUI player too

	out.Reset()
	svBroadcastPeers(false)
	got := out.String()
	if !strings.Contains(got, "SVPEERS 0 Zzzvvi,30.0,40.0,RDM,1,50,5,worm-1") {
		t.Fatalf("Hero should see Zzzvvi (position in SURVIVAL units, job, level, hp%%, casting+GUI flags, its target): %q", got)
	}
	if strings.Contains(got, "Faraway") || strings.Contains(got, "Hero,") {
		t.Fatalf("only the others in this zone: %q", got)
	}
	if !strings.Contains(oout.String(), "SVPEERS 0 Hero,0.0,0.0,") {
		t.Fatalf("Zzzvvi should see Hero (on arriving): %q", oout.String())
	}

	// nothing changed: nothing sent; a move: sent again
	out.Reset()
	svBroadcastPeers(false)
	if out.Len() != 0 {
		t.Fatalf("an unchanged line is not resent: %q", out.String())
	}
	cmdSVPos(o, []string{"31", "40"}, time.Now().Add(time.Second))
	svBroadcastPeers(false)
	if !strings.Contains(out.String(), "Zzzvvi,31.0,40.0") {
		t.Fatalf("a move is sent: %q", out.String())
	}
}

func TestSVPeers_TextPlayersNeverGetTheStream(t *testing.T) {
	p, out, _ := svWorld(t)
	_, _ = svPeer(t, "s2", "Other", 0, 1, 1)
	svBroadcastPeers(true)
	if out.Len() != 0 || p.svSync {
		t.Fatalf("a telnet player got %q", out.String())
	}
}

func TestSVPeers_NamesCannotBreakTheLine(t *testing.T) {
	p, out, _ := svWorld(t)
	cmdSVPos(p, []string{"0", "0"}, time.Now())
	o, _ := svPeer(t, "s2", "Bad;Name,x", 0, 1, 1)
	o.hp = -5
	out.Reset()
	svBroadcastPeers(true)
	if !strings.Contains(out.String(), "Bad Name x,10.0,10.0,RDM,1,0,2,-") {
		t.Fatalf("separators in a name become spaces, a KO is flagged and hp%% floors at 0: %q", out.String())
	}
}
