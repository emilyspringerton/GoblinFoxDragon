package main

// league_bots_market_test.go: the league bots price items sensibly, sell their loot, buy a person's underpriced listing,
// keep buy orders for crafting materials, and never trade with each other -- all through the real `ah` commands.

import (
	"math/rand"
	"path/filepath"
	"strings"
	"testing"
)

func installBotMarket(t *testing.T) {
	t.Helper()
	installMarketWorld(t, filepath.Join(t.TempDir(), "mud-ah.json"))
	if err := itemdefReg.LoadFile("../../data/items.json"); err != nil {
		t.Fatal(err)
	}
	if err := mobDropReg.LoadFile("../../data/mob_drops.json"); err != nil {
		t.Fatal(err)
	}
	old := leagueBotMarketChance
	leagueBotMarketChance = 1 // every decision trades
	t.Cleanup(func() { leagueBotMarketChance = old })
}

// run issues a bot's market command through the real command path.
func runBotCmd(t *testing.T, lp ladderPlayer, cmd string) {
	t.Helper()
	f := strings.Fields(cmd)
	if len(f) < 2 || f[0] != "ah" {
		t.Fatalf("not an ah command: %q", cmd)
	}
	cmdAH(lp.player, f[1:])
}

func TestBotFairPrice(t *testing.T) {
	installBotMarket(t)
	cases := []struct {
		id   string
		want func(int64) bool
		why  string
	}{
		{"hi-potion", func(v int64) bool { return v == 250 }, "a vendor item is its cheapest vendor price"},
		{"key-to-the-old-fort", func(v int64) bool { return v == 0 }, "key items are never traded"},
		{"guard-uniform", func(v int64) bool { return v == 0 }, "Ex items are never traded"},
		{"driftwood", func(v int64) bool { return v >= 10 && v <= 3000 }, "a dropped material is priced by its rarity"},
		{"no-such-thing-at-all", func(v int64) bool { return v == 0 }, "an unknown id has no price"},
	}
	for _, c := range cases {
		if v := botFairPrice(c.id); !c.want(v) {
			t.Errorf("%s = %d: %s", c.id, v, c.why)
		}
	}
	// the gear curve tracks the vendor blades: L5 ~270, L50 ~5520, L90 ~15120
	for _, c := range []struct{ l, lo, hi int64 }{{5, 250, 300}, {50, 5000, 6000}, {90, 13500, 16000}} {
		if v := 50*c.l + 12*c.l*c.l/10; v < c.lo || v > c.hi {
			t.Errorf("gear curve at L%d = %d, want %d..%d", c.l, v, c.lo, c.hi)
		}
	}
	// AH history wins: two sales at 40 and one at 400 -> the median, 40
	sal := marketPlayer("s1", "Sal", "char-sal", 0, map[string]int{"slime-oil": 3})
	bea := marketPlayer("s2", "Bea", "char-bea", 10_000, nil)
	for _, price := range []string{"40", "40", "400"} {
		cmdAH(sal.player, []string{"sell", "slime-oil", price})
		cmdAH(bea.player, []string{"buy", "slime-oil"})
	}
	if v := botFairPrice("slime-oil"); v != 40 {
		t.Errorf("slime-oil after sales at 40, 40, 400 = %d, want the median 40", v)
	}
}

func TestLeagueBotMarket_SellsLootNearFair(t *testing.T) {
	installBotMarket(t)
	moss := marketPlayer("headless:moss", "MossBot", "char-moss", 100, map[string]int{"driftwood": 7})
	rng := rand.New(rand.NewSource(3))
	cmd := leagueBotMarket(moss.player, rng)
	if botMarketSummary(cmd) != "sell driftwood" {
		t.Fatalf("a bot with loot and no spare flow did %q, want to sell its driftwood", cmd)
	}
	runBotCmd(t, moss, cmd)
	fair := botFairPrice("driftwood")
	st := gw.ah.State()
	if len(st.Listings) != leagueBotSellBatch || moss.inventory["driftwood"] != 7-leagueBotSellBatch {
		t.Fatalf("listed %d (bag %d), want a batch of %d\n%s", len(st.Listings), moss.inventory["driftwood"], leagueBotSellBatch, moss.text())
	}
	for _, l := range st.Listings {
		if l.Price < fair*3/4 || l.Price > fair*115/100 || l.SellerName != "MossBot" {
			t.Fatalf("listing %+v outside 75%%..115%% of fair %d", l, fair)
		}
	}
}

func TestLeagueBotMarket_UndercutsButNeverBelowTheFloor(t *testing.T) {
	installBotMarket(t)
	fair := botFairPrice("driftwood")
	sal := marketPlayer("s1", "Sal", "char-sal", 0, map[string]int{"driftwood": 1})
	cmdAH(sal.player, []string{"sell", "driftwood", itoa64(fair * 9 / 10)}) // a person asking 90%
	moss := marketPlayer("headless:moss", "MossBot", "char-moss", 100, map[string]int{"driftwood": 2})
	cmd := leagueBotMarket(moss.player, rand.New(rand.NewSource(1)))
	if want := fair * 9 / 10 * 98 / 100; !strings.HasPrefix(cmd, "ah sell driftwood "+itoa64(max(want, fair*3/4))+" ") {
		t.Fatalf("undercut = %q, want 2%% under the 90%% ask", cmd)
	}

	// a person dumping far under fair: the bot does not chase it below 75%
	installBotMarket(t)
	sal = marketPlayer("s1", "Sal", "char-sal", 0, map[string]int{"driftwood": 1})
	cmdAH(sal.player, []string{"sell", "driftwood", "1"})
	moss = marketPlayer("headless:moss", "MossBot", "char-moss", 100, map[string]int{"driftwood": 2})
	cmd = leagueBotMarket(moss.player, rand.New(rand.NewSource(1)))
	if !strings.HasPrefix(cmd, "ah sell driftwood "+itoa64(fair*3/4)+" ") {
		t.Fatalf("against a dumped ask = %q, want the 75%% floor %d", cmd, fair*3/4)
	}
}

func TestLeagueBotMarket_BuysAPersonsBargainButNotABots(t *testing.T) {
	installBotMarket(t)
	rook := marketPlayer("headless:rook", "RookBot", "char-rook", 0, map[string]int{"hi-potion": 1})
	cmdAH(rook.player, []string{"sell", "hi-potion", "50"}) // a bot's bargain: never bought by a bot
	moss := marketPlayer("headless:moss", "MossBot", "char-moss", 5_000, nil)
	if cmd := leagueBotMarket(moss.player, rand.New(rand.NewSource(1))); strings.HasPrefix(cmd, "ah buy L") {
		t.Fatalf("a bot bought another bot's listing: %q", cmd)
	}

	sal := marketPlayer("s1", "Sal", "char-sal", 0, map[string]int{"hi-potion": 1})
	cmdAH(sal.player, []string{"sell", "hi-potion", "100"}) // 40% of the 250 vendor price
	cmd := leagueBotMarket(moss.player, rand.New(rand.NewSource(1)))
	if !strings.HasPrefix(cmd, "ah buy L") {
		t.Fatalf("a bot with spare flow passed on a person's 40%% listing: %q", cmd)
	}
	runBotCmd(t, moss, cmd)
	if moss.inventory["hi-potion"] != 1 || moss.flow != 4_900 || sal.flow != 96 {
		t.Fatalf("after the buy: bot bag %v flow %d, seller flow %d\n%s", moss.inventory, moss.flow, sal.flow, moss.text())
	}

	// a 61% listing is not a bargain; nor is anything the bot cannot pay for and keep its reserve
	installBotMarket(t)
	sal = marketPlayer("s1", "Sal", "char-sal", 0, map[string]int{"hi-potion": 2})
	cmdAH(sal.player, []string{"sell", "hi-potion", "153"})
	moss = marketPlayer("headless:moss", "MossBot", "char-moss", 5_000, nil)
	if cmd := leagueBotMarket(moss.player, rand.New(rand.NewSource(1))); strings.HasPrefix(cmd, "ah buy L") {
		t.Fatalf("bought a 61%% listing: %q", cmd)
	}
	poor := marketPlayer("headless:quill", "QuillBot", "char-quill", leagueBotReserve+50, nil)
	cmdAH(sal.player, []string{"sell", "hi-potion", "100"})
	if cmd := leagueBotMarket(poor.player, rand.New(rand.NewSource(1))); strings.HasPrefix(cmd, "ah buy L") {
		t.Fatalf("a bot dipped into its reserve: %q", cmd)
	}
}

func TestLeagueBotMarket_KeepsBuyOrdersForMaterialsBelowItsAsks(t *testing.T) {
	installBotMarket(t)
	moss := marketPlayer("headless:moss", "MossBot", "char-moss", 50_000, nil)
	rng := rand.New(rand.NewSource(5))
	for i := 0; i < 4; i++ {
		if cmd := leagueBotMarket(moss.player, rng); cmd != "" {
			runBotCmd(t, moss, cmd)
		}
	}
	st := gw.ah.State()
	if len(st.Bids) != leagueBotMaxBids {
		t.Fatalf("buy orders = %d, want the cap %d\n%s", len(st.Bids), leagueBotMaxBids, moss.text())
	}
	wanted := map[string]bool{}
	for _, id := range leagueBotWantedMats {
		wanted[id] = true
	}
	held := int64(0)
	for _, b := range st.Bids {
		fair := botFairPrice(b.ItemID)
		if !wanted[b.ItemID] || b.Price != max(fair*7/10, 1) || b.BuyerName != "MossBot" {
			t.Fatalf("buy order %+v: want a wanted material at 70%% of fair %d", b, fair)
		}
		if b.Price >= fair*3/4 {
			t.Fatalf("bid %d is not under the bots' 75%% ask floor %d", b.Price, fair*3/4)
		}
		held += b.Price * int64(b.Qty)
	}
	if held > (50_000-leagueBotReserve)*2/5 {
		t.Fatalf("buy orders hold %d flow, more than a fifth of spare flow each", held)
	}

	// a person sells into one at once
	b := st.Bids[0]
	sal := marketPlayer("s1", "Sal", "char-sal", 0, map[string]int{b.ItemID: 1})
	cmdAH(sal.player, []string{"sell", b.ItemID, itoa64(b.Price)})
	if sal.flow != int(b.Price-b.Price*4/100) || moss.inventory[b.ItemID] != 1 {
		t.Fatalf("selling into the bot's order: seller flow %d, bot got %d\n%s", sal.flow, moss.inventory[b.ItemID], sal.text())
	}
}

func TestLeagueBotMarket_NeverTradesExOrKeyItems(t *testing.T) {
	installBotMarket(t)
	moss := marketPlayer("headless:moss", "MossBot", "char-moss", 100,
		map[string]int{"guard-uniform": 3, "key-to-the-old-fort": 1})
	if cmd := leagueBotMarket(moss.player, rand.New(rand.NewSource(1))); cmd != "" {
		t.Fatalf("a bot with only Ex and key items did %q, want nothing", cmd)
	}
}

func itoa64(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var b []byte
	for v > 0 {
		b = append([]byte{byte('0' + v%10)}, b...)
		v /= 10
	}
	if neg {
		b = append([]byte{'-'}, b...)
	}
	return string(b)
}
