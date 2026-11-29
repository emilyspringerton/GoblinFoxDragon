package burrowgen

import (
	"os"
	"os/exec"
	"testing"
)

// The mob-sync rules (PARENA/stdlib/worldmap/wm_mobsync.prn) are vendored as generated Go: SURVIVAL compiles the same file,
// so the server and the client must agree on the scale, the zone square and the speed rule.
func TestWmMobsyncGeneratedFileIsCurrent(t *testing.T) {
	src := "../../../../../PARENA/stdlib/worldmap/wm_mobsync.prn"
	if _, err := os.Stat(src); err != nil {
		t.Skip("no sibling PARENA checkout")
	}
	bin, err := exec.LookPath("burrow")
	if err != nil {
		t.Skip("no burrow on PATH")
	}
	out := t.TempDir() + "/ms.go"
	if b, err := exec.Command(bin, "build", src, "-o", out).CombinedOutput(); err != nil {
		t.Fatalf("burrow build: %v\n%s", err, b)
	}
	want, _ := os.ReadFile(out)
	have, _ := os.ReadFile("wm_mobsync_gen.go")
	if string(want) != string(have) {
		t.Fatalf("wm_mobsync_gen.go is stale: re-run `burrow build PARENA/stdlib/worldmap/wm_mobsync.prn -o apps2/mud/internal/burrowgen/wm_mobsync_gen.go`")
	}
}

func TestWmMobsyncContract(t *testing.T) {
	if MsToSv(10) != 100 || MsToGfd(100) != 10 || MsClamp(50) != 40 || MsClamp(-50) != -40 {
		t.Fatal("scale / square")
	}
	if MsMaxStep(0.5) != 8 || MsMaxStep(9) != 20 || !MsStepOk(6, 0, 0.5) || MsStepOk(9, 0, 0.5) {
		t.Fatal("speed rule")
	}
}
