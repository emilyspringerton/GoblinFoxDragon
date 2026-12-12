package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/duel"
)

// withLockstep is a --training --fast-forward --lockstep world: an empty world on a manual game
// clock that moves only when a training step says so.
func withLockstep(t *testing.T) {
	t.Helper()
	withTrainingMode(t)
	oldGW, oldLock := gw, lockstep
	oldStats, oldDuels := trainingStats, trainingDuels
	t.Cleanup(func() {
		gw, lockstep = oldGW, oldLock
		trainingStats, trainingDuels = oldStats, oldDuels
	})
	trainingStats = map[string]*trainingBotStats{}
	trainingDuels = map[*duel.State]bool{}
	gw = initWorld()
	withFastForward(t, time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	lockstep = true
}

func step(t *testing.T, actions map[string]int, ticks int) *trainingStepResp {
	t.Helper()
	r, err := trainingStep(trainingStepReq{Actions: actions, Ticks: ticks})
	if err != nil {
		t.Fatalf("step: %v", err)
	}
	for id, v := range r.Bots {
		if v.Error != "" {
			t.Fatalf("bot %s: %s", id, v.Error)
		}
	}
	return r
}

func TestTrainingStepSpecAndFreshBot(t *testing.T) {
	withLockstep(t)
	r := step(t, map[string]int{"bot-a": actWait}, 0)
	if r.Spec != trainingSpecVersion || r.ObsDim != len(trainingObsNames) || r.NActions != numTrainingActions || len(r.Actions) != numTrainingActions {
		t.Fatalf("spec = %s dim %d actions %d", r.Spec, r.ObsDim, r.NActions)
	}
	v := r.Bots["bot-a"]
	if len(v.Obs) != r.ObsDim || len(v.Mask) != r.NActions {
		t.Fatalf("obs %d mask %d", len(v.Obs), len(v.Mask))
	}
	for i, x := range v.Obs {
		if x < -1 || x > 1 {
			t.Errorf("obs[%d] %s = %v, out of range", i, trainingObsNames[i], x)
		}
	}
	if v.Level != 1 || !v.Mask[actWait] || v.Mask[actHome] {
		t.Fatalf("fresh bot: level %d mask %v", v.Level, v.Mask)
	}
}

// TestTrainingStepTimeOnlyMovesOnAStep: under --lockstep the game clock is the trainer's.
func TestTrainingStepTimeOnlyMovesOnAStep(t *testing.T) {
	withLockstep(t)
	t0 := step(t, map[string]int{"bot-a": actWait}, 0).GameTime
	t1 := step(t, map[string]int{"bot-a": actWait}, 0).GameTime
	if t0 != t1 {
		t.Fatalf("clock moved without ticks: %s -> %s", t0, t1)
	}
	t2 := step(t, map[string]int{"bot-a": actWait}, 10).GameTime
	a, _ := time.Parse(time.RFC3339, t0)
	b, _ := time.Parse(time.RFC3339, t2)
	if got := b.Sub(a); got != 10*tickRate {
		t.Fatalf("10 ticks moved the clock %s, want %s", got, 10*tickRate)
	}
}

// TestTrainingStepAMaskedActionIsANoOp: an illegal action runs no command.
func TestTrainingStepAMaskedActionIsANoOp(t *testing.T) {
	withLockstep(t)
	v := step(t, map[string]int{"bot-a": actHome}, 0).Bots["bot-a"]
	if v.Command != "" {
		t.Fatalf("home while not KO'd ran %q", v.Command)
	}
	if _, err := trainingStep(trainingStepReq{Actions: map[string]int{"bot-a": numTrainingActions}}); err == nil {
		t.Fatalf("an out-of-range action was accepted")
	}
	if _, err := trainingStep(trainingStepReq{Actions: map[string]int{"bot-a": 0}, Ticks: trainingMaxTicks + 1}); err == nil {
		t.Fatalf("too many ticks was accepted")
	}
}

// policyFarm is a hand-written baseline: fight the nearest mob, rest when hurt, go home when KO'd.
func policyFarm(v trainingBotView) int {
	hp := v.Obs[2]
	switch {
	case v.Mask[actHome]:
		return actHome
	case v.Mask[actWeaponSkill]:
		return actWeaponSkill
	case hp < 0.4 && v.Mask[actStop]:
		return actStop
	case hp < 0.4 && v.Mask[actRest]:
		return actRest
	case hp < 0.9 && v.Obs[7] == 1: // resting: keep resting
		return actWait
	case v.Obs[8] == 1: // has a target: keep fighting
		return actWait
	case v.Mask[actAttackNearest]:
		return actAttackNearest
	}
	return actWait
}

// TestTrainingStepBotEarnsXPByFighting: the real game loop resolves a bot's fight and pays XP.
func TestTrainingStepBotEarnsXPByFighting(t *testing.T) {
	withLockstep(t)
	r := step(t, map[string]int{"bot-a": actWait}, 0)
	for i := 0; i < 400 && r.Bots["bot-a"].TotalXP == 0; i++ {
		r = step(t, map[string]int{"bot-a": policyFarm(r.Bots["bot-a"])}, 4)
	}
	if r.Bots["bot-a"].TotalXP == 0 {
		t.Fatalf("no XP after 1600 game seconds of fighting: %+v", r.Bots["bot-a"])
	}
}

// TestTrainingStepDuelIsTalliedOnce: challenge, accept, auto-attack until one side wins; the
// result is counted once for each bot.
func TestTrainingStepDuelIsTalliedOnce(t *testing.T) {
	withLockstep(t)
	r := step(t, map[string]int{"bot-a": actWait, "bot-b": actWait}, 0)
	if !r.Bots["bot-a"].Mask[actChallenge] {
		t.Fatalf("bot-a cannot challenge bot-b (zones %d, %d)", r.Bots["bot-a"].ZoneID, r.Bots["bot-b"].ZoneID)
	}
	r = step(t, map[string]int{"bot-a": actChallenge, "bot-b": actWait}, 0)
	if !r.Bots["bot-b"].Mask[actDuelAccept] {
		t.Fatalf("bot-b has no challenge to accept; bot-a ran %q -> %s", r.Bots["bot-a"].Command, r.Bots["bot-a"].Output)
	}
	r = step(t, map[string]int{"bot-a": actWait, "bot-b": actDuelAccept}, 0)
	for i := 0; i < 300; i++ {
		a, b := r.Bots["bot-a"], r.Bots["bot-b"]
		if a.DuelWins+a.DuelLosses > 0 {
			break
		}
		r = step(t, map[string]int{"bot-a": policyFarm(a), "bot-b": policyFarm(b)}, 2)
	}
	a, b := r.Bots["bot-a"], r.Bots["bot-b"]
	if a.DuelWins+a.DuelLosses != 1 || b.DuelWins+b.DuelLosses != 1 || a.DuelWins == b.DuelWins {
		t.Fatalf("duel tally a=%+v b=%+v", a.trainingBotStats, b.trainingBotStats)
	}
	r = step(t, map[string]int{"bot-a": actWait, "bot-b": actWait}, 5)
	if r.Bots["bot-a"].DuelWins+r.Bots["bot-a"].DuelLosses != 1 {
		t.Fatalf("a finished duel was counted again")
	}
}

// TestTrainingStepLeaveStartsFresh: a bot that leaves is gone, and its counters with it.
func TestTrainingStepLeaveStartsFresh(t *testing.T) {
	withLockstep(t)
	step(t, map[string]int{"bot-a": actWait}, 0)
	if _, err := trainingStep(trainingStepReq{Leave: []string{"bot-a"}}); err != nil {
		t.Fatal(err)
	}
	gw.mu.Lock()
	_, there := gw.players["headless:bot-a"]
	gw.mu.Unlock()
	if there {
		t.Fatalf("bot-a still in the world after leave")
	}
}

// TestTrainingStepRefusedOnALiveServer: the endpoint is training-only.
func TestTrainingStepRefusedOnALiveServer(t *testing.T) {
	old := trainingMode
	trainingMode = false
	t.Cleanup(func() { trainingMode = old })
	rec := httptest.NewRecorder()
	trainingStepHandler(rec, httptest.NewRequest("POST", "/api/training/step", strings.NewReader(`{"actions":{"x":0}}`)))
	if rec.Code != 404 {
		t.Fatalf("live server answered %d", rec.Code)
	}
}
