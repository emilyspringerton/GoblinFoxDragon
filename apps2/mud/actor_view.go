package main

// actor_view.go -- the server-owned view Hamr World draws.
//
// server/actor.BuildView shapes facts into a read-only scene view; this file
// gathers the facts for one hero's zone (and every NPC standing in it, npc_actor.go): every mob in the zone from its
// mob.Registry and every hero in it from gw.players. Each fact is read through
// that authority's own adapter (server/mob/actor.go, player_actor.go) and the
// view is rebuilt from live state every time, so Hamr World sees the server's
// positions, health, states and targets without a local AI and without a second
// copy to keep in step.
//
// The view's wire form is actor.EncodeView (server/actor/wire.go). It rides its
// own line, separate from the existing ones:
//
//   server -> client   SVACTORS <zone> <i>/<n> <entries>   one zone snapshot, split across
//                      n lines when it would not fit the client's 1023-byte buffer. An
//                      entry is server/actor's own encoding:
//                      "id,kind,name,mobkind,x,y,z,hp,maxhp,state,target,actions" joined by
//                      ';', actions '+'-joined. Strings are percent-escaped.
//
// It is sent to a SURVIVAL client (svSync) on arrival in a zone and then once
// per tick whenever it changed, so the client can rebuild its scene from the
// server's facts. SVMOBS, SVPEERS and SVROSTER are untouched: this adds a line,
// it does not replace their existing use. Dead and burrowed actors are included
// with their state, so the client decides how to draw them (SVROSTER already
// drops the dead from the mob-button column). The caller must hold gw.mu.

import (
	"strings"
	"time"

	"dragonsnshit/server/actor"
)

// ActorView returns the actors in p's zone: the heroes in it, p included, and
// its mobs, sorted by actor ID.
func (p *player) ActorView(now time.Time) actor.View {
	if p == nil {
		return actor.View{}
	}
	return actor.BuildView(p.zoneID, zoneActorFacts(p.zoneID, now))
}

// svActorsLines encodes a zone view into one or more SVACTORS lines. The
// framing is server/actor's (EncodeViewLines), so an out-of-process reader
// reassembles this page's lines with exactly the decoder a client uses.
func svActorsLines(v actor.View) []string {
	return actor.EncodeViewLines("SVACTORS", v)
}

// svSendActors sends p's zone view when it changed (force: send anyway). gw.mu
// held. A text player never receives it.
func svSendActors(p *player, now time.Time, force bool) {
	if p == nil || !p.svSync {
		return
	}
	lines := svActorsLines(p.ActorView(now))
	joined := strings.Join(lines, "\n")
	if !force && joined == p.svActorsLast {
		return
	}
	p.svActorsLast = joined
	for _, line := range lines {
		p.send(line)
	}
}
