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
	"strings"
	"sync"
	"time"

	"dragonsnshit/server/duel"
	"dragonsnshit/server/gameclock"
)

// duelStartRating is every character's rating before its first rated duel, all-time and each season.
const duelStartRating = duel.EloStart

// Anti-abuse limits.
const (
	duelMinLength  = 10 * time.Second
	duelPairLimit  = 3
	duelPairWindow = 24 * time.Hour
	duelIdleWindow = 2 * time.Minute
)

// duelRecord is one character's ladder entry, all-time or for one season.
type duelRecord struct {
	Name     string    `json:"name"` // last name seen, for the leaderboard while the character is offline
	Rating   int       `json:"rating"`
	Wins     int       `json:"wins"`
	Losses   int       `json:"losses"`
	LastDuel time.Time `json:"last_duel"`
}

// duelSeason is one duel season (plan 14b step 2): a calendar month, UTC, on the game clock.
type duelSeason struct {
	ID    string    `json:"id"`   // "2026-12"
	Name  string    `json:"name"` // "December 2026"
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// duelSeasonFor returns the season that contains t.
func duelSeasonFor(t time.Time) duelSeason {
	t = t.UTC()
	start := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
	return duelSeason{ID: start.Format("2006-01"), Name: start.Format("January 2006"), Start: start, End: start.AddDate(0, 1, 0)}
}

// duelStanding is one line of a season's final table.
type duelStanding struct {
	Rank   int    `json:"rank"`
	CharID string `json:"char_id"`
	duelRecord
}

// duelArchivedSeason is a finished season and its final standings.
type duelArchivedSeason struct {
	Season    duelSeason     `json:"season"`
	Standings []duelStanding `json:"standings"`
}

// duelResult is what one finished duel did to the ladder. The deltas and ratings are the season's.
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
	data map[string]duelRecord // all-time
	// season is the current season; seasonData its ratings, reset to duelStartRating when it ends.
	season     duelSeason
	seasonData map[string]duelRecord
	archive    []duelArchivedSeason // oldest first
	// pairs: pairKey -> when each rated duel between those two characters ended (pruned to duelPairWindow).
	pairs map[string][]time.Time
	// results remembers the outcome of each recently finished duel for the messages that announce it.
	results map[*duel.State]duelResult
}

var mudDuelLadder = newDuelLadderStore("var/mud-duels.json")

// duelLadderFile is the on-disk shape.
type duelLadderFile struct {
	Players       map[string]duelRecord  `json:"players"`
	Season        duelSeason             `json:"season"`
	SeasonPlayers map[string]duelRecord  `json:"season_players"`
	Archive       []duelArchivedSeason   `json:"archive"`
	Pairs         map[string][]time.Time `json:"pairs"`
}

func newDuelLadderStore(path string) *duelLadderStore {
	s := &duelLadderStore{path: path, results: map[*duel.State]duelResult{}}
	if raw, err := os.ReadFile(path); err == nil {
		var f duelLadderFile
		if json.Unmarshal(raw, &f) == nil && f.Players != nil {
			s.data, s.pairs, s.season, s.seasonData, s.archive = f.Players, f.Pairs, f.Season, f.SeasonPlayers, f.Archive
		} else {
			_ = json.Unmarshal(raw, &s.data) // the first format: a bare players map
		}
	}
	if s.data == nil {
		s.data = map[string]duelRecord{}
	}
	if s.seasonData == nil {
		s.seasonData = map[string]duelRecord{}
	}
	if s.pairs == nil {
		s.pairs = map[string][]time.Time{}
	}
	return s
}

// rollSeason makes s.season the season containing now. When the stored season has ended, its standings are
// archived (if anyone played) and the season ratings reset. Caller holds mu; returns whether anything changed.
func (s *duelLadderStore) rollSeason(now time.Time) bool {
	if s.season.ID != "" && now.Before(s.season.End) {
		return false
	}
	if s.season.ID != "" && len(s.seasonData) > 0 {
		ids := s.rankedLocked(s.seasonData)
		st := make([]duelStanding, len(ids))
		for i, id := range ids {
			st[i] = duelStanding{Rank: i + 1, CharID: id, duelRecord: s.seasonData[id]}
		}
		s.archive = append(s.archive, duelArchivedSeason{Season: s.season, Standings: st})
	}
	s.season = duelSeasonFor(now)
	s.seasonData = map[string]duelRecord{}
	return true
}

// currentSeason returns the season in force now, rolling (and saving) first if the stored one has ended.
func (s *duelLadderStore) currentSeason(now time.Time) duelSeason {
	s.mu.Lock()
	changed := s.rollSeason(now)
	season := s.season
	s.mu.Unlock()
	if changed {
		s.saveOrLog()
	}
	return season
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

// get returns a character's all-time record; one that never dueled is at the start rating.
func (s *duelLadderStore) get(charID string) duelRecord { return s.lookup(charID, false) }

// getSeason returns a character's record for the current season.
func (s *duelLadderStore) getSeason(charID string) duelRecord { return s.lookup(charID, true) }

func (s *duelLadderStore) lookup(charID string, season bool) duelRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.data
	if season {
		m = s.seasonData
	}
	if r, ok := m[charID]; ok {
		return r
	}
	return duelRecord{Rating: duelStartRating}
}

// eloApply moves one rated result through m and returns the points exchanged. Caller holds mu.
func eloApply(m map[string]duelRecord, winnerID, winnerName, loserID, loserName string, now time.Time) (int, duelRecord, duelRecord) {
	w, ok := m[winnerID]
	if !ok {
		w.Rating = duelStartRating
	}
	l, ok := m[loserID]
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
	m[winnerID], m[loserID] = w, l
	return delta, w, l
}

// record applies one decisive duel between two characters to the season and the all-time ladder (each with its
// own Elo) and saves the file. An empty id on either side, or a pair already at its limit, leaves the ladder alone
// and returns an unrated result.
func (s *duelLadderStore) record(winnerID, winnerName, loserID, loserName string, now time.Time) duelResult {
	if winnerID == "" || loserID == "" || winnerID == loserID {
		return duelResult{Unrated: "both fighters need a saved character", WinnerCharID: winnerID, LoserCharID: loserID}
	}
	s.mu.Lock()
	s.rollSeason(now)
	if s.recentPairDuels(winnerID, loserID, now) >= duelPairLimit {
		s.mu.Unlock()
		return duelResult{Unrated: fmt.Sprintf("you two already had %d rated duels in the last %d hours", duelPairLimit, int(duelPairWindow/time.Hour)),
			WinnerCharID: winnerID, LoserCharID: loserID}
	}
	k := pairKey(winnerID, loserID)
	s.pairs[k] = append(s.pairs[k], now)
	eloApply(s.data, winnerID, winnerName, loserID, loserName, now)
	delta, w, l := eloApply(s.seasonData, winnerID, winnerName, loserID, loserName, now)
	s.mu.Unlock()
	s.saveOrLog()
	return duelResult{Rated: true, WinnerDelta: delta, LoserDelta: -delta,
		WinnerRating: w.Rating, LoserRating: l.Rating, WinnerCharID: winnerID, LoserCharID: loserID}
}

func (s *duelLadderStore) saveOrLog() {
	if err := s.save(); err != nil {
		fmt.Fprintf(os.Stderr, "duel ladder: save %s: %v\n", s.path, err)
	}
}

func (s *duelLadderStore) save() error {
	s.mu.Lock()
	raw, err := json.MarshalIndent(duelLadderFile{Players: s.data, Season: s.season, SeasonPlayers: s.seasonData,
		Archive: s.archive, Pairs: s.pairs}, "", "  ")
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

// rankedLocked orders m's character ids by rating (ties: more wins, then id, so the order is stable). Caller holds mu.
func (s *duelLadderStore) rankedLocked(m map[string]duelRecord) []string {
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := m[ids[i]], m[ids[j]]
		if a.Rating != b.Rating {
			return a.Rating > b.Rating
		}
		if a.Wins != b.Wins {
			return a.Wins > b.Wins
		}
		return ids[i] < ids[j]
	})
	return ids
}

// top returns up to n character ids, best first, from the current season or the all-time ladder.
func (s *duelLadderStore) top(n int, season bool) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.data
	if season {
		m = s.seasonData
	}
	ids := s.rankedLocked(m)
	if n < len(ids) {
		ids = ids[:n]
	}
	return ids
}

// rank returns a character's 1-based place, or 0 if it has no rated duel there.
func (s *duelLadderStore) rank(charID string, season bool) int {
	for i, id := range s.top(1<<30, season) {
		if id == charID {
			return i + 1
		}
	}
	return 0
}

// pastSeasons returns the archive, newest first.
func (s *duelLadderStore) pastSeasons() []duelArchivedSeason {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]duelArchivedSeason, len(s.archive))
	for i, a := range s.archive {
		out[len(s.archive)-1-i] = a
	}
	return out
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

// cmdLeaderboard: "lb" is the current season, "lb all" all time, "lb seasons" the archive, "lb <season id>"
// (e.g. lb 2026-11) one past season's final table.
func cmdLeaderboard(p *player, args []string) {
	defer p.prompt()
	now := gameclock.Now()
	season := mudDuelLadder.currentSeason(now)
	arg := ""
	if len(args) > 0 {
		arg = strings.ToLower(args[0])
	}
	switch {
	case arg == "" || arg == "season":
		p.sendf("\r\n=== Duel Ladder: %s season (ends %s) ===", season.Name, season.End.Format("Jan 2"))
		duelBoard(p, true)
	case arg == "all":
		p.send("\r\n=== Duel Ladder: all time ===")
		duelBoard(p, false)
	case arg == "seasons" || arg == "past":
		past := mudDuelLadder.pastSeasons()
		if len(past) == 0 {
			p.send("No finished seasons yet.")
			return
		}
		p.send("\r\n=== Past duel seasons ===")
		for _, a := range past {
			champ := "no rated duels"
			if len(a.Standings) > 0 {
				c := a.Standings[0]
				champ = fmt.Sprintf("champion %s (%d, %d-%d)", c.Name, c.Rating, c.Wins, c.Losses)
			}
			p.sendf("  %s  %-14s  %s", a.Season.ID, a.Season.Name, champ)
		}
		p.send("  lb <id> shows a season's final table.")
	default:
		for _, a := range mudDuelLadder.pastSeasons() {
			if strings.EqualFold(a.Season.ID, arg) {
				p.sendf("\r\n=== Duel Ladder: %s season, final ===", a.Season.Name)
				for i, st := range a.Standings {
					if i == 10 {
						break
					}
					p.sendf("  %2d. %-16s  rating: %4d  %3d-%-3d", st.Rank, st.Name, st.Rating, st.Wins, st.Losses)
				}
				if id := gw.charIDBySlot[p.slot]; id != "" {
					for _, st := range a.Standings {
						if st.CharID == id {
							p.sendf("  You finished #%d, rating %d, %d-%d.", st.Rank, st.Rating, st.Wins, st.Losses)
						}
					}
				}
				return
			}
		}
		p.send("Usage: lb | lb all | lb seasons | lb <season id, e.g. 2026-11>")
	}
}

// duelBoard prints the top ten of the season or all-time ladder and the viewer's own line.
func duelBoard(p *player, season bool) {
	top := mudDuelLadder.top(10, season)
	if len(top) == 0 {
		p.send("No rated duels yet.")
	}
	online := map[string]bool{}
	for slot, id := range gw.charIDBySlot {
		if _, ok := gw.players[slot]; ok {
			online[id] = true
		}
	}
	for i, id := range top {
		r := mudDuelLadder.lookup(id, season)
		mark := ""
		if online[id] {
			mark = " *"
		}
		p.sendf("  %2d. %-16s  rating: %4d  %3d-%-3d%s", i+1, r.Name, r.Rating, r.Wins, r.Losses, mark)
	}
	id := gw.charIDBySlot[p.slot]
	if id == "" {
		p.send("  Guests are not ranked: duels need a saved character to count.")
		return
	}
	r := mudDuelLadder.lookup(id, season)
	if rank := mudDuelLadder.rank(id, season); rank > 0 {
		p.sendf("  You: #%d, rating %d, %d-%d.", rank, r.Rating, r.Wins, r.Losses)
	} else {
		p.sendf("  You: unranked (rating %d until your first rated duel).", r.Rating)
	}
	if len(top) > 0 {
		p.send("  (* online)")
	}
}
