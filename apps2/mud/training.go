package main

// Fast-forward and training server modes (SHANKPIT Dec 9 plan, priority zero item 3 and
// section 14's fast-forward plan, founder 2026-12-11).
//
//   --fast-forward  the game clock is a gameclock.Manual moved one tick (tickRate) per loop, and
//                   the loop runs as fast as the CPU allows (or at most --ff-tps loops a real
//                   second). Day cycles, respawns, restocks, casts and travel all follow it.
//   --training      an empty world: no IDUNA (an in-memory stand-in mints fresh level-1
//                   characters), every var/ store in a new scratch dir, and no IDUNA chat bridge,
//                   SSH or browser listener. A run cannot read or write a live character, and it
//                   only ever reads data/ (training never writes balance data).
//
// Bots are headless players driven through the API port's /api/town/command, as before.

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"time"

	"dragonsnshit/server/gameclock"
	"dragonsnshit/server/idunaclient"
)

// newIdunaClient builds the world's IDUNA client; --training swaps in the in-memory stand-in.
var newIdunaClient = idunaclient.New

// trainingMode is set by --training.
var trainingMode bool

// enterTrainingMode points every var/ store at a new scratch dir under root and makes the world's
// IDUNA client the in-memory stand-in. Call it before openMaterialLedger and initWorld. Returns
// the scratch dir.
func enterTrainingMode(root string) (string, error) {
	dir, err := os.MkdirTemp(root, "gfd-training-")
	if err != nil {
		return "", fmt.Errorf("training scratch dir: %w", err)
	}
	trainingMode = true
	newIdunaClient = idunaclient.NewTraining
	mudCharCache = newCharCache(filepath.Join(dir, "mud-chars.json"))
	mudPlayerIDCache = newCharCache(filepath.Join(dir, "mud-player-ids.json"))
	mudQuestStore = newQuestStore(filepath.Join(dir, "mud-quests.json"))
	mudHNM = newHNMStore(filepath.Join(dir, "mud-hnm.json"))
	mudVitalsStore = newVitalsStore(filepath.Join(dir, "mud-vitals.json"))
	mudCozyStore = newCozyStore(filepath.Join(dir, "mud-cozy.json"))
	mudDuelLadder = newDuelLadderStore(filepath.Join(dir, "mud-duels.json"))
	mudMarket = newMarketStore(filepath.Join(dir, "mud-ah.json"))
	ledgerPath = filepath.Join(dir, "material-ledger.jsonl")
	worldSeedPath = filepath.Join(dir, "world-seed.json")
	sshHostKeyPath = filepath.Join(dir, "ssh_host_ed25519_key")
	return dir, nil
}

// ── fast-forward ──────────────────────────────────────────────────────────────

// ffClock is the game clock under --fast-forward; nil on the live server.
var ffClock *gameclock.Manual

// ffMaxTPS caps fast-forward loops per real second (0 = as fast as the CPU allows), so bots
// driving the server over HTTP can keep up with it.
var ffMaxTPS int

// enterFastForward puts the game on a Manual clock starting at start.
func enterFastForward(start time.Time, maxTPS int) {
	ffClock = gameclock.NewManual(start)
	gameclock.Set(ffClock)
	ffMaxTPS = maxTPS
}

// gameTimer is a callback due at a game time (fast-forward only).
type gameTimer struct {
	due time.Time
	seq uint64
	fn  func()
}

var (
	gameTimersMu sync.Mutex
	gameTimers   []gameTimer
	gameTimerSeq uint64
)

// gameAfter runs fn after d of game time, with gw.mu held. The live server keeps the real
// time.AfterFunc it has always used; under --fast-forward the callback waits on the game clock
// and fires from the loop, at the first tick at or after its due time.
func gameAfter(d time.Duration, fn func()) {
	if ffClock == nil {
		time.AfterFunc(d, func() {
			gw.mu.Lock()
			defer gw.mu.Unlock()
			fn()
		})
		return
	}
	gameTimersMu.Lock()
	defer gameTimersMu.Unlock()
	gameTimerSeq++
	gameTimers = append(gameTimers, gameTimer{due: ffClock.Now().Add(d), seq: gameTimerSeq, fn: fn})
}

// runDueGameTimers fires every fast-forward timer due at or before now, earliest first (ties in
// the order they were set). A callback may set new timers; any already due also fire. Caller
// holds gw.mu.
func runDueGameTimers(now time.Time) {
	for {
		gameTimersMu.Lock()
		sort.Slice(gameTimers, func(i, j int) bool {
			if !gameTimers[i].due.Equal(gameTimers[j].due) {
				return gameTimers[i].due.Before(gameTimers[j].due)
			}
			return gameTimers[i].seq < gameTimers[j].seq
		})
		if len(gameTimers) == 0 || gameTimers[0].due.After(now) {
			gameTimersMu.Unlock()
			return
		}
		t := gameTimers[0]
		gameTimers = gameTimers[1:]
		gameTimersMu.Unlock()
		t.fn()
	}
}

// gameStep is one game-loop tick. Under fast-forward it first moves the clock one tick on and
// fires the timers that came due.
func gameStep() {
	if ffClock != nil {
		ffClock.Advance(tickRate)
	}
	gw.mu.Lock()
	defer gw.mu.Unlock()
	if ffClock != nil {
		runDueGameTimers(ffClock.Now())
	}
	tickAll()
	svBroadcastMobs()
	svBroadcastRosters()
	now := gameclock.Now()
	groundDropsExpire(now)
	fishTick(now)
}

// fastForwardLoop runs gameStep back to back, at most ffMaxTPS times a real second when set.
func fastForwardLoop() {
	var minGap time.Duration
	if ffMaxTPS > 0 {
		minGap = time.Second / time.Duration(ffMaxTPS)
	}
	for {
		start := time.Now() // wallclock: --ff-tps caps loops per real second
		gameStep()
		if minGap > 0 {
			if rest := minGap - time.Since(start); rest > 0 { // wallclock: --ff-tps caps loops per real second
				time.Sleep(rest)
			}
		} else {
			runtime.Gosched() // let HTTP handlers (the bots) take gw.mu between ticks
		}
	}
}
