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
	"fmt"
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

// svActorsChunk is the most entry text one SVACTORS line carries. It leaves room
// for the tag, zone, chunk counter and separators inside the client's 1023-byte
// line buffer (the same budget svChunks uses).
const svActorsChunk = 900

// svActorsLines encodes p's zone view into one or more SVACTORS lines. Chunk
// boundaries always fall between entries, so a client concatenating the chunks'
// entry text in order has exactly the string actor.DecodeView expects.
func svActorsLines(v actor.View) []string {
	var groups [][]string
	cur, size := []string{}, 0
	for _, f := range v.Actors {
		part := actor.EncodeFacts(f)
		if size > 0 && size+1+len(part) > svActorsChunk {
			groups = append(groups, cur)
			cur, size = []string{}, 0
		}
		if size > 0 {
			size++
		}
		cur = append(cur, part)
		size += len(part)
	}
	groups = append(groups, cur)
	out := make([]string, len(groups))
	for i, g := range groups {
		out[i] = fmt.Sprintf("SVACTORS %d %d/%d %s", v.Zone, i, len(groups), strings.Join(g, ";"))
	}
	return out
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
