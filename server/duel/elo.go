package duel

import "math"

// Elo for the duel ladder (SHANKPIT Dec 9 plan, 14b step 3). The same formula and constants as the bot
// training league's rl_league.py (DEFAULT_ELO 1500, ELO_K 32, the 400-point logistic), so a trained bot's
// training Elo and a player's ladder rating are on one scale.
const (
	EloStart = 1500
	EloK     = 32.0
)

// EloExpected is the probability that a player rated a beats one rated b.
func EloExpected(a, b int) float64 {
	return 1.0 / (1.0 + math.Pow(10, float64(b-a)/400.0))
}

// EloWin returns the points the winner gains and the loser gives up when a winner rated w beats a loser
// rated l. The exchange is zero-sum and at least 1, so a win always counts for something: an upset pays
// up to 31, beating a much weaker player as little as 1.
func EloWin(w, l int) int {
	d := int(math.Round(EloK * (1 - EloExpected(w, l))))
	if d < 1 {
		d = 1
	}
	return d
}
