# SHANKPIT Archipelago: the first ship quest

Lore: [SHANKPIT_ARCHIPELAGO_LORE.md](SHANKPIT_ARCHIPELAGO_LORE.md). Handington Docks (zone 19) is the Red Wake's free port.

## Decisions so far

- Ships are real, and players steer them themselves. They aren't ferries.
- Each ship belongs to one player, for now.
- Logging off works like EVE Online. If you haven't been in combat recently, your ship leaves the world. If you have, it stays
  at sea for a while and can still be attacked. When you log back in, it's where you left it.
- You get your first ship from a quest at Handington Docks.

## The quest chain (live)

| # | Quest | Giver | Asks for | Reward |
|---|---|---|---|---|
| 1 | Harbour Papers (`ship-harbour-papers`) | Dockwarden Ysolde (id `harbourmaster-ysolde`) | kill 6 harbour crabs | 300 flow |
| 2 | A Hull of Your Own (`ship-skiff-hull`) | Shipwright Garrow | 8 Driftwood Planks, 2 Pitch | 200 flow |
| 3 | Rope and Canvas (`ship-skiff-rigging`) | Shipwright Garrow | 4 Tarred Rope, 3 Sailcloth | 200 flow + Skiff Deed (item 2556) |

Code: `server/quest/ship_quests.go`, `apps2/mud/shipyard_npcs.go`. Test: `apps2/mud/ship_quests_test.go`.

- **Harbour crabs** are the docks' own starter mob: level 3, passive, 6 of them, drop Driftwood (50%) and Shell Fragment (35%).
  Source: `scripts/continent_zones.py` zone 19. (The draft asked for tidepool crabs, which only live in Tidepool Fields, Lv 44-50,
  across the sea.)
- **Materials:** Driftwood Planks = 2 Driftwood (woodworking). Pitch = Pine Tar + Fish Oil (alchemy; the customs clerk sells Pine
  Tar). Sailcloth = 3 Kelp Fiber (clothcraft). Tarred Rope drops from quay rats.
- Ysolde's ledger is the free port's rival to the Crown's: registering in it (quest 1) is how a player joins the Red Wake side.
- Garrow keeps a small shop (echo drop, antidote, hi-potion), never ship materials.
- Each step requires the one before it (`Quest.Requires`): Garrow won't start a hull for a captain who isn't in Ysolde's
  ledger. Finishing the skiff also opens Prop-Wash's quest (SHANKPIT_ARCHIPELAGO_LORE.md, "The Untouchables' quests").
- Paced the FFXI way (`server/quest/pacing.go`): before Garrow takes the hull in, you go and see Meat-Hook, who gives you a
  slip on the north pier; Rope and Canvas opens only the game day after the hull is done, while its pitch cures.

## Ship battles

Ship battles run on the sea grid, with range bands instead of exact positions.

- **Hull:** each ship has hull points. Its crew is whoever is on its deck.
- **Range bands:** two ships near each other are far, close or alongside. The helmsman closes or opens the gap.
- **Crew jobs:** the helmsman steers and gunners fire cannons or bows. Once the ships are alongside, anyone can board, and the
  fight continues as normal deck combat using the MUD's existing combat system.

## Wrecks and salvage

A ship that sinks becomes a wreck on that sea square, Crown or pirate alike. Other ships can anchor over it and salvage it the way
mining works now, for planks, rope, sailcloth and part of the cargo. The Deep-Water Salvager teaches it.

## Cargo boats: Crown supply tenders

NPC cargo boats are Crown supply tenders carrying stolen materials. They spawn at random on the sea grid and fight back with their
own crews and guns. Players attack or board them for Driftwood Planks, Pitch, Tarred Rope and Sailcloth. A sunk tender becomes a
wreck. Freed captives from a tender's hold ("Empty the Bucket") crew your ship.

## Rebuilding

After the first-ship chain, a player can rebuild a sunk ship at Shipwright Garrow (Spark-Plug assists):

- **With materials:** bring them and pay a small flow fee. *Open question: what the materials option costs.*
- **With flow only:** 100,000 flow, deliberately high for now.

## Next builds

1. ~~Wire the chain's order (quest 2 needs quest 1 done, and so on).~~ Done 2026-12-15.
2. Make each player's ship its own moving room with a position on a sea grid, replacing the single shared Open Balance deck.
3. Commands: board, helm, sail with a direction, anchor, disembark.
4. Replace the current logoff rule (back on the docks) with the EVE-style one.
5. SHANKPIT's skiff numbers are already PARENA rules (`PARENA/stdlib/shankpit/vessel_rules.prn`, SP-ARCH-VES-001): the MUD's
   ship should read the same hull and handling numbers instead of growing its own.
