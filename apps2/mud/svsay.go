package main

// svsay.go -- what an NPC says, as pages for a SURVIVAL client's dialogue box (founder 2026-12-15: "make sure that in the quests when
// they talk we can see the text displayed on the screen like a video game").
//
//   server -> client   SVSAY <npc id> <name> <text> [<reply>=<command> ...]
//
// Every field is query-escaped (no spaces on the wire; `+` is a space). One line is one thing the NPC says; the client (PARENA
// stdlib/netkit/host/nk_host_svsay.prn) wraps it into as many pages as it needs and shows the replies on the last. A reply is a label
// and the command the client sends when the hero picks it; an empty command just closes the box. The text MUD is untouched: everything
// here is also in the chat log, exactly as before, and only a SURVIVAL connection (p.svSync) gets SVSAY.
//
// The conversation, FFXI style:
//   F at an NPC (`talk <id>`)   the greeting, what anyone a quest sent the hero to says, why a quest is not open yet, and the replies:
//                               "Ask about: <quest>" for one the hero can take, "Hand in: <quest>" for one it can hand in, "Goodbye"
//   Ask about (`svtalk <npc> <quest>`)   the NPC tells the quest, what it wants and pays, then "Take it on" / "Not now"
//   Take it on / Hand in        the quest commands themselves (quest-accept / quest-turn-in): their answer is the NPC's next page

import (
	"fmt"
	"net/url"
	"sort"
	"strings"

	"dragonsnshit/server/quest"
)

// svReply is one reply the hero can pick: what the box shows and the command it sends ("" = just close).
type svReply struct{ Label, Cmd string }

// svSay sends one SVSAY line, to a SURVIVAL connection only.
func svSay(p *player, npcID, name, text string, replies ...svReply) {
	if p == nil || !p.svSync || strings.TrimSpace(text) == "" {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "SVSAY %s %s %s", url.QueryEscape(npcID), url.QueryEscape(name), url.QueryEscape(text))
	for _, r := range replies {
		label := strings.ReplaceAll(r.Label, "=", "-")
		if len(label) > 39 {
			label = label[:38] + "."
		}
		b.WriteString(" " + url.QueryEscape(label+"="+r.Cmd))
	}
	p.send(b.String())
}

// svSayQuest is a page from q's giver (its answer to taking or handing in q).
func svSayQuest(p *player, q *quest.Quest, text string) {
	if q == nil {
		return
	}
	svSay(p, q.GiverNPCID, npcName(q.GiverNPCID), text)
}

// svTalkPages is the rest of what n says when p talks to it, after its greeting (cmdTalk): the visit lines, a word on every quest of
// n's that is waiting on something, and the replies.
func svTalkPages(p *player, n *npcDef, visits []string) {
	if !p.svSync {
		return
	}
	pages := append([]string{n.Greeting}, visits...)
	var replies []svReply
	c := questCtx(p)
	for _, q := range questBank.ForNPC(n.ID) {
		note := p.questJournal.Note(q, p.inventory, c, npcName)
		switch p.questJournal.StatusAt(q, p.inventory, c) {
		case quest.StatusAvailable:
			replies = append(replies, svReply{"Ask about: " + q.Title, "svtalk " + n.ID + " " + q.ID})
		case quest.StatusReady:
			replies = append(replies, svReply{"Hand in: " + q.Title, "quest-turn-in " + q.ID})
		case quest.StatusActive:
			if note == "" {
				note = svQuestWants(p, q)
			}
			if note != "" {
				pages = append(pages, fmt.Sprintf("%s: %s.", q.Title, note))
			}
		case quest.StatusLevel, quest.StatusWaiting, quest.StatusClosed:
			pages = append(pages, fmt.Sprintf("%s: not yet. %s.", q.Title, svCap(note)))
		}
	}
	if len(replies) > 0 {
		replies = append(replies, svReply{"Goodbye", ""})
	}
	for i, pg := range pages {
		if i == len(pages)-1 {
			svSay(p, n.ID, n.Name, pg, replies...)
		} else {
			svSay(p, n.ID, n.Name, pg)
		}
	}
}

// cmdSvTalk is `svtalk <npc> <quest>`, the box's "Ask about": the NPC tells the quest and offers it.
func cmdSvTalk(p *player, npcID, questID string) {
	n := npcByID(npcID)
	q, err := questBank.Get(questID)
	if n == nil || n.ZoneID != p.zoneID || err != nil || q.GiverNPCID != n.ID {
		p.sendf("There is no such quest here.")
		p.prompt()
		return
	}
	p.sendf("\r\n%s: %s", q.Title, q.Desc)
	text := q.Desc
	if w := svQuestWants(p, q); w != "" {
		text += " " + svCap(w) + "."
	}
	if r := svQuestPays(q); r != "" {
		text += " Reward: " + r + "."
	}
	if len(q.Visits) > 0 {
		var who []string
		for _, v := range q.Visits {
			who = append(who, npcName(v.NPC))
		}
		text += " Talk to " + strings.Join(who, " and ") + " before you come back."
	}
	if st := p.questJournal.StatusAt(q, p.inventory, questCtx(p)); st != quest.StatusAvailable {
		svSay(p, n.ID, n.Name, text) // already taken, or no longer open: tell it, offer nothing
	} else {
		svSay(p, n.ID, n.Name, text, svReply{"Take it on", "quest-accept " + q.ID}, svReply{"Not now", ""})
	}
	p.prompt()
}

// svQuestWants is what q asks for that the hero has not done yet ("bring 3 Shell Fragment (you have 1), kill 8 harbour-crab (2 left)").
func svQuestWants(p *player, q *quest.Quest) string {
	var parts []string
	for _, id := range svSortedKeys(q.RequireItems) {
		need, have := q.RequireItems[id], p.inventory[id]
		if have >= need {
			continue
		}
		name := svItemName(id)
		if need > 1 && !strings.HasSuffix(name, "s") {
			name += "s"
		}
		s := fmt.Sprintf("bring %d %s", need, name)
		if have > 0 {
			s += fmt.Sprintf(" (you have %d)", have)
		}
		parts = append(parts, s)
	}
	st := p.questJournal.Active[q.ID]
	for _, kind := range svSortedKeys(q.RequireKills) {
		left := q.RequireKills[kind]
		if st != nil {
			left -= st.KillProgress[kind]
		}
		if left > 0 {
			parts = append(parts, fmt.Sprintf("kill %d %s", left, kind))
		}
	}
	return strings.Join(parts, ", ")
}

// svQuestPays names q's reward.
func svQuestPays(q *quest.Quest) string {
	var parts []string
	if q.RewardFlow > 0 {
		parts = append(parts, fmt.Sprintf("%d flow", q.RewardFlow))
	}
	if q.RewardItem != "" {
		parts = append(parts, svItemName(q.RewardItem))
	}
	return strings.Join(parts, ", ")
}

func svSortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func svCap(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// svTurnInText is the giver's page when p hands q in.
func svTurnInText(q *quest.Quest, flow int, item string) string {
	if q == nil {
		return ""
	}
	s := fmt.Sprintf("Quest complete: %s! +%d flow.", q.Title, flow)
	if item != "" {
		s += " You received: " + svItemName(item) + "."
	}
	return s
}

// svItemName is an item's name for the box: its own name where the game has one, else its id in words ("convict-jumpsuit" ->
// "Convict Jumpsuit"; some rewards only exist as a recipe's result).
func svItemName(id string) string {
	if n := itemName(id); n != id {
		return n
	}
	words := strings.Fields(strings.ReplaceAll(id, "-", " "))
	for i, w := range words {
		words[i] = svCap(w)
	}
	return strings.Join(words, " ")
}
