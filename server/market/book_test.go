package market

import (
	"encoding/json"
	"testing"
	"time"
)

func withClock(t *testing.T, start time.Time) *time.Time {
	t.Helper()
	now := start
	old := nowFn
	nowFn = func() time.Time { return now }
	t.Cleanup(func() { nowFn = old })
	return &now
}

// A bid that crosses resting asks buys the cheapest first, at the ASKS' prices, and gets the rest of its escrow back.
func TestBidMatchesCheapestAsksAtTheirPrice(t *testing.T) {
	now := withClock(t, time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC))
	ah := New()
	mustPost := func(seller string, price int64) Listing {
		l, fills, err := ah.Post(seller, seller, "iron-ore", "Iron Ore", CatMaterials, price, 1)
		if err != nil || len(fills) != 0 {
			t.Fatalf("post %d: %v %v", price, err, fills)
		}
		*now = now.Add(time.Second)
		return l
	}
	mustPost("s1", 120)
	mustPost("s2", 100)
	mustPost("s3", 100) // same price, later: second in line
	mustPost("s4", 200) // above the bid: stays

	bid, fills, err := ah.PlaceBid("b1", "Bea", "iron-ore", "Iron Ore", CatMaterials, 150, 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(fills) != 3 {
		t.Fatalf("fills = %d, want 3 (100, 100, 120; not 200)", len(fills))
	}
	if fills[0].SellerID != "s2" || fills[1].SellerID != "s3" || fills[2].SellerID != "s1" {
		t.Fatalf("fill order = %s %s %s, want s2 s3 s1 (price, then time)", fills[0].SellerID, fills[1].SellerID, fills[2].SellerID)
	}
	var paid, refund int64
	for _, f := range fills {
		paid += f.Price
		refund += f.Refund
	}
	if paid != 320 || refund != 3*150-320 {
		t.Fatalf("paid %d refund %d, want 320 and 130", paid, refund)
	}
	if fills[0].Fee != 4 || fills[0].Proceeds() != 96 {
		t.Fatalf("fee on 100 = %d (proceeds %d), want 4%% = 4", fills[0].Fee, fills[0].Proceeds())
	}
	if bid.ID == "" || bid.Qty != 1 || bid.Price != 150 {
		t.Fatalf("resting bid = %+v, want 1 left at 150", bid)
	}
	bk := ah.BookFor("iron-ore")
	if len(bk.Asks) != 1 || bk.Asks[0].Price != 200 || len(bk.Bids) != 1 || bk.Bids[0].Qty != 1 {
		t.Fatalf("book after = %+v", bk)
	}
	if len(bk.History) != 3 || bk.History[0].Price != 120 {
		t.Fatalf("history = %+v, newest (120) first", bk.History)
	}
}

// A listing posted at or under the best bid sells to it at once, at the BID's price.
func TestPostSellsIntoTheBestBidAtItsPrice(t *testing.T) {
	now := withClock(t, time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC))
	ah := New()
	ah.PlaceBid("b1", "Bea", "fire-crystal", "Fire Crystal", CatCrystals, 50, 1)
	*now = now.Add(time.Second)
	ah.PlaceBid("b2", "Bo", "fire-crystal", "Fire Crystal", CatCrystals, 80, 1)
	*now = now.Add(time.Second)
	ah.PlaceBid("b3", "Bix", "fire-crystal", "Fire Crystal", CatCrystals, 80, 1) // same price, later

	l, fills, err := ah.Post("s1", "Sal", "fire-crystal", "Fire Crystal", CatCrystals, 60, 1)
	if err != nil || l.ID != "" || len(fills) != 1 {
		t.Fatalf("post = %+v %v %v", l, fills, err)
	}
	f := fills[0]
	if f.BuyerID != "b2" || f.Price != 80 || f.Refund != 0 || f.SellerName != "Sal" {
		t.Fatalf("fill = %+v, want b2 (oldest at 80) at 80", f)
	}
	// Under every bid's price: rests.
	l, fills, _ = ah.Post("s1", "Sal", "fire-crystal", "Fire Crystal", CatCrystals, 90, 1)
	if l.ID == "" || len(fills) != 0 {
		t.Fatalf("a listing above every bid sold: %+v", fills)
	}
}

// Nobody trades with themselves: their own orders are skipped, not matched.
func TestNoSelfMatch(t *testing.T) {
	withClock(t, time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC))
	ah := New()
	ah.Post("me", "Me", "iron-ore", "Iron Ore", CatMaterials, 10, 1)
	_, fills, _ := ah.PlaceBid("me", "Me", "iron-ore", "Iron Ore", CatMaterials, 50, 1)
	if len(fills) != 0 {
		t.Fatalf("matched my own listing")
	}
	l, fills, _ := ah.Post("me", "Me", "iron-ore", "Iron Ore", CatMaterials, 5, 1)
	if len(fills) != 0 || l.ID == "" {
		t.Fatalf("sold into my own bid")
	}
}

func TestBuyListingBuysThatListing(t *testing.T) {
	withClock(t, time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC))
	ah := New()
	cheap, _, _ := ah.Post("s1", "S1", "iron-ore", "Iron Ore", CatMaterials, 10, 1)
	dear, _, _ := ah.Post("s2", "S2", "iron-ore", "Iron Ore", CatMaterials, 30, 1)
	f, err := ah.BuyListing("b", "B", dear.ID)
	if err != nil || f.ListingID != dear.ID || f.Price != 30 || f.SellerID != "s2" {
		t.Fatalf("bought %+v %v, want exactly %s", f, err, dear.ID)
	}
	if _, ok := ah.Listing(cheap.ID); !ok {
		t.Fatalf("the cheaper listing was taken instead")
	}
	if _, err := ah.BuyListing("s1", "S1", cheap.ID); err != ErrSelfPurchase {
		t.Fatalf("self buy err = %v", err)
	}
}

func TestCancelBidAndOwnership(t *testing.T) {
	withClock(t, time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC))
	ah := New()
	b, _, _ := ah.PlaceBid("b1", "B", "iron-ore", "Iron Ore", CatMaterials, 20, 3)
	if _, err := ah.CancelBid("b2", b.ID); err != ErrNotBuyer {
		t.Fatalf("someone else cancelled: %v", err)
	}
	got, err := ah.CancelBid("b1", b.ID)
	if err != nil || got.Price*int64(got.Qty) != 60 {
		t.Fatalf("cancel = %+v %v, escrow 60", got, err)
	}
	if len(ah.BuyerBids("b1")) != 0 {
		t.Fatalf("bid still listed")
	}
}

func TestExpireReturnsOldOrders(t *testing.T) {
	now := withClock(t, time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC))
	ah := New()
	ah.Post("s", "S", "iron-ore", "Iron Ore", CatMaterials, 10, 1)
	ah.PlaceBid("b", "B", "fire-crystal", "Fire Crystal", CatCrystals, 5, 2)
	*now = now.Add(OrderLifetime - time.Minute)
	if ls, bs := ah.Expire(*now); len(ls)+len(bs) != 0 {
		t.Fatalf("expired early")
	}
	*now = now.Add(time.Minute)
	ls, bs := ah.Expire(*now)
	if len(ls) != 1 || len(bs) != 1 || ah.ActiveCount() != 0 || len(ah.BuyerBids("b")) != 0 {
		t.Fatalf("expire = %d listings %d bids", len(ls), len(bs))
	}
}

// The whole house round-trips through JSON (the MUD saves it after every change).
func TestStateRoundTrip(t *testing.T) {
	withClock(t, time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC))
	ah := New()
	ah.Post("s", "Sal", "iron-ore", "Iron Ore", CatMaterials, 40, 1)
	ah.Post("s", "Sal", "iron-ore", "Iron Ore", CatMaterials, 10, 1)
	ah.PlaceBid("b", "Bea", "iron-ore", "Iron Ore", CatMaterials, 10, 1) // fills the 10
	ah.PlaceBid("b", "Bea", "fire-crystal", "Fire Crystal", CatCrystals, 7, 3)
	raw, err := json.Marshal(ah.State())
	if err != nil {
		t.Fatal(err)
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	back := Restore(st)
	if back.ActiveCount() != 1 || len(back.BuyerBids("b")) != 1 || len(back.HistoryFor("iron-ore")) != 1 {
		t.Fatalf("restored: %d listings, %d bids, %d sales", back.ActiveCount(), len(back.BuyerBids("b")), len(back.HistoryFor("iron-ore")))
	}
	if ls := back.SellerListings("s"); len(ls) != 1 || ls[0].SellerName != "Sal" || ls[0].Price != 40 {
		t.Fatalf("listing lost detail: %+v", ls)
	}
	// New ids continue after the old ones, never reusing one.
	l, _, _ := back.Post("s", "Sal", "iron-ore", "Iron Ore", CatMaterials, 50, 1)
	for _, old := range st.Listings {
		if old.ID == l.ID {
			t.Fatalf("id %s reused after restore", l.ID)
		}
	}
}
