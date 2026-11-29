package burrowgen

import (
	"os"
	"os/exec"
	"testing"
)

// The terrain rules (PARENA/stdlib/worldmap/wm_terrain.prn: materials, biome strata, dig / blast / mine) are vendored as generated
// Go. The server decides every terrain change with these; clients compile the same file, so both must stay on one version.
func TestWmTerrainGeneratedFileIsCurrent(t *testing.T) {
	src := "../../../../../PARENA/stdlib/worldmap/wm_terrain.prn"
	if _, err := os.Stat(src); err != nil {
		t.Skip("no sibling PARENA checkout")
	}
	bin, err := exec.LookPath("burrow")
	if err != nil {
		t.Skip("no burrow on PATH")
	}
	out := t.TempDir() + "/wt.go"
	if b, err := exec.Command(bin, "build", src, "-o", out).CombinedOutput(); err != nil {
		t.Fatalf("burrow build: %v\n%s", err, b)
	}
	want, _ := os.ReadFile(out)
	have, _ := os.ReadFile("wm_terrain_gen.go")
	if string(want) != string(have) {
		t.Fatalf("wm_terrain_gen.go is stale: re-run `burrow build PARENA/stdlib/worldmap/wm_terrain.prn -o apps2/mud/internal/burrowgen/wm_terrain_gen.go`")
	}
}

// Hand-worked from data/{materials,biomes,zones}.tsv and the rules' own arithmetic.
func TestWmTerrainContract(t *testing.T) {
	zones := map[int32]int32{0: 1, 1: 3, 2: 13, 3: 2, 4: 11, 21: 4, 27: 13, 29: 12, 32: 14, 204: 0, 250: 13, 422: 13, 99: 255}
	for z, b := range zones {
		if got := WtZoneBiome(z); got != b {
			t.Errorf("zone %d: biome %d, want %d", z, got, b)
		}
	}
	strata := [][3]int32{{1, 0, 1}, {1, 1, 2}, {1, 3, 2}, {1, 4, 6}, {1, 8, 7}, {1, -1, 0}, {2, 0, 9}, {2, 1, 9}, {2, 2, 8}, {2, 5, 4}, {14, 3, 21}}
	for _, c := range strata {
		if got := WtStrata(c[0], c[1]); got != c[2] {
			t.Errorf("strata(biome %d, depth %d) = %d, want %d", c[0], c[1], got, c[2])
		}
	}
	if WtCellMaterial(1, 5, 2, 99) != 13 || WtCellMaterial(1, 5, 3, 0) != 14 || WtCellMaterial(1, 5, 3, 1) != 6 || WtCellMaterial(1, 1, 0, 0) != 2 {
		t.Error("meadow ore veins: coal 3%, copper 1%, only in deep cells")
	}
	dig := [][3]int32{{0, 2, 3}, {0, 6, 0}, {1, 2, 1}, {2, 6, 3}, {2, 2, 2}, {1, 6, 10}, {3, 16, 3}, {2, 7, 0}, {3, 7, 0}}
	for _, c := range dig {
		if got := WtDigHits(c[0], c[1]); got != c[2] {
			t.Errorf("dig hits (tool %d, material %d) = %d, want %d", c[0], c[1], got, c[2])
		}
	}
	if !WtBlastBreaks(14, 0, 6) || !WtBlastBreaks(14, 4, 6) || WtBlastBreaks(14, 5, 6) || !WtBlastBreaks(14, 6, 2) || WtBlastBreaks(14, 7, 2) {
		t.Error("dynamite (14): stone to 4 cells, dirt to 6")
	}
	if WtBlastBreaks(14, 0, 7) || !WtBlastBreaks(6, 0, 6) || WtBlastBreaks(6, 1, 6) || WtBlastRadius(14) != 7 {
		t.Error("bedrock never breaks; a grenade cracks stone only at its centre")
	}
	if WtMineXp(15) != 28 || WtMineXp(6) != 10 || WtColor(1) != 96<<16|142<<8|64 || WtMaterialCount() != 22 || WtBiomeCount() != 15 {
		t.Error("xp / colour / counts")
	}
	if !WtSlides(3, 2) || WtSlides(3, 1) || WtSlides(6, 5) {
		t.Error("sand slides off a 2-cell step, stone never")
	}
}
