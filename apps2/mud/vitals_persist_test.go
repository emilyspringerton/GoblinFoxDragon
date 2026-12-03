package main

import (
	"path/filepath"
	"testing"
)

// The founder-reported bug, 2026-12-03: refreshing the page (a fresh telnet/guest connection)
// put the hero back on a level-1 warrior's HP with no MP. These cover both halves of the fix --
// the saved pools coming back, and an unsaved character never inheriting the login defaults.
func TestVitalsSurviveLogoutAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vitals.json")
	if !newVitalsStore(path).save("char-1", charVitals{HP: 123, MP: 45}) {
		t.Fatal("save should have written the store")
	}
	s2 := newVitalsStore(path) // simulated server restart / next login
	p := &player{maxHP: 500, maxMP: 200}
	s2.restore(p, "char-1")

	if p.hp != 123 || p.mp != 45 {
		t.Fatalf("restored %d/%d, want 123/45", p.hp, p.mp)
	}
	if p.syncedHP != 123 || p.syncedMP != 45 {
		t.Errorf("sync baseline %d/%d, want the restored 123/45 (first tick must not rewrite)", p.syncedHP, p.syncedMP)
	}
	if other, ok := s2.load("char-2"); ok {
		t.Errorf("vitals leaked between characters: %+v", other)
	}
}

func TestVitalsRestoreClampsToTheRealMaximum(t *testing.T) {
	s := newVitalsStore(filepath.Join(t.TempDir(), "vitals.json"))
	s.save("char-1", charVitals{HP: 9000, MP: 9000}) // saved on a bigger pool, then a job/gear change
	p := &player{maxHP: 500, maxMP: 100}
	s.restore(p, "char-1")

	if p.hp != 500 || p.mp != 100 {
		t.Fatalf("restored %d/%d, want the clamp 500/100", p.hp, p.mp)
	}
}

func TestVitalsRestoreNeverLeavesAKOdCharacterAtZero(t *testing.T) {
	s := newVitalsStore(filepath.Join(t.TempDir(), "vitals.json"))
	s.save("char-1", charVitals{HP: 0, MP: 0}) // logged out knocked out
	p := &player{maxHP: 500, maxMP: 200}
	s.restore(p, "char-1")

	if p.hp != 1 {
		t.Errorf("a KO'd save restored to %d HP, want 1 (alive, not stuck at zero)", p.hp)
	}
	if p.mp != 0 {
		t.Errorf("MP restored to %d, want 0", p.mp)
	}
}

func TestVitalsUnsavedCharacterComesBackWhole(t *testing.T) {
	// Exactly how handleConn builds a returning character before the real job loads: a level-1
	// warrior's 60 HP and 0 MP, then applyJobStats raises the max to the real job/level.
	p := &player{hp: 60, maxHP: 640, mp: 0, maxMP: 210}
	newVitalsStore(filepath.Join(t.TempDir(), "vitals.json")).restore(p, "char-never-saved")

	if p.hp != 640 || p.mp != 210 {
		t.Fatalf("unsaved character restored %d/%d, want a whole 640/210", p.hp, p.mp)
	}
}

func TestSyncCharVitalsPersistsOnlyBoundCharacterChanges(t *testing.T) {
	oldGW, oldStore := gw, mudVitalsStore
	mudVitalsStore = newVitalsStore(filepath.Join(t.TempDir(), "vitals.json"))
	gw = &world{charIDBySlot: map[string]string{"s1": "char-1"}}
	t.Cleanup(func() { gw, mudVitalsStore = oldGW, oldStore })

	p := &player{slot: "s1", maxHP: 500, maxMP: 200}
	mudVitalsStore.restore(p, "char-1") // nothing saved: whole, with the baseline set
	p.hp = 300
	syncCharVitals(p)

	got, ok := mudVitalsStore.load("char-1")
	if !ok || got.HP != 300 || got.MP != 200 {
		t.Fatalf("saved %+v (ok=%v), want 300/200", got, ok)
	}

	// No change: the tick must not keep rewriting the file (the delta check).
	if mudVitalsStore.savePlayer("char-1", &player{hp: 17, mp: 3}) != true {
		t.Fatal("control write failed")
	}
	syncCharVitals(p) // p is still 300/200 and its baseline matches, so this is a no-op
	if got, _ := mudVitalsStore.load("char-1"); got.HP != 17 {
		t.Errorf("an unchanged tick overwrote the store: %+v", got)
	}

	// A guest (no character_id) must never write anything.
	guest := &player{slot: "guest", hp: 1, maxHP: 5}
	syncCharVitals(guest)
	if _, ok := mudVitalsStore.load(""); ok {
		t.Error("a guest slot was persisted")
	}
}
