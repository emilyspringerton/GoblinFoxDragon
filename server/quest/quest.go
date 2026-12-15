// Package quest implements the NPC quest system for DragonsNShit MUD.
//
// NPCs offer quests. Players accept quests, progress through kill/item requirements,
// then turn in for flow and item rewards.
package quest

import (
	"errors"
	"time"
)

// Quest is a quest definition, authored at startup.
type Quest struct {
	ID           string
	Title        string
	Desc         string
	GiverNPCID   string
	RequireItems map[string]int // itemID → quantity
	RequireKills map[string]int // mob kind → count
	RewardFlow   int
	RewardItem   string // "" if no item reward
	RewardFame   int    // fame points granted on completion (0 = no fame)
	FameNation   int    // nation receiving fame (matches fame.Nation values; 0 = Neutral/none)

	// Requires lists quests that must be completed before this one can be accepted: the steps of a chain
	// (the first-ship chain, the Untouchables at Handington Docks). Empty = no prerequisite.
	Requires []string

	// Pacing and blocking, the way Final Fantasy XI paces its quests (pacing.go): a level the hero must
	// have reached, game days to wait after the last prerequisite was done ("come back tomorrow"),
	// the game hours the giver deals in, and other people the hero must go and talk to before it
	// can be handed in. All zero = no pacing.
	MinLevel int
	WaitDays int
	Hours    Hours
	Visits   []Visit
}

// State is one player's progress through a quest.
type State struct {
	QuestID      string
	RequireKills map[string]int // original kill requirements (static)
	RequireItems map[string]int // original item requirements (static)
	KillProgress map[string]int // mob kind → kills so far
	ItemProgress map[string]int // itemID → quantity collected
	Complete     bool
	Visited      map[string]bool `json:",omitempty"` // NPC id → talked to, for the quest's Visits
	Visits       []string        `json:",omitempty"` // the NPC ids the quest sends the hero to (static)
}

// Errors.
var (
	ErrUnknownQuest  = errors.New("unknown quest")
	ErrAlreadyActive = errors.New("quest already active")
	ErrAlreadyDone   = errors.New("quest already completed")
	ErrNotActive     = errors.New("quest not active")
	ErrNotComplete   = errors.New("quest requirements not met")
	ErrLocked        = errors.New("an earlier quest in the chain is not done")
)

// StarterQuests are the 5 starter quests available from NPCs.
// FameNation uses fame.Nation values: 1=Sandoria, 2=Bastok, 3=Windurst.
var StarterQuests = []*Quest{
	{
		ID:           "gather-iron-ore",
		Title:        "Gather Iron Ore",
		Desc:         "Bring 3 Iron Ore to the Guildmaster in the Meadow.",
		GiverNPCID:   "guildmaster",
		RequireItems: map[string]int{"iron-ore": 3},
		RequireKills: map[string]int{},
		RewardFlow:   100,
		RewardItem:   "",
		RewardFame:   30,
		FameNation:   1, // Sandoria
	},
	{
		ID:           "defeat-king-worm",
		Title:        "Defeat the King Worm",
		Desc:         "Hunt down the King Worm NM in the Swamp.",
		GiverNPCID:   "guildmaster",
		RequireItems: map[string]int{},
		RequireKills: map[string]int{"Wyrmund the Worm King": 1},
		RewardFlow:   500,
		RewardItem:   "iron-sword",
		RewardFame:   75,
		FameNation:   1, // Sandoria
	},
	{
		ID:           "merchants-request",
		Title:        "The Merchant's Request",
		Desc:         "Bring 5 Fire Crystals to the Merchant in the Hills.",
		GiverNPCID:   "merchant",
		RequireItems: map[string]int{"fire-crystal": 5},
		RequireKills: map[string]int{},
		RewardFlow:   200,
		RewardItem:   "",
		RewardFame:   40,
		FameNation:   2, // Bastok
	},
	{
		ID:           "swamp-patrol",
		Title:        "Swamp Patrol",
		Desc:         "Exterminate 5 leeches in the Swamp.",
		GiverNPCID:   "scout",
		RequireItems: map[string]int{},
		RequireKills: map[string]int{"leech": 5},
		RewardFlow:   300,
		RewardItem:   "leather-belt",
		RewardFame:   50,
		FameNation:   3, // Windurst
	},
	{
		ID:           "crisis-volunteer",
		Title:        "Crisis Volunteer",
		Desc:         "Collect a Crisis Shard from the World Crisis event and bring it to the Scout.",
		GiverNPCID:   "scout",
		RequireItems: map[string]int{"crisis-shard": 1},
		RequireKills: map[string]int{},
		RewardFlow:   400,
		RewardItem:   "echo-drop",
		RewardFame:   60,
		FameNation:   3, // Windurst
	},
	{
		// 2026-09-24, founder real-time: turned a real, found-live gear-persistence bug (leg
		// armor bought from the Scout equipped fine in-session but silently vanished on the next
		// reconnect -- see apps2/mud/equip_persist.go's own resolveEquipEntry fix) into an
		// in-fiction reason the Scout has been missing his own trousers this whole time.
		ID:           "missing-pants",
		Title:        "The Missing Pants",
		Desc:         "The Scout's spare trousers dissolved in the swamp muck years ago -- he's patrolled bare-legged ever since. Bring him 3 Slime Oil from the Swampville slimes and he'll finally have enough to tan a real pair.",
		GiverNPCID:   "scout",
		RequireItems: map[string]int{"slime-oil": 3},
		RequireKills: map[string]int{},
		RewardFlow:   250,
		RewardItem:   "leather-legs",
		RewardFame:   45,
		FameNation:   3, // Windurst
	},
}

// Bank is a indexed set of quest definitions, keyed by quest ID. It keeps the order the quests were
// authored in, so a giver lists a chain's steps first to last.
type Bank struct {
	quests map[string]*Quest
	order  []*Quest
}

// NewBank creates a Bank from a slice of quest definitions. A later quest with an ID already seen
// replaces the earlier one in place.
func NewBank(quests []*Quest) *Bank {
	b := &Bank{quests: make(map[string]*Quest, len(quests))}
	at := make(map[string]int, len(quests))
	for _, q := range quests {
		if i, dup := at[q.ID]; dup {
			b.order[i] = q
		} else {
			at[q.ID] = len(b.order)
			b.order = append(b.order, q)
		}
		b.quests[q.ID] = q
	}
	return b
}

// Get returns the Quest for the given ID, or ErrUnknownQuest.
func (b *Bank) Get(id string) (*Quest, error) {
	q, ok := b.quests[id]
	if !ok {
		return nil, ErrUnknownQuest
	}
	return q, nil
}

// All returns all quests in the bank, in authored order.
func (b *Bank) All() []*Quest {
	return append([]*Quest(nil), b.order...)
}

// ForNPC returns all quests whose GiverNPCID matches npcID, in authored order.
func (b *Bank) ForNPC(npcID string) []*Quest {
	var out []*Quest
	for _, q := range b.order {
		if q.GiverNPCID == npcID {
			out = append(out, q)
		}
	}
	return out
}

// Journal tracks all quest states for one player.
type Journal struct {
	Active    map[string]*State // questID → in-progress state
	Completed map[string]bool   // questID → done
	// CompletedAt is when each quest was done, on the game clock, for a later step's WaitDays. A quest
	// done before this was recorded has no entry and counts as done long ago.
	CompletedAt map[string]time.Time `json:",omitempty"`
}

// NewJournal creates an empty Journal.
func NewJournal() *Journal {
	return &Journal{
		Active:    make(map[string]*State),
		Completed: make(map[string]bool),
	}
}

// Accept adds a quest to the Active map. Returns ErrAlreadyActive or ErrAlreadyDone if
// the quest has already been accepted or completed.
func (j *Journal) Accept(q *Quest) error {
	if j.Completed[q.ID] {
		return ErrAlreadyDone
	}
	if _, ok := j.Active[q.ID]; ok {
		return ErrAlreadyActive
	}
	if !j.Unlocked(q) {
		return ErrLocked
	}
	kills := make(map[string]int, len(q.RequireKills))
	items := make(map[string]int, len(q.RequireItems))
	for k := range q.RequireKills {
		kills[k] = 0
	}
	for k := range q.RequireItems {
		items[k] = 0
	}
	var visits []string
	for _, v := range q.Visits {
		visits = append(visits, v.NPC)
	}
	j.Active[q.ID] = &State{
		QuestID:      q.ID,
		RequireKills: q.RequireKills,
		RequireItems: q.RequireItems,
		KillProgress: kills,
		ItemProgress: items,
		Visits:       visits,
	}
	return nil
}

// RecordKill increments kill progress for the given mob kind across all active quests
// that require it. Returns the list of quest IDs that had their kill count updated.
func (j *Journal) RecordKill(mobKind string) []string {
	var updated []string
	for id, st := range j.Active {
		if _, needed := st.KillProgress[mobKind]; needed {
			st.KillProgress[mobKind]++
			updated = append(updated, id)
		}
	}
	return updated
}

// RecordItem updates item progress for the given item across all active quests.
// inventory is a map of itemID → quantity the player currently holds.
func (j *Journal) RecordItem(itemID string, qty int) []string {
	var updated []string
	for id, st := range j.Active {
		if needed, ok := st.ItemProgress[itemID]; ok {
			if qty < needed {
				st.ItemProgress[itemID] = qty
			} else {
				st.ItemProgress[itemID] = qty
			}
			updated = append(updated, id)
		}
	}
	return updated
}

// IsMet returns true if the player's active quest state satisfies all requirements.
// inventory is the player's current item quantities.
func (j *Journal) IsMet(questID string, inventory map[string]int) (bool, error) {
	st, ok := j.Active[questID]
	if !ok {
		return false, ErrNotActive
	}
	for kind, need := range st.RequireKills {
		if st.KillProgress[kind] < need {
			return false, nil
		}
	}
	for itemID, need := range st.RequireItems {
		if inventory[itemID] < need {
			return false, nil
		}
	}
	return j.visitsDone(questID), nil
}

// TurnInResult holds all rewards from a completed quest.
type TurnInResult struct {
	Flow       int
	Item       string
	RewardFame int
	FameNation int
}

// TurnIn completes a quest. Returns ErrNotActive, ErrNotComplete, or nil on success.
// On success, the quest is moved to Completed and removed from Active.
func (j *Journal) TurnIn(b *Bank, questID string, inventory map[string]int) (TurnInResult, error) {
	return j.TurnInAt(b, questID, inventory, time.Time{})
}

// TurnInAt is TurnIn on the game clock: it records when the quest was done, so a later step's
// WaitDays counts from it. It does not check the giver's Hours (Gate's caller does, as for accepting).
func (j *Journal) TurnInAt(b *Bank, questID string, inventory map[string]int, now time.Time) (TurnInResult, error) {
	q, qErr := b.Get(questID)
	if qErr != nil {
		return TurnInResult{}, qErr
	}
	st, ok := j.Active[questID]
	if !ok {
		return TurnInResult{}, ErrNotActive
	}
	// Check kills.
	for kind, need := range q.RequireKills {
		if st.KillProgress[kind] < need {
			return TurnInResult{}, ErrNotComplete
		}
	}
	// Check items.
	for itemID, need := range q.RequireItems {
		if inventory[itemID] < need {
			return TurnInResult{}, ErrNotComplete
		}
	}
	if !j.visitsDone(questID) {
		return TurnInResult{}, ErrNotComplete
	}
	j.Completed[questID] = true
	if !now.IsZero() {
		if j.CompletedAt == nil {
			j.CompletedAt = make(map[string]time.Time)
		}
		j.CompletedAt[questID] = now
	}
	delete(j.Active, questID)
	return TurnInResult{
		Flow:       q.RewardFlow,
		Item:       q.RewardItem,
		RewardFame: q.RewardFame,
		FameNation: q.FameNation,
	}, nil
}

// Unlocked reports whether every quest q requires has been completed.
func (j *Journal) Unlocked(q *Quest) bool {
	for _, r := range q.Requires {
		if !j.Completed[r] {
			return false
		}
	}
	return true
}

// Status is where one player stands with one quest, as a giver presents it.
type Status string

const (
	StatusLocked    Status = "locked"    // a prerequisite is not done
	StatusAvailable Status = "available" // can be accepted now
	StatusActive    Status = "active"    // accepted, requirements not met yet
	StatusReady     Status = "ready"     // accepted and every requirement met: turn it in
	StatusDone      Status = "done"      // completed
)

// Status reports q's standing in the journal; inventory is the player's current item quantities.
func (j *Journal) Status(q *Quest, inventory map[string]int) Status {
	if j.Completed[q.ID] {
		return StatusDone
	}
	if _, ok := j.Active[q.ID]; ok {
		if met, _ := j.IsMet(q.ID, inventory); met {
			return StatusReady
		}
		return StatusActive
	}
	if !j.Unlocked(q) {
		return StatusLocked
	}
	return StatusAvailable
}
