package main

import (
	"strings"
	"testing"
)

// svnear: the room behind each compass exit; no entry = no exit (the SURVIVAL client walls that edge).
func TestSVNearLine(t *testing.T) {
	exits[-7] = map[string]int{"north": 0, "south": 1, "east": 2, "up": 3} // a room with no west exit (and an up, which is not a compass edge)
	defer delete(exits, -7)
	line := svNearLine(-7)
	if !strings.HasPrefix(line, "SVNEAR ") {
		t.Fatalf("got %q", line)
	}
	got := map[string]string{}
	for _, part := range strings.Split(strings.TrimPrefix(line, "SVNEAR "), ";") {
		kv := strings.SplitN(part, "=", 2)
		if len(kv) != 2 || kv[1] == "" {
			t.Fatalf("bad part %q in %q", part, line)
		}
		got[kv[0]] = kv[1]
	}
	for _, d := range []string{"n", "s", "e"} {
		if got[d] == "" {
			t.Errorf("missing %s in %q", d, line)
		}
	}
	if _, ok := got["w"]; ok {
		t.Errorf("no west exit, got %q", line)
	}
	if got["n"] != zoneName(0) || len(got) != 3 {
		t.Errorf("got %v, want n=%q and three entries", got, zoneName(0))
	}
	if svNearLine(-12345) != "SVNEAR " {
		t.Errorf("a room with no exits: %q", svNearLine(-12345))
	}
}
