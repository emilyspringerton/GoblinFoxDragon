// Package gameclock is the one clock the game server reads game time from.
//
// SHANKPIT Dec 9 plan, priority zero (founder, 2026-12-11): GoblinFoxDragon cannot be
// fast-forwarded while the server reads the wall clock directly, so no AI league can train
// against the real game. Every game-time read goes through Now/Since/Until here instead of
// time.Now/time.Since/time.Until. The default clock is real time, so the live game behaves
// exactly as before; a training server swaps in a Manual clock (advanced one tick per loop) or a
// Scaled one.
//
// Reads that really are wall-clock (network deadlines, token expiry against an outside issuer,
// session idle timeouts, RNG seed entropy) keep calling the time package directly, each marked
// with a "wallclock:" comment saying why. guard_test.go fails on any unmarked direct read.
package gameclock

import (
	"sync"
	"sync/atomic"
	"time"
)

// Clock is a source of game time.
type Clock interface {
	Now() time.Time
}

type holder struct{ c Clock }

var current atomic.Pointer[holder]

func init() { current.Store(&holder{Real{}}) }

// Now returns the current game time.
func Now() time.Time { return current.Load().c.Now() }

// Since is Now().Sub(t), on the game clock.
func Since(t time.Time) time.Duration { return Now().Sub(t) }

// Until is t.Sub(Now()), on the game clock.
func Until(t time.Time) time.Duration { return t.Sub(Now()) }

// Get returns the clock in use.
func Get() Clock { return current.Load().c }

// Set installs c as the game clock and returns a func that puts the previous one back. A nil c
// installs Real.
func Set(c Clock) (restore func()) {
	if c == nil {
		c = Real{}
	}
	prev := current.Swap(&holder{c})
	return func() { current.Store(prev) }
}

// Real is the wall clock: the live server's default.
type Real struct{}

// Now returns time.Now().
func (Real) Now() time.Time { return time.Now() } // wallclock: this is the real clock itself

// Manual is a clock that moves only when told to: the fast-forward training server advances it
// one tick per loop, and tests use it to put the world at an exact moment.
type Manual struct {
	mu sync.Mutex
	t  time.Time
}

// NewManual returns a Manual clock reading start.
func NewManual(start time.Time) *Manual { return &Manual{t: start} }

// Now returns the clock's current reading.
func (m *Manual) Now() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.t
}

// Advance moves the clock forward by d and returns the new reading.
func (m *Manual) Advance(d time.Duration) time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.t = m.t.Add(d)
	return m.t
}

// SetTime puts the clock at t.
func (m *Manual) SetTime(t time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.t = t
}

// Scaled runs game time at Scale times real time from the moment it was made: Scale 60 turns a
// real minute into a game hour. It starts at the real time of its creation.
type Scaled struct {
	realStart time.Time
	gameStart time.Time
	scale     float64
	real      func() time.Time
}

// NewScaled returns a clock running at scale times real time, starting now. scale <= 0 means 1.
func NewScaled(scale float64) *Scaled {
	return newScaled(scale, Real{}.Now)
}

func newScaled(scale float64, real func() time.Time) *Scaled {
	if scale <= 0 {
		scale = 1
	}
	t := real()
	return &Scaled{realStart: t, gameStart: t, scale: scale, real: real}
}

// Scale returns the clock's speed relative to real time.
func (s *Scaled) Scale() float64 { return s.scale }

// Now returns the scaled game time.
func (s *Scaled) Now() time.Time {
	elapsed := s.real().Sub(s.realStart)
	return s.gameStart.Add(time.Duration(float64(elapsed) * s.scale))
}
