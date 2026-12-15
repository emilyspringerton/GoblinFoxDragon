package quest

// pacing.go -- quests paced and blocked the way Final Fantasy XI paces them (founder 2026-12-15: "can we make the quests more
// like ffxi quests in terms of pacing and blocking?").
//
// An FFXI quest is not a list of chores taken all at once. It waits on things:
//
//   - a level: the giver has nothing for a hero who is not ready (MinLevel);
//   - the chain before it (Requires, quest.go);
//   - time: "come back tomorrow" -- the next step opens only once the game day has turned, WaitDays times, after the step it
//     follows was done (WaitDays);
//   - the giver's hours: some people only deal with you at certain hours of the game day (Hours) -- a lookout on night watch, a
//     beacon that is only lit after dark;
//   - other people: before a quest can be handed in, the hero has to go and talk to someone else (Visits) -- "ask Meat-Hook for
//     a berth", "the Lighthouse wants to hear it from the Captain".
//
// The game day is the elemental day the crafting and weather already run on (server/weather: one real hour, close to FFXI's
// 57.6-minute Vana'diel day), divided into 24 game hours of 150 real seconds. Everything reads the game clock it is handed, so a
// fast-forward server paces quests at its own speed.

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// GameDayLength is one game day in real time: the elemental day (server/weather.DayLength).
const GameDayLength = time.Hour

// GameDay is the index of the game day containing t.
func GameDay(t time.Time) int64 { return t.UTC().Unix() / int64(GameDayLength.Seconds()) }

// GameHour is the hour of the game day at t, 0-23.
func GameHour(t time.Time) int {
	sec := t.UTC().Unix() % int64(GameDayLength.Seconds())
	return int(sec * 24 / int64(GameDayLength.Seconds()))
}

// NextGameDay is when the game day containing t ends.
func NextGameDay(t time.Time) time.Time {
	d := int64(GameDayLength.Seconds())
	return time.Unix((t.UTC().Unix()/d+1)*d, 0).UTC()
}

// Hours is the span of game hours [From, To) in which a giver deals with the hero; it wraps past midnight when From > To
// (18-6 is the night). From == To means any hour.
type Hours struct{ From, To int }

// Night is 18:00 to 6:00.
var Night = Hours{From: 18, To: 6}

// Any reports whether h places no limit.
func (h Hours) Any() bool { return h.From == h.To }

// Open reports whether game hour hr falls in h.
func (h Hours) Open(hr int) bool {
	switch {
	case h.Any():
		return true
	case h.From < h.To:
		return hr >= h.From && hr < h.To
	default:
		return hr >= h.From || hr < h.To
	}
}

func (h Hours) String() string { return fmt.Sprintf("%02d:00-%02d:00", h.From, h.To) }

// Visit is someone a quest sends the hero to talk to before it can be handed in, and what they say when the hero does.
type Visit struct {
	NPC  string
	Line string
}

// Ctx is what a gate reads about the hero and the world: the hero's level and the game clock.
type Ctx struct {
	Level int
	Now   time.Time
}

// Pacing errors, beside quest.go's.
var (
	ErrLevelTooLow = errors.New("you are not ready for this yet")
	ErrNotYet      = errors.New("it is too soon: come back after the day turns")
	ErrClosed      = errors.New("not at this hour")
)

// Pacing statuses, beside quest.go's.
const (
	StatusLevel   Status = "level"   // the hero's level is too low
	StatusWaiting Status = "waiting" // the chain before it is done, but the day has not turned yet
	StatusClosed  Status = "closed"  // could be taken now, but not at this hour
)

// OpensOn is the first game day on which q may be taken, from its prerequisites' completion times and WaitDays. A
// prerequisite done before completion times were recorded counts as done long ago.
func (j *Journal) OpensOn(q *Quest) int64 {
	if q.WaitDays <= 0 {
		return 0
	}
	var last int64
	for _, r := range q.Requires {
		if at, ok := j.CompletedAt[r]; ok {
			if d := GameDay(at); d > last {
				last = d
			}
		}
	}
	if last == 0 {
		return 0
	}
	return last + int64(q.WaitDays)
}

// Gate is every check FFXI makes before a giver hands a quest over, in the order a player meets them: done, already taken,
// the chain, the level, the wait, the hour. nil means q can be accepted now.
func (j *Journal) Gate(q *Quest, c Ctx) error {
	switch {
	case j.Completed[q.ID]:
		return ErrAlreadyDone
	case j.Active[q.ID] != nil:
		return ErrAlreadyActive
	case !j.Unlocked(q):
		return ErrLocked
	case q.MinLevel > 0 && c.Level < q.MinLevel:
		return ErrLevelTooLow
	case GameDay(c.Now) < j.OpensOn(q):
		return ErrNotYet
	case !q.Hours.Open(GameHour(c.Now)):
		return ErrClosed
	}
	return nil
}

// AcceptAt takes q once Gate allows it.
func (j *Journal) AcceptAt(q *Quest, c Ctx) error {
	if err := j.Gate(q, c); err != nil {
		return err
	}
	return j.Accept(q)
}

// StatusAt is Status with the pacing gates: a quest the chain allows may still wait on the level, the day or the hour, and a
// quest ready to hand in shows closed outside its giver's hours.
func (j *Journal) StatusAt(q *Quest, inventory map[string]int, c Ctx) Status {
	st := j.Status(q, inventory)
	switch st {
	case StatusAvailable:
		switch j.Gate(q, c) {
		case ErrLevelTooLow:
			return StatusLevel
		case ErrNotYet:
			return StatusWaiting
		case ErrClosed:
			return StatusClosed
		}
	case StatusReady:
		if !q.Hours.Open(GameHour(c.Now)) {
			return StatusClosed
		}
	}
	return st
}

// Note is the line a giver adds after a quest's status: what it is waiting on, in the player's words. names turns an NPC id
// into the name a player knows.
func (j *Journal) Note(q *Quest, inventory map[string]int, c Ctx, names func(string) string) string {
	switch j.StatusAt(q, inventory, c) {
	case StatusLevel:
		return fmt.Sprintf("come back at level %d", q.MinLevel)
	case StatusWaiting:
		at := time.Unix(j.OpensOn(q)*int64(GameDayLength.Seconds()), 0)
		return fmt.Sprintf("come back after the day turns (in %s)", at.Sub(c.Now).Round(time.Minute))
	case StatusClosed:
		return "only " + q.Hours.String() + " game time"
	case StatusActive:
		if left := j.VisitsLeft(q.ID); len(left) > 0 {
			var who []string
			for _, id := range left {
				who = append(who, names(id))
			}
			return "talk to " + strings.Join(who, ", ")
		}
	}
	return ""
}

// VisitsLeft is the people an active quest still sends the hero to.
func (j *Journal) VisitsLeft(questID string) []string {
	st, ok := j.Active[questID]
	if !ok {
		return nil
	}
	var left []string
	for _, id := range st.Visits {
		if !st.Visited[id] {
			left = append(left, id)
		}
	}
	return left
}

func (j *Journal) visitsDone(questID string) bool { return len(j.VisitsLeft(questID)) == 0 }

// RecordVisit marks that the hero talked to npcID, for every active quest that sends the hero there and has not had the
// visit yet. It returns those quests' IDs.
func (j *Journal) RecordVisit(npcID string) []string {
	var hit []string
	for id, st := range j.Active {
		for _, v := range st.Visits {
			if v == npcID && !st.Visited[npcID] {
				if st.Visited == nil {
					st.Visited = make(map[string]bool)
				}
				st.Visited[npcID] = true
				hit = append(hit, id)
			}
		}
	}
	sort.Strings(hit)
	return hit
}
