// seedstore.go — server-side terrain seed persistence for Hamr World procedural biomes.
//
// One file, one value. On first boot with no saved seed we mint a real random 64-bit
// world seed and persist it; on every later boot we reload the same seed so world init is
// deterministic across restarts. The seed is authored once, per server instance, and only
// changes when an operator explicitly rewrites var/world-seed.json (future: admin command).
//
// This is the smallest procedural-flavoured change that keeps the existing authored zones
// intact: current zone→biome mapping (WtZoneBiome) is preserved, and the seed is stored
// where other long-lived server state already lives (var/*.json), same load/save shape as
// mudCharCache / mudPlayerIDCache.

package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math/rand"
	"os"
	"sync"
	"time"
)

// worldSeedStore is a single-value JSON store under var/.
type worldSeedStore struct {
	path string
	mu   sync.Mutex
	data struct {
		Seed int64 `json:"seed"`
	}
}

// worldSeedPath is where the world seed is kept; a var so --training can point it at a scratch dir.
var worldSeedPath = "var/world-seed.json"

// loadWorldSeed returns the persisted world seed, or 0 when no seed has been saved yet.
func loadWorldSeed() int64 {
	c := &worldSeedStore{path: worldSeedPath}
	if raw, err := os.ReadFile(c.path); err == nil {
		if dec := json.NewDecoder(bytes.NewReader(raw)); dec.More() {
			if err := dec.Decode(&c.data); err == nil && c.data.Seed != 0 {
				return c.data.Seed
			}
		}
	}
	return 0
}

// saveWorldSeed persists the current world seed. Safe to call multiple times.
func saveWorldSeed(seed int64) {
	c := &worldSeedStore{path: worldSeedPath}
	c.data.Seed = seed
	if raw, err := json.Marshal(c.data); err == nil {
		_ = os.WriteFile(c.path, raw, 0644)
	}
}

// worldSeed returns the server-authoritative world seed. First boot with no saved seed
// mints a real random int64 and persists it; later boots reuse the saved value so world
// init stays deterministic across restarts.
func worldSeed() int64 {
	seed := loadWorldSeed()
	if seed != 0 {
		return seed
	}
	// First boot: real random seed. crypto/rand here would be the stricter choice, but the
	// existing char-cache / player-id helpers already use math/rand + time fallback in this
	// module, so match that level of rigour for the v0 seed store.
	seed = randInt64()
	saveWorldSeed(seed)
	return seed
}

// randInt64 is a small helper that returns a non-zero int64 suitable for use as a world
// seed. A zero seed would make downstream modulo/shift tricks collapse, so we ensure
// nonzero.
func randInt64() int64 {
	for {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			// Extremely unlikely on a modern box; fall back to a time-based non-zero value.
			return timeNowNashorn()
		}
		v := int64(binary.BigEndian.Uint64(b[:]))
		if v != 0 {
			return v
		}
	}
}

// timeNowNashorn is the same nanosecond clock the existing world init already uses for its
// per-run RNG; kept here only so seed minting has a fallback path that is obviously non-zero.
func timeNowNashorn() int64 {
	return time.Now().UnixNano() // wallclock: seed entropy, not game time
}

// guaranteeNonZeroSeed exists so downstream code can assert the stored seed is never 0 at
// startup, even if someone hand-edits var/world-seed.json.
func guaranteeNonZeroSeed() {
	if loadWorldSeed() == 0 {
		saveWorldSeed(randInt64())
	}
}
