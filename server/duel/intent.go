package duel

import (
	"errors"
	"strings"
	"time"
)

// IntentType is the typed Actor API verb for a duel.
type IntentType string

const (
	IntentChallenge IntentType = "CHALLENGE"
	IntentAccept    IntentType = "ACCEPT"
	IntentForfeit   IntentType = "FORFEIT"
)

// Intent is the typed Actor API payload. Actor and Target are slot keys, not
// display names: the text-command adapter resolves names to slots before it
// constructs an Intent, so the server never trusts a client-supplied name.
//
// DuelRef is optional. When set, it must equal the challenger slot of the duel
// being accepted/forfeited. It is the VS0 stand-in for a durable duel id; the
// existing manager has no separate id because slot pairs are already unique.
type Intent struct {
	Type    IntentType `json:"type"`
	Actor   string     `json:"actor"`
	Target  string     `json:"target,omitempty"`
	DuelRef string     `json:"duel_ref,omitempty"`
}

// IntentResult is the uniform answer to every actor intent. Accepted is false
// whenever Err is non-nil; RejectReason is machine-readable even then.
type IntentResult struct {
	Accepted     bool
	State        *State
	RejectReason RejectionReason
	Err          error
}

// OutcomeFor is a convenience for callers that want the terminal result without
// reaching through State.
func (r IntentResult) OutcomeFor(slot string) Outcome {
	if r.State == nil {
		return OutcomeNone
	}
	return r.State.OutcomeFor(slot)
}

// ApplyIntent validates an actor intent and drives the one transition table.
// It is the only path a non-text caller needs, and the text MUD commands use it
// too, so both callers cannot diverge.
func (m *Manager) ApplyIntent(it Intent, now time.Time) IntentResult {
	it.Type = IntentType(strings.ToUpper(strings.TrimSpace(string(it.Type))))

	if it.Actor == "" {
		return rejected(nil, ReasonMissingActor, ErrNotInDuel)
	}

	switch it.Type {
	case IntentChallenge:
		if it.Target == "" {
			return rejected(nil, ReasonMissingTarget, ErrNotInDuel)
		}
		st := &State{Challenger: it.Actor, Defender: it.Target, Phase: PhaseIdle}
		return m.applyTransition(st, transitionInput{
			transition: TransitionChallenge,
			actor:      it.Actor,
			now:        now,
		})

	case IntentAccept:
		st := m.PendingFor(it.Actor)
		if st == nil {
			return rejected(nil, ReasonNoPendingDuel, ErrNoPendingDuel)
		}
		if it.DuelRef != "" && it.DuelRef != st.Challenger {
			return rejected(st, ReasonWrongDuel, ErrNotInDuel)
		}
		return m.applyTransition(st, transitionInput{
			transition: TransitionAccept,
			actor:      it.Actor,
			now:        now,
		})

	case IntentForfeit:
		st := m.active[it.Actor]
		if st == nil {
			st = m.pending[it.Actor]
		}
		if st == nil {
			return rejected(nil, ReasonNotInDuel, ErrNotInDuel)
		}
		if it.DuelRef != "" && it.DuelRef != st.Challenger {
			return rejected(st, ReasonWrongDuel, ErrNotInDuel)
		}
		return m.applyTransition(st, transitionInput{
			transition: TransitionForfeit,
			actor:      it.Actor,
			now:        now,
		})

	default:
		return rejected(nil, ReasonUnknownAction, ErrInvalidTransition)
	}
}

func (m *Manager) applyTransition(st *State, in transitionInput) IntentResult {
	finished, err := m.transition(st, in)
	if err == nil {
		return IntentResult{Accepted: true, State: finished}
	}
	reason := ReasonOutOfOrder
	var rej *RejectionError
	if errors.As(err, &rej) {
		reason = rej.Reason
	}
	return IntentResult{State: finished, RejectReason: reason, Err: err}
}

func rejected(st *State, reason RejectionReason, err error) IntentResult {
	return IntentResult{State: st, RejectReason: reason, Err: err}
}
