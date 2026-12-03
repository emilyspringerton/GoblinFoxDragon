package main

// shared_actor_test.go -- the party's shared behavior through the one actor
// action path: a kill an actor caused shares its XP and chain with the party,
// opens one treasure pool, and every eligible actor lots or passes on it
// through typed requests instead of the text commands.
//
// Nothing here reimplements the sharing: the kill goes through the same
// registry swing and resolveKill the auto-attack tick uses, XP through
// awardXP/XPSplit, and the pool through lotItem/passAllItems, the functions
// the `lot` and `pass` commands call.

import (
	"testing"
	"time"

	"dragonsnshit/server/actor"
	"dragonsnshit/server/homepoint"
	"dragonsnshit/server/mob"
	"dragonsnshit/server/quest"
)

func TestSharedBehavior_ActorKillSharesXPAndOneTreasurePool(t *testing.T) {
	p, _ := svZoneWorld(t)
	p.hp, p.maxHP = 500, 500
	p.questJournal = quest.NewJournal()
	peer := spawnPlayerActor(t, p, "peer", "Emily", p.zoneID)
	peer.hp, peer.maxHP = 300, 300
	peer.homePoint = homepoint.NewState(0)
	peer.questJournal = quest.NewJournal()
	now := time.Now()

	// The party is formed through actor requests; membership is the existing
	// party manager's state, not a copy.
	if got := applyActor(p, partyActorRequest(p, actor.ActionPartyInvite, peer.ActorID()), now); !got.Accepted {
		t.Fatalf("invite rejected: %+v", got)
	}
	if got := applyActor(peer, partyActorRequest(peer, actor.ActionPartyAccept, ""), now); !got.Accepted {
		t.Fatalf("accept rejected: %+v", got)
	}

	// An actor attack only engages the target; the server's ordinary swing
	// kills it.
	m := spawnActorTestMob(t, p, "shared-worm", 1)
	if got := applyActor(p, actor.Request{
		Actor: m.ActorID(), Action: actor.ActionAttack, By: p.ActorID(),
	}, now); !got.Accepted {
		t.Fatalf("attack rejected: %+v", got)
	}
	died := false
	for i := 1; i <= 5 && !died; i++ {
		res, _, err := gw.mobRegs[p.zoneID].TickPlayer(p.slot, p.combat, p.pos, p.zoneID,
			now.Add(time.Duration(i)*mob.DefaultPlayerSwingDelay))
		if err != nil {
			t.Fatalf("TickPlayer: %v", err)
		}
		died = res.Died
	}
	if !died {
		t.Fatalf("the actor's target never died through the authoritative swing (hp %d)", m.HP)
	}

	// The auto-attack tick resolves a death through resolveKill; so does this.
	xpP, xpPeer := p.charXP.CurrentXP, peer.charXP.CurrentXP
	resolveKill(p, m, gw.mobRegs[p.zoneID], now)

	chain := gw.xpChains[p.slot]
	if chain == nil || chain.Count != 1 {
		t.Fatalf("party chain after the actor's kill = %+v, want one counted kill", chain)
	}
	if p.charXP.CurrentXP <= xpP || peer.charXP.CurrentXP <= xpPeer {
		t.Fatalf("XP was not shared with the in-zone party member: leader %d->%d, member %d->%d",
			xpP, p.charXP.CurrentXP, xpPeer, peer.charXP.CurrentXP)
	}

	alp := findActivePool(p)
	if alp == nil {
		t.Fatal("the party kill opened no treasure pool")
	}
	if len(alp.pool.Eligible) != 2 {
		t.Fatalf("pool eligible = %v, want both party members", alp.pool.Eligible)
	}

	// Both actors can see and take part in the pool through the contract.
	for _, by := range []*player{p, peer} {
		facts := by.ActorFacts(now)
		if !hasAction(facts.Actions, actor.ActionLoot) || !hasAction(facts.Actions, actor.ActionPass) {
			t.Fatalf("%s's facts do not advertise the open pool: %v", by.name, facts.Actions)
		}
	}
	item := alp.pool.Items[0]

	// The member lots; the leader passes all; the pool resolves to the member.
	if got := applyActor(peer, actor.Request{
		Actor: peer.ActorID(), Action: actor.ActionLoot, By: peer.ActorID(), Item: 1,
	}, now); !got.Accepted {
		t.Fatalf("member loot rejected: %+v", got)
	}
	if got := applyActor(p, actor.Request{
		Actor: p.ActorID(), Action: actor.ActionPass, By: p.ActorID(), Item: 0,
	}, now); !got.Accepted {
		t.Fatalf("leader pass-all rejected: %+v", got)
	}
	if findActivePool(p) != nil {
		t.Fatal("the pool is still open after every eligible actor acted")
	}
	if item.ID == "flow-drop" {
		if peer.flow != 100 {
			t.Fatalf("the winner's flow = %d, want the 100 the pool awarded", peer.flow)
		}
	} else if peer.inventory[item.ID] != 1 {
		t.Fatalf("the winner's inventory[%s] = %d, want 1", item.ID, peer.inventory[item.ID])
	}

	// With the pool gone the actions are no longer advertised or accepted.
	if facts := peer.ActorFacts(now); hasAction(facts.Actions, actor.ActionLoot) {
		t.Fatalf("a resolved pool is still advertised: %v", facts.Actions)
	}
	if got := applyActor(peer, actor.Request{
		Actor: peer.ActorID(), Action: actor.ActionLoot, By: peer.ActorID(), Item: 1,
	}, now); got.Accepted || got.Reason != actor.ReasonNoLootPool {
		t.Fatalf("loot with no pool: accepted=%v reason=%q, want no_loot_pool", got.Accepted, got.Reason)
	}
}

func TestSharedBehavior_LootRefusalsAreExplicit(t *testing.T) {
	p, _ := svZoneWorld(t)
	p.questJournal = quest.NewJournal()
	peer := spawnPlayerActor(t, p, "peer", "Emily", p.zoneID)
	peer.homePoint = homepoint.NewState(0)
	outsider := spawnPlayerActor(t, p, "outsider", "Outsider", p.zoneID)
	now := time.Now()

	if got := applyActor(p, partyActorRequest(p, actor.ActionPartyInvite, peer.ActorID()), now); !got.Accepted {
		t.Fatalf("invite rejected: %+v", got)
	}
	if got := applyActor(peer, partyActorRequest(peer, actor.ActionPartyAccept, ""), now); !got.Accepted {
		t.Fatalf("accept rejected: %+v", got)
	}
	m := spawnActorTestMob(t, p, "refusal-worm", 10)
	m.HP = 0
	m.State = mob.StateDead
	resolveKill(p, m, gw.mobRegs[p.zoneID], now)
	if findActivePool(p) == nil {
		t.Fatal("no pool to test the refusals against")
	}

	cases := []struct {
		name string
		by   *player
		req  actor.Request
		want actor.Reason
	}{
		{"no item number", p, actor.Request{Actor: p.ActorID(), Action: actor.ActionLoot, By: p.ActorID()}, actor.ReasonBadItem},
		{"item past the end", p, actor.Request{Actor: p.ActorID(), Action: actor.ActionLoot, By: p.ActorID(), Item: 9}, actor.ReasonBadItem},
		{"a different caller", p, actor.Request{Actor: p.ActorID(), Action: actor.ActionLoot, By: peer.ActorID(), Item: 1}, actor.ReasonWrongActor},
		{"an actor other than the caller", p, actor.Request{Actor: peer.ActorID(), Action: actor.ActionLoot, By: p.ActorID(), Item: 1}, actor.ReasonWrongActor},
		{"not eligible for the pool", outsider, actor.Request{Actor: outsider.ActorID(), Action: actor.ActionLoot, By: outsider.ActorID(), Item: 1}, actor.ReasonNotEligible},
	}
	for _, c := range cases {
		got := applyActor(c.by, c.req, now)
		if got.Accepted || got.Reason != c.want {
			t.Errorf("%s: accepted=%v reason=%q, want %q", c.name, got.Accepted, got.Reason, c.want)
		}
	}
	if alp := findActivePool(p); alp == nil || alp.pool.Ready() {
		t.Fatalf("a refused loot changed the pool: %+v", alp)
	}
	if _, err := lotItem(peer, 1); err != nil {
		t.Fatalf("the text pool path no longer works after the adapter: %v", err)
	}
}

func TestSharedBehavior_LootCommandsStillWorkTheSame(t *testing.T) {
	p, out := svZoneWorld(t)
	p.questJournal = quest.NewJournal()
	peer := spawnPlayerActor(t, p, "peer", "Emily", p.zoneID)
	peer.homePoint = homepoint.NewState(0)
	now := time.Now()

	if err := cmdInvite(p, "Emily"); err != nil {
		t.Fatalf("cmdInvite: %v", err)
	}
	if err := cmdAccept(peer); err != nil {
		t.Fatalf("cmdAccept: %v", err)
	}
	m := spawnActorTestMob(t, p, "command-worm", 10)
	m.HP = 0
	m.State = mob.StateDead
	resolveKill(p, m, gw.mobRegs[p.zoneID], now)

	svFlush(p, out)
	cmdLot(p, "1")
	if got := svFlush(p, out); got == "" {
		t.Fatal("'lot 1' produced no output after the refactor")
	}
	cmdPass(p, "1")
	if got := svFlush(p, out); got == "" {
		t.Fatal("'pass 1' produced no output after the refactor")
	}
	cmdPass(p, "all")
	if got := svFlush(p, out); got == "" {
		t.Fatal("'pass all' produced no output after the refactor")
	}
}
