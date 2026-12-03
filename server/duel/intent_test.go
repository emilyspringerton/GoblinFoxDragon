package duel

import (
	"errors"
	"testing"
	"time"
)

func sameDuelShape(a, b *State) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Challenger == b.Challenger &&
		a.Defender == b.Defender &&
		a.Phase == b.Phase &&
		a.Winner == b.Winner &&
		a.Loser == b.Loser &&
		a.EndReason == b.EndReason
}

func TestIntentChallengeMatchesLegacyChallenge(t *testing.T) {
	n := time.Unix(8000, 0)
	legacy := NewManager()
	intents := NewManager()

	if err := legacy.Challenge("alice", "bob", n); err != nil {
		t.Fatalf("legacy challenge: %v", err)
	}
	res := intents.ApplyIntent(Intent{Type: IntentChallenge, Actor: "alice", Target: "bob"}, n)
	if !res.Accepted {
		t.Fatalf("intent challenge rejected: %v", res.Err)
	}
	if !sameDuelShape(legacy.PendingFor("bob"), intents.PendingFor("bob")) {
		t.Fatalf("text and intent produced different pending duels: %+v vs %+v",
			legacy.PendingFor("bob"), intents.PendingFor("bob"))
	}
}

func TestIntentAcceptAndForfeitMatchLegacy(t *testing.T) {
	n := time.Unix(9000, 0)
	legacy := NewManager()
	intents := NewManager()

	_ = legacy.Challenge("alice", "bob", n)
	_ = intents.ApplyIntent(Intent{Type: IntentChallenge, Actor: "alice", Target: "bob"}, n)

	ls, lerr := legacy.Accept("bob", n.Add(time.Second))
	ir := intents.ApplyIntent(Intent{Type: IntentAccept, Actor: "bob"}, n.Add(time.Second))
	if lerr != nil || !ir.Accepted {
		t.Fatalf("accept mismatch: legacy %v, intent %v", lerr, ir.Err)
	}
	if !sameDuelShape(ls, ir.State) {
		t.Fatalf("text and intent produced different active duels: %+v vs %+v", ls, ir.State)
	}

	ls, lerr = legacy.Forfeit("alice", n.Add(2*time.Second))
	ir = intents.ApplyIntent(Intent{Type: IntentForfeit, Actor: "alice"}, n.Add(2*time.Second))
	if lerr != nil || !ir.Accepted {
		t.Fatalf("forfeit mismatch: legacy %v, intent %v", lerr, ir.Err)
	}
	if !sameDuelShape(ls, ir.State) {
		t.Fatalf("text and intent produced different finished duels: %+v vs %+v", ls, ir.State)
	}
	if ir.OutcomeFor("alice") != OutcomeForfeit || ir.OutcomeFor("bob") != OutcomeWon {
		t.Fatalf("wrong terminal outcomes: alice=%q bob=%q", ir.OutcomeFor("alice"), ir.OutcomeFor("bob"))
	}
}

func TestIntentDuplicateChallengeIsRejectedWithoutMutation(t *testing.T) {
	n := time.Unix(10000, 0)
	m := NewManager()
	first := m.ApplyIntent(Intent{Type: IntentChallenge, Actor: "alice", Target: "bob"}, n)
	if !first.Accepted {
		t.Fatalf("first challenge: %v", first.Err)
	}
	before := *m.PendingFor("bob")

	dup := m.ApplyIntent(Intent{Type: IntentChallenge, Actor: "alice", Target: "bob"}, n.Add(time.Second))
	if dup.Accepted || dup.RejectReason != ReasonAlreadyDueling {
		t.Fatalf("duplicate challenge should reject as already_dueling, got %+v", dup)
	}
	if !sameDuelShape(&before, m.PendingFor("bob")) {
		t.Fatal("rejected duplicate challenge mutated the pending duel")
	}
}

func TestIntentUnauthorizedActorsAreRejected(t *testing.T) {
	n := time.Unix(11000, 0)
	m := NewManager()
	_ = m.ApplyIntent(Intent{Type: IntentChallenge, Actor: "alice", Target: "bob"}, n)

	// A third party cannot accept a challenge addressed to bob.
	res := m.ApplyIntent(Intent{Type: IntentAccept, Actor: "charlie"}, n.Add(time.Second))
	if res.Accepted || res.RejectReason != ReasonNoPendingDuel {
		t.Fatalf("third-party accept should be rejected, got %+v", res)
	}

	// Nor forfeit somebody else's duel.
	res = m.ApplyIntent(Intent{Type: IntentForfeit, Actor: "charlie"}, n.Add(time.Second))
	if res.Accepted || res.RejectReason != ReasonNotInDuel {
		t.Fatalf("third-party forfeit should be rejected, got %+v", res)
	}
}

func TestIntentDuelRefMustMatch(t *testing.T) {
	n := time.Unix(12000, 0)
	m := NewManager()
	_ = m.ApplyIntent(Intent{Type: IntentChallenge, Actor: "alice", Target: "bob"}, n)

	res := m.ApplyIntent(Intent{Type: IntentAccept, Actor: "bob", DuelRef: "charlie"}, n.Add(time.Second))
	if res.Accepted || res.RejectReason != ReasonWrongDuel {
		t.Fatalf("mismatched duel ref should reject, got %+v", res)
	}
	if m.PendingFor("bob") == nil {
		t.Fatal("a rejected duel ref must not consume the challenge")
	}

	res = m.ApplyIntent(Intent{Type: IntentAccept, Actor: "bob", DuelRef: "alice"}, n.Add(time.Second))
	if !res.Accepted {
		t.Fatalf("matching duel ref should accept, got %v", res.Err)
	}
}

func TestIntentMissingFieldsAreRejected(t *testing.T) {
	n := time.Unix(13000, 0)
	m := NewManager()

	res := m.ApplyIntent(Intent{Type: IntentChallenge, Target: "bob"}, n)
	if res.Accepted || res.RejectReason != ReasonMissingActor {
		t.Fatalf("missing actor: %+v", res)
	}
	res = m.ApplyIntent(Intent{Type: IntentChallenge, Actor: "alice"}, n)
	if res.Accepted || res.RejectReason != ReasonMissingTarget {
		t.Fatalf("missing target: %+v", res)
	}
	res = m.ApplyIntent(Intent{Type: IntentType("DANCE"), Actor: "alice"}, n)
	if res.Accepted || res.RejectReason != ReasonUnknownAction {
		t.Fatalf("unknown action: %+v", res)
	}
}

func TestIntentErrorsRemainErrorsIsCompatible(t *testing.T) {
	n := time.Unix(14000, 0)
	m := NewManager()
	res := m.ApplyIntent(Intent{Type: IntentAccept, Actor: "bob"}, n)
	if !errors.Is(res.Err, ErrNoPendingDuel) {
		t.Fatalf("intent error should unwrap to ErrNoPendingDuel, got %v", res.Err)
	}
}
