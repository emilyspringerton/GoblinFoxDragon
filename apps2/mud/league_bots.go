package main

// league_bots.go -- AI heroes on the live server, played by the GFD training league's policy (founder 2026-12-12: "can we hook up one
// of the AI's for GFD to get some more action on the server?").
//
// A handful of characters (leagueBotNames, all ending in "Bot" so nobody mistakes them for people) log in as headless players and
// act every few seconds through exactly the interface they were trained on (training_step.go): trainingObs -> the policy ->
// trainingMask -> trainingCommand -> runHeadlessCommand, the path every headless player's command takes. They farm, level, rest,
// wander the zones and take duels a person offers them. They only challenge each other: a bot never challenges a person.
//
// The policy is the IDUNA registry's active GFD checkpoint (NOCK -> GFD -> AI Opponents -> "Set as opponent"), polled every
// minute: when it has a weights blob (BPMW v1, training/gfd_export.py, pushed with every checkpoint since this change) the bots
// switch to it. With no active checkpoint, or one without weights, they play the league's heuristic farmer (leagueHeuristic, a port
// of gfd_env.HeuristicPolicy), so the server has company either way.
//
// STOPGAP (CLAUDE.md "Core deps are PARENA-first"): the MLP forward pass below is hand-written Go. PARENA's copy of this math is
// stdlib/deadweight/bot_brain.prn, but it compiles to C only (Vec/Arena), and the GFD server is Go; BURROW's Go emitter does not
// reach Vec or loops yet. Replace this with the PARENA brain once a Go target can carry it.
//
// Settings: data/league_bots.json ({"count": N, "registry": URL}, shipped with every deploy, so this is where the live server's
// count is set), overridden by --league-bots N / env GFD_LEAGUE_BOTS and --league-bots-registry URL / env GFD_LEAGUE_BOTS_REGISTRY.
// No file and no flag: no bots. The registry defaults to https://okemily.com. At most len(leagueBotNames) bots.

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"dragonsnshit/server/gameclock"
	"dragonsnshit/server/idunaclient"
	"dragonsnshit/server/job"
)

var leagueBotNames = []string{"MossBot", "KestrelBot", "BrindleBot", "SableBot", "QuillBot", "EmberBot", "TallowBot", "RookBot"}

// leagueBotNamesNext is the second generation (founder 2026-12-13: "can we handle adding in 8 new generation bots letting the old
// bots still paly?"). They play beside the first eight, who are unchanged. Where the first generation plays whatever checkpoint
// someone set active, these play the league's newest `main` checkpoint that has weights, highest generation then Elo, picked by
// themselves (leagueBotsSyncNext). With none, they play the heuristic as well. Count: data/league_bots.json "next" / env
// GFD_LEAGUE_BOTS_NEXT.
var leagueBotNamesNext = []string{"FlintBot", "WrenBot", "CinderBot", "MarlBot", "JuniperBot", "OsierBot", "PumiceBot", "TansyBot"}

// isNextGenBotName: name is one of the second generation's.
func isNextGenBotName(name string) bool {
	for _, n := range leagueBotNamesNext {
		if n == name {
			return true
		}
	}
	return false
}

const (
	leagueBotActEvery  = 4 * time.Second  // one decision per bot, the same 4 game seconds a training step covers
	leagueBotSyncEvery = time.Minute      // the registry's active checkpoint
	leagueBotHTTP      = 15 * time.Second // per registry request
)

// ---- the policy: a BPMW v1 MLP ---------------------------------------------------------------------------------------------------

type mlpLayer struct {
	in, out int
	tanh    bool
	w, b    []float32 // w is out x in, row-major (PyTorch nn.Linear)
}

type mlpPolicy struct{ layers []mlpLayer }

// parseBPMW reads the blob training/gfd_export.py writes and checks it maps the GFD observation to the GFD action space.
func parseBPMW(blob []byte) (*mlpPolicy, error) {
	if len(blob) < 12 || string(blob[:4]) != "BPMW" {
		return nil, errors.New("not a BPMW blob")
	}
	if v := binary.LittleEndian.Uint32(blob[4:]); v != 1 {
		return nil, fmt.Errorf("BPMW version %d, want 1", v)
	}
	n := int(binary.LittleEndian.Uint32(blob[8:]))
	if n < 1 || n > 16 {
		return nil, fmt.Errorf("BPMW: %d layers", n)
	}
	off := 12
	m := &mlpPolicy{layers: make([]mlpLayer, n)}
	for i := range m.layers {
		if off+9 > len(blob) {
			return nil, errors.New("BPMW: header cut short")
		}
		l := &m.layers[i]
		l.in, l.out = int(binary.LittleEndian.Uint32(blob[off:])), int(binary.LittleEndian.Uint32(blob[off+4:]))
		l.tanh = blob[off+8] == 1
		if l.in < 1 || l.out < 1 || l.in > 4096 || l.out > 4096 {
			return nil, fmt.Errorf("BPMW: layer %d is %dx%d", i, l.in, l.out)
		}
		if i > 0 && l.in != m.layers[i-1].out {
			return nil, fmt.Errorf("BPMW: layer %d takes %d, the one before gives %d", i, l.in, m.layers[i-1].out)
		}
		off += 9
	}
	f32 := func(k int) ([]float32, error) {
		if off+4*k > len(blob) {
			return nil, errors.New("BPMW: weights cut short")
		}
		out := make([]float32, k)
		for j := range out {
			out[j] = math.Float32frombits(binary.LittleEndian.Uint32(blob[off+4*j:]))
		}
		off += 4 * k
		return out, nil
	}
	for i := range m.layers {
		l := &m.layers[i]
		var err error
		if l.w, err = f32(l.out * l.in); err != nil {
			return nil, err
		}
		if l.b, err = f32(l.out); err != nil {
			return nil, err
		}
	}
	if off != len(blob) {
		return nil, fmt.Errorf("BPMW: %d bytes left over", len(blob)-off)
	}
	if m.layers[0].in != trainingObsDim || m.layers[n-1].out != numTrainingActions {
		return nil, fmt.Errorf("BPMW maps %d -> %d, the GFD spec (%s) is %d -> %d", m.layers[0].in, m.layers[n-1].out,
			trainingSpecVersion, trainingObsDim, numTrainingActions)
	}
	return m, nil
}

// logits runs the actor on one observation.
func (m *mlpPolicy) logits(obs []float64) []float64 {
	x := obs
	for _, l := range m.layers {
		y := make([]float64, l.out)
		for r := 0; r < l.out; r++ {
			s := float64(l.b[r])
			row := l.w[r*l.in : (r+1)*l.in]
			for i, wv := range row {
				s += float64(wv) * x[i]
			}
			if l.tanh {
				s = math.Tanh(s)
			}
			y[r] = s
		}
		x = y
	}
	return x
}

// act is the greedy legal action: MaskablePPO's deterministic predict (the masked logits' argmax; the lowest index wins a tie).
func (m *mlpPolicy) act(obs []float64, mask []bool) int {
	best, bestV := actWait, math.Inf(-1)
	for a, v := range m.logits(obs) {
		if a < len(mask) && mask[a] && v > bestV {
			best, bestV = a, v
		}
	}
	return best
}

// ---- the fallback: the league's heuristic farmer ---------------------------------------------------------------------------------

var trainingObsIndex = func() map[string]int {
	m := map[string]int{}
	for i, n := range trainingObsNames {
		m[n] = i
	}
	return m
}()

// leagueHeuristic is training/gfd_env.py HeuristicPolicy: farm the nearest mob, weapon-skill on full TP, rest when hurt, go home
// when KO'd, take an offered duel when healthy (and in a duel only fight it), and wander when the zone is empty.
func leagueHeuristic(obs []float64, mask []bool, rng *rand.Rand) int {
	o := func(n string) float64 { return obs[trainingObsIndex[n]] }
	hp := o("hp")
	switch {
	case mask[actHome]:
		return actHome
	case mask[actDuelAccept] && hp > 0.7:
		return actDuelAccept
	case o("in_duel") == 1:
		if mask[actWeaponSkill] {
			return actWeaponSkill
		}
		return actWait
	case mask[actWeaponSkill]:
		return actWeaponSkill
	case hp < 0.4 && mask[actStop]:
		return actStop
	case hp < 0.4 && mask[actRest]:
		return actRest
	case o("resting") == 1 && hp < 0.9:
		return actWait
	case o("has_target") == 1:
		return actWait
	case mask[actAttackNearest]:
		return actAttackNearest
	}
	if hp >= 0.9 {
		var exits []int
		for a := actGoNorth; a < numTrainingActions; a++ {
			if mask[a] {
				exits = append(exits, a)
			}
		}
		if len(exits) > 0 {
			return exits[rng.Intn(len(exits))]
		}
	}
	if mask[actRest] {
		return actRest
	}
	return actWait
}

// ---- the bots ----------------------------------------------------------------------------------------------------------------------

type leagueBotsState struct {
	mu       sync.Mutex
	policy   *mlpPolicy // nil: the heuristic
	ckptID   int        // the active checkpoint the policy came from (0: none)
	ckptName string
	charIDs  map[string]string // bot name -> character id
	// the second generation's policy (leagueBotNamesNext): the newest main checkpoint with weights
	nextPolicy *mlpPolicy
	nextID     int
	nextName   string
}

var leagueBots = &leagueBotsState{charIDs: map[string]string{}}

// isLeagueBot: p is one of this server's league bots. Caller holds gw.mu.
func isLeagueBot(p *player) bool {
	if p == nil || !strings.HasPrefix(p.slot, "headless:") {
		return false
	}
	for _, n := range leagueBotNames {
		if p.name == n {
			return true
		}
	}
	return isNextGenBotName(p.name)
}

// startLeagueBots runs n bots against registry until the process exits. Never in training mode (training has its own bots).
func startLeagueBots(n, next int, registry string) {
	if trainingMode {
		return
	}
	n = max(0, min(n, len(leagueBotNames)))
	next = max(0, min(next, len(leagueBotNamesNext)))
	if n+next == 0 {
		return
	}
	names := append(append([]string{}, leagueBotNames[:n]...), leagueBotNamesNext[:next]...)
	fmt.Printf("league bots: %d + %d next generation (%s), policy from %s\n", n, next, strings.Join(names, ", "), registry)
	client := &http.Client{Timeout: leagueBotHTTP}
	go func() {
		for {
			if n > 0 {
				leagueBotsSync(client, registry)
			}
			if next > 0 {
				leagueBotsSyncNext(client, registry)
			}
			time.Sleep(leagueBotSyncEvery)
		}
	}()
	go leagueBotsWalk() // league_bots_travel.go
	go func() {
		rng := rand.New(rand.NewSource(time.Now().UnixNano())) // wallclock: only a seed for the heuristic's wandering
		for {
			for _, name := range names {
				id := leagueBotCharID(name)
				if id == "" {
					continue
				}
				leagueBotAct(id, rng)
			}
			time.Sleep(leagueBotActEvery)
		}
	}()
}

// leagueBotCharID finds (or makes, once) the bot's character, the way a first-time telnet player's character is made.
func leagueBotCharID(name string) string {
	leagueBots.mu.Lock()
	id := leagueBots.charIDs[name]
	leagueBots.mu.Unlock()
	if id != "" {
		return id
	}
	ch, err := gw.iduna.GetCharacterByName(name)
	switch {
	case err == nil:
		id = ch.CharacterID
	case errors.Is(err, idunaclient.ErrNotFound):
		if id, err = gw.iduna.CreateCharacter(mudPlayerIDFor(name), name, job.WAR); err != nil {
			fmt.Printf("league bots: cannot create %s: %v\n", name, err)
			return ""
		}
	default:
		fmt.Printf("league bots: cannot look up %s: %v\n", name, err)
		return ""
	}
	if id == "" {
		fmt.Printf("league bots: IDUNA gave %s no character id\n", name)
		return ""
	}
	leagueBots.mu.Lock()
	leagueBots.charIDs[name] = id
	leagueBots.mu.Unlock()
	return id
}

// leagueBotAct is one decision for one bot: the training step's own observe -> mask -> command, minus the reward bookkeeping.
func leagueBotAct(charID string, rng *rand.Rand) {
	if _, err := runHeadlessCommand(charID, ""); err != nil { // logs the bot in (and home-respawns a KO'd one) if it is not in
		return
	}
	gw.mu.Lock()
	p := gw.players["headless:"+charID]
	if p == nil {
		gw.mu.Unlock()
		return
	}
	leagueBots.mu.Lock()
	pol := leagueBots.policy
	if isNextGenBotName(p.name) {
		pol = leagueBots.nextPolicy
	}
	leagueBots.mu.Unlock()
	now := gameclock.Now()
	leagueBotParty(p, rng, now) // league_bots_party.go: accept invites, sometimes group up with other bots
	cmd := ""
	if !leagueBotTraveling(p) { // league_bots_travel.go: on the way somewhere, it decides nothing else
		leagueBotQuests(p, now) // league_bots_quests.go: hand in a finished quest, or take one from an NPC in the zone
		_, cmd = leagueBotDecide(p, pol, rng)
		cmd = leagueBotPlanTrip(p, leagueBotMoveOn(p, cmd), now)
	}
	mcmd := leagueBotMarket(p, rng) // league_bots_market.go: now and then one `ah` command
	gw.mu.Unlock()
	if cmd != "" {
		_, _ = runHeadlessCommand(charID, cmd)
	}
	if mcmd != "" {
		_, _ = runHeadlessCommand(charID, mcmd)
	}
}

// leagueBotDecide is the bot's action and its MUD command ("" for none). Caller holds gw.mu.
func leagueBotDecide(p *player, pol *mlpPolicy, rng *rand.Rand) (int, string) {
	obs, mask := trainingObs(p), trainingMask(p)
	if op := trainingOtherPlayer(p); !isLeagueBot(op) {
		mask[actChallenge] = false // people are never challenged; they can still challenge a bot, and it may accept
	}
	a := actWait
	if pol != nil {
		a = pol.act(obs, mask)
	} else {
		a = leagueHeuristic(obs, mask, rng)
	}
	return a, trainingCommand(p, a)
}

type leagueCheckpoint struct {
	ID         int     `json:"id"`
	Name       string  `json:"name"`
	Elo        float64 `json:"elo"`
	HasWeights bool    `json:"has_weights"`
	Role       string  `json:"role"`
	Generation int     `json:"generation"`
	Disabled   bool    `json:"is_disabled"`
}

// leagueNewestMain is the newest usable `main` checkpoint in a registry list: has weights, not disabled, highest generation, then
// Elo, then id. nil for none.
func leagueNewestMain(list []leagueCheckpoint) *leagueCheckpoint {
	var best *leagueCheckpoint
	for i := range list {
		c := &list[i]
		if c.Role != "main" || !c.HasWeights || c.Disabled {
			continue
		}
		if best == nil || c.Generation > best.Generation || (c.Generation == best.Generation && (c.Elo > best.Elo ||
			(c.Elo == best.Elo && c.ID > best.ID))) {
			best = c
		}
	}
	return best
}

// leagueBotsSyncNext keeps the second generation on the registry's newest main checkpoint. An unreachable registry leaves the
// current policy alone; none usable puts them on the heuristic.
func leagueBotsSyncNext(client *http.Client, registry string) {
	base := strings.TrimRight(registry, "/") + "/api/v1/game-checkpoints/gfd"
	body, err := leagueGet(client, base)
	if err != nil {
		fmt.Printf("league bots (next): registry: %v\n", err)
		return
	}
	var list []leagueCheckpoint
	if err := json.Unmarshal(body, &list); err != nil {
		fmt.Printf("league bots (next): registry: %v\n", err)
		return
	}
	leagueBots.mu.Lock()
	cur := leagueBots.nextID
	leagueBots.mu.Unlock()
	c := leagueNewestMain(list)
	if c == nil {
		if cur != 0 {
			fmt.Println("league bots (next): no main checkpoint with weights; back to the heuristic")
			leagueBotsSetNextPolicy(nil, 0, "")
		}
		return
	}
	if c.ID == cur {
		return
	}
	blob, err := leagueGet(client, fmt.Sprintf("%s/%d/weights?compress=none", base, c.ID))
	if err != nil {
		fmt.Printf("league bots (next): weights of #%d: %v\n", c.ID, err)
		return
	}
	pol, err := parseBPMW(blob)
	if err != nil {
		fmt.Printf("league bots (next): weights of #%d: %v\n", c.ID, err)
		return
	}
	fmt.Printf("league bots (next): now playing checkpoint #%d %s (generation %d, Elo %.0f)\n", c.ID, c.Name, c.Generation, c.Elo)
	leagueBotsSetNextPolicy(pol, c.ID, c.Name)
}

func leagueBotsSetNextPolicy(p *mlpPolicy, id int, name string) {
	leagueBots.mu.Lock()
	leagueBots.nextPolicy, leagueBots.nextID, leagueBots.nextName = p, id, name
	leagueBots.mu.Unlock()
}

// leagueBotsSync follows the registry's active checkpoint. A registry it cannot reach leaves the current policy alone; an active
// checkpoint cleared (or one without weights) puts the bots back on the heuristic.
func leagueBotsSync(client *http.Client, registry string) {
	base := strings.TrimRight(registry, "/") + "/api/v1/game-checkpoints/gfd"
	body, err := leagueGet(client, base+"/active")
	if err != nil {
		fmt.Printf("league bots: registry: %v\n", err)
		return
	}
	var c *leagueCheckpoint
	if err := json.Unmarshal(body, &c); err != nil {
		fmt.Printf("league bots: registry: %v\n", err)
		return
	}
	leagueBots.mu.Lock()
	cur := leagueBots.ckptID
	leagueBots.mu.Unlock()
	if c == nil || !c.HasWeights {
		if cur != 0 {
			fmt.Println("league bots: no active checkpoint with weights; back to the heuristic")
			leagueBotsSetPolicy(nil, 0, "")
		}
		return
	}
	if c.ID == cur {
		return
	}
	// ?compress=none: the route LZ4-compresses by default (the monorepo's convention, for the native clients that link the codec);
	// the blob is ~28 KB and this server has no LZ4 decoder, so it takes the raw bytes.
	blob, err := leagueGet(client, fmt.Sprintf("%s/%d/weights?compress=none", base, c.ID))
	if err != nil {
		fmt.Printf("league bots: weights of #%d: %v\n", c.ID, err)
		return
	}
	pol, err := parseBPMW(blob)
	if err != nil {
		fmt.Printf("league bots: weights of #%d: %v\n", c.ID, err)
		return
	}
	fmt.Printf("league bots: now playing checkpoint #%d %s (Elo %.0f)\n", c.ID, c.Name, c.Elo)
	leagueBotsSetPolicy(pol, c.ID, c.Name)
}

func leagueBotsSetPolicy(p *mlpPolicy, id int, name string) {
	leagueBots.mu.Lock()
	leagueBots.policy, leagueBots.ckptID, leagueBots.ckptName = p, id, name
	leagueBots.mu.Unlock()
}

func leagueGet(client *http.Client, url string) ([]byte, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	return b, nil
}

// leagueBotsConfig resolves the bot count and registry: a flag/env value wins (count >= 0, registry != ""), then the data file.
// leagueBotsNextConfig is the second generation's count: env GFD_LEAGUE_BOTS_NEXT, else the file's "next", else 0.
func leagueBotsNextConfig(path string) int {
	if v := envInt("GFD_LEAGUE_BOTS_NEXT", -1); v >= 0 {
		return v
	}
	var f struct {
		Next int `json:"next"`
	}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &f)
	}
	return max(0, f.Next)
}

func leagueBotsConfig(path string, count int, registry string) (int, string) {
	var f struct {
		Count    *int   `json:"count"`
		Registry string `json:"registry"`
	}
	if raw, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(raw, &f); err != nil {
			fmt.Printf("league bots: %s: %v\n", path, err)
		}
	}
	if count < 0 {
		count = 0
		if f.Count != nil {
			count = *f.Count
		}
	}
	if registry == "" {
		registry = f.Registry
	}
	if registry == "" {
		registry = "https://okemily.com"
	}
	return count, registry
}

// envOr is os.Getenv with a default; envInt the same for an int (a bad value is the default).
func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if n, err := strconv.Atoi(envOr(k, "")); err == nil {
		return n
	}
	return def
}
