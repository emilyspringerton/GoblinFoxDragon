package main

// league_bots_test.go -- the live server's league bots (league_bots.go).
//
//   go test ./apps2/mud -run 'TestLeague|TestBPMW'

import (
	"dragonsnshit/server/gameclock"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

const leagueTestBlob = "testdata/gfd_policy_main_g10.bin"

// TestBPMWMatchesTorch: the Go forward pass picks torch's greedy masked action. The blob and the cases are the real MAIN gen-10
// checkpoint of the first live GFD league run (IDUNA checkpoint #22), exported by training/gfd_export.py --fixture.
func TestBPMWMatchesTorch(t *testing.T) {
	blob, err := os.ReadFile(leagueTestBlob)
	if err != nil {
		t.Fatal(err)
	}
	pol, err := parseBPMW(blob)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("testdata/gfd_policy_main_g10_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Obs    []float64 `json:"obs"`
		Mask   []bool    `json:"mask"`
		Action int       `json:"action"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 32 {
		t.Fatalf("only %d cases", len(cases))
	}
	for i, c := range cases {
		if got := pol.act(c.Obs, c.Mask); got != c.Action {
			t.Errorf("case %d: Go picks %d (%s), torch %d (%s)", i, got, trainingActionNames[got], c.Action, trainingActionNames[c.Action])
		}
		if !c.Mask[pol.act(c.Obs, c.Mask)] {
			t.Errorf("case %d: an illegal action", i)
		}
	}
}

// TestBPMWRejects: a blob that is not a GFD policy is refused, never half-loaded.
func TestBPMWRejects(t *testing.T) {
	blob, _ := os.ReadFile(leagueTestBlob)
	for name, b := range map[string][]byte{
		"empty":     nil,
		"magic":     append([]byte("XXXX"), blob[4:]...),
		"truncated": blob[:len(blob)-4],
		"trailing":  append(append([]byte{}, blob...), 0, 0, 0, 0),
	} {
		if _, err := parseBPMW(b); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// a well-formed BPMW for another game's sizes (D2: 58 -> 5)
	other := []byte("BPMW\x01\x00\x00\x00\x01\x00\x00\x00")
	other = append(other, 58, 0, 0, 0, 5, 0, 0, 0, 0)
	other = append(other, make([]byte, 4*(58*5+5))...)
	if _, err := parseBPMW(other); err == nil || !strings.Contains(err.Error(), "GFD spec") {
		t.Errorf("a 58 -> 5 policy: %v", err)
	}
}

// leagueBotsRun plays the named bots for rounds decisions each, 4 game ticks apart (the live loop's 4 seconds), and returns the
// highest level any of them reached.
func leagueBotsRun(t *testing.T, names []string, rounds int) int {
	t.Helper()
	rng := rand.New(rand.NewSource(7))
	ids := map[string]string{}
	for _, n := range names {
		id := leagueBotCharID(n)
		if id == "" {
			t.Fatalf("no character for %s", n)
		}
		ids[n] = id
	}
	for r := 0; r < rounds; r++ {
		for _, n := range names {
			leagueBotAct(ids[n], rng)
		}
		for k := 0; k < 4; k++ {
			gameStep()
			leagueBotsWalkOnce(gameclock.Now()) // league_bots_travel.go: the walking goroutine's step, in lockstep
		}
	}
	best := 0
	gw.mu.Lock()
	defer gw.mu.Unlock()
	for _, id := range ids {
		if p := gw.players["headless:"+id]; p != nil && p.charXP != nil && p.charXP.Level > best {
			best = p.charXP.Level
		}
	}
	return best
}

func withLeagueBots(t *testing.T) {
	withLockstep(t)
	old := leagueBots
	leagueBots = &leagueBotsState{charIDs: map[string]string{}}
	t.Cleanup(func() { leagueBots = old })
}

// TestLeagueBotsHeuristicPlays: with no policy the bots play the league's heuristic, and it levels them.
func TestLeagueBotsHeuristicPlays(t *testing.T) {
	withLeagueBots(t)
	lv := leagueBotsRun(t, leagueBotNames[:2], 300)
	t.Logf("heuristic bots: level %d after 300 decisions (20 game minutes)", lv)
	if lv < 3 {
		t.Fatalf("heuristic bots reached level %d in 300 decisions", lv)
	}
}

// TestLeagueBotsFollowTheRegistry: the bots load the active checkpoint's weights, play with them (and level), and go back to the
// heuristic when the active checkpoint is cleared.
func TestLeagueBotsFollowTheRegistry(t *testing.T) {
	withLeagueBots(t)
	blob, _ := os.ReadFile(leagueTestBlob)
	active := `{"id":22,"name":"main_20261212","elo":1025,"has_weights":true}`
	weightsHits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/game-checkpoints/gfd/active":
			fmt.Fprint(w, active)
		case "/api/v1/game-checkpoints/gfd/22/weights":
			if r.URL.Query().Get("compress") != "none" { // IDUNA's default is LZ4, which the bots cannot read
				w.Write([]byte("lz4-framed bytes"))
				return
			}
			weightsHits++
			w.Write(blob)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	leagueBotsSync(srv.Client(), srv.URL)
	if leagueBots.policy == nil || leagueBots.ckptID != 22 {
		t.Fatalf("policy not loaded: id %d", leagueBots.ckptID)
	}
	leagueBotsSync(srv.Client(), srv.URL)
	if weightsHits != 1 {
		t.Errorf("the same active checkpoint was downloaded %d times", weightsHits)
	}
	lv := leagueBotsRun(t, leagueBotNames[:2], 300)
	t.Logf("policy bots (checkpoint #22): level %d after 300 decisions (20 game minutes)", lv)
	if lv < 3 {
		t.Fatalf("policy bots reached level %d in 300 decisions", lv)
	}

	active = "null"
	leagueBotsSync(srv.Client(), srv.URL)
	if leagueBots.policy != nil || leagueBots.ckptID != 0 {
		t.Fatal("a cleared active checkpoint did not put the bots back on the heuristic")
	}
	active = `{"id":30,"name":"no-weights","elo":1500,"has_weights":false}`
	leagueBotsSync(srv.Client(), srv.URL)
	if leagueBots.policy != nil {
		t.Fatal("a checkpoint without weights was loaded")
	}
}

// TestLeagueBotsNeverChallengePeople: a person in the zone is never challenged, a fellow bot may be, and a person's challenge can
// be accepted.
func TestLeagueBotsNeverChallengePeople(t *testing.T) {
	withLeagueBots(t)
	bot := leagueBotCharID(leagueBotNames[0])
	if _, err := runHeadlessCommand(bot, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := runHeadlessCommand("person-1", ""); err != nil { // an ordinary headless player (the Town GUI's kind)
		t.Fatal(err)
	}
	gw.mu.Lock()
	p := gw.players["headless:"+bot]
	human := gw.players["headless:person-1"]
	human.zoneID, human.pos = p.zoneID, p.pos
	if !trainingMask(p)[actChallenge] {
		gw.mu.Unlock()
		t.Fatal("setup: the training mask does not offer a challenge")
	}
	// a "policy" that always wants to challenge: the challenge logit far above everything
	pol := &mlpPolicy{layers: []mlpLayer{{in: trainingObsDim, out: numTrainingActions, w: make([]float32, trainingObsDim*numTrainingActions), b: make([]float32, numTrainingActions)}}}
	pol.layers[0].b[actChallenge] = 100
	a, cmd := leagueBotDecide(p, pol, rand.New(rand.NewSource(1)))
	gw.mu.Unlock()
	if a == actChallenge || strings.HasPrefix(cmd, "duel ") {
		t.Fatalf("a bot challenged a person: %d %q", a, cmd)
	}

	// another bot nearer than the person: now the challenge is allowed
	bot2 := leagueBotCharID(leagueBotNames[1])
	if _, err := runHeadlessCommand(bot2, ""); err != nil {
		t.Fatal(err)
	}
	gw.mu.Lock()
	p2 := gw.players["headless:"+bot2]
	p2.zoneID, p2.pos = p.zoneID, p.pos
	human.pos.X += 50
	a, cmd = leagueBotDecide(p, pol, rand.New(rand.NewSource(1)))
	gw.mu.Unlock()
	if a != actChallenge || cmd != "duel "+leagueBotNames[1] {
		t.Fatalf("a bot did not challenge the bot next to it: %d %q", a, cmd)
	}
}

// TestLeagueBotsConfig: the flag/env wins, then data/league_bots.json, then nothing (no bots). The shipped file turns them on.
func TestLeagueBotsConfig(t *testing.T) {
	dir := t.TempDir()
	f := dir + "/lb.json"
	os.WriteFile(f, []byte(`{"count": 3, "registry": "https://iduna.example"}`), 0o644)
	if n, r := leagueBotsConfig(f, -1, ""); n != 3 || r != "https://iduna.example" {
		t.Errorf("file: %d %s", n, r)
	}
	if n, r := leagueBotsConfig(f, 0, "http://x"); n != 0 || r != "http://x" {
		t.Errorf("flags override: %d %s", n, r)
	}
	if n, r := leagueBotsConfig(dir+"/missing.json", -1, ""); n != 0 || r != "https://okemily.com" {
		t.Errorf("no file: %d %s", n, r)
	}
	if n, _ := leagueBotsConfig("../../data/league_bots.json", -1, ""); n < 1 || n > len(leagueBotNames) {
		t.Errorf("the shipped data/league_bots.json asks for %d bots", n)
	}
}

// TestLeagueBotsNextGeneration: a second generation of eight plays beside the first. They are league bots everywhere a bot is
// recognised, they follow the registry's newest main checkpoint with weights (not the active one), and the shipped config runs
// both generations.
func TestLeagueBotsNextGeneration(t *testing.T) {
	withLeagueBots(t)
	for _, n := range leagueBotNamesNext {
		if !strings.HasSuffix(n, "Bot") || !isLeagueBotName(n) || !isNextGenBotName(n) {
			t.Errorf("%s: a next-generation name must end in Bot and be recognised as a bot", n)
		}
		for _, old := range leagueBotNames {
			if n == old {
				t.Errorf("%s is in both generations", n)
			}
		}
	}
	if isNextGenBotName(leagueBotNames[0]) {
		t.Error("a first-generation bot counted as next generation")
	}

	list := []leagueCheckpoint{
		{ID: 43, Role: "main", Generation: 45, Elo: 2345, HasWeights: false},
		{ID: 37, Role: "main", Generation: 35, Elo: 2461, HasWeights: true},
		{ID: 40, Role: "main", Generation: 40, Elo: 1949, HasWeights: true},
		{ID: 42, Role: "league_exploiter", Generation: 40, Elo: 2309, HasWeights: true},
		{ID: 46, Role: "main", Generation: 50, Elo: 2600, HasWeights: true, Disabled: true},
	}
	if c := leagueNewestMain(list); c == nil || c.ID != 40 {
		t.Fatalf("newest usable main: %+v, want #40 (gen 40: #43 has no weights, #46 is disabled, #42 is not main)", c)
	}
	if leagueNewestMain(list[:1]) != nil {
		t.Fatal("no weights anywhere: no checkpoint")
	}

	blob, _ := os.ReadFile(leagueTestBlob)
	body := `[{"id":22,"name":"main_g12","role":"main","generation":12,"elo":1025,"has_weights":true},
	          {"id":9,"name":"main_g8","role":"main","generation":8,"elo":1400,"has_weights":true}]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/game-checkpoints/gfd":
			fmt.Fprint(w, body)
		case "/api/v1/game-checkpoints/gfd/22/weights":
			w.Write(blob)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	leagueBotsSyncNext(srv.Client(), srv.URL)
	if leagueBots.nextPolicy == nil || leagueBots.nextID != 22 || leagueBots.policy != nil {
		t.Fatalf("next generation on #%d (policy %v); first generation's policy must be untouched (%v)", leagueBots.nextID,
			leagueBots.nextPolicy != nil, leagueBots.policy != nil)
	}
	lv := leagueBotsRun(t, leagueBotNamesNext[:2], 300)
	t.Logf("next-generation bots (checkpoint #22): level %d after 300 decisions", lv)
	if lv < 3 {
		t.Fatalf("next-generation bots reached level %d", lv)
	}
	body = `[]`
	leagueBotsSyncNext(srv.Client(), srv.URL)
	if leagueBots.nextPolicy != nil {
		t.Fatal("with no main checkpoint left the next generation goes back to the heuristic")
	}

	if n := leagueBotsNextConfig("../../data/league_bots.json"); n != len(leagueBotNamesNext) {
		t.Errorf("the shipped config runs %d next-generation bots, want %d", n, len(leagueBotNamesNext))
	}
	t.Setenv("GFD_LEAGUE_BOTS_NEXT", "2")
	if n := leagueBotsNextConfig("../../data/league_bots.json"); n != 2 {
		t.Errorf("the env overrides: %d", n)
	}
}
