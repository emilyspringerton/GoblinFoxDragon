package main

import (
	"time"

	"dragonsnshit/server/mob"
)

// How a Notorious Monster comes back (GFD-NM-125, cause 3 of
// SHANKPIT/docs/2026-12-09/NOTORIOUS_MONSTER_ZONE_REPORT.md).
//
// An NM used to fall into the ordinary 60-second corpse queue like any mob, so the Bone Knight was
// back a minute after it died -- and its designed 75-minute timer then fired a Spawn that always
// failed, because the corpse was still registered. The model now:
//
//   - an NM the nm registry knows never goes in the corpse queue;
//   - an NM with RespawnMinutes > 0 comes back when that timer runs out, and its placeholder's
//     window cannot pop it while the timer is still running;
//   - an NM with no timer (the Meadow's Worm King, Lady Sanguine) only comes back the way it first
//     came: a lottery in the window its placeholder's death opens;
//   - a window-only NM (no placeholder: the Hills' Ancient Wolf) opens its own window whenever it
//     is neither alive nor on its timer.
//
// Every pop goes through nmPop, which revives the corpse in place of Spawn and never doubles a live
// NM.

// isScheduledNM reports whether id is a Notorious Monster whose return the NM spawn rules own.
func isScheduledNM(id string) bool {
	return gw != nil && gw.nmReg != nil && gw.nmReg.Get(id) != nil
}

// nmAlive reports whether the NM is standing in its zone right now.
func nmAlive(zoneID int, nmID string) bool {
	reg := gw.mobRegs[zoneID]
	if reg == nil {
		return false
	}
	m, ok := reg.Get(nmID)
	return ok && m.State != mob.StateDead && m.HP > 0
}

// nmPop brings an NM into its zone, next to its placeholder: a corpse still in the registry is
// revived, otherwise a fresh one is spawned. It returns false, and changes nothing, when the NM is
// already alive or the zone has no registry. Call with gw.mu held.
func nmPop(zoneID int, nmID, placeholderID string) bool {
	reg := gw.mobRegs[zoneID]
	if reg == nil || nmAlive(zoneID, nmID) {
		return false
	}
	m := nmMobFor(zoneID, nmID)
	nmPlace(&m, reg, zoneID, placeholderID)
	if cur, ok := reg.Get(nmID); ok {
		if reg.Revive(nmID, m.Pos) != nil {
			return false
		}
		cur.HomePos = m.HomePos
		cur.SceneID = zoneID
		return true
	}
	return reg.Spawn(m) == nil
}

// nmTick runs once a game tick (tickAll): it opens window-only NMs' windows, rolls the open
// placeholder windows, and pops the NMs whose respawn timers ran out. Call with gw.mu held.
func nmTick(now time.Time) {
	for zoneID, spawns := range gw.nmSpawns {
		for _, spawn := range spawns {
			if spawn.WindowExpired(now) {
				spawn.Reset()
				continue
			}
			// A window-only NM opens its own window whenever it is neither up nor on its timer.
			if spawn.WindowOnly() && !spawn.Armed() && !nmAlive(zoneID, spawn.ID) && !gw.nmSched.Pending(spawn.ID) {
				spawn.OpenWindow(now.Add(spawn.WindowOpen), now.Add(spawn.WindowClose))
			}
			// An NM on its respawn timer is on cooldown: its placeholder cannot pop it early.
			if spawn.InWindow(now) && !gw.nmSched.Pending(spawn.ID) && spawn.TrySpawn(now, gw.rng) {
				if nmPop(zoneID, spawn.ID, spawn.PlaceholderID) {
					announceNMPop(zoneID, nmMobFor(zoneID, spawn.ID).Kind)
				}
			}
		}
	}

	// S126-13: the respawn timers.
	for _, pop := range gw.nmSched.Tick(now) {
		if nmPop(pop.ZoneID, pop.NMID, nmPlaceholderOf(pop.ZoneID, pop.NMID)) {
			announceNMPop(pop.ZoneID, nmMobFor(pop.ZoneID, pop.NMID).Kind)
		}
	}
}
