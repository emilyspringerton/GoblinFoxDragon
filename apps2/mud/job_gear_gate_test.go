package main

import (
	"testing"
	"time"

	"dragonsnshit/server/gear"
	"dragonsnshit/server/homepoint"
	"dragonsnshit/server/itemdef"
	"dragonsnshit/server/job"
	"dragonsnshit/server/xp"
)

// job_gear_gate_test.go: founder 2026-11-29 -- "unequip the gear that is too high level when you
// switch jobs" and "set hp and mp to full when you ding a new level".

func gateRegistry(t *testing.T) *itemdef.Registry {
	t.Helper()
	reg := itemdef.NewRegistry()
	if err := reg.LoadJSON([]byte(`[
		{"id":901,"name":"Big Axe","category":"weapon","weapon_type":"axe","equip_slots":["main"],"stack_size":1,"level":30},
		{"id":902,"name":"Small Ring","category":"armor","equip_slots":["ring-l"],"stack_size":1,"level":1}]`)); err != nil {
		t.Fatalf("load test items: %v", err)
	}
	return reg
}

func gatePlayer(t *testing.T) *player {
	t.Helper()
	old := itemdefReg
	itemdefReg = gateRegistry(t)
	t.Cleanup(func() { itemdefReg = old })
	p := newTestPlayer()
	p.slot = "s1"
	p.homePoint = homepoint.NewState(1)
	p.equip = gear.NewEquipment()
	p.jobID = job.WAR
	p.charXP = &xp.CharXP{Level: 30}
	p.jobXP = map[string]*xp.CharXP{job.WAR: p.charXP}
	if err := p.equip.Equip("main", gear.ItemEntry{ItemID: "big-axe", IL: 1, DefID: 901}); err != nil {
		t.Fatalf("equip axe: %v", err)
	}
	if err := p.equip.Equip("ring-l", gear.ItemEntry{ItemID: "small-ring", IL: 1, DefID: 902}); err != nil {
		t.Fatalf("equip ring: %v", err)
	}
	return p
}

func TestUnequipOverLevel_KeepsGearTheLevelAllows(t *testing.T) {
	p := gatePlayer(t)
	if got := unequipOverLevel(p); len(got) != 0 {
		t.Fatalf("Lv.30 wearing Lv.30 and Lv.1 gear: removed %v, want nothing", got)
	}
	if _, err := p.equip.ItemAt("main"); err != nil {
		t.Error("the Lv.30 axe should still be on a Lv.30 character")
	}
}

func TestUnequipOverLevel_RemovesOnlyTooHighGearIntoTheBag(t *testing.T) {
	p := gatePlayer(t)
	p.charXP = &xp.CharXP{Level: 1}
	got := unequipOverLevel(p)
	if len(got) != 1 {
		t.Fatalf("removed %v, want exactly the Lv.30 axe", got)
	}
	if _, err := p.equip.ItemAt("main"); err == nil {
		t.Error("the Lv.30 axe is still equipped on a Lv.1 job")
	}
	if p.inventory["big-axe"] != 1 {
		t.Errorf("the axe should be back in the bag, inventory = %v", p.inventory)
	}
	if _, err := p.equip.ItemAt("ring-l"); err != nil {
		t.Error("the Lv.1 ring should stay on")
	}
}

func TestCmdSetJob_FirstTimeJobDropsHighLevelGear(t *testing.T) {
	p := gatePlayer(t)
	oldGW := gw
	gw = &world{players: map[string]*player{p.slot: p}}
	t.Cleanup(func() { gw = oldGW })

	p.zoneID = townZoneID // jobs change in town only
	cmdSetJob(p, job.RDM) // first time ever: RDM is Lv.1
	if p.jobID != job.RDM || p.charXP.Level != 1 {
		t.Fatalf("job switch failed: job=%s level=%d", p.jobID, p.charXP.Level)
	}
	if _, err := p.equip.ItemAt("main"); err == nil {
		t.Error("Lv.1 RDM is still wielding the Lv.30 axe")
	}
	if p.inventory["big-axe"] != 1 {
		t.Errorf("axe not returned to the bag: %v", p.inventory)
	}

	cmdSetJob(p, job.WAR) // back to Lv.30 WAR: nothing re-equips by itself, nothing else is lost
	if p.inventory["big-axe"] != 1 {
		t.Errorf("switching back must not touch the bag: %v", p.inventory)
	}
}

func TestAwardXP_LevelUpRefillsHPAndMP(t *testing.T) {
	p := newTestPlayer()
	p.slot = "s1"
	p.homePoint = homepoint.NewState(1)
	p.jobID = job.WHM
	p.charXP = &xp.CharXP{Level: 5}
	oldGW := gw
	gw = &world{players: map[string]*player{p.slot: p}}
	t.Cleanup(func() { gw = oldGW })
	applyJobStats(p)
	p.hp, p.mp = 1, 0

	awardXP(p, p.charXP.XPToNextLevel()*100, time.Now())
	if p.charXP.Level <= 5 {
		t.Fatalf("expected a level up, still Lv.%d", p.charXP.Level)
	}
	if p.hp != p.maxHP || p.mp != p.maxMP {
		t.Errorf("after the ding: HP %d/%d MP %d/%d, want both full", p.hp, p.maxHP, p.mp, p.maxMP)
	}
	if p.maxMP == 0 {
		t.Error("WHM should have an MP pool for this test to mean anything")
	}
}
