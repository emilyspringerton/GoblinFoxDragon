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

- [x] Dev log started (this file).
- [x] Status of the widget system established from source (above).
- [ ] **TELECRYSTAL widget kind.** (1) schema: extend `edu_widgets` entries with optional `dest`, `dest_spawner`, `cost`, `cast_total_ms`,
      `cast_commit_ms`, `prompt` (absent = today's behaviour; level_boxes.h parser + level_save + IDUNA Go store + NOCK editor panel);
      (2) `machine_type 9`; (3) widget_runtime hosts tc_tick for it and emits a cast request; (4) draw the ring + "G: <prompt>";
      (5) server side: GFD validates the request against server/telecrystal's registry. Replaces the `crystal` lines in .wmap as the authoring path
      (keep the .wmap line as the import/export form).
- [ ] **Widget packet for networked play** (prerequisite for a crystal to work in a hosted GFD session, not just the local lobby).
- [ ] **Mesh override on a cube** -- (a) level schema: per-box `mesh` asset id + optional `normal_map` asset id + `lod_bias`; (b) assets: NOCK
      upload of a glTF/OBJ mesh and a normal-map PNG into an asset registry (IDUNA), content-addressed, size-capped; (c) the baker: a PARENA-first
      tool that bakes a high-poly mesh's detail into a normal map on a low-poly proxy and emits LOD chain (3 levels) -- PARENA-first per the
      monorepo rule, so it needs its own stdlib module and tests before the editor wires it; (d) native renderer: draw the mesh in the box's frame,
      sample the normal map in packages/render/material_shaders.h, pick LOD by distance; (e) NOCK UI: upload, assign to a box, preview.
      Collision stays on the box. Risk to decide with the founder: glTF only, or OBJ too; one normal map per mesh or per material.
- [ ] Decide: do crystals live in the widget JSON only, or also in the registry-synced server data? (Proposed: widget JSON is the map-side
      authoring; server/telecrystal registry stays the authority and a test pins them together, as the city.wmap test already does.)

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
