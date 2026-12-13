package main

// npc_actor.go -- townspeople in the actor view (SHANKPIT Archipelago lore,
// docs/SHANKPIT_ARCHIPELAGO_LORE.md: the cast stand on the docks).
//
// Every npcDef is an observe-only actor (actor.KindNPC, id "npc:<npc id>") in
// its zone's view, so Hamr World and SHANKPIT see the same people the MUD's
// `talk` does. An NPC has no AI, health or target: State is always "idle" and
// HP/MaxHP are 0. Talking, buying and taking quests stay the MUD's commands.
//
// Where an NPC stands: npcStand when it has a hand-placed spot, otherwise on
// rings around its zone's spawn point, npcRingSize to a ring at 6, 9, 12 ...
// GFD units, in npcs order, so the layout is the same on every server and
// every frame.

import (
	"math"
	"strings"
	"time"

	"dragonsnshit/server/actor"
	"dragonsnshit/server/mob"
)

// The rings keep townspeople near the arrival point; the first three (24
// people) are inside the docks' harbour-crab ring (15).
const (
	npcRingSize  = 8
	npcRingFirst = 6.0
	npcRingStep  = 3.0
)

// npcStand is a hand-placed spot for an NPC, in its zone's GFD units.
var npcStand = map[string]mob.Pos{}

// npcPos is where npc n stands.
func npcPos(n *npcDef) mob.Pos {
	if p, ok := npcStand[n.ID]; ok {
		return p
	}
	var sx, sy, sz float64
	if gw != nil && gw.zoneMgr != nil {
		if z, ok := gw.zoneMgr.Get(n.ZoneID); ok {
			sx, sy, sz = z.SpawnX, z.SpawnY, z.SpawnZ
		}
	}
	idx, count := 0, 0
	for i := range npcs {
		if npcs[i].ZoneID != n.ZoneID {
			continue
		}
		if npcs[i].ID == n.ID {
			idx = count
		}
		count++
	}
	ring, seat := idx/npcRingSize, idx%npcRingSize
	onRing := min(npcRingSize, count-ring*npcRingSize)
	r := npcRingFirst + npcRingStep*float64(ring)
	// each ring is turned half a seat from the one inside it, so nobody stands behind anybody
	a := 2*math.Pi*float64(seat)/float64(onRing) + math.Pi*float64(ring)/float64(npcRingSize)
	return mob.Pos{X: sx + r*math.Cos(a), Y: sy, Z: sz + r*math.Sin(a)}
}

// npcActorFacts is npc n's facts.
func npcActorFacts(n *npcDef) actor.Facts {
	p := npcPos(n)
	return actor.Facts{
		ID:      actor.NPCID(n.ID),
		Kind:    actor.KindNPC,
		Name:    n.Name,
		Zone:    n.ZoneID,
		Pos:     actor.Vec3{X: p.X, Y: p.Y, Z: p.Z},
		State:   "idle",
		Actions: []actor.Action{actor.ActionObserve},
	}
}

// zoneNPCFacts is every NPC standing in the zone.
func zoneNPCFacts(zone int) []actor.Facts {
	var out []actor.Facts
	for i := range npcs {
		if npcs[i].ZoneID == zone {
			out = append(out, npcActorFacts(&npcs[i]))
		}
	}
	return out
}

// applyNPCActor answers a request addressed to an NPC: observe from the same
// zone, nothing else.
func applyNPCActor(p *player, req actor.Request, _ time.Time) actor.Result {
	if req.By != "" && req.By != p.ActorID() {
		return actor.Reject(actor.ReasonWrongActor)
	}
	n := npcByID(strings.TrimPrefix(string(req.Actor), "npc:"))
	if n == nil || n.ZoneID != p.zoneID {
		return actor.Reject(actor.ReasonUnknownActor)
	}
	if req.Action != actor.ActionObserve {
		return actor.Reject(actor.ReasonUnsupported)
	}
	return actor.AcceptFacts(npcActorFacts(n))
}
