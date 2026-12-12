package main

// svtown.go -- what New Handington's buildings show in Hamr World (founder 2026-11-30: "pull all the existing New Handington pieces together
// and build the town's affordances into Hamr World ... a guild house for switching jobs and an auction house (which should show the order
// book)"). Read-only views for the page's panels; every action stays the MUD's own command (setjob, shop buy, ah buy, ah sell).
//
//   svjobs          SVJOBS <current> JOB:level:enabled;...           the Guild House (every job, its own level, whether setjob takes it)
//   svshop          SVSHOP i/n =<vendor name>;id,name,price;...       this zone's vendor (prices with the zone's surcharge); "=" alone: none
//   svah            SVAH i/n id,name,best,listings,qty,last,bid,bidqty;...
//                                                                     the Auction House: every item listed or wanted, by name. best/last
//                                                                     are 0 when there are none; bid/bidqty are the buy side (2026-12-12,
//                                                                     appended, so a client reading six fields still works)
//   svahbook <id>   SVAHBOOK <id>|<name>|price:qty,...|price,...|<l>|price:qty,...|<have>
//                                                                     one item's order book: the asks by price level (cheapest first), the
//                                                                     last trades (newest first), the cheapest listing's id (for `ah buy
//                                                                     <l>`), then -- appended 2026-12-12 -- the buy orders by price level
//                                                                     (highest first) and how many the asker has in their bag. Since
//                                                                     market/book.go the book has both sides (market_store.go).
//   svahmine        SVAHMINE <orders>|<bag>                           the asker's own orders and what they could sell (market_store.go)

import (
	"fmt"
	"sort"
	"strings"

	"dragonsnshit/server/job"
	"dragonsnshit/server/market"
)

func svJobsLine(p *player) string {
	var parts []string
	for _, j := range job.AllJobs {
		lvl := 1
		if jx, ok := p.jobXP[j]; ok {
			lvl = jx.Level
		}
		en := 0
		if enabledJobs[j] {
			en = 1
		}
		parts = append(parts, fmt.Sprintf("%s:%d:%d", j, lvl, en))
	}
	return fmt.Sprintf("SVJOBS %s %s", p.jobID, strings.Join(parts, ";"))
}

func svShopParts(p *player) []string {
	npc := zoneVendorNPC(p.zoneID)
	if npc == nil {
		return []string{"="}
	}
	parts := []string{"=" + svWireName(npc.Name)}
	mult := shopPriceMult(p.zoneID)
	for _, vi := range npcVendorCatalog[npc.ID] {
		parts = append(parts, fmt.Sprintf("%s,%s,%d", vi.ID, svWireName(itemName(vi.ID)), scaledPrice(vi.Price, mult)))
	}
	return parts
}

func svAHParts() []string {
	var rows []market.ItemSummary
	if gw.ah != nil {
		for _, c := range market.AllCategories() {
			rows = append(rows, gw.ah.BrowseCategory(c)...)
			for _, id := range gw.ah.BiddedItems(c) { // wanted but not listed
				rows = append(rows, market.ItemSummary{ItemID: id, ItemName: itemName(id), Category: c})
			}
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].ItemName != rows[j].ItemName {
			return rows[i].ItemName < rows[j].ItemName
		}
		return rows[i].LowestPrice < rows[j].LowestPrice
	})
	var parts []string
	for _, r := range rows {
		qty := 0
		for _, l := range gw.ah.ItemPage(r.ItemID).Listings {
			qty += l.Qty
		}
		bk := gw.ah.BookFor(r.ItemID)
		var bid int64
		bidQty := 0
		if len(bk.Bids) > 0 {
			bid = bk.Bids[0].Price
		}
		for _, lv := range bk.Bids {
			bidQty += lv.Qty
		}
		var last int64
		if len(bk.History) > 0 {
			last = bk.History[0].Price / int64(bk.History[0].Qty)
		}
		parts = append(parts, fmt.Sprintf("%s,%s,%d,%d,%d,%d,%d,%d", r.ItemID, svWireName(r.ItemName), r.LowestPrice, r.ListingCount, qty, last, bid, bidQty))
	}
	return parts
}

func svAHBookLine(p *player, itemID string) string {
	name := itemName(itemID)
	var asks, trades, bids []string
	cheapest := ""
	if gw.ah != nil {
		page := gw.ah.ItemPage(itemID)
		if page.ItemName != "" {
			name = page.ItemName
		}
		levels := map[int64]int{}
		var prices []int64
		for _, l := range page.Listings {
			if _, ok := levels[l.Price]; !ok {
				prices = append(prices, l.Price)
			}
			levels[l.Price] += l.Qty
		}
		sort.Slice(prices, func(i, j int) bool { return prices[i] < prices[j] })
		if len(page.Listings) > 0 {
			cheapest = page.Listings[0].ID // ItemPage sorts its listings cheapest first
		}
		for _, pr := range prices {
			asks = append(asks, fmt.Sprintf("%d:%d", pr, levels[pr]))
		}
		for _, h := range page.History {
			trades = append(trades, fmt.Sprintf("%d", h.Price))
		}
		for _, lv := range gw.ah.BookFor(itemID).Bids {
			bids = append(bids, fmt.Sprintf("%d:%d", lv.Price, lv.Qty))
		}
		// The cheapest listing someone ELSE posted: the panel's Buy button must not offer your own.
		cheapest = ""
		for _, l := range page.Listings {
			if l.SellerID != marketCharID(p) {
				cheapest = l.ID
				break
			}
		}
	}
	clean := strings.NewReplacer("|", "/", "\r", " ", "\n", " ")
	return fmt.Sprintf("SVAHBOOK %s|%s|%s|%s|%s|%s|%d", itemID, clean.Replace(name), strings.Join(asks, ","), strings.Join(trades, ","), cheapest,
		strings.Join(bids, ","), p.inventory[itemID])
}

func cmdSVTown(p *player, cmd string, args []string) {
	switch cmd {
	case "svjobs":
		p.send(svJobsLine(p))
	case "svshop":
		for _, l := range svChunks("SVSHOP", svShopParts(p), ";") {
			p.send(l)
		}
	case "svah":
		for _, l := range svChunks("SVAH", svAHParts(), ";") {
			p.send(l)
		}
	case "svahbook":
		if len(args) > 0 {
			p.send(svAHBookLine(p, args[0]))
		}
	case "svahmine":
		p.send(svAHMineLine(p))
	}
}
