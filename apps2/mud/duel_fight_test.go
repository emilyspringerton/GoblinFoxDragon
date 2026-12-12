package main

import (
	"testing"
	"time"

	"dragonsnshit/server/duel"
	"dragonsnshit/server/mob"
)

// TestDuelFightEndsOnHPWithoutTouchingMobs: once a duel is accepted, the two duelists' auto-attack
// is at each other, so the duel ends on HP -- with nobody targeting a mob, and with no mob hurt.
// (Before the fix the duel swing was a mob swing: two players alone never hit each other.)
func TestDuelFightEndsOnHPWithoutTouchingMobs(t *testing.T) {
	withTrainingMode(t)
	oldGW := gw
	t.Cleanup(func() { gw = oldGW })
	gw = initWorld()
	withFastForward(t, time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	for _, id := range []string{"duel-a", "duel-b"} {
		if _, err := runHeadlessCommand(id, ""); err != nil {
			t.Fatal(err)
		}
	}
	gw.mu.Lock()
	a, b := gw.players["headless:duel-a"], gw.players["headless:duel-b"]
	b.pos = mob.Pos{X: a.pos.X + 20, Y: a.pos.Y, Z: a.pos.Z} // out of reach: the duelist closes in
	mobHP := map[string]int{}
	for _, id := range gw.mobRegs[a.zoneID].All() {
		m, _ := gw.mobRegs[a.zoneID].Get(id)
		mobHP[id] = m.HP
	}
	gw.mu.Unlock()

	if _, err := runHeadlessCommand("duel-a", "duel "+b.name); err != nil {
		t.Fatal(err)
	}
	if _, err := runHeadlessCommand("duel-b", "duel-accept"); err != nil {
		t.Fatal(err)
	}
	gw.mu.Lock()
	st := gw.duelMgr.ActiveDuel(a.slot)
	gw.mu.Unlock()
	if st == nil {
		t.Fatalf("duel did not start")
	}
	for i := 0; i < 600 && st.Phase != duel.PhaseDone; i++ {
		gameStep()
	}
	if st.Phase != duel.PhaseDone || st.Winner == "" || st.EndReason == "" {
		t.Fatalf("duel did not end on HP: %+v (a %d/%d, b %d/%d)", st, a.hp, a.maxHP, b.hp, b.maxHP)
	}
	if a.hp < 1 || b.hp < 1 {
		t.Fatalf("a duel is non-lethal: a %d b %d", a.hp, b.hp)
	}
	gw.mu.Lock()
	defer gw.mu.Unlock()
	for id, hp := range mobHP {
		if m, ok := gw.mobRegs[a.zoneID].Get(id); ok && m.HP < hp {
			t.Errorf("mob %s was hurt by a duel (%d -> %d)", id, hp, m.HP)
		}
	}
}
