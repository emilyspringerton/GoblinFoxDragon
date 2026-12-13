package main

// loot_timeout_test.go: a league bot answers a treasure pool at once (passing to a person, lotting among bots), and a pool
// nobody finishes closes after lootPoolTimeout with the lots already cast still winning.

import (
	"math/rand"
	"testing"
	"time"

	"dragonsnshit/server/loot"
)

func openTestPool(p *player, eligible []string, now time.Time, items ...string) *activeLootPool {
	var its []loot.Item
	for _, id := range items {
		its = append(its, loot.Item{ID: id, Name: id})
	}
	alp := &activeLootPool{pool: loot.NewPool("worm-9", eligible, its, 1), poolID: "test-pool", zoneID: p.zoneID,
		mobKind: "worm", opened: now}
	gw.lootPools[alp.poolID] = alp
	return alp
}

func TestLeagueBots_PassAPersonsPoolSoItResolves(t *testing.T) {
	p, _ := svZoneWorld(t)
	p.inventory = map[string]int{}
	moss := spawnPlayerActor(t, p, "headless:moss", "MossBot", p.zoneID)
	now := time.Now()
	openTestPool(p, []string{p.slot, moss.slot}, now, "slime-oil")

	if got := leagueBotParty(moss, rand.New(rand.NewSource(1)), now); got != "pass" {
		t.Fatalf("a bot in a person's pool did %q, want pass", got)
	}
	if _, err := lotItem(p, 1); err != nil {
		t.Fatal(err)
	}
	if len(gw.lootPools) != 0 || p.inventory["slime-oil"] != 1 {
		t.Fatalf("the person's lot did not resolve the pool to them: pools %d, bag %v", len(gw.lootPools), p.inventory)
	}
}

func TestLeagueBots_LotAnAllBotPool(t *testing.T) {
	p, _ := svZoneWorld(t)
	a := spawnPlayerActor(t, p, "headless:a", "MossBot", p.zoneID)
	b := spawnPlayerActor(t, p, "headless:b", "KestrelBot", p.zoneID)
	a.inventory, b.inventory = map[string]int{}, map[string]int{}
	now := time.Now()
	openTestPool(p, []string{a.slot, b.slot}, now, "slime-oil", "worm-silk")
	rng := rand.New(rand.NewSource(1))
	if got := leagueBotParty(a, rng, now); got != "lot" {
		t.Fatalf("a bot in an all-bot pool did %q, want lot", got)
	}
	if len(gw.lootPools) != 1 {
		t.Fatal("the pool resolved before the second bot acted")
	}
	leagueBotParty(b, rng, now)
	if len(gw.lootPools) != 0 {
		t.Fatal("both bots lotted but the pool is still open")
	}
	if a.inventory["slime-oil"]+b.inventory["slime-oil"] != 1 || a.inventory["worm-silk"]+b.inventory["worm-silk"] != 1 {
		t.Fatalf("the drops did not go to the bots: %v %v", a.inventory, b.inventory)
	}
}

func TestLootPool_TimesOutAndKeepsCastLots(t *testing.T) {
	p, _ := svZoneWorld(t)
	p.inventory = map[string]int{}
	gone := spawnPlayerActor(t, p, "gone", "Wanderer", p.zoneID)
	now := time.Now()
	openTestPool(p, []string{p.slot, gone.slot}, now, "slime-oil", "worm-silk")
	if _, err := lotItem(p, 1); err != nil {
		t.Fatal(err)
	}
	gone.zoneID = p.zoneID + 1 // walks off without acting

	expireLootPools(now.Add(lootPoolTimeout - time.Second))
	if len(gw.lootPools) != 1 {
		t.Fatal("the pool closed before its time")
	}
	expireLootPools(now.Add(lootPoolTimeout))
	if len(gw.lootPools) != 0 {
		t.Fatal("the pool is still open after the timeout")
	}
	if p.inventory["slime-oil"] != 1 || p.inventory["worm-silk"] != 0 {
		t.Fatalf("bag = %v, want the lotted slime oil and nothing for the unlotted silk", p.inventory)
	}
}
