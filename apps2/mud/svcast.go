package main

// svcast.go -- Hamr World's cast is the server's word (founder 2026-12-13: "right now the animation and noise always plays if we
// dont have enough mp etc it shouldnt play; there should be a cast time; moving should interrupt casting").
//
// The SURVIVAL client used to start its hands and its sound the moment a key was pressed, judging MP from its own copy of SVSTAT.
// Now it waits to be told, and only a cast the server accepted is ever drawn:
//
//	SVCAST b <id> <ms>   a spell with a cast time began (castPreflight passed): channel it for ms, the hero standing still
//	SVCAST g <id>        that cast went off: the target's effect lands
//	SVCAST i <id>        an instant spell or a job ability went off: the whole short animation, its effect at the end
//	SVCAST x <id>        the cast is over without going off: moved, changed zone, or refused when it completed
//
// A refused attempt (no MP, no target, on recast, silenced, already casting ...) sends nothing at all, only its usual text.
// "Went off" is read from what it cost: MP spent, or a recast started (a spell's kit recast or a job ability's). Every spell that
// does something costs one or the other; a JA with neither has nothing to show anyway.
//
// Interruption: moving more than castMoveSlack (cmdSVPos, for any client that reports its position), or leaving the zone (the
// completion checks), ends the cast, with no MP spent (castNow never runs, so nothing was paid). The client also stops its own
// hands the instant the hero moves, so the cut feels immediate; this file makes it binding.

import (
	"math"
	"time"
)

// castMoveSlack: how far (GFD units) the hero may drift during a cast. 0.06 GFD = 0.6 of the client's units, under one step of
// walking: a nudge from a position correction does not count, a step does.
const castMoveSlack = 0.06

func svCast(p *player, kind, id string, ms int) {
	if !p.svSync {
		return
	}
	if kind == "b" {
		p.sendf("SVCAST b %s %d", id, ms)
		return
	}
	p.sendf("SVCAST %s %s", kind, id)
}

// castSnap is what a cast or an ability can cost, taken before it runs.
type castSnap struct {
	mp      int
	kitTill time.Time
	jaLeft  time.Duration
}

func takeCastSnap(p *player, id string, now time.Time) castSnap {
	s := castSnap{mp: p.mp}
	if p.kitRecasts != nil {
		s.kitTill = p.kitRecasts[id]
	}
	if p.recastTracker != nil {
		if rem, err := p.recastTracker.RecastRemaining(id, now); err == nil {
			s.jaLeft = rem
		}
	}
	return s
}

// paid: the attempt spent MP or started a recast, so it went off.
func (s castSnap) paid(p *player, id string, now time.Time) bool {
	if p.mp < s.mp {
		return true
	}
	if p.kitRecasts != nil && p.kitRecasts[id].After(s.kitTill) {
		return true
	}
	if p.recastTracker != nil {
		if rem, err := p.recastTracker.RecastRemaining(id, now); err == nil && rem > s.jaLeft {
			return true
		}
	}
	return false
}

// interruptCast ends p's cast in progress (if any) without it going off. Returns whether there was one.
func interruptCast(p *player, why string) bool {
	if p.castingSpell == "" {
		return false
	}
	spell := p.castingSpell
	p.castingSpell = ""
	p.castingCompletesAt = time.Time{}
	p.castSeq++ // the pending completion (beginCast's timer) sees a newer sequence and does nothing
	p.sendf("You %s. Your %s is interrupted.", why, spellDisplayName(spell))
	p.prompt()
	svCast(p, "x", spell, 0)
	return true
}

// castSettle: a position report this soon after the cast began was most likely sent before the key was pressed (the hero coming to a
// stop); it moves the spot the cast is anchored to instead of breaking it. A step after that interrupts, and the client, which knows
// its own hero moved, says so at once with `svcast stop` anyway.
const castSettle = 350 * time.Millisecond

// castMoved: the hero, now at (x, z), has left the spot its cast began on.
func castMoved(p *player, x, z float64, now time.Time) bool {
	if p.castingSpell == "" {
		return false
	}
	if now.Sub(p.castAt) < castSettle {
		p.castX, p.castZ = x, z
		return false
	}
	return math.Hypot(x-p.castX, z-p.castZ) > castMoveSlack
}
