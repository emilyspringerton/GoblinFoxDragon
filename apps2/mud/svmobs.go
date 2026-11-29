package main

// svmobs.go -- server-authoritative mobs for SURVIVAL (the Kikoryu GUI's zombie game, the SHANKPHONE's Survival button).
//
// Founder 2026-11-29: "we need to sync the mobs up to the real world ... we need the server to be the one to do it not
// the client ... when i switch zones i should see the mobs with their nameplates". The MUD already owns every mob as a
// positioned, ticking entity (mob.Registry: spawn ring, aggro range, chase, leash, melee swing, death, respawn). Until
// now nothing told it where a GUI player stood, and nothing told the GUI where the mobs were. This file is that link;
// the arithmetic both ends share is PARENA's stdlib/worldmap/wm_mobsync.prn (burrowgen.Ms*).
//
//   client -> server   svpos <x> <z>               the hero in SURVIVAL units. The server converts it, keeps it inside
//                                                  the zone, and limits how far it may move per report; a report past
//                                                  that reach is clamped and answered with SVPOS. Turns the stream on.
//   server -> client   SVPOS <x> <z>               where the server says the hero is (clamped, or walked to a target)
//                      SVMOBS <zone> <entries>     every 1 Hz tick and right after arriving in a zone: the nearest live
//                                                  mobs, "id,x,z,hp,hpmax,state,name" joined by ';'
//
// Combat stays the MUD's: the mob swings at the reported position on its own clock and `attack <id>` starts the
// player's auto-attack. Trust boundary, honestly: the hero's position is client-reported (WoW-style), bounded by the
// speed rule; mob positions, HP, aggro, damage, deaths and respawns are the server's alone.

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"dragonsnshit/apps2/mud/internal/burrowgen"
	"dragonsnshit/server/mob"
)

func svToGFD(v float64) float64 { return float64(burrowgen.MsToGfd(float32(v))) }
func gfdToSV(v float64) float64 { return float64(burrowgen.MsToSv(float32(v))) }

// cmdSVPos: `svpos <x> <z>`. Must be called with gw.mu held.
func cmdSVPos(p *player, args []string, now time.Time) {
	if len(args) < 2 {
		return
	}
	sx, err1 := strconv.ParseFloat(args[0], 64)
	sz, err2 := strconv.ParseFloat(args[1], 64)
	if err1 != nil || err2 != nil || math.IsNaN(sx) || math.IsNaN(sz) || math.IsInf(sx, 0) || math.IsInf(sz, 0) {
		return
	}
	x := float64(burrowgen.MsClamp(float32(svToGFD(sx))))
	z := float64(burrowgen.MsClamp(float32(svToGFD(sz))))
	arrived := !p.svSync || p.svZone != p.zoneID
	corrected := false
	if !arrived {
		dt := float32(now.Sub(p.svPosAt).Seconds())
		dx, dz := x-p.pos.X, z-p.pos.Z
		if !burrowgen.MsStepOk(float32(dx), float32(dz), dt) {
			reach := float64(burrowgen.MsMaxStep(dt))
			d := math.Hypot(dx, dz)
			x, z = p.pos.X+dx/d*reach, p.pos.Z+dz/d*reach
			corrected = true
		}
	}
	p.pos.X, p.pos.Z = x, z
	p.svPosAt = now
	p.svSync = true
	if corrected {
		p.sendf("SVPOS %.1f %.1f", gfdToSV(x), gfdToSV(z))
	}
	if arrived {
		p.svZone = p.zoneID
		p.send(svMobsLine(p))
	}
}

func svMobState(m *mob.Mob) int32 {
	switch m.State {
	case mob.StateBurrowed:
		return burrowgen.MsStBurrowed()
	case mob.StatePursuing:
		return burrowgen.MsStChase()
	}
	return burrowgen.MsStIdle()
}

// svWireName keeps a label inside one entry: the separators become spaces.
func svWireName(s string) string {
	return strings.NewReplacer(";", " ", ",", " ", "\r", " ", "\n", " ").Replace(s)
}

// svMobsLine is one SVMOBS snapshot for p's zone: the nearest live mobs, nearest first.
func svMobsLine(p *player) string {
	type near struct {
		m *mob.Mob
		d float64
	}
	var list []near
	if reg := gw.mobRegs[p.zoneID]; reg != nil {
		for _, id := range reg.All() {
			m, ok := reg.Get(id)
			if !ok || m.State == mob.StateDead {
				continue
			}
			list = append(list, near{m, math.Hypot(m.Pos.X-p.pos.X, m.Pos.Z-p.pos.Z)})
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].d != list[j].d {
			return list[i].d < list[j].d
		}
		return list[i].m.ID < list[j].m.ID
	})
	if max := int(burrowgen.MsSnapshotMax()); len(list) > max {
		list = list[:max]
	}
	parts := make([]string, 0, len(list))
	for _, n := range list {
		m := n.m
		parts = append(parts, fmt.Sprintf("%s,%.1f,%.1f,%d,%d,%d,%s", displayMobID(m.ID),
			gfdToSV(m.Pos.X), gfdToSV(m.Pos.Z), m.HP, m.MaxHP, svMobState(m), svWireName(m.Label())))
	}
	return fmt.Sprintf("SVMOBS %d %s", p.zoneID, strings.Join(parts, ";"))
}

// svBroadcastMobs sends every SURVIVAL player the snapshot of the zone they are in. Once per tick, gw.mu held.
func svBroadcastMobs() {
	for _, p := range gw.players {
		if !p.svSync {
			continue
		}
		if p.svZone != p.zoneID {
			// moved zones by a MUD command (exit, travel, telecrystal): the hero arrives at the server's spawn point
			p.svZone = p.zoneID
			p.sendf("SVPOS %.1f %.1f", gfdToSV(p.pos.X), gfdToSV(p.pos.Z))
		}
		p.send(svMobsLine(p))
	}
}

// svApproach: `attack` on a mob out of melee range walks a SURVIVAL hero to ms-approach-gap short of it (instead of
// onto it) and tells the client where it now stands. Returns false for a text player (the old behaviour applies).
func svApproach(p *player, m *mob.Mob) bool {
	if !p.svSync {
		return false
	}
	dx, dz := p.pos.X-m.Pos.X, p.pos.Z-m.Pos.Z
	d := math.Hypot(dx, dz)
	gap := float64(burrowgen.MsApproachGap())
	if d < 1e-6 {
		dx, dz, d = 1, 0, 1
	}
	p.pos.X, p.pos.Z = m.Pos.X+dx/d*gap, m.Pos.Z+dz/d*gap
	p.pos.Y = m.Pos.Y
	p.sendf("SVPOS %.1f %.1f", gfdToSV(p.pos.X), gfdToSV(p.pos.Z))
	return true
}
