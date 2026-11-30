package main

// fishing.go -- `fish`: a cast, a wait, a bite; and a skill-up that is a chance, not a certainty.
//
// Founder 2026-11-30: "Fishing: the MUD and Hamr World behave differently. In the MUD you can fish over and over with no cast time and skill
// up on every cast. The longer-cast directives never seem to have made it into the game. Hamr World's cast delay is fine for now, so leave
// it as it is."
//
//   the MUD (text)     `fish` puts the line in the water; the catch is decided fishCastTime later on the game tick. A second `fish` while
//                      the line is out is refused; changing zones or being knocked out reels it in.
//   Hamr World         (a SURVIVAL connection, svpos seen) shows its own cast (the bobber, ~3 s) and its own cooldown, so the server resolves
//                      at once as before, but no sooner than fishSurvivalGap after its last cast -- spamming the command no longer fishes
//                      faster than the animation. (Honest limit: the client says it is SURVIVAL by sending svpos, so a text client that
//                      sends svpos gets the shorter gap. The wait is still enforced; it is just Hamr World's.)
//   skill-ups          a catch raises the skill by fishSkillStep with a chance: fishSkillUpHard when the spot is at or above the angler's
//                      skill, fishSkillUpEasy below it. A trophy still always teaches (+0.5).

import (
	"math/rand"
	"time"

	"dragonsnshit/server/gather"
	"dragonsnshit/server/lineage"
)

const (
	fishCastTime    = 8 * time.Second
	fishSurvivalGap = 3 * time.Second
	fishSkillStep   = 0.1
	fishSkillUpHard = 0.5
	fishSkillUpEasy = 0.15
)

var fishSkillRoll = func() float64 { return rand.Float64() } // tests replace it

func fishOpenPoint(p *player) *gather.FishingPoint {
	for _, fp := range gw.fishPts[p.zoneID] {
		if !fp.Depleted() {
			return fp
		}
	}
	return nil
}

// cmdFishAt: gw.mu held.
func cmdFishAt(p *player, now time.Time) {
	if len(gw.fishPts[p.zoneID]) == 0 {
		p.send("There are no fishing spots in this zone.")
		p.prompt()
		return
	}
	pt := fishOpenPoint(p)
	if pt == nil {
		p.send("All fishing spots here are empty. Wait for them to replenish.")
		p.prompt()
		return
	}
	if p.svSync {
		if now.Before(p.fishReadyAt) {
			p.send("Your line is still out.")
			p.prompt()
			return
		}
		p.fishReadyAt = now.Add(fishSurvivalGap)
		fishResolve(p, pt)
		return
	}
	if !p.fishBiteAt.IsZero() {
		p.send("Your line is already in the water.")
		p.prompt()
		return
	}
	p.fishBiteAt = now.Add(fishCastTime)
	p.fishZone = p.zoneID
	p.sendf("You cast your line at %s and wait for a bite...", pt.Name)
	p.prompt()
}

// fishTick resolves the lines whose wait is over. Once per game tick, gw.mu held.
func fishTick(now time.Time) {
	for _, p := range gw.players {
		if p.fishBiteAt.IsZero() || now.Before(p.fishBiteAt) {
			continue
		}
		p.fishBiteAt = time.Time{}
		if p.zoneID != p.fishZone || (p.homePoint != nil && p.homePoint.IsKO) {
			continue
		}
		pt := fishOpenPoint(p)
		if pt == nil {
			p.send("\r\nThe fish have gone quiet: every spot here is empty.")
			p.prompt()
			continue
		}
		p.send("") // the catch starts on a line of its own (a prompt is usually waiting)
		fishResolve(p, pt)
	}
}

// fishCancel reels in a MUD line that is out (a zone change, a KO).
func fishCancel(p *player, why string) {
	if p.fishBiteAt.IsZero() {
		return
	}
	p.fishBiteAt = time.Time{}
	if why != "" {
		p.send(why)
	}
}

// fishResolve decides one cast at pt.
func fishResolve(p *player, pt *gather.FishingPoint) {
	skill := gather.FishSkill{Level: p.fishingSkill}
	y, err := pt.Attempt(skill)
	if err != nil {
		p.sendf("Fishing failed: %v", err)
		p.prompt()
		return
	}
	if y.ItemID == "" {
		p.sendf("You cast your line at %s but catch nothing.", pt.Name)
	} else if y.Trophy {
		p.sendf(">>> TROPHY! <<< You reel in %s from %s! (x%d)", y.ItemName, pt.Name, y.Qty)
		p.inventory[y.ItemID] += y.Qty
		noteGain(p, y.ItemID, y.Qty, lineage.Harvest, pt.Name, "fish-trophy")
		p.fishingSkill += 0.5
		p.send("  Your fishing skill rises.")
	} else {
		p.sendf("You catch a %s from %s.", y.ItemName, pt.Name)
		p.inventory[y.ItemID] += y.Qty
		noteGain(p, y.ItemID, y.Qty, lineage.Harvest, pt.Name, "fish")
		chance := fishSkillUpEasy
		if pt.Difficulty >= p.fishingSkill {
			chance = fishSkillUpHard
		}
		if fishSkillRoll() < chance {
			p.fishingSkill += fishSkillStep
			p.send("  Your fishing skill rises.")
		}
	}
	if p.fishingSkill > gather.SkillCap {
		p.fishingSkill = gather.SkillCap
	}
	p.sendf("  (Fishing skill: %.1f)", p.fishingSkill)
	p.prompt()
}
