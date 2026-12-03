package main

import (
	"testing"
	"time"

	"dragonsnshit/server/actor"
	"dragonsnshit/server/mob"
)

func spawnPlayerActor(t *testing.T, p *player, slot, name string, zone int) *player {
	t.Helper()
	o := newTestPlayer()
	o.slot, o.name, o.zoneID = slot, name, zone
	o.hp, o.maxHP = 300, 500
	o.pos = mob.Pos{X: 4, Y: 0, Z: 6}
	o.combat = &mob.PlayerCombat{}
	gw.players[slot] = o
	return o
}

func TestPlayerActor_FactsTrackTheLivePlayer(t *testing.T) {
	p, _ := svZoneWorld(t)
	p.hp, p.maxHP = 500, 500
	o := spawnPlayerActor(t, p, "peer", "Emily", p.zoneID)
	m := spawnActorTestMob(t, p, "peer-worm", 60)
	o.combat.TargetMobID = m.ID
	now := time.Now()

	obs := applyActor(p, actor.Request{Actor: o.ActorID(), Action: actor.ActionObserve, By: p.ActorID()}, now)
	if !obs.Accepted || obs.Facts == nil {
		t.Fatalf("observe rejected: %+v", obs)
	}
	f := obs.Facts
	if f.ID != "player:peer" || f.Kind != actor.KindPlayer || f.Name != "Emily" {
		t.Fatalf("identity = %q/%q/%q, want player:peer/player/Emily", f.ID, f.Kind, f.Name)
	}
	if f.MobKind != "" {
		t.Fatalf("MobKind = %q, want empty for a player", f.MobKind)
	}
	if f.Zone != p.zoneID || f.Pos != (actor.Vec3{X: 4, Z: 6}) {
		t.Fatalf("zone/pos = %d/%+v, want %d/{4 0 6}", f.Zone, f.Pos, p.zoneID)
	}
	if f.HP != 300 || f.MaxHP != 500 {
		t.Fatalf("hp = %d/%d, want 300/500", f.HP, f.MaxHP)
	}
	if f.State != "idle" {
		t.Fatalf("state = %q, want idle", f.State)
	}
	if f.Target != "mob:peer-worm" {
		t.Fatalf("target = %q, want mob:peer-worm", f.Target)
	}
	for _, want := range []actor.Action{actor.ActionObserve, actor.ActionPartyInvite, actor.ActionPartyAccept, actor.ActionPartyLeave} {
		if !hasAction(f.Actions, want) {
			t.Fatalf("actions = %v, want %s", f.Actions, want)
		}
	}
	if hasAction(f.Actions, actor.ActionAttack) || hasAction(f.Actions, actor.ActionMove) {
		t.Fatalf("actions = %v, want no attack or move on a player", f.Actions)
	}

	// The facts are a view of the live player, not a snapshot: the same ID
	// keeps reporting whatever the authority says next.
	o.hp, o.castingSpell = 120, "Cure"
	o.castingCompletesAt = now.Add(time.Second)
	if got := applyActor(p, actor.Request{Actor: o.ActorID(), Action: actor.ActionObserve}, now); !got.Accepted ||
		got.Facts.ID != f.ID || got.Facts.HP != 120 || got.Facts.State != "casting" {
		t.Fatalf("facts did not track the player: %+v", got.Facts)
	}
	if got := applyActor(p, actor.Request{Actor: o.ActorID(), Action: actor.ActionObserve}, now.Add(2*time.Second)); !got.Accepted ||
		got.Facts.State != "idle" {
		t.Fatalf("a finished cast still reports %q", got.Facts.State)
	}
	o.hp = 0
	if got := applyActor(p, actor.Request{Actor: o.ActorID(), Action: actor.ActionObserve}, now); !got.Accepted ||
		got.Facts.State != "dead" {
		t.Fatalf("a knocked out player reports %q", got.Facts.State)
	}
}

func TestPlayerActor_AttacksOnPlayersAreRefusedAndChangeNothing(t *testing.T) {
	p, _ := svZoneWorld(t)
	p.hp, p.maxHP = 500, 500
	o := spawnPlayerActor(t, p, "peer", "Emily", p.zoneID)
	now := time.Now()

	for _, action := range []actor.Action{actor.ActionAttack, actor.ActionMove, "dance"} {
		got := applyActor(p, actor.Request{Actor: o.ActorID(), Action: action, By: p.ActorID()}, now)
		if got.Accepted || got.Reason != actor.ReasonUnsupported {
			t.Errorf("%s on a player: accepted=%v reason=%q, want unsupported", action, got.Accepted, got.Reason)
		}
	}

	cases := []struct {
		name string
		req  actor.Request
		want actor.Reason
	}{
		{"unknown actor", actor.Request{Actor: "player:missing", Action: actor.ActionObserve, By: p.ActorID()}, actor.ReasonUnknownActor},
		{"mob id through the player adapter", actor.Request{Actor: actor.MobID("peer-worm"), Action: actor.ActionObserve, By: p.ActorID()}, actor.ReasonUnknownActor},
		{"different caller", actor.Request{Actor: o.ActorID(), Action: actor.ActionObserve, By: actor.PlayerID("someone-else")}, actor.ReasonWrongActor},
		{"bare id", actor.Request{Actor: "peer", Action: actor.ActionObserve, By: p.ActorID()}, actor.ReasonUnknownActor},
	}
	for _, c := range cases {
		got := applyActor(p, c.req, now)
		if got.Accepted || got.Reason != c.want {
			t.Errorf("%s: accepted=%v reason=%q, want %q", c.name, got.Accepted, got.Reason, c.want)
		}
	}

	if o.hp != 300 || p.combat.TargetMobID != "" {
		t.Fatalf("a refusal changed state: peer hp %d, caller target %q", o.hp, p.combat.TargetMobID)
	}
	if o.combat.TargetMobID != "" {
		t.Fatalf("a refusal changed the peer's target: %q", o.combat.TargetMobID)
	}
}

func TestPlayerActor_PlayersAndMobsShareOneActionPath(t *testing.T) {
	p, _ := svZoneWorld(t)
	p.hp, p.maxHP = 500, 500
	o := spawnPlayerActor(t, p, "peer", "Emily", p.zoneID)
	m := spawnActorTestMob(t, p, "shared-worm", 80)

	// A player attacks a mob through the same entry point a mob observation
	// uses: the swing stays the server's own cmdAttack path.
	atk := applyActor(p, actor.Request{Actor: m.ActorID(), Action: actor.ActionAttack, By: p.ActorID()}, time.Now())
	if !atk.Accepted || atk.Facts == nil || atk.Facts.Kind != actor.KindMob {
		t.Fatalf("a player's attack on a mob was rejected: %+v", atk)
	}
	if p.combat.TargetMobID != m.ID {
		t.Fatalf("the caller targeted %q, want %q", p.combat.TargetMobID, m.ID)
	}

	// The same entry point observes another player in the zone.
	obs := applyActor(p, actor.Request{Actor: o.ActorID(), Action: actor.ActionObserve, By: p.ActorID()}, time.Now())
	if !obs.Accepted || obs.Facts.Kind != actor.KindPlayer || obs.Facts.Name != "Emily" {
		t.Fatalf("the peer's facts = %+v", obs.Facts)
	}

	// A player the caller cannot reach is not addressable.
	o2 := spawnPlayerActor(t, p, "far", "Far", p.zoneID+1)
	if got := applyActor(p, actor.Request{Actor: o2.ActorID(), Action: actor.ActionObserve, By: p.ActorID()}, time.Now()); got.Accepted || got.Reason != actor.ReasonUnknownActor {
		t.Fatalf("cross-zone player: %+v, want unknown_actor", got)
	}
}
