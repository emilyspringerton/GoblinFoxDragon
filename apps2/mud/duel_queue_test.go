package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDuelQueuePairsSimilarRatingsAndWidens(t *testing.T) {
	installLadderWorld(t, filepath.Join(t.TempDir(), "mud-duels.json"))
	resetDuelQueue()
	t.Cleanup(resetDuelQueue)
	now := ladderClock.Now()
	// Season ratings: Ace 1800, Mid 1550, Low 1500 (written straight into the season table).
	mudDuelLadder.currentSeason(now)
	mudDuelLadder.mu.Lock()
	mudDuelLadder.seasonData["char-ace"] = duelRecord{Name: "Ace", Rating: 1800}
	mudDuelLadder.seasonData["char-mid"] = duelRecord{Name: "Mid", Rating: 1550}
	mudDuelLadder.mu.Unlock()
	ace, mid, low, guest := ladderTestPlayer("s1", "Ace"), ladderTestPlayer("s2", "Mid"), ladderTestPlayer("s3", "Low"), ladderTestPlayer("s4", "Guest")
	join(ace, "char-ace")
	join(mid, "char-mid")
	join(low, "char-low")
	gw.players[guest.slot] = guest.player

	cmdDuelQueue(guest.player, nil)
	if !strings.Contains(guest.text(), "Guests cannot queue") {
		t.Fatalf("guest: %q", guest.text())
	}

	// Ace (1800) and Low (1500) are 300 apart: no match at first.
	cmdDuelQueue(ace.player, nil)
	cmdDuelQueue(low.player, nil)
	if len(duelQueue.entries) != 2 || gw.duelMgr.ActiveDuel(ace.slot) != nil {
		t.Fatalf("300 apart matched at once: %d queued", len(duelQueue.entries))
	}
	// Mid (1550) joins: closest to Low (50), within 100, so Low and Mid fight; Ace keeps waiting.
	cmdDuelQueue(mid.player, nil)
	if d := gw.duelMgr.ActiveDuel(mid.slot); d == nil || gw.duelMgr.ActiveDuel(low.slot) != d {
		t.Fatalf("Mid and Low were not paired")
	}
	if !strings.Contains(low.text(), "[Duel queue] Matched with Mid (season rating 1550). Fight!") {
		t.Fatalf("low: %q", low.text())
	}
	if len(duelQueue.entries) != 1 || duelQueue.entries[0].slot != ace.slot {
		t.Fatalf("queue after the match = %+v", duelQueue.entries)
	}

	// Low wins, both requeue at once: Low and Mid are not rematched within 10 minutes.
	ladderClock.Advance(30 * time.Second)
	mid.lastInputAt, low.lastInputAt = ladderClock.Now(), ladderClock.Now()
	cmdDuelForfeit(mid.player)
	cmdDuelQueue(low.player, nil)
	cmdDuelQueue(mid.player, nil)
	if gw.duelMgr.ActiveDuel(low.slot) != nil {
		t.Fatalf("rematched inside the cooldown")
	}

	// After 2.5 minutes Ace's window is 100 + 5*50 = 350. Mid is now 1532 and Low 1518 (Low won the upset, +18): both fit, and Ace (1800)
	// takes the closer one, Mid.
	if r := mudDuelLadder.getSeason("char-mid"); r.Rating != 1532 {
		t.Fatalf("mid season rating = %d", r.Rating)
	}
	ladderClock.Advance(150 * time.Second)
	tryDuelQueue(ladderClock.Now())
	if d := gw.duelMgr.ActiveDuel(ace.slot); d == nil || gw.duelMgr.ActiveDuel(mid.slot) != d {
		t.Fatalf("Ace's widened window did not pair Ace with Mid; queue %+v", duelQueue.entries)
	}

	// Leaving costs 30 s before rejoining.
	cmdDuelQueue(low.player, []string{"leave"})
	cmdDuelQueue(low.player, nil)
	if !strings.Contains(low.text(), "You can rejoin in 30s") || duelQueueIndex(low.slot) >= 0 {
		t.Fatalf("requeue cooldown: %q", low.text())
	}
	ladderClock.Advance(31 * time.Second)
	cmdDuelQueue(low.player, nil)
	if duelQueueIndex(low.slot) < 0 {
		t.Fatalf("could not rejoin after the cooldown")
	}

	// Logging off drops you from the queue on the next pass.
	delete(gw.players, low.slot)
	tryDuelQueue(ladderClock.Now())
	if len(duelQueue.entries) != 0 {
		t.Fatalf("a logged-off player stayed queued: %+v", duelQueue.entries)
	}
}
