package main

// actor_view_test.go: Hamr World draws one read-only view of the zone's actors,
// built from the same facts the server acts on -- no local AI, no second copy.

import (
	"testing"
	"time"

	"dragonsnshit/server/actor"
)

func TestActorView_ShowsTheZonesHeroesAndMobsFromTheirOwnState(t *testing.T) {
	p, _ := svZoneWorld(t)
	p.hp, p.maxHP = 500, 500
	peer := spawnPlayerActor(t, p, "peer", "Emily", p.zoneID)
	m := spawnActorTestMob(t, p, "view-worm", 70)
	peer.combat.TargetMobID = m.ID

	now := time.Now()
	v := p.ActorView(now)
	if v.Zone != p.zoneID {
		t.Fatalf("view zone = %d, want %d", v.Zone, p.zoneID)
	}
	if len(v.Actors) < 3 {
		t.Fatalf("actors = %d, want at least the caller, the peer and the worm", len(v.Actors))
	}
	for i := 1; i < len(v.Actors); i++ {
		if v.Actors[i-1].ID >= v.Actors[i].ID {
			t.Fatalf("actors are not sorted by ID at %d: %q then %q", i, v.Actors[i-1].ID, v.Actors[i].ID)
		}
	}
	for _, id := range []actor.ID{m.ActorID(), peer.ActorID(), p.ActorID()} {
		if _, ok := v.Actor(id); !ok {
			t.Fatalf("%q is missing from its zone's view", id)
		}
	}

	if f, ok := v.Actor(m.ActorID()); !ok || f.Kind != actor.KindMob || f.HP != 70 || f.State != "idle" {
		t.Fatalf("mob facts in the view = %+v/%v", f, ok)
	}
	f, ok := v.Actor(peer.ActorID())
	if !ok || f.Kind != actor.KindPlayer || f.Name != "Emily" || f.HP != 300 || f.MaxHP != 500 {
		t.Fatalf("peer facts in the view = %+v/%v", f, ok)
	}
	if f.Target != actor.MobID(m.ID) {
		t.Fatalf("peer target = %q, want %q", f.Target, actor.MobID(m.ID))
	}
	if self, ok := v.Actor(p.ActorID()); !ok || self.HP != 500 {
		t.Fatalf("the caller's own facts are missing: %+v/%v", self, ok)
	}

	// Rebuilding reads the authority again: a knocked out peer and a worm that
	// moved to another scene show up without any cached view being edited.
	peer.hp = 0
	m.SceneID = p.zoneID + 1
	v2 := p.ActorView(now)
	if f, _ := v2.Actor(peer.ActorID()); f.State != "dead" {
		t.Fatalf("peer state after knockout = %q", f.State)
	}
	if _, ok := v2.Actor(m.ActorID()); ok {
		t.Fatal("a mob in another scene stayed in the zone's view")
	}
}

func TestActorView_LeavesOtherZonesOutAndIsASnapshot(t *testing.T) {
	p, _ := svZoneWorld(t)
	peer := spawnPlayerActor(t, p, "peer", "Emily", p.zoneID)
	spawnPlayerActor(t, p, "far", "Far", p.zoneID+1)
	spawnActorTestMob(t, p, "here-worm", 40)

	v := p.ActorView(time.Now())
	if _, ok := v.Actor(actor.PlayerID("far")); ok {
		t.Fatal("a hero in another zone reached the view")
	}
	for _, f := range v.Actors {
		if f.Zone != p.zoneID {
			t.Fatalf("actor %q is from zone %d, want %d", f.ID, f.Zone, p.zoneID)
		}
	}

	// The view is what was handed over, not a live handle: moving the peer
	// afterwards does not rewrite it.
	peer.pos.X = 100
	if f, _ := v.Actor(peer.ActorID()); f.Pos.X == 100 {
		t.Fatal("the view followed a position change after it was built")
	}
}
