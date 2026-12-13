package main

import (
	"testing"

	"dragonsnshit/server/mob"
	"dragonsnshit/server/quest"
)

// The first-ship chain is done at Handington Docks: every mob it asks for spawns there, and its
// givers stand there.
func TestShipQuestsAreDoableAtTheDocks(t *testing.T) {
	docks := map[string]bool{}
	for _, m := range mob.OwlZoneMobs[zoneDocks] {
		docks[m.Kind] = true
	}
	if !docks["harbour-crab"] {
		t.Fatalf("no harbour crabs spawn at Handington Docks (zone %d)", zoneDocks)
	}
	for _, q := range quest.ShipQuests {
		if npc := npcByID(q.GiverNPCID); npc == nil || npc.ZoneID != zoneDocks {
			t.Errorf("%s: giver %q is not at the docks", q.ID, q.GiverNPCID)
		}
		for kind := range q.RequireKills {
			if !docks[kind] {
				t.Errorf("%s asks for %q, which does not spawn at the docks", q.ID, kind)
			}
		}
	}
}
