package main

// svitem.go -- what an item is, for a tooltip (founder 2026-11-30: "hovering over an item in the items menu or the gear menu shows a
// tooltip saying what the item is").
//
//   client -> server   svitem <id>                 (the id SVBAG / SVGEAR gave)
//   server -> client   SVITEM <id> <text>          one line: the name, then what kind of thing it is, its level, slots, jobs, stats,
//                                                  weapon delay and its own description where items.json has one. Never empty.

import (
	"fmt"
	"sort"
	"strings"

	"dragonsnshit/server/gather"
	"dragonsnshit/server/itemdef"
)

// what each kind of item is for, when items.json has no description of its own
var svItemCategoryBlurb = map[itemdef.Category]string{
	itemdef.CatCrystal:    "The catalyst every synthesis needs",
	itemdef.CatMaterial:   "Used in synthesis and trade",
	itemdef.CatConsumable: "Use it from the Items menu",
	itemdef.CatKeyItem:    "A key item: it opens something",
	itemdef.CatTemporary:  "Gone when you leave the area",
}

func svItemText(id string) string {
	name := itemName(id)
	var parts []string
	if def, ok := itemdefReg.ByName(id); ok {
		kind := strings.ReplaceAll(string(def.Category), "_", " ")
		if kind != "" {
			kind = strings.ToUpper(kind[:1]) + kind[1:]
		}
		if def.Level > 0 {
			kind += fmt.Sprintf(", Lv %d", def.Level)
		}
		parts = append(parts, kind)
		if len(def.EquipSlots) > 0 {
			parts = append(parts, "Slot: "+strings.Join(def.EquipSlots, "/"))
		}
		if len(def.Jobs) > 0 {
			parts = append(parts, "Jobs: "+strings.Join(def.Jobs, " "))
		} else if def.Category == itemdef.CatWeapon || def.Category == itemdef.CatArmor || def.Category == itemdef.CatAccessory {
			parts = append(parts, "All jobs")
		}
		if len(def.Stats) > 0 {
			keys := make([]string, 0, len(def.Stats))
			for k := range def.Stats {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			var st []string
			for _, k := range keys {
				st = append(st, fmt.Sprintf("%s%+d", strings.ToUpper(k), def.Stats[k]))
			}
			parts = append(parts, strings.Join(st, " "))
		}
		if def.Delay > 0 {
			parts = append(parts, fmt.Sprintf("Delay %d", def.Delay))
		}
		for _, f := range def.FlagsRaw {
			switch strings.ToLower(f) {
			case "rare":
				parts = append(parts, "Rare")
			case "ex":
				parts = append(parts, "Exclusive")
			}
		}
		if d := strings.TrimSpace(def.Description); d != "" {
			parts = append(parts, d)
		} else if d := svItemCategoryBlurb[def.Category]; d != "" {
			parts = append(parts, d) // items.json has no words for it: say what its kind is for
		}
	} else {
		switch {
		case strings.HasSuffix(id, "-crystal"):
			parts = append(parts, "Crystal: the catalyst every synthesis needs")
		case gather.FishName(id) != id:
			parts = append(parts, "Fish: cook it, sell it, or hand it in")
		default:
			parts = append(parts, "Material: used in synthesis and trade")
		}
	}
	text := name + " -- " + strings.Join(parts, ". ")
	text = strings.NewReplacer("\r", " ", "\n", " ").Replace(text)
	if len(text) > 400 {
		text = text[:397] + "..."
	}
	return text
}

func cmdSVItem(p *player, args []string) {
	if len(args) < 1 {
		return
	}
	p.sendf("SVITEM %s %s", args[0], svItemText(args[0]))
}
