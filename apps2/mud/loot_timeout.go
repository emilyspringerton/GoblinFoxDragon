package main

// loot_timeout.go -- a treasure pool nobody finishes closes on its own.
//
// A party kill's pool (openLootPool) resolves only when every eligible member has lotted or passed every item
// (loot.Pool.Ready). Nothing ever closed a pool otherwise, so a member who walked out of the zone, logged off or simply
// never typed `lot`/`pass` froze that kill's loot for everyone, forever, and the pool stayed in gw.lootPools. Now a pool
// still open lootPoolTimeout after it opened is closed the way FFXI's pool timer does it: everyone who has not acted
// passes, lots already cast still win, and an item nobody lotted goes unclaimed.

import (
	"sort"
	"time"
)

const lootPoolTimeout = 5 * time.Minute

// expireLootPools closes every pool older than lootPoolTimeout. Caller holds gw.mu (tickAll).
func expireLootPools(now time.Time) {
	var ids []string
	for id, alp := range gw.lootPools {
		if !alp.opened.IsZero() && now.Sub(alp.opened) >= lootPoolTimeout {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids) // map order: close them in a stable order
	for _, id := range ids {
		alp := gw.lootPools[id]
		broadcastZoneNoLock(alp.zoneID, "[Loot] Time's up on the treasure pool: anyone who did not lot has passed.", "")
		alp.pool.PassRemaining()
		resolvePool(alp)
	}
}
