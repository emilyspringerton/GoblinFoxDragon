package main

// league_bots_party_test.go: league bots accept a person's party invite, group up with each other, stay in a person's party,
// and break up all-bot parties now and then -- all through the actor API's party requests.

import (
	"math/rand"
	"testing"
	"time"
)

func withBotChances(t *testing.T, group, split int) {
	t.Helper()
	g, s := leagueBotGroupChance, leagueBotSplitChance
	leagueBotGroupChance, leagueBotSplitChance = group, split
	t.Cleanup(func() { leagueBotGroupChance, leagueBotSplitChance = g, s })
}

func TestLeagueBots_AcceptAPersonsInviteAndStay(t *testing.T) {
	p, _ := svZoneWorld(t)  // the person
	withBotChances(t, 1, 1) // they would invite and leave on every decision, if they could
	moss := spawnPlayerActor(t, p, "headless:moss", "MossBot", p.zoneID)
	rng := rand.New(rand.NewSource(1))
	now := time.Now()

	if err := partyInvite(p, moss); err != nil {
		t.Fatal(err)
	}
	if got := leagueBotParty(moss, rng, now); got != "accept" {
		t.Fatalf("MossBot with a person's invite did %q, want accept", got)
	}
	if gw.playerParty[moss.slot] != gw.playerParty[p.slot] || gw.playerParty[p.slot] == "" {
		t.Fatalf("MossBot is not in the person's party: %v", gw.playerParty)
	}
	for i := 0; i < 20; i++ {
		if got := leagueBotParty(moss, rng, now); got != "" {
			t.Fatalf("MossBot in a person's party did %q, want nothing (it stays, and only the leader invites)", got)
		}
	}
}

func TestLeagueBots_GroupUpAndBreakUp(t *testing.T) {
	p, _ := svZoneWorld(t)
	withBotChances(t, 1, 1<<30) // always invite, never leave
	now := time.Now()
	rng := rand.New(rand.NewSource(2))
	a := spawnPlayerActor(t, p, "headless:a", "MossBot", p.zoneID)
	b := spawnPlayerActor(t, p, "headless:b", "KestrelBot", p.zoneID)
	c := spawnPlayerActor(t, p, "headless:c", "BrindleBot", p.zoneID)
	d := spawnPlayerActor(t, p, "headless:d", "SableBot", p.zoneID)
	far := spawnPlayerActor(t, p, "headless:e", "QuillBot", p.zoneID+1)

	got := leagueBotParty(a, rng, now)
	if got != "invite KestrelBot" && got != "invite BrindleBot" && got != "invite SableBot" {
		t.Fatalf("a bot on its own did %q, want an invite to a bot in its zone", got)
	}
	if _, invited := gw.pendingInvites[far.slot]; invited {
		t.Fatal("a bot in another zone was invited")
	}
	if _, invited := gw.pendingInvites[p.slot]; invited {
		t.Fatal("a person was invited by a bot")
	}
	// everyone takes a few turns: the invited accept, the leader fills to the cap, and nobody else is pulled in
	for i := 0; i < 6; i++ {
		for _, bot := range []*player{a, b, c, d} {
			leagueBotParty(bot, rng, now)
		}
	}
	size := map[string]int{}
	for _, bot := range []*player{a, b, c, d} {
		if id, ok := gw.playerParty[bot.slot]; ok {
			size[id]++
		}
	}
	for id, n := range size {
		if n > leagueBotGroupMax {
			t.Fatalf("bot party %s has %d bots, cap is %d", id, n, leagueBotGroupMax)
		}
	}
	if size[gw.playerParty[a.slot]] < 2 {
		t.Fatalf("MossBot's party never grew: %v", gw.playerParty)
	}

	// an all-bot party breaks up
	withBotChances(t, 1<<30, 1)
	if got := leagueBotParty(a, rng, now); got != "leave" {
		t.Fatalf("a bot in an all-bot party did %q, want leave when the split comes up", got)
	}
	if _, in := gw.playerParty[a.slot]; in {
		t.Fatal("MossBot left but is still in a party")
	}
}
