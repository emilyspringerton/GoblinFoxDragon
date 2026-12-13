package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// svTagged returns the <tag> lines of what the client was sent.
func svTagged(s, tag string) []string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		if i := strings.Index(l, tag+" "); i >= 0 {
			out = append(out, l[i:])
		}
	}
	return out
}

// drain returns what the player was sent since the last drain.
func drain(lp ladderPlayer) string { s := lp.text(); lp.out.Reset(); return s }

// Founder 2026-12-13: "listing something on the AH doesnt take it out of my inventory it should". The server took it; the
// page's bag was only refreshed after its own menu actions, so an `ah sell` from the AH panel left the item showing.
func TestSVBag_AnAHListingReachesTheClientsBag(t *testing.T) {
	installMarketWorld(t, filepath.Join(t.TempDir(), "mud-ah.json"))
	sal := marketPlayer("s1", "Sal", "char-sal", 0, map[string]int{"slime-oil": 3})
	sal.svSync = true
	drain(sal)

	svSendBagIfChanged(sal.player)
	first := drain(sal)
	if b := svTagged(first, "SVBAG"); len(b) != 1 || !strings.Contains(b[0], "slime-oil,") || !strings.Contains(b[0], ",3,") {
		t.Fatalf("the first tick should send the bag with 3 slime oil: %q", first)
	}
	if len(svTagged(first, "SVGEAR")) == 0 {
		t.Fatalf("the first tick should send the gear page too: %q", first)
	}
	svSendBagIfChanged(sal.player)
	if again := drain(sal); len(svTagged(again, "SVBAG"))+len(svTagged(again, "SVGEAR")) != 0 {
		t.Fatalf("nothing changed, nothing should be re-sent: %q", again)
	}

	cmdAH(sal.player, []string{"sell", "slime-oil", "100", "2"})
	drain(sal)
	svSendBagIfChanged(sal.player)
	after := drain(sal)
	if b := svTagged(after, "SVBAG"); len(b) != 1 || !strings.Contains(b[0], ",1,") {
		t.Fatalf("after listing 2 of 3 the client's bag should say 1: %q", after)
	}

	cmdAH(sal.player, []string{"sell", "slime-oil", "100", "1"})
	drain(sal)
	svSendBagIfChanged(sal.player)
	if b := svTagged(drain(sal), "SVBAG"); len(b) != 1 || strings.Contains(b[0], "slime-oil") {
		t.Fatalf("listing the last one should empty it from the client's bag: %q", b)
	}
}

func TestSVBag_TheTickPushesABagChangeToASurvivalClient(t *testing.T) {
	p, out := svZoneWorld(t)
	p.svSync = true
	p.inventory = map[string]int{"hi-potion": 2}
	svBroadcastMobs()
	svFlush(p, out)
	p.inventory["hi-potion"] = 1 // any path: a shop, a trade, a listing
	svBroadcastMobs()
	if b := svTagged(svFlush(p, out), "SVBAG"); len(b) != 1 || !strings.Contains(b[0], "hi-potion,") || !strings.Contains(b[0], ",1,") {
		t.Fatalf("the next tick should carry the changed bag: %q", b)
	}
	svBroadcastMobs()
	if b := svTagged(svFlush(p, out), "SVBAG"); len(b) != 0 {
		t.Fatalf("an unchanged bag is not re-sent every tick: %q", b)
	}
}
