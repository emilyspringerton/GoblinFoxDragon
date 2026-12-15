package quest

import (
	"testing"
)

func starterBank() *Bank {
	return NewBank(StarterQuests)
}

func TestStarterQuestCount(t *testing.T) {
	b := starterBank()
	if got := len(b.All()); got != 6 {
		t.Fatalf("expected 6 starter quests, got %d", got)
	}
}

func TestBankGetKnown(t *testing.T) {
	b := starterBank()
	q, err := b.Get("gather-iron-ore")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if q.RewardFlow != 100 {
		t.Errorf("expected 100 flow reward, got %d", q.RewardFlow)
	}
}

func TestBankGetUnknown(t *testing.T) {
	b := starterBank()
	if _, err := b.Get("no-such-quest"); err != ErrUnknownQuest {
		t.Errorf("expected ErrUnknownQuest got %v", err)
	}
}

func TestBankForNPC(t *testing.T) {
	b := starterBank()
	guildmasterQuests := b.ForNPC("guildmaster")
	if len(guildmasterQuests) != 2 {
		t.Errorf("expected 2 guildmaster quests, got %d", len(guildmasterQuests))
	}
	scoutQuests := b.ForNPC("scout")
	if len(scoutQuests) != 3 {
		t.Errorf("expected 3 scout quests, got %d", len(scoutQuests))
	}
	merchantQuests := b.ForNPC("merchant")
	if len(merchantQuests) != 1 {
		t.Errorf("expected 1 merchant quest, got %d", len(merchantQuests))
	}
}

func TestAcceptQuest(t *testing.T) {
	b := starterBank()
	j := NewJournal()
	q, _ := b.Get("swamp-patrol")
	if err := j.Accept(q); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := j.Active["swamp-patrol"]; !ok {
		t.Error("quest should be active after accept")
	}
}

func TestAcceptAlreadyActive(t *testing.T) {
	b := starterBank()
	j := NewJournal()
	q, _ := b.Get("swamp-patrol")
	j.Accept(q)
	if err := j.Accept(q); err != ErrAlreadyActive {
		t.Errorf("expected ErrAlreadyActive got %v", err)
	}
}

func TestAcceptAlreadyDone(t *testing.T) {
	b := starterBank()
	j := NewJournal()
	q, _ := b.Get("crisis-volunteer")
	j.Accept(q)
	j.Completed["crisis-volunteer"] = true
	delete(j.Active, "crisis-volunteer")
	if err := j.Accept(q); err != ErrAlreadyDone {
		t.Errorf("expected ErrAlreadyDone got %v", err)
	}
}

func TestRecordKillProgressesQuest(t *testing.T) {
	b := starterBank()
	j := NewJournal()
	q, _ := b.Get("swamp-patrol")
	j.Accept(q)
	updated := j.RecordKill("leech")
	if len(updated) != 1 || updated[0] != "swamp-patrol" {
		t.Errorf("expected swamp-patrol updated, got %v", updated)
	}
	if j.Active["swamp-patrol"].KillProgress["leech"] != 1 {
		t.Error("kill count should be 1 after one RecordKill")
	}
}

func TestRecordKillNoMatch(t *testing.T) {
	b := starterBank()
	j := NewJournal()
	q, _ := b.Get("swamp-patrol")
	j.Accept(q)
	updated := j.RecordKill("wolf")
	if len(updated) != 0 {
		t.Errorf("expected no update for non-matching mob, got %v", updated)
	}
}

func TestIsMetKillsNotDone(t *testing.T) {
	b := starterBank()
	j := NewJournal()
	q, _ := b.Get("swamp-patrol")
	j.Accept(q)
	ok, err := j.IsMet("swamp-patrol", map[string]int{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ok {
		t.Error("should not be met with 0 kills")
	}
}

func TestIsMetKillsDone(t *testing.T) {
	b := starterBank()
	j := NewJournal()
	q, _ := b.Get("swamp-patrol")
	j.Accept(q)
	for i := 0; i < 5; i++ {
		j.RecordKill("leech")
	}
	ok, err := j.IsMet("swamp-patrol", map[string]int{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok {
		t.Error("should be met after 5 leech kills")
	}
}

func TestIsMetItemsNotOwned(t *testing.T) {
	b := starterBank()
	j := NewJournal()
	q, _ := b.Get("gather-iron-ore")
	j.Accept(q)
	ok, err := j.IsMet("gather-iron-ore", map[string]int{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ok {
		t.Error("should not be met with 0 iron ore")
	}
}

func TestIsMetItemsSufficient(t *testing.T) {
	b := starterBank()
	j := NewJournal()
	q, _ := b.Get("gather-iron-ore")
	j.Accept(q)
	ok, err := j.IsMet("gather-iron-ore", map[string]int{"iron-ore": 3})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok {
		t.Error("should be met with 3 iron ore")
	}
}

func TestIsMetNotActive(t *testing.T) {
	j := NewJournal()
	_, err := j.IsMet("swamp-patrol", map[string]int{})
	if err != ErrNotActive {
		t.Errorf("expected ErrNotActive got %v", err)
	}
}

func TestTurnInSuccess(t *testing.T) {
	b := starterBank()
	j := NewJournal()
	q, _ := b.Get("gather-iron-ore")
	j.Accept(q)
	res, err := j.TurnIn(b, "gather-iron-ore", map[string]int{"iron-ore": 3})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Flow != 100 {
		t.Errorf("expected 100 flow, got %d", res.Flow)
	}
	if res.Item != "" {
		t.Errorf("expected no item reward, got %q", res.Item)
	}
	if !j.Completed["gather-iron-ore"] {
		t.Error("quest should be marked complete after turn-in")
	}
	if _, still := j.Active["gather-iron-ore"]; still {
		t.Error("quest should be removed from active after turn-in")
	}
}

func TestTurnInItemReward(t *testing.T) {
	b := starterBank()
	j := NewJournal()
	q, _ := b.Get("defeat-king-worm")
	j.Accept(q)
	j.RecordKill("Wyrmund the Worm King")
	res, err := j.TurnIn(b, "defeat-king-worm", map[string]int{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Item != "iron-sword" {
		t.Errorf("expected iron-sword item reward, got %q", res.Item)
	}
}

func TestTurnInFameReward(t *testing.T) {
	b := starterBank()
	j := NewJournal()
	q, _ := b.Get("gather-iron-ore")
	j.Accept(q)
	res, err := j.TurnIn(b, "gather-iron-ore", map[string]int{"iron-ore": 3})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.RewardFame != 30 {
		t.Errorf("expected 30 fame, got %d", res.RewardFame)
	}
	if res.FameNation != 1 {
		t.Errorf("expected FameNation=1 (Sandoria), got %d", res.FameNation)
	}
}

// TestTurnInMissingPantsReward guards the real 2026-09-24 quest (Swampville's "The Missing
// Pants"), added as an in-fiction wrapper around the real leg-armor persistence fix in
// apps2/mud/equip_persist.go: the quest must actually hand back leather-legs, the exact item ID
// that used to silently vanish on reconnect.
func TestTurnInMissingPantsReward(t *testing.T) {
	b := starterBank()
	j := NewJournal()
	q, err := b.Get("missing-pants")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if q.GiverNPCID != "scout" {
		t.Errorf("expected the Scout (Swampville) to give this quest, got %q", q.GiverNPCID)
	}
	j.Accept(q)
	res, err := j.TurnIn(b, "missing-pants", map[string]int{"slime-oil": 3})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Item != "leather-legs" {
		t.Errorf("expected leather-legs item reward, got %q", res.Item)
	}
}

func TestTurnInNotActive(t *testing.T) {
	b := starterBank()
	j := NewJournal()
	_, err := j.TurnIn(b, "swamp-patrol", map[string]int{})
	if err != ErrNotActive {
		t.Errorf("expected ErrNotActive got %v", err)
	}
}

func TestTurnInNotComplete(t *testing.T) {
	b := starterBank()
	j := NewJournal()
	q, _ := b.Get("swamp-patrol")
	j.Accept(q)
	// Only 2 kills, need 5
	j.RecordKill("leech")
	j.RecordKill("leech")
	_, err := j.TurnIn(b, "swamp-patrol", map[string]int{})
	if err != ErrNotComplete {
		t.Errorf("expected ErrNotComplete got %v", err)
	}
}

// A chain step can't be accepted before the step it requires, and Status reports each standing.
func TestRequires_GateAcceptAndStatus(t *testing.T) {
	first := &Quest{ID: "a", RequireKills: map[string]int{"crab": 1}, RewardFlow: 1}
	second := &Quest{ID: "b", RequireItems: map[string]int{"plank": 2}, RewardFlow: 1, Requires: []string{"a"}}
	b := NewBank([]*Quest{first, second})
	j := NewJournal()

	if got := j.Status(second, nil); got != StatusLocked {
		t.Fatalf("b before a = %s, want locked", got)
	}
	if err := j.Accept(second); err != ErrLocked {
		t.Fatalf("accept b before a = %v, want ErrLocked", err)
	}
	if len(j.Active) != 0 {
		t.Fatalf("a refused accept changed the journal: %v", j.Active)
	}
	if got := j.Status(first, nil); got != StatusAvailable {
		t.Fatalf("a = %s, want available", got)
	}
	if err := j.Accept(first); err != nil {
		t.Fatal(err)
	}
	if got := j.Status(first, nil); got != StatusActive {
		t.Fatalf("a accepted = %s, want active", got)
	}
	j.RecordKill("crab")
	if got := j.Status(first, nil); got != StatusReady {
		t.Fatalf("a met = %s, want ready", got)
	}
	if _, err := j.TurnIn(b, "a", nil); err != nil {
		t.Fatal(err)
	}
	if got := j.Status(first, nil); got != StatusDone {
		t.Fatalf("a turned in = %s, want done", got)
	}
	if got := j.Status(second, nil); got != StatusAvailable {
		t.Fatalf("b after a = %s, want available", got)
	}
	if err := j.Accept(second); err != nil {
		t.Fatal(err)
	}
	if got := j.Status(second, map[string]int{"plank": 2}); got != StatusReady {
		t.Fatalf("b with the planks = %s, want ready", got)
	}
}

// A giver lists its quests in the order they were written, and a repeated ID replaces in place.
func TestBank_KeepsAuthoredOrder(t *testing.T) {
	qs := []*Quest{{ID: "c", GiverNPCID: "n"}, {ID: "a", GiverNPCID: "n"}, {ID: "b", GiverNPCID: "n"}}
	b := NewBank(append(qs, &Quest{ID: "a", GiverNPCID: "n", Title: "new"}))
	got := b.ForNPC("n")
	if len(got) != 3 || got[0].ID != "c" || got[1].ID != "a" || got[2].ID != "b" || got[1].Title != "new" {
		t.Fatalf("ForNPC order = %v", got)
	}
}

// Every chain names quests that exist, and no chain loops back on itself.
func TestChains_RequireRealQuestsWithoutCycles(t *testing.T) {
	all := append(append([]*Quest{}, ShipQuests...), DocksQuests...)
	b := NewBank(all)
	for _, q := range all {
		onPath := map[string]bool{} // two steps may share a prerequisite; only a step on its own path is a loop
		var walk func(id string)
		walk = func(id string) {
			if onPath[id] {
				t.Fatalf("%s: chain loops at %s", q.ID, id)
			}
			r, err := b.Get(id)
			if err != nil {
				t.Fatalf("%s requires unknown quest %q", q.ID, id)
			}
			onPath[id] = true
			for _, next := range r.Requires {
				walk(next)
			}
			onPath[id] = false
		}
		walk(q.ID)
	}
}
