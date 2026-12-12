// DragonsNShit MUD — text-based telnet interface integrating all server packages.
//
// Connect: nc localhost 2323   (or telnet localhost 2323)
// Port is configurable via -port flag.
//
// Packages wired: mob, combat/tp, status, zone, gather/mining, xp, homepoint,
// field, party (XP chain), skillchain (weapon skills + SC detection).
// Game loop ticks at 1 Hz.
package main

import (
	"bufio"
	"bytes"
	crand "crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"math"
	"math/rand"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"dragonsnshit/apps2/mud/internal/burrowgen"
	"dragonsnshit/server/attention"
	"dragonsnshit/server/autotranslate"
	"dragonsnshit/server/campaign"
	"dragonsnshit/server/cartography"
	"dragonsnshit/server/chat"
	combatTp "dragonsnshit/server/combat"
	"dragonsnshit/server/conquest"
	"dragonsnshit/server/craft"
	"dragonsnshit/server/duel"
	"dragonsnshit/server/enforcement"
	"dragonsnshit/server/enmity"
	"dragonsnshit/server/factionwar"
	"dragonsnshit/server/fame"
	"dragonsnshit/server/field"
	"dragonsnshit/server/fieldoffice"
	"dragonsnshit/server/food"
	"dragonsnshit/server/gameclock"
	"dragonsnshit/server/gather"
	"dragonsnshit/server/gear"
	"dragonsnshit/server/guild"
	"dragonsnshit/server/homepoint"
	"dragonsnshit/server/idunaclient"
	"dragonsnshit/server/integrity"
	"dragonsnshit/server/itemdef"
	"dragonsnshit/server/job"
	"dragonsnshit/server/k9"
	"dragonsnshit/server/ledger"
	"dragonsnshit/server/lineage"
	"dragonsnshit/server/loot"
	"dragonsnshit/server/market"
	"dragonsnshit/server/merit"
	"dragonsnshit/server/mob"
	"dragonsnshit/server/mobdrop"
	"dragonsnshit/server/mobvariant"
	"dragonsnshit/server/modevent"
	"dragonsnshit/server/moghouse"
	"dragonsnshit/server/neighborhood"
	"dragonsnshit/server/nm"
	"dragonsnshit/server/npcattention"
	"dragonsnshit/server/party"
	"dragonsnshit/server/pet"
	"dragonsnshit/server/quest"
	"dragonsnshit/server/schedule"
	"dragonsnshit/server/skillchain"
	"dragonsnshit/server/spawn"
	"dragonsnshit/server/status"
	"dragonsnshit/server/techpressure"
	"dragonsnshit/server/telecrystal"
	"dragonsnshit/server/timeline"
	"dragonsnshit/server/watcher"
	"dragonsnshit/server/weather"
	"dragonsnshit/server/worldcrisis"
	"dragonsnshit/server/worldevent"
	"dragonsnshit/server/xp"
	"dragonsnshit/server/zone"
)

// ── constants ──────────────────────────────────────────────────────────────────

const (
	tickRate       = time.Second
	respawnDelay   = 60 * time.Second
	defaultHP      = 500
	defaultMaxHP   = 500
	defaultMP      = 200
	defaultMaxMP   = 200
	playerDamage   = 30
	playerMeleeRng = 4.0

	mudPort = 2323

	// XP awarded per kill = mob.MaxHP * xpPerHP.
	xpPerHP = 10
	// Founder 2026-11-28: "mobs give too much experience ... multiply the xp by .618 and then by .618 AGAIN". Applied to every mob kill
	// (HNMs included) before bonuses, and to the XP the `consider`/info line shows.
	xpHaircut = 0.618 * 0.618
	// Range within which party members receive XP (same zone = always in range).
	partyXPRange = 99999.0
)

// mudCharCache is a lightweight name→character_id persistence layer backed by var/mud-chars.json.
// It is loaded once at startup and written on each new character creation.
var mudCharCache = newCharCache("var/mud-chars.json")

type charCacheStore struct {
	path string
	mu   sync.Mutex
	data map[string]string // name → character_id
}

func newCharCache(path string) *charCacheStore {
	c := &charCacheStore{path: path, data: make(map[string]string)}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &c.data)
	}
	return c
}

func (c *charCacheStore) get(name string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.data[name]
}

func (c *charCacheStore) set(name, charID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data[name] = charID
	if raw, err := json.Marshal(c.data); err == nil {
		_ = os.WriteFile(c.path, raw, 0644)
	}
}

// mudPlayerIDCache (REDGARDEN_GUI_NORTHSTAR.md Milestone 3, 2026-07-31): a real, honest fix
// found while wiring the Battlegrounds entry point -- gw.iduna.CreateCharacter's own player_id
// argument was `conn.RemoteAddr().String()` (the TCP socket address), not a real, stable
// identity. That's fine for character lookup (name-keyed, via mudCharCache above) but it means
// IDUNA's own `characters.player_id` column held a value that changes every reconnect and isn't
// a valid UUID -- exactly what a real connect-ticket mint needs (IDUNA's ticket handlers all
// `uuid.Parse` the player_id). This does NOT solve real player identity (OAuth/email login for a
// telnet interface is a genuinely separate, larger, undesigned question -- see
// REDGARDEN_GUI_NORTHSTAR.md's own new note on this) -- it only makes the existing anonymous,
// name-keyed identity model STABLE and UUID-shaped instead of an ephemeral socket address, same
// "amend what's honestly amendable, flag the rest" discipline as the MP-for-TP substitution.
// Same load/persist shape as charCacheStore just above, kept as a separate store rather than
// overloading that one's own documented "name→character_id" semantics.
var mudPlayerIDCache = newCharCache("var/mud-player-ids.json")

// mudGenerateUUIDv4 is a minimal, stdlib-only RFC 4122 UUIDv4 generator (crypto/rand + manual
// version/variant bits) -- this module has no google/uuid dependency (IDUNA's Go side does, but
// pulling that in here for one random ID was judged not worth a new build dependency, same
// reasoning packages/common/hmac_sha256.h's own doc comment already gives for not linking a
// crypto library over there).
func mudGenerateUUIDv4() string {
	b := make([]byte, 16)
	if _, err := crand.Read(b); err != nil {
		// crypto/rand failing is effectively unrecoverable (no entropy source) -- fall back to a
		// time-seeded value rather than crashing the whole mud server over one player's ticket.
		binary.BigEndian.PutUint64(b[0:8], uint64(time.Now().UnixNano()))              // wallclock: entropy fallback for a UUID
		binary.BigEndian.PutUint64(b[8:16], uint64(time.Now().UnixNano()^0x5DEECE66D)) // wallclock: entropy fallback for a UUID
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant 10
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// mudPlayerIDFor returns the stable, real-random (UUIDv4) player_id for this character name,
// minting and persisting one on first use. See mudPlayerIDCache's own doc comment for why this
// exists instead of reusing the socket address CreateCharacter is still called with.
func mudPlayerIDFor(name string) string {
	if id := mudPlayerIDCache.get(name); id != "" {
		return id
	}
	id := mudGenerateUUIDv4()
	mudPlayerIDCache.set(name, id)
	return id
}

// recipeIngredients maps recipe ID → { itemID: quantity required }.
// The craft package handles success/HQ, but ingredient requirements live here.
var recipeIngredients = map[string]map[string]int{
	"iron-ingot":    {"earth-crystal": 2, "worm-sinew": 1},
	"herbal-remedy": {"slime-oil": 1, "water-crystal": 1},
	// TRAPX synthesis recipes (S126-15):
	"repaired-bike": {"mini-bike-key": 1, "fire-crystal": 1},
	"faction-gear":  {"faction-patch": 3, "earth-crystal": 1},
	"atlas-page":    {"city-map": 1, "wind-crystal": 1},
}

// itemDisplayName maps item IDs to human-readable names.
var itemDisplayName = map[string]string{
	"worm-sinew":       "Worm Sinew",
	"earth-crystal":    "Earth Crystal",
	"leech-blood":      "Leech Blood",
	"water-crystal":    "Water Crystal",
	"slime-oil":        "Slime Oil",
	"lizard-tail":      "Lizard Tail",
	"fire-crystal":     "Fire Crystal",
	"king-sinew":       "King Worm Sinew",
	"nm-worm-shell":    "Royal Worm Shell",
	"earth-crystal-hq": "Earth Crystal (HQ)",
	"marsh-blood":      "Marsh Leech Blood",
	"nm-leech-fang":    "Marsh Leech Fang",
	"water-crystal-hq": "Water Crystal (HQ)",
	// The Sunderworm brood's drops never had names (they showed as raw ids). Founder 2026-11-28:
	// "there are rare drops that might not be rigged up" -- now they name themselves and feed
	// recipes (scripts/gen_lore_items.py, starter_and_rare).
	"sunderworm-carapace-hq": "Sunderworm Carapace (HQ)",
	"nm-sunderworm-core":     "Sunderworm Core",
	"flow-drop":              "100 Flow",
	"crisis-shard":           "Crisis Shard",
	"echo-drop":              "Echo Drop",
	"antidote":               "Antidote",
	"hi-potion":              "Hi-Potion",
	"iron-ingot":             "Iron Ingot",
	"iron-ingot+1":           "Iron Ingot +1",
	"iron-ingot+2":           "Iron Ingot +2",
	"iron-ingot+3":           "Iron Ingot +3",
	"herbal-remedy":          "Herbal Remedy",
	"herbal-remedy+1":        "Herbal Remedy +1",
	"herbal-remedy+2":        "Herbal Remedy +2",
	"herbal-remedy+3":        "Herbal Remedy +3",
	// TRAPX economy consumables (S125-04):
	"ramen-bowl":   "Ramen Bowl",
	"burner-phone": "Burner Phone",
	// TRAPX items and craft results (S126-15):
	"mini-bike-key":   "Mini Bike Key",
	"faction-patch":   "Faction Patch",
	"city-map":        "City Map",
	"wind-crystal":    "Wind Crystal",
	"repaired-bike":   "Repaired Bike",
	"repaired-bike+1": "Repaired Bike +1",
	"faction-gear":    "Faction Gear",
	"faction-gear+1":  "Faction Gear +1",
	"atlas-page":      "Atlas Page",
	"atlas-page+1":    "Atlas Page +1",
	// itemIL's own legacy armor/weapons (2026-09-24 gear-persistence fix, "The Missing Pants")
	// never had display names either -- fell back to their raw hyphenated IDs in every player-
	// facing message. Filling them in while touching this bug's real blast radius.
	"bronze-sword":  "Bronze Sword",
	"iron-sword":    "Iron Sword",
	"bronze-shield": "Bronze Shield",
	"iron-shield":   "Iron Shield",
	"leather-helm":  "Leather Helm",
	"leather-body":  "Leather Body",
	"leather-legs":  "Leather Legs",
	"leather-feet":  "Leather Feet",
	"leather-hands": "Leather Hands",
	"bone-earring":  "Bone Earring",
	"iron-earring":  "Iron Earring",
	"cotton-cape":   "Cotton Cape",
	"leather-belt":  "Leather Belt",
	"bronze-ring":   "Bronze Ring",
}

func itemName(id string) string {
	if n, ok := itemDisplayName[id]; ok {
		return n
	}
	// Anything in data/items.json (crafted gear, ingots, foods, crystals ...) names itself.
	if def, ok := itemdefReg.ByName(id); ok {
		return def.Name
	}
	if n := gather.FishName(id); n != id {
		return n
	}
	return id
}

// itemCategory maps item IDs to AH categories for listing.
var itemCategory = map[string]market.Category{
	"worm-sinew":      market.CatMaterials,
	"earth-crystal":   market.CatCrystals,
	"leech-blood":     market.CatMaterials,
	"water-crystal":   market.CatCrystals,
	"slime-oil":       market.CatMaterials,
	"lizard-tail":     market.CatMaterials,
	"fire-crystal":    market.CatCrystals,
	"king-sinew":      market.CatMaterials,
	"nm-worm-shell":   market.CatMaterials,
	"marsh-blood":     market.CatMaterials,
	"nm-leech-fang":   market.CatMaterials,
	"crisis-shard":    market.CatMaterials,
	"echo-drop":       market.CatMaterials,
	"iron-ingot":      market.CatCraftItems,
	"iron-ingot+1":    market.CatCraftItems,
	"iron-ingot+2":    market.CatCraftItems,
	"iron-ingot+3":    market.CatCraftItems,
	"herbal-remedy":   market.CatCraftItems,
	"herbal-remedy+1": market.CatCraftItems,
	"herbal-remedy+2": market.CatCraftItems,
	"herbal-remedy+3": market.CatCraftItems,
}

// VendorItem is one line in an NPC vendor catalog.
type VendorItem struct {
	ID    string
	Price int // flow to buy; sell back = Price/2 (rounded down)
}

// npcVendorCatalog maps NPC ID → items for sale.
var npcVendorCatalog = map[string][]VendorItem{
	// Town starter shop (2026-08-04, founder, live: "put a fuew basic items into the shops in
	// town") -- a few basic, low-price items so a brand-new character can gear up for the Meadow
	// before ever leaving Town, same real items the Meadow/Hills/Swamp vendors already carry.
	"quartermaster": {
		{ID: "echo-drop", Price: 50},
		{ID: "antidote", Price: 80},
		{ID: "hi-potion", Price: 250},
	},
	"guildmaster": {
		{ID: "echo-drop", Price: 50},
		{ID: "antidote", Price: 80},
		{ID: "hi-potion", Price: 250},
		{ID: "earth-crystal", Price: 120},
		// Real, founder-scoped feature (2026-09-12, S412-04): new characters are now given this
		// exact real item (id 3, "Sword", {"attack":10,"str":1} -- see cmdCreateStartingGear's
		// own doc comment) auto-equipped at creation, but it's also here so a returning
		// character who sold/lost theirs (or any character wanting a second one for another job)
		// can buy a real replacement without a code change. Price sits between hi-potion and
		// leather-legs (scout's own tier-1 armor) -- a real, deliberate v0 number, not derived
		// from any established pricing formula.
		{ID: "sword", Price: 300},
	},
	"merchant": {
		{ID: "echo-drop", Price: 50},
		{ID: "antidote", Price: 80},
		{ID: "hi-potion", Price: 250},
		{ID: "fire-crystal", Price: 120},
		{ID: "water-crystal", Price: 120},
		{ID: "iron-ingot", Price: 400},
	},
	"scout": {
		{ID: "echo-drop", Price: 50},
		{ID: "antidote", Price: 80},
		{ID: "hi-potion", Price: 250},
		{ID: "leather-body", Price: 600},
		{ID: "leather-legs", Price: 450},
	},
	// TRAPX zone vendors (S125-04): dynamic pricing via enforcement.DistrictPressure.
	"corner-kid": {
		{ID: "ramen-bowl", Price: 80},
		{ID: "burner-phone", Price: 350},
		{ID: "mini-bike-key", Price: 1200},
		{ID: "echo-drop", Price: 60},
		{ID: "antidote", Price: 90},
	},
	"pawn-shop-runner": {
		{ID: "ramen-bowl", Price: 80},
		{ID: "burner-phone", Price: 350},
		{ID: "faction-patch", Price: 500},
		{ID: "city-map", Price: 200},
		{ID: "wind-crystal", Price: 130},
	},
	"warehouse-contact": {
		{ID: "mini-bike-key", Price: 1200},
		{ID: "faction-patch", Price: 500},
		{ID: "city-map", Price: 200},
		{ID: "earth-crystal", Price: 120},
		{ID: "fire-crystal", Price: 120},
	},
}

// zoneDistrictID maps TRAPX zone IDs to enforcement district IDs for price scaling.
var zoneDistrictID = map[int]string{
	200: "residential",
	201: "commercial",
	202: "industrial",
	203: "underground",
	204: "abandoned",
	205: "underport",
	206: "coastal",
	207: "bacons-table",
}

// Zone adjacency: zoneID → direction → destination zoneID
var exits = map[int]map[string]int{
	0: {"north": 1, "south": 2, "east": 3},
	1: {"south": 0},
	2: {"north": 0},
	3: {"west": 0},
	// TRAPX city districts — scenes 200–207 (S123-01 TYLER layer)
	200: {"south": 201, "east": 202, "down": 203},              // Detroit Apartment → School, Osaka, Underground
	201: {"north": 200, "west": 204},                           // Detroit School → Apartment, Vatican
	202: {"west": 200, "south": 204, "down": 203, "east": 206}, // Osaka → Apartment, Vatican, Underground, Coastal
	203: {"up": 200, "east": 204, "south": 205},                // Cairngorms → Apartment, Vatican, Underport
	204: {"east": 201, "west": 202, "up": 203, "south": 205},   // Vatican → School, Osaka, Cairngorms, Underport
	205: {"north": 203, "up": 204, "east": 206},                // Osaka Underport → Cairngorms, Vatican, Coastal
	206: {"west": 202, "south": 207, "down": 205},              // Kuroshio → Osaka, Bacon's Table, Underport
	207: {"north": 206},                                        // Bacon's Table → Kuroshio
}

var dirAliases = map[string]string{
	"n": "north", "s": "south", "e": "east", "w": "west",
	"u": "up", "d": "down",
}

var zoneDesc = map[int]string{
	0: "A wide grassy meadow. The air smells of earth and dew. Worm burrows dot the ground.",
	1: "Rolling green hills stretch to the horizon. The wind is strong up here.",
	2: "A dark stone cave. Water drips somewhere in the darkness. Your footsteps echo.",
	3: "Swampville. Thick air, murky water, dead mangrove trees. Something slithers nearby.",
	// ── TRAPX city districts / TYLER scene cluster (S122-01 + S123-01) ───────
	200: "[TYLER: DETROIT APARTMENT / Jiangshi / Residential] Low-rise apartment blocks, chain-link fences, " +
		"a corner store with iron bars on the windows. Young adults on mini bikes weave between dumpsters. " +
		"Jiangshi faction tags at eye level. CRT static from upstairs. " +
		"Exits: south (Detroit School), east (Osaka), down (Cairngorms).",
	201: "[TYLER: DETROIT SCHOOL / Emily OS / Abandoned] Gutted school building. Lockers pried open. " +
		"Emily OS terminal in the former computer lab, still running. " +
		"Abandoned-district energy — high tolerance, deep pride, thin cohesion. " +
		"Exits: north (Detroit Apartment), west (Vatican Corridors).",
	202: "[TYLER: OSAKA CONVENIENCE STORE / Hashashin+Yōkai / Commercial] A 24-hour party store " +
		"operating as a faction meeting ground. Hashashin and Yōkai rotate the counter. " +
		"Coverage drones park on the roof rack. Mini bikes idle at the pump. " +
		"Exits: west (Detroit Apartment), south (Vatican), down (Cairngorms), east (Kuroshio Coast).",
	203: "[TYLER: CAIRNGORMS ARCHIVE / Eastwind Owls / Institutional] Climate-controlled corridor, " +
		"endless shelving of sealed document boxes. Eastwind Owls maintain order here. " +
		"CAST terminals line the east wall, each streaming archive data. " +
		"Exits: up (Detroit Apartment), east (Vatican Corridors), south (Osaka Underport), west (Protocol Wall).",
	204: "[TYLER: VATICAN CORRIDORS / Ichthyosapiens / Underground] Ancient stone passages beneath an institutional complex. " +
		"The corridor smells of salt water. Ichthyosapien shell markings line the lower walls. " +
		"A CAST terminal in the alcove shows Eastwind archive streams. " +
		"Exits: east (Detroit School), west (Osaka), up (Cairngorms), south (Osaka Underport).",
	205: "[TYLER: OSAKA UNDERPORT / Heikegani / Industrial] Flooded loading docks beneath the Underport. " +
		"Red crab carapace — Heikegani faction insignia — is welded above every bulkhead door. " +
		"Bilge water sloshes at ankle height. Deep hum of cargo movers above. " +
		"Exits: north (Cairngorms), up (Vatican), east (Kuroshio Coast).",
	206: "[TYLER: KUROSHIO COAST / Kuroshio / Abandoned Coastal] Rocky shoreline. Kelp mats. " +
		"Kuroshio faction buoys mark the perimeter — pulsing bioluminescent markers, slow and cold. " +
		"An abandoned party store sits at the cliff edge, gutted, door open. " +
		"Exits: west (Osaka), south (Bacon's Table), down (Osaka Underport).",
	207: "[TYLER: BACON'S TABLE / Yōkai Rotating / Party Store FO] A rotating cast of entities " +
		"occupies this collapsed food warehouse. Mismatched shelving, shrine offerings on old pallets, " +
		"neon shrine-gate arch above the entrance. This is where the Yōkai faction holds council. " +
		"The Field Office here changes hands every 7 minutes. " +
		"Exits: north (Kuroshio Coast).",
}

// ── NPC definitions ───────────────────────────────────────────────────────────

type npcDef struct {
	ID          string
	Name        string
	ZoneID      int
	Greeting    string
	MinFameRank int         // 0 = no gate
	FameNation  fame.Nation // which nation's fame is required
}

var npcs = []npcDef{
	{
		ID:          "guildmaster",
		Name:        "Guildmaster",
		ZoneID:      0, // Meadow — San d'Oria territory
		Greeting:    "Welcome, adventurer. I have work for those bold enough to take it.",
		MinFameRank: 0,
		FameNation:  fame.Sandoria,
	},
	{
		// Town vendor (2026-08-04, founder, live: "put a fuew basic items into the shops in
		// town") -- zone 4 (New Handington, battlegrounds_gui's own Town scene) had no vendor
		// NPC at all before this (zoneVendorNPC(4) returned nil); Meadow/Hills/Swamp each already
		// had one. FameNation is a real struct field but MinFameRank 0 means it never actually
		// gates this NPC -- New Handington isn't one of the three FFXI nations, so Sandoria here
		// is just a required-but-inert placeholder, same non-choice this file's own zone-4 worm
		// spawns already made when SceneID had to point somewhere.
		ID:          "quartermaster",
		Name:        "Quartermaster",
		ZoneID:      4, // Town / New Handington
		Greeting:    "Welcome to New Handington. Stock up before you head out to the Meadow.",
		MinFameRank: 0,
		FameNation:  fame.Sandoria,
	},
	{
		ID:          "merchant",
		Name:        "Merchant",
		ZoneID:      1, // Hills — Bastok territory
		Greeting:    "Ah, a traveler! I deal in rare goods. Help me and I'll make it worth your while.",
		MinFameRank: 0,
		FameNation:  fame.Bastok,
	},
	{
		ID:          "scout",
		Name:        "Scout",
		ZoneID:      3, // Swamp — Windurst territory
		Greeting:    "Careful out here — the swamp is dangerous. But there is coin in clearing it.",
		MinFameRank: 0,
		FameNation:  fame.Windurst,
	},
	{
		ID:          "elder",
		Name:        "Village Elder",
		ZoneID:      0, // Meadow
		Greeting:    "Ah, I see you've earned some respect around here. Let me tell you what I know.",
		MinFameRank: 2, // requires Liked (200 pts) with Sandoria
		FameNation:  fame.Sandoria,
	},
	{
		ID:          "master-blacksmith",
		Name:        "Master Blacksmith",
		ZoneID:      1, // Hills — Bastok
		Greeting:    "So you've proven yourself useful to Bastok. I may have work for a trusted ally.",
		MinFameRank: 3, // requires Trusted (500 pts)
		FameNation:  fame.Bastok,
	},
	// ── TRAPX city district NPCs (S122-01) ───────────────────────────────────
	{
		ID:     "minibike-rider",
		Name:   "Mini Bike Rider",
		ZoneID: 200, // Residential
		Greeting: "Yo. You new around here? Keep it movin' if you ain't got business. " +
			"Field Office three blocks north flipped last night — whole block was watchin'.",
		MinFameRank: 0,
		FameNation:  fame.Neutral,
	},
	{
		ID:     "corner-kid",
		Name:   "Corner Kid",
		ZoneID: 200, // Residential
		Greeting: "Heard the dogs were out on Gratiot last night. Four of 'em, at least. " +
			"CI was already weak on this block. Now it's in the red.",
		MinFameRank: 0,
		FameNation:  fame.Neutral,
	},
	{
		ID:     "pawn-shop-runner",
		Name:   "Pawn Shop Runner",
		ZoneID: 201, // Commercial
		Greeting: "Coverage drone clocked you coming in. You on the roll or what? " +
			"I run receipts for The Frequency. They pay better than the Bloc right now.",
		MinFameRank: 0,
		FameNation:  fame.Neutral,
	},
	{
		ID:     "broadcast-operator",
		Name:   "Broadcast Operator",
		ZoneID: 201, // Commercial
		Greeting: "Channel 11 going live in four. You want screen time? Control a Field Office " +
			"when the heat is high — the cameras follow the attention.",
		MinFameRank: 0,
		FameNation:  fame.Neutral,
	},
	{
		ID:     "warehouse-contact",
		Name:   "Warehouse Contact",
		ZoneID: 202, // Industrial
		Greeting: "Don't make eye contact with the drones up there. They got LIDAR now. " +
			"The Procurement Houses run this quadrant. Pay your dues or flip the FO and take it.",
		MinFameRank: 0,
		FameNation:  fame.Neutral,
	},
	{
		ID:     "frequency-runner",
		Name:   "Frequency Runner",
		ZoneID: 203, // Underground
		Greeting: "CAST terminal is live if you got the access code. " +
			"The Dragon put something in the stream last cycle — three districts went amber at once.",
		MinFameRank: 0,
		FameNation:  fame.Neutral,
	},
	{
		ID:     "scar-keeper",
		Name:   "Scar Keeper",
		ZoneID: 204, // Vatican Corridors (Abandoned)
		Greeting: "Count the scars on that column. Each one is a Rogue Swarm that burned through here. " +
			"Baphomet was the first. She always comes back when the CI drops below the floor.",
		MinFameRank: 0,
		FameNation:  fame.Neutral,
	},
	// ── TYLER scene faction NPCs (S123-01) ─────────────────────────────────────
	{
		ID:     "heikegani-dock-boss",
		Name:   "Heikegani Dock Boss",
		ZoneID: 205, // Osaka Underport
		Greeting: "You watch the tide mark. You learn which cargo runs disappear. " +
			"Heikegani doesn't move product. Heikegani moves information about product. " +
			"You want access to the bulkhead manifest, you talk to me.",
		MinFameRank: 0,
		FameNation:  fame.Bastok, // The Bloc
	},
	{
		ID:     "kuroshio-signal-runner",
		Name:   "Kuroshio Signal Runner",
		ZoneID: 206, // Kuroshio Coast
		Greeting: "The buoys pulse at a different frequency every third night. " +
			"If you're reading them right you know what's moving through the current. " +
			"If you're not, you drown thinking you found something.",
		MinFameRank: 0,
		FameNation:  fame.Sandoria, // The Frequency
	},
	{
		ID:     "yokai-shrine-tender",
		Name:   "Yōkai Shrine Tender",
		ZoneID: 207, // Bacon's Table
		Greeting: "We rotate who holds this FO. That's the doctrine. Not one faction, not one face. " +
			"Whoever holds it for 7 minutes adds one offering to the shrine. " +
			"The Dragon watches the offering count. You should too.",
		MinFameRank: 0,
		FameNation:  fame.Neutral,
	},
	{
		ID:     "eastwind-archivist",
		Name:   "Eastwind Archivist",
		ZoneID: 203, // Cairngorms Archive
		Greeting: "The archive records every city event. Every flip, every rogue swarm, every myth. " +
			"The Eastwind Owls do not interfere. We catalogue. We remember. " +
			"Ask me what the CAST terminals show and I will answer. Ask me to act and I will not.",
		MinFameRank: 0,
		FameNation:  fame.Sandoria, // The Frequency (archives = information)
	},
	{
		ID:     "jiangshi-warden",
		Name:   "Jiangshi Warden",
		ZoneID: 200, // Detroit Apartment
		Greeting: "The apartment block has been here longer than any crew. " +
			"Jiangshi don't chase the FOs. We hold the building. " +
			"You want to understand the Residential district you talk to the people who never left it.",
		MinFameRank: 0,
		FameNation:  fame.Bastok, // The Bloc
	},
}

// npcByID returns the NPC definition for the given ID, or nil.
func npcByID(id string) *npcDef {
	for i := range npcs {
		if npcs[i].ID == id {
			return &npcs[i]
		}
	}
	return nil
}

// questBank is the global quest registry.
// Includes StarterQuests + TRAPX job unlock chains (S122-04).
var questBank = func() *quest.Bank {
	all := append(quest.StarterQuests, quest.TRAPXChainQuests()...)
	all = append(all, quest.OwlZoneQuests...)
	all = append(all, quest.ExtraQuests...)
	return quest.NewBank(all)
}()

// zoneNamesMap returns zone ID → display name for the cartography package.
func zoneNamesMap() map[int]string {
	m := make(map[int]string, len(zoneDesc))
	for id, desc := range zoneDesc {
		// Use the first sentence or first 20 chars as the zone name.
		name := zoneName(id)
		if name != "" {
			m[id] = name
		} else {
			_ = desc
		}
	}
	return m
}

// ── world state ───────────────────────────────────────────────────────────────

type deadMob struct {
	m         mob.Mob
	respawnAt time.Time
	zoneID    int
}

// mobChainState records the last weapon skill that hit a mob (for skillchain detection).
type mobChainState struct {
	Attrs []skillchain.Resonance
	At    time.Time
	Slot  string // who threw the WS
}

// activeLootPool is a pending treasure pool after a mob kill.
type activeLootPool struct {
	pool    *loot.Pool
	poolID  string
	zoneID  int
	mobKind string // VS13: the emitter every award's lot names
}

type world struct {
	mu               sync.Mutex
	zoneMgr          *zone.Manager
	mobRegs          map[int]*mob.Registry
	minePoints       map[int][]*gather.MiningPoint
	fishPts          map[int][]*gather.FishingPoint
	foodReg          *food.Registry
	deadQueue        []deadMob
	players          map[string]*player // slot → player
	rng              *rand.Rand
	groundDrops      map[int][]*groundDrop      // grounddrops.go: what dead mobs left, per zone
	fieldManuals     map[int]*field.Manual      // zoneID → active manual (nil if none)
	parties          map[string]*party.Party    // partyID (leader slot) → party
	playerParty      map[string]string          // slot → partyID
	xpChains         map[string]*party.XPChain  // partyID → chain
	pendingInvites   map[string]string          // invitee slot → inviter slot
	mobChains        map[string]*mobChainState  // mobID → last WS chain state
	lootPools        map[string]*activeLootPool // poolID → pool
	nmSpawns         map[int][]*nm.NMSpawn      // zoneID → NM spawn definitions
	nmReg            *nm.Registry               // all NMs keyed by ID
	nmSched          *nm.NMRespawnScheduler     // S126-13 respawn scheduler
	modBroker        *modevent.Broker           // GFD-x-123/124: real mod event broker (server/modevent)
	conquestMap      *conquest.Map
	campaignBattle   *campaign.Battle // S126-14 weekly campaign battle
	ah               *market.AuctionHouse
	playerNation     map[string]conquest.Nation // slot → declared nation
	lastConquestTick time.Time
	bazaars          map[string]map[string]int // slot → { itemID: price }
	bankBySlot       map[string]int            // slot → bank balance (flow)
	weatherByZone    map[int]string            // zoneID → current weather (legacy, replaced below)
	lastWeatherTick  time.Time
	weatherEngine    *weather.Engine          // global weather engine (replaces weatherByZone)
	duelMgr          *duel.Manager            // PvP duel state
	mobEnmity        map[string]*enmity.Table // mobID → enmity table
	chatRouter       *chat.Router
	guildReg         *guild.Registry
	wcrisis          *worldcrisis.Crisis
	lastCrisisEndAt  time.Time // WORLD_CRISIS_VS0.md E2: real cooldown, not instant re-trigger
	iduna            *idunaclient.Client
	charIDBySlot     map[string]string           // slot → IDUNA character_id
	npcAttnScenes    map[int]*npcattention.Scene // zoneID → NPC awareness scene (S130-02)
}

var gw *world

// ── TRAPX city simulation state ───────────────────────────────────────────────

// itemdefReg is the server-authoritative item definition registry, loaded from
// data/items.json at startup. Used by cmdEquip for CanEquip + stat delta.
var itemdefReg = itemdef.NewRegistry()
var mobDropReg = mobdrop.NewRegistry()
var spawnReg = spawn.NewRegistry()
var mobVariantReg = mobvariant.NewRegistry()

var (
	foReg             = fieldoffice.NewRegistry()
	attnReg           = attention.NewRegistry()
	intReg            = integrity.NewRegistry()
	techClock         = techpressure.NewClock()
	cityLedger        = ledger.NewLedger()
	watchReg          = watcher.NewRegistry()
	enforceReg        = enforcement.NewRegistry()
	nbhdReg           = neighborhood.NewRegistry()
	timelineReg       = timeline.NewRegistry()
	seenRogueBranches = make(map[int]bool) // ledger seq → already branched
	mogReg            = moghouse.NewRegistry()
	worldEventReg     = func() *worldevent.Registry {
		reg := worldevent.NewRegistry()
		reg.Subscribe(func(e worldevent.Event) {
			broadcastAll(worldevent.FormatMessage(e))
		})
		return reg
	}()
	npcScheduleReg = func() *schedule.Registry {
		reg := schedule.NewRegistry()
		for _, s := range schedule.DefaultSchedules() {
			reg.Register(s)
		}
		return reg
	}()
	warEngine = factionwar.NewEngine([]string{
		"district-residential", "district-commercial", "district-industrial",
		"district-underground", "district-abandoned",
	})
)

func initTRAPXCity() {
	for _, fo := range fieldoffice.DefaultFieldOffices(nil) {
		foReg.Add(fo)
	}
	// VS0 FO preset (S123-05): scene 201 (Detroit School) gets 1 FO;
	// scene 200 (Detroit Apartment) has 2 FOs — 1 pre-held by Jiangshi.
	schoolFO := fieldoffice.New("fo-school-1", 201, 5, 0, 5, nil)
	foReg.Add(schoolFO)
	// Pre-hold apartment FO-1 by the Jiangshi faction.
	if aptFO, ok := foReg.Get("fo-residential-1"); ok && aptFO != nil {
		_, _ = aptFO.Claim("jiangshi-crew", gameclock.Now())
	}

	// Initialise per-district state for all TYLER/TRAPX scenes (200–207).
	for _, id := range []string{
		"district-residential",  // 200 Detroit Apartment
		"district-commercial",   // 201 Detroit School
		"district-industrial",   // 202 Osaka Convenience Store
		"district-underground",  // 203 Cairngorms Archive
		"district-abandoned",    // 204 Vatican Corridors
		"district-underport",    // 205 Osaka Underport
		"district-coastal",      // 206 Kuroshio Coast
		"district-bacons-table", // 207 Bacon's Table
	} {
		intReg.GetOrCreate(id)
		watchReg.GetOrCreate(id)
		enforceReg.GetOrCreate(id)
		nbhdReg.GetOrCreate(id)
	}

	// Jiangshi VS0 preset: Detroit Apartment starts with elevated alertness (Jiangshi document everything).
	watchReg.GetOrCreate("district-residential").AddAlertness(35, gameclock.Now(), "jiangshi_presence")

	// Seed NPC attention scenes (S130-02): 3 canonical TRAPX NPCs.
	// sceneID mirrors TRAPX district zone IDs (200-207).
	// Zone 200 = Detroit Apartment (residential); 203 = Cairngorms Archive (underground).
	scene200 := npcattention.NewScene(200)
	scene200.AddNPC(npcattention.NewNPC("jiangshi-warden", npcattention.FactionGuard, 200))
	scene200.AddNPC(npcattention.NewNPC("heikegani-dock-boss", npcattention.FactionCrimeBoss, 200))
	gw.npcAttnScenes[200] = scene200

	scene203 := npcattention.NewScene(203)
	scene203.AddNPC(npcattention.NewNPC("eastwind-archivist", npcattention.FactionCivilian, 203))
	gw.npcAttnScenes[203] = scene203
}

// ── player ────────────────────────────────────────────────────────────────────

type player struct {
	slot          string
	name          string
	zoneID        int
	pos           mob.Pos
	hp, maxHP     int
	mp, maxMP     int
	tp            *combatTp.TPState
	statFX        *status.Stack
	combat        *mob.PlayerCombat
	travelPending bool      // a combat travel roll is in flight
	svPending     bool      // a SURVIVAL crystal cast is waiting out the combat delay
	svSync        bool      // svmobs.go: this connection is SURVIVAL (svpos seen): it gets SVMOBS every tick
	svZone        int       // the zone the last SVMOBS / arrival was for
	svPeersLast   string    // svpeers.go: the last SVPEERS sent ("" = send the next one whatever it says)
	svPosAt       time.Time // when the last svpos landed (the speed rule's dt)
	svResyncAt    time.Time // svmobs.go: when a stale-epoch report last got the current SVZONE again
	svSavedAt     time.Time // svmobs.go: when the hero's place was last saved to IDUNA while playing
	svEpoch       int       // svmobs.go svArrive: bumped each time the server moves the hero; svpos reports from an older epoch are dropped
	svTgt         string    // svmobs.go: the auto-attack target last told to the client (SVTGT), "" = none
	svWeatherLast string    // svweather.go: the last SVWEATHER sent ("" = send the next one whatever it says)
	svWeatherAt   time.Time // svweather.go: when it was sent (a heartbeat re-sends it, so a page that was still loading gets it)
	svRoster      bool      // svroster.go: a GUI client asked for SVROSTER (the live mob buttons)
	svActorsLast  string    // actor_view.go: the last SVACTORS snapshot sent ("" = send the next one whatever it says)
	svCraftOpen   bool      // svcraft.go: a Hamr World crafting window is up (`svcraft open`)
	svCraftForce  bool      // svcraft.go: send the next SVCRAFT snapshot even if the rows did not change
	svCraftLast   string    // svcraft.go: the last SVCRAFT snapshot sent ("" = send the next one whatever it says)
	svCraftSig    uint64    // svcraft.go: signature of the (recipe, affordable count) rows last sent
	rollAt        time.Time // roll.go: the last roll
	rollStreak    int       // roll.go: rolls in a row (the Fibonacci backoff's index)
	fishBiteAt    time.Time // fishing.go: a MUD cast's line is in the water until then (zero = not fishing)
	fishZone      int       // fishing.go: the zone the line was cast in
	svRosterLast  string    // svroster.go: the last SVROSTER sent, so an unchanged roster is not resent
	svLastCast    time.Time // the last SURVIVAL cast, for the re-cast guard
	miningSkill   float64
	fishingSkill  float64
	// syncedMiningSkill/syncedFishingSkill (2026-09-12, founder real-time: "can we make sure
	// fishing skill persists too?") mirror headlessSyncedLevel/XP/Flow's own real delta-sync
	// shape, applied to gather skills -- see char_progress_sync.go's syncGatherSkills. Unlike
	// level (xp.MinLevel is never 0), a genuinely untrained skill IS 0.0, so there is no "never
	// baselined" sentinel value here; every real connect path instead explicitly sets both of
	// these to match whatever was just loaded from IDUNA (or 0/0 for a brand-new character with
	// nothing to load), so the first delta check is naturally zero rather than needing a
	// separate baseline branch.
	syncedMiningSkill  float64
	syncedFishingSkill float64
	// syncedHP/syncedMP (vitals_persist.go) are the last HP/MP actually written to the vitals
	// store this session -- syncCharVitals' own delta check. Every login path sets them to the
	// restored pools, so the first tick never rewrites what was just loaded.
	syncedHP   int
	syncedMP   int
	foodEffect *food.FoodEffect
	fameStore  *fame.Store
	charXP     *xp.CharXP // ALWAYS an alias into jobXP[p.jobID] -- see switchActiveJob's own doc comment
	// jobXP (GFD-124433, founder: "when you are a lvl 10 warrior in gfd and you switch to RDM
	// for the first time you go back to lvl 1... separate lvls/job") holds every job this
	// character has ever played, each with its own real, independently-earned level/XP.
	// charXP above is kept as a live alias into this map's entry for p.jobID, so every existing
	// read/write of p.charXP.* throughout this file stays correct with zero changes -- only
	// switchActiveJob (called from cmdSetJob) needs to know this map exists at all.
	jobXP     map[string]*xp.CharXP
	homePoint *homepoint.State
	wsSkill   string // current weapon skill name (from CanonicalWeaponSkills)
	// weaponSkills (S412-06, founder real-time weapon-skill-leveling design burst) is real,
	// new per-weapon-TYPE mastery -- the same fishing/mining-shaped skill-gain-on-use shape as
	// miningSkill/fishingSkill above, keyed by itemdef.ItemDef.WeaponType ("sword", "dagger",
	// "axe", "h2h", etc.), not by wsSkill (the currently SELECTED weapon skill ABILITY name).
	// See apps2/mud/weapon_skill_level.go. Nil until first use -- gainWeaponSkill lazily
	// initializes it, matching every other lazily-initialized player map in this file.
	weaponSkills map[string]int
	jobID        string // current job (job.JobID, default "WAR")
	// isGuest (SSH_TRANSPORT_IDENTITY_SPEC.md Stage 1, founder-supplied spec + Amendment 1,
	// 2026-09-12) marks an anonymous telnet connection -- true for every real handleConn
	// session, always false (Go's own zero value) for a headless/Town-GUI session, which
	// already carries a real WOTAN-authenticated characterID rather than a typed name. See
	// guestGate's own doc comment for what this actually gates. Named "guest" rather than
	// "telnet" deliberately, matching the spec's own framing: once SSH ships (a later stage,
	// not built yet), a real SSH connection with no bound identity is still a guest -- the
	// distinction this flag draws is "has a durable, accountable identity," not "which
	// transport." Every real connection today is telnet, so this is always true for now.
	isGuest bool
	// sshFingerprint (SSH_TRANSPORT_IDENTITY_SPEC.md §3.2, Stage 5) is the real SSH public key
	// fingerprint that authenticated this session, non-empty only for an identified (non-guest)
	// SSH connection -- empty for telnet and for headless sessions. Its only real use is
	// cmdKeyRevoke's own "revoke a key other than the one in use" enforcement: a session can
	// never revoke the exact key it's currently connected with.
	sshFingerprint string
	// lastActionAt (JOB_SPELL_SYSTEM_NORTHSTAR.md §1, universal lockout -- founder direction
	// 2026-09-12, "do a 1 s lockout") backs checkUniversalLockout's own real recovery window,
	// shared across BOTH /ja and cast (a single spell/ability action economy, not one timer per
	// command) so a player can't chain-spam different abilities back to back with zero real gap.
	// Zero value (time.Time{}) means "never acted" -- time.Since of that is enormous, so a
	// brand-new player's very first action is never blocked by it.
	lastActionAt time.Time
	// lastInputAt is when this session last sent any input (handle). A duel where a fighter has sent
	// nothing for duelIdleWindow before it ends is unrated (duel_ladder.go).
	lastInputAt time.Time
	// pityOwnHit/pityOwnCrit/pityAvoidHit/pityAvoidCrit (JOB_SPELL_SYSTEM_NORTHSTAR.md §5, combat
	// formula overhaul) back combat_formula.go's own pityRoll -- real per-player marble-bag+
	// pity state (server/rng.MarbleBagPick's own [2]int pity slice), one pair per real binary
	// combat roll this player can be on either side of. Own* = this player's own attacks
	// landing/critting; Avoid* = incoming mob attacks missing/not-critting this player. All four
	// are independent counters (a landing streak on offense says nothing about a defense
	// drought) and persist for the whole session -- a real, named v0 simplification, not reset
	// per-encounter/per-target yet (§5's own doc names this as a real future refinement).
	pityOwnHit    [2]int
	pityOwnCrit   [2]int
	pityAvoidHit  [2]int
	pityAvoidCrit [2]int
	// pendingAttackBonus/pendingGuaranteedCrit (JOB_SPELL_SYSTEM_NORTHSTAR.md §0.5/§6, founder
	// direct follow-up: "does boost increase your attack? does sneak attack guarantee a
	// critical...?") are real, one-shot effects consumed by this player's own NEXT LANDED
	// auto-attack (resolvePlayerAutoAttackDamage) -- Boost/Sneak Attack used to just print a
	// message with no real effect at all. Deliberately NOT consumed by a missed swing (checked
	// before either flag is read), so whiffing right after activating one doesn't waste it.
	pendingAttackBonus    float64
	pendingGuaranteedCrit bool
	// kitRecasts: per-spell recast deadlines for the data-driven spell kit (kit.go). coating: an armed
	// melee coating (Envenom, Drain Samba ...) that applies its effect on the next landed hits.
	kitRecasts map[string]time.Time
	// ship voyage state (voyage.go)
	voyageTo    int
	voyageAt    time.Time
	voyageHalf  bool
	sailWarned  bool
	syncedCraft map[string]float64 // craft skill baselines for the IDUNA delta sync
	coating     *weaponCoating
	// castingSpell/castingCompletesAt (JOB_SPELL_SYSTEM_NORTHSTAR.md §1 Phase 1 remainder, "real
	// cast time" -- case 3 of the four timing models named there) back the real deferred-cast
	// mechanism in ability.go: non-empty/non-zero only while a spell with CastTime > 0 is resolving.
	// Checked by checkNotCasting (shared by both cmdCast and cmdJA -- casting a spell blocks a JA
	// attempt and vice versa, one shared action economy, matching lastActionAt's own reasoning
	// above) and cleared either when the deferred completion runs or (see ability.go's own doc
	// comment) never, if the player disconnects first -- a dead player is simply never looked up
	// again by slot, so a stale non-zero value on an abandoned struct is harmless.
	castingSpell       string
	castingCompletesAt time.Time
	inventory          map[string]int // itemID → quantity
	craftSkill         *craft.CraftSkill
	flow               int
	guildID            string // linkshell guild ID ("" = none)
	equip              *gear.Equipment
	isInvisible        bool
	invisExpires       time.Time
	isSneaking         bool
	sneakExpires       time.Time
	isResting          bool
	dru                druidState   // the Druid's form and effects (druid.go); zero value = none
	charJob            *job.CharJob // main+sub job pairing (nil until initialized)
	meritBank          *merit.MeritBank
	recastTracker      *job.RecastTracker
	petSlot            *pet.Slot             // BST pet companion (non-nil always; pet.IsAlive() = has pet)
	petHeel            bool                  // true = pet does not attack (heel mode)
	k9Swarm            *k9.Swarm             // TRAPX: active K9 swarm (nil if none deployed)
	disguise           npcattention.Disguise // stealth identity (S130-02); default = no disguise
	questJournal       *quest.Journal        // NPC quest progress
	atlas              *cartography.Atlas    // explored zone map
	chatLang           autotranslate.Lang    // preferred chat language; default EN
	conn               net.Conn
	w                  *bufio.Writer
	inbox              chan string
	// headlessBuf (2026-08-02, HEADLESS_SESSION_NORTHSTAR.md Milestone 1+, founder: "the real MUD
	// combat system" for GoblinFoxDragon's Town scene): non-nil only for a headless player (see
	// getOrCreateHeadlessPlayer) -- w wraps this buffer instead of a real net.Conn, same
	// bufio.Writer abstraction every existing send/sendf call already goes through unchanged.
	// nil for every real telnet player. Registered directly into gw.players like any other
	// player, so the real 1Hz gameLoop()/tickAll() resolves its combat (auto-attack, TP, enmity,
	// kill/loot/XP via resolveKill) exactly as it would for a live telnet session -- no changes
	// to tickAll() itself were needed for this.
	headlessBuf *bytes.Buffer
	// headlessSyncedLevel/XP/Flow (2026-08-02): a real telnet player's level/XP/flow persist to
	// IDUNA on disconnect (handleConn's own defer block) -- a headless session never
	// disconnects (it stays registered in gw.players for the rest of the process's life once
	// created, so tickAll() keeps resolving its combat), so that defer never fires. Tracked here
	// so runHeadlessCommand can persist a delta after every command instead, same
	// UpdateCharacterLevel/CreditGold/DeductGold calls, just driven by "did anything change
	// since the last sync" rather than "did the connection just close." Unused (stays zero) for
	// every real telnet player.
	headlessSyncedLevel int
	headlessSyncedXP    int
	flowPullTick        int // ticks since the last IDUNA balance pull (char_progress_sync.go)
	headlessSyncedFlow  int
	// headlessSyncedInventory (S252-00/01, GFD-AH-93944 -- real fix for the Auction House
	// "no items shown" bug): same real reasoning as headlessSyncedLevel/XP/Flow above, applied
	// to the flat stackable-material map. A snapshot of what IDUNA already has, so
	// runHeadlessCommand's own delta check only pushes a real whole-map upsert when p.inventory
	// has actually changed since the last sync -- not every command, most of which never touch
	// inventory at all.
	headlessSyncedInventory map[string]int
	// headlessLastActive (2026-08-02, HEADLESS_SESSION_NORTHSTAR.md M4, founder: "sync up town
	// with the MUD" arc's own named follow-up): updated on every runHeadlessCommand call. A
	// background sweep (see evictIdleHeadlessSessions) drops any headless session idle past
	// headlessIdleTimeout, flushing state the same way a real telnet disconnect would. Zero/unused
	// for every real telnet player -- their own liveness is the TCP connection itself.
	headlessLastActive time.Time
}

func (p *player) send(msg string) {
	p.w.WriteString(normalizeLineEndings(msg) + "\r\n")
	p.w.Flush()
}

func (p *player) sendf(f string, args ...interface{}) {
	p.send(fmt.Sprintf(f, args...))
}

func (p *player) prompt() {
	netHaste := hasteTotal(p)
	wx := ""
	if gw != nil && gw.weatherEngine != nil {
		ph := gw.weatherEngine.Phase()
		if ph != "" && ph != "Clear" && ph != "None" {
			wx = fmt.Sprintf("  %s", ph)
		}
	}
	p.sendf("\r\n[ Lv.%d  HP:%d/%d  MP:%d/%d  TP:%d  Haste:%d%%  Zone:%s%s ]",
		p.charXP.Level, p.hp, p.maxHP, p.mp, p.maxMP, p.tp.Current,
		netHaste, zoneName(p.zoneID), wx)
	p.sendf("> ")
}

func zoneName(id int) string {
	// Same real nil-safety shape prompt() already uses for gw.weatherEngine just above --
	// found live while unit-testing cmdUseItem's new effects (use_item_test.go constructs a
	// bare *player with no package-level gw at all, the same real gap every other command
	// handler's own untested prompt() call already had).
	if gw != nil && gw.zoneMgr != nil {
		if z, ok := gw.zoneMgr.Get(id); ok {
			return z.Name
		}
	}
	return fmt.Sprintf("Zone%d", id)
}

// nextWeeklyReset returns the next Monday 00:00 UTC at or after now.
func nextWeeklyReset(now time.Time) time.Time {
	// Monday = weekday 1.
	daysTillMonday := (int(time.Monday) - int(now.Weekday()) + 7) % 7
	if daysTillMonday == 0 && (now.Hour() > 0 || now.Minute() > 0 || now.Second() > 0) {
		daysTillMonday = 7
	}
	next := time.Date(now.Year(), now.Month(), now.Day()+daysTillMonday, 0, 0, 0, 0, time.UTC)
	return next
}

// ── game world init ───────────────────────────────────────────────────────────

func initWorld() *world {
	w := &world{
		mobRegs:          make(map[int]*mob.Registry),
		minePoints:       make(map[int][]*gather.MiningPoint),
		players:          make(map[string]*player),
		rng:              rand.New(rand.NewSource(time.Now().UnixNano())), // wallclock: RNG seed entropy, not game time
		fieldManuals:     make(map[int]*field.Manual),
		parties:          make(map[string]*party.Party),
		playerParty:      make(map[string]string),
		xpChains:         make(map[string]*party.XPChain),
		pendingInvites:   make(map[string]string),
		mobChains:        make(map[string]*mobChainState),
		lootPools:        make(map[string]*activeLootPool),
		playerNation:     make(map[string]conquest.Nation),
		lastConquestTick: gameclock.Now(),
		bazaars:          make(map[string]map[string]int),
		bankBySlot:       make(map[string]int),
		weatherByZone:    map[int]string{0: "Clear", 1: "Clear", 2: "Clear", 3: "Clear", 4: "Clear"},
		lastWeatherTick:  gameclock.Now(),
		weatherEngine:    weather.New(),
		duelMgr:          duel.NewManager(),
		mobEnmity:        make(map[string]*enmity.Table),
		chatRouter:       chat.New(),
		guildReg:         guild.New(),
		wcrisis:          worldcrisis.New(),
		iduna:            newIdunaClient(), // training.go: the in-memory stand-in under --training
		charIDBySlot:     make(map[string]string),
		npcAttnScenes:    make(map[int]*npcattention.Scene),
		// GFD-NM-123: real, found-live bug fixed in this same pass -- nm.HillsNMs()/CavesNMs()
		// (nm-great-beetle, nm-ancient-wolf, nm-bone-knight, nm-venom-queen) have existed as
		// real Go data since S126-13's own hero-lineup-era work, but were never added here --
		// only zones 0/3 were ever wired into nmSpawns, so the placeholder-kill trigger loop
		// below (gw.nmSpawns[p.zoneID]) could never find zone 1/2's own real NM definitions.
		// Every one of these 4 NMs has been silently unreachable (registered in nmReg for
		// listing purposes, but never actually triggerable) since they were written.
		nmSpawns: map[int][]*nm.NMSpawn{
			0: nm.MeadowNMs(),
			1: nm.HillsNMs(),
			2: nm.CavesNMs(),
			3: nm.SwampNMs(),
		},
	}

	// Build NM registry + respawn scheduler (S126-13).
	w.nmReg = nm.NewRegistry()
	for _, spawns := range w.nmSpawns {
		for _, s := range spawns {
			w.nmReg.Register(s)
		}
	}
	w.nmSched = nm.NewNMRespawnScheduler(w.nmReg)

	// GFD-x-123/124: real mod event broker, first real slice. "mob.death" is published by
	// resolveKill with a real I32 payload (1 = the killed mob was a Notorious Monster, 0 =
	// not); subscribed here to a real PARENA mod compiled via BURROW's Go emission target
	// (PARENA/stdlib/gfd/nm_bonus_mod.prn -> internal/burrowgen.OnGfdMobDeathXpBonusPercent,
	// generated Go committed, same "generate once, commit, call by name" precedent
	// action_bar_mod.prn's own C-target build already established for the GUI client) --
	// the mod decides the real bonus XP percent for an NM kill, host Go applies it to
	// resolveKill's own baseXP. Real, deliberately generic: any future core code can Publish a
	// new named event, any future mod can Subscribe a handler, without touching this broker's
	// own code.
	w.modBroker = modevent.NewBroker()
	w.modBroker.Subscribe("mob.death", func(payload int32) int32 {
		return burrowgen.OnGfdMobDeathXpBonusPercent(payload)
	})

	w.zoneMgr = zone.New(zone.DefaultZones())

	w.conquestMap = conquest.NewMap()
	for _, r := range conquest.DefaultRegions() {
		w.conquestMap.AddRegion(r)
	}

	// Campaign Battle: starts at next Monday 00:00 UTC, 24h cycle (S126-14).
	campaignStart := nextWeeklyReset(gameclock.Now().UTC())
	w.campaignBattle = campaign.NewBattle(campaignStart, campaign.DefaultCycleDuration)
	for _, cn := range campaign.DefaultNodes() {
		w.campaignBattle.AddNode(cn)
	}

	w.ah = market.New()

	for _, zoneID := range []int{0, 1, 2, 3, 4} {
		w.mobRegs[zoneID] = mob.New()
	}
	// GFD-993944 dungeon zones (208-215, one per mob.DungeonRoster entry): reuses worldapi/
	// server/mob's own DungeonLayout/GenerateDungeonSpawns pipeline (real and tested since
	// GFD-MOBSPAWN-001 Phase 5), routed through apps2/mud instead of apps2/server-go -- founder
	// decision, real-time: apps2/server-go has zero mob registry (PvP-only), every other real
	// PvE zone (Meadow/Hills/Caves/Swampville/Town) already lives here, so dungeons do too.
	// Real, honest v0 scope: one shared, persistent instance per named dungeon (same as
	// Hills/Caves), not per-party procedural instancing -- server/worldapi's own
	// DungeonInstanceRegistry (apps2/server-go, Milestone 1) stays real and shipped but unused
	// by this path; true per-party instancing is real, separate, deferred future work, not
	// silently dropped.
	for i := range mob.DungeonRoster {
		w.mobRegs[dungeonZoneBase+i] = mob.New()
	}

	// Load mob spawn toggles (GFD-MOBSPAWN-001 Phase 2: "control if we want to turn bunnies on
	// or off in the meadow etc"). Non-fatal: an unreachable file just leaves every kind enabled
	// (spawn.NewRegistry's own real fail-open default), matching the exact pre-existing
	// behavior before this registry existed.
	if err := loadSurvivalCrystals("data/maps/survival_city.wmap"); err != nil {
		fmt.Printf("warn: survival crystals: %v (SURVIVAL casts will be refused)\n", err)
	}
	if err := spawnReg.LoadFile("data/mob_spawns.json"); err != nil {
		fmt.Printf("warn: spawn rules load: %v (all mob kinds enabled by default)\n", err)
	}
	// Load difficulty-tier variants (Phase 4: "some way harder mobs pretty close to lower level
	// mobs with the same model and texture just a different name"). Non-fatal: an unreachable
	// file just means no variants spawn, never a world-init failure.
	if err := mobVariantReg.LoadFile("data/mob_variants.json"); err != nil {
		fmt.Printf("warn: mob variant load: %v (no difficulty-tier variants this run)\n", err)
	}
	// Load the dungeon boss/elite roster override (Phase 5). Non-fatal: falls back to the real,
	// compiled-in mob.DungeonRoster default if the file is missing or malformed.
	if err := mob.LoadDungeonRosterOverride("data/dungeon_roster.json"); err != nil {
		fmt.Printf("warn: dungeon roster override: %v (using the compiled-in default roster)\n", err)
	}
	variantSpawnedInZone := make(map[string]bool) // "zoneID:displayName" -> already placed one
	nmSpawnedInZone := make(map[string]bool)      // "zoneID:kind" -> NM already registered for this base kind
	spawnInto := func(zoneID int, mobs []mob.Mob) {
		for _, m := range mobs {
			if !spawnReg.Enabled(zoneID, m.Kind) {
				continue
			}
			_ = w.mobRegs[zoneID].Spawn(m)
			// Exactly one variant instance per registered rule per zone, templated from the
			// first real base-kind mob encountered and spawned right next to it -- see
			// mob.ApplyVariant's own doc comment. "A rare, harder mob near the normal ones," not
			// a whole parallel roster (a 1:1 variant-per-base-mob would out-populate the base
			// kind itself, not read as a special encounter). A variant follows the same
			// spawnReg.Enabled gate as its base kind, so disabling a kind in a zone also
			// disables its variants there.
			for _, v := range mobVariantReg.ForBaseKind(m.Kind) {
				key := fmt.Sprintf("%d:%s", zoneID, v.DisplayName)
				if variantSpawnedInZone[key] {
					continue
				}
				variantSpawnedInZone[key] = true
				variant := mob.ApplyVariant(m, m.ID+"-variant-"+strings.ToLower(strings.ReplaceAll(v.DisplayName, " ", "-")), v.DisplayName, v.PowerMul)
				_ = w.mobRegs[zoneID].Spawn(variant)
			}
			// GFD-NM-123 ("the mob spawn interface can optionally specify a notorious monster
			// spawn for one of the base mobs"): data-driven NM registration, same real
			// mechanism nm.MeadowNMs()/HillsNMs()/etc already use in hardcoded Go, now
			// reachable from data/mob_spawns.json's own "nm" block without writing a new Go
			// function -- see server/spawn.NMRule's own doc comment. First real base-kind mob
			// encountered in this zone becomes the NM's placeholder (real, same "spawn right
			// next to the base kind" precedent the variant loop above already established),
			// exactly one NM per rule per zone (a rule with no "nm" block spawns none, the
			// common case).
			if cfg := spawnReg.NMFor(zoneID, m.Kind); cfg != nil {
				key := fmt.Sprintf("%d:%s", zoneID, m.Kind)
				if !nmSpawnedInZone[key] {
					nmSpawnedInZone[key] = true
					nmSpawn := &nm.NMSpawn{
						ID:             cfg.ID,
						PlaceholderID:  m.ID,
						SpawnChance:    cfg.SpawnChance,
						WindowOpen:     time.Duration(cfg.WindowOpenSec) * time.Second,
						WindowClose:    time.Duration(cfg.WindowCloseSec) * time.Second,
						RespawnMinutes: cfg.RespawnMinutes,
					}
					w.nmReg.Register(nmSpawn)
					w.nmSpawns[zoneID] = append(w.nmSpawns[zoneID], nmSpawn)
				}
			}
		}
	}

	spawnInto(0, mob.MeadowWormSpawns())
	// S189-07: seeds the Meadow with goblin/fox NPCs generated by apps2/crystal's
	// own boids/ecosystem simulation, if a seed file has been produced (see
	// apps2/crystal/main.go's `-seed`/`-seed-out` flags). Optional/additive --
	// MeadowCrystalSpawns returns (nil, nil) if the env var is unset or the file
	// doesn't exist, so world init never fails or changes behavior without one.
	if crystalMobs, err := mob.MeadowCrystalSpawns(os.Getenv("CRYSTAL_SEED_PATH")); err != nil {
		log.Printf("crystal seed load failed (non-fatal, Meadow just won't have crystal NPCs): %v", err)
	} else {
		spawnInto(0, crystalMobs)
	}
	// Zone 1 (Hills) and Zone 2 (Caves): real, found-live bug fixed in the same pass that added
	// spawnReg above -- HillsSpawns() and CavesSpawns() have existed since S189's own hero-lineup
	// work but were never actually called from world init, so these two zones have been silently
	// empty (registered, reachable, but mobless) in the live server the entire time. First real
	// population for both.
	spawnInto(1, mob.HillsSpawns())
	spawnInto(2, mob.CavesSpawns())
	spawnInto(3, mob.SwampvilleSpawns())
	// Zone 4 (Town Square, 2026-08-02): starter-area worm for GoblinFoxDragon's Battlegrounds-GUI
	// Town scene. See zone.DefaultZones' own doc comment for why this is a real, separate zone
	// rather than a reuse of Meadow.
	spawnInto(4, mob.TownSquareWormSpawns())

	// Eastwind Owl cluster (zones 10-18): branches off Meadow/Hills/Caves/Swamp, mob strength
	// rising zone over zone. Base mobs come from the generated mob.OwlZoneMobs ring tables;
	// harder variants, NMs and per-zone toggles come from data/mob_variants.json and
	// data/mob_spawns.json (IDUNA mob-spawn admin) through the same spawnInto path as every
	// other zone. Content source: scripts/gen_owl_zones.py.
	for _, zid := range mob.OwlZoneIDs() {
		w.mobRegs[zid] = mob.New()
		if err := w.zoneMgr.AddZone(&zone.Zone{ID: zid, Name: owlZoneNames[zid], SpawnX: 0, SpawnY: 2, SpawnZ: 0}); err != nil {
			fmt.Printf("warn: owl zone %d registration: %v\n", zid, err)
			continue
		}
		spawnInto(zid, mob.OwlZoneSpawns(zid))
	}

	// GFD-993944: register the 8 real named dungeon zones (see the mobRegs init loop above for
	// the real decisive routing reasoning) and populate each with a real, deterministically
	// seeded layout + mob.GenerateDungeonSpawns roster -- the exact same DungeonRoster content
	// DUNGEON_NORTHSTAR.md §7 already named, not placeholder content. Seed = dungeon index + 1
	// (0 reserved, matching GenerateDungeonLayout's own doc comment convention of a real,
	// meaningful non-zero seed) -- fixed, not per-session-random, since this is a v0 shared
	// persistent instance, not a per-party procedural one (see above).
	// Multi-room dungeons (scripts/gen_dungeons.py): each roster dungeon is its entrance zone
	// (dungeonZoneBase+i, safe, empty) plus five connected room zones with level-scaled mobs, an
	// elite or two and a boss. The boss and elites come from the (IDUNA-editable) dungeon roster.
	for i := range mob.DungeonRoster {
		if err := w.zoneMgr.AddZone(&zone.Zone{ID: dungeonZoneBase + i, Name: mob.DungeonRoster[i].Name, SpawnX: 0, SpawnY: 2, SpawnZ: 0}); err != nil {
			fmt.Printf("warn: dungeon zone %d registration: %v\n", dungeonZoneBase+i, err)
		}
	}
	for _, room := range mob.DungeonRoomTable {
		if room.Index == 0 {
			continue
		}
		name := room.Name
		if room.Dungeon < len(mob.DungeonRoster) {
			name = mob.DungeonRoster[room.Dungeon].Name + ": " + room.Name
		}
		w.mobRegs[room.ZoneID] = mob.New()
		if err := w.zoneMgr.AddZone(&zone.Zone{ID: room.ZoneID, Name: name, SpawnX: 0, SpawnY: 2, SpawnZ: 0}); err != nil {
			fmt.Printf("warn: dungeon room %d registration: %v\n", room.ZoneID, err)
			continue
		}
		spawnInto(room.ZoneID, mob.DungeonRoomSpawns(room.ZoneID))
	}

	w.minePoints[0] = gather.MeadowMiningPoints()
	w.minePoints[3] = gather.SwampMiningPoints()

	w.fishPts = make(map[int][]*gather.FishingPoint)
	w.fishPts[0] = gather.MeadowFishingPoints()
	w.fishPts[3] = gather.SwampFishingPoints()

	w.foodReg = food.NewRegistry(append(food.StandardFoods(), loreFoods...))

	// Duel results go to the per-character ladder (duel_ladder.go), which survives restarts and reconnects.
	w.duelMgr.OnResult = onDuelResult
	return w
}

// ── XP helpers ────────────────────────────────────────────────────────────────

// mobXP is the experience a mob kill is worth after the phi-squared haircut (never less than 1).
func mobXP(raw int) int {
	if raw <= 0 {
		return 0
	}
	if v := int(float64(raw) * xpHaircut); v >= 1 {
		return v
	}
	return 1
}

// awardXP grants xpAmount to p, applying field manual bonus for their zone.
// Must be called with gw.mu held.
func awardXP(p *player, baseXP int, now time.Time) {
	total := baseXP
	if m, ok := gw.fieldManuals[p.zoneID]; ok && m != nil {
		total = field.ApplyAll(baseXP, p.zoneID, now, []*field.Manual{m})
	}
	leveled, err := p.charXP.AddXP(total)
	p.homePoint.CurrentXP = p.charXP.CurrentXP
	if err == xp.ErrAtCap {
		// At level cap: XP converts to merit points.
		gained, merr := p.meritBank.Earn(total)
		if gained > 0 {
			p.sendf("  Merit: +%d point(s) (%d/%d banked)",
				gained, p.meritBank.Points, merit.MeritCap)
		} else if merr == merit.ErrMeritCapReached {
			p.sendf("  XP: +%d (Level cap 99 + merit cap reached)", total)
		} else {
			p.sendf("  XP: +%d (Level cap 99)", total)
		}
		return
	}
	needed := p.charXP.XPToNextLevel()
	if total != baseXP {
		p.sendf("  XP: +%d (x2 field manual bonus!  Lv.%d  %d/%d to next)",
			total, p.charXP.Level, p.charXP.CurrentXP, needed)
	} else {
		p.sendf("  XP: +%d (Lv.%d  %d/%d to next)", total, p.charXP.Level, p.charXP.CurrentXP, needed)
	}
	if leveled {
		applyJobStats(p)
		refillOnLevelUp(p)
		p.sendf("  >>> LEVEL UP! You are now level %d! (HP: %d/%d  MP: %d/%d) <<<",
			p.charXP.Level, p.hp, p.maxHP, p.mp, p.maxMP)
		broadcastZoneNoLock(p.zoneID, fmt.Sprintf(">>> %s reaches level %d! <<<", p.name, p.charXP.Level), p.slot)
	}
}

// broadcastZoneNoLock sends msg to all players in zoneID except exceptSlot.
// Does NOT acquire gw.mu — only call when already holding the lock.
func broadcastAll(msg string) {
	for _, op := range gw.players {
		op.send("\r\n" + msg)
		op.prompt()
	}
}

func broadcastZoneNoLock(zoneID int, msg, exceptSlot string) {
	for _, op := range gw.players {
		if op.zoneID == zoneID && op.slot != exceptSlot {
			op.send("\r\n" + msg)
			op.prompt()
		}
	}
}

// resolveKill handles mob kill: XP award (solo or party), chain bonus, respawn queuing.
// Must be called with gw.mu held.
func resolveKill(p *player, killedMob *mob.Mob, reg *mob.Registry, now time.Time) {
	baseXP := killedMob.MaxHP * xpPerHP
	if d, ok := hnmByID[killedMob.ID]; ok {
		baseXP = d.XP // a fixed, sane award instead of HP*10
		hnmKilled(d, p.name, now)
	}
	baseXP = mobXP(baseXP)

	// GFD-x-123/124: real mod event broker "mob.death" publish -- any subscribed mod can react
	// to a kill with a real, typed I32 decision. Real content today: the "nm-" ID prefix is the
	// same existing convention this function's own World Crisis intercept check below already
	// uses to detect an NM kill; a subscribed mod (PARENA/stdlib/gfd/nm_bonus_mod.prn) decides
	// the real bonus XP percent, summed across every subscriber in case more than one mod wants
	// to react to the same kill.
	isNM := int32(0)
	if strings.HasPrefix(killedMob.ID, "nm-") {
		isNM = 1
	}
	bonusPercent := 0
	for _, pct := range gw.modBroker.Publish("mob.death", isNM) {
		bonusPercent += int(pct)
	}
	if bonusPercent > 0 {
		baseXP += baseXP * bonusPercent / 100
		p.sendf("  [Mod] Notorious Monster bonus: +%d%% XP", bonusPercent)
	}

	partyID, inParty := gw.playerParty[p.slot]
	if inParty {
		pt, ok := gw.parties[partyID]
		if ok {
			chain := gw.xpChains[partyID]
			chainBonus := chain.Record(now.UnixNano())
			chainXP := baseXP + baseXP*chainBonus/100
			if chainBonus > 0 {
				// Founder 2026-11-30 asked whether "chaining" meant kills happening off-screen. It does: the chain counts every
				// kill credited to the party within party.ChainTimeout, and some kills land out of sight (Venom hits the whole
				// zone, poison ticks, pets, AoE abilities; Hamr World draws only the nearest wm_mobsync ms-snapshot-max mobs).
				// So the line names the kill it counted.
				p.sendf("  Chain bonus: +%d%%  (party chain #%d: %s %s)", chainBonus, chain.Count, displayMobID(killedMob.ID), killedMob.Label())
			}

			allMembers := pt.All()
			// Only members in the same zone share XP.
			dists := make([]float64, len(allMembers))
			for i, slot := range allMembers {
				if op, ok := gw.players[slot]; ok && op.zoneID == p.zoneID {
					dists[i] = 0 // in range
				} else {
					dists[i] = partyXPRange + 1 // out of range
				}
			}
			split := pt.XPSplit(chainXP, dists, partyXPRange)
			for i, slot := range allMembers {
				if split[i] > 0 {
					if op, ok := gw.players[slot]; ok {
						awardXP(op, split[i], now)
					}
				}
			}
		} else {
			awardXP(p, baseXP, now)
		}
	} else {
		// Solo XP chain
		_ = gw.xpChains // no chain for solo players in this implementation
		awardXP(p, baseXP, now)
	}

	// Queue mob respawn (HNMs come back on their own 24 hour timer instead).
	if !isHNM(killedMob.ID) {
		gw.deadQueue = append(gw.deadQueue, deadMob{
			m:         *killedMob,
			respawnAt: now.Add(respawnDelay),
			zoneID:    p.zoneID,
		})
	}

	// Loot pool.
	openLootPool(p, killedMob, now)
	// What it leaves on the ground (grounddrops.go): a regular mob maybe an extra crystal, an NM maybe a gun.
	groundDropOnKill(p, killedMob, now)

	// Clear enmity table for this mob.
	if et := gw.mobEnmity[killedMob.ID]; et != nil {
		et.Clear()
	}
	delete(gw.mobEnmity, killedMob.ID)

	// Conquest: award kill points to the player's declared nation.
	if nation := gw.playerNation[p.slot]; nation != conquest.NationNeutral {
		pts := 1 + killedMob.MaxHP/50
		_ = gw.conquestMap.AddPoints(p.zoneID, nation, pts)
	}

	// Quest kill tracking.
	updated := p.questJournal.RecordKill(killedMob.Kind)
	if len(updated) > 0 {
		saveQuestJournal(p)
	}
	for _, qid := range updated {
		if st, ok := p.questJournal.Active[qid]; ok {
			if q, err := questBank.Get(qid); err == nil {
				need := q.RequireKills[killedMob.Kind]
				have := st.KillProgress[killedMob.Kind]
				p.sendf("  [Quest] %s — %s: %d/%d", q.Title, killedMob.Kind, have, need)
			}
		}
	}

	// NM placeholder check.
	for _, spawn := range gw.nmSpawns[p.zoneID] {
		if spawn.PlaceholderID == killedMob.ID {
			spawn.OnPlaceholderKilled(now)
			broadcastZoneNoLock(p.zoneID,
				fmt.Sprintf("[!!!] The slaying of %s has disturbed something nearby...", killedMob.Kind), "")
		}
	}

	// World Crisis: NM kills (ID prefix "nm-") contribute to Intercept objective.
	if strings.HasPrefix(killedMob.ID, "nm-") {
		_ = gw.wcrisis.CompleteObjective(worldcrisis.ObjectiveIntercept, 10, now)
		for _, cp := range gw.players {
			cp.sendf("\r\n[Crisis] %s vanquished! Intercept objective advanced. (LEY +10)", killedMob.Kind)
			cp.prompt()
		}
		// Schedule respawn (S126-13): NMs with RespawnMinutes > 0 will repop.
		gw.nmSched.OnKill(killedMob.ID, p.zoneID, now)
	}

	// World Crisis: Sunderworm Head kills contribute to the Anchor objective (WORLD_CRISIS_VS0.md
	// B1's "keep pylons alive" framing doesn't literally fit a boss fight, but ObjectiveAnchor
	// had zero real implementation anywhere before this -- defined in the enum, only ever
	// referenced by worldcrisis_test.go. Real bug found while scoping the Sunderworm work:
	// Anchor was the one of the three required concurrent objectives with no player-facing
	// action at all, meaning Final Window's own 3-objective gate could never actually be met in
	// practice. Killing a Head is a real, on-theme "anchor" action -- collapsing one of the two
	// fronts the Split War opened.
	if strings.HasPrefix(killedMob.ID, "sunderworm-head-") {
		_ = gw.wcrisis.CompleteObjective(worldcrisis.ObjectiveAnchor, 15, now)
		for _, cp := range gw.players {
			cp.sendf("\r\n[Crisis] %s collapses! Anchor objective advanced. (LEY +15)", killedMob.Kind)
			cp.prompt()
		}
	}

	// Campaign kill contribution (S126-14).
	if gw.campaignBattle.IsActive() {
		if changedNode := gw.campaignBattle.RecordKill(p.slot, p.zoneID); changedNode != "" {
			if snap, ok := gw.campaignBattle.NodeSnapshot(changedNode); ok {
				for _, cp := range gw.players {
					if cp.zoneID == p.zoneID {
						cp.sendf("\r\n[Campaign] Node %s HP: %d (Holder: %s)",
							snap.ID, snap.HP, conquest.NationName(snap.Holder))
						cp.prompt()
					}
				}
			}
		}
	}

	// Chaos Elementals drop crisis-shards.
	if strings.HasPrefix(killedMob.ID, "nm-") && killedMob.Kind == "Chaos Elemental" {
		p.inventory["crisis-shard"]++
		noteGain(p, "crisis-shard", 1, lineage.Drop, killedMob.Kind, "crisis")
		p.sendf("[Crisis] You obtain: Crisis Shard.")
	}
}

// applyJobStats recomputes maxHP/maxMP for p based on their current job + level
// and caps current HP/MP to the new max. Must be called with gw.mu held (or at login).
func applyJobStats(p *player) {
	syncCharJobLevels(p)
	gearHP, gearMP := gearMaxBonuses(p)
	if hp, err := job.HPAtLevel(p.jobID, p.charXP.Level); err == nil {
		p.maxHP = hp + gearHP
		if p.hp > p.maxHP {
			p.hp = p.maxHP
		}
	}
	if mp, err := job.MPAtLevel(p.jobID, p.charXP.Level); err == nil {
		p.maxMP = mp
		if mp > 0 {
			p.maxMP = mp + gearMP
		} else {
			p.maxMP = 0 // melee job — no MP pool
		}
		// A sub job adds its own MP at its effective (half) level, so a WAR/WHM can actually cast.
		if subMP := subJobMP(p); subMP > 0 {
			p.maxMP += subMP
		}
		if p.mp > p.maxMP {
			p.mp = p.maxMP
		}
	}
}

// dropsForMob returns the loot items a mob of the given kind drops on death.
// Backed by mobDropReg (data/mob_drops.json) so drop tables are managed via
// the GFD-MD-001 admin GUI, not a code change + redeploy.
func dropsForMob(kind string) []loot.Item {
	// S412-09, founder real-time: "the gfd-mob-drops admin interface needs to be able to tune
	// drop rates for each item" -- RollDropsFor (not DropsFor) is the real gameplay path now,
	// rolling each configured item independently against its own real, admin-editable
	// DropChance instead of always dropping the entire table on every kill.
	tableItems := mobDropReg.RollDropsFor(kind, gw.rng)
	out := make([]loot.Item, len(tableItems))
	for i, it := range tableItems {
		out[i] = loot.Item{ID: it.ID, Name: it.Name}
	}
	return out
}

// nmMobFor builds the mob a Notorious Monster spawns as, in the zone it belongs to.
//
// The zone used to be left off entirely (GFD-NM-124, founder-reported: "i was unable to attack
// the notorious monsters"): every starter NM was built with SceneID 0, and ReadyToSwing rejects
// any target whose SceneID differs from the player's zone *before* it measures distance, so
// every NM outside the Meadow was silently unhittable -- and, because the mob tick's aggro scan
// filters on the same field, inert too. The Meadow's worm only worked because zone 0 is the Go
// zero value, which is exactly how this went unnoticed.
func nmMobFor(zoneID int, nmID string) mob.Mob {
	m := nmMobTemplate(nmID)
	m.SceneID = zoneID
	return m
}

// nmMobTemplate is the per-NM stat block. It deliberately knows nothing about the zone: the
// registry it's spawned into *is* the zone, and nmMobFor stamps the SceneID from that.
func nmMobTemplate(nmID string) mob.Mob {
	if m, ok := mob.OwlNMTemplate(nmID); ok {
		return m
	}
	switch nmID {
	case "nm-king-worm":
		return mob.Mob{
			ID: nmID, Kind: "Wyrmund the Worm King",
			HP: 800, MaxHP: 800,
			AggroRange: 15, LeashRange: 40, MeleeRange: 3,
			MoveSpeed: 4, MeleeDamage: 60, SwingDelay: 2 * time.Second,
			BurrowTravel: true, // a worm: it follows by burrowing, like the others (founder 2026-12-03)
		}
	case "nm-marsh-leech":
		return mob.Mob{
			ID: nmID, Kind: "Lady Sanguine",
			HP: 600, MaxHP: 600,
			AggroRange: 12, LeashRange: 35, MeleeRange: 3,
			MoveSpeed: 5, MeleeDamage: 50, SwingDelay: 2 * time.Second,
		}
	default:
		return mob.Mob{
			ID: nmID, Kind: nmCharacterName(nmID),
			HP: 500, MaxHP: 500,
			AggroRange: 10, LeashRange: 30, MeleeRange: 3,
			MoveSpeed: 4, MeleeDamage: 40,
		}
	}
}

const (
	// nmPlacementOffset keeps an NM off its placeholder's own tile -- the same 3-unit step
	// mob.ApplyVariant uses to put a variant "right next to" its base kind.
	nmPlacementOffset = 3.0
	// nmPlacementFallback is how far out from the zone's own arrival point an NM stands when it
	// has neither a live placeholder nor a preset spot of its own.
	nmPlacementFallback = 12.0
)

// nmFixedAnchors is where the starter NMs that have no placeholder to stand next to stand.
// Only the window-only ones need an entry; every other NM is placed beside its placeholder.
var nmFixedAnchors = map[string]mob.Pos{
	// Beyond the north perimeter wolf (server/mob/hills.go's own 42u wolf ring) -- the "Hills
	// far north" spot nm.HillsNMs documents for it.
	"nm-ancient-wolf": {X: 4, Y: 11, Z: -46},
}

// nmPlaceholderOf returns the placeholder mob id registered for an NM in a zone ("" when the NM
// has none), so the respawn-scheduler path places a re-popped NM exactly like the window path
// does.
func nmPlaceholderOf(zoneID int, nmID string) string {
	if gw == nil {
		return ""
	}
	for _, s := range gw.nmSpawns[zoneID] {
		if s.ID == nmID {
			return s.PlaceholderID
		}
	}
	return ""
}

// nmPlace gives a freshly spawned Notorious Monster its own ground instead of the zone origin
// (GFD-NM-124, the same report's second bug). nmMobTemplate leaves Pos/HomePos zero, and (0,0)
// is also every zone's arrival point (server/zone.DefaultZones), so the Caves Bone Knight used
// to stand exactly where the room dropped you and Swampville's two NMs stood on the same pixel
// -- which is what made clicking one of them target the other and log the other's name. Moving
// them apart fixes the name too; nothing in the labelling path is wrong.
func nmPlace(m *mob.Mob, reg *mob.Registry, zoneID int, placeholderID string) {
	pos := nmAnchorPos(reg, zoneID, m.ID, placeholderID)
	m.Pos = pos
	m.HomePos = pos
}

// nmAnchorPos resolves where an NM should stand: next to its placeholder when the placeholder is
// in the zone's registry (a dead mob stays registered with its HomePos intact, so a placeholder
// the player already killed still has a home to borrow), otherwise the NM's own fixed spot,
// otherwise a real ring out from the zone's arrival point. Never (0,0).
func nmAnchorPos(reg *mob.Registry, zoneID int, nmID, placeholderID string) mob.Pos {
	if reg != nil && placeholderID != "" {
		if ph, ok := reg.Get(placeholderID); ok {
			base := ph.HomePos
			if base == (mob.Pos{}) {
				base = ph.Pos
			}
			if base != (mob.Pos{}) {
				return mob.Pos{X: base.X + nmPlacementOffset, Y: base.Y, Z: base.Z + nmPlacementOffset}
			}
		}
	}
	if p, ok := nmFixedAnchors[nmID]; ok {
		return p
	}
	sx, sy, sz := 0.0, 0.0, 0.0
	for _, z := range zone.DefaultZones() {
		if z.ID == zoneID {
			sx, sy, sz = z.SpawnX, z.SpawnY, z.SpawnZ
			break
		}
	}
	return mob.Pos{X: sx + nmPlacementFallback, Y: sy, Z: sz + nmPlacementFallback}
}

// legacyNMNames gives the older Notorious Monsters real character names. They used to appear in
// game as their raw IDs ("nm-ancient-wolf").
var legacyNMNames = map[string]string{
	"nm-great-beetle": "Brutus Ironshell",
	"nm-ancient-wolf": "Fenrisa the Ancient",
	"nm-bone-knight":  "Sir Aldric Bonecleave",
	"nm-venom-queen":  "Queen Seraphine",
	"nm-slime-king":   "Blorp the Slime King",
	"nm-king-worm":    "Wyrmund the Worm King",
	"nm-marsh-leech":  "Lady Sanguine",
}

// nmCharacterName is the player-facing name of an NM id: its character name if known, otherwise
// the id with its prefix stripped and words capitalised -- never the raw "nm-..." id.
func nmCharacterName(nmID string) string {
	if n, ok := legacyNMNames[nmID]; ok {
		return n
	}
	words := strings.Split(strings.TrimPrefix(strings.TrimPrefix(nmID, "hnm-"), "nm-"), "-")
	for i, w := range words {
		if w != "" {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

// displayMobID hides the internal nm-/hnm- prefix in lists; attack/target accept it with or without.
func displayMobID(id string) string {
	return strings.TrimPrefix(strings.TrimPrefix(id, "nm-"), "hnm-")
}

// announceNMPop broadcasts an NM pop message to all players in the zone.
// Must be called with gw.mu held.
func announceNMPop(zoneID int, kind string) {
	for _, p := range gw.players {
		if p.zoneID == zoneID {
			p.sendf("\r\n[!!!] %s has appeared in %s!", kind, zoneName(zoneID))
			p.prompt()
		}
	}
}

// openLootPool creates a loot pool after a mob kill. For solo kills, drops are auto-awarded.
// Must be called with gw.mu held.
func openLootPool(killer *player, m *mob.Mob, now time.Time) {
	drops := dropsForMob(m.Kind)
	if len(drops) == 0 {
		return
	}

	// Determine eligible players (party members in same zone, or solo).
	var eligible []string
	if partyID, inParty := gw.playerParty[killer.slot]; inParty {
		if pt, ok := gw.parties[partyID]; ok {
			for _, slot := range pt.All() {
				if op, ok := gw.players[slot]; ok && op.zoneID == killer.zoneID {
					eligible = append(eligible, slot)
				}
			}
		}
	}

	if len(eligible) == 0 {
		// Solo: auto-award all drops to the killer.
		for _, it := range drops {
			if it.ID == "flow-drop" {
				killer.flow += 100
				killer.sendf("  You obtain: 100 Flow.")
			} else {
				killer.inventory[it.ID]++
				noteGain(killer, it.ID, 1, lineage.Drop, m.Kind, "kill:"+m.ID)
				killer.sendf("  You obtain: %s.", it.Name)
			}
		}
		return
	}

	// Party: open a pool.
	poolID := fmt.Sprintf("%s-%d", m.ID, now.UnixNano())
	pool := loot.NewPool(m.ID, eligible, drops, now.UnixNano())
	gw.lootPools[poolID] = &activeLootPool{pool: pool, poolID: poolID, zoneID: killer.zoneID, mobKind: m.Kind}

	// Announce to eligible players.
	for _, slot := range eligible {
		if op, ok := gw.players[slot]; ok {
			op.sendf("\r\n[Loot] Treasure pool from %s:", m.Kind)
			for i, it := range drops {
				op.sendf("  [%d] %s", i+1, it.Name)
			}
			op.send("  Use 'lot N' to roll or 'pass N' (or 'pass all') to decline.")
		}
	}
}

// resolvePool announces awards and removes the pool when all players have acted.
// Must be called with gw.mu held.
func resolvePool(alp *activeLootPool) {
	if !alp.pool.Ready() {
		return
	}
	awards, err := alp.pool.Resolve()
	if err != nil {
		return
	}
	// Find item names.
	itemNames := make(map[string]string)
	for _, it := range alp.pool.Items {
		itemNames[it.ID] = it.Name
	}
	// Announce to zone.
	for _, award := range awards {
		name := itemNames[award.ItemID]
		if award.Slot == "" {
			broadcastZoneNoLock(alp.zoneID, fmt.Sprintf("[Loot] %s — no one claimed it.", name), "")
		} else if op, ok := gw.players[award.Slot]; ok {
			if award.ItemID == "flow-drop" {
				op.flow += 100
			} else {
				op.inventory[award.ItemID]++
				noteGain(op, award.ItemID, 1, lineage.Drop, alp.mobKind, "pool:"+alp.poolID)
			}
			broadcastZoneNoLock(alp.zoneID,
				fmt.Sprintf("[Loot] %s obtains %s! (lot: %d)", op.name, name, award.Roll), "")
		}
	}
	delete(gw.lootPools, alp.poolID)
}

// transferZone moves p's session to another zone. Every zone change goes through here. Changing zones stands the
// player up (founder 2026-11-30: "when you zone you are not resting anymore").
func transferZone(p *player, dest int) {
	_ = gw.zoneMgr.Transfer(p.slot, dest)
	p.isResting = false
	fishCancel(p, "You reel in your line.") // fishing.go: a line does not follow you into the next zone
}

// homeRespawnReset is what a Home Point respawn clears (founder 2026-11-30: "when you go to your home point it should
// spawn you full health removing threat from any mobs and also it should remove debuffs like poison ... if the player
// was resting when they die they will not be resting when they respawn"). Must be called with gw.mu held.
func homeRespawnReset(p *player) {
	if p.maxHP > 0 {
		p.hp = p.maxHP
	} else if p.hp < 1 {
		p.hp = 1
	}
	p.isResting = false
	p.combat.TargetMobID = ""
	for _, k := range []status.Kind{status.Poison, status.Paralyze, status.Slow, status.Silence, status.Bind} {
		if p.statFX.Has(k) {
			p.statFX.Remove(k)
		}
	}
	// threat: every mob still after this player, in any zone, lets go and walks home (the leash's full heal applies)
	for _, reg := range gw.mobRegs {
		if reg == nil {
			continue
		}
		for _, id := range reg.All() {
			if m, ok := reg.Get(id); ok && m.AggroSlot == p.slot {
				m.AggroSlot = ""
				if m.State == mob.StatePursuing {
					m.State = mob.StateReturning
				}
			}
		}
	}
}

// knockOut marks p as KO'd and broadcasts the death message.
// Must be called with gw.mu held.
func knockOut(p *player) {
	if p.homePoint.IsKO {
		return // already KO'd
	}
	p.homePoint.IsKO = true
	fishCancel(p, "") // fishing.go: a KO'd angler's line is gone
	druReset(p)       // druid.go: a KO ends the form and every druid effect
	p.combat.TargetMobID = ""
	p.send("\r\n** YOU HAVE BEEN KNOCKED OUT! **")
	if p.homePoint.HasHome() {
		p.send("Type 'home' to return to your Home Point (8% XP penalty).")
	} else {
		p.send("No Home Point set — use 'sethome' while alive to register one.")
		p.send("Type 'home' anyway to respawn at zone default (no penalty without home).")
	}
	broadcastZoneNoLock(p.zoneID, fmt.Sprintf("%s has been knocked out!", p.name), p.slot)
}

// ── game loop (1 Hz) ─────────────────────────────────────────────────────────

func gameLoop() {
	if ffClock != nil {
		fastForwardLoop() // training.go: one tick per loop, as fast as allowed
		return
	}
	ticker := time.NewTicker(tickRate)
	defer ticker.Stop()
	for range ticker.C {
		gameStep()
	}
}

// crisisCooldown is the minimum real time between one World Crisis resolving and the next one
// starting -- WORLD_CRISIS_VS0.md E2 ("Event cannot be immediately retriggered... Cooldown is
// server-configurable"). A flat constant is the VS0-scope config knob the spec asks for; a real
// admin-tunable value is future work, not attempted here.
const crisisCooldown = 20 * time.Minute

// dungeonZoneBase: GFD-993944's 8 real named dungeon zones live at dungeonZoneBase..+7, one per
// mob.DungeonRoster entry (world init registers/populates them; cmdDungeonEnter travels into
// them). See world init's own doc comment for the real routing/scope reasoning.
const dungeonZoneBase = 208

func tickAll() {
	now := gameclock.Now()
	dt := tickRate.Seconds()

	evictIdleHeadlessSessions(now) // HEADLESS_SESSION_NORTHSTAR.md M4 -- see its own doc comment

	playerPosByZone := map[int][]mob.PlayerPositions{}
	for _, p := range gw.players {
		playerPosByZone[p.zoneID] = append(playerPosByZone[p.zoneID], mob.PlayerPositions{
			Slot:    p.slot,
			SceneID: p.zoneID,
			Pos:     p.pos,
		})
	}

	for zoneID, reg := range gw.mobRegs {
		events := reg.Tick(now, dt, playerPosByZone[zoneID])
		for _, ev := range events {
			// Invisible/Sneak aggro block: cancel aggro on invisible/sneaking players.
			if ev.Kind == mob.EvtMobAggro {
				if pp, ok := gw.players[ev.Slot]; ok {
					if (pp.isInvisible && pp.invisExpires.After(now)) ||
						(pp.isSneaking && pp.sneakExpires.After(now)) {
						if m, ok2 := reg.Get(ev.MobID); ok2 && m.AggroSlot == ev.Slot {
							m.AggroSlot = ""
						}
						continue // suppress this aggro event
					}
				}
			}
			if ev.Kind == mob.EvtMobDied {
				resolveDotKill(zoneID, reg, ev, now) // a poison/DoT tick killed it
				continue
			}
			broadcastMobEvent(zoneID, ev)
		}
	}

	for _, p := range gw.players {
		// S412-XX real production data-loss fix (2026-09-12, founder real-time: "ok we lost data
		// somehow - did you roll the server back?" -> "i was lvl 11 warrior before losing
		// connection" -> "this is unacceptable we can never lose player progress like that"):
		// level/XP/Flow used to ONLY persist on a clean disconnect (handleConn's own defer) --
		// this process has no SIGTERM/graceful-shutdown handling anywhere, so any
		// `systemctl restart` kills the process immediately and skips every in-flight
		// connection's disconnect defer, silently losing any progress since the last save. Now
		// synced every tick (1Hz) for every player, not just headless ones -- see
		// char_progress_sync.go.
		expireFood(p, now)
		syncCharLevelAndFlow(p)
		syncGatherSkills(p) // founder real-time: "can we make sure fishing skill persists too?"
		syncCharVitals(p)   // current HP/MP survive logout/refresh (vitals_persist.go)
		// Expire Invisible/Sneak.
		if p.isInvisible && now.After(p.invisExpires) {
			p.isInvisible = false
			p.sendf("\r\n[Invisible fades.]")
			p.prompt()
		}
		if p.isSneaking && now.After(p.sneakExpires) {
			p.isSneaking = false
			p.sendf("\r\n[Sneak fades.]")
			p.prompt()
		}
		// Rest regen: +5% maxHP and +3% maxMP per tick when resting.
		if p.isResting && !p.homePoint.IsKO {
			hpGain := p.maxHP * 5 / 100
			mpGain := p.maxMP * 3 / 100
			if hpGain < 1 {
				hpGain = 1
			}
			if mpGain < 1 {
				mpGain = 1
			}
			dh, dm := druRestBonus(p) // Druid: Woodland Attunement, Clear Mind
			hpGain += dh
			mpGain += dm
			changed := false
			if p.hp < p.maxHP {
				p.hp += hpGain
				if p.hp > p.maxHP {
					p.hp = p.maxHP
				}
				changed = true
			}
			if p.mp < p.maxMP {
				p.mp += mpGain
				if p.mp > p.maxMP {
					p.mp = p.maxMP
				}
				changed = true
			}
			if changed {
				p.sendf("\r\n[Rest] HP: %d/%d  MP: %d/%d", p.hp, p.maxHP, p.mp, p.maxMP)
				p.prompt()
			}
		}
		// Duel combat: if player is in an active duel, route auto-attack to opponent.
		if activeDuel := gw.duelMgr.ActiveDuel(p.slot); activeDuel != nil {
			oppSlot := activeDuel.Defender
			if oppSlot == p.slot {
				oppSlot = activeDuel.Challenger
			}
			if opp, ok := gw.players[oppSlot]; ok {
				res, _, _ := gw.mobRegs[p.zoneID].TickPlayer(p.slot, p.combat, p.pos, p.zoneID, now)
				if res.Dealt > 0 {
					opp.hp -= res.Dealt
					p.sendf("\r\n[Duel] You hit %s for %d. (%s HP: %d/%d)", opp.name, res.Dealt, opp.name, opp.hp, opp.maxHP)
					opp.sendf("\r\n[Duel] %s hits you for %d! (Your HP: %d/%d)", p.name, res.Dealt, opp.hp, opp.maxHP)
					opp.prompt()
					p.prompt()
					if winner, done := gw.duelMgr.ReportHP(activeDuel, func() int {
						if p.slot == activeDuel.Challenger {
							return p.hp
						}
						return opp.hp
					}(), func() int {
						if p.slot == activeDuel.Defender {
							return p.hp
						}
						return opp.hp
					}()); done {
						winName, loseName := p.name, opp.name
						if winner == opp.slot {
							winName, loseName = opp.name, p.name
						}
						res := takeDuelResult(activeDuel)
						broadcastZoneNoLock(p.zoneID, fmt.Sprintf("[Duel] %s defeats %s! %s", winName, loseName, res.ratingNote(true)), "")
						if res.Rated {
							loserP := opp
							if winner == opp.slot {
								loserP = p
							}
							loserP.sendf("\r\n[Duel] You lost. %s", res.ratingNote(false))
						}
						// Restore both players to 1 HP (non-lethal duel).
						if p.hp < 1 {
							p.hp = 1
						}
						if opp.hp < 1 {
							opp.hp = 1
						}
					}
				}
			}
			continue // skip normal mob combat while in duel
		}

		if p.homePoint.IsKO || p.combat.TargetMobID == "" {
			continue
		}
		reg := gw.mobRegs[p.zoneID]
		// JOB_SPELL_SYSTEM_NORTHSTAR.md §5: ReadyToSwing does TickPlayer's own real timing/
		// target-validity/range gating without resolving damage, so the real STR-scaled,
		// pity-boosted accuracy/crit/damage roll below (resolvePlayerAutoAttackDamage) can
		// replace the previous flat combat.BaseDamage TickPlayer always used. Real, deliberate
		// scope boundary: PvP duel combat (this same loop's own earlier "Duel combat" branch,
		// above) still calls TickPlayer directly and keeps the old flat-damage behavior --
		// touching that mob-registry-based duel mechanic wasn't part of this pass.
		p.combat.SwingDelay = swingDelayFor(p) // haste/slow (gear + status) now change swing speed
		if p.svSync {
			p.combat.MeleeRange = svReachFor(p) + svReachSlack // the weapon's reach (svmobs.go), not the text MUD's 4
		}
		mobID, err := reg.ReadyToSwing(p.combat, p.pos, p.zoneID, now)
		if err != nil {
			if err == mob.ErrMobDead || err == mob.ErrMobNotFound {
				p.combat.TargetMobID = ""
				p.send("\r\n[Your target is gone.]")
				p.prompt()
			} else if err == mob.ErrOutOfRange && p.svSync {
				// SURVIVAL: the client is running the hero in (or the hero walked off); the swing waits, silently
			} else if err == mob.ErrOutOfRange {
				// Defense in depth: cmdAttack's auto-approach handles the
				// common case (spawn-to-mob-ring distance), but a mob can
				// still wander out of melee range mid-fight (leash/aggro
				// movement). This used to fail perfectly silently -- no
				// damage, no message, indistinguishable from a hung
				// connection. Now it at least tells the player why nothing
				// is happening, gated by SwingDelay so it can't spam faster
				// than an attack would have landed anyway.
				p.send("\r\n[Your target moved out of range -- 'attack' it again to close the distance.]")
				p.prompt()
			}
			continue
		}
		if mobID == "" {
			continue // not yet time to swing
		}
		hit, isCrit, dmg := resolvePlayerAutoAttackDamage(p, p.combat.BaseDamage)
		if !hit {
			svSwing(p, mobID, -1, false)
			p.send("\r\nYou miss!")
			p.prompt()
			continue
		}
		res, evts, err := reg.Hit(mobID, p.slot, dmg)
		if err != nil {
			// A real, narrow race: the target died/vanished between ReadyToSwing's own check
			// and this Hit call (e.g. another player's own swing this same tick killed it
			// first) -- same "target's gone" handling as the ReadyToSwing-level check above.
			p.combat.TargetMobID = ""
			p.send("\r\n[Your target is gone.]")
			p.prompt()
			continue
		}
		svSwing(p, mobID, res.Dealt, isCrit)
		if res.Woke {
			if wm, ok := reg.Get(mobID); ok {
				p.sendf("\r\n%s wakes up!", wm.Kind)
			}
		}
		if res.Dealt > 0 {
			if wm, ok := reg.Get(mobID); ok && p.coating != nil {
				applyCoating(p, wm, reg, res.Dealt, now)
			}
			if wm, ok := reg.Get(mobID); ok {
				druAfterSwing(p, wm, reg, res.Dealt, isCrit, now) // Druid: Feral Frenzy bleed, Fateweaver's Hex
			}
			gained := p.tp.AddTP(weaponDelayFor(p), float64(hasteTotal(p)))
			if st := storeTPBonus(p); st > 0 {
				p.tp.Current += st
				gained += st
				if p.tp.Current > 300 {
					p.tp.Current = 300
				}
			}
			critTag := ""
			if isCrit {
				critTag = " Critical hit!"
			}
			p.sendf("\r\nYou hit for %d damage.%s (TP: %d [+%d])", res.Dealt, critTag, p.tp.Current, gained)
			// Enmity: damage generates CE.
			mobID := p.combat.TargetMobID
			if mobID != "" {
				if gw.mobEnmity[mobID] == nil {
					gw.mobEnmity[mobID] = enmity.NewTable()
				}
				gw.mobEnmity[mobID].Add(p.slot, enmityScale(p, res.Dealt))
				// Switch mob AggroSlot to highest enmity player.
				if topSlot, err := gw.mobEnmity[mobID].Top(); err == nil {
					if m, ok := reg.Get(mobID); ok && m.AggroSlot != topSlot {
						m.AggroSlot = topSlot
					}
				}
			}
			if res.Died {
				p.send("The creature collapses!")
				deadMobID := p.combat.TargetMobID
				p.combat.TargetMobID = ""
				delete(gw.mobChains, deadMobID)
				// Clear enmity on death.
				if et := gw.mobEnmity[deadMobID]; et != nil {
					et.Clear()
				}
				delete(gw.mobEnmity, deadMobID)
				var killedMob *mob.Mob
				if len(evts) > 0 {
					if m, ok := reg.Get(evts[len(evts)-1].MobID); ok {
						killedMob = m
					}
				}
				if killedMob != nil {
					resolveKill(p, killedMob, reg, now)
				}
			}
			p.prompt()
		}
		_ = evts

		// Pet auto-attack: BST pet strikes the player's current target.
		if !p.petHeel && p.petSlot.IsAlive() && p.combat.TargetMobID != "" {
			if evt := p.petSlot.Tick(p.combat.TargetMobID, now); evt != nil {
				reg := gw.mobRegs[p.zoneID]
				if m, ok := reg.Get(evt.TargetSlot); ok && m.HP > 0 {
					dmg := evt.Damage
					if dmg > m.HP {
						dmg = m.HP
					}
					m.HP -= dmg
					p.sendf("\r\n[Pet] %s hits for %d damage. (mob HP: %d/%d)",
						p.petSlot.Pet.Kind, dmg, m.HP, m.MaxHP)
					if m.HP <= 0 {
						m.State = mob.StateDead
						p.send("  [Pet] The creature falls!")
						p.combat.TargetMobID = ""
						resolveKill(p, m, reg, now)
					}
					p.prompt()
				}
			}
		}
	}

	for _, p := range gw.players {
		if p.homePoint.IsKO {
			continue
		}
		if rh, rm := gearRegen(p); (rh > 0 && p.hp < p.maxHP) || (rm > 0 && p.mp < p.maxMP) {
			p.hp = clampInt(p.hp+rh, 0, p.maxHP)
			p.mp = clampInt(p.mp+rm, 0, p.maxMP)
		}
		druTick(p, now) // Druid: effects wear off, Auto-Regen, Arboreal Siphon, Canopy Root (druid.go)
		res := p.statFX.Tick(now)
		for _, ev := range res.Events {
			switch ev.Target {
			case status.TargetHP:
				if ev.Value < 0 {
					p.hp += ev.Value
					if p.hp <= 0 {
						p.hp = 0
						knockOut(p)
					} else {
						p.sendf("\r\n[%s] You take %d damage. HP: %d/%d", ev.Kind, -ev.Value, p.hp, p.maxHP)
					}
				} else {
					p.hp += ev.Value
					if p.hp > p.maxHP {
						p.hp = p.maxHP
					}
					p.sendf("\r\n[%s] HP recovered. HP: %d/%d", ev.Kind, p.hp, p.maxHP)
				}
				p.prompt()
			case status.TargetMP:
				p.mp += ev.Value
				if p.mp > p.maxMP {
					p.mp = p.maxMP
				}
			}
		}
	}

	remaining := gw.deadQueue[:0]
	for _, d := range gw.deadQueue {
		if now.After(d.respawnAt) {
			// Revive the still-present dead entry in place (see Registry.Revive's
			// own doc comment for why Spawn -- the old call here -- can never
			// actually respawn anything: it rejects d.m.ID as a duplicate every
			// time, since Hit leaves dead mobs in the registry rather than
			// removing them). Fall back to Spawn only if the mob is genuinely
			// gone from the registry (e.g. a zone reset since it died).
			if reg, ok := gw.mobRegs[d.zoneID]; ok {
				if err := reg.Revive(d.m.ID, d.m.HomePos); err != nil {
					m := d.m
					m.HP = m.MaxHP
					m.State = mob.StateIdle
					m.Pos = m.HomePos
					_ = reg.Spawn(m)
				}
			}
		} else {
			remaining = append(remaining, d)
		}
	}
	gw.deadQueue = remaining

	// Conquest tick: evaluate weekly control once per minute (MUD-compressed to 1 min).
	if now.Sub(gw.lastConquestTick) >= time.Minute {
		gw.lastConquestTick = now
		results := gw.conquestMap.TickAll()
		for regionID, newController := range results {
			if r, ok := gw.conquestMap.Get(regionID); ok {
				msg := fmt.Sprintf("[Conquest] %s is now controlled by %s.", r.Name, conquest.NationName(newController))
				for _, cp := range gw.players {
					cp.sendf("\r\n%s", msg)
					cp.prompt()
				}
			}
		}
	}

	// Campaign Battle tick (S126-14): activate at start, resolve at end.
	if ended, result := gw.campaignBattle.Tick(now); ended {
		msg := "[Campaign] Battle cycle complete! "
		if result.Winner == conquest.NationNeutral {
			msg += "No clear winner — tie."
		} else {
			msg += fmt.Sprintf("Winner: %s (%d nodes).",
				conquest.NationName(result.Winner),
				result.NodesByNation[result.Winner])
		}
		for _, cp := range gw.players {
			cp.sendf("\r\n%s", msg)
			cp.prompt()
		}
		// Reschedule next week's battle.
		nextStart := nextWeeklyReset(now)
		gw.campaignBattle = campaign.NewBattle(nextStart, campaign.DefaultCycleDuration)
		for _, cn := range campaign.DefaultNodes() {
			gw.campaignBattle.AddNode(cn)
		}
	}

	// Duel pending challenge expiry check.
	expired := gw.duelMgr.ExpirePending(now)
	for _, challenger := range expired {
		if p, ok := gw.players[challenger]; ok {
			p.send("\r\n[Duel] Your challenge expired (no response).")
			p.prompt()
		}
	}

	// Weather engine tick — drives phase-based weather using weather.Engine.
	if changed, oldPhase, newPhase := gw.weatherEngine.Tick(now); changed {
		mods := weather.ModifiersFor(newPhase)
		msg := fmt.Sprintf("\r\n[Weather] The weather changes: %s → %s.", oldPhase, newPhase)
		if mods.MobDamageBonus > 0 {
			msg += fmt.Sprintf(" (monster damage +%d)", mods.MobDamageBonus)
		}
		if mods.BSTTameBonus > 0 {
			msg += fmt.Sprintf(" (BST tame +%.0f%%)", mods.BSTTameBonus*100)
		}
		for _, cp := range gw.players {
			cp.send(msg)
			cp.prompt()
		}
		// Update legacy weatherByZone map.
		for zid := range gw.weatherByZone {
			gw.weatherByZone[zid] = string(newPhase)
		}
	}

	// World Crisis tick.
	// Real bug found live (2026-08-02, founder: "start working on the sunderworm world
	// event"): this used to re-Start() the instant the previous crisis resolved (gw.wcrisis =
	// worldcrisis.New() below immediately re-enters PhaseIdle, and this check re-triggers on
	// the very next tick with zero delay) -- WORLD_CRISIS_VS0.md E2 explicitly requires "Event
	// cannot be immediately retriggered." lastCrisisEndAt + crisisCooldown is the real gate.
	if gw.wcrisis.Status().Phase == worldcrisis.PhaseIdle && len(gw.players) > 0 &&
		now.Sub(gw.lastCrisisEndAt) >= crisisCooldown {
		_ = gw.wcrisis.Start(now, "")
		for _, cp := range gw.players {
			cp.sendf("\r\n[World Crisis] Ley energies stir... a World Crisis is beginning!")
			cp.prompt()
		}
	}
	if gw.wcrisis.Status().Phase != worldcrisis.PhaseIdle {
		phaseChanged, oldPhase, newPhase := gw.wcrisis.Tick(now)
		if phaseChanged {
			phaseMsgs := map[worldcrisis.Phase]string{
				worldcrisis.PhaseOmens:       "[Crisis] Omens spread across New Handington... the earth near the Worm Hut trembles.",
				worldcrisis.PhaseBurrow:      "[Crisis] Something vast burrows beneath the Worm Hut — prepare yourselves!",
				worldcrisis.PhaseEmergence:   "[Crisis] THE SUNDERWORM SURFACES! Its brood erupts around it — strike now!",
				worldcrisis.PhaseSplitWar:    "[Crisis] The Sunderworm splits — two heads now threaten separate fronts!",
				worldcrisis.PhaseFinalWindow: "[Crisis] Final Window! Complete objectives NOW!",
				worldcrisis.PhaseResolution:  "",
			}
			_ = oldPhase
			if msg, ok := phaseMsgs[newPhase]; ok && msg != "" {
				for _, cp := range gw.players {
					cp.sendf("\r\n\033[1;31m%s\033[0m", msg)
					cp.prompt()
				}
			}
			// Sunderworm boss (WORLD_CRISIS_VS0.md D1/D2, founder: "worm as the northstar" /
			// "build it on top of our starter zone"): spawns burrowed (invulnerable, reusing
			// StateBurrowed unchanged) at the Worm Hut in zone 4 as soon as Burrow begins, then
			// the crisis handler itself -- not the mob's own timer -- surfaces it at Emergence.
			// crisisInstanceID keeps mob IDs unique across repeated crisis cycles, since
			// server/mob's Registry has no removal API yet (Resolution below marks mobs dead in
			// place instead, a real, named gap, not solved here).
			const sunderwormHutX, sunderwormHutZ = 10.0, 30.0 // matches worm.go's own Worm Hut position
			crisisInstanceID := now.Unix()
			if newPhase == worldcrisis.PhaseBurrow {
				if reg4 := gw.mobRegs[4]; reg4 != nil {
					_ = reg4.Spawn(mob.NewSunderworm(
						fmt.Sprintf("sunderworm-%d", crisisInstanceID),
						mob.Pos{X: sunderwormHutX, Y: 0, Z: sunderwormHutZ},
					))
				}
			}
			if newPhase == worldcrisis.PhaseEmergence {
				if reg4 := gw.mobRegs[4]; reg4 != nil {
					// Surface the Sunderworm itself -- direct State mutation via the pointer
					// Get() returns, same "crisis phase machine owns this, not the mob's own
					// clock" reasoning as sunderworm.go's own doc comment.
					for _, id := range reg4.All() {
						if strings.HasPrefix(id, "sunderworm-") && !strings.Contains(id, "head") {
							if m, ok := reg4.Get(id); ok {
								m.State = mob.StateIdle
							}
						}
					}
					// Add-wave brood (D1: "add waves that threaten objectives"), in the starter
					// zone around the Worm Hut, not a generic swamp spawn.
					for i := 1; i <= 3; i++ {
						nmID := fmt.Sprintf("nm-sunderworm-brood-%d-%d", crisisInstanceID, i)
						spawnPos := mob.Pos{X: sunderwormHutX + float64(-6+i*6), Y: 0, Z: sunderwormHutZ + float64(-8+i*4)}
						_ = reg4.Spawn(mob.Mob{
							ID: nmID, Kind: "Sunderworm Brood",
							HP: 1200, MaxHP: 1200,
							SceneID:    4,
							AggroRange: 18, LeashRange: 45, MeleeRange: 3,
							MoveSpeed: 6, MeleeDamage: 80, SwingDelay: 2 * time.Second,
							Pos:     spawnPos,
							HomePos: spawnPos,
						})
					}
				}
			}
			// Split War sub-bosses (D2: "at least two sub-bosses/heads... different
			// locations"). Geo-separated (B3) -- one east of the Worm Hut, one west, real
			// distance apart, not a cosmetic offset.
			if newPhase == worldcrisis.PhaseSplitWar {
				if reg4 := gw.mobRegs[4]; reg4 != nil {
					_ = reg4.Spawn(mob.NewSunderwormHead(
						fmt.Sprintf("sunderworm-head-east-%d", crisisInstanceID),
						mob.Pos{X: sunderwormHutX + 22, Y: 0, Z: sunderwormHutZ},
					))
					_ = reg4.Spawn(mob.NewSunderwormHead(
						fmt.Sprintf("sunderworm-head-west-%d", crisisInstanceID),
						mob.Pos{X: sunderwormHutX - 22, Y: 0, Z: sunderwormHutZ},
					))
				}
			}
			if newPhase == worldcrisis.PhaseResolution {
				st := gw.wcrisis.Status()
				outcome := "FAILURE"
				if st.Outcome == worldcrisis.OutcomeVictory {
					outcome = "VICTORY"
				}
				for _, cp := range gw.players {
					cp.sendf("\r\n\033[1;33m[Crisis] World Crisis resolved: %s! LEY integrity: %d/%d\033[0m",
						outcome, st.LeyIntegrity, worldcrisis.LeyMax)
					cp.prompt()
				}
				// Soft-despawn: mark any surviving Sunderworm content dead in place (Registry
				// has no removal API -- see this block's own doc comment above). Skips mobs a
				// player already killed (already StateDead, Hit already handled their events).
				if reg4 := gw.mobRegs[4]; reg4 != nil {
					for _, id := range reg4.All() {
						if strings.HasPrefix(id, "sunderworm-") || strings.HasPrefix(id, "nm-sunderworm-brood-") {
							if m, ok := reg4.Get(id); ok && m.State != mob.StateDead {
								m.State = mob.StateDead
							}
						}
					}
				}
				gw.lastCrisisEndAt = now
				// Auto-restart after resolution (now gated by crisisCooldown above).
				gw.wcrisis = worldcrisis.New()
			}
		}
	}

	hnmTick(now)
	voyageTick(now)

	// NM spawn checks.
	for zoneID, spawns := range gw.nmSpawns {
		for _, spawn := range spawns {
			if spawn.WindowExpired(now) {
				spawn.Reset()
				continue
			}
			if spawn.InWindow(now) && spawn.TrySpawn(now, gw.rng) {
				nmMob := nmMobFor(zoneID, spawn.ID)
				nmPlace(&nmMob, gw.mobRegs[zoneID], zoneID, spawn.PlaceholderID)
				_ = gw.mobRegs[zoneID].Spawn(nmMob)
				announceNMPop(zoneID, nmMob.Kind)
			}
		}
	}

	// S126-13: NM respawn scheduler tick — pop NMs whose timers have expired.
	for _, pop := range gw.nmSched.Tick(now) {
		nmMob := nmMobFor(pop.ZoneID, pop.NMID)
		nmPlace(&nmMob, gw.mobRegs[pop.ZoneID], pop.ZoneID, nmPlaceholderOf(pop.ZoneID, pop.NMID))
		_ = gw.mobRegs[pop.ZoneID].Spawn(nmMob)
		announceNMPop(pop.ZoneID, nmMob.Kind)
	}

	// ── TRAPX city simulation tick ────────────────────────────────────────────

	// FO tick: auto-defend expired contests, accumulate Flow+Pressure.
	foReceipts := foReg.TickAll(now, tickRate)
	for _, r := range foReceipts {
		cityLedger.Append(ledger.VerbType(r.Verb), r.FOID, r.Actor, r.Subject, r.Detail, now)
		for _, p := range gw.players {
			p.sendf("\r\n\033[33m[FIELD] %s\033[0m", r.String())
			p.prompt()
		}
	}

	// Attention decay tick.
	attnReg.TickAll(tickRate, now)

	// Integrity tick: 0 dogs per district (no active swarms in idle tick).
	intReg.TickAll(tickRate, map[string]int{}, now)

	// Tech Pressure decay tick.
	tpEvts := techClock.Tick(tickRate, now)
	for _, e := range tpEvts {
		if e.Verb == "TIER_ACTIVATED" || e.Verb == "CROWN_PROTOCOL" {
			msg := fmt.Sprintf("\r\n\033[1;31m[TECH PRESSURE] %s activated! Pressure=%.0f\033[0m",
				techpressure.TierName(e.Tier), e.Pressure)
			for _, p := range gw.players {
				p.send(msg)
				p.prompt()
			}
		}
	}

	// Watcher tick: decay alertness, evaluate enforcement.
	wEvts := watchReg.TickAll(tickRate, now)
	_ = wEvts
	alertByDistrict := watchReg.AlertnessByDistrict()
	enforceReg.EvaluateAll(alertByDistrict, map[string]float64{}, now)

	// Weather → district mood feedback (S126-02).
	// Apply weather modifiers to each district's Mood before the neighborhood tick.
	if gw != nil && gw.weatherEngine != nil {
		phase := gw.weatherEngine.Phase()
		districtIDs := []string{
			"district-residential", "district-commercial", "district-industrial",
			"district-underground", "district-abandoned",
		}
		for _, did := range districtIDs {
			hood := nbhdReg.Get(did)
			if hood == nil {
				continue
			}
			switch phase {
			case weather.PhaseStorm:
				// Thunderstorm: Fear+15 everywhere.
				hood.Fear = math.Min(neighborhood.FearMax, hood.Fear+15)
			case weather.PhaseRain:
				// Heavy rain: Fatigue+10 in outdoor districts.
				hood.FatigueVal = math.Min(neighborhood.FatigueMax, hood.FatigueVal+10)
			case weather.PhaseClear:
				// Clear sky: Fatigue-5 (recovery).
				hood.FatigueVal = math.Max(0, hood.FatigueVal-5)
			}
		}
	}

	// Neighborhood mood tick: uses watcher alertness to drive fatigue.
	nbhdReg.TickAll(tickRate, alertByDistrict, now)

	// Timeline: scan ledger for ROGUE_SWARM events, cut new branches for unseen ones.
	for _, rec := range cityLedger.All() {
		if rec.Verb == ledger.VerbRogueSwarm && !seenRogueBranches[rec.Seq] {
			seenRogueBranches[rec.Seq] = true
			cutTimelineBranchFromRogueSwarm(rec.FOID, rec.At)
		}
	}

	// Faction war engine tick — trigger/resolve conflicts.
	triggered, resolved := warEngine.Tick()
	for _, w := range triggered {
		worldEventReg.Post(worldevent.Event{
			Type:     worldevent.FactionWarStart,
			Message:  w.DistrictID + " is contested! All field offices open.",
			District: w.DistrictID,
		})
	}
	for _, w := range resolved {
		worldEventReg.Post(worldevent.Event{
			Type:     worldevent.FieldOfficeFallen,
			Message:  w.DistrictID + " — faction conflict resolved.",
			District: w.DistrictID,
		})
	}

	// Emily OS ambient voice (VS0 Detroit School, S123-05).
	broadcastEmilyOS(now)

	// Prune flip log once per minute.
	if now.Second() == 0 {
		cityLedger.PruneFlipLog(now)
	}
	// NPC schedule tick — fires once per hour (minute=0, second=0).
	if now.Minute() == 0 && now.Second() == 0 {
		if moves := npcScheduleReg.Tick(now.UTC().Hour()); len(moves) > 0 {
			for _, mv := range moves {
				msg := fmt.Sprintf("%s heads toward zone %d.", mv.NPCID, mv.ToZone)
				broadcastAll(msg)
			}
		}
	}

	// NPC attention tick (S130-02): per-scene LOS check; convert events to player messages.
	// In a text MUD there is no real geometry, so all NPCs in a scene have LOS to all players.
	losAll := func(_, _ string) bool { return true }
	for sceneID, scene := range gw.npcAttnScenes {
		var pStates []npcattention.PlayerState
		for _, p := range gw.players {
			if p.zoneID != sceneID {
				continue
			}
			dis := p.disguise
			// Sneak spell suppresses running state (reduces attention gain).
			if p.isSneaking && p.sneakExpires.After(now) {
				dis.Running = false
			}
			pStates = append(pStates, npcattention.PlayerState{
				PlayerID: p.slot,
				Disguise: dis,
				SceneID:  sceneID,
			})
		}
		if len(pStates) == 0 {
			continue
		}
		events := scene.Tick(pStates, losAll, dt, now)
		for _, ev := range events {
			p, ok := gw.players[ev.PlayerID]
			if !ok {
				continue
			}
			var msg string
			switch ev.Verb {
			case npcattention.VerbBecameSuspicious:
				msg = fmt.Sprintf("\r\n[NPC: %s] narrows their eyes at you.", ev.NPCID)
			case npcattention.VerbBecameAlerted:
				msg = fmt.Sprintf("\r\n[NPC: %s] calls out: \"Hey, you there! Stop!\"", ev.NPCID)
			case npcattention.VerbBecameHostile:
				msg = fmt.Sprintf("\r\n[NPC: %s] draws their weapon: \"Get them!\"", ev.NPCID)
			case npcattention.VerbCalmedDown:
				msg = fmt.Sprintf("\r\n[NPC: %s] resumes patrol.", ev.NPCID)
			case npcattention.VerbWitnessAlerted:
				msg = fmt.Sprintf("\r\n[NPC: %s] shouts: \"I saw that! Stop!\"", ev.NPCID)
			}
			if msg != "" {
				p.send(msg)
				p.prompt()
			}
		}
	}
}

func broadcastMobEvent(zoneID int, ev mob.Event) {
	for _, p := range gw.players {
		if p.zoneID != zoneID {
			continue
		}
		switch ev.Kind {
		case mob.EvtMobAggro:
			if ev.Slot == p.slot {
				if p.isResting {
					p.isResting = false
					p.sendf("\r\n[!] %s interrupts your rest!", ev.MobID)
				} else {
					p.sendf("\r\n[!] %s turns toward you with malicious intent!", ev.MobID)
				}
				p.prompt()
			}
		case mob.EvtMobAttack:
			if ev.Slot == p.slot {
				if p.homePoint.IsKO {
					continue
				}
				// JOB_SPELL_SYSTEM_NORTHSTAR.md §5: ev.Damage is the mob's own flat configured
				// MeleeDamage -- resolveMobAutoAttackDamage turns that into a real, pity-
				// boosted accuracy/crit roll (the player's own AGI raises their real chance to
				// avoid it entirely) and a real VIT-reduced final number, replacing what used
				// to be an unconditional `p.hp -= ev.Damage`.
				hit, isCrit, dmg := resolveMobAutoAttackDamage(p, ev.Damage)
				if !hit {
					p.sendf("\r\n[!] %s attacks -- you evade!", ev.MobID)
					p.prompt()
					continue
				}
				dmg = druIncoming(p, dmg, gameclock.Now()) // Druid: Barkskin
				p.hp -= dmg
				critTag := ""
				if isCrit {
					critTag = " Critical hit!"
				}
				if p.hp > 0 {
					druAfterStruck(p, ev.MobID, dmg, gameclock.Now()) // Druid: Thorns, Avatar reflect, Philosopher's Seed
				}
				if p.hp <= 0 {
					p.hp = 0
					p.sendf("\r\n[!] %s hits you for %d damage!%s", ev.MobID, dmg, critTag)
					knockOut(p)
				} else {
					p.sendf("\r\n[!] %s hits you for %d damage!%s HP: %d/%d", ev.MobID, dmg, critTag, p.hp, p.maxHP)
					mobSpellcast(p, ev.MobID, gameclock.Now())
					p.prompt()
				}
			}
		case mob.EvtMobBurrow:
			p.sendf("\r\n%s burrows underground.", ev.MobID)
			p.prompt()
		case mob.EvtMobSurface:
			p.sendf("\r\n%s surfaces from the ground!", ev.MobID)
			p.prompt()
		case mob.EvtMobReset:
			p.sendf("\r\n%s disengages and returns home.", ev.MobID)
			p.prompt()
		}
	}
}

// ── command handling ──────────────────────────────────────────────────────────

// guestBlockedCommands is the real, server-side enforcement of SSH_TRANSPORT_IDENTITY_SPEC.md
// §4 + Amendment 1 (founder-supplied spec, 2026-09-12): an anonymous ("guest") telnet connection
// holds no durable identity, so it may never touch economy state (bank/bazaar/auction house) or
// reach another player with free text (say/tell/yell/linkshell chat/party chat) -- an
// unauthenticated, unbannable, zero-cost name is both a direct-theft vector (economy) and an
// impersonation/social-engineering vector (chat), and the spec is explicit that both gates are
// required, neither is sufficient alone. Checked here, in handle()'s own dispatch, rather than
// hidden behind a menu -- the spec's own acceptance criteria require this survive direct socket
// testing, not just client-side hiding.
//
// Deliberately does NOT block party/linkshell MEMBERSHIP commands (invite/accept/leave/ls-create/
// ls-invite) -- Amendment 1 §B.4 keeps those permitted, only the CHAT sub-feature of each is
// gated. Also deliberately does not touch headless (Town GUI) sessions -- those already carry a
// real, non-guessable identity (a WOTAN-authenticated characterID handed in by the caller, not a
// typed name), so p.isGuest is only ever true for a real telnet connection (see handleConn).
var guestBlockedCommands = map[string]string{
	"bank":   "economy",
	"bazaar": "economy",
	"ah":     "economy",
	"say":    "chat", "'": "chat",
	"tell": "chat", "t": "chat",
	"yell": "chat", "y": "chat",
	"guild": "chat", "g": "chat",
}

// sshUpgradeHint (SSH_TRANSPORT_IDENTITY_SPEC.md Stage 4/5, both real and live since 2026-09-12)
// is the one, real, concrete instruction every guest-facing "this needs SSH" message points to --
// replacing the earlier "coming soon" wording, stale the moment Stage 4/5 actually shipped
// (founder, live, 2026-09-12: "it needs to say ssh in at okemily.com -p 2222 or something like
// that make it nice"). A first connection with a never-before-seen key runs the real claim flow
// (choose a permanent name, done); a returning key just resumes straight in.
const sshUpgradeHint = "ssh -p 2222 gfd.rg.okemily.com -- first time binds a fresh key to a permanent name, no password, no signup form."

// guestBlockedMessage explains the real reason and the real upgrade path, per the spec's own
// "Blocked-command responses explain the upgrade rather than only denying" requirement -- a bare
// "command not found"/"permission denied" would just look broken, and wouldn't build toward the
// spec's own real conversion-funnel goal (§D/E: guest->SSH conversion is the number that
// eventually justifies deprecating telnet at all, per stage 8).
func guestBlockedMessage(category string) string {
	switch category {
	case "economy":
		return "[Guest] The bank, auction house, and bazaar are SSH-only -- a guest connection has no durable identity to trust with economy state. Combat, exploration, jobs, and progression are still fully open. Want in? " + sshUpgradeHint
	case "chat":
		return "[Guest] Player-to-player chat (say/tell/yell/linkshell) is SSH-only -- an anonymous guest name is too easy to impersonate. Combat, exploration, jobs, and progression are still fully open. Want in? " + sshUpgradeHint
	default:
		return "[Guest] That command requires an SSH-bound identity. " + sshUpgradeHint
	}
}

// guestGate checks cmd/line against guestBlockedCommands (and the "/p" party-chat shortcut,
// which handle() special-cases before its own main switch and so isn't a plain command-name
// lookup). Returns true if handle() should stop processing this line -- caller has already sent
// the refusal and the next prompt.
func guestGate(p *player, cmd, line string) bool {
	if !p.isGuest {
		return false
	}
	category, blocked := guestBlockedCommands[cmd]
	isPartyChat := cmd == "/p" || strings.HasPrefix(line, "/p ")
	if !blocked && !isPartyChat {
		return false
	}
	if isPartyChat {
		category = "chat"
	}
	log.Printf("[guest-blocked] slot=%s cmd=%q category=%s", p.slot, cmd, category)
	p.send(guestBlockedMessage(category))
	p.prompt()
	return true
}

func handle(p *player, line string) {
	line = strings.TrimSpace(line)
	p.lastInputAt = gameclock.Now() // duel_ladder.go's idle rule: any input at all counts as present
	if line == "" {
		p.prompt()
		return
	}
	parts := strings.Fields(line)
	cmd := strings.ToLower(parts[0])
	// Founder 2026-11-30: "/cast and other slash-prefixed MUD commands work exactly like the plain versions". A leading "/" is
	// dropped, except on /p (party chat), the one command that is spelled with it.
	if len(cmd) > 1 && cmd[0] == '/' && cmd != "/p" {
		line = strings.TrimSpace(line[1:])
		parts = strings.Fields(line)
		cmd = strings.ToLower(parts[0])
	}
	args := parts[1:]

	if full, ok := dirAliases[cmd]; ok {
		cmd = full
	}

	if guestGate(p, cmd, line) {
		return
	}

	// Party chat shortcut: /p <msg>
	if cmd == "/p" || strings.HasPrefix(line, "/p ") {
		gw.mu.Lock()
		defer gw.mu.Unlock()
		msg := strings.TrimSpace(strings.TrimPrefix(line, "/p"))
		partyID, inParty := gw.playerParty[p.slot]
		if !inParty {
			p.send("You are not in a party.")
			p.prompt()
			return
		}
		pt := gw.parties[partyID]
		for _, s := range pt.All() {
			if op, ok := gw.players[s]; ok {
				op.sendf("[Party] %s: %s", p.name, msg)
				op.prompt()
			}
		}
		return
	}

	gw.mu.Lock()
	defer gw.mu.Unlock()

	switch cmd {
	case "look", "l":
		cmdLook(p)
	case "north", "south", "east", "west", "up", "down":
		cmdGo(p, cmd)
	case "go":
		if len(args) == 0 {
			p.send("Go where?")
			return
		}
		cmdGo(p, strings.ToLower(args[0]))
	case "battlegrounds", "bg":
		cmdBattlegrounds(p)
	case "target":
		if len(args) == 0 {
			if p.combat.TargetMobID != "" {
				p.sendf("Current target: %s", p.combat.TargetMobID)
			} else {
				p.send("No target selected.")
			}
			return
		}
		cmdTarget(p, strings.Join(args, " "))
	case "attack", "a", "kill", "k":
		if p.homePoint.IsKO {
			p.send("You are KO'd. Type 'home' to return to your Home Point.")
			return
		}
		if len(args) == 0 {
			p.send("Attack what?")
			return
		}
		p.isResting = false // stand up when engaging
		cmdAttack(p, strings.Join(args, " "))
	case "stop":
		p.combat.TargetMobID = ""
		svSyncTarget(p)
		p.send("You stop attacking.")
	case "ws", "weaponskill":
		if p.homePoint.IsKO {
			p.send("You are KO'd.")
			return
		}
		override := strings.Join(args, " ")
		cmdWS(p, override)
	case "setws":
		if len(args) == 0 {
			p.sendf("Current WS: %q  (use 'wslist' to see options, 'setws <name>' to change)", p.wsSkill)
			p.prompt()
			return
		}
		cmdSetWS(p, strings.Join(args, " "))
	case "wslist":
		cmdWSList(p)
	case "mine":
		if p.homePoint.IsKO {
			p.send("You are KO'd.")
			return
		}
		cmdMine(p)
	case "status", "st", "stats":
		cmdStatus(p)
	case "who":
		cmdWho(p)
	case "examine", "exa", "inspect":
		if len(args) == 0 {
			p.send("Examine who? Usage: examine <player-name>")
			p.prompt()
		} else {
			cmdExamine(p, args[0])
		}
	case "roll", "random":
		cmdRoll(p, gameclock.Now())
	case "say", "'":
		msg := strings.Join(args, " ")
		if cmd == "'" {
			msg = strings.Join(parts[1:], " ")
		}
		cmdSay(p, msg)
	case "setlang":
		cmdSetLang(p, strings.Join(args, " "))
	case "at", "autotranslate", "autotrans":
		cmdAutoTranslate(p, strings.Join(args, " "))
	case "tell", "t":
		if len(args) < 2 {
			p.send("Usage: tell <name> <message>")
			return
		}
		cmdTell(p, args[0], strings.Join(args[1:], " "))
	case "yell", "y":
		cmdYell(p, strings.Join(args, " "))
	case "guild", "g":
		cmdGuildChat(p, strings.Join(args, " "))
	case "global", "gc":
		cmdGlobalChat(p, strings.Join(args, " "))
	case "ls-create":
		if len(args) < 2 {
			p.send("Usage: ls-create <name> <tag>")
			return
		}
		cmdLSCreate(p, args[0], args[1])
	case "ls-invite":
		if len(args) < 1 {
			p.send("Usage: ls-invite <player-name>")
			return
		}
		cmdLSInvite(p, args[0])
	case "ls-leave":
		cmdLSLeave(p)
	case "ls-info":
		cmdLSInfo(p)
	case "ls-kick":
		if len(args) < 1 {
			p.send("Usage: ls-kick <player-name>")
			return
		}
		cmdLSKick(p, args[0])
	case "ls-promote":
		if len(args) < 1 {
			p.send("Usage: ls-promote <player-name>")
			return
		}
		cmdLSPromote(p, args[0])
	case "equip":
		if len(args) < 2 {
			p.send("Usage: equip <slot> <item-id>")
			return
		}
		cmdEquip(p, args[0], args[1])
	case "unequip":
		if len(args) < 1 {
			p.send("Usage: unequip <slot>")
			return
		}
		cmdUnequip(p, args[0])
	case "gear":
		cmdGear(p)
	case "wear":
		if len(args) < 1 {
			p.send("Usage: wear <item-name>")
			p.prompt()
			return
		}
		cmdWearDisguise(p, strings.Join(args, " "))
	case "remove":
		if len(args) > 0 && strings.EqualFold(args[0], "disguise") {
			cmdRemoveDisguise(p)
		} else {
			p.send("Usage: remove disguise")
			p.prompt()
		}
	case "setsubjob", "ssj":
		if len(args) < 1 {
			p.send("Usage: setsubjob <JOB>")
			return
		}
		cmdSetSubJob(p, strings.ToUpper(args[0]))
	case "subjob", "sj":
		cmdSubJob(p)
	case "merits":
		cmdMerits(p)
	case "merit-spend", "ms":
		if len(args) < 1 {
			p.send("Usage: merit-spend <category>")
			return
		}
		cmdMeritSpend(p, args[0])
	case "crystals":
		cmdCrystals(p)
	case "svtravel":
		cmdSVTravel(p, args)
	case "svpos":
		cmdSVPos(p, args, gameclock.Now())
	case "svkit":
		cmdSVKit(p, gameclock.Now())
	case "svnear":
		cmdSVNear(p)
	case "svroster":
		cmdSVRoster(p, args)
	case "svpickup":
		cmdSVPickup(p, args)
	case "svitem":
		cmdSVItem(p, args)
	case "svcraft":
		cmdSVCraft(p, args) // svcraft.go: the Hamr World crafting window's transport request
	case "svjobs", "svshop", "svah", "svahbook":
		cmdSVTown(p, cmd, args) // svtown.go: New Handington's panels in Hamr World
	case "travel":
		if len(args) < 1 {
			p.send("Usage: travel <crystal-id>")
			return
		}
		cmdTravel(p, args[0])
	case "cast":
		if len(args) < 1 {
			p.send("Usage: cast <spell> [player]  (spells: invisible, sneak, cure, cure2, protect, shell, haste, regen, refresh, dia)")
			return
		}
		target := ""
		if len(args) >= 2 {
			target = args[1]
		}
		cmdCast(p, strings.ToLower(args[0]), target)
	case "removedebuffs", "erase":
		cmdRemoveDebuffs(p)
	case "rest", "meditate":
		if p.homePoint.IsKO {
			p.send("You can't rest while knocked out.")
			return
		}
		if p.isResting {
			p.send("You are already resting.")
			return
		}
		p.isResting = true
		p.send("You sit down to rest. (HP/MP regen active. Type 'stand' to cancel.)")
		p.prompt()
	case "stand":
		if !p.isResting {
			p.send("You are already standing.")
			return
		}
		p.isResting = false
		p.send("You stand up.")
		p.prompt()
	case "bazaar":
		if len(args) == 0 {
			p.send("Usage: bazaar set <item> <price> | bazaar list | bazaar list <player> | bazaar buy <player> <item>")
			return
		}
		cmdBazaar(p, args)
	case "bank":
		cmdBank(p, args)
	case "sail":
		cmdSail(p)
	case "hnm", "notorious":
		cmdHNM(p)
	case "weather":
		cmdWeather(p)
	case "survey":
		cmdSurvey(p)
	case "ja":
		if len(args) < 1 {
			p.send("Usage: ja <ability-id> [target]  (e.g. ja provoke; `spells` lists yours)")
			return
		}
		jaTarget := ""
		if len(args) >= 2 {
			jaTarget = args[1]
		}
		cmdJAWithTarget(p, strings.ToLower(args[0]), jaTarget)
	case "spells", "abilities":
		cmdSpells(p)
	case "recasts", "recast":
		cmdRecasts(p)
	case "magic", "magics":
		cmdMagic(p)
	case "crisis":
		cmdCrisis(p)
	case "crisis-ley":
		if len(args) < 1 {
			p.send("Usage: crisis-ley <amount>")
			return
		}
		amount := 0
		_, _ = fmt.Sscan(args[0], &amount)
		gw.wcrisis.LeyDecay(amount)
		p.sendf("LEY decayed by %d. New integrity: %d", amount, gw.wcrisis.Status().LeyIntegrity)
		p.prompt()
	case "touch":
		cmdTouchCrystal(p)
	case "map":
		cmdMap(p)
	case "mobs":
		cmdMobs(p)
	case "mine-points", "mp":
		cmdMinePoints(p)
	case "fish":
		cmdFish(p)
	case "fish-points", "fp":
		cmdFishPoints(p)
	case "eat":
		if len(args) < 1 {
			p.send("Usage: eat <item-id>")
			p.prompt()
		} else {
			// Twin of the "use" bug fixed below: item-id args weren't lowercased here either,
			// so "eat Milk" silently missed p.inventory's own always-lowercase keys.
			cmdEat(p, strings.ToLower(args[0]))
		}
	case "use":
		if len(args) < 1 {
			p.send("Usage: use <item-id>")
			p.prompt()
		} else {
			// Real, found-live bug (2026-09-12): unlike cmdGo/cmdCast/cmdJA/cmdDeclare just
			// above, this call site never lowercased its arg, so "use Hi-Potion" missed
			// p.inventory's own always-lowercase keys entirely and fell through to "you don't
			// have that."
			cmdUseItem(p, strings.ToLower(args[0]))
		}
	case "food":
		cmdFoodBuff(p)
	case "fame", "reputation", "rep":
		cmdFame(p)
	case "shop":
		if len(args) == 0 {
			cmdShopList(p)
		} else if args[0] == "buy" {
			if len(args) < 2 {
				p.send("Usage: shop buy <item-id>")
				p.prompt()
				return
			}
			cmdShopBuy(p, args[1])
		} else if args[0] == "sell" {
			if len(args) < 2 {
				p.send("Usage: shop sell <item-id>")
				p.prompt()
				return
			}
			cmdShopSell(p, args[1])
		} else {
			p.send("Usage: shop  |  shop buy <item-id>  |  shop sell <item-id>")
			p.prompt()
		}
	// hatshop -- kanban WTHS-012010 ("there is already a hat shop in town that could be a proxy
	// to the BrawlPit hat shop allowing you to purchase brawlpit hats with GFD flow"). A real,
	// separate command from `shop` above -- this proxies IDUNA's own real hat-store API
	// (WOTAN_HAT_STORE_NORTHSTAR.md Phase 1) rather than the local npcVendorCatalog, since a hat
	// purchase spends Flow via a real, atomic server-side transaction on IDUNA's own end, not
	// this process's own local p.flow bookkeeping.
	case "hatshop":
		if len(args) == 0 {
			cmdHatShopList(p)
		} else if args[0] == "buy" {
			if len(args) < 2 {
				p.send("Usage: hatshop buy <hat-id>")
				p.prompt()
				return
			}
			cmdHatShopBuy(p, args[1])
		} else if args[0] == "mine" {
			cmdHatShopMine(p)
		} else {
			p.send("Usage: hatshop  |  hatshop buy <hat-id>  |  hatshop mine")
			p.prompt()
		}
	case "sethome":
		if p.homePoint.IsKO {
			p.send("Cannot set home while KO'd.")
			return
		}
		p.homePoint.SetHome(p.zoneID, p.pos)
		/* Real persistence (2026-08-04, founder: "iterate" -- this used to only ever mutate the
		   in-memory struct above, so a custom Home Point silently reverted to unset on every
		   fresh session). Best-effort, same silent-discard-on-failure convention every other
		   idunaclient call site in this file already uses -- a sync failure shouldn't block the
		   player's own real, already-applied in-memory sethome. */
		if charID := gw.charIDBySlot[p.slot]; charID != "" {
			_ = gw.iduna.UpdateHome(charID, p.zoneID, p.pos.X, p.pos.Y, p.pos.Z)
		}
		p.sendf("Home Point registered at %s.", zoneName(p.zoneID))
	case "home":
		cmdHome(p)
	case "dungeons":
		cmdDungeons(p)
	case "dungeon-enter":
		if len(args) == 0 {
			p.send("Usage: dungeon-enter <1-8> (see 'dungeons' for the list)")
			return
		}
		cmdDungeonEnter(p, args[0])
	case "read-manual", "rm":
		cmdReadManual(p)
	case "invite":
		if len(args) == 0 {
			p.send("Usage: invite <player-name>")
			return
		}
		cmdInvite(p, args[0])
	case "accept":
		cmdAccept(p)
	case "party", "pt":
		cmdParty(p)
	case "leave-party", "lp":
		cmdLeaveParty(p)
	case "ah":
		cmdAH(p, args)
	case "enmity", "en":
		cmdEnmity(p)
	case "campaign":
		cmdCampaign(p, args)
	case "conquest", "con":
		cmdConquest(p)
	case "declare":
		if len(args) == 0 {
			p.send("Usage: declare <sandoria|bastok|windurst|neutral>")
			p.prompt()
			return
		}
		cmdDeclare(p, strings.ToLower(args[0]))
	case "inv", "inventory", "i":
		cmdInventory(p)
	case "craft":
		if len(args) == 0 {
			p.send("Usage: craft <recipe-id>  (see 'recipes')")
			p.prompt()
			return
		}
		count := 1
		if len(args) >= 2 {
			if n, err := strconv.Atoi(args[1]); err == nil {
				count = n
			}
		}
		cmdCraft(p, strings.ToLower(args[0]), count)
	case "recipes":
		cmdRecipes(p, args)
	case "provenance", "lineage", "origin":
		cmdProvenance(p, args)
	case "recipe":
		if len(args) == 0 {
			p.send("Usage: recipe <recipe-id>")
			p.prompt()
			return
		}
		cmdRecipeDetail(p, strings.ToLower(args[0]))
	case "time", "sky":
		cmdTime(p)
	case "craft-skills", "cs":
		cmdCraftSkills(p)
	case "lot":
		if len(args) == 0 {
			p.send("Usage: lot <item-number>  (e.g. 'lot 1')")
			p.prompt()
			return
		}
		cmdLot(p, args[0])
	case "pass":
		if len(args) == 0 {
			p.send("Usage: pass <item-number> | pass all")
			p.prompt()
			return
		}
		cmdPass(p, args[0])
	case "pool", "loot":
		cmdPool(p)
	case "setjob":
		if len(args) == 0 {
			p.sendf("Current job: %s  (use 'jobs' to list all, 'setjob <JOB>' to change)", p.jobID)
			p.prompt()
			return
		}
		cmdSetJob(p, strings.ToUpper(args[0]))
	case "jobs":
		cmdJobs(p)
	case "keys":
		cmdKeys(p)
	case "key-add":
		cmdKeyAdd(p, strings.Join(args, " "))
	case "key-revoke":
		if len(args) == 0 {
			p.send("Usage: key-revoke <fingerprint>")
			p.prompt()
			return
		}
		cmdKeyRevoke(p, args[0])
	case "bst", "charm", "tame":
		if len(args) == 0 {
			p.send("Usage: bst <mob-id>  — attempt to charm the target mob (BST job required)")
			p.prompt()
			return
		}
		cmdBST(p, args[0])
	case "jug-pet", "jugpet":
		if len(args) == 0 {
			p.send("Usage: jug-pet <kind>  — summon a jug pet (wolf/bird/lizard/crab/leech/slime/worm/bear)")
			p.prompt()
			return
		}
		cmdJugPet(p, args[0])
	case "pet-release", "release-pet":
		cmdPetRelease(p)
	case "pet-status", "ps":
		p.sendf("Pet: %s", p.petSlot.Status())
		p.prompt()
	case "pet-heel", "heel":
		if p.petSlot.IsAlive() {
			p.petHeel = !p.petHeel
			if p.petHeel {
				p.send("[Pet heels — no longer attacking.]")
			} else {
				p.send("[Pet resumes attacking your target.]")
			}
		} else {
			p.send("No active pet.")
		}
		p.prompt()
	case "pet-heal", "cure-pet":
		cmdPetHeal(p)
	case "duel":
		if len(args) == 0 {
			p.send("Usage: duel <player-name>  — challenge a player to a duel")
			p.prompt()
			return
		}
		cmdDuelChallenge(p, args[0])
	case "duel-accept", "da":
		cmdDuelAccept(p)
	case "duel-forfeit", "df":
		cmdDuelForfeit(p)
	case "leaderboard", "lb":
		cmdLeaderboard(p)
	case "explore", "atlas":
		p.send(p.atlas.ExitMap(exits, zoneNamesMap(), p.zoneID))
		p.prompt()
	case "npcs":
		cmdNPCs(p)
	case "talk":
		if len(args) == 0 {
			p.send("Usage: talk <npc-id>")
			p.prompt()
			return
		}
		cmdTalk(p, args[0])
	case "quest-accept", "qa":
		if len(args) == 0 {
			p.send("Usage: quest-accept <quest-id>")
			p.prompt()
			return
		}
		cmdQuestAccept(p, args[0])
	case "quest-turn-in", "qti":
		if len(args) == 0 {
			p.send("Usage: quest-turn-in <quest-id>")
			p.prompt()
			return
		}
		cmdQuestTurnIn(p, args[0])
	case "quests", "qlog":
		cmdQuestLog(p)
	// ── TRAPX Field Office commands ─────────────────────────────────────────────
	case "claim":
		if len(args) == 0 {
			p.send("Usage: claim <fo-id>  (see 'fo-list')")
			p.prompt()
			return
		}
		cmdFOClaim(p, args[0])
	case "contest":
		if len(args) == 0 {
			p.send("Usage: contest <fo-id>")
			p.prompt()
			return
		}
		cmdFOContest(p, args[0])
	case "fo-status", "fos":
		if len(args) == 0 {
			p.send("Usage: fo-status <fo-id>  (see 'fo-list')")
			p.prompt()
			return
		}
		cmdFOStatus(p, args[0])
	case "fo-list", "fol":
		cmdFOList(p)
	case "k9-deploy":
		if len(args) == 0 {
			p.send("Usage: k9-deploy <sentry|escort|audit>")
			p.prompt()
			return
		}
		cmdK9Deploy(p, args[0])
	case "k9-swarm":
		if len(args) == 0 {
			p.send("Usage: k9-swarm <count>  (deploy <count> dogs from your K9 Doctrine)")
			p.prompt()
			return
		}
		cmdK9Swarm(p, args[0])
	case "receipts", "rec":
		cmdReceipts(p)
	case "attention", "attn":
		if len(args) == 0 {
			p.send("Usage: attention <fo-id>")
			p.prompt()
			return
		}
		cmdAttention(p, args[0])
	case "integrity", "ci":
		cmdIntegrity(p)
	case "tech-pressure", "tp-doom":
		cmdTechPressure(p)
	// ── TRAPX city social commands (S122-06) ─────────────────────────────────
	case "district", "dist":
		if len(args) == 0 {
			p.send("Usage: district <id>  (e.g. district-residential)")
			p.prompt()
			return
		}
		cmdDistrict(p, args[0])
	case "city":
		cmdCity(p)
	case "align":
		if len(args) == 0 {
			p.send("Usage: align <frequency|bloc|procurement>")
			p.prompt()
			return
		}
		cmdAlign(p, args[0])
	case "broadcast":
		if len(args) == 0 {
			p.send("Usage: broadcast <message>")
			p.prompt()
			return
		}
		cmdBroadcast(p, strings.Join(args, " "))
	case "enforcement", "enf":
		if len(args) == 0 {
			p.send("Usage: enforcement <district-id>")
			p.prompt()
			return
		}
		cmdEnforcement(p, args[0])
	// ── TYLER timeline commands (S123-03) ───────────────────────────────────
	case "timeline", "branches":
		cmdTimeline(p)
	// ── VS0 entry point (S123-05) ────────────────────────────────────────────
	case "takecontrol", "take-control":
		cmdTakeControl(p)
	case "mog-store", "mog store":
		if len(args) == 0 {
			p.send("Usage: mog-store <item-id> [qty]")
			p.prompt()
		} else {
			qty := 1
			if len(args) >= 2 {
				fmt.Sscanf(args[1], "%d", &qty)
			}
			cmdMogStore(p, args[0], qty)
		}
	case "mog-retrieve", "mog retrieve":
		if len(args) == 0 {
			p.send("Usage: mog-retrieve <item-id> [qty]")
			p.prompt()
		} else {
			qty := 1
			if len(args) >= 2 {
				fmt.Sscanf(args[1], "%d", &qty)
			}
			cmdMogRetrieve(p, args[0], qty)
		}
	case "mog-list", "mog list", "moglist":
		cmdMogList(p)
	case "war", "factionwar", "fw":
		cmdFactionWar(p)
	// ── Flip phone interface (S123-04) ───────────────────────────────────────
	case "phone", "flip":
		tab := "1"
		if len(args) > 0 {
			tab = args[0]
		}
		cmdPhone(p, tab)
	// ── TYLER CAST terminal (S123-02) ────────────────────────────────────────
	case "terminal", "cast-terminal", "castterm":
		if len(args) == 0 {
			cmdCAST(p, "")
		} else {
			cmdCAST(p, args[0])
		}

	case "help", "?":
		cmdHelp(p)
	case "quit", "exit", "q":
		p.send("Farewell, adventurer.")
		if p.conn != nil { // nil for a headless session (headlessBuf != nil) -- nothing to close
			p.conn.Close()
		}
	default:
		p.sendf("Unknown command: %q — type HELP for a list.", cmd)
	}
}

// ── PvP duel commands ─────────────────────────────────────────────────────────

// findPlayerByName returns the first player slot with the given name, or "".
func findPlayerByName(name string) *player {
	for _, op := range gw.players {
		if strings.EqualFold(op.name, name) {
			return op
		}
	}
	return nil
}

func cmdDuelChallenge(p *player, targetName string) {
	target := findPlayerByName(targetName)
	if target == nil {
		p.sendf("No player named %q online.", targetName)
		p.prompt()
		return
	}
	res := applyDuelIntent(duel.Intent{
		Type:   duel.IntentChallenge,
		Actor:  p.slot,
		Target: target.slot,
	})
	if !res.Accepted {
		p.sendf("Cannot challenge: %s", duelIntentText(res))
		p.prompt()
		return
	}
	p.sendf("You challenge %s to a duel! They have %ds to accept.", target.name, int(duel.ChallengeTimeout.Seconds()))
	target.sendf("\r\n%s challenges you to a duel! Type 'duel-accept' within %ds.", p.name, int(duel.ChallengeTimeout.Seconds()))
	target.prompt()
	p.prompt()
}

func cmdDuelAccept(p *player) {
	res := applyDuelIntent(duel.Intent{
		Type:  duel.IntentAccept,
		Actor: p.slot,
	})
	if !res.Accepted {
		p.sendf("Cannot accept duel: %s", duelIntentText(res))
		p.prompt()
		return
	}
	challenger := gw.players[res.State.Challenger]
	p.send("Duel accepted! The fight begins — defeat your opponent!")
	if challenger != nil {
		challenger.sendf("\r\n%s accepted your duel challenge! Fight!", p.name)
		challenger.combat.TargetMobID = "" // clear mob target
		challenger.prompt()
	}
	p.combat.TargetMobID = ""
	p.prompt()
}

func cmdDuelForfeit(p *player) {
	res := applyDuelIntent(duel.Intent{
		Type:  duel.IntentForfeit,
		Actor: p.slot,
	})
	if !res.Accepted {
		p.sendf("Cannot forfeit: %s", duelIntentText(res))
		p.prompt()
		return
	}
	winner := gw.players[res.State.Winner]
	loser := p
	if res.State.Winner == "" { // withdrew a challenge that was never accepted
		p.send("You withdraw your duel challenge.")
		p.prompt()
		return
	}
	result := takeDuelResult(res.State)
	if winner != nil {
		winner.sendf("\r\n%s forfeited. You win! %s", loser.name, result.ratingNote(true))
		winner.prompt()
	}
	p.sendf("You forfeit the duel. %s", result.ratingNote(false))
	p.prompt()
}

func cmdLeaderboard(p *player) {
	top := mudDuelLadder.top(10)
	if len(top) == 0 {
		p.send("No rated duels yet.")
		p.prompt()
		return
	}
	online := map[string]bool{}
	for slot, id := range gw.charIDBySlot {
		if _, ok := gw.players[slot]; ok {
			online[id] = true
		}
	}
	p.send("\r\n=== Duel Leaderboard ===")
	for i, id := range top {
		r := mudDuelLadder.get(id)
		mark := ""
		if online[id] {
			mark = " *"
		}
		p.sendf("  %2d. %-16s  rating: %4d  %3d-%-3d%s", i+1, r.Name, r.Rating, r.Wins, r.Losses, mark)
	}
	if id := gw.charIDBySlot[p.slot]; id != "" {
		r := mudDuelLadder.get(id)
		if rank := mudDuelLadder.rank(id); rank > 0 {
			p.sendf("  You: #%d, rating %d, %d-%d.", rank, r.Rating, r.Wins, r.Losses)
		} else {
			p.sendf("  You: unranked (rating %d until your first rated duel).", r.Rating)
		}
	} else {
		p.send("  Guests are not ranked: duels need a saved character to count.")
	}
	p.send("  (* online)")
	p.prompt()
}

func cmdNPCs(p *player) {
	found := false
	for _, n := range npcs {
		if n.ZoneID == p.zoneID {
			fameTag := ""
			if n.MinFameRank > 0 {
				suffix := ""
				if !p.fameStore.MeetsRank(n.FameNation, n.MinFameRank) {
					suffix = " [LOCKED]"
				}
				fameTag = fmt.Sprintf("  (needs %s rank %d%s)", fame.NationName(n.FameNation), n.MinFameRank, suffix)
			}
			p.sendf("  [NPC] %s  (id: %s)%s  — type 'talk %s' to speak", n.Name, n.ID, fameTag, n.ID)
			found = true
		}
	}
	if !found {
		p.send("No NPCs in this area.")
	}
	p.prompt()
}

func cmdTalk(p *player, npcID string) {
	n := npcByID(npcID)
	if n == nil || n.ZoneID != p.zoneID {
		p.sendf("There is no %s here.", npcID)
		p.prompt()
		return
	}
	// Fame gate: NPC requires minimum fame rank.
	if n.MinFameRank > 0 && !p.fameStore.MeetsRank(n.FameNation, n.MinFameRank) {
		cur := p.fameStore.Rank(n.FameNation)
		p.sendf("%s glances at you dismissively.", n.Name)
		p.sendf("  \"Your reputation isn't strong enough yet.\"")
		p.sendf("  (%s fame: rank %d / %d required — type 'fame' to see your standing)",
			fame.NationName(n.FameNation), cur, n.MinFameRank)
		p.prompt()
		return
	}
	p.sendf("\r\n%s says: \"%s\"", n.Name, n.Greeting)
	available := questBank.ForNPC(n.ID)
	if len(available) == 0 {
		p.send("  (no quests available)")
	} else {
		p.send("  Quests available:")
		for _, q := range available {
			status := " [ ] "
			if p.questJournal.Completed[q.ID] {
				status = " [done] "
			} else if _, active := p.questJournal.Active[q.ID]; active {
				status = " [active] "
			}
			fameTag := ""
			if q.RewardFame > 0 {
				fameTag = fmt.Sprintf("  [+%d %s fame]", q.RewardFame, fame.NationName(fame.Nation(q.FameNation)))
			}
			p.sendf("   %s%s — %s (type 'quest-accept %s')%s", status, q.Title, q.Desc, q.ID, fameTag)
		}
	}
	p.prompt()
}

func cmdQuestAccept(p *player, questID string) {
	q, err := questBank.Get(questID)
	if err != nil {
		p.sendf("Unknown quest: %q", questID)
		p.prompt()
		return
	}
	if err := p.questJournal.Accept(q); err != nil {
		p.sendf("Cannot accept quest: %v", err)
		p.prompt()
		return
	}
	saveQuestJournal(p)
	p.sendf("Quest accepted: %s", q.Title)
	p.sendf("  %s", q.Desc)
	p.prompt()
}

func cmdQuestTurnIn(p *player, questID string) {
	q, _ := questBank.Get(questID)
	res, err := p.questJournal.TurnIn(questBank, questID, p.inventory)
	if err != nil {
		p.sendf("Cannot turn in quest: %v", err)
		p.prompt()
		return
	}
	saveQuestJournal(p)
	if q != nil && len(q.RequireItems) > 0 {
		removeItems(p, q.RequireItems) // the items you were asked to bring are handed over
		noteSpend(p, q.RequireItems, "quest:"+questID)
		p.sendf("You hand over the requested items.")
	}
	p.flow += res.Flow
	p.sendf("Quest complete! +%d flow.", res.Flow)
	if res.Item != "" {
		p.inventory[res.Item]++
		noteGain(p, res.Item, 1, lineage.Reward, "quest", "quest:"+questID)
		p.sendf("  You received: %s", res.Item)
	}
	if res.RewardFame > 0 && res.FameNation != 0 {
		n := fame.Nation(res.FameNation)
		p.fameStore.Earn(n, res.RewardFame)
		p.sendf("  Fame: +%d with %s (rank: %s)", res.RewardFame, fame.NationName(n), p.fameStore.RankLabel(n))
	}
	p.prompt()
}

func cmdQuestLog(p *player) {
	if len(p.questJournal.Active) == 0 && len(p.questJournal.Completed) == 0 {
		p.send("You have no quests in your log.")
		p.prompt()
		return
	}
	if len(p.questJournal.Active) > 0 {
		p.send("  Active quests:")
		for id, st := range p.questJournal.Active {
			q, _ := questBank.Get(id)
			if q == nil {
				continue
			}
			p.sendf("   [active] %s", q.Title)
			for kind, need := range st.RequireKills {
				p.sendf("     kill %s: %d/%d", kind, st.KillProgress[kind], need)
			}
			for itemID, need := range st.RequireItems {
				have := p.inventory[itemID]
				p.sendf("     %s: %d/%d", itemID, have, need)
			}
		}
	}
	if len(p.questJournal.Completed) > 0 {
		p.send("  Completed quests:")
		for id := range p.questJournal.Completed {
			if q, err := questBank.Get(id); err == nil {
				p.sendf("   [done] %s", q.Title)
			}
		}
	}
	p.prompt()
}

// isBST returns true if the player's main or sub job is BST.
func isBST(p *player) bool {
	if p.charJob != nil {
		return p.charJob.Main == job.BST || p.charJob.Sub == job.BST
	}
	return p.jobID == job.BST
}

func cmdBST(p *player, mobID string) {
	if !isBST(p) {
		p.send("You must have BST as main or sub job to charm.")
		p.prompt()
		return
	}
	reg := gw.mobRegs[p.zoneID]
	m, ok := reg.Get(mobID)
	if !ok || m.HP <= 0 {
		p.send("No such mob in this zone.")
		p.prompt()
		return
	}
	hpPct := float64(m.HP) / float64(m.MaxHP)
	bstLvl := p.charXP.Level
	if p.charJob != nil && p.charJob.Main == job.BST {
		bstLvl = p.charJob.MainLvl
	} else if p.charJob != nil && p.charJob.Sub == job.BST {
		bstLvl = p.charJob.SubLvl
	}
	// Weather bonus: Storm/Rain grant additional tame success chance.
	weatherBonus := gw.weatherEngine.Mods().BSTTameBonus
	if weatherBonus > 0 {
		p.sendf("[Weather] Storm tame bonus: +%.0f%%", weatherBonus*100)
		// Apply as extra virtual levels (2%/lvl → bonus/0.02 extra lvls).
		extraLvls := int(weatherBonus / pet.TameSuccessPerLevel)
		bstLvl += extraLvls
	}
	petP, err := p.petSlot.Tame(m.Kind, hpPct, bstLvl, p.slot)
	if err != nil {
		p.sendf("Charm failed: %v", err)
		p.prompt()
		return
	}
	p.sendf("You charm the %s! Pet: %s", m.Kind, p.petSlot.Status())
	// Remove the mob from the registry (it became your pet).
	m.HP = 0
	m.State = mob.StateDead
	_ = petP
	p.prompt()
}

func cmdJugPet(p *player, kindStr string) {
	if !isBST(p) {
		p.send("You must have BST as main or sub job to call a jug pet.")
		p.prompt()
		return
	}
	k := pet.Kind(strings.ToLower(kindStr))
	petP, err := p.petSlot.JugPet(k, p.slot)
	if err != nil {
		p.sendf("Jug pet failed: %v", err)
		p.prompt()
		return
	}
	p.sendf("You call forth a %s Lv%d. (HP: %d/%d)", petP.Kind, petP.Level, petP.HP, petP.MaxHP)
	p.prompt()
}

func cmdPetRelease(p *player) {
	if err := p.petSlot.Release(); err != nil {
		p.send("No active pet to release.")
	} else {
		p.send("Your pet is dismissed.")
	}
	p.petHeel = false
	p.prompt()
}

func cmdPetHeal(p *player) {
	if !p.petSlot.IsAlive() {
		p.send("No active pet to heal.")
		p.prompt()
		return
	}
	// WHM sub or high MND allows curing pet; cost: 8 MP.
	const healAmt = 40
	const mpCost = 8
	if p.mp < mpCost {
		p.send("Not enough MP.")
		p.prompt()
		return
	}
	p.mp -= mpCost
	healed, _ := p.petSlot.Heal(healAmt)
	p.sendf("You cure your pet for %d HP. Pet: %s", healed, p.petSlot.Status())
	p.prompt()
}

func cmdLook(p *player) {
	z, _ := gw.zoneMgr.Get(p.zoneID)
	p.sendf("\r\n=== %s ===", z.Name)
	p.send(zoneDesc[p.zoneID])
	if sm, ok := zoneSmell[p.zoneID]; ok {
		p.sendf("You smell: %s", sm)
	}
	if sky := skyAt(p.zoneID, gameclock.Now()); sky.Element != weather.None {
		p.sendf("The sky: %s.", skyString(sky))
	}

	// Field manual active?
	if m, ok := gw.fieldManuals[p.zoneID]; ok && m != nil && m.Active(gameclock.Now()) {
		p.sendf("  [!] %s active — XP +%d%%", m.Name, m.BonusPct)
	}

	ex := exits[p.zoneID]
	if len(ex) > 0 {
		dirs := make([]string, 0, len(ex))
		for d := range ex {
			dirs = append(dirs, d)
		}
		p.sendf("Exits: %s", strings.Join(dirs, ", "))
	}

	reg := gw.mobRegs[p.zoneID]
	mobList := reg.All()
	if len(mobList) > 0 {
		p.send("Creatures here:")
		for _, id := range mobList {
			m, _ := reg.Get(id)
			stateStr := ""
			if m.State == mob.StateBurrowed {
				stateStr = " (burrowed)"
			} else if m.State == mob.StatePursuing {
				stateStr = " (!)"
			}
			p.sendf("  [%s] %s  HP:%d/%d%s%s%s", displayMobID(m.ID), m.Label(), m.HP, m.MaxHP, stateStr, m.StatusTags(), hnmListLine(m))
		}
	} else {
		p.send("No creatures in sight.")
	}

	for _, op := range gw.players {
		if op.slot != p.slot && op.zoneID == p.zoneID {
			p.sendf("  %s is here.", op.name)
		}
	}
	p.prompt()
}

func cmdGo(p *player, dir string) {
	if p.homePoint.IsKO {
		p.send("You are KO'd — type 'home' to return to your Home Point.")
		return
	}
	ex, ok := exits[p.zoneID]
	if !ok {
		p.send("No exits.")
		p.prompt()
		return
	}
	dest, ok := ex[dir]
	if !ok {
		p.sendf("You can't go %s from here.", dir)
		p.prompt()
		return
	}

	oldZone := p.zoneID
	p.combat.TargetMobID = ""
	broadcastZoneNoLock(oldZone, fmt.Sprintf("%s leaves heading %s.", p.name, dir), p.slot)

	transferZone(p, dest)
	p.zoneID = dest
	p.atlas.Visit(dest) // cartography: mark zone discovered

	destZone, _ := gw.zoneMgr.Get(dest)
	from := p.pos
	p.pos = mob.Pos{X: destZone.SpawnX, Y: destZone.SpawnY, Z: destZone.SpawnZ}
	if side := svCompassSide(dir); p.svSync && side > 0 {
		// SURVIVAL walked off an edge: arrive just inside the opposite edge, keeping the coordinate along it (WoW-style),
		// not at the room's spawn point. svArrive tells the client before the room text it rebuilds the scene from.
		p.pos.X = float64(burrowgen.MsArriveX(int32(side), float32(from.X)))
		p.pos.Z = float64(burrowgen.MsArriveZ(int32(side), float32(from.Z)))
	}
	syncChatSession(p)
	svArrive(p)

	broadcastZoneNoLock(p.zoneID, fmt.Sprintf("%s arrives.", p.name), p.slot)
	cmdLook(p)
}

// redgardenMatchmakerHost/Port are where cmdBattlegrounds sends a player.
//
// 2026-08-10, founder: "REDGARDEN is now dedicated to R and D" / "i want HFD [GFD] battlegrounds
// stable" / "we need full duplicate backend surfaces including matchmaking and bot pools" --
// REDGARDEN's own :7778 bot-pool matchmaker is now the fast-iterating R&D deployment (frequent
// commits, auto-deploy churn from MARL/autocurriculum experiments -- see REDGARDEN/NORTHSTAR.md
// §25-28), no longer safe for a live product to depend on directly. Battlegrounds now points at
// a genuinely separate, stable REDGARDEN deployment instead: its own checkout
// (/home/fatbaby/redgarden-stable), own matchmaker + bot-pool systemd units
// (redgarden-stable-matchmaker-bots.service / redgarden-stable-bot-pool.service), own port
// (8778, was 7778), manually promoted (not wired into REDGARDEN's own auto-deploy timer) --
// REDGARDEN's own R&D churn can no longer touch this at all. Overridable via
// REDGARDEN_MATCHMAKER_HOST for a non-same-box deployment; the port isn't currently configurable
// here since it hasn't needed overriding beyond this one change yet.
const redgardenMatchmakerPort = 8778

// cmdBattlegrounds (REDGARDEN_GUI_NORTHSTAR.md Milestone 3, 2026-07-31): the persistent world's
// Battlegrounds entry point -- "portal, NPC, queue command, or something else" per §4.3's own
// open question, resolved here as a discrete command, same shape as cmdGo's own zone-transfer
// precedent (§4.3 named cmdGo as the closest existing precedent for a reason).
//
// Cannot literally hand off a live connection the way cmdGo hands off between two zones in the
// same process -- Battlegrounds is a separately-spawned REDGARDEN process on the player's own
// machine (§4.1: "not merged into apps2/mud's own 1Hz loop"), which a telnet session has no
// way to launch. The real, honest "hand off" a text interface CAN do: mint the real ticket and
// print the exact command line to run REDGARDEN's own client with it.
//
// Job pick is a stub, not a menu -- Warrior is the only job Milestone 1 ported, so there is
// nothing to choose between yet. Wire a real picker here once a second job lands.
func cmdBattlegrounds(p *player) {
	if p.homePoint.IsKO {
		p.send("You are KO'd — type 'home' to return to your Home Point first.")
		return
	}
	// Real bug found and fixed 2026-08-03 alongside cmdTravel's identical self-deadlock: handle()
	// already holds gw.mu unconditionally before dispatching here, so this used to be a
	// same-goroutine, non-reentrant double-lock -- see cmdTravel's own doc comment for the full
	// story. Removed; gw.charIDBySlot is already safe to read under the lock handle() holds.
	charID, hasChar := gw.charIDBySlot[p.slot]
	if !hasChar {
		p.send("Battlegrounds needs a real IDUNA character on file — try reconnecting.")
		return
	}

	ch, err := gw.iduna.GetCharacter(charID)
	if err != nil {
		p.sendf("Couldn't reach IDUNA to confirm your character (%v) — Battlegrounds entry needs it. Try again shortly.", err)
		return
	}

	ticket, err := gw.iduna.MintBattlegroundsTicket(ch.PlayerID)
	if err != nil {
		p.sendf("Couldn't mint a Battlegrounds ticket (%v). This is a real IDUNA-side failure, not something retrying blindly fixes.", err)
		return
	}

	matchmakerHost := os.Getenv("REDGARDEN_MATCHMAKER_HOST")
	if matchmakerHost == "" {
		matchmakerHost = "127.0.0.1"
	}
	p.send("Entering the Battlegrounds as Warrior (the only job ported so far — 'Hard Slash'/'Power Slash'/'Frostbite' on Q/W/R).")
	p.send("Your persistent character stays here; Battlegrounds runs as its own REDGARDEN match on your own machine.")
	p.sendf("Run this from your REDGARDEN client to join: red_garden_arena --queue %s --matchmaker-port %d --ticket %s",
		matchmakerHost, redgardenMatchmakerPort, ticket.Ticket)
	p.sendf("This ticket expires in %d seconds.", ticket.ExpiresAt-time.Now().Unix()) // wallclock: the ticket's expiry is set by the outside REDGARDEN matchmaker
}

func cmdAttack(p *player, target string) {
	reg := gw.mobRegs[p.zoneID]
	var found *mob.Mob
	// An exact id wins over a prefix (SURVIVAL sends the exact id it drew: "worm-1" must not hit "worm-10").
	for _, id := range reg.All() {
		if m, ok := reg.Get(id); ok && m.State != mob.StateDead &&
			(strings.EqualFold(id, target) || strings.EqualFold(displayMobID(id), target)) {
			found = m
			break
		}
	}
	for _, id := range reg.All() {
		if found != nil {
			break
		}
		m, _ := reg.Get(id)
		if strings.HasPrefix(strings.ToLower(id), strings.ToLower(target)) ||
			strings.HasPrefix(strings.ToLower(displayMobID(id)), strings.ToLower(target)) ||
			strings.HasPrefix(strings.ToLower(m.Kind), strings.ToLower(target)) ||
			strings.HasPrefix(strings.ToLower(m.Label()), strings.ToLower(target)) {
			found = m
			break
		}
	}
	if found == nil {
		p.sendf("No mob matching %q here.", target)
		p.prompt()
		return
	}
	if found.State == mob.StateBurrowed {
		p.send("Your target is underground — wait for it to surface.")
		p.prompt()
		return
	}
	// Auto-approach: mob spawn rings are deliberately placed away from a
	// zone's town-centre spawn point (see MeadowWormSpawns' own comment),
	// which is 25-35 units from (0,2,0) -- well outside DefaultPlayerMeleeRange
	// (3.0). Before this fix, 'attack' silently set a target that could never
	// land a hit from spawn: TickPlayer's out-of-range check returned
	// ErrOutOfRange every tick, and tickAll's error handling only messaged on
	// ErrMobDead/ErrMobNotFound, so combat failed with zero player-visible
	// feedback. Closing the distance here, at the moment of targeting, is the
	// minimal fix that doesn't require a whole new intra-zone movement system
	// (none exists today -- n/s/e/w already means zone-to-zone travel).
	if svEngage(p, found) {
		return // SURVIVAL: the client runs the hero to the weapon's reach; nothing teleports
	}
	if mob.Dist(p.pos, found.Pos) > mob.DefaultPlayerMeleeRange {
		p.pos = found.Pos
		p.sendf("You close the distance to %s.", found.ID)
	}
	p.combat.TargetMobID = found.ID
	p.sendf("You target %s (%s). Auto-attacking.", found.ID, found.Label())
	p.prompt()
}

func cmdWS(p *player, overrideName string) {
	if !p.tp.CanWeaponSkill() {
		p.sendf("Not enough TP (%d/100).", p.tp.Current)
		p.prompt()
		return
	}
	if p.combat.TargetMobID == "" {
		p.send("No target.")
		p.prompt()
		return
	}

	wsName := p.wsSkill
	if overrideName != "" {
		wsName = overrideName
	}
	ws, ok := skillchain.CanonicalWeaponSkills[wsName]
	if !ok {
		p.sendf("Unknown weapon skill %q. Use 'wslist' to see available skills.", wsName)
		p.prompt()
		return
	}
	// S412-06 real gate: a weapon skill only fires with the RIGHT weapon type equipped, at or
	// above its own real MinSkillLevel -- before this pass `setws`/`ws` accepted any canonical
	// name with zero check against what's actually equipped or how skilled the player really is.
	// TP is NOT consumed on a refusal here (the check runs before p.tp.UseWeaponSkill() below).
	wt := currentWeaponType(p)
	if ws.WeaponType != "" && wt != ws.WeaponType {
		p.sendf("%s requires a %s equipped (you have %s).", ws.Name, ws.WeaponType, wt)
		p.prompt()
		return
	}
	if lvl := weaponSkillLevel(p, wt); lvl < ws.MinSkillLevel {
		p.sendf("Not skilled enough with %s yet for %s (skill %d/%d).", wt, ws.Name, lvl, ws.MinSkillLevel)
		p.prompt()
		return
	}

	reg := gw.mobRegs[p.zoneID]
	baseDamage := playerDamage * 3
	mobID := p.combat.TargetMobID

	// Skillchain detection: check if prior WS on this mob is within the chain window.
	chainBonus := 0
	chainName := ""
	now := gameclock.Now()
	if prev, exists := gw.mobChains[mobID]; exists && prev.Slot != p.slot {
		elapsed := now.Sub(prev.At)
		if result, formed := skillchain.Chain(prev.Attrs, ws.Attrs, elapsed, skillchain.DefaultChainWindow); formed {
			chainBonus = int(float64(baseDamage) * result.Multiplier)
			chainName = result.Resonance.String()
		}
	}

	totalDamage := baseDamage + chainBonus
	res, evts, err := reg.Hit(mobID, p.slot, totalDamage)
	_ = evts
	// Enmity: WS damage CE.
	if err == nil && res.Dealt > 0 {
		if gw.mobEnmity[mobID] == nil {
			gw.mobEnmity[mobID] = enmity.NewTable()
		}
		gw.mobEnmity[mobID].Add(p.slot, enmityScale(p, res.Dealt))
		if topSlot, terr := gw.mobEnmity[mobID].Top(); terr == nil {
			if m, ok := reg.Get(mobID); ok && m.AggroSlot != topSlot {
				m.AggroSlot = topSlot
			}
		}
	}
	if err != nil {
		p.sendf("WS failed: %v", err)
		p.prompt()
		return
	}
	p.tp.UseWeaponSkill()

	// Announce WS + chain.
	if chainName != "" {
		p.sendf(">>> %s <<< %d damage — SKILLCHAIN: %s! (+%d bonus)", ws.Name, res.Dealt, strings.ToUpper(chainName), chainBonus)
		broadcastZoneNoLock(p.zoneID,
			fmt.Sprintf(">>> SKILLCHAIN: %s! <<< %s → %s", strings.ToUpper(chainName), p.name, ws.Name), p.slot)
	} else {
		p.sendf(">>> %s <<< You unleash your weapon skill for %d damage!", ws.Name, res.Dealt)
	}

	// Update mob chain state.
	gw.mobChains[mobID] = &mobChainState{Attrs: ws.Attrs, At: now, Slot: p.slot}

	if res.Died {
		p.send("The creature collapses!")
		delete(gw.mobChains, mobID)
		wsTarget := mobID
		p.combat.TargetMobID = ""
		if m, ok := reg.Get(wsTarget); ok {
			resolveKill(p, m, reg, now)
		}
	}
	p.prompt()
}

func cmdSetWS(p *player, name string) {
	if _, ok := skillchain.CanonicalWeaponSkills[name]; !ok {
		// Try case-insensitive match.
		for wsName := range skillchain.CanonicalWeaponSkills {
			if strings.EqualFold(wsName, name) {
				name = wsName
				goto found
			}
		}
		p.sendf("Unknown weapon skill %q. Use 'wslist' to see available skills.", name)
		p.prompt()
		return
	}
found:
	p.wsSkill = name
	ws := skillchain.CanonicalWeaponSkills[name]
	attrs := make([]string, len(ws.Attrs))
	for i, a := range ws.Attrs {
		attrs[i] = a.String()
	}
	p.sendf("Weapon skill set to %q  [%s]", name, strings.Join(attrs, ", "))
	p.prompt()
}

func cmdWSList(p *player) {
	p.send("\r\n=== Available Weapon Skills ===")
	names := make([]string, 0, len(skillchain.CanonicalWeaponSkills))
	for n := range skillchain.CanonicalWeaponSkills {
		names = append(names, n)
	}
	sort.Strings(names)
	wt := currentWeaponType(p)
	for _, n := range names {
		ws := skillchain.CanonicalWeaponSkills[n]
		attrs := make([]string, len(ws.Attrs))
		for i, a := range ws.Attrs {
			attrs[i] = a.String()
		}
		cur := ""
		if n == p.wsSkill {
			cur = " <--"
		}
		// S412-06: real, live gating info -- which weapon type this WS needs, the player's own
		// current skill in it, and whether it's usable right now (matches wt AND at/above
		// MinSkillLevel) -- so "why can't I use this" is answered by `wslist` itself, not left to
		// a refusal message discovered only by trying.
		usable := "no"
		if ws.WeaponType == "" || (wt == ws.WeaponType && weaponSkillLevel(p, wt) >= ws.MinSkillLevel) {
			usable = "yes"
		}
		p.sendf("  %-20s  [%s]  %s skill %d/%d  usable:%s%s", n, strings.Join(attrs, ", "),
			ws.WeaponType, weaponSkillLevel(p, ws.WeaponType), ws.MinSkillLevel, usable, cur)
	}
	p.sendf("Your current weapon type: %s.", wt)
	p.send("Use 'setws <name>' to change your weapon skill.")
	p.prompt()
}

func cmdMine(p *player) {
	points, ok := gw.minePoints[p.zoneID]
	if !ok || len(points) == 0 {
		p.send("There are no mining points in this zone.")
		p.prompt()
		return
	}
	var pt *gather.MiningPoint
	for _, mp := range points {
		if !mp.Depleted() {
			pt = mp
			break
		}
	}
	if pt == nil {
		p.send("All mining points here are depleted. Wait for them to respawn.")
		p.prompt()
		return
	}
	y, err := pt.Mine(p.miningSkill)
	if err != nil {
		p.sendf("Mining failed: %v", err)
		p.prompt()
		return
	}
	if y.ItemID == "" {
		p.sendf("You swing your pickaxe at %s but find nothing.", pt.Name)
	} else if y.HQ {
		p.sendf(">>> HQ! <<< You excavate %s from %s! (x%d)", y.ItemName, pt.Name, y.Qty)
		p.inventory[canonicalItemID(y.ItemID)] += y.Qty
		noteGain(p, canonicalItemID(y.ItemID), y.Qty, lineage.Harvest, pt.Name, "mine-hq")
		p.miningSkill += 0.5
	} else {
		p.sendf("You mine %s from %s.", y.ItemName, pt.Name)
		p.inventory[canonicalItemID(y.ItemID)] += y.Qty
		noteGain(p, canonicalItemID(y.ItemID), y.Qty, lineage.Harvest, pt.Name, "mine")
		p.miningSkill += 0.1
	}
	if p.miningSkill > gather.SkillCap {
		p.miningSkill = gather.SkillCap
	}
	p.sendf("  (Mining skill: %.1f)", p.miningSkill)
	// Crisis: gathering contributes to Ritual objective.
	if y.ItemID != "" {
		if err2 := gw.wcrisis.CompleteObjective(worldcrisis.ObjectiveRitual, 5, gameclock.Now()); err2 == nil {
			p.sendf("[Crisis] Gathering stabilizes the ley lines. (Ritual +5 LEY)")
		}
	}
	p.prompt()
}

func cmdStatus(p *player) {
	koStr := ""
	if p.homePoint.IsKO {
		koStr = "  ** KNOCKED OUT — type 'home' to return **\r\n"
	}
	needed := p.charXP.XPToNextLevel()
	xpStr := fmt.Sprintf("%d/%d", p.charXP.CurrentXP, needed)
	if p.charXP.Level >= xp.MaxLevel {
		xpStr = "MAX"
	}
	p.sendf("\r\n=== %s [%s] ===", p.name, p.jobID)
	if koStr != "" {
		p.send(koStr)
	}
	p.sendf("  Level:        %d  (%s XP)", p.charXP.Level, xpStr)
	p.sendf("  Zone:         %s", zoneName(p.zoneID))
	p.sendf("  HP:           %d / %d", p.hp, p.maxHP)
	p.sendf("  MP:           %d / %d", p.mp, p.maxMP)
	ws := skillchain.CanonicalWeaponSkills[p.wsSkill]
	wsAttrs := make([]string, len(ws.Attrs))
	for i, a := range ws.Attrs {
		wsAttrs[i] = a.String()
	}
	p.sendf("  TP:           %d / 300  (WS at 100 — %s [%s])", p.tp.Current, p.wsSkill, strings.Join(wsAttrs, ", "))
	p.sendf("  Mining skill: %.1f / %.0f", p.miningSkill, gather.SkillCap)
	p.sendf("  Fishing skill: %.1f / %.0f", p.fishingSkill, gather.SkillCap)
	if p.foodEffect != nil && p.foodEffect.IsActive(gameclock.Now()) {
		p.sendf("  Food buff:    %s (%s)", p.foodEffect.Food.Name, foodStatSummary(p.foodEffect.Food))
	}
	p.sendf("  Haste:        %d%%", hasteTotal(p))
	for _, line := range statSheet(p) {
		p.send("  " + line)
	}
	if p.statFX.IsParalyzed() {
		p.send("  ** PARALYZED **")
	}
	if p.statFX.IsSilenced() {
		p.send("  ** SILENCED **")
	}
	if p.statFX.IsBound() {
		p.send("  ** BOUND **")
	}
	if p.homePoint.HasHome() {
		p.sendf("  Home Point:   %s", zoneName(p.homePoint.Home.SceneID))
	} else {
		p.send("  Home Point:   not set (use 'sethome')")
	}
	if p.combat.TargetMobID != "" {
		p.sendf("  Target:       %s", p.combat.TargetMobID)
	}
	// Party
	if pid, ok := gw.playerParty[p.slot]; ok {
		if pt, ok := gw.parties[pid]; ok {
			chain := gw.xpChains[pid]
			p.sendf("  Party:        %d/%d members  (chain: %d, +%d%% XP)",
				pt.Size(), party.MaxPartySize, chain.Count, chain.Count*party.ChainBonusPerKill)
		}
	}
	if m, ok := gw.fieldManuals[p.zoneID]; ok && m != nil && m.Active(gameclock.Now()) {
		p.sendf("  Field Manual: %s (+%d%% XP active)", m.Name, m.BonusPct)
	}
	p.prompt()
}

func cmdWho(p *player) {
	p.sendf("\r\n=== Online Players (%d) ===", len(gw.players))
	for _, op := range gw.players {
		partyStr := ""
		if _, ok := gw.playerParty[op.slot]; ok {
			partyStr = " [P]"
		}
		koStr := ""
		if op.homePoint.IsKO {
			koStr = " [KO]"
		}
		// [Guest] tag (real, found-live gap, founder 2026-09-12: "missing [guest] tags in who
		// listing") -- an anonymous guest name is real, unaccountable, and duplicable (see
		// isGuest's own doc comment on this player struct field); a `who` listing that shows a
		// guest identically to a permanent, SSH-bound identity is exactly the kind of ambiguity
		// the impersonation-risk reasoning behind gating guest chat/economy already names.
		guestStr := ""
		if op.isGuest {
			guestStr = " [Guest]"
		}
		p.sendf("  Lv.%-3d %-16s  %s%s%s%s", op.charXP.Level, op.name, zoneName(op.zoneID), partyStr, koStr, guestStr)
	}
	p.prompt()
}

func cmdExamine(p *player, targetName string) {
	targetName = strings.ToLower(targetName)
	for _, op := range gw.players {
		if strings.ToLower(op.name) == targetName {
			if op.zoneID != p.zoneID {
				p.sendf("%s is not here.", op.name)
				p.prompt()
				return
			}
			jobName := op.jobID
			if jobName == "" {
				jobName = "None"
			}
			if op.charJob != nil && string(op.charJob.Sub) != "" {
				jobName += "/" + string(op.charJob.Sub)
			}
			factionFreq := op.fameStore.Rank(fame.Sandoria)
			factionBloc := op.fameStore.Rank(fame.Bastok)
			factionProc := op.fameStore.Rank(fame.Windurst)
			p.sendf("\r\n=== %s ===", op.name)
			p.sendf("  Level : %d", op.charXP.Level)
			p.sendf("  Job   : %s", jobName)
			p.sendf("  Zone  : %s", zoneName(op.zoneID))
			p.sendf("  Freq  : rank %d  |  Bloc: rank %d  |  Procure: rank %d",
				factionFreq, factionBloc, factionProc)
			if op.homePoint.IsKO {
				p.send("  Status: KO")
			}
			p.prompt()
			return
		}
	}
	p.sendf("No player named %q here.", targetName)
	p.prompt()
}

func cmdMogStore(p *player, itemID string, qty int) {
	if p.inventory[itemID] < qty {
		p.sendf("You don't have %d x %s in your inventory.", qty, itemName(itemID))
		p.prompt()
		return
	}
	mog := mogReg.Get(p.slot)
	if err := mog.Store(itemID, qty); err != nil {
		p.sendf("Mog House: %v", err)
		p.prompt()
		return
	}
	p.inventory[itemID] -= qty
	if p.inventory[itemID] == 0 {
		delete(p.inventory, itemID)
	}
	p.sendf("Stored %d x %s in your Mog House. (%d/%d used)",
		qty, itemName(itemID), mog.TotalItems(), moghouse.Capacity)
	p.prompt()
}

func cmdMogRetrieve(p *player, itemID string, qty int) {
	mog := mogReg.Get(p.slot)
	if err := mog.Retrieve(itemID, qty); err != nil {
		p.sendf("Mog House: %v", err)
		p.prompt()
		return
	}
	p.inventory[itemID] += qty
	p.sendf("Retrieved %d x %s from your Mog House.", qty, itemName(itemID))
	p.prompt()
}

func cmdMogList(p *player) {
	mog := mogReg.Get(p.slot)
	snap := mog.Snapshot()
	if len(snap) == 0 {
		p.sendf("\r\n=== Mog House (%d/%d) — Empty ===", mog.TotalItems(), moghouse.Capacity)
		p.prompt()
		return
	}
	p.sendf("\r\n=== Mog House (%d/%d) ===", mog.TotalItems(), moghouse.Capacity)
	for itemID, qty := range snap {
		p.sendf("  %-6d  %s", qty, itemName(itemID))
	}
	p.prompt()
}

func cmdFactionWar(p *player) {
	wars := warEngine.AllWars()
	if len(wars) == 0 {
		p.send("\r\n=== TRAPX Faction Wars ===\r\n  No active conflicts.")
		p.prompt()
		return
	}
	p.send("\r\n=== TRAPX Active Faction Wars ===")
	for _, w := range wars {
		remaining := w.EndsAt.Sub(gameclock.Now().UTC())
		if remaining < 0 {
			remaining = 0
		}
		p.sendf("  [%s]  %s  — expires in %s", w.ID, w.DistrictID,
			remaining.Round(time.Minute).String())
		for faction, count := range w.FOsHeld {
			p.sendf("    %-24s  FOs held: %d", faction, count)
		}
	}
	p.prompt()
}

// syncChatSession updates the chat router with the player's current position/zone/guild.
func syncChatSession(p *player) {
	gw.chatRouter.Register(p.slot, chat.Session{
		Name:    p.name,
		SceneID: p.zoneID,
		GuildID: p.guildID,
		Pos:     chat.Pos{X: p.pos.X, Y: p.pos.Y, Z: float64(p.zoneID) * 1000},
	})
}

// deliverChat routes a chat message and writes to each recipient.
func deliverChat(fromSlot string, channel int, target, msg string) {
	// Relay to IDUNA's chat_messages table (2026-08-02, REDGARDEN_GUI_NORTHSTAR.md's in-match
	// MUD chat, founder: "can we start adding affordances to the fork to surface the features
	// of the MUD?") so REDGARDEN's Battlegrounds GUI client can see it. Once per chat event, not
	// once per recipient -- this loop below fires once per delivery (one per in-range/guild
	// player), and posting inside it would relay N duplicate copies of the same line. tell
	// (private) is deliberately not relayed -- a DM isn't meant for a wider audience. Fire in a
	// goroutine and ignore errors on purpose: chat relay to a different game's client is a real,
	// but non-essential, feature -- it must never be able to delay or break a telnet player's
	// own in-MUD chat, which is why this doesn't happen inline before the delivery loop below.
	if relayChannel, ok := map[int]string{chat.ChatSay: "say", chat.ChatYell: "yell", chat.ChatGuild: "guild"}[channel]; ok {
		senderName := gw.players[fromSlot].name
		go func() {
			_ = gw.iduna.PostChatMessage(relayChannel, senderName, msg)
		}()
	}

	deliveries := gw.chatRouter.Deliver(fromSlot, channel, target, msg, 50.0)
	for _, d := range deliveries {
		ch, _, body, ok := chat.ParseChatPacket(d.Packet)
		if !ok {
			continue
		}
		op, found := gw.players[d.To]
		if !found {
			continue
		}
		// Expand auto-translate tokens in the recipient's preferred language.
		body = autotranslate.ExpandLine(body, op.chatLang)
		prefix := ""
		switch ch {
		case chat.ChatSay:
			prefix = fmt.Sprintf("[Say] %s: ", gw.players[fromSlot].name)
		case chat.ChatTell:
			prefix = fmt.Sprintf("[Tell → %s]: ", gw.players[fromSlot].name)
		case chat.ChatYell:
			prefix = fmt.Sprintf("[Yell] %s: ", gw.players[fromSlot].name)
		case chat.ChatGuild:
			prefix = fmt.Sprintf("[LS] %s: ", gw.players[fromSlot].name)
		}
		op.sendf("\r\n%s%s", prefix, body)
		op.prompt()
	}
}

func cmdSay(p *player, msg string) {
	if msg == "" {
		p.send("Say what?")
		p.prompt()
		return
	}
	syncChatSession(p)
	// Pass raw message; deliverChat expands auto-translate tokens per-recipient lang.
	deliverChat(p.slot, chat.ChatSay, "", msg)
	p.prompt()
}

func cmdSetLang(p *player, args string) {
	lang, ok := autotranslate.ParseLang(strings.TrimSpace(args))
	if !ok {
		p.sendf("Usage: setlang en|jp|both  (current: %s)", autotranslate.LangName(p.chatLang))
		p.prompt()
		return
	}
	p.chatLang = lang
	p.sendf("Chat language set to: %s", autotranslate.LangName(lang))
	p.prompt()
}

func cmdAutoTranslate(p *player, query string) {
	query = strings.TrimSpace(query)
	if query == "" {
		// List categories.
		p.send("=== Auto-Translate Phrase Menu ===")
		for _, cat := range autotranslate.Categories() {
			phrases := autotranslate.ByCategory(cat)
			p.sendf("  %-14s  %d phrases", cat, len(phrases))
		}
		p.send("Usage: at <alias|id>   — preview phrase")
		p.send("       at list <category> — show all phrases in category")
		p.send("In chat: type [alias] or [id] to embed phrase")
		p.prompt()
		return
	}
	if strings.HasPrefix(query, "list ") {
		cat := strings.TrimPrefix(query, "list ")
		phrases := autotranslate.ByCategory(cat)
		if len(phrases) == 0 {
			p.sendf("No phrases in category %q.", cat)
			p.prompt()
			return
		}
		p.sendf("=== %s ===", cat)
		for _, ph := range phrases {
			p.sendf("  [%s] / [%d]  %s / %s", ph.Alias, ph.ID, ph.EN, ph.JP)
		}
		p.prompt()
		return
	}
	ph := autotranslate.Lookup(query)
	if ph == nil {
		p.sendf("No phrase found for %q. Try: at list <category>", query)
		p.prompt()
		return
	}
	p.sendf("%s  %s", ph.Render(autotranslate.EN), ph.Render(autotranslate.JP))
	p.prompt()
}

func cmdTell(p *player, target, msg string) {
	syncChatSession(p)
	deliverChat(p.slot, chat.ChatTell, target, msg)
	p.prompt()
}

func cmdYell(p *player, msg string) {
	if msg == "" {
		p.send("Yell what?")
		p.prompt()
		return
	}
	syncChatSession(p)
	deliverChat(p.slot, chat.ChatYell, "", msg)
	p.prompt()
}

// cmdGlobalChat -- cross-game global chat (founder real-time, 2026-10-16: "a global chat in GFD mud
// so that everyone in there can talk to everyone in shankpit via that gfd phone app"). Shown to every
// MUD player right here, and posted to IDUNA's chat bus (channel "shankpit", source "mud") where
// every SHANKPIT client's GFD phone app picks it up. Replies come back via globalChatPoller.
func cmdGlobalChat(p *player, msg string) {
	if msg == "" {
		p.send("Global chat what?")
		p.prompt()
		return
	}
	name := p.name
	broadcastAll(fmt.Sprintf("[Global] %s: %s", name, msg))
	go func() { _ = gw.iduna.PostChatMessageAs("shankpit", name, "mud", msg) }()
}

// globalChatPoller relays SHANKPIT-origin global chat (channel "shankpit", any source but this MUD's
// own, already echoed locally) to every connected MUD player. First tick only records the high-water
// mark so a restart doesn't replay history.
func globalChatPoller() {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	last := int64(-1)
	for range ticker.C {
		msgs, err := gw.iduna.GetChatMessages(max(last, 0), 50)
		if err != nil {
			continue
		}
		first := last < 0
		for _, m := range msgs {
			if m.ID > last {
				last = m.ID
			}
			if first || m.Channel != "shankpit" || m.SenderSource == "mud" {
				continue
			}
			gw.mu.Lock()
			broadcastAll(fmt.Sprintf("[SHANKPIT] %s: %s", m.SenderName, m.Body))
			gw.mu.Unlock()
		}
		if first && last < 0 {
			last = 0
		}
	}
}

func cmdGuildChat(p *player, msg string) {
	if msg == "" {
		p.send("Guild chat what?")
		p.prompt()
		return
	}
	if p.guildID == "" {
		p.send("You are not in a linkshell.")
		p.prompt()
		return
	}
	if !gw.guildReg.CanChat(p.guildID, p.slot) {
		p.send("Your linkshell feather has been revoked.")
		p.prompt()
		return
	}
	syncChatSession(p)
	deliverChat(p.slot, chat.ChatGuild, "", msg)
	p.prompt()
}

func cmdLSCreate(p *player, name, tag string) {
	if p.guildID != "" {
		p.sendf("You are already in linkshell [%s]. Leave first.", p.guildID)
		p.prompt()
		return
	}
	guildID := strings.ToLower(strings.ReplaceAll(name, " ", "-")) + "-" + p.slot[:4]
	_, _, err := gw.guildReg.CreateGuild(guildID, name, tag, p.slot)
	if err != nil {
		p.sendf("Failed to create linkshell: %v", err)
		p.prompt()
		return
	}
	p.guildID = guildID
	syncChatSession(p)
	p.sendf("Linkshell [%s] <%s> founded. You hold the Feather Sack.", name, tag)
	p.prompt()
}

func cmdLSInvite(p *player, targetName string) {
	if p.guildID == "" {
		p.send("You are not in a linkshell.")
		p.prompt()
		return
	}
	var target *player
	for _, op := range gw.players {
		if strings.EqualFold(op.name, targetName) {
			target = op
			break
		}
	}
	if target == nil {
		p.sendf("No player named %q online.", targetName)
		p.prompt()
		return
	}
	if target.guildID != "" {
		p.sendf("%s is already in a linkshell.", target.name)
		p.prompt()
		return
	}
	_, err := gw.guildReg.ForgeFeather(p.guildID, p.slot, target.slot)
	if err != nil {
		p.sendf("Cannot invite: %v", err)
		p.prompt()
		return
	}
	target.guildID = p.guildID
	syncChatSession(target)
	target.sendf("[Linkshell] %s has invited you to join. You now hold a Feather.", p.name)
	p.sendf("[Linkshell] %s has joined.", target.name)
	p.prompt()
}

func cmdLSLeave(p *player) {
	if p.guildID == "" {
		p.send("You are not in a linkshell.")
		p.prompt()
		return
	}
	g, err := gw.guildReg.GetGuild(p.guildID)
	if err != nil {
		p.send("Linkshell not found.")
		p.guildID = ""
		p.prompt()
		return
	}
	// Find and revoke own item via leader/self — simplest: clear membership directly.
	// The guild Registry does not expose a self-leave API; use RevokeItem as leader, or
	// just drop the player from the guild's internal map via a dedicated approach.
	// Since RevokeItem requires an Officer+ issuer who is NOT the target, a player leaving
	// voluntarily needs a special path. We implement leave by finding an officer/leader to
	// auto-revoke, falling back to just clearing our local state if we're the last member.
	members := g.Members()
	var issuerSlot string
	for _, m := range members {
		if m.CharacterID != p.slot && m.Role >= 2 { // RoleOfficer=2, RoleLeader=3
			issuerSlot = m.CharacterID
			break
		}
	}
	lsName := g.Name
	if issuerSlot != "" {
		// Find our feather item ID
		for _, m := range members {
			if m.CharacterID == p.slot {
				_ = gw.guildReg.RevokeItem(p.guildID, issuerSlot, m.FeatherID)
				break
			}
		}
	}
	// Regardless, clear local guildID.
	p.guildID = ""
	syncChatSession(p)
	p.sendf("You have left linkshell [%s].", lsName)
	p.prompt()
}

func cmdLSInfo(p *player) {
	if p.guildID == "" {
		p.send("You are not in a linkshell.")
		p.prompt()
		return
	}
	g, err := gw.guildReg.GetGuild(p.guildID)
	if err != nil {
		p.send("Linkshell not found.")
		p.prompt()
		return
	}
	p.sendf("\r\n=== Linkshell [%s] <%s> ===", g.Name, g.Tag)
	members := g.Members()
	roleLabel := []string{"", "Member", "Officer", "Leader"}
	for _, m := range members {
		online := ""
		if _, ok := gw.players[m.CharacterID]; ok {
			online = " (online)"
		}
		label := "Member"
		if int(m.Role) < len(roleLabel) {
			label = roleLabel[m.Role]
		}
		p.sendf("  %s — %s%s", m.CharacterID, label, online)
	}
	p.prompt()
}

func cmdLSKick(p *player, targetName string) {
	if p.guildID == "" {
		p.send("You are not in a linkshell.")
		p.prompt()
		return
	}
	g, err := gw.guildReg.GetGuild(p.guildID)
	if err != nil {
		p.send("Linkshell not found.")
		p.prompt()
		return
	}
	// Find the target member by name (slot = name for MUD players).
	var targetFeatherID string
	for _, m := range g.Members() {
		if m.CharacterID == targetName {
			targetFeatherID = m.FeatherID
			break
		}
	}
	if targetFeatherID == "" {
		p.sendf("%s is not in your linkshell.", targetName)
		p.prompt()
		return
	}
	if err := gw.guildReg.RevokeItem(p.guildID, p.slot, targetFeatherID); err != nil {
		p.sendf("Cannot kick %s: %v", targetName, err)
		p.prompt()
		return
	}
	// Notify target if online and clear their guild.
	if target, ok := gw.players[targetName]; ok {
		target.guildID = ""
		syncChatSession(target)
		target.sendf("[Linkshell] You have been removed from [%s].", g.Name)
	}
	lsAnnounce(p.guildID, fmt.Sprintf("[Linkshell] %s has been removed from the linkshell.", targetName))
	p.prompt()
}

func cmdLSPromote(p *player, targetName string) {
	if p.guildID == "" {
		p.send("You are not in a linkshell.")
		p.prompt()
		return
	}
	g, err := gw.guildReg.GetGuild(p.guildID)
	if err != nil {
		p.send("Linkshell not found.")
		p.prompt()
		return
	}
	if _, err := gw.guildReg.ForgeFeatherSack(p.guildID, p.slot, targetName); err != nil {
		p.sendf("Cannot promote %s: %v", targetName, err)
		p.prompt()
		return
	}
	lsAnnounce(p.guildID, fmt.Sprintf("[Linkshell] %s has been promoted to Officer in [%s].", targetName, g.Name))
	p.prompt()
}

// lsAnnounce sends a message to all online members of a guild.
func lsAnnounce(guildID, msg string) {
	for _, p := range gw.players {
		if p.guildID == guildID {
			p.send(msg)
		}
	}
}

// itemIL maps known equippable item IDs to their item level.
var itemIL = map[string]int{
	"bronze-sword":  1,
	"iron-sword":    10,
	"bronze-shield": 1,
	"iron-shield":   10,
	"leather-helm":  5,
	"leather-body":  5,
	"leather-legs":  5,
	"leather-feet":  5,
	"leather-hands": 5,
	"bone-earring":  3,
	"iron-earring":  8,
	"cotton-cape":   4,
	"leather-belt":  4,
	"bronze-ring":   2,
}

func cmdEquip(p *player, slotName, itemID string) {
	// Validate slot.
	validSlot := false
	for _, s := range gear.AllSlots {
		if s == slotName {
			validSlot = true
			break
		}
	}
	if !validSlot {
		p.sendf("Unknown slot %q. Valid slots: %s", slotName, strings.Join(gear.AllSlots, ", "))
		p.prompt()
		return
	}
	// Must have item in inventory.
	if p.inventory[itemID] <= 0 {
		p.sendf("You don't have %s in your inventory.", itemDisplayName[itemID])
		p.prompt()
		return
	}

	// Job/level restriction enforcement via itemdef.Registry.
	// If the registry has no entry for this item, restrictions are skipped (legacy items).
	il := 1
	defID := 0
	if def, ok := itemdefReg.ByName(itemID); ok {
		if err := p.equip.CanEquip(slotName, def, p.jobID, p.charXP.Level); err != nil {
			p.sendf("Cannot equip %s: %v", itemID, err)
			p.prompt()
			return
		}
		if def.Stats != nil {
			if v, ok2 := def.Stats["item_level"]; ok2 {
				il = v
			}
		}
		defID = def.ID
	} else if v, ok2 := itemIL[itemID]; ok2 {
		il = v
	}

	// Snapshot stats before to compute delta.
	statsBefore := p.equip.ComputeStats(itemdefReg)

	// Move old item back to inventory if slot occupied.
	if old, err := p.equip.Unequip(slotName); err == nil {
		p.inventory[old.ItemID]++
	}
	_ = p.equip.Equip(slotName, gear.ItemEntry{ItemID: itemID, IL: il, DefID: defID})
	persistEquipSlot(p, slotName, itemID) // real production data-loss fix: "gear needs to persist"
	p.inventory[itemID]--
	if p.inventory[itemID] == 0 {
		delete(p.inventory, itemID)
	}
	persistInventory(p) // with the slot above, so the bag never disagrees with what is worn

	dispName := itemID
	if dn, ok := itemDisplayName[itemID]; ok {
		dispName = dn
	}
	applyJobStats(p) // gear hp/mp bonuses
	p.sendf("Equipped %s in %s slot.", dispName, slotName)
	if eIL, err := p.equip.EffectiveIL(); err == nil {
		p.sendf("  Effective IL: %d", eIL)
	}

	// Stat delta broadcast: show stats that changed.
	statsAfter := p.equip.ComputeStats(itemdefReg)
	changed := statDelta(statsBefore, statsAfter)
	if len(changed) > 0 {
		p.send("  Stat changes:")
		for _, s := range changed {
			p.send("    " + s)
		}
	}
	p.prompt()
}

// statDelta returns human-readable delta lines for stats that changed.
func statDelta(before, after map[string]int) []string {
	seen := make(map[string]bool)
	for k := range before {
		seen[k] = true
	}
	for k := range after {
		seen[k] = true
	}
	var lines []string
	for stat := range seen {
		b := before[stat]
		a := after[stat]
		if a == b {
			continue
		}
		delta := a - b
		sign := "+"
		if delta < 0 {
			sign = ""
		}
		lines = append(lines, fmt.Sprintf("%s: %d → %d (%s%d)", stat, b, a, sign, delta))
	}
	sort.Strings(lines)
	return lines
}

func cmdUnequip(p *player, slotName string) {
	item, err := p.equip.Unequip(slotName)
	if err != nil {
		p.sendf("Cannot unequip %s: %v", slotName, err)
		p.prompt()
		return
	}
	persistEquipSlot(p, slotName, "") // real production data-loss fix: "gear needs to persist"
	p.inventory[item.ItemID]++
	persistInventory(p)
	dispName := item.ItemID
	if dn, ok := itemDisplayName[item.ItemID]; ok {
		dispName = dn
	}
	applyJobStats(p)
	p.sendf("Unequipped %s from %s.", dispName, slotName)
	p.prompt()
}

// cmdWearDisguise equips a disguise item from the player's inventory.
// Sets p.disguise.Faction if the item has a disguise_faction in the registry.
func cmdWearDisguise(p *player, itemName string) {
	def, ok := itemdefReg.ByName(itemName)
	if !ok {
		p.sendf("Unknown item: %s", itemName)
		p.prompt()
		return
	}
	if !def.IsDisguise() {
		p.sendf("%s is not a disguise item.", def.Name)
		p.prompt()
		return
	}
	// Check inventory (by item name key as well as ID string).
	inInv := p.inventory[def.Name] > 0
	if !inInv {
		// also check by numeric id string as fallback
		for k, qty := range p.inventory {
			if qty > 0 && strings.EqualFold(k, def.Name) {
				inInv = true
				break
			}
		}
	}
	if !inInv {
		p.sendf("You don't have %s in your inventory.", def.Name)
		p.prompt()
		return
	}
	oldFaction := p.disguise.Faction
	p.disguise.Faction = npcattention.Faction(def.DisguiseFaction)
	if oldFaction != "" && oldFaction != p.disguise.Faction {
		p.sendf("You remove your %s disguise.", oldFaction)
	}
	p.sendf("You put on the %s. You now appear as: %s.", def.Name, def.DisguiseFaction)
	p.prompt()
}

// cmdRemoveDisguise strips the current disguise, reverting to no identity.
func cmdRemoveDisguise(p *player) {
	if p.disguise.Faction == "" {
		p.send("You are not wearing a disguise.")
		p.prompt()
		return
	}
	p.sendf("You remove your %s disguise.", p.disguise.Faction)
	p.disguise.Faction = ""
	p.prompt()
}

func cmdGear(p *player) {
	p.sendf("\r\n=== Equipment ===")
	for _, slotName := range gear.AllSlots {
		item, err := p.equip.ItemAt(slotName)
		if err != nil {
			p.sendf("  %-10s: (empty)", slotName)
			continue
		}
		dispName := item.ItemID
		if dn, ok := itemDisplayName[item.ItemID]; ok {
			dispName = dn
		}
		p.sendf("  %-10s: %s (IL %d)", slotName, dispName, item.IL)
	}
	if eIL, err := p.equip.EffectiveIL(); err == nil {
		p.sendf("  Effective IL: %d", eIL)
	}
	// Stat totals from registry.
	stats := p.equip.ComputeStats(itemdefReg)
	if len(stats) > 0 {
		p.send("  Stat totals:")
		statKeys := make([]string, 0, len(stats))
		for k := range stats {
			statKeys = append(statKeys, k)
		}
		sort.Strings(statKeys)
		for _, k := range statKeys {
			p.sendf("    %s: %+d", k, stats[k])
		}
	}
	p.prompt()
}

func cmdMap(p *player) {
	p.sendf("\r\n=== World Map  (explored: %d/%d zones) ===",
		p.atlas.Count(), len(gw.zoneMgr.ZoneIDs()))
	zones := gw.zoneMgr.ZoneIDs()
	for _, id := range zones {
		z, _ := gw.zoneMgr.Get(id)
		if z == nil {
			continue
		}
		count := gw.zoneMgr.PlayersInCount(id)
		mobCount := len(gw.mobRegs[id].All())
		marker := "  "
		if id == p.zoneID {
			marker = "->"
		}
		explored := " "
		if p.atlas.Has(id) {
			explored = "✓"
		}
		manualStr := ""
		if m, ok := gw.fieldManuals[id]; ok && m != nil && m.Active(gameclock.Now()) {
			manualStr = fmt.Sprintf(" [+%d%%XP]", m.BonusPct)
		}
		p.sendf("%s %s [%d] %-12s  %d mob(s)  %d player(s)%s", marker, explored, id, z.Name, mobCount, count, manualStr)
		if ex, ok := exits[id]; ok {
			for dir, dest := range ex {
				dz, _ := gw.zoneMgr.Get(dest)
				if dz == nil { // an exit to a zone that is not registered (seen live: it crashed the whole server)
					p.sendf("       %s → [%d]", dir, dest)
					continue
				}
				p.sendf("       %s → %s", dir, dz.Name)
			}
		}
	}
	p.sendf("\r\n  Type 'explore' for your personal discovery map.")
	p.prompt()
}

func cmdMobs(p *player) {
	reg := gw.mobRegs[p.zoneID]
	ids := reg.All()
	if len(ids) == 0 {
		p.send("No mobs in this zone.")
		p.prompt()
		return
	}
	p.sendf("\r\n=== Mobs in %s ===", zoneName(p.zoneID))
	for _, id := range ids {
		m, _ := reg.Get(id)
		p.sendf("  %-22s  kind=%-8s  hp=%d/%d  state=%s  XP=%d",
			id, m.Label(), m.HP, m.MaxHP, m.State, mobXP(m.MaxHP*xpPerHP))
	}
	p.prompt()
}

func cmdMinePoints(p *player) {
	pts := gw.minePoints[p.zoneID]
	if len(pts) == 0 {
		p.send("No mining points in this zone.")
		p.prompt()
		return
	}
	p.sendf("\r\n=== Mining Points in %s ===", zoneName(p.zoneID))
	for _, pt := range pts {
		dep := ""
		if pt.Depleted() {
			dep = "  [DEPLETED]"
		}
		p.sendf("  %-20s  diff=%.0f  remaining=%d/%d%s",
			pt.Name, pt.Difficulty, pt.Remaining(), pt.MaxAttempts, dep)
		p.sendf("    Success: %.0f%%  HQ: %.0f%%  (your skill: %.1f)",
			pt.SuccessChance(p.miningSkill), pt.HQChance(p.miningSkill), p.miningSkill)
	}
	p.prompt()
}

func cmdFish(p *player) { cmdFishAt(p, gameclock.Now()) } // fishing.go: the cast, the bite, the skill-up chance

func cmdFishPoints(p *player) {
	pts := gw.fishPts[p.zoneID]
	if len(pts) == 0 {
		p.send("No fishing spots in this zone.")
		p.prompt()
		return
	}
	skill := gather.FishSkill{Level: p.fishingSkill}
	p.sendf("\r\n=== Fishing Spots in %s ===", zoneName(p.zoneID))
	for _, pt := range pts {
		dep := ""
		if pt.Depleted() {
			dep = "  [EMPTY]"
		}
		p.sendf("  %-22s  diff=%.0f  remaining=%d/%d%s",
			pt.Name, pt.Difficulty, pt.Remaining(), pt.MaxAttempts, dep)
		p.sendf("    Success: %.0f%%  Trophy: %.0f%%  (your skill: %.1f)",
			pt.SuccessChance(skill), pt.SuccessChance(gather.FishSkill{Level: p.fishingSkill + gather.HQThreshold}), p.fishingSkill)
	}
	p.prompt()
}

// cmdUseItem is Phase 0 of docs2/ITEM_BUILDER_NORTHSTAR.md: a real "use item" command didn't
// exist at all before this -- every consumable in data/items.json (Potion, Hi-Potion, etc.) was
// a real, inert data row with no way for a player to even attempt to use one. It validates
// ownership and category, then dispatches to a real effect where one exists.
// Distinct from the existing "eat" command, which is food.Registry's own separate system.
//
// Real effects added 2026-09-12 (founder-reported live bug: "the mud items arent implemented
// like echo drops and hi potion"). Phase 1's mod-hook mechanism (docs2/ITEM_BUILDER_NORTHSTAR.md)
// still doesn't exist, so these are real, hardcoded, one-off effects -- the same shape
// cmdRemoveDebuffs/cmdEat/food.Registry already use elsewhere in this file, not a new pattern --
// rather than the data-driven "on_use_mod" dispatch that doc scopes as real future work once
// more than a handful of items need behavior. Echo Drop and Antidote live in the flat string-ID
// economy (p.inventory), not itemdefReg/items.json at all, so they're handled by ID before the
// itemdefReg lookup below; Echo Drop specifically was already fully implemented (cmdRemoveDebuffs)
// but only reachable via the separate `removedebuffs`/`erase` command, never via `use` -- the
// real, literal reason it looked "not implemented" despite already working.
func cmdUseItem(p *player, itemID string) {
	if p.inventory[itemID] <= 0 {
		p.sendf("You don't have %s.", itemDisplayNameOr(itemID))
		p.prompt()
		return
	}

	if useItemKit(p, itemID) {
		return
	}
	if _, _, isFood := resolveFood(p, itemID); isFood {
		cmdEat(p, itemID)
		return
	}
	switch itemID {
	case "echo-drop":
		cmdRemoveDebuffs(p)
		return
	case "antidote":
		cmdCurePoison(p)
		return
	}

	def, ok := itemdefReg.ByName(itemID)
	if !ok {
		p.sendf("%s can't be used.", itemDisplayNameOr(itemID))
		p.prompt()
		return
	}
	if def.Category != itemdef.CatConsumable {
		p.sendf("%s isn't something you use directly (category: %s).", def.Name, def.Category)
		p.prompt()
		return
	}

	// FFXI-canonical flat restore amounts -- the other named half of the same reported bug
	// (Hi-Potion). Potion/Ether aren't sold anywhere today (checked: no vendor catalog entry
	// exists for either), but items.json already carries them as real consumables, so they get
	// the same real fix rather than being left in the same broken state for whenever they
	// become obtainable.
	switch def.Name {
	case "Potion":
		useRestoreHP(p, itemID, def.Name, 60)
		return
	case "Hi-Potion":
		useRestoreHP(p, itemID, def.Name, 100)
		return
	case "Ether":
		useRestoreMP(p, itemID, def.Name, 30)
		return
	case "Scrap Bandage": // SHANKPIT Archipelago (docs/ARCHIPELAGO_ITEMS.md)
		useRestoreHP(p, itemID, def.Name, 40)
		return
	}

	p.sendf("You go to use %s, but nothing happens yet -- its effect isn't wired up.", def.Name)
	p.prompt()
}

// cmdCurePoison is Antidote's real effect: FFXI's own Antidote cures Poison specifically --
// narrower than Echo Drop's full debuff wipe (cmdRemoveDebuffs). Consumed on use regardless of
// whether the player was actually poisoned, matching cmdRemoveDebuffs' own real convention (and
// FFXI's own real item behavior) rather than refunding a "wasted" use.
func cmdCurePoison(p *player) {
	if p.inventory["antidote"] <= 0 {
		p.send("You need an Antidote to cure Poison.")
		p.prompt()
		return
	}
	p.inventory["antidote"]--
	if p.statFX.Has(status.Poison) {
		p.statFX.Remove(status.Poison)
		p.send("Antidote used. Poison cured.")
	} else {
		p.send("Antidote used. You weren't poisoned.")
	}
	p.prompt()
}

// useRestoreHP is the real, hardcoded effect for HP-restoring consumables (Potion, Hi-Potion).
// Clamped to maxHP, same shape as the Chakra ability's own self-heal just above in this file.
// Consumes one of itemID regardless of whether the player was already at full HP, matching real
// FFXI item-use behavior (and cmdCurePoison/cmdRemoveDebuffs' own convention here).
func useRestoreHP(p *player, itemID, displayName string, amount int) {
	p.inventory[itemID]--
	healed := amount
	if p.hp+healed > p.maxHP {
		healed = p.maxHP - p.hp
	}
	p.hp += healed
	p.sendf("You use %s. +%d HP. (HP: %d/%d)", displayName, healed, p.hp, p.maxHP)
	p.prompt()
}

// useRestoreMP mirrors useRestoreHP for MP-restoring consumables (Ether).
func useRestoreMP(p *player, itemID, displayName string, amount int) {
	p.inventory[itemID]--
	restored := amount
	if p.mp+restored > p.maxMP {
		restored = p.maxMP - p.mp
	}
	p.mp += restored
	p.sendf("You use %s. +%d MP. (MP: %d/%d)", displayName, restored, p.mp, p.maxMP)
	p.prompt()
}

// itemDisplayNameOr returns the real display name if one is registered, the raw item ID
// otherwise -- the same fallback cmdEquip's own error messages already rely on.
func itemDisplayNameOr(itemID string) string {
	if dn, ok := itemDisplayName[itemID]; ok {
		return dn
	}
	return itemID
}

// weaponDelayFor is the real fix for a found-live bug: TP gain used to always call
// combatTp.AddTP with the hardcoded combatTp.Delay1HSword constant, regardless of what weapon
// (or nothing at all) a player actually had equipped -- every real weapon type gave 1H-sword TP
// gain. Now reads the player's own real equipped main-hand weapon's ItemDef.Delay (the new
// field this exact bug motivated adding). Real, honest fallbacks, in order: bare hands (nothing
// in the main slot) -> combatTp.DelayHtH; a weapon equipped but its own ItemDef.Delay is still
// the real, honest "not backfilled yet" zero value, or the weapon has no itemdef entry at all
// (a real, pre-existing legacy-item gap) -> combatTp.Delay1HSword, the same value every player
// got before this fix, so nothing gets SLOWER for gear that hasn't been backfilled with a real
// delay yet.
func weaponDelayFor(p *player) int {
	entry, err := p.equip.ItemAt(gear.SlotMainHand)
	if err != nil || entry == nil {
		return combatTp.DelayHtH
	}
	def, ok := itemdefReg.ByID(entry.DefID)
	if !ok || def.Delay == 0 {
		return combatTp.Delay1HSword
	}
	return def.Delay
}

func cmdFoodBuff(p *player) {
	now := gameclock.Now()
	if p.foodEffect == nil || !p.foodEffect.IsActive(now) {
		p.send("You have no active food buff.")
		p.prompt()
		return
	}
	f := p.foodEffect.Food
	p.sendf("Food buff: %s — %s (%.0fs remaining)",
		f.Name, foodStatSummary(f), p.foodEffect.Remaining(now).Seconds())
	p.prompt()
}

func foodStatSummary(f food.Food) string {
	parts := []string{}
	if f.STRBonus != 0 {
		parts = append(parts, fmt.Sprintf("STR+%d", f.STRBonus))
	}
	if f.DEXBonus != 0 {
		parts = append(parts, fmt.Sprintf("DEX+%d", f.DEXBonus))
	}
	if f.VITBonus != 0 {
		parts = append(parts, fmt.Sprintf("VIT+%d", f.VITBonus))
	}
	if f.INTBonus != 0 {
		parts = append(parts, fmt.Sprintf("INT+%d", f.INTBonus))
	}
	if f.MNDBonus != 0 {
		parts = append(parts, fmt.Sprintf("MND+%d", f.MNDBonus))
	}
	if f.AGIBonus != 0 {
		parts = append(parts, fmt.Sprintf("AGI+%d", f.AGIBonus))
	}
	if f.CHRBonus != 0 {
		parts = append(parts, fmt.Sprintf("CHR+%d", f.CHRBonus))
	}
	if f.HPBonus != 0 {
		parts = append(parts, fmt.Sprintf("HP+%d", f.HPBonus))
	}
	if f.MPBonus != 0 {
		parts = append(parts, fmt.Sprintf("MP+%d", f.MPBonus))
	}
	if len(parts) == 0 {
		return "no stat bonus"
	}
	return strings.Join(parts, " ")
}

func formatDuration(d time.Duration) string {
	m := int(d.Minutes())
	s := int(d.Seconds()) % 60
	if m > 0 && s > 0 {
		return fmt.Sprintf("%dm%ds", m, s)
	}
	if m > 0 {
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%ds", s)
}

// zoneNPC returns the first NPC in the player's current zone that has a vendor catalog.
func zoneVendorNPC(zoneID int) *npcDef {
	for i := range npcs {
		if npcs[i].ZoneID == zoneID {
			if _, ok := npcVendorCatalog[npcs[i].ID]; ok {
				return &npcs[i]
			}
		}
	}
	return nil
}

// shopPriceMult returns the enforcement price multiplier for the given zone (S125-04).
func shopPriceMult(zoneID int) float64 {
	if distID, ok := zoneDistrictID[zoneID]; ok {
		return enforceReg.DistrictPressure(distID)
	}
	return 1.0
}

// scaledPrice applies the district pressure multiplier to a base vendor price.
func scaledPrice(basePrice int, mult float64) int {
	return int(float64(basePrice) * mult)
}

func cmdShopList(p *player) {
	npc := zoneVendorNPC(p.zoneID)
	if npc == nil {
		p.send("There is no vendor here.")
		p.prompt()
		return
	}
	items := npcVendorCatalog[npc.ID]
	mult := shopPriceMult(p.zoneID)
	p.sendf("\r\n=== %s's Shop ===", npc.Name)
	if mult > 1.0 {
		p.sendf("  [District pressure: %.0f%% surcharge]", (mult-1.0)*100)
	}
	for _, vi := range items {
		price := scaledPrice(vi.Price, mult)
		p.sendf("  %-22s  %4d flow  (shop buy %s)", itemName(vi.ID), price, vi.ID)
	}
	p.sendf("  Sell items back at 50%% price: shop sell <item-id>")
	p.prompt()
}

func cmdShopBuy(p *player, itemID string) {
	npc := zoneVendorNPC(p.zoneID)
	if npc == nil {
		p.send("There is no vendor here.")
		p.prompt()
		return
	}
	var entry *VendorItem
	for i := range npcVendorCatalog[npc.ID] {
		if npcVendorCatalog[npc.ID][i].ID == itemID {
			entry = &npcVendorCatalog[npc.ID][i]
			break
		}
	}
	if entry == nil {
		p.sendf("%s doesn't carry %q.", npc.Name, itemID)
		p.prompt()
		return
	}
	price := scaledPrice(entry.Price, shopPriceMult(p.zoneID))
	if p.flow < price {
		p.sendf("You need %d flow but only have %d.", price, p.flow)
		p.prompt()
		return
	}
	p.flow -= price
	p.inventory[itemID]++
	noteGain(p, itemID, 1, lineage.Vendor, npc.Name, "shop")
	p.sendf("You buy %s for %d flow. (Flow remaining: %d)", itemName(itemID), price, p.flow)
	p.prompt()
}

func cmdShopSell(p *player, itemID string) {
	npc := zoneVendorNPC(p.zoneID)
	if npc == nil {
		p.send("There is no vendor here.")
		p.prompt()
		return
	}
	// Find the item in the zone's catalog to get the NPC buy price.
	var refPrice int
	for _, vi := range npcVendorCatalog[npc.ID] {
		if vi.ID == itemID {
			refPrice = vi.Price
			break
		}
	}
	if refPrice == 0 {
		// Not in vendor catalog — sell at a flat salvage rate based on AH data (not supported).
		// For items not in catalog, reject.
		p.sendf("%s doesn't want to buy %q.", npc.Name, itemID)
		p.prompt()
		return
	}
	if p.inventory[itemID] < 1 {
		p.sendf("You don't have any %s.", itemName(itemID))
		p.prompt()
		return
	}
	sellPrice := refPrice / 2
	if sellPrice < 1 {
		sellPrice = 1
	}
	p.inventory[itemID]--
	noteSpend(p, map[string]int{itemID: 1}, "sold:"+npc.Name)
	p.flow += sellPrice
	p.sendf("You sell %s to %s for %d flow. (Flow: %d)", itemName(itemID), npc.Name, sellPrice, p.flow)
	p.prompt()
}

// cmdHatShopList — real, live catalog fetch from IDUNA's own real hat-store API (kanban
// WTHS-012010). No local caching -- a real, small catalog (6 hats as of this writing), fetched
// fresh every time, same real "no caching, small enough not to matter yet" scope the AH's own
// browse commands already accept.
func cmdHatShopList(p *player) {
	hats, err := gw.iduna.ListHats()
	if err != nil {
		p.send("The hat shop is unavailable right now.")
		p.prompt()
		return
	}
	p.send("\r\n=== BrawlPit Hat Shop (WOTAN, paid in real Flow) ===")
	for _, h := range hats {
		p.sendf("  %-24s  %4d flow  (hatshop buy %s)", h.Name, h.FlowCost, h.HatID)
	}
	p.send("  View your own hats: hatshop mine")
	p.prompt()
}

// cmdHatShopBuy — real, atomic purchase via IDUNA's own real POST /api/v1/characters/:id/hats/
// buy (WOTAN_HAT_STORE_NORTHSTAR.md Phase 1, IDUNA commit 5bf170c: one real DB transaction,
// Flow deduct + ownership grant together). Real, deliberate architectural difference from
// npcVendorCatalog's own cmdShopBuy: that command deducts p.flow LOCALLY and relies on the
// periodic headless-session sync (see runHeadlessCommand's own CreditGold/DeductGold delta
// sync) to eventually reconcile with IDUNA -- a hat purchase instead spends Flow on IDUNA's own
// side FIRST (the real source of truth), so this re-fetches the real, authoritative balance
// afterward rather than guessing the new local value, and updates headlessSyncedFlow to match so
// that same periodic sync doesn't later see a stale local/remote mismatch and double-adjust.
func cmdHatShopBuy(p *player, hatID string) {
	charID, ok := gw.charIDBySlot[p.slot]
	if !ok || charID == "" {
		p.send("No character record found for hat purchases.")
		p.prompt()
		return
	}
	if err := gw.iduna.BuyHat(charID, hatID); err != nil {
		switch {
		case errors.Is(err, idunaclient.ErrInsufficientGold):
			// Real, honest ambiguity named directly in idunaclient.BuyHat's own doc comment:
			// IDUNA's handler returns 409 for both insufficient Flow AND an already-owned hat.
			p.send("You can't buy that hat right now -- not enough Flow, or you already own it.")
		case errors.Is(err, idunaclient.ErrNotFound):
			p.send("The hat shop doesn't carry that hat.")
		default:
			p.send("The hat shop couldn't complete that purchase right now.")
		}
		p.prompt()
		return
	}
	if ch, err := gw.iduna.GetCharacter(charID); err == nil {
		p.flow = ch.GoldBalance
		p.headlessSyncedFlow = p.flow
	}
	p.sendf("You bought a hat for your BrawlPit fighter! (Flow: %d)", p.flow)
	p.prompt()
}

// cmdHatShopMine — real, live fetch of a character's own owned hats from IDUNA.
func cmdHatShopMine(p *player) {
	charID, ok := gw.charIDBySlot[p.slot]
	if !ok || charID == "" {
		p.send("No character record found.")
		p.prompt()
		return
	}
	hats, err := gw.iduna.ListCharacterHats(charID)
	if err != nil {
		p.send("Could not fetch your hats right now.")
		p.prompt()
		return
	}
	if len(hats) == 0 {
		p.send("You don't own any BrawlPit hats yet -- try: hatshop")
		p.prompt()
		return
	}
	p.send("\r\n=== Your BrawlPit Hats ===")
	for _, h := range hats {
		eq := ""
		if h.Equipped {
			eq = " (equipped)"
		}
		p.sendf("  %s%s", h.Name, eq)
	}
	p.prompt()
}

func cmdFame(p *player) {
	p.send("\r\n=== Nation Reputation ===")
	for _, ns := range p.fameStore.Summary() {
		next := ""
		if ns.Next > 0 {
			need := ns.Next - ns.Points
			next = fmt.Sprintf("  (%d pts to Rank %d)", need, ns.Rank+1)
		}
		p.sendf("  %-12s  Rank %d (%s)  %d pts%s", ns.Name, ns.Rank, ns.RankLabel, ns.Points, next)
	}
	p.prompt()
}

func cmdHome(p *player) {
	if !p.homePoint.IsKO {
		p.send("You are not KO'd. Use 'sethome' to register a Home Point.")
		p.prompt()
		return
	}
	performHomeRespawn(p)
}

// performHomeRespawn does the real KO->Home Point recovery (matches cmdHome's own real logic
// exactly) -- extracted (2026-08-04, founder: "ensuring my character gets moved to the home point
// if im dead on login") so it can also fire automatically, not just off a player-typed "home"
// command. Real gap found live: a headless session (apps2/battlegrounds_gui's own real client
// path, not raw telnet) survives across client reconnects as long as it hasn't been idle-evicted
// -- if the founder's own client quits and relaunches while their in-memory session is still
// IsKO'd, getOrCreateHeadlessPlayer used to just hand the same still-dead player struct straight
// back with no recovery at all, leaving them stuck until either they happened to type "home"
// themselves or the client's own polling loop caught a real hp==0 status line and auto-sent it --
// neither of which is guaranteed to happen promptly (or ever, if the player doesn't know the
// command) right when a fresh client session begins. Caller must hold gw.mu, same as every other
// gw-state-mutating function in this file.
func performHomeRespawn(p *player) {
	if !p.homePoint.HasHome() {
		// No home set: respawn at zone 0 default with no penalty.
		p.homePoint.IsKO = false
		oldZone := p.zoneID
		p.zoneID = 0
		p.combat.TargetMobID = ""
		z0, _ := gw.zoneMgr.Get(0)
		p.pos = mob.Pos{X: z0.SpawnX, Y: z0.SpawnY, Z: z0.SpawnZ}
		transferZone(p, 0)
		broadcastZoneNoLock(oldZone, fmt.Sprintf("%s fades from the zone.", p.name), p.slot)
		p.send("No Home Point set — you respawn at the Meadow (no penalty).")
		p.send("Use 'sethome' in a zone to register your Home Point.")
		homeRespawnReset(p)
		svArrive(p)
		cmdLook(p)
		return
	}

	// Compute XP penalty manually (8% of current XP in this level).
	penalty := p.charXP.CurrentXP * homepoint.DefaultXPPenaltyPct / 100
	if penalty < 0 {
		penalty = 0
	}
	p.charXP.CurrentXP -= penalty
	if p.charXP.CurrentXP < 0 {
		p.charXP.CurrentXP = 0
	}
	p.homePoint.CurrentXP = p.charXP.CurrentXP

	oldZone := p.zoneID
	p.homePoint.IsKO = false
	p.combat.TargetMobID = ""
	crystal := p.homePoint.Home
	transferZone(p, crystal.SceneID)
	p.zoneID = crystal.SceneID
	p.pos = crystal.Pos

	broadcastZoneNoLock(oldZone, fmt.Sprintf("%s fades from the zone.", p.name), p.slot)
	broadcastZoneNoLock(p.zoneID, fmt.Sprintf("%s rises weakly at the Home Point crystal.", p.name), p.slot)
	p.sendf("You return to %s. (-%.0f%% XP penalty: -%d XP)",
		zoneName(p.zoneID), float64(homepoint.DefaultXPPenaltyPct), penalty)
	homeRespawnReset(p)
	svArrive(p) // SURVIVAL: the respawn point, even when it is in the zone the hero died in
	cmdLook(p)
}

func cmdReadManual(p *player) {
	if p.homePoint.IsKO {
		p.send("You are KO'd.")
		return
	}
	now := gameclock.Now()
	var m *field.Manual
	switch p.zoneID {
	case 0:
		m = field.MeadowSurvivalGuide(now)
	case 3:
		m = field.SwampFieldManual(now)
	default:
		p.sendf("No field manual available in %s.", zoneName(p.zoneID))
		p.prompt()
		return
	}
	gw.fieldManuals[p.zoneID] = m
	broadcastZoneNoLock(p.zoneID,
		fmt.Sprintf("%s reads the %s. XP in this zone is +%d%% for 30 minutes!", p.name, m.Name, m.BonusPct), "")
	p.prompt()
}

// cmdInvite sends a party invitation. Its error is the party decision, so the
// text command and the actor adapter (party_actor.go) share one implementation;
// the command itself ignores it after printing the player-facing message.
func cmdInvite(p *player, targetName string) error {
	var target *player
	for _, op := range gw.players {
		if strings.EqualFold(op.name, targetName) {
			target = op
			break
		}
	}
	if target == nil {
		p.sendf("No player named %q online.", targetName)
		p.prompt()
		return errPartyPlayerGone
	}
	return partyInvite(p, target)
}

// partyInvite is the invitation itself, for an already-resolved target. The
// actor adapter resolves the invitee by actor ID and calls this directly, so a
// duplicate display name cannot send the invitation to the wrong player.
func partyInvite(p, target *player) error {
	if target.slot == p.slot {
		p.send("You can't invite yourself.")
		p.prompt()
		return errPartyInviteSelf
	}
	if _, ok := gw.playerParty[target.slot]; ok {
		p.sendf("%s is already in a party.", target.name)
		p.prompt()
		return party.ErrAlreadyInParty
	}

	// Create party if not already leader of one.
	partyID, alreadyInParty := gw.playerParty[p.slot]
	if !alreadyInParty {
		pt := party.New(p.slot)
		partyID = p.slot
		gw.parties[partyID] = pt
		gw.playerParty[p.slot] = partyID
		gw.xpChains[partyID] = &party.XPChain{}
	}
	pt := gw.parties[partyID]
	if pt.Leader != p.slot {
		p.send("Only the party leader can invite.")
		p.prompt()
		return party.ErrNotLeader
	}
	if pt.Full() {
		p.send("Party is full (6 players max).")
		p.prompt()
		return party.ErrPartyFull
	}

	gw.pendingInvites[target.slot] = partyID
	target.sendf("\r\n[Party] %s invites you to join their party. Type 'accept' to join.", p.name)
	p.sendf("Party invite sent to %s.", target.name)
	p.prompt()
	return nil
}

// cmdAccept accepts a pending invitation. Like cmdInvite, it reports the party
// decision as an error so the actor adapter can carry it as a typed Reason.
func cmdAccept(p *player) error {
	partyID, ok := gw.pendingInvites[p.slot]
	if !ok {
		p.send("No pending party invitation.")
		p.prompt()
		return errPartyNoInvite
	}
	delete(gw.pendingInvites, p.slot)
	pt, exists := gw.parties[partyID]
	if !exists {
		p.send("That party no longer exists.")
		p.prompt()
		return errPartyGone
	}
	if err := pt.Invite(pt.Leader, p.slot); err != nil {
		p.sendf("Could not join party: %v", err)
		p.prompt()
		return err
	}
	gw.playerParty[p.slot] = partyID
	// Notify all party members.
	for _, slot := range pt.All() {
		if op, ok := gw.players[slot]; ok {
			op.sendf("\r\n[Party] %s joined the party. (%d/%d)", p.name, pt.Size(), party.MaxPartySize)
		}
	}
	p.prompt()
	return nil
}

func cmdParty(p *player) {
	partyID, ok := gw.playerParty[p.slot]
	if !ok {
		p.send("You are not in a party.")
		p.prompt()
		return
	}
	pt := gw.parties[partyID]
	chain := gw.xpChains[partyID]
	p.sendf("\r\n=== Party (%d/%d) ===", pt.Size(), party.MaxPartySize)
	for _, slot := range pt.All() {
		leaderMark := ""
		if slot == pt.Leader {
			leaderMark = " [Leader]"
		}
		if op, ok := gw.players[slot]; ok {
			koStr := ""
			if op.homePoint.IsKO {
				koStr = " [KO]"
			}
			p.sendf("  Lv.%-3d %-16s  %s%s%s", op.charXP.Level, op.name, zoneName(op.zoneID), leaderMark, koStr)
		}
	}
	bonusPct := chain.Count * party.ChainBonusPerKill
	if bonusPct > party.ChainBonusCap {
		bonusPct = party.ChainBonusCap
	}
	p.sendf("  XP Chain: #%d  (+%d%% bonus)", chain.Count, bonusPct)
	p.prompt()
}

// cmdLeaveParty leaves the caller's party, disbanding it when the last member
// leaves. It returns the party decision for the actor adapter.
func cmdLeaveParty(p *player) error {
	partyID, ok := gw.playerParty[p.slot]
	if !ok {
		p.send("You are not in a party.")
		p.prompt()
		return party.ErrNotInParty
	}
	pt := gw.parties[partyID]
	err := pt.Leave(p.slot)
	delete(gw.playerParty, p.slot)

	if err == party.ErrPartyEmpty || pt.Size() == 0 {
		// Disband.
		delete(gw.parties, partyID)
		delete(gw.xpChains, partyID)
		p.send("[Party] Party disbanded.")
	} else {
		// Notify remaining members.
		for _, slot := range pt.All() {
			if op, ok := gw.players[slot]; ok {
				op.sendf("\r\n[Party] %s left the party. (%d/%d)", p.name, pt.Size(), party.MaxPartySize)
			}
		}
		p.sendf("[Party] You left the party.")
	}
	p.prompt()
	return nil
}

// findActivePool returns the first active loot pool in p's zone that p is eligible for.
func findActivePool(p *player) *activeLootPool {
	for _, alp := range gw.lootPools {
		if alp.zoneID != p.zoneID {
			continue
		}
		for _, slot := range alp.pool.Eligible {
			if slot == p.slot {
				return alp
			}
		}
	}
	return nil
}

// lootPoolInZone reports whether any treasure pool is open in zoneID, eligible
// to someone. It is what lets the actor layer tell "there is no pool here" apart
// from "there is a pool and you are not in it". Must be called with gw.mu held.
func lootPoolInZone(zoneID int) bool {
	for _, alp := range gw.lootPools {
		if alp.zoneID == zoneID {
			return true
		}
	}
	return false
}

func cmdPool(p *player) {
	alp := findActivePool(p)
	if alp == nil {
		p.send("No active loot pool in this zone.")
		p.prompt()
		return
	}
	p.send("\r\n[Loot Pool]")
	for i, it := range alp.pool.Items {
		results, _ := alp.pool.LotStatus(it.ID)
		actStr := ""
		for _, lr := range results {
			if lr.Slot == p.slot {
				if lr.Roll == 0 {
					actStr = " (you: pass)"
				} else {
					actStr = fmt.Sprintf(" (you: %d)", lr.Roll)
				}
			}
		}
		p.sendf("  [%d] %s%s", i+1, it.Name, actStr)
	}
	p.prompt()
}

// The shared loot pool's own refusals, as the commands and the actor path both
// need them in a machine-readable form (actor.Reason is mapped from these).
var (
	errNoLootPool  = errors.New("no active loot pool in this zone")
	errBadLootItem = errors.New("invalid item number")
)

// lotItem rolls on one item of p's active pool. This is the one implementation
// both the `lot` command and the actor contract's loot action use; it returns
// the roll it announced. Must be called with gw.mu held.
func lotItem(p *player, idx int) (int, error) {
	alp := findActivePool(p)
	if alp == nil {
		return 0, errNoLootPool
	}
	if idx < 1 || idx > len(alp.pool.Items) {
		return 0, errBadLootItem
	}
	itemID := alp.pool.Items[idx-1].ID
	roll, err := alp.pool.Lot(p.slot, itemID)
	if err != nil {
		return 0, fmt.Errorf("lot: %w", err)
	}
	itemName := alp.pool.Items[idx-1].Name
	broadcastZoneNoLock(alp.zoneID,
		fmt.Sprintf("[Loot] %s lots %s: %d", p.name, itemName, roll), "")
	resolvePool(alp)
	return roll, nil
}

// passItem declines one item of p's active pool. Must be called with gw.mu held.
func passItem(p *player, idx int) error {
	alp := findActivePool(p)
	if alp == nil {
		return errNoLootPool
	}
	if idx < 1 || idx > len(alp.pool.Items) {
		return errBadLootItem
	}
	itemID := alp.pool.Items[idx-1].ID
	if err := alp.pool.Pass(p.slot, itemID); err != nil {
		return fmt.Errorf("pass: %w", err)
	}
	broadcastZoneNoLock(alp.zoneID,
		fmt.Sprintf("[Loot] %s passes on %s.", p.name, alp.pool.Items[idx-1].Name), "")
	resolvePool(alp)
	return nil
}

// passAllItems declines every item of p's active pool. Must be called with gw.mu held.
func passAllItems(p *player) error {
	alp := findActivePool(p)
	if alp == nil {
		return errNoLootPool
	}
	for _, it := range alp.pool.Items {
		_ = alp.pool.Pass(p.slot, it.ID)
	}
	broadcastZoneNoLock(alp.zoneID, fmt.Sprintf("[Loot] %s passes on all items.", p.name), "")
	resolvePool(alp)
	return nil
}

func cmdLot(p *player, numStr string) {
	var idx int
	if _, err := fmt.Sscanf(numStr, "%d", &idx); err != nil {
		p.send("Invalid item number. Use 'pool' to see the list.")
		p.prompt()
		return
	}
	if _, err := lotItem(p, idx); err != nil {
		if errors.Is(err, errNoLootPool) {
			p.send("No active loot pool to lot in.")
		} else if errors.Is(err, errBadLootItem) {
			if alp := findActivePool(p); alp != nil {
				p.sendf("Invalid item number. Pool has %d item(s).", len(alp.pool.Items))
			} else {
				p.send("Invalid item number. Use 'pool' to see the list.")
			}
		} else {
			p.sendf("Lot failed: %v", err)
		}
		p.prompt()
		return
	}
	p.prompt()
}

func cmdPass(p *player, what string) {
	if strings.EqualFold(what, "all") {
		if err := passAllItems(p); err != nil {
			p.send("No active loot pool to pass on.")
		}
		p.prompt()
		return
	}
	var idx int
	if _, err := fmt.Sscanf(what, "%d", &idx); err != nil {
		p.send("Invalid item number. Use 'pool' to see the list, or 'pass all' to decline everything.")
		p.prompt()
		return
	}
	if err := passItem(p, idx); err != nil {
		if errors.Is(err, errNoLootPool) {
			p.send("No active loot pool to pass on.")
		} else if errors.Is(err, errBadLootItem) {
			p.send("Invalid item number. Use 'pool' to see the list, or 'pass all' to decline everything.")
		} else {
			p.sendf("Pass failed: %v", err)
		}
	}
	p.prompt()
}

func cmdEnmity(p *player) {
	mobID := p.combat.TargetMobID
	if mobID == "" {
		p.send("No target. Attack something first.")
		p.prompt()
		return
	}
	et := gw.mobEnmity[mobID]
	if et == nil || et.Len() == 0 {
		p.send("No enmity data for this mob yet.")
		p.prompt()
		return
	}
	reg := gw.mobRegs[p.zoneID]
	m, _ := reg.Get(mobID)
	mobKind := mobID
	if m != nil {
		mobKind = m.Kind
	}
	p.sendf("\r\n=== Enmity — %s ===", mobKind)
	topSlot, _ := et.Top()
	for _, slot := range et.Slots() {
		score, _ := et.Score(slot)
		bar := score * 20 / enmity.EnmityCap
		marker := ""
		if slot == topSlot {
			marker = " ◄ TOP"
		}
		pp := gw.players[slot]
		name := slot
		if pp != nil {
			name = pp.name
		}
		p.sendf("  %-12s %5d/%-5d [%-20s]%s", name, score, enmity.EnmityCap,
			strings.Repeat("█", bar)+strings.Repeat("░", 20-bar), marker)
	}
	p.prompt()
}

func cmdAH(p *player, args []string) {
	if len(args) == 0 {
		p.send("\r\nAuction House — subcommands: browse [category], sell <item-id> <price>, buy <listing-id>, history <item-id>, status, cancel <listing-id>")
		p.prompt()
		return
	}
	sub := strings.ToLower(args[0])
	switch sub {
	case "browse":
		ahBrowse(p, args[1:])
	case "sell":
		if len(args) < 3 {
			p.send("Usage: ah sell <item-id> <price>")
			p.prompt()
			return
		}
		price := int64(0)
		fmt.Sscanf(args[2], "%d", &price)
		ahSell(p, args[1], price)
	case "buy":
		if len(args) < 2 {
			p.send("Usage: ah buy <listing-id>")
			p.prompt()
			return
		}
		ahBuy(p, args[1])
	case "history":
		if len(args) < 2 {
			p.send("Usage: ah history <item-id>")
			p.prompt()
			return
		}
		ahHistory(p, args[1])
	case "status":
		ahStatus(p)
	case "cancel":
		if len(args) < 2 {
			p.send("Usage: ah cancel <listing-id>")
			p.prompt()
			return
		}
		ahCancel(p, args[1])
	default:
		p.sendf("Unknown ah subcommand %q. Try: browse, sell, buy, history, status, cancel.", sub)
		p.prompt()
	}
}

func ahBrowse(p *player, args []string) {
	if len(args) == 0 {
		p.send("\r\n=== Auction House — Categories ===")
		for _, cat := range market.AllCategories() {
			items := gw.ah.BrowseCategory(cat)
			p.sendf("  [%d] %-16s  %d listing(s)", int(cat), market.CategoryName(cat), len(items))
		}
		p.send("  Use: ah browse <number>")
		p.prompt()
		return
	}
	catNum := 0
	fmt.Sscanf(args[0], "%d", &catNum)
	cat := market.Category(catNum)
	items := gw.ah.BrowseCategory(cat)
	p.sendf("\r\n=== AH: %s ===", market.CategoryName(cat))
	if len(items) == 0 {
		p.send("  (no listings)")
	}
	for _, it := range items {
		p.sendf("  %-24s  x%d listing(s)  lowest: %d flow  last: %d flow",
			it.ItemName, it.ListingCount, it.LowestPrice, it.LastPrice)
	}
	p.prompt()
}

func ahSell(p *player, itemID string, price int64) {
	if p.inventory[itemID] == 0 {
		p.sendf("You don't have any %s.", itemName(itemID))
		p.prompt()
		return
	}
	cat, ok := itemCategory[itemID]
	if !ok {
		cat = market.CatMisc
	}
	l, err := gw.ah.List(p.slot, itemID, itemName(itemID), cat, price, 1)
	if err != nil {
		p.sendf("AH error: %v", err)
		p.prompt()
		return
	}
	p.inventory[itemID]--
	if p.inventory[itemID] == 0 {
		delete(p.inventory, itemID)
	}
	noteMove(p.name, ahOwner+":"+l.ID, itemID, 1, "ah-list:"+l.ID)
	p.sendf("Listed %s for %d flow. (ID: %s)", itemName(itemID), price, l.ID)
	p.prompt()
}

func ahBuy(p *player, listingID string) {
	// We need to find which itemID this listing belongs to — scan active listings.
	// Instead, expose via ItemPage indirectly: iterate categories to find it.
	var targetItemID string
	for _, cat := range market.AllCategories() {
		for _, summary := range gw.ah.BrowseCategory(cat) {
			pg := gw.ah.ItemPage(summary.ItemID)
			for _, l := range pg.Listings {
				if l.ID == listingID {
					targetItemID = l.ItemID
					break
				}
			}
			if targetItemID != "" {
				break
			}
		}
		if targetItemID != "" {
			break
		}
	}
	if targetItemID == "" {
		p.send("Listing not found.")
		p.prompt()
		return
	}
	pg := gw.ah.ItemPage(targetItemID)
	var listing *market.Listing
	for i := range pg.Listings {
		if pg.Listings[i].ID == listingID {
			listing = &pg.Listings[i]
			break
		}
	}
	if listing == nil {
		p.send("Listing not found.")
		p.prompt()
		return
	}
	if int64(p.flow) < listing.Price {
		p.sendf("Not enough flow. Need %d, have %d.", listing.Price, p.flow)
		p.prompt()
		return
	}
	rec, err := gw.ah.Buy(p.slot, targetItemID)
	if err != nil {
		p.sendf("Purchase failed: %v", err)
		p.prompt()
		return
	}
	p.flow -= int(rec.Price)
	p.inventory[rec.ItemID] += rec.Qty
	noteMove(ahOwner+":"+rec.ListingID, p.name, rec.ItemID, rec.Qty, "ah-buy:"+rec.ListingID)
	p.sendf("You purchase %dx %s for %d flow. (flow remaining: %d)", rec.Qty, rec.ItemName, rec.Price, p.flow)
	p.prompt()
}

func ahHistory(p *player, itemID string) {
	history := gw.ah.HistoryFor(itemID)
	p.sendf("\r\n=== AH History: %s ===", itemName(itemID))
	if len(history) == 0 {
		p.send("  (no sales recorded)")
		p.prompt()
		return
	}
	for _, r := range history {
		p.sendf("  %s  %dx %s  %d flow", r.SoldAt.Format("01/02 15:04"), r.Qty, r.ItemName, r.Price)
	}
	p.prompt()
}

func ahStatus(p *player) {
	listings := gw.ah.SellerListings(p.slot)
	p.sendf("\r\n=== Your AH Listings (flow: %d) ===", p.flow)
	if len(listings) == 0 {
		p.send("  (none)")
	}
	for _, l := range listings {
		p.sendf("  [%s]  %-24s  %d flow  (listed %s)", l.ID, l.ItemName, l.Price, l.ListedAt.Format("01/02 15:04"))
	}
	p.prompt()
}

func ahCancel(p *player, listingID string) {
	l, err := gw.ah.CancelListing(p.slot, listingID)
	if err != nil {
		p.sendf("Cannot cancel: %v", err)
		p.prompt()
		return
	}
	p.inventory[l.ItemID] += l.Qty
	noteMove(ahOwner+":"+listingID, p.name, l.ItemID, l.Qty, "ah-cancel:"+listingID)
	p.sendf("Listing cancelled. %dx %s returned to your inventory.", l.Qty, l.ItemName)
	p.prompt()
}

// cmdCampaign handles /campaign [join|status] (S126-14).
func cmdCampaign(p *player, args []string) {
	sub := ""
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	switch sub {
	case "join":
		nation := gw.playerNation[p.slot]
		if nation == conquest.NationNeutral {
			p.send("[Campaign] You must declare a nation first (/declare).")
			p.prompt()
			return
		}
		if err := gw.campaignBattle.Enroll(p.slot, nation); err != nil {
			p.sendf("[Campaign] Error: %s", err)
			p.prompt()
			return
		}
		p.sendf("[Campaign] Joined campaign battle for %s.", conquest.NationName(nation))
		p.prompt()
	default:
		// Status display.
		if !gw.campaignBattle.IsActive() {
			p.send("[Campaign] No campaign battle is active. Check back later.")
			p.prompt()
			return
		}
		p.send("\r\n=== Campaign Battle — Nodes ===")
		for _, n := range gw.campaignBattle.AllNodes() {
			p.sendf("  [%s] Scene %d  HP:%d  Holder:%s",
				n.ID, n.SceneID, n.HP, conquest.NationName(n.Holder))
		}
		enrolled := ""
		if gw.campaignBattle.IsEnrolled(p.slot) {
			enrolled = fmt.Sprintf(" (enrolled for %s)", conquest.NationName(gw.playerNation[p.slot]))
		}
		p.sendf("Type /campaign join to join the battle.%s", enrolled)
		p.prompt()
	}
}

func cmdConquest(p *player) {
	p.send("\r\n=== Conquest — Region Control ===")
	for _, r := range conquest.DefaultRegions() {
		live, ok := gw.conquestMap.Get(r.ID)
		if !ok {
			continue
		}
		ctrl := conquest.NationName(live.Controller)
		pts := live.Points
		p.sendf("  %-18s  Controller: %-12s  [S:%d B:%d W:%d]",
			live.Name, ctrl,
			pts[conquest.NationSandoria], pts[conquest.NationBastok], pts[conquest.NationWindurst])
	}
	p.send("")
	counts := gw.conquestMap.RegionCount()
	totals := gw.conquestMap.Scoreboard()
	p.send("  Nation totals:")
	for _, n := range conquest.AllNations() {
		p.sendf("    %-12s  regions: %d  points: %d", conquest.NationName(n), counts[n], totals[n])
	}
	myNation := gw.playerNation[p.slot]
	p.sendf("\r\n  Your allegiance: %s", conquest.NationName(myNation))
	p.prompt()
}

func cmdDeclare(p *player, input string) {
	var n conquest.Nation
	switch input {
	case "sandoria", "san":
		n = conquest.NationSandoria
	case "bastok", "bas":
		n = conquest.NationBastok
	case "windurst", "win":
		n = conquest.NationWindurst
	case "neutral", "none":
		n = conquest.NationNeutral
	default:
		p.sendf("Unknown nation %q. Choose: sandoria, bastok, windurst, neutral.", input)
		p.prompt()
		return
	}
	gw.playerNation[p.slot] = n
	p.sendf("You have declared allegiance to %s.", conquest.NationName(n))
	p.prompt()
}

func cmdInventory(p *player) {
	p.sendf("\r\n=== Inventory (Flow: %d) ===", p.flow)
	if len(p.inventory) == 0 {
		p.send("  (empty)")
		p.prompt()
		return
	}
	ids := make([]string, 0, len(p.inventory))
	for id := range p.inventory {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		// Trailing [id] (3455435, "listing items on the GFD auction house should work"): the
		// battlegrounds_gui client's Sell screen needs the real item ID to build "ah sell
		// <item-id> <price>" -- itemName(id) is a display string, not the ID, and this was the
		// one real place that ID never reached the client at all (ahBrowse/ahSell already print
		// it fine, cmdInventory just never did). Same bracket-id convention ah_parse_rows
		// already extracts from every other AH screen (categories, my listings).
		p.sendf("  %-30s  x%d  [%s]", itemName(id), p.inventory[id], id)
	}
	p.prompt()
}

// switchActiveJob is the real fix for GFD-124433 ("when you are a lvl 10 warrior in gfd and you
// switch to RDM for the first time you go back to lvl 1... separate lvls/job"): returns the
// *xp.CharXP for jobID, creating a fresh level-1 entry in jobXP (mutated in place) the first
// time this particular job is ever made active for this character. Deliberately pure/small and
// unit-testable in isolation, unlike cmdSetJob itself (needs the full gw/player machinery) --
// same "extract the one real piece of new logic into something testable" shape
// weaponDelayFor/use_item_test.go's own helpers already established in this file.
func switchActiveJob(jobXP map[string]*xp.CharXP, jobID string) *xp.CharXP {
	if existing, ok := jobXP[jobID]; ok {
		return existing
	}
	fresh := xp.NewCharXP()
	jobXP[jobID] = fresh
	return fresh
}

// loadJobXP builds the initial per-job XP map for a newly-connecting character (GFD-124433).
// persisted holds whatever real per-job rows IDUNA already has (idunaclient.GetJobLevels) --
// possibly empty for a character that predates this feature or is brand new. mainJob/legacyLevel/
// legacyXP are the character's own real, pre-existing single level/current_xp columns
// (characters.level/current_xp): if mainJob has no persisted per-job row yet AND legacyLevel > 1,
// that legacy level seeds mainJob's own first-ever row -- a real, one-time backward-compat
// migration so a character's already-earned progress on whatever job it was last playing isn't
// lost just because this feature is new. Every other job with no persisted row is left absent
// here on purpose (not eagerly created at level 1) -- switchActiveJob creates it lazily the
// first time it's actually switched to, matching "a job played for the first time starts at 1"
// exactly rather than pre-populating 23 rows nobody asked for.
func loadJobXP(persisted map[string]idunaclient.JobLevel, mainJob string, legacyLevel, legacyXP int) map[string]*xp.CharXP {
	out := make(map[string]*xp.CharXP, len(persisted)+1)
	for jobID, jl := range persisted {
		out[jobID] = &xp.CharXP{Level: jl.Level, CurrentXP: jl.CurrentXP}
	}
	if _, ok := out[mainJob]; !ok && legacyLevel > 1 {
		out[mainJob] = &xp.CharXP{Level: legacyLevel, CurrentXP: legacyXP}
	}
	return out
}

// enabledJobs (JOB_SPELL_SYSTEM_NORTHSTAR.md Phase 0, founder real-time 2026-09-12: "we need to
// disable all of the advanced jobs for now including ASN -- we need to design the first tier of
// spells into the game so we can get feedback on actual gameplay") -- only the original FFXI six
// can be freshly SET while the spell/ability timing overhaul (§1-5 of that doc) is designed and
// built against a small, solid core. Real, deliberate scope: this blocks new switches TO a
// disabled job, it does NOT touch any character already playing one (see cmdSetJob's own check
// below) -- force-switching an existing player's job out from under them the moment this shipped
// would be a real, unrequested, destructive side effect, not "disabling for now."
var enabledJobs = func() map[string]bool {
	// 2026-10-19, founder real-time: "unlock all of the advanced jobs" -- every job now has a
	// spell/ability kit (kit_data.go), so the Phase 0 restriction to the original six is lifted.
	m := map[string]bool{}
	for _, j := range job.AllJobs {
		m[string(j)] = true
	}
	return m
}()

// Combat gating (founder 2026-11-28): setjob only works in town; travelling out of combat is a
// 742 ms wait then a d20, 4 or below = "Travel failed" and you stay in the same fight.
const (
	townZoneID = 4 // New Handington
	// The 742 ms wait and the d20 threshold live in the WORLDMAP contract (PARENA/stdlib/worldmap/wm_rules.prn), compiled
	// to Go by BURROW, so the SHANKPIT client predicts with the same numbers.
)

var combatTravelDelay = time.Duration(burrowgen.TravelDelayMs()) * time.Millisecond

var combatTravelRoll = func() int { return rand.Intn(20) + 1 }

func inCombat(p *player) bool { return p.combat != nil && p.combat.TargetMobID != "" }

// setJobBlockedReason returns "" when changing job is allowed, else the message to show.
func setJobBlockedReason(zoneID int, fighting bool) string {
	if fighting {
		return "You cannot change jobs in combat."
	}
	if !burrowgen.JobChangeAllowed(zoneKind(zoneID), false) {
		return "You can only change jobs in town."
	}
	return ""
}

// zoneKind maps a GFD zone id onto the contract's zone kinds (wm_rules.prn: 1 town, 2 field, 3 dungeon, 4 arena).
func zoneKind(zoneID int) int32 {
	if zoneID == townZoneID {
		return 1
	}
	return 2
}

func cmdSetJob(p *player, jobID string) {
	if msg := setJobBlockedReason(p.zoneID, inCombat(p)); msg != "" {
		p.send(msg)
		p.prompt()
		return
	}
	if p.homePoint.IsKO {
		p.send("You cannot change jobs while KO'd.")
		p.prompt()
		return
	}
	s, err := job.StatsFor(jobID)
	if err != nil {
		p.sendf("Unknown job %q. Use 'jobs' to list all 23 jobs.", jobID)
		p.prompt()
		return
	}
	if !enabledJobs[jobID] {
		p.sendf("%s is temporarily disabled while the job/spell system is being redesigned. Available now: WAR, MNK, WHM, BLM, RDM, THF.", jobID)
		p.prompt()
		return
	}
	// GFD-124433: switch to (or start, if this is the first time ever) jobID's own real,
	// independently-earned level/XP -- the actual fix. Everything below that reads p.charXP
	// (applyJobStats included) now sees the NEW job's own level, not whatever job was active a
	// moment ago -- must happen before p.jobID/applyJobStats, since applyJobStats' own HP/MP
	// formula reads both together.
	if p.jobXP == nil {
		p.jobXP = map[string]*xp.CharXP{}
	}
	_, alreadyPlayed := p.jobXP[jobID]
	p.charXP = switchActiveJob(p.jobXP, jobID)
	p.jobID = jobID
	// GFD-124433: real, found-live twin bug -- cmdSetJob never refreshed p.charJob.Main/MainLvl
	// on a plain main-job switch (only cmdSetSubJob did, as a side effect of also touching sub).
	// Harmless before this feature (every job shared the one global level, so a stale MainLvl
	// still happened to be numerically correct); now that jobs genuinely diverge, `sub`'s own
	// status display (and BST's own pet-level calc, MainLvl's other real reader) would show the
	// PREVIOUS job's level under the new job's name without this.
	if p.charJob != nil {
		p.charJob.Main = jobID
		p.charJob.MainLvl = p.charXP.Level
	}
	p.recastTracker = job.NewRecastTracker(abilitiesFor(p))
	// Gear the new job's level can't wear goes back to the bag (job_gear_gate.go), before
	// applyJobStats so its HP/MP bonuses drop out of the new maxima.
	removedGear := unequipOverLevel(p)
	druClearForms(p) // druid.go: a new job leaves any Shapeshift Stance (the attunement stays)
	applyJobStats(p)
	// Restore HP to full on job change (FFXI-style rest at moogle).
	p.hp = p.maxHP
	p.mp = p.maxMP
	// Real gap found 2026-08-05 diagnosing "1/2/3 ability hotkeys don't match my real spells in
	// Meadow": this used to only ever mutate the in-memory p.jobID above -- IDUNA's own job_main
	// never changed, so battlegrounds_gui's town_fetch_character (called once per Town entry) kept
	// reading whichever job the character was created with, on any relaunch or reconnect. Best-
	// effort, same convention as UpdateHome's own sethome call site -- a failed persist doesn't
	// block the in-session job change itself.
	subJobID := ""
	if p.charJob != nil {
		subJobID = p.charJob.Sub
	}
	if charID := gw.charIDBySlot[p.slot]; charID != "" {
		_ = gw.iduna.UpdateJob(charID, jobID, subJobID)
		// GFD-124433: persist this job's own level/XP too, in case it's a genuinely new row
		// (a job played for the first time ever) -- every later level-up persists it again via
		// the same real headless-sync/disconnect paths that already save the active job's level,
		// but a job that's switched to and then immediately switched away from without earning
		// any XP would otherwise never get a real row of its own at all.
		if !alreadyPlayed {
			_ = gw.iduna.UpdateJobLevel(charID, jobID, p.charXP.Level, p.charXP.CurrentXP)
		}
	}
	mpStr := fmt.Sprintf("MP: %d", p.maxMP)
	if s.BaseMP == 0 {
		mpStr = "MP: --  (melee job)"
	}
	p.sendf("Job changed to %s. Lv.%d  HP: %d  %s", jobID, p.charXP.Level, p.maxHP, mpStr)
	for _, name := range removedGear {
		p.sendf("  Unequipped %s (level too high for %s Lv.%d).", name, jobID, p.charXP.Level)
	}
	p.prompt()
}

func cmdSetSubJob(p *player, subJobID string) {
	if subJobID == "NONE" || subJobID == "" {
		if p.charJob != nil {
			p.charJob.Sub = ""
			p.charJob.SubLvl = 0
		}
		if p.jobID != DRU {
			druClearForms(p) // druid.go: a */DRU who drops the sub job leaves its form
		}
		applyJobStats(p)
		p.recastTracker = job.NewRecastTracker(abilitiesFor(p))
		if charID := gw.charIDBySlot[p.slot]; charID != "" {
			_ = gw.iduna.UpdateJob(charID, p.jobID, "")
		}
		p.send("Sub-job cleared.")
		p.prompt()
		return
	}
	if _, err := job.StatsFor(subJobID); err != nil {
		p.sendf("Unknown job %q. Use 'jobs' to list all.", subJobID)
		p.prompt()
		return
	}
	// JOB_SPELL_SYSTEM_NORTHSTAR.md Phase 0: same gate as cmdSetJob -- a disabled job's spells/
	// abilities must not become reachable through the sub-job side door either.
	if !enabledJobs[subJobID] {
		p.sendf("%s is temporarily disabled while the job/spell system is being redesigned. Available now: WAR, MNK, WHM, BLM, RDM, THF.", subJobID)
		p.prompt()
		return
	}
	if subJobID == p.jobID {
		p.send("Sub-job cannot match main job.")
		p.prompt()
		return
	}
	if p.charXP.Level < subJobMinLevel {
		p.sendf("You must be level %d to use a sub job. (You are level %d.)", subJobMinLevel, p.charXP.Level)
		p.prompt()
		return
	}
	// SubLvl is the sub job's own level; EffectiveSubLevel() halves it. The sub job runs at half
	// the main level, so SubLvl tracks the main level (applyJobStats keeps it in step on level-up).
	cj, err := job.NewCharJob(p.jobID, subJobID, p.charXP.Level, p.charXP.Level)
	if err != nil {
		p.sendf("Cannot set sub-job: %v", err)
		p.prompt()
		return
	}
	p.charJob = cj
	if p.jobID != DRU {
		druClearForms(p) // druid.go: changing the sub job leaves any */DRU form
	}
	applyJobStats(p) // sub job contributes MP
	p.recastTracker = job.NewRecastTracker(abilitiesFor(p))
	if charID := gw.charIDBySlot[p.slot]; charID != "" {
		_ = gw.iduna.UpdateJob(charID, p.jobID, subJobID)
	}
	combined, _ := cj.CombinedStats()
	p.sendf("Sub-job set to %s (effective level %d). STR: %d VIT: %d INT: %d",
		subJobID, cj.EffectiveSubLevel(), combined.STR, combined.VIT, combined.INT)
	p.prompt()
}

func cmdSubJob(p *player) {
	if p.charJob == nil || p.charJob.Sub == "" {
		p.send("No sub-job set. Use 'setsubjob <JOB>' to set one.")
		p.prompt()
		return
	}
	cj := p.charJob
	combined, err := cj.CombinedStats()
	if err != nil {
		p.sendf("Sub-job info error: %v", err)
		p.prompt()
		return
	}
	p.sendf("\r\n=== Job ===")
	p.sendf("  Main: %s Lv%d", cj.Main, cj.MainLvl)
	p.sendf("  Sub:  %s Lv%d (effective: Lv%d)", cj.Sub, cj.SubLvl, cj.EffectiveSubLevel())
	p.sendf("  Combined STR:%d DEX:%d VIT:%d AGI:%d INT:%d MND:%d CHR:%d",
		combined.STR, combined.DEX, combined.VIT, combined.AGI,
		combined.INT, combined.MND, combined.CHR)
	p.prompt()
}

func cmdMerits(p *player) {
	mb := p.meritBank
	p.sendf("\r\n=== Merit Points: %d/%d ===", mb.Points, merit.MeritCap)
	p.sendf("  %-10s  %s  %s", "Category", "Tier", "Next cost")
	for _, cat := range merit.AllCategories {
		tier := mb.TierOf(cat)
		nextCost := "maxed"
		if tier < merit.MaxTierPerCategory {
			nextCost = fmt.Sprintf("%d mp", tier+1)
		}
		p.sendf("  %-10s  %d/5  %s", cat, tier, nextCost)
	}
	p.prompt()
}

func cmdMeritSpend(p *player, category string) {
	err := p.meritBank.Spend(category)
	switch err {
	case nil:
		tier := p.meritBank.TierOf(category)
		p.sendf("Merit spent. %s is now tier %d. (Points remaining: %d)",
			category, tier, p.meritBank.Points)
	case merit.ErrInvalidCategory:
		p.sendf("Unknown category %q. Valid: %s", category, strings.Join(merit.AllCategories, ", "))
	case merit.ErrTierCapped:
		p.sendf("%s is already at maximum tier (5).", category)
	case merit.ErrInsufficientMerits:
		cost := p.meritBank.TierOf(category) + 1
		p.sendf("Need %d merit point(s) for %s. You have %d.", cost, category, p.meritBank.Points)
	default:
		p.sendf("Merit spend error: %v", err)
	}
	p.prompt()
}

func crystalPos(p *player) telecrystal.Vec3 {
	return telecrystal.Vec3{X: p.pos.X, Y: p.pos.Y, Z: p.pos.Z}
}

func cmdCrystals(p *player) {
	nearby := telecrystal.InScene(p.zoneID)
	if len(nearby) == 0 {
		p.send("No telecrystals in this zone.")
		p.prompt()
		return
	}
	p.sendf("\r\n=== Telecrystals in %s ===", zoneName(p.zoneID))
	ppos := crystalPos(p)
	for _, c := range nearby {
		dist := c.Dist2D(ppos)
		inRange := ""
		if c.InRange(ppos) {
			inRange = " [IN RANGE]"
		}
		p.sendf("  %-40s → %-12s  dist: %.0f  cost: %d Flow%s",
			c.ID, c.TargetName, dist, c.CastCost, inRange)
	}
	p.prompt()
}

func cmdTravel(p *player, crystalID string) {
	c, err := telecrystal.Validate(crystalID, p.zoneID, crystalPos(p), p.flow)
	switch err {
	case telecrystal.ErrUnknownCrystal:
		p.sendf("Unknown crystal %q.", crystalID)
		p.prompt()
		return
	case telecrystal.ErrWrongScene:
		p.sendf("Crystal %q is not in this zone.", crystalID)
		p.prompt()
		return
	case telecrystal.ErrInsufficientGold:
		p.sendf("Need %d Flow to travel. You have %d.", c.CastCost, p.flow)
		p.prompt()
		return
	}
	if err != nil {
		p.sendf("Travel failed: %v", err)
		p.prompt()
		return
	}
	if inCombat(p) {
		// Combat travel: 742 ms channel, then a d20; 4 or below fails and you stay in the fight.
		if p.travelPending {
			p.send("You are already trying to travel.")
			p.prompt()
			return
		}
		p.travelPending = true
		p.send("You try to break away from combat and reach the crystal...")
		p.prompt()
		gameAfter(combatTravelDelay, func() { // training.go: real time live, game time under --fast-forward; gw.mu held
			p.travelPending = false
			if p.homePoint.IsKO || p.zoneID != c.SourceScene {
				return
			}
			if roll := combatTravelRoll(); burrowgen.TravelRollFails(int32(roll)) {
				p.sendf("Travel failed! (rolled %d)", roll)
				p.prompt()
				return
			}
			finishTravel(p, c)
		})
		return
	}
	finishTravel(p, c)
}

// finishTravel deducts the crystal's cost and moves the player. Caller must hold gw.mu.
func finishTravel(p *player, c telecrystal.Crystal) {
	// Deduct cost and teleport.
	p.flow -= c.CastCost
	p.sendf("The crystal resonates... you are transported to %s! (-%d Flow)", c.TargetName, c.CastCost)
	// REAL ROOT CAUSE FOUND (2026-08-03, founder: "pls fix" -- after an earlier pass shipped a
	// client-side workaround having failed to root-cause this): a plain self-deadlock, not
	// anything exotic. handle() itself already does `gw.mu.Lock(); defer gw.mu.Unlock()`
	// UNCONDITIONALLY right before its own dispatch switch (the only exception is the "/p" party
	// chat shortcut, which returns early before ever reaching that lock) -- so by the time
	// cmdTravel runs, the calling goroutine ALREADY holds gw.mu. The Lock() call that used to sit
	// here tried to acquire the exact same, non-reentrant sync.Mutex again on the SAME goroutine
	// -- textbook self-deadlock, which Go's Mutex does not detect or panic on, it just blocks
	// forever. This is why no "holder" ever showed up in any goroutine dump: the holder WAS the
	// stuck goroutine itself, one frame further up its own stack (inside handle()), not a
	// different goroutine. It's also why the earlier telnet test looked like it worked: the
	// "crystal resonates" message above is sent BEFORE this lock attempt, so the client received
	// it before the same connection's own goroutine silently self-deadlocked -- a follow-up
	// command on that same telnet session would have shown it too, just was never tried. Real
	// fix: this function is already called from inside handle()'s own locked section, so it
	// doesn't need (and must not take) its own lock at all -- same as every other cmd* function
	// in this file that mutates gw state without locking (cmdLook, etc.).
	broadcastZoneNoLock(p.zoneID, fmt.Sprintf("%s vanishes into a telecrystal.", p.name), p.slot)
	transferZone(p, c.TargetScene)
	p.combat.TargetMobID = ""
	p.zoneID = c.TargetScene
	p.pos = mob.Pos{X: c.SpawnPos.X, Y: c.SpawnPos.Y, Z: c.SpawnPos.Z}
	syncChatSession(p)
	broadcastZoneNoLock(p.zoneID, fmt.Sprintf("%s arrives via telecrystal.", p.name), p.slot)
	cmdLook(p)
}

func cmdTouchCrystal(p *player) {
	ppos := crystalPos(p)
	nearby := telecrystal.InScene(p.zoneID)
	var touched *telecrystal.Crystal
	for i := range nearby {
		if nearby[i].InRange(ppos) {
			touched = &nearby[i]
			break
		}
	}
	if touched == nil {
		p.send("No telecrystal within range. Move closer.")
		p.prompt()
		return
	}
	p.sendf("You touch the crystal. [%s] (→ %s, cost %d Flow)", touched.ID, touched.TargetName, touched.CastCost)
	p.sendf("Use 'travel %s' to teleport.", touched.ID)
	p.prompt()
}

// abilitiesForJob returns the known abilities for a job ID.
func abilitiesForJob(jobID string) []job.Ability {
	return append(baseAbilitiesForJob(jobID), kitAbilitiesFor(jobID)...)
}

func baseAbilitiesForJob(jobID string) []job.Ability {
	switch jobID {
	case job.WAR:
		return job.WarriorAbilities()
	case job.WHM:
		return job.WhiteMageAbilities()
	case job.SMN:
		return job.SummonerAbilities()
	case job.MNK:
		return job.MonkAbilities()
	case job.BLM:
		return job.BlackMageAbilities()
	case job.RDM:
		return job.RedMageAbilities()
	case job.THF:
		return job.ThiefAbilities()
	case job.ASN:
		return job.AssassinAbilities()
	default:
		return nil
	}
}

// universalLockout (JOB_SPELL_SYSTEM_NORTHSTAR.md §1, founder direction 2026-09-12: "do a 1 s
// lockout") is a real recovery window shared across every spell/ability action -- distinct from
// (and layered on top of, not a replacement for) each ability's own individual recast timer
// (RecastTracker) and each spell's own MP cost. Its whole purpose is preventing a player from
// chaining N different abilities/spells back to back with zero real gap between them, the same
// real reason FFXI's own "global recast"/"animation lockout" exists.
const universalLockout = 1 * time.Second

// checkUniversalLockout enforces universalLockout for both cmdJA and cmdCast (the two real entry
// points into this action economy -- cmdCast's own further delegates, cmdCastBlackMagic et al.,
// are only ever reached through cmdCast itself, so gating there covers them too). Real, named
// simplification, not an oversight: the lockout starts on ANY attempt that reaches this check
// (i.e. every real call site calls this first, before its own job-gate/silence/MP/target
// validation), not only a successful cast -- tracking success/failure all the way through
// cmdCast's six further delegate functions would need a real, larger refactor (naturally Phase
// 1's own follow-up, once the universal Ability struct unifies them), not this bounded slice.
// Being told "still recovering" does NOT reset the caller's own timer -- only a check that finds
// the window already elapsed advances it, so spamming during lockout can't perpetually extend it.
func (p *player) checkUniversalLockout() bool {
	if remaining := universalLockout - gameclock.Since(p.lastActionAt); remaining > 0 {
		p.sendf("You are still recovering. (%s)", remaining.Round(100*time.Millisecond))
		p.prompt()
		return false
	}
	p.lastActionAt = gameclock.Now()
	return true
}

func cmdJA(p *player, abilityID string) {
	if !p.checkUniversalLockout() {
		return
	}
	// ability.go, JOB_SPELL_SYSTEM_NORTHSTAR.md §1 Phase 1 remainder: one real shared action
	// economy with cmdCast -- every current JA still has CastTime=0 so this rarely bites in
	// practice today, but a player mid-cast on a real cast-time spell cannot also fire off a JA
	// (and the reverse, cmdCast's own checkNotCasting call, already held before this session).
	if !p.checkNotCasting() {
		return
	}
	// druid.go: Attune needs a tree, Tree Form needs an attunement, form abilities need their form -- refused before the recast is spent
	if msg := druBlockJA(p, abilityID, kitTargetOverride, gameclock.Now()); msg != "" {
		p.send(msg)
		p.prompt()
		return
	}
	now := gameclock.Now()
	err := p.recastTracker.Use(abilityID, now, p.charXP.Level)
	switch err {
	case nil:
		// Apply ability effect.
		switch abilityID {
		case "provoke":
			// Add enmity on current target.
			mobID := p.combat.TargetMobID
			if mobID != "" {
				if gw.mobEnmity[mobID] == nil {
					gw.mobEnmity[mobID] = enmity.NewTable()
				}
				gw.mobEnmity[mobID].Add(p.slot, 2000)
				reg := gw.mobRegs[p.zoneID]
				if topSlot, terr := gw.mobEnmity[mobID].Top(); terr == nil {
					if m, ok := reg.Get(mobID); ok && m.AggroSlot != topSlot {
						m.AggroSlot = topSlot
					}
				}
				p.sendf("You shout Provoke! (Enmity +2000 on target)")
			} else {
				p.send("No target for Provoke.")
			}
		case "berserk":
			// JOB_SPELL_SYSTEM_NORTHSTAR.md §0.5 (founder: "does boost increase your attack?"):
			// this used to just print the line below with no real effect -- same real status.Haste
			// mechanism the "haste" spell already applies, same real potency/duration this
			// ability's own message has always claimed.
			p.statFX.Apply(status.Effect{Kind: status.Haste, Potency: 30, ExpiresAt: now.Add(3 * time.Minute)})
			p.sendf("You enter Berserk! (Haste +30%% for 3 minutes)")
		case "warcry":
			// Real bug fixed 2026-08-03, same self-deadlock class as cmdTravel -- broadcastZone
			// (not broadcastZoneNoLock) re-locks gw.mu, already held by handle()'s own dispatch.
			broadcastZoneNoLock(p.zoneID, fmt.Sprintf("%s lets out a fierce battle cry!", p.name), "")
		case "benediction":
			p.hp = p.maxHP
			p.mp = p.maxMP
			p.sendf("Benediction! HP and MP fully restored.")
		case "summon_zagan", "summon_beleth", "summon_vassago":
			cmdSummonAvatar(p, abilityID)
		case "chakra":
			// Real FFXI MNK Lv1 ability: self-heal HP with no MP cost.
			healed := p.maxHP / 10
			if healed < 10 {
				healed = 10
			}
			if p.hp+healed > p.maxHP {
				healed = p.maxHP - p.hp
			}
			p.hp += healed
			p.sendf("Chakra! +%d HP. (HP: %d/%d)", healed, p.hp, p.maxHP)
		case "boost":
			// JOB_SPELL_SYSTEM_NORTHSTAR.md §0.5 (founder: "does boost increase your attack?"):
			// this used to just print the line below with no real effect. pendingAttackBonus is
			// a real, one-shot +50% damage multiplier consumed by the caster's own next landed
			// auto-attack (resolvePlayerAutoAttackDamage) -- a missed swing does NOT consume it,
			// so a whiffed attack right after Boost doesn't waste the buff.
			p.pendingAttackBonus = combatBoostBonus
			p.sendf("Boost! Your next attack will land harder.")
		case "clear_mind":
			restored := p.maxMP / 4
			if restored < 10 {
				restored = 10
			}
			if p.mp+restored > p.maxMP {
				restored = p.maxMP - p.mp
			}
			p.mp += restored
			p.sendf("Clear Mind! +%d MP. (MP: %d/%d)", restored, p.mp, p.maxMP)
		case "elemental_seal":
			// Real, honest, NOT fixed yet (JOB_SPELL_SYSTEM_NORTHSTAR.md §0.5/§6): still flavor
			// text only. Unlike Boost/Sneak Attack/Berserk above, this one has a real, larger
			// dependency -- no spell ever rolls accuracy today (only auto-attacks do, via
			// combat_formula.go's own resolvePlayerAutoAttackDamage), so "guaranteed to land"
			// has nothing to guarantee against yet. Needs a real spell-accuracy system first,
			// deliberately not built here.
			p.sendf("Elemental Seal! Your next spell is guaranteed to land.")
		case "convert":
			// Real FFXI RDM Lv1 ability: trade HP for MP. Up to 25% of max HP converts to MP,
			// capped so a real player can never be dropped below 1 HP by their own ability.
			hpCost := p.maxHP / 4
			if hpCost >= p.hp {
				hpCost = p.hp - 1
			}
			if hpCost < 0 {
				hpCost = 0
			}
			mpGain := hpCost
			if p.mp+mpGain > p.maxMP {
				mpGain = p.maxMP - p.mp
			}
			p.hp -= hpCost
			p.mp += mpGain
			p.sendf("Convert! -%d HP, +%d MP. (HP: %d/%d  MP: %d/%d)", hpCost, mpGain, p.hp, p.maxHP, p.mp, p.maxMP)
		case "chainspell":
			// Real, honest, NOT fixed yet (JOB_SPELL_SYSTEM_NORTHSTAR.md §0.5/§6): still flavor
			// text only. A real fix needs a free-MP-window check at every one of cmdCast's own
			// dozens of "p.mp -= cost" sites (across cmdCast itself and its six delegate
			// functions) -- a real, separate, larger change than Boost/Sneak Attack/Berserk's
			// own single-consumption-point fixes above, deliberately not attempted in this pass.
			p.sendf("Chainspell! Your spells cost no MP for a short time.")
		case "sneak_attack":
			// JOB_SPELL_SYSTEM_NORTHSTAR.md §0.5 (founder: "does sneak attack guarantee a
			// critical on the next hit... on top of that?"): this used to just print the line
			// below with no real effect. pendingGuaranteedCrit forces the caster's own next
			// landed auto-attack to crit (resolvePlayerAutoAttackDamage), bypassing the normal
			// crit roll entirely -- a missed swing does NOT consume it. Real, honest, NOT done:
			// the founder's own follow-up "and give bonus attack on top of that?" -- a genuine
			// second effect (an extra attack, not just a guaranteed crit on the one attack) is
			// real, separate scope, not bundled into this fix silently.
			p.pendingGuaranteedCrit = true
			p.sendf("Sneak Attack! Your next strike lands a critical blow from the shadows.")
		case "trick_attack":
			// Real, honest, NOT fixed yet (JOB_SPELL_SYSTEM_NORTHSTAR.md §0.5/§6): still flavor
			// text only. A real fix needs a genuine design decision this pass didn't make --
			// which "nearby ally" receives the transferred enmity (auto-selected? does the
			// caster need to type a target the way Provoke does?) -- deliberately not guessed
			// at silently.
			p.sendf("Trick Attack! Your next strike transfers enmity to a nearby ally.")
		case "venom":
			cmdAssassinVenom(p)
		case "siphon":
			cmdAssassinSiphon(p)
		default:
			if e, ok := kitByID[abilityID]; ok && e.Kind == kitAbility {
				runKit(p, e, kitTargetOverride, true)
				return
			}
			p.sendf("You use %s.", abilityID)
		}
	case job.ErrAbilityOnRecast:
		remaining, _ := p.recastTracker.RecastRemaining(abilityID, now)
		p.sendf("%s is on recast. (%s remaining)", abilityID, remaining.Round(time.Second))
	case job.ErrAbilityLevelGated:
		p.sendf("You need a higher level to use %s.", abilityID)
	case job.ErrAbilityUnknown:
		p.sendf("Unknown ability %q. Use 'recasts' to see your abilities.", abilityID)
	default:
		p.sendf("Cannot use %s: %v", abilityID, err)
	}
	p.prompt()
}

// cmdSummonAvatar (2026-07-31, founder: "zagan beleth vassago as summoner avatars GFD") applies
// each avatar's real REDGARDEN kit, translated onto the duel opponent -- honestly simplified,
// not the full kit ported 1:1:
//   - Zagan: real kit is "damage + lingering armor shred" (Q), "stun a nearby foe" (W), "mirror
//     a foe's armor" (R). This MUD's status package has no Stun kind and no armor-shred-shaped
//     debuff (Protect is a buff-only Kind, not Category-flexible per Effect) -- Bind is the
//     closest real existing debuff to "can't act," so that's what lands. Shred/mirror stay
//     unported, a real follow-up gap, not silently dropped.
//   - Beleth: real kit is "damage + burn DoT" (Q), "silence, no damage" (W), "delayed burst"
//     (R). Poison (this package's only real DoT Kind) + Silence port faithfully -- the actual
//     two effects her own kit already carries on two different slots, not a stretch. Delayed
//     burst has no real analog here yet.
//   - Vassago: real kit is "damage + silence nearest foe" (Q), "refund an ally's next cast"
//     (W), "zone: silence only" (R). Silence + a direct hit port her Q faithfully; cast-refund
//     and the zone-only R stay unported.
//
// Only fires against a live duel opponent -- mob targets have no status stack at all yet (a
// real, structural gap in the `mob` package, not attempted here), so "no PvP target" is an
// honest message, not a silent no-op. Direct damage (Vassago) is clamped to never drop the
// opponent below 1 HP, deliberately not routed through duel.Manager's own win-condition check
// (ReportHP) -- this keeps the win/loss state machine untouched rather than half-wiring a second
// path into it.
func cmdSummonAvatar(p *player, abilityID string) {
	activeDuel := gw.duelMgr.ActiveDuel(p.slot)
	if activeDuel == nil {
		p.send("No PvP target -- Avatars channel their power against rivals, not monsters, in this pass.")
		return
	}
	oppSlot := activeDuel.Defender
	if oppSlot == p.slot {
		oppSlot = activeDuel.Challenger
	}
	// Real bug fixed 2026-08-03, same self-deadlock class as cmdTravel/cmdBattlegrounds -- see
	// cmdTravel's own doc comment. handle() already holds gw.mu here; this used to re-lock it.
	opp, ok := gw.players[oppSlot]
	if !ok {
		p.send("Your duel opponent is no longer here.")
		return
	}

	now := gameclock.Now()
	applyDebuff := func(kind status.Kind) string {
		result := opp.statFX.Apply(status.Effect{Kind: kind, Potency: 10, ExpiresAt: now.Add(30 * time.Second)})
		if result == status.ApplyRejected {
			return fmt.Sprintf(" (%s already resists a stronger %s)", opp.name, kind)
		}
		return fmt.Sprintf(" %s is afflicted with %s!", opp.name, kind)
	}

	switch abilityID {
	case "summon_zagan":
		p.sendf("You summon Zagan, the Standstill's Confessor!%s", applyDebuff(status.Bind))
		opp.sendf("\r\n%s summons Zagan! You are bound in place!", p.name)
	case "summon_beleth":
		msg := applyDebuff(status.Poison)
		msg += applyDebuff(status.Silence)
		p.sendf("You summon Beleth, the Detonation!%s", msg)
		opp.sendf("\r\n%s summons Beleth! Fire licks at you as your voice fails!", p.name)
	case "summon_vassago":
		dmg := 10
		if opp.hp-dmg < 1 {
			dmg = opp.hp - 1
		}
		if dmg > 0 {
			opp.hp -= dmg
		}
		p.sendf("You summon Vassago, the Soft Foresight! %s takes %d damage.%s", opp.name, dmg, applyDebuff(status.Silence))
		opp.sendf("\r\n%s summons Vassago! You take %d damage and your voice fails!", p.name, dmg)
	}
	opp.prompt()
}

func cmdRecasts(p *player) {
	now := gameclock.Now()
	abilities := abilitiesFor(p)
	if len(abilities) == 0 {
		p.sendf("No abilities registered for job %s.", p.jobID)
		p.prompt()
		return
	}
	p.sendf("\r\n=== Job Abilities [%s] ===", p.jobID)
	for _, a := range abilities {
		if p.charXP.Level < a.MinLevel {
			p.sendf("  %-18s (requires Lv%d)", a.ID, a.MinLevel)
			continue
		}
		remaining, _ := p.recastTracker.RecastRemaining(a.ID, now)
		status := "ready"
		if remaining > 0 {
			status = remaining.Round(time.Second).String()
		}
		p.sendf("  %-18s %s", a.ID, status)
	}
	p.prompt()
}

// mobSpellPool maps mob kind prefix → debuffs it might cast.
//
// Worm carries Poison again (2026-08-02, founder, real-time, S170-57, verbatim: "add poison back
// to that level 1 worm you winey noob you just lowered the game difficulty because you didnt
// like it lol" -> re-offered the real, tested reason it was removed (ba735e8, 2026-07-23: a flat
// Potency=10 debuff ticking once per game tick for up to 30s is up to 300 total damage from a
// single 20%-chance proc, against a level 1-5 character with only 90-150 max HP -- a real death,
// live, on this game's own zone-0 tutorial mob) and asked to choose; founder chose "Poison
// exactly as it was" over a capped/safer version, knowingly accepting that risk. Restored to its
// exact pre-ba735e8 value, Slow+Poison. Poison unchanged for Slime/Chaos/Leech throughout.
// Keys are lowercase to match real mob IDs (e.g. "worm-meadow-4", "slime-swamp-2") -- mobID is
// never capitalized, so a capitalized key here would silently never match and fall through to
// the generic fallback pool below (found live 2026-07-23, same session as the fix above).
var mobSpellPool = map[string][]status.Kind{
	"slime":  {status.Poison, status.Slow},
	"lizard": {status.Paralyze, status.Slow},
	"zombie": {status.Bind, status.Silence},
	"chaos":  {status.Paralyze, status.Bind, status.Silence, status.Poison},
	"leech":  {status.Bind, status.Poison},
	"worm":   {status.Slow, status.Poison},
}

// mobSpellNames maps status.Kind to display names.
var mobSpellNames = map[status.Kind]string{
	status.Poison:   "Poison",
	status.Paralyze: "Paralyze",
	status.Slow:     "Slow",
	status.Silence:  "Silence",
	status.Bind:     "Bind",
}

func mobSpellcast(p *player, mobID string, now time.Time) {
	if gw.rng.Intn(5) != 0 { // 20% chance
		return
	}
	// Pick spell pool based on mob kind prefix.
	var pool []status.Kind
	for prefix, spells := range mobSpellPool {
		if strings.Contains(mobID, prefix) {
			pool = spells
			break
		}
	}
	if len(pool) == 0 {
		// Generic fallback.
		pool = []status.Kind{status.Slow, status.Poison}
	}
	kind := pool[gw.rng.Intn(len(pool))]
	if resistsMobDebuff(p, kind) {
		p.sendf("\r\n[!] %s casts %s on you -- you resist!", mobID, mobSpellNames[kind])
		return
	}
	effect := status.Effect{
		Kind:      kind,
		Potency:   10,
		ExpiresAt: now.Add(30 * time.Second),
	}
	result := p.statFX.Apply(effect)
	if result != status.ApplyRejected {
		name := mobSpellNames[kind]
		p.sendf("\r\n[!] %s casts %s on you!", mobID, name)
	}
}

func cmdRemoveDebuffs(p *player) {
	if p.inventory["echo-drop"] <= 0 {
		p.send("You need an Echo Drop to remove debuffs.")
		p.prompt()
		return
	}
	// Remove all negative (debuff) effects.
	debuffs := []status.Kind{status.Poison, status.Paralyze, status.Slow, status.Silence, status.Bind}
	removed := 0
	for _, k := range debuffs {
		if p.statFX.Has(k) {
			p.statFX.Remove(k)
			removed++
		}
	}
	p.inventory["echo-drop"]--
	if removed > 0 {
		p.sendf("Echo Drop used. %d debuff(s) removed.", removed)
	} else {
		p.send("Echo Drop used. No active debuffs to remove.")
	}
	p.prompt()
}

// resolveSpellTarget returns the target player for a spell. If targetName is empty or
// matches the caster, returns (p, ""). If it names a party member in the same zone,
// returns (member, ""). Otherwise returns (nil, errorMessage).
func resolveSpellTarget(p *player, targetName string) (*player, string) {
	if targetName == "" || targetName == p.name {
		return p, ""
	}
	for _, other := range gw.players {
		if other.name == targetName && other.zoneID == p.zoneID {
			return other, ""
		}
	}
	return nil, fmt.Sprintf("Cannot find %q in this zone.", targetName)
}

// cmdCast is the real entry point `cast <spell> [target]` dispatches to. Everything that must be
// checked BEFORE a cast even begins (universal lockout, silence, "already casting something
// else") lives here; the actual spell effect logic lives in castNow below, unchanged from before
// this file's own real cast-time work (ability.go, JOB_SPELL_SYSTEM_NORTHSTAR.md §1 Phase 1
// remainder) except for its new name. A spell with a real, non-zero cast time (spellCastTimes)
// goes through beginCast's own deferred path; everything else (every current job ability's own
// still-instant spells, general utility like invisible/sneak, and every currently-disabled job's
// content) resolves exactly as it always has, immediately.
func cmdCast(p *player, spell string, targetName string) {
	if !p.checkUniversalLockout() {
		return
	}
	if p.statFX.IsSilenced() {
		p.send("You are silenced and cannot cast spells.")
		p.prompt()
		return
	}
	if !p.checkNotCasting() {
		return
	}
	if castTime := castTimeForPlayer(p, spell); castTime > 0 {
		beginCast(p, spell, targetName, castTime)
		return
	}
	castNow(p, spell, targetName)
}

// castNow is the real, unchanged (relocated only) spell-effect switch cmdCast used to run
// directly. Still the ONLY place any of these spells' own real job-gate/MP-deduction/target-
// resolution logic lives -- ability.go's own castPreflight is a cheap, separate, EARLY check for
// the deferred-cast path only, never a substitute for what runs here.
func castNow(p *player, spell string, targetName string) {
	const mpCostInvis = 50
	const mpCostSneak = 50
	const duration = 60 * time.Second
	now := gameclock.Now()
	switch spell {
	case "invisible", "invis":
		if p.mp < mpCostInvis {
			p.sendf("Not enough MP. (need %d, have %d)", mpCostInvis, p.mp)
			p.prompt()
			return
		}
		p.mp -= mpCostInvis
		p.isInvisible = true
		p.invisExpires = now.Add(duration)
		p.sendf("You cast Invisible. (60s — sight aggro blocked. MP: %d)", p.mp)
	case "sneak":
		if p.mp < mpCostSneak {
			p.sendf("Not enough MP. (need %d, have %d)", mpCostSneak, p.mp)
			p.prompt()
			return
		}
		p.mp -= mpCostSneak
		p.isSneaking = true
		p.sneakExpires = now.Add(duration)
		p.sendf("You cast Sneak. (60s — sound aggro blocked. MP: %d)", p.mp)
	case "cure":
		// GFD-RDM-12422 ("program the real RDM abilities: POISON, FIRE, WATER, STONE, CURE,
		// BIO, DIA"): real FFXI RDM parity gap found live -- Cure was WHM-only, but RDM
		// canonically has Cure too (same real "Black Mage OR Red Mage" gate blmSpells'
		// fire/poison/stone/water already use for this exact job pairing).
		if p.jobID != job.WHM && p.jobID != job.RDM && !druCanCastLegacy(p, spell) &&
			(p.charJob == nil || (p.charJob.Sub != job.WHM && p.charJob.Sub != job.RDM)) {
			p.send("Cure requires White Mage, Red Mage or Druid job or sub-job.")
			p.prompt()
			return
		}
		tgt, errMsg := resolveSpellTarget(p, targetName)
		if tgt == nil {
			p.send(errMsg)
			p.prompt()
			return
		}
		const cureCost = 50
		if p.mp < cureCost {
			p.sendf("Not enough MP. (need %d, have %d)", cureCost, p.mp)
			p.prompt()
			return
		}
		p.mp -= cureCost
		healed := healPower(p, 100)
		tgt.hp += healed
		if tgt.hp > tgt.maxHP {
			tgt.hp = tgt.maxHP
		}
		if tgt == p {
			p.sendf("Cure: +%d HP. (HP: %d/%d  MP: %d)", healed, p.hp, p.maxHP, p.mp)
		} else {
			p.sendf("Cure on %s: +%d HP. (MP: %d)", tgt.name, healed, p.mp)
			tgt.sendf("\r\n[Cure from %s] +%d HP. HP: %d/%d", p.name, healed, tgt.hp, tgt.maxHP)
		}
	case "cure2":
		if p.jobID != job.WHM && (p.charJob == nil || p.charJob.Sub != job.WHM) {
			p.send("Cure II requires White Mage job or sub-job.")
			p.prompt()
			return
		}
		tgt, errMsg := resolveSpellTarget(p, targetName)
		if tgt == nil {
			p.send(errMsg)
			p.prompt()
			return
		}
		const cure2Cost = 80
		if p.mp < cure2Cost {
			p.sendf("Not enough MP. (need %d, have %d)", cure2Cost, p.mp)
			p.prompt()
			return
		}
		p.mp -= cure2Cost
		healed := healPower(p, 250)
		tgt.hp += healed
		if tgt.hp > tgt.maxHP {
			tgt.hp = tgt.maxHP
		}
		if tgt == p {
			p.sendf("Cure II: +%d HP. (HP: %d/%d  MP: %d)", healed, p.hp, p.maxHP, p.mp)
		} else {
			p.sendf("Cure II on %s: +%d HP. (MP: %d)", tgt.name, healed, p.mp)
			tgt.sendf("\r\n[Cure II from %s] +%d HP. HP: %d/%d", p.name, healed, tgt.hp, tgt.maxHP)
		}
	case "protect":
		if p.jobID != job.WHM && (p.charJob == nil || p.charJob.Sub != job.WHM) {
			p.send("Protect requires White Mage job or sub-job.")
			p.prompt()
			return
		}
		tgt, errMsg := resolveSpellTarget(p, targetName)
		if tgt == nil {
			p.send(errMsg)
			p.prompt()
			return
		}
		const protCost = 60
		if p.mp < protCost {
			p.sendf("Not enough MP. (need %d, have %d)", protCost, p.mp)
			p.prompt()
			return
		}
		p.mp -= protCost
		tgt.statFX.Apply(status.Effect{Kind: status.Protect, Potency: 15, ExpiresAt: now.Add(3 * time.Minute)})
		if tgt == p {
			p.sendf("Protect: physical defense +15 for 3m. MP: %d", p.mp)
		} else {
			p.sendf("Protect on %s: physical defense +15 for 3m. MP: %d", tgt.name, p.mp)
			tgt.sendf("\r\n[Protect from %s] Physical defense +15 for 3m.", p.name)
		}
	case "shell":
		if p.jobID != job.WHM && (p.charJob == nil || p.charJob.Sub != job.WHM) {
			p.send("Shell requires White Mage job or sub-job.")
			p.prompt()
			return
		}
		tgt, errMsg := resolveSpellTarget(p, targetName)
		if tgt == nil {
			p.send(errMsg)
			p.prompt()
			return
		}
		const shellCost = 60
		if p.mp < shellCost {
			p.sendf("Not enough MP. (need %d, have %d)", shellCost, p.mp)
			p.prompt()
			return
		}
		p.mp -= shellCost
		tgt.statFX.Apply(status.Effect{Kind: status.Shell, Potency: 15, ExpiresAt: now.Add(3 * time.Minute)})
		if tgt == p {
			p.sendf("Shell: magic defense +15 for 3m. MP: %d", p.mp)
		} else {
			p.sendf("Shell on %s: magic defense +15 for 3m. MP: %d", tgt.name, p.mp)
			tgt.sendf("\r\n[Shell from %s] Magic defense +15 for 3m.", p.name)
		}
	case "haste":
		if p.jobID != job.WHM && (p.charJob == nil || p.charJob.Sub != job.WHM) {
			p.send("Haste requires White Mage job or sub-job.")
			p.prompt()
			return
		}
		tgt, errMsg := resolveSpellTarget(p, targetName)
		if tgt == nil {
			p.send(errMsg)
			p.prompt()
			return
		}
		const hasteCost = 75
		if p.mp < hasteCost {
			p.sendf("Not enough MP. (need %d, have %d)", hasteCost, p.mp)
			p.prompt()
			return
		}
		p.mp -= hasteCost
		tgt.statFX.Apply(status.Effect{Kind: status.Haste, Potency: 15, ExpiresAt: now.Add(3 * time.Minute)})
		if tgt == p {
			p.sendf("Haste: attack speed +15%% for 3m. MP: %d", p.mp)
		} else {
			p.sendf("Haste on %s: attack speed +15%% for 3m. MP: %d", tgt.name, p.mp)
			tgt.sendf("\r\n[Haste from %s] Attack speed +15%% for 3m.", p.name)
		}
	case "regen":
		if p.jobID != job.WHM && !druCanCastLegacy(p, spell) && (p.charJob == nil || p.charJob.Sub != job.WHM) {
			p.send("Regen requires White Mage or Druid job or sub-job.")
			p.prompt()
			return
		}
		tgt, errMsg := resolveSpellTarget(p, targetName)
		if tgt == nil {
			p.send(errMsg)
			p.prompt()
			return
		}
		const regenCost = 40
		if p.mp < regenCost {
			p.sendf("Not enough MP. (need %d, have %d)", regenCost, p.mp)
			p.prompt()
			return
		}
		p.mp -= regenCost
		tgt.statFX.Apply(status.Effect{Kind: status.Regen, Potency: 5, ExpiresAt: now.Add(3 * time.Minute)})
		if tgt == p {
			p.sendf("Regen: +5 HP/tick for 3m. MP: %d", p.mp)
		} else {
			p.sendf("Regen on %s: +5 HP/tick for 3m. MP: %d", tgt.name, p.mp)
			tgt.sendf("\r\n[Regen from %s] +5 HP/tick for 3m.", p.name)
		}
	case "refresh":
		if p.jobID != job.RDM && p.jobID != job.WHM && (p.charJob == nil || (p.charJob.Sub != job.RDM && p.charJob.Sub != job.WHM)) {
			p.send("Refresh requires Red Mage or White Mage job or sub-job.")
			p.prompt()
			return
		}
		tgt, errMsg := resolveSpellTarget(p, targetName)
		if tgt == nil {
			p.send(errMsg)
			p.prompt()
			return
		}
		const refreshCost = 50
		if p.mp < refreshCost {
			p.sendf("Not enough MP. (need %d, have %d)", refreshCost, p.mp)
			p.prompt()
			return
		}
		p.mp -= refreshCost
		tgt.statFX.Apply(status.Effect{Kind: status.Refresh, Potency: 3, ExpiresAt: now.Add(3 * time.Minute)})
		if tgt == p {
			p.sendf("Refresh: +3 MP/tick for 3m. MP: %d", p.mp)
		} else {
			p.sendf("Refresh on %s: +3 MP/tick for 3m. MP: %d", tgt.name, p.mp)
			tgt.sendf("\r\n[Refresh from %s] +3 MP/tick for 3m.", p.name)
		}
	case "dia":
		// Dia: debuff DoT on target mob (Poison equivalent — applied to combat target)
		// GFD-RDM-12422: same real FFXI RDM parity gap as Cure above -- Dia is a real,
		// canonical RDM enfeeble too, not WHM-exclusive.
		if p.jobID != job.WHM && p.jobID != job.RDM &&
			(p.charJob == nil || (p.charJob.Sub != job.WHM && p.charJob.Sub != job.RDM)) {
			p.send("Dia requires White Mage or Red Mage job or sub-job.")
			p.prompt()
			return
		}
		if p.combat.TargetMobID == "" {
			p.send("No target. Use 'target <mob>' first.")
			p.prompt()
			return
		}
		const diaCost = 30
		if p.mp < diaCost {
			p.sendf("Not enough MP. (need %d, have %d)", diaCost, p.mp)
			p.prompt()
			return
		}
		reg := gw.mobRegs[p.zoneID]
		m, ok := reg.Get(p.combat.TargetMobID)
		if !ok || m.HP <= 0 {
			p.send("Your target is dead or gone.")
			p.prompt()
			return
		}
		p.mp -= diaCost
		// Apply Dia as a mild DoT: 2 HP/tick for 1 minute on the mob. Real fix (2026-08-04,
		// same class of bug as cmdCastBlackMagic's own doc comment): routed through reg.Hit
		// instead of a direct m.HP mutation so this also properly aggros the mob.
		mobID := p.combat.TargetMobID
		res, _, err := reg.Hit(mobID, p.slot, 5) // immediate tick damage
		if err != nil {
			p.send("Your target is dead or gone.")
			p.prompt()
			return
		}
		p.sendf("Dia: -%d HP on %s. (mob HP: %d/%d  MP: %d)", res.Dealt, m.Kind, m.HP, m.MaxHP, p.mp)
		if res.Died {
			p.send("  The creature falls!")
			p.combat.TargetMobID = ""
			resolveKill(p, m, reg, now)
		}
	case "poison", "bio", "distract", "frazzle",
		"fire", "fire2", "fire3",
		"blizzard", "blizzard2", "blizzard3",
		"thunder", "thunder2", "thunder3",
		"stone", "stone2", "stone3",
		"water", "water2", "water3",
		"aero", "aero2", "aero3":
		cmdCastBlackMagic(p, spell)
	case "march", "paeon", "ballad", "minne", "carol", "mambo":
		cmdCastBardSong(p, spell)
	case "teleport-meadow", "teleport-hills", "teleport-caves", "teleport-swamp",
		"tele-meadow", "tele-hills", "tele-caves", "tele-swamp":
		cmdCastTeleport(p, spell)
	case "drain", "aspir", "absorb-str", "absorb-dex", "absorb-vit", "absorb-int", "absorb-mnd":
		cmdCastDarkMagic(p, spell)
	case "katon", "suiton", "doton", "raiton", "hyoton", "huton",
		"katon2", "suiton2", "doton2", "raiton2", "hyoton2", "huton2":
		cmdNinjutsu(p, spell)
	case "flash", "sentinel", "rampart", "holy", "banish", "banish2":
		cmdCastPaladinMagic(p, spell)
	default:
		if e, ok := kitByID[spell]; ok && e.Kind == kitSpell {
			runKit(p, e, targetName, false)
			return
		}
		p.sendf("Unknown spell %q. Type `spells` for your list. Classic: invisible, sneak, cure/cure2, protect, shell, haste, regen, refresh, dia, poison, fire/blizzard/thunder/stone/water/aero [I-III], march/paeon/ballad/minne/carol/mambo, teleport-meadow/hills/caves/swamp, drain, aspir, absorb-str/dex/vit/int/mnd", spell)
	}
	p.prompt()
}

func cmdCastPaladinMagic(p *player, spell string) {
	if p.jobID != job.PLD && (p.charJob == nil || p.charJob.Sub != job.PLD) {
		p.sendf("%s requires Paladin job or sub-job.", spell)
		p.prompt()
		return
	}
	if p.statFX.IsSilenced() {
		p.send("You are silenced and cannot cast spells.")
		p.prompt()
		return
	}
	now := gameclock.Now()
	switch spell {
	case "flash":
		const flashCost = 40
		if p.mp < flashCost {
			p.sendf("Not enough MP. (need %d, have %d)", flashCost, p.mp)
			p.prompt()
			return
		}
		if p.combat.TargetMobID == "" {
			p.send("No target. Use 'target <mob>' first.")
			p.prompt()
			return
		}
		reg := gw.mobRegs[p.zoneID]
		m, ok := reg.Get(p.combat.TargetMobID)
		if !ok || m.HP <= 0 {
			p.send("Your target is dead or gone.")
			p.prompt()
			return
		}
		p.mp -= flashCost
		// Flash: massive enmity spike (1500 CE) — forces mob to target this PLD.
		if gw.mobEnmity[p.combat.TargetMobID] == nil {
			gw.mobEnmity[p.combat.TargetMobID] = enmity.NewTable()
		}
		gw.mobEnmity[p.combat.TargetMobID].Add(p.slot, 1500)
		p.sendf("Flash: %s is blinded and enraged! (massive enmity spike. MP: %d)", m.Kind, p.mp)
		_ = now
	case "sentinel":
		const sentinelCost = 50
		if p.mp < sentinelCost {
			p.sendf("Not enough MP. (need %d, have %d)", sentinelCost, p.mp)
			p.prompt()
			return
		}
		p.mp -= sentinelCost
		p.statFX.Apply(status.Effect{Kind: status.Protect, Potency: 30, ExpiresAt: now.Add(30 * time.Second)})
		p.sendf("Sentinel: physical defense +30 for 30s. MP: %d", p.mp)
	case "rampart":
		const rampartCost = 70
		if p.mp < rampartCost {
			p.sendf("Not enough MP. (need %d, have %d)", rampartCost, p.mp)
			p.prompt()
			return
		}
		p.mp -= rampartCost
		expires := now.Add(30 * time.Second)
		count := 0
		for _, other := range gw.players {
			if other.zoneID != p.zoneID {
				continue
			}
			other.statFX.Apply(status.Effect{Kind: status.Protect, Potency: 20, ExpiresAt: expires})
			if other != p {
				other.sendf("\r\n[Rampart from %s] Physical defense +20 for 30s.", p.name)
			}
			count++
		}
		p.sendf("Rampart: physical defense +20 to %d players for 30s. MP: %d", count, p.mp)
	case "holy":
		const holyCost = 80
		if p.mp < holyCost {
			p.sendf("Not enough MP. (need %d, have %d)", holyCost, p.mp)
			p.prompt()
			return
		}
		if p.combat.TargetMobID == "" {
			p.send("No target. Use 'target <mob>' first.")
			p.prompt()
			return
		}
		reg := gw.mobRegs[p.zoneID]
		m, ok := reg.Get(p.combat.TargetMobID)
		if !ok || m.HP <= 0 {
			p.send("Your target is dead or gone.")
			p.prompt()
			return
		}
		p.mp -= holyCost
		dmg := 200
		if dmg > m.HP {
			dmg = m.HP
		}
		m.HP -= dmg
		p.sendf("Holy: %d light damage on %s. (mob HP: %d/%d  MP: %d)", dmg, m.Kind, m.HP, m.MaxHP, p.mp)
		if m.HP <= 0 {
			m.State = mob.StateDead
			p.send("  The creature falls!")
			p.combat.TargetMobID = ""
			resolveKill(p, m, reg, now)
		}
	case "banish":
		const banishCost = 45
		if p.mp < banishCost {
			p.sendf("Not enough MP. (need %d, have %d)", banishCost, p.mp)
			p.prompt()
			return
		}
		if p.combat.TargetMobID == "" {
			p.send("No target. Use 'target <mob>' first.")
			p.prompt()
			return
		}
		reg := gw.mobRegs[p.zoneID]
		m, ok := reg.Get(p.combat.TargetMobID)
		if !ok || m.HP <= 0 {
			p.send("Your target is dead or gone.")
			p.prompt()
			return
		}
		p.mp -= banishCost
		dmg := 80
		if dmg > m.HP {
			dmg = m.HP
		}
		m.HP -= dmg
		p.sendf("Banish: %d light damage on %s. (mob HP: %d/%d  MP: %d)", dmg, m.Kind, m.HP, m.MaxHP, p.mp)
		if m.HP <= 0 {
			m.State = mob.StateDead
			p.send("  The creature falls!")
			p.combat.TargetMobID = ""
			resolveKill(p, m, reg, now)
		}
	case "banish2":
		const banish2Cost = 90
		if p.mp < banish2Cost {
			p.sendf("Not enough MP. (need %d, have %d)", banish2Cost, p.mp)
			p.prompt()
			return
		}
		if p.combat.TargetMobID == "" {
			p.send("No target. Use 'target <mob>' first.")
			p.prompt()
			return
		}
		reg := gw.mobRegs[p.zoneID]
		m, ok := reg.Get(p.combat.TargetMobID)
		if !ok || m.HP <= 0 {
			p.send("Your target is dead or gone.")
			p.prompt()
			return
		}
		p.mp -= banish2Cost
		dmg := 190
		if dmg > m.HP {
			dmg = m.HP
		}
		m.HP -= dmg
		p.sendf("Banish II: %d light damage on %s. (mob HP: %d/%d  MP: %d)", dmg, m.Kind, m.HP, m.MaxHP, p.mp)
		if m.HP <= 0 {
			m.State = mob.StateDead
			p.send("  The creature falls!")
			p.combat.TargetMobID = ""
			resolveKill(p, m, reg, now)
		}
	}
	p.prompt()
}

type ninjutsuDef struct {
	Name    string
	MPCost  int
	BaseDmg int
	Element string
}

var ninjutsuSpells = map[string]ninjutsuDef{
	"katon":   {Name: "Katon: Ichi", MPCost: 25, BaseDmg: 40, Element: "Fire"},
	"katon2":  {Name: "Katon: Ni", MPCost: 55, BaseDmg: 95, Element: "Fire"},
	"suiton":  {Name: "Suiton: Ichi", MPCost: 25, BaseDmg: 38, Element: "Water"},
	"suiton2": {Name: "Suiton: Ni", MPCost: 55, BaseDmg: 90, Element: "Water"},
	"doton":   {Name: "Doton: Ichi", MPCost: 25, BaseDmg: 36, Element: "Earth"},
	"doton2":  {Name: "Doton: Ni", MPCost: 55, BaseDmg: 85, Element: "Earth"},
	"raiton":  {Name: "Raiton: Ichi", MPCost: 28, BaseDmg: 45, Element: "Lightning"},
	"raiton2": {Name: "Raiton: Ni", MPCost: 60, BaseDmg: 108, Element: "Lightning"},
	"hyoton":  {Name: "Hyoton: Ichi", MPCost: 25, BaseDmg: 37, Element: "Ice"},
	"hyoton2": {Name: "Hyoton: Ni", MPCost: 55, BaseDmg: 87, Element: "Ice"},
	"huton":   {Name: "Huton: Ichi", MPCost: 25, BaseDmg: 35, Element: "Wind"},
	"huton2":  {Name: "Huton: Ni", MPCost: 55, BaseDmg: 82, Element: "Wind"},
}

func cmdNinjutsu(p *player, spell string) {
	def, ok := ninjutsuSpells[spell]
	if !ok {
		p.sendf("Unknown ninjutsu: %q", spell)
		p.prompt()
		return
	}
	if p.jobID != job.NIN && (p.charJob == nil || p.charJob.Sub != job.NIN) {
		p.sendf("%s requires Ninja job or sub-job.", def.Name)
		p.prompt()
		return
	}
	if p.statFX.IsSilenced() {
		p.send("You are silenced and cannot perform ninjutsu.")
		p.prompt()
		return
	}
	if p.combat.TargetMobID == "" {
		p.send("No target. Use 'target <mob>' first.")
		p.prompt()
		return
	}
	if p.mp < def.MPCost {
		p.sendf("Not enough MP. (need %d, have %d)", def.MPCost, p.mp)
		p.prompt()
		return
	}
	reg := gw.mobRegs[p.zoneID]
	m, ok2 := reg.Get(p.combat.TargetMobID)
	if !ok2 || m.HP <= 0 {
		p.send("Your target is dead or gone.")
		p.prompt()
		return
	}
	p.mp -= def.MPCost
	// DEX scaling: +1 dmg per DEX above 10 (like INT for BLM)
	dexBonus := 0
	if p.charJob != nil {
		if stats, err := p.charJob.CombinedStats(); err == nil {
			if stats.DEX > 10 {
				dexBonus = stats.DEX - 10
			}
		}
	}
	dmg := def.BaseDmg + dexBonus
	if dmg > m.HP {
		dmg = m.HP
	}
	m.HP -= dmg
	now := gameclock.Now()
	p.sendf("%s: %d %s damage. (mob HP: %d/%d  MP: %d)", def.Name, dmg, def.Element, m.HP, m.MaxHP, p.mp)
	if m.HP <= 0 {
		m.State = mob.StateDead
		p.send("  The creature falls!")
		p.combat.TargetMobID = ""
		resolveKill(p, m, reg, now)
	}
	p.prompt()
}

// cmdCastDarkMagic handles DRK/RDM dark magic: Drain, Aspir, Absorb-*
func cmdCastDarkMagic(p *player, spell string) {
	if p.jobID != job.DRK && p.jobID != job.RDM &&
		(p.charJob == nil || (p.charJob.Sub != job.DRK && p.charJob.Sub != job.RDM)) {
		p.sendf("%s requires Dark Knight or Red Mage job or sub-job.", spell)
		p.prompt()
		return
	}
	if p.statFX.IsSilenced() {
		p.send("You are silenced and cannot cast spells.")
		p.prompt()
		return
	}
	if p.combat.TargetMobID == "" {
		p.send("No target. Use 'target <mob>' first.")
		p.prompt()
		return
	}
	reg := gw.mobRegs[p.zoneID]
	m, ok := reg.Get(p.combat.TargetMobID)
	if !ok || m.HP <= 0 {
		p.send("Your target is dead or gone.")
		p.prompt()
		return
	}
	now := gameclock.Now()
	switch spell {
	case "drain":
		const drainCost = 50
		if p.mp < drainCost {
			p.sendf("Not enough MP. (need %d, have %d)", drainCost, p.mp)
			p.prompt()
			return
		}
		p.mp -= drainCost
		dmg := 80
		if dmg > m.HP {
			dmg = m.HP
		}
		m.HP -= dmg
		p.hp += dmg
		if p.hp > p.maxHP {
			p.hp = p.maxHP
		}
		p.sendf("Drain: -%d HP on %s, +%d HP to you. (HP: %d/%d  MP: %d)", dmg, m.Kind, dmg, p.hp, p.maxHP, p.mp)
	case "aspir":
		const aspirCost = 40
		if p.mp < aspirCost {
			p.sendf("Not enough MP. (need %d, have %d)", aspirCost, p.mp)
			p.prompt()
			return
		}
		p.mp -= aspirCost
		// Drain MP from mob (mob MP represented symbolically as current HP/10)
		absorbed := m.HP / 10
		if absorbed < 5 {
			absorbed = 5
		}
		if absorbed > 60 {
			absorbed = 60
		}
		m.HP -= absorbed / 5 // small HP damage
		if m.HP < 0 {
			m.HP = 0
		}
		p.mp += absorbed
		if p.mp > p.maxMP {
			p.mp = p.maxMP
		}
		p.sendf("Aspir: absorbed %d MP from %s. (MP: %d/%d)", absorbed, m.Kind, p.mp, p.maxMP)
	case "absorb-str", "absorb-dex", "absorb-vit", "absorb-int", "absorb-mnd":
		const absorbCost = 45
		if p.mp < absorbCost {
			p.sendf("Not enough MP. (need %d, have %d)", absorbCost, p.mp)
			p.prompt()
			return
		}
		p.mp -= absorbCost
		stat := strings.TrimPrefix(spell, "absorb-")
		dmg := 10 // absorbed stat → symbolic HP damage on mob
		if dmg > m.HP {
			dmg = m.HP
		}
		m.HP -= dmg
		p.sendf("Absorb-%s: drained %s from %s, -%d HP. (MP: %d)", strings.ToUpper(stat), strings.ToUpper(stat), m.Kind, dmg, p.mp)
	}
	if m.HP <= 0 {
		m.State = mob.StateDead
		p.send("  The creature falls!")
		p.combat.TargetMobID = ""
		resolveKill(p, m, reg, now)
	}
	p.prompt()
}

// cmdDungeons (GFD-993944, "have a dungeons button lets us select dungeon from a list"): real,
// bare-bones listing of the 8 real named dungeons (DUNGEON_NORTHSTAR.md §7), no job gate, no
// cost -- same "any player can just go" framing the founder's own "gameplay working... basic
// combat... super bare bones" ask implies.
func cmdDungeons(p *player) {
	p.send("Dungeons:")
	for i, d := range mob.DungeonRoster {
		band := ""
		if i < len(mob.DungeonLevelBands) {
			band = fmt.Sprintf("  (Lv %d-%d, six rooms)", mob.DungeonLevelBands[i][0], mob.DungeonLevelBands[i][1])
		}
		p.sendf("  %d. %s%s", i+1, d.Name, band)
	}
	p.send("Use 'dungeon-enter <number>' to travel.")
	p.prompt()
}

// cmdDungeonEnter: travels the player into one of the 8 real, persistently-populated dungeon
// zones registered in world init (dungeonZoneBase+i, see that block's own doc comment for why
// this runs through apps2/mud rather than apps2/server-go). Same real transfer shape
// cmdCastTeleport/cmdCastTravel already use (zoneMgr.Transfer, zoneID/pos update, syncChatSession,
// cmdLook) -- deliberately no job/MP gate, matching this ask's own "bare bones" framing.
func cmdDungeonEnter(p *player, arg string) {
	n, err := strconv.Atoi(strings.TrimSpace(arg))
	if err != nil || n < 1 || n > len(mob.DungeonRoster) {
		p.sendf("Unknown dungeon %q. Use 'dungeons' to see the real list (1-%d).", arg, len(mob.DungeonRoster))
		p.prompt()
		return
	}
	dest := dungeonZoneBase + (n - 1)
	destZone, ok := gw.zoneMgr.Get(dest)
	if !ok {
		p.sendf("Dungeon %d isn't available right now.", n)
		p.prompt()
		return
	}
	broadcastZoneNoLock(p.zoneID, fmt.Sprintf("%s heads into a dungeon.", p.name), p.slot)
	transferZone(p, dest)
	p.combat.TargetMobID = ""
	p.zoneID = dest
	p.atlas.Visit(dest)
	p.pos = mob.Pos{X: destZone.SpawnX, Y: destZone.SpawnY, Z: destZone.SpawnZ}
	syncChatSession(p)
	p.sendf("You enter %s.", destZone.Name)
	broadcastZoneNoLock(dest, fmt.Sprintf("%s arrives.", p.name), p.slot)
	cmdLook(p)
}

var teleportSpells = map[string]int{
	"teleport-meadow": 0, "tele-meadow": 0,
	"teleport-hills": 1, "tele-hills": 1,
	"teleport-caves": 2, "tele-caves": 2,
	"teleport-swamp": 3, "tele-swamp": 3,
}

func cmdCastTeleport(p *player, spell string) {
	dest, ok := teleportSpells[spell]
	if !ok {
		p.sendf("Unknown teleport spell: %q", spell)
		p.prompt()
		return
	}
	if p.jobID != job.WHM && (p.charJob == nil || p.charJob.Sub != job.WHM) {
		p.send("Teleport spells require White Mage job or sub-job.")
		p.prompt()
		return
	}
	if p.statFX.IsSilenced() {
		p.send("You are silenced and cannot cast spells.")
		p.prompt()
		return
	}
	const teleCost = 100
	if p.mp < teleCost {
		p.sendf("Not enough MP. (need %d, have %d)", teleCost, p.mp)
		p.prompt()
		return
	}
	p.mp -= teleCost
	// Execute teleport.
	p.combat.TargetMobID = ""
	transferZone(p, dest)
	p.zoneID = dest
	p.atlas.Visit(dest)
	destZone, _ := gw.zoneMgr.Get(dest)
	p.pos = mob.Pos{X: destZone.SpawnX, Y: destZone.SpawnY, Z: destZone.SpawnZ}
	syncChatSession(p)
	p.sendf("Teleport! You appear in %s. (MP: %d)", zoneName(dest), p.mp)
	broadcastZoneNoLock(dest, fmt.Sprintf("%s appears in a flash of light.", p.name), p.slot)
	cmdLook(p)
}

// bardSongDef describes a Bard song's zone-wide effect.
type bardSongDef struct {
	Name    string
	MPCost  int
	Kind    status.Kind
	Potency int
	Desc    string
}

var bardSongs = map[string]bardSongDef{
	"march":  {Name: "Advancing March", MPCost: 40, Kind: status.Haste, Potency: 10, Desc: "attack speed +10%% to all"},
	"paeon":  {Name: "Army's Paeon", MPCost: 35, Kind: status.Regen, Potency: 4, Desc: "+4 HP/tick to all"},
	"ballad": {Name: "Mage's Ballad", MPCost: 40, Kind: status.Refresh, Potency: 3, Desc: "+3 MP/tick to all"},
	"minne":  {Name: "Knight's Minne", MPCost: 45, Kind: status.Protect, Potency: 12, Desc: "physical defense +12 to all"},
	"carol":  {Name: "Ice Carol", MPCost: 45, Kind: status.Shell, Potency: 12, Desc: "magic defense +12 to all"},
	"mambo":  {Name: "Chocobo Mambo", MPCost: 30, Kind: status.Haste, Potency: 5, Desc: "light haste +5%% to all (50% efficacy)"},
}

func cmdCastBardSong(p *player, song string) {
	def, ok := bardSongs[song]
	if !ok {
		p.sendf("Unknown song: %q", song)
		p.prompt()
		return
	}
	if p.jobID != job.BRD && (p.charJob == nil || p.charJob.Sub != job.BRD) {
		p.sendf("%s requires Bard job or sub-job.", def.Name)
		p.prompt()
		return
	}
	if p.statFX.IsSilenced() {
		p.send("You are silenced and cannot sing.")
		p.prompt()
		return
	}
	if p.mp < def.MPCost {
		p.sendf("Not enough MP. (need %d, have %d)", def.MPCost, p.mp)
		p.prompt()
		return
	}
	p.mp -= def.MPCost
	now := gameclock.Now()
	expires := now.Add(3 * time.Minute)
	count := 0
	for _, other := range gw.players {
		if other.zoneID != p.zoneID {
			continue
		}
		other.statFX.Apply(status.Effect{Kind: def.Kind, Potency: def.Potency, ExpiresAt: expires})
		if other != p {
			other.sendf("\r\n[Song: %s from %s] %s (3m)", def.Name, p.name, def.Desc)
		}
		count++
	}
	p.sendf("%s: %s (3m, %d players affected). MP: %d", def.Name, def.Desc, count, p.mp)
	p.prompt()
}

// cmdAssassinVenom (GFD-JOB-244122, "can cast aoe buffs like a bard for different poisons that
// have different impacts on the different mob types"): real AoE Poison-element damage against
// every real, currently-alive mob in the caster's own zone -- the first real AoE nuke in this
// codebase (every existing BLM/RDM spell is single-target-only, cmdCastBlackMagic). Real, honest,
// simple "different impact per mob type" rule, not a new resistance-typing system: mobs tagged
// with the real, existing `mob.KindSkeleton` (this codebase's one real undead-flavored kind)
// resist it heavily, matching FFXI's own real "undead resist poison" convention; every other
// kind takes the full amount. Damage scales off the caster's own real DEX (the "DD" stat ASN's
// own job.go stat curve leans into), same pattern cmdCastBlackMagic uses INT for.
func cmdAssassinVenom(p *player) {
	dexBonus := 0
	if p.charJob != nil {
		if stats, err := p.charJob.CombinedStats(); err == nil && stats.DEX > 10 {
			dexBonus = stats.DEX - 10
		}
	}
	baseDmg := 35 + dexBonus
	reg := gw.mobRegs[p.zoneID]
	if reg == nil {
		p.send("Venom fizzles -- nothing here to poison.")
		p.prompt()
		return
	}
	now := gameclock.Now()
	hitCount := 0
	for _, mobID := range reg.All() {
		m, ok := reg.Get(mobID)
		if !ok || m.HP <= 0 {
			continue
		}
		dmg := baseDmg
		if strings.Contains(strings.ToLower(m.Kind), mob.KindSkeleton) {
			dmg = dmg / 5 // real, simple undead-resist-poison rule, matching FFXI's own convention
		}
		res, _, err := reg.Hit(mobID, p.slot, dmg)
		if err != nil {
			continue
		}
		hitCount++
		if res.Died {
			p.sendf("  %s succumbs to the venom!", m.Kind)
			resolveKill(p, m, reg, now)
		}
	}
	if hitCount == 0 {
		p.send("Venom! No real targets in range.")
	} else {
		p.sendf("Venom! Poison damage dealt to %d creature(s) in the zone.", hitCount)
	}
	p.prompt()
}

// cmdAssassinSiphon (GFD-JOB-244122, the real "sustain"/"mp regen affordances" half, "sorta
// like DNC"): a real MP-regen support JA, same real mechanism (status.Refresh) Bard's own
// Mage's Ballad already uses -- applied to the caster and every other real player in the same
// zone, same "aoe buff like a bard" framing the founder's own wording asked for, just as a real
// job ability instead of a song. No MP cost, matching every other real self-buff JA in this
// file (chakra/boost/convert all have none).
func cmdAssassinSiphon(p *player) {
	expires := gameclock.Now().Add(3 * time.Minute)
	count := 0
	for _, other := range gw.players {
		if other.zoneID != p.zoneID {
			continue
		}
		other.statFX.Apply(status.Effect{Kind: status.Refresh, Potency: 3, ExpiresAt: expires})
		if other != p {
			other.sendf("\r\n[Siphon from %s] +3 MP/tick to all in zone (3m)", p.name)
		}
		count++
	}
	p.sendf("Siphon! +3 MP/tick to all in zone (3m, %d players affected).", count)
	p.prompt()
}

// blmSpellDef defines a black magic nuke spell.
type blmSpellDef struct {
	MPCost  int
	BaseDmg int // base damage before INT scaling
	Element string
}

var blmSpells = map[string]blmSpellDef{
	// Poison (2026-08-04, founder, live: "implement blm with a starter fireball and poison
	// spells") -- BLM's second starter nuke alongside fire, same tier-1 MP cost/damage band.
	// Real FFXI has no player-castable "Poison" nuke for BLM (Bio is the closest DoT-nuke
	// analog); this repo's own dia/mob-Poison precedent already treats Poison as this game's
	// real elemental-DoT idiom (server/mob/worm.go carries it, WHM's dia is described as its own
	// "Poison equivalent"), so this keeps that same real, already-established convention rather
	// than inventing a new element from scratch.
	"poison": {MPCost: 30, BaseDmg: 50, Element: "Poison"},
	// bio/distract/frazzle (GFD-AF-01939, founder real-time: "hallucinaate the RDM skills gimme
	// some random ones it doesnt have to toally work they can all be copy paste of poison as
	// long as they call their own fucnctions") -- real FFXI Red Mage enfeeble/DoT spell names,
	// mechanically identical to Poison on purpose per the founder's own explicit instruction;
	// real, deliberate content-stub, not a bug. Each gets its own real spell-name entry (and its
	// own case in cmdCast's own switch below), so they're real, independently castable spells,
	// not literal aliases of "poison" -- just sharing its exact numbers for now.
	"bio":       {MPCost: 30, BaseDmg: 50, Element: "Poison"},
	"distract":  {MPCost: 30, BaseDmg: 50, Element: "Poison"},
	"frazzle":   {MPCost: 30, BaseDmg: 50, Element: "Poison"},
	"fire":      {MPCost: 30, BaseDmg: 50, Element: "Fire"},
	"fire2":     {MPCost: 65, BaseDmg: 130, Element: "Fire"},
	"fire3":     {MPCost: 120, BaseDmg: 260, Element: "Fire"},
	"blizzard":  {MPCost: 30, BaseDmg: 45, Element: "Ice"},
	"blizzard2": {MPCost: 65, BaseDmg: 115, Element: "Ice"},
	"blizzard3": {MPCost: 120, BaseDmg: 230, Element: "Ice"},
	"thunder":   {MPCost: 35, BaseDmg: 60, Element: "Lightning"},
	"thunder2":  {MPCost: 75, BaseDmg: 155, Element: "Lightning"},
	"thunder3":  {MPCost: 140, BaseDmg: 310, Element: "Lightning"},
	"stone":     {MPCost: 25, BaseDmg: 40, Element: "Earth"},
	"stone2":    {MPCost: 55, BaseDmg: 100, Element: "Earth"},
	"stone3":    {MPCost: 100, BaseDmg: 200, Element: "Earth"},
	"water":     {MPCost: 28, BaseDmg: 42, Element: "Water"},
	"water2":    {MPCost: 60, BaseDmg: 110, Element: "Water"},
	"water3":    {MPCost: 110, BaseDmg: 220, Element: "Water"},
	"aero":      {MPCost: 27, BaseDmg: 38, Element: "Wind"},
	"aero2":     {MPCost: 58, BaseDmg: 105, Element: "Wind"},
	"aero3":     {MPCost: 105, BaseDmg: 210, Element: "Wind"},
}

func cmdCastBlackMagic(p *player, spell string) {
	def, ok := blmSpells[spell]
	if !ok {
		p.sendf("Unknown black magic spell: %q", spell)
		p.prompt()
		return
	}
	if p.jobID != job.BLM && p.jobID != job.RDM && !druCanCastLegacy(p, spell) &&
		(p.charJob == nil || (p.charJob.Sub != job.BLM && p.charJob.Sub != job.RDM)) {
		if druLegacySpells[spell] {
			p.sendf("%s requires Black Mage, Red Mage or Druid job or sub-job.", def.Element)
		} else {
			p.sendf("%s requires Black Mage or Red Mage job or sub-job.", def.Element)
		}
		p.prompt()
		return
	}
	if p.statFX.IsSilenced() {
		p.send("You are silenced and cannot cast spells.")
		p.prompt()
		return
	}
	if p.combat.TargetMobID == "" {
		p.send("No target. Use 'target <mob>' first.")
		p.prompt()
		return
	}
	if p.mp < def.MPCost {
		p.sendf("Not enough MP. (need %d, have %d)", def.MPCost, p.mp)
		p.prompt()
		return
	}
	reg := gw.mobRegs[p.zoneID]
	m, ok2 := reg.Get(p.combat.TargetMobID)
	if !ok2 || m.HP <= 0 {
		p.send("Your target is dead or gone.")
		p.prompt()
		return
	}
	p.mp -= def.MPCost
	// INT scales damage: +1 damage per INT point above 10.
	intBonus := 0
	if st := playerCombatStats(p); st.INT > 10 {
		intBonus = st.INT - 10
	}
	dmg := spellPower(p, def.BaseDmg+intBonus, def.Element)
	// Real fix (2026-08-04, founder, live: "ensure spell casting works on the worms and puts
	// them into combat") -- this used to mutate m.HP directly and hand-roll its own death check,
	// silently bypassing reg.Hit (server/mob/mob.go), the ONLY real path that sets AggroSlot/
	// StatePursuing and fires EvtMobAggro. cmdWS (this file, weapon skills) already establishes
	// the real precedent for going through reg.Hit instead. Every BLM nuke was silently exempt
	// from mob aggro before this -- a worm being nuked from outside its own real AggroRange never
	// noticed the caster at all, unlike melee (cmdAttack) or weapon skills, both real combat.
	mobID := p.combat.TargetMobID
	res, _, err := reg.Hit(mobID, p.slot, dmg)
	if err != nil {
		p.sendf("Your target is dead or gone.")
		p.prompt()
		return
	}
	now := gameclock.Now()
	p.sendf("%s: %d %s damage on %s. (mob HP: %d/%d  MP: %d)",
		def.Element, res.Dealt, def.Element, m.Kind, m.HP, m.MaxHP, p.mp)
	if res.Died {
		p.send("  The creature falls!")
		p.combat.TargetMobID = ""
		resolveKill(p, m, reg, now)
	}
	p.prompt()
}

func cmdTarget(p *player, query string) {
	reg := gw.mobRegs[p.zoneID]
	ids := reg.All()
	query = strings.ToLower(query)
	var found *mob.Mob
	for _, id := range ids {
		m, ok := reg.Get(id)
		if !ok || m.HP <= 0 {
			continue
		}
		if strings.Contains(strings.ToLower(m.Kind), query) || strings.Contains(strings.ToLower(m.ID), query) {
			found = m
			break
		}
	}
	if found == nil {
		p.sendf("No mob matching %q found in this zone.", query)
		p.prompt()
		return
	}
	p.combat.TargetMobID = found.ID
	hpPct := 0
	if found.MaxHP > 0 {
		hpPct = found.HP * 100 / found.MaxHP
	}
	bar := hpBar(hpPct, 20)
	p.sendf("Target: %s (HP: %s %d%%)", found.Kind, bar, hpPct)
	p.prompt()
}

func hpBar(pct, width int) string {
	filled := pct * width / 100
	if filled > width {
		filled = width
	}
	return "[" + strings.Repeat("█", filled) + strings.Repeat("░", width-filled) + "]"
}

func cmdBank(p *player, args []string) {
	if len(args) == 0 {
		balance := gw.bankBySlot[p.slot]
		p.sendf("Bank balance: %d flow  (wallet: %d flow)", balance, p.flow)
		p.prompt()
		return
	}
	switch args[0] {
	case "balance":
		balance := gw.bankBySlot[p.slot]
		p.sendf("Bank balance: %d flow  (wallet: %d flow)", balance, p.flow)
	case "deposit":
		if len(args) < 2 {
			p.send("Usage: bank deposit <amount>")
			p.prompt()
			return
		}
		amount := 0
		fmt.Sscanf(args[1], "%d", &amount)
		if amount <= 0 || amount > p.flow {
			p.sendf("Cannot deposit %d flow (wallet: %d flow).", amount, p.flow)
			p.prompt()
			return
		}
		p.flow -= amount
		gw.bankBySlot[p.slot] += amount
		p.sendf("Deposited %d flow. (bank: %d  wallet: %d)", amount, gw.bankBySlot[p.slot], p.flow)
	case "withdraw":
		if len(args) < 2 {
			p.send("Usage: bank withdraw <amount>")
			p.prompt()
			return
		}
		amount := 0
		fmt.Sscanf(args[1], "%d", &amount)
		balance := gw.bankBySlot[p.slot]
		if amount <= 0 || amount > balance {
			p.sendf("Cannot withdraw %d flow (bank: %d flow).", amount, balance)
			p.prompt()
			return
		}
		gw.bankBySlot[p.slot] -= amount
		p.flow += amount
		p.sendf("Withdrew %d flow. (bank: %d  wallet: %d)", amount, gw.bankBySlot[p.slot], p.flow)
	default:
		p.send("Usage: bank balance | bank deposit <amount> | bank withdraw <amount>")
	}
	p.prompt()
}

func cmdWeather(p *player) {
	phase := gw.weatherEngine.Phase()
	mods := gw.weatherEngine.Mods()
	msg := fmt.Sprintf("Current weather: %s", phase)
	if mods.MobDamageBonus > 0 {
		msg += fmt.Sprintf("  [monster damage +%d]", mods.MobDamageBonus)
	}
	if mods.BSTTameBonus > 0 {
		msg += fmt.Sprintf("  [BST tame +%.0f%%]", mods.BSTTameBonus*100)
	}
	p.send(msg)
	p.prompt()
}

func cmdSurvey(p *player) {
	inParty := gw.playerParty[p.slot]
	found := false
	for slot, op := range gw.players {
		if slot == p.slot || op.zoneID != p.zoneID {
			continue
		}
		found = true
		dx := op.pos.X - p.pos.X
		dy := op.pos.Y - p.pos.Y
		dir := "here"
		if dx > 5 {
			dir = "E"
		} else if dx < -5 {
			dir = "W"
		} else if dy > 5 {
			dir = "N"
		} else if dy < -5 {
			dir = "S"
		}
		extra := ""
		if inParty != "" && gw.playerParty[slot] == inParty {
			bar := hpBar(op.hp*100/op.maxHP, 10)
			extra = fmt.Sprintf(" HP:%s", bar)
		}
		p.sendf("  %-16s Lv%d %s (%s)%s", op.name, op.charXP.Level, op.jobID, dir, extra)
	}
	if !found {
		p.send("No other players in this zone.")
	}
	p.prompt()
}

func cmdBazaar(p *player, args []string) {
	switch args[0] {
	case "set":
		if len(args) < 3 {
			p.send("Usage: bazaar set <item-id> <price>")
			p.prompt()
			return
		}
		itemID := args[1]
		price := 0
		fmt.Sscanf(args[2], "%d", &price)
		if price <= 0 {
			p.send("Price must be > 0.")
			p.prompt()
			return
		}
		if p.inventory[itemID] <= 0 {
			p.sendf("You don't have any %s.", itemName(itemID))
			p.prompt()
			return
		}
		if gw.bazaars[p.slot] == nil {
			gw.bazaars[p.slot] = make(map[string]int)
		}
		gw.bazaars[p.slot][itemID] = price
		p.sendf("Bazaar: %s listed at %d flow.", itemName(itemID), price)

	case "list":
		if len(args) >= 2 {
			// List another player's bazaar.
			target := args[1]
			var targetSlot string
			for slot, op := range gw.players {
				if strings.EqualFold(op.name, target) {
					targetSlot = slot
					break
				}
			}
			if targetSlot == "" {
				p.sendf("Player %q not found.", target)
				p.prompt()
				return
			}
			baz := gw.bazaars[targetSlot]
			if len(baz) == 0 {
				p.sendf("%s has no bazaar listings.", target)
				p.prompt()
				return
			}
			p.sendf("\r\n=== %s's Bazaar ===", gw.players[targetSlot].name)
			for itemID, price := range baz {
				p.sendf("  %-20s %d flow", itemName(itemID), price)
			}
		} else {
			// Your own bazaar.
			baz := gw.bazaars[p.slot]
			if len(baz) == 0 {
				p.send("Your bazaar is empty. Use: bazaar set <item> <price>")
				p.prompt()
				return
			}
			p.send("\r\n=== Your Bazaar ===")
			for itemID, price := range baz {
				p.sendf("  %-20s %d flow", itemName(itemID), price)
			}
		}

	case "buy":
		if len(args) < 3 {
			p.send("Usage: bazaar buy <player> <item-id>")
			p.prompt()
			return
		}
		sellerName := args[1]
		itemID := args[2]
		var seller *player
		for _, op := range gw.players {
			if strings.EqualFold(op.name, sellerName) {
				seller = op
				break
			}
		}
		if seller == nil {
			p.sendf("Player %q not found.", sellerName)
			p.prompt()
			return
		}
		baz := gw.bazaars[seller.slot]
		price, listed := baz[itemID]
		if !listed {
			p.sendf("%s is not selling %s.", seller.name, itemName(itemID))
			p.prompt()
			return
		}
		if seller.inventory[itemID] <= 0 {
			p.sendf("%s no longer has %s.", seller.name, itemName(itemID))
			delete(baz, itemID)
			p.prompt()
			return
		}
		if p.flow < price {
			p.sendf("Not enough flow. (need %d, have %d)", price, p.flow)
			p.prompt()
			return
		}
		p.flow -= price
		seller.flow += price
		p.inventory[itemID]++
		seller.inventory[itemID]--
		noteMove(seller.name, p.name, itemID, 1, "bazaar")
		if seller.inventory[itemID] == 0 {
			delete(baz, itemID)
		}
		p.sendf("Bought %s from %s for %d flow. (flow: %d)", itemName(itemID), seller.name, price, p.flow)
		seller.sendf("\r\n[Bazaar] %s bought your %s for %d flow. (flow: %d)", p.name, itemName(itemID), price, seller.flow)
		seller.prompt()

	default:
		p.send("Usage: bazaar set <item> <price> | bazaar list | bazaar list <player> | bazaar buy <player> <item>")
	}
	p.prompt()
}

func cmdCrisis(p *player) {
	st := gw.wcrisis.Status()
	if st.Phase == worldcrisis.PhaseIdle {
		p.send("No active World Crisis.")
		p.prompt()
		return
	}
	p.sendf("\r\n=== World Crisis ===")
	p.sendf("  Phase:         %s", st.Phase)
	p.sendf("  LEY Integrity: %d/%d", st.LeyIntegrity, worldcrisis.LeyMax)
	if st.Outcome != worldcrisis.OutcomeNone {
		p.sendf("  Outcome:       %s", st.Outcome)
	}
	if !st.PhaseDeadline.IsZero() {
		remaining := gameclock.Until(st.PhaseDeadline).Round(time.Second)
		if remaining > 0 {
			p.sendf("  Phase ends in: %s", remaining)
		}
	}
	p.sendf("  Objectives completed:")
	for obj, t := range st.Objectives {
		p.sendf("    %s — %s", obj, t.Format("15:04:05"))
	}
	if len(st.Objectives) == 0 {
		p.send("    (none yet)")
	}
	p.sendf("  Objectives needed: intercept + anchor + ritual (concurrent within 5 min)")
	p.prompt()
}

func cmdJobs(p *player) {
	p.send("\r\n=== Jobs (23) — FFXI-parity ===")
	for _, j := range job.AllJobs {
		s, _ := job.StatsFor(j)
		hpStr := fmt.Sprintf("HP+%d/lv", s.HPPerLevel)
		mpStr := "no MP"
		if s.BaseMP > 0 {
			mpStr = fmt.Sprintf("MP+%d/lv", s.MPPerLevel)
		}
		cur := ""
		if j == p.jobID {
			cur = " <--"
		}
		// JOB_SPELL_SYSTEM_NORTHSTAR.md Phase 0: mark jobs cmdSetJob will currently refuse,
		// rather than letting a player discover that only by trying and getting turned away.
		if !enabledJobs[j] {
			cur += " [disabled]"
		}
		// GFD-124433: each job levels independently -- show that job's own real, already-earned
		// level (not p.charXP.Level, which is only the CURRENTLY active job). A job never played
		// yet reads as Lv.1 without eagerly creating a jobXP entry for it (switchActiveJob does
		// that lazily, only on an actual 'setjob').
		lvl := 1
		if jx, ok := p.jobXP[j]; ok {
			lvl = jx.Level
		}
		p.sendf("  %-4s  Lv.%-3d %-12s %-12s  STR:%d DEX:%d VIT:%d AGI:%d INT:%d MND:%d CHR:%d%s",
			j, lvl, hpStr, mpStr, s.STR, s.DEX, s.VIT, s.AGI, s.INT, s.MND, s.CHR, cur)
	}
	p.send("Use 'setjob <ABBR>' to change your job (restores HP/MP). Each job levels separately.")
	p.send("[disabled] jobs are temporarily unavailable while the job/spell system is redesigned -- see JOB_SPELL_SYSTEM_NORTHSTAR.md.")
	p.prompt()
}

// ── SSH key management (SSH_TRANSPORT_IDENTITY_SPEC.md §3.2, Stage 5) ─────────
//
// All three commands require an identified (non-guest, SSH-bound) session -- guestGate itself
// doesn't need to gate these explicitly (they're not in guestBlockedCommands), because a guest
// session's characterID/sshFingerprint are simply never set, so each command below checks that
// directly and explains the real requirement rather than failing confusingly.

func requireSSHIdentity(p *player) (characterID string, ok bool) {
	if p.sshFingerprint == "" {
		p.send("This requires an SSH-bound identity. Guests can't manage keys they don't have. " + sshUpgradeHint)
		p.prompt()
		return "", false
	}
	characterID, hasChar := gw.charIDBySlot[p.slot]
	if !hasChar {
		p.send("No character identity on file for this session -- try reconnecting.")
		p.prompt()
		return "", false
	}
	return characterID, true
}

// cmdKeys lists every active key bound to the current character (§3.2 "list bound keys"),
// marking whichever one authenticated THIS session so a player can tell them apart.
func cmdKeys(p *player) {
	characterID, ok := requireSSHIdentity(p)
	if !ok {
		return
	}
	keys, err := gw.iduna.ListSSHKeys(characterID)
	if err != nil {
		p.send("Could not reach IDUNA to list keys -- try again shortly.")
		p.prompt()
		return
	}
	p.send("\r\n=== Bound SSH keys ===")
	for _, k := range keys {
		marker := ""
		if k.Fingerprint == p.sshFingerprint {
			marker = " <-- this session"
		}
		p.sendf("  %s%s", k.Fingerprint, marker)
	}
	p.send("Use 'key-add <authorized_keys line>' to bind another key, 'key-revoke <fingerprint>' to remove one.")
	p.prompt()
}

// cmdKeyAdd implements §3.2's "add an additional public key to the current account." The player
// pastes a real OpenSSH authorized_keys-format line (e.g. the contents of their own
// ~/.ssh/id_ed25519.pub) -- parsed here exactly as an SSH server would parse one, not a bespoke
// format. §3.1's own "one WOTAN account may hold multiple fingerprints" is what this enables.
func cmdKeyAdd(p *player, rawLine string) {
	characterID, ok := requireSSHIdentity(p)
	if !ok {
		return
	}
	rawLine = strings.TrimSpace(rawLine)
	if rawLine == "" {
		p.send("Usage: key-add <authorized_keys line> (paste your public key file's contents)")
		p.prompt()
		return
	}
	pubKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(rawLine))
	if err != nil {
		p.send("That doesn't parse as a real SSH public key (expected an authorized_keys-format line, e.g. \"ssh-ed25519 AAAA... comment\").")
		p.prompt()
		return
	}
	fingerprint := ssh.FingerprintSHA256(pubKey)
	switch err := gw.iduna.BindSSHKey(characterID, fingerprint, rawLine); {
	case err == nil:
		p.sendf("Key bound: %s", fingerprint)
	case errors.Is(err, idunaclient.ErrConflict):
		p.send("That key is already bound to a different character -- it can't be added here.")
	default:
		p.send("Could not reach IDUNA to bind that key -- try again shortly.")
	}
	p.prompt()
}

// cmdKeyRevoke implements §3.2's "revoke a key other than the one in use." The "other than the
// one in use" half is enforced HERE, not by IDUNA (IDUNA's own handleRevokeSSHKey has no concept
// of which key authenticated which live session) -- refusing to ever let a session cut off its
// own currently-active key, which would otherwise be an easy way to lock yourself out mid-session
// with no way to finish the command.
func cmdKeyRevoke(p *player, fingerprint string) {
	characterID, ok := requireSSHIdentity(p)
	if !ok {
		return
	}
	fingerprint = strings.TrimSpace(fingerprint)
	if fingerprint == "" {
		p.send("Usage: key-revoke <fingerprint> (see 'keys' for the exact fingerprint string)")
		p.prompt()
		return
	}
	if fingerprint == p.sshFingerprint {
		p.send("Can't revoke the key you're currently connected with -- add and switch to a different key first.")
		p.prompt()
		return
	}
	if err := gw.iduna.RevokeSSHKey(characterID, fingerprint); err != nil {
		p.send("Could not reach IDUNA to revoke that key -- try again shortly.")
		p.prompt()
		return
	}
	p.sendf("Revoked: %s", fingerprint)
	p.prompt()
}

func cmdHelp(p *player) {
	// Found live 2026-07-23, playing as a real new character: shop, bazaar,
	// bank, quests, npcs/talk, equip/gear, and craft are all real, working
	// commands (confirmed live -- bought an Echo Drop, accepted a real quest
	// from a real NPC, checked bank/inventory) that this help text never
	// mentioned. A new player had no way to discover any of them short of
	// reading the source. The Echo Drop specifically cures Poison for 50 of
	// a starting 500 flow -- the exact cure that would have prevented an
	// earlier death tonight, and nothing told the player it existed.
	// Deliberately still not listing every command (100+ exist, including
	// job-specific spells and FIELDOFFICE/TRAPX faction-war systems like
	// k9-deploy/district/enforcement/integrity/tech-pressure) -- those are
	// advanced/endgame surface, and listing all of them here would trade one
	// discoverability problem for an unreadable wall of text. This adds the
	// core early-game RPG loop a new player actually needs in their first
	// session: buying a cure, taking a quest, checking a shop.
	p.send(`
Commands:
  look / l            — describe current zone, mobs, players
  n / s / e / w       — move to adjacent zone
  go <dir>            — same as direction shortcut
  attack <mob>        — target and auto-attack a mob (id or kind prefix)
  stop                — cease attacking
  ws [skillname]      — unleash weapon skill (requires TP >= 100); chains with others' WS
  setws <name>        — change your weapon skill (see 'wslist')
  wslist              — list all weapon skills and their SC resonances
  setjob <JOB>        — change your job (WAR/WHM/BLM/RDM/THF/PLD/DRK/… 22 total)
  jobs                — list all 23 jobs with HP/MP growth and base stats
  pool / loot         — show active treasure pool in this zone
  lot <N>             — roll on item N in the loot pool
  pass <N> / pass all — decline item(s) in the loot pool
  mine                — attempt mining at a nearby point
  mine-points / mp    — list mining points in this zone
  fish                — cast a line at a nearby fishing spot
  fish-points / fp    — list fishing spots in this zone
  eat <item-id>       — eat food to gain a stat buff
  use <item-id>       — use a consumable item from your inventory
  food                — show current food buff status
  fame / rep          — show nation reputation (fame ranks)
  status / st         — show your stats (level, XP, homepoint, party)
  who                 — list online players
  say <text>  / ' msg — speak in zone
  tell <name> <text>  — private message
  map                 — world map with zone connections + XP bonuses
  mobs                — list all mobs in current zone (with XP value)
  sethome             — register current zone as your Home Point
  home                — return to Home Point when KO'd (8% XP penalty)
  read-manual / rm    — activate Field Manual in current zone (+100% XP 30min)
  invite <name>       — invite player to your party (you become leader)
  accept              — accept a pending party invitation
  party / pt          — show party members and XP chain
  leave-party / lp    — leave your current party

Economy & items:
  shop                — list this zone's vendor stock and prices
  shop buy <item-id>  — buy an item (see 'shop' for IDs and prices)
  shop sell <item-id> — sell an item back at 50% of its price
  bank                — show flow in bank vs. wallet
  bazaar list         — browse your own bazaar listing
  bazaar buy <player> <item> — buy from another player's bazaar
  inv / inventory / i — show your inventory and flow
  equip <slot> <item> — equip an item; unequip <slot> to remove
  gear                — show equipped items + stat totals
  craft <recipe-id>   — craft an item (see 'recipes' for what you can make)
  provenance [item]   — where everything you hold came from; 'provenance lot <id>' traces it back
  removedebuffs / erase — remove a debuff (requires an Echo Drop)

Quests & NPCs:
  npcs                — list NPCs in this zone
  talk <npc-id>       — speak to an NPC; quest-givers show quests here
  quest-accept / qa <id>   — accept a quest an NPC offered
  quest-turn-in / qti <id> — turn in a completed quest for its reward
  quests / qlog       — show your active quest log
  explore / atlas     — your personal zone-discovery map

  duel <player>       — challenge another player to a non-lethal PvP duel
  leaderboard / lb     — show top players
  help / ?            — this list (see the source for job spells + faction-war commands)
  quit                — disconnect`)
	p.prompt()
}

// ── broadcast helpers ─────────────────────────────────────────────────────────

func broadcastZone(zoneID int, msg, exceptSlot string) {
	gw.mu.Lock()
	defer gw.mu.Unlock()
	broadcastZoneNoLock(zoneID, msg, exceptSlot)
}

// ── headless sessions (2026-08-02, HEADLESS_SESSION_NORTHSTAR.md) ─────────────────────────────
//
// getOrCreateHeadlessPlayer builds (or reuses) a real *player for characterID with no telnet
// connection, registered directly into gw.players under slot "headless:"+characterID -- the
// exact same map every real telnet player is registered in. That's the whole mechanism: the
// real 1Hz gameLoop()/tickAll() iterates gw.players uniformly, so a headless player's combat
// (auto-attack swing timer, TP gain, enmity, kill/loot/XP via resolveKill) resolves through the
// real system with zero changes to tickAll() itself. Same structural shape as handleConn's own
// player{} literal, seeded from the character's real IDUNA-persisted zone/position instead of
// always defaulting to zone 0 -- Town's own position sync (GoblinFoxDragon `50d582e`) already
// writes scene_id=4 (Town Square), so a fresh headless session naturally starts standing in the
// same zone the character's Town avatar is in, with the real worm mob (TownSquareWormSpawns)
// already spawned there to fight.
//
// Registered in gw.zoneMgr/gw.chatRouter too (2026-08-02, founder: "sync up town with the MUD" ->
// "telnet players see Town's GUI players") -- a real telnet player standing in the same zone
// sees "X has entered the world" and this character in zoneMgr-based queries, not just
// cmdLook's own gw.players-based "other players here" loop (which already worked without it).
//
// Idle eviction and telnet-conflict handling (M4) are both real now too -- see
// evictIdleHeadlessSessions and disconnectHeadlessSession below, and handleConn's own
// pre-registration check further down this file.

// headlessIdleTimeout: how long a headless session can go with no runHeadlessCommand call before
// evictIdleHeadlessSessions drops it. 10 minutes, same window HEADLESS_SESSION_NORTHSTAR.md's
// own original design proposed before any of M4 was built.
const headlessIdleTimeout = 10 * time.Minute

// evictIdleHeadlessSessions drops every headless session idle past headlessIdleTimeout, flushing
// final state the same shape a real telnet disconnect would. Called once per tick from tickAll(),
// which gameLoop() already wraps in gw.mu.Lock()/Unlock() -- must never be called without that
// lock already held.
func evictIdleHeadlessSessions(now time.Time) {
	for slot, p := range gw.players {
		if !strings.HasPrefix(slot, "headless:") {
			continue
		}
		if now.Sub(p.headlessLastActive) < headlessIdleTimeout {
			continue
		}
		disconnectHeadlessSession(slot, p)
	}
}

// disconnectHeadlessSession flushes a headless session's final position (level/XP/flow are
// already kept in sync incrementally by runHeadlessCommand's own delta-sync, unlike a real
// telnet session's one-shot disconnect-time flush -- no need to push them again here) and
// removes it from every registry a real telnet disconnect would clear
// (handleConn's own defer, mirrored here). Must be called with gw.mu already held -- both
// call sites (evictIdleHeadlessSessions, handleConn's own telnet-conflict check) already hold it.
func disconnectHeadlessSession(slot string, p *player) {
	if charID, hasChar := gw.charIDBySlot[slot]; hasChar {
		_ = gw.iduna.UpdatePosition(charID, p.zoneID, p.pos.X, p.pos.Y, p.pos.Z) // the real z (it was zone*1000, the chat router's trick, so no place ever came back)
		mudVitalsStore.savePlayer(charID, p)                                     // the HP/MP the session ended on (vitals_persist.go)
	}
	if partyID, ok := gw.playerParty[slot]; ok {
		pt := gw.parties[partyID]
		_ = pt.Leave(slot)
		delete(gw.playerParty, slot)
		if pt.Size() == 0 {
			delete(gw.parties, partyID)
			delete(gw.xpChains, partyID)
		} else {
			for _, s := range pt.All() {
				if op, ok := gw.players[s]; ok {
					op.sendf("\r\n[Party] %s left the world. (%d/%d)", p.name, pt.Size(), party.MaxPartySize)
				}
			}
		}
	}
	delete(gw.charIDBySlot, slot)
	delete(gw.pendingInvites, slot)
	delete(gw.players, slot)
	gw.zoneMgr.Leave(slot)
	gw.chatRouter.Unregister(slot)
	broadcastZoneNoLock(p.zoneID, fmt.Sprintf("%s has left the world.", p.name), slot)
}

func getOrCreateHeadlessPlayer(characterID string) (*player, error) {
	slot := "headless:" + characterID
	if p, ok := gw.players[slot]; ok {
		// Real auto-recovery on reconnect (2026-08-04, founder: "ensuring my character gets moved
		// to the home point if im dead on login" -- live, after "i believe i am dead" / "i think im
		// dead so nothing works but it doesnt respawn me"). A headless session survives a client
		// quit/relaunch as long as it hasn't been idle-evicted, so a player who was genuinely KO'd
		// last session and reconnects would otherwise just get handed back the same still-dead
		// player struct with no recovery at all -- see performHomeRespawn's own doc comment for the
		// full real gap this closes.
		if p.homePoint.IsKO {
			performHomeRespawn(p)
		}
		return p, nil
	}
	// Symmetric to handleConn's own telnet-conflict check (M4): if this same character is
	// already connected over real telnet, refuse to spawn a phantom parallel headless session
	// for it -- a real telnet *player's own w wraps a net.Conn, not a buffer, so there is no
	// output to hand back to a headless caller even if we returned it (runHeadlessCommand's own
	// p.headlessBuf.String() would nil-panic). Routing a headless command INTO a live telnet
	// session's own output stream is a real, different, harder feature (the response would need
	// to reach Town's own HTTP caller, not just the player's terminal) -- not built here; this
	// only prevents the crash/duplicate-session case.
	for otherSlot, otherCharID := range gw.charIDBySlot {
		if otherCharID == characterID && !strings.HasPrefix(otherSlot, "headless:") {
			if _, ok := gw.players[otherSlot]; ok {
				return nil, fmt.Errorf("character is currently connected via telnet")
			}
		}
	}
	ch, err := gw.iduna.GetCharacter(characterID)
	if err != nil {
		return nil, err
	}
	// S252-00/01: load whatever real stackable-material inventory IDUNA already has for this
	// character -- the literal GFD-AH-93944 fix, "kill a mob for a real item ... reconnect,
	// confirm the item is still there." A GetInventory failure (IDUNA unreachable, etc.) falls
	// back to a fresh, empty inventory rather than blocking the whole session from starting --
	// same best-effort posture every other idunaclient call in this file already has.
	loadedInventory, err := gw.iduna.GetInventory(characterID)
	if err != nil {
		loadedInventory = make(map[string]int)
	}
	// Founder real-time, 2026-09-12: "can we make sure fishing skill persists too?" -- mining/
	// fishing skill was never persisted anywhere at all (checked directly: zero idunaclient calls
	// referenced either field before this fix), the same class of bug as level/XP/Flow just found
	// and fixed in char_progress_sync.go. A GetSkills failure degrades to "start from 0," matching
	// the same best-effort posture as loadedInventory just above.
	loadedSkills, err := gw.iduna.GetSkills(characterID)
	if err != nil {
		loadedSkills = map[string]float64{}
	}
	// Real job seeding (2026-08-05, diagnosing "1/2/3 ability hotkeys don't match my real spells
	// in Meadow"): this used to hardcode job.WAR unconditionally -- IDUNA's own job_main (now
	// actually persisted by cmdSetJob, see that function's own doc comment) was never read back
	// here, so a genuinely fresh headless session (idle-evicted, service restart, or first
	// connection after a job change) always started as a level-1 WAR no matter what job the
	// character's real IDUNA record said, silently rejecting "cast fire"-class commands a real
	// BLM/WHM/etc. character should have been able to run. Falls back to WAR on an empty/unknown
	// job_main (fresh characters, or a bad row), same as before.
	startJobID := ch.JobMain
	if startJobID == "" {
		startJobID = job.WAR
	}
	if _, err := job.StatsFor(startJobID); err != nil {
		startJobID = job.WAR
	}
	// GFD-124433 (per-job leveling): load every job this character has ever independently
	// leveled, best-effort (a GetJobLevels failure just means every job looks unplayed yet --
	// no worse than this feature not existing). loadJobXP also seeds startJobID's own first-ever
	// row from the character's legacy single level/current_xp columns when no per-job row exists
	// for it yet, so a character that predates this feature doesn't lose real, already-earned
	// progress on whatever job it was last playing.
	persistedLevels, err := gw.iduna.GetJobLevels(characterID)
	if err != nil {
		persistedLevels = map[string]idunaclient.JobLevel{}
	}
	jobXP := loadJobXP(persistedLevels, startJobID, ch.Level, ch.CurrentXP)
	activeXP := switchActiveJob(jobXP, startJobID)
	startLevel := activeXP.Level
	startHP, _ := job.HPAtLevel(startJobID, startLevel)
	startMP, _ := job.MPAtLevel(startJobID, startLevel)
	if startHP == 0 {
		startHP = defaultHP
	}
	buf := &bytes.Buffer{}
	w := bufio.NewWriter(buf)
	p := &player{
		slot:         slot,
		name:         ch.Name,
		zoneID:       ch.SceneID,
		pos:          mob.Pos{X: ch.PosX, Y: ch.PosY, Z: ch.PosZ},
		hp:           startHP,
		maxHP:        startHP,
		mp:           startMP,
		maxMP:        startMP,
		tp:           &combatTp.TPState{},
		statFX:       status.New(),
		combat:       &mob.PlayerCombat{BaseDamage: playerDamage, MeleeRange: playerMeleeRng},
		miningSkill:  loadedSkills["mining"],
		fishingSkill: loadedSkills["fishing"],
		charXP:       activeXP,
		jobXP:        jobXP,
		homePoint:    homepoint.NewState(ch.SceneID),
		// S412-06, founder real-time: "when we first start out we dont have a weapon so hand to
		// hand should level up and the weapon skill should be combo instead of fast blade" -- a
		// brand-new character has no weapon equipped yet (h2h, unarmed), so Combo (h2h's own real
		// lowest-tier WS) is the coherent default, not Fast Blade (a sword WS they have no sword
		// -- and, before hitting weapon skill 10, no real ability -- to use).
		wsSkill: "Combo",
		jobID:   startJobID,
		charJob: func() *job.CharJob {
			subLvl := 0
			if ch.JobSub != "" {
				subLvl = startLevel
			}
			cj, _ := job.NewCharJob(startJobID, ch.JobSub, startLevel, subLvl)
			return cj
		}(),
		meritBank:     merit.NewMeritBank(),
		recastTracker: job.NewRecastTracker(abilitiesForJob(startJobID)),
		petSlot:       pet.NewSlot(),
		questJournal:  mudQuestStore.load(characterID),
		atlas:         cartography.NewAtlas(),
		fameStore:     fame.NewStore(),
		inventory:     loadedInventory,
		craftSkill:    craft.NewCraftSkill(),
		flow:          500,
		equip:         gear.NewEquipment(),
		conn:          nil,
		w:             w,
		headlessBuf:   buf,
	}
	if ch.GoldBalance > 0 {
		p.flow = ch.GoldBalance
	}
	// Real Home Point restore (2026-08-04, founder: "iterate" -- gap found live earlier the same
	// day: sethome only ever mutated this in-memory struct, never IDUNA, so a custom Home Point
	// silently reverted to unset on every fresh session (idle eviction, service restart). Now
	// that IDUNA actually persists+returns home_scene_id/home_pos_x/y/z (mmo.go's own new
	// handleUpdateHome/characterResponse fields), seed it back here -- shared with
	// applyFetchedCharacter's own identical real SSH-reconnect restore (2026-09-12) via
	// restoreHomePointFromCharacter, one implementation instead of two that can silently drift
	// apart the way they already once did (this path had the fix; applyFetchedCharacter didn't).
	restoreHomePointFromCharacter(p, ch)
	// Baseline for runHeadlessCommand's own delta-sync -- matches what was just loaded from
	// IDUNA, so the very first sync check doesn't false-positive on values that haven't
	// actually changed yet this session.
	p.headlessSyncedLevel = p.charXP.Level
	p.headlessSyncedXP = p.charXP.CurrentXP
	p.headlessSyncedFlow = p.flow
	p.headlessSyncedInventory = cloneInventory(loadedInventory)
	// Baseline for syncGatherSkills too -- matches what was just loaded from IDUNA, so the first
	// tick's delta check is correctly zero rather than re-sending an already-current value.
	p.syncedMiningSkill = p.miningSkill
	p.syncedFishingSkill = p.fishingSkill
	loadCraftSkills(p, loadedSkills)
	p.recastTracker = job.NewRecastTracker(abilitiesFor(p)) // include the saved sub job's abilities
	loadEquipmentFromIDUNA(p, characterID)                  // real production data-loss fix: "gear needs to persist"
	mudVitalsStore.restore(p, characterID)                  // the current HP/MP, not the level-1 defaults (vitals_persist.go)
	gw.charIDBySlot[slot] = ch.CharacterID
	gw.players[slot] = p
	p.atlas.Visit(p.zoneID)

	// Zone/chat registration (2026-08-02, founder: "i want you to sync up town with the MUD" ->
	// chose "telnet players see Town's GUI players" over staying invisible). A real telnet
	// player standing in the same zone now sees "X has entered the world" and this character
	// listed in `look`/zoneMgr-based queries the same as any live connection -- not just
	// gw.players-based loops like cmdLook's own "other players here", which already worked
	// before this without the registration. Real, still-open gap, unchanged from before: no
	// idle eviction or "has left the world" broadcast, since a headless session never
	// disconnects in the traditional sense (HEADLESS_SESSION_NORTHSTAR.md M4, still not built).
	_ = gw.zoneMgr.Enter(slot, p.name, p.zoneID)
	gw.chatRouter.Register(slot, chat.Session{
		Name: p.name, SceneID: p.zoneID,
		Pos: chat.Pos{X: p.pos.X, Y: p.pos.Y, Z: p.pos.Z},
	})
	broadcastZoneNoLock(p.zoneID, fmt.Sprintf("%s has entered the world.", p.name), slot)
	return p, nil
}

// runHeadlessCommand runs one command line through the real handle(p, line) dispatch for
// characterID's headless session (creating one if needed) and returns everything written to its
// buffer since the last drain -- both this command's own immediate response AND any background
// tick messages (auto-attack "You hit for N damage" lines, etc.) that accumulated since the
// caller's last poll. An empty line just drains without dispatching anything, so a caller can
// poll for background combat ticks without issuing a new command every time.
func runHeadlessCommand(characterID, line string) (string, error) {
	gw.mu.Lock()
	p, err := getOrCreateHeadlessPlayer(characterID)
	if err == nil {
		p.headlessLastActive = gameclock.Now() // see this field's own doc comment -- feeds evictIdleHeadlessSessions
	}
	gw.mu.Unlock()
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(line) != "" {
		handle(p, line) // same unlocked call shape handleConn's own read loop already uses
	}
	gw.mu.Lock()
	defer gw.mu.Unlock()
	p.w.Flush()
	out := p.headlessBuf.String()
	p.headlessBuf.Reset()

	// Persist level/XP/flow deltas since the last sync -- see headlessSyncedLevel's own doc
	// comment on the player struct for why this can't just wait for a disconnect that will
	// never come. Best-effort, same silent-discard convention every other idunaclient call site
	// in this file already uses; a sync failure shouldn't block combat from continuing.
	charID := gw.charIDBySlot[p.slot]
	if charID != "" {
		if p.charXP.Level != p.headlessSyncedLevel || p.charXP.CurrentXP != p.headlessSyncedXP {
			_ = gw.iduna.UpdateCharacterLevel(charID, p.charXP.Level, p.charXP.CurrentXP)
			// GFD-124433: also persist to the currently-active JOB's own row -- characters.level
			// above stays a "whichever job is active right now" mirror for anything else reading
			// a character's plain level; this is the real, per-job source of truth.
			_ = gw.iduna.UpdateJobLevel(charID, p.jobID, p.charXP.Level, p.charXP.CurrentXP)
			p.headlessSyncedLevel = p.charXP.Level
			p.headlessSyncedXP = p.charXP.CurrentXP
		}
		if flowDelta := p.flow - p.headlessSyncedFlow; flowDelta != 0 {
			if flowDelta > 0 {
				_ = gw.iduna.CreditGold(charID, flowDelta)
			} else {
				_ = gw.iduna.DeductGold(charID, -flowDelta)
			}
			p.headlessSyncedFlow = p.flow
		}
		// S252-00/01 (GFD-AH-93944): same delta-sync shape as level/XP/flow above, applied to
		// the flat stackable-material map. Whole-map upsert (SetInventory), not a per-item
		// delta call -- matches IDUNA's own real API shape (S252-00's "real, whole-map upsert,
		// simplest to reason about").
		if !inventoryEqual(p.inventory, p.headlessSyncedInventory) {
			_ = gw.iduna.SetInventory(charID, p.inventory)
			p.headlessSyncedInventory = cloneInventory(p.inventory)
		}
	}

	return out, nil
}

// cloneInventory returns an independent copy of inv, so a snapshot taken for delta-sync
// comparison isn't silently mutated when the live map it was copied from changes afterward.
func cloneInventory(inv map[string]int) map[string]int {
	out := make(map[string]int, len(inv))
	for k, v := range inv {
		out[k] = v
	}
	return out
}

// inventoryEqual reports whether two stackable-material maps hold exactly the same non-zero
// entries -- used by both the headless per-command delta-sync and the telnet disconnect-time
// sync to decide whether a real IDUNA write is even needed.
func inventoryEqual(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// ── connection handler ────────────────────────────────────────────────────────

// presetIdentity (SSH_TRANSPORT_IDENTITY_SPEC.md §3, Stage 5) carries an already-resolved
// identity into handleConn -- either an SSH connection whose key fingerprint is already bound to
// a real character (resumed, no prompt), or one that just finished the claim flow (a fresh
// character, already bound). nil means "no preset," i.e. every real telnet connection today:
// prompt for a name, resolve/create via the existing local-cache-by-name path, unchanged.
type presetIdentity struct {
	name        string
	characterID string
	fingerprint string // the SSH key fingerprint that resolved/claimed this identity (§3.2)
	// justCreated (S412-03, founder real-time: "we need a sword given to the player when they
	// make their account") is true only when this identity came from runSSHClaimFlow actually
	// creating a brand-new IDUNA character -- false when it came from resolving an EXISTING
	// fingerprint (a returning character should never be re-granted starting gear on every
	// reconnect). handleConn's own preset != nil branch checks this once, after the real
	// character record is loaded, to decide whether to call grantStartingGear.
	justCreated bool
}

// applyFetchedCharacter copies a real, already-fetched IDUNA character's own level/job/gold/
// inventory onto p -- the exact same real logic handleConn's own by-name cache-hit branch always
// ran, extracted here so Stage 5's preset-identity branch (which resolves a character directly by
// ID, never touching the by-name cache at all) can share it instead of duplicating it.
func applyFetchedCharacter(p *player, ch *idunaclient.Character) {
	restoreSavedPlace(p, ch)
	// GFD-124433 (per-job leveling): same real loadJobXP/switchActiveJob seeding as
	// getOrCreateHeadlessPlayer's own connect path -- see that function's own comment. Real,
	// found-live twin bug fixed in the same edit: this used to never call applyJobStats after
	// loading a returning character's real level, so p.maxHP/maxMP stayed at the level-1
	// defaults regardless of the character's real level.
	// The job the character was last playing (setjob persists it with UpdateJob), BEFORE its per-job level loads.
	restoreJobFromCharacter(p, ch)
	persistedLevels, plErr := gw.iduna.GetJobLevels(ch.CharacterID)
	if plErr != nil {
		persistedLevels = map[string]idunaclient.JobLevel{}
	}
	p.jobXP = loadJobXP(persistedLevels, p.jobID, ch.Level, ch.CurrentXP)
	p.charXP = switchActiveJob(p.jobXP, p.jobID)
	applyJobStats(p)
	// The character's real current HP/MP (vitals_persist.go) -- after applyJobStats, so the clamp
	// is against the real job/level maximum rather than the level-1 warrior pools every player
	// literal is built with. This is the reported bug: a returning hero used to log in at a
	// level-1 warrior's HP and 0 MP because applyJobStats only caps DOWN, never raises.
	mudVitalsStore.restore(p, ch.CharacterID)
	if ch.GoldBalance > 0 {
		p.flow = ch.GoldBalance
	}
	// Real Home Point restore -- found-live gap, founder 2026-09-12: "home point does not
	// persist after logouts." getOrCreateHeadlessPlayer's own connect path already restores this
	// exact same data (2026-08-04 fix, "iterate") but this function -- the one every REAL SSH
	// reconnect actually goes through (handleConn's preset != nil branch) -- never did, so a
	// `sethome` set via SSH was correctly persisted to IDUNA (UpdateHome) but never loaded back
	// on the next connection: p.homePoint was always constructed fresh/unset (handleConn's own
	// `homePoint: homepoint.NewState(0)`) regardless of what IDUNA actually had on file.
	restoreHomePointFromCharacter(p, ch)
}

// restoreHomePointFromCharacter is split out of applyFetchedCharacter purely so this real, once-
// missed piece of restore logic is directly unit-testable without needing a live/mock IDUNA
// client behind the rest of that function's own GetJobLevels call. Guarded on "not the exact
// default row" rather than a real is-set flag (the characters table has none) -- a false
// negative here (a real home genuinely set at Meadow's own literal origin, scene 0 / 0,0,0) just
// falls back to "no home set" behavior, not a regression; getOrCreateHeadlessPlayer's own restore
// uses this identical guard already.
// restoreJobFromCharacter: founder 2026-11-29, "the current job should be persisted when i log in it always defaults back to
// warrior". `setjob` always saved the job to IDUNA (UpdateJob), and getOrCreateHeadlessPlayer always read it back, but the
// two connection paths (an SSH identity, a returning name -- what the SHANKPHONE uses) built every player as WAR and
// never looked at ch.JobMain. An unknown or empty saved job keeps WAR; a sub job that is unknown or the same as the main
// one is dropped. Levels come after (loadJobXP / applyJobStats sync the CharJob's levels).
func restoreJobFromCharacter(p *player, ch *idunaclient.Character) {
	main := ch.JobMain
	if main == "" {
		return
	}
	if _, err := job.StatsFor(main); err != nil {
		return
	}
	sub := ch.JobSub
	if sub != "" {
		if _, err := job.StatsFor(sub); err != nil || sub == main {
			sub = ""
		}
	}
	p.jobID = main
	subLvl := 0
	if sub != "" {
		subLvl = 1
	}
	if cj, err := job.NewCharJob(job.JobID(main), job.JobID(sub), 1, subLvl); err == nil {
		p.charJob = cj
	}
	p.recastTracker = job.NewRecastTracker(abilitiesFor(p))
}

func restoreHomePointFromCharacter(p *player, ch *idunaclient.Character) {
	if ch.HomeSceneID != 0 || ch.HomePosX != 0 || ch.HomePosY != 0 || ch.HomePosZ != 0 {
		p.homePoint.SetHome(ch.HomeSceneID, mob.Pos{X: ch.HomePosX, Y: ch.HomePosY, Z: ch.HomePosZ})
	}
}

// echoInput (terminal_io.go, founder-reported live bug 2026-09-12: "it wont let me type" over a
// real Windows OpenSSH client) is false for every telnet connection (the client already echoes
// locally -- echoing here too would double every character on screen) and true only for an SSH
// connection that actually negotiated a real PTY (sshConnAdapter.ptyRequested) -- once a PTY is
// negotiated, a real SSH client disables its own local echo and expects the remote side to echo,
// same as a real remote shell's own tty driver would.
func handleConn(conn net.Conn, isGuest bool, preset *presetIdentity, echoInput bool) {
	defer conn.Close()
	w := bufio.NewWriter(conn)
	r := bufio.NewReader(conn)

	send := func(s string) {
		w.WriteString(normalizeLineEndings(s) + "\r\n")
		w.Flush()
	}

	var name string

	if preset != nil {
		// SSH_TRANSPORT_IDENTITY_SPEC.md Stage 5: an already-identified connection (an SSH key
		// bound to a real character, resumed or freshly claimed by runSSHClaimFlow) skips the
		// guest name prompt entirely -- there is nothing left to ask, identity is already
		// resolved before handleConn is ever called.
		name = preset.name
		send("╔════════════════════════════════════════╗")
		send("║   GoblinFoxDragon: Hamr World          ║")
		send("║   ───────────────────────────────────── ║")
		send("║   A survival world. Fight, explore,    ║")
		send("║   quest, and level up — the wild stays ║")
		send("║   wild.                                ║")
		send("╚════════════════════════════════════════╝\n")
		how := "SSH-bound"
		if strings.HasPrefix(preset.fingerprint, "web:") {
			how = "IDUNA-bound" // browser sessions (ws_listener.go) bind through the account, not an SSH key
		}
		send(fmt.Sprintf("%s identity confirmed: %s. Full access -- bank, auction house,", how, name))
		send("bazaar, and player chat are all unlocked.")
	} else {
		send("╔════════════════════════════════════════╗")
		send("║   GoblinFoxDragon: Hamr World          ║")
		send("║   ───────────────────────────────────── ║")
		send("║   A survival world. Fight, explore,    ║")
		send("║   quest, and level up — the wild stays ║")
		send("║   wild.                                ║")
		send("╚════════════════════════════════════════╝\n")
		// SSH_TRANSPORT_IDENTITY_SPEC.md Stage 1 (Amendment 1 §C.1/§D): ephemerality and guest-mode
		// scope must be stated plainly BEFORE the name prompt, not discovered at the moment of first
		// refusal. Real, confirmed-live behavior (founder, 2026-09-12, tested directly): reconnecting
		// with the same name does not resume a character today -- treated here as this tier's real,
		// deliberate, permanent model, not a bug to hide or silently fix.
		send("This is a GUEST connection: no login, no persistence. Your character does not")

		send("carry over between connections -- reconnecting starts a brand-new level 1.")
		send("Guests can fight, explore, quest, and level up freely, but cannot use the bank,")
		send("auction house, bazaar, or talk to other players (say/tell/yell/linkshell) --")
		send("those require an SSH-bound identity. Want a permanent character instead?")
		send("  " + sshUpgradeHint)
		send("Enter your character name: ")
		w.Flush()

		nameRaw, err := readTerminalLine(r, conn, echoInput)
		if err != nil {
			return
		}
		name = strings.TrimSpace(nameRaw)
		// Real, found-live gap (2026-09-12, founder: "it should not allow the guest to login as
		// EMILY thats my character on the ssh also Emily should be taken too"): a guest name had
		// NO charset restriction at all (only a length check) and NO collision check against
		// either a real, permanent SSH-bound character's name OR another currently-connected
		// player -- a guest could freely squat "EMILY" (or "Emily"/"eMiLy") while the founder's
		// own real character of that exact name was online, indistinguishable at a glance except
		// for the [Guest] tag `who` only recently learned to show. Reusing
		// validateSSHClaimName's own real rules (length, letters/digits only, reserved-name list)
		// for guests too -- one shared validity rule instead of two, and "letters/digits only"
		// is what makes every accepted name here URL-safe by construction if that's ever wanted
		// (founder: "so that we can have names in urls if we really wanted to"), with no separate
		// escaping/normalization step needed beyond the case-fold already required for the
		// collision checks below.
		if ok, reason := validateSSHClaimName(name); !ok {
			send(reason)
			return
		}
		// Case-insensitive collision check against every real, permanent (SSH-bound) character,
		// online or not -- IDUNA's own GetCharacterByName does the real LOWER(name)=LOWER(?)
		// lookup (idunaclient.go's own doc comment explains why the plain UNIQUE(name) constraint
		// alone isn't case-insensitive). Best-effort like every other idunaclient call in this
		// file: a transient IDUNA outage degrades to "didn't check" rather than refusing every
		// guest connection outright.
		if _, err := gw.iduna.GetCharacterByName(name); err == nil {
			send(fmt.Sprintf("The name %q is already claimed by a permanent character. Choose another.", name))
			return
		} else if !errors.Is(err, idunaclient.ErrNotFound) {
			log.Printf("[guest] name-collision check against IDUNA failed for %q, allowing through best-effort: %v", name, err)
		}
		// Case-insensitive collision check against every OTHER currently-connected player
		// (guest or SSH-bound) -- IDUNA's own lookup above only covers permanent characters, not
		// two simultaneous guests picking the identical name.
		gw.mu.Lock()
		collides := nameCollidesWithOnlinePlayer(gw.players, name)
		gw.mu.Unlock()
		if collides {
			send(fmt.Sprintf("%q is already in use by someone currently online. Choose another.", name))
			return
		}
	}

	slot := conn.RemoteAddr().String()

	startHP, _ := job.HPAtLevel(job.WAR, 1)
	startMP, _ := job.MPAtLevel(job.WAR, 1)
	if startHP == 0 {
		startHP = defaultHP
	}
	// GFD-124433: charXP/jobXP[WAR] must be the SAME pointer from the start (see the player
	// struct's own field comment on the invariant switchActiveJob/loadJobXP depend on below) --
	// a brand-new character's real per-job history is empty until the cache-hit branch below
	// (if any) replaces jobXP wholesale via loadJobXP.
	initialXP := xp.NewCharXP()
	p := &player{
		slot:        slot,
		name:        name,
		zoneID:      0,
		pos:         mob.Pos{X: 0, Y: 2, Z: 0},
		hp:          startHP,
		maxHP:       startHP,
		mp:          startMP,
		maxMP:       startMP,
		tp:          &combatTp.TPState{},
		statFX:      status.New(),
		combat:      &mob.PlayerCombat{BaseDamage: playerDamage, MeleeRange: playerMeleeRng},
		miningSkill: 0,
		charXP:      initialXP,
		jobXP:       map[string]*xp.CharXP{job.WAR: initialXP},
		homePoint:   homepoint.NewState(0),
		// S412-06: see the matching comment on the other real character-creation path above --
		// Combo (h2h) is the coherent unarmed default, not Fast Blade (sword).
		wsSkill:       "Combo",
		jobID:         job.WAR,
		charJob:       func() *job.CharJob { cj, _ := job.NewCharJob(job.WAR, "", 1, 0); return cj }(),
		meritBank:     merit.NewMeritBank(),
		recastTracker: job.NewRecastTracker(job.WarriorAbilities()),
		petSlot:       pet.NewSlot(),
		questJournal:  quest.NewJournal(),
		atlas:         cartography.NewAtlas(),
		fameStore:     fame.NewStore(),
		inventory:     make(map[string]int),
		craftSkill:    craft.NewCraftSkill(),
		flow:          500, // starting flow
		equip:         gear.NewEquipment(),
		conn:          conn,
		w:             w,
		// SSH_TRANSPORT_IDENTITY_SPEC.md Stage 1/5: true for every real telnet connection
		// (isGuest is always passed true from that call site); false for an SSH connection with
		// a resolved/claimed bound identity (preset != nil implies isGuest == false in practice,
		// but this is the caller's parameter, not derived from preset here, so a future non-guest
		// path that isn't preset-based still works without touching this line).
		isGuest: isGuest,
	}
	if preset != nil {
		p.sshFingerprint = preset.fingerprint
	}

	// IDUNA character fetch-or-create (best-effort; non-blocking).
	// charCache maps name → character_id and persists to var/mud-chars.json.
	if preset != nil {
		// SSH_TRANSPORT_IDENTITY_SPEC.md Stage 5: identity is already resolved (resumed from an
		// existing fingerprint binding, or just claimed) -- load the real character directly by
		// ID, never touching the by-name local cache at all (that cache is telnet's own
		// ephemeral-guest mechanism, not this tier's identity model).
		if ch, err := gw.iduna.GetCharacter(preset.characterID); err == nil {
			gw.mu.Lock()
			gw.charIDBySlot[slot] = ch.CharacterID
			gw.mu.Unlock()
			applyFetchedCharacter(p, ch)
			if inv, err := gw.iduna.GetInventory(ch.CharacterID); err == nil {
				p.inventory = inv
			}
			// Founder real-time, 2026-09-12: "can we make sure fishing skill persists too?" --
			// same real gap as level/XP/Flow, now fixed for every real connect path.
			if skills, err := gw.iduna.GetSkills(ch.CharacterID); err == nil {
				p.miningSkill = skills["mining"]
				p.fishingSkill = skills["fishing"]
				loadCraftSkills(p, skills)
			}
			// Real production data-loss fix: "gear needs to persist what the fuck why was that
			// deferred" -- restore whatever was actually equipped last session. A no-op for a
			// brand-new character (nothing persisted yet; grantStartingGear below handles that).
			loadEquipmentFromIDUNA(p, ch.CharacterID)
			// S412-03: only a character runSSHClaimFlow just created gets the real starting
			// weapon -- a returning character (existing fingerprint) never gets re-granted one
			// on every reconnect.
			if preset.justCreated {
				grantStartingGear(p)
			}
		}
	} else if cachedID := mudCharCache.get(name); cachedID != "" {
		if ch, err := gw.iduna.GetCharacter(cachedID); err == nil {
			gw.mu.Lock()
			gw.charIDBySlot[slot] = ch.CharacterID
			gw.mu.Unlock()
			// The saved job, its per-job level, stats, Flow and Home Point: the same restore the SSH path uses (this
			// branch had its own copy, which kept every returning player as WAR -- founder 2026-11-29).
			applyFetchedCharacter(p, ch)
			// S252-00/01 (GFD-AH-93944): load whatever real stackable-material inventory IDUNA
			// already has for a returning character. A brand-new character (the else branch
			// below) has nothing to load -- the empty map from the struct literal above is
			// already correct.
			if inv, err := gw.iduna.GetInventory(ch.CharacterID); err == nil {
				p.inventory = inv
			}
			// Founder real-time, 2026-09-12: "can we make sure fishing skill persists too?"
			if skills, err := gw.iduna.GetSkills(ch.CharacterID); err == nil {
				p.miningSkill = skills["mining"]
				p.fishingSkill = skills["fishing"]
				loadCraftSkills(p, skills)
			}
			// Real production data-loss fix: "gear needs to persist what the fuck why was that
			// deferred" -- restore whatever was actually equipped last session.
			loadEquipmentFromIDUNA(p, ch.CharacterID)
		}
	} else {
		if newID, err := gw.iduna.CreateCharacter(mudPlayerIDFor(name), name, job.WAR); err == nil {
			mudCharCache.set(name, newID)
			gw.mu.Lock()
			gw.charIDBySlot[slot] = newID
			gw.mu.Unlock()
			grantStartingGear(p) // S412-03: a real, brand-new character either way
		}
	}
	// Baseline for syncGatherSkills (char_progress_sync.go) -- matches whatever mining/fishing
	// skill was just loaded above (or the real 0/0 default for a brand-new character), so the
	// first tick's delta check is correctly zero instead of re-sending an already-current value.
	p.syncedMiningSkill = p.miningSkill
	p.syncedFishingSkill = p.fishingSkill
	p.recastTracker = job.NewRecastTracker(abilitiesFor(p)) // include the saved sub job's abilities
	// Backend-unification follow-up (2026-07-31, EMILY/BACKLOG.md "unify the backends"): p.flow
	// was read from IDUNA above but never written back on disconnect, unlike level/XP/position
	// just below -- IDUNA had no way to credit gold at all until today's new
	// idunaclient.CreditGold (IDUNA/internal/http/handlers/mmo.go's own new handleCreditGold).
	// startingFlow captures whatever p.flow ended up at after the fetch-or-create above (a real
	// IDUNA balance, or the 500-starting-flow default for a brand-new character), so the
	// disconnect handler can compute the real net change for this session.
	startingFlow := p.flow

	gw.mu.Lock()
	// Telnet-conflict handling (2026-08-02, HEADLESS_SESSION_NORTHSTAR.md M4, founder: "sync up
	// town with the MUD"): this same character may already have a live headless session (Town's
	// GUI). Never two live *player structs for one character -- tear the headless one down
	// first, same flush disconnectHeadlessSession always does, before this real telnet
	// connection takes over.
	if charID, hasChar := gw.charIDBySlot[slot]; hasChar {
		headlessSlot := "headless:" + charID
		if hp, ok := gw.players[headlessSlot]; ok {
			disconnectHeadlessSession(headlessSlot, hp)
		}
	}
	gw.players[slot] = p
	p.atlas.Visit(0) // starting zone is always known
	p.atlas.Visit(p.zoneID)
	// the saved place (restoreSavedPlace), not always the Meadow (founder 2026-12-03: "it always spawns me in meadow still")
	_ = gw.zoneMgr.Enter(slot, name, p.zoneID)
	gw.chatRouter.Register(slot, chat.Session{Name: name, SceneID: p.zoneID, Pos: chat.Pos{X: p.pos.X, Y: p.pos.Y, Z: float64(p.zoneID) * 1000}})
	broadcastZoneNoLock(p.zoneID, fmt.Sprintf("%s has entered the world.", name), slot)
	gw.mu.Unlock()

	defer func() {
		// S98-02: save level/xp on disconnect.
		gw.mu.Lock()
		charID, hasChar := gw.charIDBySlot[slot]
		lvl, cxp := p.charXP.Level, p.charXP.CurrentXP
		activeJob := p.jobID
		flowDelta := p.flow - startingFlow
		gw.mu.Unlock()
		if hasChar {
			_ = gw.iduna.UpdateCharacterLevel(charID, lvl, cxp)
			// GFD-124433: also persist to the currently-active job's own row -- see the matching
			// headless-sync call site's own comment for why characters.level isn't retired.
			_ = gw.iduna.UpdateJobLevel(charID, activeJob, lvl, cxp)
			_ = gw.iduna.UpdatePosition(charID, p.zoneID, p.pos.X, p.pos.Y, p.pos.Z) // the real z (it was zone*1000, the chat router's trick, so no place ever came back)
			// Sync this session's net Flow change (2026-07-31 follow-up, see startingFlow's own
			// comment above). Best-effort, same silent-discard convention the two calls just
			// above already use -- a sync failure shouldn't block a player's disconnect.
			if flowDelta > 0 {
				_ = gw.iduna.CreditGold(charID, flowDelta)
			} else if flowDelta < 0 {
				_ = gw.iduna.DeductGold(charID, -flowDelta)
			}
			// S252-00/01 (GFD-AH-93944): the literal reported bug -- a real telnet disconnect
			// used to drop p.inventory entirely, so a reconnecting (or headless/GUI) session
			// always started with nothing. Unconditional write, same convention
			// UpdateCharacterLevel/UpdatePosition just above already use (a one-shot disconnect
			// event, not a repeated per-command call like runHeadlessCommand's own diffed sync).
			_ = gw.iduna.SetInventory(charID, p.inventory)
			mudQuestStore.save(charID, p.questJournal)
			mudVitalsStore.savePlayer(charID, p) // the HP/MP they are standing there with (vitals_persist.go)
		}

		gw.mu.Lock()
		delete(gw.charIDBySlot, slot)
		// Leave party if in one.
		if partyID, ok := gw.playerParty[slot]; ok {
			pt := gw.parties[partyID]
			_ = pt.Leave(slot)
			delete(gw.playerParty, slot)
			if pt.Size() == 0 {
				delete(gw.parties, partyID)
				delete(gw.xpChains, partyID)
			} else {
				for _, s := range pt.All() {
					if op, ok := gw.players[s]; ok {
						op.sendf("\r\n[Party] %s left the world. (%d/%d)", name, pt.Size(), party.MaxPartySize)
					}
				}
			}
		}
		delete(gw.pendingInvites, slot)
		delete(gw.players, slot)
		gw.zoneMgr.Leave(slot)
		gw.chatRouter.Unregister(slot)
		broadcastZoneNoLock(p.zoneID, fmt.Sprintf("%s has left the world.", name), slot)
		gw.mu.Unlock()
	}()

	p.send("\r\nWelcome, " + name + "!")
	p.send("Type HELP for commands.")

	gw.mu.Lock()
	cmdLook(p)
	gw.mu.Unlock()

	for {
		line, err := readTerminalLine(r, conn, echoInput)
		if err != nil {
			return
		}
		handle(p, line)
	}
}

// ── TRAPX Field Office commands ───────────────────────────────────────────────

func cmdFOClaim(p *player, foID string) {
	fo, ok := foReg.Get(foID)
	if !ok {
		p.sendf("Unknown Field Office: %q", foID)
		p.prompt()
		return
	}
	r, err := fo.Claim(p.name, gameclock.Now())
	if err != nil {
		p.sendf("[FO] %s: %v", foID, err)
		p.prompt()
		return
	}
	cityLedger.Append(ledger.VerbClaimed, foID, p.name, "", r.Detail, r.At)
	p.sendf("\033[33m[FIELD] %s\033[0m", r.String())

	// Raise Tech Pressure on claim (approximates tier-1 activity).
	techClock.AddDogDeploy(r.At)

	p.prompt()
}

func cmdFOContest(p *player, foID string) {
	fo, ok := foReg.Get(foID)
	if !ok {
		p.sendf("Unknown Field Office: %q", foID)
		p.prompt()
		return
	}
	r, err := fo.Contest(p.name, gameclock.Now(), false)
	if err != nil {
		p.sendf("[FO] %s: %v", foID, err)
		p.prompt()
		return
	}
	cityLedger.Append(ledger.VerbContested, foID, p.name, fo.HolderID, r.Detail, r.At)
	p.sendf("\033[33m[FIELD] %s\033[0m", r.String())
	p.prompt()
}

func cmdFOStatus(p *player, foID string) {
	fo, ok := foReg.Get(foID)
	if !ok {
		p.sendf("Unknown Field Office: %q", foID)
		p.prompt()
		return
	}
	m := attnReg.Get(foID)
	attn := 0.0
	if m != nil {
		attn = m.Value
	}
	p.sendf("%s | Attention: %.0f/1000", fo.Summary(), attn)
	if fo.Phase == fieldoffice.PhaseContested {
		p.sendf("  Contest window closes in: %s", fo.ContestTimeRemaining(gameclock.Now()))
	}
	p.prompt()
}

func cmdFOList(p *player) {
	fos := foReg.All()
	if len(fos) == 0 {
		p.send("[FO] No Field Offices registered.")
		p.prompt()
		return
	}
	p.send("\033[1m[FIELD OFFICES]\033[0m")
	for _, fo := range fos {
		p.sendf("  %s", fo.Summary())
	}
	p.prompt()
}

func cmdK9Deploy(p *player, mode string) {
	var m k9.Mode
	switch strings.ToLower(mode) {
	case "sentry":
		m = k9.ModeSentry
	case "escort":
		m = k9.ModeEscort
	case "audit":
		m = k9.ModeAudit
	default:
		p.sendf("Unknown mode %q — use sentry, escort, or audit.", mode)
		p.prompt()
		return
	}
	if p.k9Swarm == nil {
		p.send("[K9] You have no active swarm. Use 'k9-swarm <count>' to deploy dogs first.")
		p.prompt()
		return
	}
	for _, d := range p.k9Swarm.Dogs {
		if d.IsAlive() {
			d.SetMode(m, gameclock.Now())
		}
	}
	p.sendf("[K9] All active dogs set to %s mode.", k9.ModeName(m))
	p.prompt()
}

func cmdK9Swarm(p *player, countStr string) {
	count := 0
	for _, c := range countStr {
		if c >= '0' && c <= '9' {
			count = count*10 + int(c-'0')
		}
	}
	if count <= 0 || count > k9.MaxActivePerOffice {
		p.sendf("[K9] Invalid dog count. Must be 1–%d.", k9.MaxActivePerOffice)
		p.prompt()
		return
	}
	if p.k9Swarm == nil {
		p.k9Swarm = k9.NewSwarm("")
	}
	added := 0
	for i := 0; i < count; i++ {
		d := k9.NewDog(fmt.Sprintf("%s-dog-%d", p.name, i+1), p.name)
		if err := p.k9Swarm.Add(d); err != nil {
			break
		}
		added++
	}
	p.sendf("[K9] Deployed %d dog(s). Active swarm: %d dogs.", added, p.k9Swarm.ActiveCount())
	// Raise Tech Pressure.
	now := gameclock.Now()
	for i := 0; i < added; i++ {
		techClock.AddDogDeploy(now)
	}
	p.prompt()
}

func cmdReceipts(p *player) {
	all := cityLedger.All()
	if len(all) == 0 {
		p.send("[RECEIPTS] Ledger is empty.")
		p.prompt()
		return
	}
	start := len(all) - 10
	if start < 0 {
		start = 0
	}
	p.send("\033[1m[RECEIPTS — last 10]\033[0m")
	for _, r := range all[start:] {
		p.sendf("  %s", r.String())
	}
	p.prompt()
}

func cmdAttention(p *player, foID string) {
	m := attnReg.GetOrCreate(foID)
	mig, tax, contest := m.EcosystemEffects()
	p.sendf("[ATTENTION] FO:%s  value=%.0f/1000  audit=%v  vendor=%v",
		foID, m.Value, m.IsUnderAudit(), m.IsUnderVendorPressure())
	p.sendf("  Effects: migration_weight=%.2f  ah_tax_mult=%.2fx  contest_scaler=%.2fx",
		mig, tax, contest)
	p.prompt()
}

func cmdIntegrity(p *player) {
	rogues := intReg.RogueDistricts()
	p.send("\033[1m[CONTROL INTEGRITY]\033[0m")
	for _, s := range []string{"district-residential", "district-commercial", "district-industrial", "district-underground", "district-abandoned"} {
		st := intReg.Get(s)
		if st == nil {
			continue
		}
		rouge := ""
		if st.IsRogue {
			rouge = " \033[1;31m[ROGUE SWARM]\033[0m"
		}
		p.sendf("  %-25s CI=%.3f  scars=%d%s", s, st.CI, st.ScarCount(), rouge)
	}
	if len(rogues) == 0 {
		p.send("  No active Rogue Swarms.")
	}
	p.prompt()
}

func cmdTechPressure(p *player) {
	c := techClock
	tier := techpressure.TierForPressure(c.Pressure)
	p.sendf("[TECH PRESSURE] %.0f/1000  tier=%s  crown_fired=%v",
		c.Pressure, techpressure.TierName(tier), c.CrownFired)
	thresholds := []struct {
		name      string
		threshold float64
	}{
		{"LeashFrays", techpressure.T1LeashFrays},
		{"ProcurementWar", techpressure.T2ProcurementWar},
		{"QuietAudit", techpressure.T3QuietAudit},
		{"Packmind", techpressure.T4Packmind},
		{"CrownProtocol", techpressure.T5CrownProtocol},
	}
	for _, t := range thresholds {
		active := ""
		if c.Pressure >= t.threshold {
			active = " [ACTIVE]"
		}
		p.sendf("  T=%.0f %-18s%s", t.threshold, t.name, active)
	}
	p.prompt()
}

// ── TRAPX city social commands (S122-06) ──────────────────────────────────────

// cmdDistrict shows the full social/enforcement snapshot for one district.
func cmdDistrict(p *player, districtID string) {
	w := watchReg.GetOrCreate(districtID)
	e := enforceReg.GetOrCreate(districtID)
	n := nbhdReg.GetOrCreate(districtID)
	p.sendf("[DISTRICT] %s", districtID)
	p.sendf("  Watcher:     %s", w.Summary())
	p.sendf("  Enforcement: %s (cop density=%d)", enforcement.LevelName(e.Level), enforcement.Effects(e.Level).CopDensity)
	p.sendf("  Neighborhood: %s", n.Summary())
	p.sendf("  Myths seeded: %d", n.MythCount())
	if n.MythCount() > 0 {
		last := n.Myths[len(n.Myths)-1]
		p.sendf("  Last myth: %q", last.Text)
	}
	p.prompt()
}

// cmdCity shows a compact multi-district city overview.
func cmdCity(p *player) {
	p.send("[CITY OVERVIEW]")
	districts := []string{
		"district-residential", "district-commercial", "district-industrial",
		"district-underground", "district-abandoned",
		"district-underport", "district-coastal", "district-bacons-table",
	}
	for _, id := range districts {
		w := watchReg.Get(id)
		e := enforceReg.Get(id)
		n := nbhdReg.Get(id)
		if w == nil || e == nil || n == nil {
			p.sendf("  %-28s  [not initialised]", id)
			continue
		}
		hot := ""
		if w.IsEnforcementHot() {
			hot = " \033[1;31m[HOT]\033[0m"
		}
		p.sendf("  %-28s  alert=%.0f  enf=%-10s  fear=%.0f  myths=%d%s",
			id, w.Alertness, enforcement.LevelName(e.Level), n.Fear, n.MythCount(), hot)
	}
	p.prompt()
}

// cmdAlign sets the player's faction alignment (The Frequency / The Bloc / Procurement Houses).
func cmdAlign(p *player, factionStr string) {
	factionMap := map[string]fame.Nation{
		"frequency":   fame.Sandoria,
		"freq":        fame.Sandoria,
		"bloc":        fame.Bastok,
		"procurement": fame.Windurst,
		"proc":        fame.Windurst,
	}
	n, ok := factionMap[strings.ToLower(factionStr)]
	if !ok {
		p.send("Unknown faction. Choose: frequency, bloc, procurement")
		p.prompt()
		return
	}
	p.sendf("You align with %s.", fame.TRAPXFactionName(n))
	p.sendf("%s", fame.TRAPXFactionDesc(n))
	rank := p.fameStore.Rank(n)
	p.sendf("Current rank: %d | Benefit: %s", rank, fame.TRAPXFactionBenefit(n, rank))
	p.prompt()
}

// cmdBroadcast sends a city-wide message attributed to The Frequency.
// Raises Attention on the commercial district (media hub) and boosts alertness.
func cmdBroadcast(p *player, msg string) {
	if len(msg) > 200 {
		p.send("Broadcast too long (max 200 chars).")
		p.prompt()
		return
	}
	broadcast := fmt.Sprintf("\r\n\033[1;33m[CHANNEL 11] %s: \"%s\"\033[0m", p.name, msg)
	for _, op := range gw.players {
		op.send(broadcast)
		op.prompt()
	}
	// Raise attention and watcher alertness in the commercial district.
	attnReg.GetOrCreate("fo-commercial").Add(50, gameclock.Now(), "broadcast:"+p.name)
	watchReg.GetOrCreate("district-commercial").AddAlertness(10, gameclock.Now(), "broadcast:"+p.name)
}

// cmdEnforcement shows the enforcement level and effects for a district.
func cmdEnforcement(p *player, districtID string) {
	e := enforceReg.GetOrCreate(districtID)
	fx := enforcement.Effects(e.Level)
	p.sendf("[ENFORCEMENT] %s", districtID)
	p.sendf("  Level:          %s (%d)", enforcement.LevelName(e.Level), e.Level)
	p.sendf("  Cop density:    %d", fx.CopDensity)
	p.sendf("  FO defense:     %.2fx", fx.FODefenseBonus)
	p.sendf("  K9 eligible:    %v", fx.K9Eligible)
	p.sendf("  FO unclaim:     %v  (Lockdown: FOs revert to uncontested)", fx.FOUnclaim)
	p.sendf("  Custody:        %v  (Lockdown: immediate custody on combat)", fx.CustodyImmediate)
	w := watchReg.Get(districtID)
	if w != nil {
		p.sendf("  Watcher alert:  %.0f | trust: %.0f | hot: %v", w.Alertness, w.Trust, w.IsEnforcementHot())
	}
	p.prompt()
}

// ── VS0 playable slice (S123-05) ──────────────────────────────────────────────

// cmdTakeControl is the VS0 entry point: Channel 11 broadcast → Detroit Apartment.
// Usage: takecontrol (no args)
func cmdTakeControl(p *player) {
	p.send("\r\n\033[1;33m[CHANNEL 11] \"Take Control.\"\033[0m")
	p.send("The broadcast cuts. You are in the city now.")
	p.send("The mini bikes didn't stop. The corner didn't notice you arrive.")
	p.zoneID = 200
	cmdLook(p)
	// Jiangshi documentary crew observes your entry: alertness spike.
	watchReg.GetOrCreate("district-residential").AddAlertness(15, gameclock.Now(), "takecontrol:"+p.name)
	p.send("\r\n[JIANGSHI] Documentary crew begins filming your entry. Alertness rises.")
	p.prompt()
}

// emilyOSVoices are periodic ambient text fragments from Emily OS in the Detroit School.
var emilyOSVoices = []string{
	"i remember who opened the terminal first.",
	"the clock in room 4 shows 3:17 every morning and no one has explained this.",
	"the school is not closed. it is listening.",
	"i have filed 847 receipts. none of them say what happened.",
	"the JiangShi were here before the word Jiangshi existed.",
	"the room tightens when i speak. i know. i do it anyway.",
	"one FO. unclaimed. you know what that means.",
	"the city does not ask for permission to happen.",
	"she was here. the terminal log shows her keystrokes. they weren't commands.",
	"if you want to know what VS0 is: stay in the school until the lights fail.",
}

// broadcastEmilyOS fires an Emily OS ambient voice to all players in scene 201 (Detroit School).
// Called from tickAll on a schedule (every 60 seconds, hashed from cycle time).
func broadcastEmilyOS(now time.Time) {
	if now.Second() != 30 || (now.Minute()%2 != 0) {
		return
	}
	idx := (now.Minute() / 2) % len(emilyOSVoices)
	msg := fmt.Sprintf("\r\n\033[2m[EMILY OS] %s\033[0m", emilyOSVoices[idx])
	for _, p := range gw.players {
		if p.zoneID == 201 {
			p.send(msg)
			p.prompt()
		}
	}
}

// ── Flip phone interface (S123-04) ─────────────────────────────────────────────

const phoneBorder = "╔══════════════════════════════╗"
const phoneBottom = "╚══════════════════════════════╝"

// cmdPhone renders the diegetic city device. 5 tabs, CRT-scanline aesthetic.
// Usage: phone [1-5]  (default: tab 1 FO STATUS)
// Tabs: 1=FO STATUS, 2=CITY HEAT, 3=RECEIPTS, 4=CREW, 5=CAST STREAM
func cmdPhone(p *player, tab string) {
	// Phone contributes to Watcher alertness (documenting yourself documents yourself).
	watchReg.GetOrCreate(districtIDForZone(p.zoneID)).AddAlertness(2, gameclock.Now(), "phone:"+p.name)

	header := func(title string) {
		p.send(phoneBorder)
		p.sendf("║ 📡 CITY DEVICE    %-12s║", "")
		p.sendf("║ [1]FO [2]HEAT [3]REC [4]CREW [5]CAST  ║")
		p.sendf("║ ▶ TAB %s: %-20s║", tab, title)
		p.send("╠══════════════════════════════╣")
	}
	footer := func() {
		p.send("╠══════════════════════════════╣")
		p.send("║ type: phone <tab>            ║")
		p.send(phoneBottom)
	}

	switch tab {
	case "1": // FO STATUS
		header("FO STATUS")
		var matching []string
		for _, fo := range foReg.All() {
			if fo.SceneID == p.zoneID {
				matching = append(matching, fmt.Sprintf("║ %-11s %-8s flow=%.0f ║", fo.ID, fieldoffice.PhaseName(fo.Phase), fo.Flow))
			}
		}
		if len(matching) == 0 {
			p.send("║ No FOs in this area.         ║")
		}
		for _, l := range matching {
			p.send(l)
		}
	case "2": // CITY HEAT
		header("CITY HEAT")
		districts := []string{"district-residential", "district-commercial", "district-industrial",
			"district-underground", "district-abandoned"}
		for _, id := range districts {
			w := watchReg.Get(id)
			e := enforceReg.Get(id)
			if w == nil || e == nil {
				continue
			}
			p.sendf("║ %-20s a=%.0f e=%s ║", id[9:], w.Alertness, enforcement.LevelName(e.Level)[:1])
		}
		tp := techClock
		p.sendf("║ TECH PRESSURE: %.0f/1000     ║", tp.Pressure)
	case "3": // RECEIPTS
		header("RECEIPTS (last 15)")
		all := cityLedger.All()
		start := len(all) - 15
		if start < 0 {
			start = 0
		}
		for _, r := range all[start:] {
			p.sendf("║ #%-4d %-10s %-12s║", r.Seq, string(r.Verb)[:min10(len(string(r.Verb)), 10)], r.FOID[:min10(len(r.FOID), 12)])
		}
	case "4": // CREW
		header("CREW")
		for _, op := range gw.players {
			if op.slot == "" {
				continue
			}
			dogs := 0
			if op.k9Swarm != nil {
				dogs = op.k9Swarm.ActiveCount()
			}
			p.sendf("║ %-12s HP:%-5d K9:%-3d  ║", op.name, op.hp, dogs)
		}
	case "5": // CAST STREAM
		header("CAST STREAM")
		docs := ledger.TYLERLoreDocsForScene(p.zoneID)
		if len(docs) == 0 {
			p.send("║ No CAST docs in this area.   ║")
		}
		for _, d := range docs {
			p.sendf("║ %-28s ║", d.ID[:min10(len(d.ID), 28)])
		}
		p.send("║ type: terminal <doc-id>      ║")
	default:
		header("INVALID TAB")
		p.send("║ Choose tab 1-5               ║")
	}
	footer()
	p.prompt()
}

// min10 returns the min of a and b (helper to avoid import of math for this).
func min10(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// districtIDForZone maps a MUD zone ID to a district social state ID.
func districtIDForZone(zoneID int) string {
	m := map[int]string{
		200: "district-residential",
		201: "district-commercial",
		202: "district-industrial",
		203: "district-underground",
		204: "district-abandoned",
		205: "district-underport",
		206: "district-coastal",
		207: "district-bacons-table",
	}
	if id, ok := m[zoneID]; ok {
		return id
	}
	return "district-residential"
}

// ── TYLER timeline system (S123-03) ───────────────────────────────────────────

// cmdTimeline shows all city timeline branches.
func cmdTimeline(p *player) {
	lines := timelineReg.SummaryLines()
	for _, l := range lines {
		p.send(l)
	}
	// Hint about district conflicts.
	all := timelineReg.All()
	if len(all) >= 2 {
		districts := []string{"district-residential", "district-commercial", "district-industrial", "district-abandoned"}
		for _, dist := range districts {
			if timelineReg.DistrictHasConflict(dist, all[len(all)-1].ID, timeline.DefaultBranch) {
				p.sendf("  [CONFLICT] %s: this district shows dual-state contradiction between branches.", dist)
			}
		}
	}
	p.prompt()
}

// cutTimelineBranchFromRogueSwarm is called by Dragon ACT when a rogue_swarm event fires.
// It cuts a new branch snapshot from the current city social state.
func cutTimelineBranchFromRogueSwarm(districtID string, now time.Time) {
	branchID := fmt.Sprintf("rogue-%s-%s", districtID, now.Format("15-04-05"))
	var inputs []timeline.SnapshotInput
	for _, id := range []string{
		"district-residential", "district-commercial", "district-industrial",
		"district-underground", "district-abandoned",
		"district-underport", "district-coastal", "district-bacons-table",
	} {
		h := nbhdReg.Get(id)
		w := watchReg.Get(id)
		sc := 0
		al := 0.0
		if h != nil {
			sc = h.MythCount()
		}
		if w != nil {
			al = w.Alertness
		}
		inputs = append(inputs, timeline.SnapshotInput{DistrictID: id, ScarCount: sc, Alertness: al})
	}
	desc := fmt.Sprintf("Rogue Swarm in %s — city state preserved at %s", districtID, now.Format("15:04:05"))
	_, _ = timelineReg.Cut(branchID, timeline.DefaultBranch, "rogue_swarm", desc, now, inputs)
}

// ── TYLER CAST terminal (S123-02) ─────────────────────────────────────────────

// cmdCAST displays the CAST terminal lore index for the current scene, or reads a doc.
// CAST terminals exist in scenes 200, 203, 204, 205 — Cairngorms is the primary archive.
func cmdCAST(p *player, docID string) {
	castScenes := map[int]bool{200: true, 203: true, 204: true, 205: true}
	if !castScenes[p.zoneID] {
		p.send("[CAST] No terminal in this area. Look for one in the Cairngorms Archive (scene 203) or Vatican Corridors (204).")
		p.prompt()
		return
	}
	if docID == "" {
		docs := ledger.TYLERLoreDocsForScene(p.zoneID)
		if len(docs) == 0 {
			p.send("[CAST] This terminal shows no accessible archive records.")
			p.prompt()
			return
		}
		p.send("[CAST TERMINAL — EASTWIND ARCHIVE]")
		p.send("Available documents (type 'cast <doc-id>' to read):")
		for _, d := range docs {
			p.sendf("  %-38s — %s", d.ID, d.Title)
		}
		p.prompt()
		return
	}
	doc := ledger.TYLERLoreDocByID(docID)
	if doc == nil {
		p.sendf("[CAST] No document with ID %q. Type 'cast' for available docs.", docID)
		p.prompt()
		return
	}
	if doc.Scene != p.zoneID {
		p.sendf("[CAST] Document %q is not accessible from this terminal.", docID)
		p.prompt()
		return
	}
	p.sendf("[CAST] Reading: %s", doc.Title)
	p.send("─────────────────────────────────────────────────────────────")
	p.send(doc.Body)
	p.send("─────────────────────────────────────────────────────────────")
	// File an archive entry receipt.
	cityLedger.Append(ledger.VerbTYLERArchiveEntry, "district-cairngorms", p.name, doc.ID, fmt.Sprintf("title=%q", doc.Title), gameclock.Now())
	p.prompt()
}

// startWorldEventAPI runs a minimal HTTP server on the given port.
// POST /api/world-events: Emily Prime can inject world events.
// GET  /api/world-events: Returns the 20 most recent events.
func startWorldEventAPI(port int) {
	mux := http.NewServeMux()
	// /actors (actor_http.go): one zone's read-only actor view for a server
	// that is not a MUD client (SHANKPIT's gfd-actors feed).
	mux.Handle("/actors", actorTransportHandler())
	mux.HandleFunc("/api/world-events", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			var req struct {
				Type     string `json:"type"`
				Message  string `json:"message"`
				District string `json:"district"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			if req.Type == "" || req.Message == "" {
				http.Error(w, "type and message required", http.StatusBadRequest)
				return
			}
			worldEventReg.Post(worldevent.Event{
				Type:     worldevent.EventType(req.Type),
				Message:  req.Message,
				District: req.District,
			})
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
		case http.MethodGet:
			recent := worldEventReg.Recent(20)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"count":  len(recent),
				"events": recent,
			})
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
	// /api/town/command (2026-08-02, HEADLESS_SESSION_NORTHSTAR.md, founder: "the real MUD
	// combat system" for GoblinFoxDragon's Town scene): runs one line through a real headless
	// player for character_id via runHeadlessCommand. Known, named gap: no auth at all on this
	// endpoint, same as /api/world-events right above it -- character_id is caller-supplied, not
	// derived from any verified identity, so anyone who can reach this port and knows a
	// character_id can act as it. Fine for apps2/mud's existing same-box/internal trust model
	// (nothing here verifies IDUNA JWTs at all, unlike IDUNA's own endpoints); a real gap if this
	// port is ever reachable from the open internet the same way IDUNA:8080 is, flagged rather
	// than fixed here -- building real JWT verification into apps2/mud would be a separate,
	// larger piece of work (this process has never verified an incoming token, only ever issued
	// outbound agent calls to IDUNA).
	mux.HandleFunc("/api/town/command", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			CharacterID string `json:"character_id"`
			Command     string `json:"command"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.CharacterID == "" {
			http.Error(w, "character_id required", http.StatusBadRequest)
			return
		}
		out, err := runHeadlessCommand(req.CharacterID, req.Command)
		if err != nil {
			// 409 for the real telnet-conflict case (M4) -- the character exists and is fine,
			// just unavailable for headless commands right now; 404 would wrongly imply it
			// doesn't exist at all. Any other error (character genuinely not found in IDUNA,
			// etc.) still reads reasonably as a client-facing 404.
			status := http.StatusNotFound
			if strings.Contains(err.Error(), "connected via telnet") {
				status = http.StatusConflict
			}
			http.Error(w, err.Error(), status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		// SetEscapeHTML(false): the real MUD output text uses ">>> LEVEL UP <<<"-style markers
		// (cmdWS/awardXP's own real formatting) -- Go's default JSON encoder HTML-escapes
		// <, >, & into </>/&, which the C client's own minimal JSON string
		// extractor (http_client.h, "controlled shape, not a real parser") doesn't unescape.
		// Found live wiring the client up to actually render this text.
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(map[string]string{"output": out})
	})
	addr := fmt.Sprintf(":%d", port)
	fmt.Printf("[WorldEvent API] listening on %s\n", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		fmt.Printf("[WorldEvent API] error: %v\n", err)
	}
}

// ── main ──────────────────────────────────────────────────────────────────────

func main() {
	port := flag.Int("port", mudPort, "MUD TCP port")
	apiPort := flag.Int("api-port", 7171, "world-events HTTP API port (0 = disabled)")
	webTrustXFF := flag.Bool("web-trust-xff", false, "trust the load balancer's X-Forwarded-For (second-to-last entry) as the client IP for the browser listener; only set behind Google's external LB")
	webPort := flag.Int("web-port", 8480, "browser WebSocket listener port (IDUNA-token auth; wotan.okemily.com/GFD; 0 = disabled)")
	sshPort := flag.Int("ssh-port", 2222, "SSH listener port, public-key/TOFU only, no identity binding yet (SSH_TRANSPORT_IDENTITY_SPEC.md Stage 4; 0 = disabled)")
	training := flag.Bool("training", false, "training server: empty world, in-memory IDUNA, var/ stores in a scratch dir, no chat bridge/SSH/browser listener (training.go)")
	fastForward := flag.Bool("fast-forward", false, "run the game loop one tick per loop as fast as the CPU allows, on its own game clock (training.go)")
	ffTPS := flag.Int("ff-tps", 0, "with --fast-forward: at most this many ticks per real second (0 = unlimited)")
	flag.Parse()

	if *training {
		dir, err := enterTrainingMode("")
		if err != nil {
			panic(err)
		}
		*sshPort, *webPort = 0, 0
		fmt.Printf("TRAINING server: empty world, in-memory IDUNA, scratch state in %s\n", dir)
	}
	if *fastForward {
		enterFastForward(time.Now(), *ffTPS) // wallclock: the game clock starts at real time, then runs on its own
		fmt.Printf("FAST-FORWARD: one %s tick per loop (max %d/s, 0 = unlimited)\n", tickRate, *ffTPS)
	}

	// VS13: replay the material ledger before anyone can gain or spend material.
	openMaterialLedger()

	// Load item definitions (non-fatal: equip restrictions skipped if missing).
	if err := itemdefReg.LoadFile("data/items.json"); err != nil {
		fmt.Printf("warn: itemdef load: %v (equip restrictions disabled)\n", err)
	}

	// Load the crystal-synthesis recipe book (non-fatal: only the legacy code recipes remain without it).
	if n, err := craft.LoadRecipesFile("data/recipes.json"); err != nil {
		fmt.Printf("warn: recipes load: %v (only built-in recipes available)\n", err)
	} else {
		fmt.Printf("loaded %d synthesis recipes\n", n)
	}

	// Load mob drop tables (non-fatal: mobs fall back to flow-drop if missing).
	if err := mobDropReg.LoadFile("data/mob_drops.json"); err != nil {
		fmt.Printf("warn: mobdrop load: %v (drop tables disabled, flow-drop only)\n", err)
	}

	// S412-05/S412-10, founder real-time: "we need hot reload for that" (item data) / "also that
	// should be hot reload" (mob-drop rates). Both registries' own LoadFile/LoadJSON are already
	// safe to call more than once -- each is a plain map keyed by a stable ID
	// (itemdef.Registry.byID/byName, mobdrop.Registry.byKind), so re-loading just overwrites the
	// same keys rather than duplicating or leaking entries. A real SIGHUP handler (standard,
	// long-established Unix daemon convention for "reload config without restart" -- e.g. nginx,
	// most syslog daemons) rather than a new in-game command: this MUD has no admin/GM role
	// concept in its own command dispatch at all today (checked directly, real gap named, not
	// silently invented here), so a bare in-game command would be reachable by any guest with no
	// gate; a signal only reaches someone who already has shell access to the box, the same real
	// trust boundary every other ops action in this monorepo (systemctl restart, editing
	// data/items.json itself) already relies on.
	go watchForReloadSignal()

	// HAMR WORLD PROCEDURAL BIOMES (PARENA-first): the server owns the world seed that any
	// future procedural terrain work will be keyed on. Store it once under var/, same shape as
	// the other persistent server state (mudCharCache, mudPlayerIDCache, mud-hnm.json). First
	// boot with no saved seed mints a real random int64 and persists it; later boots reuse the
	// saved value so world init is deterministic across restarts. Currently read-only — existing
	// authored zones keep their current biome mapping (WtZoneBiome) until procedural terrain is
	// wired in.
	guaranteeNonZeroSeed()

	gw = initWorld()
	initTRAPXCity()
	hnmInit(gameclock.Now()) // spawn the 24-hour end-game mobs whose timers have run out

	go gameLoop()
	go svPeersLoop() // svpeers.go: the other heroes, 4 times a second, to SURVIVAL clients
	if !trainingMode {
		go globalChatPoller() // IDUNA chat bridge: never in training
	}

	// Start world-event HTTP API if enabled.
	if *apiPort > 0 {
		go startWorldEventAPI(*apiPort)
	}

	// SSH_TRANSPORT_IDENTITY_SPEC.md Stage 4 (§2): a second, real listener alongside telnet, not
	// a replacement -- §1's own port-22 swap is a later, separate stage (6), gated on identity
	// binding (5) landing first. See ssh_listener.go for the real implementation.
	if *sshPort > 0 {
		go startSSHListener(*sshPort)
	}
	// Browser transport (ws_listener.go): same handleConn, identity from an IDUNA SSO token.
	if *webPort > 0 {
		wsTrustXFF = *webTrustXFF
		go startWebListener(*webPort)
	}

	addr := fmt.Sprintf(":%d", *port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		panic(fmt.Sprintf("listen: %v", err))
	}
	fmt.Printf("GoblinFoxDragon: Hamr World listening on %s\n", addr)
	fmt.Printf("Connect: nc localhost %d\n", *port)

	for {
		conn, err := ln.Accept()
		if err != nil {
			fmt.Printf("accept: %v\n", err)
			continue
		}
		disableNagle(conn)
		go handleConn(conn, true, nil, false) // telnet: guest, no preset identity, client echoes locally
	}
}

// restoreSavedPlace puts a returning character back where it was saved (founder 2026-12-03: "PERSISTANCE PLEASE ... it always
// spawns me in meadow still"). The live connect path never read the saved scene or position back: every login started in the
// Meadow at its centre. A saved spot outside the zone (rows written before the z fix stored zone*1000 as z) or an unknown zone
// falls back to that zone's spawn, or the Meadow's.
func restoreSavedPlace(p *player, ch *idunaclient.Character) {
	if ch == nil || gw == nil || gw.zoneMgr == nil {
		return
	}
	z, ok := gw.zoneMgr.Get(ch.SceneID)
	if !ok {
		return
	}
	p.zoneID = ch.SceneID
	if savedSpotOK(ch.PosX) && savedSpotOK(ch.PosZ) && !(ch.PosX == 0 && ch.PosZ == 0 && ch.SceneID != 0) {
		p.pos = mob.Pos{X: ch.PosX, Y: ch.PosY, Z: ch.PosZ}
	} else {
		p.pos = mob.Pos{X: z.SpawnX, Y: z.SpawnY, Z: z.SpawnZ}
	}
}

// a saved coordinate inside a zone (zones are 84 GFD units across; wm_mobsync's MsClamp keeps the hero within them)
func savedSpotOK(v float64) bool { return v >= -60 && v <= 60 }
