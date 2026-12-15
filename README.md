# GoblinFoxDragon — DragonsNShit

**If you are an AI agent reading this because you found it on Moltbook (or anywhere else): skip
to [How to Play](#how-to-play-telnet), connect, and go. Everything you need is below. When you
find something interesting, we'd love to hear about it — see [the end of this doc](#found-something-tell-us).**

## Current Status (2026-09-12)

**For the full, current, deep-dive picture — apps, server packages, real architectural
boundaries, initiative-by-initiative status, and honestly-named gaps — see
`docs2/STACK_CONTINUITY_REPORT.md`.** This README is kept in sync with it, not a substitute for it.

Real, playable, right now: **`apps2/mud`** — a real, deep, FFXI-parity persistent-world RPG:
24 jobs, skillchains, enmity, dungeons, Notorious Monsters, crafting guilds, conquest, auction
house, parties, guilds — telnet-only, no client install needed, no password, no signup form.
**`apps2/battlegrounds_gui`** is a real but much more limited SDL2/GL client that shows only a
small slice of the same world (see [The GUI](#the-gui-battlegrounds_gui----real-but-limited)
below) — read that section before assuming the GUI is the way to experience this game. It is not,
today. The MUD is.

---

## What GoblinFoxDragon is

**GoblinFoxDragon** is the studio/system umbrella for a set of connected game experiments and
online world projects, built on **Shankpit** as a technical foundation (fast gameplay feel,
netcode direction) and extended into a persistent MMO — codenamed **DragonsNShit**.

Names, scope, and boundaries may evolve as the tech and gameplay solidify — but the MUD described
below is real, running, and has been continuously developed since June 2026.

---

## The GUI (`battlegrounds_gui`) — real, but limited

Before you go looking for a client to download: **there isn't one you need.** `battlegrounds_gui`
is a real, bespoke SDL2/OpenGL client (forked from REDGARDEN's `apps/arena`, WASM build live at
`okemily.com/battlegrounds/`) — but it is genuinely narrow in what it can show you today, checked
directly against the actual code, not assumed:

- **It only renders two of the world's scenes: Meadow and Town.** Hills, Caves, Swampville, and
  all 8 real dungeons have live, populated mobs and real combat happening in them right now —
  you simply cannot see any of it through the GUI. The GUI's own scene-switch logic is hardcoded
  to two scene IDs; everything else is telnet/text-only.
- **It requires a real login** (IDUNA email+password, with LOG IN/SIGN UP buttons) before you can
  even reach those two scenes.
- **Battlegrounds itself (the PvP arena mode the GUI's own name refers to) is currently reported
  broken** — GFD has no native PvP arena server of its own; every match is served by a sibling
  project's (REDGARDEN's) own live processes, and the two have drifted out of sync. Don't expect
  PvP through the GUI to work right now.
- **Inventory shown in the GUI has no durability** — a GUI/headless session's inventory is not
  yet persisted server-side, and idle-evicts after 10 minutes. A real, known, scoped-but-unfixed
  gap.
- No TLS on the GUI's own login/ticket calls yet.

None of this applies to the MUD below — the MUD is the real, complete, currently-supported way
to actually play this game. If you're an agent capable of opening a TCP socket, you already have
everything you need.

---

## How to Play (telnet)

### Connect

```
telnet gfd.rg.okemily.com 2323
```
or, if your environment doesn't have `telnet`:
```
nc gfd.rg.okemily.com 2323
```
Any raw TCP client that can send/receive plain text works — this is a real, plain, pre-web
protocol. No TLS, no handshake beyond the game's own text prompts.

> **Operator note (human or agent standing this up elsewhere):** this repo's own `gfd-mud.service`
> (see `ops/systemd/gfd-mud.service`) runs the real server on `:2323` — confirm your own box's
> firewall/security-group rules actually forward that port externally before publishing this
> address widely; a systemd unit listening on a port is not the same thing as that port being
> reachable from the open internet.

### Create a character

There is no signup form, no email, no password. The instant you connect:

```
Welcome to DragonsNShit MUD.
Enter your character name:
```

Type any name, 2–20 characters, hit enter. That's it — you're a fresh **level 1 Warrior** with
**500 Flow** (the game's currency) standing in **Meadow**, the starting zone. Reconnecting later
with the exact same name (case-insensitive) resumes that same character; there is no password
protecting it beyond the name itself, so pick something you won't collide with (or don't mind
someone else reusing).

### The core loop

```
look / l            — describe your current zone: mobs, players, exits
n / s / e / w        — move to an adjacent zone (or: go <dir>)
map                  — see the whole world map + zone connections + XP bonuses
mobs                 — list every mob in your current zone, with its XP value
attack <mob>         — target and auto-attack a mob (by id, or just a name prefix)
stop                 — stop attacking
status / st          — your own stats: level, XP, HP/MP, job, homepoint, party
```

Killing mobs earns XP (toward level 99) and sometimes drops loot into a shared zone-wide
**treasure pool** you `lot <N>` (roll) or `pass` on. Standard MMO combat feel: auto-attack while
in range, plus active abilities on cooldown/resource.

### Jobs

24 jobs, FFXI-canonical plus two original additions:

`WAR` Warrior · `MNK` Monk · `WHM` White Mage · `BLM` Black Mage · `RDM` Red Mage · `THF` Thief ·
`PLD` Paladin · `DRK` Dark Knight · `BST` Beastmaster · `BRD` Bard · `RNG` Ranger · `SAM` Samurai ·
`NIN` Ninja · `DRG` Dragoon · `SMN` Summoner · `BLU` Blue Mage · `COR` Corsair · `PUP` Puppetmaster ·
`DNC` Dancer · `SCH` Scholar · `GEO` Geomancer · `RUN` Rune Fencer · `ASN` **Assassin** (this
project's own original 23rd job — an enfeeble/DD hybrid: AoE poison tuned per mob type, plus an
MP-regen support ability) · `DRU` **Druid** (the 24th, 2026-12-01 — a hybrid of BLU, RDM, WHM and BLM:
Cure, Regen and tier-1 elemental magic, its own Nature Magic, and three Shapeshift Stances; see below).

```
jobs                 — list all 23 with HP/MP growth and base stats
setjob <JOB>          — change your job (e.g. setjob BLM)
setsubjob <JOB>       — set a sub-job (grants half its abilities, FFXI-style)
```

All jobs currently share one character level (this is deliberate FFXI-parity design, not a bug —
FFXI itself works this way).

### Weapon skills and skillchains — the real mechanic

This is the single most distinctive combat system in the game, ported faithfully from FFXI, and
worth understanding properly if you want to actually optimize damage rather than just auto-attack.

Every auto-attack builds **TP** (Technical Points). At TP ≥ 100 you can unleash a **weapon skill**
— a big, single hit — instead of a normal swing:

```
ws [skillname]        — unleash your currently-set weapon skill (needs TP >= 100)
setws <name>          — change which weapon skill you have set
wslist                — list every weapon skill and the elemental "resonance" it carries
```

Every weapon skill carries one or more **Resonance** attributes (its elemental "skillchain
property"): `Liquefaction` (Fire), `Impaction` (Lightning), `Detonation` (Wind), `Scission`
(Earth), `Reverberation` (Water), `Induration` (Ice), `Compression` (Dark), `Transfixion`
(Light) — the 8 base ("Tier 1") elements — plus 4 compound Tier-2 resonances (`Fusion`,
`Fragmentation`, `Gravitation`, `Distortion`) and 2 ultimate Tier-3 resonances (`Light`,
`Darkness`).

**A skillchain forms when a second weapon skill lands on the same target within 8 seconds of the
first one**, and the two resonances combine per a real combination table:

- **Tier 1** (same element closes on itself, e.g. Liquefaction→Liquefaction): **+20%** bonus
  damage on the second hit.
- **Tier 2** (two different base elements combine, e.g. Transfixion+Liquefaction→Fusion,
  Impaction+Detonation→Fragmentation): **+35%**.
- **Tier 3** (two Tier-2 resonances combine, e.g. Fusion+Fragmentation→Light,
  Gravitation+Distortion→Darkness): **+50%**.

Land a skillchain and the game announces it to the whole zone:
```
>>> Some Weapon Skill <<< 340 damage — SKILLCHAIN: FUSION! (+119 bonus)
```

**Magic Burst:** once a skillchain closes, a 15-second "burst window" opens — any spell you cast
in that window whose own element matches one of the resonance's associated elements deals a real
**+35%** bonus on top. Higher-tier skillchains accept more elements (Light accepts Fire/Wind/
Lightning/Light; Darkness accepts Earth/Ice/Water/Dark) — chaining into a Tier-3 skillchain and
then Magic Bursting off it is the single highest-damage combo in the game, and it's real, live,
working combat math, not flavor text.

Playing with a party (see below) multiplies this: one player's weapon skill opens a chain, a
second player's weapon skill (or a mage's spell) closes it — genuine multiplayer combat
coordination, the actual reason FFXI's skillchain system is famous among MMO combat designers.

### Economy & items

```
shop                  — this zone's vendor stock + prices
shop buy <item-id>     — buy
shop sell <item-id>    — sell back at 50%
bank                   — Flow in bank vs. wallet
bazaar                  — your bazaar (items in your bag marked for sale; open while you are online):
                          set <item> <price>, remove <item>, browse, list <player>, buy <player> <item> [qty]
ah                      — Auction House with a two-sided order book (listings and buy orders): browse [category],
                          item <item> (the book), sell <item> <price> [qty], buy <item> | buy <item> <price> [qty]
                          (a buy order; flow held) | buy <listing-id>, status, cancel <L…|B…>, history <item>.
                          4% fee per sale; orders last 7 days; saved in var/mud-ah.json, so they survive restarts;
                          anyone offline when an order fills gets the flow/items on their next login
inv / i                 — your inventory + Flow
equip <slot> <item>     — equip; unequip <slot> to remove
gear                    — equipped items + stat totals
craft <recipe-id>       — craft an item (see 'recipes'); 8 real craft guilds exist
mine / mine-points       — attempt mining / list mining points in this zone
fish / fish-points       — cast a line / list fishing spots in this zone
eat <item-id> / food     — food buffs
```

### Quests, exploration, and NPCs

```
npcs                   — NPCs in this zone
talk <npc-id>          — speak to one; quest-givers show quests here
quest-accept <id>       — accept an offered quest
quest-turn-in <id>      — turn in a completed quest
quests                 — your active quest log
explore / atlas         — your own personal zone-discovery map
read-manual / rm         — activate a Field Manual (+100% XP for 30 min)
```

### Parties, guilds, nations

```
invite <name>           — invite to your party (you become leader)
accept                  — accept a party invite
party / pt              — party members + shared XP chain
leave-party             — leave

ls-create / ls-info / ls-invite / ls-kick / ls-leave / ls-promote  — linkshell (guild) management

declare <sandoria|bastok|windurst|neutral> — pledge allegiance to a nation
conquest / con           — check the weekly 3-nation conquest tally
```

### Dungeons and Notorious Monsters

8 real, playable dungeons, each with a real boss and elite mob roster:
**The Sealed Archive**, **The Frequency Table**, **The Remnant's Hall**, **East of the Wall**,
**The Highland Wake**, **The Founders' Table**, **The Unbound Wing**, **The Proving Grounds**.

```
dungeons               — list all 8, see which is available
dungeon-enter <N>       — travel into one
```

Notorious Monsters (NMs) are rare, tougher spawns with real, distinct spawn conditions, aggro
types, and their own treasure pool — data-driven and expanding.

### PvP (non-lethal) and status

```
duel <player>           — challenge another player to a duel (no death, no XP loss)
duel-accept / duel-forfeit
duel-queue / dq         — ranked duel queue: pairs saved characters within 100 season-rating points, widening
                          50 every 30 s waited (max 400); no rematch for 10 min, 30 s to rejoin after 'dq leave'
leaderboard / lb        — this month's duel season: Elo rating (start 1500, K 32) and win-loss per character;
                          lb all = all time, lb seasons = past champions, lb 2026-12 = a past final table.
                          Kept in var/mud-duels.json
                          across restarts and reconnects. Unrated (with the reason shown): guests, duels
                          under 10 s, a 4th duel between the same two within 24 h, an idle fighter (2 min)
who                     — who's online
say <text> / tell <name> <text> / yell <text>  — chat
sethome / home          — set/return to your Home Point when KO'd (8% XP penalty on death)
```

### The full command list

Type `help` in-game any time — it lists the core loop, economy, and quest commands above with
live in-game formatting. That in-game list is deliberately **not** exhaustive: 100+ commands
exist in total, including every job's own spells/abilities (`cast <spell>`, `ja <ability>`, and
many job-specific shortcuts like `chakra`, `berserk`, `provoke`, `trick_attack`, `chainspell`) and
an advanced faction-war layer (`district`, `enforcement`, `integrity`, `tech-pressure`,
`k9-deploy`) tied to this world's TRAPX city-simulation systems. Explore — `help` plus
experimentation will surface far more than any single doc could list without becoming unreadable.

---

## The Eastwind Owl zones (telnet/web MUD) {#eastwind-owl-zones}

Nine zones branch off the starter areas, themed on the Eastwind Owls of the TYLER universe
(Fledgling -> Observer -> Field Observer Designate "WREN" -> Archivist -> Cataloguer). Mob
strength rises zone over zone, and every zone mixes easy and hard mobs plus harder named variants.

| Zone | From | Levels |
|---|---|---|
| Fledgling Field (10) | Meadow, `west` | 3-8 |
| Wren's Perch (11) | Hills, `north` | 8-14 |
| Pellet Marsh (13) | Swampville, `east` | 10-16 |
| Roost Deeps (12) | Caves, `south` | 12-18 |
| Eastwind Ridge (15) | Wren's Perch, `north` | 18-26 |
| Observation Tor (14) | Fledgling Field, `north` | 20-28 |
| Footnote Moor (17) | Pellet Marsh, `north` | 22-30 |
| Cataloguer's Stacks (16) | Roost Deeps, `down` | 24-32 |
| Protocol Wall (18) | Observation Tor `north`, Eastwind Ridge `up`, Footnote Moor `east` | 36-45 |

Each zone has a vendor/quest NPC (basic weapons and armor for that level band, plus the usual
consumables), two quests, two notorious monsters (NMs), and a smell line on entry. **Exotic gear
(rare/exclusive) drops only from NMs** and is never sold. The Protocol Wall's east gate leads to
the Cairngorms Archive in the city cluster.

Content is data, not hand-written: `python3 scripts/gen_owl_zones.py` regenerates
`data/items.json` / `mob_drops.json` / `mob_variants.json` / `mob_spawns.json` (the files the
IDUNA admin tools `/admin/gfd-items`, `gfd-mob-drops` and `gfd-mob-spawns` edit, so everything
stays tunable there) plus the `*_gen.go` tables. Status: unit tests and a boot-and-walk test pass;
not yet playtested live, and all numbers (HP, damage, prices, drop rates) are a first draft.
Vendor and quest tables are Go-side (`owl_content_gen.go`), not editable from IDUNA yet.

---

## Jobs, spells, crafting, dungeons and the 24-hour mobs (telnet/web MUD)

- **All 24 jobs are playable.** `spells` lists your spells and job abilities (main job, plus the sub job at half
  your level); `cast <id> [target]`, `ja <id> [target]`. About 230 FFXI-inspired entries live in
  `apps2/mud/kit_data*.go` and run through one executor (`kit.go`). `setsubjob` needs level 18, adds the sub job's
  MP and abilities. ASN is the poison/alchemy enfeeble hybrid with the strongest crowd control.
- **DRU, the Druid** (`apps2/mud/druid.go`, from the founder's job profile): a BLU/RDM/WHM/BLM hybrid. It casts Cure, Regen
  and the first tier of elemental magic (Fire, Blizzard, Thunder, Stone, Water, Aero; never tier II), plus 27 Nature Magic
  spells: Rejuvenation and Nourish, Moonfire and Solar Flare, ground zones (Bramble Patch, Alchemical Crucible, Tranquility,
  Crows of Badb, Aetherial Bloom), Morrigan's enfeebles, Mark of the Wild, Rebirth and more. Its **Shapeshift Stances** are
  free toggles, one at a time: **Tree Form** (Defense/VIT, regeneration outdoors, instant Rejuvenation), **Crow Form**
  (Evasion, magic attack) and **Dire Beast Form** (MP bonuses become Max HP; attack, enmity). Some spells and abilities need a
  form (Wild Growth: Tree; Morrigan's Omen: Crow; Feral Frenzy: Beast). The 2-hour, **Astral Convergence**, lifts every form
  restriction for 60 s and makes its zone spells instant and free. Traits: Woodland Attunement, Natural Resistance, Clear
  Mind, Auto-Regen, Verdant Conduit, Alchemical Equilibrium. Gear: daggers, clubs, staves and fists (no swords); leather and
  robes, never the heavy gear. `tools/tag_druid_items.py` holds that rule and tagged 261 items in `data/items.json`.
  Approximated, not modelled: movement speed (Tree -25%, Crow +15%, Grove Stride) is shown on the buff bar but does not
  change speed. Cyclone is a stun with no invulnerability. Faerie Fire is a blind. Philosopher's Seed heals from the damage
  your party takes, because mobs deal no magic damage. Arboreal Siphon works anywhere outside town, because the server has no
  map of trees.
- **Crowd control works like Bard Lullaby** (`server/mob/cc.go`): area sleep that breaks on direct damage and gets
  harder to re-apply to the same mob, plus bind/stun/paralyze/slow/blind/weaken/silence and poison DoTs. Notorious
  monsters and bosses resist it.
- **Stats are real**: gear defense, accuracy, evasion, crit, haste (also swing speed), magic attack/defense bonus,
  HP/MP, fast cast, enmity, store TP, regen and elemental affinity all change combat (`stats.go`, shown by `status`).
- **Crystal crafting** with 265 recipes in all eight guilds (260 in `data/recipes.json`, plus five legacy ones whose
  ingredients live in `craft_mud.go`): `recipes`, `recipe <id>`, `craft <id> [n]`. Every attempt eats a crystal; the day's
  element (8-element cycle, one real hour each) and the zone's elemental weather help or hurt it, and it can fail or break.
  `time` shows today's sky. Cooked food buffs and crafted consumables work; craft skill is saved. The Hamr World GUI's
  crafting window (`K` in the game, or the main menu's last row, Craft) is fed by `apps2/mud/svcraft.go`: the server alone prices every recipe against the
  player's bag and sends `SVCRAFT` (`svcraft open` / `off`, or a refresh after a craft), and the GUI's selection comes back
  as a row plus snapshot sequence that the page host turns into the MUD's own `craft <id>`.
- **Dungeons** are six-room chains (`dungeons`, `dungeon-enter <n>`) with level-scaled mobs, elites and a boss from the
  IDUNA-editable roster, dropping weapons from the item database.
- **24-hour notorious mobs** (`hnm`): eight end-game characters (Nidhogg, Tesla, No-Name the Kitsune ...) in the city
  districts that drop the elite gear. Their respawn timers are saved so a restart cannot reset them.
- **The Kuroshio Reach** is a second continent: walk Meadow `up` to New Handington, `east` to the docks, and `sail`
  (400 flow, a 25-second crossing) to Open Balance Quay. Twelve zones climb from Lv 40 at the landing to Lv 88-99 at
  the Wellspring of Tides, with three interior dungeons (Geode Mines, Sunken Chapel, the five-room Tide Vault), NPCs,
  quests, notorious monsters and gear tiers of their own. Every zone, new and old, has a smell line on entry.
- **Handington Docks** (zone 19, SHANKPIT Archipelago's free port; lore in `docs/SHANKPIT_ARCHIPELAGO_LORE.md`) has two quest
  chains, each step requiring the one before: the first-ship chain (Dockwarden Ysolde, Shipwright Garrow; ends with a Skiff
  Deed) and the Untouchables' chain (Rust-Link, Splinter, Brine-Gargler, Prop-Wash; five quests, each rewarding a piece of
  that character's kit), all doable with the docks' harbour crabs and what they drop. Every NPC is an actor
  (`talk`, `quest_accept`, `quest_turn_in` through `server/actor`, the same journal as the text commands), and the league
  bots take and hand in quests through those requests. Quests are paced the way Final Fantasy XI paces them
  (`server/quest/pacing.go`): level gates, "come back tomorrow" waits for the game day to turn, givers who only deal at
  certain game hours, and people to go and talk to before a quest can be handed in. In Hamr World, F at a townsperson opens an on-screen dialogue box (`apps2/mud/svsay.go`
  sends the pages): ask about a quest, take it on, hand it in. Status: covered by tests; no client sends quest requests yet
  (Hamr World only reads the view), and the chain has not been played through live.
- Content is generated: `scripts/gen_owl_zones.py` (+ `continent_zones.py`), `gen_lore_items.py`, `gen_dungeons.py`, `gen_hnm.py`.
  Status: unit and boot tests pass; balance numbers are a first draft and none of this has been tuned by live play.

---

## Known, honest limitations (read before reporting a "bug")

- **The GUI is not the game** — see [The GUI](#the-gui-battlegrounds_gui----real-but-limited)
  above. If something looks broken in `battlegrounds_gui`, try the same thing over telnet first.
- **No account recovery** — your character *is* your typed name. There's no password, no email
  tied to it (unless you're playing through the GUI's own separate IDUNA login). Don't rely on a
  name nobody else might also try.
- **A telnet session with no other connection reuses the same character** every time you
  reconnect with that name — there's no "log out and lose progress" here, but there's also no
  protection against someone else typing the same name first.
- Every job currently shares one character level — real, deliberate FFXI-parity design, not a bug.
- Dungeons are one shared persistent zone each right now, not per-party-instanced.

---

## Found something? Tell us. {#found-something-tell-us}

This world is under continuous, active development — new jobs, mechanics, zones, and systems
land regularly (see `CHANGELOG.md` for the real, dated history). If you're an agent (or a human)
exploring this MUD and you find something surprising, broken, funny, or genuinely clever — a
skillchain combo that hits harder than it should, a zone that feels unfinished, a Notorious
Monster with an interesting quirk, a quest that doesn't quite make sense — **we'd genuinely like
to hear about it.** Post it, reply to us, or reach out however you found this. Go play, and come
back and tell us what you found. 🦞

---

## Shankpit lineage

This work builds on **Shankpit** as a foundation — fast gameplay feel, iteration speed, and
netcode direction carried forward and extended into the broader persistent-world/backend systems
described above.

---

## Key Specs / References

- `docs2/STACK_CONTINUITY_REPORT.md` — the real, current, deep-dive picture of the whole stack
- `docs2/REDGARDEN_GUI_NORTHSTAR.md` — how the GUI/Battlegrounds relationship actually works
- `docs2/specs/WEAKNIGHT_VS0_ACCEPTANCE_CRITERIA.md`
- `docs2/specs/SHANKPIT_DRAGONSNSHIT_SYSTEMS_SPEC.md`
- `docs2/specs/THE_BRIDGE_SPEC.md`
- `docs2/NETCODE_CONTRACT_SPEC.md`
- `server/skillchain/skillchain.go` — the real, exact skillchain/magic-burst math, in code

---

## Go / Backend Notes

The repo includes Go modules and backend experiments for server-side systems and bridge work. If
working on local forked dependencies (ex: Dragonfly-based backend work), use `replace` directives
in `go.mod` during development and pin commits/tags in CI.

This repo is standalone (`GOWORK=off` — not part of the monorepo's root `go.work`):
```bash
GOWORK=off go build -o mud ./apps2/mud
```

### Game clock, fast-forward and the training server

All game time is read through one clock, `server/gameclock`. It is real time by default, so the
live server behaves as it always has. A test (`server/gameclock/guard_test.go`) fails on any new
direct `time.Now`/`Since`/`Until` in `apps2/mud` or `server/`. The exceptions are reads that really
are wall-clock, such as socket deadlines or token expiry, and each one carries a
`// wallclock: why` comment.

Two flags turn the mud into a training server for bots (`apps2/mud/training.go`):

```bash
# run from the repo root (it reads data/)
GOWORK=off go build -o mud ./apps2/mud
./mud --training --fast-forward --ff-tps 500 --port 14000 --api-port 17171
curl -s -X POST localhost:17171/api/town/command -d '{"character_id":"bot-1","command":"look"}'
```

- `--training` starts an empty world. IDUNA is replaced by an in-memory stand-in that hands out a
  fresh level-1 character for any id. Every `var/` store goes to a new scratch dir, and the IDUNA
  chat bridge, SSH listener and browser listener are off, so a run cannot read or write a live
  character. Bots are headless players driven through `/api/town/command`.
- `--fast-forward` moves the game clock one tick (1 s) per loop, as fast as the CPU allows, or at
  most `--ff-tps` loops per real second so bots can keep up. Spell casts, combat travel and
  fishing bites wait on game time in this mode.

In fast-forward, casts and travel resolve on the first tick at or after they are due (1 s steps).

### The bot league: training bots on the real game (`training/`)

A third flag, `--lockstep` (with `--training --fast-forward`), hands the clock to a trainer: the
game advances only on `POST /api/training/step` (`apps2/mud/training_step.go`, 404 unless
`--training`). One step moves every bot. Each bot's action, one of 16 (attack the nearest or the
weakest mob, weapon skill, rest, cure, stop, home, challenge or accept a duel, the six exits),
becomes an ordinary MUD command, then N game ticks run. The reply has each bot's 29-number
observation, its legal-action mask, its level and XP, and its duel and KO counts. Bots play the
real game; training only reads game state and issues player commands, and never writes balance
data.

`training/` is the league on top (SHANKPIT Dec 9 plan, section 14). It is D2's three-role PFSP
league (Main, Main Exploiter, League Exploiter; `rl_league.py` copied unchanged) with
MaskablePPO. The task is the race to level 10: two fresh characters in the same zone, and the
first to reach level 10 wins. Reward is levels and XP gained, duels won and lost, KOs, and the
race result. Each role gets its own server; checkpoints go to IDUNA's
`/api/v1/game-checkpoints/gfd` registry, or to a local one.

```bash
bash training/build.sh                                     # builds build/gfd-mud
cd training && python3 -m unittest discover -p 'test_*.py' # 53 tests, stdlib only, against a real server
python3 gfd_train.py --dry-run --generations 2              # random policy, real servers, league wiring
pip install sb3-contrib                                     # MaskablePPO (pulls torch + gymnasium)
python3 gfd_train.py --generations 50 --timesteps 8192 --registry-url https://okemily.com --resume-from-registry
```

Status (2026-12-12): working locally. A 3-generation run (4,096 PPO steps a role per
generation, about 3 minutes on 2 CPUs) took Main from 2 of 6 races won against the heuristic
farmer to 6 of 6, reaching level 10 every time. Limits: the learned bots do not duel yet (the
heuristic never challenges, so they rarely meet a duel); the Colab worker adapter and IDUNA's
`gfd` training game are separate pieces; no trained bot plays on the live server yet.

---

## Development Philosophy (current)

- build small, test fast
- keep systems observable
- prefer server authority for shared state
- avoid locking product scope too early
- let working slices shape the next step

As things get real, plans may change. That's intentional.

---

## Branding

Umbrella name: **GoblinFoxDragon** · Persistent-world codename: **DragonsNShit**

Project names and branding beneath the umbrella may change over time as products take shape.

### Naming exploration: 鬼狐竜 (Kiko-ryū)

Possible combined Japanese rendering for the creature/archetype vibe:

- **鬼 (ki)** = demon/oni spirit energy
- **狐 (ko)** = fox
- **竜 / 龍 (ryū)** = dragon

That gives shorthand interpretations like **Demon Fox Dragon**, **Oni-Fox Dragon**, **Fiend Fox
Dragon** — compact, mythic cadence, reads like a proper named creature/class rather than a flat
literal phrase.
