package main

// provenance.go -- VS13 Source Material Lineage, wired into the MUD (server/lineage).
//
// Founder 2026-11-28: "No artifact exists without origin. No material exists without source."
// Every way material enters a player's hands now writes a lot to var/material-ledger.jsonl:
//   DROP     kills (solo award, treasure pool, steal), the crisis shard
//   HARVEST  mining, fishing
//   CRAFT    synthesis -- the result's parents are the exact lots the recipe consumed
//   VENDOR   NPC shop purchases
//   REWARD   quest rewards
//   TRANSFER bazaar and auction house (the AH holds listed lots as owner "@ah")
//   ISSUE    reserved for governance grants; listed by 'provenance issues' on purpose
// Consumption (synthesis inputs and failures, shop sales, quest hand-ins) eats lots oldest-first.
// Paths that don't record yet (using a consumable, mog house moves are fine -- the mog house is
// counted as held) show up as gaps: 'provenance' lists untracked units honestly and Settle
// retires lots for units that left by an unrecorded path.

import (
	"fmt"
	"log"
	"sort"
	"strings"

	"dragonsnshit/server/gear"
	"dragonsnshit/server/lineage"
)

// ledgerPath is relative to the release dir (/srv/games/gfd), next to the other var/ caches.
var ledgerPath = "var/material-ledger.jsonl" // a var so --training can point it at a scratch dir

// ahOwner holds lots while they sit on the auction house.
const ahOwner = "@ah"

var matLedger *lineage.Ledger

// openMaterialLedger replays the log at startup. If the file can't be opened the ledger still
// runs in memory (lineage is lost on restart, logged loudly) rather than blocking the world.
func openMaterialLedger() {
	l, err := lineage.Open(ledgerPath)
	if err != nil {
		log.Printf("[lineage] cannot open %s (%v): running in memory only, lineage will not survive a restart", ledgerPath, err)
	}
	matLedger = l
	st := l.Stats()
	log.Printf("[lineage] ledger replayed: harvest=%d drop=%d craft=%d vendor=%d reward=%d transfer=%d issue=%d",
		st[lineage.Harvest], st[lineage.Drop], st[lineage.Crafted], st[lineage.Vendor], st[lineage.Reward], st[lineage.Transfer], st[lineage.Issued])
}

func matLedgerOf() *lineage.Ledger {
	if matLedger == nil {
		matLedger = lineage.New() // tests, or a caller before main opened the file
	}
	return matLedger
}

// lineageSkip: flow is currency, not material, and never gets a lot.
func lineageSkip(item string) bool { return item == "" || item == "flow-drop" }

// noteGain records qty units of item arriving in p's hands from a world source.
func noteGain(p *player, item string, qty int, src lineage.Source, emitter, ctx string) {
	if p == nil || lineageSkip(item) || qty <= 0 {
		return
	}
	if _, err := matLedgerOf().Create(p.name, item, qty, lineage.Origin{Source: src, Zone: p.zoneID, Emitter: emitter, Context: ctx}); err != nil {
		log.Printf("[lineage] %v", err)
	}
}

// noteSpend records items leaving p's hands and returns the lots they came from.
func noteSpend(p *player, items map[string]int, cause string) []lineage.Parent {
	ids := make([]string, 0, len(items))
	for id := range items {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var ps []lineage.Parent
	for _, id := range ids {
		if lineageSkip(id) || items[id] <= 0 {
			continue
		}
		ps = append(ps, matLedgerOf().Consume(p.name, id, items[id], cause)...)
	}
	return ps
}

// noteCraft records a synthesis result made from parents (what noteSpend returned).
func noteCraft(p *player, item string, qty int, recipeID string, parents []lineage.Parent) {
	if lineageSkip(item) || qty <= 0 {
		return
	}
	if _, err := matLedgerOf().Create(p.name, item, qty, lineage.Origin{Source: lineage.Crafted, Zone: p.zoneID, Context: recipeID, Parents: parents}); err != nil {
		log.Printf("[lineage] %v", err)
	}
}

// noteMove hands lots from one owner to another (bazaar, auction house).
func noteMove(from, to, item string, qty int, ctx string) {
	if lineageSkip(item) || qty <= 0 {
		return
	}
	matLedgerOf().Move(from, to, item, qty, ctx)
}

// ownedCounts is everything p holds: bag, equipped gear, mog house.
func ownedCounts(p *player) map[string]int {
	out := make(map[string]int, len(p.inventory))
	for k, v := range p.inventory {
		out[k] += v
	}
	if p.equip != nil {
		for _, sl := range gear.AllSlots {
			if e, err := p.equip.ItemAt(sl); err == nil && e != nil && e.ItemID != "" {
				out[e.ItemID]++
			}
		}
	}
	if p.slot != "" {
		for k, v := range mogReg.Get(p.slot).Snapshot() {
			out[k] += v
		}
	}
	return out
}

func sourceLabel(e lineage.Event) string {
	where := ""
	if e.Zone != 0 || e.Source == lineage.Harvest || e.Source == lineage.Drop {
		where = " in " + zoneName(e.Zone)
	}
	switch e.Source {
	case lineage.Drop:
		return fmt.Sprintf("dropped by %s%s", e.Emitter, where)
	case lineage.Harvest:
		return fmt.Sprintf("harvested at %s%s", e.Emitter, where)
	case lineage.Crafted:
		return fmt.Sprintf("crafted (%s)%s", e.Context, where)
	case lineage.Vendor:
		return fmt.Sprintf("bought from %s", e.Emitter)
	case lineage.Reward:
		return fmt.Sprintf("reward: %s", e.Context)
	case lineage.Transfer:
		return fmt.Sprintf("from %s (%s)", strings.Replace(e.Emitter, ahOwner, "the auction house", 1), e.Context)
	case lineage.Issued:
		return fmt.Sprintf("ISSUED by %s: %s", e.Emitter, e.Context)
	}
	return string(e.Source)
}

// cmdProvenance: 'provenance' (everything you hold, by origin), 'provenance <item>' (its lots),
// 'provenance lot <id>' (the full tree back to raw origins), 'provenance issues' (governance).
func cmdProvenance(p *player, args []string) {
	l := matLedgerOf()
	owned := ownedCounts(p)
	l.Settle(p.name, owned)
	switch {
	case len(args) == 0:
		ids := make([]string, 0, len(owned))
		for id := range owned {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		p.send("\r\n=== Provenance: where everything you hold came from ===")
		untracked := 0
		for _, id := range ids {
			by := map[lineage.Source]int{}
			for _, lot := range l.Lots(p.name, id) {
				by[lot.Source] += lot.Qty
			}
			var parts []string
			for _, s := range []lineage.Source{lineage.Drop, lineage.Harvest, lineage.Crafted, lineage.Vendor, lineage.Reward, lineage.Transfer, lineage.Issued} {
				if by[s] > 0 {
					parts = append(parts, fmt.Sprintf("%d %s", by[s], strings.ToLower(string(s))))
				}
			}
			if u := owned[id] - l.Tracked(p.name, id); u > 0 {
				parts = append(parts, fmt.Sprintf("%d untracked", u))
				untracked += u
			}
			p.sendf("  %-28s x%-3d %s", itemName(id), owned[id], strings.Join(parts, ", "))
		}
		if untracked > 0 {
			p.sendf("  (%d unit(s) untracked: held before the ledger existed, or from a path that doesn't record yet)", untracked)
		}
		p.send("'provenance <item>' lists its lots; 'provenance lot <id>' traces one back to the ground.")
	case strings.EqualFold(args[0], "issues"):
		iss := l.Issues(20)
		p.sendf("\r\n=== Governance-issued material (%d shown) ===", len(iss))
		for _, e := range iss {
			p.sendf("  [%s] %s %dx %s -> %s  (%s)", e.ID, e.At.Format("01/02 15:04"), e.Qty, itemName(e.Item), e.Owner, sourceLabel(e))
		}
		if len(iss) == 0 {
			p.send("  (none: no material has ever been created by fiat)")
		}
	case strings.EqualFold(args[0], "lot") && len(args) > 1:
		n, ok := l.Trace(args[1])
		if !ok {
			p.sendf("No lot %q.", args[1])
			break
		}
		p.sendf("\r\n=== Lineage of lot %s ===", args[1])
		printNode(p, n, 0)
	default:
		id := resolveItemArg(strings.Join(args, " "))
		lots := l.Lots(p.name, id)
		p.sendf("\r\n=== %s: %d held, %d tracked ===", itemName(id), owned[id], l.Tracked(p.name, id))
		for _, lot := range lots {
			e, _ := l.Event(lot.ID)
			p.sendf("  [%s] x%d  %s  %s", lot.ID, lot.Qty, e.At.Format("01/02 15:04"), sourceLabel(e))
		}
		if u := owned[id] - l.Tracked(p.name, id); u > 0 {
			p.sendf("  x%d untracked (no recorded origin)", u)
		}
	}
	p.prompt()
}

func printNode(p *player, n lineage.Node, depth int) {
	pad := strings.Repeat("  ", depth+1)
	p.sendf("%s[%s] %dx %s -- %s", pad, n.Event.ID, n.Qty, itemName(n.Event.Item), sourceLabel(n.Event))
	for _, c := range n.Children {
		printNode(p, c, depth+1)
	}
	for _, u := range n.Untraced {
		p.sendf("%s  %dx %s -- untracked (pre-ledger stock)", pad, u.Qty, itemName(u.Item))
	}
}

// resolveItemArg accepts an item id or its display name ("Wolf Pelt" -> "wolf-pelt").
func resolveItemArg(s string) string {
	s = strings.TrimSpace(s)
	if def, ok := itemdefReg.ByName(s); ok {
		return strings.ReplaceAll(strings.ToLower(def.Name), " ", "-")
	}
	low := strings.ToLower(s)
	for id, n := range itemDisplayName {
		if strings.EqualFold(n, s) {
			return id
		}
	}
	return strings.ReplaceAll(low, " ", "-")
}
