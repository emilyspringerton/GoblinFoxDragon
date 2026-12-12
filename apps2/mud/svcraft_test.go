package main

// svcraft_test.go -- the server's half of the Hamr World crafting window (svcraft.go).
//
//   go test ./apps2/mud -run 'TestCraft|TestSVCraft|TestMaxCraftable'

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"dragonsnshit/server/craft"
)

// TestCraftCostFoldsLegacy: a legacy code recipe has no Recipe.Crystal, its crystal is an ordinary
// ingredient, and folding it must count it exactly once (not charge a second one for "the crystal").
func TestCraftCostFoldsLegacy(t *testing.T) {
	cost := craftCost(craft.IronIngotRecipe())
	if cost["earth-crystal"] != 2 {
		t.Errorf("iron-ingot earth crystals: got %d, want 2 (recipeIngredients)", cost["earth-crystal"])
	}
	if cost["worm-sinew"] != 1 {
		t.Errorf("iron-ingot worm sinew: got %d, want 1", cost["worm-sinew"])
	}
	if len(cost) != 2 {
		t.Errorf("iron-ingot costs %d items, want 2: %v", len(cost), cost)
	}
}

// TestMaxCraftableCopper: 5 fire crystals and 8 copper ore afford min(5, 8/2) = 4 attempts.
func TestMaxCraftableCopper(t *testing.T) {
	p, _ := craftWorld(t)
	r, err := craft.LookupRecipe("copper-ingot")
	if err != nil {
		t.Fatal(err)
	}
	p.inventory["fire-crystal"] = 5
	p.inventory["copper-ore"] = 8
	if n := maxCraftable(p, r); n != 4 {
		t.Errorf("copper-ingot affordable attempts: got %d, want 4", n)
	}
	p.inventory["copper-ore"] = 7
	if n := maxCraftable(p, r); n != 3 {
		t.Errorf("with 7 ore: got %d, want 3", n)
	}
	p.inventory["fire-crystal"] = 0
	if n := maxCraftable(p, r); n != 0 {
		t.Errorf("with no crystal: got %d, want 0", n)
	}
}

// TestMaxCraftableNoCost: a recipe with no crystal and no ingredients is not "infinitely free".
func TestMaxCraftableNoCost(t *testing.T) {
	p, _ := craftWorld(t)
	r := craft.Recipe{ID: "free-test", CraftType: craft.Alchemy, ItemID: "free-test"}
	if n := maxCraftable(p, r); n != 0 {
		t.Errorf("costless recipe: got %d, want 0", n)
	}
}

// TestCraftRowsOnlyCraftable: only recipes the hero can afford now are rows, and their counts are the
// server's own affordability numbers.
func TestCraftRowsOnlyCraftable(t *testing.T) {
	p, _ := craftWorld(t)
	p.inventory["fire-crystal"] = 5
	p.inventory["copper-ore"] = 8

	rows, total := craftRows(p)
	if total != len(rows) {
		t.Fatalf("total %d does not match the %d rows under the cap", total, len(rows))
	}
	found := false
	for _, r := range rows {
		if r.ID == "copper-ingot" {
			found = true
			if r.Max != 4 {
				t.Errorf("copper-ingot row: got x%d, want x4", r.Max)
			}
			if r.Reagents == "" {
				t.Error("copper-ingot row has no reagents packed")
			}
			if r.Name != "Copper Ingot" {
				t.Errorf("copper-ingot name: got %q", r.Name)
			}
			if r.Elem != 0 {
				t.Errorf("copper-ingot element: got %d, want 0 (fire)", r.Elem)
			}
			if r.Guild != craftGuildID(craft.Blacksmith) {
				t.Errorf("copper-ingot guild: got %d, want blacksmith", r.Guild)
			}
		}
		if r.ID != "copper-ingot" {
			// everything else needs something the hero does not hold
			if n := maxCraftable(p, mustRecipe(t, r.ID)); n != r.Max {
				t.Errorf("%s: row says x%d, maxCraftable says %d", r.ID, r.Max, n)
			}
		}
	}
	if !found {
		t.Fatal("copper-ingot is affordable but not in the rows")
	}
}

// TestCraftRowsCapAndTotal: 70 affordable recipes keep 64 rows and report total = 70, so the window
// can say "SHOWING 64 OF 70" instead of hiding the truncation.
func TestCraftRowsCapAndTotal(t *testing.T) {
	p, _ := craftWorld(t)
	loadCapRecipes(t)
	p.inventory["water-crystal"] = 100
	p.inventory["cap-test-dust"] = 100

	rows, total := craftRows(p)
	if len(rows) != svCraftMaxRows {
		t.Errorf("rows kept: got %d, want %d", len(rows), svCraftMaxRows)
	}
	if total < 70 {
		t.Errorf("total: got %d, want at least 70 (the count before the cap)", total)
	}
	for i, r := range rows {
		if r.ID != fmt.Sprintf("cap-test-%02d", i) {
			t.Fatalf("row %d is %s, want cap-test-%02d (the registry's own order)", i, r.ID, i)
		}
	}
}

// TestSVCraftWireFields: a row is nine comma-separated fields, and the percent-escaped strings come
// back byte-for-byte -- a comma or a newline inside the reagents cannot change the row's shape.
func TestSVCraftWireFields(t *testing.T) {
	rows := []craftRow{{
		ID:       "copper-ingot",
		Max:      4,
		Guild:    1,
		Elem:     0,
		Kind:     0,
		Flags:    0,
		Name:     "Copper Ingot",
		Reagents: "Fire Crystal x1\nCopper Ore x2, spare",
		Stats:    "ATK+15 STR+1\nDLY220 Lv3",
	}}
	lines := svCraftLines(111, 1, rows)
	if len(lines) != 1 {
		t.Fatalf("one small row should be one line, got %d", len(lines))
	}
	line := lines[0]
	if !strings.HasPrefix(line, "SVCRAFT 111 1 0/1 ") {
		t.Fatalf("framing: %q", line)
	}
	body := strings.TrimPrefix(line, "SVCRAFT 111 1 0/1 ")
	f := strings.Split(body, ",")
	if len(f) != 9 {
		t.Fatalf("row has %d fields, want 9: %q", len(f), body)
	}
	if f[0] != "copper-ingot" || f[1] != "4" || f[6] != "Copper+Ingot" {
		t.Errorf("plain fields: %q %q %q", f[0], f[1], f[6])
	}
	for i, want := range []string{"Copper Ingot", "Fire Crystal x1\nCopper Ore x2, spare", "ATK+15 STR+1\nDLY220 Lv3"} {
		got, err := url.QueryUnescape(f[6+i])
		if err != nil {
			t.Fatalf("field %d: %v", 6+i, err)
		}
		if got != want {
			t.Errorf("field %d: got %q, want %q", 6+i, got, want)
		}
	}
}

// TestSVCraftEmpty: no rows is one line with an empty body, so the host can clear the table.
func TestSVCraftEmpty(t *testing.T) {
	lines := svCraftLines(111, 0, nil)
	if len(lines) != 1 {
		t.Fatalf("empty snapshot: got %d lines, want 1", len(lines))
	}
	if lines[0] != "SVCRAFT 111 0 0/1 " {
		t.Errorf("empty snapshot line: %q", lines[0])
	}
}

// TestSVCraftChunksSplitBetweenEntries: a snapshot too long for one line keeps whole rows per chunk.
func TestSVCraftChunksSplitBetweenEntries(t *testing.T) {
	rows := make([]craftRow, 0, 40)
	for i := 0; i < 40; i++ {
		rows = append(rows, craftRow{
			ID: fmt.Sprintf("chunk-test-%02d", i), Max: 3, Guild: 1, Elem: 0, Kind: 0, Flags: 0,
			Name:     fmt.Sprintf("Chunk Test %02d", i),
			Reagents: "Fire Crystal x1\nCopper Ore x2",
			Stats:    "ATK+1",
		})
	}
	lines := svCraftLines(111, 40, rows)
	if len(lines) < 2 {
		t.Fatalf("40 rows should not fit one line, got %d", len(lines))
	}
	got := 0
	for i, line := range lines {
		if len(line) > svCraftWireLimit {
			t.Errorf("line %d is %d bytes, over the %d-byte buffer", i, len(line), svCraftWireLimit)
		}
		body := line[strings.Index(line, "/")+2:]
		if body == "" {
			continue
		}
		for _, part := range strings.Split(body, ";") {
			n := len(strings.Split(part, ","))
			if n != 9 {
				t.Fatalf("line %d row %q has %d fields", i, part, n)
			}
			got++
		}
	}
	if got != len(rows) {
		t.Errorf("chunks carry %d rows, want %d", got, len(rows))
	}
}

// TestCraftStats: the output tooltip's compact words come from itemdef, signed and abbreviated.
func TestCraftStats(t *testing.T) {
	craftWorld(t) // loads data/items.json, where copper-shortsword's stats live
	got := craftStats("copper-shortsword")
	for _, want := range []string{"ATK+15", "STR+1", "DLY220"} {
		if !strings.Contains(got, want) {
			t.Errorf("copper-shortsword stats %q missing %q", got, want)
		}
	}
	if d := craftStats("iron-ore"); d != "" {
		t.Errorf("a material with no stats: got %q, want empty", d)
	}
	if d := craftStats("no-such-item"); d != "" {
		t.Errorf("an unknown item: got %q, want empty", d)
	}
}

// TestCraftElementLegacy: iron-ingot's crystal is an ingredient, not Recipe.Crystal, and it still maps
// to Earth (3 in craftCrystalElems) instead of "none".
func TestCraftElementLegacy(t *testing.T) {
	// copper-ingot lives in data/recipes.json; load it here instead of relying on an earlier test.
	if _, err := craft.LoadRecipesFile("../../data/recipes.json"); err != nil {
		t.Fatal(err)
	}
	if e := craftElement(craft.IronIngotRecipe()); e != 3 {
		t.Errorf("iron-ingot element: got %d, want 3 (earth)", e)
	}
	r, err := craft.LookupRecipe("copper-ingot")
	if err != nil {
		t.Fatal(err)
	}
	if e := craftElement(r); e != 0 {
		t.Errorf("copper-ingot element: got %d, want 0 (fire)", e)
	}
	if e := craftElement(craft.Recipe{ID: "none-test", ItemID: "none-test"}); e != 255 {
		t.Errorf("a recipe with no crystal: got %d, want 255", e)
	}
}

// TestCmdSVCraftOpensAndForces: the transport request sets the window state and forces the next
// snapshot; a text player (svSync false) is untouched.
func TestCmdSVCraftOpensAndForces(t *testing.T) {
	p, _ := craftWorld(t)
	cmdSVCraft(p, []string{"open"})
	if p.svCraftOpen || p.svCraftForce {
		t.Error("svcraft does nothing for a connection that is not SURVIVAL")
	}
	p.svSync = true
	cmdSVCraft(p, []string{"open"})
	if !p.svCraftOpen || !p.svCraftForce {
		t.Errorf("open: open=%v force=%v, want both true", p.svCraftOpen, p.svCraftForce)
	}
	cmdSVCraft(p, []string{"off"})
	if p.svCraftOpen {
		t.Error("off should close the window")
	}
	cmdSVCraft(p, []string{"refresh"})
	if !p.svCraftForce {
		t.Error("refresh should force the next snapshot")
	}
}

// TestCraftRowStringsFitTheTable: across the whole recipe book, every packed string fits both the
// table's byte budget and what the window can draw (a line wider than its tooltip spills out of the box).
func TestCraftRowStringsFitTheTable(t *testing.T) {
	craftWorld(t)
	for _, r := range craft.AllRecipes() {
		if len(r.ID) > 31 {
			t.Errorf("recipe id %q is %d bytes; the table's id field holds 31 and `craft` must never be truncated", r.ID, len(r.ID))
		}
		if n := len(craftRowName(r)); n > 31 {
			t.Errorf("recipe %q: display name is %d bytes, want at most 31", r.ID, n)
		}
		rg := craftReagents(r)
		if len(rg) > 71 {
			t.Errorf("recipe %q: reagents are %d bytes, over the 71 the table holds: %q", r.ID, len(rg), rg)
		}
		for _, line := range strings.Split(rg, "\n") {
			if len(line) > svCraftLineChars {
				t.Errorf("recipe %q: reagent line %q is %d characters, wider than the tooltip's %d", r.ID, line, len(line), svCraftLineChars)
			}
		}
		st := craftStats(r.ItemID)
		if len(st) > 47 {
			t.Errorf("recipe %q: stats are %d bytes, over the 47 the table holds: %q", r.ID, len(st), st)
		}
		for _, line := range strings.Split(st, "\n") {
			if len(line) > svCraftLineChars {
				t.Errorf("recipe %q: stats line %q is %d characters, wider than the tooltip's %d", r.ID, line, len(line), svCraftLineChars)
			}
		}
	}
}

// TestCraftReagentsFoldsTheFourthIngredient: a four-reagent recipe keeps three lines and says more
// follows, instead of dropping a reagent silently.
func TestCraftReagentsFoldsTheFourthIngredient(t *testing.T) {
	craftWorld(t)
	r := craft.Recipe{
		ID:          "four-test",
		CraftType:   craft.Alchemy,
		ItemID:      "four-test",
		Crystal:     "fire-crystal",
		Ingredients: map[string]int{"copper-ore": 2, "iron-ore": 1, "bat-wing": 1},
	}
	got := craftReagents(r)
	lines := strings.Split(got, "\n")
	if len(lines) > 3 {
		t.Fatalf("a four-reagent recipe packed %d lines: %q", len(lines), got)
	}
	if !strings.HasPrefix(lines[0], "Fire Crystal x1") {
		t.Errorf("the crystal should come first: %q", lines[0])
	}
	if !strings.Contains(got, "x1") || !strings.Contains(got, "x2") {
		t.Errorf("the counts are missing: %q", got)
	}
}

// ---- helpers ---------------------------------------------------------------------------------------

func mustRecipe(t *testing.T, id string) craft.Recipe {
	t.Helper()
	r, err := craft.LookupRecipe(id)
	if err != nil {
		t.Fatalf("lookup %q: %v", id, err)
	}
	return r
}

// loadCapRecipes registers 70 one-ingredient recipes so the row cap has more to keep than it can.
// The ids are fixed, so calling this again replaces the same rows instead of growing the registry.
func loadCapRecipes(t *testing.T) {
	t.Helper()
	rows := make([]string, 0, 70)
	ids := make([]string, 0, 70)
	for i := 0; i < 70; i++ {
		ids = append(ids, fmt.Sprintf("cap-test-%02d", i))
		rows = append(rows, fmt.Sprintf(
			`{"id":"cap-test-%02d","name":"Cap Test %02d","craft":"alchemy","difficulty":1,"crystal":"water-crystal","ingredients":{"cap-test-dust":1},"result":"cap-test-%02d"}`,
			i, i, i))
	}
	if _, err := craft.LoadRecipesJSON([]byte("[" + strings.Join(rows, ",") + "]")); err != nil {
		t.Fatalf("load cap recipes: %v", err)
	}
	// The registry is process-wide: leaving these behind broke the recipe-book test under -shuffle.
	t.Cleanup(func() { craft.UnregisterRecipes(ids...) })
}

// TestCraftWindowRowCrafts: the id the window sends back (a row of craftRows) is one `craft` accepts, an
// attempt spends the crystal, and the next tick owes the window a fresh snapshot (founder 2026-12-12: "can
// we make the craft menu actually craft items").
func TestCraftWindowRowCrafts(t *testing.T) {
	p, buf := craftWorld(t)
	p.inventory["fire-crystal"] = 5
	p.inventory["copper-ore"] = 8
	p.svCraftOpen = true
	rows, _ := craftRows(p)
	id := ""
	for _, r := range rows {
		if r.ID == "copper-ingot" {
			id = r.ID
		}
	}
	if id == "" {
		t.Fatal("copper-ingot is not a row")
	}
	p.svCraftForce = false
	cmdCraft(p, id, 1)
	p.w.Flush()
	if p.inventory["fire-crystal"] != 4 {
		t.Errorf("fire crystals after one attempt: got %d, want 4 (the crystal is always spent)\n%s", p.inventory["fire-crystal"], buf.String())
	}
	out := buf.String()
	if !strings.Contains(out, "synthesi") && !strings.Contains(out, "BREAK") {
		t.Errorf("no synthesis outcome reported:\n%s", out)
	}
	if !p.svCraftForce {
		t.Error("a craft does not force a fresh SVCRAFT snapshot")
	}
}
