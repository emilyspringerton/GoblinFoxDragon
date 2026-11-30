package main

// roll.go -- `roll` / `random` (and /roll, /random): a 1-100 roll, rolled by the server and told to everyone in the zone.
//
// Founder 2026-11-30: "/roll, /random, roll and random all do a 1–100 roll. The server rolls it, and a Fibonacci backoff slows down
// anyone spamming it." The first roll is free. Each roll after it, while the streak lasts, must wait the next Fibonacci number of
// seconds after the one before (1, 1, 2, 3, 5, 8 ... capped at 60). A streak ends after rollStreakReset of quiet (or twice the current
// wait, if that is longer). A roll asked for too soon is refused with the wait left; refusals do not lengthen the wait.

import (
	"fmt"
	"math/rand"
	"time"
)

const (
	rollStreakReset = 30 * time.Second
	rollMaxWait     = 60 * time.Second
)

var rollDie = func() int { return rand.Intn(100) + 1 } // tests replace it

// rollWait is the wait before the next roll after `streak` rolls in a row: fib(streak) seconds, capped (0 rolls -> 0).
func rollWait(streak int) time.Duration {
	a, b := 0, 1
	for i := 0; i < streak; i++ {
		a, b = b, a+b
		if time.Duration(a)*time.Second >= rollMaxWait {
			return rollMaxWait
		}
	}
	return time.Duration(a) * time.Second
}

// cmdRoll: gw.mu held.
func cmdRoll(p *player, now time.Time) {
	if p.rollStreak > 0 {
		since := now.Sub(p.rollAt)
		wait := rollWait(p.rollStreak)
		quiet := rollStreakReset
		if 2*wait > quiet {
			quiet = 2 * wait
		}
		if since >= quiet {
			p.rollStreak = 0
		} else if since < wait {
			left := (wait - since + time.Second - 1) / time.Second
			p.sendf("You are rolling too fast. Wait %d more second(s).", int(left))
			p.prompt()
			return
		}
	}
	n := rollDie()
	p.rollAt = now
	p.rollStreak++
	msg := fmt.Sprintf("[Roll] %s rolls %d (1-100).", p.name, n)
	p.send(msg)
	broadcastZoneNoLock(p.zoneID, msg, p.slot)
	p.prompt()
}
