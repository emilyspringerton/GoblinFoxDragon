package main

// duel_ladder.go -- duel ratings that survive restarts and reconnects (SHANKPIT Dec 9 plan, section 14b, step 1).
//
// duel.Manager keys everything by session slot, so its Ratings map was wiped by every restart and a player who
// reconnected got a new slot and a fresh 1000. The ladder keys by IDUNA character_id instead: duel.Manager's
// OnResult hook (fired once per duel that ends with a winner) maps the two slots to their characters through
// gw.charIDBySlot and records rating, wins and losses here. The store is a JSON file under var/ like the other
// MUD stores (vitals, quests), written atomically after every result; --training points it at the run's scratch
// directory.
//
// A duel where either side has no character_id (a guest) is unrated: there is nothing durable to hang a rating
// on. Anti-abuse (plan 14b step 6) leaves a duel unrated, and says why, when it lasted under duelMinLength from
// accept to end (an instant forfeit), when the same two characters already had duelPairLimit rated duels within
// duelPairWindow (farming each other), or when a fighter sent no input at all for duelIdleWindow before the end
// (an AFK punching bag; auto-attack would otherwise win or lose for them). "Headless" is not a rule by itself:
// the browser Town GUI is a headless session, so it would unrate most web players; registered league bots get
// their own flag with the bot ladder (plan section 14). Ratings are Elo (duel.EloWin: K 32, start 1500), the bot training league's formula and scale, so beating
// a stronger player pays more and trained bots can later sit on the same ladder.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"dragonsnshit/server/duel"
	"dragonsnshit/server/gameclock"
)

// duelStartRating is every character's rating before its first rated duel.
const duelStartRating = duel.EloStart

// Anti-abuse limits.
const (
	duelMinLength  = 10 * time.Second
	duelPairLimit  = 3
	duelPairWindow = 24 * time.Hour
	duelIdleWindow = 2 * time.Minute
)

// duelRecord is one character's ladder entry.
type duelRecord struct {
	Name     string    `json:"name"` // last name seen, for the leaderboard while the character is offline
	Rating   int       `json:"rating"`
	Wins     int       `json:"wins"`
	Losses   int       `json:"losses"`
	LastDuel time.Time `json:"last_duel"`
}

// duelResult is what one finished duel did to the ladder.
type duelResult struct {
	Rated                     bool
	Unrated                   string // why not, when !Rated
	WinnerDelta, LoserDelta   int
	WinnerRating, LoserRating int
	WinnerCharID, LoserCharID string
}

type duelLadderStore struct {
	path string
	mu   sync.Mutex
	data map[string]duelRecord
	// pairs: pairKey -> when each rated duel between those two characters ended (pruned to duelPairWindow).
	pairs map[string][]time.Time
	// results remembers the outcome of each recently finished duel for the messages that announce it.
	results map[*duel.State]duelResult
}

var mudDuelLadder = newDuelLadderStore("var/mud-duels.json")

// duelLadderFile is the on-disk shape.
type duelLadderFile struct {
	Players map[string]duelRecord  `json:"players"`
	Pairs   map[string][]time.Time `json:"pairs"`
}

func newDuelLadderStore(path string) *duelLadderStore {
	s := &duelLadderStore{path: path, results: map[*duel.State]duelResult{}}
	if raw, err := os.ReadFile(path); err == nil {
		var f duelLadderFile
		if json.Unmarshal(raw, &f) == nil && f.Players != nil {
			s.data, s.pairs = f.Players, f.Pairs
		} else {
			_ = json.Unmarshal(raw, &s.data) // the first format: a bare players map
		}
	}
	if s.data == nil {
		s.data = map[string]duelRecord{}
	}
	if s.pairs == nil {
		s.pairs = map[string][]time.Time{}
	}
	return s
}

func pairKey(a, b string) string {
	if a > b {
		a, b = b, a
	}
	return a + "|" + b
}

// recentPairDuels prunes and counts the rated duels between a and b within duelPairWindow of now. Caller holds mu.
func (s *duelLadderStore) recentPairDuels(a, b string, now time.Time) int {
	k := pairKey(a, b)
	kept := s.pairs[k][:0]
	for _, t := range s.pairs[k] {
		if now.Sub(t) < duelPairWindow {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(s.pairs, k)
	} else {
		s.pairs[k] = kept
	}
	return len(kept)
}

// get returns a character's record; one that never dueled is at the start rating.
func (s *duelLadderStore) get(charID string) duelRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.data[charID]; ok {
		return r
	}
	return duelRecord{Rating: duelStartRating}
}

// record applies one decisive duel between two characters and saves the file. An empty id on either side,
// or a pair already at its limit, leaves the ladder alone and returns an unrated result.
func (s *duelLadderStore) record(winnerID, winnerName, loserID, loserName string, now time.Time) duelResult {
	if winnerID == "" || loserID == "" || winnerID == loserID {
		return duelResult{Unrated: "both fighters need a saved character", WinnerCharID: winnerID, LoserCharID: loserID}
	}
	s.mu.Lock()
	if s.recentPairDuels(winnerID, loserID, now) >= duelPairLimit {
		s.mu.Unlock()
		return duelResult{Unrated: fmt.Sprintf("you two already had %d rated duels in the last %d hours", duelPairLimit, int(duelPairWindow/time.Hour)),
			WinnerCharID: winnerID, LoserCharID: loserID}
	}
	k := pairKey(winnerID, loserID)
	s.pairs[k] = append(s.pairs[k], now)
	w, ok := s.data[winnerID]
	if !ok {
		w.Rating = duelStartRating
	}
	l, ok := s.data[loserID]
	if !ok {
		l.Rating = duelStartRating
	}
	w.Name, l.Name = winnerName, loserName
	delta := duel.EloWin(w.Rating, l.Rating)
	w.Rating += delta
	l.Rating -= delta
	w.Wins++
	l.Losses++
	w.LastDuel, l.LastDuel = now, now
	s.data[winnerID], s.data[loserID] = w, l
	s.mu.Unlock()
	if err := s.save(); err != nil {
		fmt.Fprintf(os.Stderr, "duel ladder: save %s: %v\n", s.path, err)
	}
	return duelResult{Rated: true, WinnerDelta: delta, LoserDelta: -delta,
		WinnerRating: w.Rating, LoserRating: l.Rating, WinnerCharID: winnerID, LoserCharID: loserID}
}

func (s *duelLadderStore) save() error {
	s.mu.Lock()
	raw, err := json.MarshalIndent(duelLadderFile{Players: s.data, Pairs: s.pairs}, "", "  ")
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// top returns up to n character ids by rating (ties: more wins, then id, so the order is stable).
func (s *duelLadderStore) top(n int) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.data))
	for id := range s.data {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := s.data[ids[i]], s.data[ids[j]]
		if a.Rating != b.Rating {
			return a.Rating > b.Rating
		}
		if a.Wins != b.Wins {
			return a.Wins > b.Wins
		}
		return ids[i] < ids[j]
	})
	if n < len(ids) {
		ids = ids[:n]
	}
	return ids
}

// rank returns a character's 1-based place on the ladder, or 0 if it has no rated duel.
func (s *duelLadderStore) rank(charID string) int {
	for i, id := range s.top(1 << 30) {
		if id == charID {
			return i + 1
		}
	}
	return 0
}

// onDuelResult is duel.Manager's OnResult: it runs under gw.mu (every duel transition does), maps the slots to
// characters and records the result.
func onDuelResult(st *duel.State) {
	name := func(slot string) string {
		if p, ok := gw.players[slot]; ok {
			return p.name
		}
		return slot
	}
	var res duelResult
	if why := duelUnratedReason(st); why != "" {
		res = duelResult{Unrated: why, WinnerCharID: gw.charIDBySlot[st.Winner], LoserCharID: gw.charIDBySlot[st.Loser]}
	} else {
		res = mudDuelLadder.record(gw.charIDBySlot[st.Winner], name(st.Winner), gw.charIDBySlot[st.Loser], name(st.Loser), gameclock.Now())
	}
	mudDuelLadder.mu.Lock()
	if len(mudDuelLadder.results) > 256 { // results nobody announced (e.g. a duel ended through the Actor API)
		mudDuelLadder.results = map[*duel.State]duelResult{}
	}
	mudDuelLadder.results[st] = res
	mudDuelLadder.mu.Unlock()
}

// duelUnratedReason applies the per-duel anti-abuse rules (the pair limit lives in record, which owns the history).
func duelUnratedReason(st *duel.State) string {
	if st.StartedAt.IsZero() || st.EndedAt.Sub(st.StartedAt) < duelMinLength {
		return fmt.Sprintf("the duel lasted under %d seconds", int(duelMinLength/time.Second))
	}
	for _, slot := range []string{st.Winner, st.Loser} {
		p, ok := gw.players[slot]
		if !ok {
			continue
		}
		if p.lastInputAt.IsZero() || st.EndedAt.Sub(p.lastInputAt) > duelIdleWindow {
			return fmt.Sprintf("%s was idle", p.name)
		}
	}
	return ""
}

// takeDuelResult returns (and forgets) the ladder outcome of a finished duel.
func takeDuelResult(st *duel.State) duelResult {
	mudDuelLadder.mu.Lock()
	defer mudDuelLadder.mu.Unlock()
	res := mudDuelLadder.results[st]
	delete(mudDuelLadder.results, st)
	return res
}

// ratingNote is the "(+25 rating, now 1025)" suffix for one side of a finished duel.
func (r duelResult) ratingNote(winner bool) string {
	if !r.Rated {
		return "(unrated: " + r.Unrated + ")"
	}
	if winner {
		return fmt.Sprintf("(%+d rating, now %d)", r.WinnerDelta, r.WinnerRating)
	}
	return fmt.Sprintf("(%+d rating, now %d)", r.LoserDelta, r.LoserRating)
}
