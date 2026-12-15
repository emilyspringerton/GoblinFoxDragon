package quest

// DocksQuests are the Untouchables' quests at Handington Docks (zone 19), the Red Wake's free port
// (docs/SHANKPIT_ARCHIPELAGO_LORE.md). Rust-Link, Prop-Wash, Splinter and Brine-Gargler are legends and quest
// givers there, not playable characters.
//
// The chain starts once a player is in Dockwarden Ysolde's ledger (Harbour Papers, the first-ship chain's first
// step): registering there is how a player joins the Red Wake side, so it is the door to the Untouchables too.
//
//	ship-harbour-papers ─▶ Cut It When You're Ready (Rust-Link, Lv 3)
//	                          ├─▶ Eyes on the Tide-Line (Splinter, Lv 4, only at night)
//	                          └─▶ What Went Down with the Hulk (Brine-Gargler, Lv 4, talk to the Crouching Salt-Scab)
//	ship-skiff-rigging ─(a day)─▶ Make It Turn (Prop-Wash, Lv 6: "bring me a hull")
//	Splinter + Brine-Gargler + Prop-Wash ─(a day)─▶ Light the Long Pier (Rust-Link, Lv 8, at night, talk to Typhoon)
//
// Paced the FFXI way (pacing.go): levels, a day's wait where the story has one, hours, and people to go and see.
//
// Everything asked for is had at the docks: harbour crabs (Lv 3) to fight, and the Driftwood and Shell Fragments
// they drop, worked into Charcoal and Driftwood Planks with the crystals the Quartermaster sells one exit west, in
// New Handington. The rewards are each Untouchable's own kit
// (docs/ARCHIPELAGO_ITEMS.md, "The crew's kit"), so after the chain the player wears a piece of each of them.
var DocksQuests = []*Quest{
	{ID: "docks-rust-link-shackle", Title: "Cut It When You're Ready",
		Desc:       "Rust-Link wore the Crown's shackle until choosing not to. Yours is still on. Bring 3 Shell Fragments from the harbour crabs to whet the file, and Rust-Link will cut it when you say so.",
		GiverNPCID: "rust-link", RequireItems: map[string]int{"shell-fragment": 3}, RewardFlow: 250, RewardItem: "convict-jumpsuit",
		Requires: []string{"ship-harbour-papers"}, MinLevel: 3},
	{ID: "docks-splinter-tide-line", Title: "Eyes on the Tide-Line",
		Desc:       "Splinter watches for Crown tenders from the end of the long pier, and the harbour crabs keep climbing into the sightline. Clear 8 of them.",
		GiverNPCID: "splinter", RequireKills: map[string]int{"harbour-crab": 8}, RewardFlow: 300, RewardItem: "squall-face-wrap",
		Requires: []string{"docks-rust-link-shackle"}, MinLevel: 4, Hours: Night}, // the night watch
	{ID: "docks-brine-gargler-hulk", Title: "What Went Down with the Hulk",
		Desc:       "Brine-Gargler was in the hold when the prison hulk sank, and has been making powder for the Crown's ships ever since. Bring the first of it: 4 Charcoal, burned from Driftwood ('craft charcoal').",
		GiverNPCID: "brine-gargler", RequireItems: map[string]int{"charcoal": 4}, RewardFlow: 300, RewardItem: "knit-watch-beanie",
		Requires: []string{"docks-rust-link-shackle"}, MinLevel: 4,
		Visits: []Visit{{NPC: "salt-scab-crouching", Line: "The Crouching Salt-Scab goes quiet at the hulk's name. \"Gargler pulled four of us out of that hold. Went back for a fifth. Tell Gargler I said so.\""}}},
	{ID: "docks-prop-wash-turn", Title: "Make It Turn",
		Desc:       "You have a skiff now. Prop-Wash will make it go faster than the Crown thinks it should, if you bring 4 Driftwood Planks for the prop housing and 2 Charcoal for the forge.",
		GiverNPCID: "prop-wash", RequireItems: map[string]int{"driftwood-planks": 4, "charcoal": 2}, RewardFlow: 400, RewardItem: "aviator-goggles",
		Requires: []string{"ship-skiff-rigging"}, MinLevel: 6, WaitDays: 1}, // the skiff has a day on the water first
	{ID: "docks-rust-link-beacon", Title: "Light the Long Pier",
		Desc:       "The crew's together. Before the Untouchables burn the Harbor Master's ledger, the free port lights a beacon on the long pier so every Red Wake hull in the Strait knows it. Rust-Link needs 6 Charcoal and 2 Driftwood Planks to build it.",
		GiverNPCID: "rust-link", RequireItems: map[string]int{"charcoal": 6, "driftwood-planks": 2}, RewardFlow: 600, RewardItem: "unfiled-chain-wraps",
		Requires: []string{"docks-splinter-tide-line", "docks-brine-gargler-hulk", "docks-prop-wash-turn"},
		MinLevel: 8, WaitDays: 1, Hours: Night, // a beacon is lit after dark, the day after the crew is together
		Visits: []Visit{{NPC: "typhoon", Line: "Captain Typhoon hears you out, then nods once. \"Light it. Every Red Wake hull in the Strait will be watching for it. So will the Crown.\""}}},
}
