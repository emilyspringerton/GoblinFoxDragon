# GFD continuing development log

Started 2026-11-28 at the founder's request: *"start a GFD continuing development log so you can note the things that are undone as
i give new direction."* This is the running list. **Newest first. Every new direction gets an entry; every entry says what is DONE
and what is still UNDONE, so the next session starts from here rather than from memory.** Commit and push after every edit (ephemeral box).

Conventions: `[x]` done and verified (commit named), `[ ]` undone, `[~]` partly done (say which part). Code lives in GoblinFoxDragon
(server, Go), SHANKPIT (client, C/SDL2), PARENA (language + the shared WORLDMAP contract), BURROW (PARENA -> Go/C compiler).
The founder-level backlog is EMILY/BACKLOG.md; this log is the GFD-specific working memory.

## Architecture in one paragraph

GFD is the **server**, SHANKPIT is the **client**, GFD is a top-level SHANKPIT menu item, and the Android build ships as its own app,
**DragonsNShit**, through the Netkit app. Shared rules and the shared map format live in PARENA (`stdlib/worldmap`: CONTRACT.md,
wm_rules.prn); BURROW compiles them to Go for the server (`apps2/mud/internal/burrowgen`) and to C for the client
(`SHANKPIT/packages/common/wm_rules_gen.h`). `make test-worldmap` (PARENA) proves both targets agree.

---

## OPEN ITEMS (all undone work, one list; the dated entries below have the detail. Update this block whenever something is finished or added)

**Blocked on a box with SDL2 dev headers** (this box has none; apps/lobby cannot be built or looked at here)
- [ ] Lobby: `--level maps/gfd_city.wmap` smoke run; draw crystal rings + "G: <prompt>"; read G; run `crystal_widgets_tick`.
- [ ] Mesh override native draw: scale the picked LOD to the box, normal-map shading (packages/render/material_shaders.h), `mesh_lod_pick` by distance.

**Telecrystals** (SURVIVAL plays them offline now: see entry (4))
- [ ] GFD server endpoint for a cast request: validate against server/telecrystal's registry, charge the cost, return destination + spawner.
- [ ] Client sends the request and hops scene on the server's OK.
- [ ] Widget packet for networked play (crystals, like all widgets, are single-player-authority in the lobby today).
- [ ] IDUNA widget store + NOCK editor panel for the crystal fields (check IDUNA's edu_widgets schema/validators accept machine_type 9 and the new keys).
- [ ] Mines (scene 2) and docks (scene 3) maps + registry rows, so crystals have somewhere to land in the SHANKPIT client.
- [ ] Decide: crystals in widget JSON only, or also registry-synced server data (proposed: widget JSON is map-side authoring; registry stays authority; a test pins them).
- [ ] Decide: should `cast-teleport` and `dungeon-enter` also be blocked from combat (only `travel <crystal>` is gated today)?

**Mesh override (glTF only)**
- [ ] Asset registry + upload in IDUNA: store .smsh + normal-map TGA (content-addressed, size-capped), serve read-only, run the bake on upload (call mesh_bake or port it to Go); client fetch + cache like held_model.h.
- [ ] NOCK UI: upload a glTF, preview LODs and the normal map, assign to a cube, lod_bias control.
- [ ] v0 limits to lift: node transforms ignored; one merged mesh; float attributes only; no embedded textures; object-space normal map (a rotating prop needs the normal rotated in the shader; tangent-space bake later); TGA output (PNG later).

**Town / maps**
- [ ] Reconcile the two GFD towns in SHANKPIT: SHANKPIT's own docs/GFD_UNIFICATION.md + scripts/import_gfd_levels.py (Town from town_map.c -> var/maps/gfd_town.json) vs my port of physics.h's map_geo_city_base (maps/gfd_city.wmap). Pick one canonical, or keep both as named scenes.
- [ ] New Handington (26 buildings, data/maps/town.wmap) as its own SHANKPIT scene.

**Contract / PARENA / BURROW**
- [ ] BURROW cannot yet emit: struct construction, (Vec Struct), match on a user defenum, non-I32 loop bindings. Needed before more GFD rules move to PARENA.
- [ ] Move more GFD rules into PARENA mods (combat formula, stats, drops), each with a C/Go parity test.
- [ ] PARENA CHANGELOG entries for worldmap landed under the 2026-11-26 heading, not today's; tidy.
- [ ] CI for the drift test: apps/mud/internal/burrowgen's wm_rules drift check skips without a `burrow` binary and a sibling PARENA checkout, so CI never runs it.

**Delivery**
- [ ] GFD as a top-level SHANKPIT menu item (wss://wotan.okemily.com/GFD/ws, IDUNA sign-in; server authoritative).
- [ ] DragonsNShit: the same client as its own app through the Netkit Android app, delivered by the GFD repo CI.

**Crafting / lineage** (entry (6))
- [ ] Record the remaining material paths in the ledger (consumable use, trade, mog house, equip); GM grant command through ISSUE; ledger compaction.
- [ ] Try the starter tier live: rabbit/worm/skeleton kills -> Rabbit-Hide set and Bone-Chip Knife, `provenance` after.

**Infra / hygiene**
- [ ] PRRJECT_FATBABY deploy.yml still dead GCP; deploy receivers have no CI tests; no alert when a deploy goes red.
- [ ] Unrelated red workflows: IDUNA "IDUNA Construct", GFD "Factory" (serverctl.c `kill` implicit declaration).
- [ ] shankpit-460 and DEADWEIGHT_2 clones are not in the monorepo README/bootstrap.
- [ ] Security: ~/github (plaintext token) and ~/var-20261128T021420Z-1-001.zip (plaintext secrets) are still on the box; revoke/delete.

---

## 2026-11-28 (6) -- XP haircut, crafting progression, VS13 material lineage

Direction: *"reduce all xp from mobs ... multiply by .618 and then multiply by .618 AGAIN"*, *"ADD SOME BASIC DROPS AND CRAFTABLE ITEMS I NEED PROGRESSION ALL I HAVE IS A SWORD
THERE ARE RARE DROPS THAT MIGHT NOT BE RIGGED UP"*, plus the VS13 Source Material Lineage spec ("no artifact exists without origin").
- [x] **XP x0.382** (6f5266a): `mobXP` in resolveKill, HNMs included, before party split and mod bonuses.
- [x] **Progression audit**: 70 mob drops fed no recipe, including every first-zone drop and every legacy NM drop. (The uploaded gfd zip was two 0-byte
  files from an unfinished GCS upload; nothing to restore from it.)
- [x] **Starter tier** (65fcd21, scripts/gen_lore_items.py `starter_and_rare`): worm sinew -> Sinew Thread; rabbit hide -> Cured Rabbit Hide -> Rabbit-Hide Cap/Mitts/Jerkin;
  bone chip -> Bone-Chip Knife/Hatchet; Sinew Shortbow; Whisker Earring; Pellet Charm; Bat-Wing Cape; Vole-Fur Boots. Lv 2-7, difficulty 1-8, crystals all drop in zones 0-3.
- [x] **Rare drops rigged**: Wyrmund -> Wyrmund's Carapace, King-Sinew Bow; Lady Sanguine -> Sanguine Fang, Sanguine Choker; HQ crystals crack into 5;
  Sunderworm brood -> Sunderworm Plate, Brood-Shell Helm, Sunderworm Core Ring; Owl Token (every Eastwind/Kuroshio NM) -> Owl-Token Signet (3), Parliament Mantle (5).
  Legacy ids kept (renaming would orphan IDUNA stock: SetInventory is an upsert); the brood's two drops got display names.
- [x] **VS13 lineage** (eec0908 server/lineage, 475c100 wiring). Done-definition status:
  - [x] every material has an origin class: HARVEST, DROP, CRAFT, VENDOR, REWARD, TRANSFER, ISSUE (UNTRACKED only ever appears as a parent, never a source)
  - [x] harvests (mine, fish) and drops (solo, treasure pool, steal, crisis shard) emit MaterialCreated with emitter + zone
  - [x] crafting consumes real lots oldest-first (crystal included); the result's parents are those exact slices; fail/break losses are recorded
  - [x] no spontaneous creation: CRAFT/TRANSFER without inputs and UNTRACKED as a source are refused
  - [x] lineage queries: `provenance`, `provenance <item>`, `provenance lot <id>` (full tree), `provenance issues`
  - [x] projection rebuild safe: var/material-ledger.jsonl is the truth, replayed at boot; tests replay and compare
  - [~] governance issues audited: the ISSUE class and its listing exist, but there is no GM grant command yet to route through it
- [ ] Not recorded yet (shows as untracked/phantom and is settled, never invented): consumable use, trades other than bazaar/AH, mog house is counted as held
  but not evented, equip/unequip not evented, IDUNA inventory sync knows nothing about lots (a reconnect keeps lots because they're keyed by name).
- [ ] Pre-ledger stock is UNTRACKED forever (no migration event; an ISSUE "migration" pass could adopt it if wanted).
- [ ] Ledger file grows without bound; no snapshot/compaction yet. Owner key is the character name.
- [ ] Not tried in the live game: Go tests only (drop -> craft -> trace end to end through openLootPool and cmdCraft).

## 2026-11-28 (5) -- SURVIVAL wired to the server; REDGARDEN camera and click to move

Direction: *"wire it up to the server, i should have full command capabilities via the chat log"*, then *"bring in the REDGARDEN OG DNA ... click to move
... mouse wheel should zoom out ... disabled for abilities with a right click (sniper) ... camera adjustable like GFD OG (C)"*.
- [x] **Server round trip** (GFD 1a1d511 `apps2/mud/svtravel.go`; PARENA mailbox; SHANKPIT bundle 3554e11). `svtravel <id> <x> <z> <fight>` -> `SVTRAVEL OK|FIZZLE|NO`.
  The server owns existence, ring (+1.5 slack), 250 ms guard, Flow cost (charged on a jump only), destination, and the combat gate (742 ms + d20 via burrowgen).
  `data/maps/survival_city.wmap` is a copy of PARENA's, drift-tested. Trust boundary: position and fight flag are client-reported (documented in svtravel.go).
- [x] **Chat log = full commands.** SURVIVAL's Chat button: every line goes unchanged to the live GFD connection (signed in over wss, auto-resumed, or the guest session
  the GFD tab opened); the MUD's lines come back. Not connected = the log says so; casts fall back to the offline wood rules.
- [x] **Camera** (PARENA, sv_camera.prn over stdlib/camera): wheel zoom, third person, click to move (left click on ground), WASD/arrive/stuck cancel, sniper disables it, right-drag orbit,
  fire turns to the nearest zombie. 17 headless checks.
- [ ] Not exercised against the live server end to end (no SSO token on this box): the Go side and the wasm mailbox are tested separately; the host JS is syntax-checked and bundle-verified only.
- [x] Click a zombie = attack target; crosshair hidden in third person; touch Zoom -/+ buttons (PARENA, SHANKPIT bundle).
- [ ] Not done: no follow-style/recenter options (camera_follow_mod not linked); no pinch gesture.
- [ ] The SURVIVAL chat panel is not yet shown in the Android app (rebuild the APK from SHANKPIT/android-netkit to pick up apps/netkit).

## 2026-11-28 (4) -- SURVIVAL is DragonsNShit: the value lands in the SHANKPHONE

Direction: *"SURVIVAL is now the code name for DragonsNShit ... deliver the value there ... integrate it with GFD via the REDGARDEN SHANKPIT GFD
unification plan ... deliver the value we have just built into the survival mode of the shank phone."* SURVIVAL = the SHANKPHONE's Survival button
(`survival.wasm`, PARENA `stdlib/shankpit_survival/` on the shankpit-460 engine: waves, zombies, guns, chests, trees/wood, barricades). It is the
shipping client, so this is where the contract has to be *played*, not just parsed.
- [x] **Telecrystals in SURVIVAL** (PARENA 25b5845). `survival_city.wmap` (WORLDMAP v1, 4 crystals: two plaza hubs, two free returns) ->
  `tools/sv_wmap_gen.py` -> `sv_crystal_data.prn`; `sv_crystal.prn` is the mod. All rules are `stdlib/worldmap/wm_rules.prn`, the file the GFD server
  compiles to Go: ring, jump at COMMIT (not total), 1.5 slack interrupt, 250 ms re-cast guard, and **GFD's travel-from-combat gate** (fight = a living
  zombie within 45; +742 ms, d20 <= 4 fizzles, nothing charged). Cost is wood, charged at commit. 55 headless checks (was 40) incl. both d20 outcomes.
- [x] **Teleport touch button** (PARENA d75c3a8, `nk_garage` button 8 = G) and the regenerated bundle in SHANKPIT `apps/netkit` (a8bdb49; verify-web-bundle passes).
- [x] **One contract, two readers**: GFD's Go `wmap.Parse`/`Validate` accept PARENA's `survival_city.wmap` (`TestSurvivalCityWmapParsesAsWorldmap`).
- [x] Toolchain on this box: LLVM 18 (apt debs unpacked to `~/.local/opt/llvm-toolchain`, no root) + node 24 (`~/.local/opt/node`) -- the PARENA wasm builds work here now.
- [ ] **No GFD server round trip.** The wasm imports nothing, so a cast cannot ask the registry; the host (nk-host) would carry it. Until then SURVIVAL's
  crystals are offline, wood-priced, and trust the client.
- [ ] Mesh skins are not in SURVIVAL (software rasteriser; the `.smsh` LODs + object-space normal map from SHANKPIT's pipeline have no wasm consumer).
- [ ] The GFD town (`city.wmap`, 54 boxes) is not a SURVIVAL map: SURVIVAL still builds sv_city. A `box`-reading generator would let it host any `.wmap`.
- [ ] GFD job stats (`stats_bridge.prn`) are not applied to the SURVIVAL hero.
- [ ] The C client's SURVIVAL (`apps/lobby --survival`) has no crystals (needs SDL2 to build; the widget crystals exist, the lobby wiring is the blocked item above).
- [ ] The Android app still ships as SHANKPHONE; the separate **DragonsNShit** app (own package id) is not built.

## 2026-11-28 (3) -- NOCK widgets, telecrystals as widgets, mesh override with normal-map baking and LOD

Direction: *"where are we at with the shankpit NOCK widget system, can we actually use shankpit nock maps to implement the telecrystals in
the widget system? ... can we have the widget system implement the ability to override the mesh of a cube with the normal map baking and
LOD? we should be able to add meshes and normal maps via NOCK tools."*

Where the widget system actually is (read from SHANKPIT docs/WIDGET_AFFORDANCES.md and packages/simulation/widget_circuit.h, not guessed):
- **Built and running:** a circuit of five kinds (LEVER, PLATE, DELAY, TRANSISTOR, MOTOR), power 0..15, evaluated once per tick, F to use,
  a panel for setpoints, EduVM registers mirrored both ways, wired in apps/lobby for every custom level. Level JSON key `edu_widgets`.
- **A widget moves a BOX.** A MOTOR raises/lowers an authored box (`box_index`). Nothing in the circuit teleports, casts, charges, or
  changes zone. A "portal" machine type is a label for a box mover.
- **The only portal-like thing in a NOCK map is `LevelExit`** (x,y,z,radius,target_spawner_id): walking into it advances to the level's single
  `next_level_id`. No per-exit destination, no cast time, no ring/G prompt, no cost.
- **No mesh, no normal map, no LOD anywhere in the level format.** Geometry is Box{x,y,z,w,h,d}. NOCK's glTF importer collapses each mesh object
  into ONE box (held_model.h uses that for the hammer). Materials are name + shader_name + specular + shininess + friction + density; there is no
  texture/normal-map field. Mesh editing beyond boxes is scoped but not started (SHANKPIT docs2/MESH_EDITING_NORTHSTAR.md, Phase 2+).
- **Not built, named in that doc:** no lever/terminal mesh, no visual wiring tool in the editor, no networked widget packet (the circuit is
  single-player authority in the lobby; a server match has no widget packet).

Answers:
- Telecrystals as widgets: **yes, and it is the right home for them**, but it is new work, not a config. A TELECRYSTAL widget kind needs the
  fields the wire format lacks (dest zone/level, dest spawner id, cost, cast total/commit ms, prompt) plus a host that runs the cast state
  machine. That state machine already exists: SHANKPIT packages/common/telecrystal.h (tc_tick over the shared rules). It composes with the
  circuit (a PLATE/TRANSISTOR can gate a crystal; a crystal can power a node). The server must stay authoritative for cost and destination.
- Mesh override with normal-map bake + LOD: **not possible today; it is a real feature with five parts** (below). Doable in slices; the
  collision box stays the authority and the mesh is a visual skin, which sidesteps MESH_EDITING Phase 2's hard problem (convex mesh collision).

- [x] Dev log started (this file) (d22603d). Status of the widget system established from source (above).
- Founder follow-up, same day: *"gltf for now is fine dooo it"* -> built both, glTF only.
- [x] **TELECRYSTAL widget kind (machine_type 9)**: LevelEduWidget fields (dest_zone, dest_spawner, cost, cast_total_ms, cast_commit_ms, prompt), parse + save + clamps;
      packages/simulation/crystal_widgets.h runs them over the shared cast rules; a .wmap crystal arrives as a widget too; circuit ignores kind 9, lobby skips it in
      the EduVM bind. `make test-crystal-widgets`. SHANKPIT e9a8285.
- [ ] Crystal: draw the ring + "G: <prompt>" and read G in apps/lobby (**needs SDL2 dev headers to build**); send the cast request to the GFD server and hop on its OK.
- [ ] Crystal: the server side of that request (validate against server/telecrystal's registry, charge the cost, return the destination + spawner).
- [ ] Crystal: IDUNA widget store/NOCK editor panel for the new fields (IDUNA Wall got mesh fields; edu_widgets fields not yet checked against its schema/validators).
- [ ] Widget packet for networked play (a crystal only works in the local lobby until then).
- [x] **Mesh override, glTF only, parts 1-4 of 5**: (a) schema: LevelBox mesh / normal_map / lod_bias (ids validated, saved, subtract never carves a skinned box) SHANKPIT 058541e;
      (c) the baker: packages/world/mesh_asset.h -- glTF 2.0 .glb/.gltf (embedded base64) loader, 3-level LOD chain by vertex clustering, object-space normal-map bake in the
      mesh's own UVs (one map shades every LOD), .smsh runtime asset, `tools/mesh_bake` CLI (`make mesh-bake`), `make test-mesh-asset` (ASan/UBSan clean), run on a real .glb torus;
      IDUNA Wall carries the fields (validated, kept through widget flattening) IDUNA d0b420c. SHANKPIT 1b49b22.
- [ ] Mesh: **native draw** -- scale the picked LOD to the box, normal-map shading in packages/render/material_shaders.h, LOD by mesh_lod_pick. (Needs SDL2/GL to build and look at.)
- [ ] Mesh: **asset registry + upload** -- IDUNA endpoints to store the .smsh + normal-map TGA (content-addressed, size-capped), serve them read-only to clients, and run the bake on upload
      (call mesh_bake or port to Go); client fetch + cache like held_model.h does for MODEL_*.
- [ ] Mesh: **NOCK UI** -- upload a glTF, preview LODs and the normal map, assign to a cube, lod_bias slider.
- [ ] Mesh v0 limits to lift later: node transforms ignored, one merged mesh, float attributes only, no embedded textures, no tangent-space bake (object-space map; a rotating
      prop needs the normal rotated by the box rotation -- do this in the shader), PNG output (TGA today).
- [ ] Decide: do crystals live in the widget JSON only, or also in the registry-synced server data? (Proposed: widget JSON is the map-side authoring; the registry stays the
      authority and a test pins them, as city.wmap's does.)

## 2026-11-28 (2) -- the town and telecrystals in SHANKPIT

Direction: *"look at the legacy SHANKPIT style scenes in GFD repo ... there is actually a town already with geometry that we can copy ... port it to
the new system ... use the telecrystal system in GFD SHANKPIT too."*

- [x] Found it: packages/common/physics.h map_geo_city_base (SCENE_CITY, 54 boxes), not New Handington. Ported as data/maps/city.wmap (GFD 5b6aabc)
      and SHANKPIT maps/gfd_city.wmap; .wmap reader packages/world/wmap_level.h, `make test-wmap` (SHANKPIT ddddb05).
- [x] Telecrystal cast as a pure state machine over the shared rules: SHANKPIT packages/common/telecrystal.h, `make test-telecrystal` (462b153).
- [ ] Wire into apps/lobby: `--level maps/gfd_city.wmap` smoke run, ring drawing, G prompt, tc_tick, hop scene on server OK. **Blocked on a box with
      SDL2 dev headers** (this one has none; lobby cannot be built here).
- [ ] Mines (scene 2) and docks (scene 3) maps + registry rows so the crystals have somewhere to land in the client.
- [ ] New Handington (26 buildings, data/maps/town.wmap) as its own scene.
- [~] NOTE: SHANKPIT already had docs/GFD_UNIFICATION.md and scripts/import_gfd_levels.py (Town from town_map.c -> var/maps/gfd_town.json, procedural
      dungeons, stats bridge). I did not read it before porting physics.h's city; the two imports overlap (two different "Towns"). Reconcile: decide which
      is the canonical GFD town in SHANKPIT, or keep both as named scenes.

## 2026-11-28 (1) -- one contract, BURROW emits Go

Direction: *"bring together shankpit maps and GFD maps ... a contract in PARENA ... finish any missing work on BURROW to emit go via PARENA ... all
PARENA mods based work in GFD ... GFD is the server, SHANKPIT is the client ... deliver as DragonsNShit."*

- [x] PARENA stdlib/worldmap (CONTRACT.md, wm_rules.prn); parity test (PARENA 6867b38, 22aa7f5).
- [x] BURROW: F32, fabs/fmin2/fmax2, Bool literals in the C target (dfd03d5, 4fd9988).
- [x] GFD consumes it: setjob-in-town-only + combat-travel gate from wm_rules (dd54118); town.wmap + internal/wmap parser (c3d7099).
- [ ] BURROW still cannot emit: struct construction, (Vec Struct), match on a user defenum, non-I32 loop bindings. Needed before more GFD rules move to PARENA.
- [ ] Move more GFD rules to PARENA mods (combat formula, stats, drops), each with a C/Go parity test.
- [ ] GFD as a top-level SHANKPIT menu item (wss://wotan.okemily.com/GFD/ws, IDUNA sign-in; server authoritative).
- [ ] DragonsNShit: the same client as its own app through the Netkit Android app, delivered by the GFD repo CI.
- [ ] Task earlier same day: GFD default class Warrior, setjob town-only, combat-travel 742 ms/d20 -- [x] done (f665ae9); only `travel <crystal>` is gated, not cast-teleport or dungeon-enter. [ ] decide whether those should be gated too.

## Earlier, 2026-11-28 -- infra

- [x] Auto-deploy for GFD and every service on the Vultr boxes (WOTAN/ops/deploy). [ ] PRRJECT_FATBABY deploy still dead GCP; receivers have no CI tests; no alert when a deploy goes red.
- [ ] Cleanup: ~/github (plaintext token) and ~/var-20261128T021420Z-1-001.zip (plaintext secrets) are still on the box; revoke/delete.

## 2026-11-28 (6) SURVIVAL: zones, GFD drawer, mouse + keyboard, CI-built APK, sign-in return fix
- **CI delivers the APK**: every green push to SHANKPIT master publishes `SHANKPHONE.apk` (stable release key) to release `netkit-latest`.
- **Mouse + keyboard like an FPS**: the app captures the pointer (WebView has no Pointer Lock; `NativeBridge.mouseCapture`, API 26+) and feeds relative look, buttons and wheel to `window.netkitMouse`. First person only; third person keeps the free cursor (click to move). Esc releases. Keyboard needed only WebView focus. Digits 1-6 pick weapons; 7-0 are forwarded but unbound in the engine.
- **Zones**: each GFD room is a SURVIVAL scene (`PARENA/stdlib/shankpit_survival/sv_zone.prn`). Meadow for every zone for now (trees seeded from a hash of room+zone); walking off an edge sends `north|south|east|west`; the room change rebuilds the scene and you arrive on the opposite edge. Crystals/city are the city biome only (off in meadows). Not exercised against the live server.
- **GFD drawer** in the SURVIVAL view (GFD button): vitals, who-is-here, compass, all 14 action buttons (same codes as the GFD tab).
- **Sign-in return fix**: `WOTAN/shankphone/sso.js` rejected IDUNA's real fragment (extra `display_name`, URL-encoded player id), hence "nothing to hand back". Fixed; the app opens sign-in in a Custom Tab and is `singleTask`, so the return closes the tab. Needs a device check.
