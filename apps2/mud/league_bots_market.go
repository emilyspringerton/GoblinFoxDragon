package main

// league_bots_market.go -- the league bots trade on the auction house (founder 2026-12-13: "can we make the bots aware of the
// AH? right now its empty i think they should be able to participate in the market").
//
// About once a minute (1 in leagueBotMarketChance decisions) a bot makes one market move, and it makes it with the same
// `ah` text commands a person types (market_store.go), run through runHeadlessCommand like its game action. So the house's
// rules, escrow, fees, the 40-order cap and settlement stay the one authority; this file only chooses the command.
//
// Prices. Every move starts from botBasePrice, the item's static unit price, which no trade can move (a review found that letting
// one sale set the price let a person drain the bots: sell an alt one junk item for 40,000, then sell the bots more at 60% of that):
//   1. the cheapest NPC vendor price (npcVendorCatalog);
//   2. gear (weapon, armor, accessory) by level, 50*L + 1.2*L^2 (L5 270, L50 5520, L90 15120: it tracks the vendor blades),
//      rare x3, divided by how easily it drops (a 30% drop is worth a sixth of a 5% one, never under a tenth of the curve);
//   3. a material that mobs drop, by its EASIEST source, 12 / chance (clamped 10..3000); any other material 40, consumable 60,
//      crystal 120; rare x3.
// Ex items, key items, temporary items and anything without a base price are never traded.
// botFairPrice lets the market move that a little: the lower median of the recent sales in which neither side was a bot, once
// there are at least 5 of them between at least 3 sellers and 3 buyers, clamped to half..twice the base. It only sets what the bots
// ask; what they pay is judged on the base alone.
//
// The moves, in order of preference:
//   - buy: a person's listing of an item an NPC vendor sells, at 60% of that vendor price or less, costing at most a fifth of the
//     flow the bot has above leagueBotReserve, and never an item it already holds or has listed. Vendor-priced only, so the most
//     anyone gains by selling loot to the bots instead of to the vendor (who pays half) is about a tenth: the bots are a slightly
//     better buyer, never a faucet.
//   - sell: the bot's most valuable stack of loot, into a PERSON's buy order paying 80% of fair or more; otherwise listed near fair
//     (95-115%), undercutting the cheapest listing by a person by 2%. Never under botFloor (75% of fair, 60% of base, and above
//     what an NPC vendor pays), never at or under any bot's buy order, and never undercutting another bot. At most
//     leagueBotMaxListings open.
//   - bid: a resting buy order for a crafting material people gather (the ship materials first) at 70% of base, at most
//     leagueBotMaxBids open, holding no more than a fifth of the bot's spare flow. So a person always has a buyer for them.
// Bots never buy from or sell to a bot, and never undercut one, so flow does not circle between them and prices do not spiral.

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"

	"dragonsnshit/server/itemdef"
	"dragonsnshit/server/market"
)

var leagueBotMarketChance = 15 // 1 in N decisions (every 4 s): about once a minute per bot

const (
	leagueBotReserve     = 1000 // flow a bot always keeps
	leagueBotMaxListings = 10   // open listings per bot (the house allows 40 orders per character)
	leagueBotMaxBids     = 2    // open buy orders per bot
	leagueBotSellBatch   = 5    // units listed per sell
	leagueBotBidQty      = 5    // units per buy order
	botHistMin           = 5    // sales between people before the market moves a bot's price
	botHistParties       = 3    // distinct sellers, and distinct buyers, among them
)

// leagueBotWantedMats are the materials bots keep buy orders for: the first-ship chain's, then what they are made from.
var leagueBotWantedMats = []string{"driftwood-planks", "pitch", "tarred-rope", "sailcloth", "driftwood", "kelp-fiber",
	"pine-tar", "fish-oil"}

func isLeagueBotName(name string) bool {
	for _, n := range leagueBotNames {
		if n == name {
			return true
		}
	}
	return isNextGenBotName(name)
}

// leagueBotCharIDs are the market identities of the bots online now. Caller holds gw.mu.
func leagueBotCharIDs() map[string]bool {
	ids := map[string]bool{}
	for _, p := range gw.players {
		if isLeagueBotName(p.name) {
			if id := marketCharID(p); id != "" {
				ids[id] = true
			}
		}
	}
	return ids
}

// botTradable: the bots trade itemID at all (not Ex, a key item or temporary).
func botTradable(itemID string) (*itemdef.ItemDef, bool, bool) {
	def, known := itemdefReg.ByName(itemID)
	if known {
		switch def.Category {
		case itemdef.CatKeyItem, itemdef.CatTemporary:
			return def, known, false
		}
		if def.Flags().Has(itemdef.FlagEx) {
			return def, known, false
		}
	}
	return def, known, true
}

// botVendorPrices: the cheapest and the dearest NPC vendor price for itemID (0, 0: no vendor sells it).
func botVendorPrices(itemID string) (lo, hi int64) {
	for _, items := range npcVendorCatalog {
		for _, v := range items {
			if v.ID == itemID && v.Price > 0 {
				p := int64(v.Price)
				if lo == 0 || p < lo {
					lo = p
				}
				hi = max(hi, p)
			}
		}
	}
	return lo, hi
}

// botBasePrice is itemID's static unit price, or 0 when the bots do not trade it. Caller holds gw.mu.
func botBasePrice(itemID string) int64 {
	def, known, ok := botTradable(itemID)
	if !ok {
		return 0
	}
	if v, _ := botVendorPrices(itemID); v > 0 {
		return v
	}
	rare := int64(1)
	if known && def.Flags().Has(itemdef.FlagRare) {
		rare = 3
	}
	drop := botMaxDropChance(itemID)
	if known {
		switch def.Category {
		case itemdef.CatWeapon, itemdef.CatArmor, itemdef.CatAccessory:
			l := int64(max(def.Level, 1))
			curve := (50*l + 12*l*l/10) * rare
			if drop > 0.05 {
				return max(int64(float64(curve)*0.05/drop), curve/10)
			}
			return curve
		case itemdef.CatConsumable:
			return 60 * rare
		case itemdef.CatCrystal:
			return 120 * rare
		}
	}
	if drop > 0 {
		v := int64(math.Round(12 / drop))
		return min(max(v, 10), 3000) * rare
	}
	if known && def.Category == itemdef.CatMaterial {
		return 40 * rare
	}
	return 0
}

// botFairPrice is what the bots ask around: the base, moved by real trade between people (see the file comment). Caller holds gw.mu.
func botFairPrice(itemID string) int64 {
	base := botBasePrice(itemID)
	if base <= 0 || gw == nil || gw.ah == nil {
		return base
	}
	bots := leagueBotCharIDs()
	sellers, buyers := map[string]bool{}, map[string]bool{}
	var units []int64
	for _, s := range gw.ah.HistoryFor(itemID) {
		if s.Qty <= 0 || bots[s.SellerID] || bots[s.BuyerID] || s.SellerID == s.BuyerID {
			continue
		}
		units = append(units, s.Price/int64(s.Qty))
		sellers[s.SellerID], buyers[s.BuyerID] = true, true
	}
	if len(units) < botHistMin || len(sellers) < botHistParties || len(buyers) < botHistParties {
		return base
	}
	sort.Slice(units, func(i, j int) bool { return units[i] < units[j] })
	m := units[(len(units)-1)/2] // the lower median
	return min(max(m, max(base/2, 1)), base*2)
}

// botFloor is the least a bot sells itemID for: 75% of fair, 60% of base, and more than any NPC vendor pays for it (half its
// price), so nothing a bot sells can be turned straight into flow at a vendor.
func botFloor(itemID string, fair int64) int64 {
	_, hi := botVendorPrices(itemID)
	return max(fair*3/4, botBasePrice(itemID)*6/10, hi/2+1, 1)
}

// botMaxDropChance is the highest chance any mob drops itemID with: its easiest source (0: no mob drops it).
func botMaxDropChance(itemID string) float64 {
	best := 0.0
	for _, t := range mobDropReg.All() {
		for _, it := range t.Items {
			if it.ID == itemID {
				best = max(best, it.EffectiveDropChance())
			}
		}
	}
	return best
}

// leagueBotMarket is bot p's market command this decision ("" for none). Caller holds gw.mu.
func leagueBotMarket(p *player, rng *rand.Rand) string {
	if rng.Intn(leagueBotMarketChance) != 0 || gw.ah == nil {
		return ""
	}
	charID := marketCharID(p)
	if charID == "" {
		return ""
	}
	st := gw.ah.State()
	bots := leagueBotCharIDs()
	bots[charID] = true
	listings, bids := 0, 0
	bidOn, listed := map[string]bool{}, map[string]bool{}
	for _, l := range st.Listings {
		if l.SellerID == charID {
			listings++
			listed[l.ItemID] = true
		}
	}
	for _, b := range st.Bids {
		if b.BuyerID == charID {
			bids++
			bidOn[b.ItemID] = true
		}
	}
	if listings+bids >= ahMaxOrders {
		return ""
	}
	if cmd := botBuyCheap(p, bots, listed, st.Listings); cmd != "" {
		return cmd
	}
	if listings < leagueBotMaxListings {
		if cmd := botSell(p, rng, bots, st, min(leagueBotMaxListings-listings, ahMaxOrders-listings-bids)); cmd != "" {
			return cmd
		}
	}
	if bids < leagueBotMaxBids {
		return botBid(p, rng, bidOn)
	}
	return ""
}

// botBuyCheap: a person's listing of a vendor-priced item at 60% of the vendor price or less (the furthest under wins), costing
// at most a fifth of the bot's spare flow, of an item the bot neither holds nor has listed.
func botBuyCheap(p *player, bots, listed map[string]bool, ls []market.Listing) string {
	spare := int64(p.flow) - leagueBotReserve
	if spare <= 0 {
		return ""
	}
	best, bestRatio := "", 0.61
	for _, l := range ls {
		if bots[l.SellerID] || isLeagueBotName(l.SellerName) || l.Qty < 1 || l.Price > spare/5 ||
			p.inventory[l.ItemID] > 0 || listed[l.ItemID] {
			continue
		}
		if _, _, ok := botTradable(l.ItemID); !ok {
			continue
		}
		vendor, _ := botVendorPrices(l.ItemID)
		if vendor <= 0 {
			continue
		}
		ratio := float64(l.Price/int64(l.Qty)) / float64(vendor)
		if ratio < bestRatio || (ratio == bestRatio && l.ID < best) {
			best, bestRatio = l.ID, ratio
		}
	}
	if best == "" {
		return ""
	}
	return "ah buy " + best
}

// botSell: the bot's most valuable tradable stack, into a person's good buy order or listed near fair. room caps the units.
func botSell(p *player, rng *rand.Rand, bots map[string]bool, st market.State, room int) string {
	if room <= 0 {
		return ""
	}
	id, have, fair := "", 0, int64(0)
	for it, n := range p.inventory {
		if n <= 0 {
			continue
		}
		f := botFairPrice(it)
		if f <= 0 {
			continue
		}
		if v, bv := f*int64(n), fair*int64(have); id == "" || v > bv || (v == bv && it < id) {
			id, have, fair = it, n, f
		}
	}
	if id == "" {
		return ""
	}
	qty := min(have, leagueBotSellBatch, room)
	floor := botFloor(id, fair)
	// the best person's bid, and the best bot's bid (a bot never sells to a bot, so its ask stays above that)
	var personBid, botBid int64
	personQty := 0
	for _, b := range st.Bids {
		if b.ItemID != id || b.Qty < 1 {
			continue
		}
		if bots[b.BuyerID] || isLeagueBotName(b.BuyerName) {
			botBid = max(botBid, b.Price)
		} else if b.Price > personBid {
			personBid, personQty = b.Price, b.Qty
		}
	}
	if personBid > botBid && personBid*10 >= fair*8 && personBid >= floor {
		return fmt.Sprintf("ah sell %s %d %d", id, personBid, min(qty, personQty))
	}
	price := fair * int64(95+rng.Intn(21)) / 100
	var personAsk int64
	for _, l := range st.Listings {
		if l.ItemID != id || l.Qty < 1 || bots[l.SellerID] || isLeagueBotName(l.SellerName) {
			continue
		}
		if u := l.Price / int64(l.Qty); personAsk == 0 || u < personAsk {
			personAsk = u
		}
	}
	if personAsk > 0 && personAsk < price {
		price = personAsk * 98 / 100
	}
	price = max(price, floor, botBid+1)
	if price > ahMaxPrice {
		return ""
	}
	return fmt.Sprintf("ah sell %s %d %d", id, price, qty)
}

// botBid: a resting buy order for a wanted material the bot has no order on yet, at 70% of base, holding at most a fifth of its
// spare flow.
func botBid(p *player, rng *rand.Rand, bidOn map[string]bool) string {
	spare := int64(p.flow) - leagueBotReserve
	if spare <= 0 {
		return ""
	}
	var open []string
	for _, id := range leagueBotWantedMats {
		if !bidOn[id] && botBasePrice(id) > 0 {
			open = append(open, id)
		}
	}
	if len(open) == 0 {
		return ""
	}
	id := open[rng.Intn(len(open))]
	price := max(botBasePrice(id)*7/10, 1)
	qty := int(min(int64(leagueBotBidQty), spare/5/price))
	if qty < 1 {
		return ""
	}
	return fmt.Sprintf("ah buy %s %d %d", id, price, qty)
}

// botMarketSummary names a market command for logs and tests ("buy L000012", "sell slime-oil", "bid pitch").
func botMarketSummary(cmd string) string {
	f := strings.Fields(cmd)
	switch {
	case len(f) == 3 && f[1] == "buy":
		return "buy " + f[2]
	case len(f) >= 3 && f[1] == "sell":
		return "sell " + f[2]
	case len(f) >= 3 && f[1] == "buy":
		return "bid " + f[2]
	}
	return cmd
}
