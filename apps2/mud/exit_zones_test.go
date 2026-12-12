package main

import (
	"sort"
	"testing"
)

// TestEveryExitLeadsToARegisteredZone: walking any exit used to be able to nil-dereference a zone
// that was in the exits table but never registered (18 east and the Tyler districts 200-207),
// a panic that took the server down.
func TestEveryExitLeadsToARegisteredZone(t *testing.T) {
	w := initWorld()
	for from, ex := range exits {
		for dir, to := range ex {
			if _, ok := w.zoneMgr.Get(to); !ok {
				t.Errorf("exit %d %s -> %d: no such zone", from, dir, to)
			}
			if w.mobRegs[to] == nil {
				t.Errorf("exit %d %s -> %d: zone has no mob registry", from, dir, to)
			}
		}
	}
}

// TestWalkingEveryExitIsSafe: a headless player walks every exit of every zone, and attacks in
// each, without a panic.
func TestWalkingEveryExitIsSafe(t *testing.T) {
	withTrainingMode(t)
	oldGW := gw
	t.Cleanup(func() { gw = oldGW })
	gw = initWorld()
	if _, err := runHeadlessCommand("walker", ""); err != nil {
		t.Fatal(err)
	}
	froms := make([]int, 0, len(exits))
	for from := range exits {
		froms = append(froms, from)
	}
	sort.Ints(froms)
	for _, from := range froms {
		dirs := make([]string, 0, len(exits[from]))
		for d := range exits[from] {
			dirs = append(dirs, d)
		}
		sort.Strings(dirs)
		for _, d := range dirs {
			gw.mu.Lock()
			p := gw.players["headless:walker"]
			p.zoneID, p.homePoint.IsKO, p.hp = from, false, p.maxHP
			gw.mu.Unlock()
			if _, err := runHeadlessCommand("walker", "go "+d); err != nil {
				t.Fatalf("go %s from %d: %v", d, from, err)
			}
			gw.mu.Lock()
			got := p.zoneID
			gw.mu.Unlock()
			if got != exits[from][d] {
				t.Errorf("go %s from %d landed in %d, want %d", d, from, got, exits[from][d])
			}
			if _, err := runHeadlessCommand("walker", "attack x"); err != nil {
				t.Fatalf("attack in %d: %v", got, err)
			}
		}
	}
}
