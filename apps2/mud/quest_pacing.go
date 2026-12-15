package main

// quest_pacing.go -- the MUD's side of FFXI-style quest pacing (server/quest/pacing.go): the hero's level and the game clock
// every quest gate reads, and the people a quest sends the hero to.

import (
	"dragonsnshit/server/gameclock"
	"dragonsnshit/server/quest"
)

// questCtx is what quest gates read about p: its level and the game clock.
func questCtx(p *player) quest.Ctx {
	lvl := 1
	if p.charXP != nil && p.charXP.Level > 0 {
		lvl = p.charXP.Level
	}
	return quest.Ctx{Level: lvl, Now: gameclock.Now()}
}

// npcName is the name a player knows an NPC id by.
func npcName(id string) string {
	if n := npcByID(id); n != nil {
		return n.Name
	}
	return id
}

// questVisit records that p talked to npcID for every active quest that sent p there, and shows what they say. It returns
// those lines (svsay.go puts them in the dialogue box). The text talk command and an NPC actor's talk both call it.
func questVisit(p *player, npcID string) []string {
	if p.questJournal == nil {
		return nil
	}
	var said []string
	hit := p.questJournal.RecordVisit(npcID)
	for _, id := range hit {
		q, err := questBank.Get(id)
		if err != nil {
			continue
		}
		for _, v := range q.Visits {
			if v.NPC == npcID {
				p.sendf("  %s", v.Line)
				said = append(said, v.Line)
			}
		}
		if len(p.questJournal.VisitsLeft(id)) == 0 {
			p.sendf("  [Quest] %s — go back to %s.", q.Title, npcName(q.GiverNPCID))
			if len(said) > 0 {
				said[len(said)-1] += " (" + q.Title + ": go back to " + npcName(q.GiverNPCID) + ".)"
			}
		}
	}
	if len(hit) > 0 {
		saveQuestJournal(p)
	}
	return said
}
