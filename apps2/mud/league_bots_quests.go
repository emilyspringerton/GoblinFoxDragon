package main

// league_bots_quests.go -- the league bots take quests (founder 2026-12-15: "bring SHANKPIT Archipelago alive via GFD
// actors and NPCs and quests via Handington Docks").
//
// Once per decision (leagueBotAct, every 4 s), a bot that is not on a trip talks to the quest givers standing in its zone
// through the actor API -- the same talk / quest_accept / quest_turn_in requests any client sends an NPC (npc_actor.go), so
// the quest journal stays the one authority -- and takes at most one quest action:
//   - a quest it is ready to hand in, it hands in;
//   - otherwise, holding fewer than leagueBotQuestMax active quests, it takes the first quest it can.
//
// Quests are paced the FFXI way (server/quest/pacing.go): a quest the bot is not yet level for, or that waits on the day or the
// hour, is not offered to it as available, so it simply comes back to it on a later decision. A quest that sends it to talk to
// someone in the zone, it talks to.
//
// It does not go looking for a quest's mobs or items: its fights and the drops it picks up already advance the journal (a
// kill quest counts kills of that kind, an item quest checks the bag at hand-in). So a bot on the docks registers in
// Dockwarden Ysolde's ledger, clears harbour crabs, and the Untouchables' chain opens to it the same way it opens to a person.

import (
	"time"

	"dragonsnshit/server/actor"
	"dragonsnshit/server/quest"
)

const leagueBotQuestMax = 2 // active quests a bot holds before it stops taking more

// leagueBotQuests takes at most one quest action for bot p and names it ("turn in <id>", "accept <id>", or ""). Caller holds
// gw.mu.
func leagueBotQuests(p *player, now time.Time) string {
	if p.questJournal == nil {
		return ""
	}
	self := p.ActorID()
	type offer struct {
		npc actor.ID
		q   actor.QuestOffer
	}
	// the people the bot's quests send it to (pacing.go Visits): talking to one counts the visit, as for a person
	visit := map[actor.ID]bool{}
	for id := range p.questJournal.Active {
		for _, npc := range p.questJournal.VisitsLeft(id) {
			visit[actor.NPCID(npc)] = true
		}
	}
	var ready, open []offer
	for _, f := range zoneNPCFacts(p.zoneID) {
		if !hasAction(f.Actions, actor.ActionQuestAccept) && !visit[f.ID] {
			continue
		}
		res := applyActor(p, actor.Request{Actor: f.ID, By: self, Action: actor.ActionTalk}, now)
		if !res.Accepted {
			continue // e.g. its fame gate
		}
		for _, q := range res.Quests {
			switch quest.Status(q.Status) {
			case quest.StatusReady:
				ready = append(ready, offer{f.ID, q})
			case quest.StatusAvailable:
				open = append(open, offer{f.ID, q})
			}
		}
	}
	if len(ready) > 0 {
		o := ready[0]
		if applyActor(p, actor.Request{Actor: o.npc, By: self, Action: actor.ActionQuestTurnIn, Quest: o.q.ID}, now).Accepted {
			return "turn in " + o.q.ID
		}
		return ""
	}
	if len(open) > 0 && len(p.questJournal.Active) < leagueBotQuestMax {
		o := open[0]
		if applyActor(p, actor.Request{Actor: o.npc, By: self, Action: actor.ActionQuestAccept, Quest: o.q.ID}, now).Accepted {
			return "accept " + o.q.ID
		}
	}
	return ""
}

// hasAction: acts includes a.
func hasAction(acts []actor.Action, a actor.Action) bool {
	for _, x := range acts {
		if x == a {
			return true
		}
	}
	return false
}
