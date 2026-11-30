package main

// grounddrops.go -- what a dead mob leaves on the ground, for Hamr World (SURVIVAL) to show and anyone to pick up.
//
// Founder 2026-11-30 ("Mob drops: mobs currently drop guns when they die. Change it so that"):
//   - killing a mob still gives the killer a crystal        (unchanged: the mob's own drop table, openLootPool)
//   - a regular mob drops either an extra crystal into the world or nothing (groundCrystalPercent of kills). Anyone can pick it up by
//     running over it, and it goes into their GFD account. Each crystal carries provenance so it can't be claimed twice by accident.
//   - guns become rare drops: only notorious monsters (nm-/hnm-) keep the old gun-drop behaviour (groundGunPercent, the client's old
//     sv-gun-drop-percent, rolled here now instead of on the client).
//
// Every drop has a server-unique id ("gd-<n>"). It lives in gw.groundDrops until someone claims it or it expires; claiming removes it under
// gw.mu, so a second claim of the same id (a double tap, two players at once, a replayed request) finds nothing. The pickup is written to
// the material ledger (lineage.Drop, context "ground:<id> kill:<mob>") at the moment it enters a player's hands.
//
//   server -> client   SVDROPS <zone> <entries>   the zone's drops, "id,kind,x,z,arg" joined by ';' (SURVIVAL units; kind 1 crystal,
//                                                  2 gun with arg = the loot roll 0..99 the client's gun table maps to a weapon). Sent to
//                                                  every SURVIVAL client in the zone whenever the zone's drops change (and on arrival).
//   client -> server   svpickup <id>              the hero ran over it. Checked against the hero's reported position.
//   server -> client   SVPICKED <id> <kind> <arg> this player got it (a gun: the client equips it). A crystal is also told in words.

import (
	"fmt"
	"math"
	"math/rand"
	"strings"
	"time"

	"dragonsnshit/server/lineage"
	"dragonsnshit/server/mob"
)

const (
	groundCrystalPercent = 40              // a regular mob's chance to leave an extra crystal
	groundGunPercent     = 35              // an NM's chance to leave a gun (the client's old sv-gun-drop-percent)
	groundDropTTL        = 5 * time.Minute // unclaimed drops vanish
	groundPickupReach    = 4.0             // GFD units between the reported hero and the drop
	groundDropsMax       = 48              // per zone (the client's table)
	groundKindCrystal    = 1
	groundKindGun        = 2
	groundDefaultCrystal = "earth-crystal"
)

var groundRoll = func(n int) int { return rand.Intn(n) } // tests replace it

type groundDrop struct {
	id     string
	zone   int
	kind   int
	item   string // crystal: the item id
	arg    int    // gun: the loot roll
	pos    mob.Pos
	born   time.Time
	source string // the mob id
	killer string // the killer's name
}

var groundDropSeq int

func isNMID(id string) bool { return strings.HasPrefix(id, "nm-") || strings.HasPrefix(id, "hnm-") }

// groundCrystalFor: the crystal in the mob's own drop table, else an Earth Crystal.
func groundCrystalFor(kind string) string {
	if mobDropReg != nil {
		for _, it := range mobDropReg.DropsFor(kind) {
			if strings.HasSuffix(it.ID, "-crystal") {
				return it.ID
			}
		}
	}
	return groundDefaultCrystal
}

// groundDropOnKill rolls what m leaves on the ground. gw.mu held.
func groundDropOnKill(killer *player, m *mob.Mob, now time.Time) {
	d := &groundDrop{zone: killer.zoneID, pos: m.Pos, born: now, source: m.ID, killer: killer.name}
	if isNMID(m.ID) {
		if groundRoll(100) >= groundGunPercent {
			return
		}
		d.kind, d.arg = groundKindGun, groundRoll(100)
	} else {
		if groundRoll(100) >= groundCrystalPercent {
			return
		}
		d.kind, d.item = groundKindCrystal, groundCrystalFor(m.Kind)
	}
	if gw.groundDrops == nil {
		gw.groundDrops = map[int][]*groundDrop{}
	}
	list := gw.groundDrops[d.zone]
	if len(list) >= groundDropsMax {
		list = list[1:] // the oldest goes
	}
	groundDropSeq++
	d.id = fmt.Sprintf("gd-%d", groundDropSeq)
	gw.groundDrops[d.zone] = append(list, d)
	groundDropsChanged(d.zone)
}

// groundDropsLine is the SVDROPS snapshot of a zone.
func groundDropsLine(zone int) string {
	var parts []string
	for _, d := range gw.groundDrops[zone] {
		parts = append(parts, fmt.Sprintf("%s,%d,%.1f,%.1f,%d", d.id, d.kind, gfdToSV(d.pos.X), gfdToSV(d.pos.Z), d.arg))
	}
	return fmt.Sprintf("SVDROPS %d %s", zone, strings.Join(parts, ";"))
}

// groundDropsChanged tells every SURVIVAL client in the zone. gw.mu held.
func groundDropsChanged(zone int) {
	line := groundDropsLine(zone)
	for _, p := range gw.players {
		if p.svSync && p.zoneID == zone {
			p.send(line)
		}
	}
}

// groundDropsExpire: once per tick, gw.mu held.
func groundDropsExpire(now time.Time) {
	for zone, list := range gw.groundDrops {
		keep := list[:0]
		for _, d := range list {
			if now.Sub(d.born) < groundDropTTL {
				keep = append(keep, d)
			}
		}
		if len(keep) != len(list) {
			gw.groundDrops[zone] = keep
			groundDropsChanged(zone)
		}
	}
}

// cmdSVPickup: `svpickup <id>`. gw.mu held.
func cmdSVPickup(p *player, args []string) {
	if len(args) < 1 || p.homePoint == nil || p.homePoint.IsKO {
		return
	}
	list := gw.groundDrops[p.zoneID]
	for i, d := range list {
		if d.id != args[0] {
			continue
		}
		if math.Hypot(d.pos.X-p.pos.X, d.pos.Z-p.pos.Z) > groundPickupReach {
			return // not there yet (the hero's report is a little behind): the client asks again
		}
		gw.groundDrops[p.zoneID] = append(list[:i:i], list[i+1:]...)
		switch d.kind {
		case groundKindCrystal:
			p.inventory[d.item]++
			noteGain(p, d.item, 1, lineage.Drop, d.source, fmt.Sprintf("ground:%s kill:%s by:%s", d.id, d.source, d.killer))
			p.sendf("You pick up: %s.", itemName(d.item))
		case groundKindGun:
			p.sendf("You pick up a gun.")
		}
		p.sendf("SVPICKED %s %d %d", d.id, d.kind, d.arg)
		groundDropsChanged(p.zoneID)
		return
	}
	// gone: claimed by someone else, or expired -- nothing to give, and nothing to say (the next SVDROPS clears it)
}
