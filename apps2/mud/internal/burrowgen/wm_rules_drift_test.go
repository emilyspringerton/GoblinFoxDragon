package burrowgen

import (
	"os"
	"os/exec"
	"testing"
)

// The WORLDMAP contract's rules (PARENA/stdlib/worldmap/wm_rules.prn) are vendored here as generated Go. If a
// sibling PARENA checkout and a burrow binary are on hand, regenerate and require the committed file to match, so
// the server can never quietly run rules the client (compiled from the same source) no longer has.
func TestWmRulesGeneratedFileIsCurrent(t *testing.T) {
	src := "../../../../../PARENA/stdlib/worldmap/wm_rules.prn"
	if _, err := os.Stat(src); err != nil {
		t.Skip("no sibling PARENA checkout")
	}
	bin, err := exec.LookPath("burrow")
	if err != nil {
		t.Skip("no burrow on PATH")
	}
	out := t.TempDir() + "/wm.go"
	if b, err := exec.Command(bin, "build", src, "-o", out).CombinedOutput(); err != nil {
		t.Fatalf("burrow build: %v\n%s", err, b)
	}
	want, _ := os.ReadFile(out)
	have, _ := os.ReadFile("wm_rules_gen.go")
	if string(want) != string(have) {
		t.Fatalf("wm_rules_gen.go is stale: re-run `burrow build PARENA/stdlib/worldmap/wm_rules.prn -o apps2/mud/internal/burrowgen/wm_rules_gen.go`")
	}
}

func TestWmRulesContract(t *testing.T) {
	if !JobChangeAllowed(1, false) || JobChangeAllowed(1, true) || JobChangeAllowed(2, false) {
		t.Fatal("job gate")
	}
	if TravelDelayMs() != 742 || TravelFailMax() != 4 || !TravelRollFails(4) || TravelRollFails(5) {
		t.Fatal("travel gate")
	}
}
