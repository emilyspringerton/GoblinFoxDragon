package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/gameclock"
)

// withTrainingMode enters training mode under a test temp dir and puts every global it touches
// back afterwards.
func withTrainingMode(t *testing.T) string {
	t.Helper()
	oldChar, oldPID, oldQuest, oldHNM, oldVitals := mudCharCache, mudPlayerIDCache, mudQuestStore, mudHNM, mudVitalsStore
	oldLedger, oldSeed, oldSSH, oldIduna, oldTraining := ledgerPath, worldSeedPath, sshHostKeyPath, newIdunaClient, trainingMode
	oldLadder := mudDuelLadder
	t.Cleanup(func() {
		mudDuelLadder = oldLadder
		mudCharCache, mudPlayerIDCache, mudQuestStore, mudHNM, mudVitalsStore = oldChar, oldPID, oldQuest, oldHNM, oldVitals
		ledgerPath, worldSeedPath, sshHostKeyPath, newIdunaClient, trainingMode = oldLedger, oldSeed, oldSSH, oldIduna, oldTraining
	})
	root := t.TempDir()
	dir, err := enterTrainingMode(root)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// withFastForward puts the game on a fast-forward clock at start and undoes it afterwards.
func withFastForward(t *testing.T, start time.Time) {
	t.Helper()
	restore := gameclock.Set(nil)
	enterFastForward(start, 0)
	t.Cleanup(func() {
		ffClock, ffMaxTPS = nil, 0
		gameTimersMu.Lock()
		gameTimers = nil
		gameTimersMu.Unlock()
		restore()
	})
}

func TestTrainingModeKeepsEveryStoreOutOfLiveState(t *testing.T) {
	dir := withTrainingMode(t)
	for name, path := range map[string]string{
		"chars": mudCharCache.path, "player ids": mudPlayerIDCache.path, "quests": mudQuestStore.path,
		"hnm": mudHNM.path, "vitals": mudVitalsStore.path, "ledger": ledgerPath, "world seed": worldSeedPath,
		"ssh host key": sshHostKeyPath, "duel ladder": mudDuelLadder.path,
	} {
		if filepath.Dir(path) != dir {
			t.Errorf("%s store at %s, want inside the training dir %s", name, path, dir)
		}
	}
	if len(mudCharCache.data) != 0 || len(mudHNM.data) != 0 || len(mudVitalsStore.data) != 0 || len(mudDuelLadder.data) != 0 {
		t.Errorf("training stores are not empty")
	}
	if !trainingMode || !newIdunaClient().IsTraining() {
		t.Errorf("training world would talk to live IDUNA")
	}
}

// TestTrainingBotJoinsAnEmptyWorld: a bot is a headless player; in training its character comes
// from the in-memory IDUNA, fresh at level 1.
func TestTrainingBotJoinsAnEmptyWorld(t *testing.T) {
	withTrainingMode(t)
	oldGW := gw
	t.Cleanup(func() { gw = oldGW })
	gw = initWorld()
	if !gw.iduna.IsTraining() {
		t.Fatalf("world IDUNA client is live")
	}
	out, err := runHeadlessCommand("bot-1", "look")
	if err != nil {
		t.Fatalf("bot could not join: %v", err)
	}
	p := gw.players["headless:bot-1"]
	if p == nil || p.charXP.Level != 1 || p.zoneID != 1 {
		t.Fatalf("bot = %+v, want a fresh level-1 character in zone 1; output:\n%s", p, out)
	}
}

func TestFastForwardTimersFireOnTheGameClockInOrder(t *testing.T) {
	start := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	withFastForward(t, start)
	var fired []string
	gameAfter(1500*time.Millisecond, func() { fired = append(fired, "b") })
	gameAfter(500*time.Millisecond, func() {
		fired = append(fired, "a")
		gameAfter(0, func() { fired = append(fired, "a2") }) // set from a callback, already due
	})
	gameAfter(1500*time.Millisecond, func() { fired = append(fired, "c") })

	runDueGameTimers(ffClock.Now())
	if len(fired) != 0 {
		t.Fatalf("fired before due: %v", fired)
	}
	runDueGameTimers(ffClock.Advance(time.Second))
	if strings.Join(fired, ",") != "a,a2" {
		t.Fatalf("after 1s fired %v, want a,a2", fired)
	}
	runDueGameTimers(ffClock.Advance(time.Second))
	if strings.Join(fired, ",") != "a,a2,b,c" {
		t.Fatalf("after 2s fired %v, want a,a2,b,c", fired)
	}
}

// TestFastForwardStepMovesOneTickAndCompletesACast: each loop moves the game clock one tick, and
// a spell's cast timer completes on game time, with no real seconds passing.
func TestFastForwardStepMovesOneTickAndCompletesACast(t *testing.T) {
	p, _, buf := kitWorld(t, WHM, 10)
	full := initWorld()
	full.players = gw.players
	gw = full
	start := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	withFastForward(t, start)
	p.hp = 1

	gw.mu.Lock()
	beginCast(p, "cure", "", 2500*time.Millisecond)
	gw.mu.Unlock()
	gameStep()
	gameStep()
	if p.castingSpell != "cure" || p.hp > 1+p.maxHP/10 {
		p.w.Flush()
		t.Fatalf("a 2.5s cast resolved after 2 one-second steps (casting %q, hp %d):\n%s", p.castingSpell, p.hp, buf.String())
	}
	gameStep()
	if got := gameclock.Since(start); got != 3*tickRate {
		t.Fatalf("3 steps moved the clock %v, want %v", got, 3*tickRate)
	}
	if p.castingSpell != "" || p.hp < 100 {
		p.w.Flush()
		t.Fatalf("Cure did not land on the third step (casting %q, hp %d):\n%s", p.castingSpell, p.hp, buf.String())
	}
}
