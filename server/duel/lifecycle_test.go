package duel

import (
	"errors"
	"testing"
	"time"
)

// The tests in duel_test.go already cover the pre-existing surface. These cover
// the explicit lifecycle/outcome contract layered on top of it.

func TestLifecycleIdleToPendingToActiveToDone(t *testing.T) {
	n := time.Unix(1000, 0)
	m := NewManager()

	if err := m.Challenge("alice", "bob", n); err != nil {
		t.Fatalf("challenge: %v", err)
	}
	st := m.PendingFor("bob")
	if st == nil || st.Phase != PhasePending {
		t.Fatalf("expected Pending, got %+v", st)
	}
	if got := st.OutcomeFor("alice"); got != OutcomeNone {
		t.Fatalf("pending duel must have no outcome, got %q", got)
	}

	st, err := m.Accept("bob", n.Add(time.Second))
	if err != nil {
		t.Fatalf("accept: %v", err)
	}
	if st.Phase != PhaseActive {
		t.Fatalf("expected Active, got %s", st.Phase)
	}

	st, err = m.Forfeit("alice", n.Add(2*time.Second))
	if err != nil {
		t.Fatalf("forfeit: %v", err)
	}
	if st.Phase != PhaseDone || st.EndReason != EndReasonForfeit {
		t.Fatalf("expected Done/forfeit, got %s/%s", st.Phase, st.EndReason)
	}
	if st.OutcomeFor("alice") != OutcomeForfeit {
		t.Fatalf("alice should have FORFEIT, got %q", st.OutcomeFor("alice"))
	}
	if st.OutcomeFor("bob") != OutcomeWon {
		t.Fatalf("bob should have WON, got %q", st.OutcomeFor("bob"))
	}
	if st.OutcomeFor("charlie") != OutcomeNone {
		t.Fatalf("non-participant must have no outcome, got %q", st.OutcomeFor("charlie"))
	}
}

func TestLifecycleHPOutcomesArePerActor(t *testing.T) {
	n := time.Unix(2000, 0)
	m := NewManager()
	if err := m.Challenge("alice", "bob", n); err != nil {
		t.Fatal(err)
	}
	st, err := m.Accept("bob", n.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	m.ReportHP(st, 50, 0) // bob dies, alice wins

	if st.EndReason != EndReasonHP {
		t.Fatalf("expected hp end reason, got %q", st.EndReason)
	}
	if st.OutcomeFor("alice") != OutcomeWon {
		t.Fatalf("alice should have WON, got %q", st.OutcomeFor("alice"))
	}
	if st.OutcomeFor("bob") != OutcomeLost {
		t.Fatalf("bob should have LOST, got %q", st.OutcomeFor("bob"))
	}
}

func TestLifecycleExpiryIsCancelled(t *testing.T) {
	n := time.Unix(3000, 0)
	m := NewManager()
	if err := m.Challenge("alice", "bob", n); err != nil {
		t.Fatal(err)
	}
	expired := m.ExpirePending(n.Add(ChallengeTimeout + time.Millisecond))
	if len(expired) != 1 || expired[0] != "alice" {
		t.Fatalf("expected alice to expire, got %v", expired)
	}
	if m.PendingFor("bob") != nil {
		t.Fatal("pending challenge should be gone")
	}

	// The state is gone from the indexes, but a reference obtained before expiry
	// must still read as CANCELLED rather than a stale Pending.
	st := &State{Challenger: "alice", Defender: "bob", Phase: PhasePending, IssuedAt: n}
	_, _ = m.transition(st, transitionInput{transition: TransitionExpire, actor: SystemActor, now: n.Add(ChallengeTimeout + time.Second)})
	if st.OutcomeFor("alice") != OutcomeCancelled || st.OutcomeFor("bob") != OutcomeCancelled {
		t.Fatalf("expired duel should be CANCELLED for both, got %q/%q", st.OutcomeFor("alice"), st.OutcomeFor("bob"))
	}
}

func TestLifecycleAcceptAfterTimeoutRejectsWithReason(t *testing.T) {
	n := time.Unix(4000, 0)
	m := NewManager()
	if err := m.Challenge("alice", "bob", n); err != nil {
		t.Fatal(err)
	}
	_, err := m.Accept("bob", n.Add(ChallengeTimeout+time.Second))
	if !errors.Is(err, ErrChallengeExpired) {
		t.Fatalf("expected ErrChallengeExpired, got %v", err)
	}
	var rej *RejectionError
	if !errors.As(err, &rej) || rej.Reason != ReasonExpired || rej.Transition != TransitionAccept {
		t.Fatalf("expected typed ReasonExpired rejection, got %+v", rej)
	}
}

func TestLifecycleInvalidTransitionsReturnReasons(t *testing.T) {
	n := time.Unix(5000, 0)
	m := NewManager()

	// Accept with no challenge at all.
	_, err := m.Accept("bob", n)
	var rej *RejectionError
	if !errors.As(err, &rej) || rej.Reason != ReasonNoPendingDuel {
		t.Fatalf("expected no_pending_duel, got %v (%+v)", err, rej)
	}

	// Forfeit with no duel at all.
	_, err = m.Forfeit("alice", n)
	if !errors.As(err, &rej) || rej.Reason != ReasonNotInDuel {
		t.Fatalf("expected not_in_duel, got %v (%+v)", err, rej)
	}

	// Accept from the challenger is not the defender's edge.
	if err := m.Challenge("alice", "bob", n); err != nil {
		t.Fatal(err)
	}
	_, err = m.Accept("alice", n.Add(time.Second))
	if !errors.As(err, &rej) || rej.Reason != ReasonNoPendingDuel {
		t.Fatalf("challenger must not accept, got %v (%+v)", err, rej)
	}
}

func TestLifecycleFinishedDuelRejectsFurtherEdges(t *testing.T) {
	n := time.Unix(6000, 0)
	m := NewManager()
	if err := m.Challenge("alice", "bob", n); err != nil {
		t.Fatal(err)
	}
	st, err := m.Accept("bob", n.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Forfeit("alice", n.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}

	if _, err := m.transition(st, transitionInput{transition: TransitionForfeit, actor: "bob", now: n.Add(3 * time.Second)}); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("expected ErrInvalidTransition after Done, got %v", err)
	}
	if _, err := m.transition(st, transitionInput{transition: TransitionAccept, actor: "bob", now: n.Add(3 * time.Second)}); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("expected ErrInvalidTransition after Done, got %v", err)
	}
	if st.OutcomeFor("alice") != OutcomeForfeit {
		t.Fatalf("terminal outcome must not change, got %q", st.OutcomeFor("alice"))
	}
}

func TestLifecycleChallengeCannotStartWhenAlreadyDueling(t *testing.T) {
	n := time.Unix(7000, 0)
	m := NewManager()
	if err := m.Challenge("alice", "bob", n); err != nil {
		t.Fatal(err)
	}
	err := m.Challenge("alice", "charlie", n)
	var rej *RejectionError
	if !errors.As(err, &rej) || rej.Reason != ReasonAlreadyDueling {
		t.Fatalf("expected already_dueling, got %v (%+v)", err, rej)
	}
}

func TestTransitionTableOnlyDeclaresLegalEdges(t *testing.T) {
	legal := map[[2]string]bool{
		{string(PhaseIdle), string(TransitionChallenge)}:  true,
		{string(PhasePending), string(TransitionAccept)}:  true,
		{string(PhasePending), string(TransitionForfeit)}: true,
		{string(PhasePending), string(TransitionExpire)}:  true,
		{string(PhaseActive), string(TransitionForfeit)}:  true,
		{string(PhaseActive), string(TransitionHP)}:       true,
	}
	if len(transitionTable) != len(legal) {
		t.Fatalf("transition table has %d rules, expected %d", len(transitionTable), len(legal))
	}
	for _, r := range transitionTable {
		if !legal[[2]string{string(r.from), string(r.on)}] {
			t.Fatalf("unexpected transition rule %s --%s--> %s", r.from, r.on, r.to)
		}
	}
}
