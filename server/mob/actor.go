package mob

import "dragonsnshit/server/actor"

// This file is the mob-to-actor adapter's read side: it presents a Mob that
// already exists in the Registry as an actor.Actor, using the mob's own fields
// and nothing else. No position, health, aggro or state is copied anywhere.
//
// The write side lives in apps2/mud/mob_actor.go, which routes an actor attack
// through the same ReadyToSwing/Hit path the MUD auto-attack loop uses. Keeping
// the two halves apart also keeps this package free of player/combat code it
// does not already own.

// ActorID is the mob's stable actor identity.
func (m *Mob) ActorID() actor.ID { return actor.MobID(m.ID) }

// actorActions reports the requests this mob currently accepts. Movement is
// absent by design: a mob chases, leashes and burrows under its own AI, so an
// external move would either duplicate that logic or bypass it.
func (m *Mob) actorActions() []actor.Action {
	actions := []actor.Action{actor.ActionObserve}
	if m.targetable() {
		actions = append(actions, actor.ActionAttack)
	}
	return actions
}

// ActorFacts returns the mob's current server-owned facts.
func (m *Mob) ActorFacts() actor.Facts {
	f := actor.Facts{
		ID:      m.ActorID(),
		Kind:    actor.KindMob,
		Name:    m.Label(),
		MobKind: m.Kind,
		Zone:    m.SceneID,
		Pos:     actor.Vec3{X: m.Pos.X, Y: m.Pos.Y, Z: m.Pos.Z},
		HP:      m.HP,
		MaxHP:   m.MaxHP,
		State:   m.State.String(),
		Actions: m.actorActions(),
	}
	if m.AggroSlot != "" {
		f.Target = actor.PlayerID(m.AggroSlot)
	}
	return f
}

// ActorFacts looks up one actor identity in this registry. The bool is false
// when the identity is not a mob in this registry, including when it names a
// player or another actor kind.
func (reg *Registry) ActorFacts(id actor.ID) (actor.Facts, bool) {
	m, ok := reg.actorMob(id)
	if !ok {
		return actor.Facts{}, false
	}
	return m.ActorFacts(), true
}

// actorMob resolves a namespaced actor identity back to the registry's mob.
func (reg *Registry) actorMob(id actor.ID) (*Mob, bool) {
	const prefix = "mob:"
	s := string(id)
	if len(s) <= len(prefix) || s[:len(prefix)] != prefix {
		return nil, false
	}
	return reg.Get(s[len(prefix):])
}
