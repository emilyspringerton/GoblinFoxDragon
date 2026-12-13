package actor

import (
	"reflect"
	"testing"
)

func TestViewWire_RoundTripsEveryFact(t *testing.T) {
	v := View{Zone: 7, Actors: []Facts{
		{
			ID: "mob:worm-3", Kind: KindMob, Name: "Fledgling Worm", MobKind: "worm",
			Zone: 7, Pos: Vec3{X: -12.5, Y: 2, Z: 3.25}, HP: 40, MaxHP: 60,
			State: "pursuing", Target: "player:hero",
			Actions: []Action{ActionObserve, ActionAttack},
		},
		{
			ID: "player:hero", Kind: KindPlayer, Name: "Hero, the; Bold",
			Zone: 7, Pos: Vec3{X: 1, Y: 0, Z: -2}, HP: 0, MaxHP: 500,
			State: "dead", Actions: []Action{ActionObserve},
		},
		{
			ID: "player:empty", Kind: KindPlayer, Name: "No Actions",
			Zone: 7, HP: 10, MaxHP: 10, State: "idle",
		},
	}}

	line := EncodeView(v)
	got, err := DecodeView(line)
	if err != nil {
		t.Fatalf("DecodeView(%q): %v", line, err)
	}
	if !reflect.DeepEqual(got, v) {
		t.Fatalf("round trip differs:\n got %+v\nwant %+v\nline %q", got, v, line)
	}
}

func TestViewWire_EmptyView(t *testing.T) {
	v := View{Zone: 3}
	got, err := DecodeView(EncodeView(v))
	if err != nil {
		t.Fatalf("DecodeView: %v", err)
	}
	if got.Zone != 3 || len(got.Actors) != 0 {
		t.Fatalf("empty view decoded as %+v", got)
	}
}

func TestViewWire_SeparatorsInStringsCannotChangeTheShape(t *testing.T) {
	f := Facts{
		ID: "mob:weird", Kind: KindMob, Name: "a,b;c+d%", MobKind: "worm;kind",
		Zone: 1, Pos: Vec3{X: 0.1, Y: 0, Z: 0.2}, HP: 1, MaxHP: 1,
		State: "idle", Target: "",
		Actions: []Action{ActionObserve},
	}
	line := EncodeView(View{Zone: 1, Actors: []Facts{f}})
	if got, err := DecodeView(line); err != nil {
		t.Fatalf("DecodeView(%q): %v", line, err)
	} else if len(got.Actors) != 1 || !reflect.DeepEqual(got.Actors[0], f) {
		t.Fatalf("escaped fields did not survive: %+v from %q", got.Actors, line)
	}
}

func TestViewWire_RejectsMalformedInput(t *testing.T) {
	cases := []string{
		"",
		"not-a-zone 1,2",
		"3 a,b,c", // too few fields
	}
	for _, c := range cases {
		if _, err := DecodeView(c); err == nil {
			t.Errorf("DecodeView(%q) accepted malformed input", c)
		}
	}
}

func TestViewWire_UsesTheZoneFromTheLine(t *testing.T) {
	// A fact's own Zone is not on the wire: the view's zone is the scene, and a
	// decoded fact belongs to it.
	f := Facts{ID: "mob:w", Kind: KindMob, Name: "W", Zone: 1, HP: 5, MaxHP: 5, State: "idle"}
	v, err := DecodeView(EncodeView(View{Zone: 9, Actors: []Facts{f}}))
	if err != nil {
		t.Fatalf("DecodeView: %v", err)
	}
	if v.Actors[0].Zone != 9 {
		t.Fatalf("decoded fact zone = %d, want the line's 9", v.Actors[0].Zone)
	}
}

func TestViewWire_RoundTripsAnNPC(t *testing.T) {
	f := Facts{ID: NPCID("shipwright-garrow"), Kind: KindNPC, Name: "Shipwright Garrow", Zone: 19,
		Pos: Vec3{X: 4, Z: -6}, State: "idle", Actions: []Action{ActionObserve}}
	v, err := DecodeView(EncodeView(View{Zone: 19, Actors: []Facts{f}}))
	if err != nil {
		t.Fatal(err)
	}
	got, ok := v.Actor("npc:shipwright-garrow")
	if !ok || got.Kind != KindNPC || got.Name != "Shipwright Garrow" || got.Pos != f.Pos {
		t.Fatalf("npc did not survive the wire: %+v", v.Actors)
	}
}
