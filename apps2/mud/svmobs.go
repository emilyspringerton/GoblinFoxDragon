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
//   client -> server   svpos <x> <z> <epoch>       (epoch: the last SVZONE's; a report from an older epoch is dropped)
//   server -> client   SVPOS <x> <z>               where the server says the hero is (clamped, or walked to a target)
//                      SVZONE <epoch> <zone> <x> <z>  the server moved the hero: a zone change (an edge walked off: just inside
//                                                  the opposite edge, wm_mobsync ms-arrive-x/z), a respawn, a teleport
//                      SVMOBS <zone> <entries>     every 1 Hz tick and right after arriving in a zone: the nearest live
//                                                  mobs, "id,x,z,hp,hpmax,state,name" joined by ';'
//
// Combat stays the MUD's: the mob swings at the reported position on its own clock and `attack <id>` starts the
// player's auto-attack (SVTGT / SVSWING below: the client runs the hero to the weapon's reach, the server swings). Trust boundary, honestly: the hero's position is client-reported (WoW-style), bounded by the
// speed rule; mob positions, HP, aggro, damage, deaths and respawns are the server's alone.

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"dragonsnshit/apps2/mud/internal/burrowgen"
	"dragonsnshit/server/gameclock"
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
	if len(args) >= 3 && p.svSync {
		// sent before the client heard the last SVZONE: it still describes where the hero was before the move. Dropped, and
		// (at most every 2 s) the client is told the current epoch and position again: a page that reloaded or reconnected
		// starts back at epoch 0 and would otherwise never be heard from again.
		if e, err := strconv.Atoi(args[2]); err == nil && e != p.svEpoch {
			if now.Sub(p.svResyncAt) > 2*time.Second {
				p.svResyncAt = now
				p.sendf("SVZONE %d %d %.1f %.1f", p.svEpoch, p.zoneID, gfdToSV(p.pos.X), gfdToSV(p.pos.Z))
			}
			return
		}
	}
	x := float64(burrowgen.MsClamp(float32(svToGFD(sx))))
	z := float64(burrowgen.MsClamp(float32(svToGFD(sz))))
	fresh := !p.svSync
	if fresh {
		// Founder 2026-12-03: "PERSISTANCE PLEASE WHEN I LOG IN I ... AM SPAWNED ON TOP OF WORM KING". A page that just loaded or
		// reconnected starts in the Meadow at its spawn and reports that; it is not where the hero is. The server's own place (the
		// saved character's zone and position, or where the last session left it) wins: the page is told with SVZONE and moves there.
		x, z = p.pos.X, p.pos.Z
	}
	arrived := fresh || p.svZone != p.zoneID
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
	if !arrived && castMoved(p, x, z, now) {
		interruptCast(p, "move") // svcast.go: a cast needs the caster standing still
	}
	p.pos.X, p.pos.Z = x, z
	p.svPosAt = now
	p.svSync = true
	svSavePlace(p, now)
	if corrected {
		p.sendf("SVPOS %.1f %.1f", gfdToSV(x), gfdToSV(z))
	}
	if fresh && len(args) >= 3 {
		// a fresh SURVIVAL stream: tell it where the hero is (zone and spot), and the epoch its next reports must carry. A new epoch,
		// so the page's reports from its Meadow spawn (sent before this arrives) are dropped instead of dragging the hero back.
		p.svEpoch++
		p.sendf("SVZONE %d %d %.1f %.1f", p.svEpoch, p.zoneID, gfdToSV(x), gfdToSV(z))
	}
	if arrived {
		p.svZone = p.zoneID
		p.send(svMobsLine(p))
		p.send(groundDropsLine(p.zoneID)) // grounddrops.go: this zone's drops
		p.svTgt = svTgtUnsent             // tell the client the hero's weapon kind (and target) at once, fists before the first fight
		svSyncTarget(p)
		p.svPeersLast = svPeersLine(p, now)
		p.send(p.svPeersLast)      // svpeers.go: the other heroes here
		svSendActors(p, now, true) // actor_view.go: this zone's read-only actor snapshot
	}
}

// svArrive tells a SURVIVAL client where the server has put its hero after moving it (cmdGo, a respawn, any zone change):
// SVZONE with a new epoch, then this zone's mobs. Reports still in flight from before carry the old epoch and are dropped,
// so they cannot drag the hero back to where it stood in the last zone. Must be called with gw.mu held.
func svArrive(p *player) {
	if !p.svSync {
		return
	}
	if p.castingSpell != "" && p.zoneID != p.castZone {
		interruptCast(p, "leave the area") // svcast.go
	}
	p.svEpoch++
	p.svZone = p.zoneID
	p.svPosAt = gameclock.Now()
	p.sendf("SVZONE %d %d %.1f %.1f", p.svEpoch, p.zoneID, gfdToSV(p.pos.X), gfdToSV(p.pos.Z))
	p.send(svMobsLine(p))
	p.send(groundDropsLine(p.zoneID)) // grounddrops.go: this zone's drops
	p.svTgt = svTgtUnsent
	svSyncTarget(p)
	p.svPeersLast = svPeersLine(p, gameclock.Now())
	p.send(p.svPeersLast)                  // svpeers.go: the other heroes here
	svSendActors(p, gameclock.Now(), true) // actor_view.go: this zone's read-only actor snapshot
	// svcraft.go: the old zone's crafting rows must never be clickable in the new one, so the next
	// snapshot is forced even when the hero can afford exactly the same recipes here.
	p.svCraftLast, p.svCraftSig, p.svCraftForce = "", 0, p.svCraftOpen
}

// svCompassSide: the edge a move leaves by, in wm_mobsync's numbering (1 north, 2 south, 3 east, 4 west); 0 for up/down/other.
func svCompassSide(dir string) int {
	switch dir {
	case "north", "n":
		return 1
	case "south", "s":
		return 2
	case "east", "e":
		return 3
	case "west", "w":
		return 4
	}
	return 0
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
	now := gameclock.Now()
	for _, p := range gw.players {
		if !p.svSync {
			continue
		}
		if p.svZone != p.zoneID {
			// moved zones by a path that did not call svArrive (travel, telecrystal, dungeon, voyage): it arrives at the server's point
			svArrive(p)
		} else {
			p.send(svMobsLine(p))
			svSyncTarget(p)
		}
		svSendActors(p, now, false) // actor_view.go: this zone's read-only actor snapshot when it changed
		svSendCraft(p, now, false)  // svcraft.go: the crafting window's rows, only while it is open and only when they changed
		svSendBagIfChanged(p)       // svkit.go: the bag and gear page, only when they changed (an AH listing, a shop, loot ...)
		p.send(svStatLine(p))       // svkit.go: the unit frame and the in-combat flag
		p.send(svBuffsLine(p, now)) // svkit.go: the buff bar
		if line := svWeatherLine(p, now); line != p.svWeatherLast || now.Sub(p.svWeatherAt) > svWeatherHeartbeat {
			p.svWeatherLast, p.svWeatherAt = line, now
			p.send(line) // svweather.go: the weather the server owns (a change at once; otherwise a once-a-minute heartbeat)
		}
	}
}

// ---- auto-attack, RTS / FPS style ---------------------------------------------------------------------------------------
//
// Founder 2026-11-29: "right clicking on mobs has the player run up and start auto attacking ... each weapon should have a
// range and when you right click a mob it runs up and when in range it stops and starts auto firing at the mob but we need to
// implement it just like auto attack via the GFD server so there is variation on damage done and there is the ability to miss".
//
// `attack <id>` from a SURVIVAL hero no longer moves the hero (the old svApproach teleported it next to the mob, which is also
// what made a chain of stray `attack`s look like the hero flying from mob to mob). It sets the target and answers
//
//   SVTGT <id> <reach> <kind>      reach in SURVIVAL units, kind 0 unarmed (fists), 1 a blade or club (the knife), 2 ranged
//   SVTGT - <reach> <kind>         no target (killed, gone, `stop`, KO ...; and on arriving in a zone, so the client knows the kind)
//
// The client runs the hero in until it is inside the reach and stops. The swing itself is the MUD's ordinary auto-attack (the
// swing timer, resolvePlayerAutoAttackDamage's hit / miss / crit / damage roll, TP, enmity, kills), range-checked against the
// position the client reports, and every swing is told to the client so it can show it:
//
//   SVSWING <id> <damage> <crit>   damage -1 = a miss; a hit is followed by a fresh SVMOBS so the HP bar moves at once
//
// The arsenal (the client's guns) stays the client's job abilities: they do not touch server mobs yet.

const svTgtUnsent = "\x00" // p.svTgt before the client was told anything

const svReachSlack = 0.75 // GFD units the server allows past the reach: the hero's position is 4 reports a second behind

// svWeaponReach is the auto-attack reach in GFD units and the kind the client shows, by main-hand weapon type.
// First guesses to tune: fists and daggers at arm's length, long blades and staves a little more, bows across a room.
func svWeaponReach(weaponType string) (reach float64, kind int) {
	switch weaponType {
	case weaponTypeH2H:
		return 3.0, 0
	case "dagger", "instrument":
		return 3.0, 1
	case "sword", "axe", "katana", "club":
		return 3.5, 1
	case "greatsword", "greataxe", "staff", "polearm", "scythe":
		return 4.0, 1
	case "bow", "crossbow", "gun", "throwing":
		return 25.0, 2
	}
	return playerMeleeRng, 1
}

func svReachFor(p *player) float64 {
	r, _ := svWeaponReach(currentWeaponType(p))
	return r
}

// svEngage is cmdAttack for a SURVIVAL hero: target, tell the client the reach, no movement. False for a text player.
func svEngage(p *player, m *mob.Mob) bool {
	if !p.svSync {
		return false
	}
	reach, _ := svWeaponReach(currentWeaponType(p))
	p.combat.MeleeRange = reach + svReachSlack
	p.combat.TargetMobID = m.ID
	svSyncTarget(p)
	if mob.Dist(p.pos, m.Pos) > p.combat.MeleeRange {
		p.sendf("You go after %s (%s).", displayMobID(m.ID), m.Label())
	} else {
		p.sendf("You target %s (%s). Auto-attacking.", displayMobID(m.ID), m.Label())
	}
	p.prompt()
	return true
}

// svSyncTarget sends SVTGT when the server's target differs from the one the client was last told (every path that clears
// p.combat.TargetMobID is covered by the per-tick call in svBroadcastMobs; attack and stop call it at once).
func svSyncTarget(p *player) {
	if !p.svSync {
		return
	}
	id := p.combat.TargetMobID
	if id == p.svTgt {
		return
	}
	p.svTgt = id
	reach, kind := svWeaponReach(currentWeaponType(p))
	if id == "" {
		p.sendf("SVTGT - %.1f %d", gfdToSV(reach), kind) // no target; the reach and kind still say what the hero holds
		return
	}
	p.sendf("SVTGT %s %.1f %d", displayMobID(id), gfdToSV(reach), kind)
}

// svSwing tells a SURVIVAL client one resolved auto-attack swing (damage -1 = a miss).
func svSwing(p *player, mobID string, damage int, crit bool) {
	if !p.svSync {
		return
	}
	c := 0
	if crit {
		c = 1
	}
	p.sendf("SVSWING %s %d %d", displayMobID(mobID), damage, c)
	if damage >= 0 {
		p.send(svMobsLine(p))
	}
}

// svNearLine answers `svnear` for a SURVIVAL client (founder 2026-11-29: "when i get to the edge of the zone it needs to switch me over to
// the new zone ... we should be able to see into the next zone before we are even in it"): the room behind each compass exit of the
// player's room, "SVNEAR n=<room>;e=<room>" (north, south, east, west only; a direction that is not listed has no exit, and the client
// draws a wall there). A room is named the way the client keys it (the "=== <room> ===" heading), so the client can grow its trees and
// water from the same seed before the player walks in.
func svNearLine(zoneID int) string {
	var parts []string
	for _, d := range []struct{ word, key string }{{"north", "n"}, {"south", "s"}, {"east", "e"}, {"west", "w"}} {
		if to, ok := exits[zoneID][d.word]; ok {
			name := strings.NewReplacer(";", ",", "=", "-", "\r", " ", "\n", " ").Replace(zoneName(to))
			parts = append(parts, d.key+"="+name)
		}
	}
	return "SVNEAR " + strings.Join(parts, ";")
}

func cmdSVNear(p *player) { p.send(svNearLine(p.zoneID)) }

// svSavePlace saves the hero's zone and spot to IDUNA every 15 s while it plays (not only on a clean disconnect: a deploy or a
// crash would otherwise lose it). Off the lock: the save is an HTTP call.
func svSavePlace(p *player, now time.Time) {
	if gw == nil || gw.iduna == nil || now.Sub(p.svSavedAt) < 15*time.Second {
		return
	}
	charID, ok := gw.charIDBySlot[p.slot]
	if !ok {
		return
	}
	p.svSavedAt = now
	zone, x, y, z := p.zoneID, p.pos.X, p.pos.Y, p.pos.Z
	go func() { _ = gw.iduna.UpdatePosition(charID, zone, x, y, z) }()
}
