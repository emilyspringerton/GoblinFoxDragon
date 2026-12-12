package main

// SURVIVAL's server half. SURVIVAL (DragonsNShit's code name: the SHANKPHONE's Survival button, PARENA stdlib/shankpit_survival) is a
// client-side playfield; its telecrystals are authored in the shared WORLDMAP file data/maps/survival_city.wmap (a copy of PARENA's,
// pinned by a drift test). The client predicts a cast, but THIS file owns the verdict: whether the crystal exists, whether the reported
// position is in its ring, the re-cast guard, the cost (Flow, charged only on a jump), the destination, and the travel-from-combat gate
// (the 742 ms wait and the d20) -- every number from the PARENA contract via burrowgen, the same functions the client compiled.
//
//   client -> server   svtravel <crystal_id> <x> <z> <fight 0|1>      (a chat-log command like any other)
//   server -> client   SVTRAVEL OK <id> <dx> <dz> <yaw_deg> <cost>    the jump is yours; Flow already charged
//                      SVTRAVEL FIZZLE <id>                           the d20 failed; nothing charged
//                      SVTRAVEL NO <id> <reason>                      unknown | out-of-ring | guard | flow | pending | ko | usage
//
// Trust boundary, honestly: the position and the fight flag are client-reported (the server does not simulate SURVIVAL's physics); the
// ring test only stops a client from casting a crystal it is nowhere near. The server's own combat state is OR-ed into `fight`.

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"dragonsnshit/apps2/mud/internal/burrowgen"
	"dragonsnshit/apps2/mud/internal/wmap"
	"dragonsnshit/server/gameclock"
)

const svRecastGuard = 250 * time.Millisecond

var svCrystals = map[string]wmap.Crystal{}

func loadSurvivalCrystals(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	m, err := wmap.Parse(f)
	if err != nil {
		return err
	}
	if err := m.Validate(); err != nil {
		return err
	}
	cs := map[string]wmap.Crystal{}
	for _, z := range m.Zones {
		for _, c := range z.Crystals {
			cs[c.ID] = c
		}
	}
	svCrystals = cs
	return nil
}

// svCheck is the pure part of the verdict (everything but the combat wait): "" = may cast, else the NO reason.
func svCheck(c wmap.Crystal, known bool, x, z float32, flow int, sinceLast time.Duration, ko, pending bool) string {
	switch {
	case !known:
		return "unknown"
	case ko:
		return "ko"
	case pending:
		return "pending"
	case !burrowgen.CrystalStillInRing(x, z, c.X, c.Z, c.R):
		return "out-of-ring"
	case sinceLast < svRecastGuard:
		return "guard"
	case flow < c.Cost:
		return "flow"
	}
	return ""
}

func svOK(c wmap.Crystal) string {
	return fmt.Sprintf("SVTRAVEL OK %s %g %g %g %d", c.ID, c.DX, c.DZ, c.Yaw, c.Cost)
}

// cmdSVTravel: svtravel <crystal_id> <x> <z> <fight>. Caller (handle) holds gw.mu.
func cmdSVTravel(p *player, args []string) {
	if len(args) < 4 {
		p.send("SVTRAVEL NO - usage")
		return
	}
	id := args[0]
	x, ex := strconv.ParseFloat(args[1], 32)
	z, ez := strconv.ParseFloat(args[2], 32)
	if ex != nil || ez != nil {
		p.send("SVTRAVEL NO " + id + " usage")
		return
	}
	fight := args[3] == "1" || inCombat(p)
	c, known := svCrystals[id]
	if why := svCheck(c, known, float32(x), float32(z), p.flow, gameclock.Since(p.svLastCast), p.homePoint.IsKO, p.svPending); why != "" {
		p.send("SVTRAVEL NO " + id + " " + why)
		return
	}
	if !fight {
		p.flow -= c.Cost
		p.svLastCast = gameclock.Now()
		p.send(svOK(c))
		return
	}
	// travel from combat: the contract's wait, then its d20
	p.svPending = true
	gameAfter(combatTravelDelay, func() { // training.go: real time live, game time under --fast-forward; gw.mu held
		p.svPending = false
		p.svLastCast = gameclock.Now()
		if p.homePoint.IsKO {
			p.send("SVTRAVEL NO " + id + " ko")
			return
		}
		if burrowgen.TravelRollFails(int32(combatTravelRoll())) || p.flow < c.Cost {
			p.send("SVTRAVEL FIZZLE " + id)
			return
		}
		p.flow -= c.Cost
		p.send(svOK(c))
	})
}
