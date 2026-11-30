package main

// svroster.go -- Hamr MUD's mob buttons (the SHANKPHONE GFD screen's "who is here" column) kept live by the server.
//
// Founder 2026-11-30: "each mob button's health bar updates with all damage. Right now it only seems to update when Venom's AoE
// lands" and "a mob's button is removed when it dies". The text client could only learn a mob's HP from a full "Creatures here:"
// list (a look, or Venom's), because hit messages are worded a dozen ways and most do not name the mob. So a GUI client asks for
// a roster instead:
//
//   client -> server   svroster on                 this connection is a GUI client: send it the roster (silent; no prompt)
//   server -> client   SVROSTER <zone> <entries>   every live mob in the player's zone, "id,hp,hpmax,burrowed,name" joined by ';'
//                                                  (sorted by id: a stable order, so an unchanged
//                                                  roster compares equal). Sent at once, then on the 1 Hz
//                                                  tick whenever it differs from the last one sent -- so every damage source
//                                                  (melee, spells, DoTs, pets, other players), every death (the entry is gone)
//                                                  and every respawn reaches the buttons within a second, and nothing is sent
//                                                  while nothing changes.
//
// A plain telnet player never sends `svroster on` and never sees the line.

import (
	"fmt"
	"sort"
	"strings"

	"dragonsnshit/server/mob"
)

const svRosterMax = 24 // the client's creature table (nk_gfd.prn gfd-max-cr)

func svRosterLine(p *player) string {
	var parts []string
	if reg := gw.mobRegs[p.zoneID]; reg != nil {
		ids := reg.All() // map order: sorted so an unchanged roster is byte-identical
		sort.Strings(ids)
		for _, id := range ids {
			if len(parts) >= svRosterMax {
				break
			}
			m, ok := reg.Get(id)
			if !ok || m.State == mob.StateDead || m.HP <= 0 {
				continue
			}
			b := 0
			if m.State == mob.StateBurrowed {
				b = 1
			}
			parts = append(parts, fmt.Sprintf("%s,%d,%d,%d,%s", displayMobID(m.ID), m.HP, m.MaxHP, b, svWireName(m.Label())))
		}
	}
	return fmt.Sprintf("SVROSTER %d %s", p.zoneID, strings.Join(parts, ";"))
}

// svSendRoster sends p's roster if it changed since the last one (force: always). gw.mu held.
func svSendRoster(p *player, force bool) {
	if !p.svRoster {
		return
	}
	line := svRosterLine(p)
	if !force && line == p.svRosterLast {
		return
	}
	p.svRosterLast = line
	p.send(line)
}

func cmdSVRoster(p *player, args []string) {
	on := len(args) == 0 || args[0] != "off"
	p.svRoster = on
	p.svRosterLast = ""
	if on {
		svSendRoster(p, true)
	}
}

// svBroadcastRosters: once per tick, gw.mu held.
func svBroadcastRosters() {
	for _, p := range gw.players {
		svSendRoster(p, false)
	}
}
