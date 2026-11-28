package main

import (
	"testing"

	"dragonsnshit/apps2/mud/internal/burrowgen"
)

func TestSetJobBlockedReason(t *testing.T) {
	cases := []struct {
		zone    int
		fight   bool
		blocked bool
	}{
		{townZoneID, false, false},
		{townZoneID, true, true},
		{0, false, true},
		{0, true, true},
	}
	for _, c := range cases {
		got := setJobBlockedReason(c.zone, c.fight) != ""
		if got != c.blocked {
			t.Errorf("zone %d fight %v: blocked=%v want %v", c.zone, c.fight, got, c.blocked)
		}
	}
}

func TestCombatTravelFailThreshold(t *testing.T) {
	for roll := 1; roll <= 20; roll++ {
		failed := burrowgen.TravelRollFails(int32(roll))
		if failed != (roll <= 4) {
			t.Fatalf("roll %d", roll)
		}
	}
	if combatTravelDelay.Milliseconds() != 742 {
		t.Fatalf("delay %v", combatTravelDelay)
	}
}
