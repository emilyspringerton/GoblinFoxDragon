package main

// mob_actor.go -- the write half of the GFD mob-to-actor adapter.
//
// The read half is server/mob/actor.go: a registered mob reports its own facts
// under a stable actor identity. This file routes a typed actor action at one of
// those mobs without creating a second combat implementation:
//
//	observe   returns server/mob's facts
//	attack    runs the same `attack <id>` path a MUD player uses (cmdAttack):
//	          target selection, range/auto-approach, tagging, then the ordinary
//	          auto-attack tick's swing, TP, enmity, loot and kill credit
//	move      refused: a mob's movement belongs to its AI (chase, leash,
//	          burrow travel), so accepting a move here would either duplicate
//	          that logic or bypass it
//
// Nothing in this file owns mob position, health, aggro or combat state; it reads
// and calls the existing authority.

import (
	"time"

	"dragonsnshit/server/actor"
	"dragonsnshit/server/mob"
)

// mobActorInZone resolves a namespaced actor identity against the player's
// current zone. A mob in another zone is not addressable from here, which keeps
// a caller from reaching across the world with an actor ID alone.
func mobActorInZone(p *player, id actor.ID) (*mob.Mob, *mob.Registry, bool) {
	const prefix = "mob:"
	s := string(id)
	if len(s) <= len(prefix) || s[:len(prefix)] != prefix {
		return nil, nil, false
	}
	reg := gw.mobRegs[p.zoneID]
	if reg == nil {
		return nil, nil, false
	}
	m, ok := reg.Get(s[len(prefix):])
	return m, reg, ok
}

// applyMobActor performs one typed action against an existing GFD mob.
func applyMobActor(p *player, req actor.Request, now time.Time) actor.Result {
	if req.By != "" && req.By != actor.PlayerID(p.slot) {
		return actor.Reject(actor.ReasonWrongActor)
	}
	m, _, ok := mobActorInZone(p, req.Actor)
	if !ok {
		return actor.Reject(actor.ReasonUnknownActor)
	}

	switch req.Action {
	case actor.ActionObserve:
		return actor.AcceptFacts(m.ActorFacts())

	case actor.ActionMove:
		return actor.Reject(actor.ReasonUnsupported)

	case actor.ActionAttack:
		switch m.State {
		case mob.StateDead:
			return actor.Reject(actor.ReasonActorDead)
		case mob.StateBurrowed:
			return actor.Reject(actor.ReasonActorUntargetable)
		}
		// The swing itself is not resolved here: cmdAttack is the server's one
		// "engage this mob" path, and the ordinary tick resolves the swings
		// afterwards. Re-implementing ReadyToSwing/Hit/damage/TP/enmity here
		// would be the second combat implementation this slice must not create.
		cmdAttack(p, m.ID)
		if p.combat.TargetMobID != m.ID {
			return actor.Reject(actor.ReasonNotTargeting)
		}
		facts := m.ActorFacts()
		return actor.Result{Accepted: true, Facts: &facts}

	default:
		return actor.Reject(actor.ReasonUnsupported)
	}
}
