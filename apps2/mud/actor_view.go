package main

// actor_view.go -- the server-owned view Hamr World draws.
//
// server/actor.BuildView shapes facts into a read-only scene view; this file
// gathers the facts for one hero's zone: every mob in the zone from its
// mob.Registry and every hero in it from gw.players. Each fact is read through
// that authority's own adapter (server/mob/actor.go, player_actor.go) and the
// view is rebuilt from live state every time, so Hamr World sees the server's
// positions, health, states and targets without a local AI and without a second
// copy to keep in step.
//
// This is the view, not a new transport: the lines Hamr World already reads
// (SVMOBS, SVPEERS, SVROSTER) are untouched, and a wire form for this view is
// a separate follow-up. Dead and burrowed actors are included with their state,
// so the client decides how to draw them (SVROSTER already drops the dead from
// the mob-button column). The caller must hold gw.mu.

import (
	"time"

	"dragonsnshit/server/actor"
)

// ActorView returns the actors in p's zone: the heroes in it, p included, and
// its mobs, sorted by actor ID.
func (p *player) ActorView(now time.Time) actor.View {
	if p == nil {
		return actor.View{}
	}
	facts := make([]actor.Facts, 0, len(gw.players))
	for _, o := range gw.players {
		if o == nil || o.zoneID != p.zoneID {
			continue
		}
		facts = append(facts, o.ActorFacts(now))
	}
	if reg := gw.mobRegs[p.zoneID]; reg != nil {
		for _, id := range reg.All() {
			m, ok := reg.Get(id)
			if !ok {
				continue
			}
			facts = append(facts, m.ActorFacts())
		}
	}
	return actor.BuildView(p.zoneID, facts)
}
