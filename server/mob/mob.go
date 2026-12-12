// Package mob implements server-authoritative mob entities for DragonsNShit.
//
// # Mob lifecycle
//
//	Spawn → Idle → [player enters aggro range] → Pursuing → [in melee] → attacking
//	                                                       → [leash exceeded] → Returning → Idle
//	Any state → [HP ≤ 0] → Dead
//
// # Tagging
//
// The first character to deal damage to a mob claims the tag. The tag is permanent
// for the mob's lifetime — subsequent hitters do not steal it. On death, the tagger
// is credited for XP and loot rights. This mirrors FFXI's claim system.
//
// # Auto-attack
//
// Both mobs and players auto-attack on a swing timer:
//   - Mob:    calls back via Tick() events; damage delivered to player slot.
//   - Player: caller maintains a PlayerCombat per slot; call TickPlayer() each server frame.
package mob

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"time"

	"dragonsnshit/server/gameclock"
)

// Pos is a 3-D world position (avoids import cycle with server/system).
type Pos struct{ X, Y, Z float64 }

func dist(a, b Pos) float64 {
	dx, dy, dz := a.X-b.X, a.Y-b.Y, a.Z-b.Z
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}

// Dist is the exported form of dist, for callers outside this package (e.g.
// apps2/mud's cmdAttack, which needs to know whether a player is in melee
// range before committing to an approach).
func Dist(a, b Pos) float64 { return dist(a, b) }

func moveToward(from, to Pos, speed float64) Pos {
	d := dist(from, to)
	if d <= speed || d == 0 {
		return to
	}
	t := speed / d
	return Pos{
		X: from.X + (to.X-from.X)*t,
		Y: from.Y + (to.Y-from.Y)*t,
		Z: from.Z + (to.Z-from.Z)*t,
	}
}

// PersonalSpace is how close (GFD units, centre to centre) a pursuing mob comes to its target: bodies are ~0.2 wide, so this
// leaves a clear gap. A mob whose melee range is shorter stops at 80% of that range instead, so it can still swing.
const PersonalSpace = 0.6

// Standoff is the distance m stops at from the player it is chasing.
func (m *Mob) Standoff() float64 {
	if r := m.MeleeRange * 0.8; r < PersonalSpace {
		return r
	}
	return PersonalSpace
}

// moveTowardStop moves from toward to by at most speed, but never closer than stop; already inside stop, it stays put
// (it does not back away).
func moveTowardStop(from, to Pos, speed, stop float64) Pos {
	d := dist(from, to)
	if d <= stop {
		return from
	}
	if d-stop <= speed {
		t := (d - stop) / d
		return Pos{X: from.X + (to.X-from.X)*t, Y: from.Y + (to.Y-from.Y)*t, Z: from.Z + (to.Z-from.Z)*t}
	}
	return moveToward(from, to, speed)
}

// MobState is the AI state of a mob.
type MobState int

const (
	StateIdle       MobState = iota
	StatePursuing            // moving toward aggro target
	StateReturning           // leashed; moving back to home position
	StateDead
	StateBurrowed // underground; untargetable until burrow expires
)

func (s MobState) String() string {
	switch s {
	case StateIdle:
		return "idle"
	case StatePursuing:
		return "pursuing"
	case StateReturning:
		return "returning"
	case StateDead:
		return "dead"
	case StateBurrowed:
		return "burrowed"
	default:
		return "unknown"
	}
}

// Mob is a single server-authoritative mobile entity.
// All fields are owned by the single server goroutine.
type Mob struct {
	ID       string
	Kind     string // "skeleton", "wolf", "goblin", … -- the real identity used for loot/quest/AI lookups, never overridden by DisplayName
	// DisplayName is a real, optional player-facing name override for a difficulty-tier variant
	// of Kind (GFD-MOBSPAWN-001 Phase 4, founder real-time: "they like to have some way harder
	// mobs pretty close to lower level mobs with the same model and texture just a different
	// name"). Empty means "just show Kind," the pre-existing behavior. Deliberately does NOT
	// change Kind itself -- loot (dropsForMob), quest tracking, and AI dispatch all still key off
	// the real base Kind, so a variant inherits its base's drop table automatically rather than
	// needing its own (the founder's own real decision on this).
	DisplayName string
	SceneID  int
	Pos      Pos
	HomePos  Pos // spawn anchor; leash resets here
	HP       int
	MaxHP    int
	State    MobState
	AggroSlot   string // slot key of current aggro target; "" = none
	TaggerSlot  string // slot key of first hitter; "" = untagged
	TaggedAt    time.Time
	AggroRange  float64
	LeashRange  float64
	MeleeRange  float64
	MoveSpeed   float64 // units per second
	SwingDelay  time.Duration
	MeleeDamage int
	lastSwing   time.Time
	DiedAt      time.Time

	// Burrow fields — non-zero enables periodic burrowing (e.g. worms).
	BurrowInterval time.Duration // how often to burrow; 0 = never
	BurrowDuration time.Duration // how long to stay underground
	lastBurrow     time.Time     // when the last burrow began (zero = never burrowed)
	burrowEnd      time.Time     // when the current burrow finishes
	// BurrowTravel: a chasing mob out of reach does not walk; it goes under, and surfaces beside its target (founder 2026-12-03:
	// "the worms move by despawning and then moving and then respawning currently king worm can just run after me").
	BurrowTravel bool
	burrowTo     Pos  // where a travelling burrow comes up
	burrowGo     bool // the current burrow is a travel (keeps its aggro, comes up pursuing)

	// Crowd control / status effects (cc.go).
	CCResist         float64 // 0-1 resistance to hard CC; NM IDs default to NMCCResist
	cc               *ccState // nil until the first effect lands; a pointer keeps Mob comparable
}

func (m *Mob) alive() bool     { return m.State != StateDead }
// burrowWait is how long after the last burrow the next one comes: between half and all of BurrowInterval, picked
// from a hash of the mob's ID and its last burrow so a pack spawned together drifts apart instead of diving in unison
// (founder 2026-12-01: the worms "spam up and down", "can we have that happen less often").
func (m *Mob) burrowWait() time.Duration {
	h := fnv.New32a()
	h.Write([]byte(m.ID))
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(m.lastBurrow.UnixNano()))
	h.Write(b[:])
	half := m.BurrowInterval / 2
	if half <= 0 {
		return m.BurrowInterval
	}
	return m.BurrowInterval - time.Duration(uint64(h.Sum32())%uint64(half))
}

// BurrowTravelFor: how long a travelling burrow stays under.
const BurrowTravelFor = 1500 * time.Millisecond

func (m *Mob) targetable() bool { return m.alive() && m.State != StateBurrowed }

// Label returns the real, player-facing name for this mob -- DisplayName if a difficulty-tier
// variant set one (see the field's own doc comment), otherwise the plain Kind, matching every
// caller's pre-existing behavior before variants existed.
func (m *Mob) Label() string {
	if m.DisplayName != "" {
		return m.DisplayName
	}
	return m.Kind
}

// EventKind classifies a combat event returned by Tick.
type EventKind int

const (
	EvtMobAggro    EventKind = iota // mob targeted a player
	EvtMobAttack                    // mob swung at player (damage delivered)
	EvtMobReset                     // mob leashed back to home
	EvtMobDied                      // mob died; Tagger = who gets credit
	EvtMobBurrow                    // mob began burrowing (untargetable)
	EvtMobSurface                   // mob surfaced from burrow
)

// Event is a single combat occurrence produced by Tick or Hit.
type Event struct {
	Kind   EventKind
	MobID  string
	Slot   string // player slot involved
	Damage int    // set for EvtMobAttack
	Tagger string // set for EvtMobDied
}

// HitResult is returned by Hit.
type HitResult struct {
	Woke   bool // true if this direct hit broke a Sleep
	Dealt  int  // damage actually applied (capped at remaining HP)
	Died   bool // true if this hit killed the mob
	Tagged bool // true if this hit set the tag (first damaging hit)
}

// PlayerCombat tracks one player's auto-attack state.
// The server main loop maintains one per connected slot.
type PlayerCombat struct {
	TargetMobID string
	SwingDelay  time.Duration // weapon speed; default DefaultPlayerSwingDelay
	BaseDamage  int           // base melee damage
	MeleeRange  float64       // melee reach
	lastSwing   time.Time
}

const (
	DefaultPlayerSwingDelay = 2 * time.Second
	DefaultPlayerDamage     = 20
	DefaultPlayerMeleeRange = 3.0
	DefaultMobMoveSpeed     = 5.0  // units/sec
	DefaultMobMeleeRange    = 2.0
	DefaultMobSwingDelay    = 3 * time.Second
	DefaultMobDamage        = 10
	DefaultAggroRange       = 20.0
	// PassiveAggroRange: never aggroes on sight or sound, only fights back when hit (FFXI's passive mobs: rabbits, mice,
	// worms, the newbie fields). 0 cannot mean that: Spawn turns 0 into DefaultAggroRange.
	PassiveAggroRange = -1.0
	DefaultLeashRange       = 50.0
)

var (
	ErrMobNotFound = errors.New("mob not found")
	ErrMobDead     = errors.New("mob is dead")
	ErrNoTarget    = errors.New("no target set")
	ErrOutOfRange  = errors.New("out of range")
)

// Registry holds all mobs for a zone/scene set.
type Registry struct {
	mobs map[string]*Mob
}

// New returns an empty Registry.
func New() *Registry { return &Registry{mobs: make(map[string]*Mob)} }

// Spawn adds a new mob. Returns error if ID is already taken.
func (reg *Registry) Spawn(m Mob) error {
	if _, ok := reg.mobs[m.ID]; ok {
		return fmt.Errorf("mob %q already exists", m.ID)
	}
	if m.AggroRange == 0 {
		m.AggroRange = DefaultAggroRange
	}
	if m.LeashRange == 0 {
		m.LeashRange = DefaultLeashRange
	}
	if m.MeleeRange == 0 {
		m.MeleeRange = DefaultMobMeleeRange
	}
	if m.MoveSpeed == 0 {
		m.MoveSpeed = DefaultMobMoveSpeed
	}
	if m.SwingDelay == 0 {
		m.SwingDelay = DefaultMobSwingDelay
	}
	if m.MeleeDamage == 0 {
		m.MeleeDamage = DefaultMobDamage
	}
	reg.mobs[m.ID] = &m
	return nil
}

// Get returns a mob by ID.
func (reg *Registry) Get(id string) (*Mob, bool) {
	m, ok := reg.mobs[id]
	return m, ok
}

// Revive resets an already-registered mob back to a fresh, alive state in
// place, at pos. Hit never removes a dead mob from the registry -- it only
// flips State to StateDead -- so the corpse's ID is always still present.
// That means Spawn is the wrong call for bringing a mob back: it rejects any
// ID already in the registry, so a caller that (reasonably) tried Spawn to
// respawn a dead mob got "mob already exists" back and, if that error went
// unchecked, the mob just sat there dead forever (the real, live bug this
// method fixes -- founder-reported: "mobs just sit dead in the mobs table
// and dont respawn"). Combat state (aggro, tag, death time, burrow) is
// cleared too, so the revived mob behaves as a genuinely fresh spawn rather
// than a corpse with its old life's tag still attached.
// Returns ErrMobNotFound if id was never registered -- callers should Spawn
// in that case instead.
func (reg *Registry) Revive(id string, pos Pos) error {
	m, ok := reg.mobs[id]
	if !ok {
		return ErrMobNotFound
	}
	m.HP = m.MaxHP
	m.State = StateIdle
	m.Pos = pos
	m.AggroSlot = ""
	m.TaggerSlot = ""
	m.TaggedAt = time.Time{}
	m.DiedAt = time.Time{}
	m.lastBurrow = time.Time{}
	m.burrowEnd = time.Time{}
	m.cc = nil
	return nil
}

// All returns a snapshot of all mob IDs.
func (reg *Registry) All() []string {
	out := make([]string, 0, len(reg.mobs))
	for id := range reg.mobs {
		out = append(out, id)
	}
	return out
}

// Hit applies damage from a player to a mob and updates tagging.
// Returns HitResult and any events (EvtMobDied).
func (reg *Registry) Hit(mobID, attackerSlot string, damage int) (HitResult, []Event, error) {
	return reg.hit(mobID, attackerSlot, damage, true)
}

func (reg *Registry) hit(mobID, attackerSlot string, damage int, direct bool) (HitResult, []Event, error) {
	m, ok := reg.mobs[mobID]
	if !ok {
		return HitResult{}, nil, ErrMobNotFound
	}
	if !m.alive() {
		return HitResult{}, nil, ErrMobDead
	}
	if !m.targetable() {
		return HitResult{}, nil, ErrMobDead // burrowed: same error class, unhittable
	}

	res := HitResult{}

	// Tag on first damaging hit.
	if m.TaggerSlot == "" && damage > 0 {
		m.TaggerSlot = attackerSlot
		m.TaggedAt = gameclock.Now()
		res.Tagged = true
	}

	// Apply damage.
	actual := damage
	if actual > m.HP {
		actual = m.HP
	}
	m.HP -= actual
	res.Dealt = actual
	if direct && actual > 0 && m.HP > 0 {
		res.Woke = m.wake(gameclock.Now())
	}

	var events []Event
	if m.HP <= 0 {
		m.State = StateDead
		m.DiedAt = gameclock.Now()
		res.Died = true
		events = append(events, Event{
			Kind:   EvtMobDied,
			MobID:  m.ID,
			Slot:   attackerSlot,
			Tagger: m.TaggerSlot,
		})
	} else if m.AggroSlot == "" {
		// First hit aggroes the mob if it wasn't already engaged.
		m.AggroSlot = attackerSlot
		m.State = StatePursuing
		events = append(events, Event{Kind: EvtMobAggro, MobID: m.ID, Slot: attackerSlot})
	}

	return res, events, nil
}

// PlayerPositions is the snapshot of player positions passed to Tick.
type PlayerPositions struct {
	Slot    string
	SceneID int
	Pos     Pos
}

// Tick advances all mob AI by dt seconds, using player positions for aggro/chase.
// Returns all events that occurred this tick (mob attacks, deaths, resets).
func (reg *Registry) Tick(now time.Time, dt float64, players []PlayerPositions) []Event {
	var events []Event
	for _, m := range reg.mobs {
		if !m.alive() {
			continue
		}
		evts := tickMob(m, now, dt, players)
		events = append(events, evts...)
	}
	return events
}

func tickMob(m *Mob, now time.Time, dt float64, players []PlayerPositions) []Event {
	var events []Event

	events = append(events, tickEffects(m, now)...)
	if !m.alive() {
		return events
	}
	if m.Has(FxSleep) || m.Has(FxStun) {
		return events // frozen: no aggro scan, no chase, no swing
	}

	// Handle burrow surface: if currently burrowed and the burrow has ended, surface.
	if m.State == StateBurrowed {
		if now.After(m.burrowEnd) {
			m.State = StateIdle
			if m.burrowGo {
				m.burrowGo = false
				m.Pos = m.burrowTo
				if m.AggroSlot != "" {
					m.State = StatePursuing
				}
			}
			events = append(events, Event{Kind: EvtMobSurface, MobID: m.ID})
		}
		return events // burrowed mobs do nothing else this tick
	}

	// Check whether it's time to burrow (only from Idle).
	if m.BurrowInterval > 0 && m.State == StateIdle {
		if m.lastBurrow.IsZero() {
			// Delay first burrow by one (jittered) interval from spawn.
			m.lastBurrow = now
		}
		triggerTime := m.lastBurrow.Add(m.burrowWait())
		if now.After(triggerTime) {
			m.State = StateBurrowed
			m.lastBurrow = now
			m.burrowEnd = now.Add(m.BurrowDuration)
			m.AggroSlot = "" // drop aggro on burrow
			events = append(events, Event{Kind: EvtMobBurrow, MobID: m.ID})
			return events
		}
	}

	switch m.State {
	case StateIdle:
		// Scan for players in aggro range (same scene).
		for _, p := range players {
			if p.SceneID != m.SceneID {
				continue
			}
			if dist(m.Pos, p.Pos) <= m.AggroRange {
				m.AggroSlot = p.Slot
				m.State = StatePursuing
				events = append(events, Event{Kind: EvtMobAggro, MobID: m.ID, Slot: p.Slot})
				break
			}
		}

	case StatePursuing:
		// Find current aggro target's position.
		targetPos, found := findPlayer(m.AggroSlot, m.SceneID, players)
		if !found {
			// Target left the scene — reset.
			m.AggroSlot = ""
			m.State = StateReturning
			break
		}

		// Leash check.
		if dist(m.HomePos, m.Pos) > m.LeashRange {
			m.AggroSlot = ""
			m.State = StateReturning
			m.HP = m.MaxHP // full heal on leash (standard MMO behaviour)
			events = append(events, Event{Kind: EvtMobReset, MobID: m.ID})
			break
		}

		// Move toward target -- and stop short of it, inside the melee range (founder 2026-11-30: "we dont want the mob and the
		// player to be standing on top of eachother").
		if m.BurrowTravel && !m.Has(FxBind) && dist(m.Pos, targetPos) > m.MeleeRange+1.0 {
			// under, and up beside the target in BurrowTravelFor; aggro kept
			m.burrowTo = moveTowardStop(m.Pos, targetPos, dist(m.Pos, targetPos), m.Standoff())
			m.burrowGo = true
			m.State = StateBurrowed
			m.burrowEnd = now.Add(BurrowTravelFor)
			events = append(events, Event{Kind: EvtMobBurrow, MobID: m.ID})
			return events
		}
		if !m.Has(FxBind) && !m.BurrowTravel {
			step := m.MoveSpeed * dt
			m.Pos = moveTowardStop(m.Pos, targetPos, step, m.Standoff())
		}

		// Melee check.
		if dist(m.Pos, targetPos) <= m.MeleeRange {
			delay, lost, dmg := swingModifiers(m, m.MeleeDamage)
			if now.Sub(m.lastSwing) >= delay {
				m.lastSwing = now
				if !lost {
					events = append(events, Event{
						Kind:   EvtMobAttack,
						MobID:  m.ID,
						Slot:   m.AggroSlot,
						Damage: dmg,
					})
				}
			}
		}

	case StateReturning:
		step := m.MoveSpeed * dt
		m.Pos = moveToward(m.Pos, m.HomePos, step)
		if dist(m.Pos, m.HomePos) < 0.1 {
			m.Pos = m.HomePos
			m.State = StateIdle
		}
	}

	return events
}

// ReadyToSwing performs TickPlayer's own real timing/target-validity/range gating WITHOUT
// resolving any damage -- split out (2026-09-12, GoblinFoxDragon/docs2/
// JOB_SPELL_SYSTEM_NORTHSTAR.md §5) so a caller with access to real per-job STR/DEX/VIT/AGI
// stats (apps2/mud, which this package deliberately stays agnostic of -- server/mob has no
// server/job import anywhere) can compute a real accuracy/crit/damage roll itself before calling
// Hit, instead of always using combat's own flat BaseDamage the way TickPlayer below still does.
// TickPlayer itself is UNCHANGED (calls this internally, then Hit with the flat damage) --
// existing callers/tests keep working exactly as before this split.
//
// Returns ("", nil) if it is not yet time to swing (not an error -- same "not yet time" case
// TickPlayer's own doc comment already describes), one of TickPlayer's own real error sentinels
// (ErrNoTarget/ErrMobNotFound/ErrMobDead/ErrOutOfRange) for a genuine problem, or the real target
// mobID once it's time to swing and the target is a real, in-range, alive mob -- at which point
// combat.lastSwing has already been advanced, exactly as TickPlayer's own swing-timer gate always
// did, so the caller must not call this again this tick expecting a second real swing.
func (reg *Registry) ReadyToSwing(combat *PlayerCombat, playerPos Pos, playerSceneID int, now time.Time) (string, error) {
	if combat.TargetMobID == "" {
		return "", ErrNoTarget
	}
	if combat.SwingDelay == 0 {
		combat.SwingDelay = DefaultPlayerSwingDelay
	}
	if combat.MeleeRange == 0 {
		combat.MeleeRange = DefaultPlayerMeleeRange
	}

	// Swing timer gate.
	if now.Sub(combat.lastSwing) < combat.SwingDelay {
		return "", nil // not yet time
	}

	m, ok := reg.mobs[combat.TargetMobID]
	if !ok {
		return "", ErrMobNotFound
	}
	if !m.alive() {
		combat.TargetMobID = ""
		return "", ErrMobDead
	}
	if !m.targetable() {
		return "", ErrMobDead // burrowed
	}
	if m.SceneID != playerSceneID {
		return "", ErrOutOfRange
	}
	if dist(playerPos, m.Pos) > combat.MeleeRange {
		return "", ErrOutOfRange
	}

	combat.lastSwing = now
	return combat.TargetMobID, nil
}

// ReadyToSwingAt is ReadyToSwing for a target that is not a mob (a duel opponent): the same
// swing timer and the same reach, measured to targetPos. Returns true once it is time to swing
// and the target is in reach (lastSwing is then advanced), false if it is not yet time, and
// ErrOutOfRange if the target is too far (the timer is not spent).
func (combat *PlayerCombat) ReadyToSwingAt(playerPos, targetPos Pos, now time.Time) (bool, error) {
	if combat.SwingDelay == 0 {
		combat.SwingDelay = DefaultPlayerSwingDelay
	}
	if combat.MeleeRange == 0 {
		combat.MeleeRange = DefaultPlayerMeleeRange
	}
	if combat.BaseDamage == 0 {
		combat.BaseDamage = DefaultPlayerDamage
	}
	if now.Sub(combat.lastSwing) < combat.SwingDelay {
		return false, nil
	}
	if dist(playerPos, targetPos) > combat.MeleeRange {
		return false, ErrOutOfRange
	}
	combat.lastSwing = now
	return true, nil
}

// MeleeRangeOrDefault is the player's reach: MeleeRange, or DefaultPlayerMeleeRange when unset.
func (combat *PlayerCombat) MeleeRangeOrDefault() float64 {
	if combat.MeleeRange == 0 {
		return DefaultPlayerMeleeRange
	}
	return combat.MeleeRange
}

// TickPlayer processes one player's auto-attack for the current tick.
// playerPos and playerSceneID describe the attacker's current state.
// Returns a HitResult and any events (including EvtMobDied) if a swing landed.
// Returns ErrNoTarget if no target is set, ErrOutOfRange if mob is too far,
// ErrMobDead if target is dead.
func (reg *Registry) TickPlayer(
	slot string,
	combat *PlayerCombat,
	playerPos Pos,
	playerSceneID int,
	now time.Time,
) (HitResult, []Event, error) {
	if combat.BaseDamage == 0 {
		combat.BaseDamage = DefaultPlayerDamage
	}
	mobID, err := reg.ReadyToSwing(combat, playerPos, playerSceneID, now)
	if err != nil {
		return HitResult{}, nil, err
	}
	if mobID == "" {
		return HitResult{}, nil, nil // not yet time
	}
	return reg.Hit(mobID, slot, combat.BaseDamage)
}

func findPlayer(slot string, sceneID int, players []PlayerPositions) (Pos, bool) {
	for _, p := range players {
		if p.Slot == slot && p.SceneID == sceneID {
			return p.Pos, true
		}
	}
	return Pos{}, false
}
