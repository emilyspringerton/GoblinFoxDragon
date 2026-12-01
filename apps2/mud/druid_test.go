package main

import (
	"bufio"
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/homepoint"
	"dragonsnshit/server/itemdef"
	"dragonsnshit/server/job"
	"dragonsnshit/server/mob"
	"dragonsnshit/server/status"
)

// The founder's Druid profile (2026-11-30): every listed ability and spell exists, at its level, for DRU.
func TestDruidKitMatchesTheProfile(t *testing.T) {
	want := map[string]int{
		"astral-convergence": 1, "attune": 10, "tree-form": 10, "barkskin": 15, "crow-form": 20, "transmute-sap": 25, "innervate": 30,
		"dire-beast-form": 35, "canopy-root": 40, "phantom-flock": 50, "philosophers-seed": 60, "feral-frenzy": 70, "avatar-of-the-grove": 75,
		"rejuvenation": 1, "nourish": 8, "rejuvenation2": 18, "wild-growth": 28, "nourish2": 36, "rejuvenation3": 46, "tranquility": 58, "nourish3": 66,
		"thorns": 3, "moonfire": 5, "bramble-patch": 14, "moonfire2": 24, "alchemical-crucible": 32, "moonfire3": 44, "solar-flare": 54, "aetherial-bloom": 68,
		"entangling-roots": 7, "faerie-fire": 12, "morrigans-omen": 22, "cyclone": 38, "crows-of-badb": 48, "fateweavers-hex": 62,
		"mark-of-the-wild": 10, "soothe": 20, "rebirth": 34, "mark-of-the-wild2": 42, "grove-stride": 64,
	}
	for id, lvl := range want {
		e, ok := kitByID[id]
		if !ok {
			t.Errorf("missing %s", id)
			continue
		}
		if e.Jobs[DRU] != lvl {
			t.Errorf("%s: DRU level %d, want %d", id, e.Jobs[DRU], lvl)
		}
	}
	forms := map[string]string{"wild-growth": druTree, "canopy-root": druTree, "morrigans-omen": druCrow, "phantom-flock": druCrow, "feral-frenzy": druBear}
	for id, f := range forms {
		if kitByID[id].Form != f {
			t.Errorf("%s should need %s, has %q", id, f, kitByID[id].Form)
		}
	}
	if kitByID["moonfire"].Cast != 0 {
		t.Errorf("Moonfire is instant")
	}
	if !enabledJobs[DRU] {
		t.Errorf("DRU must be selectable at the Guild House")
	}
	if !strings.Contains(svJobsLine(newTestPlayer()), "DRU:1:1") {
		t.Errorf("SVJOBS must list DRU")
	}
}

// Emily's revision: Cure, Regen and the first tier of elemental magic -- and only the first tier.
func TestDruidCastsCureRegenAndTierOneElementals(t *testing.T) {
	p, reg, buf := kitWorld(t, DRU, 30)
	p.hp = 10
	castNow(p, "cure", "")
	if p.hp <= 10 {
		p.w.Flush()
		t.Fatalf("DRU Cure should heal:\n%s", buf.String())
	}
	castNow(p, "regen", "")
	if !p.statFX.Has(status.Regen) {
		p.w.Flush()
		t.Fatalf("DRU Regen should land:\n%s", buf.String())
	}
	m, _ := reg.Get("a")
	hp := m.HP
	castNow(p, "fire", "")
	if m, _ = reg.Get("a"); m.HP >= hp {
		p.w.Flush()
		t.Fatalf("DRU Fire should hit:\n%s", buf.String())
	}
	buf.Reset()
	p.mp = p.maxMP
	hp = m.HP
	castNow(p, "fire2", "")
	p.w.Flush()
	if m, _ = reg.Get("a"); m.HP != hp || !strings.Contains(buf.String(), "requires Black Mage or Red Mage") {
		t.Errorf("Fire II is not a Druid spell:\n%s", buf.String())
	}
	for _, s := range []string{"cure", "regen", "fire", "blizzard", "thunder", "stone", "water", "aero"} {
		if !druCanCastLegacy(p, s) {
			t.Errorf("DRU should cast %s", s)
		}
	}
	for _, s := range []string{"cure2", "protect", "fire2", "blizzard3", "haste"} {
		if druCanCastLegacy(p, s) {
			t.Errorf("DRU should not cast %s", s)
		}
	}
}

func TestShapeshiftStancesToggleAndGateSpells(t *testing.T) {
	p, _, buf := kitWorld(t, DRU, 75)
	def0 := gearStats(p)["defense"]

	// Wild Growth needs Tree Form
	p.mp = p.maxMP
	castNow(p, "wild-growth", "")
	p.w.Flush()
	if !strings.Contains(buf.String(), "requires Tree Form") {
		t.Fatalf("Wild Growth outside Tree Form should be refused:\n%s", buf.String())
	}
	jaAt(p, "attune", "oak")
	ja(p, "tree-form")
	if p.dru.form != druTree || gearStats(p)["defense"] <= def0 {
		t.Fatalf("Tree Form should be on and raise Defense (form %q)", p.dru.form)
	}
	if castTimeForPlayer(p, "rejuvenation") != 0 || castTimeFor("rejuvenation") == 0 {
		t.Errorf("Rejuvenation is instant in Tree Form only")
	}
	castNow(p, "wild-growth", "")
	if !p.statFX.Has(status.Regen) {
		t.Errorf("Wild Growth in Tree Form should regenerate the party")
	}

	// a different form replaces it (forms have their own recast; clear it for the test)
	p.recastTracker = job.NewRecastTracker(abilitiesFor(p))
	ja(p, "crow-form")
	if p.dru.form != druCrow || gearStats(p)["evasion"] < 45 || gearStats(p)["defense"] != def0 {
		t.Fatalf("Crow Form should replace Tree Form: form %q", p.dru.form)
	}
	// the same form again leaves it
	p.recastTracker = job.NewRecastTracker(abilitiesFor(p))
	ja(p, "crow-form")
	if p.dru.form != "" {
		t.Fatalf("using Crow Form again should leave it, form %q", p.dru.form)
	}

	// Dire Beast Form: more Max HP; leaving gives it back
	hp0 := p.maxHP
	p.recastTracker = job.NewRecastTracker(abilitiesFor(p))
	ja(p, "dire-beast-form")
	if p.maxHP <= hp0 || gearStats(p)["enmity"] < 25 {
		t.Fatalf("Dire Beast Form should raise Max HP (%d -> %d) and enmity", hp0, p.maxHP)
	}
	druReset(p)
	if p.maxHP != hp0 {
		t.Errorf("leaving the form should restore Max HP %d, have %d", hp0, p.maxHP)
	}
}

func TestAstralConvergenceLiftsFormsAndFreesZones(t *testing.T) {
	p, reg, buf := kitWorld(t, DRU, 75)
	ja(p, "astral-convergence")
	if !druAstral(p, time.Now()) {
		p.w.Flush()
		t.Fatalf("Astral Convergence should be up:\n%s", buf.String())
	}
	if castTimeForPlayer(p, "bramble-patch") != 0 {
		t.Errorf("zone spells are instant under Astral Convergence")
	}
	mp := p.mp
	castNow(p, "bramble-patch", "")
	if p.mp != mp {
		t.Errorf("zone spells are free under Astral Convergence: %d -> %d", mp, p.mp)
	}
	if m, _ := reg.Get("b"); !m.Has(mob.FxSlow) {
		t.Errorf("Bramble Patch should slow the pack")
	}
	buf.Reset()
	castNow(p, "morrigans-omen", "") // a Crow Form spell, no form
	p.w.Flush()
	if strings.Contains(buf.String(), "requires") {
		t.Errorf("Astral Convergence lifts form restrictions:\n%s", buf.String())
	}
	if gearStats(p)["evasion"] < 45 || gearStats(p)["attack"] < 10 {
		t.Errorf("Astral Convergence merges Crow's and Beast's offensive stats")
	}
}

func TestSolarFlareHitsHarderAfterMoonfire(t *testing.T) {
	p, reg, _ := kitWorld(t, DRU, 60)
	p.combat.TargetMobID = "a"
	castNow(p, "solar-flare", "")
	ma, _ := reg.Get("a")
	plain := 5000 - ma.HP
	p.kitRecasts = nil
	p.mp = p.maxMP
	p.combat.TargetMobID = "b"
	castNow(p, "moonfire", "")
	mb, _ := reg.Get("b")
	before := mb.HP
	castNow(p, "solar-flare", "")
	mb, _ = reg.Get("b")
	if boosted := before - mb.HP; boosted*10 < plain*13 {
		t.Errorf("Solar Flare vs a Moonfired foe %d should be ~1.5x the plain %d", boosted, plain)
	}
}

func TestBarkskinThornsAndSeed(t *testing.T) {
	p, reg, _ := kitWorld(t, DRU, 60)
	now := time.Now()
	if got := druIncoming(p, 100, now); got != 100 {
		t.Fatalf("no Barkskin: %d", got)
	}
	ja(p, "barkskin")
	if got := druIncoming(p, 100, now); got != 80 {
		t.Errorf("Barkskin cuts damage by 20%%: %d", got)
	}
	castNow(p, "thorns", "")
	m, _ := reg.Get("a")
	hp := m.HP
	druAfterStruck(p, "a", 50, now)
	if m, _ = reg.Get("a"); m.HP >= hp {
		t.Errorf("Thorns should hit the attacker back")
	}
	ja(p, "philosophers-seed")
	p.hp = p.maxHP / 2
	before := p.hp
	druAfterStruck(p, "a", 100, now)
	if p.hp != before+30 {
		t.Errorf("Philosopher's Seed heals 30%% of the damage taken: %d -> %d", before, p.hp)
	}
}

func TestSootheCalmsBeastsNotTheDead(t *testing.T) {
	if !druSoothable("bog-vole") || !druSoothable("hills-wolf") || !druSoothable("cave-spider") {
		t.Errorf("beasts are soothable")
	}
	if druSoothable("skeleton") || druSoothable("barn-owl-shade") || druSoothable("anchor-wight") {
		t.Errorf("the undead are not")
	}
	p, reg, _ := kitWorld(t, DRU, 30)
	m, _ := reg.Get("a")
	m.AggroSlot = p.slot
	castNow(p, "soothe", "")
	if m, _ = reg.Get("a"); m.AggroSlot != "" {
		t.Errorf("Soothe should drop the vole's aggro")
	}
}

func TestFateweaversHexMirrorsSingleTargetDamage(t *testing.T) {
	p, reg, buf := kitWorld(t, DRU, 75)
	castNow(p, "fateweavers-hex", "")
	if _, ok := druHexes["a"]; !ok {
		p.w.Flush()
		t.Fatalf("the hex should link a:\n%s", buf.String())
	}
	partner := druHexes["a"].partner
	pm, _ := reg.Get(partner)
	hp := pm.HP
	p.kitRecasts = nil
	castNow(p, "moonfire", "")
	if pm, _ = reg.Get(partner); pm.HP >= hp {
		t.Errorf("Moonfire on a should mirror to %s", partner)
	}
}

func TestDruidTraitsRestAndRegen(t *testing.T) {
	p, _, _ := kitWorld(t, DRU, 75)
	if hp, mp := druRestBonus(p); hp <= 0 || mp < 6 {
		t.Errorf("a level 75 druid rests faster (Woodland Attunement, Clear Mind IV): +%d HP +%d MP", hp, mp)
	}
	p.hp = 100
	for i := 0; i < 3; i++ {
		druTick(p, time.Now())
	}
	if p.hp != 102 {
		t.Errorf("Auto-Regen II is +2 HP per 3 s tick: %d", p.hp)
	}
	if druNaturalResist(p, status.Bind) != 40 || druNaturalResist(p, status.Silence) != 0 {
		t.Errorf("Natural Resistance IV covers Bind/Gravity/Poison only")
	}
	// a */DRU runs the traits at half level
	w, _, _ := kitWorld(t, job.WHM, 60)
	w.charJob, _ = job.NewCharJob(job.WHM, DRU, 60, 60)
	if druLevel(w) != w.charJob.EffectiveSubLevel() {
		t.Errorf("WHM/DRU traits run at the sub level")
	}
}

func TestDruidBuffBarAndKOClears(t *testing.T) {
	p, _, _ := kitWorld(t, DRU, 40)
	jaAt(p, "attune", "birch")
	ja(p, "tree-form")
	ja(p, "barkskin")
	line := svBuffsLine(p, time.Now())
	if !strings.Contains(line, "1,114,-1,1,Tree Form (Birch)") {
		t.Errorf("SVBUFFS should show Tree Form as the birch (kind 114): %s", line)
	}
	if !strings.Contains(line, ",103,") {
		t.Errorf("SVBUFFS should show Barkskin: %s", line)
	}
	knockOut(p)
	if p.dru.form != "" || len(p.dru.fx) != 0 {
		t.Errorf("a KO ends the form and the druid effects")
	}
	if p.dru.attuned != druBirch {
		t.Errorf("a KO keeps the attunement")
	}
	if line := svBuffsLine(p, time.Now()); !strings.Contains(line, "1,117,-1,3,Attuned: Birch") {
		t.Errorf("out of Tree Form the attunement shows (kind 117): %s", line)
	}
}

func jaAt(p *player, id, arg string) {
	p.lastActionAt = time.Time{}
	cmdJAWithTarget(p, id, arg)
}

// Founder 2026-12-01: "an ability at level 10 called atune where you stand next to a tree and it absorbs the energy so you turn into
// that specific type of tree in tree form and make it so tree form doesnt work until you atune".
func TestAttuneGatesTreeFormAndPicksTheTree(t *testing.T) {
	p, _, buf := kitWorld(t, DRU, 40)
	// no attunement: Tree Form is refused, and its recast is not spent
	ja(p, "tree-form")
	p.w.Flush()
	if p.dru.form != "" || !strings.Contains(buf.String(), "attune to one first") {
		t.Fatalf("Tree Form before Attune should be refused:\n%s", buf.String())
	}
	// Attune needs a tree: Hamr World names it; with none, the hero is told to stand at one (and no recast is spent)
	p.svSync = true
	buf.Reset()
	jaAt(p, "attune", "")
	p.w.Flush()
	if p.dru.attuned != 0 || !strings.Contains(buf.String(), "Stand right next to a tree") {
		t.Fatalf("Attune with no tree should be refused:\n%s", buf.String())
	}
	buf.Reset()
	jaAt(p, "attune", "willow")
	p.w.Flush()
	if p.dru.attuned != 0 {
		t.Fatalf("there are no willows: %s", buf.String())
	}
	// in town there are no wild trees
	p.zoneID = townZoneID
	jaAt(p, "attune", "oak")
	if p.dru.attuned != 0 {
		t.Fatalf("no attuning in town")
	}
	p.zoneID = 1
	buf.Reset()
	jaAt(p, "attune", "Oak")
	p.w.Flush()
	if p.dru.attuned != druOak || !strings.Contains(buf.String(), "absorb its energy") {
		t.Fatalf("Attune at an oak should take:\n%s", buf.String())
	}
	// now Tree Form works, at once (the refused try spent no recast), and it is an oak
	def0 := gearStats(p)["defense"]
	ja(p, "tree-form")
	if p.dru.form != druTree {
		p.w.Flush()
		t.Fatalf("Tree Form after Attune should work:\n%s", buf.String())
	}
	oakDef := gearStats(p)["defense"] - def0
	// re-attuning in Tree Form changes the tree in place: a pine is less sturdy but resists magic
	p.recastTracker = job.NewRecastTracker(abilitiesFor(p))
	mdb := gearStats(p)["magic_defense_bonus"]
	jaAt(p, "attune", "pine")
	if p.dru.attuned != druPine || p.dru.form != druTree {
		t.Fatalf("re-attuning keeps Tree Form and changes the tree (attuned %d, form %q)", p.dru.attuned, p.dru.form)
	}
	if pineDef := gearStats(p)["defense"] - def0; pineDef*3/2 != oakDef {
		t.Errorf("an oak's Tree Form Defense is 1.5x a pine's: oak %d, pine %d", oakDef, pineDef)
	}
	if gearStats(p)["magic_defense_bonus"] != mdb+10 {
		t.Errorf("a pine's Tree Form adds 10 magic defense")
	}
	// a birch heals harder in Tree Form
	plain := healPower(p, 100)
	p.dru.attuned = druBirch
	if got := healPower(p, 100); got != plain*115/100 {
		t.Errorf("a birch's Tree Form heals +15%%: %d vs %d", got, plain)
	}
	// a job change (in town, out of combat) keeps the attunement
	p.zoneID, p.combat.TargetMobID = townZoneID, ""
	cmdSetJob(p, job.WHM)
	if p.jobID != job.WHM {
		p.w.Flush()
		t.Fatalf("setjob WHM should take in town:\n%s", buf.String())
	}
	if p.dru.attuned != druBirch || p.dru.form != "" {
		t.Errorf("a job change leaves the form but keeps the attunement (attuned %d, form %q)", p.dru.attuned, p.dru.form)
	}
}

// Mark of the Wild reaches the whole zone and raises every attribute.
func TestMarkOfTheWildRaisesThePartysAttributes(t *testing.T) {
	p, _, _ := kitWorld(t, DRU, 42)
	ally := newTestPlayer()
	ally.slot, ally.name, ally.zoneID, ally.jobID = "ally", "Ally", 1, job.WAR
	ally.statFX = status.New()
	ally.w = bufio.NewWriter(&bytes.Buffer{})
	ally.homePoint = homepoint.NewState(1)
	gw.players["ally"] = ally
	str0 := playerCombatStats(ally).STR
	castNow(p, "mark-of-the-wild2", "")
	if got := playerCombatStats(ally).STR; got != str0+6 {
		t.Errorf("Mark of the Wild II: ally STR %d -> %d, want +6", str0, got)
	}
}

// The gear rules, on the real catalog: daggers, staves, fists and clubs, leather and robes; no swords, no heavy armor.
func TestDruidGearOnTheRealCatalog(t *testing.T) {
	raw, err := os.ReadFile("../../data/items.json")
	if err != nil {
		t.Skip("data/items.json not found")
	}
	reg := itemdef.NewRegistry()
	if err := reg.LoadJSON(raw); err != nil {
		t.Fatal(err)
	}
	can := func(name string) bool {
		d, ok := reg.ByName(name)
		if !ok {
			t.Fatalf("no item %q", name)
		}
		return len(d.Jobs) == 0 || d.JobMask().CanEquipJob(DRU)
	}
	for _, n := range []string{"Dagger", "Willow Wand", "Healing Staff", "Heavy Claws", "Leather Vest", "Mage's Robe", "Silk Slippers", "Novice Cap", "Copper Ring"} {
		if !can(n) {
			t.Errorf("DRU should wear %s", n)
		}
	}
	for _, n := range []string{"Sword", "Excalibur", "Broadsword", "Hand Axe", "Composite Bow", "Mikazuki", "Banjo",
		"Chainmail", "Knight's Plate", "Iron Helm", "Sabatons", "Copper Mail", "Quill-Brass Hauberk", "Turtle Helm"} {
		if can(n) {
			t.Errorf("DRU must not wear %s", n)
		}
	}
	for _, d := range reg.All() {
		if d.Category == itemdef.CatWeapon && (d.WeaponType == "sword" || d.WeaponType == "greatsword") && d.JobMask().CanEquipJob(DRU) && len(d.Jobs) > 0 {
			t.Errorf("no swords for DRU: %s", d.Name)
		}
	}
}
