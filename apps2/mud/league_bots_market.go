package main

// league_bots_market.go -- the league bots trade on the auction house (founder 2026-12-13: "can we make the bots aware of the
// AH? right now its empty i think they should be able to participate in the market").
//
// About once a minute (1 in leagueBotMarketChance decisions) a bot makes one market move, and it makes it with the same
// `ah` text commands a person types (market_store.go), run through runHeadlessCommand like its game action. So the house's
// rules, escrow, fees, the 40-order cap and settlement stay the one authority; this file only chooses the command.
//
// Every move is judged against botFairPrice, the item's fair unit price (the first source that has one):
//   1. the median unit price of its recent AH sales;
//   2. the cheapest NPC vendor price (npcVendorCatalog);
//   3. gear (weapon, armor, accessory) by level, 50*L + 1.2*L^2, which tracks the vendor blades (L5 270, L50 5520,
//      L90 15120); a material that drops from mobs by how rarely it drops, 12 / chance (clamped 10..3000); any other
//      material 40, consumable 60, crystal 120. Rare items are worth three times as much.
// Ex items, key items, temporary items and anything without a fair price are never traded.
//
// The moves, in order of preference:
//   - buy: a person's listing at 60% of fair or less, if the bot keeps leagueBotReserve flow after paying. It sells it on
//     later near fair, so a seller asking too little still finds a buyer at once.
//   - sell: the bot's most valuable stack of loot, into a buy order paying 80% of fair or more; otherwise listed near fair
//     (95-115%), undercutting the cheapest other listing by 2%, never under 75% of fair. At most leagueBotMaxListings open.
//   - bid: a resting buy order for a crafting material people gather (the ship materials first) at 70% of fair, at most
//     leagueBotMaxBids open, holding no more than a fifth of the bot's spare flow. So a person always has a buyer for them.
// Bots never buy a bot's listing, and their asks (75%+) sit above their bids (70%), so they do not pass flow around in a
// circle.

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
	return false
}

// botFairPrice is itemID's fair unit price, or 0 when the bots do not trade it. Caller holds gw.mu.
func botFairPrice(itemID string) int64 {
	def, known := itemdefReg.ByName(itemID)
	if known {
		switch def.Category {
		case itemdef.CatKeyItem, itemdef.CatTemporary:
			return 0
		}
		if def.Flags().Has(itemdef.FlagEx) {
			return 0
		}
	}
	if gw != nil && gw.ah != nil {
		if h := gw.ah.HistoryFor(itemID); len(h) > 0 {
			units := make([]int64, 0, len(h))
			for _, s := range h {
				if s.Qty > 0 {
					units = append(units, s.Price/int64(s.Qty))
				}
			}
			if len(units) > 0 {
				sort.Slice(units, func(i, j int) bool { return units[i] < units[j] })
				if m := units[len(units)/2]; m > 0 {
					return m
				}
			}
		}
	}
	var vendor int64
	for _, items := range npcVendorCatalog {
		for _, v := range items {
			if v.ID == itemID && v.Price > 0 && (vendor == 0 || int64(v.Price) < vendor) {
				vendor = int64(v.Price)
			}
		}
	}
	if vendor > 0 {
		return vendor
	}
	rare := int64(1)
	if known && def.Flags().Has(itemdef.FlagRare) {
		rare = 3
	}
	if known {
		switch def.Category {
		case itemdef.CatWeapon, itemdef.CatArmor, itemdef.CatAccessory:
			l := int64(max(def.Level, 1))
			return (50*l + 12*l*l/10) * rare
		case itemdef.CatConsumable:
			return 60 * rare
		case itemdef.CatCrystal:
			return 120 * rare
		}
	}
	if c := botMinDropChance(itemID); c > 0 {
		v := int64(math.Round(12 / c))
		return min(max(v, 10), 3000) * rare
	}
	if known && def.Category == itemdef.CatMaterial {
		return 40 * rare
	}
	return 0
}

// botMinDropChance is the lowest chance any mob drops itemID with (0: no mob drops it).
func botMinDropChance(itemID string) float64 {
	best := 0.0
	for _, t := range mobDropReg.All() {
		for _, it := range t.Items {
			if it.ID != itemID {
				continue
			}
			if c := it.EffectiveDropChance(); c > 0 && (best == 0 || c < best) {
				best = c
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
	listings, bids := 0, 0
	bidOn := map[string]bool{}
	for _, l := range st.Listings {
		if l.SellerID == charID {
			listings++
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
	if cmd := botBuyCheap(p, charID, st.Listings); cmd != "" {
		return cmd
	}
	if listings < leagueBotMaxListings {
		if cmd := botSell(p, rng, min(leagueBotMaxListings-listings, ahMaxOrders-listings-bids)); cmd != "" {
			return cmd
		}
	}
	if bids < leagueBotMaxBids {
		return botBid(p, rng, bidOn)
	}
	return ""
}

// botBuyCheap: the person's listing furthest under fair, at 60% of fair or less, that the bot can pay for and keep its
// reserve.
func botBuyCheap(p *player, charID string, ls []market.Listing) string {
	spare := int64(p.flow) - leagueBotReserve
	if spare <= 0 {
		return ""
	}
	best, bestRatio := "", 0.61
	for _, l := range ls {
		if l.SellerID == charID || isLeagueBotName(l.SellerName) || l.Qty < 1 || l.Price > spare {
			continue
		}
		fair := botFairPrice(l.ItemID)
		if fair <= 0 {
			continue
		}
		ratio := float64(l.Price/int64(l.Qty)) / float64(fair)
		if ratio < bestRatio || (ratio == bestRatio && l.ID < best) {
			best, bestRatio = l.ID, ratio
		}
	}
	if best == "" {
		return ""
	}
	return "ah buy " + best
}

// botSell: the bot's most valuable tradable stack, into a good buy order or listed near fair. room caps the units.
func botSell(p *player, rng *rand.Rand, room int) string {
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
	bk := gw.ah.BookFor(id)
	if len(bk.Bids) > 0 && bk.Bids[0].Price*10 >= fair*8 {
		return fmt.Sprintf("ah sell %s %d %d", id, bk.Bids[0].Price, min(qty, bk.Bids[0].Qty))
	}
	price := fair * int64(95+rng.Intn(21)) / 100
	if len(bk.Asks) > 0 && bk.Asks[0].Price < price {
		price = bk.Asks[0].Price * 98 / 100
	}
	price = max(price, fair*3/4, 1)
	return fmt.Sprintf("ah sell %s %d %d", id, price, qty)
}

// botBid: a resting buy order for a wanted material the bot has no order on yet, holding at most a fifth of its spare flow.
func botBid(p *player, rng *rand.Rand, bidOn map[string]bool) string {
	spare := int64(p.flow) - leagueBotReserve
	if spare <= 0 {
		return ""
	}
	var open []string
	for _, id := range leagueBotWantedMats {
		if !bidOn[id] && botFairPrice(id) > 0 {
			open = append(open, id)
		}
	}
	if len(open) == 0 {
		return ""
	}
	id := open[rng.Intn(len(open))]
	price := max(botFairPrice(id)*7/10, 1)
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
