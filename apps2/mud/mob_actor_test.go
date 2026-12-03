package main

import (
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/actor"
	"dragonsnshit/server/mob"
)

func spawnActorTestMob(t *testing.T, p *player, id string, hp int) *mob.Mob {
	t.Helper()
	reg := gw.mobRegs[p.zoneID]
	if err := reg.Spawn(mob.Mob{
		ID: id, Kind: "worm", SceneID: p.zoneID,
		Pos: p.pos, HomePos: p.pos, HP: hp, MaxHP: hp,
		State: mob.StateIdle, AggroRange: mob.PassiveAggroRange, MeleeDamage: 1,
	}); err != nil {
		t.Fatalf("spawn %s: %v", id, err)
	}
	m, _ := reg.Get(id)
	return m
}

func TestMobActor_ObserveAndAttackThroughExistingCombat(t *testing.T) {
	p, out := svZoneWorld(t)
	p.hp, p.maxHP = 500, 500
	m := spawnActorTestMob(t, p, "actor-worm", 200)
	by := actor.PlayerID(p.slot)

	obs := applyMobActor(p, actor.Request{
		Actor: m.ActorID(), Action: actor.ActionObserve, By: by,
	}, time.Now())
	if !obs.Accepted || obs.Facts == nil {
		t.Fatalf("observe rejected: %+v", obs)
	}
	if obs.Facts.ID != "mob:actor-worm" || obs.Facts.HP != 200 || obs.Facts.MaxHP != 200 {
		t.Fatalf("observed facts = %+v", obs.Facts)
	}
	if obs.Facts.Zone != p.zoneID || obs.Facts.State != "idle" {
		t.Fatalf("observed zone/state = %d/%q", obs.Facts.Zone, obs.Facts.State)
	}

	atk := applyMobActor(p, actor.Request{
		Actor: m.ActorID(), Action: actor.ActionAttack, By: by,
	}, time.Now())
	if !atk.Accepted {
		t.Fatalf("attack rejected: %+v", atk)
	}
	if p.combat.TargetMobID != m.ID {
		t.Fatalf("target after actor attack = %q, want %q", p.combat.TargetMobID, m.ID)
	}
	out.Reset()
	svFlush(p, out)

	// The action only engages the existing path; swings are still the server's.
	// Resolve one through mob.Registry.TickPlayer -- the same ready-check, range
	// check and Hit the MUD's per-tick auto-attack uses -- with a clock advanced
	// past the swing timer, rather than sleeping in a unit test.
	before := m.HP
	start := time.Now()
	for i := 0; i < 5 && m.HP == before; i++ {
		res, _, err := gw.mobRegs[p.zoneID].TickPlayer(p.slot, p.combat, p.pos, p.zoneID, start.Add(time.Duration(i)*mob.DefaultPlayerSwingDelay))
		if err != nil {
			t.Fatalf("TickPlayer: %v", err)
		}
		if res.Dealt > 0 {
			break
		}
	}
	if m.HP >= before {
		t.Fatalf("mob HP still %d after engaging via the actor contract; the authoritative combat never applied damage", m.HP)
	}
}

func TestMobActor_RejectionsAreExplicitAndDoNotMutate(t *testing.T) {
	p, _ := svZoneWorld(t)
	p.hp, p.maxHP = 500, 500
	m := spawnActorTestMob(t, p, "actor-worm-2", 50)
	by := actor.PlayerID(p.slot)

	cases := []struct {
		name string
		req  actor.Request
		want actor.Reason
	}{
		{"move", actor.Request{Actor: m.ActorID(), Action: actor.ActionMove, By: by}, actor.ReasonUnsupported},
		{"unknown action", actor.Request{Actor: m.ActorID(), Action: "dance", By: by}, actor.ReasonUnsupported},
		{"unknown actor", actor.Request{Actor: "mob:missing", Action: actor.ActionObserve, By: by}, actor.ReasonUnknownActor},
		{"player id is not a mob", actor.Request{Actor: actor.PlayerID("actor-worm-2"), Action: actor.ActionObserve, By: by}, actor.ReasonUnknownActor},
		{"different caller", actor.Request{Actor: m.ActorID(), Action: actor.ActionAttack, By: actor.PlayerID("someone-else")}, actor.ReasonWrongActor},
	}
	for _, c := range cases {
		got := applyMobActor(p, c.req, time.Now())
		if got.Accepted || got.Reason != c.want {
			t.Errorf("%s: got accepted=%v reason=%q, want %q", c.name, got.Accepted, got.Reason, c.want)
		}
	}
	if p.combat.TargetMobID != "" {
		t.Fatalf("a rejected action set a target: %q", p.combat.TargetMobID)
	}

	m.State = mob.StateDead
	if got := applyMobActor(p, actor.Request{Actor: m.ActorID(), Action: actor.ActionAttack, By: by}, time.Now()); got.Accepted || got.Reason != actor.ReasonActorDead {
		t.Fatalf("dead mob attack: %+v, want actor_dead", got)
	}
	m.State = mob.StateBurrowed
	if got := applyMobActor(p, actor.Request{Actor: m.ActorID(), Action: actor.ActionAttack, By: by}, time.Now()); got.Accepted || got.Reason != actor.ReasonActorUntargetable {
		t.Fatalf("burrowed mob attack: %+v, want actor_untargetable", got)
	}
}

func TestMobActor_AttackDoesNotBypassTheServersRangeCheck(t *testing.T) {
	p, _ := svZoneWorld(t)
	p.hp, p.maxHP = 500, 500
	p.svSync = true // SURVIVAL: the client runs the hero in; the actor path only engages
	m := spawnActorTestMob(t, p, "range-worm", 400)
	m.Pos = mob.Pos{X: p.pos.X + 40, Y: p.pos.Y, Z: p.pos.Z + 40}

	atk := applyMobActor(p, actor.Request{
		Actor: m.ActorID(), Action: actor.ActionAttack, By: actor.PlayerID(p.slot),
	}, time.Now())
	if !atk.Accepted {
		t.Fatalf("engage rejected: %+v", atk)
	}
	if p.combat.TargetMobID != m.ID {
		t.Fatalf("target after engaging = %q, want %q", p.combat.TargetMobID, m.ID)
	}

	// The actor request only set the target. The authoritative tick still
	// refuses a swing at this distance -- the actor path did not turn into a
	// second combat implementation.
	start := time.Now()
	if _, _, err := gw.mobRegs[p.zoneID].TickPlayer(p.slot, p.combat, p.pos, p.zoneID, start); err != mob.ErrOutOfRange {
		t.Fatalf("out-of-range swing error = %v, want ErrOutOfRange", err)
	}
	if m.HP != 400 {
		t.Fatalf("an out-of-range swing dealt damage: hp %d", m.HP)
	}

	// Close the distance: the same target now lands through the ordinary tick.
	p.pos = m.Pos
	before := m.HP
	for i := 1; i <= 5 && m.HP == before; i++ {
		res, _, err := gw.mobRegs[p.zoneID].TickPlayer(p.slot, p.combat, p.pos, p.zoneID,
			start.Add(time.Duration(i)*mob.DefaultPlayerSwingDelay))
		if err != nil {
			t.Fatalf("in-range TickPlayer: %v", err)
		}
		if res.Dealt > 0 {
			break
		}
	}
	if m.HP >= before {
		t.Fatalf("the in-range swing never landed: hp %d", m.HP)
	}
}

func TestMobActor_AttackAfterTheAuthorityKilledTheTargetIsRefused(t *testing.T) {
	p, _ := svZoneWorld(t)
	p.hp, p.maxHP = 500, 500
	m := spawnActorTestMob(t, p, "doomed-worm", 1)
	by := actor.PlayerID(p.slot)

	atk := applyMobActor(p, actor.Request{Actor: m.ActorID(), Action: actor.ActionAttack, By: by}, time.Now())
	if !atk.Accepted {
		t.Fatalf("engage rejected: %+v", atk)
	}

	// Kill it through the registry's own Hit, not by writing StateDead: this is
	// the same death path the auto-attack tick uses.
	start := time.Now()
	for i := 1; i <= 5 && m.State != mob.StateDead; i++ {
		if _, _, err := gw.mobRegs[p.zoneID].TickPlayer(p.slot, p.combat, p.pos, p.zoneID,
			start.Add(time.Duration(i)*mob.DefaultPlayerSwingDelay)); err != nil {
			t.Fatalf("TickPlayer: %v", err)
		}
	}
	if m.State != mob.StateDead {
		t.Fatalf("the target never died through the authoritative combat: %+v", m)
	}

	if got := applyMobActor(p, actor.Request{Actor: m.ActorID(), Action: actor.ActionAttack, By: by}, time.Now()); got.Accepted || got.Reason != actor.ReasonActorDead {
		t.Fatalf("attack on an authoritatively dead target: accepted=%v reason=%q, want actor_dead", got.Accepted, got.Reason)
	}
}

func TestMobActor_ActorsInAnotherZoneAreNotAddressable(t *testing.T) {
	p, _ := svZoneWorld(t)
	p.hp, p.maxHP = 500, 500
	other := p.zoneID + 1
	reg := gw.mobRegs[other]
	if reg == nil {
		t.Fatalf("no registry for zone %d", other)
	}
	if err := reg.Spawn(mob.Mob{
		ID: "elsewhere-worm", Kind: "worm", SceneID: other,
		Pos: p.pos, HomePos: p.pos, HP: 10, MaxHP: 10, State: mob.StateIdle,
	}); err != nil {
		t.Fatalf("spawn: %v", err)
	}

	if got := applyMobActor(p, actor.Request{
		Actor: actor.MobID("elsewhere-worm"), Action: actor.ActionAttack, By: actor.PlayerID(p.slot),
	}, time.Now()); got.Accepted || got.Reason != actor.ReasonUnknownActor {
		t.Fatalf("cross-zone mob: accepted=%v reason=%q, want unknown_actor", got.Accepted, got.Reason)
	}
	if p.combat.TargetMobID != "" {
		t.Fatalf("a cross-zone request set a target: %q", p.combat.TargetMobID)
	}
}

func TestMobActor_ExistingMudAttackCommandStillWorks(t *testing.T) {
	p, out := svZoneWorld(t)
	p.hp, p.maxHP = 500, 500
	m := spawnActorTestMob(t, p, "actor-worm-3", 50)

	cmdAttack(p, m.ID)
	got := svFlush(p, out)
	if p.combat.TargetMobID != m.ID {
		t.Fatalf("cmdAttack target = %q, want %q", p.combat.TargetMobID, m.ID)
	}
	if !strings.Contains(got, "You target "+m.ID) {
		t.Fatalf("cmdAttack output lost its target message:\n%s", got)
	}
}
