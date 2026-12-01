// Package itemdef implements the DragonsNShit item definition registry.
//
// An ItemDef describes what an item *is* — its stats, restrictions, category,
// and visual properties. ItemDefs are server-authoritative and loaded once from
// data/items.json at startup. They never mutate at runtime.
//
// Actual item instances (with UUID + provenance) live in the items DB table.
// The def_id column on that table joins to an ItemDef.
//
// # Job bitmask
//
// JobMask is a uint32 with one bit per job in canonical FFXI order:
//
//	bit 0  WAR    bit 7  BST    bit 14 SMN
//	bit 1  MNK    bit 8  BRD    bit 15 BLU
//	bit 2  WHM    bit 9  RNG    bit 16 COR
//	bit 3  BLM    bit 10 SAM    bit 17 PUP
//	bit 4  RDM    bit 11 NIN    bit 18 DNC
//	bit 5  THF    bit 12 DRG    bit 19 SCH
//	bit 6  PLD    bit 13 DRK    bit 20 GEO
//	                            bit 21 RUN
//	                            bit 22 ASN
//	                            bit 23 DRU
//
// AllJobs = (1<<24) - 1 (all 24 bits set). 0 means no job restrictions.
//
// GEO, RUN and ASN were missing from this table until 2026-12-01: an item whose `jobs` list named them
// still could not be equipped by them (CanEquipJob found no bit and said no), so all three were locked out
// of every job-restricted item. Added together with DRU.
//
// # Stack sizes
//
// StackSize 1 = not stackable (all weapons, armor, accessories).
// StackSize 12 = crystals. StackSize 12 or 99 = consumables/materials.
package itemdef

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
)

// Category classifies an item's broad type.
type Category string

const (
	CatWeapon     Category = "weapon"
	CatArmor      Category = "armor"
	CatAccessory  Category = "accessory"
	CatConsumable Category = "consumable"
	CatMaterial   Category = "material"
	CatCrystal    Category = "crystal"
	CatKeyItem    Category = "key_item"
	CatTemporary  Category = "temporary"
)

// ItemFlags are bit flags on an item definition.
type ItemFlags uint32

const (
	FlagRare      ItemFlags = 1 << 0 // only one per character across all bags
	FlagEx        ItemFlags = 1 << 1 // cannot be traded, dropped, or bazaared
	FlagTemporary ItemFlags = 1 << 2 // auto-cleared on zone exit or death
	FlagNoSave    ItemFlags = 1 << 3 // not persisted to DB
)

func (f ItemFlags) Has(flag ItemFlags) bool { return f&flag != 0 }

// JobMask is a bitmask of job restrictions. AllJobs = all 24 jobs.
type JobMask uint32

// jobCount is how many jobs the mask holds (len(jobIndex)).
const jobCount = 24

const AllJobs JobMask = (1 << jobCount) - 1

// job index lookup
var jobIndex = map[string]int{
	"WAR": 0, "MNK": 1, "WHM": 2, "BLM": 3, "RDM": 4,
	"THF": 5, "PLD": 6, "DRK": 7, "BST": 8, "BRD": 9,
	"RNG": 10, "SAM": 11, "NIN": 12, "DRG": 13, "SMN": 14,
	"BLU": 15, "COR": 16, "PUP": 17, "DNC": 18, "SCH": 19,
	"GEO": 20, "RUN": 21, "ASN": 22, "DRU": 23,
}

// AllJobNames returns the canonical list of job abbreviations.
func AllJobNames() []string {
	out := make([]string, jobCount)
	for name, idx := range jobIndex {
		out[idx] = name
	}
	return out
}

// JobMaskFor builds a JobMask from a slice of job abbreviations.
// Unknown job names are silently ignored.
func JobMaskFor(jobs []string) JobMask {
	var m JobMask
	for _, j := range jobs {
		if idx, ok := jobIndex[strings.ToUpper(j)]; ok {
			m |= 1 << idx
		}
	}
	return m
}

// CanEquipJob reports whether a job can equip an item with this mask.
// A mask of 0 is treated as AllJobs.
func (m JobMask) CanEquipJob(job string) bool {
	if m == 0 {
		return true
	}
	idx, ok := jobIndex[strings.ToUpper(job)]
	if !ok {
		return false
	}
	return m&(1<<idx) != 0
}

var (
	ErrNotFound      = errors.New("itemdef: item not found")
	ErrLevelTooLow   = errors.New("itemdef: character level too low")
	ErrJobRestricted = errors.New("itemdef: job cannot equip this item")
	ErrSlotMismatch  = errors.New("itemdef: item cannot be equipped in that slot")
	ErrNotEquipment  = errors.New("itemdef: item is not equipment")
)

// ItemDef describes what an item is.
// JSON tags match data/items.json schema.
type ItemDef struct {
	ID              int            `json:"id"`
	Name            string         `json:"name"`
	Description     string         `json:"description,omitempty"`
	Category        Category       `json:"category"`
	EquipSlots      []string       `json:"equip_slots,omitempty"` // subset of gear.AllSlots
	Jobs            []string       `json:"jobs,omitempty"`        // [] = all jobs; listed = restriction
	Level           int            `json:"level,omitempty"`
	Stats           map[string]int `json:"stats,omitempty"`
	StackSize       int            `json:"stack_size"`
	FlagsRaw        []string       `json:"flags,omitempty"` // ["rare","ex",...]
	ModelID         string         `json:"model_id,omitempty"`
	IconID          int            `json:"icon_id,omitempty"`
	DisguiseFaction string         `json:"disguise_faction,omitempty"` // non-empty = disguise item
	// Delay is the weapon's own attack speed, in server/combat's own real delay-units (60 du ≈
	// 1 second; see that package's own doc comment for the full formula and its real
	// representative values per weapon type: 80=hand-to-hand, 240=1H sword, 288=1H axe,
	// 480=great sword, 366=staff, 402=polearm). 0 (the zero value) means "not a weapon, or a
	// weapon whose real delay hasn't been set yet" -- real, honest, callers must not treat 0 as
	// "instant." Only meaningful for `Category == CatWeapon`.
	Delay int `json:"delay,omitempty"`
	// WeaponType (S412-06, founder real-time weapon-skill-leveling design burst) is a real,
	// authored classification distinct from Category ("weapon" alone doesn't say sword vs.
	// dagger vs. axe) -- one of the apps2/mud weaponSkillLevel package's own real constants
	// ("sword", "greatsword", "axe", "dagger", "club", "staff", "polearm", "h2h", "katana",
	// "bow", "instrument"). Empty for every non-weapon item (armor, accessories, consumables)
	// and for any weapon not yet backfilled with a real type. Only meaningful for
	// `Category == CatWeapon`.
	WeaponType string `json:"weapon_type,omitempty"`

	// Computed at load time — not in JSON.
	jobMask JobMask
	flags   ItemFlags
}

// IsDisguise reports whether this item grants a stealth identity when worn.
func (d *ItemDef) IsDisguise() bool { return d.DisguiseFaction != "" }

// JobMask returns the computed job restriction mask.
func (d *ItemDef) JobMask() JobMask { return d.jobMask }

// Flags returns the computed item flags.
func (d *ItemDef) Flags() ItemFlags { return d.flags }

// IsEquipment reports whether this item can be equipped in any slot.
func (d *ItemDef) IsEquipment() bool { return len(d.EquipSlots) > 0 }

// CanEquip checks whether a character with the given job and level can equip
// this item in the given slot.
func (d *ItemDef) CanEquip(slot, job string, level int) error {
	if !d.IsEquipment() {
		return ErrNotEquipment
	}
	found := false
	for _, s := range d.EquipSlots {
		if s == slot {
			found = true
			break
		}
	}
	if !found {
		return ErrSlotMismatch
	}
	if level < d.Level {
		return fmt.Errorf("%w: need %d, have %d", ErrLevelTooLow, d.Level, level)
	}
	if len(d.Jobs) > 0 && !d.jobMask.CanEquipJob(job) {
		return fmt.Errorf("%w: %s cannot equip %q", ErrJobRestricted, job, d.Name)
	}
	return nil
}

// Registry is the server-authoritative item definition store.
// Safe for concurrent reads after construction.
type Registry struct {
	mu     sync.RWMutex
	byID   map[int]*ItemDef
	byName map[string]*ItemDef // lowercase name
}

// NewRegistry constructs an empty registry.
func NewRegistry() *Registry {
	return &Registry{
		byID:   make(map[int]*ItemDef),
		byName: make(map[string]*ItemDef),
	}
}

// LoadFile loads item definitions from a JSON file (array of ItemDef).
// Can be called multiple times to merge additional files.
func (r *Registry) LoadFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("itemdef: load %s: %w", path, err)
	}
	return r.LoadJSON(data)
}

// LoadJSON parses a JSON byte slice of []ItemDef and registers all items.
func (r *Registry) LoadJSON(data []byte) error {
	var defs []ItemDef
	if err := json.Unmarshal(data, &defs); err != nil {
		return fmt.Errorf("itemdef: parse: %w", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range defs {
		d := &defs[i]
		// Compute derived fields.
		d.jobMask = JobMaskFor(d.Jobs)
		d.flags = parseFlags(d.FlagsRaw)
		if d.StackSize == 0 {
			d.StackSize = 1
		}
		d.Stats = normalizeStatKeys(d.Stats)
		r.byID[d.ID] = d
		r.byName[nameKey(d.Name)] = d
	}
	return nil
}

// normalizeStatKeys fixes a real, found-live data-quality bug (2026-09-12, founder scoping a
// starting-weapon feature: "the IDUNA backend item database... seems like its not hooked up at
// all"): data/items.json's own real stat keys were authored inconsistently across its 155 items
// -- "STR" alongside "str", "Attack" alongside "attack", "Magic Attack Bonus" (with literal
// spaces) alongside "magic_attack_bonus". ComputeStats (server/gear/gear.go) sums this map by
// its raw string key with no normalization of its own, so an item using "STR" and another using
// "str" silently land in TWO SEPARATE map keys -- any real caller reading a canonical key like
// total["str"] would miss every item authored with the other casing entirely, even after gear
// stats are wired into real combat math. Normalizing HERE, once, at load time, rather than
// hand-fixing 155 JSON entries (higher-risk, easy to miss one) or normalizing at every read site
// (the same bug waiting to recur at the next new read site) -- same lowercase+underscore
// convention nameKey already established for item names just above.
func normalizeStatKeys(stats map[string]int) map[string]int {
	if stats == nil {
		return nil
	}
	out := make(map[string]int, len(stats))
	for k, v := range stats {
		out[normalizeStatKey(k)] += v // += so two raw keys that normalize to the same real stat (a real, defensive case, not expected in today's data) combine rather than one silently overwriting the other
	}
	return out
}

func normalizeStatKey(key string) string {
	return strings.ReplaceAll(strings.ToLower(key), " ", "_")
}

// nameKey normalizes an item name for ByName's lookup map: lowercased, with
// spaces collapsed to hyphens (S251-09 -- real, found-live bug: a multi-word
// item like "Earth Crystal" registered under its own literal, spaced,
// lowercased Name ("earth crystal"), but every real shop-facing call site
// (apps2/mud/main.go's own market/craft/consumable code) passes the
// hyphenated convention ("earth-crystal") instead -- ByName("earth-crystal")
// never matched, so no multi-word item was ever reachable by its real
// shop id. Normalizing both the stored key and the lookup key the same way
// fixes every call site without touching ItemDef.Name itself (still the
// real, unmodified display string everywhere else).

// ByID returns the ItemDef for the given numeric ID.
func (r *Registry) ByID(id int) (*ItemDef, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.byID[id]
	return d, ok
}

// ByName returns the ItemDef for the given name (case-insensitive).
func (r *Registry) ByName(name string) (*ItemDef, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.byName[nameKey(name)]
	return d, ok
}

func nameKey(name string) string {
	return strings.ReplaceAll(strings.ToLower(name), " ", "-")
}

// All returns all registered item definitions.
func (r *Registry) All() []*ItemDef {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*ItemDef, 0, len(r.byID))
	for _, d := range r.byID {
		out = append(out, d)
	}
	return out
}

// Len returns the number of registered definitions.
func (r *Registry) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.byID)
}

func parseFlags(raw []string) ItemFlags {
	var f ItemFlags
	for _, s := range raw {
		switch strings.ToLower(s) {
		case "rare":
			f |= FlagRare
		case "ex":
			f |= FlagEx
		case "temporary":
			f |= FlagTemporary
		case "nosave":
			f |= FlagNoSave
		}
	}
	return f
}
