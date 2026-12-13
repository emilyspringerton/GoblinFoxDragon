#!/usr/bin/env python3
"""Generate the TYLER-lore crafting content: items, recipes, vendor stock.

Writes (idempotent; rows this script owns are replaced, everything else is left alone):
  data/items.json    items with ids 2000-2999 (stable: an existing name keeps its id)
  data/recipes.json  the whole recipe book (loaded by server/craft.LoadRecipesFile)
  apps2/mud/zz_craft_content_gen.go   vendor stock + food/consumable tables

Run from the repo root:  python3 scripts/gen_lore_items.py && gofmt -w apps2/mud/zz_craft_content_gen.go
Every ingredient must be obtainable: mined, fished, dropped by a mob, sold by a vendor, or itself
crafted. scripts test (apps2/mud/craft_content_test.go) enforces that.
"""
import json, os

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
def P(*a): return os.path.join(ROOT, *a)
def slug(n): return n.lower().replace(" ", "-")

OWN_LO, OWN_HI = 2000, 3000

HEAVY = ["WAR", "PLD", "DRK", "SAM", "DRG", "RUN"]
LIGHT = ["THF", "NIN", "DNC", "MNK", "BST", "RNG", "ASN", "COR", "PUP", "BLU"]
ROBE = ["WHM", "BLM", "RDM", "SMN", "SCH", "GEO", "BRD"]
SWORD = ["WAR", "PLD", "DRK", "RDM", "NIN", "RUN", "BLU", "COR"]
DAGGER = ["WAR", "MNK", "RDM", "THF", "BST", "NIN", "DNC", "ASN", "COR"]
AXE = ["WAR", "DRK", "BST", "RUN"]
STAFF = ["WHM", "BLM", "RDM", "SMN", "SCH", "GEO", "PUP"]
BOW = ["WAR", "RNG", "NIN", "COR"]
KATANA = ["SAM", "NIN"]
GREAT = ["WAR", "DRK", "RUN"]
H2H = ["MNK", "PUP"]
INSTR = ["BRD"]


SLOT_FIX = {"ringl": "ring-l", "ringr": "ring-r", "earl": "ear-l", "earr": "ear-r"}
def fix_slots(rows):
    """gear's slots are ring-l/ring-r/ear-l/ear-r; older rows used ringl/earl and could not be equipped."""
    for r in rows:
        if r.get("equip_slots"):
            r["equip_slots"] = [SLOT_FIX.get(s, s) for s in r["equip_slots"]]
    return rows

items, recipes = [], []
_stable = {}

def load_stable():
    try:
        for i in json.load(open(P("data/items.json"))):
            if OWN_LO <= i["id"] < OWN_HI:
                _stable[i["name"]] = i["id"]
    except FileNotFoundError:
        pass

_next = [OWN_LO]
_used = set()
def alloc(name):
    if name in _stable:
        i = _stable[name]
    else:
        used = set(_stable.values()) | _used
        while _next[0] in used:
            _next[0] += 1
        i = _next[0]
    _used.add(i)
    return i

def add(name, category, **kw):
    d = {"id": alloc(name), "name": name, "category": category, "stack_size": kw.pop("stack", 1)}
    d.update({k: v for k, v in kw.items() if v not in (None, [], {})})
    items.append(d)
    return slug(name)

# ---------------------------------------------------------------- builders
def weapon(name, wtype, L, model, jobs, delay, extra=None, desc=None, slots=None):
    atk = round(10 + L * 1.7)
    mult = {"dagger": .8, "axe": 1.1, "greatsword": 1.6, "katana": 1.15, "sword": 1.0, "bow": 1.0, "h2h": .9}.get(wtype, 1.0)
    st = {}
    if wtype == "staff":
        st = {"magic_attack_bonus": round(3 + L * .8), "mnd": 1 + L // 9, "int": 1 + L // 9}
    elif wtype == "instrument":
        st = {"chr": 1 + L // 8, "mnd": 1 + L // 10}
    elif wtype == "bow":
        st = {"attack": round(atk * mult), "ranged_attack": round(atk * .9), "accuracy": 1 + L // 6}
    else:
        st = {"attack": round(atk * mult), "str": 1 + L // 10, "accuracy": L // 8}
    st.update(extra or {})
    s = slots or (["main", "off"] if wtype in ("sword", "dagger", "axe") else ["main"])
    base = add(name, "weapon", weapon_type=wtype, equip_slots=s, jobs=jobs, level=L, stats=st,
               model_id=model, delay=delay, description=desc)
    plus(name, "weapon", weapon_type=wtype, equip_slots=s, jobs=jobs, level=L, stats=st, model_id=model, delay=delay, description=desc)
    return base

def armor(name, slot, L, model, jobs, extra=None, desc=None, heavy=False):
    d = round((6 + L * .9 + (4 if slot == "body" else 0)) * (1.25 if heavy else 1))
    if slot in ("hand-l", "head", "feet", "legs"):
        d = max(2, round(d * (.75 if slot != "legs" else .9)))
    st = {"defense": d}
    st.update(extra or {})
    slots = ["hand-l", "hand-r"] if slot == "hand-l" else [slot]
    base = add(name, "armor", equip_slots=slots, jobs=jobs, level=L, stats=st, model_id=model, description=desc)
    plus(name, "armor", equip_slots=slots, jobs=jobs, level=L, stats=st, model_id=model, description=desc)
    return base

def acc(name, slots, L, stats, model, jobs=None, desc=None):
    base = add(name, "accessory", equip_slots=slots, jobs=jobs, level=L, stats=stats, model_id=model, description=desc)
    plus(name, "accessory", equip_slots=slots, jobs=jobs, level=L, stats=stats, model_id=model, description=desc)
    return base

def plus(name, category, **kw):
    """HQ variant: every stat +10% (min +1)."""
    st = {k: v + max(1, v // 10) for k, v in kw["stats"].items()}
    kw = dict(kw, stats=st, level=kw["level"])
    desc = kw.get("description")
    kw["description"] = (desc + " " if desc else "") + "(High quality.)"
    items.append(dict({"id": alloc(name + " +1"), "name": name + " +1", "category": category, "stack_size": 1},
                      **{k: v for k, v in kw.items() if v not in (None, [], {})}))

def mat(name, desc=None, model="item_material_fat", stack=12):
    return add(name, "material", model_id=model, description=desc, stack=stack)

def cons(name, desc, model="item_potion", stack=12, stats=None):
    return add(name, "consumable", model_id=model, description=desc, stack=stack, stats=stats)

def recipe(craft, result_name, diff, crystal, ing, yield_=1, hq=True, name=None):
    r = {"id": slug(result_name), "name": name or result_name, "craft": craft, "difficulty": diff,
         "crystal": crystal, "ingredients": {slug(k) if not k.islower() else k: v for k, v in ing.items()},
         "result": slug(result_name)}
    if hq:
        r["hq1"] = r["hq2"] = r["hq3"] = slug(result_name + " +1")
    if yield_ > 1:
        r["yield"] = yield_
    recipes.append(r)

# raw obtainable ingredient slugs (mined / fished / dropped / vendor) --------------------------
CU, TIN, FE, AG, AU, SW = "copper-ore", "tin-ore", "iron-ore", "silver-ore", "gold-ore", "swampite"
CLAY, PEAT = "clay", "peat"
FIRE, ICE, WIND, EARTH, THUNDER, WATER, LIGHTC, DARK = ("fire-crystal", "ice-crystal", "wind-crystal", "earth-crystal",
                                                       "thunder-crystal", "water-crystal", "light-crystal", "dark-crystal")

# ------------------------------------------------------------ materials
def build_materials():
    m = {}
    # new raw materials sold by vendors
    for n, d in [("Ash Lumber", "Pale pale timber from the Handington lumberyard."),
                 ("Heather Lumber", "Wiry upland timber from Wren's Perch."),
                 ("Reed Lumber", "Light, hollow marsh reed bundled for building."),
                 ("Moor Oak Lumber", "Dark oak that has soaked up a century of fog."),
                 ("Ridge Pine Lumber", "Straight, cold-hardened pine from the Eastwind Ridge."),
                 ("Tanuki Rice", "Short-grain rice from the Osaka party store back room."),
                 ("Party Store Flour", "A paper sack of flour. Best before: ambiguous."),
                 ("Brine Salt", "Coarse grey salt, scraped from Ichthyosapien shell-markings."),
                 ("Shrine Greens", "Bundled greens from a shrine garden. Offered, then collected."),
                 ("Spring Water", "A stoppered flask of clean spring water."),
                 ("Lamp Wick", "Braided wick for the Eastwind lamps.")]:
        m[slug(n)] = mat(n, d)
    # smelted / processed intermediates
    for n, d in [("Copper Ingot", "A bar of copper."), ("Tin Ingot", "A bar of tin."), ("Iron Ingot", "A bar of iron."),
                 ("Quill-Brass Ingot", "Copper and tin alloyed the Eastwind way: bright, plain, hard to tarnish."),
                 ("Silver Ingot", "A bar of silver, stamped with a shell-mark."),
                 ("Shell-Steel Ingot", "Iron folded with crushed beetle carapace. Heikegani smiths guard the ratio."),
                 ("Swampite Ingot", "Black, faintly warm metal from the bog."),
                 ("Gold Ingot", "A bar of gold. The ledger notes its weight."),
                 ("Ward-Steel Ingot", "Steel tempered with protocol stone. It resists being documented."),
                 ("Cured Wolf Pelt", "A supple, cured wolf pelt."), ("Cured Hare Hide", "A soft cured hare hide."),
                 ("Cured Badger Hide", "A tough cured badger hide."), ("Rimefox Leather", "Frost-stiff leather that never quite thaws."),
                 ("Mini-Bike Leather", "Scuffed, oil-stained leather with a very particular smell of gasoline and freedom."),
                 ("Spider Silk Cloth", "A bolt of Kuroshio silk, light and nearly invisible."),
                 ("Down Cloth", "Fledgling down felted into a warm cloth."),
                 ("Vellum Weave", "Archive vellum thread woven with ink. It will not be read aloud."),
                 ("Wraith Cloth", "Cloth spun from windwraith thread; it moves when the air doesn't."),
                 ("Ward Paper", "Talisman paper, blank. For now."),
                 ("Notorious Trophy", "Proof of a kill that mattered. Quest givers and collectors pay well for these."),
                 ("Ash Planks", "Sawn ash."), ("Heather Planks", "Sawn heather-wood."), ("Reed Planks", "Pressed reed boards."),
                 ("Moor Oak Planks", "Sawn moor oak."), ("Ridge Pine Planks", "Sawn pine."),
                 ("Bone Meal", "Ground pellet-bone."), ("Ward Ink", "Black ink for talismans and for documents that must outlive their authors."),
                 ("Shell Glue", "Gluey resin boiled from crab shell."), ("Dough", "A lump of Party Store Flour and water."),
                 ("Stock", "A savory stock base.")]:
        m[slug(n)] = mat(n, d)
    return m

def build_raw():
    """Item rows for every raw slug that only existed as a drop/mining id, so each resolves to a
    real, named item (and quest/recipe ingredients display properly)."""
    existing_names = {i["name"] for i in json.load(open(P("data/items.json"))) if not (OWN_LO <= i["id"] < OWN_HI)}
    existing_slugs = {slug(n) for n in existing_names}
    for n, d in [("Copper Ore", "Reddish ore from the Meadow rocks."), ("Tin Ore", "Soft grey ore."), ("Silver Ore", "Bright ore, mined in the murk."),
                 ("Gold Ore", "Heavy yellow ore from the Deep Mire."), ("Swampite", "Black bog ore, warm to the touch."),
                 ("Clay", "Wet grey clay."), ("Peat", "Dense, dark fuel.")]:
        if slug(n) not in existing_slugs:
            mat(n, d)
    try:
        drops = json.load(open(P("data/mob_drops.json")))
    except FileNotFoundError:
        drops = []
    known = set(existing_slugs) | {slug(i["name"]) for i in items}
    for t in drops:
        for it in t["items"]:
            if it["id"] not in known and it["name"] not in existing_names:
                known.add(it["id"])
                if slug(it["name"]) == it["id"]:
                    mat(it["name"], "A material dropped by creatures of the wild.")

# --------------------------------------------------------------- crystals
def build_crystals():
    add("Light Crystal", "crystal", model_id="crystal_water", stack=12, description="A crystal that hums at the edge of hearing.")
    # Dark Crystal exists as a mob-drop slug only; give it an item row so it resolves everywhere.
    add("Dark Crystal", "crystal", model_id="crystal_earth", stack=12, description="A crystal that seems to take the light in rather than give it back.")

# ----------------------------------------------------------------- gear
def blacksmith():
    c = "blacksmith"
    # smelting
    recipe(c, "Copper Ingot", 1, FIRE, {CU: 2}, hq=False)
    recipe(c, "Tin Ingot", 4, FIRE, {TIN: 2}, hq=False)
    recipe(c, "Iron Ingot", 12, FIRE, {FE: 2}, hq=False, name="Smelt Iron Ingot")
    recipes[-1]["id"] = "smelt-iron-ingot"
    recipe(c, "Quill-Brass Ingot", 14, FIRE, {"copper-ingot": 1, "tin-ingot": 1}, hq=False)
    recipe(c, "Silver Ingot", 26, FIRE, {AG: 2}, hq=False)
    recipe(c, "Shell-Steel Ingot", 30, FIRE, {"iron-ingot": 2, "beetle-shell": 2}, hq=False)
    recipe(c, "Swampite Ingot", 36, FIRE, {SW: 2}, hq=False)
    recipe(c, "Gold Ingot", 48, FIRE, {AU: 2}, hq=False)
    recipe(c, "Ward-Steel Ingot", 70, FIRE, {"iron-ingot": 2, "protocol-stone": 2, "dark-crystal": 1}, hq=False)
    # copper
    s = weapon("Copper Shortsword", "sword", 3, "sword_iron_short", SWORD, 220)
    recipe(c, "Copper Shortsword", 3, FIRE, {"copper-ingot": 2})
    weapon("Copper Knife", "dagger", 2, "dagger_basic", DAGGER, 160); recipe(c, "Copper Knife", 2, FIRE, {"copper-ingot": 1})
    weapon("Copper Hatchet", "axe", 5, "axe_hand", AXE, 240); recipe(c, "Copper Hatchet", 5, FIRE, {"copper-ingot": 2, "ash-planks": 1})
    armor("Copper Mail", "body", 5, "body_chain", HEAVY, heavy=True); recipe(c, "Copper Mail", 8, FIRE, {"copper-ingot": 4})
    armor("Copper Cap", "head", 4, "head_iron", HEAVY, heavy=True); recipe(c, "Copper Cap", 6, FIRE, {"copper-ingot": 2})
    # quill-brass (Eastwind)
    weapon("Quill-Brass Sword", "sword", 11, "sword_steel", SWORD, 228, {"int": 1}, "Bright brass, balanced like a pen.")
    recipe(c, "Quill-Brass Sword", 18, FIRE, {"quill-brass-ingot": 2, "sentry-quill": 1})
    weapon("Quill-Brass Stiletto", "dagger", 10, "dagger_003", DAGGER, 164, {"dex": 2}, "Sharpened to a nib.")
    recipe(c, "Quill-Brass Stiletto", 16, FIRE, {"quill-brass-ingot": 1, "sentry-quill": 1})
    weapon("Quill-Brass Axe", "axe", 12, "axe_hand", AXE, 244); recipe(c, "Quill-Brass Axe", 20, FIRE, {"quill-brass-ingot": 2, "heather-planks": 1})
    armor("Quill-Brass Hauberk", "body", 14, "body_chain", HEAVY, {"vit": 2}, heavy=True); recipe(c, "Quill-Brass Hauberk", 24, FIRE, {"quill-brass-ingot": 4, "down-cloth": 1})
    armor("Quill-Brass Helm", "head", 12, "head_iron", HEAVY, heavy=True); recipe(c, "Quill-Brass Helm", 20, FIRE, {"quill-brass-ingot": 2, "brass-plate-shard": 1})
    armor("Quill-Brass Gauntlets", "hand-l", 13, "hands_knuckles", HEAVY, heavy=True); recipe(c, "Quill-Brass Gauntlets", 22, FIRE, {"quill-brass-ingot": 2, "cured-hare-hide": 1})
    armor("Quill-Brass Greaves", "legs", 13, "legs_chain", HEAVY, heavy=True); recipe(c, "Quill-Brass Greaves", 22, FIRE, {"quill-brass-ingot": 3})
    armor("Quill-Brass Sabatons", "feet", 13, "feet_sabatons", HEAVY, heavy=True); recipe(c, "Quill-Brass Sabatons", 22, FIRE, {"quill-brass-ingot": 2, "cured-hare-hide": 1})
    # shell-steel (Heikegani Crustocrats)
    weapon("Shell-Steel Cutlass", "sword", 26, "sabre_01", SWORD, 224, {"vit": 2}, "A debt, collected: shell-steel keeps its edge and its grudges.")
    recipe(c, "Shell-Steel Cutlass", 34, FIRE, {"shell-steel-ingot": 2, "shell-glue": 1})
    weapon("Carapace Cleaver", "axe", 28, "axe_hand", AXE, 252, {"str": 3}, "Cleaves cleanly through interest.")
    recipe(c, "Carapace Cleaver", 36, FIRE, {"shell-steel-ingot": 3, "beetle-shell": 2})
    weapon("Shell Accountant Letter-Knife", "dagger", 25, "dagger_kali_01", DAGGER, 158, {"dex": 3, "accuracy": 4}, "It opens letters. It also opens accounts.")
    recipe(c, "Shell Accountant Letter-Knife", 32, FIRE, {"shell-steel-ingot": 1, "silver-ingot": 1})
    armor("Shell-Steel Cuirass", "body", 30, "body_plate_knight", HEAVY, {"vit": 4}, "Every plate carries a face. They carry their ancestors on their backs.", heavy=True)
    recipe(c, "Shell-Steel Cuirass", 40, FIRE, {"shell-steel-ingot": 5, "shell-glue": 2})
    armor("Shell-Steel Helm", "head", 28, "head_iron", HEAVY, {"vit": 2}, heavy=True); recipe(c, "Shell-Steel Helm", 36, FIRE, {"shell-steel-ingot": 3})
    armor("Shell-Steel Gauntlets", "hand-l", 28, "hands_knuckles", HEAVY, {"str": 2}, heavy=True); recipe(c, "Shell-Steel Gauntlets", 38, FIRE, {"shell-steel-ingot": 3, "cured-badger-hide": 1})
    armor("Shell-Steel Greaves", "legs", 29, "legs_chain", HEAVY, {"vit": 3}, heavy=True); recipe(c, "Shell-Steel Greaves", 38, FIRE, {"shell-steel-ingot": 4})
    armor("Shell-Steel Sabatons", "feet", 28, "feet_sabatons", HEAVY, {"agi": 2}, heavy=True); recipe(c, "Shell-Steel Sabatons", 38, FIRE, {"shell-steel-ingot": 3, "cured-badger-hide": 1})
    # swampite (Kuroshio bog-steel)
    weapon("Swampite Greatsword", "greatsword", 36, "greatsword_icewraith", GREAT, 400, {"str": 4}, "Black bog-steel; it never fully cools.")
    recipe(c, "Swampite Greatsword", 52, FIRE, {"swampite-ingot": 4, "spider-silk": 2})
    weapon("Swampite Tachi", "katana", 34, "katana_juzumaru", KATANA, 210, {"dex": 3}, "A tachi folded in marsh water.")
    recipe(c, "Swampite Tachi", 50, FIRE, {"swampite-ingot": 3, "peat": 2})
    armor("Swampite Plate", "body", 38, "body_plate_knight", HEAVY, {"vit": 5, "str": 2}, heavy=True); recipe(c, "Swampite Plate", 54, FIRE, {"swampite-ingot": 5, "cured-badger-hide": 2})
    # ward-steel (Jiangshi)
    weapon("Ward-Nail Dagger", "dagger", 55, "dagger_sunken_kali", DAGGER, 154, {"dex": 5, "accuracy": 8}, "A spike of ward-steel. It documents things permanently.")
    recipe(c, "Ward-Nail Dagger", 72, FIRE, {"ward-steel-ingot": 2, "ward-ink": 1})
    weapon("Talisman Blade", "sword", 58, "weapon_sword_keen_edge", SWORD, 220, {"int": 3, "mnd": 3}, "Blessed paper folded inside the steel.")
    recipe(c, "Talisman Blade", 76, FIRE, {"ward-steel-ingot": 3, "ward-paper": 2})
    armor("Ward-Steel Plate", "body", 60, "body_plate_knight", HEAVY, {"vit": 7, "str": 3}, "It cannot be filmed. The footage keeps coming out as static.", heavy=True)
    recipe(c, "Ward-Steel Plate", 82, FIRE, {"ward-steel-ingot": 6, "black-bar-shard": 2})
    armor("Ward-Steel Helm", "head", 56, "head_iron", HEAVY, {"vit": 3}, heavy=True); recipe(c, "Ward-Steel Helm", 76, FIRE, {"ward-steel-ingot": 3})

def goldsmith():
    c = "goldsmithing"
    acc("Copper Shell-Mark Ring", ["ringl", "ringr"], 4, {"str": 1, "defense": 2}, "ring_copper", desc="A copper ring stamped with a single shell-mark.")
    recipe(c, "Copper Shell-Mark Ring", 5, FIRE, {"copper-ingot": 1})
    acc("Brass Quill Pin", ["neck"], 9, {"int": 2, "mnd": 1}, "neck_choker_dawn", desc="A brass pin in the shape of a quill.")
    recipe(c, "Brass Quill Pin", 14, FIRE, {"quill-brass-ingot": 1, "sentry-quill": 1})
    acc("Silver Ledger Band", ["ringl", "ringr"], 16, {"mnd": 2, "magic_defense_bonus": 4}, "ring_silver", desc="Engraved with columns of very small numbers.")
    recipe(c, "Silver Ledger Band", 26, FIRE, {"silver-ingot": 1, "ink-vial": 1})
    acc("Hospitality Coin Pendant", ["neck"], 20, {"chr": 3, "evasion": 6}, "neck_priestess_charm", desc="Offer it with a meal and a kind word. The host is bound to be gracious.")
    recipe(c, "Hospitality Coin Pendant", 30, FIRE, {"silver-ingot": 2, "tanuki-rice": 1})
    acc("Tanuki Leaf Charm", ["neck"], 18, {"agi": 3, "evasion": 8}, "neck_priestess_charm", desc="A gilded leaf. Whatever it was a minute ago, it is a charm now.")
    recipe(c, "Tanuki Leaf Charm", 28, FIRE, {"silver-ingot": 1, "shrine-greens": 1})
    acc("Swampite Signet", ["ringl", "ringr"], 30, {"str": 3, "vit": 2, "attack": 6}, "ring_brass_01", desc="Warm to the touch.")
    recipe(c, "Swampite Signet", 42, FIRE, {"swampite-ingot": 1, "silver-ingot": 1})
    acc("Gold Debt Ring", ["ringl", "ringr"], 36, {"dex": 3, "accuracy": 8, "magic_attack_bonus": 4}, "ring_kings_alibi", desc="Fully paid. The ledger insists.")
    recipe(c, "Gold Debt Ring", 52, FIRE, {"gold-ingot": 1, "silver-ingot": 1})
    acc("Chrono-Coin Earring", ["earl", "earr"], 34, {"agi": 3, "haste": 2}, "earring_jordan_01", desc="Heads: 1620. Tails: 1901. It is always both.")
    recipe(c, "Chrono-Coin Earring", 46, FIRE, {"gold-ingot": 1, "wisp-glass": 1})
    acc("Stolas Hum Earring", ["earl", "earr"], 40, {"int": 3, "mnd": 3, "fast_cast": 3}, "ear_mage", desc="Tuned to 7.83 Hz. The hum is not a disguise; it is a frequency.")
    recipe(c, "Stolas Hum Earring", 58, FIRE, {"gold-ingot": 1, "lens-shard": 2})
    acc("Lens Pendant", ["neck"], 32, {"accuracy": 10, "ranged_accuracy": 8}, "neck_choker_dawn", desc="Ground by the Tor lensmen. Everything it shows you is looking back.")
    recipe(c, "Lens Pendant", 44, FIRE, {"silver-ingot": 1, "lens-shard": 2})
    acc("Protocol Seal Ring", ["ringl", "ringr"], 52, {"vit": 4, "defense": 10, "magic_defense_bonus": 8}, "ring_magic_a01", desc="Stamped: NO ACTION DERIVED FROM OBSERVATION.")
    recipe(c, "Protocol Seal Ring", 74, FIRE, {"gold-ingot": 1, "protocol-stone": 1})
    acc("Shell Parliament Signet", ["neck"], 46, {"chr": 5, "enmity": 4, "defense": 8}, "neck_choker_dawn", desc="Certifies, to three generations of accountant, that you are good for it.")
    recipe(c, "Shell Parliament Signet", 64, FIRE, {"gold-ingot": 2, "shell-glue": 2})

def woodworking():
    c = "woodworking"
    for tree, lumber, planks, d in [("Ash", "ash-lumber", "ash-planks", 2), ("Heather", "heather-lumber", "heather-planks", 14),
                                    ("Reed", "reed-lumber", "reed-planks", 18), ("Moor Oak", "moor-oak-lumber", "moor-oak-planks", 34),
                                    ("Ridge Pine", "ridge-pine-lumber", "ridge-pine-planks", 30)]:
        recipe(c, tree + " Planks", d, WIND, {lumber: 2}, hq=False)
    weapon("Fence-Post Staff", "staff", 4, "staff_brass", STAFF, 200, desc="Pulled from the Fledgling Field fence. A numbered owlet was displaced.")
    recipe(c, "Fence-Post Staff", 6, WIND, {"ash-planks": 2, "down-feather": 1})
    weapon("Wren Bow", "bow", 12, "bow_simple_01", BOW, 300, {"agi": 2}, "Strung for observation at a distance, per the Protocol.")
    recipe(c, "Wren Bow", 18, WIND, {"heather-planks": 2, "spider-silk": 2})
    weapon("Pellet Wand", "staff", 10, "wand_willow", STAFF, 190, {"int": 2}, "A wand of pressed pellet and reed.")
    recipe(c, "Pellet Wand", 16, WIND, {"reed-planks": 1, "pellet-bone": 2})
    weapon("Reed Flute", "instrument", 14, "banjo_a01", INSTR, 200, {"chr": 3}, "Marsh-reed hollowed to a particular grief.")
    recipe(c, "Reed Flute", 22, WIND, {"reed-planks": 2, "heron-quill": 1})
    weapon("Boom-Mic Staff", "staff", 22, "staff_shepherd_01", STAFF, 205, {"mnd": 3}, "A documentary crew's boom, fitted with a wooden head. It picks up everything.")
    recipe(c, "Boom-Mic Staff", 30, WIND, {"ridge-pine-planks": 2, "brass-plate-shard": 2})
    weapon("Tuning-Fork Staff", "staff", 32, "staff_healing", STAFF, 195, {"int": 4, "mnd": 4, "fast_cast": 3}, "Struck once, it sings 7.83 Hz until you stop listening.")
    recipe(c, "Tuning-Fork Staff", 44, WIND, {"moor-oak-planks": 2, "lens-shard": 2, "silver-ingot": 1})
    weapon("Eastwind Longbow", "bow", 30, "bow_composite", BOW, 310, {"agi": 3, "ranged_accuracy": 6}, "Drawn against the one wind that never changes.")
    recipe(c, "Eastwind Longbow", 40, WIND, {"ridge-pine-planks": 3, "snowfeather": 2, "spider-silk": 2})
    weapon("Footnote Rod", "staff", 42, "staff_brass", STAFF, 190, {"int": 5, "magic_attack_bonus": 6}, "Every inscription on it is a footnote to another.")
    recipe(c, "Footnote Rod", 60, WIND, {"moor-oak-planks": 3, "ink-vial": 2, "wisp-wax": 2})
    weapon("Protocol Gavel", "h2h", 50, "weapon_h2h_qitornado_01", H2H, 240, {"str": 4}, "The Cataloguer's gavel; it has never been used, which is why it hits so hard.")
    recipe(c, "Protocol Gavel", 70, WIND, {"moor-oak-planks": 2, "protocol-stone": 2, "shell-glue": 1})
    armor("Reed Hat", "head", 8, "armor_head_greenhat", ROBE + LIGHT, {"agi": 1}); recipe(c, "Reed Hat", 12, WIND, {"reed-planks": 1, "down-cloth": 1})
    armor("Pine Clogs", "feet", 20, "feet_rugged", ROBE + LIGHT, {"vit": 2}); recipe(c, "Pine Clogs", 28, WIND, {"ridge-pine-planks": 1, "cured-hare-hide": 1})

def leathercraft():
    c = "leathercraft"
    recipe(c, "Cured Wolf Pelt", 4, THUNDER, {"wolf-pelt": 2}, hq=False)
    recipe(c, "Cured Hare Hide", 8, THUNDER, {"hare-pelt": 2}, hq=False)
    recipe(c, "Cured Badger Hide", 18, THUNDER, {"hedge-hide": 2}, hq=False)
    recipe(c, "Rimefox Leather", 36, THUNDER, {"rime-pelt": 2}, hq=False)
    recipe(c, "Mini-Bike Leather", 22, THUNDER, {"cured-wolf-pelt": 2, "lamp-oil": 1}, hq=False)
    armor("Wolf-Hide Vest", "body", 6, "body_leather", LIGHT, {"agi": 1}); recipe(c, "Wolf-Hide Vest", 10, THUNDER, {"cured-wolf-pelt": 3})
    armor("Wolf-Hide Gloves", "hand-l", 5, "hands_leather", LIGHT); recipe(c, "Wolf-Hide Gloves", 8, THUNDER, {"cured-wolf-pelt": 1, "wolf-fang": 1})
    armor("Wolf-Hide Boots", "feet", 5, "feet_leather", LIGHT); recipe(c, "Wolf-Hide Boots", 8, THUNDER, {"cured-wolf-pelt": 2})
    armor("Hare-Hide Cap", "head", 9, "head_leather", LIGHT + ROBE, {"agi": 1}); recipe(c, "Hare-Hide Cap", 14, THUNDER, {"cured-hare-hide": 2})
    armor("Mini-Bike Jacket", "body", 16, "body_leather", LIGHT, {"agi": 3, "evasion": 6}, "Smells of gasoline and the hot breath of the Osaka store pump.")
    recipe(c, "Mini-Bike Jacket", 26, THUNDER, {"mini-bike-leather": 3, "iron-ingot": 1})
    armor("Mini-Bike Boots", "feet", 14, "feet_leather", LIGHT, {"agi": 2, "haste": 2}); recipe(c, "Mini-Bike Boots", 24, THUNDER, {"mini-bike-leather": 2})
    armor("Badger-Hide Coat", "body", 22, "body_rugged", LIGHT, {"vit": 3}); recipe(c, "Badger-Hide Coat", 32, THUNDER, {"cured-badger-hide": 4})
    armor("Badger-Hide Leggings", "legs", 21, "legs_rugged", LIGHT, {"vit": 2}); recipe(c, "Badger-Hide Leggings", 30, THUNDER, {"cured-badger-hide": 3})
    armor("Rimefox Hood", "head", 34, "head_leather", LIGHT + ROBE, {"int": 2, "magic_defense_bonus": 4}); recipe(c, "Rimefox Hood", 46, THUNDER, {"rimefox-leather": 2, "snowfeather": 1})
    armor("Rimefox Jerkin", "body", 36, "body_leather", LIGHT, {"agi": 4, "evasion": 8}); recipe(c, "Rimefox Jerkin", 50, THUNDER, {"rimefox-leather": 4})
    armor("Shade-Hide Cloak", "body", 40, "body_leather", LIGHT, {"agi": 5, "evasion": 10, "defense": 4}, "Cut from a roost-shade's wing. The light bends around it.")
    recipe(c, "Shade-Hide Cloak", 56, THUNDER, {"rimefox-leather": 2, "shade-feather": 3})

def clothcraft():
    c = "clothcraft"
    recipe(c, "Spider Silk Cloth", 8, WIND, {"spider-silk": 3}, hq=False)
    recipe(c, "Down Cloth", 10, WIND, {"down-feather": 4}, hq=False)
    recipe(c, "Vellum Weave", 40, WIND, {"vellum-scrap": 4, "ink-vial": 1}, hq=False)
    recipe(c, "Wraith Cloth", 55, WIND, {"wraith-thread": 3}, hq=False)
    armor("Fledgling Down Robe", "body", 5, "body_robe", ROBE, {"mnd": 1}); recipe(c, "Fledgling Down Robe", 8, WIND, {"down-cloth": 3})
    armor("Silk Habit", "body", 12, "robe_simple_01", ROBE, {"int": 2, "mnd": 2}, "Kuroshio silk: it catches nothing, not even the eye."); recipe(c, "Silk Habit", 16, WIND, {"spider-silk-cloth": 3})
    armor("Silk Slippers II", "feet", 10, "feet_silk", ROBE, {"agi": 1, "fast_cast": 2}); recipe(c, "Silk Slippers II", 14, WIND, {"spider-silk-cloth": 1, "down-cloth": 1})
    armor("Silk Cowl", "head", 11, "head_leather", ROBE, {"int": 1, "mnd": 1}); recipe(c, "Silk Cowl", 15, WIND, {"spider-silk-cloth": 2})
    armor("Shrine Tender Robe", "body", 24, "body_robe", ROBE, {"mnd": 4, "magic_defense_bonus": 6}, "Worn by those who tend the Yokai shrine gate. Hospitality is the only law."); recipe(c, "Shrine Tender Robe", 34, WIND, {"spider-silk-cloth": 4, "shrine-greens": 2})
    armor("Accountant Coat", "body", 26, "body_wizcoat", ROBE, {"int": 4, "chr": 2, "enmity": -4}, "The stitching is columnar. Everything balances."); recipe(c, "Accountant Coat", 36, WIND, {"spider-silk-cloth": 3, "ink-vial": 2})
    armor("Vellum Cowl", "head", 36, "head_leather", ROBE, {"int": 3, "magic_attack_bonus": 3}); recipe(c, "Vellum Cowl", 48, WIND, {"vellum-weave": 2})
    armor("Cataloguer Robe", "body", 44, "robe_dark", ROBE, {"int": 6, "mnd": 6, "magic_attack_bonus": 5}, "Seventeen footnotes are stitched into the hem. They are private."); recipe(c, "Cataloguer Robe", 62, WIND, {"vellum-weave": 4, "wisp-wax": 2})
    armor("Wraith-Cloth Mantle", "body", 52, "robe_crimson_mdl", ROBE, {"int": 7, "agi": 3, "evasion": 8}, "It moves when the air doesn't."); recipe(c, "Wraith-Cloth Mantle", 72, WIND, {"wraith-cloth": 4, "snowfeather": 2})
    acc("Down Cloak", ["back"], 8, {"vit": 1, "defense": 3}, "back_cloak", desc="Warm. Quietly unfiled."); recipe(c, "Down Cloak", 12, WIND, {"down-cloth": 2})
    acc("Ward-Paper Mantle", ["back"], 28, {"magic_defense_bonus": 8, "defense": 5}, "cape_yellow_01", desc="Talisman paper stitched to cloth, front and back."); recipe(c, "Ward-Paper Mantle", 40, WIND, {"ward-paper": 3, "spider-silk-cloth": 2})

def bonecraft():
    c = "bonecraft"
    recipe(c, "Bone Meal", 3, WATER, {"pellet-bone": 2}, hq=False)
    weapon("Owl-Bone Dagger", "dagger", 9, "dagger_basic", DAGGER, 158, {"dex": 2}, "Whittled from a pellet-bone; faintly labelled."); recipe(c, "Owl-Bone Dagger", 12, WATER, {"pellet-bone": 3, "down-feather": 1})
    weapon("Jawbone Axe", "axe", 14, "axe_hand", AXE, 246, {"str": 2}); recipe(c, "Jawbone Axe", 20, WATER, {"badger-claw": 2, "pellet-bone": 3})
    weapon("Mandible Claws", "h2h", 20, "h2h_heavy_claws_01", H2H, 230, {"dex": 3}); recipe(c, "Mandible Claws", 28, WATER, {"crawler-mandible": 3, "cured-badger-hide": 1})
    weapon("Wolf-Fang Knife", "dagger", 8, "dagger_basic", DAGGER, 156, {"attack": 3}); recipe(c, "Wolf-Fang Knife", 10, WATER, {"wolf-fang": 2, "wolf-pelt": 1})
    weapon("Sunderworm Fang Knife", "dagger", 30, "dagger_kali_01", DAGGER, 152, {"dex": 4, "str": 2}, "Pried from a head of the Sunderworm. It still wants to dig."); recipe(c, "Sunderworm Fang Knife", 42, WATER, {"sunderworm-fang": 1, "pellet-bone": 2})
    armor("Pellet-Bone Cap", "head", 12, "helm_bone_plate_mk1", HEAVY + LIGHT, {"vit": 1}); recipe(c, "Pellet-Bone Cap", 16, WATER, {"pellet-bone": 4, "bone-meal": 1})
    armor("Beetle-Shell Breastplate", "body", 16, "body_chain", HEAVY, {"vit": 3}, heavy=True); recipe(c, "Beetle-Shell Breastplate", 24, WATER, {"beetle-shell": 5, "shell-glue": 1})
    armor("Brine-Shell Mail", "body", 28, "body_plate_knight", HEAVY, {"vit": 4, "magic_defense_bonus": 6}, "Ichthyosapien shell-markings are still legible on the inside.", heavy=True); recipe(c, "Brine-Shell Mail", 38, WATER, {"beetle-shell": 4, "pellet-bone": 4, "brine-salt": 2})
    armor("Roost-Wing Gauntlets", "hand-l", 18, "bone_plate_gauntlets_m", LIGHT + HEAVY, {"dex": 2}); recipe(c, "Roost-Wing Gauntlets", 26, WATER, {"roost-wing": 3, "crawler-mandible": 1})
    armor("Eagle-Plume Crown", "head", 30, "head_vag_crown_a", ROBE + LIGHT, {"agi": 2, "accuracy": 8}); recipe(c, "Eagle-Plume Crown", 40, WATER, {"eagle-owl-plume": 3, "pellet-bone": 2})
    armor("Lizard-Bone Greaves", "legs", 14, "legs_rugged", HEAVY + LIGHT, {"agi": 2}); recipe(c, "Lizard-Bone Greaves", 20, WATER, {"lizard-tail": 2, "pellet-bone": 2})
    armor("Redacted Mask", "head", 48, "head_gladiator_bloodstained_01", HEAVY + LIGHT, {"str": 4, "crit_rate": 3}, "Black bars across the eyes. What it saw was struck from the record."); recipe(c, "Redacted Mask", 66, WATER, {"redacted-feather": 2, "black-bar-shard": 2, "bone-meal": 3})

def alchemy():
    c = "alchemy"
    recipe(c, "Ward Ink", 6, DARK, {"ink-vial": 1, "lamp-oil": 1}, yield_=2, hq=False)
    recipe(c, "Shell Glue", 5, WATER, {"beetle-shell": 1, "slime-oil": 1}, yield_=2, hq=False)
    recipe(c, "Ward Paper", 16, DARK, {"vellum-scrap": 2, "ward-ink": 1}, yield_=2, hq=False)
    cons("Shell-Salve", "A viscous shell-resin salve. Closes wounds, and files a note about them.")
    recipe(c, "Shell-Salve", 8, WATER, {"slime-oil": 1, "shell-glue": 1}, yield_=2, hq=False)
    cons("Hospitality Draught", "Offered with a smile. You owe the host nothing; the host owes you everything.")
    recipe(c, "Hospitality Draught", 24, WATER, {"spring-water": 1, "shrine-greens": 1, "leech-blood": 1}, hq=False)
    cons("Eastwind Tonic", "Cold, clean, and faintly bureaucratic. Restores MP.", model="item_ether")
    recipe(c, "Eastwind Tonic", 14, WATER, {"spring-water": 1, "sentry-quill": 1}, hq=False)
    cons("Vellum Ether", "Ink-black and sharp. A full measure of mana.", model="item_ether")
    recipe(c, "Vellum Ether", 38, DARK, {"spring-water": 1, "ink-vial": 1, "vellum-scrap": 1}, hq=False)
    cons("Owl Tea", "Pellet-leaf tea. Recovers a little of everything.")
    recipe(c, "Owl Tea", 10, WATER, {"spring-water": 1, "down-feather": 1}, hq=False)
    cons("Brine Elixir", "Ichthyosapien brine, distilled. Restores a great deal of HP and MP.", model="item_hipotion")
    recipe(c, "Brine Elixir", 56, WATER, {"spring-water": 1, "brine-salt": 2, "pellet-bone": 1, "wisp-glass": 1}, hq=False)
    cons("Ward-Ink Tonic", "Drinks like a signature. Purges ailments.")
    recipe(c, "Ward-Ink Tonic", 20, DARK, {"ward-ink": 1, "spring-water": 1}, hq=False)
    # ASN / thief reagents (thrown or applied)
    cons("Venom Flask", "A glass flask of concentrated venom. Coats your weapon for several hits.", stack=12)
    recipe(c, "Venom Flask", 12, DARK, {"spider-venom": 1, "slime-oil": 1}, hq=False)
    cons("Numbing Resin", "Grey resin that deadens whatever it touches. Coats your weapon.", stack=12)
    recipe(c, "Numbing Resin", 22, DARK, {"slug-ichor": 1, "shell-glue": 1}, hq=False)
    cons("Sleeping Powder", "Poppy dust in a paper twist. Thrown, it puts nearby foes to sleep.", stack=12)
    recipe(c, "Sleeping Powder", 30, DARK, {"moth-dust": 2, "guano-clump": 1}, hq=False)
    cons("Smoke Pellet", "Burst it and you are somewhere else. Blinds foes and hides you.", stack=12)
    recipe(c, "Smoke Pellet", 18, DARK, {"moth-dust": 1, "lamp-oil": 1}, hq=False)
    cons("Party Store Firework", "Sold behind the counter at the Osaka store. Area fire damage.", stack=12)
    recipe(c, "Party Store Firework", 26, FIRE, {"lamp-oil": 1, "moth-dust": 1, "ward-paper": 1}, hq=False)
    cons("Acid Flask Refill", "Corrosive tincture. Poisons and weakens when thrown.", stack=12)
    recipe(c, "Acid Flask Refill", 34, DARK, {"spider-venom": 1, "slug-ichor": 2}, hq=False)
    cons("Spirit Lantern", "A paper lantern lit with a wisp's wax. Party regen while lit.", stack=12)
    recipe(c, "Spirit Lantern", 44, LIGHTC, {"wisp-wax": 2, "lamp-wick": 1, "ward-paper": 1}, hq=False)

FOODS = []  # (id, name, stats dict, minutes, desc)

def food(name, desc, stats, minutes):
    sl = cons(name, desc, model="item_food_minestrone", stack=12)
    FOODS.append((sl, name, stats, minutes))
    return sl

def cooking():
    c = "cooking"
    recipe(c, "Dough", 2, FIRE, {"party-store-flour": 1, "spring-water": 1}, yield_=2, hq=False)
    recipe(c, "Stock", 6, FIRE, {"fish-carp": 1, "brine-salt": 1}, yield_=2, hq=False)
    food("Party Store Hot Dog", "From the roller grill. Time has not touched it. Neither has hunger.", {"STR": 2, "HP": 20}, 20)
    recipe(c, "Party Store Hot Dog", 4, FIRE, {"dough": 1, "stock": 1}, hq=False)
    food("Tanuki Onigiri", "Rice with a surprise in the middle. The surprise is a leaf.", {"VIT": 2, "HP": 30}, 30)
    recipe(c, "Tanuki Onigiri", 8, FIRE, {"tanuki-rice": 1, "fish-fullmoon-sardine": 1}, yield_=2, hq=False)
    food("Carp Udon", "Thick noodles in carp stock. Warm in a way that is hard to file.", {"VIT": 3, "MND": 2, "HP": 40}, 30)
    recipe(c, "Carp Udon", 16, FIRE, {"dough": 1, "stock": 1, "shrine-greens": 1}, hq=False)
    food("Bass Teriyaki", "A glazed bass on rice.", {"STR": 4, "DEX": 2}, 30)
    recipe(c, "Bass Teriyaki", 20, FIRE, {"fish-bass": 1, "tanuki-rice": 1, "brine-salt": 1}, hq=False)
    food("Trout Meuniere", "Pan-fried trout. The Eastwind quartermaster approves.", {"DEX": 4, "INT": 2}, 30)
    recipe(c, "Trout Meuniere", 24, FIRE, {"fish-trout": 1, "party-store-flour": 1, "brine-salt": 1}, hq=False)
    food("Crab Ramen", "Ramen with a whole crab in it. The crab is a Heikegani cousin. Do not ask.", {"VIT": 4, "HP": 60}, 45)
    recipe(c, "Crab Ramen", 28, FIRE, {"dough": 1, "stock": 1, "fish-crab": 1}, hq=False)
    food("Eel Skewers", "Grilled bog eel on a stick. Earthy.", {"STR": 3, "VIT": 3, "HP": 40}, 30)
    recipe(c, "Eel Skewers", 32, FIRE, {"fish-eel": 2, "brine-salt": 1}, hq=False)
    food("Mud Crab Bisque", "Thick, dark, and quietly nourishing.", {"MND": 4, "MP": 50}, 30)
    recipe(c, "Mud Crab Bisque", 38, FIRE, {"fish-mud-crab": 1, "stock": 1, "party-store-flour": 1}, hq=False)
    food("Bog Eel Stew", "A stew the swamp is proud of.", {"STR": 5, "VIT": 5, "HP": 80}, 45)
    recipe(c, "Bog Eel Stew", 46, FIRE, {"fish-bog-eel": 1, "stock": 1, "peat": 1}, hq=False)
    food("Crimson Trout Roast", "Crimson trout roasted over lamp-oil flame.", {"DEX": 6, "AGI": 3}, 45)
    recipe(c, "Crimson Trout Roast", 52, FIRE, {"fish-crimson-trout": 1, "lamp-oil": 1, "brine-salt": 1}, hq=False)
    food("Squid Ink Pasta", "Black as a redacted line. Sharpens the mind.", {"INT": 7, "MP": 80}, 45)
    recipe(c, "Squid Ink Pasta", 62, FIRE, {"fish-giant-squid": 1, "dough": 1, "ink-vial": 1}, hq=False)
    food("Hospitality Feast", "A full meal offered in good faith. The host is bound to your wellbeing.", {"STR": 4, "VIT": 4, "MND": 4, "HP": 100}, 60)
    recipe(c, "Hospitality Feast", 72, FIRE, {"tanuki-rice": 2, "fish-trophy-bass": 1, "shrine-greens": 2, "brine-salt": 1}, hq=False)
    food("Stolas Soup", "Hums faintly at 7.83 Hz. You will see slightly further ahead.", {"INT": 6, "MND": 6, "MP": 120}, 60)
    recipe(c, "Stolas Soup", 84, FIRE, {"stock": 2, "wisp-glass": 1, "shrine-greens": 1, "fish-giant-squid": 1}, hq=False)


def continent_crafts():
    """Higher-level recipes (skill 56-98) that use the Kuroshio Reach's materials."""
    # intermediates
    for n, d in [("Pilgrim-Steel Ingot", "Iron blessed with a pilgrim's bell-metal; it rings faintly when struck."),
                 ("Geode-Steel Ingot", "Swampite steel veined with quartz. Cold, bright and very hard.")]:
        mat(n, d)
    # blacksmith
    c = "blacksmith"
    recipe(c, "Pilgrim-Steel Ingot", 56, FIRE, {"iron-ingot": 2, "pilgrim-bell": 1}, hq=False)
    recipe(c, "Geode-Steel Ingot", 70, FIRE, {"swampite-ingot": 2, "geode-shard": 3}, hq=False)
    weapon("Pilgrim-Steel Blade", "sword", 52, "sword_steel", SWORD, 224, {"mnd": 3}, "A blade that chimes once, politely, at the start of a fight.")
    recipe(c, "Pilgrim-Steel Blade", 62, FIRE, {"pilgrim-steel-ingot": 3, "torii-lacquer": 1})
    armor("Pilgrim-Steel Plate", "body", 54, "body_plate_knight", HEAVY, {"vit": 6, "mnd": 3}, "Each plate is inscribed with a name. Not yours; someone who got there first.", heavy=True)
    recipe(c, "Pilgrim-Steel Plate", 68, FIRE, {"pilgrim-steel-ingot": 6, "monkey-fur": 2})
    weapon("Foreclosure Cleaver", "axe", 70, "axe_hand", AXE, 250, {"str": 6, "enmity": 3}, "Seized, stamped and sharpened.")
    recipe(c, "Foreclosure Cleaver", 74, FIRE, {"shell-steel-ingot": 3, "anchor-link": 3, "foreclosure-writ": 1})
    weapon("Geode-Steel Tachi", "katana", 66, "katana_juzumaru", KATANA, 205, {"dex": 6, "crit_rate": 2}, "Quartz threads through the steel like frozen light.")
    recipe(c, "Geode-Steel Tachi", 78, FIRE, {"geode-steel-ingot": 3, "quartz-sliver": 2})
    weapon("Tidebreaker Greatsword", "greatsword", 72, "greatsword_icewraith", GREAT, 410, {"str": 8, "attack": 12}, "It parts water the way a decision parts a room.")
    recipe(c, "Tidebreaker Greatsword", 82, FIRE, {"shell-steel-ingot": 4, "anchor-link": 4, "pearl-grit": 3})
    weapon("Wellspring Blade", "sword", 88, "w_sword_swift_blade", SWORD, 204, {"str": 9, "dex": 7, "haste": 4}, "Forged at the still point; it is already where it is going.")
    recipe(c, "Wellspring Blade", 96, FIRE, {"ward-steel-ingot": 3, "cube-splinter": 3, "chrono-filament": 1})
    # goldsmithing
    c = "goldsmithing"
    acc("Pearl-Grit Earring", ["earl", "earr"], 56, {"mnd": 4, "magic_defense_bonus": 6, "hp": 30}, "ear_mage", desc="A pearl no larger than a grain, said to hold a whole tide.")
    recipe(c, "Pearl-Grit Earring", 60, FIRE, {"silver-ingot": 1, "pearl-grit": 2})
    acc("Brine Pearl Pendant", ["neck"], 58, {"vit": 5, "magic_defense_bonus": 10, "defense": 10, "mp": 40}, "neck_choker_dawn", desc="Cold even in the sun.")
    recipe(c, "Brine Pearl Pendant", 64, FIRE, {"gold-ingot": 1, "brine-pearl": 2})
    acc("Foxfire Ring", ["ringl", "ringr"], 66, {"agi": 5, "evasion": 12, "magic_attack_bonus": 8}, "ring_magic_a01", desc="A small blue flame that does not burn, and does not go out.")
    recipe(c, "Foxfire Ring", 72, FIRE, {"gold-ingot": 1, "foxfire-wick": 2})
    acc("Hospitality Token Band", ["ringl", "ringr"], 68, {"chr": 6, "mnd": 5, "enmity": -6, "hp": 40}, "ring_kings_alibi", desc="Accepted anywhere the Yokai keep house.")
    recipe(c, "Hospitality Token Band", 76, FIRE, {"gold-ingot": 2, "hospitality-token": 3})
    acc("Cube-Splinter Earring", ["earl", "earr"], 86, {"int": 6, "mnd": 6, "fast_cast": 4, "haste": 3}, "earring_jordan_01", desc="A sliver of the Cube, set in silver. It is always about to be a different shape.")
    recipe(c, "Cube-Splinter Earring", 92, FIRE, {"gold-ingot": 2, "cube-splinter": 2})
    acc("Chrono-Filament Band", ["ringl", "ringr"], 92, {"dex": 8, "agi": 8, "haste": 5, "crit_rate": 4, "accuracy": 14}, "ring_loki01", desc="A ring drawn from a single thread of time. It tightens when you hesitate.")
    recipe(c, "Chrono-Filament Band", 98, FIRE, {"gold-ingot": 2, "chrono-filament": 2, "paradox-dust": 1})
    # woodworking
    c = "woodworking"
    weapon("Torii Staff", "staff", 60, "staff_brass", STAFF, 190, {"mnd": 7, "int": 6, "magic_defense_bonus": 6}, "A gate you carry. Every spell passes through it first.")
    recipe(c, "Torii Staff", 66, WIND, {"ridge-pine-planks": 3, "torii-lacquer": 2, "prayer-slip": 2})
    weapon("Tengu Longbow", "bow", 68, "bow_gorgon_01", BOW, 300, {"agi": 8, "ranged_accuracy": 12}, "The string hums a single, very rude note.")
    recipe(c, "Tengu Longbow", 74, WIND, {"ridge-pine-planks": 3, "tengu-feather": 3, "weaver-silk": 2})
    weapon("Teakettle Rod", "staff", 74, "staff_shepherd_01", STAFF, 192, {"mnd": 9, "int": 9, "mp_regen": 2}, "It whistles when a spell is about to land.")
    recipe(c, "Teakettle Rod", 80, WIND, {"moor-oak-planks": 3, "teapot-shard": 3, "hospitality-token": 2})
    # leathercraft
    c = "leathercraft"
    armor("Monkey-Fur Vest", "body", 56, "body_leather", LIGHT, {"agi": 5, "evasion": 12, "defense": 6}, "Warm, springy and faintly smug.")
    recipe(c, "Monkey-Fur Vest", 62, THUNDER, {"monkey-fur": 4, "cured-badger-hide": 2})
    armor("Kappa-Shell Boots", "feet", 60, "feet_leather", LIGHT, {"vit": 4, "agi": 3, "evasion": 8}, "Waterproof, and a very little bit rude about it.")
    recipe(c, "Kappa-Shell Boots", 66, THUNDER, {"kappa-shell": 2, "mini-bike-leather": 2})
    armor("Wasp-Wing Jerkin", "body", 72, "body_leather", LIGHT, {"agi": 8, "evasion": 18, "haste": 3}, "Layers of translucent wing, stitched like roof tiles.")
    recipe(c, "Wasp-Wing Jerkin", 80, THUNDER, {"wasp-wing": 4, "rimefox-leather": 3})
    # clothcraft
    c = "clothcraft"
    armor("Pilgrim Cassock", "body", 54, "body_robe", ROBE, {"mnd": 6, "magic_defense_bonus": 8}, "Plain grey wool. It remembers every shrine.")
    recipe(c, "Pilgrim Cassock", 60, WIND, {"spider-silk-cloth": 4, "prayer-slip": 3})
    armor("Weaver-Silk Robe", "body", 72, "robe_simple_01", ROBE, {"int": 9, "mnd": 6, "magic_attack_bonus": 8, "evasion": 8}, "Spun by the cliffs, woven by someone who is not entirely sure who.")
    recipe(c, "Weaver-Silk Robe", 78, WIND, {"weaver-silk": 5, "wraith-cloth": 2})
    armor("Foxfire Kimono", "body", 78, "robe_crimson_mdl", ROBE, {"int": 10, "mnd": 8, "magic_attack_bonus": 10, "fast_cast": 3}, "Blue flames dance on the hem. The wearer is never burned.")
    recipe(c, "Foxfire Kimono", 84, WIND, {"weaver-silk": 4, "foxfire-wick": 3, "shrine-greens": 2})
    armor("Wellspring Vestments", "body", 90, "robe_dark", ROBE, {"int": 13, "mnd": 13, "magic_attack_bonus": 14, "magic_defense_bonus": 12, "mp": 80}, "The hem is always damp. It is always, very slightly, the future.")
    recipe(c, "Wellspring Vestments", 94, WIND, {"wraith-cloth": 3, "chrono-filament": 2, "paradox-dust": 2})
    # bonecraft
    c = "bonecraft"
    weapon("Hag-Tooth Dagger", "dagger", 56, "dagger_kali_01", DAGGER, 152, {"dex": 6, "attack": 6}, "A tooth that remembers every bite.")
    recipe(c, "Hag-Tooth Dagger", 62, WATER, {"hag-tooth": 3, "pellet-bone": 2})
    weapon("Quartz Claws", "h2h", 64, "titanium_claws_mdl", H2H, 225, {"dex": 6, "str": 5, "crit_rate": 2}, "Quartz bonded to crawler mandible. They glitter when they hit.")
    recipe(c, "Quartz Claws", 74, WATER, {"quartz-sliver": 4, "crawler-mandible": 2, "bone-meal": 1})
    armor("Kappa-Shell Cuirass", "body", 66, "body_chain", HEAVY, {"vit": 7, "magic_defense_bonus": 8, "hp": 60}, "A kappa's shell, trimmed, lacquered and unwillingly donated.", heavy=True)
    recipe(c, "Kappa-Shell Cuirass", 70, WATER, {"kappa-shell": 5, "shell-glue": 2})
    # alchemy
    c = "alchemy"
    cons("Salt Tonic", "Brackish, sharp and invigorating. Restores MP.", model="item_ether")
    recipe(c, "Salt Tonic", 58, WATER, {"salt-crystal": 2, "spring-water": 1}, hq=False)
    cons("Brine Pearl Elixir", "Pearl dissolved in spring water. A great restoration of body and mind.", model="item_hipotion")
    recipe(c, "Brine Pearl Elixir", 68, WATER, {"brine-pearl": 2, "kelp-fiber": 1, "spring-water": 1}, hq=False)
    cons("Foxfire Lantern", "A lantern lit with fox-fire. Party regen while it burns.", stack=12)
    recipe(c, "Foxfire Lantern", 72, LIGHTC, {"foxfire-wick": 2, "lamp-wick": 1, "ward-paper": 1}, hq=False)
    cons("Paradox Dust Bomb", "A twist of paradox dust. Thrown, it detonates a moment before you throw it.", stack=12)
    recipe(c, "Paradox Dust Bomb", 88, DARK, {"paradox-dust": 2, "ward-ink": 1}, hq=False)
    # cooking
    c = "cooking"
    food("Salt-Baked Carp", "Baked in a salt crust until the crust is the best part.", {"STR": 6, "VIT": 5, "HP": 120}, 45)
    recipe(c, "Salt-Baked Carp", 56, FIRE, {"fish-carp": 1, "salt-crystal": 2, "brine-salt": 1}, hq=False)
    food("Kappa Cucumber Roll", "A tight roll of rice and brined cucumber. Kappa-approved.", {"DEX": 7, "AGI": 6}, 45)
    recipe(c, "Kappa Cucumber Roll", 62, FIRE, {"tanuki-rice": 1, "cucumber-brine": 1, "fish-eel": 1}, hq=False)
    food("Tidepool Stew", "Everything the tide left behind, simmered with great tenderness.", {"VIT": 8, "MND": 6, "HP": 160}, 45)
    recipe(c, "Tidepool Stew", 66, FIRE, {"anemone-tendril": 2, "stock": 1, "kelp-fiber": 1}, hq=False)
    food("Tanuki Tea Ceremony", "Every cup is a contract. Every contract is a kindness.", {"INT": 8, "MND": 8, "MP": 150}, 60)
    recipe(c, "Tanuki Tea Ceremony", 72, FIRE, {"hospitality-token": 1, "spring-water": 1, "shrine-greens": 2}, hq=False)
    food("Paradox Pie", "Baked yesterday. Eaten tomorrow. Delicious, always, already.", {"STR": 9, "DEX": 9, "VIT": 9, "AGI": 9, "INT": 9, "MND": 9, "HP": 200, "MP": 150}, 60)
    recipe(c, "Paradox Pie", 92, FIRE, {"dough": 2, "tidewater-vial": 1, "paradox-dust": 1}, hq=False)

# ---------------------------------------------------------------- vendors
VENDOR_STOCK = {
    # npc id -> [(item slug, price)]
    "quartermaster": [("fire-crystal", 120), ("water-crystal", 120), ("wind-crystal", 120), ("earth-crystal", 120),
                      ("ice-crystal", 120), ("thunder-crystal", 120), ("ash-lumber", 60), ("party-store-flour", 25),
                      ("tanuki-rice", 30), ("brine-salt", 20), ("spring-water", 15), ("shrine-greens", 35)],
    "guildmaster": [("fire-crystal", 120), ("water-crystal", 120), ("wind-crystal", 120), ("ice-crystal", 120),
                    ("thunder-crystal", 120), ("ash-lumber", 60), ("party-store-flour", 25), ("tanuki-rice", 30),
                    ("brine-salt", 20), ("spring-water", 15), ("shrine-greens", 35)],
    "customs-clerk-obe": [("fire-crystal", 130), ("water-crystal", 130), ("wind-crystal", 130), ("earth-crystal", 130),
                          ("ice-crystal", 130), ("thunder-crystal", 130), ("light-crystal", 190), ("dark-crystal", 190),
                          ("spring-water", 18), ("brine-salt", 22), ("tanuki-rice", 32), ("lamp-wick", 42)],
    "wren-9": [("heather-lumber", 90), ("lamp-wick", 40), ("light-crystal", 180), ("spring-water", 15)],
    "pellet-reader-moss": [("reed-lumber", 100), ("spring-water", 15), ("dark-crystal", 180)],
    "roost-keeper-orla": [("dark-crystal", 180), ("lamp-wick", 40)],
    "eastwind-quartermaster-sable": [("ridge-pine-lumber", 140), ("ice-crystal", 130), ("thunder-crystal", 130)],
    "moor-footnoter-hester": [("moor-oak-lumber", 170), ("dark-crystal", 180), ("light-crystal", 180)],
    "stacks-archivist-quill": [("ink-vial", 90), ("lamp-wick", 40)],
}

# ------------------------------------------- starter + rare-drop tier (founder 2026-11-28)
# "ADD SOME BASIC DROPS AND CRAFTABLE ITEMS I NEED PROGRESSION ALL I HAVE IS A SWORD THERE ARE RARE
# DROPS THAT MIGHT NOT BE RIGGED UP". Before this, every first-zone drop (worm sinew, rabbit hide,
# bone chip, bat wing, mouse whisker, owl pellet, vole pelt) and every legacy NM drop (Wyrmund,
# Lady Sanguine, the Sunderworm brood, the Owl Token ~45 NMs drop) fed no recipe at all.
def starter_and_rare():
    # intermediates
    mat("Cured Rabbit Hide", "A small, soft cured hide. Every adventurer's first leather.")
    recipe("leathercraft", "Cured Rabbit Hide", 1, EARTH, {"rabbit-hide": 2}, hq=False)
    mat("Sinew Thread", "Worm sinew twisted into a tough, slightly damp thread.")
    recipe("clothcraft", "Sinew Thread", 1, WIND, {"worm-sinew": 2}, yield_=2, hq=False)
    # starter gear (lv 2-6): beats the starting Sword's slot coverage, not its damage
    armor("Rabbit-Hide Cap", "head", 2, "head_leather", HEAVY + LIGHT, desc="Ears optional.")
    recipe("leathercraft", "Rabbit-Hide Cap", 3, EARTH, {"cured-rabbit-hide": 1, "sinew-thread": 1})
    armor("Rabbit-Hide Mitts", "hand-l", 2, "hands_leather", HEAVY + LIGHT + ROBE)
    recipe("leathercraft", "Rabbit-Hide Mitts", 3, EARTH, {"cured-rabbit-hide": 1})
    armor("Rabbit-Hide Jerkin", "body", 3, "body_leather", HEAVY + LIGHT + ROBE, {"agi": 1})
    recipe("leathercraft", "Rabbit-Hide Jerkin", 5, EARTH, {"cured-rabbit-hide": 2, "sinew-thread": 1})
    armor("Vole-Fur Boots", "feet", 6, "feet_leather", HEAVY + LIGHT + ROBE, {"agi": 1}, "Warm, and they squeak.")
    recipe("leathercraft", "Vole-Fur Boots", 8, EARTH, {"vole-pelt": 2, "sinew-thread": 1})
    weapon("Bone-Chip Knife", "dagger", 3, "dagger_basic", DAGGER, 164, desc="Skeleton leavings lashed to a handle.")
    recipe("bonecraft", "Bone-Chip Knife", 3, WATER, {"bone-chip": 3, "sinew-thread": 1})
    weapon("Bone-Chip Hatchet", "axe", 4, "axe_hand", AXE, 252)
    recipe("bonecraft", "Bone-Chip Hatchet", 5, WATER, {"bone-chip": 4, "ash-planks": 1})
    weapon("Sinew Shortbow", "bow", 4, "bow_simple", BOW, 288)
    recipe("woodworking", "Sinew Shortbow", 5, WIND, {"ash-planks": 1, "sinew-thread": 2})
    acc("Whisker Earring", ["ear-l", "ear-r"], 4, {"dex": 1, "accuracy": 2}, "ear_spike", desc="It twitches when something is near.")
    recipe("bonecraft", "Whisker Earring", 5, WATER, {"mouse-whisker": 3, "bone-chip": 1})
    acc("Pellet Charm", ["neck"], 6, {"mnd": 1, "int": 1, "hp": 8}, "necklace_bone", ROBE + LIGHT + HEAVY, "An owl pellet, cleaned, and strung. Mostly cleaned.")
    recipe("bonecraft", "Pellet Charm", 7, WATER, {"owl-pellet": 3, "sinew-thread": 1})
    acc("Bat-Wing Cape", ["back"], 5, {"agi": 1, "evasion": 3}, "cape_yellow_01", desc="It flaps without wind.")
    recipe("clothcraft", "Bat-Wing Cape", 7, WIND, {"bat-wing": 3, "sinew-thread": 1})

    # rare: Wyrmund the Worm King (meadow NM)
    armor("Wyrmund's Carapace", "body", 10, "body_chain", HEAVY, {"vit": 2, "hp": 20}, "The Worm King's own shell, hammered flat. It still flexes.", heavy=True)
    recipe("blacksmith", "Wyrmund's Carapace", 14, FIRE, {"nm-worm-shell": 1, "copper-ingot": 2, "king-sinew": 1})
    weapon("King-Sinew Bow", "bow", 10, "bow_simple", BOW, 276, {"agi": 2}, "Strung with a sinew that once pulled a king through the earth.")
    recipe("woodworking", "King-Sinew Bow", 12, WIND, {"king-sinew": 1, "ash-planks": 2})
    # rare: Lady Sanguine (swamp NM)
    weapon("Sanguine Fang", "dagger", 12, "dagger_kali_01", DAGGER, 150, {"dex": 2, "hp": 10}, "A leech fang that is always, faintly, wet.")
    recipe("bonecraft", "Sanguine Fang", 15, WATER, {"nm-leech-fang": 1, "marsh-blood": 1, "bone-chip": 2})
    acc("Sanguine Choker", ["neck"], 12, {"vit": 2, "hp": 15}, "necklace_bone", desc="Lady Sanguine's blood, sealed in glass.")
    recipe("alchemy", "Sanguine Choker", 15, WATER, {"marsh-blood": 2, "sinew-thread": 1})
    # HQ crystals: crack one open for a handful of ordinary crystals
    recipe("alchemy", "Earth Crystal", 4, EARTH, {"earth-crystal-hq": 1}, yield_=5, hq=False, name="Crack Earth Crystal (HQ)")
    recipes[-1]["id"] = "crack-earth-crystal-hq"
    recipe("alchemy", "Water Crystal", 4, WATER, {"water-crystal-hq": 1}, yield_=5, hq=False, name="Crack Water Crystal (HQ)")
    recipes[-1]["id"] = "crack-water-crystal-hq"
    # rare: the Sunderworm brood (crisis boss)
    armor("Sunderworm Plate", "body", 28, "body_plate_knight", HEAVY, {"vit": 4, "hp": 40}, "Carapace plates riveted to iron. It hums when the ground shakes.", heavy=True)
    recipe("blacksmith", "Sunderworm Plate", 36, FIRE, {"sunderworm-carapace": 3, "iron-ingot": 2})
    armor("Brood-Shell Helm", "head", 32, "helm_bone_plate_mk1", HEAVY, {"vit": 3, "hp": 25}, heavy=True)
    recipe("blacksmith", "Brood-Shell Helm", 40, FIRE, {"sunderworm-carapace-hq": 1, "iron-ingot": 1})
    acc("Sunderworm Core Ring", ["ring-l", "ring-r"], 32, {"str": 3, "vit": 3, "hp": 30}, "ring_gold", desc="The brood's heart, still warm, set in silver.")
    recipe("goldsmithing", "Sunderworm Core Ring", 42, FIRE, {"nm-sunderworm-core": 1, "silver-ingot": 1})
    # rare: the Owl Token (every Eastwind/Kuroshio NM drops one)
    acc("Owl-Token Signet", ["ring-l", "ring-r"], 15, {"accuracy": 5, "attack": 5}, "ring_gold", desc="Three NM tokens pressed into brass: proof you hunted.")
    recipe("goldsmithing", "Owl-Token Signet", 20, FIRE, {"nm-owl-token": 3, "quill-brass-ingot": 1})
    acc("Parliament Mantle", ["back"], 22, {"defense": 10, "agi": 2, "mnd": 2}, "cape_yellow_01", desc="Five Owl Tokens sewn into down. The owls know whose it is.")
    recipe("clothcraft", "Parliament Mantle", 28, WIND, {"nm-owl-token": 5, "down-cloth": 2})

# ------------------------------------------- SHANKPIT Archipelago (founder 2026-11-29)
# "ok im gonna drop a fat list of affordances can we add them to the game as items rare drops crafting materials whatever
# makes sense we are going to start shifting this towards shankpit archapelligo" -- the Big O Master Affordance List
# (docs/ARCHIPELAGO_ITEMS.md maps each affordance to what landed here and what is still a system to build).
# Drops go onto the coast and cave mobs that already exist (Handington Docks, Salt Flats, Tidepool Fields, the Sunken
# Chapel, Foreclosure Anchorage, the Geode Mines); ARCH_DROPS is merged into data/mob_drops.json by item id, so rerun
# this script after gen_owl_zones.py / gen_dungeons.py (which rewrite whole tables).
ARCH_DROPS = []  # (mob kind, item slug, item name, chance)

def drop(kind, sl, chance):
    name = next(i["name"] for i in items if slug(i["name"]) == sl)
    ARCH_DROPS.append((kind, sl, name, chance))

def key(name, desc):
    return add(name, "key_item", model_id="item_stone_103", description=desc)

ALL = HEAVY + LIGHT + ROBE

def archipelago():
    # ---- raw: what the sea, the stacks and the wrecks give (dropped; seawater and pine tar sold on the docks)
    for n, d in [("Rusted Scrap Plate", "Torn red sheet metal off a dead hull. Rivet holes already punched."),
                 ("Hull Rivets", "A fistful of iron rivets, most of them still straight."),
                 ("Volcanic Sulfur", "Yellow crust scraped from a vent on a basalt stack. Gunpowder, flares, thermite."),
                 ("Basalt Chunk", "Dark sea-stack stone. Heavy, and it holds an edge."),
                 ("Seabird Guano", "Roost leavings. Saltpeter, if you are patient and do not breathe."),
                 ("Driftwood", "Sea-bleached timber. It floats, which is the whole point."),
                 ("Prison Cloth Scrap", "A strip of white jumpsuit, torn at the number. Bandage, wick or disguise."),
                 ("Seawater", "A stoppered cask of the sea. Undrinkable. Boil it for salt or distil it for water."),
                 ("Pine Tar", "Black, sticky and smells of a shipyard. Seals seams and burns dark.")]:
        mat(n, d)
    # ---- rare raw
    for n, d in [("Unfiled Convict Chain", "Wrist chain nobody ever filed off. It conducts, and it climbs wet rigging."),
                 ("Bell Clapper", "The iron tongue of a drowned chapel bell. It still wants to ring."),
                 ("Heliograph Glass", "A disc of mirror-flat salt glass. Catches the sun and throws it miles."),
                 ("Brass Diving Faceplate", "The window of a deep-water helm, the brass gone green."),
                 ("Exosuit Servo", "A rusted joint from a sealed walking suit. It only turns one way: forward."),
                 ("Spyglass Lens", "Ground glass from a brass spyglass. Reads draft depth at a mile.")]:
        mat(n, d, stack=4)
    key("Crown Cipher Ledger", "The Harbor Master's brass-bound ledger, carried for him by Admiral Vesper Foreclose: encrypted Crown shipping tables. Whoever reads it reads "
        "the empire's logistics.")

    # ---- intermediates
    for n, d in [("Sea Salt", "Boiled out of seawater. Cures rations so they keep on a long voyage."),
                 ("Distilled Water", "Fresh water from a salt still. The crew drinks this or nothing."),
                 ("Saltpeter", "Nitrate leached from guano. Half of gunpowder."),
                 ("Charcoal", "Burnt driftwood. The other half of gunpowder."),
                 ("Black Powder", "Saltpeter, sulfur and charcoal. Keep it dry."),
                 ("Pitch", "Pine tar cut with fish oil. Seals a hull, fuels a flare."),
                 ("Driftwood Planks", "Driftwood sawn flat. Patches, armor, rafts."),
                 ("Riveted Plate", "Scrap plate riveted double. A hull patch or a gauntlet."),
                 ("Sailcloth", "Kelp fibre woven tight. Sails, tarps, flags, coats."),
                 ("Rigging Line", "Kelp and tarred rope laid together. Rigging, lashings, grapples."),
                 ("Oil Wick", "Prison cloth soaked in fish oil. Lights a flare or a bomb.")]:
        mat(n, d)
    recipe("alchemy", "Sea Salt", 3, FIRE, {"seawater": 2}, yield_=2, hq=False)
    recipe("alchemy", "Distilled Water", 4, FIRE, {"seawater": 2}, hq=False)
    recipe("alchemy", "Saltpeter", 10, WATER, {"seabird-guano": 2}, hq=False)
    recipe("woodworking", "Charcoal", 4, FIRE, {"driftwood": 1}, yield_=2, hq=False)
    recipe("alchemy", "Black Powder", 16, FIRE, {"saltpeter": 1, "volcanic-sulfur": 1, "charcoal": 1}, yield_=2, hq=False)
    recipe("alchemy", "Pitch", 6, FIRE, {"pine-tar": 1, "fish-oil": 1}, yield_=2, hq=False)
    recipe("woodworking", "Driftwood Planks", 3, WIND, {"driftwood": 2}, hq=False)
    recipe("blacksmith", "Riveted Plate", 8, FIRE, {"rusted-scrap-plate": 2, "hull-rivets": 1}, hq=False)
    recipe("clothcraft", "Sailcloth", 6, WIND, {"kelp-fiber": 3}, hq=False)
    recipe("clothcraft", "Rigging Line", 5, WIND, {"kelp-fiber": 1, "tarred-rope": 1}, yield_=2, hq=False)
    recipe("clothcraft", "Oil Wick", 3, FIRE, {"prison-cloth-scrap": 1, "fish-oil": 1}, yield_=3, hq=False)

    # ---- consumables: patch, bail, signal, burn, blow up
    cons("Scrap Bandage", "Prison cloth torn into strips. Restores 40 HP.")
    recipe("clothcraft", "Scrap Bandage", 2, WIND, {"prison-cloth-scrap": 1}, yield_=3, hq=False)
    cons("Hull Patch Kit", "Riveted plate and a pot of pitch. Seals one breach below the waterline.", stack=6)
    recipe("blacksmith", "Hull Patch Kit", 12, FIRE, {"riveted-plate": 1, "pitch": 1}, hq=False)
    cons("Red Salt Flare", "Burns red. In the crew's code: supplies here.", stack=12)
    recipe("alchemy", "Red Salt Flare", 14, FIRE, {"black-powder": 1, "sea-salt": 1, "oil-wick": 1}, yield_=2, hq=False)
    cons("Yellow Sulfur Flare", "Burns yellow and stinks. In the crew's code: Crown sail on the horizon.", stack=12)
    recipe("alchemy", "Yellow Sulfur Flare", 14, FIRE, {"black-powder": 1, "volcanic-sulfur": 1, "oil-wick": 1}, yield_=2, hq=False)
    cons("Black Tar Flare", "Thick black smoke, no light. In the crew's code: scatter.", stack=12)
    recipe("alchemy", "Black Tar Flare", 14, FIRE, {"black-powder": 1, "pitch": 1, "oil-wick": 1}, yield_=2, hq=False)
    cons("Thermite Charge", "Packed scrap and sulfur. Melts locks, hinges and rigging.", stack=6)
    recipe("alchemy", "Thermite Charge", 30, FIRE, {"rusted-scrap-plate": 1, "volcanic-sulfur": 2, "black-powder": 1}, hq=False)
    cons("Powder Keg Bomb", "A small keg, a wick, and a lot of faith. Blows open crates, bulkheads and ground.", stack=6)
    recipe("alchemy", "Powder Keg Bomb", 24, FIRE, {"black-powder": 2, "driftwood-planks": 1, "oil-wick": 1}, hq=False)

    # ---- tools: the raft's own kit (key items; the systems that read them are cards, see the doc)
    key("Bilge Pump", "A hand pump and a hose. Bail faster than you sink.")
    recipe("blacksmith", "Bilge Pump", 18, FIRE, {"riveted-plate": 1, "driftwood-planks": 1, "rigging-line": 1}, hq=False)
    key("Rain Tarp", "Pitched sailcloth with a spout. Catches a squall into a barrel.")
    recipe("clothcraft", "Rain Tarp", 10, WIND, {"sailcloth": 2, "pitch": 1}, hq=False)
    key("Grapple Hook", "Three iron tines on a coil of line. Board, tow, tether, climb.")
    recipe("blacksmith", "Grapple Hook", 15, FIRE, {"iron-ingot": 1, "rigging-line": 2}, hq=False)
    key("Signal Flag Set", "Coloured squares for the yardarm. The crew reads them; the Crown sees laundry.")
    recipe("clothcraft", "Signal Flag Set", 12, WIND, {"sailcloth": 2, "fish-oil": 1}, hq=False)
    key("Unseen Atlas", "A blank reef chart in ward ink. The channels the Crown calls impassable go in here.")
    recipe("clothcraft", "Unseen Atlas", 20, DARK, {"stale-ledger-page": 3, "ward-ink": 1}, hq=False)

    # ---- food: salt is the empire
    food("Salt-Cured Ration", "Fish packed in sea salt. Keeps for a voyage.", {"VIT": 2, "HP": 30}, 120)
    recipe("cooking", "Salt-Cured Ration", 6, FIRE, {"fish-carp": 1, "sea-salt": 1}, yield_=2, hq=False)
    food("Ship's Hardtack", "A biscuit that will outlive you. Sea salt, flour and still water.", {"VIT": 1, "HP": 20}, 180)
    recipe("cooking", "Ship's Hardtack", 4, FIRE, {"party-store-flour": 1, "distilled-water": 1, "sea-salt": 1}, yield_=3, hq=False)
    food("Brine-Pickled Eel", "Eel in salt and still water. Sour, strong, and it keeps.", {"STR": 3, "VIT": 3, "HP": 30}, 90)
    recipe("cooking", "Brine-Pickled Eel", 22, FIRE, {"fish-eel": 1, "sea-salt": 1, "distilled-water": 1}, hq=False)

    # ---- the crew's kit (section 3 of the affordance list)
    B = "blacksmith"
    # Rust-Link
    weapon("Unfiled Chain Wraps", "h2h", 14, "h2h_heavy_claws_01", H2H + ["WAR", "THF"], 400, {"vit": 1},
           "Wrist chains wrapped as knuckles: whip, grapple and climb. They conduct a charge.")
    recipe(B, "Unfiled Chain Wraps", 18, FIRE, {"unfiled-convict-chain": 1, "iron-ingot": 1})
    armor("Riveted Forearm Gauntlet", "hand-l", 12, "hands_knuckles", HEAVY + LIGHT, {"vit": 1},
          "One plated arm to deflect, one bare arm to be fast.")
    recipe(B, "Riveted Forearm Gauntlet", 14, FIRE, {"riveted-plate": 1, "hull-rivets": 1})
    armor("Brace Knee Plate", "legs", 12, "legs_chain", HEAVY + LIGHT, {"agi": 1}, "Kneel, slide, brace.")
    recipe(B, "Brace Knee Plate", 15, FIRE, {"riveted-plate": 2})
    armor("Convict Jumpsuit", "body", 4, "body_novice", ALL, {"hp": 6},
          "Torn white prison issue. Crown patrols know exactly what it means.")
    recipe("clothcraft", "Convict Jumpsuit", 4, WIND, {"prison-cloth-scrap": 3})
    # Prop-Wash
    weapon("Outboard Pry-Axe", "axe", 18, "axe_hand", AXE + ["THF", "PUP"], 300, {"str": 1},
           "An outboard blade on a pry bar. Bulkheads, mooring lines, hatches, heads.", slots=["main"])
    recipe(B, "Outboard Pry-Axe", 22, FIRE, {"riveted-plate": 2, "iron-ingot": 1, "driftwood-planks": 1})
    armor("Aviator Goggles", "head", 10, "head_leather", ALL, {"accuracy": 2}, "Spray, smoke and ash stay out.")
    recipe("leathercraft", "Aviator Goggles", 12, EARTH, {"quartz-sliver": 1, "eel-skin": 1})
    armor("Fingerless Grip Gloves", "hand-l", 8, "hands_leather", ALL, {"dex": 1}, "Wet rigging, throttles, valves.")
    recipe("leathercraft", "Fingerless Grip Gloves", 9, EARTH, {"eel-skin": 2})
    armor("High-Vis Utility Vest", "body", 10, "body_rugged", HEAVY + LIGHT, {"agi": 1},
          "Yellow, pocketed, and you can see it through fog.")
    recipe("clothcraft", "High-Vis Utility Vest", 12, WIND, {"sailcloth": 2, "rigging-line": 1})
    # Splinter
    weapon("Long-Arm Rifle", "bow", 20, "bow_composite", BOW, 480, {"ranged_accuracy": 3},
           "Steadier braced on a mast, a yardarm or a rock.")
    recipe(B, "Long-Arm Rifle", 24, FIRE, {"iron-ingot": 2, "driftwood-planks": 1, "black-powder": 1})
    armor("Squall Face-Wrap", "head", 14, "head_rugged", LIGHT + ROBE, {"evasion": 3},
          "Hood and wrap: no face for the bounty boards, no sulfur in the lungs.")
    recipe("clothcraft", "Squall Face-Wrap", 15, WIND, {"sailcloth": 1, "kelp-fiber": 2})
    acc("Multi-Pouch Bandolier", ["waist"], 16, {"ranged_accuracy": 4, "store_tp": 2}, "waist_sash", ALL,
        "More pockets than anyone needs. Splinter needs them.")
    recipe("leathercraft", "Multi-Pouch Bandolier", 18, EARTH, {"eel-skin": 2, "rigging-line": 1})
    # Brine-Gargler
    armor("Ship's Bell Shield", "off", 22, "helm_turtle_01", HEAVY, {"vit": 2},
          "A cast-iron bell on a strap. Stops buckshot; rung, it cuts through a storm.", heavy=True)
    recipe(B, "Ship's Bell Shield", 26, FIRE, {"bell-clapper": 1, "copper-ingot": 3, "anchor-link": 1})
    weapon("Flare Pistol", "bow", 16, "bow_simple", BOW + ["BRD", "THF"], 420, {"accuracy": 2},
           "Lights oil slicks, blinds night eyes, talks to ships over the horizon.")
    recipe(B, "Flare Pistol", 18, FIRE, {"copper-ingot": 2, "black-powder": 1})
    armor("Foul-Weather Coat", "body", 18, "body_rugged", ALL, {"vit": 2, "hp": 15},
          "Waxed sailcloth to the shins. Cold spray runs off it.")
    recipe("leathercraft", "Foul-Weather Coat", 20, EARTH, {"sailcloth": 2, "pitch": 1})
    armor("Knit Watch Beanie", "head", 6, "head_novice", ALL, {"hp": 8}, "Warm ears in a squall.")
    recipe("clothcraft", "Knit Watch Beanie", 6, WIND, {"kelp-fiber": 2})
    # Keel-Scum, Rat-Bite, The Driftwood
    weapon("Sharpened Boat-Hook", "axe", 12, "axe_hand", ["DRG", "WAR", "THF", "COR"], 320, {"accuracy": 2},
           "Pull them off the rail into deep water, or pull yourself onto a passing hull.", slots=["main"])
    recipe(B, "Sharpened Boat-Hook", 13, FIRE, {"iron-ingot": 1, "driftwood-planks": 1})
    weapon("Bilge Rat Dagger", "dagger", 10, "dagger_basic", DAGGER, 170, {"agi": 1}, "Low, under the bayonet, at the ankle.")
    recipe(B, "Bilge Rat Dagger", 10, FIRE, {"rusted-scrap-plate": 1, "rat-tail": 2})
    armor("Driftwood Plank Armor", "body", 14, "body_chain", HEAVY, {"hp": 20},
          "Lashed sea-wood. Heavy on land, and you will never sink.", heavy=True)
    recipe("woodworking", "Driftwood Plank Armor", 16, WIND, {"driftwood-planks": 3, "rigging-line": 1})
    weapon("Basalt Mining Pick", "axe", 12, "axe_hand", AXE + ["THF"], 330, {"str": 1},
           "Breaks coral, opens ore on the volcanic beaches.", slots=["main"])
    recipe(B, "Basalt Mining Pick", 14, FIRE, {"basalt-chunk": 2, "iron-ingot": 1, "driftwood-planks": 1})
    # Raid and Skiff Crew
    weapon("Squall Cutlass", "sword", 24, "sabre_01", SWORD, 236, {"chr": 1}, "Typhoon's blade. Salting the deck.")
    recipe(B, "Squall Cutlass", 28, FIRE, {"iron-ingot": 2, "riveted-plate": 1})
    acc("Brass Megaphone", ["neck"], 20, {"chr": 3, "enmity": 3}, "neck_priestess_charm", ALL,
        "Carries a voice across a squall. Orders, threats, and orders that are not yours to give.")
    recipe("goldsmithing", "Brass Megaphone", 22, FIRE, {"quill-brass-ingot": 2, "gull-feather": 1})
    acc("Brass Spyglass", ["waist"], 22, {"ranged_accuracy": 5, "accuracy": 3}, "waist_belt_life", ALL,
        "Riptide's. Marks a ship's draft and the current under it.")
    recipe("goldsmithing", "Brass Spyglass", 26, FIRE, {"spyglass-lens": 1, "quill-brass-ingot": 1})
    armor("Rusted Exosuit Shell", "body", 36, "body_plate_knight", HEAVY, {"vit": 5, "hp": 50},
          "King-Crab's suit. Walks the reef floor. Has no reverse.", heavy=True)
    recipe(B, "Rusted Exosuit Shell", 42, FIRE, {"exosuit-servo": 1, "riveted-plate": 3, "iron-ingot": 2})
    armor("Gunner's Sun Visor", "head", 20, "head_rugged", ALL, {"ranged_accuracy": 4}, "Sunstroke never squints.")
    recipe("leathercraft", "Gunner's Sun Visor", 21, EARTH, {"eel-skin": 1, "quartz-sliver": 1})
    # Tavern and Heavy Specialists
    weapon("Piston Wrench", "axe", 20, "axe_hand", AXE + ["PUP"], 310, {"vit": 1},
           "Spark-Plug's. Restarts a stalled engine, or a stalled argument.", slots=["main"])
    recipe(B, "Piston Wrench", 22, FIRE, {"riveted-plate": 1, "iron-ingot": 2})
    weapon("Spiked Trench Club", "axe", 22, "axe_hand", AXE, 340, {"str": 2}, "Cupcake's. Doors are a suggestion.",
           slots=["main"])
    recipe(B, "Spiked Trench Club", 24, FIRE, {"driftwood-planks": 1, "hull-rivets": 3})
    armor("Butcher's Apron", "body", 16, "pink_apron_model", HEAVY + LIGHT, {"str": 2}, "Stained. Do not ask with what.")
    recipe("leathercraft", "Butcher's Apron", 17, EARTH, {"eel-skin": 2})
    acc("Coiled Rope Harness", ["waist"], 18, {"agi": 2, "evasion": 3}, "waist_sash", ALL,
        "Keel-Hauler's. Clip on and go down a cliff or a hull.")
    recipe("clothcraft", "Coiled Rope Harness", 19, WIND, {"rigging-line": 3})
    armor("Oilskin Trench Coat", "body", 26, "body_wizcoat", LIGHT + ROBE, {"evasion": 5, "agi": 2},
          "Tallow's. Slick: hard to grab, harder to pin.")
    recipe("leathercraft", "Oilskin Trench Coat", 30, EARTH, {"eel-skin": 3, "fish-oil": 2})
    weapon("Anchor Maul", "greatsword", 30, "greatsword_icewraith", GREAT, 480, {"vit": 2},
           "Meat-Hook's anchor on a chain. Sweeps a deck; dropped overboard, turns a boat on a coin.")
    recipe(B, "Anchor Maul", 34, FIRE, {"anchor-link": 4, "iron-ingot": 2})
    acc("Stacked Deck", ["ring-l", "ring-r"], 20, {"crit_rate": 3, "dex": 2}, "ring_glass_01", ALL,
        "Jackpot's. The locked room always has a little more in it.")
    # New Challengers
    armor("Brass Diving Helm", "head", 30, "helm_turtle_01", HEAVY, {"vit": 3, "hp": 25, "magic_defense_bonus": 2},
          "A deep-water helm. Long breaths on the reef floor.", heavy=True)
    recipe("goldsmithing", "Brass Diving Helm", 34, FIRE, {"brass-diving-faceplate": 1, "quill-brass-ingot": 2, "eel-skin": 1})
    weapon("Shock Harpoon", "bow", 28, "bow_composite", BOW, 500, {"ranged_attack": 4},
           "Tethers to a hull and puts a charge down the line.")
    recipe(B, "Shock Harpoon", 32, THUNDER, {"iron-ingot": 2, "rigging-line": 2})
    acc("Mirror Compass", ["ear-l", "ear-r"], 18, {"accuracy": 3, "evasion": 2}, "ear_mage", ALL,
        "A heliograph in a compass case: Morse by sunlight, no radio to intercept.")
    recipe("goldsmithing", "Mirror Compass", 20, FIRE, {"heliograph-glass": 1, "copper-ingot": 1})
    weapon("Silent Crossbow", "bow", 18, "bow_simple", BOW + ["THF", "NIN"], 400, {"agi": 1}, "No flash, no report.")
    recipe("woodworking", "Silent Crossbow", 20, WIND, {"driftwood-planks": 2, "rigging-line": 1})

    # ---- where it drops (chance per kill)
    for kind, sl, ch in [
            ("anchor-wight", "rusted-scrap-plate", .40), ("foreclosure-bailiff", "rusted-scrap-plate", .25),
            ("No Foreclosure, the Crustocrat", "rusted-scrap-plate", .60),
            ("anchor-wight", "hull-rivets", .35), ("quay-rat", "hull-rivets", .25),
            ("brine-scorpion", "volcanic-sulfur", .35), ("glass-lizard", "volcanic-sulfur", .30), ("quartz-crawler", "volcanic-sulfur", .20),
            ("geode-beetle", "basalt-chunk", .35), ("quartz-crawler", "basalt-chunk", .30), ("sea-hag", "basalt-chunk", .15),
            ("customs-gull", "seabird-guano", .40), ("cormorant", "seabird-guano", .40),
            ("tidepool-crab", "driftwood", .35), ("mud-skipper", "driftwood", .35), ("dock-crab", "driftwood", .25),
            ("foreclosure-bailiff", "prison-cloth-scrap", .30), ("quay-rat", "prison-cloth-scrap", .15),
            # rare
            ("anchor-wight", "unfiled-convict-chain", .05),
            ("drowned-choirboy", "bell-clapper", .04), ("shell-sexton", "bell-clapper", .04),
            ("glass-lizard", "heliograph-glass", .05), ("Dame Halite", "heliograph-glass", .30),
            ("Cardinal Brinewright", "brass-diving-faceplate", .20),
            ("No Foreclosure, the Crustocrat", "exosuit-servo", .15),
            ("ledger-eel", "spyglass-lens", .06), ("Admiral Vesper Foreclose", "spyglass-lens", .25),
            ("Admiral Vesper Foreclose", "crown-cipher-ledger", .05),
            ("leaf-bandit", "stacked-deck", .03)]:
        drop(kind, sl, ch)

ARCH_VENDOR = {"customs-clerk-obe": [("seawater", 4), ("pine-tar", 35)], "quartermaster": [("seawater", 4)]}

def merge_arch_drops():
    tables = json.load(open(P("data/mob_drops.json")))
    owned = {sl for _, sl, _, _ in ARCH_DROPS}
    for t in tables:
        t["items"] = [i for i in t["items"] if i["id"] not in owned]
    by_kind = {}
    for t in tables:
        by_kind.setdefault(t["kind"].lower(), []).append(t)
    for kind, sl, name, ch in ARCH_DROPS:
        hit = by_kind.get(kind.lower())
        assert hit, f"archipelago drop on unknown mob kind {kind!r}"
        for t in hit:  # some kinds have a table per zone row; every one of them drops it
            t["items"].append({"id": sl, "name": name, "drop_chance": ch})
    json.dump(tables, open(P("data/mob_drops.json"), "w"), indent=2, ensure_ascii=False)
    open(P("data/mob_drops.json"), "a").write("\n")

def main():
    load_stable()
    build_materials()
    build_crystals()
    build_raw()
    blacksmith(); goldsmith(); woodworking(); leathercraft(); clothcraft(); bonecraft(); alchemy(); cooking()
    continent_crafts()
    starter_and_rare()
    archipelago()
    for npc, stock in ARCH_VENDOR.items():
        VENDOR_STOCK[npc] = [s for s in VENDOR_STOCK.get(npc, []) if s[0] not in {x for x, _ in stock}] + stock
    merge_arch_drops()

    # items.json
    existing = json.load(open(P("data/items.json")))
    existing = [i for i in existing if not (OWN_LO <= i["id"] < OWN_HI)]
    have_names = {i["name"] for i in existing}
    # Dark Crystal might already exist; never duplicate a name outside our range
    items_out = [i for i in items if i["name"] not in have_names]
    json.dump(fix_slots(existing + items_out), open(P("data/items.json"), "w"), indent=2, ensure_ascii=False)
    open(P("data/items.json"), "a").write("\n")

    # recipes.json (ids unique)
    seen = set()
    for r in recipes:
        assert r["id"] not in seen, r["id"]
        seen.add(r["id"])
    json.dump(recipes, open(P("data/recipes.json"), "w"), indent=2, ensure_ascii=False)
    open(P("data/recipes.json"), "a").write("\n")

    # Go: vendor stock + foods
    g = ["// Code generated by scripts/gen_lore_items.py; DO NOT EDIT.\n", "package main\n", 'import "dragonsnshit/server/food"\n',
         "// This file sorts after owl_content_gen.go so these appends run after the vendor tables exist.", "func init() {"]
    for npc, stock in VENDOR_STOCK.items():
        for s, price in stock:
            g.append(f'\tnpcVendorCatalog["{npc}"] = append(npcVendorCatalog["{npc}"], VendorItem{{ID: "{s}", Price: {price}}})')
    g.append("}\n")
    g.append("// loreFoods are the cooked dishes; registered into the food registry at world init.")
    g.append("var loreFoods = []food.Food{")
    for sl, name, st, mins in FOODS:
        fields = ", ".join(f"{k}Bonus: {v}" for k, v in sorted(st.items()))
        g.append(f'\t{{ID: "{sl}", Name: "{name}", {fields}, Duration: {mins} * time.Minute}},')
    g.append("}\n")
    src = "\n".join(g).replace('import "dragonsnshit/server/food"', 'import (\n\t"time"\n\n\t"dragonsnshit/server/food"\n)')
    open(P("apps2/mud/zz_craft_content_gen.go"), "w").write(src)
    print("items", len(items_out), "recipes", len(recipes), "foods", len(FOODS))

if __name__ == "__main__":
    main()
