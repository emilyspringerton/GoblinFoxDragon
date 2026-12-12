package main

// druid.go -- DRU, the Druid (founder 2026-11-30, "Druid (DRU) Job Profile", with Emily's revisions on top of the draft).
//
// A true hybrid of BLU, RDM, WHM and BLM:
//   - Cure, Regen and the first tier of elemental magic (Fire, Blizzard, Thunder, Stone, Water, Aero): the legacy spells in
//     castNow / cmdCastBlackMagic let DRU through (druCanCastLegacy). Tier II and up stay BLM/RDM.
//   - Its own Nature Magic (druidKit below): Rejuvenation and Nourish, Moonfire and Solar Flare, ground zones (Bramble Patch,
//     Alchemical Crucible, Tranquility, Crows of Badb, Aetherial Bloom), Morrigan's enfeebles and omens, Mark of the Wild, Rebirth.
//   - Weapons: daggers, clubs, staves, hand-to-hand. No swords. Armor: leather and robes, never the heavy (PLD/DRK/RUN/WAR) gear.
//     That is data: the item `jobs` lists in data/items.json (tools/tag_druid_items.py).
//
// Shapeshift Stances (Scholar's Arts / Monk's Footwork in spirit): job abilities with no MP cost that toggle a form. One form at a
// time; using the same form again leaves it. A kit entry with Form set only works in that form (Wild Growth needs Tree Form,
// Morrigan's Omen Crow Form, Feral Frenzy Dire Beast Form ...). Astral Convergence (the 2-hour) lifts every form restriction for
// 60 s, makes every DRU ground-zone spell instant and free, and merges the forms (Tree's regeneration with Crow's and Beast's
// offensive stats).
//
//   Attune           (level 10, founder 2026-12-01: "stand next to a tree and it absorbs the energy so you turn into that specific type
//                    of tree in tree form and make it so tree form doesnt work until you atune") -- `ja attune pine|oak|birch` at a tree.
//                    Tree Form is refused until the druid has attuned, and then it is that tree (Hamr World draws the hero as it):
//                      pine   evergreen: magic defense +10, Arboreal Siphon's MP doubled
//                      oak    the old strength: Tree Form's Defense x1.5, VIT +2 more
//                      birch  renewal: the druid's heals +15%, Arboreal Siphon's HP +50%
//                    Attuning again (anywhere there is a tree) changes it, in Tree Form too. A KO, a zone change or a job change keep it;
//                    logging out does not (it is not saved yet). The trees are Hamr World's, so its page names the one the hero stands
//                    at (PARENA sv_trees.prn sp_tree_near -> nk_host_survival.prn surv-attune-cmd); the server checks the name and that
//                    the druid is out of town, but cannot see the tree. A text-MUD druid types the kind itself.
//   Tree Form        Defense and VIT up; Arboreal Siphon (HP/MP every 3 s while outdoors); Rejuvenation casts instantly.
//   Crow Form        Evasion up, magic attack up.
//   Dire Beast Form  MP pool bonuses become Max HP (+10% base HP), attack and enmity up.
//
// What the MUD cannot do yet, and how it is approximated (named, not hidden):
//   - Movement speed (Tree Form -25%, Crow Form +15%, Grove Stride +12%) is the client's, not the server's: these show on the buff
//     bar but do not change speed. Arboreal Siphon works anywhere outside town; the server has no map of trees.
//   - Cyclone is a 6 s stun; the "invulnerable while lifted" half is not modelled.
//   - Faerie Fire is a blind (the mob's swings miss) standing in for "Evasion down"; Morrigan's Omen's Curse is a Weaken.
//   - Philosopher's Seed: mobs deal no magic damage here, so the seed turns 30% of the damage a party member in the seed's zone
//     takes into healing for the most hurt party member there.
//   - Aetherial Bloom is a 6 s cast instead of a 6 s fuse; its damage grows with the MP the caster spent in the last 30 s.
//   - There are no per-job weapon skill grades in GFD (Club B+, Staff B ...); the weapon list is enforced by the item tags.
//   - Natural Resistance (Bind/Gravity/Poison) applies to the mob spells that land those on the hero (mobSpellcast).

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"dragonsnshit/server/gameclock"
	"dragonsnshit/server/job"
	"dragonsnshit/server/mob"
	"dragonsnshit/server/status"
)

const DRU = "DRU"

// Shapeshift Stances.
const (
	druTree = "tree"
	druCrow = "crow"
	druBear = "bear"
)

var druFormName = map[string]string{druTree: "Tree Form", druCrow: "Crow Form", druBear: "Dire Beast Form"}

// The trees a druid can attune to: Hamr World's kinds (PARENA stdlib/shankpit/tree_rules.prn: 1 pine, 2 oak, 3 birch).
const (
	druPine  = 1
	druOak   = 2
	druBirch = 3
)

var druTreeName = map[int]string{druPine: "pine", druOak: "oak", druBirch: "birch"}

func druTreeKind(name string) int {
	for k, n := range druTreeName {
		if strings.EqualFold(strings.TrimSpace(name), n) {
			return k
		}
	}
	return 0
}

func druTreeTitle(k int) string { return strings.ToUpper(druTreeName[k][:1]) + druTreeName[k][1:] }

// druEffect is a druid effect on a player (a form's own timers, Barkskin, Mark of the Wild ...). The status package has a fixed set
// of kinds the client draws; these ride beside it and reach the buff bar through svBuffsLine (druBuffKinds).
type druEffect struct {
	Potency int
	Until   time.Time
}

type druidState struct {
	attuned    int // the tree this druid attuned to (druPine/druOak/druBirch), 0 = none: Tree Form needs one
	form       string
	fx         map[string]druEffect
	mpLog      []druMPMark // MP spent on spells, for Aetherial Bloom (last 30 s)
	lastSchool string      // "heal" / "harm": Alchemical Equilibrium
	ticks      int
}

type druMPMark struct {
	at time.Time
	mp int
}

// druBuffKinds are the SVBUFFS kind numbers for druid effects (100 and up, past every status.Kind) and their names.
var druBuffKinds = []struct {
	key  string
	kind int
	name string
}{
	{druTree, 100, "Tree Form"},
	{druCrow, 101, "Crow Form"},
	{druBear, 102, "Dire Beast Form"},
	{"barkskin", 103, "Barkskin"},
	{"canopy", 104, "Canopy Root"},
	{"feral", 105, "Feral Frenzy"},
	{"avatar", 106, "Avatar of the Grove"},
	{"astral", 107, "Astral Convergence"},
	{"seed", 108, "Philosopher's Seed"},
	{"motw", 109, "Mark of the Wild"},
	{"thorns", 110, "Thorns"},
	{"stride", 111, "Grove Stride"},
}

// druHex is Fateweaver's Hex: two linked mobs.
type druHex struct {
	partner string
	zone    int
	until   time.Time
}

var druHexes = map[string]druHex{} // mob ID -> its link (both directions); caller holds gw.mu

// ---- the kit ---------------------------------------------------------------------------------------------------------------

func druidKit() []*kitEntry {
	inForm := func(e *kitEntry, form string) *kitEntry { e.Form = form; return e }
	return []*kitEntry{
		// 2-hour (level 1)
		ability("astral-convergence", "Astral Convergence", jl(DRU, 1), 2*time.Hour, tgtSelf, 0,
			"60s: no form restrictions, zone spells instant and free, forms merge", DruFx("astral", 1, sec(60))),
		// Shapeshift Stances (toggles)
		ability("attune", "Attune", jl(DRU, 10), sec(30), tgtSelf, 0, "at a tree: absorb it (pine, oak, birch); Tree Form becomes that tree", kitOp{Kind: opDruAttune}),
		ability("tree-form", "Tree Form", jl(DRU, 10), mins(1), tgtSelf, 0, "toggle: become your attuned tree; Defense/VIT, Siphon, instant Rejuvenation", DruForm(druTree)),
		ability("crow-form", "Crow Form", jl(DRU, 20), mins(1), tgtSelf, 0, "toggle: Evasion and magic attack up; Morrigan's spells", DruForm(druCrow)),
		ability("dire-beast-form", "Dire Beast Form", jl(DRU, 35), mins(1), tgtSelf, 0, "toggle: MP bonuses become HP, attack and enmity up", DruForm(druBear)),
		// abilities
		ability("barkskin", "Barkskin", jl(DRU, 15), mins(3), tgtSelf, 0, "damage taken -20% for 30s, any form", DruFx("barkskin", 20, sec(30))),
		ability("transmute-sap", "Transmute Sap", jl(DRU, 25), mins(2), tgtSelf, 0, "25% of HP becomes MP (MP to HP in Tree Form)", kitOp{Kind: opDruTransmute, Pct: 25}),
		ability("innervate", "Innervate", jl(DRU, 30), mins(5), tgtAlly, 0, "an ally: Refresh +15 MP/tick for 20s", Buff(status.Refresh, 15, sec(20))),
		inForm(ability("canopy-root", "Canopy Root", jl(DRU, 40), mins(2), tgtSelf, 0, "rooted 15s; party within 10 yalms regenerates", DruFx("canopy", 1, sec(15))), druTree),
		inForm(ability("phantom-flock", "Phantom Flock", jl(DRU, 50), mins(3), tgtArea, 6, "drop enmity, slip away, a decoy blinds the foes", Enmity(-600), Fx(mob.FxBlind, 35, sec(30)), Hide(sec(8))), druCrow),
		ability("philosophers-seed", "Philosopher's Seed", jl(DRU, 60), mins(5), tgtSelf, 0, "45s: 30% of the damage your party takes here heals them", DruFx("seed", 30, sec(45))),
		inForm(ability("feral-frenzy", "Feral Frenzy", jl(DRU, 70), mins(3), tgtSelf, 0, "Haste +25%; crits bleed (stacking)", Buff(status.Haste, 25, sec(30)), DruFx("feral", 1, sec(30))), druBear),
		ability("avatar-of-the-grove", "Avatar of the Grove", jl(DRU, 75), mins(5), tgtSelf, 0, "45s: Tree shares Siphon, Crow makes spells AoE, Beast reflects", DruFx("avatar", 1, sec(45))),

		// healing and over-time (Nature Magic)
		spell("rejuvenation", "Rejuvenation", jl(DRU, 1), 12, ms(1500), sec(4), tgtAlly, 0, "Regen (instant in Tree Form)", Buff(status.Regen, 3, sec(60))),
		spell("nourish", "Nourish", jl(DRU, 8), 24, ms(2000), sec(5), tgtAlly, 0, "cure; +20% per HoT on the target", Nourish(40, 2.5)),
		spell("thorns", "Thorns", jl(DRU, 3), 15, ms(1500), sec(6), tgtAlly, 0, "an ally's attackers take Earth damage", DruFx("thorns", 8, mins(3))),
		spell("rejuvenation2", "Rejuvenation II", jl(DRU, 18), 28, ms(1500), sec(5), tgtAlly, 0, "stronger Regen", Buff(status.Regen, 6, sec(60))),
		inForm(spell("wild-growth", "Wild Growth", jl(DRU, 28), 60, ms(2500), sec(20), tgtZone, 0, "heals the party over 15s", Buff(status.Regen, 10, sec(15))), druTree),
		spell("nourish2", "Nourish II", jl(DRU, 36), 52, ms(2250), sec(6), tgtAlly, 0, "big cure; +20% per HoT", Nourish(150, 4)),
		spell("rejuvenation3", "Rejuvenation III", jl(DRU, 46), 55, ms(1500), sec(6), tgtAlly, 0, "strongest Regen", Buff(status.Regen, 10, sec(75))),
		spell("tranquility", "Tranquility", jl(DRU, 58), 120, sec(3), mins(1), tgtZone, 0, "zone: heavy healing pulses for 12s", Heal(80, "mnd", 3), Buff(status.Regen, 25, sec(12))),
		spell("nourish3", "Nourish III", jl(DRU, 66), 90, ms(2500), sec(8), tgtAlly, 0, "huge cure; +20% per HoT", Nourish(320, 5.5)),

		// damage and alchemical zones (Flamel)
		spell("moonfire", "Moonfire", jl(DRU, 5), 16, 0, sec(5), tgtEnemy, 0, "instant Light nuke + 18s DoT", Dmg(24, "int", 1.2, "Light"), DotEl(3, "Light", sec(18))),
		spell("bramble-patch", "Bramble Patch", jl(DRU, 14), 40, sec(2), sec(15), tgtArea, 6, "zone: Earth DoT and Gravity", DotEl(5, "Earth", sec(30)), Fx(mob.FxSlow, 25, sec(30))),
		spell("moonfire2", "Moonfire II", jl(DRU, 24), 40, 0, sec(6), tgtEnemy, 0, "instant Light nuke + DoT", Dmg(70, "int", 2, "Light"), DotEl(7, "Light", sec(18))),
		spell("alchemical-crucible", "Alchemical Crucible", jl(DRU, 32), 70, ms(2500), sec(25), tgtArea, 6, "zone: Fire DoT, weakens the foes", DotEl(10, "Fire", sec(30)), Fx(mob.FxWeaken, 15, sec(30))),
		spell("moonfire3", "Moonfire III", jl(DRU, 44), 72, 0, sec(8), tgtEnemy, 0, "instant Light nuke + DoT", Dmg(150, "int", 3, "Light"), DotEl(13, "Light", sec(18))),
		spell("solar-flare", "Solar Flare", jl(DRU, 54), 110, sec(3), sec(20), tgtEnemy, 0, "heavy Light/Fire nuke; +50% vs Moonfire/Bramble", kitOp{Kind: opDamage, Base: 260, Stat: "int", PerStat: 4, Element: "Fire", BonusVsDot: 50}),
		spell("aetherial-bloom", "Aetherial Bloom", jl(DRU, 68), 140, sec(6), mins(1), tgtArea, 8, "zone: detonates; grows with MP you spent (30s)", kitOp{Kind: opDamage, Base: 220, Stat: "int", PerStat: 3.5, Element: "Light", Name: "bloom"}),

		// enfeebling and omens (Morrigan)
		spell("entangling-roots", "Entangling Roots", jl(DRU, 7), 20, sec(2), sec(10), tgtEnemy, 0, "bind a foe", Fx(mob.FxBind, 0, sec(30))),
		spell("faerie-fire", "Faerie Fire", jl(DRU, 12), 18, ms(1500), sec(8), tgtEnemy, 0, "the foe's swings go wide", Fx(mob.FxBlind, 30, sec(90))),
		inForm(spell("morrigans-omen", "Morrigan's Omen", jl(DRU, 22), 40, ms(2500), sec(15), tgtEnemy, 0, "Curse: weaken and blind", Fx(mob.FxWeaken, 10, sec(60)), Fx(mob.FxBlind, 20, sec(60))), druCrow),
		spell("cyclone", "Cyclone", jl(DRU, 38), 55, ms(2500), sec(30), tgtEnemy, 0, "lift a foe: it can't act for 6s", Fx(mob.FxStun, 0, sec(6))),
		spell("crows-of-badb", "Crows of Badb", jl(DRU, 48), 85, sec(3), sec(30), tgtArea, 8, "zone: blind and silence", Fx(mob.FxBlind, 35, sec(45)), Fx(mob.FxSilence, 0, sec(20))),
		spell("fateweavers-hex", "Fateweaver's Hex", jl(DRU, 62), 70, sec(3), sec(45), tgtEnemy, 0, "link the foe to its nearest kin: 25% of your hits mirror", kitOp{Kind: opDruHex, Dur: sec(60)}),

		// utility and party buffs
		spell("mark-of-the-wild", "Mark of the Wild", jl(DRU, 10), 40, sec(3), sec(10), tgtZone, 0, "party: all attributes and magic defense up", DruFx("motw", 3, mins(10))),
		spell("soothe", "Soothe", jl(DRU, 20), 25, sec(2), sec(20), tgtEnemy, 0, "calm a beast or plant: it forgets the fight", kitOp{Kind: opDruCalm}),
		spell("rebirth", "Rebirth", jl(DRU, 34), 150, sec(4), mins(30), tgtAlly, 0, "combat raise (50% HP)", Raise(50)),
		spell("mark-of-the-wild2", "Mark of the Wild II", jl(DRU, 42), 75, sec(3), sec(10), tgtZone, 0, "party: all attributes and magic defense up", DruFx("motw", 6, mins(15))),
		spell("grove-stride", "Grove Stride", jl(DRU, 64), 30, sec(2), sec(30), tgtZone, 0, "party: +12% movement outdoors", DruFx("stride", 12, mins(5))),
	}
}

// ---- op constructors ---------------------------------------------------------------------------------------------------------

func DruForm(form string) kitOp { return kitOp{Kind: opDruForm, Name: form} }
func DruFx(name string, potency int, d time.Duration) kitOp {
	return kitOp{Kind: opDruFx, Name: name, Potency: potency, Dur: d}
}
func Nourish(base int, perMND float64) kitOp {
	return kitOp{Kind: opDruNourish, Base: base, Stat: "mnd", PerStat: perMND}
}

// ---- state helpers -----------------------------------------------------------------------------------------------------------

// druLevel is the level the druid's traits run at: the character level for a DRU, the sub job's (half) level for a */DRU, else 0.
func druLevel(p *player) int {
	if p.jobID == DRU && p.charXP != nil {
		return p.charXP.Level
	}
	if p.charJob != nil && string(p.charJob.Sub) == DRU {
		return p.charJob.EffectiveSubLevel()
	}
	return 0
}

func druHas(p *player, name string, now time.Time) (druEffect, bool) {
	e, ok := p.dru.fx[name]
	if !ok || !now.Before(e.Until) {
		return druEffect{}, false
	}
	return e, true
}

func druSet(p *player, name string, potency int, d time.Duration, now time.Time) {
	if p.dru.fx == nil {
		p.dru.fx = map[string]druEffect{}
	}
	if old, ok := druHas(p, name, now); ok && old.Potency > potency {
		potency = old.Potency // a weaker cast refreshes the stronger one, like status.Apply
	}
	p.dru.fx[name] = druEffect{Potency: potency, Until: now.Add(d)}
}

func druAstral(p *player, now time.Time) bool { _, ok := druHas(p, "astral", now); return ok }

// druFormOn reports whether form f's bonuses apply: the form itself, or (for its offensive half) Astral Convergence merging them.
func druFormOn(p *player, f string, now time.Time) bool {
	return p.dru.form == f || druAstral(p, now)
}

func isDruidEntry(e *kitEntry) bool { _, ok := e.Jobs[DRU]; return ok }

func kitIsHeal(e *kitEntry) bool {
	for _, o := range e.Ops {
		if o.Kind == opHeal || o.Kind == opDruNourish || (o.Kind == opBuff && o.Buff == status.Regen) {
			return true
		}
	}
	return false
}

func kitIsHarm(e *kitEntry) bool {
	for _, o := range e.Ops {
		switch o.Kind {
		case opDamage, opDot, opMobFx, opDrain:
			return true
		}
	}
	return false
}

// druLeaveForm drops the current form and anything bound to it.
func druLeaveForm(p *player) {
	if p.dru.form == "" {
		return
	}
	delete(p.dru.fx, "canopy")
	delete(p.dru.fx, "feral")
	p.dru.form = ""
	applyJobStats(p)
}

// druReset clears every druid effect (a KO). The attunement stays: it is the tree's, not a spell.
func druReset(p *player) {
	had := p.dru.form != ""
	p.dru = druidState{attuned: p.dru.attuned}
	if had {
		applyJobStats(p)
	}
}

// druClearForms is druReset without the stats refresh, for the job-change paths that run applyJobStats themselves.
func druClearForms(p *player) { p.dru = druidState{attuned: p.dru.attuned} }

// druBlockJA refuses a druid ability before cmdJA spends its recast ("" = go ahead): Attune needs a tree, Tree Form an attunement,
// and a form ability its form.
func druBlockJA(p *player, id, arg string, now time.Time) string {
	e, ok := kitByID[id]
	if !ok || e.Kind != kitAbility || !isDruidEntry(e) {
		return ""
	}
	if ok, _, _ := kitLevelFor(p, e); !ok {
		return "" // cmdJA's own level message
	}
	switch id {
	case "attune":
		if p.zoneID == townZoneID {
			return "There are no wild trees in town. Attune out in the zones."
		}
		if druTreeKind(arg) == 0 {
			if p.svSync {
				return "Stand right next to a tree to attune to it."
			}
			return "Attune to the tree you stand at: ja attune pine, oak or birch."
		}
	case "tree-form":
		if p.dru.attuned == 0 && p.dru.form != druTree {
			return "Tree Form needs a tree: attune to one first (stand next to it, then Attune)."
		}
	}
	return druFormBlock(p, e, now)
}

// ---- runKit hooks (kit.go) ---------------------------------------------------------------------------------------------------

// druFormBlock is the message when e needs a form the caster is not in ("" = fine).
func druFormBlock(p *player, e *kitEntry, now time.Time) string {
	if e.Form == "" || p.dru.form == e.Form || druAstral(p, now) {
		return ""
	}
	return fmt.Sprintf("%s requires %s.", e.Name, druFormName[e.Form])
}

// druZoneSpell is a DRU ground-zone spell (an area or the whole zone).
func druZoneSpell(e *kitEntry) bool {
	return e.Kind == kitSpell && isDruidEntry(e) && (e.Target == tgtArea || e.Target == tgtZone)
}

// druMPCost: Astral Convergence makes DRU zone spells free.
func druMPCost(p *player, e *kitEntry, now time.Time) int {
	if druZoneSpell(e) && druAstral(p, now) {
		return 0
	}
	return e.MP
}

// druTarget: Verdant Conduit (+2 yalms on DRU zones) and Avatar of the Grove in Crow Form (offensive single-target spells go AoE).
func druTarget(p *player, e *kitEntry, now time.Time) (kitTarget, float64) {
	t, r := e.Target, e.Radius
	lvl := druLevel(p)
	if t == tgtArea && isDruidEntry(e) && lvl >= 45 {
		r += 2
	}
	if t == tgtEnemy && e.Kind == kitSpell && kitIsHarm(e) && p.dru.form == druCrow {
		if _, ok := druHas(p, "avatar", now); ok {
			return tgtArea, 8
		}
	}
	return t, r
}

// druOps: Verdant Conduit (+25% duration on DRU zones) and Aetherial Bloom's MP-spent bonus.
func druOps(p *player, e *kitEntry, t kitTarget, now time.Time) []kitOp {
	conduit := isDruidEntry(e) && druLevel(p) >= 45 && (t == tgtArea || t == tgtZone)
	ops := make([]kitOp, len(e.Ops))
	for i, o := range e.Ops {
		if conduit && o.Dur > 0 {
			o.Dur = o.Dur * 5 / 4
		}
		if o.Name == "bloom" {
			o.Base += druMPSpent(p, now) * 3 / 2
		}
		ops[i] = o
	}
	return ops
}

func druMPSpent(p *player, now time.Time) int {
	n := 0
	for _, m := range p.dru.mpLog {
		if now.Sub(m.at) <= 30*time.Second {
			n += m.mp
		}
	}
	return n
}

// druRecast: Alchemical Equilibrium (level 65) -- a heal cuts the next damage/enfeeble recast by 15%, and the reverse.
func druRecast(p *player, e *kitEntry, d time.Duration) time.Duration {
	if druLevel(p) < 65 || d <= 0 {
		return d
	}
	if (kitIsHarm(e) && p.dru.lastSchool == "heal") || (kitIsHeal(e) && p.dru.lastSchool == "harm") {
		return d * 85 / 100
	}
	return d
}

// druAfterKit records what a kit use means for the druid's own systems.
func druAfterKit(p *player, e *kitEntry, mpPaid int, now time.Time) {
	if e.Kind != kitSpell {
		return
	}
	if mpPaid > 0 {
		keep := p.dru.mpLog[:0]
		for _, m := range p.dru.mpLog {
			if now.Sub(m.at) <= 30*time.Second {
				keep = append(keep, m)
			}
		}
		p.dru.mpLog = append(keep, druMPMark{at: now, mp: mpPaid})
	}
	switch {
	case kitIsHeal(e):
		p.dru.lastSchool = "heal"
	case kitIsHarm(e):
		p.dru.lastSchool = "harm"
	}
}

// castTimeForPlayer is castTimeFor with the druid's instant casts: Rejuvenation in Tree Form (or under Astral Convergence) and
// every DRU zone spell under Astral Convergence.
func castTimeForPlayer(p *player, spell string) time.Duration {
	t := castTimeFor(spell)
	e, ok := kitByID[spell]
	if !ok || e.Kind != kitSpell || !isDruidEntry(e) {
		return t
	}
	now := gameclock.Now()
	if strings.HasPrefix(e.ID, "rejuvenation") && druFormOn(p, druTree, now) {
		return 0
	}
	if druZoneSpell(e) && druAstral(p, now) {
		return 0
	}
	return t
}

// ---- the druid ops (applyKitOp) ----------------------------------------------------------------------------------------------

func druApplyOp(p *player, e *kitEntry, o kitOp, mobs []*mob.Mob, allies []*player, reg *mob.Registry, now time.Time, r *kitResult) {
	switch o.Kind {
	case opDruForm:
		if p.dru.form == o.Name {
			druLeaveForm(p)
			r.lines = append(r.lines, fmt.Sprintf("You leave %s.", druFormName[o.Name]))
			return
		}
		druLeaveForm(p)
		p.dru.form = o.Name
		applyJobStats(p)
		r.lines = append(r.lines, fmt.Sprintf("You take %s.", druFormName[o.Name]))
	case opDruFx:
		for _, a := range allies {
			druSet(a, o.Name, o.Potency, o.Dur, now)
			r.landed++
			if a != p {
				a.sendf("\r\n[%s from %s] (%s)", e.Name, p.name, o.Dur.Round(time.Second))
			}
		}
		switch o.Name {
		case "canopy":
			p.statFX.Apply(status.Effect{Kind: status.Bind, Potency: 1, AppliedAt: now, ExpiresAt: now.Add(o.Dur)})
			r.lines = append(r.lines, "You take root; the canopy spreads over your party.")
		case "astral":
			r.lines = append(r.lines, "The stars converge: every form is yours.")
		}
	case opDruAttune:
		k := druTreeKind(kitTargetOverride)
		if k == 0 {
			return // druBlockJA already refused it; a direct runKit call without a tree does nothing
		}
		p.dru.attuned = k
		if p.dru.form == druTree {
			applyJobStats(p)
			r.lines = append(r.lines, fmt.Sprintf("The %s's strength flows into you; your Tree Form becomes %s.", druTreeName[k], druTreeName[k]))
		} else {
			r.lines = append(r.lines, fmt.Sprintf("You lay a hand on the %s and absorb its energy. Tree Form will make you a %s.", druTreeName[k], druTreeName[k]))
		}
	case opDruTransmute:
		if druFormOn(p, druTree, now) && p.dru.form == druTree {
			amt := p.mp * o.Pct / 100
			p.mp -= amt
			before := p.hp
			p.hp = clampInt(p.hp+amt, 0, p.maxHP)
			r.lines = append(r.lines, fmt.Sprintf("Sap becomes vigor: -%d MP, +%d HP.", amt, p.hp-before))
		} else {
			amt := p.hp * o.Pct / 100
			if p.hp-amt < 1 {
				amt = p.hp - 1
			}
			p.hp -= amt
			before := p.mp
			p.mp = clampInt(p.mp+amt, 0, p.maxMP)
			r.lines = append(r.lines, fmt.Sprintf("Blood becomes sap: -%d HP, +%d MP.", amt, p.mp-before))
		}
	case opDruNourish:
		for _, a := range allies {
			amt := healPower(p, o.Base+int(float64(statValue(p, o.Stat))*o.PerStat))
			if hots := druHoTs(a, now); hots > 0 {
				amt = amt * (100 + 20*hots) / 100
			}
			before := a.hp
			a.hp = clampInt(a.hp+amt, 0, a.maxHP)
			r.healed += a.hp - before
			if a != p {
				a.sendf("\r\n[%s from %s] +%d HP. HP: %d/%d", e.Name, p.name, a.hp-before, a.hp, a.maxHP)
			}
		}
	case opDruCalm:
		for _, m := range mobs {
			if !druSoothable(m.Kind) {
				r.resisted++
				r.lines = append(r.lines, fmt.Sprintf("%s is no beast or plant; it is unmoved.", m.Kind))
				continue
			}
			m.AggroSlot = ""
			m.State = mob.StateIdle
			delete(gw.mobEnmity, m.ID)
			if p.combat.TargetMobID == m.ID {
				p.combat.TargetMobID = ""
			}
			r.landed++
			r.lines = append(r.lines, fmt.Sprintf("%s calms and forgets the fight.", m.Kind))
		}
	case opDruHex:
		for _, m := range mobs {
			partner := druNearestKin(reg, m)
			if partner == nil {
				r.lines = append(r.lines, fmt.Sprintf("No kin near %s to bind its fate to.", m.Kind))
				continue
			}
			until := now.Add(o.Dur)
			druHexes[m.ID] = druHex{partner: partner.ID, zone: p.zoneID, until: until}
			druHexes[partner.ID] = druHex{partner: m.ID, zone: p.zoneID, until: until}
			engage(p, m, 100)
			engage(p, partner, 100)
			r.landed += 2
			r.lines = append(r.lines, fmt.Sprintf("%s and %s share one fate.", m.Kind, partner.Kind))
		}
	}
}

// druHoTs counts the heal-over-time effects on a: Regen, and a druid's Canopy Root or Tree Form regeneration on themselves.
func druHoTs(a *player, now time.Time) int {
	n := 0
	if a.statFX.Has(status.Regen) {
		n++
	}
	if _, ok := druHas(a, "canopy", now); ok {
		n++
	}
	return n
}

// druSoothable: beasts and plants (Soothe Animal / Beast). The mob kinds are free text; this reads them.
func druSoothable(kind string) bool {
	k := strings.ToLower(kind)
	for _, not := range []string{"shade", "wraith", "wight", "scribe", "redacted", "sentry", "sentinel", "hag", "echo", "golem", "automaton", "corpse", "skeleton", "draugr", "thrall"} {
		if strings.Contains(k, not) {
			return false
		}
	}
	for _, w := range []string{"wolf", "hare", "rabbit", "mouse", "vole", "badger", "fox", "lizard", "rat", "owl", "bat", "beetle", "spider",
		"crab", "heron", "eagle", "kestrel", "cormorant", "gull", "monkey", "hound", "mallard", "toad", "slug", "worm", "leech", "wasp",
		"moth", "eel", "skipper", "scorpion", "anemone", "weaver", "crawler", "mite", "kelpie", "tanuki", "komainu", "kappa", "slime", "plant", "treant"} {
		if strings.Contains(k, w) {
			return true
		}
	}
	return false
}

func druNearestKin(reg *mob.Registry, m *mob.Mob) *mob.Mob {
	var best *mob.Mob
	bestD := 15.0
	for _, id := range reg.MobsNear(m.Pos, 15) {
		o, ok := reg.Get(id)
		if !ok || o.ID == m.ID || o.HP <= 0 {
			continue
		}
		if d := mob.Dist(m.Pos, o.Pos); d <= bestD {
			best, bestD = o, d
		}
	}
	return best
}

// druHexMirror sends 25% of a single-target hit on a hexed mob to its partner. Returns the partner if that killed it.
func druHexMirror(p *player, mobID string, dealt int, reg *mob.Registry, now time.Time) *mob.Mob {
	h, ok := druHexes[mobID]
	if !ok {
		return nil
	}
	if !now.Before(h.until) || h.zone != p.zoneID {
		delete(druHexes, mobID)
		return nil
	}
	share := dealt * 25 / 100
	if share < 1 {
		return nil
	}
	partner, ok := reg.Get(h.partner)
	if !ok || partner.HP <= 0 {
		delete(druHexes, mobID)
		return nil
	}
	res, _, err := reg.Hit(partner.ID, p.slot, share)
	if err != nil {
		return nil
	}
	p.sendf("  [Fateweaver's Hex] %s shares the blow: %d damage.", partner.Kind, res.Dealt)
	engage(p, partner, res.Dealt)
	if res.Died {
		delete(druHexes, mobID)
		delete(druHexes, partner.ID)
		return partner
	}
	return nil
}

// ---- stats (stats.go gearStats / gearMaxBonuses) -----------------------------------------------------------------------------

// druGearStats adds the forms and the druid's party buffs to the gear stat map every combat formula already reads.
func druGearStats(p *player, g map[string]int) {
	now := gameclock.Now()
	lvl := druLevel(p)
	if p.dru.form == druTree {
		def := 30 + lvl
		if p.dru.attuned == druOak {
			def = def * 3 / 2
			g["vit"] += 2
		}
		g["defense"] += def
		g["vit"] += 2 + lvl/10
		if p.dru.attuned == druPine {
			g["magic_defense_bonus"] += 10
		}
	}
	if druFormOn(p, druCrow, now) {
		g["evasion"] += 45
		g["magic_attack_bonus"] += 5 + lvl/10
	}
	if druFormOn(p, druBear, now) {
		g["attack"] += 10 + lvl/4
		g["str"] += 2 + lvl/10
		g["enmity"] += 25
	}
	if e, ok := druHas(p, "motw", now); ok {
		for _, k := range []string{"str", "dex", "vit", "agi", "int", "mnd", "chr"} {
			g[k] += e.Potency
		}
		g["magic_defense_bonus"] += e.Potency * 2
	}
}

// druMaxBonus: Dire Beast Form turns the MP pool's bonuses into Max HP, plus 10% of the base HP.
func druMaxBonus(p *player, hp, mp int) (int, int) {
	if p.dru.form != druBear {
		return hp, mp
	}
	base, _ := job.HPAtLevel(p.jobID, p.charXP.Level)
	return hp + mp*2 + base/10, 0
}

// ---- the 1 Hz tick (tickAll) ------------------------------------------------------------------------------------------------

// druTick expires druid effects and, every third tick (FFXI's 3 s regen tick), runs Auto-Regen, Arboreal Siphon and Canopy Root.
func druTick(p *player, now time.Time) {
	for name, e := range p.dru.fx {
		if !now.Before(e.Until) {
			delete(p.dru.fx, name)
			for _, b := range druBuffKinds {
				if b.key == name {
					p.sendf("\r\n[%s wears off.]", b.name)
				}
			}
		}
	}
	for id, h := range druHexes {
		if !now.Before(h.until) {
			delete(druHexes, id)
		}
	}
	p.dru.ticks++
	if p.dru.ticks%3 != 0 || p.homePoint.IsKO {
		return
	}
	lvl := druLevel(p)
	tree := druFormOn(p, druTree, now)
	// Auto-Regen (level 30, upgraded at 60), doubled in Tree Form
	if lvl >= 30 {
		n := 1
		if lvl >= 60 {
			n = 2
		}
		if tree {
			n *= 2
		}
		p.hp = clampInt(p.hp+n, 0, p.maxHP)
	}
	// Arboreal Siphon: Tree Form (or Astral Convergence) outside town
	if tree && p.zoneID != townZoneID {
		druSiphon(p)
		if _, ok := druHas(p, "avatar", now); ok && p.dru.form == druTree {
			for _, o := range druParty(p, 0) {
				if o != p {
					druSiphon(o)
				}
			}
		}
	}
	// Canopy Root: party within 10 yalms
	if _, ok := druHas(p, "canopy", now); ok {
		for _, o := range druParty(p, 10) {
			o.hp = clampInt(o.hp+o.maxHP*4/100+lvl/5, 0, o.maxHP)
		}
	}
}

func druSiphon(p *player) {
	hp, mp := p.maxHP*2/100, p.maxMP/100
	switch p.dru.attuned {
	case druPine:
		mp *= 2
	case druBirch:
		hp = p.maxHP * 3 / 100
	}
	if hp < 1 {
		hp = 1
	}
	if mp < 1 && p.maxMP > 0 {
		mp = 1
	}
	p.hp = clampInt(p.hp+hp, 0, p.maxHP)
	p.mp = clampInt(p.mp+mp, 0, p.maxMP)
}

// druParty is every living player in p's zone (p included), within radius of p when radius > 0.
func druParty(p *player, radius float64) []*player {
	var out []*player
	for _, o := range gw.players {
		if o.zoneID != p.zoneID || o.homePoint.IsKO {
			continue
		}
		if radius > 0 && o != p && mob.Dist(p.pos, o.pos) > radius {
			continue
		}
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].slot < out[j].slot })
	return out
}

// druRestBonus is the extra a resting druid recovers per rest tick: Woodland Attunement (10) and Clear Mind (25, 40, 55, 70).
func druRestBonus(p *player) (hp, mp int) {
	lvl := druLevel(p)
	if lvl >= 10 {
		hp += p.maxHP * 2 / 100
		mp += p.maxMP / 100
	}
	for _, at := range []int{25, 40, 55, 70} {
		if lvl >= at {
			mp++
		}
	}
	if lvl >= 25 {
		mp += 2 // Clear Mind I is +3, each upgrade +1
	}
	return hp, mp
}

// druNaturalResist is the chance (0-100) a Bind, Slow (Gravity) or Poison on p is shrugged off: Natural Resistance I-IV.
func druNaturalResist(p *player, k status.Kind) int {
	if k != status.Bind && k != status.Slow && k != status.Poison {
		return 0
	}
	n := 0
	for _, at := range []int{15, 35, 55, 70} {
		if druLevel(p) >= at {
			n += 10
		}
	}
	return n
}

// ---- melee (tickAll) ---------------------------------------------------------------------------------------------------------

// druIncoming is the damage a mob's swing does to p after Barkskin.
func druIncoming(p *player, dmg int, now time.Time) int {
	if e, ok := druHas(p, "barkskin", now); ok {
		dmg = dmg * (100 - e.Potency) / 100
		if dmg < 1 {
			dmg = 1
		}
	}
	return dmg
}

// druAfterStruck runs after a mob's swing landed on p for dmg: Thorns and Avatar Beast's reflection hit back, Philosopher's Seed heals.
func druAfterStruck(p *player, mobID string, dmg int, now time.Time) {
	reg := gw.mobRegs[p.zoneID]
	if reg != nil {
		back := 0
		if e, ok := druHas(p, "thorns", now); ok {
			back += e.Potency + druLevel(p)/3
		}
		if _, ok := druHas(p, "avatar", now); ok && p.dru.form == druBear {
			back += dmg * 25 / 100
		}
		if back > 0 {
			if m, ok := reg.Get(mobID); ok && m.HP > 0 {
				if res, _, err := reg.Hit(mobID, p.slot, back); err == nil {
					p.sendf("\r\n  [Thorns] %s takes %d damage.", m.Kind, res.Dealt)
					if res.Died {
						if p.combat.TargetMobID == mobID {
							p.combat.TargetMobID = ""
						}
						resolveKill(p, m, reg, now)
					}
				}
			}
		}
	}
	for _, o := range druParty(p, 0) {
		e, ok := druHas(o, "seed", now)
		if !ok {
			continue
		}
		heal := dmg * e.Potency / 100
		var low *player
		for _, q := range druParty(o, 0) {
			if q.maxHP > 0 && (low == nil || q.hp*low.maxHP < low.hp*q.maxHP) {
				low = q
			}
		}
		if low != nil && heal > 0 {
			low.hp = clampInt(low.hp+heal, 0, low.maxHP)
			low.sendf("\r\n  [Philosopher's Seed] +%d HP.", heal)
		}
		break // one seed per hit
	}
}

// druAfterSwing runs after p's own auto-attack landed: Feral Frenzy's crit bleed and Fateweaver's Hex.
func druAfterSwing(p *player, m *mob.Mob, reg *mob.Registry, dealt int, crit bool, now time.Time) {
	if crit {
		if _, ok := druHas(p, "feral", now); ok && m.HP > 0 {
			pot := 4 + druLevel(p)/10
			for _, ef := range m.Effects() {
				if ef.Kind == mob.FxPoison {
					pot = clampInt(ef.Potency+pot, 0, 60) // the bleed stacks
				}
			}
			if out, err := reg.ApplyEffect(m.ID, mob.FxPoison, pot, 20*time.Second, p.slot, now); err == nil && out == mob.OutcomeLanded {
				p.sendf("  [Feral Frenzy] %s bleeds (%d/tick).", m.Kind, pot)
			}
		}
	}
	if dead := druHexMirror(p, m.ID, dealt, reg, now); dead != nil {
		resolveKill(p, dead, reg, now)
	}
}

// ---- legacy spells (castNow / cmdCastBlackMagic) -----------------------------------------------------------------------------

// druLegacySpells are the old hand-coded spells DRU (main or sub) may cast: Cure, Regen and the first tier of elemental magic.
var druLegacySpells = map[string]bool{
	"cure": true, "regen": true,
	"fire": true, "blizzard": true, "thunder": true, "stone": true, "water": true, "aero": true,
}

func druCanCastLegacy(p *player, spell string) bool {
	if !druLegacySpells[spell] {
		return false
	}
	return p.jobID == DRU || (p.charJob != nil && string(p.charJob.Sub) == DRU)
}

// ---- the buff bar (svkit.go svBuffsLine) -------------------------------------------------------------------------------------

func druBuffParts(p *player, now time.Time) []string {
	var parts []string
	for _, b := range druBuffKinds {
		switch b.key {
		case druTree:
			switch {
			case p.dru.form == druTree && p.dru.attuned > 0: // Tree Form as the attuned tree: 112 pine, 113 oak, 114 birch
				parts = append(parts, fmt.Sprintf("1,%d,-1,1,%s", 111+p.dru.attuned, svWireName("Tree Form ("+druTreeTitle(p.dru.attuned)+")")))
			case p.dru.form == druTree:
				parts = append(parts, fmt.Sprintf("1,%d,-1,1,%s", b.kind, svWireName(b.name)))
			case p.dru.attuned > 0: // attuned, out of Tree Form: 115 pine, 116 oak, 117 birch
				parts = append(parts, fmt.Sprintf("1,%d,-1,%d,%s", 114+p.dru.attuned, p.dru.attuned, svWireName("Attuned: "+druTreeTitle(p.dru.attuned))))
			}
			continue
		case druCrow, druBear:
			if p.dru.form == b.key {
				parts = append(parts, fmt.Sprintf("1,%d,-1,1,%s", b.kind, svWireName(b.name)))
			}
			continue
		}
		e, ok := druHas(p, b.key, now)
		if !ok {
			continue
		}
		secs := int(e.Until.Sub(now).Seconds() + 0.999)
		parts = append(parts, fmt.Sprintf("1,%d,%d,%d,%s", b.kind, secs, e.Potency, svWireName(b.name)))
	}
	return parts
}
