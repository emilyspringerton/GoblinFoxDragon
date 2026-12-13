package main

// player_actor.go -- players as actors in the same contract as GFD's mobs.
//
// server/mob/actor.go already presents a registered mob (e517e79) and
// mob_actor.go routes actions at it (5632b07). This file presents a live
// *player the same way: every fact is read from the fields the rest of the
// server already owns (zoneID, pos, hp, maxHP, combat.TargetMobID, castingSpell)
// so there is no second copy and nothing to keep in step. A hero and a monster
// then look the same to a caller -- which is what Hamr World and the party work
// need -- without inventing a second hero model.
//
// Actions a player accepts:
//
//	observe       accepted; returns the facts below
//	party_*       accepted when the caller's party permits it; the existing
//	              invite/accept/leave commands stay the authority
//	loot / pass   accepted for an item of a treasure pool the caller is
//	              eligible for; the pool commands stay the authority
//	attack        refused unsupported. GFD's only player-versus-player damage is
//	              a duel (server/duel: non-lethal, ended by ReportHP) and an
//	              avatar's status effects against the duel opponent. A plain
//	              auto-attack against a player would be a second PvP combat
//	              implementation and would bypass the duel lifecycle, so it is
//	              refused rather than half-wired.
//	move          refused unsupported. A GUI player's position is reported by
//	              the client (svpos) and clamped by the server's speed rule; a
//	              text player moves only through the MUD's own commands. An actor
//	              move would be a second movement authority.
//
// A player attacking a mob is not an action on that player: it is a request
// whose Actor names the mob and whose By names the player, and it takes
// applyMobActor's existing cmdAttack path. applyActor is the one entry point
// that sends either kind where it belongs.

import (
	"strings"
	"time"

	"dragonsnshit/server/actor"
)

// ActorID is the player's stable actor identity.
func (p *player) ActorID() actor.ID { return actor.PlayerID(p.slot) }

// playerActorState is the lifecycle word a player reports. GFD keeps a knocked
// out hero at 0 HP (svpeers.go draws it the same way), and a cast in flight is
// a real, observable state the client is waiting on.
func playerActorState(p *player, now time.Time) string {
	switch {
	case p.hp <= 0:
		return "dead"
	case p.castingSpell != "" && now.Before(p.castingCompletesAt):
		return "casting"
	default:
		return "idle"
	}
}

// ActorFacts returns the player's current server-owned facts, read live.
func (p *player) ActorFacts(now time.Time) actor.Facts {
	f := actor.Facts{
		ID:    p.ActorID(),
		Kind:  actor.KindPlayer,
		Name:  p.name,
		Zone:  p.zoneID,
		Pos:   actor.Vec3{X: p.pos.X, Y: p.pos.Y, Z: p.pos.Z},
		HP:    p.hp,
		MaxHP: p.maxHP,
		State: playerActorState(p, now),
		Actions: []actor.Action{
			actor.ActionObserve,
			actor.ActionPartyInvite,
			actor.ActionPartyAccept,
			actor.ActionPartyLeave,
		},
	}
	// A treasure pool is only lotable while one is open and this player is in
	// it: the advertised actions are read live, like every other fact.
	if gw != nil && findActivePool(p) != nil {
		f.Actions = append(f.Actions, actor.ActionLoot, actor.ActionPass)
	}
	if p.combat != nil && p.combat.TargetMobID != "" {
		f.Target = actor.MobID(p.combat.TargetMobID)
	}
	return f
}

// playerActorInZone resolves a namespaced player identity against p's current
// zone. A hero in another zone is not addressable from here, keeping a caller
// from reaching across the world with an actor ID alone.
func playerActorInZone(p *player, id actor.ID) (*player, bool) {
	o, ok := playerActorByID(id)
	if !ok || o.zoneID != p.zoneID {
		return nil, false
	}
	return o, true
}

// applyPlayerActor performs one typed action against an existing player.
func applyPlayerActor(p *player, req actor.Request, now time.Time) actor.Result {
	if req.By != "" && req.By != p.ActorID() {
		return actor.Reject(actor.ReasonWrongActor)
	}
	o, ok := playerActorInZone(p, req.Actor)
	if !ok {
		return actor.Reject(actor.ReasonUnknownActor)
	}

	switch req.Action {
	case actor.ActionObserve:
		return actor.AcceptFacts(o.ActorFacts(now))

	case actor.ActionAttack, actor.ActionMove:
		return actor.Reject(actor.ReasonUnsupported)

	default:
		return actor.Reject(actor.ReasonUnsupported)
	}
}

// applyActor routes a typed action to whichever actor kind the identity names.
// A mob keeps its own AI, position, health and combat; a player keeps the
// server's own zone, position and vitals; party membership and shared loot go
// to the party and pool commands. This function only chooses between the
// adapters.
func applyActor(p *player, req actor.Request, now time.Time) actor.Result {
	switch req.Action {
	case actor.ActionPartyInvite, actor.ActionPartyAccept, actor.ActionPartyLeave,
		actor.ActionLoot, actor.ActionPass:
		return applyPartyActor(p, req, now)
	}

	s := string(req.Actor)
	switch {
	case strings.HasPrefix(s, "mob:"):
		return applyMobActor(p, req, now)
	case strings.HasPrefix(s, "player:"):
		return applyPlayerActor(p, req, now)
	case strings.HasPrefix(s, "npc:"):
		return applyNPCActor(p, req, now)
	}
	return actor.Reject(actor.ReasonUnknownActor)
}
