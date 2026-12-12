package main

import (
	"strings"
	"testing"

	"dragonsnshit/server/market"
)

// svtown_test.go: founder 2026-11-30 -- New Handington in Hamr World: a guild house for switching jobs, an auction house that shows the
// order book.

func TestSVTown_JobsListsEveryJobWithTheCurrentOne(t *testing.T) {
	p, _, _ := svWorld(t)
	p.jobID = "WAR"
	got := svJobsLine(p)
	if !strings.HasPrefix(got, "SVJOBS WAR ") || !strings.Contains(got, "WAR:") || !strings.Contains(got, "WHM:") {
		t.Fatalf("%q", got)
	}
}

func TestSVTown_TheOrderBookGroupsAsksByPrice(t *testing.T) {
	p, _, _ := svWorld(t)
	gw.ah = market.New()
	for _, pr := range []int64{120, 100, 120, 150} {
		if _, err := gw.ah.List("s1", "earth-crystal", "Earth Crystal", market.CatCrystals, pr, 1); err != nil {
			t.Fatal(err)
		}
	}
	got := svAHBookLine(p, "earth-crystal")
	if !strings.HasPrefix(got, "SVAHBOOK earth-crystal|Earth Crystal|100:1,120:2,150:1||") || strings.HasSuffix(got, "|") {
		t.Fatalf("%q", got)
	}
	parts := svAHParts()
	if len(parts) != 1 || parts[0] != "earth-crystal,Earth Crystal,100,4,4,0,0,0" {
		t.Fatalf("the market overview: %q", parts)
	}
	if _, err := gw.ah.Buy("s2", "earth-crystal"); err != nil {
		t.Fatal(err)
	}
	if got := svAHBookLine(p, "earth-crystal"); !strings.HasPrefix(got, "SVAHBOOK earth-crystal|Earth Crystal|120:2,150:1|100|") {
		t.Fatalf("after a trade: %q", got)
	}
}

func TestSVTown_ShopWithNoVendor(t *testing.T) {
	p, _, _ := svWorld(t)
	p.zoneID = 999
	if got := svShopParts(p); len(got) != 1 || got[0] != "=" {
		t.Fatalf("%q", got)
	}
}
