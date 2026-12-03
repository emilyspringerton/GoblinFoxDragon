package duel

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestPARENADuelProtocolParity keeps the PARENA mirror and the Go authority in
// step. testdata/duel_parity.txt is emitted from
// PARENA/stdlib/gfd/duel_protocol.prn's generated C by
// PARENA/scripts/gen_gfd_duel_parity.sh; it is never hand-written.
//
// The fixture covers the two actor-facing rules the mirror states: the
// per-participant terminal outcome, and which (phase, transition, role) edges
// the lifecycle table admits. It deliberately does not cover the transition
// function's extra preconditions (self-duel, an already-running duel, expiry)
// -- those are behaviour of the Go handler, not of the table the mirror
// restates.
func TestPARENADuelProtocolParity(t *testing.T) {
	f, err := os.Open("testdata/duel_parity.txt")
	if err != nil {
		t.Fatalf("open parity fixture: %v", err)
	}
	defer f.Close()

	phases := map[int]Phase{0: PhaseIdle, 1: PhasePending, 2: PhaseActive, 3: PhaseDone}
	reasons := map[int]EndReason{
		0: EndReasonNone,
		1: EndReasonHP,
		2: EndReasonForfeit,
		3: EndReasonExpired,
		4: EndReasonCancelled,
	}
	transitions := map[int]Transition{
		1: TransitionChallenge,
		2: TransitionAccept,
		3: TransitionForfeit,
		4: TransitionHP,
		5: TransitionExpire,
	}
	outcomes := map[Outcome]int{
		OutcomeNone:      0,
		OutcomeWon:       1,
		OutcomeLost:      2,
		OutcomeForfeit:   3,
		OutcomeCancelled: 4,
	}

	rows := 0
	sc := bufio.NewScanner(f)
	for line := 1; sc.Scan(); line++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		fields := strings.Split(text, "|")
		if len(fields) != 2 {
			t.Fatalf("line %d: want 'args | answer', got %q", line, text)
		}
		args := strings.Fields(fields[0])
		answerFields := strings.Fields(fields[1])
		if len(args) != 4 || len(answerFields) != 1 {
			t.Fatalf("line %d: want 4 args and 1 answer, got %q", line, text)
		}
		nums := make([]int, 5)
		for i, s := range append(args, answerFields[0]) {
			n, err := strconv.Atoi(s)
			if err != nil {
				t.Fatalf("line %d: %q is not an integer", line, s)
			}
			nums[i] = n
		}
		q, a, b, c, want := nums[0], nums[1], nums[2], nums[3], nums[4]
		rows++

		switch q {
		case 0:
			phase, ok := phases[a]
			if !ok {
				t.Fatalf("line %d: unknown phase %d", line, a)
			}
			reason, ok := reasons[b]
			if !ok {
				t.Fatalf("line %d: unknown end reason %d", line, b)
			}
			st := &State{
				Challenger: "challenger",
				Defender:   "defender",
				Phase:      phase,
				EndReason:  reason,
				Winner:     "challenger",
				Loser:      "defender",
			}
			if c == 0 {
				st.Winner, st.Loser = st.Loser, st.Winner
			}
			if got := outcomes[st.OutcomeFor("challenger")]; got != want {
				t.Errorf("line %d: OutcomeFor(phase=%v reason=%v winner=%d) = %d, PARENA says %d",
					line, phase, reason, c, got, want)
			}
		case 1:
			phase, ok := phases[a]
			if !ok {
				t.Fatalf("line %d: unknown phase %d", line, a)
			}
			tr, ok := transitions[b]
			if !ok {
				t.Fatalf("line %d: unknown transition %d", line, b)
			}
			rule, found := ruleFor(phase, tr)
			got := 0
			if found && rule.actor&actorRole(c) != 0 {
				got = 1
			}
			if got != want {
				t.Errorf("line %d: transitionTable admits (phase=%v transition=%v role=%d) = %d, PARENA says %d",
					line, phase, tr, c, got, want)
			}
		default:
			t.Fatalf("line %d: unknown question %d", line, q)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("read parity fixture: %v", err)
	}
	if rows == 0 {
		t.Fatal("parity fixture had no rows")
	}
	fmt.Printf("checked %d PARENA duel-protocol rows\n", rows)
}
