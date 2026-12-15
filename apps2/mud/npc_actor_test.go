package main

// npc_actor_test.go: the docks' townspeople are actors in the zone view, observed
// and talked to (quests: docks_quests_test.go), standing apart from each other
// near the arrival point.

import (
	"math"
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/actor"
)

func TestNPCActors_StandInTheirZonesView(t *testing.T) {
	p, _ := svZoneWorld(t)
	p.zoneID = zoneDocks
	v := p.ActorView(time.Now())

	var seen []actor.Facts
	for _, id := range []string{"harbourmaster-ysolde", "shipwright-garrow"} {
		f, ok := v.Actor(actor.NPCID(id))
		if !ok {
			t.Fatalf("%s is missing from the docks' view: %+v", id, v.Actors)
		}
		if f.Kind != actor.KindNPC || f.Name != npcByID(id).Name || f.State != "idle" ||
			len(f.Actions) == 0 || f.Actions[0] != actor.ActionObserve || !hasAction(f.Actions, actor.ActionTalk) {
			t.Fatalf("%s facts = %+v", id, f)
		}
		if d := math.Hypot(f.Pos.X, f.Pos.Z); d > 15 {
			t.Fatalf("%s stands %.1f from the arrival point, out among the crabs", id, d)
		}
		seen = append(seen, f)
	}
	if seen[0].Pos == seen[1].Pos {
		t.Fatalf("Ysolde and Garrow stand on the same spot: %+v", seen[0].Pos)
	}
	// the wire carries them too
	if _, err := actor.DecodeView(actor.EncodeView(v)); err != nil {
		t.Fatal(err)
	}
}

func TestNPCActors_CannotBeAttackedAndAreZoneLocal(t *testing.T) {
	p, _ := svZoneWorld(t)
	p.zoneID = zoneDocks
	now := time.Now()
	garrow := actor.NPCID("shipwright-garrow")

	if r := applyActor(p, actor.Request{Actor: garrow, Action: actor.ActionObserve, By: p.ActorID()}, now); !r.Accepted || r.Facts.Name != "Shipwright Garrow" {
		t.Fatalf("observe Garrow from the docks = %+v", r)
	}
	if r := applyActor(p, actor.Request{Actor: garrow, Action: actor.ActionAttack, By: p.ActorID()}, now); r.Accepted || r.Reason != actor.ReasonUnsupported {
		t.Fatalf("attacking Garrow = %+v, want unsupported", r)
	}
	if r := applyActor(p, actor.Request{Actor: actor.NPCID("nobody"), Action: actor.ActionObserve}, now); r.Reason != actor.ReasonUnknownActor {
		t.Fatalf("observe a missing NPC = %+v", r)
	}
	p.zoneID = 0
	if r := applyActor(p, actor.Request{Actor: garrow, Action: actor.ActionObserve}, now); r.Reason != actor.ReasonUnknownActor {
		t.Fatalf("observe Garrow from the Meadow = %+v, want unknown_actor", r)
	}
}

// The cast join every other NPC without shadowing one (npcByID returns the
// first match), stand apart inside the crab ring, and never use the name the
// lore rules out.
func TestCastNPCs_UniqueApartAndNamedRight(t *testing.T) {
	ids := map[string]bool{}
	for _, n := range npcs {
		if ids[n.ID] {
			t.Errorf("two NPCs share the id %q", n.ID)
		}
		ids[n.ID] = true
		if strings.Contains(strings.ToLower(n.Name+" "+n.Greeting), "tar-baby") {
			t.Errorf("%s uses a name the lore rules out", n.ID)
		}
	}
	spots := map[[2]int]string{}
	for _, f := range zoneNPCFacts(zoneDocks) {
		if math.Hypot(f.Pos.X, f.Pos.Z) > 15 {
			t.Errorf("%s stands out among the crabs at %+v", f.ID, f.Pos)
		}
		k := [2]int{int(math.Round(f.Pos.X)), int(math.Round(f.Pos.Z))}
		if other, ok := spots[k]; ok {
			t.Errorf("%s and %s stand on the same spot %v", f.ID, other, k)
		}
		spots[k] = string(f.ID)
	}
	if len(spots) < 20 {
		t.Errorf("only %d people on the docks, want the cast", len(spots))
	}
}
