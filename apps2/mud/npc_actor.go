package main

// npc_actor.go -- townspeople in the actor view (SHANKPIT Archipelago lore,
// docs/SHANKPIT_ARCHIPELAGO_LORE.md: the cast stand on the docks).
//
// Every npcDef is an actor (actor.KindNPC, id "npc:<npc id>") in its zone's
// view, so Hamr World and SHANKPIT see the same people the MUD's `talk` does.
// An NPC has no AI, health or target: State is always "idle" and HP/MaxHP are 0.
//
// A caller in the NPC's zone may observe it and talk to it. A quest giver also
// takes quest_accept and quest_turn_in for its own quests; those call the same
// questAccept/questTurnIn the quest-accept and quest-turn-in commands use
// (main.go), so the journal stays the one authority and the player reads the
// same messages either way. Buying stays the MUD's command.
//
// Where an NPC stands: npcStand when it has a hand-placed spot, otherwise on
// rings around its zone's spawn point, npcRingSize to a ring at 6, 9, 12 ...
// GFD units, in npcs order, so the layout is the same on every server and
// every frame.

import (
	"errors"
	"math"
	"strings"
	"time"

	"dragonsnshit/server/actor"
	"dragonsnshit/server/mob"
	"dragonsnshit/server/quest"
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
		Actions: npcActions(n),
	}
}

// npcActions are the requests NPC n takes: observe and talk, and the quest
// actions when it gives quests. The view is shared by everyone in the zone, so
// these say what the NPC can do; which of its quests a caller may take is the
// caller's own answer, from talk.
func npcActions(n *npcDef) []actor.Action {
	acts := []actor.Action{actor.ActionObserve, actor.ActionTalk}
	if len(questBank.ForNPC(n.ID)) > 0 {
		acts = append(acts, actor.ActionQuestAccept, actor.ActionQuestTurnIn)
	}
	return acts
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

// applyNPCActor answers a request addressed to an NPC from the same zone:
// observe, talk, and its quests.
func applyNPCActor(p *player, req actor.Request, _ time.Time) actor.Result {
	if req.By != "" && req.By != p.ActorID() {
		return actor.Reject(actor.ReasonWrongActor)
	}
	n := npcByID(strings.TrimPrefix(string(req.Actor), "npc:"))
	if n == nil || n.ZoneID != p.zoneID {
		return actor.Reject(actor.ReasonUnknownActor)
	}
	switch req.Action {
	case actor.ActionObserve:
		return actor.AcceptFacts(npcActorFacts(n))
	case actor.ActionTalk, actor.ActionQuestAccept, actor.ActionQuestTurnIn:
	default:
		return actor.Reject(actor.ReasonUnsupported)
	}
	// the talk command's reputation gate holds for every word said to the NPC
	if n.MinFameRank > 0 && !p.fameStore.MeetsRank(n.FameNation, n.MinFameRank) {
		return actor.Reject(actor.ReasonFameTooLow)
	}
	if req.Action == actor.ActionTalk {
		questVisit(p, n.ID) // quest_pacing.go: talking to someone a quest sent the caller to counts
		res := actor.AcceptFacts(npcActorFacts(n))
		res.Said = n.Greeting
		res.Quests = npcQuestOffers(p, n)
		return res
	}

	q, err := questBank.Get(req.Quest)
	if err != nil || q.GiverNPCID != n.ID {
		return actor.Reject(actor.ReasonUnknownQuest) // nothing is said: the request never reached the journal
	}
	if req.Action == actor.ActionQuestAccept {
		err = questAccept(p, q.ID)
	} else {
		err = questTurnIn(p, q.ID)
	}
	if err != nil {
		return actor.Reject(questReason(err))
	}
	res := actor.AcceptFacts(npcActorFacts(n))
	res.Quests = npcQuestOffers(p, n)
	return res
}

// npcQuestOffers is NPC n's quests as p stands with each, in the order they
// were written.
func npcQuestOffers(p *player, n *npcDef) []actor.QuestOffer {
	var out []actor.QuestOffer
	c := questCtx(p)
	for _, q := range questBank.ForNPC(n.ID) {
		out = append(out, actor.QuestOffer{ID: q.ID, Title: q.Title, Desc: q.Desc,
			Status: string(p.questJournal.StatusAt(q, p.inventory, c)),
			Note:   p.questJournal.Note(q, p.inventory, c, npcName)})
	}
	return out
}

// questReason maps the quest journal's decision onto the actor contract.
func questReason(err error) actor.Reason {
	switch {
	case errors.Is(err, quest.ErrLocked):
		return actor.ReasonQuestLocked
	case errors.Is(err, quest.ErrAlreadyActive):
		return actor.ReasonQuestActive
	case errors.Is(err, quest.ErrAlreadyDone):
		return actor.ReasonQuestDone
	case errors.Is(err, quest.ErrNotActive):
		return actor.ReasonQuestNotActive
	case errors.Is(err, quest.ErrNotComplete):
		return actor.ReasonQuestIncomplete
	case errors.Is(err, quest.ErrLevelTooLow):
		return actor.ReasonQuestLevel
	case errors.Is(err, quest.ErrNotYet):
		return actor.ReasonQuestWait
	case errors.Is(err, quest.ErrClosed):
		return actor.ReasonQuestClosed
	}
	return actor.ReasonUnknownQuest
}
