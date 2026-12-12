package market

// book.go -- the order book (founder 2026-12-12: "we need the order book to be good"). The FFXI-style sell side in
// ah.go stays as it was; this adds the buy side and the matching between them, plus everything needed to keep the
// whole house across a restart.
//
//   - A BID is a standing buy order: an item, a price per unit and a quantity. The buyer's flow for the whole order
//     (Price x Qty) is taken when the bid is placed and held by the house (escrow), so a filled bid can always pay.
//   - Post (a new listing) and PlaceBid (a new bid) MATCH before resting: an incoming listing sells to the highest bid
//     at or above its price, an incoming bid buys the cheapest listings at or below its price. A fill always trades
//     at the RESTING order's price (the one that was there first); when that is below what a bid escrowed, the
//     difference goes back to the buyer.
//   - Ties go to the older order (price, then time, then id), so the book is deterministic.
//   - The house never moves flow or items itself: every state change returns Fills / refunds for the caller to
//     settle (the MUD pays online players directly and keeps a delivery box for offline ones).
//   - The seller pays AHFeePct of each sale (floored), taken from the proceeds: Fill.Fee.
//   - Orders expire after OrderLifetime; Expire returns what to hand back.
//   - State / Restore are the JSON-able snapshot, so the house survives a restart.
//
// List (ah.go) deliberately does NOT match: it is the plain FFXI post kept for its own tests and callers. The MUD
// uses Post.

import (
	"errors"
	"fmt"
	"sort"
	"time"
)

// OrderLifetime is how long an unfilled listing or bid stays up before it is returned.
const OrderLifetime = 7 * 24 * time.Hour

// Bid is a standing buy order. Escrow is the flow the house still holds for it: Price x Qty remaining.
type Bid struct {
	ID        string    `json:"id"`
	ItemID    string    `json:"item_id"`
	ItemName  string    `json:"item_name"`
	Category  Category  `json:"category"`
	Price     int64     `json:"price"` // per unit
	Qty       int       `json:"qty"`   // units still wanted
	BuyerID   string    `json:"buyer_id"`
	BuyerName string    `json:"buyer_name"`
	PlacedAt  time.Time `json:"placed_at"`
}

// Fill is one trade: a whole listing bought by a buyer.
type Fill struct {
	ListingID  string
	BidID      string // "" when an immediate buy (no resting bid) took the listing
	ItemID     string
	ItemName   string
	Qty        int
	Price      int64 // total price paid for the listing
	Fee        int64 // taken from the seller's proceeds
	SellerID   string
	SellerName string
	BuyerID    string
	BuyerName  string
	Refund     int64 // flow back to the buyer: escrowed above the trade price
}

// Proceeds is what the seller receives for a fill.
func (f Fill) Proceeds() int64 { return f.Price - f.Fee }

// Fee returns the house's cut of a sale of total price p.
func Fee(p int64) int64 { return p * AHFeePct / 100 }

// Level is one price level of one side of an item's book.
type Level struct {
	Price  int64
	Qty    int // units
	Orders int
}

// Book is an item's whole order book: asks cheapest first, bids highest first, and recent sales.
type Book struct {
	ItemID   string
	ItemName string
	Asks     []Level
	Bids     []Level
	History  []SaleRecord
}

var (
	ErrBidNotFound = errors.New("buy order not found")
	ErrNotBuyer    = errors.New("not your buy order")
)

// Post lists qty units of an item as ONE listing at price (total) and matches it against the item's bids first.
// sellerName is shown in fills. Returns the resting listing (zero ID if it sold at once) and the fills.
func (ah *AuctionHouse) Post(sellerID, sellerName, itemID, itemName string, cat Category, price int64, qty int) (Listing, []Fill, error) {
	l, err := ah.List(sellerID, itemID, itemName, cat, price, qty)
	if err != nil {
		return Listing{}, nil, err
	}
	stored := ah.listings[l.ID]
	stored.SellerName = sellerName
	// The listing's unit price, for comparing against bids (which are per unit).
	for _, b := range ah.bidsFor(itemID) {
		if b.BuyerID == sellerID || b.Qty < stored.Qty || b.Price*int64(stored.Qty) < stored.Price {
			continue
		}
		// The bid rested first, so the trade is at the bid's price.
		total := b.Price * int64(stored.Qty)
		f := ah.fill(stored, b, total, 0)
		return Listing{}, []Fill{f}, nil
	}
	return *stored, nil, nil
}

// PlaceBid places a buy order for qty units at up to price each. The caller must already have taken
// price x qty from the buyer (the escrow). It matches against listings at or below price first; whatever is left
// rests. Returns the resting bid (zero ID if it filled completely or nothing is left) and the fills; each fill's
// Refund is escrow released above the trade price.
func (ah *AuctionHouse) PlaceBid(buyerID, buyerName, itemID, itemName string, cat Category, price int64, qty int) (Bid, []Fill, error) {
	if price <= 0 {
		return Bid{}, nil, ErrInvalidPrice
	}
	if qty <= 0 {
		return Bid{}, nil, ErrInvalidQty
	}
	if _, ok := categoryNames[cat]; !ok {
		return Bid{}, nil, ErrUnknownCategory
	}
	ah.nextID++
	b := &Bid{ID: fmt.Sprintf("B%06d", ah.nextID), ItemID: itemID, ItemName: itemName, Category: cat,
		Price: price, Qty: qty, BuyerID: buyerID, BuyerName: buyerName, PlacedAt: nowFn()}
	var fills []Fill
	for _, l := range ah.asksFor(itemID) {
		if b.Qty == 0 {
			break
		}
		if l.SellerID == buyerID || l.Qty > b.Qty || l.Price > b.Price*int64(l.Qty) {
			continue
		}
		// The listing rested first, so the trade is at the listing's price; the rest of what this bid escrowed for
		// those units goes back.
		refund := b.Price*int64(l.Qty) - l.Price
		fills = append(fills, ah.fill(ah.listings[l.ID], b, l.Price, refund))
	}
	if b.Qty == 0 {
		return Bid{}, fills, nil
	}
	if ah.bids == nil {
		ah.bids = map[string]*Bid{}
	}
	ah.bids[b.ID] = b
	return *b, fills, nil
}

// BuyListing buys one exact listing outright at its price (the "buy this one" button). The caller has already
// checked and taken the buyer's flow.
func (ah *AuctionHouse) BuyListing(buyerID, buyerName, listingID string) (Fill, error) {
	l, ok := ah.listings[listingID]
	if !ok {
		return Fill{}, ErrListingNotFound
	}
	if l.SellerID == buyerID {
		return Fill{}, ErrSelfPurchase
	}
	tmp := &Bid{BuyerID: buyerID, BuyerName: buyerName, Qty: l.Qty}
	return ah.fill(l, tmp, l.Price, 0), nil
}

// Listing looks up one active listing.
func (ah *AuctionHouse) Listing(id string) (Listing, bool) {
	l, ok := ah.listings[id]
	if !ok {
		return Listing{}, false
	}
	return *l, true
}

// CancelBid withdraws a bid; the caller refunds Price x Qty of the returned bid.
func (ah *AuctionHouse) CancelBid(buyerID, bidID string) (Bid, error) {
	b, ok := ah.bids[bidID]
	if !ok {
		return Bid{}, ErrBidNotFound
	}
	if b.BuyerID != buyerID {
		return Bid{}, ErrNotBuyer
	}
	delete(ah.bids, bidID)
	return *b, nil
}

// BuyerBids returns a buyer's standing bids, newest first.
func (ah *AuctionHouse) BuyerBids(buyerID string) []Bid {
	var out []Bid
	for _, b := range ah.bids {
		if b.BuyerID == buyerID {
			out = append(out, *b)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].PlacedAt.Equal(out[j].PlacedAt) {
			return out[i].PlacedAt.After(out[j].PlacedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out
}

// BookFor returns an item's order book aggregated by price level (asks by unit price).
func (ah *AuctionHouse) BookFor(itemID string) Book {
	bk := Book{ItemID: itemID, History: ah.HistoryFor(itemID)}
	for _, l := range ah.asksFor(itemID) {
		bk.ItemName = l.ItemName
		unit := l.Price / int64(l.Qty)
		if n := len(bk.Asks); n > 0 && bk.Asks[n-1].Price == unit {
			bk.Asks[n-1].Qty += l.Qty
			bk.Asks[n-1].Orders++
		} else {
			bk.Asks = append(bk.Asks, Level{Price: unit, Qty: l.Qty, Orders: 1})
		}
	}
	for _, b := range ah.bidsFor(itemID) {
		if bk.ItemName == "" {
			bk.ItemName = b.ItemName
		}
		if n := len(bk.Bids); n > 0 && bk.Bids[n-1].Price == b.Price {
			bk.Bids[n-1].Qty += b.Qty
			bk.Bids[n-1].Orders++
		} else {
			bk.Bids = append(bk.Bids, Level{Price: b.Price, Qty: b.Qty, Orders: 1})
		}
	}
	if bk.ItemName == "" && len(bk.History) > 0 {
		bk.ItemName = bk.History[0].ItemName
	}
	return bk
}

// BidCount returns the number of standing bids on an item (for browse screens).
func (ah *AuctionHouse) BidCount(itemID string) (orders int, best int64) {
	for _, b := range ah.bids {
		if b.ItemID == itemID {
			orders++
			if b.Price > best {
				best = b.Price
			}
		}
	}
	return orders, best
}

// BiddedItems returns the item ids that have bids but no listings in a category, so browse can show wanted items.
func (ah *AuctionHouse) BiddedItems(cat Category) []string {
	listed := map[string]bool{}
	for _, l := range ah.listings {
		listed[l.ItemID] = true
	}
	seen := map[string]bool{}
	var out []string
	for _, b := range ah.bids {
		if b.Category == cat && !listed[b.ItemID] && !seen[b.ItemID] {
			seen[b.ItemID] = true
			out = append(out, b.ItemID)
		}
	}
	sort.Strings(out)
	return out
}

// Expire removes listings and bids older than OrderLifetime at now and returns them for the caller to hand back
// (listings' items to their sellers, bids' escrow to their buyers).
func (ah *AuctionHouse) Expire(now time.Time) ([]Listing, []Bid) {
	var ls []Listing
	var bs []Bid
	for id, l := range ah.listings {
		if now.Sub(l.ListedAt) >= OrderLifetime {
			ls = append(ls, *l)
			delete(ah.listings, id)
		}
	}
	for id, b := range ah.bids {
		if now.Sub(b.PlacedAt) >= OrderLifetime {
			bs = append(bs, *b)
			delete(ah.bids, id)
		}
	}
	sort.Slice(ls, func(i, j int) bool { return ls[i].ID < ls[j].ID })
	sort.Slice(bs, func(i, j int) bool { return bs[i].ID < bs[j].ID })
	return ls, bs
}

// State is the house as JSON: everything needed to come back after a restart.
type State struct {
	NextID   uint64                  `json:"next_id"`
	Listings []Listing               `json:"listings"`
	Bids     []Bid                   `json:"bids"`
	History  map[string][]SaleRecord `json:"history"`
}

// State snapshots the house, listings and bids in id order.
func (ah *AuctionHouse) State() State {
	st := State{NextID: ah.nextID, History: map[string][]SaleRecord{}}
	for _, l := range ah.listings {
		st.Listings = append(st.Listings, *l)
	}
	for _, b := range ah.bids {
		st.Bids = append(st.Bids, *b)
	}
	sort.Slice(st.Listings, func(i, j int) bool { return st.Listings[i].ID < st.Listings[j].ID })
	sort.Slice(st.Bids, func(i, j int) bool { return st.Bids[i].ID < st.Bids[j].ID })
	for k, v := range ah.history {
		st.History[k] = append([]SaleRecord{}, v...)
	}
	return st
}

// Restore builds a house from a State.
func Restore(st State) *AuctionHouse {
	ah := New()
	ah.nextID = st.NextID
	for i := range st.Listings {
		l := st.Listings[i]
		ah.listings[l.ID] = &l
	}
	for i := range st.Bids {
		b := st.Bids[i]
		ah.bids[b.ID] = &b
	}
	for k, v := range st.History {
		ah.history[k] = append([]SaleRecord{}, v...)
	}
	return ah
}

// --- internals ---

// fill trades a whole listing to b at total price, records the sale, and updates both orders.
func (ah *AuctionHouse) fill(l *Listing, b *Bid, total, refund int64) Fill {
	delete(ah.listings, l.ID)
	b.Qty -= l.Qty
	if b.Qty <= 0 && b.ID != "" {
		delete(ah.bids, b.ID)
	}
	rec := SaleRecord{ListingID: l.ID, ItemID: l.ItemID, ItemName: l.ItemName, Category: l.Category,
		Price: total, Qty: l.Qty, SellerID: l.SellerID, BuyerID: b.BuyerID, SoldAt: nowFn()}
	ah.appendHistory(rec)
	return Fill{ListingID: l.ID, BidID: b.ID, ItemID: l.ItemID, ItemName: l.ItemName, Qty: l.Qty, Price: total,
		Fee: Fee(total), SellerID: l.SellerID, SellerName: l.SellerName, BuyerID: b.BuyerID, BuyerName: b.BuyerName,
		Refund: refund}
}

// asksFor is an item's listings cheapest unit price first (then oldest, then id).
func (ah *AuctionHouse) asksFor(itemID string) []*Listing {
	var out []*Listing
	for _, l := range ah.listings {
		if l.ItemID == itemID {
			out = append(out, l)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		ui, uj := out[i].Price*int64(out[j].Qty), out[j].Price*int64(out[i].Qty) // unit prices, cross-multiplied
		if ui != uj {
			return ui < uj
		}
		if !out[i].ListedAt.Equal(out[j].ListedAt) {
			return out[i].ListedAt.Before(out[j].ListedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// bidsFor is an item's bids highest price first (then oldest, then id).
func (ah *AuctionHouse) bidsFor(itemID string) []*Bid {
	var out []*Bid
	for _, b := range ah.bids {
		if b.ItemID == itemID {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Price != out[j].Price {
			return out[i].Price > out[j].Price
		}
		if !out[i].PlacedAt.Equal(out[j].PlacedAt) {
			return out[i].PlacedAt.Before(out[j].PlacedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}
