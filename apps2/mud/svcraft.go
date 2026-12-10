package main

// svcraft.go -- the server's half of Hamr World's crafting window (docs/2026-12-09 GFD_CRAFTING_INTERFACE_REPORT).
//
// Founder: a super-basic crafting window -- the items the hero can actually make from the crystals and
// materials in the bag, how many attempts are affordable, Enter to craft, and (v2) two stacked tooltips
// to the right: the reagents above, the output item and its stats below.
//
// The recipe math is the server's, and only the server's: p.inventory is the authority (SVBAG is a
// display mirror capped at 96 entries), five recipes' ingredients live in this package rather than in
// data/recipes.json, every attempt spends the crystal whether or not it succeeds, and only the server
// has the day, the weather, the skill and the RNG. So this file computes, per player, every recipe with
// a positive affordable-attempt count plus that count, and nothing else computes recipe math.
//
//   client -> server   svcraft open | off | refresh      (a transport request from the GUI; text players
//                                                        have `recipes` and `craft`)
//   server -> client   SVCRAFT <zone> <total> <i>/<n> <entries>
//
// Entries are ';'-joined rows of nine ','-joined fields, the strings percent-escaped exactly as
// server/actor/wire.go does it (space '+', newline %0A, ',' %2C ...):
//
//   recipe_id,max_count,guild_id,crystal_elem,result_kind,flags,name,reagents,result_stats
//
// The page host reassembles the chunks and writes them into the fixed 192-byte table sv_craft.prn reads
// at sv-base + 114688 (64 rows, header seq/count/zone/total, seq bumped last). Nothing here knows where
// that table is or how the window is drawn.

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"dragonsnshit/server/craft"
	"dragonsnshit/server/itemdef"
)

const (
	// svCraftMaxRows is the table's row count (sv_craft.prn's sp_svcr_max). The region at
	// sv-base + 114688 holds up to 96 rows of 192 bytes and still ends below the next known
	// table at +135168, so this can be raised later without moving the base address.
	svCraftMaxRows = 64

	// svCraftWireLimit is the longest entry text one SVCRAFT line carries. Chunk boundaries
	// always fall between entries; the prefix (zone and total) is measured, not guessed.
	svCraftWireLimit = 1023

	// svCraftLineChars is the longest string the crafting window's tooltips can draw: 220 px of box
	// at 7 px per glyph. The server packs text to this, so the client never has to guess.
	svCraftLineChars = 28
)

// craftCrystalElems is the crystal -> element index table the client colors a row with. The order is
// this file's own (a UI badge reads better in it than in weather.AllElements' order) and sv_craft.prn
// has to use the same one: 0 fire, 1 ice, 2 wind, 3 earth, 4 thunder, 5 water, 6 light, 7 dark.
var craftCrystalElems = []string{
	"fire-crystal", "ice-crystal", "wind-crystal", "earth-crystal",
	"thunder-crystal", "water-crystal", "light-crystal", "dark-crystal",
}

// craftRow is one craftable recipe as the window shows it.
type craftRow struct {
	ID       string
	Max      int
	Guild    uint8
	Elem     uint8
	Kind     uint8
	Flags    uint8
	Name     string
	Reagents string
	Stats    string
}

// craftCost folds a recipe's separate crystal and its ingredient map into one cost map. A legacy code
// recipe has no Recipe.Crystal; its crystal is already an ingredient in recipeIngredients, so it is
// counted exactly once instead of being charged twice.
func craftCost(r craft.Recipe) map[string]int {
	cost := map[string]int{}
	if r.Crystal != "" {
		cost[r.Crystal]++
	}
	for id, q := range recipeIngredientsOf(r) {
		cost[id] += q
	}
	return cost
}

// maxCraftable is the number of attempts the hero can afford right now. It is NOT a guaranteed output:
// a failed attempt can lose ingredients and a break loses all of them.
func maxCraftable(p *player, r craft.Recipe) int {
	cost := craftCost(r)
	if len(cost) == 0 {
		return 0 // never "infinitely free"
	}
	n := 1 << 30
	for id, q := range cost {
		if q < 1 {
			continue
		}
		if have := p.inventory[id]; have/q < n {
			n = have / q
		}
	}
	if n == 1<<30 || n < 0 {
		return 0
	}
	return n
}

// craftRows builds the window's rows: every recipe with a positive affordable count, in the registry's
// own craft/difficulty/ID order, capped at svCraftMaxRows. total is the count before the cap, so the
// window can say "SHOWING 64 OF 83" instead of silently hiding rows.
func craftRows(p *player) (rows []craftRow, total int) {
	for _, r := range craft.AllRecipes() {
		n := maxCraftable(p, r)
		if n < 1 {
			continue
		}
		rows = append(rows, craftRow{
			ID:       r.ID,
			Max:      n,
			Guild:    craftGuildID(r.CraftType),
			Elem:     craftElement(r),
			Kind:     craftResultKind(r.ItemID),
			Flags:    craftFlags(r),
			Name:     craftRowName(r),
			Reagents: craftReagents(r),
			Stats:    craftStats(r.ItemID),
		})
	}
	total = len(rows)
	if len(rows) > svCraftMaxRows {
		rows = rows[:svCraftMaxRows]
	}
	return rows, total
}

// craftGuildID is the recipe's craft as an index into craft.AllCrafts; 255 = unknown.
func craftGuildID(t craft.CraftType) uint8 {
	for i, g := range craft.AllCrafts {
		if g == t {
			return uint8(i)
		}
	}
	return 255
}

// craftElement is the crystal's element index (craftCrystalElems); 255 = none. A legacy recipe's crystal
// is an ordinary ingredient, so it is found by scanning the cost keys.
func craftElement(r craft.Recipe) uint8 {
	id := r.Crystal
	if id == "" {
		cost := craftCost(r)
		ids := make([]string, 0, len(cost))
		for k := range cost {
			ids = append(ids, k)
		}
		sort.Strings(ids)
		for _, k := range ids {
			if strings.HasSuffix(k, "-crystal") {
				id = k
				break
			}
		}
	}
	for i, c := range craftCrystalElems {
		if c == id {
			return uint8(i)
		}
	}
	return 255
}

// craftResultKind is the output's broad kind, for the tooltip's label: 0 material, 1 consumable,
// 2 weapon, 3 armor, 4 accessory, 5 key, 6 other.
func craftResultKind(id string) uint8 {
	def, ok := itemdefReg.ByName(id)
	if !ok {
		return 6
	}
	switch def.Category {
	case itemdef.CatMaterial:
		return 0
	case itemdef.CatConsumable:
		return 1
	case itemdef.CatWeapon:
		return 2
	case itemdef.CatArmor:
		return 3
	case itemdef.CatAccessory:
		return 4
	case itemdef.CatKeyItem:
		return 5
	}
	return 6
}

// craftFlags: bit 0 HQ1 exists, bit 1 HQ2, bit 2 HQ3, bit 3 rare, bit 4 exclusive.
func craftFlags(r craft.Recipe) uint8 {
	var f uint8
	if r.HQ1ItemID != "" && r.HQ1ItemID != r.ItemID {
		f |= 1 << 0
	}
	if r.HQ2ItemID != "" && r.HQ2ItemID != r.ItemID {
		f |= 1 << 1
	}
	if r.HQ3ItemID != "" && r.HQ3ItemID != r.ItemID {
		f |= 1 << 2
	}
	if def, ok := itemdefReg.ByName(r.ItemID); ok {
		for _, raw := range def.FlagsRaw {
			switch strings.ToLower(raw) {
			case "rare":
				f |= 1 << 3
			case "ex", "exclusive":
				f |= 1 << 4
			}
		}
	}
	return f
}

func craftRowName(r craft.Recipe) string {
	return svCraftClip(recipeLabel(r), 31)
}

// craftReagents is the v2 tooltip's payload: the crystal and every ingredient, one `Name xN` per line,
// the crystal first. It is packed from v1 so v2 is a drawing change only.
func craftReagents(r craft.Recipe) string {
	cost := craftCost(r)
	ids := make([]string, 0, len(cost))
	for id := range cost {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if r.Crystal != "" {
		for i, id := range ids {
			if id == r.Crystal {
				ids[0], ids[i] = ids[i], ids[0]
				break
			}
		}
	}

	lines := make([]string, 0, len(ids))
	for _, id := range ids {
		lines = append(lines, fmt.Sprintf("%s x%d", itemName(id), cost[id]))
	}
	// The tooltip is 220 px wide and sets glyphs 7 px apart, so a line it can draw is 28 characters.
	// The table holds 72 bytes, which is three such lines and their newlines: a four-ingredient recipe
	// folds its last reagents together, and a list too long even for that keeps whole lines and says so
	// with an ellipsis rather than cutting a name in half.
	if len(lines) > 3 {
		lines = append(lines[:2], strings.Join(lines[2:], ", "))
	}
	for i := range lines {
		lines[i] = svCraftClip(lines[i], svCraftLineChars)
	}
	dropped := false
	for len(lines) > 1 && len(strings.Join(lines, "\n")) > 71 {
		lines = lines[:len(lines)-1]
		dropped = true
	}
	if dropped {
		lines[len(lines)-1] = svCraftClip(lines[len(lines)-1]+" ...", svCraftLineChars)
	}
	out := strings.Join(lines, "\n")
	if len(out) > 71 {
		out = svCraftClip(out, 71)
	}
	return out
}

// the compact stat abbreviations the tooltip shows; anything else falls back to its upper-cased key
var svCraftStatShort = map[string]string{
	"attack": "ATK", "defense": "DEF", "accuracy": "ACC",
	"magic_attack_bonus": "M.ATK", "magic_defense_bonus": "M.DEF",
	"ranged_attack": "R.ATK", "ranged_accuracy": "R.ACC",
	"hp": "HP", "mp": "MP", "str": "STR", "dex": "DEX", "vit": "VIT",
	"agi": "AGI", "int": "INT", "mnd": "MND", "chr": "CHR", "cha": "CHR",
	"hp_restored": "HP+", "hp_regen": "HP/R", "mp_regen": "MP/R",
	"haste": "HASTE", "fast_cast": "F.CAST", "store_tp": "STP",
	"crit_rate": "CRIT", "critical_hit_rate": "CRIT", "enmity": "ENM",
	"enmity_increase": "ENM", "evasion": "EVA",
}

// the order the tooltip lists them in: offence, then defence, then the rest, alphabetical within a rank
var svCraftStatRank = []string{
	"attack", "ranged_attack", "magic_attack_bonus", "accuracy", "ranged_accuracy",
	"defense", "magic_defense_bonus", "evasion",
}

// craftStatKey folds the two spellings data/items.json uses ("Attack" and "attack") onto one.
func craftStatKey(k string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(k)), " ", "_")
}

func craftStatPriority(k string) int {
	for i, want := range svCraftStatRank {
		if want == k {
			return i
		}
	}
	return len(svCraftStatRank)
}

// craftStats is a compact variant of svItemText for the output tooltip: the stats on one line and the
// level and delay on a second, or "" when the item has neither. The words are ASCII and the whole
// string is capped at 47 bytes (the table reserves 48 for it).
func craftStats(id string) string {
	def, ok := itemdefReg.ByName(id)
	if !ok {
		return ""
	}
	keys := make([]string, 0, len(def.Stats))
	for k := range def.Stats {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	sort.SliceStable(keys, func(i, j int) bool {
		return craftStatPriority(craftStatKey(keys[i])) < craftStatPriority(craftStatKey(keys[j]))
	})

	stats := make([]string, 0, len(keys))
	for _, k := range keys {
		v := def.Stats[k]
		if v == 0 {
			continue // the stat is present but adds nothing: not worth a tooltip's width
		}
		name := svCraftStatShort[craftStatKey(k)]
		if name == "" {
			name = strings.ToUpper(strings.ReplaceAll(craftStatKey(k), "_", ""))
		}
		stats = append(stats, fmt.Sprintf("%s%+d", name, v))
	}
	var extra []string
	if def.Delay > 0 {
		extra = append(extra, fmt.Sprintf("DLY%d", def.Delay))
	}
	if def.Level > 0 {
		extra = append(extra, fmt.Sprintf("Lv%d", def.Level))
	}
	if len(stats) == 0 && len(extra) == 0 {
		return ""
	}

	line1 := svCraftClip(strings.Join(stats, " "), svCraftLineChars)
	line2 := svCraftClip(strings.Join(extra, " "), svCraftLineChars)
	switch {
	case line1 == "":
		return line2
	case line2 == "":
		return line1
	}
	if len(line1)+1+len(line2) > 47 {
		return line1
	}
	return line1 + "\n" + line2
}

// svCraftClip shortens an ASCII string to at most n bytes, with an ellipsis when it had to cut. Recipe
// IDs and display names are ASCII today; a multibyte name would be cut rather than mis-encoded.
func svCraftClip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n < 4 {
		return s[:n]
	}
	return s[:n-3] + "..."
}

// svCraftSignature hashes the ordered (id, max_count) pairs. Names, reagents and stats are static per
// recipe and only change when the content does (a hot reload sets svCraftForce), so they are not hashed.
func svCraftSignature(rows []craftRow) uint64 {
	const offset64, prime64 = 1469598103934665603, 1099511628211
	h := uint64(offset64)
	for _, r := range rows {
		for i := 0; i < len(r.ID); i++ {
			h ^= uint64(r.ID[i])
			h *= prime64
		}
		h ^= uint64(r.Max)
		h *= prime64
	}
	return h
}

// svCraftLines encodes the rows as "SVCRAFT <zone> <total> <i>/<n> <entries>" lines, chunked only
// between entries. No rows is one line with an empty body, so the host can clear the table.
func svCraftLines(zone, total int, rows []craftRow) []string {
	parts := make([]string, 0, len(rows))
	for _, r := range rows {
		parts = append(parts, strings.Join([]string{
			url.QueryEscape(r.ID),
			strconv.Itoa(r.Max),
			strconv.Itoa(int(r.Guild)),
			strconv.Itoa(int(r.Elem)),
			strconv.Itoa(int(r.Kind)),
			strconv.Itoa(int(r.Flags)),
			url.QueryEscape(r.Name),
			url.QueryEscape(r.Reagents),
			url.QueryEscape(r.Stats),
		}, ","))
	}

	limit := svCraftWireLimit - len(fmt.Sprintf("SVCRAFT %d %d %d/%d ", zone, total, 999, 999)) - 1
	if limit < 64 {
		limit = 64
	}
	var groups [][]string
	cur, size := []string{}, 0
	for _, part := range parts {
		if size > 0 && size+1+len(part) > limit {
			groups = append(groups, cur)
			cur, size = []string{}, 0
		}
		if size > 0 {
			size++
		}
		cur = append(cur, part)
		size += len(part)
	}
	groups = append(groups, cur)

	out := make([]string, len(groups))
	for i, g := range groups {
		out[i] = fmt.Sprintf("SVCRAFT %d %d %d/%d %s", zone, total, i, len(groups), strings.Join(g, ";"))
	}
	return out
}

// cmdSVCraft is the GUI's transport request, not a chat feature: a text player has `recipes` and
// `craft`. It does nothing unless this connection is SURVIVAL.
func cmdSVCraft(p *player, args []string) {
	if p == nil || !p.svSync {
		return
	}
	if len(args) == 0 {
		p.svCraftForce = true
		return
	}
	switch strings.ToLower(args[0]) {
	case "open", "on":
		p.svCraftOpen = true
		p.svCraftForce = true
	case "off", "close":
		p.svCraftOpen = false
	case "refresh":
		p.svCraftForce = true
	}
}

// svSendCraft sends the window's snapshot when the set of (recipe, affordable count) pairs changed
// (force: send anyway). Only while the window is open, so a closed window costs no tick bandwidth.
func svSendCraft(p *player, now time.Time, force bool) {
	if p == nil || !p.svSync || !p.svCraftOpen {
		return
	}
	rows, total := craftRows(p)
	sig := svCraftSignature(rows)
	if !force && !p.svCraftForce && sig == p.svCraftSig {
		return
	}
	p.svCraftSig = sig
	p.svCraftForce = false

	lines := svCraftLines(p.zoneID, total, rows)
	p.svCraftLast = strings.Join(lines, "\n")
	for _, line := range lines {
		p.send(line)
	}
}
