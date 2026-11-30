package main

import (
	"strings"
	"testing"

	"dragonsnshit/server/itemdef"
)

// svitem_test.go: founder 2026-11-30 -- a tooltip saying what the item is.

func TestSVItem_EveryIdSaysSomething(t *testing.T) {
	for _, id := range []string{"earth-crystal", "worm-sinew", "no-such-thing"} {
		got := svItemText(id)
		if !strings.Contains(got, " -- ") || len(got) < 10 || strings.ContainsAny(got, "\r\n") {
			t.Errorf("%s: %q", id, got)
		}
	}
	if got := svItemText("earth-crystal"); !strings.HasPrefix(got, "Earth Crystal -- ") {
		t.Errorf("named by its display name: %q", got)
	}
}

func TestSVItem_TheWireLine(t *testing.T) {
	p, out, _ := svWorld(t)
	handle(p, "svitem earth-crystal")
	p.w.Flush()
	if !strings.HasPrefix(strings.TrimSpace(out.String()), "SVITEM earth-crystal Earth Crystal -- ") {
		t.Fatalf("%q", out.String())
	}
}

// founder 2026-11-30: "its ok if thres no stats for an item test on a rabbit charm or whatever / a whisker charm" -- the real items.json:
// the Whisker Charm (a rare neck accessory with stats) and Rabbit Hide (a material with none) both get a useful tooltip.
func TestSVItem_RealItemsWithAndWithoutStats(t *testing.T) {
	old := itemdefReg
	t.Cleanup(func() { itemdefReg = old })
	itemdefReg = itemdef.NewRegistry()
	if err := itemdefReg.LoadFile("../../data/items.json"); err != nil {
		t.Fatal(err)
	}
	got := svItemText("whisker-charm")
	for _, want := range []string{"Whisker Charm -- ", "Accessory, Lv 6", "Slot: neck", "AGI+2", "EVASION+6", "Rare"} {
		if !strings.Contains(got, want) {
			t.Errorf("whisker charm tooltip lacks %q: %q", want, got)
		}
	}
	got = svItemText("rabbit-hide")
	if !strings.HasPrefix(got, "Rabbit Hide -- ") || strings.Contains(got, "+") || len(got) < 25 {
		t.Errorf("a stat-less item still says what it is: %q", got)
	}
	t.Logf("%s\n%s", svItemText("whisker-charm"), got)
}
