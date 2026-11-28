package wmap

import (
	"os"
	"strings"
	"testing"
)

func TestTownWmapParsesAndValidates(t *testing.T) {
	f, err := os.Open("../../../../data/maps/town.wmap")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m, err := Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	z := m.Zones[0]
	if z.ID != 4 || z.Kind != 1 || len(z.Buildings) != 17 || len(z.POIs) != 7 {
		t.Fatalf("unexpected town: id=%d kind=%d buildings=%d pois=%d", z.ID, z.Kind, len(z.Buildings), len(z.POIs))
	}
	// the Auction House footprint is centred on (60,58), 28x22
	if got := z.BuildingAt(60, 58); got != "auction_house" {
		t.Fatalf("BuildingAt centre = %q", got)
	}
	if got := z.BuildingAt(0, 0); got != "" {
		t.Fatalf("open ground reported building %q", got)
	}
}

func TestLegacyShankpitMapIsAValidWorldmap(t *testing.T) {
	m, err := Parse(strings.NewReader("box 0 -2 0 800 4 800\nbox 0 3 -330 64 6 44\nspawn 0 6.5 -330\npoi rocket_launcher 2 13 -4\n"))
	if err != nil || m.Validate() != nil {
		t.Fatalf("legacy map rejected: %v", err)
	}
	if z := m.Zones[0]; z.Kind != 4 || len(z.Boxes) != 2 || len(z.Spawns) != 1 {
		t.Fatalf("bad legacy zone %+v", z)
	}
}

func TestValidateRejectsOutOfBoundsAndBadPortal(t *testing.T) {
	m, _ := Parse(strings.NewReader("worldmap 1\nzone 1 field A\nbound 100\nspawn 500 0 0\n"))
	if m.Validate() == nil {
		t.Fatal("spawn outside bound accepted")
	}
	m, _ = Parse(strings.NewReader("worldmap 1\nzone 1 field A\nportal 0 0 3 9 0 0\n"))
	if m.Validate() == nil {
		t.Fatal("portal to unknown zone accepted")
	}
}
