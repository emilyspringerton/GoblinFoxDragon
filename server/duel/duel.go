// Package duel implements the consensual PvP duel system for DragonsNShit MUD.
//
// A player challenges another. If the defender accepts within 60s, both enter
// Active duel state. The first player to reach 0 HP (or forfeit) loses.
// Manager.Ratings is a session-scoped tally (winner +25, loser -10) kept for the
// PARENA duel protocol's parity; the persistent ladder is the host's, fed by
// OnResult and rated with Elo (elo.go).
package duel

import (
	"errors"
	"time"

	"dragonsnshit/server/gameclock"
)

// Phase is the lifecycle state of a duel.
type Phase string

const (
	PhaseIdle    Phase = "Idle"    // no challenge yet (a State is created in this phase)
	PhasePending Phase = "Pending" // challenge issued, waiting for accept
	PhaseActive  Phase = "Active"  // both players are fighting
	PhaseDone    Phase = "Done"    // duel has ended
)

// State represents one pending, active or finished duel. It is the actor-facing
// view of a duel: the same object moves through Idle -> Pending -> Active -> Done,
// and OutcomeFor (lifecycle.go) is the typed terminal result for each participant.
type State struct {
	Challenger string // slot key of challenger
	Defender   string // slot key of defender
	Phase      Phase
	IssuedAt   time.Time // when the challenge was issued
	StartedAt  time.Time // when it became Active
	EndedAt    time.Time // when it became Done
	Winner     string    // slot key of winner; "" until a (non-cancelled) terminal outcome
	Loser      string    // slot key of loser; "" until a (non-cancelled) terminal outcome
	EndReason  EndReason // why the duel reached Done; "" until then
}

// Errors returned by duel operations.
var (
	ErrAlreadyDueling   = errors.New("player already in a duel")
	ErrNoPendingDuel    = errors.New("no pending duel challenge")
	ErrNotInDuel        = errors.New("not currently in a duel")
	ErrSelfDuel         = errors.New("cannot duel yourself")
	ErrChallengeExpired = errors.New("challenge expired")
)

// ChallengeTimeout is how long a pending challenge stays open.
const ChallengeTimeout = 60 * time.Second

// RatingChange applied to winner and loser.
const (
	WinRating  = 25
	LossRating = -10
)

// Manager tracks all pending and active duels.
type Manager struct {
	// pending: challengerSlot → *State
	pending map[string]*State
	// active: slot → *State (both challenger and defender map to the same *State)
	active map[string]*State
	// Ratings: slot → duel rating (starts at 1000 implicitly). Session-scoped: a
	// reconnect gets a new slot. The persistent, per-character ladder is the
	// host's job, fed by OnResult.
	Ratings map[string]int
	// OnResult, when set, is called once for every duel that ends with a winner
	// (an HP loss or a forfeit), after Winner/Loser/EndReason are set. Cancelled
	// and expired challenges do not call it. It runs on the caller's goroutine,
	// under whatever lock the caller holds.
	OnResult func(st *State)
}

// NewManager creates an empty Manager.
func NewManager() *Manager {
	return &Manager{
		pending: make(map[string]*State),
		active:  make(map[string]*State),
		Ratings: make(map[string]int),
	}
}

// InDuel reports whether slot is in any pending or active duel (as either side).
func (m *Manager) InDuel(slot string) bool {
	if _, ok := m.pending[slot]; ok {
		return true
	}
	if _, ok := m.active[slot]; ok {
		return true
	}
	// Also check as a pending defender.
	for _, st := range m.pending {
		if st.Defender == slot {
			return true
		}
	}
	return false
}

// ActiveDuel returns the active duel for slot, or nil.
func (m *Manager) ActiveDuel(slot string) *State {
	return m.active[slot]
}

// PendingFor returns the pending challenge where slot is the defender, or nil.
func (m *Manager) PendingFor(slot string) *State {
	for _, st := range m.pending {
		if st.Defender == slot {
			return st
		}
	}
	return nil
}

// Challenge issues a challenge from challenger to defender.
// Returns ErrSelfDuel, ErrAlreadyDueling, or nil. The actual state change is
// made by the one transition table in lifecycle.go, not here.
func (m *Manager) Challenge(challenger, defender string, now time.Time) error {
	st := &State{Challenger: challenger, Defender: defender, Phase: PhaseIdle}
	_, err := m.transition(st, transitionInput{
		transition: TransitionChallenge,
		actor:      challenger,
		now:        now,
	})
	return err
}

// Accept transitions the duel from Pending to Active.
// Returns ErrNoPendingDuel or ErrChallengeExpired.
func (m *Manager) Accept(defender string, now time.Time) (*State, error) {
	st := m.PendingFor(defender)
	if st == nil {
		return nil, reject(TransitionAccept, PhaseIdle, ReasonNoPendingDuel, ErrNoPendingDuel)
	}
	return m.transition(st, transitionInput{
		transition: TransitionAccept,
		actor:      defender,
		now:        now,
	})
}

// Forfeit ends the duel with the forfeiting player as loser.
// Returns ErrNotInDuel if slot is not in an active duel or a pending challenge
// it issued.
func (m *Manager) Forfeit(slot string, now time.Time) (*State, error) {
	st := m.active[slot]
	if st == nil {
		st = m.pending[slot]
	}
	if st == nil {
		return nil, reject(TransitionForfeit, PhaseIdle, ReasonNotInDuel, ErrNotInDuel)
	}
	return m.transition(st, transitionInput{
		transition: TransitionForfeit,
		actor:      slot,
		now:        now,
	})
}

// ReportHP checks whether a duel has ended due to HP loss.
// challHP and defHP are the current HP of challenger and defender.
// Returns (winner slot, true) if the duel ended; ("", false) otherwise.
func (m *Manager) ReportHP(st *State, challHP, defHP int) (winner string, done bool) {
	finished, err := m.transition(st, transitionInput{
		transition:   TransitionHP,
		actor:        SystemActor,
		now:          gameclock.Now(),
		challengerHP: challHP,
		defenderHP:   defHP,
	})
	if err != nil || finished == nil {
		return "", false
	}
	return finished.Winner, true
}

// Rating returns the duel rating for a slot (default 1000).
func (m *Manager) Rating(slot string) int {
	if r, ok := m.Ratings[slot]; ok {
		return 1000 + r
	}
	return 1000
}

// ExpirePending moves stale pending challenges through the same lifecycle
// table every other caller uses, ending them as CANCELLED.
// Returns the list of challenger slots whose challenges were removed.
func (m *Manager) ExpirePending(now time.Time) []string {
	var expired []string
	for challenger, st := range m.pending {
		if now.Sub(st.IssuedAt) > ChallengeTimeout {
			m.transition(st, transitionInput{
				transition: TransitionExpire,
				actor:      SystemActor,
				now:        now,
			})
			expired = append(expired, challenger)
		}
	}
	return expired
}

// TopN returns up to n slots sorted by descending rating.
func (m *Manager) TopN(n int) []string {
	type entry struct {
		slot   string
		rating int
	}
	entries := make([]entry, 0, len(m.Ratings))
	for slot, delta := range m.Ratings {
		entries = append(entries, entry{slot: slot, rating: 1000 + delta})
	}
	// Sort descending.
	for i := 0; i < len(entries); i++ {
		for j := i + 1; j < len(entries); j++ {
			if entries[j].rating > entries[i].rating {
				entries[i], entries[j] = entries[j], entries[i]
			}
		}
	}
	if n > len(entries) {
		n = len(entries)
	}
	out := make([]string, n)
	for i := 0; i < n; i++ {
		out[i] = entries[i].slot
	}
	return out
}
