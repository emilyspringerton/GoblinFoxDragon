package main

// npc_actor_test.go: the docks' townspeople are observe-only actors in the
// zone view, standing apart from each other near the arrival point.

import (
	"math"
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
			len(f.Actions) != 1 || f.Actions[0] != actor.ActionObserve {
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

func TestNPCActors_AreObserveOnlyAndZoneLocal(t *testing.T) {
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
