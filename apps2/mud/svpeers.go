package main

// svpeers.go -- the other heroes in SURVIVAL (founder 2026-12-01: "still not seeing the other players in the world ... if im
// logged in on 2 characters you only see yourself and the mobs").
//
//   server -> client   SVPEERS <zone> <entries>   the other players in the hero's zone, nearest first (at most svPeersMax),
//                      "name,x,z,job,level,hp%,flags,target" joined by ';'. x z in SURVIVAL units (a GUI player's reported
//                      position; a text player's MUD position). flags: 1 casting, 2 knocked out, 4 a GUI player (its position
//                      moves smoothly; a text player's jumps between rooms). target: the mob it is fighting, or "-".
//
// Sent 4 times a second to every SURVIVAL client, only when its line changed (svPeersLoop), and right after it arrives in a zone.
// The client draws each peer as a hero with a nameplate and eases it toward each new position.

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"dragonsnshit/server/gameclock"
)

const svPeersMax = 12
const svPeersRate = 250 * time.Millisecond

func svPeersLine(p *player, now time.Time) string {
	type near struct {
		o *player
		d float64
	}
	var list []near
	for _, o := range gw.players {
		if o == p || o.zoneID != p.zoneID || o.name == "" {
			continue
		}
		list = append(list, near{o, math.Hypot(o.pos.X-p.pos.X, o.pos.Z-p.pos.Z)})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].d != list[j].d {
			return list[i].d < list[j].d
		}
		return list[i].o.name < list[j].o.name
	})
	if len(list) > svPeersMax {
		list = list[:svPeersMax]
	}
	parts := make([]string, 0, len(list))
	for _, n := range list {
		o := n.o
		flags := 0
		if o.castingSpell != "" && now.Before(o.castingCompletesAt) {
			flags |= 1
		}
		if o.hp <= 0 {
			flags |= 2
		}
		if o.svSync {
			flags |= 4
		}
		hpPct := 0
		if o.maxHP > 0 {
			hpPct = o.hp * 100 / o.maxHP
			if hpPct < 0 {
				hpPct = 0
			}
		}
		lvl := 0
		if o.charXP != nil {
			lvl = o.charXP.Level
		}
		tgt := "-"
		if o.combat != nil && o.combat.TargetMobID != "" {
			tgt = svWireName(displayMobID(o.combat.TargetMobID))
		}
		parts = append(parts, fmt.Sprintf("%s,%.1f,%.1f,%s,%d,%d,%d,%s", svWireName(o.name), gfdToSV(o.pos.X), gfdToSV(o.pos.Z),
			svWireName(o.jobID), lvl, hpPct, flags, tgt))
	}
	return fmt.Sprintf("SVPEERS %d %s", p.zoneID, strings.Join(parts, ";"))
}

// svBroadcastPeers sends each SURVIVAL client its zone's peers when they changed (force: send anyway). gw.mu held.
func svBroadcastPeers(force bool) {
	now := gameclock.Now()
	for _, p := range gw.players {
		if !p.svSync {
			continue
		}
		line := svPeersLine(p, now)
		if !force && line == p.svPeersLast {
			continue
		}
		p.svPeersLast = line
		p.send(line)
	}
}

func svPeersLoop() {
	t := time.NewTicker(svPeersRate)
	defer t.Stop()
	for range t.C {
		gw.mu.Lock()
		svBroadcastPeers(false)
		gw.mu.Unlock()
	}
}
