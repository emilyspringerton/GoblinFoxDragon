package main

// The duel queue (SHANKPIT Dec 9 plan, 14b step 4): "dq" puts a saved character in the ranked queue, and the
// matcher pairs two queued characters whose season ratings are close and starts the duel for them, so nobody has
// to find an opponent by name. The window starts at duelQueueWindow points and widens the longer someone waits.
// Two characters a queued duel just paired are not paired again for duelRematchCooldown, and leaving the queue
// costs duelRequeueCooldown before rejoining. Queued duels are ordinary duels: same Elo, same anti-abuse rules.
//
// There is no arena zone: a duel needs no shared zone (duel.Manager is keyed by session slot), so a queued duel
// is fought where both players stand. A dedicated arena is a later step if the founder wants one.
//
// Everything here runs under gw.mu: the commands hold it (handle), and tryDuelQueue is also called from tickAll.

import (
	"sort"
	"strings"
	"time"

	"dragonsnshit/server/duel"
	"dragonsnshit/server/gameclock"
)

const (
	duelQueueWindow     = 100              // rating points either way at first
	duelQueueWiden      = 50               // added per duelQueueWidenEvery waited
	duelQueueWidenEvery = 30 * time.Second //
	duelQueueMaxWindow  = 400              // never wider: past 400 the favourite wins over 90% of the time
	duelRematchCooldown = 10 * time.Minute
	duelRequeueCooldown = 30 * time.Second
)

type duelQueueEntry struct {
	slot, charID string
	joined       time.Time
}

var duelQueue = struct {
	entries  []duelQueueEntry
	rematch  map[string]time.Time // pairKey -> when a queued duel last paired them
	cooldown map[string]time.Time // charID -> may requeue after
}{rematch: map[string]time.Time{}, cooldown: map[string]time.Time{}}

func resetDuelQueue() {
	duelQueue.entries = nil
	duelQueue.rematch = map[string]time.Time{}
	duelQueue.cooldown = map[string]time.Time{}
}

func duelQueueWindowFor(waited time.Duration) int {
	w := duelQueueWindow + duelQueueWiden*int(waited/duelQueueWidenEvery)
	if w > duelQueueMaxWindow {
		w = duelQueueMaxWindow
	}
	return w
}

func duelQueueIndex(slot string) int {
	for i, e := range duelQueue.entries {
		if e.slot == slot {
			return i
		}
	}
	return -1
}

// cmdDuelQueue: "dq" joins (or shows your place), "dq leave" leaves.
func cmdDuelQueue(p *player, args []string) {
	defer p.prompt()
	now := gameclock.Now()
	i := duelQueueIndex(p.slot)
	if len(args) > 0 && (strings.EqualFold(args[0], "leave") || strings.EqualFold(args[0], "off")) {
		if i < 0 {
			p.send("You are not in the duel queue.")
			return
		}
		duelQueue.entries = append(duelQueue.entries[:i], duelQueue.entries[i+1:]...)
		duelQueue.cooldown[gw.charIDBySlot[p.slot]] = now.Add(duelRequeueCooldown)
		p.sendf("You leave the duel queue. (You can rejoin in %ds.)", int(duelRequeueCooldown/time.Second))
		return
	}
	if i >= 0 {
		e := duelQueue.entries[i]
		waited := now.Sub(e.joined)
		p.sendf("You are in the duel queue (%ds, %d queued). Looking for a season rating within %d of your %d. 'dq leave' to leave.",
			int(waited/time.Second), len(duelQueue.entries), duelQueueWindowFor(waited), mudDuelLadder.getSeason(e.charID).Rating)
		return
	}
	charID := gw.charIDBySlot[p.slot]
	switch {
	case charID == "":
		p.send("Guests cannot queue for ranked duels: they need a saved character.")
		return
	case gw.duelMgr.ActiveDuel(p.slot) != nil:
		p.send("You are already in a duel.")
		return
	case p.homePoint != nil && p.homePoint.IsKO:
		p.send("You are KO'd -- type 'home' first.")
		return
	}
	if until := duelQueue.cooldown[charID]; now.Before(until) {
		p.sendf("You left the queue recently. You can rejoin in %ds.", int(until.Sub(now).Round(time.Second)/time.Second))
		return
	}
	duelQueue.entries = append(duelQueue.entries, duelQueueEntry{slot: p.slot, charID: charID, joined: now})
	mudDuelLadder.currentSeason(now)
	p.sendf("You join the duel queue (season rating %d). You'll be matched with someone within %d points; the range widens as you wait. 'dq leave' to leave.",
		mudDuelLadder.getSeason(charID).Rating, duelQueueWindow)
	tryDuelQueue(now)
}

// tryDuelQueue drops entries that can no longer play and pairs whoever it can, longest-waiting first, each with
// the closest-rated eligible opponent.
func tryDuelQueue(now time.Time) {
	kept := duelQueue.entries[:0]
	for _, e := range duelQueue.entries {
		p, ok := gw.players[e.slot]
		if !ok || gw.charIDBySlot[e.slot] != e.charID {
			continue // logged off, or the slot is someone else now
		}
		if gw.duelMgr.ActiveDuel(e.slot) != nil || (p.homePoint != nil && p.homePoint.IsKO) {
			p.send("\r\nYou left the duel queue (you are in a duel or KO'd).")
			p.prompt()
			continue
		}
		kept = append(kept, e)
	}
	duelQueue.entries = kept
	for k, t := range duelQueue.rematch {
		if now.Sub(t) >= duelRematchCooldown {
			delete(duelQueue.rematch, k)
		}
	}
	sort.SliceStable(duelQueue.entries, func(i, j int) bool { return duelQueue.entries[i].joined.Before(duelQueue.entries[j].joined) })

	matched := map[string]bool{}
	for i, a := range duelQueue.entries {
		if matched[a.slot] {
			continue
		}
		ra := mudDuelLadder.getSeason(a.charID).Rating
		best, bestGap := -1, 0
		for j, b := range duelQueue.entries {
			if j == i || matched[b.slot] || b.charID == a.charID {
				continue
			}
			if _, recent := duelQueue.rematch[pairKey(a.charID, b.charID)]; recent {
				continue
			}
			rb := mudDuelLadder.getSeason(b.charID).Rating
			gap := ra - rb
			if gap < 0 {
				gap = -gap
			}
			window := max(duelQueueWindowFor(now.Sub(a.joined)), duelQueueWindowFor(now.Sub(b.joined)))
			if gap <= window && (best < 0 || gap < bestGap) {
				best, bestGap = j, gap
			}
		}
		if best < 0 {
			continue
		}
		b := duelQueue.entries[best]
		if startQueuedDuel(a, b) {
			matched[a.slot], matched[b.slot] = true, true
			duelQueue.rematch[pairKey(a.charID, b.charID)] = now
		}
	}
	kept = duelQueue.entries[:0]
	for _, e := range duelQueue.entries {
		if !matched[e.slot] {
			kept = append(kept, e)
		}
	}
	duelQueue.entries = kept
}

// startQueuedDuel challenges and accepts on both players' behalf.
func startQueuedDuel(a, b duelQueueEntry) bool {
	pa, pb := gw.players[a.slot], gw.players[b.slot]
	if res := applyDuelIntent(duel.Intent{Type: duel.IntentChallenge, Actor: a.slot, Target: b.slot}); !res.Accepted {
		return false
	}
	if res := applyDuelIntent(duel.Intent{Type: duel.IntentAccept, Actor: b.slot}); !res.Accepted {
		applyDuelIntent(duel.Intent{Type: duel.IntentForfeit, Actor: a.slot}) // withdraw the half-made challenge
		return false
	}
	ra, rb := mudDuelLadder.getSeason(a.charID).Rating, mudDuelLadder.getSeason(b.charID).Rating
	for _, side := range []struct {
		me, them *player
		rating   int
	}{{pa, pb, rb}, {pb, pa, ra}} {
		side.me.combat.TargetMobID = ""
		side.me.sendf("\r\n[Duel queue] Matched with %s (season rating %d). Fight!", side.them.name, side.rating)
		side.me.prompt()
	}
	return true
}
