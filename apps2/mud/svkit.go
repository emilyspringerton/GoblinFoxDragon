package main

// svkit.go -- what SURVIVAL's FFXI-style menu, action bars and unit frames are built from (founder 2026-11-29: "we need ffxi
// style menu like it should show inventory, status, magic, job abilities and you can navigate the menu to cast your magic it
// should show the spells and abilities that you can cast ... we need in combat indicator and ... unit frames and action bars").
//
// The client draws; the server says what there is. All of it rides the SURVIVAL connection (svmobs.go) and is never shown in a
// log:
//
//   client -> server  svkit                        "send me the menu": SVKIT, SVBAG and SVSHEET at once
//   server -> client  SVKIT i/n <entries>          (SVKIT, SVBAG and SVSHEET come in chunks of at most 900 bytes, i = 0..n-1:
//                                                  the client's GFD line buffer is 1023 bytes)
//                                                  the hero's spells and job abilities, kit order, ';'-joined:
//                                                  "k,id,name,mp,level,ready,target,recast" -- k s (spell) or a (ability);
//                                                  ready 1 = the hero's level and job can use it now; target 0 enemy 1 area
//                                                  2 self 3 ally 4 zone; recast = seconds still to wait (0 = ready)
//                     SVBAG i/n <entries>            the bag: "id,name,qty,usable", id order (usable 1 = `use` does something)
//                     SVSHEET i/n <line>|<line>     the status page (cmdStatus's numbers and statSheet's lines)
//                     SVBUFFS <entries>             the hero's buffs and debuffs (svBuffsLine): "cat,kind,secs,potency,name"
//                     SVGEAR i/n <entries>          the gear page (founder 2026-11-30 "add gear to the GFD gui survival menu"):
//                                                  "k,slot,id,name,n,ok" -- k w (worn: every slot, gear.AllSlots order; id "-"
//                                                  = empty, n = item level) or b (a bag item that can be worn: slot = the
//                                                  first slot it fits that is free, else its first; n = its level; ok 1 =
//                                                  this job and level can wear it). The menu sends `equip <slot> <id>` /
//                                                  `unequip <slot>`, the text game's own commands
//                     SVSTAT hp hpmax mp mpmax tp combat level job sub xp xpnext name
//                                                  every tick: the unit frame. combat 1 = the hero is fighting (it has a
//                                                  target) or a mob is chasing it
//
// Casting, abilities and items stay the MUD's own commands (`cast <id> [target]`, `ja <id> [target]`, `use <id>`): the menu and
// the bars only send them, so every rule (MP, recasts, levels, targets) is the one the text game has.

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"dragonsnshit/server/gameclock"
	"dragonsnshit/server/gear"
	"dragonsnshit/server/job"
	"dragonsnshit/server/mob"
	"dragonsnshit/server/status"
)

func svKitTarget(t kitTarget) int {
	switch t {
	case tgtArea:
		return 1
	case tgtSelf:
		return 2
	case tgtAlly:
		return 3
	case tgtZone:
		return 4
	}
	return 0
}

// svKitRecast is the seconds still to wait before e can be used again (0 = ready).
func svKitRecast(p *player, e *kitEntry, now time.Time) int {
	if until, ok := p.kitRecasts[e.ID]; ok && now.Before(until) {
		return int(until.Sub(now).Seconds() + 0.999)
	}
	if p.recastTracker != nil {
		if rem, err := p.recastTracker.RecastRemaining(e.ID, now); err == nil && rem > 0 {
			return int(rem.Seconds() + 0.999)
		}
	}
	return 0
}

// svChunks splits a list across lines the client can take (its line buffer is 1023 bytes): "TAG i/n part<sep>part...",
// i from 0; an empty list is the one line "TAG 0/1 ".
func svChunks(tag string, parts []string, sep string) []string {
	const max = 900
	var groups [][]string
	cur, size := []string{}, 0
	for _, part := range parts {
		if len(part) > max {
			part = part[:max]
		}
		if size > 0 && size+len(sep)+len(part) > max {
			groups = append(groups, cur)
			cur, size = []string{}, 0
		}
		if size > 0 {
			size += len(sep)
		}
		cur = append(cur, part)
		size += len(part)
	}
	groups = append(groups, cur)
	out := make([]string, len(groups))
	for i, g := range groups {
		out[i] = fmt.Sprintf("%s %d/%d %s", tag, i, len(groups), strings.Join(g, sep))
	}
	return out
}

// svKitLine: every spell and ability the hero's jobs have (also the ones its level does not reach yet, marked not ready, the
// way `spells` marks them with x).
func svKitLine(p *player, now time.Time) string {
	return "SVKIT " + strings.Join(svKitParts(p, now), ";")
}

func svKitParts(p *player, now time.Time) []string {
	parts := []string{}
	for _, kind := range []kitKind{kitSpell, kitAbility} {
		for _, e := range kitOrdered {
			if e.Kind != kind {
				continue
			}
			ok, need, role := kitLevelFor(p, e)
			if role == "" || role == "item" {
				continue
			}
			k, ready := "a", 0
			if kind == kitSpell {
				k = "s"
			}
			if ok {
				ready = 1
			}
			parts = append(parts, fmt.Sprintf("%s,%s,%s,%d,%d,%d,%d,%d", k, svWireName(e.ID), svWireName(e.Name), e.MP, need, ready,
				svKitTarget(e.Target), svKitRecast(p, e, now)))
		}
	}
	// the hand-written spells cmdCast routes before the kit (Cure, the nukes, songs, ninjutsu ...), for the jobs that can cast them
	for _, l := range svLegacySpells {
		if !svHasJob(p, l.jobs) {
			continue
		}
		mp := l.mp
		if d, ok := blmSpells[l.id]; ok {
			mp = d.MPCost
		}
		parts = append(parts, fmt.Sprintf("s,%s,%s,%d,1,1,%d,0", l.id, svWireName(l.name), mp, l.tgt))
	}
	// the jobs' own abilities that are not kit entries (WAR's Provoke and Berserk, THF's Sneak Attack ...): `ja <id>` runs them
	for _, a := range abilitiesFor(p) {
		if _, kit := kitByID[a.ID]; kit {
			continue
		}
		ready, rc := 0, 0
		if p.charXP.Level >= a.MinLevel {
			ready = 1
		}
		if p.recastTracker != nil {
			if rem, err := p.recastTracker.RecastRemaining(a.ID, now); err == nil && rem > 0 {
				rc = int(rem.Seconds() + 0.999)
			}
		}
		parts = append(parts, fmt.Sprintf("a,%s,%s,0,%d,%d,0,%d", svWireName(a.ID), svWireName(svTitle(a.ID)), a.MinLevel, ready, rc))
	}
	return parts
}

// svTitle: "sneak-attack" -> "Sneak Attack"
func svTitle(id string) string {
	w := strings.FieldsFunc(id, func(r rune) bool { return r == '-' || r == '_' || r == ' ' })
	for i, s := range w {
		w[i] = strings.ToUpper(s[:1]) + s[1:]
	}
	return strings.Join(w, " ")
}

// svItemUsable: does `use <id>` do something with this item (a kit item, a food, a remedy, a bandage)?
func svItemUsable(p *player, id string) bool {
	if _, ok := itemKits[id]; ok {
		return true
	}
	if _, _, isFood := resolveFood(p, id); isFood {
		return true
	}
	switch id {
	case "echo-drop", "antidote":
		return true
	}
	if def, ok := itemdefReg.ByName(id); ok {
		switch strings.ToLower(string(def.Category)) {
		case "consumable", "food", "medicine", "potion":
			return true
		}
		if def.Name == "Scrap Bandage" {
			return true
		}
	}
	return false
}

func svGearParts(p *player) []string {
	parts := make([]string, 0, len(gear.AllSlots)+8)
	free := func(s string) bool {
		if p.equip == nil {
			return true
		}
		it, err := p.equip.ItemAt(s)
		return err != nil || it == nil || it.ItemID == ""
	}
	for _, s := range gear.AllSlots {
		if free(s) {
			parts = append(parts, fmt.Sprintf("w,%s,-,,0,1", s))
			continue
		}
		it, _ := p.equip.ItemAt(s)
		parts = append(parts, fmt.Sprintf("w,%s,%s,%s,%d,1", s, svWireName(it.ItemID), svWireName(itemName(it.ItemID)), it.IL))
	}
	ids := make([]string, 0, len(p.inventory))
	for id, n := range p.inventory {
		if n > 0 {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		def, ok := itemdefReg.ByName(id)
		if !ok || len(def.EquipSlots) == 0 {
			continue
		}
		slot := def.EquipSlots[0]
		for _, s := range def.EquipSlots {
			if free(s) {
				slot = s
				break
			}
		}
		can := 0
		if p.equip != nil && p.equip.CanEquip(slot, def, p.jobID, p.charXP.Level) == nil {
			can = 1
		}
		parts = append(parts, fmt.Sprintf("b,%s,%s,%s,%d,%d", slot, svWireName(id), svWireName(itemName(id)), def.Level, can))
	}
	return parts
}

func svBagLine(p *player) string { return "SVBAG " + strings.Join(svBagParts(p), ";") }

func svBagParts(p *player) []string {
	ids := make([]string, 0, len(p.inventory))
	for id, n := range p.inventory {
		if n > 0 {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		u := 0
		if svItemUsable(p, id) {
			u = 1
		}
		parts = append(parts, fmt.Sprintf("%s,%s,%d,%d", svWireName(id), svWireName(itemName(id)), p.inventory[id], u))
	}
	return parts
}

// svSendBagIfChanged pushes the bag (and the gear page, whose second half is the wearable bag items) to a SURVIVAL client
// whenever it differs from what that client was last sent, whatever changed it: an `ah sell` from the Auction House panel or
// the chat, a shop, a trade, a loot drop, a quest reward. Founder 2026-12-13: "listing something on the AH doesnt take it out of
// my inventory it should" -- the server always took it; the page only re-asked (`svkit`) after its own menu actions, so its bag
// kept the listed item. Once per tick from svBroadcastMobs, gw.mu held.
func svSendBagIfChanged(p *player) {
	bag, gear := svBagParts(p), svGearParts(p)
	b, g := strings.Join(bag, ";"), strings.Join(gear, ";")
	if p.svBagSent && b == p.svBagLast && g == p.svGearLast {
		return
	}
	if !p.svBagSent || b != p.svBagLast {
		for _, l := range svChunks("SVBAG", bag, ";") {
			p.send(l)
		}
	}
	if !p.svBagSent || g != p.svGearLast {
		for _, l := range svChunks("SVGEAR", gear, ";") {
			p.send(l)
		}
	}
	p.svBagLast, p.svGearLast, p.svBagSent = b, g, true
}

func svSheetLine(p *player) string { return "SVSHEET " + strings.Join(svSheetParts(p), "|") }

func svSheetParts(p *player) []string {
	clean := func(s string) string {
		return strings.NewReplacer("|", "/", "\r", " ", "\n", " ").Replace(strings.TrimSpace(s))
	}
	sub := ""
	if p.charJob != nil && p.charJob.Sub != "" {
		sub = "/" + string(p.charJob.Sub)
	}
	lines := []string{
		fmt.Sprintf("%s  %s%s Lv%d", p.name, p.jobID, sub, p.charXP.Level),
		fmt.Sprintf("XP %d/%d   Flow %d", p.charXP.CurrentXP, p.charXP.XPToNextLevel(), p.flow),
		fmt.Sprintf("HP %d/%d   MP %d/%d   TP %d", p.hp, p.maxHP, p.mp, p.maxMP, p.tp.Current),
		fmt.Sprintf("Weapon skill: %s", p.wsSkill),
		fmt.Sprintf("Zone: %s", zoneName(p.zoneID)),
	}
	if p.statFX != nil {
		if p.statFX.IsParalyzed() {
			lines = append(lines, "** PARALYZED **")
		}
		if p.statFX.IsSilenced() {
			lines = append(lines, "** SILENCED **")
		}
	}
	for _, l := range statSheet(p) {
		lines = append(lines, l)
	}
	for i := range lines {
		lines[i] = clean(lines[i])
	}
	return lines
}

// svInCombat: the hero has a target, or a living mob in its zone is chasing it.
func svInCombat(p *player) bool {
	if p.combat != nil && p.combat.TargetMobID != "" {
		return true
	}
	if reg := gw.mobRegs[p.zoneID]; reg != nil {
		for _, id := range reg.All() {
			if m, ok := reg.Get(id); ok && m.State == mob.StatePursuing && m.AggroSlot == p.slot {
				return true
			}
		}
	}
	return false
}

func svStatLine(p *player) string {
	c := 0
	if svInCombat(p) {
		c = 1
	}
	sub := "-"
	if p.charJob != nil && p.charJob.Sub != "" {
		sub = string(p.charJob.Sub)
	}
	job := p.jobID
	if job == "" {
		job = "-"
	}
	tp := 0
	if p.tp != nil {
		tp = p.tp.Current
	}
	// xp: into this level and what the level needs (0 at the cap) -- the GUI's experience bar across the top of the screen
	return fmt.Sprintf("SVSTAT %d %d %d %d %d %d %d %s %s %d %d %s", p.hp, p.maxHP, p.mp, p.maxMP, tp, c, p.charXP.Level, job, sub,
		p.charXP.CurrentXP, p.charXP.XPToNextLevel(), svWireName(p.name))
}

// cmdSVKit: `svkit`.
func cmdSVKit(p *player, now time.Time) {
	for _, l := range svChunks("SVKIT", svKitParts(p, now), ";") {
		p.send(l)
	}
	bag, gear := svBagParts(p), svGearParts(p)
	for _, l := range svChunks("SVBAG", bag, ";") {
		p.send(l)
	}
	for _, l := range svChunks("SVSHEET", svSheetParts(p), "|") {
		p.send(l)
	}
	for _, l := range svChunks("SVGEAR", gear, ";") {
		p.send(l)
	}
	p.svBagLast, p.svGearLast, p.svBagSent = strings.Join(bag, ";"), strings.Join(gear, ";"), true
	p.send(svStatsLine(p))
	p.send(svStatLine(p))
	p.send(svBuffsLine(p, gameclock.Now()))
}

// svBuffsLine is the hero's buffs and debuffs for Hamr World's buff bar (founder 2026-11-30: "when we cast a bard song it should
// give us a buff ... on the top right of the screen just like world of warcraft ... it should show the duration of the buff and a
// second row for debuffs like poison"). Every active status effect, as
//   SVBUFFS cat,kind,secs,potency,name;...
// cat 1 buff, 2 debuff; kind the status.Kind number (the client's icon); secs left (-1 = no end); name for the tooltip. Sent with
// every SVSTAT (1 Hz); the client counts down in between. Ordered by kind, so the icons do not shuffle as timers change.
func svBuffsLine(p *player, now time.Time) string {
	parts := []string{}
	if p.statFX != nil {
		effs := p.statFX.All()
		sort.Slice(effs, func(i, j int) bool { return effs[i].Kind < effs[j].Kind })
		for _, e := range effs {
			if !e.Active(now) {
				continue
			}
			secs := -1
			if !e.ExpiresAt.IsZero() {
				secs = int(math.Ceil(e.ExpiresAt.Sub(now).Seconds()))
			}
			cat := int(status.Cat(e.Kind))
			if cat == 0 {
				cat = int(status.CategoryBuff)
			}
			parts = append(parts, fmt.Sprintf("%d,%d,%d,%d,%s", cat, int(e.Kind), secs, e.Potency, svWireName(e.Kind.String())))
		}
	}
	parts = append(parts, druBuffParts(p, now)...) // Druid forms and effects: kinds 100+ (druid.go druBuffKinds)
	return "SVBUFFS " + strings.Join(parts, ";")
}

// svStatsLine is the GEAR page's character sheet (founder 2026-11-30: "the gear screen gets a character stats page, like a Dungeons &
// Dragons character sheet"):
//
//	SVSTATS STR,DEX,VIT,AGI,INT,MND,CHR as total:bonus (bonus = gear + food over the job's own), then
//	        ATK ACC CRIT HASTE DEF EVA MATK MDEF FC ENM RATK RACC
//
// all integers, space separated: the same numbers statSheet prints in the MUD's status, with the ability scores split so the sheet can
// show what the gear adds.
func svStatsLine(p *player) string {
	tot := playerCombatStats(p)
	var base job.Stats
	if p.charJob != nil {
		if cs, err := p.charJob.CombinedStats(); err == nil {
			base = cs
		}
	}
	if base == (job.Stats{}) {
		if cs, err := job.StatsFor(p.jobID); err == nil {
			base = cs
		}
	}
	g := gearStats(p)
	parts := []string{"SVSTATS"}
	for _, ab := range [][2]int{{tot.STR, base.STR}, {tot.DEX, base.DEX}, {tot.VIT, base.VIT}, {tot.AGI, base.AGI},
		{tot.INT, base.INT}, {tot.MND, base.MND}, {tot.CHR, base.CHR}} {
		parts = append(parts, fmt.Sprintf("%d:%d", ab[0], ab[0]-ab[1]))
	}
	for _, v := range []int{
		g["attack"],
		g["accuracy"]/3 + p.statFX.Potency(status.AccuracyUp),
		g["crit_rate"] + p.statFX.Potency(status.CritUp),
		hasteTotal(p),
		g["defense"],
		g["evasion"],
		g["magic_attack_bonus"],
		clampInt(g["magic_defense_bonus"]+p.statFX.MagicDefBonus(), 0, mdbResistCap),
		clampInt(g["fast_cast"], 0, fastCastCap),
		g["enmity"],
		g["ranged_attack"],
		g["ranged_accuracy"],
	} {
		parts = append(parts, fmt.Sprintf("%d", v))
	}
	return strings.Join(parts, " ")
}

// svLegacySpells: the spells castNow handles by name (main.go), with the jobs whose gate lets them through (main or sub).
// MP: the blmSpells table where it has the spell, else the hand-written cost (0 = the case does not charge a fixed cost).
// No level gate exists for these in castNow, so they list at level 1.
var svLegacySpells = []struct {
	id, name string
	mp, tgt  int
	jobs     []string
}{
	{"cure", "Cure", 50, 3, []string{job.WHM, job.RDM, job.DRU}},
	{"cure2", "Cure II", 0, 3, []string{job.WHM}},
	{"protect", "Protect", 0, 3, []string{job.WHM, job.RDM}},
	{"shell", "Shell", 0, 3, []string{job.WHM, job.RDM}},
	{"haste", "Haste", 0, 3, []string{job.WHM, job.RDM}},
	{"regen", "Regen", 0, 3, []string{job.WHM, job.DRU}},
	{"refresh", "Refresh", 0, 3, []string{job.RDM}},
	{"dia", "Dia", 0, 0, []string{job.WHM, job.RDM}},
	{"sneak", "Sneak", 0, 3, []string{job.WHM, job.RDM}},
	{"invisible", "Invisible", 0, 3, []string{job.WHM, job.RDM}},
	{"fire", "Fire", 0, 0, []string{job.BLM, job.RDM, job.DRU}},
	{"blizzard", "Blizzard", 0, 0, []string{job.BLM, job.RDM, job.DRU}},
	{"thunder", "Thunder", 0, 0, []string{job.BLM, job.RDM, job.DRU}},
	{"stone", "Stone", 0, 0, []string{job.BLM, job.RDM, job.DRU}},
	{"water", "Water", 0, 0, []string{job.BLM, job.RDM, job.DRU}},
	{"aero", "Aero", 0, 0, []string{job.BLM, job.RDM, job.DRU}},
	{"poison", "Poison", 0, 0, []string{job.BLM, job.RDM}},
	{"bio", "Bio", 0, 0, []string{job.BLM, job.RDM}},
	{"fire2", "Fire II", 0, 0, []string{job.BLM, job.RDM}},
	{"blizzard2", "Blizzard II", 0, 0, []string{job.BLM, job.RDM}},
	{"thunder2", "Thunder II", 0, 0, []string{job.BLM, job.RDM}},
	{"drain", "Drain", 0, 0, []string{job.DRK}},
	{"aspir", "Aspir", 0, 0, []string{job.DRK}},
	{"march", "March", 0, 2, []string{job.BRD}},
	{"paeon", "Paeon", 0, 2, []string{job.BRD}},
	{"ballad", "Ballad", 0, 2, []string{job.BRD}},
	{"minne", "Minne", 0, 2, []string{job.BRD}},
	{"katon", "Katon", 0, 0, []string{job.NIN}},
	{"hyoton", "Hyoton", 0, 0, []string{job.NIN}},
	{"raiton", "Raiton", 0, 0, []string{job.NIN}},
	{"flash", "Flash", 0, 0, []string{job.PLD}},
	{"banish", "Banish", 0, 0, []string{job.PLD}},
	{"holy", "Holy", 0, 0, []string{job.PLD}},
}

func svHasJob(p *player, jobs []string) bool {
	for _, j := range jobs {
		if p.jobID == j || (p.charJob != nil && string(p.charJob.Sub) == j) {
			return true
		}
	}
	return false
}
