package main

// league_bots_travel.go -- the league bots walk (founder 2026-12-13: "can we add some travel time to the bots theyy just pop around
// turbo farming"). A headless player's `attack` closes the distance in one jump (cmdAttack's auto-approach, made for the text game),
// and `go <dir>` puts it in the next zone at once, so a bot used to blink from mob to mob and zone to zone.
//
// Now a bot's `attack <id>` on a mob out of reach, or its `go <dir>`, becomes a trip: leagueBotsWalk moves it at leagueBotWalkSpeed
// (a person runs at 8) toward the mob, which it follows if the mob moves, or to the zone's edge on that side (the spawn point for up
// and down), four times a second, so Hamr World's SVPEERS shows it walking. Only on arrival does the command run, and a bot that left
// by an edge arrives at the opposite edge of the new zone, as a SURVIVAL hero does. While a bot is on a trip it makes no other
// decision. A trip ends early if the bot is knocked out, changes zone some other way, its mob dies, or it takes over leagueBotTripMax.
//
// And because a kill far below a hero is now worth little or nothing (xp_level.go), a bot whose prey is worth under
// leagueBotMoveOnBelow of its experience looks one exit over for a zone whose mobs suit its level better (leagueBotBetterExit).

import (
	"math"
	"strings"
	"time"

	"dragonsnshit/apps2/mud/internal/burrowgen"
	"dragonsnshit/server/gameclock"
	"dragonsnshit/server/mob"
)

const (
	leagueBotWalkSpeed   = 6.0 // GFD units per second
	leagueBotWalkEvery   = 250 * time.Millisecond
	leagueBotTripMax     = 90 * time.Second
	leagueBotMoveOnBelow = 0.3 // a target worth less than this share of its experience sends the bot looking for a better zone
)

type leagueBotTrip struct {
	zone    int
	goal    mob.Pos
	mobID   string // "" = walking to goal
	then    string // the command to run on arrival
	side    int    // svCompassSide of a `go`, 0 otherwise
	started time.Time
	last    time.Time
}

// leagueBotTrips: bot slot -> its trip. Guarded by gw.mu.
var leagueBotTrips = map[string]*leagueBotTrip{}

// leagueBotTraveling reports whether the bot is on a trip. Caller holds gw.mu.
func leagueBotTraveling(p *player) bool { return leagueBotTrips[p.slot] != nil }

// leagueBotPlanTrip turns a decided command into a trip when it needs one, and returns the command to run now ("" when the trip
// will run it on arrival). Caller holds gw.mu.
func leagueBotPlanTrip(p *player, cmd string, now time.Time) string {
	f := strings.Fields(cmd)
	if len(f) != 2 {
		return cmd
	}
	t := &leagueBotTrip{zone: p.zoneID, then: cmd, started: now, last: now}
	switch f[0] {
	case "attack":
		reg := gw.mobRegs[p.zoneID]
		if reg == nil {
			return cmd
		}
		m, ok := reg.Get(f[1])
		if !ok || planarDist(p.pos, m.Pos) <= leagueBotReach() {
			return cmd
		}
		t.mobID, t.goal = m.ID, m.Pos
	case "go":
		if _, ok := exits[p.zoneID][f[1]]; !ok {
			return cmd
		}
		t.side = svCompassSide(f[1])
		t.goal = leagueBotEdge(p, t.side)
		if planarDist(p.pos, t.goal) <= 0.5 {
			return cmd
		}
	default:
		return cmd
	}
	leagueBotTrips[p.slot] = t
	return ""
}

func leagueBotReach() float64 { return mob.DefaultPlayerMeleeRange - 0.5 }

// leagueBotEdge is where a bot leaves its zone by: the edge on that side (north +Z, east +X), keeping its other coordinate, or the
// zone's spawn point for up and down.
func leagueBotEdge(p *player, side int) mob.Pos {
	edge := float64(burrowgen.MsZoneHalf()) - 1
	clamp := func(v float64) float64 { return math.Max(-edge, math.Min(edge, v)) }
	pos := mob.Pos{X: clamp(p.pos.X), Y: p.pos.Y, Z: clamp(p.pos.Z)}
	switch side {
	case 1:
		pos.Z = edge
	case 2:
		pos.Z = -edge
	case 3:
		pos.X = edge
	case 4:
		pos.X = -edge
	default:
		if z, ok := gw.zoneMgr.Get(p.zoneID); ok {
			pos = mob.Pos{X: z.SpawnX, Y: z.SpawnY, Z: z.SpawnZ}
		}
	}
	return pos
}

type leagueBotArrival struct {
	charID, cmd string
	side        int
}

// leagueBotsStep moves every bot on a trip one step and returns the arrivals, whose commands the caller runs without gw.mu.
// Caller holds gw.mu.
func leagueBotsStep(now time.Time) []leagueBotArrival {
	var out []leagueBotArrival
	for slot, t := range leagueBotTrips {
		p := gw.players[slot]
		if p == nil || p.homePoint.IsKO || p.zoneID != t.zone || now.Sub(t.started) > leagueBotTripMax {
			delete(leagueBotTrips, slot)
			continue
		}
		stop := 0.5
		if t.mobID != "" {
			m, ok := gw.mobRegs[t.zone].Get(t.mobID)
			if !ok || m.State == mob.StateDead {
				delete(leagueBotTrips, slot)
				continue
			}
			t.goal, stop = m.Pos, leagueBotReach()
		}
		dt := now.Sub(t.last).Seconds()
		t.last = now
		if dt > 1 {
			dt = 1
		}
		dx, dz := t.goal.X-p.pos.X, t.goal.Z-p.pos.Z
		d := math.Hypot(dx, dz)
		if d > stop {
			step := math.Min(leagueBotWalkSpeed*dt, d-stop+0.1)
			p.pos.X += dx / d * step
			p.pos.Z += dz / d * step
			d -= step
		}
		if d <= stop {
			delete(leagueBotTrips, slot)
			out = append(out, leagueBotArrival{strings.TrimPrefix(slot, "headless:"), t.then, t.side})
		}
	}
	return out
}

// leagueBotsWalk runs the trips until the process exits.
func leagueBotsWalk() {
	for {
		time.Sleep(leagueBotWalkEvery)
		leagueBotsWalkOnce(gameclock.Now())
	}
}

// leagueBotsWalkOnce is one step of every trip, and the arrivals' commands. Takes gw.mu itself.
func leagueBotsWalkOnce(now time.Time) {
	gw.mu.Lock()
	arrivals := leagueBotsStep(now)
	gw.mu.Unlock()
	for _, a := range arrivals {
		leagueBotArrive(a)
	}
}

// leagueBotArrive runs an arrived trip's command; a bot that left by an edge comes in at the new zone's opposite edge.
func leagueBotArrive(a leagueBotArrival) {
	gw.mu.Lock()
	p := gw.players["headless:"+a.charID]
	from := mob.Pos{}
	if p != nil {
		from = p.pos
	}
	gw.mu.Unlock()
	if p == nil {
		return
	}
	_, _ = runHeadlessCommand(a.charID, a.cmd)
	if a.side == 0 {
		return
	}
	gw.mu.Lock()
	defer gw.mu.Unlock()
	if strings.HasPrefix(a.cmd, "go ") && !p.homePoint.IsKO {
		p.pos.X = float64(burrowgen.MsArriveX(int32(a.side), float32(from.X)))
		p.pos.Z = float64(burrowgen.MsArriveZ(int32(a.side), float32(from.Z)))
	}
}

// leagueBotZoneScore is how well a zone's live mobs suit a bot of level lvl: the mean experience share of the mobs it can take
// (a mob more than 3 levels above counts as 0: too dangerous). Caller holds gw.mu.
func leagueBotZoneScore(zoneID, lvl int) float64 {
	reg := gw.mobRegs[zoneID]
	if reg == nil {
		return 0
	}
	sum, n := 0.0, 0
	for _, id := range reg.All() {
		m, ok := reg.Get(id)
		if !ok || m.State == mob.StateDead || strings.HasPrefix(id, "nm-") || strings.HasPrefix(id, "hnm-") {
			continue
		}
		ml := mobImpliedLevel(m)
		if ml <= lvl+3 {
			sum += xpLevelFactor(lvl, ml)
		}
		n++
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

// leagueBotBetterExit is the exit to a neighbouring zone that suits the bot clearly better than this one ("" for none).
// Caller holds gw.mu.
func leagueBotBetterExit(p *player) string {
	lvl := killXPReferenceLevel(p)
	best, bestScore := "", leagueBotZoneScore(p.zoneID, lvl)+0.1
	for _, dir := range trainingGoDirs {
		dest, ok := exits[p.zoneID][dir]
		if !ok {
			continue
		}
		if s := leagueBotZoneScore(dest, lvl); s > bestScore {
			best, bestScore = dir, s
		}
	}
	return best
}

// leagueBotMoveOn: when the bot is about to attack a mob worth under leagueBotMoveOnBelow of its experience and a neighbouring
// zone suits it better, the `go` there instead. Caller holds gw.mu.
func leagueBotMoveOn(p *player, cmd string) string {
	f := strings.Fields(cmd)
	if len(f) != 2 || f[0] != "attack" {
		return cmd
	}
	reg := gw.mobRegs[p.zoneID]
	if reg == nil {
		return cmd
	}
	m, ok := reg.Get(f[1])
	if !ok || xpLevelFactor(killXPReferenceLevel(p), mobImpliedLevel(m)) >= leagueBotMoveOnBelow {
		return cmd
	}
	if dir := leagueBotBetterExit(p); dir != "" {
		return "go " + dir
	}
	return cmd
}
