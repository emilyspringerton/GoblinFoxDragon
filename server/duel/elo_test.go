package duel

import "testing"

func TestEloMatchesTheBotLeague(t *testing.T) {
	for _, c := range []struct{ w, l, want int }{
		{1500, 1500, 16}, // even match: half of K
		{1500, 1900, 29}, // upset pays more
		{1900, 1500, 3},  // expected win pays little
		{2400, 1000, 1},  // never zero
	} {
		if got := EloWin(c.w, c.l); got != c.want {
			t.Errorf("EloWin(%d, %d) = %d, want %d", c.w, c.l, got, c.want)
		}
	}
	if e := EloExpected(1500, 1500); e != 0.5 {
		t.Errorf("EloExpected even = %v", e)
	}
}
