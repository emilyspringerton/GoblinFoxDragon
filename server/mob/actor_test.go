package mob

import (
	"testing"

	"dragonsnshit/server/actor"
)

func actorTestRegistry(t *testing.T, m Mob) *Registry {
	t.Helper()
	reg := New()
	if err := reg.Spawn(m); err != nil {
		t.Fatalf("spawn: %v", err)
	}
	return reg
}

func hasAction(f actor.Facts, want actor.Action) bool {
	for _, a := range f.Actions {
		if a == want {
			return true
		}
	}
	return false
}

func TestActorFacts_StableIdentityAndLiveState(t *testing.T) {
	reg := actorTestRegistry(t, Mob{
		ID: "worm-3", Kind: "worm", DisplayName: "Worm King", SceneID: 10,
		Pos: Pos{X: 1, Y: 0, Z: 2}, HP: 40, MaxHP: 50, State: StateIdle,
	})

	f, ok := reg.ActorFacts(actor.MobID("worm-3"))
	if !ok {
		t.Fatal("registered mob was not found by its actor identity")
	}
	if f.ID != "mob:worm-3" {
		t.Fatalf("ID = %q, want mob:worm-3", f.ID)
	}
	if f.Kind != actor.KindMob || f.MobKind != "worm" {
		t.Fatalf("kind = %q/%q, want mob/worm", f.Kind, f.MobKind)
	}
	if f.Name != "Worm King" {
		t.Fatalf("name = %q, want the display name", f.Name)
	}
	if f.Zone != 10 || f.Pos != (actor.Vec3{X: 1, Z: 2}) {
		t.Fatalf("zone/pos = %d/%+v, want 10/{1 0 2}", f.Zone, f.Pos)
	}
	if f.HP != 40 || f.MaxHP != 50 {
		t.Fatalf("hp = %d/%d, want 40/50", f.HP, f.MaxHP)
	}
	if f.State != "idle" {
		t.Fatalf("state = %q, want idle", f.State)
	}
	if f.Target != "" {
		t.Fatalf("target = %q, want none", f.Target)
	}
	if !hasAction(f, actor.ActionObserve) || !hasAction(f, actor.ActionAttack) {
		t.Fatalf("actions = %v, want observe and attack", f.Actions)
	}
	if hasAction(f, actor.ActionMove) {
		t.Fatal("a mob must not advertise move: its AI owns movement")
	}

	// The facts are a view of the mob, not a snapshot that goes stale: change
	// the authority and the next observation reflects it under the same ID.
	m, _ := reg.Get("worm-3")
	m.HP, m.State, m.AggroSlot = 12, StatePursuing, "hero"
	f2, ok := reg.ActorFacts(actor.MobID("worm-3"))
	if !ok {
		t.Fatal("mob disappeared after mutation")
	}
	if f2.ID != f.ID {
		t.Fatalf("identity changed: %q -> %q", f.ID, f2.ID)
	}
	if f2.HP != 12 || f2.State != "pursuing" || f2.Target != "player:hero" {
		t.Fatalf("facts did not track the authority: %+v", f2)
	}
}

func TestActorFacts_DeadAndBurrowedAreNotAttackable(t *testing.T) {
	reg := actorTestRegistry(t, Mob{ID: "skeleton-1", Kind: "skeleton", HP: 10, MaxHP: 10, State: StateIdle})

	m, _ := reg.Get("skeleton-1")
	m.State = StateDead
	f, _ := reg.ActorFacts(actor.MobID("skeleton-1"))
	if f.State != "dead" || hasAction(f, actor.ActionAttack) {
		t.Fatalf("dead mob facts = %+v, want state dead and no attack", f)
	}

	m.State = StateBurrowed
	f, _ = reg.ActorFacts(actor.MobID("skeleton-1"))
	if f.State != "burrowed" || hasAction(f, actor.ActionAttack) {
		t.Fatalf("burrowed mob facts = %+v, want state burrowed and no attack", f)
	}
	if !hasAction(f, actor.ActionObserve) {
		t.Fatal("observe should stay available")
	}
}

func TestActorFacts_RejectsForeignIdentities(t *testing.T) {
	reg := actorTestRegistry(t, Mob{ID: "bat-1", Kind: "bat", HP: 5, MaxHP: 5})

	for _, id := range []actor.ID{
		"mob:missing",
		actor.PlayerID("bat-1"), // a player whose slot happens to equal the mob ID
		"",
	} {
		if _, ok := reg.ActorFacts(id); ok {
			t.Fatalf("ActorFacts(%q) found a mob, want false", id)
		}
	}
}
