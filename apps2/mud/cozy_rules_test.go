package main

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"testing"
)

// Every row of the shared cosy fixture, the same rows SHANKPIT's cozy_test.c asserts.
func TestCozyRulesParity(t *testing.T) {
	f, err := os.Open("testdata/cozy_parity.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fs := strings.Fields(line)
		if len(fs) != 5 {
			t.Fatalf("row %q: want five integers", line)
		}
		n := make([]int, 5)
		for i, s := range fs {
			if n[i], err = strconv.Atoi(s); err != nil {
				t.Fatalf("row %q: %v", line, err)
			}
		}
		q, a, b, c, want := n[0], n[1], n[2], n[3], n[4]
		var got int
		switch q {
		case 0:
			got = cozyKickCooldownMs()
		case 1:
			got = cozyKickLiftMilli()
		case 2:
			got = cozyKickPuffs(a)
		case 3:
			got = cozyKickAllowed(a, b, c)
		case 4:
			got = cozyHugCooldownMs()
		case 5:
			got = cozyHugComfortMilli()
		case 6:
			got = cozyHugAllowed(a, b)
		case 7:
			got = cozyHugDiminish(a)
		case 8:
			got = cozyComfortTarget(a)
		case 9:
			got = cozyComfortDrift(a, b, c)
		case 10:
			got = cozyLineCount()
		case 11:
			got = cozyLineIndex(a, b)
		case 12:
			got = cozyFlavorDaylight(a)
		case 13:
			got = cozyTrunkHuggableMilli()
		case 14:
			got = cozyDaylightMilli()
		default:
			t.Fatalf("row %q: unknown question", line)
		}
		if got != want {
			t.Errorf("row %q: got %d", line, got)
		}
		rows++
	}
	if rows < 100 {
		t.Fatalf("read %d rows, want the whole fixture (103)", rows)
	}
}

// The vendored fixture must be PARENA's, when a sibling checkout is on hand.
func TestCozyParityFixtureIsCurrent(t *testing.T) {
	src, err := os.ReadFile("../../../PARENA/stdlib/shankpit/cozy_parity.txt")
	if err != nil {
		t.Skip("no sibling PARENA checkout")
	}
	have, _ := os.ReadFile("testdata/cozy_parity.txt")
	if string(src) != string(have) {
		t.Fatal("testdata/cozy_parity.txt is stale: copy PARENA/stdlib/shankpit/cozy_parity.txt and re-check cozy_rules.go against cozy_rules.prn")
	}
}
