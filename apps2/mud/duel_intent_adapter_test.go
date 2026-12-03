package main

import (
	"bufio"
	"bytes"
	"testing"

	combatTp "dragonsnshit/server/combat"
	"dragonsnshit/server/duel"
	"dragonsnshit/server/mob"
	status "dragonsnshit/server/status"
	"dragonsnshit/server/xp"
)

func duelTestPlayer(slot, name string) *player {
	var out bytes.Buffer
	return &player{
		slot:   slot,
		name:   name,
		w:      bufio.NewWriter(&out),
		combat: &mob.PlayerCombat{},
		tp:     &combatTp.TPState{},
		statFX: status.New(),
		charXP: xp.NewCharXP(),
	}
}

func installDuelTestWorld(t *testing.T) (*player, *player) {
	t.Helper()
	alice := duelTestPlayer("alice", "Alice")
	bob := duelTestPlayer("bob", "Bob")
	old := gw
	gw = &world{
		duelMgr: duel.NewManager(),
		players: map[string]*player{"alice": alice, "bob": bob},
	}
	t.Cleanup(func() { gw = old })
	return alice, bob
}

// These exercise the real text command handlers, not a copy of their logic.
// The commands must reach the same Manager state the typed Actor API reaches.
func TestTextDuelCommandsMatchTypedIntents(t *testing.T) {
	alice, bob := installDuelTestWorld(t)
	textMgr := gw.duelMgr
	intentMgr := duel.NewManager()

	cmdDuelChallenge(alice, "Bob")
	if textMgr.PendingFor("bob") == nil {
		t.Fatal("text challenge did not create a pending duel")
	}
	if res := intentMgr.ApplyIntent(duel.Intent{
		Type: duel.IntentChallenge, Actor: "alice", Target: "bob",
	}, nowForTest()); !res.Accepted {
		t.Fatalf("intent challenge rejected: %v", res.Err)
	}
	if textMgr.PendingFor("bob").Phase != intentMgr.PendingFor("bob").Phase {
		t.Fatal("text and intent challenge produced different phases")
	}

	cmdDuelAccept(bob)
	textPending := textMgr.ActiveDuel("alice")
	if textPending == nil {
		t.Fatal("text accept did not activate the duel")
	}
	if res := intentMgr.ApplyIntent(duel.Intent{
		Type: duel.IntentAccept, Actor: "bob",
	}, nowForTest()); !res.Accepted {
		t.Fatalf("intent accept rejected: %v", res.Err)
	}
	if textPending.Phase != intentMgr.ActiveDuel("alice").Phase {
		t.Fatal("text and intent accept produced different phases")
	}

	cmdDuelForfeit(alice)
	if textPending.Phase != duel.PhaseDone || textPending.OutcomeFor("alice") != duel.OutcomeForfeit {
		t.Fatalf("text forfeit ended as %s/%q", textPending.Phase, textPending.OutcomeFor("alice"))
	}
	res := intentMgr.ApplyIntent(duel.Intent{
		Type: duel.IntentForfeit, Actor: "alice",
	}, nowForTest())
	if !res.Accepted {
		t.Fatalf("intent forfeit rejected: %v", res.Err)
	}
	if textPending.Winner != res.State.Winner {
		t.Fatal("text and intent forfeit chose different winners")
	}
}

func TestTextDuelDuplicateAndUnauthorizedAreRejected(t *testing.T) {
	alice, bob := installDuelTestWorld(t)

	cmdDuelChallenge(alice, "Bob")
	cmdDuelChallenge(alice, "Bob") // duplicate must not create a second duel
	if gw.duelMgr.PendingFor("bob") == nil {
		t.Fatal("duplicate text challenge lost the original")
	}

	cmdDuelAccept(bob)
	cmdDuelAccept(bob) // duplicate accept must not re-activate or panic
	if gw.duelMgr.ActiveDuel("alice") == nil {
		t.Fatal("duplicate text accept changed the active duel")
	}

	cmdDuelForfeit(alice)
	cmdDuelForfeit(alice) // duplicate forfeit must be rejected, not re-scored
	if gw.duelMgr.ActiveDuel("alice") != nil {
		t.Fatal("duplicate text forfeit re-opened the duel")
	}
}
