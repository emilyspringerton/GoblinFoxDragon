package mob

import (
	"testing"
	"time"
)

// founder 2026-12-03: worms "move by despawning and then moving and then respawning"; the Worm King ran after the hero instead
func TestBurrowTravel_AChasingWormBurrowsAndSurfacesBesideItsTarget(t *testing.T) {
	reg := New()
	m := NewWorm("w", Pos{X: 0, Z: 0})
	m.AggroRange = 50
	if err := reg.Spawn(m); err != nil {
		t.Fatal(err)
	}
	players := []PlayerPositions{{Slot: "p1", SceneID: 0, Pos: Pos{X: 20, Z: 0}}}
	now := time.Now()
	reg.Tick(now, 0.1, players) // aggro
	reg.Tick(now.Add(100*time.Millisecond), 0.1, players)
	got, _ := reg.Get("w")
	if got.State != StateBurrowed {
		t.Fatalf("out of reach and chasing: want burrowed, state %v pos %v", got.State, got.Pos)
	}
	if got.Pos.X > 0.01 {
		t.Fatalf("it must not walk: pos %v", got.Pos)
	}
	reg.Tick(now.Add(100*time.Millisecond+BurrowTravelFor+50*time.Millisecond), 0.1, players)
	got, _ = reg.Get("w")
	if got.State != StatePursuing || dist(got.Pos, players[0].Pos) > got.MeleeRange {
		t.Fatalf("surfaces beside the target, still on it: state %v pos %v", got.State, got.Pos)
	}
}
