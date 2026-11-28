// Package wmap reads the WORLDMAP v1 format (PARENA/stdlib/worldmap/CONTRACT.md): zones, boxes, spawns, POIs,
// buildings, NPCs, exits and portals. Validation goes through the contract's own rules (burrowgen, compiled from
// wm_rules.prn), so the server rejects exactly what the SHANKPIT client would.
package wmap

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"

	"dragonsnshit/apps2/mud/internal/burrowgen"
)

type Box struct{ X, Y, Z, W, H, D float32 }
type Point struct{ X, Y, Z float32 }
type POI struct {
	Name string
	Point
}
type Building struct {
	ID, Label  string
	X, Z, W, D float32
	H          float32
	Tags       []string
}
type Exit struct {
	Dir  string
	Dest int
}
type Portal struct {
	X, Z, R, DX, DZ float32
	Dest            int
}

// Crystal is a telecrystal: stand in the ring, press G, the jump fires at CommitMs (wm_rules: cast-commits).
type Crystal struct {
	ID                      string
	X, Z, R                 float32
	Dest                    int
	DX, DZ, Yaw             float32
	Cost, TotalMs, CommitMs int
	Prompt                  string
}
type NPC struct {
	ID   string
	X, Z float32
}
type Zone struct {
	ID        int
	Kind      int32 // wm_rules kinds: 1 town 2 field 3 dungeon 4 arena
	Name      string
	Bound     float32
	Boxes     []Box
	Spawns    []Point
	POIs      []POI
	Buildings []Building
	NPCs      []NPC
	Exits     []Exit
	Portals   []Portal
	Crystals  []Crystal
}
type Map struct {
	Version int // 0 = legacy .map (one implicit arena zone)
	Zones   []*Zone
}

var kinds = map[string]int32{"town": 1, "field": 2, "dungeon": 3, "arena": 4}

func Parse(r io.Reader) (*Map, error) {
	m := &Map{}
	var z *Zone
	cur := func() *Zone {
		if z == nil { // legacy .map: one implicit arena zone
			z = &Zone{ID: 0, Kind: 4, Name: "arena", Bound: 420}
			m.Zones = append(m.Zones, z)
		}
		return z
	}
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		fl := func(i int) (float32, error) {
			if i >= len(f) {
				return 0, fmt.Errorf("line %d: %s needs more fields", n, f[0])
			}
			v, err := strconv.ParseFloat(f[i], 32)
			if err != nil {
				return 0, fmt.Errorf("line %d: bad number %q", n, f[i])
			}
			return float32(v), nil
		}
		nums := func(from, count int) ([]float32, error) {
			out := make([]float32, count)
			for i := range out {
				v, err := fl(from + i)
				if err != nil {
					return nil, err
				}
				out[i] = v
			}
			return out, nil
		}
		switch f[0] {
		case "worldmap":
			v, err := strconv.Atoi(strings.Join(f[1:], ""))
			if err != nil || v != 1 {
				return nil, fmt.Errorf("line %d: unsupported worldmap version", n)
			}
			m.Version = v
		case "zone":
			if len(f) < 4 {
				return nil, fmt.Errorf("line %d: zone <id> <kind> <name>", n)
			}
			id, err := strconv.Atoi(f[1])
			k, ok := kinds[f[2]]
			if err != nil || !ok {
				return nil, fmt.Errorf("line %d: bad zone id or kind", n)
			}
			z = &Zone{ID: id, Kind: k, Name: strings.Join(f[3:], " "), Bound: 420}
			m.Zones = append(m.Zones, z)
		case "bound":
			v, err := fl(1)
			if err != nil {
				return nil, err
			}
			cur().Bound = v
		case "box":
			v, err := nums(1, 6)
			if err != nil {
				return nil, err
			}
			cur().Boxes = append(cur().Boxes, Box{v[0], v[1], v[2], v[3], v[4], v[5]})
		case "spawn":
			v, err := nums(1, 3)
			if err != nil {
				return nil, err
			}
			cur().Spawns = append(cur().Spawns, Point{v[0], v[1], v[2]})
		case "poi":
			v, err := nums(2, 3)
			if err != nil || len(f) < 2 {
				return nil, fmt.Errorf("line %d: poi <name> x y z", n)
			}
			cur().POIs = append(cur().POIs, POI{f[1], Point{v[0], v[1], v[2]}})
		case "building":
			v, err := nums(3, 5)
			if err != nil || len(f) < 8 {
				return nil, fmt.Errorf("line %d: building <id> <label> x z w d h [tags]", n)
			}
			cur().Buildings = append(cur().Buildings, Building{f[1], f[2], v[0], v[1], v[2], v[3], v[4], f[8:]})
		case "npc":
			v, err := nums(2, 2)
			if err != nil || len(f) < 2 {
				return nil, fmt.Errorf("line %d: npc <id> x z", n)
			}
			cur().NPCs = append(cur().NPCs, NPC{f[1], v[0], v[1]})
		case "exit":
			d, err := strconv.Atoi(strings.Join(f[min(2, len(f)):], ""))
			if err != nil || len(f) < 3 {
				return nil, fmt.Errorf("line %d: exit <dir> <dest_zone>", n)
			}
			cur().Exits = append(cur().Exits, Exit{f[1], d})
		case "portal":
			v, err := nums(1, 5)
			if err != nil || len(f) < 7 {
				return nil, fmt.Errorf("line %d: portal x z r dest dx dz", n)
			}
			d, derr := strconv.Atoi(f[4])
			dz, err2 := strconv.ParseFloat(f[6], 32)
			if derr != nil || err2 != nil {
				return nil, fmt.Errorf("line %d: bad portal", n)
			}
			cur().Portals = append(cur().Portals, Portal{v[0], v[1], v[2], float32(mustF(f[5])), float32(dz), d})
		case "crystal":
			if len(f) < 13 {
				return nil, fmt.Errorf("line %d: crystal <id> x z r dest dx dz yaw cost total commit prompt", n)
			}
			v, err := nums(2, 3)
			if err != nil {
				return nil, err
			}
			w, err := nums(6, 3)
			if err != nil {
				return nil, err
			}
			ints := make([]int, 4)
			for i, idx := range []int{5, 9, 10, 11} {
				if ints[i], err = strconv.Atoi(f[idx]); err != nil {
					return nil, fmt.Errorf("line %d: bad integer %q", n, f[idx])
				}
			}
			cur().Crystals = append(cur().Crystals, Crystal{f[1], v[0], v[1], v[2], ints[0], w[0], w[1], w[2], ints[1], ints[2], ints[3], strings.Join(f[12:], " ")})
		default:
			return nil, fmt.Errorf("line %d: unknown entry %q", n, f[0])
		}
	}
	return m, sc.Err()
}

func mustF(s string) float64 { v, _ := strconv.ParseFloat(s, 32); return v }

// Validate applies the contract's rules to every zone. Portals and crystals must land in a zone this map declares.
func (m *Map) Validate() error { return m.ValidateAgainst(nil) }

// ValidateAgainst is Validate for a map that is one file of a larger world: destinations also count if listed in known.
func (m *Map) ValidateAgainst(known map[int]bool) error {
	if len(m.Zones) == 0 {
		return fmt.Errorf("no zones")
	}
	seen := map[int]bool{}
	for _, z := range m.Zones {
		if seen[z.ID] {
			return fmt.Errorf("zone %d declared twice", z.ID)
		}
		seen[z.ID] = true
		if !burrowgen.KindValid(z.Kind) {
			return fmt.Errorf("zone %d: bad kind", z.ID)
		}
		for _, s := range z.Spawns {
			if !burrowgen.WithinBound(s.X, s.Z, z.Bound) {
				return fmt.Errorf("zone %d: spawn (%g,%g) outside bound %g", z.ID, s.X, s.Z, z.Bound)
			}
		}
		for _, b := range z.Buildings {
			if !burrowgen.WithinBound(b.X, b.Z, z.Bound) {
				return fmt.Errorf("zone %d: building %s outside bound", z.ID, b.ID)
			}
		}
		for _, p := range z.Portals {
			if !burrowgen.WithinBound(p.X, p.Z, z.Bound) {
				return fmt.Errorf("zone %d: portal outside bound", z.ID)
			}
		}
	}
	for _, z := range m.Zones {
		for _, p := range z.Portals {
			if !seen[p.Dest] && !known[p.Dest] {
				return fmt.Errorf("zone %d: portal to unknown zone %d", z.ID, p.Dest)
			}
		}
		for _, c := range z.Crystals {
			if !seen[c.Dest] && !known[c.Dest] {
				return fmt.Errorf("zone %d: crystal %s to unknown zone %d", z.ID, c.ID, c.Dest)
			}
			if !burrowgen.WithinBound(c.X, c.Z, z.Bound) || c.CommitMs > c.TotalMs {
				return fmt.Errorf("zone %d: crystal %s out of bound or commit after total", z.ID, c.ID)
			}
		}
	}
	return nil
}

// Town returns the zone a click/position at (x,z) is standing in a building of, or "".
func (z *Zone) BuildingAt(x, zz float32) string {
	for _, b := range z.Buildings {
		if burrowgen.PointInFootprint(x, zz, b.X, b.Z, b.W, b.D) {
			return b.ID
		}
	}
	return ""
}
