package main

import (
	"math"

	"dragonsnshit/server/mob"
)

// xp_level.go -- diminishing returns on experience from mobs below the hero's level (founder 2026-12-13: "some more diminishing
// marginal returns on xp from lower level mobs they just stay in the starter zones and farm").
//
// Mobs carry no level, so one is implied from their max HP, fitted to the dungeon rooms, the one place a level is written next to
// an HP (server/mob/dungeon_rooms_gen.go: minions are Lv9 244 HP, Lv14 433, Lv18 600, i.e. HP ~= 14.6 * L^1.3). Inverted, that puts
// the starter zones at Lv2-6: rabbit 2, worm 4, wolf/slime/skeleton 5-6. An elite or boss has more HP, so it reads as higher level.
//
// A kill's experience is then multiplied by xpFalloff per level the mob is below the reference level (the hero's, or in a party the
// LOWEST level among the members in the zone, founder: "no do the lowest level", so a group carrying a newcomer still earns from the
// mobs that newcomer is fighting), and is nothing at all once the mob is xpTooWeakGap or more levels down. A mob at or above the
// reference level is unchanged.

const (
	xpLevelHPScale = 14.6 // HP ~= xpLevelHPScale * L^xpLevelHPExp
	xpLevelHPExp   = 1.3
	xpFalloff      = 0.7 // per level below
	xpTooWeakGap   = 10  // this many levels below or more: no experience
)

// mobImpliedLevel is the level a mob's max HP stands for (at least 1).
func mobImpliedLevel(m *mob.Mob) int {
	if m == nil || m.MaxHP <= 0 {
		return 1
	}
	l := int(math.Round(math.Pow(float64(m.MaxHP)/xpLevelHPScale, 1/xpLevelHPExp)))
	if l < 1 {
		return 1
	}
	return l
}

// xpLevelFactor is the share of a kill's experience left for a reference level ref against a mob of level mobLvl.
func xpLevelFactor(ref, mobLvl int) float64 {
	gap := ref - mobLvl
	switch {
	case gap <= 0:
		return 1
	case gap >= xpTooWeakGap:
		return 0
	}
	return math.Pow(xpFalloff, float64(gap))
}

// killXPReferenceLevel is the level a kill is judged against: the killer's, or the lowest among its party in the same zone.
// Caller holds gw.mu.
func killXPReferenceLevel(p *player) int {
	ref := 1
	if p.charXP != nil {
		ref = p.charXP.Level
	}
	if id, ok := gw.playerParty[p.slot]; ok {
		if pt, ok := gw.parties[id]; ok {
			for _, slot := range pt.All() {
				if op, ok := gw.players[slot]; ok && op.zoneID == p.zoneID && op.charXP != nil && op.charXP.Level < ref {
					ref = op.charXP.Level
				}
			}
		}
	}
	return ref
}
