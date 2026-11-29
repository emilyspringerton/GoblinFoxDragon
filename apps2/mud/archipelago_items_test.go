package main

import (
	"encoding/json"
	"os"
	"testing"

	"dragonsnshit/server/craft"

	"dragonsnshit/server/itemdef"
)

// SHANKPIT Archipelago (docs/ARCHIPELAGO_ITEMS.md): the affordance list's materials and rares really drop from the coast
// mobs. gen_owl_zones.py / gen_dungeons.py rewrite whole drop tables, so this fails if they were rerun after
// gen_lore_items.py and wiped the merge.
func TestArchipelagoDropsAreOnTheCoastMobs(t *testing.T) {
	b, err := os.ReadFile("../../data/mob_drops.json")
	if err != nil {
		t.Fatal(err)
	}
	var tables []struct {
		Kind  string
		Items []struct {
			ID         string  `json:"id"`
			DropChance float64 `json:"drop_chance"`
		}
	}
	if err := json.Unmarshal(b, &tables); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"anchor-wight": "rusted-scrap-plate", "brine-scorpion": "volcanic-sulfur", "customs-gull": "seabird-guano",
		"tidepool-crab": "driftwood", "foreclosure-bailiff": "prison-cloth-scrap", "geode-beetle": "basalt-chunk",
		"Admiral Vesper Foreclose": "crown-cipher-ledger", "drowned-choirboy": "bell-clapper",
	}
	for kind, id := range want {
		found := false
		for _, tb := range tables {
			if tb.Kind != kind {
				continue
			}
			for _, it := range tb.Items {
				if it.ID == id && it.DropChance > 0 && it.DropChance <= 1 {
					found = true
				}
			}
		}
		if !found {
			t.Errorf("%s should drop %s (rerun scripts/gen_lore_items.py)", kind, id)
		}
	}
	if _, err := craft.LoadRecipesFile("../../data/recipes.json"); err != nil {
		t.Fatal(err)
	}
	have := obtainable(t)
	for _, id := range []string{"black-powder", "sea-salt", "distilled-water", "red-salt-flare", "powder-keg-bomb", "hull-patch-kit",
		"seawater", "pine-tar", "unseen-atlas", "salt-cured-ration"} {
		if !have[id] {
			t.Errorf("%s cannot be obtained", id)
		}
	}
}

func TestCmdUseItem_ScrapBandage_RestoresHP(t *testing.T) {
	itemdefReg = itemdef.NewRegistry()
	if err := itemdefReg.LoadJSON([]byte(`[{"id":2900,"name":"Scrap Bandage","category":"consumable","stack_size":12}]`)); err != nil {
		t.Fatal(err)
	}
	p := newTestPlayer()
	p.hp = 100
	p.inventory["scrap-bandage"] = 2
	cmdUseItem(p, "scrap-bandage")
	if p.hp != 140 || p.inventory["scrap-bandage"] != 1 {
		t.Errorf("bandage: hp %d (want 140), left %d (want 1)", p.hp, p.inventory["scrap-bandage"])
	}
}
