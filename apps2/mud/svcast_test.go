package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/gameclock"
	"dragonsnshit/server/status"
)

// castWorld: a WHM (Cure: 2 s, 50 MP) on a SURVIVAL client, on the game clock.
func castWorld(t *testing.T) (*player, *bytes.Buffer) {
	t.Helper()
	p, _, buf := kitWorld(t, WHM, 10)
	full := initWorld()
	full.players = gw.players
	gw = full
	withFastForward(t, time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	p.svSync = true
	p.svZone = p.zoneID
	p.mp, p.maxMP = 200, 200
	return p, buf
}

func castOut(p *player, buf *bytes.Buffer) string {
	p.w.Flush()
	s := buf.String()
	buf.Reset()
	return s
}

// svCastLines: only the SVCAST lines of what the client was sent.
func svCastLines(s string) []string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		if i := strings.Index(l, "SVCAST "); i >= 0 {
			out = append(out, l[i:])
		}
	}
	return out
}

func TestSVCast_ARefusedCastShowsNothing(t *testing.T) {
	p, buf := castWorld(t)
	p.mp = 10 // Cure costs 50
	cmdCast(p, "cure", "")
	got := castOut(p, buf)
	if l := svCastLines(got); len(l) != 0 {
		t.Fatalf("a cast without the MP told the client %v; it must draw nothing:\n%s", l, got)
	}
	if !strings.Contains(got, "Not enough MP") {
		t.Fatalf("the refusal's own text is gone:\n%s", got)
	}
	p.mp = 200
	p.statFX.Apply(status.Effect{Kind: status.Silence, Potency: 1, ExpiresAt: gameclock.Now().Add(time.Minute)})
	cmdCast(p, "cure", "")
	if l := svCastLines(castOut(p, buf)); len(l) != 0 {
		t.Fatalf("a silenced cast told the client %v", l)
	}
}

func TestSVCast_ACastTimeChannelsThenGoesOff(t *testing.T) {
	p, buf := castWorld(t)
	p.hp = 1
	gw.mu.Lock()
	cmdCast(p, "cure", "")
	gw.mu.Unlock()
	if l := svCastLines(castOut(p, buf)); fmt.Sprint(l) != "[SVCAST b cure 2000]" {
		t.Fatalf("beginning Cure sent %v, want [SVCAST b cure 2000]", l)
	}
	gameStep()
	if l := svCastLines(castOut(p, buf)); len(l) != 0 || p.hp != 1 {
		t.Fatalf("1 s into a 2 s cast: sent %v, hp %d", l, p.hp)
	}
	gameStep()
	gameStep()
	if l := svCastLines(castOut(p, buf)); fmt.Sprint(l) != "[SVCAST g cure]" || p.hp <= 1 {
		t.Fatalf("Cure's completion sent %v (hp %d), want [SVCAST g cure] and a heal", l, p.hp)
	}
}

func TestSVCast_AnInstantOneIsShownOnceItWentOff(t *testing.T) {
	p, buf := castWorld(t)
	cmdCast(p, "sneak", "") // no cast time, 50 MP
	if l := svCastLines(castOut(p, buf)); fmt.Sprint(l) != "[SVCAST i sneak]" {
		t.Fatalf("an instant cast sent %v, want [SVCAST i sneak]", l)
	}
	p.mp = 0
	cmdCast(p, "sneak", "")
	if l := svCastLines(castOut(p, buf)); len(l) != 0 {
		t.Fatalf("the same spell without the MP sent %v", l)
	}
}

func TestSVCast_MovingInterruptsAndCostsNothing(t *testing.T) {
	p, buf := castWorld(t)
	p.hp = 1
	start := gameclock.Now()
	p.svPosAt = start.Add(-time.Second)
	x, z := gfdToSV(p.pos.X), gfdToSV(p.pos.Z)
	gw.mu.Lock()
	cmdCast(p, "cure", "")
	// a nudge (a position correction, a jitter) is not a step
	cmdSVPos(p, []string{fmt.Sprintf("%.2f", x+0.3), fmt.Sprintf("%.2f", z)}, start)
	gw.mu.Unlock()
	if p.castingSpell != "cure" {
		t.Fatalf("a 0.3 nudge interrupted the cast:\n%s", castOut(p, buf))
	}
	castOut(p, buf)
	gw.mu.Lock()
	cmdSVPos(p, []string{fmt.Sprintf("%.2f", x+2), fmt.Sprintf("%.2f", z)}, start.Add(time.Second))
	gw.mu.Unlock()
	got := castOut(p, buf)
	if l := svCastLines(got); fmt.Sprint(l) != "[SVCAST x cure]" || p.castingSpell != "" {
		t.Fatalf("a step during the cast sent %v (casting %q), want [SVCAST x cure]:\n%s", l, p.castingSpell, got)
	}
	if !strings.Contains(got, "interrupted") {
		t.Fatalf("the player is not told the cast was interrupted:\n%s", got)
	}
	gameStep()
	gameStep()
	gameStep()
	if l := svCastLines(castOut(p, buf)); len(l) != 0 || p.hp != 1 || p.mp != 200 {
		t.Fatalf("the interrupted cast still went off: sent %v, hp %d, mp %d", l, p.hp, p.mp)
	}
	// and the hero can cast again at once, and that cast completes on its own clock
	gw.mu.Lock()
	cmdCast(p, "cure", "")
	gw.mu.Unlock()
	if l := svCastLines(castOut(p, buf)); fmt.Sprint(l) != "[SVCAST b cure 2000]" {
		t.Fatalf("recasting after the interrupt sent %v", l)
	}
}

// A text client's cast is interrupted by moving, too: its timer finds it in another zone.
func TestSVCast_LeavingTheZoneInterruptsATextClientsCast(t *testing.T) {
	p, buf := castWorld(t)
	p.svSync = false
	p.hp = 1
	gw.mu.Lock()
	cmdCast(p, "cure", "")
	gw.mu.Unlock()
	p.zoneID = 2
	gameStep()
	gameStep()
	gameStep()
	got := castOut(p, buf)
	if p.hp > 1 || p.mp != 200 || !strings.Contains(got, "interrupted") { // zone 2 has bats: hurt is fine, healed is not
		t.Fatalf("a cast whose caster left the zone went off (hp %d, mp %d):\n%s", p.hp, p.mp, got)
	}
	if l := svCastLines(got); len(l) != 0 {
		t.Fatalf("a text client was sent %v", l)
	}
}

// A report already in flight when the key was pressed (the hero coming to a stop) moves the cast's spot; it does not break it.
func TestSVCast_AReportInTheFirstMomentSettlesTheSpot(t *testing.T) {
	p, buf := castWorld(t)
	start := gameclock.Now()
	p.svPosAt = start.Add(-time.Second)
	x, z := gfdToSV(p.pos.X), gfdToSV(p.pos.Z)
	gw.mu.Lock()
	cmdCast(p, "cure", "")
	cmdSVPos(p, []string{fmt.Sprintf("%.2f", x+1.5), fmt.Sprintf("%.2f", z)}, start.Add(200*time.Millisecond))
	cmdSVPos(p, []string{fmt.Sprintf("%.2f", x+1.7), fmt.Sprintf("%.2f", z)}, start.Add(time.Second)) // a nudge from the new spot
	gw.mu.Unlock()
	if got := castOut(p, buf); p.castingSpell != "cure" || len(svCastLines(got)) != 1 {
		t.Fatalf("a report 0.2 s into the cast broke it (casting %q):\n%s", p.castingSpell, got)
	}
}

// The client knows its own hero moved before any report arrives: `svcast stop` ends the cast at once, unpaid.
func TestSVCast_TheClientsStopInterrupts(t *testing.T) {
	p, buf := castWorld(t)
	p.hp = 1
	handle(p, "cast cure")
	castOut(p, buf)
	handle(p, "svcast stop")
	got := castOut(p, buf)
	if l := svCastLines(got); fmt.Sprint(l) != "[SVCAST x cure]" || p.castingSpell != "" {
		t.Fatalf("svcast stop sent %v (casting %q):\n%s", l, p.castingSpell, got)
	}
	gameStep()
	gameStep()
	gameStep()
	if p.hp != 1 || p.mp != 200 {
		t.Fatalf("the stopped cast still went off: hp %d, mp %d", p.hp, p.mp)
	}
	handle(p, "svcast stop") // nothing to stop: nothing said
	if l := svCastLines(castOut(p, buf)); len(l) != 0 {
		t.Fatalf("stopping no cast sent %v", l)
	}
}
