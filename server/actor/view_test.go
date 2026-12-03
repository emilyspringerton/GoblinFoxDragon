package actor

import "testing"

func TestBuildView_OneZoneSortedByID(t *testing.T) {
	facts := []Facts{
		{ID: "player:b", Zone: 3, HP: 10, MaxHP: 20, Actions: []Action{ActionObserve}},
		{ID: "mob:w-2", Zone: 3, HP: 5, MaxHP: 5},
		{ID: "mob:w-1", Zone: 9, HP: 1, MaxHP: 1},
	}

	v := BuildView(3, facts)
	if v.Zone != 3 {
		t.Fatalf("zone = %d, want 3", v.Zone)
	}
	if len(v.Actors) != 2 {
		t.Fatalf("actors = %d, want the two in zone 3: %+v", len(v.Actors), v.Actors)
	}
	if v.Actors[0].ID != "mob:w-2" || v.Actors[1].ID != "player:b" {
		t.Fatalf("order = %q,%q, want mob:w-2,player:b", v.Actors[0].ID, v.Actors[1].ID)
	}
	if _, ok := v.Actor("mob:w-1"); ok {
		t.Fatal("a mob from another zone reached the view")
	}
	f, ok := v.Actor("player:b")
	if !ok || f.HP != 10 || f.MaxHP != 20 {
		t.Fatalf("Actor(player:b) = %+v/%v", f, ok)
	}
	if _, ok := v.Actor("player:missing"); ok {
		t.Fatal("an actor that is not in the view was found")
	}
}

func TestBuildView_CopiesInsteadOfAliasingFacts(t *testing.T) {
	in := Facts{ID: "mob:w-1", Zone: 3, HP: 7, Actions: []Action{ActionObserve, ActionAttack}}
	v := BuildView(3, []Facts{in})

	// The authorities keep their facts live: changing one after the view was
	// built must not rewrite what the client was handed.
	in.HP = 1
	in.Actions[0] = ActionMove
	in.Actions = append(in.Actions, ActionMove)

	f, _ := v.Actor("mob:w-1")
	if f.HP != 7 {
		t.Fatalf("view HP = %d, want the snapshot's 7", f.HP)
	}
	if len(f.Actions) != 2 || f.Actions[0] != ActionObserve || f.Actions[1] != ActionAttack {
		t.Fatalf("view actions = %v, want observe,attack", f.Actions)
	}
}
