# SHANKPIT Archipelago: the lore

Founder, 2026-12-13: Hamr World is becoming **SHANKPIT Archipelago**. This is the lore it runs on, built from THE UNTOUCHABLES
pitch so the game and the graphic novel share one world. "Bring it all to life via our actor API and PARENA mods ... figure out
any inconsistencies, this is our world to build ... make it make sense."

Related: [FIRST_SHIP_QUEST.md](FIRST_SHIP_QUEST.md) (the skiff chain), [ARCHIPELAGO_ITEMS.md](ARCHIPELAGO_ITEMS.md) (the
affordance list as items: the crew's kit, salt and powder, the Crown Cipher Ledger).

## The setting

The **Shattered Strait** is a chain of volcanic atolls and coral reefs. The Crown controls the deep water. Pirates control the
shallows, where Crown frigates run aground.

## Factions

- **The Crown Privateers.** Polished, ruthless enforcers who answer to the **Harbor Master**, a bureaucrat who owns every drydock,
  fuel depot and prison barge in the archipelago. They are the main enemy.
- **The Red Wake.** The pirates. Captain **Typhoon** leads at sea, Admiral **Caldera** rules from a volcanic fortress island, and
  **the Lighthouse** is an unseen radio voice who coordinates the fleet.
- **The Untouchables.** Rust-Link, Prop-Wash, Splinter and Brine-Gargler: freed captives who stole a Crown cutter. In the game they
  are legends and quest givers, not playable characters.

## Who the player is

A captive on a Crown prison hulk. In the opening the hulk sinks in a storm, and the player escapes onto a raft with one shackle
still on their wrist. That shackle is the first piece of gear, and the player decides when to cut it off, just as Rust-Link did.

### Opening scene: the raft (the tutorial)

1. **Waking up adrift.** The prison hulk burns on the horizon. Teaches look, inventory and the status readouts.
2. **Paddling.** Teaches movement.
3. **Pulling driftwood from the water.** Teaches gathering.
4. **Lashing it on and adding a sail.** Teaches crafting.
5. **A crab climbing aboard.** Teaches combat and resting. (It is a harbour crab, the same starter mob as the docks.)
6. **Landing at Handington Docks.** Ends the tutorial. Crouching Salt-Scab greets new arrivals off the raft.

## Handington Docks

The Red Wake's **free port**, the one harbor the Harbor Master doesn't own.

- **Dockwarden Ysolde** (id `harbourmaster-ysolde`) keeps her own ledger of hulls, a rival to the Crown's. Registering in it is how
  you join the Red Wake side. Renamed from "Harbourmaster" so she isn't confused with the villain.
- **Shipwright Garrow** builds your skiff. Spark-Plug assists him.
- **Cannonball** runs the pit fights on the docks: the Duel League.

## How existing systems fit

| System | In the lore |
|---|---|
| NPC cargo boats | Crown supply tenders carrying stolen materials. They fight back. |
| Wrecks and salvage | Sunk ships, Crown and pirate alike. |
| Freed captives | "Empty the Bucket": free captives from a Crown ship's hold, and they crew your ship. |
| League bots (`MossBot` ... `RookBot`) | Other pit fighters and captains in the free port. |
| Caves | Smugglers' caves and Crown mines under the atolls. |
| Duel League | Cannonball's pit fights. Keel-Hauler is the first ranked opponent. |
| Auction House, bazaars | Jackpot's floor (and the card games). |

## The cast in the game

Every character from the art lineups gets a job, so nobody is lost from the roster. The core four Untouchables are quest givers;
the rest are freed captives who now work in or around Handington Docks. Their kit already exists as crafted items
(ARCHIPELAGO_ITEMS.md, "The crew's kit").

| Character | Role in the game |
|---|---|
| Rust-Link | Main story quest giver; leads the fight against the Harbor Master |
| Prop-Wash | Ship upgrades and engine work |
| Splinter | Scouting quests; keeps his long-arm rifle |
| Brine-Gargler | Demolitions quests; tells the prison hulk story |
| Typhoon | Red Wake captain; fleet quests and raids on Crown ships |
| Riptide | Teaches sailing and steering at the docks |
| Heliograph Scout | Navigator; teaches charts and signalling (not Splinter) |
| Cannonball | Runs the pit fights (the Duel League) |
| Keel-Hauler | Pit fighter; first ranked opponent |
| Jackpot | Runs the auction house and card games |
| Cupcake | Runs the dockside galley and inn |
| Meat-Hook | Dock boss; hauling and cargo quests |
| Spark-Plug | Repairs ships; assistant to Shipwright Garrow |
| Deep-Water Salvager | Teaches salvage and diving on wrecks |
| The Driftwood | Teaches mining; leads cave expeditions (always "The Driftwood", never bare "Driftwood", which is the item) |
| Standing Salt-Scab | Mining partner in the caves (not the crouching one) |
| Crouching Salt-Scab | Greets new arrivals off the raft |
| Rat-Bite | Sneak and boarding quests |
| Keel-Scum | Fishing and boat-hook gathering |
| Tallow | Sniper; gunnery trainer for ship cannons |
| Sunstroke | Mounted gun trainer for ships |
| Flare-Gun | Fire and flare weapons |
| King-Crab | Elite heavy; endgame raid ally |
| Pitch-Tongue | (named only; role to come) |

## Villains and powers

- **The Harbor Master** leads the Crown and is the main villain. He holds the cipher ledger.
- **The Sea-Lords** sit on the Red Wake's war council. They are rivals rather than friends, and each is a late-game boss or
  questline: **the Leviathan** (supreme fleet commander), **the Brine King** (monsoon admiral), **the Kraken** (spymaster: telegraph
  and radio), **Megalodon** (heavy gunboats), **Caldera** (volcanic fortress) and **the Lighthouse** (the voice on the radio).

## Names to avoid

Never use "Tar-Baby" for any character. Use **Pitch-Tongue**. (Checked 2026-12-13: the name appears nowhere in GoblinFoxDragon.)

---

## What the game says today, and how it lines up (audit, 2026-12-13)

Each row is a place where the live game contradicts the lore. **Fixed** rows are pushed. **Proposed** rows are the recommended fix,
not built yet; the founder can overrule any of them.

| # | Today | Clash | Resolution | Status |
|---|---|---|---|---|
| 1 | "Harbourmaster Ysolde" on the docks | Harbor Master is the villain's title | Dockwarden Ysolde, id kept | **Fixed** (15d4edd) |
| 2 | Harbour Papers asked for tidepool crabs (Lv 44-50, across the sea) | Impossible for a new captain | Harbour crabs, Lv 3, spawn at the docks; also the raft's crab | **Fixed** (44ddba3) |
| 3 | Zone 19's text: "Heikegani Customs / Harbour", crates stamped with the Heikegani shell-mark | The docks are the Red Wake's free port, not anyone's customs house | Rewrite zone 19 as the free port. The Heikegani stay as a neutral crab-merchant shipping line whose ship, the OPEN BALANCE, pays the free port berth dues | Proposed (next) |
| 4 | "Harbourmaster Tsuru" at Open Balance Quay (zone 20) | Same title clash as #1 | Berthmaster Tsuru, id kept | Proposed (next) |
| 5 | The Kuroshio Reach is "a second continent" | The lore is one strait of atolls | The Reach is the Strait's outer atolls, the Crown's deep water. Its zones keep their names; only the framing text changes | Proposed |
| 6 | New characters start in the Meadow (zone 0) with the Village Elder | The player is an escaped captive who lands at the docks off a raft | A raft tutorial zone (the six steps above) that ends at zone 19. The Meadow stays, reached from New Handington | Proposed (needs build) |
| 7 | Fame nations are San d'Oria, Bastok and Windurst (`server/fame`) | Not in the lore, and they are another game's (FFXI's) names | Replace with the Crown and the Red Wake (Neutral stays). Ysolde's ledger is the Red Wake's fame | Proposed (founder call: touches saved fame) |
| 8 | None of the cast stand anywhere in the world; their kit is craftable but nobody wears it | The cast are the docks' NPCs | Cast NPCs at the docks with their jobs (shops, trainers, quest givers), exposed to Hamr World through the actor API (below) | **Fixed** (abd0ccb: the cast stand on the docks; 2026-12-15: the Untouchables give quests, and their rewards are their kit) |
| 9 | League bot `TallowBot` | Tallow is a cast member (the sniper) | Rename to a name no cast member has, e.g. `BilgeBot`. A rename makes a new saved character, so the old TallowBot's levels stay behind | Proposed (founder call) |
| 10 | The Duel League has no host; the AH has no face | Cannonball and Jackpot run them | Cannonball and Jackpot as dock NPCs fronting the existing `duel` and `ah` commands | Proposed (with #8) |
| 11 | The OPEN BALANCE is a shared ferry; logging off at sea puts you on the docks | Ships are player-owned; logoff is EVE-style | FIRST_SHIP_QUEST.md next builds 2-4 | Planned |
| 12 | The Crown Cipher Ledger drops from Admiral Vesper Foreclose | "The Harbor Master holds the cipher ledger" | Consistent if Foreclose is the Harbor Master's admiral, carrying it on his behalf. Say so in the item's text | Proposed (text only) |
| 13 | Player-facing text says "Hamr World" (panels, README) | The new name is SHANKPIT Archipelago | Rename player-facing strings when the client is renamed. Code identifiers (`sv*`, `svtown.go`) stay | Proposed (with the PARENA client) |

## Bringing it to life: actor API and PARENA mods

- **Actor API** (`server/actor`): an actor is a mob, a player or an **`npc`**. An NPC is never attacked or moved through the
  API; a caller in its zone may `talk` to it and take and hand in its quests (`quest_accept`, `quest_turn_in`), through the
  same quest journal as the text commands. Built 2026-12-15. Then the zone view Hamr World already reads (`SVACTORS`, built in `apps2/mud/actor_view.go` on
  `server/actor/view.go`; SHANKPIT polls the same view over `GET /actors`, `actor_http.go`) carries each NPC's id, name, role and position, so the client can draw them and the MUD and Hamr World show the same people.
- **PARENA mods**: the client (`PARENA/stdlib/shankpit_survival/`) draws the server's mobs as puppets in `sv_srvmob.prn`. NPC actors get their
  own drawing and a talk prompt there. Rules that decide behaviour (the raft tutorial's step gates, the skiff's numbers) are PARENA
  rule mods, the same way `stdlib/shankpit/vessel_rules.prn` already holds the skiff's hull and handling for SHANKPIT
  (SP-ARCH-VES-001). The MUD reads those rules instead of copying them.

Build order: fix the text clashes (#3, #4, #12), then NPC actors (#8, #10), then the raft tutorial (#6). Fame (#7) and the bot rename
(#9) wait for a founder call.

## The Untouchables' quests (built 2026-12-15)

Code: `server/quest/docks_quests.go`. Tests: `apps2/mud/docks_quests_test.go`. Each step requires the ones before it
(`Quest.Requires`), and each reward is that Untouchable's own kit (ARCHIPELAGO_ITEMS.md).

| Quest | Giver | Opens after | Pacing | Asks for | Reward |
|---|---|---|---|---|---|
| Cut It When You're Ready (`docks-rust-link-shackle`) | Rust-Link | Harbour Papers (Ysolde's ledger) | Lv 3 | 3 Shell Fragments | 250 flow, Convict Jumpsuit |
| Eyes on the Tide-Line (`docks-splinter-tide-line`) | Splinter | the shackle | Lv 4; only 18:00-6:00 (the night watch) | kill 8 harbour crabs | 300 flow, Squall Face-Wrap |
| What Went Down with the Hulk (`docks-brine-gargler-hulk`) | Brine-Gargler | the shackle | Lv 4; talk to the Crouching Salt-Scab | 4 Charcoal | 300 flow, Knit Watch Beanie |
| Make It Turn (`docks-prop-wash-turn`) | Prop-Wash | Rope and Canvas (you have a skiff) | Lv 6; the next game day | 4 Driftwood Planks, 2 Charcoal | 400 flow, Aviator Goggles |
| Light the Long Pier (`docks-rust-link-beacon`) | Rust-Link | Splinter, Brine-Gargler and Prop-Wash | Lv 8; the next game day; only at night; talk to Captain Typhoon | 6 Charcoal, 2 Driftwood Planks | 600 flow, Unfiled Chain Wraps |

**Pacing, the FFXI way** (`server/quest/pacing.go`, founder 2026-12-15). A quest can wait on a level, on the game day turning
after the step before it ("come back tomorrow"; a game day is the one-hour elemental day), on its giver's hours (24 game hours
of 150 real seconds), and on people the hero must go and talk to before handing it in. `talk` lists a quest that isn't open yet
as `[not yet]` with what it waits on, and the actor API's `talk` gives the same as `QuestOffer.Status`/`Note`.

Everything comes from the docks: harbour crabs, and the Driftwood and Shell Fragments they drop. Charcoal and Planks are
crafted from Driftwood with the crystals the Quartermaster sells in New Handington, one exit west.

The league bots work these chains too: each decision a bot talks to the quest givers in its zone through the actor API, hands
in a quest that is ready, or takes an open one.

**Still to come:** the burning of the Harbor Master's ledger itself (the beacon is its prelude), the other cast's quests
(Typhoon's fleet raids, Meat-Hook's hauling, Rat-Bite's boarding), a Red Wake fame for these rewards (waits on #7), and a
client that sends quest requests (Hamr World reads the view, but has no talk prompt yet).
