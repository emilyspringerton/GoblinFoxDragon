package main

// npc_actor.go -- townspeople in the actor view (SHANKPIT Archipelago lore,
// docs/SHANKPIT_ARCHIPELAGO_LORE.md: the cast stand on the docks).
//
// Every npcDef is an observe-only actor (actor.KindNPC, id "npc:<npc id>") in
// its zone's view, so Hamr World and SHANKPIT see the same people the MUD's
// `talk` does. An NPC has no AI, health or target: State is always "idle" and
// HP/MaxHP are 0. Talking, buying and taking quests stay the MUD's commands.
//
// Where an NPC stands: npcStand when it has a hand-placed spot, otherwise an
// even ring npcRingRadius GFD units around its zone's spawn point, in npcs
// order, so the layout is the same on every server and every frame.

import (
	"math"
	"strings"
	"time"

	"dragonsnshit/server/actor"
	"dragonsnshit/server/mob"
)

// npcRingRadius keeps townspeople near the arrival point and inside the docks'
// harbour-crab ring (15).
const npcRingRadius = 8.0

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
	a := 2 * math.Pi * float64(idx) / float64(max(count, 1))
	return mob.Pos{X: sx + npcRingRadius*math.Cos(a), Y: sy, Z: sz + npcRingRadius*math.Sin(a)}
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
