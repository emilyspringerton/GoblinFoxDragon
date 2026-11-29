package main

import (
	"dragonsnshit/server/gear"
)

// job_gear_gate.go -- founder 2026-11-29: "unequip the gear that is too high level when you switch
// jobs". Each job has its own level (GFD-124433), so a Lv.30 WAR switching to a first-time Lv.1 RDM
// would otherwise keep wearing Lv.30 gear that cmdEquip would refuse. On a job switch every slot
// whose item needs a higher level than the new job's goes back to the bag, exactly as `unequip`
// does it (persisted to IDUNA). Legacy itemIL-only items have no level requirement and stay on.

// unequipOverLevel moves every equipped item whose required level is above p's current level back
// into the inventory. Returns the display names it removed, in slot order. Must be called with gw.mu
// held (or on a bare test player).
func unequipOverLevel(p *player) []string {
	if p.equip == nil || p.charXP == nil {
		return nil
	}
	var removed []string
	for _, slot := range gear.AllSlots {
		item, err := p.equip.ItemAt(slot)
		if err != nil || item == nil {
			continue
		}
		def, ok := itemdefReg.ByName(item.ItemID)
		if !ok || def.Level <= p.charXP.Level {
			continue
		}
		if _, err := p.equip.Unequip(slot); err != nil {
			continue
		}
		persistEquipSlot(p, slot, "")
		p.inventory[item.ItemID]++
		name := item.ItemID
		if dn, ok := itemDisplayName[item.ItemID]; ok {
			name = dn
		} else if def.Name != "" {
			name = def.Name
		}
		removed = append(removed, name)
	}
	if len(removed) > 0 {
		persistInventory(p) // the bag and the emptied slots reach IDUNA together
	}
	return removed
}

// refillOnLevelUp: founder 2026-11-29, "set hp and mp to full when you ding a new level". Called
// right after applyJobStats has raised maxHP/maxMP for the new level.
func refillOnLevelUp(p *player) {
	p.hp = p.maxHP
	p.mp = p.maxMP
}
