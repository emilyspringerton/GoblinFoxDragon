package main

// cozy_rules.go is PARENA/stdlib/shankpit/cozy_rules.prn in Go: the shared rules for the two cosy
// verbs, hugging a tree and kicking a dandelion. The .prn is the source of truth (SHANKPIT's C host
// and NOOBTOPIA run the same rules). There is no Go emitter on hand, so this is a hand port, held to
// the shared fixture: cozy_rules_test.go asserts every row of testdata/cozy_parity.txt (a copy of
// PARENA/stdlib/shankpit/cozy_parity.txt) and, when a sibling PARENA checkout is present, that the
// copy is current. Change the .prn first, re-emit the fixture, then change this file.
//
// Integer in, integer out, no state, no clock. Permille throughout (1000 == 1.0).

func cozyMin(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func cozyMax(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func cozyClamp(lo, hi, v int) int { return cozyMin(hi, cozyMax(lo, v)) }

func cozyAbs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

func cozySign(a int) int {
	switch {
	case a < 0:
		return -1
	case a > 0:
		return 1
	}
	return 0
}

// cozyMod never goes negative (the .prn's c-mod: truncating division, then lifted).
func cozyMod(a, n int) int {
	if n <= 0 {
		return 0
	}
	r := a - (a/n)*n
	if r < 0 {
		r += n
	}
	return r
}

func cozyKickCooldownMs() int     { return 900 }
func cozyKickLiftMilli() int      { return 60 }
func cozyKickPuffs(seed int) int  { return 3 + cozyMod(seed, 4) }
func cozyDaylightMilli() int      { return 250 }
func cozyHugCooldownMs() int      { return 8000 }
func cozyHugComfortMilli() int    { return 120 }
func cozyTrunkHuggableMilli() int { return 400 }
func cozyLineCount() int          { return 6 }

func cozyFlavorDaylight(sun int) int {
	if cozyClamp(0, 1000, sun) >= cozyDaylightMilli() {
		return 1
	}
	return 0
}

func cozyKickAllowed(isDandelion, cooldownLeftMs, sun int) int {
	if isDandelion == 1 && cooldownLeftMs <= 0 {
		return cozyFlavorDaylight(sun)
	}
	return 0
}

func cozyHugAllowed(trunkMilli, cooldownLeftMs int) int {
	if cozyClamp(0, 1000, trunkMilli) >= cozyTrunkHuggableMilli() && cooldownLeftMs <= 0 {
		return 1
	}
	return 0
}

// cozyHugDiminish is how much the n-th hug of a day is worth: flavour in GFD, never a gate on the count.
func cozyHugDiminish(hugsToday int) int {
	switch {
	case hugsToday <= 0:
		return 1000
	case hugsToday == 1:
		return 700
	case hugsToday == 2:
		return 500
	case hugsToday == 3:
		return 350
	case hugsToday == 4:
		return 250
	}
	return 200
}

func cozyComfortTarget(mood int) int {
	switch mood {
	case 4:
		return 200
	case 3:
		return 400
	case 1:
		return 800
	case 2:
		return 500
	}
	return 650
}

func cozyComfortDrift(comfort, target, ticks int) int {
	c := cozyClamp(0, 1000, comfort)
	t := cozyClamp(0, 1000, target)
	step := cozyMin(cozyAbs(t-c), cozyMax(0, ticks))
	return cozyClamp(0, 1000, c+cozySign(t-c)*step)
}

func cozyLineIndex(count, seed int) int {
	if count <= 0 {
		return 0
	}
	return cozyMod(seed, count)
}
