package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/idunaclient"
	"dragonsnshit/server/market"
)

// installMarketWorld builds a world whose auction house is loaded from path, the way initWorld loads it.
func installMarketWorld(t *testing.T, path string) {
	t.Helper()
	installLadderWorld(t, filepath.Join(filepath.Dir(path), "mud-duels.json"))
	old := mudMarket
	t.Cleanup(func() { mudMarket = old })
	mudMarket = newMarketStore(path)
	gw.ah = mudMarket.house()
	gw.iduna = idunaclient.NewTraining()
}

func marketPlayer(slot, name, charID string, flow int, bag map[string]int) ladderPlayer {
	lp := ladderTestPlayer(slot, name)
	lp.flow = flow
	lp.inventory = map[string]int{}
	for k, v := range bag {
		lp.inventory[k] = v
	}
	join(lp, charID)
	return lp
}

func TestAHListingsSurviveARestartAndSellersGetPaid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mud-ah.json")
	installMarketWorld(t, path)
	sal := marketPlayer("s1", "Sal", "char-sal", 0, map[string]int{"slime-oil": 3})
	cmdAH(sal.player, []string{"sell", "slime-oil", "100", "2"})
	if sal.inventory["slime-oil"] != 1 || gw.ah.ActiveCount() != 2 {
		t.Fatalf("after listing 2 of 3: bag %d, listings %d\n%s", sal.inventory["slime-oil"], gw.ah.ActiveCount(), sal.text())
	}

	// The server restarts: a new store from the same file, the house rebuilt from it.
	installMarketWorld(t, path)
	if gw.ah.ActiveCount() != 2 {
		t.Fatalf("listings lost on restart: %d", gw.ah.ActiveCount())
	}
	// Sal reconnects on a different slot and still owns the listings.
	sal = marketPlayer("s7", "Sal", "char-sal", 0, map[string]int{"slime-oil": 1})
	cmdAH(sal.player, []string{"status"})
	if out := sal.text(); strings.Count(out, "SELL Slime Oil") != 2 || !strings.Contains(out, "[L") {
		t.Fatalf("status after reconnect:\n%s", out)
	}

	// Bea buys the cheapest: pays 100, Sal gets 96 (4% fee), Bea gets the ore.
	bea := marketPlayer("s2", "Bea", "char-bea", 500, nil)
	cmdAH(bea.player, []string{"buy", "slime-oil"})
	if bea.flow != 400 || bea.inventory["slime-oil"] != 1 {
		t.Fatalf("buyer: flow %d ore %d\n%s", bea.flow, bea.inventory["slime-oil"], bea.text())
	}
	if sal.flow != 96 || !strings.Contains(sal.text(), "Sold Slime Oil to Bea for 100 flow (fee 4): +96 flow.") {
		t.Fatalf("seller: flow %d\n%s", sal.flow, sal.text())
	}
}

func TestAHBuyOrdersEscrowFillAndRefund(t *testing.T) {
	installMarketWorld(t, filepath.Join(t.TempDir(), "mud-ah.json"))
	bea := marketPlayer("s2", "Bea", "char-bea", 1000, nil)
	sal := marketPlayer("s1", "Sal", "char-sal", 0, map[string]int{"fire-crystal": 5})

	// A buy order for 3 at 50 holds 150.
	cmdAH(bea.player, []string{"buy", "fire-crystal", "50", "3"})
	if bea.flow != 850 || len(gw.ah.BuyerBids("char-bea")) != 1 {
		t.Fatalf("escrow: flow %d\n%s", bea.flow, bea.text())
	}
	// Sal sells 2 at 40: they go into the buy order at ITS price, 50 each, at once.
	cmdAH(sal.player, []string{"sell", "fire-crystal", "40", "2"})
	if sal.flow != 2*(50-2) || gw.ah.ActiveCount() != 0 {
		t.Fatalf("seller into the bid: flow %d (want 96), listings %d\n%s", sal.flow, gw.ah.ActiveCount(), sal.text())
	}
	if bea.inventory["fire-crystal"] != 2 || bea.flow != 850 {
		t.Fatalf("bidder got %d crystals, flow %d", bea.inventory["fire-crystal"], bea.flow)
	}
	// Sal lists one more at 70: above the order, so it rests.
	cmdAH(sal.player, []string{"sell", "fire-crystal", "70"})
	if gw.ah.ActiveCount() != 1 {
		t.Fatalf("a listing above the bid filled")
	}
	// Bea cancels the rest of her order (1 at 50): 50 back.
	b := gw.ah.BuyerBids("char-bea")[0]
	cmdAH(bea.player, []string{"cancel", b.ID})
	if bea.flow != 900 || len(gw.ah.BuyerBids("char-bea")) != 0 {
		t.Fatalf("cancel refund: flow %d", bea.flow)
	}
	// A new order at 80 takes the 70 listing and refunds the 10 difference.
	cmdAH(bea.player, []string{"buy", "fire-crystal", "80"})
	if bea.flow != 900-70 || bea.inventory["fire-crystal"] != 3 {
		t.Fatalf("buy at 80 into a 70 ask: flow %d crystals %d\n%s", bea.flow, bea.inventory["fire-crystal"], bea.text())
	}
}

func TestAHOfflineSellerGetsTheDeliveryBox(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mud-ah.json")
	installMarketWorld(t, path)
	sal := marketPlayer("s1", "Sal", "char-sal", 0, map[string]int{"slime-oil": 1})
	cmdAH(sal.player, []string{"sell", "slime-oil", "200"})
	delete(gw.players, "s1") // Sal logs off
	delete(gw.charIDBySlot, "s1")

	bea := marketPlayer("s2", "Bea", "char-bea", 300, nil)
	cmdAH(bea.player, []string{"buy", "slime-oil"})
	if box := mudMarket.delivery["char-sal"]; box == nil || box.Flow != 192 {
		t.Fatalf("delivery box = %+v, want 192 flow", mudMarket.delivery["char-sal"])
	}
	// It survives a restart, and Sal gets it the first tick after logging back in.
	installMarketWorld(t, path)
	sal = marketPlayer("s9", "Sal", "char-sal", 10, nil)
	marketTick(ladderClock.Now())
	if sal.flow != 202 || len(mudMarket.delivery) != 0 || !strings.Contains(sal.text(), "While you were away") {
		t.Fatalf("delivery: flow %d box %v\n%s", sal.flow, mudMarket.delivery, sal.text())
	}
}

func TestAHBuyByIDBuysThatListingAndExpiryReturnsItems(t *testing.T) {
	installMarketWorld(t, filepath.Join(t.TempDir(), "mud-ah.json"))
	sal := marketPlayer("s1", "Sal", "char-sal", 0, map[string]int{"slime-oil": 2})
	cmdAH(sal.player, []string{"sell", "slime-oil", "10"})
	cmdAH(sal.player, []string{"sell", "slime-oil", "30"})
	var dear market.Listing
	for _, l := range gw.ah.SellerListings("char-sal") {
		if l.Price == 30 {
			dear = l
		}
	}
	bea := marketPlayer("s2", "Bea", "char-bea", 100, nil)
	cmdAH(bea.player, []string{"buy", strings.ToLower(dear.ID)})
	if bea.flow != 70 {
		t.Fatalf("bought by id paid %d, want 30 (the listing asked for, not the cheapest)", 100-bea.flow)
	}
	// The 10 listing expires after a week and comes back to Sal.
	ladderClock.Advance(market.OrderLifetime + time.Minute)
	marketTick(ladderClock.Now())
	if sal.inventory["slime-oil"] != 1 || gw.ah.ActiveCount() != 0 || !strings.Contains(sal.text(), "expired; returned") {
		t.Fatalf("expiry: ore %d listings %d\n%s", sal.inventory["slime-oil"], gw.ah.ActiveCount(), sal.text())
	}
	// Your own listing is never "the cheapest" for you.
	cmdAH(sal.player, []string{"sell", "slime-oil", "5"})
	cmdAH(sal.player, []string{"buy", "slime-oil"})
	if !strings.Contains(sal.text(), "Nobody else is selling Slime Oil") {
		t.Fatalf("bought own listing:\n%s", sal.text())
	}
}

func TestBazaarIsPerCharacterAndSurvivesReconnect(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mud-ah.json")
	installMarketWorld(t, path)
	sal := marketPlayer("s1", "Sal", "char-sal", 0, map[string]int{"slime-oil": 4})
	cmdBazaar(sal.player, []string{"set", "slime-oil", "25"})

	// Restart and reconnect on another slot: still open.
	installMarketWorld(t, path)
	sal = marketPlayer("s5", "Sal", "char-sal", 0, map[string]int{"slime-oil": 4})
	bea := marketPlayer("s2", "Bea", "char-bea", 100, nil)
	cmdBazaar(bea.player, []string{"browse"})
	cmdBazaar(bea.player, []string{"list", "sal"})
	if out := bea.text(); !strings.Contains(out, "Sal") || !strings.Contains(out, "Slime Oil") || !strings.Contains(out, "x4") {
		t.Fatalf("browse/list:\n%s", out)
	}
	cmdBazaar(bea.player, []string{"buy", "Sal", "slime-oil", "3"})
	if bea.flow != 25 || bea.inventory["slime-oil"] != 3 || sal.flow != 75 || sal.inventory["slime-oil"] != 1 {
		t.Fatalf("buy 3: bea flow %d ore %d, sal flow %d ore %d\n%s", bea.flow, bea.inventory["slime-oil"], sal.flow, sal.inventory["slime-oil"], bea.text())
	}
	cmdBazaar(sal.player, []string{"buy", "Sal", "slime-oil"})
	if !strings.Contains(sal.text(), "That's your own bazaar.") {
		t.Fatalf("self-buy:\n%s", sal.text())
	}
	cmdBazaar(sal.player, []string{"remove", "slime-oil"})
	cmdBazaar(bea.player, []string{"buy", "Sal", "slime-oil"})
	if !strings.Contains(bea.text(), "Sal is not selling Slime Oil") {
		t.Fatalf("buy after remove:\n%s", bea.text())
	}
}

func TestSVAHMineAndBookCarryBothSides(t *testing.T) {
	installMarketWorld(t, filepath.Join(t.TempDir(), "mud-ah.json"))
	bea := marketPlayer("s2", "Bea", "char-bea", 1000, map[string]int{"slime-oil": 2})
	sal := marketPlayer("s1", "Sal", "char-sal", 0, map[string]int{"slime-oil": 1})
	cmdAH(sal.player, []string{"sell", "slime-oil", "90"})
	cmdAH(bea.player, []string{"buy", "slime-oil", "60", "2"})
	got := svAHBookLine(bea.player, "slime-oil")
	if !strings.HasPrefix(got, "SVAHBOOK slime-oil|Slime Oil|90:1||L") || !strings.HasSuffix(got, "|60:2|2") {
		t.Fatalf("book: %q", got)
	}
	// Sal's own listing is not "the cheapest" offered to Sal.
	if got := svAHBookLine(sal.player, "slime-oil"); !strings.Contains(got, "|90:1|||60:2|0") {
		t.Fatalf("book for the seller: %q", got)
	}
	mine := svAHMineLine(bea.player)
	if !strings.HasPrefix(mine, "SVAHMINE B") || !strings.Contains(mine, ",B,slime-oil,Slime Oil,60,2") || !strings.Contains(mine, "|slime-oil,Slime Oil,2,60,90") {
		t.Fatalf("mine: %q", mine)
	}
}
