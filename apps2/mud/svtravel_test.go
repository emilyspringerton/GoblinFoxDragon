package main

import (
	"os"
	"testing"
	"time"

	"dragonsnshit/apps2/mud/internal/wmap"
)

func TestSurvivalCrystalsLoadAndMatchPARENA(t *testing.T) {
	if err := loadSurvivalCrystals("data/maps/survival_city.wmap"); err != nil {
		// tests run in the package dir; the data dir is two levels up
		if err2 := loadSurvivalCrystals("../../data/maps/survival_city.wmap"); err2 != nil {
			t.Fatal(err2)
		}
	}
	if len(svCrystals) != 4 {
		t.Fatalf("crystals = %d", len(svCrystals))
	}
	ours, err := os.ReadFile("../../data/maps/survival_city.wmap")
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := os.ReadFile("../../../PARENA/stdlib/shankpit_survival/survival_city.wmap")
	if err != nil {
		t.Skip("no sibling PARENA checkout to compare with")
	}
	if string(ours) != string(theirs) {
		t.Fatal("data/maps/survival_city.wmap drifted from PARENA/stdlib/shankpit_survival/survival_city.wmap -- copy the PARENA file (it is the authoring source)")
	}
}

func TestSvCheckVerdicts(t *testing.T) {
	c := wmap.Crystal{ID: "X", X: 100, Z: 100, R: 10, Cost: 3}
	long := time.Second
	cases := []struct {
		name        string
		known       bool
		x, z        float32
		flow        int
		since       time.Duration
		ko, pending bool
		want        string
	}{
		{"ok in ring", true, 100, 100, 3, long, false, false, ""},
		{"ok at the 1.5 slack", true, 111, 100, 3, long, false, false, ""},
		{"out of ring", true, 112, 100, 3, long, false, false, "out-of-ring"},
		{"unknown", false, 100, 100, 9, long, false, false, "unknown"},
		{"guard", true, 100, 100, 9, 100 * time.Millisecond, false, false, "guard"},
		{"flow", true, 100, 100, 2, long, false, false, "flow"},
		{"ko", true, 100, 100, 9, long, true, false, "ko"},
		{"pending", true, 100, 100, 9, long, false, true, "pending"},
	}
	for _, k := range cases {
		if got := svCheck(c, k.known, k.x, k.z, k.flow, k.since, k.ko, k.pending); got != k.want {
			t.Errorf("%s: got %q want %q", k.name, got, k.want)
		}
	}
	if got := svOK(wmap.Crystal{ID: "X", DX: 690, DZ: -690, Yaw: 45, Cost: 3}); got != "SVTRAVEL OK X 690 -690 45 3" {
		t.Errorf("OK line: %q", got)
	}
}
