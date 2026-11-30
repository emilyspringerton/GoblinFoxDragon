package main

import (
	"strings"
	"testing"
)

// svroster_test.go: founder 2026-11-30 -- the Hamr MUD mob buttons' HP bars move with all damage, and a dead mob's button goes.

func TestSVRoster_OnSendsEveryLiveMobAtOnce(t *testing.T) {
	p, out, _ := svWorld(t)
	cmdSVRoster(p, []string{"on"})
	got := strings.TrimSpace(out.String())
	if got != "SVROSTER 0 worm-1,40,50,0,worm;worm-10,50,50,0,worm" {
		t.Fatalf("got %q", got)
	}
}

func TestSVRoster_AnyHPChangeIsSentOnTheNextTickAndOnlyThen(t *testing.T) {
	p, out, reg := svWorld(t)
	cmdSVRoster(p, nil)
	out.Reset()
	svBroadcastRosters()
	p.w.Flush()
	if out.Len() != 0 {
		t.Fatalf("an unchanged roster must not be resent, got %q", out.String())
	}
	m, _ := reg.Get("worm-10")
	m.HP = 31 // any damage source: the roster reads the registry, not a message
	svBroadcastRosters()
	p.w.Flush()
	if !strings.Contains(out.String(), "worm-10,31,50,0,worm") {
		t.Fatalf("damage not sent: %q", out.String())
	}
}

func TestSVRoster_ADeadMobLeavesTheRoster(t *testing.T) {
	p, out, reg := svWorld(t)
	cmdSVRoster(p, nil)
	out.Reset()
	m, _ := reg.Get("worm-1")
	m.HP = 0
	svBroadcastRosters()
	p.w.Flush()
	if got := strings.TrimSpace(out.String()); got != "SVROSTER 0 worm-10,50,50,0,worm" {
		t.Fatalf("got %q", got)
	}
}

func TestSVRoster_ATextPlayerNeverGetsIt(t *testing.T) {
	p, out, _ := svWorld(t)
	svBroadcastRosters()
	p.w.Flush()
	if out.Len() != 0 {
		t.Fatalf("got %q", out.String())
	}
}
