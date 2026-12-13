package main

// actor_http.go -- the actor view on the world API, for a server that is not a
// MUD client.
//
// Hamr World reads SVACTORS on its own session (actor_view.go). A separate
// server -- SHANKPIT -- has no session, so it polls this endpoint instead:
//
//	GET /actors?zone=<n>   the zone's live view, framed as SVACTORS lines
//
// The handler is server/actortransport's, and the view is built here from the
// same live state ActorView reads: gw.players and gw.mobRegs, through each
// authority's own facts. It holds gw.mu only long enough to copy the facts, and
// it can not change an actor.

import (
	"net/http"
	"time"

	"dragonsnshit/server/actor"
	"dragonsnshit/server/actortransport"
	"dragonsnshit/server/gameclock"
)

// zoneActorFacts gathers one zone's facts: every player in it and every mob in
// its registry. Must be called with gw.mu held.
func zoneActorFacts(zone int, now time.Time) []actor.Facts {
	facts := make([]actor.Facts, 0, len(gw.players))
	for _, o := range gw.players {
		if o == nil || o.zoneID != zone {
			continue
		}
		facts = append(facts, o.ActorFacts(now))
	}
	if reg := gw.mobRegs[zone]; reg != nil {
		for _, id := range reg.All() {
			m, ok := reg.Get(id)
			if !ok {
				continue
			}
			facts = append(facts, m.ActorFacts())
		}
	}
	facts = append(facts, zoneNPCFacts(zone)...) // npc_actor.go: the zone's townspeople
	return facts
}

// actorViewForZone builds a zone's view from live state for the transport.
// A zone with no mob registry is unknown to this server.
func actorViewForZone(zone int) (actor.View, bool) {
	gw.mu.Lock()
	defer gw.mu.Unlock()
	if gw.mobRegs[zone] == nil {
		return actor.View{}, false
	}
	return actor.BuildView(zone, zoneActorFacts(zone, gameclock.Now())), true
}

// actorViewSource is the transport's view of this server.
type actorViewSource struct{}

func (actorViewSource) ActorView(zone int) (actor.View, bool) { return actorViewForZone(zone) }

// actorTransportHandler serves GET /actors?zone=<n>.
func actorTransportHandler() http.Handler {
	return actortransport.Handler(actorViewSource{})
}
