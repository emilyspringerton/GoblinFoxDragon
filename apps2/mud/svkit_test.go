package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/gear"
	"dragonsnshit/server/job"
	"dragonsnshit/server/mob"
	"dragonsnshit/server/status"
	"dragonsnshit/server/xp"
)

// svkit_test.go: founder 2026-11-29 -- "ffxi style menu like it should show inventory, status, magic, job abilities ... it
// should show the spells and abilities that you can cast ... we need in combat indicator".

func TestSVKit_WarriorGetsItsJobAbilitiesAndBlackMageItsSpells(t *testing.T) {
	p, _, _ := svWorld(t)
	p.jobID = job.WAR
	p.recastTracker = job.NewRecastTracker(abilitiesFor(p))
	line := svKitLine(p, time.Now())
	if !strings.HasPrefix(line, "SVKIT ") || !strings.Contains(line, "a,provoke,Provoke,0,") {
		t.Fatalf("WAR kit has no Provoke: %q", line)
	}
	p.jobID = job.BLM
	p.charXP.Level = 1
	if l := svKitLine(p, time.Now()); !strings.Contains(l, "s,fire,Fire,30,1,1,0,0") || strings.Contains(l, "s,cure,") {
		t.Fatalf("BLM lists Fire (30 MP from blmSpells) and not Cure: %q", l)
	}
	line = svKitLine(p, time.Now())
	if !strings.Contains(line, "s,sleep,Sleep,40,20,0,0,0") {
		t.Fatalf("BLM Sleep (MP 40, Lv20, not ready at Lv1, enemy, no recast) missing: %q", line)
	}
	p.charXP.Level = 25
	p.kitRecasts = map[string]time.Time{"sleep": time.Now().Add(7500 * time.Millisecond)}
	if line = svKitLine(p, time.Now()); !strings.Contains(line, "s,sleep,Sleep,40,20,1,0,8") {
		t.Fatalf("Sleep ready at Lv25 with 8 s recast left: %q", line)
	}
	for _, e := range strings.Split(strings.TrimPrefix(line, "SVKIT "), ";") {
		if n := len(strings.Split(e, ",")); n != 8 {
			t.Fatalf("entry %q has %d fields, want 8", e, n)
		}
	}
}

func TestSVKit_BagSheetAndStat(t *testing.T) {
	p, out, reg := svWorld(t)
	p.jobID = job.WAR
	p.name = "Hero"
	p.hp, p.maxHP, p.mp, p.maxMP = 80, 100, 5, 10
	p.inventory["shell-salve"] = 3
	p.inventory["copper-ore"] = 2
	if got := svBagLine(p); got != "SVBAG copper-ore,copper-ore,2,0;shell-salve,shell-salve,3,1" {
		t.Fatalf("bag = %q", got)
	}
	if s := svSheetLine(p); !strings.HasPrefix(s, "SVSHEET Hero  WAR Lv1|") || !strings.Contains(s, "HP 80/100") {
		t.Fatalf("sheet = %q", s)
	}
	need := p.charXP.XPToNextLevel()
	if got, want := svStatLine(p), fmt.Sprintf("SVSTAT 80 100 5 10 0 0 1 WAR - 0 %d Hero", need); got != want || need <= 0 {
		t.Fatalf("stat out of combat = %q, want %q", got, want)
	}
	// the experience bar: xp into the level and what it needs; 0 needed at the cap (the GUI draws it full)
	p.charXP.CurrentXP = 7
	if got := svStatLine(p); !strings.HasSuffix(got, fmt.Sprintf(" WAR - 7 %d Hero", need)) {
		t.Fatalf("stat carries the xp = %q", got)
	}
	lvl, cur := p.charXP.Level, p.charXP.CurrentXP
	p.charXP.Level, p.charXP.CurrentXP = xp.MaxLevel, 0
	if got := svStatLine(p); !strings.HasSuffix(got, " WAR - 0 0 Hero") {
		t.Fatalf("stat at the level cap = %q", got)
	}
	p.charXP.Level, p.charXP.CurrentXP = lvl, cur
	m, _ := reg.Get("worm-1")
	m.State, m.AggroSlot = mob.StatePursuing, p.slot
	if got := svStatLine(p); !strings.HasPrefix(got, "SVSTAT 80 100 5 10 0 1 ") {
		t.Fatalf("a worm chasing the hero is combat: %q", got)
	}
	m.State = mob.StateIdle
	p.combat.TargetMobID = "worm-10"
	if !svInCombat(p) {
		t.Fatal("a target is combat")
	}
	out.Reset()
	cmdSVKit(p, time.Now())
	for _, w := range []string{"SVKIT ", "SVBAG ", "SVSHEET ", "SVSTAT "} {
		if !strings.Contains(out.String(), w) {
			t.Fatalf("svkit did not send %s: %q", w, out.String())
		}
	}
}

func TestSVChunks_LongListsFitTheClientsLineBuffer(t *testing.T) {
	parts := make([]string, 0, 120)
	for i := 0; i < 120; i++ {
		parts = append(parts, strings.Repeat("x", 30))
	}
	lines := svChunks("SVKIT", parts, ";")
	if len(lines) < 4 {
		t.Fatalf("120 x 31 bytes should need several lines, got %d", len(lines))
	}
	n := 0
	for i, l := range lines {
		if len(l) > 1000 {
			t.Fatalf("line %d is %d bytes", i, len(l))
		}
		want := fmt.Sprintf("SVKIT %d/%d ", i, len(lines))
		if !strings.HasPrefix(l, want) {
			t.Fatalf("line %d = %q, want prefix %q", i, l[:20], want)
		}
		n += len(strings.Split(strings.TrimPrefix(l, want), ";"))
	}
	if n != 120 {
		t.Fatalf("%d parts came back, want 120", n)
	}
	if got := svChunks("SVBAG", nil, ";"); len(got) != 1 || got[0] != "SVBAG 0/1 " {
		t.Fatalf("empty = %q", got)
	}
}

// founder 2026-11-30: "add gear to the GFD gui survival menu"
func TestSVGear_WornSlotsThenWearableBagItems(t *testing.T) {
	p, out, _ := svWorld(t)
	p.jobID = job.WAR
	p.equip = gear.NewEquipment()
	if err := itemdefReg.LoadJSON([]byte(`[
	  {"id": 99001, "name": "Svgear Test Ring", "equip_slots": ["ring-l", "ring-r"], "level": 1},
	  {"id": 99002, "name": "Svgear Test Staff", "equip_slots": ["main"], "jobs": ["BLM"], "level": 1}]`)); err != nil {
		t.Fatal(err)
	}
	_ = p.equip.Equip("ring-l", gear.ItemEntry{ItemID: "copper-ring", IL: 3})
	p.inventory["svgear-test-ring"] = 1
	p.inventory["svgear-test-staff"] = 1
	p.inventory["copper-ore"] = 4 // not wearable: not listed
	parts := svGearParts(p)
	if len(parts) != len(gear.AllSlots)+2 {
		t.Fatalf("want %d slots + 2 bag items, got %d: %q", len(gear.AllSlots), len(parts), parts)
	}
	if parts[0] != "w,main,-,,0,1" {
		t.Fatalf("an empty main hand: %q", parts[0])
	}
	got := strings.Join(parts, ";")
	if !strings.Contains(got, "w,ring-l,copper-ring,") || !strings.Contains(got, ",3,1") {
		t.Fatalf("the worn ring with its item level: %q", got)
	}
	if !strings.Contains(got, "b,ring-r,svgear-test-ring,") {
		t.Fatalf("a ring in the bag goes to the free ring slot: %q", got)
	}
	if !strings.HasSuffix(got, "b,main,svgear-test-staff,Svgear Test Staff,1,0") {
		t.Fatalf("a BLM staff on a warrior: listed, not wearable (ok 0): %q", got)
	}
	out.Reset()
	cmdSVKit(p, time.Now())
	if !strings.Contains(out.String(), "SVGEAR 0/1 w,main,-") {
		t.Fatalf("svkit sends the gear page too: %q", out.String())
	}
}

// founder 2026-11-30: the GEAR page's character sheet
func TestSVStats_TheSheetLine(t *testing.T) {
	p, _, _ := svWorld(t)
	p.jobID = "WAR"
	f := strings.Fields(svStatsLine(p))
	if f[0] != "SVSTATS" || len(f) != 1+7+12 {
		t.Fatalf("shape: %q", f)
	}
	for _, ab := range f[1:8] {
		if !strings.Contains(ab, ":") {
			t.Fatalf("an ability is total:bonus: %q", ab)
		}
	}
}

// the buff bar's line: every active effect, buffs and debuffs, kind order, seconds left rounded up, -1 for no end
func TestSVBuffsLine(t *testing.T) {
	p := newTestPlayer()
	now := time.Now()
	if got := svBuffsLine(p, now); got != "SVBUFFS " {
		t.Fatalf("no effects: %q", got)
	}
	p.statFX.Apply(status.Effect{Kind: status.Haste, Potency: 10, ExpiresAt: now.Add(179500 * time.Millisecond)})
	p.statFX.Apply(status.Effect{Kind: status.Poison, Potency: 3, ExpiresAt: now.Add(20 * time.Second)})
	p.statFX.Apply(status.Effect{Kind: status.Protect, Potency: 12})
	want := "SVBUFFS 2,1,20,3,Poison;1,10,180,10,Haste;1,13,-1,12,Protect"
	if got := svBuffsLine(p, now); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if got := svBuffsLine(p, now.Add(21*time.Second)); got != "SVBUFFS 1,10,159,10,Haste;1,13,-1,12,Protect" {
		t.Fatalf("after the poison ran out: %q", got)
	}
}
