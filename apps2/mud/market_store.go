package main

// market_store.go -- the auction house and the bazaars, kept (founder 2026-12-12: "did we ever fix AH and bazaar when i tried to
// put stuff in the AH i dunno if it died on restart or what we need the order book to be good and the bazaars should work too ...
// lets actually make it nice").
//
// What was wrong, read off the code before this change:
//   - The house lived only in memory (market.New() at startup), and a listing takes the item out of the seller's bag: a restart
//     deleted every listing AND its item.
//   - A buyer's flow was taken and nobody was paid: ahBuy never credited the seller, and the 4% fee was never applied.
//   - Listings were owned by the session slot ("s3"), so after a reconnect the seller could not see or cancel them.
//   - `ah buy <listing>` looked up the listing's item and then bought that item's CHEAPEST listing, not the one asked for.
//   - Bazaars were keyed by slot too (gone on reconnect or restart), unsorted, and there was no way to take an item off.
//
// Now:
//   - Every order is owned by the character (character_id), and the whole house -- listings, buy orders (market/book.go), sale
//     history -- plus the bazaars and the delivery box is saved to var/mud-ah.json after every change (atomic rename).
//   - Money moves on every fill: the seller gets the price less market.AHFeePct, the buyer the item; a buy order's flow is held by
//     the house when placed and the difference is refunded when it fills cheaper.
//   - Anyone offline when their order fills (or expires) gets it through the delivery box: flow and items wait in the file and are
//     handed over the next tick they are online, with the notes that say what happened.
//   - The order book has both sides: `ah buy <item> <price> [qty]` places a buy order that takes any listing at or under the price
//     now and rests for the rest; `ah sell <item> <price> [qty]` sells into any buy order at or over the price first.
//
// Everything here runs under gw.mu (command handlers and tickAll).

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"dragonsnshit/server/gameclock"
	"dragonsnshit/server/market"
)

const (
	ahMaxOrders   = 40         // open listings + buy orders per character
	ahMaxQty      = 99         // units per sell / buy command
	ahMaxPrice    = 99_999_999 // per unit
	ahExpireEvery = time.Minute
)

// ahParcel is what waits in the delivery box for a character who was offline.
type ahParcel struct {
	Flow  int64          `json:"flow,omitempty"`
	Items map[string]int `json:"items,omitempty"`
	Notes []string       `json:"notes,omitempty"`
}

type marketFile struct {
	House    market.State                `json:"house"`
	Bazaars  map[string]map[string]int64 `json:"bazaars"`  // character_id -> item -> price per unit
	Delivery map[string]*ahParcel        `json:"delivery"` // character_id -> parcel
}

type marketStore struct {
	path       string
	saved      market.State
	bazaars    map[string]map[string]int64
	delivery   map[string]*ahParcel
	lastExpire time.Time
}

var mudMarket = newMarketStore("var/mud-ah.json")

func newMarketStore(path string) *marketStore {
	s := &marketStore{path: path, bazaars: map[string]map[string]int64{}, delivery: map[string]*ahParcel{}}
	if raw, err := os.ReadFile(path); err == nil {
		var f marketFile
		if err := json.Unmarshal(raw, &f); err != nil {
			fmt.Fprintf(os.Stderr, "auction house: %s unreadable (%v); starting empty and keeping the file as %s.bad\n", path, err, path)
			_ = os.Rename(path, path+".bad")
		} else {
			s.saved = f.House
			if f.Bazaars != nil {
				s.bazaars = f.Bazaars
			}
			if f.Delivery != nil {
				s.delivery = f.Delivery
			}
		}
	}
	return s
}

// house builds the auction house from what was saved (initWorld).
func (s *marketStore) house() *market.AuctionHouse { return market.Restore(s.saved) }

func (s *marketStore) save() {
	if s.path == "" || gw == nil || gw.ah == nil {
		return
	}
	s.saved = gw.ah.State()
	raw, err := json.MarshalIndent(marketFile{House: s.saved, Bazaars: s.bazaars, Delivery: s.delivery}, "", " ")
	if err == nil {
		if err = os.MkdirAll(filepath.Dir(s.path), 0o755); err == nil {
			tmp := s.path + ".tmp"
			if err = os.WriteFile(tmp, raw, 0o644); err == nil {
				err = os.Rename(tmp, s.path)
			}
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "auction house: save %s: %v\n", s.path, err)
	}
}

// ---- who is who --------------------------------------------------------------------------------------------------------------

func marketCharID(p *player) string { return gw.charIDBySlot[p.slot] }

func playerByCharID(charID string) *player {
	if charID == "" {
		return nil
	}
	for slot, id := range gw.charIDBySlot {
		if id == charID {
			if p, ok := gw.players[slot]; ok {
				return p
			}
		}
	}
	return nil
}

// marketNeedsChar refuses a session with no saved character (the economy needs a durable owner).
func marketNeedsChar(p *player) bool {
	if marketCharID(p) == "" {
		p.send("The auction house and bazaars need a saved character.")
		p.prompt()
		return true
	}
	return false
}

// ---- moving flow and items -----------------------------------------------------------------------------------------------------

// deliver gives a character flow and items now if they are online, or puts them in the delivery box. note is said either way.
// Caller saves.
func deliver(charID string, flow int64, items map[string]int, note string) {
	if p := playerByCharID(charID); p != nil {
		p.flow += int(flow)
		for id, n := range items {
			p.inventory[id] += n
		}
		if len(items) > 0 {
			persistInventory(p)
		}
		if note != "" {
			p.send("\r\n[AH] " + note)
			p.prompt()
		}
		return
	}
	box := mudMarket.delivery[charID]
	if box == nil {
		box = &ahParcel{}
		mudMarket.delivery[charID] = box
	}
	box.Flow += flow
	for id, n := range items {
		if box.Items == nil {
			box.Items = map[string]int{}
		}
		box.Items[id] += n
	}
	if note != "" {
		box.Notes = append(box.Notes, note)
		if len(box.Notes) > 30 {
			box.Notes = box.Notes[len(box.Notes)-30:]
		}
	}
}

// deliverWaiting hands each online character their parcel (called every tick; cheap when the box is empty).
func deliverWaiting() {
	if len(mudMarket.delivery) == 0 {
		return
	}
	changed := false
	for charID, box := range mudMarket.delivery {
		p := playerByCharID(charID)
		if p == nil {
			continue
		}
		p.flow += int(box.Flow)
		for id, n := range box.Items {
			p.inventory[id] += n
		}
		if len(box.Items) > 0 {
			persistInventory(p)
		}
		p.send("\r\n[AH] While you were away:")
		for _, n := range box.Notes {
			p.send("  " + n)
		}
		if box.Flow > 0 {
			p.sendf("  Delivered: %d flow (now %d).", box.Flow, p.flow)
		}
		p.prompt()
		delete(mudMarket.delivery, charID)
		changed = true
	}
	if changed {
		mudMarket.save()
	}
}

// settle pays out fills: the seller gets the price less the fee, the buyer the items and any escrow above the trade price.
func settle(fills []market.Fill) {
	for _, f := range fills {
		noteMove(ahOwner+":"+f.ListingID, f.BuyerName, f.ItemID, f.Qty, "ah-buy:"+f.ListingID)
		deliver(f.SellerID, f.Proceeds(), nil, fmt.Sprintf("Sold %s to %s for %d flow (fee %d): +%d flow.",
			ahQtyName(f.ItemName, f.Qty), f.BuyerName, f.Price, f.Fee, f.Proceeds()))
		note := fmt.Sprintf("Bought %s from %s for %d flow.", ahQtyName(f.ItemName, f.Qty), f.SellerName, f.Price)
		if f.Refund > 0 {
			note += fmt.Sprintf(" %d flow of your buy order back.", f.Refund)
		}
		deliver(f.BuyerID, f.Refund, map[string]int{f.ItemID: f.Qty}, note)
	}
}

func ahQtyName(name string, qty int) string {
	if qty == 1 {
		return name
	}
	return fmt.Sprintf("%dx %s", qty, name)
}

// expireOrders hands back orders past market.OrderLifetime (once a minute from tickAll).
func expireOrders(now time.Time) {
	if now.Sub(mudMarket.lastExpire) < ahExpireEvery {
		return
	}
	mudMarket.lastExpire = now
	ls, bs := gw.ah.Expire(now)
	for _, l := range ls {
		noteMove(ahOwner+":"+l.ID, l.SellerName, l.ItemID, l.Qty, "ah-expire:"+l.ID)
		deliver(l.SellerID, 0, map[string]int{l.ItemID: l.Qty}, fmt.Sprintf("Your listing of %s at %d flow expired; returned.", ahQtyName(l.ItemName, l.Qty), l.Price))
	}
	for _, b := range bs {
		deliver(b.BuyerID, b.Price*int64(b.Qty), nil, fmt.Sprintf("Your buy order for %s at %d flow expired; %d flow returned.",
			ahQtyName(b.ItemName, b.Qty), b.Price, b.Price*int64(b.Qty)))
	}
	if len(ls)+len(bs) > 0 {
		mudMarket.save()
	}
}

// marketTick runs from tickAll.
func marketTick(now time.Time) {
	if gw.ah == nil {
		return
	}
	expireOrders(now)
	deliverWaiting()
}

// ---- reading what the player typed ------------------------------------------------------------------------------------------

// marketItemArg resolves an item a player typed: an item id, or a name with - or _ for spaces ("iron-ore", "Iron_Ore"), checked
// against their bag, the market and the item catalogue.
func marketItemArg(p *player, arg string) string {
	a := strings.ToLower(strings.ReplaceAll(arg, "_", "-"))
	if p.inventory[a] > 0 {
		return a
	}
	key := func(id string) string { return strings.ToLower(strings.ReplaceAll(itemName(id), " ", "-")) }
	for id := range p.inventory {
		if key(id) == a {
			return id
		}
	}
	for _, st := range gw.ah.State().Listings {
		if st.ItemID == a || key(st.ItemID) == a {
			return st.ItemID
		}
	}
	for _, b := range gw.ah.State().Bids {
		if b.ItemID == a || key(b.ItemID) == a {
			return b.ItemID
		}
	}
	return a
}

func parsePrice(s string) (int64, bool) {
	v, err := strconv.ParseInt(strings.TrimSuffix(strings.ToLower(s), "g"), 10, 64)
	return v, err == nil && v > 0 && v <= ahMaxPrice
}

func parseQty(args []string, i int) (int, bool) {
	if len(args) <= i {
		return 1, true
	}
	v, err := strconv.Atoi(args[i])
	return v, err == nil && v > 0 && v <= ahMaxQty
}

func marketCategory(itemID string) market.Category {
	if c, ok := itemCategory[itemID]; ok {
		return c
	}
	return market.CatMisc
}

func openOrders(charID string) int {
	return len(gw.ah.SellerListings(charID)) + len(gw.ah.BuyerBids(charID))
}

// ---- the auction house commands --------------------------------------------------------------------------------------------------

const ahHelp = `Auction House:
  ah browse [category]          the market by category (items with listings or buy orders)
  ah item <item>                one item's order book: asks, buy orders, recent sales
  ah sell <item> <price> [qty]  list units at <price> each; sells at once into any buy order at or above it
  ah buy <item>                 buy the cheapest listing
  ah buy <item> <price> [qty]   buy order: takes listings at or under <price> now, the rest waits (flow held)
  ah buy <listing-id>           buy that exact listing (L000123)
  ah status                     your listings and buy orders
  ah cancel <id>                withdraw a listing (L...) or buy order (B...)
  ah history <item>             the last sales
Items: an id or a name with - for spaces (iron-ore). A 4% fee comes off each sale. Orders last 7 days.
If you are offline when an order fills, the flow and items wait for you.`

func cmdAH(p *player, args []string) {
	if len(args) == 0 || strings.EqualFold(args[0], "help") {
		p.send("\r\n" + ahHelp)
		if id := marketCharID(p); id != "" {
			p.sendf("You have %d open order(s). Flow: %d.", openOrders(id), p.flow)
		}
		p.prompt()
		return
	}
	if marketNeedsChar(p) {
		return
	}
	sub := strings.ToLower(args[0])
	rest := args[1:]
	switch sub {
	case "browse":
		ahBrowse(p, rest)
	case "item", "book":
		if len(rest) < 1 {
			p.send("Usage: ah item <item>")
			p.prompt()
			return
		}
		ahItem(p, marketItemArg(p, rest[0]))
	case "sell":
		ahSell(p, rest)
	case "buy", "bid":
		ahBuy(p, rest)
	case "history":
		if len(rest) < 1 {
			p.send("Usage: ah history <item>")
			p.prompt()
			return
		}
		ahHistory(p, marketItemArg(p, rest[0]))
	case "status", "orders", "mine":
		ahStatus(p)
	case "cancel":
		if len(rest) < 1 {
			p.send("Usage: ah cancel <listing or buy-order id>")
			p.prompt()
			return
		}
		ahCancel(p, strings.ToUpper(rest[0]))
	default:
		p.sendf("Unknown ah subcommand %q.\r\n%s", sub, ahHelp)
		p.prompt()
	}
}

func ahBrowse(p *player, args []string) {
	defer p.prompt()
	if len(args) == 0 {
		p.send("\r\n=== Auction House: categories ===")
		for _, cat := range market.AllCategories() {
			n := len(gw.ah.BrowseCategory(cat)) + len(gw.ah.BiddedItems(cat))
			p.sendf("  [%d] %-16s  %d item(s)", int(cat), market.CategoryName(cat), n)
		}
		p.send("  ah browse <number or name>")
		return
	}
	var cat market.Category
	if n, err := strconv.Atoi(args[0]); err == nil {
		cat = market.Category(n)
	} else {
		for _, c := range market.AllCategories() {
			if strings.HasPrefix(strings.ToLower(market.CategoryName(c)), strings.ToLower(args[0])) {
				cat = c
				break
			}
		}
	}
	if market.CategoryName(cat) == fmt.Sprintf("Category(%d)", int(cat)) {
		p.sendf("No category %q. ah browse lists them.", args[0])
		return
	}
	p.sendf("\r\n=== AH: %s ===", market.CategoryName(cat))
	p.sendf("  %-22s %9s %6s %9s %6s %9s", "item", "ask", "units", "bid", "units", "last")
	rows := 0
	show := func(id, name string) {
		bk := gw.ah.BookFor(id)
		ask, askN, bid, bidN := "-", 0, "-", 0
		if len(bk.Asks) > 0 {
			ask = strconv.FormatInt(bk.Asks[0].Price, 10)
			for _, l := range bk.Asks {
				askN += l.Qty
			}
		}
		if len(bk.Bids) > 0 {
			bid = strconv.FormatInt(bk.Bids[0].Price, 10)
			for _, l := range bk.Bids {
				bidN += l.Qty
			}
		}
		last := "-"
		if len(bk.History) > 0 {
			last = strconv.FormatInt(bk.History[0].Price/int64(bk.History[0].Qty), 10)
		}
		p.sendf("  %-22s %9s %6d %9s %6d %9s", trimTo(name, 22), ask, askN, bid, bidN, last)
		rows++
	}
	for _, it := range gw.ah.BrowseCategory(cat) {
		show(it.ItemID, it.ItemName)
	}
	for _, id := range gw.ah.BiddedItems(cat) {
		show(id, itemName(id))
	}
	if rows == 0 {
		p.send("  (nothing listed or wanted)")
	} else {
		p.send("  ah item <item> shows its order book.")
	}
}

func trimTo(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "~"
}

func ahItem(p *player, itemID string) {
	defer p.prompt()
	bk := gw.ah.BookFor(itemID)
	name := bk.ItemName
	if name == "" {
		name = itemName(itemID)
	}
	p.sendf("\r\n=== %s: order book ===", name)
	p.sendf("  %-24s %-24s", "BUY ORDERS (price x units)", "LISTINGS (price x units)")
	n := len(bk.Asks)
	if len(bk.Bids) > n {
		n = len(bk.Bids)
	}
	if n > 10 {
		n = 10
	}
	for i := 0; i < n; i++ {
		left, right := "", ""
		if i < len(bk.Bids) {
			left = fmt.Sprintf("%d x %d", bk.Bids[i].Price, bk.Bids[i].Qty)
		}
		if i < len(bk.Asks) {
			right = fmt.Sprintf("%d x %d", bk.Asks[i].Price, bk.Asks[i].Qty)
		}
		p.sendf("  %-24s %-24s", left, right)
	}
	if n == 0 {
		p.send("  (empty: no listings and no buy orders)")
	}
	if len(bk.Asks) > 0 && len(bk.Bids) > 0 {
		p.sendf("  spread: %d", bk.Asks[0].Price-bk.Bids[0].Price)
	}
	if len(bk.History) > 0 {
		var ps []string
		for _, h := range bk.History {
			ps = append(ps, strconv.FormatInt(h.Price/int64(h.Qty), 10))
		}
		p.sendf("  last sales (newest first): %s", strings.Join(ps, ", "))
	}
	if have := p.inventory[itemID]; have > 0 {
		p.sendf("  You have %d. Sell: ah sell %s <price> [qty]", have, itemID)
	}
	p.sendf("  Buy: ah buy %s (cheapest)  or  ah buy %s <price> [qty]", itemID, itemID)
}

func ahSell(p *player, args []string) {
	defer p.prompt()
	if len(args) < 2 {
		p.send("Usage: ah sell <item> <price each> [qty]")
		return
	}
	itemID := marketItemArg(p, args[0])
	price, ok := parsePrice(args[1])
	if !ok {
		p.sendf("Price must be a whole number of flow from 1 to %d.", ahMaxPrice)
		return
	}
	qty, ok := parseQty(args, 2)
	if !ok {
		p.sendf("Quantity must be 1 to %d.", ahMaxQty)
		return
	}
	have := p.inventory[itemID]
	if have <= 0 {
		p.sendf("You don't have any %s.", itemName(itemID))
		return
	}
	if qty > have {
		p.sendf("You only have %d %s.", have, itemName(itemID))
		return
	}
	charID := marketCharID(p)
	if open := openOrders(charID); open+qty > ahMaxOrders {
		p.sendf("You can have %d open orders; you have %d. Cancel some first (ah status).", ahMaxOrders, open)
		return
	}
	cat := marketCategory(itemID)
	var listed, sold int
	var proceeds int64
	var firstID string
	for i := 0; i < qty; i++ {
		l, fills, err := gw.ah.Post(charID, p.name, itemID, itemName(itemID), cat, price, 1)
		if err != nil {
			p.sendf("AH error: %v", err)
			break
		}
		p.inventory[itemID]--
		if l.ID != "" {
			listed++
			if firstID == "" {
				firstID = l.ID
			}
			noteMove(p.name, ahOwner+":"+l.ID, itemID, 1, "ah-list:"+l.ID)
		}
		for _, f := range fills {
			noteMove(p.name, ahOwner+":"+f.ListingID, itemID, 1, "ah-list:"+f.ListingID)
			sold++
			proceeds += f.Proceeds()
		}
		settle(fills)
	}
	if p.inventory[itemID] <= 0 {
		delete(p.inventory, itemID)
	}
	persistInventory(p)
	mudMarket.save()
	if listed > 0 {
		p.sendf("Listed %d %s at %d flow each (first id %s). ah status shows them.", listed, itemName(itemID), price, firstID)
	}
	if sold > 0 {
		p.sendf("%d sold at once into buy orders: +%d flow after fees.", sold, proceeds)
	}
}

func ahBuy(p *player, args []string) {
	defer p.prompt()
	if len(args) < 1 {
		p.send("Usage: ah buy <item> | ah buy <item> <price each> [qty] | ah buy <listing-id>")
		return
	}
	charID := marketCharID(p)
	// An exact listing.
	if up := strings.ToUpper(args[0]); len(up) > 1 && up[0] == 'L' && isDigits(up[1:]) {
		ahBuyListing(p, up)
		return
	}
	itemID := marketItemArg(p, args[0])
	if len(args) == 1 {
		// The cheapest listing someone else posted.
		bk := gw.ah.State()
		var best *market.Listing
		for i := range bk.Listings {
			l := &bk.Listings[i]
			if l.ItemID != itemID || l.SellerID == charID {
				continue
			}
			if best == nil || l.Price*int64(best.Qty) < best.Price*int64(l.Qty) || (l.Price == best.Price && l.ListedAt.Before(best.ListedAt)) {
				best = l
			}
		}
		if best == nil {
			p.sendf("Nobody else is selling %s. Place a buy order: ah buy %s <price> [qty]", itemName(itemID), itemID)
			return
		}
		ahBuyListing(p, best.ID)
		return
	}
	price, ok := parsePrice(args[1])
	if !ok {
		p.sendf("Price must be a whole number of flow from 1 to %d.", ahMaxPrice)
		return
	}
	qty, ok := parseQty(args, 2)
	if !ok {
		p.sendf("Quantity must be 1 to %d.", ahMaxQty)
		return
	}
	escrow := price * int64(qty)
	if int64(p.flow) < escrow {
		p.sendf("A buy order for %d at %d holds %d flow; you have %d.", qty, price, escrow, p.flow)
		return
	}
	if open := openOrders(charID); open >= ahMaxOrders {
		p.sendf("You can have %d open orders; you have %d. Cancel some first (ah status).", ahMaxOrders, open)
		return
	}
	p.flow -= int(escrow)
	bid, fills, err := gw.ah.PlaceBid(charID, p.name, itemID, itemName(itemID), marketCategory(itemID), price, qty)
	if err != nil {
		p.flow += int(escrow)
		p.sendf("AH error: %v", err)
		return
	}
	settle(fills)
	mudMarket.save()
	if bid.ID != "" {
		p.sendf("Buy order %s: %d %s at up to %d flow each (%d flow held). It fills as listings come in; ah cancel %s withdraws it.",
			bid.ID, bid.Qty, itemName(itemID), price, price*int64(bid.Qty), bid.ID)
	} else if len(fills) == 0 {
		p.send("Nothing to buy.")
	}
}

// ahBuyListing buys one exact listing at its price.
func ahBuyListing(p *player, id string) {
	l, ok := gw.ah.Listing(id)
	if !ok {
		p.send("That listing is gone (sold, cancelled or expired).")
		return
	}
	if int64(p.flow) < l.Price {
		p.sendf("Not enough flow: %d needed, you have %d.", l.Price, p.flow)
		return
	}
	f, err := gw.ah.BuyListing(marketCharID(p), p.name, id)
	if err != nil {
		p.sendf("Purchase failed: %v", err)
		return
	}
	p.flow -= int(f.Price)
	settle([]market.Fill{f})
	mudMarket.save()
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func ahHistory(p *player, itemID string) {
	defer p.prompt()
	history := gw.ah.HistoryFor(itemID)
	p.sendf("\r\n=== AH history: %s ===", itemName(itemID))
	if len(history) == 0 {
		p.send("  (no sales recorded)")
		return
	}
	for _, r := range history {
		p.sendf("  %s  %s  %d flow", r.SoldAt.Format("01/02 15:04"), ahQtyName(r.ItemName, r.Qty), r.Price)
	}
}

func ahStatus(p *player) {
	defer p.prompt()
	charID := marketCharID(p)
	ls := gw.ah.SellerListings(charID)
	bs := gw.ah.BuyerBids(charID)
	p.sendf("\r\n=== Your auction house orders (flow: %d) ===", p.flow)
	if len(ls)+len(bs) == 0 {
		p.send("  (none)")
		return
	}
	now := gameclock.Now()
	left := func(t time.Time) string {
		d := market.OrderLifetime - now.Sub(t)
		if d < time.Hour {
			return "<1h"
		}
		return fmt.Sprintf("%dd%dh", int(d.Hours())/24, int(d.Hours())%24)
	}
	for _, l := range ls {
		// [id] in brackets: battlegrounds_gui's ah_parse_rows reads a row's id from its first [...] (its Cancel button).
		p.sendf("  [%s]  SELL %-22s %8d flow  (%s left)", l.ID, trimTo(ahQtyName(l.ItemName, l.Qty), 22), l.Price, left(l.ListedAt))
	}
	for _, b := range bs {
		p.sendf("  [%s]  BUY  %-22s %8d each, %d flow held  (%s left)", b.ID, trimTo(ahQtyName(b.ItemName, b.Qty), 22), b.Price, b.Price*int64(b.Qty), left(b.PlacedAt))
	}
	p.send("  ah cancel <id> withdraws one.")
}

func ahCancel(p *player, id string) {
	defer p.prompt()
	charID := marketCharID(p)
	if strings.HasPrefix(id, "B") {
		b, err := gw.ah.CancelBid(charID, id)
		if err != nil {
			p.sendf("Cannot cancel: %v", err)
			return
		}
		back := b.Price * int64(b.Qty)
		p.flow += int(back)
		mudMarket.save()
		p.sendf("Buy order %s cancelled: %d flow returned. (flow: %d)", id, back, p.flow)
		return
	}
	l, err := gw.ah.CancelListing(charID, id)
	if err != nil {
		p.sendf("Cannot cancel: %v", err)
		return
	}
	p.inventory[l.ItemID] += l.Qty
	persistInventory(p)
	noteMove(ahOwner+":"+id, p.name, l.ItemID, l.Qty, "ah-cancel:"+id)
	mudMarket.save()
	p.sendf("Listing %s cancelled: %s back in your bag.", id, ahQtyName(l.ItemName, l.Qty))
}

// ---- bazaars --------------------------------------------------------------------------------------------------------------------
// A bazaar is FFXI's: you mark items in your own bag with a price, and anyone can buy them from you while you are online (the items
// stay in your bag until sold). Prices are kept per character, so they survive reconnects and restarts; no fee.

const bazaarHelp = `Bazaar:
  bazaar                        your bazaar
  bazaar set <item> <price>     sell an item from your bag at <price> each (0 takes it off)
  bazaar remove <item>          take it off
  bazaar browse                 everyone online with something for sale
  bazaar list <player>          what they sell
  bazaar buy <player> <item> [qty]`

type bazaarRow struct {
	itemID string
	price  int64
	stock  int
}

// bazaarRows is a character's bazaar as it stands: items still in the bag, by name.
func bazaarRows(seller *player) []bazaarRow {
	var rows []bazaarRow
	for id, price := range mudMarket.bazaars[marketCharID(seller)] {
		if n := seller.inventory[id]; n > 0 {
			rows = append(rows, bazaarRow{id, price, n})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return itemName(rows[i].itemID) < itemName(rows[j].itemID) })
	return rows
}

func findPlayerByNameCI(name string) *player {
	for _, op := range gw.players {
		if strings.EqualFold(op.name, name) {
			return op
		}
	}
	return nil
}

func cmdBazaar(p *player, args []string) {
	defer p.prompt()
	if len(args) > 0 && strings.EqualFold(args[0], "help") {
		p.send(bazaarHelp)
		return
	}
	if marketCharID(p) == "" {
		p.send("Bazaars need a saved character.")
		return
	}
	if len(args) == 0 {
		bazaarShow(p, p, true)
		return
	}
	charID := marketCharID(p)
	switch strings.ToLower(args[0]) {
	case "set":
		if len(args) < 3 {
			p.send("Usage: bazaar set <item> <price>  (0 takes it off)")
			return
		}
		itemID := marketItemArg(p, args[1])
		if args[2] == "0" {
			bazaarRemove(p, itemID)
			return
		}
		price, ok := parsePrice(args[2])
		if !ok {
			p.sendf("Price must be 1 to %d flow (0 takes it off).", ahMaxPrice)
			return
		}
		if p.inventory[itemID] <= 0 {
			p.sendf("You don't have any %s.", itemName(itemID))
			return
		}
		if mudMarket.bazaars[charID] == nil {
			mudMarket.bazaars[charID] = map[string]int64{}
		}
		mudMarket.bazaars[charID][itemID] = price
		mudMarket.save()
		p.sendf("Bazaar: %s at %d flow each (you have %d).", itemName(itemID), price, p.inventory[itemID])
	case "remove", "unset", "off":
		if len(args) < 2 {
			p.send("Usage: bazaar remove <item>")
			return
		}
		bazaarRemove(p, marketItemArg(p, args[1]))
	case "list", "show", "check":
		if len(args) < 2 {
			bazaarShow(p, p, true)
			return
		}
		seller := findPlayerByNameCI(args[1])
		if seller == nil {
			p.sendf("%s is not online. A bazaar is open only while its owner is.", args[1])
			return
		}
		bazaarShow(p, seller, seller == p)
	case "browse":
		var lines []string
		for _, op := range gw.players {
			if rows := bazaarRows(op); len(rows) > 0 && marketCharID(op) != "" {
				zone := ""
				if gw.zoneMgr == nil {
				} else if z, ok := gw.zoneMgr.Get(op.zoneID); ok {
					zone = z.Name
				}
				lines = append(lines, fmt.Sprintf("  %-16s %2d item(s)  %s", op.name, len(rows), zone))
			}
		}
		sort.Strings(lines)
		p.send("\r\n=== Open bazaars ===")
		if len(lines) == 0 {
			p.send("  (nobody online has a bazaar open)")
			return
		}
		for _, l := range lines {
			p.send(l)
		}
		p.send("  bazaar list <player> to look.")
	case "buy":
		if len(args) < 3 {
			p.send("Usage: bazaar buy <player> <item> [qty]")
			return
		}
		bazaarBuy(p, args[1], args[2], args)
	default:
		p.send(bazaarHelp)
	}
}

func bazaarRemove(p *player, itemID string) {
	charID := marketCharID(p)
	if _, ok := mudMarket.bazaars[charID][itemID]; !ok {
		p.sendf("%s is not in your bazaar.", itemName(itemID))
		return
	}
	delete(mudMarket.bazaars[charID], itemID)
	if len(mudMarket.bazaars[charID]) == 0 {
		delete(mudMarket.bazaars, charID)
	}
	mudMarket.save()
	p.sendf("Bazaar: %s taken off.", itemName(itemID))
}

func bazaarShow(p, seller *player, own bool) {
	rows := bazaarRows(seller)
	if own {
		p.send("\r\n=== Your bazaar ===")
	} else {
		p.sendf("\r\n=== %s's bazaar ===", seller.name)
	}
	if len(rows) == 0 {
		if own {
			p.send("  (empty) bazaar set <item> <price> puts something from your bag up for sale.")
		} else {
			p.send("  (nothing for sale)")
		}
		return
	}
	for _, r := range rows {
		p.sendf("  %-22s %8d flow  x%d", trimTo(itemName(r.itemID), 22), r.price, r.stock)
	}
	if !own {
		p.sendf("  bazaar buy %s <item> [qty]", seller.name)
	}
}

func bazaarBuy(p *player, sellerName, itemArg string, args []string) {
	seller := findPlayerByNameCI(sellerName)
	if seller == nil {
		p.sendf("%s is not online. A bazaar is open only while its owner is.", sellerName)
		return
	}
	if seller == p || marketCharID(seller) == marketCharID(p) {
		p.send("That's your own bazaar.")
		return
	}
	qty, ok := parseQty(args, 3)
	if !ok {
		p.sendf("Quantity must be 1 to %d.", ahMaxQty)
		return
	}
	itemID := marketItemArg(seller, itemArg)
	price, listed := mudMarket.bazaars[marketCharID(seller)][itemID]
	if !listed {
		p.sendf("%s is not selling %s.", seller.name, itemName(itemID))
		return
	}
	if seller.inventory[itemID] < qty {
		p.sendf("%s has only %d %s.", seller.name, seller.inventory[itemID], itemName(itemID))
		return
	}
	total := price * int64(qty)
	if int64(p.flow) < total {
		p.sendf("Not enough flow: %d needed, you have %d.", total, p.flow)
		return
	}
	p.flow -= int(total)
	seller.flow += int(total)
	p.inventory[itemID] += qty
	seller.inventory[itemID] -= qty
	if seller.inventory[itemID] <= 0 {
		delete(seller.inventory, itemID)
	}
	persistInventory(p)
	persistInventory(seller)
	noteMove(seller.name, p.name, itemID, qty, "bazaar")
	p.sendf("Bought %s from %s for %d flow. (flow: %d)", ahQtyName(itemName(itemID), qty), seller.name, total, p.flow)
	seller.sendf("\r\n[Bazaar] %s bought %s for %d flow. (flow: %d)", p.name, ahQtyName(itemName(itemID), qty), total, seller.flow)
	seller.prompt()
}

// ---- the Hamr World town panel's wire (svtown.go owns the rest) ------------------------------------------------------------------

// svAHMineLine is the AH panel's "yours" view: SVAHMINE <orders>|<bag>
//
//	orders  id,kind,item,name,price,qty;...   kind S (listing, price for the listing) or B (buy order, price each)
//	bag     item,name,count,bestbid,bestask;... what you could sell (bestbid/bestask 0 = none)
func svAHMineLine(p *player) string {
	charID := marketCharID(p)
	var orders, bag []string
	if charID != "" && gw.ah != nil {
		for _, l := range gw.ah.SellerListings(charID) {
			orders = append(orders, fmt.Sprintf("%s,S,%s,%s,%d,%d", l.ID, l.ItemID, svWireName(l.ItemName), l.Price, l.Qty))
		}
		for _, b := range gw.ah.BuyerBids(charID) {
			orders = append(orders, fmt.Sprintf("%s,B,%s,%s,%d,%d", b.ID, b.ItemID, svWireName(b.ItemName), b.Price, b.Qty))
		}
		var ids []string
		for id, n := range p.inventory {
			if n > 0 {
				ids = append(ids, id)
			}
		}
		sort.Slice(ids, func(i, j int) bool { return itemName(ids[i]) < itemName(ids[j]) })
		for _, id := range ids {
			bk := gw.ah.BookFor(id)
			var bb, ba int64
			if len(bk.Bids) > 0 {
				bb = bk.Bids[0].Price
			}
			if len(bk.Asks) > 0 {
				ba = bk.Asks[0].Price
			}
			bag = append(bag, fmt.Sprintf("%s,%s,%d,%d,%d", id, svWireName(itemName(id)), p.inventory[id], bb, ba))
		}
	}
	clean := strings.NewReplacer("|", "/", "\r", " ", "\n", " ")
	return "SVAHMINE " + clean.Replace(strings.Join(orders, ";")) + "|" + clean.Replace(strings.Join(bag, ";"))
}
