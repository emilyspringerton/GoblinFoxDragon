#!/usr/bin/env python3
"""tools/tag_druid_items.py -- add DRU to the `jobs` list of the items a Druid can use (data/items.json).

Founder 2026-11-30, the Druid job profile (Emily's revisions):
  - Weapons: no swords. Daggers are OK. (The draft adds clubs, staves and hand-to-hand; scythes if one ever exists.)
  - Armor: DRU is at home in leather armor and robes.
  - Gear tagging: DRU can't wear the strongest items. When adding DRU to existing items, leave it off PLD, DRK, RUN and WAR gear,
    and any similar heavy gear.

The rule, item by item (an item with no `jobs` list is already open to every job and is left alone):
  weapon     DRU iff its weapon_type is dagger, club, staff, h2h or scythe. Never a sword, greatsword, axe, katana, bow or instrument.
  armor /    never if the name says heavy (plate, mail, chain, helm, gauntlet, sabatons, greaves, hauberk, cuirass, iron, steel ...).
  accessory  otherwise DRU if any of:
               - it is leather, hide, fur or cloth by name (Leather Vest, Rabbit-Hide Cap, Silk Habit, any Robe);
               - it is for nearly everyone: its list has both mages (WHM, BLM) and heavy jobs (WAR) -- a ring or a cape, not "PLD gear";
               - it is light gear: at least four jobs, no more than a quarter of them heavy (WAR PLD DRK RUN SAM DRG). The
                 leather set every light melee job shares (BST DNC MNK NIN RNG THF, plus WAR) is light; gear shared by six
                 heavy jobs and ten light ones (bone caps, riveted gauntlets) is not.
             Gear for one to three jobs that is not leather or cloth by name stays theirs (a Bard's own, a Ninja Gi).

Idempotent: run it again after adding items. `--check` lists what would change and exits 1 if anything would.
"""
import json
import re
import sys
from pathlib import Path

ITEMS = Path(__file__).resolve().parent.parent / "data" / "items.json"

HEAVY_JOBS = {"WAR", "PLD", "DRK", "RUN", "SAM", "DRG"}
DRU_WEAPONS = {"dagger", "club", "staff", "h2h", "scythe"}
HEAVY_WORDS = re.compile(r"\b(plate|plated|mail|chain|chainmail|helm|helmet|gauntlets?|sabatons?|greaves|hauberk|cuirass|iron|steel|aegis|"
                         r"armet|brigandine|cuisses|tassets|knee plate|bone plate)\b", re.I)
LIGHT_WORDS = re.compile(r"(leather|hide|fur|skin|robe|silk|cloth|habit|cowl|linen|cotton|wool|jerkin|tunic|garb|cloak|cape|mantle|"
                         r"sash|hood|slippers|sandals|bark|reed|feather|plume|coat)", re.I)


def wants_dru(item):
    jobs = item.get("jobs") or []
    if not item.get("equip_slots") or not jobs or "DRU" in jobs:
        return False
    if item.get("category") == "weapon":
        return item.get("weapon_type") in DRU_WEAPONS
    name = item.get("name", "")
    if HEAVY_WORDS.search(name):
        return False
    js = set(jobs)
    if LIGHT_WORDS.search(name):
        return True
    if {"WHM", "BLM", "WAR"} <= js:
        return True
    return len(js) >= 4 and 4 * len(js & HEAVY_JOBS) <= len(js)


def main():
    check = "--check" in sys.argv[1:]
    raw = ITEMS.read_text(encoding="utf-8")
    items = json.loads(raw)
    changed = [it for it in items if wants_dru(it)]
    if check:
        for it in changed:
            print(f"{it['id']:5d} {it['name']}")
        print(f"{len(changed)} item(s) would gain DRU")
        sys.exit(1 if changed else 0)
    for it in changed:
        it["jobs"] = list(it["jobs"]) + ["DRU"]
    out = json.dumps(items, indent=2, ensure_ascii=False) + "\n"
    if out != raw:
        ITEMS.write_text(out, encoding="utf-8")
    print(f"DRU added to {len(changed)} item(s)")


if __name__ == "__main__":
    main()
