package main

// cozy.go is the first real host for a cosy verb (SHANKPIT docs/2026-12-09/GFD_COZY_MODS_REPORT.md):
// `hug <pine|oak|birch>` at a tree out in the zones. The rules (cooldown, trunk threshold, which line
// the tree says back) are PARENA's cozy_rules.prn, ported in cozy_rules.go.
//
// The trees are Hamr World's, the same split as the druid's Attune: the page finds the tree the hero
// stands at and names it (PARENA sv_trees.prn sp_tree_hug_near -> nk_host_survival.prn surv-hug-cmd),
// a text-MUD player names it themselves. The server cannot see the tree. It owns what it can: the
// gates (not in town, not while fighting, not while knocked out), its own 8 s cooldown, and the
// count, which is per character and persisted in var/mud-cozy.json. A modified client could hug
// thin air every 8 s; the verb has no combat, loot or economy effect, so that is the whole cost.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"dragonsnshit/server/gameclock"
)

// cozyState is a player's cosy record. trees is persisted; the rest is this session's.
type cozyState struct {
	trees   int       // total successful hugs (the same oak twice counts twice)
	lastHug time.Time // for the cooldown
	started bool      // false until the first hug, so the first one is never refused
	day     string    // the game day hugsDay counts, YYYY-MM-DD
	hugsDay int       // hugs on that day: the diminish curve picks a quieter answer
}

type cozySave struct {
	TreesHugged int `json:"trees_hugged"`
}

type cozyStore struct {
	path string
	mu   sync.Mutex
	data map[string]cozySave
}

var mudCozyStore = newCozyStore("var/mud-cozy.json")

func newCozyStore(path string) *cozyStore {
	s := &cozyStore{path: path, data: make(map[string]cozySave)}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &s.data)
	}
	if s.data == nil {
		s.data = make(map[string]cozySave)
	}
	return s
}

func (s *cozyStore) load(charID string) cozySave {
	if charID == "" {
		return cozySave{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data[charID]
}

// save writes the whole file atomically. Best-effort: a failed write never fails the hug.
func (s *cozyStore) save(charID string, v cozySave) bool {
	if charID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[charID] = v
	out, err := json.Marshal(s.data)
	if err != nil {
		return false
	}
	_ = os.MkdirAll(filepath.Dir(s.path), 0755)
	tmp := s.path + ".tmp"
	if os.WriteFile(tmp, out, 0644) != nil {
		return false
	}
	return os.Rename(tmp, s.path) == nil
}

// restoreCozy loads charID's count onto p. Guests (no character) keep an in-memory count only.
func restoreCozy(p *player, charID string) {
	if p == nil {
		return
	}
	p.cozy.trees = mudCozyStore.load(charID).TreesHugged
}

// cozyCooldownLeft is SHANKPIT cozy.h's cozy_cooldown_left: nothing is left before the first hug.
func cozyCooldownLeft(now, last time.Time, started bool, cooldownMs int) int {
	if !started {
		return 0
	}
	left := cooldownMs - int(now.Sub(last)/time.Millisecond)
	if left < 0 {
		return 0
	}
	return left
}

// The six answers, in cozy_rules.prn's order: a wish, a rustle, a bee, an apology, a promise, silence.
// The rule picks the index; the words are this host's.
var cozyHugLines = [6]string{
	"You hug the %s and make a small wish into its bark.",
	"You hug the %s. Somewhere above you, the leaves rustle back.",
	"You hug the %s. A bee drifts past, unbothered, and goes on its way.",
	"You hug the %s and quietly apologise for every axe in the world.",
	"You hug the %s and promise to come back this way.",
	"You hug the %s. It says nothing, which is exactly right.",
}

// cozyHugLine is the answer for this hug. Later hugs in one day (the diminish curve) are quieter.
func cozyHugLine(kind, count, hugsToday int) string {
	line := cozyHugLines[cozyLineIndex(cozyLineCount(), count)]
	s := strings.Replace(line, "%s", druTreeName[kind], 1)
	if cozyHugDiminish(hugsToday) <= 350 {
		s += " It is a quieter thing, after so many today."
	}
	return s
}

func cmdHug(p *player, args []string) {
	if p.homePoint.IsKO {
		p.send("You are in no state to hug anything. Type 'home' first.")
		return
	}
	if p.zoneID == townZoneID {
		p.send("There are no wild trees in town. Hug one out in the zones.")
		return
	}
	if p.combat.TargetMobID != "" {
		p.send("Not while you are fighting.")
		return
	}
	kind := 0
	if len(args) > 0 {
		kind = druTreeKind(args[0])
	}
	if kind == 0 {
		p.send("Hug which tree? Stand at one and hug pine, oak or birch.")
		return
	}
	now := gameclock.Now()
	// The page only names a tree thick enough to hug, so the trunk is taken as whole (1000), the same
	// trust as Attune. The cooldown is the server's own.
	left := cozyCooldownLeft(now, p.cozy.lastHug, p.cozy.started, cozyHugCooldownMs())
	if cozyHugAllowed(1000, left) != 1 {
		p.send("The tree is still settling. Give it a moment.")
		return
	}
	day := now.UTC().Format("2006-01-02")
	if p.cozy.day != day {
		p.cozy.day, p.cozy.hugsDay = day, 0
	}
	p.cozy.trees++
	p.cozy.lastHug = now
	p.cozy.started = true
	if gw != nil {
		if charID := gw.charIDBySlot[p.slot]; charID != "" {
			mudCozyStore.save(charID, cozySave{TreesHugged: p.cozy.trees})
		}
	}
	p.send(cozyHugLine(kind, p.cozy.trees, p.cozy.hugsDay))
	p.cozy.hugsDay++
	if p.cozy.trees == 1 {
		p.send("You have hugged your first tree.")
	} else {
		p.sendf("You have hugged %d trees.", p.cozy.trees)
	}
}

func cmdCozy(p *player) {
	switch p.cozy.trees {
	case 0:
		p.send("You have not hugged a tree yet. Find a pine, an oak or a birch out in the zones: hug <kind>.")
	case 1:
		p.send("You have hugged one tree. The forest remembers.")
	default:
		p.sendf("You have hugged %d trees. The forest remembers.", p.cozy.trees)
	}
}
