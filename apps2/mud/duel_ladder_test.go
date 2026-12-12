package main

import (
	"bufio"
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	combatTp "dragonsnshit/server/combat"
	"dragonsnshit/server/duel"
	"dragonsnshit/server/gameclock"
	"dragonsnshit/server/mob"
	status "dragonsnshit/server/status"
	"dragonsnshit/server/xp"
)

type ladderPlayer struct {
	*player
	out *bytes.Buffer
}

func ladderTestPlayer(slot, name string) ladderPlayer {
	out := &bytes.Buffer{}
	return ladderPlayer{&player{
		slot: slot, name: name, w: bufio.NewWriter(out),
		combat: &mob.PlayerCombat{}, tp: &combatTp.TPState{}, statFX: status.New(), charXP: xp.NewCharXP(),
	}, out}
}

func (lp ladderPlayer) text() string {
	_ = lp.w.Flush()
	return lp.out.String()
}

// ladderClock is the game clock the ladder tests run on; installLadderWorld installs it once per test.
var ladderClock *gameclock.Manual

// installLadderWorld builds a duel world whose ladder lives in a temp file, wired the way initWorld wires it.
func installLadderWorld(t *testing.T, path string) {
	t.Helper()
	if ladderClock == nil || gameclock.Get() != gameclock.Clock(ladderClock) {
		ladderClock = useManualClock(t, time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC))
	}
	oldW, oldLadder := gw, mudDuelLadder
	t.Cleanup(func() { gw, mudDuelLadder = oldW, oldLadder })
	mudDuelLadder = newDuelLadderStore(path)
	gw = &world{duelMgr: duel.NewManager(), players: map[string]*player{}, charIDBySlot: map[string]string{}}
	gw.duelMgr.OnResult = onDuelResult
}

func join(lp ladderPlayer, charID string) {
	gw.players[lp.slot] = lp.player
	if charID != "" {
		gw.charIDBySlot[lp.slot] = charID
	}
}

// forfeitDuel plays a duel that counts: both fighters are present, it lasts `length`, then the challenger
// forfeits. Afterwards the clock moves on an hour so the next duel starts fresh.
func forfeitDuel(t *testing.T, challenger, defender ladderPlayer) {
	playDuel(t, challenger, defender, 30*time.Second)
}

func playDuel(t *testing.T, challenger, defender ladderPlayer, length time.Duration) {
	t.Helper()
	cmdDuelChallenge(challenger.player, defender.name)
	cmdDuelAccept(defender.player)
	if gw.duelMgr.ActiveDuel(challenger.slot) == nil {
		t.Fatalf("duel %s vs %s did not start:\n%s\n%s", challenger.name, defender.name, challenger.text(), defender.text())
	}
	ladderClock.Advance(length)
	challenger.lastInputAt, defender.lastInputAt = gameclock.Now(), gameclock.Now()
	cmdDuelForfeit(challenger.player)
	ladderClock.Advance(time.Hour)
}

// The plan's blocker: ratings must survive a restart and a reconnect, because they belong to the character,
// not to the session slot.
func TestDuelRatingsSurviveRestartAndReconnect(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mud-duels.json")
	installLadderWorld(t, path)
	alice, bob := ladderTestPlayer("s1", "Alice"), ladderTestPlayer("s2", "Bob")
	join(alice, "char-alice")
	join(bob, "char-bob")

	forfeitDuel(t, alice, bob)
	if !strings.Contains(bob.text(), "You win! (+16 rating, now 1516)") {
		t.Fatalf("winner message: %q", bob.text())
	}
	if !strings.Contains(alice.text(), "(-16 rating, now 1484)") {
		t.Fatalf("loser message: %q", alice.text())
	}

	// Restart: a fresh world and a fresh store read from the same file.
	installLadderWorld(t, path)
	if r := mudDuelLadder.get("char-bob"); r.Rating != 1516 || r.Wins != 1 || r.Name != "Bob" {
		t.Fatalf("bob after restart = %+v", r)
	}
	if r := mudDuelLadder.get("char-alice"); r.Rating != 1484 || r.Losses != 1 {
		t.Fatalf("alice after restart = %+v", r)
	}

	// Reconnect under new slots: the same characters carry on from their saved ratings.
	alice2, bob2 := ladderTestPlayer("s7", "Alice"), ladderTestPlayer("s9", "Bob")
	join(alice2, "char-alice")
	join(bob2, "char-bob")
	forfeitDuel(t, alice2, bob2)
	if r := mudDuelLadder.get("char-bob"); r.Rating != 1531 || r.Wins != 2 {
		t.Fatalf("bob after reconnect = %+v, want 1531 (1516 + 15 for beating a 1484) and 2 wins", r)
	}

	viewer := ladderTestPlayer("s3", "Carol")
	join(viewer, "char-carol")
	cmdLeaderboard(viewer.player, nil)
	board := viewer.text()
	for _, want := range []string{"Bob", "1531", "2-0", "Alice", "1469", "0-2", "You: unranked (rating 1500"} {
		if !strings.Contains(board, want) {
			t.Fatalf("leaderboard missing %q:\n%s", want, board)
		}
	}
	if strings.Index(board, "Bob") > strings.Index(board, "Alice") {
		t.Fatalf("leaderboard order wrong:\n%s", board)
	}
}

func TestGuestDuelsAreUnratedAndWithdrawIsNotAForfeit(t *testing.T) {
	installLadderWorld(t, filepath.Join(t.TempDir(), "mud-duels.json"))
	guest, bob := ladderTestPlayer("s1", "Guesty"), ladderTestPlayer("s2", "Bob")
	join(guest, "")
	join(bob, "char-bob")

	forfeitDuel(t, guest, bob)
	if !strings.Contains(bob.text(), "unrated") || len(mudDuelLadder.data) != 0 {
		t.Fatalf("guest duel was rated: %q %+v", bob.text(), mudDuelLadder.data)
	}

	cmdDuelChallenge(bob.player, "Guesty")
	cmdDuelForfeit(bob.player)
	if !strings.Contains(bob.text(), "You withdraw your duel challenge.") {
		t.Fatalf("withdraw message: %q", bob.text())
	}
	cmdLeaderboard(guest.player, nil)
	if !strings.Contains(guest.text(), "No rated duels yet.") {
		t.Fatalf("leaderboard: %q", guest.text())
	}
}

// The live world must feed the ladder; the tests above wire the hook themselves.
func TestInitWorldWiresTheDuelLadder(t *testing.T) {
	if w := initWorld(); w.duelMgr.OnResult == nil {
		t.Fatal("initWorld does not connect duel results to the per-character ladder")
	}
}

func TestDuelAntiAbuseRules(t *testing.T) {
	installLadderWorld(t, filepath.Join(t.TempDir(), "mud-duels.json"))
	alice, bob := ladderTestPlayer("s1", "Alice"), ladderTestPlayer("s2", "Bob")
	join(alice, "char-alice")
	join(bob, "char-bob")

	// An instant forfeit is unrated.
	playDuel(t, alice, bob, 3*time.Second)
	if !strings.Contains(bob.text(), "unrated: the duel lasted under 10 seconds") || len(mudDuelLadder.data) != 0 {
		t.Fatalf("short duel: %q %+v", bob.text(), mudDuelLadder.data)
	}

	// An idle fighter: nothing typed for over two minutes before the end.
	cmdDuelChallenge(alice.player, "Bob")
	cmdDuelAccept(bob.player)
	alice.lastInputAt = gameclock.Now()
	bob.lastInputAt = gameclock.Now().Add(-5 * time.Minute)
	ladderClock.Advance(time.Minute)
	alice.lastInputAt = gameclock.Now()
	cmdDuelForfeit(alice.player)
	if !strings.Contains(alice.text(), "unrated: Bob was idle") || len(mudDuelLadder.data) != 0 {
		t.Fatalf("idle duel: %q", alice.text())
	}
	ladderClock.Advance(time.Hour)

	// The pair limit: three rated duels a day between the same two, the fourth is unrated.
	for i := 0; i < 3; i++ {
		forfeitDuel(t, alice, bob)
	}
	if r := mudDuelLadder.get("char-bob"); r.Wins != 3 {
		t.Fatalf("bob after 3 rated duels = %+v", r)
	}
	forfeitDuel(t, alice, bob)
	if r := mudDuelLadder.get("char-bob"); r.Wins != 3 || !strings.Contains(bob.text(), "already had 3 rated duels") {
		t.Fatalf("4th duel was rated: %+v", r)
	}
	// The limit survives a restart, and expires after the window.
	installLadderWorld(t, mudDuelLadder.path)
	join(alice, "char-alice")
	join(bob, "char-bob")
	forfeitDuel(t, alice, bob)
	if r := mudDuelLadder.get("char-bob"); r.Wins != 3 {
		t.Fatalf("pair limit forgotten across a restart: %+v", r)
	}
	ladderClock.Advance(24 * time.Hour)
	forfeitDuel(t, alice, bob)
	if r := mudDuelLadder.get("char-bob"); r.Wins != 4 {
		t.Fatalf("pair limit did not expire: %+v", r)
	}
}

// Seasons: a calendar month. When it ends its final table is archived, the season ratings reset to 1500 and the
// all-time ladder carries on.
func TestDuelSeasonsResetAndArchive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mud-duels.json")
	installLadderWorld(t, path) // clock: 2026-12-12
	alice, bob := ladderTestPlayer("s1", "Alice"), ladderTestPlayer("s2", "Bob")
	join(alice, "char-alice")
	join(bob, "char-bob")
	forfeitDuel(t, alice, bob)
	forfeitDuel(t, alice, bob)
	cmdLeaderboard(bob.player, nil)
	if out := bob.text(); !strings.Contains(out, "December 2026 season (ends Jan 1)") || !strings.Contains(out, "You: #1, rating 1531, 2-0.") {
		t.Fatalf("december board:\n%s", out)
	}

	// Into January, across a restart: the season rolls over on first use.
	ladderClock.Advance(25 * 24 * time.Hour)
	installLadderWorld(t, path)
	join(alice, "char-alice")
	join(bob, "char-bob")
	viewer := ladderTestPlayer("s3", "Bob")
	join(viewer, "char-bob")
	cmdLeaderboard(viewer.player, nil)
	out := viewer.text()
	if !strings.Contains(out, "January 2027 season") || !strings.Contains(out, "No rated duels yet.") || !strings.Contains(out, "You: unranked (rating 1500") {
		t.Fatalf("january board:\n%s", out)
	}
	if r := mudDuelLadder.get("char-bob"); r.Rating != 1531 || r.Wins != 2 {
		t.Fatalf("all-time record lost at the season change: %+v", r)
	}
	cmdLeaderboard(viewer.player, []string{"all"})
	cmdLeaderboard(viewer.player, []string{"seasons"})
	cmdLeaderboard(viewer.player, []string{"2026-12"})
	out = viewer.text()
	for _, want := range []string{"all time", "You: #1, rating 1531, 2-0.", "2026-12  December 2026   champion Bob (1531, 2-0)",
		"December 2026 season, final", "You finished #1, rating 1531, 2-0."} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}

	// A January duel starts from 1500 again: an even match, +16. The viewer session (a second "Bob") leaves first: with two
	// players named Bob online, `duel Bob` picks one in map order, and half the time the challenge went to the viewer, so Bob
	// had nothing to accept (this test flaked the GFD deploy gate).
	delete(gw.players, viewer.slot)
	delete(gw.charIDBySlot, viewer.slot)
	forfeitDuel(t, alice, bob)
	if r := mudDuelLadder.getSeason("char-bob"); r.Rating != 1516 || r.Wins != 1 {
		t.Fatalf("january season record = %+v, want 1516 1-0", r)
	}
	if r := mudDuelLadder.get("char-bob"); r.Wins != 3 {
		t.Fatalf("all-time wins = %d, want 3", r.Wins)
	}
}
