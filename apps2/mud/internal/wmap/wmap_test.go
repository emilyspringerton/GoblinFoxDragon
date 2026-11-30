package wmap

import (
	"dragonsnshit/server/telecrystal"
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
	if z.ID != 4 || z.Kind != 1 || len(z.Buildings) != 33 || len(z.POIs) != 7 {
		t.Fatalf("unexpected town: id=%d kind=%d buildings=%d pois=%d", z.ID, z.Kind, len(z.Buildings), len(z.POIs))
	}
	// Emily's blueprint (town-map.jpeg): the Auction House's first footprint is centred on (-162.6,-179.4)
	if got := z.BuildingAt(-162.6, -179.4); got != "auction_house" {
		t.Fatalf("BuildingAt centre = %q", got)
	}
	// the origin, where the server puts an arriving hero, is open street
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

// city.wmap is the SHANKPIT-style Town ported from packages/common/physics.h. Its crystals are the live registry's rows for that
// scene, so what the client draws is what the server will actually honour.
func TestCityWmapMatchesPhysicsAndTelecrystalRegistry(t *testing.T) {
	f, err := os.Open("../../../../data/maps/city.wmap")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m, err := Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.ValidateAgainst(map[int]bool{2: true, 3: true, 4: true}); err != nil {
		t.Fatal(err)
	}
	z := m.Zones[0]
	if z.Kind != 1 || len(z.Boxes) != 54 || len(z.Spawns) != 5 {
		t.Fatalf("city: kind=%d boxes=%d spawns=%d", z.Kind, len(z.Boxes), len(z.Spawns))
	}
	if z.Boxes[0] != (Box{640, -6, 640, 2520, 12, 2520}) { // the floor slab, index 0
		t.Fatalf("box 0 is not the floor slab: %+v", z.Boxes[0])
	}
	var want []telecrystal.Crystal
	for _, c := range telecrystal.Registry {
		if c.SourceScene == telecrystal.SceneMeadow {
			want = append(want, c)
		}
	}
	if len(z.Crystals) != len(want) {
		t.Fatalf("city has %d crystals, registry has %d for scene 0", len(z.Crystals), len(want))
	}
	for i, c := range z.Crystals {
		w := want[i]
		if c.ID != w.ID || float64(c.X) != w.Position.X || float64(c.Z) != w.Position.Z || float64(c.R) != w.Radius ||
			c.Dest != w.TargetScene || float64(c.DX) != w.SpawnPos.X || float64(c.DZ) != w.SpawnPos.Z || c.Cost != w.CastCost || c.Prompt != w.Prompt {
			t.Errorf("crystal %s drifted from the registry: %+v vs %+v", c.ID, c, w)
		}
	}
}

// SURVIVAL (the SHANKPHONE's DragonsNShit) authors its telecrystals in the same WORLDMAP v1 format. PARENA owns the file; this test
// is the Go reader proving it is one contract with two readers (PARENA's generator is the other). Skipped without a sibling PARENA.
func TestSurvivalCityWmapParsesAsWorldmap(t *testing.T) {
	f, err := os.Open("../../../../../PARENA/stdlib/shankpit_survival/survival_city.wmap")
	if err != nil {
		t.Skip("no sibling PARENA checkout")
	}
	defer f.Close()
	m, err := Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(m.Zones) != 1 {
		t.Fatalf("zones = %d", len(m.Zones))
	}
	z := m.Zones[0]
	if len(z.Crystals) != 4 {
		t.Fatalf("crystals = %d", len(z.Crystals))
	}
	free := 0
	for _, c := range z.Crystals {
		if c.Dest != z.ID {
			t.Errorf("%s hops out of the zone", c.ID)
		}
		if c.Cost == 0 {
			free++
		}
		if c.CommitMs <= 0 || c.CommitMs > c.TotalMs {
			t.Errorf("%s commit %d total %d", c.ID, c.CommitMs, c.TotalMs)
		}
	}
	if free != 2 {
		t.Errorf("free return crystals = %d, want 2", free)
	}
}
