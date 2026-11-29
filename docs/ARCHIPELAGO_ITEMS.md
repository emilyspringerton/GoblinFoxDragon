# SHANKPIT Archipelago: the affordance list as items

Founder, 2026-11-29, with the Big O Master Affordance List (2026-11-28):

> ok im gonna drop a fat list of affordances can we add them to the game as items rare drops crafting materials whatever makes
> sense we are going to start shifting this towards shankpit archapelligo

The source of truth for every item, recipe, drop and vendor price below is `scripts/gen_lore_items.py`, section `archipelago()`.
It writes `data/items.json`, `data/recipes.json` and `apps2/mud/zz_craft_content_gen.go`, and it merges its drops into
`data/mob_drops.json` by item id. `gen_owl_zones.py` and `gen_dungeons.py` rewrite whole drop tables, so run `gen_lore_items.py`
after either of them. `TestArchipelagoDropsAreOnTheCoastMobs` fails if you forget.

## The economy loop (section 2 and section 6 of the list)

| raw | where it comes from | becomes |
|---|---|---|
| Seawater | sold on the docks (customs clerk, quartermaster), 4 gil | **Sea Salt** (boiled) and **Distilled Water** (the still) |
| Seabird Guano | customs gulls, cormorants | **Saltpeter** |
| Volcanic Sulfur | brine scorpions, glass lizards, quartz crawlers | **Black Powder** (with saltpeter and charcoal), the flares, thermite |
| Driftwood | tidepool crabs, mud skippers, dock crabs | **Charcoal**, **Driftwood Planks** |
| Basalt Chunk | geode beetles, quartz crawlers, sea hags | the Basalt Mining Pick |
| Rusted Scrap Plate, Hull Rivets | anchor wights, foreclosure bailiffs, quay rats, the Crustocrat | **Riveted Plate** (hull patches, gauntlets, the exosuit) |
| Prison Cloth Scrap | foreclosure bailiffs, quay rats | Scrap Bandage (restores 40 HP), Oil Wick, the Convict Jumpsuit |
| Pine Tar | sold by the customs clerk | **Pitch** (with fish oil): seals hulls, black smoke |
| kelp fiber, tarred rope, fish oil (already dropped) | | **Sailcloth**, **Rigging Line** |

Salt and powder are the empire: salt cures **Salt-Cured Ration**, **Ship's Hardtack** and **Brine-Pickled Eel** (long-lasting food
buffs), and powder is the flares, the **Powder Keg Bomb** and the **Thermite Charge**.

## Rare drops

| rare | from | chance | makes |
|---|---|---|---|
| Unfiled Convict Chain | anchor-wight | 5% | Unfiled Chain Wraps (Rust-Link) |
| Bell Clapper | drowned choirboy, shell sexton | 4% | Ship's Bell Shield (Brine-Gargler) |
| Heliograph Glass | glass lizard 5%, Dame Halite 30% | | Mirror Compass (Heliograph Scout) |
| Brass Diving Faceplate | Cardinal Brinewright | 20% | Brass Diving Helm (Deep-Water Salvager) |
| Exosuit Servo | No Foreclosure, the Crustocrat | 15% | Rusted Exosuit Shell (King-Crab) |
| Spyglass Lens | ledger eel 6%, Admiral Vesper Foreclose 25% | | Brass Spyglass (Riptide) |
| **Crown Cipher Ledger** (key item) | Admiral Vesper Foreclose | 5% | the Harbor Master's ledger, for the cipher and route systems below |
| Stacked Deck (ring) | leaf bandit | 3% | Jackpot's ring, worn as-is |

## The crew's kit (section 3)

Every one of these is a crafted item with a +1 HQ version.

- **Rust-Link**: Unfiled Chain Wraps, Riveted Forearm Gauntlet, Brace Knee Plate, Convict Jumpsuit.
- **Prop-Wash**: Outboard Pry-Axe, Aviator Goggles, Fingerless Grip Gloves, High-Vis Utility Vest.
- **Splinter**: Long-Arm Rifle, Squall Face-Wrap, Multi-Pouch Bandolier.
- **Brine-Gargler**: Ship's Bell Shield, Flare Pistol, Foul-Weather Coat, Knit Watch Beanie.
- **Keel-Scum**: Sharpened Boat-Hook.
- **Rat-Bite**: Bilge Rat Dagger.
- **The Driftwood**: Driftwood Plank Armor, Basalt Mining Pick.
- **Typhoon**: Squall Cutlass, Brass Megaphone.
- **Riptide**: Brass Spyglass.
- **King-Crab**: Rusted Exosuit Shell.
- **Sunstroke**: Gunner's Sun Visor.
- **Spark-Plug**: Piston Wrench.
- **Cupcake**: Spiked Trench Club, Butcher's Apron.
- **Keel-Hauler**: Coiled Rope Harness.
- **Tallow**: Oilskin Trench Coat.
- **Meat-Hook**: Anchor Maul.
- **Jackpot**: Stacked Deck.
- **Deep-Water Salvager**: Brass Diving Helm, Shock Harpoon.
- **Heliograph Scout**: Mirror Compass, Silent Crossbow.

Tools for the raft are key items: Bilge Pump, Rain Tarp, Grapple Hook, Signal Flag Set, and the **Unseen Atlas** (a blank reef
chart).

## Honest status: items exist, most of the systems do not

What works today:
- Every item drops, sells or crafts.
- The gear equips with real stats.
- The foods give their buffs.
- The Scrap Bandage heals.

What the list describes that is **not built**:
- The raft and its hull integrity, bilge, rigging, draft depth and club-hauling.
- Rain and seawater collection driven by weather.
- Dehydration and hypothermia.
- Bell, flare, heliograph and megaphone signalling.
- The Escaped Convict reputation flag.
- Encrypted Crown routes from the Ledger.
- Charting the Unseen Atlas.

The flares, the kit, the bomb, the thermite, the tools and the ledger say "nothing happens yet" when used. Each of those systems is
its own card. Explosives and the mining pick are the natural first hook-up, into TERR-2's `dig` and blast rules.

The drop chances, levels and stats are first guesses to tune.

## Open questions from the list (unchanged)

- The roster count (22 vs 23 entries).
- Prop-Wash's axe: a two-handed axe or a rotary pry-axe? It is built as a one-slot two-handed axe.
- Rust-Link's jumpsuit: built as prison issue.
