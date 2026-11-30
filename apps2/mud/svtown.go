package main

// svtown.go -- what New Handington's buildings show in Hamr World (founder 2026-11-30: "pull all the existing New Handington pieces together
// and build the town's affordances into Hamr World ... a guild house for switching jobs and an auction house (which should show the order
// book)"). Read-only views for the page's panels; every action stays the MUD's own command (setjob, shop buy, ah buy, ah sell).
//
//   svjobs          SVJOBS <current> JOB:level:enabled;...           the Guild House (every job, its own level, whether setjob takes it)
//   svshop          SVSHOP i/n =<vendor name>;id,name,price;...       this zone's vendor (prices with the zone's surcharge); "=" alone: none
//   svah            SVAH i/n id,name,best,listings,qty,last;...       the Auction House: every item on the market, cheapest first
//   svahbook <id>   SVAHBOOK <id>|<name>|price:qty,...|price,...|<l>  one item's order book: the asks grouped by price (cheapest first,
//                                                                     qty summed per price level), then the last trades, newest first,
//                                                                     then the cheapest listing's id (for `ah buy <l>`; "" if none).
//                                                                     The GFD auction house is FFXI's: sellers post asks, a buyer takes the
//                                                                     cheapest; there are no resting bids, so the book has one side.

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
		parts = append(parts, fmt.Sprintf("%s,%s,%d,%d,%d,%d", r.ItemID, svWireName(r.ItemName), r.LowestPrice, r.ListingCount, qty, r.LastPrice))
	}
	return parts
}

func svAHBookLine(itemID string) string {
	name := itemName(itemID)
	var asks, trades []string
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
	}
	clean := strings.NewReplacer("|", "/", "\r", " ", "\n", " ")
	return fmt.Sprintf("SVAHBOOK %s|%s|%s|%s|%s", itemID, clean.Replace(name), strings.Join(asks, ","), strings.Join(trades, ","), cheapest)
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
			p.send(svAHBookLine(args[0]))
		}
	}
}
