package main

// league_bots_market_test.go: the league bots price items sensibly, sell their loot, buy a person's underpriced listing,
// keep buy orders for crafting materials, and never trade with each other -- all through the real `ah` commands.

import (
	"fmt"
	"math/rand"
	"path/filepath"
	"strings"
	"testing"

	"dragonsnshit/server/itemdef"
	"dragonsnshit/server/mobdrop"
)

// installBotMarket: a fresh auction house, and the real items and drop tables in FRESH registries, restored on cleanup (loading them
// into the shared globals leaked into later tests: the review caught TestSharedBehavior_ActorKillSharesXPAndOneTreasurePool
// failing after these ran).
func installBotMarket(t *testing.T) {
	t.Helper()
	installMarketWorld(t, filepath.Join(t.TempDir(), "mud-ah.json"))
	oldItems, oldDrops := itemdefReg, mobDropReg
	itemdefReg, mobDropReg = itemdef.NewRegistry(), mobdrop.NewRegistry()
	t.Cleanup(func() { itemdefReg, mobDropReg = oldItems, oldDrops })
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
		want int64
		why  string
	}{
		{"hi-potion", 250, "a vendor item is its cheapest vendor price"},
		{"key-to-the-old-fort", 0, "Ex (and key) items are never traded"},
		{"skiff-deed", 0, "a key item without the Ex flag is still never traded"},
		{"guard-uniform", 0, "Ex items are never traded"},
		{"driftwood", 24, "a dropped material by its easiest source: 12 / 0.5"},
		{"crown-of-madness", 5500, "gear no vendor sells and no mob drops: the level curve, 50*50 + 1.2*50^2"},
		{"mythril-sword", 2750, "rare L50 gear that drops 30% of the time: (5500 x3) x 0.05/0.30, not the full 16500"},
		{"no-such-thing-at-all", 0, "an unknown id has no price"},
	}
	for _, c := range cases {
		if v := botFairPrice(c.id); v != c.want {
			t.Errorf("%s = %d, want %d: %s", c.id, v, c.want, c.why)
		}
	}
}

// sellTo has seller list one unit of id at price, and buyer buy it.
func sellTo(t *testing.T, seller, buyer ladderPlayer, id string, price int64) {
	t.Helper()
	cmdAH(seller.player, []string{"sell", id, itoa64(price)})
	cmdAH(buyer.player, []string{"buy", id})
}

func TestBotFairPrice_OnlyRealTradeMovesItAndOnlySoFar(t *testing.T) {
	installBotMarket(t)
	base := botBasePrice("slime-oil")
	if base <= 0 {
		t.Fatalf("slime-oil has no base price")
	}
	// one wash between a person's two characters: nothing moves (the review's 40,000-flow exploit)
	main := marketPlayer("s1", "Main", "char-main", 1_000_000, nil)
	alt := marketPlayer("s2", "Alt", "char-alt", 0, map[string]int{"slime-oil": 20})
	sellTo(t, alt, main, "slime-oil", 40_000)
	if v := botFairPrice("slime-oil"); v != base {
		t.Fatalf("one 40,000 wash moved fair to %d, want the base %d", v, base)
	}
	// the same pair, many times, at 1 flow (free: the fee rounds to 0): still nothing
	for i := 0; i < 8; i++ {
		sellTo(t, alt, main, "slime-oil", 1)
	}
	if v := botFairPrice("slime-oil"); v != base {
		t.Fatalf("8 one-flow washes by one pair moved fair to %d, want the base %d", v, base)
	}
	// real trade: 3 sellers, 3 buyers, prices at 1.5x base: fair follows (the lower median)
	installBotMarket(t)
	var sellers, buyers []ladderPlayer
	for i := 0; i < 3; i++ {
		sellers = append(sellers, marketPlayer(fmt.Sprintf("s%d", i), fmt.Sprintf("Sel%d", i), fmt.Sprintf("char-sel%d", i), 0, map[string]int{"slime-oil": 5}))
		buyers = append(buyers, marketPlayer(fmt.Sprintf("b%d", i), fmt.Sprintf("Buy%d", i), fmt.Sprintf("char-buy%d", i), 1_000_000, nil))
	}
	for i := 0; i < 6; i++ {
		sellTo(t, sellers[i%3], buyers[(i+1)%3], "slime-oil", base*3/2)
	}
	if v := botFairPrice("slime-oil"); v != base*3/2 {
		t.Fatalf("after 6 sales at 1.5x base between 3 and 3 people, fair = %d, want %d", v, base*3/2)
	}
	// and however wild the trade, it stays within half..twice the base
	for i := 0; i < 12; i++ {
		sellTo(t, sellers[i%3], buyers[(i+2)%3], "slime-oil", base*50)
	}
	if v := botFairPrice("slime-oil"); v != base*2 {
		t.Fatalf("after sales at 50x base, fair = %d, want the 2x clamp %d", v, base*2)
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

	// another bot's cheap listing is not undercut: bots do not race each other down
	installBotMarket(t)
	rook := marketPlayer("headless:rook", "RookBot", "char-rook", 100, map[string]int{"driftwood": 1})
	cmdAH(rook.player, []string{"sell", "driftwood", itoa64(fair * 3 / 4)})
	moss = marketPlayer("headless:moss", "MossBot", "char-moss", 100, map[string]int{"driftwood": 2})
	cmd = leagueBotMarket(moss.player, rand.New(rand.NewSource(1)))
	if p := mustPrice(t, cmd); p < fair*95/100 {
		t.Fatalf("a bot undercut another bot: %q (fair %d)", cmd, fair)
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
		fair := botBasePrice(b.ItemID)
		if !wanted[b.ItemID] || b.Price != max(fair*7/10, 1) || b.BuyerName != "MossBot" {
			t.Fatalf("buy order %+v: want a wanted material at 70%% of base %d", b, fair)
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

// A bot never sells to a bot: not into another bot's buy order, and its ask sits above it so the house cannot match them.
func TestLeagueBotMarket_NeverSellsToABot(t *testing.T) {
	installBotMarket(t)
	fair := botFairPrice("driftwood")
	rook := marketPlayer("headless:rook", "RookBot", "char-rook", 50_000, nil)
	cmdAH(rook.player, []string{"buy", "driftwood", itoa64(fair * 9 / 10), "5"}) // a bot's generous bid, 90%
	moss := marketPlayer("headless:moss", "MossBot", "char-moss", 100, map[string]int{"driftwood": 3})
	cmd := leagueBotMarket(moss.player, rand.New(rand.NewSource(1)))
	if p := mustPrice(t, cmd); p <= fair*9/10 {
		t.Fatalf("a bot sold at or under another bot's bid: %q (bid %d)", cmd, fair*9/10)
	}
	runBotCmd(t, moss, cmd)
	if rook.inventory["driftwood"] != 0 {
		t.Fatalf("the house matched a bot's ask with a bot's bid: rook got %d", rook.inventory["driftwood"])
	}
	// a person's bid at 90% (on a fresh house: at the same price as a bot's older bid, the house would fill the bot's first, so the
	// bot rightly does not sell there) is taken at once
	installBotMarket(t)
	sal := marketPlayer("s1", "Sal", "char-sal", 50_000, nil)
	cmdAH(sal.player, []string{"buy", "driftwood", itoa64(fair * 9 / 10), "1"})
	moss2 := marketPlayer("headless:kestrel", "KestrelBot", "char-kestrel", 100, map[string]int{"driftwood": 3})
	if cmd := leagueBotMarket(moss2.player, rand.New(rand.NewSource(1))); cmd != "ah sell driftwood "+itoa64(fair*9/10)+" 1" {
		t.Fatalf("with a person's 90%% bid, the bot did %q", cmd)
	}
}

// What a bot buys: only items an NPC vendor sells, at 60% of that price or less. A person cannot sell it junk at an inflated price.
func TestLeagueBotMarket_BuysOnlyVendorPricedBargains(t *testing.T) {
	installBotMarket(t)
	main := marketPlayer("s1", "Main", "char-main", 1_000_000, nil)
	alt := marketPlayer("s2", "Alt", "char-alt", 0, map[string]int{"slime-oil": 5, "mythril-sword": 1})
	sellTo(t, alt, main, "slime-oil", 40_000)                               // the wash
	cmdAH(alt.player, []string{"sell", "slime-oil", "24000"})               // 60% of the washed price
	cmdAH(alt.player, []string{"sell", "mythril-sword", itoa64(16500 / 2)}) // half the old rare-gear curve
	moss := marketPlayer("headless:moss", "MossBot", "char-moss", 200_000, nil)
	if cmd := leagueBotMarket(moss.player, rand.New(rand.NewSource(1))); strings.HasPrefix(cmd, "ah buy L") {
		t.Fatalf("a bot bought a listing no vendor prices: %q", cmd)
	}
	// and a vendor bargain costs at most a fifth of its spare flow, and never one it already holds
	cmdAH(alt.player, []string{"sell", "hi-potion", "100"})
	alt.inventory["hi-potion"] = 1
	cmdAH(alt.player, []string{"sell", "hi-potion", "100"})
	moss.inventory["hi-potion"] = 1
	if cmd := leagueBotMarket(moss.player, rand.New(rand.NewSource(1))); strings.HasPrefix(cmd, "ah buy L") {
		t.Fatalf("a bot holding hi-potion bought another: %q", cmd)
	}
}

// What a bot sells is never under what a vendor pays for it, however low the market goes.
func TestLeagueBotMarket_NeverSellsUnderTheVendorsBuyBack(t *testing.T) {
	installBotMarket(t)
	_, hi := botVendorPrices("hi-potion")
	moss := marketPlayer("headless:moss", "MossBot", "char-moss", 100, map[string]int{"hi-potion": 3})
	sal := marketPlayer("s1", "Sal", "char-sal", 0, map[string]int{"hi-potion": 1})
	cmdAH(sal.player, []string{"sell", "hi-potion", "1"})
	if p := mustPrice(t, leagueBotMarket(moss.player, rand.New(rand.NewSource(1)))); p <= int64(hi/2) {
		t.Fatalf("a bot listed hi-potion at %d, at or under the vendor's buy-back %d", p, hi/2)
	}
}

func mustPrice(t *testing.T, cmd string) int64 {
	t.Helper()
	f := strings.Fields(cmd)
	if len(f) < 4 || f[0] != "ah" || f[1] != "sell" {
		t.Fatalf("not a sell: %q", cmd)
	}
	var v int64
	if _, err := fmt.Sscan(f[3], &v); err != nil {
		t.Fatalf("bad price in %q", cmd)
	}
	return v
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
