package main

// JOB_SPELL_SYSTEM_NORTHSTAR.md §5 -- real combat damage formula, replacing the previous flat
// `playerDamage = 30`/per-mob-`MeleeDamage` deterministic hits on both sides with STR-scaled
// random damage, DEX-based crit, one shared accuracy/evasion roll, and VIT-based reduction.
// Founder direction: "combat loop is too deterministic i always hit for 30 no matter what class
// there should be randomness in the damage... STR should increase auto attack damage mean...
// attacks can critical (dex based) attacks can miss - same with the incoming damage VIT reduces
// the actual damage coming in agi increases evasion which effectively decreases the enemy
// accuracy." Also: "Combat damage formula overhaul also needs to use marble bag RNG with pity."

import (
	"math/rand"
	"time"

	"dragonsnshit/server/job"
	"dragonsnshit/server/rng"
	"dragonsnshit/server/status"
)

const (
	combatBaseHitChance = 90 // percent, before DEX/AGI adjustment (player's own attacks)
	combatMinHitChance  = 50
	combatMaxHitChance  = 99

	combatBaseCritChance = 5 // percent, before DEX adjustment
	combatMaxCritChance  = 50
	combatCritMultiplier = 1.5

	combatDamageVarianceLow  = 0.8 // -20%
	combatDamageVarianceHigh = 1.2 // +20%

	// combatMobBaseHitChance/CritChance (real, named v0 answer to JOB_SPELL_SYSTEM_NORTHSTAR.md
	// §5's own open question: mobs get a simple flat baseline here, not a full STR/DEX/VIT/AGI
	// stat block -- every mob spawn site in this file would need real numbers for the latter,
	// a real, separate, larger change than this pass. A real per-mob stat block is a real,
	// named future refinement, not a silently-abandoned gap.
	combatMobBaseHitChance  = 85
	combatMobBaseCritChance = 5
)

// combatRNG is this file's own random source for every combat roll below -- a real
// *rand.Rand, not the deprecated top-level rand.Seed/rand.Intn, so it can be swapped for a
// seeded one in tests that need deterministic output.
var combatRNG = rand.New(rand.NewSource(time.Now().UnixNano())) // wallclock: RNG seed entropy, not game time

// playerCombatStats returns p's real, current job (+ sub-job) stats PLUS real equipment stat
// bonuses -- the same CombinedStats()-or-fall-back-to-StatsFor(jobID) pattern cmdCastBlackMagic's
// own INT-bonus lookup already established for the job half, extended here (2026-09-12, real,
// found-live gap the founder scoped while asking for a starting weapon: "the IDUNA backend item
// database... seems like its not hooked up at all") to actually apply equipped gear. Before this
// fix, `gear.Equipment.ComputeStats` was computed at equip/unequip time ONLY to print a cosmetic
// "Stat changes:" line -- every real combat roll (accuracy, crit, damage) read pure job-table
// stats with zero contribution from anything a player has equipped, including a weapon's own
// "attack"/"str" stats. See equipAttackBonus below for the OTHER real half (base weapon damage,
// not an attribute).
func playerCombatStats(p *player) job.Stats {
	var s job.Stats
	if p.charJob != nil {
		if cs, err := p.charJob.CombinedStats(); err == nil {
			s = cs
		}
	}
	if s == (job.Stats{}) {
		if cs, err := job.StatsFor(p.jobID); err == nil {
			s = cs
		}
	}
	eq := gearStats(p)
	s.STR += eq["str"]
	s.DEX += eq["dex"]
	s.VIT += eq["vit"]
	s.AGI += eq["agi"]
	s.INT += eq["int"]
	s.MND += eq["mnd"]
	s.CHR += eq["chr"]
	if f := activeFood(p); f != nil { // cooked food buffs finally count
		s.STR += f.STRBonus
		s.DEX += f.DEXBonus
		s.VIT += f.VITBonus
		s.AGI += f.AGIBonus
		s.INT += f.INTBonus
		s.MND += f.MNDBonus
		s.CHR += f.CHRBonus
	}
	return s
}

// equipStatTotals is the one, real, shared read of a player's own equipped-gear stat totals --
// itemdefReg (this package's own server-authoritative item catalog, already normalized to
// consistent lowercase/underscored keys at load time, see itemdef.normalizeStatKeys) is the same
// registry cmdEquip's own existing "Stat changes:" display already reads, just never previously
// fed back into anything that mattered mechanically. Nil-safe: a player struct built without a
// real Equipment (should not happen in practice, defensive regardless) degrades to "no bonus"
// rather than panicking.
func equipStatTotals(p *player) map[string]int {
	if p.equip == nil {
		return nil
	}
	return p.equip.ComputeStats(itemdefReg)
}

// equipAttackBonus is the real, direct weapon "attack" stat (data/items.json's own real key, e.g.
// the starting Sword's {"attack":10,"str":1}) -- a flat bonus to a player's own base melee damage,
// separate from the STR attribute equipStatTotals above already feeds into playerCombatStats
// (real FFXI precedent: a weapon's own DMG rating and the wielder's STR attribute are two
// independent inputs to melee damage, not the same number). Zero for an unarmed player or any
// equipped item with no "attack" stat of its own (armor, accessories, a weapon that just hasn't
// had one authored) -- a real, honest default, not an error.
func equipAttackBonus(p *player) int {
	return gearStats(p)["attack"]
}

func clampPercent(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// pityRoll performs one binary weighted pick via server/rng's shared marble-bag+pity mechanism,
// always framed from the PLAYER's own perspective regardless of which side of the roll they're
// on: outcome 0 is always the player's real desired result (landing their own hit/crit, or
// avoiding an incoming hit/crit), weighted [desiredChancePercent, 100-desiredChancePercent].
// Pity always favors the player, whether attacking or defending -- a real, deliberate design
// choice (this mechanism's own real purpose is bad-luck protection for the person playing, not
// for mobs), not something either FFXI or the founder's own wording specifies either way.
func pityRoll(desiredChancePercent int, pity *[2]int) bool {
	desiredChancePercent = clampPercent(desiredChancePercent, 0, 100)
	picked := rng.MarbleBagPick([]int{desiredChancePercent, 100 - desiredChancePercent}, pity[:], combatRNG)
	return picked == 0
}

// rollDamageVariance returns mean scaled by a real, uniform ±20% roll -- a plain roll, not a
// marble-bag pick: §5 is explicit that marble-bag+pity is for a small, fixed set of discrete
// outcomes (does it land, does it crit), not a continuous quantity like the exact damage number.
func rollDamageVariance(mean int) int {
	if mean <= 0 {
		return 0
	}
	lo := int(float64(mean) * combatDamageVarianceLow)
	hi := int(float64(mean) * combatDamageVarianceHigh)
	if hi <= lo {
		return mean
	}
	return lo + combatRNG.Intn(hi-lo+1)
}

// reduceIncomingDamage applies VIT-based flat reduction (§5): always shaves a real, meaningful
// amount off incoming damage, but never reduces a landed hit below 1 -- a hit that connects
// always does *something*.
func reduceIncomingDamage(incoming, defenderVIT int) int {
	reduced := incoming - defenderVIT/2
	if reduced < 1 {
		reduced = 1
	}
	return reduced
}

// combatBoostBonus is the real, chosen multiplier MNK's Boost ability adds to the caster's own
// next landed auto-attack (JOB_SPELL_SYSTEM_NORTHSTAR.md §0.5) -- a real, concrete number picked
// here (Boost's own in-game text, "your next attack will land harder," never specified one),
// not left as an unfixed flavor-text claim.
const combatBoostBonus = 0.5 // +50%

// resolvePlayerAutoAttackDamage computes one real player auto-attack swing against a mob: a
// pity-boosted accuracy roll (mob defender AGI is 0 -- no comparable mob stat block exists yet,
// same real v0 simplification combatMobBaseHitChance/CritChance name above), STR-scaled damage
// with real ±20% variance, and a pity-boosted DEX-based crit -- plus MNK's Boost
// (pendingAttackBonus) and THF's Sneak Attack (pendingGuaranteedCrit), both real, one-shot
// effects consumed here on a landed hit only (a miss leaves them armed for the next real swing).
// Returns (hit, crit, damage) -- damage is 0 and crit is false whenever hit is false.
func resolvePlayerAutoAttackDamage(p *player, baseDamage int) (hit bool, crit bool, damage int) {
	stats := playerCombatStats(p)
	// S412-06, founder real-time: "you start at lvl 1 sword and like that also impacts accuracy
	// and damage" -- real weapon-type mastery (skill-gain-on-use, fishing/mining-shaped) adds a
	// real bonus to both the hit roll and the damage mean, on top of DEX/STR. Modest by design
	// (a fresh weapon type contributes nothing; a fully-capped level-10 weapon, 100 skill,
	// contributes +10% hit chance and +20 flat damage) -- meaningful without swamping the
	// existing STR/DEX-driven formula.
	skillLvl := weaponSkillLevel(p, currentWeaponType(p))
	hitChance := clampPercent(combatBaseHitChance+stats.DEX/2+skillLvl/10+gearStats(p)["accuracy"]/3+p.statFX.Potency(status.AccuracyUp), combatMinHitChance, combatMaxHitChance)
	if !pityRoll(hitChance, &p.pityOwnHit) {
		return false, false, 0
	}
	// Real skill-gain-on-use, granted only on a landed hit (a miss teaches you nothing, matching
	// the existing mining/fishing convention) -- must happen before any further use of skillLvl
	// below would be stale for THIS swing (it isn't; skillLvl is deliberately captured pre-gain
	// so this swing's own bonus reflects skill entering the swing, not leaving it).
	gainWeaponSkill(p, charLevelOf(p))

	// Real equipped-weapon "attack" stat (e.g. the starting Sword's own real 10) added to the
	// caller's own flat baseline BEFORE STR scaling -- see equipAttackBonus's own doc comment for
	// why this is a separate input from the STR multiplier just below, not folded into it.
	baseDamage += equipAttackBonus(p) + skillLvl/5
	mean := baseDamage
	if stats.STR > 0 {
		mean = baseDamage * stats.STR / 10
	}
	dmg := rollDamageVariance(mean)
	if up := p.statFX.Potency(status.AttackUp); up > 0 {
		dmg = dmg * (100 + up) / 100
	}
	if p.pendingAttackBonus > 0 {
		dmg = int(float64(dmg) * (1 + p.pendingAttackBonus))
		p.pendingAttackBonus = 0
	}

	critChance := clampPercent(combatBaseCritChance+stats.DEX/10+gearStats(p)["crit_rate"]+p.statFX.Potency(status.CritUp), 0, combatMaxCritChance)
	isCrit := pityRoll(critChance, &p.pityOwnCrit)
	if p.pendingGuaranteedCrit {
		isCrit = true
		p.pendingGuaranteedCrit = false
	}
	if isCrit {
		dmg = int(float64(dmg) * combatCritMultiplier)
	}
	if dmg < 1 {
		dmg = 1
	}
	return true, isCrit, dmg
}

// resolveMobAutoAttackDamage computes one real mob attack landing on a player: accuracy/crit use
// combatMobBaseHitChance/CritChance's own flat baseline (the mob "attacker" side of §5's still-
// open stat-block question), the player's own real AGI reduces the mob's effective hit chance
// (the same accuracy roll doubling as evasion, per §5's own "one roll, not two" framing), and the
// player's own real VIT reduces whatever damage lands. Returns (hit, crit, damage).
func resolveMobAutoAttackDamage(p *player, mobMeleeDamage int) (hit bool, crit bool, damage int) {
	stats := playerCombatStats(p)
	mobHitChance := clampPercent(combatMobBaseHitChance-stats.AGI/2-gearStats(p)["evasion"]/3-p.statFX.Potency(status.EvasionUp), combatMinHitChance, combatMaxHitChance)
	// Player's desired outcome is a miss -> desired chance is the complement of the mob landing.
	if pityRoll(100-mobHitChance, &p.pityAvoidHit) {
		return false, false, 0
	}

	// Player's desired outcome for the crit roll is NOT being crit.
	isCrit := !pityRoll(100-combatMobBaseCritChance, &p.pityAvoidCrit)
	dmg := mobMeleeDamage
	if isCrit {
		dmg = int(float64(dmg) * combatCritMultiplier)
	}
	dmg = reduceIncomingDamage(dmg, stats.VIT)
	dmg -= gearStats(p)["defense"] / 4 // gear defense
	if dmg < 1 {
		dmg = 1
	}
	if def := p.statFX.PhysDefBonus(); def > 0 { // Protect finally does something in melee
		dmg -= def / 2
		if dmg < 1 {
			dmg = 1
		}
	}
	return true, isCrit, dmg
}
