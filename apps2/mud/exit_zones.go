package main

import (
	"fmt"
	"sort"

	"dragonsnshit/server/mob"
	"dragonsnshit/server/zone"
)

// registerExitZones registers, empty, every zone the exits table names (as a source or a
// destination) that world init has not registered, in zone-id order. See its call in initWorld.
func registerExitZones(w *world) {
	seen := map[int]bool{}
	for from, ex := range exits {
		seen[from] = true
		for _, to := range ex {
			seen[to] = true
		}
	}
	ids := make([]int, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	for _, id := range ids {
		if _, ok := w.zoneMgr.Get(id); ok {
			continue
		}
		if err := w.zoneMgr.AddZone(&zone.Zone{ID: id, Name: zoneName(id), SpawnX: 0, SpawnY: 2, SpawnZ: 0}); err != nil {
			fmt.Printf("warn: exit zone %d registration: %v\n", id, err)
			continue
		}
		if w.mobRegs[id] == nil {
			w.mobRegs[id] = mob.New()
		}
	}
}
