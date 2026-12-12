package duel

import (
	"errors"
	"fmt"
	"time"
)

// Outcome is the terminal result of a duel from one participant's point of view.
// It is deliberately per-actor: WON and LOST only make sense relative to a slot.
type Outcome string

const (
	OutcomeNone      Outcome = ""
	OutcomeWon       Outcome = "WON"
	OutcomeLost      Outcome = "LOST"
	OutcomeForfeit   Outcome = "FORFEIT"
	OutcomeCancelled Outcome = "CANCELLED"
)

// EndReason is why a duel reached Done. It is the durable, actor-independent
// cause; OutcomeFor turns it into the per-participant Outcome above.
type EndReason string

const (
	EndReasonNone      EndReason = ""
	EndReasonHP        EndReason = "hp"
	EndReasonForfeit   EndReason = "forfeit"
	EndReasonExpired   EndReason = "expired"
	EndReasonCancelled EndReason = "cancelled"
)

// Transition is one typed actor-facing edge of the lifecycle.
type Transition string

const (
	TransitionChallenge Transition = "CHALLENGE"
	TransitionAccept    Transition = "ACCEPT"
	TransitionForfeit   Transition = "FORFEIT"
	TransitionHP        Transition = "HP"
	TransitionExpire    Transition = "EXPIRE"
)

// RejectionReason is the machine-readable reason an action was refused.
type RejectionReason string

const (
	ReasonNone           RejectionReason = ""
	ReasonOutOfOrder     RejectionReason = "out_of_order"
	ReasonNotParticipant RejectionReason = "not_participant"
	ReasonSelfDuel       RejectionReason = "self_duel"
	ReasonAlreadyDueling RejectionReason = "already_dueling"
	ReasonNoPendingDuel  RejectionReason = "no_pending_duel"
	ReasonExpired        RejectionReason = "challenge_expired"
	ReasonNotInDuel      RejectionReason = "not_in_duel"
	ReasonNotFinished    RejectionReason = "not_finished"
	ReasonUnknownAction  RejectionReason = "unknown_action"
	ReasonMissingActor   RejectionReason = "missing_actor"
	ReasonMissingTarget  RejectionReason = "missing_target"
	ReasonWrongDuel      RejectionReason = "wrong_duel"
)

// SystemActor is the only non-player actor allowed to drive a server event
// (timeout expiry and HP reporting).
const SystemActor = "@server"

// actorRole is a bitmask because an active duel has two legitimate forfeiters.
type actorRole uint8

const (
	roleChallenger actorRole = 1 << iota
	roleDefender
	roleSystem
)

type transitionRule struct {
	from  Phase
	on    Transition
	actor actorRole
	to    Phase
}

// transitionTable is the one place a valid lifecycle edge is declared.
// Everything else (Manager methods, ApplyIntent, the MUD adapter) routes here.
var transitionTable = []transitionRule{
	{PhaseIdle, TransitionChallenge, roleChallenger, PhasePending},
	{PhasePending, TransitionAccept, roleDefender, PhaseActive},
	{PhasePending, TransitionForfeit, roleChallenger, PhaseDone},
	{PhasePending, TransitionExpire, roleSystem, PhaseDone},
	{PhaseActive, TransitionForfeit, roleChallenger | roleDefender, PhaseDone},
	{PhaseActive, TransitionHP, roleSystem, PhaseDone},
}

// RejectionError keeps the human-readable sentinel errors used by existing
// callers (errors.Is still works) while carrying the explicit reason and the
// phase/transition that was refused.
type RejectionError struct {
	Transition Transition
	Phase      Phase
	Reason     RejectionReason
	Err        error
}

func (e *RejectionError) Error() string {
	if e.Err == nil {
		return fmt.Sprintf("duel %s rejected in %s: %s", e.Transition, e.Phase, e.Reason)
	}
	return e.Err.Error()
}

func (e *RejectionError) Unwrap() error { return e.Err }

func reject(tr Transition, phase Phase, reason RejectionReason, err error) error {
	return &RejectionError{Transition: tr, Phase: phase, Reason: reason, Err: err}
}

// ErrInvalidTransition is returned for a well-formed request that the lifecycle
// table does not allow (for example accepting an already finished duel).
var ErrInvalidTransition = errors.New("invalid duel transition")

type transitionInput struct {
	transition   Transition
	actor        string
	now          time.Time
	challengerHP int
	defenderHP   int
}

func roleOf(st *State, actor string) actorRole {
	switch actor {
	case st.Challenger:
		return roleChallenger
	case st.Defender:
		return roleDefender
	case SystemActor:
		return roleSystem
	default:
		return 0
	}
}

func ruleFor(phase Phase, tr Transition) (transitionRule, bool) {
	for _, r := range transitionTable {
		if r.from == phase && r.on == tr {
			return r, true
		}
	}
	return transitionRule{}, false
}

// transition is the single authoritative state transition function. It validates
// the edge, the actor, and the transition-specific preconditions (self-duel,
// duplicate duel, expiry, HP), then performs the mutation and any index update.
func (m *Manager) transition(st *State, in transitionInput) (*State, error) {
	if st == nil {
		return nil, reject(in.transition, PhaseIdle, ReasonNotInDuel, ErrNotInDuel)
	}

	rule, ok := ruleFor(st.Phase, in.transition)
	if !ok {
		return nil, reject(in.transition, st.Phase, ReasonOutOfOrder, ErrInvalidTransition)
	}
	role := roleOf(st, in.actor)
	if role == 0 || rule.actor&role == 0 {
		return nil, reject(in.transition, st.Phase, ReasonNotParticipant, ErrNotInDuel)
	}

	switch in.transition {
	case TransitionChallenge:
		if st.Challenger == st.Defender {
			return nil, reject(in.transition, st.Phase, ReasonSelfDuel, ErrSelfDuel)
		}
		if m.InDuel(st.Challenger) || m.InDuel(st.Defender) {
			return nil, reject(in.transition, st.Phase, ReasonAlreadyDueling, ErrAlreadyDueling)
		}
		st.Phase = rule.to
		st.IssuedAt = in.now
		m.pending[st.Challenger] = st

	case TransitionAccept:
		if in.now.Sub(st.IssuedAt) > ChallengeTimeout {
			delete(m.pending, st.Challenger)
			m.endLocked(st, "", EndReasonExpired, in.now)
			return st, reject(in.transition, st.Phase, ReasonExpired, ErrChallengeExpired)
		}
		delete(m.pending, st.Challenger)
		st.Phase = rule.to
		st.StartedAt = in.now
		m.active[st.Challenger] = st
		m.active[st.Defender] = st

	case TransitionForfeit:
		if st.Phase == PhasePending {
			// Cancelling a challenge is a no-contest, not a win for the other side.
			delete(m.pending, st.Challenger)
			m.endLocked(st, "", EndReasonCancelled, in.now)
			return st, nil
		}
		winner := st.Challenger
		if in.actor == st.Challenger {
			winner = st.Defender
		}
		m.endLocked(st, winner, EndReasonForfeit, in.now)

	case TransitionHP:
		switch {
		case in.challengerHP <= 0 && in.defenderHP <= 0:
			// Both dying on the same tick is a draw, but the lifecycle has no
			// DRAW outcome in VS0. The challenger is the stable tie-break.
			m.endLocked(st, st.Defender, EndReasonHP, in.now)
		case in.challengerHP <= 0:
			m.endLocked(st, st.Defender, EndReasonHP, in.now)
		case in.defenderHP <= 0:
			m.endLocked(st, st.Challenger, EndReasonHP, in.now)
		default:
			return st, reject(in.transition, st.Phase, ReasonNotFinished, ErrInvalidTransition)
		}

	case TransitionExpire:
		delete(m.pending, st.Challenger)
		m.endLocked(st, "", EndReasonExpired, in.now)
	}

	return st, nil
}

// endLocked is the only place a duel becomes Done. Ratings are applied only to
// a decisive win (HP or forfeit), matching the pre-existing behaviour; a
// cancelled or expired challenge changes no rating.
func (m *Manager) endLocked(st *State, winner string, reason EndReason, now time.Time) {
	st.Phase = PhaseDone
	st.EndedAt = now
	st.EndReason = reason
	st.Winner = winner
	st.Loser = ""
	if winner != "" {
		loser := st.Challenger
		if winner == st.Challenger {
			loser = st.Defender
		}
		st.Loser = loser
		m.Ratings[winner] += WinRating
		m.Ratings[loser] += LossRating
	}
	delete(m.active, st.Challenger)
	delete(m.active, st.Defender)
	if winner != "" && m.OnResult != nil {
		m.OnResult(st)
	}
}

// OutcomeFor returns the terminal result for one participant. A non-participant,
// or a duel that has not finished, has no outcome.
func (st *State) OutcomeFor(slot string) Outcome {
	if st == nil || st.Phase != PhaseDone {
		return OutcomeNone
	}
	if slot != st.Challenger && slot != st.Defender {
		return OutcomeNone
	}
	switch st.EndReason {
	case EndReasonExpired, EndReasonCancelled:
		return OutcomeCancelled
	case EndReasonForfeit:
		if slot == st.Loser {
			return OutcomeForfeit
		}
		return OutcomeWon
	case EndReasonHP:
		if slot == st.Winner {
			return OutcomeWon
		}
		return OutcomeLost
	default:
		return OutcomeNone
	}
}
