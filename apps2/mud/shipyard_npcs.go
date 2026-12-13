package main

import "dragonsnshit/server/fame"

// Shipyard NPCs at Handington Docks (zone 19), the Red Wake's free port. Dockwarden Ysolde keeps the free port's
// ledger of hulls (her id stays harbourmaster-ysolde). They give the first-ship quest chain in
// server/quest/ship_quests.go, which ends with a Skiff Deed: the player's own skiff.
func init() {
	npcs = append(npcs,
		npcDef{ID: "harbourmaster-ysolde", Name: "Dockwarden Ysolde", ZoneID: zoneDocks, FameNation: fame.Neutral,
			Greeting: "Every hull in this harbour is in my ledger. Yours isn't, because you haven't got one. Let's fix that."},
		npcDef{ID: "shipwright-garrow", Name: "Shipwright Garrow", ZoneID: zoneDocks, FameNation: fame.Neutral,
			Greeting: "Planks, rope, sailcloth, pitch. Bring me those and I'll bring you a skiff. Bring me excuses and I'll bring you a raft."},
	)
	// Every zone with NPCs has a vendor (owl_zones_test). Garrow sells the town starter shop's basics, never ship
	// materials, so the chain still sends players out to gather and craft them.
	npcVendorCatalog["shipwright-garrow"] = []VendorItem{
		{ID: "echo-drop", Price: 50},
		{ID: "antidote", Price: 80},
		{ID: "hi-potion", Price: 250},
	}
}
