package main

import "dragonsnshit/server/fame"

// The SHANKPIT Archipelago cast (docs/SHANKPIT_ARCHIPELAGO_LORE.md, "The cast in the game"): freed captives of the Crown who
// now work in and around Handington Docks, the Red Wake's free port. The core four Untouchables (Rust-Link, Prop-Wash,
// Splinter, Brine-Gargler) are quest givers; their quests are still to come. Where a cast member's job already exists in
// the game, the greeting names the command (Cannonball: the duel queue; Jackpot: the auction house; Riptide: sail;
// Keel-Scum: fish; Rat-Bite: sneak; The Driftwood: mine). The Driftwood and Standing Salt-Scab work the Caves (zone 2).
// Every one of them is an actor in their zone's view (npc_actor.go).
//
// Pitch-Tongue is named in the lore but has no role yet, so is not placed. Never "Tar-Baby".
var castNPCs = []npcDef{
	// the Untouchables
	{ID: "rust-link", Name: "Rust-Link", ZoneID: zoneDocks,
		Greeting: "Still wearing the shackle? Good. Cut it when you're ready, not when they tell you. Your name's in the Harbor Master's ledger, same as mine was. We're going to burn that ledger."},
	{ID: "prop-wash", Name: "Prop-Wash", ZoneID: zoneDocks,
		Greeting: "Engines, props, anything that turns. Bring me a hull and I'll make it go faster than the Crown thinks it should."},
	{ID: "splinter", Name: "Splinter", ZoneID: zoneDocks,
		Greeting: "I see the Crown tenders before they see us. That's the job. The rifle's for when they see us anyway."},
	{ID: "brine-gargler", Name: "Brine-Gargler", ZoneID: zoneDocks,
		Greeting: "I was in the hold when the hulk went down. Ask me about it some night. Right now I need something blown up."},

	// the Red Wake and the free port
	{ID: "typhoon", Name: "Captain Typhoon", ZoneID: zoneDocks,
		Greeting: "The Red Wake takes back what the Crown stole. If you can sail and you can fight, there's a place in the fleet."},
	{ID: "riptide", Name: "Riptide", ZoneID: zoneDocks,
		Greeting: "The shallows are ours because we know where the reef is and the Crown doesn't. Learn the water. When you're ready, 'sail'."},
	{ID: "heliograph-scout", Name: "Heliograph Scout", ZoneID: zoneDocks,
		Greeting: "A mirror and the sun carry a message farther than any Crown telegraph, and the Kraken can't tap a flash of light. I'll teach you to read them."},
	{ID: "cannonball", Name: "Cannonball", ZoneID: zoneDocks,
		Greeting: "Pit fights, right here on the planks. 'dq' puts you in the queue, 'lb' shows who's on top. Nobody fights dirty. Much."},
	{ID: "keel-hauler", Name: "Keel-Hauler", ZoneID: zoneDocks,
		Greeting: "First rung on Cannonball's ladder. You want the second, you go through me."},
	{ID: "jackpot", Name: "Jackpot", ZoneID: zoneDocks,
		Greeting: "Buying, selling, betting. The house is 'ah', your own stall is 'bazaar', and the house always takes its four percent."},
	{ID: "cupcake", Name: "Cupcake", ZoneID: zoneDocks,
		Greeting: "Galley's hot and the beds are dry. Eat before you sail. The sea doesn't care that you skipped breakfast."},
	{ID: "meat-hook", Name: "Meat-Hook", ZoneID: zoneDocks,
		Greeting: "Cargo comes in, cargo goes out, and I say which pier it goes to. Need work? There's always hauling."},
	{ID: "spark-plug", Name: "Spark-Plug", ZoneID: zoneDocks,
		Greeting: "Garrow builds them, I fix them. Bring yours back in one piece and I'll keep it that way."},
	{ID: "deep-water-salvager", Name: "Deep-Water Salvager", ZoneID: zoneDocks,
		Greeting: "Every wreck in the Strait is cargo nobody's coming back for, Crown or ours. I'll teach you to go down and get it."},
	{ID: "salt-scab-crouching", Name: "Crouching Salt-Scab", ZoneID: zoneDocks,
		Greeting: "Off a raft, are you? Everybody comes in like that. Breathe. You're in the free port now, and nobody here owns you."},
	{ID: "rat-bite", Name: "Rat-Bite", ZoneID: zoneDocks,
		Greeting: "Crown decks have more holes than the Crown knows about. I know every one. 'sneak', and keep your feet quiet."},
	{ID: "keel-scum", Name: "Keel-Scum", ZoneID: zoneDocks,
		Greeting: "Fish off the pier, hook whatever floats past. 'fish', and keep your line wet."},
	{ID: "tallow", Name: "Tallow", ZoneID: zoneDocks,
		Greeting: "A cannon's just a big rifle. Steady hands, slow breath, lead the target."},
	{ID: "sunstroke", Name: "Sunstroke", ZoneID: zoneDocks,
		Greeting: "Mounted guns bolt to the rail and swing on a pin. Get yourself a deck and I'll put a gun on it."},
	{ID: "flare-gun", Name: "Flare-Gun", ZoneID: zoneDocks,
		Greeting: "Fire's a signal and fire's a weapon. I'll teach you both, and which is which."},
	{ID: "king-crab", Name: "King-Crab", ZoneID: zoneDocks,
		Greeting: "When the Sea-Lords come for this port, you'll want me on your side of the deck."},

	// the caves under the atolls
	{ID: "the-driftwood", Name: "The Driftwood", ZoneID: 2,
		Greeting: "Down here the atoll's made of more than coral. 'mine', and mind the ceiling."},
	{ID: "salt-scab-standing", Name: "Standing Salt-Scab", ZoneID: 2,
		Greeting: "My cousin meets the rafts. I meet the rock. Swing true and we'll both eat tonight."},
}

func init() {
	for _, n := range castNPCs {
		n.FameNation = fame.Neutral
		npcs = append(npcs, n)
	}
}
