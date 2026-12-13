package main

// league_bots_party.go -- the league bots are party-aware (founder 2026-12-13: "they should sometimes group up with each other
// and if i send them a party invite they should accept it").
//
// Once per decision (leagueBotAct, every 4 s) and before its game action, a bot looks at its party through the actor API, the
// same party_invite / party_accept / party_leave requests any client sends (party_actor.go), so the party code stays the one
// authority:
//   - a pending invite, from a person or a bot, is accepted;
//   - a bot on its own, or leading a small all-bot party, now and then invites a bot on its own in the same zone (that bot
//     accepts on its own next decision). Bot groups stop at leagueBotGroupMax, leaving room for people;
//   - a treasure pool it is in gets its answer at once (a pool waits for every member): in a party with a person the bot
//     passes, so the person gets the drops; in an all-bot party it lots everything;
//   - an all-bot party now and then breaks up, so groups change over time. A bot never leaves a party a person is in: the
//     person invited it, and can kick it.

import (
	"math/rand"
	"time"

	"dragonsnshit/server/actor"
)

var (
	leagueBotGroupChance = 20  // 1 in N decisions a bot that can invite does (every 4 s: about once a minute and a half)
	leagueBotSplitChance = 225 // 1 in N decisions a bot in an all-bot party leaves it (about every 15 minutes)
)

const leagueBotGroupMax = 3 // bots stop inviting bots at this size

// leagueBotParty takes at most one party action for bot p and names it ("accept", "invite <name>", "leave", or ""). Caller holds
// gw.mu.
func leagueBotParty(p *player, rng *rand.Rand, now time.Time) string {
	self := p.ActorID()
	req := func(a actor.Action, target actor.ID) bool {
		return applyActor(p, actor.Request{Actor: self, By: self, Action: a, Target: target}, now).Accepted
	}
	if alp := findActivePool(p); alp != nil {
		return leagueBotLoot(p, alp, req2(p, now))
	}
	partyID, inParty := gw.playerParty[p.slot]
	if _, invited := gw.pendingInvites[p.slot]; invited && !inParty {
		if req(actor.ActionPartyAccept, "") {
			return "accept"
		}
		return ""
	}
	if !inParty {
		return leagueBotInvite(p, rng, req)
	}
	pt := gw.parties[partyID]
	if pt == nil {
		return ""
	}
	for _, slot := range pt.All() {
		if !isLeagueBot(gw.players[slot]) {
			return "" // a person's party: stay
		}
	}
	if rng.Intn(leagueBotSplitChance) == 0 {
		if req(actor.ActionPartyLeave, "") {
			return "leave"
		}
		return ""
	}
	if pt.Leader == p.slot && pt.Size() < leagueBotGroupMax {
		return leagueBotInvite(p, rng, req)
	}
	return ""
}

// leagueBotInvite sometimes invites a bot on its own in p's zone.
func leagueBotInvite(p *player, rng *rand.Rand, req func(actor.Action, actor.ID) bool) string {
	if rng.Intn(leagueBotGroupChance) != 0 {
		return ""
	}
	var free []*player
	for _, o := range gw.players {
		if o == p || !isLeagueBot(o) || o.zoneID != p.zoneID {
			continue
		}
		if _, in := gw.playerParty[o.slot]; in {
			continue
		}
		if _, invited := gw.pendingInvites[o.slot]; invited {
			continue
		}
		free = append(free, o)
	}
	if len(free) == 0 {
		return ""
	}
	// gw.players is a map: sort by slot so the same rng picks the same bot
	for i := 1; i < len(free); i++ {
		for j := i; j > 0 && free[j].slot < free[j-1].slot; j-- {
			free[j], free[j-1] = free[j-1], free[j]
		}
	}
	o := free[rng.Intn(len(free))]
	if req(actor.ActionPartyInvite, o.ActorID()) {
		return "invite " + o.name
	}
	return ""
}

// req2 is a party/loot request for p, through the actor API.
func req2(p *player, now time.Time) func(actor.Request) actor.Result {
	return func(r actor.Request) actor.Result {
		r.Actor, r.By = p.ActorID(), p.ActorID()
		return applyActor(p, r, now)
	}
}

// leagueBotLoot answers the pool p is in: pass all when a person is eligible for it, otherwise lot every item. Caller holds
// gw.mu.
func leagueBotLoot(p *player, alp *activeLootPool, do func(actor.Request) actor.Result) string {
	for _, slot := range alp.pool.Eligible {
		if !isLeagueBot(gw.players[slot]) {
			do(actor.Request{Action: actor.ActionPass, Item: 0}) // a person's loot: theirs
			return "pass"
		}
	}
	n := len(alp.pool.Items)
	for i := 1; i <= n; i++ {
		do(actor.Request{Action: actor.ActionLoot, Item: i}) // already acted / resolved: refused, harmless
		if findActivePool(p) != alp {
			break // the last lot resolved the pool
		}
	}
	return "lot"
}
