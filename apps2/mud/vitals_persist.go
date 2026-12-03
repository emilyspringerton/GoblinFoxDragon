package main

// vitals_persist.go keeps a character's CURRENT HP and MP across logins and restarts.
//
// Founder real-time 2026-12-03: "when we refresh the page or re login it starts us with low
// health and no mana i dunno if its just hard coded or what it should keep track of the current
// health and mana on the server and when the character logs back in it shouldnt be reset".
//
// Root cause, checked directly: every player struct is built at connect time with a level-1
// WARRIOR's pools (`startHP, _ := job.HPAtLevel(job.WAR, 1)` in handleConn's own player literal,
// and again in getOrCreateHeadlessPlayer). applyFetchedCharacter then loads the real job and
// level and calls applyJobStats, which only ever CAPS hp/mp DOWN to the new maximum -- it never
// raises them. A level-41 RDM therefore logged in at a level-1 warrior's HP and 0 MP on every
// single reconnect, and nothing anywhere had ever stored the current pools at all (IDUNA's
// characters row carries level/XP/job/position/home point, no vitals).
//
// The fix follows quest_persist.go's already-proven shape: a small server-side JSON store under
// var/ (the PVC in the gfd image, so it survives redeploys) keyed by IDUNA character_id, written
// by the 1 Hz tick whenever a player's HP/MP actually changed and again on disconnect, and
// restored AFTER the real job/level (applyJobStats) is known. Guest connections with no
// character_id are not persisted, exactly like quests.
//
// Real, honest scope note: this lives in the MUD rather than in IDUNA because IDUNA's characters
// table has no hp/mp columns yet (and that repo is not part of this checkout). Promote this to an
// IDUNA character field -- UpdateVitals beside UpdateHome -- when that schema work is in the
// loop; the call sites here already look exactly like the level/Flow ones that were promoted.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// charVitals is what is saved per character. Only the current pools are stored: the maxima are
// re-derived from the character's job, level and gear at login, so a level-up or a gear change
// can never leave a saved maximum stale.
type charVitals struct {
	HP int `json:"hp"`
	MP int `json:"mp"`
}

type vitalsStore struct {
	path string
	mu   sync.Mutex
	data map[string]charVitals
}

var mudVitalsStore = newVitalsStore("var/mud-vitals.json")

func newVitalsStore(path string) *vitalsStore {
	s := &vitalsStore{path: path, data: make(map[string]charVitals)}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &s.data)
	}
	if s.data == nil {
		s.data = make(map[string]charVitals)
	}
	return s
}

// load returns the character's saved vitals, if any.
func (s *vitalsStore) load(charID string) (charVitals, bool) {
	if charID == "" {
		return charVitals{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.data[charID]
	return v, ok
}

// save records the character's current vitals and writes the file atomically. Returns whether the
// write actually landed -- callers only advance their synced baseline on a success, so a failed
// write (disk full, read-only mount) is retried on the next tick instead of being lost for good.
func (s *vitalsStore) save(charID string, v charVitals) bool {
	if charID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[charID] = v
	out, err := json.Marshal(s.data)
	if err != nil {
		return false
	}
	_ = os.MkdirAll(filepath.Dir(s.path), 0755)
	tmp := s.path + ".tmp"
	if os.WriteFile(tmp, out, 0644) != nil {
		return false
	}
	return os.Rename(tmp, s.path) == nil
}

// savePlayer snapshots p's live pools for charID.
func (s *vitalsStore) savePlayer(charID string, p *player) bool {
	if p == nil {
		return false
	}
	return s.save(charID, charVitals{HP: p.hp, MP: p.mp})
}

// restore puts a character's saved pools back on p. It must run AFTER the real job/level have been
// applied (applyJobStats / the headless constructor's own HPAtLevel), so the clamp is against the
// character's real maximum rather than the level-1 defaults every player literal starts with.
//
// No saved row means this character has not logged in since vitals persistence shipped: they come
// back WHOLE, never on the level-1 warrior defaults that caused the reported bug -- but that also
// means their first post-deploy login is a full heal, which is the honest, intended one-time
// reset. A saved 0 (logged out KO'd) restores to 1 HP so the session is not stuck at zero with no
// KO state behind it; the death flow is a live-session concern, not a login one.
func (s *vitalsStore) restore(p *player, charID string) {
	if p == nil || charID == "" {
		return
	}
	if p.maxHP <= 0 {
		return // nothing coherent to clamp against; leave the constructor's own values alone
	}
	if v, ok := s.load(charID); ok {
		p.hp = clampInt(v.HP, 1, p.maxHP)
		p.mp = clampInt(v.MP, 0, p.maxMP)
	} else {
		p.hp = p.maxHP
		p.mp = p.maxMP
	}
	p.syncedHP, p.syncedMP = p.hp, p.mp
}

// syncCharVitals persists p's live HP/MP once a second when either has changed since the last
// successful write -- the same delta-sync shape (and the same "never lose more than a tick of
// play" reasoning) as char_progress_sync.go's level/XP/Flow sync. Safe to call every tick for
// every player; a guest with no character_id is skipped.
func syncCharVitals(p *player) {
	if gw == nil || p == nil {
		return
	}
	charID := gw.charIDBySlot[p.slot]
	if charID == "" {
		return
	}
	if p.hp == p.syncedHP && p.mp == p.syncedMP {
		return
	}
	if mudVitalsStore.save(charID, charVitals{HP: p.hp, MP: p.mp}) {
		p.syncedHP, p.syncedMP = p.hp, p.mp
	}
}
