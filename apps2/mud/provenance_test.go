package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/lineage"
	"dragonsnshit/server/mob"
	"dragonsnshit/server/mobdrop"
)

// VS13 end to end: a rabbit kill emits a DROP lot, curing the hide consumes those exact lots, and
// the cured hide traces back to the rabbit. The crystal was held before the ledger existed, so it
// shows as untracked instead of being given a made-up origin.
func TestRabbitHideToCuredHideHasRealLineage(t *testing.T) {
	p, buf := craftWorld(t)
	p.name = "Ann"
	oldL, oldDrops := matLedger, mobDropReg
	matLedger, mobDropReg = lineage.New(), mobdrop.NewRegistry()
	t.Cleanup(func() { matLedger, mobDropReg = oldL, oldDrops })
	if err := mobDropReg.LoadJSON([]byte(`[{"kind":"rabbit","items":[{"id":"rabbit-hide","name":"Rabbit Hide","drop_chance":1}]}]`)); err != nil {
		t.Fatal(err)
	}
	kill := func() {
		openLootPool(p, &mob.Mob{ID: "rabbit-1", Kind: "rabbit"}, time.Now())
	}
	p.inventory["earth-crystal"] = 50 // pre-ledger stock
	var made bool
	for i := 0; i < 60 && !made; i++ {
		for p.inventory["rabbit-hide"] < 2 {
			kill()
		}
		cmdCraft(p, "cured-rabbit-hide", 1)
		made = p.inventory["cured-rabbit-hide"] > 0
	}
	if !made {
		t.Fatal("never cured a hide in 60 tries")
	}
	lots := matLedger.Lots("Ann", "cured-rabbit-hide")
	if len(lots) != 1 || lots[0].Source != lineage.Crafted {
		t.Fatalf("cured hide lots: %+v", lots)
	}
	n, _ := matLedger.Trace(lots[0].ID)
	var rabbits, untracked int
	for _, c := range n.Children {
		if c.Event.Source == lineage.Drop && c.Event.Emitter == "rabbit" && c.Event.Item == "rabbit-hide" {
			rabbits += c.Qty
		}
	}
	for _, u := range n.Untraced {
		if u.Item == "earth-crystal" {
			untracked += u.Qty
		}
	}
	if rabbits != 2 || untracked != 1 {
		t.Fatalf("want 2 hides from rabbits + 1 untracked crystal, got %d/%d: %+v", rabbits, untracked, n)
	}
	if g := matLedger.Reconcile("Ann", ownedCounts(p)); len(g) != 1 || g[0].Item != "earth-crystal" {
		t.Fatalf("only the pre-ledger crystals should be a gap: %+v", g)
	}

	buf.Reset()
	cmdProvenance(p, []string{"lot", lots[0].ID})
	p.w.Flush()
	if out := buf.String(); !strings.Contains(out, "dropped by rabbit") || !strings.Contains(out, "untracked") {
		t.Fatalf("trace output:\n%s", out)
	}
	buf.Reset()
	cmdProvenance(p, nil)
	p.w.Flush()
	if out := buf.String(); !strings.Contains(out, "1 craft") || !strings.Contains(out, fmt.Sprintf(" %d untracked", p.inventory["earth-crystal"])) {
		t.Fatalf("summary output:\n%s", out)
	}
}

// Units that leave by a path that doesn't record yet (a consumable used, say) are retired by
// Settle before the next craft, so a synthesis never "consumes" a lot the player no longer has.
func TestSettleBeforeCraftRetiresPhantomLots(t *testing.T) {
	p, _ := craftWorld(t)
	p.name = "Bo"
	old := matLedger
	matLedger = lineage.New()
	t.Cleanup(func() { matLedger = old })
	p.inventory["copper-ore"] = 4
	noteGain(p, "copper-ore", 4, lineage.Harvest, "Meadow Rock", "mine")
	p.inventory["copper-ore"] = 2 // two vanish through an unrecorded path
	p.inventory["fire-crystal"] = 1
	cmdCraft(p, "copper-ingot", 1)
	if got := matLedger.Tracked("Bo", "copper-ore"); got != p.inventory["copper-ore"] {
		t.Fatalf("ledger %d vs inventory %d", got, p.inventory["copper-ore"])
	}
}
