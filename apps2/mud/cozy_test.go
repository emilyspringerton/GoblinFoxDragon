package main

import (
	"dragonsnshit/server/homepoint"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func installCozyWorld(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	installLadderWorld(t, filepath.Join(dir, "mud-duels.json"))
	old := mudCozyStore
	t.Cleanup(func() { mudCozyStore = old })
	path := filepath.Join(dir, "mud-cozy.json")
	mudCozyStore = newCozyStore(path)
	return path
}

func cozyPlayer(slot, charID string) ladderPlayer {
	lp := ladderTestPlayer(slot, "Hazel")
	lp.zoneID = 1
	lp.homePoint = homepoint.NewState(0)
	join(lp, charID)
	return lp
}

func TestHug_GatesAndCooldown(t *testing.T) {
	installCozyWorld(t)
	lp := cozyPlayer("h1", "char-hazel")

	lp.zoneID = townZoneID
	cmdHug(lp.player, []string{"oak"})
	if lp.cozy.trees != 0 || !strings.Contains(drain(lp), "no wild trees in town") {
		t.Fatal("town must refuse")
	}
	lp.zoneID = 1

	lp.homePoint.IsKO = true
	cmdHug(lp.player, []string{"oak"})
	lp.homePoint.IsKO = false
	lp.combat.TargetMobID = "mob-1"
	cmdHug(lp.player, []string{"oak"})
	lp.combat.TargetMobID = ""
	cmdHug(lp.player, nil)
	cmdHug(lp.player, []string{"bush"})
	if lp.cozy.trees != 0 {
		t.Fatalf("KO, combat, no tree and a bush must all refuse: %d\n%s", lp.cozy.trees, drain(lp))
	}
	if out := drain(lp); !strings.Contains(out, "Hug which tree?") {
		t.Fatalf("a bare hug names the kinds: %q", out)
	}

	cmdHug(lp.player, []string{"Oak"})
	if out := drain(lp); lp.cozy.trees != 1 || !strings.Contains(out, "oak") || !strings.Contains(out, "first tree") {
		t.Fatalf("the first hug counts at once: %d %q", lp.cozy.trees, out)
	}
	ladderClock.Advance(7 * time.Second)
	cmdHug(lp.player, []string{"pine"})
	if out := drain(lp); lp.cozy.trees != 1 || !strings.Contains(out, "settling") {
		t.Fatalf("a second hug inside 8 s is refused: %d %q", lp.cozy.trees, out)
	}
	ladderClock.Advance(time.Second)
	cmdHug(lp.player, []string{"pine"})
	if out := drain(lp); lp.cozy.trees != 2 || !strings.Contains(out, "hugged 2 trees") {
		t.Fatalf("after 8 s it counts: %d %q", lp.cozy.trees, out)
	}
}

func TestHug_TheCountSurvivesARestartAndGuestsAreNotSaved(t *testing.T) {
	path := installCozyWorld(t)
	lp := cozyPlayer("h1", "char-hazel")
	for i := 0; i < 3; i++ {
		cmdHug(lp.player, []string{"birch"})
		ladderClock.Advance(9 * time.Second)
	}
	guest := cozyPlayer("g1", "")
	cmdHug(guest.player, []string{"oak"})
	if guest.cozy.trees != 1 {
		t.Fatal("a guest can hug")
	}

	mudCozyStore = newCozyStore(path) // the server restarts
	back := cozyPlayer("h2", "char-hazel")
	restoreCozy(back.player, "char-hazel")
	if back.cozy.trees != 3 {
		t.Fatalf("restored %d trees, want 3", back.cozy.trees)
	}
	if len(mudCozyStore.data) != 1 {
		t.Fatalf("only the character is saved, not the guest: %v", mudCozyStore.data)
	}
	cmdStatus(back.player)
	if !strings.Contains(drain(back), "Trees hugged: 3") {
		t.Fatal("status shows the count")
	}
}

// The answers rotate through the rule's six lines, and later hugs in a day are quieter.
func TestHug_Lines(t *testing.T) {
	seen := map[string]bool{}
	for n := 1; n <= 6; n++ {
		seen[cozyHugLine(druOak, n, 0)] = true
	}
	if len(seen) != 6 {
		t.Fatalf("six hugs, six answers: %d", len(seen))
	}
	if strings.Contains(cozyHugLine(druOak, 1, 2), "quieter") || !strings.Contains(cozyHugLine(druOak, 1, 3), "quieter") {
		t.Fatal("the fourth hug of a day (diminish 350) is the first quieter one")
	}
}
