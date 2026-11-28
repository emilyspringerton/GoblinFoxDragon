package lineage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCraftConsumesRealLotsAndTraces(t *testing.T) {
	l := New()
	a, _ := l.Create("Ann", "copper-ore", 2, Origin{Source: Harvest, Zone: 0, Emitter: "Meadow Rock"})
	b, _ := l.Create("Ann", "copper-ore", 3, Origin{Source: Drop, Zone: 1, Emitter: "beetle"})
	ps := l.Consume("Ann", "copper-ore", 4, "craft:copper-ingot")
	if len(ps) != 2 || ps[0].LotID != a || ps[0].Qty != 2 || ps[1].LotID != b || ps[1].Qty != 2 {
		t.Fatalf("oldest-first consume wrong: %+v", ps)
	}
	ing, err := l.Create("Ann", "copper-ingot", 1, Origin{Source: Crafted, Context: "copper-ingot", Parents: ps})
	if err != nil {
		t.Fatal(err)
	}
	if got := l.Tracked("Ann", "copper-ore"); got != 1 {
		t.Fatalf("1 ore should remain, got %d", got)
	}
	n, ok := l.Trace(ing)
	if !ok || len(n.Children) != 2 || n.Children[0].Event.Emitter != "Meadow Rock" || n.Children[1].Event.Source != Drop {
		t.Fatalf("trace wrong: %+v", n)
	}
}

func TestNoSpontaneousCreation(t *testing.T) {
	l := New()
	if _, err := l.Create("Ann", "sword", 1, Origin{Source: Crafted}); err == nil {
		t.Fatal("a craft with no inputs must be refused")
	}
	if _, err := l.Create("Ann", "sword", 1, Origin{Source: Untracked}); err == nil {
		t.Fatal("UNTRACKED is never a source")
	}
	if _, err := l.Create("Ann", "sword", 0, Origin{Source: Drop}); err == nil {
		t.Fatal("zero qty must be refused")
	}
}

func TestUntrackedStockIsRecordedNotInvented(t *testing.T) {
	l := New()
	l.Create("Ann", "wolf-pelt", 1, Origin{Source: Drop, Emitter: "hills-wolf"})
	ps := l.Consume("Ann", "wolf-pelt", 3, "craft:x")
	if len(ps) != 2 || ps[1].Src != Untracked || ps[1].Qty != 2 || ps[1].LotID != "" {
		t.Fatalf("want 1 tracked + 2 untracked, got %+v", ps)
	}
	gaps := l.Reconcile("Ann", map[string]int{"wolf-pelt": 0, "bone-chip": 4})
	if len(gaps) != 1 || gaps[0].Item != "bone-chip" || gaps[0].Untracked != 4 {
		t.Fatalf("reconcile: %+v", gaps)
	}
}

func TestSettleRetiresPhantoms(t *testing.T) {
	l := New()
	l.Create("Ann", "slime-oil", 5, Origin{Source: Drop, Emitter: "slime"})
	// 3 sold through a path that doesn't record it yet
	l.Settle("Ann", map[string]int{"slime-oil": 2})
	if got := l.Tracked("Ann", "slime-oil"); got != 2 {
		t.Fatalf("settle should leave 2, got %d", got)
	}
	if gaps := l.Reconcile("Ann", map[string]int{"slime-oil": 2}); len(gaps) != 0 {
		t.Fatalf("still gaps: %+v", gaps)
	}
}

func TestReplayRebuildsTheSameProjection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.jsonl")
	l, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	l.Create("Ann", "copper-ore", 4, Origin{Source: Harvest, Emitter: "Meadow Rock"})
	ps := l.Consume("Ann", "copper-ore", 2, "craft:copper-ingot")
	id, _ := l.Create("Ann", "copper-ingot", 1, Origin{Source: Crafted, Context: "copper-ingot", Parents: ps})
	l.Create("Bo", "owl-token", 1, Origin{Source: Issued, Emitter: "admin", Context: "compensation"})
	l.Close()

	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if r.Tracked("Ann", "copper-ore") != 2 || r.Tracked("Ann", "copper-ingot") != 1 {
		t.Fatal("replayed projection differs")
	}
	if n, ok := r.Trace(id); !ok || len(n.Children) != 1 {
		t.Fatal("lineage lost across replay")
	}
	if iss := r.Issues(0); len(iss) != 1 || iss[0].Owner != "Bo" {
		t.Fatalf("issues: %+v", iss)
	}
	// new events continue the sequence instead of reusing ids
	nid, _ := r.Create("Ann", "tin-ore", 1, Origin{Source: Harvest})
	if _, dup := map[string]bool{id: true}[nid]; dup || nid == "m1" {
		t.Fatalf("id reused: %s", nid)
	}
	if st := r.Stats(); st[Harvest] != 5 || st[Crafted] != 1 || st[Issued] != 1 {
		t.Fatalf("stats: %+v", st)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestMoveKeepsTheOriginThroughTheAuctionHouse(t *testing.T) {
	l := New()
	l.Create("Ann", "owl-token", 2, Origin{Source: Drop, Emitter: "Hedgemaw", Zone: 11})
	l.Move("Ann", "@ah", "owl-token", 1, "ah-list")
	id := l.Move("@ah", "Bo", "owl-token", 1, "ah-buy")
	if l.Tracked("Ann", "owl-token") != 1 || l.Tracked("@ah", "owl-token") != 0 || l.Tracked("Bo", "owl-token") != 1 {
		t.Fatal("move bookkeeping wrong")
	}
	n, _ := l.Trace(id)
	if len(n.Children) != 1 || len(n.Children[0].Children) != 1 || n.Children[0].Children[0].Event.Emitter != "Hedgemaw" {
		t.Fatalf("trace should reach the NM: %+v", n)
	}
	if _, err := l.Create("Bo", "owl-token", 1, Origin{Source: Transfer}); err == nil {
		t.Fatal("a transfer with no inputs must be refused")
	}
}
