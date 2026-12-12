package main

// The training step: one HTTP round trip moves every bot of a training run (SHANKPIT Dec 9
// plan, section 14, "train on a real GFD server"). Only served under --training.
//
//   POST /api/training/step
//   {"actions": {"<character_id>": <action>, ...}, "ticks": 4, "leave": ["<character_id>", ...]}
//
// Each listed bot (a headless player, created on first use as a fresh level-1 character by the
// training IDUNA) has its action turned into an ordinary MUD command and run through
// runHeadlessCommand -- the same path any headless player takes, so the bot plays the real game.
// Then, under --lockstep, the game advances `ticks` game-loop ticks (gameStep), so the trainer
// owns time and a run is not paced by HTTP. Without --lockstep the free-running fast-forward
// loop keeps ticking and `ticks` is ignored. The reply carries, per bot, the observation, the
// legal-action mask and the counters the reward is made from.
//
// "leave" disconnects bots first (an episode's end): the next step under a new character_id
// starts a fresh character.
//
// The observation and action layout is versioned (trainingSpecVersion); the Python side
// (training/gfd_env.py) checks the version and sizes in the reply instead of hard-coding them.
//
// Training never writes balance data: this only reads game state and issues player commands.

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	combatTp "dragonsnshit/server/combat"
	"dragonsnshit/server/duel"
	"dragonsnshit/server/gameclock"
	"dragonsnshit/server/mob"
)

const trainingSpecVersion = "gfd-v1"

// The action space: a fixed list of player intents. Targets are chosen by rule (nearest live
// mob, nearest other player), so the space stays small and fixed whatever is in the zone.
const (
	actWait          = iota // do nothing this step
	actAttackNearest        // attack the nearest live, targetable mob in the zone
	actAttackWeakest        // attack the live, targetable mob with the least HP
	actWeaponSkill          // ws on the current target (needs 1000 TP)
	actRest                 // rest to recover HP/MP
	actCure                 // cast cure on self
	actStop                 // stop attacking
	actHome                 // return to the Home Point (only when KO'd)
	actChallenge            // challenge the nearest other player in the zone to a duel
	actDuelAccept           // accept a pending challenge
	actGoNorth
	actGoSouth
	actGoEast
	actGoWest
	actGoUp
	actGoDown
	numTrainingActions
)

var trainingActionNames = [numTrainingActions]string{
	"wait", "attack_nearest", "attack_weakest", "weapon_skill", "rest", "cure", "stop", "home",
	"duel_challenge", "duel_accept", "go_north", "go_south", "go_east", "go_west", "go_up", "go_down",
}

var trainingGoDirs = [...]string{"north", "south", "east", "west", "up", "down"}

// The observation: trainingObsDim floats, every one in [0, 1] (or -1..1 where marked).
var trainingObsNames = []string{
	"level", "level_progress", "hp", "mp", "has_mp", "tp", "ko", "resting",
	"has_target", "target_hp", "target_dist",
	"mobs_in_zone", "nearest_mob_hp", "nearest_mob_dist", "weakest_mob_hp",
	"in_duel", "duel_pending_for_me", "duel_pending_from_me", "duel_opp_hp",
	"other_player_in_zone", "other_player_hp", "other_player_level_diff",
	"exit_north", "exit_south", "exit_east", "exit_west", "exit_up", "exit_down",
	"in_town",
}

var trainingObsDim = len(trainingObsNames)

const (
	trainingCureMP   = 8                      // the least MP cure is offered at
	trainingWSTP     = combatTp.TPWSThreshold // a weapon skill's TP
	trainingDistNorm = 60.0                   // distances are divided by this and clamped to 1
	trainingMaxTicks = 60                     // the most ticks one step may advance
)

// trainingDuelTally counts each bot's finished duels once. A duel's *duel.State is kept from
// when it is first seen until it is Done.
var trainingDuels = map[*duel.State]bool{}

type trainingBotStats struct {
	DuelWins   int `json:"duel_wins"`
	DuelLosses int `json:"duel_losses"`
	KOs        int `json:"kos"`
	wasKO      bool
}

var trainingStats = map[string]*trainingBotStats{} // slot -> counters

type trainingStepReq struct {
	Actions map[string]int `json:"actions"`
	Ticks   int            `json:"ticks"`
	Leave   []string       `json:"leave"`
}

type trainingBotView struct {
	Obs     []float64 `json:"obs"`
	Mask    []bool    `json:"mask"`
	Level   int       `json:"level"`
	TotalXP int       `json:"total_xp"`
	ZoneID  int       `json:"zone"`
	Name    string    `json:"name"`
	Command string    `json:"command"`
	Output  string    `json:"output,omitempty"`
	Error   string    `json:"error,omitempty"`
	trainingBotStats
}

type trainingStepResp struct {
	Spec     string                     `json:"spec"`
	ObsDim   int                        `json:"obs_dim"`
	NActions int                        `json:"n_actions"`
	ObsNames []string                   `json:"obs_names"`
	Actions  []string                   `json:"action_names"`
	GameTime string                     `json:"game_time"`
	Bots     map[string]trainingBotView `json:"bots"`
}

// lockstep is set by --lockstep: the game advances only on a training step.
var lockstep bool

func clamp01(v float64) float64 { return math.Max(0, math.Min(1, v)) }

func frac(a, b int) float64 {
	if b <= 0 {
		return 0
	}
	return clamp01(float64(a) / float64(b))
}

func planarDist(a, b mob.Pos) float64 {
	dx, dz := a.X-b.X, a.Z-b.Z
	return math.Sqrt(dx*dx + dz*dz)
}

// trainingMobs returns the zone's live, targetable mobs, nearest first. Notorious monsters are
// left out: a fresh character cannot fight one, and the action space has no way to pick them.
func trainingMobs(p *player) []*mob.Mob {
	reg := gw.mobRegs[p.zoneID]
	if reg == nil {
		return nil
	}
	var out []*mob.Mob
	for _, id := range reg.All() {
		m, ok := reg.Get(id)
		if !ok || m.State == mob.StateDead || m.State == mob.StateBurrowed || strings.HasPrefix(id, "nm-") {
			continue
		}
		out = append(out, m)
	}
	sort.SliceStable(out, func(i, j int) bool {
		di, dj := planarDist(p.pos, out[i].Pos), planarDist(p.pos, out[j].Pos)
		if di != dj {
			return di < dj
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func weakestMob(ms []*mob.Mob) *mob.Mob {
	var w *mob.Mob
	for _, m := range ms {
		if w == nil || m.HP < w.HP || (m.HP == w.HP && m.ID < w.ID) {
			w = m
		}
	}
	return w
}

// trainingOtherPlayer is the nearest other player in p's zone (by slot order on a tie).
func trainingOtherPlayer(p *player) *player {
	var best *player
	bestD := math.Inf(1)
	slots := make([]string, 0, len(gw.players))
	for s := range gw.players {
		slots = append(slots, s)
	}
	sort.Strings(slots)
	for _, s := range slots {
		op := gw.players[s]
		if op == p || op.zoneID != p.zoneID {
			continue
		}
		if d := planarDist(p.pos, op.pos); d < bestD {
			best, bestD = op, d
		}
	}
	return best
}

// trainingMask is the legal-action mask for p. Caller holds gw.mu.
func trainingMask(p *player) []bool {
	m := make([]bool, numTrainingActions)
	ko := p.homePoint.IsKO
	active := gw.duelMgr.ActiveDuel(p.slot)
	m[actWait] = true
	if ko {
		m[actHome] = true
		return m
	}
	mobs := trainingMobs(p)
	hasTarget := p.combat.TargetMobID != ""
	m[actAttackNearest] = len(mobs) > 0 && active == nil
	m[actAttackWeakest] = len(mobs) > 0 && active == nil
	m[actWeaponSkill] = hasTarget && p.tp != nil && p.tp.Current >= trainingWSTP // ws needs a mob target
	m[actRest] = !p.isResting && !hasTarget && active == nil
	m[actCure] = p.maxMP > 0 && p.mp >= trainingCureMP && p.hp < p.maxHP
	m[actStop] = hasTarget
	if op := trainingOtherPlayer(p); op != nil && !gw.duelMgr.InDuel(p.slot) && !gw.duelMgr.InDuel(op.slot) && !op.homePoint.IsKO {
		m[actChallenge] = true
	}
	m[actDuelAccept] = gw.duelMgr.PendingFor(p.slot) != nil
	if active == nil {
		ex := exits[p.zoneID]
		for i, d := range trainingGoDirs {
			_, ok := ex[d]
			m[actGoNorth+i] = ok
		}
	}
	return m
}

// trainingCommand is the MUD command for action a, or "" for none. Caller holds gw.mu.
func trainingCommand(p *player, a int) string {
	switch a {
	case actAttackNearest:
		if ms := trainingMobs(p); len(ms) > 0 {
			return "attack " + ms[0].ID
		}
	case actAttackWeakest:
		if w := weakestMob(trainingMobs(p)); w != nil {
			return "attack " + w.ID
		}
	case actWeaponSkill:
		return "ws"
	case actRest:
		return "rest"
	case actCure:
		return "cast cure"
	case actStop:
		return "stop"
	case actHome:
		return "home"
	case actChallenge:
		if op := trainingOtherPlayer(p); op != nil {
			return "duel " + op.name
		}
	case actDuelAccept:
		return "duel-accept"
	case actGoNorth, actGoSouth, actGoEast, actGoWest, actGoUp, actGoDown:
		return "go " + trainingGoDirs[a-actGoNorth]
	}
	return ""
}

// trainingObs is p's observation. Caller holds gw.mu.
func trainingObs(p *player) []float64 {
	o := make([]float64, 0, trainingObsDim)
	b := func(v bool) float64 {
		if v {
			return 1
		}
		return 0
	}
	lvl, prog := 1, 0.0
	if p.charXP != nil {
		lvl, prog = p.charXP.Level, p.charXP.Progress()
	}
	tp := 0
	if p.tp != nil {
		tp = p.tp.Current
	}
	o = append(o, clamp01(float64(lvl)/75), clamp01(prog), frac(p.hp, p.maxHP), frac(p.mp, p.maxMP), b(p.maxMP > 0),
		clamp01(float64(tp)/float64(combatTp.TPCap)), b(p.homePoint.IsKO), b(p.isResting))

	var target *mob.Mob
	if id := p.combat.TargetMobID; id != "" {
		if reg := gw.mobRegs[p.zoneID]; reg != nil {
			if m, ok := reg.Get(id); ok && m.State != mob.StateDead {
				target = m
			}
		}
	}
	if target != nil {
		o = append(o, 1, frac(target.HP, target.MaxHP), clamp01(planarDist(p.pos, target.Pos)/trainingDistNorm))
	} else {
		o = append(o, 0, 0, 1)
	}

	mobs := trainingMobs(p)
	o = append(o, clamp01(float64(len(mobs))/10))
	if len(mobs) > 0 {
		o = append(o, frac(mobs[0].HP, mobs[0].MaxHP), clamp01(planarDist(p.pos, mobs[0].Pos)/trainingDistNorm))
		w := weakestMob(mobs)
		o = append(o, frac(w.HP, w.MaxHP))
	} else {
		o = append(o, 0, 1, 0)
	}

	active := gw.duelMgr.ActiveDuel(p.slot)
	oppHP := 0.0
	if active != nil {
		opp := active.Challenger
		if opp == p.slot {
			opp = active.Defender
		}
		if op := gw.players[opp]; op != nil {
			oppHP = frac(op.hp, op.maxHP)
		}
	}
	pendingFromMe := false
	for _, op := range gw.players {
		if st := gw.duelMgr.PendingFor(op.slot); st != nil && st.Challenger == p.slot {
			pendingFromMe = true
		}
	}
	o = append(o, b(active != nil), b(gw.duelMgr.PendingFor(p.slot) != nil), b(pendingFromMe), oppHP)

	if op := trainingOtherPlayer(p); op != nil {
		olvl := 1
		if op.charXP != nil {
			olvl = op.charXP.Level
		}
		o = append(o, 1, frac(op.hp, op.maxHP), math.Max(-1, math.Min(1, float64(olvl-lvl)/10)))
	} else {
		o = append(o, 0, 0, 0)
	}

	ex := exits[p.zoneID]
	for _, d := range trainingGoDirs {
		_, ok := ex[d]
		o = append(o, b(ok))
	}
	o = append(o, b(p.zoneID == 0))
	return o
}

// trainingTally updates each bot's duel and KO counters. Caller holds gw.mu.
func trainingTally() {
	for slot, p := range gw.players {
		if !strings.HasPrefix(slot, "headless:") {
			continue
		}
		s := trainingStats[slot]
		if s == nil {
			s = &trainingBotStats{}
			trainingStats[slot] = s
		}
		if st := gw.duelMgr.ActiveDuel(slot); st != nil {
			trainingDuels[st] = true
		}
		if p.homePoint.IsKO && !s.wasKO {
			s.KOs++
		}
		s.wasKO = p.homePoint.IsKO
	}
	for st := range trainingDuels {
		if st.Phase != duel.PhaseDone {
			continue
		}
		delete(trainingDuels, st)
		if w := trainingStats[st.Winner]; w != nil {
			w.DuelWins++
		}
		if l := trainingStats[st.Loser]; l != nil {
			l.DuelLosses++
		}
	}
}

func trainingStepHandler(w http.ResponseWriter, r *http.Request) {
	if !trainingMode {
		http.Error(w, "training step is only served by a --training server", http.StatusNotFound)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req trainingStepReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request: "+err.Error(), http.StatusBadRequest)
		return
	}
	resp, err := trainingStep(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// trainingStep runs one step. Bots act in character_id order, so a step is reproducible.
func trainingStep(req trainingStepReq) (*trainingStepResp, error) {
	if req.Ticks < 0 || req.Ticks > trainingMaxTicks {
		return nil, fmt.Errorf("ticks must be 0..%d", trainingMaxTicks)
	}
	for id, a := range req.Actions {
		if id == "" || a < 0 || a >= numTrainingActions {
			return nil, fmt.Errorf("bad action %d for %q", a, id)
		}
	}
	if len(req.Leave) > 0 {
		gw.mu.Lock()
		for _, id := range req.Leave {
			slot := "headless:" + id
			if p := gw.players[slot]; p != nil {
				disconnectHeadlessSession(slot, p)
			}
			delete(trainingStats, slot)
		}
		gw.mu.Unlock()
	}

	ids := make([]string, 0, len(req.Actions))
	for id := range req.Actions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make(map[string]trainingBotView, len(ids))
	for _, id := range ids {
		// Make sure the bot exists (a fresh character on first use), then pick its command
		// under the lock and run it the way any headless player's command runs.
		if _, err := runHeadlessCommand(id, ""); err != nil {
			views[id] = trainingBotView{Error: err.Error()}
			continue
		}
		gw.mu.Lock()
		p := gw.players["headless:"+id]
		cmd := ""
		if p != nil && trainingMask(p)[req.Actions[id]] {
			cmd = trainingCommand(p, req.Actions[id])
		}
		gw.mu.Unlock()
		v := trainingBotView{Command: cmd}
		if cmd != "" {
			out, err := runHeadlessCommand(id, cmd)
			v.Output = out
			if err != nil {
				v.Error = err.Error()
			}
		}
		views[id] = v
	}

	if lockstep {
		for i := 0; i < req.Ticks; i++ {
			gameStep()
			gw.mu.Lock()
			trainingTally()
			gw.mu.Unlock()
		}
	}

	gw.mu.Lock()
	defer gw.mu.Unlock()
	trainingTally()
	for _, id := range ids {
		v := views[id]
		p := gw.players["headless:"+id]
		if p == nil {
			if v.Error == "" {
				v.Error = "bot is not in the world"
			}
			views[id] = v
			continue
		}
		v.Obs, v.Mask, v.Name, v.ZoneID = trainingObs(p), trainingMask(p), p.name, p.zoneID
		if p.charXP != nil {
			v.Level, v.TotalXP = p.charXP.Level, p.charXP.TotalXP
		}
		if s := trainingStats["headless:"+id]; s != nil {
			v.trainingBotStats = *s
		}
		views[id] = v
	}
	return &trainingStepResp{
		Spec: trainingSpecVersion, ObsDim: trainingObsDim, NActions: numTrainingActions,
		ObsNames: trainingObsNames, Actions: trainingActionNames[:],
		GameTime: gameclockNowString(), Bots: views,
	}, nil
}

func gameclockNowString() string { return gameclock.Now().UTC().Format(time.RFC3339) }
