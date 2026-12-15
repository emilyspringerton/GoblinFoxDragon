// Package actor defines the server's neutral Actor API contract.
//
// An actor is any server-authoritative entity that can be observed and acted
// on: today that is an existing GFD mob (server/mob), and the same contract is
// meant for players and for Hamr World views of server entities without a
// second state model.
//
// This package deliberately holds no game state and imports no game package. It
// is the shape callers agree on, not an implementation: server/mob supplies the
// facts and keeps owning mob AI, position, health, aggro and combat, and
// apps2/mud routes actions into those existing paths.
package actor

// ID is a stable, namespaced actor identity. The namespacing keeps a mob and a
// player with the same underlying key apart, and keeps an ID valid across
// observations, zone changes and reconnects as long as the entity exists.
type ID string

// Kind classifies an actor. Mobs and players are adapted; the two share this
// contract rather than each growing a state model of its own.
type Kind string

const (
	KindMob    Kind = "mob"
	KindPlayer Kind = "player"
	// KindNPC is a townsperson: a quest giver, a vendor, a trainer. Nobody
	// attacks, moves or parties with an NPC through this contract. A caller in
	// the same zone may talk to one, and take and hand in its quests
	// (ActionTalk, ActionQuestAccept, ActionQuestTurnIn); the quest journal
	// stays the authority, exactly as for the MUD's talk and quest commands.
	KindNPC Kind = "npc"
)

// MobID returns the actor identity of the server mob with the given mob ID.
func MobID(mobID string) ID { return ID("mob:" + mobID) }

// PlayerID returns the actor identity of the player in the given slot.
func PlayerID(slot string) ID { return ID("player:" + slot) }

// NPCID returns the actor identity of the NPC with the given NPC ID.
func NPCID(npcID string) ID { return ID("npc:" + npcID) }

// Action is one typed actor-facing request.
type Action string

const (
	// ActionObserve reads the actor's current facts. Always supported.
	ActionObserve Action = "observe"
	// ActionMove asks the actor to move. A mob does not accept it: its
	// movement is owned by the server AI (aggro chase, leash, burrow travel),
	// so the request is refused with ReasonUnsupported rather than bypassing it.
	ActionMove Action = "move"
	// ActionAttack makes one auto-attack swing against the actor through the
	// same swing-timer, range, hit/miss/crit and tagging path the MUD uses.
	ActionAttack Action = "attack"

	// Party membership is part of the same contract: a caller invites, accepts
	// or leaves through an actor request, and the existing party code stays the
	// authority. These actions act on the caller itself (Actor and By are the
	// caller); ActionPartyInvite names the invitee in Request.Target.
	ActionPartyInvite Action = "party_invite"
	ActionPartyAccept Action = "party_accept"
	ActionPartyLeave  Action = "party_leave"

	// Shared loot is the party's other group behavior: when a claimed kill has
	// a treasure pool, every eligible actor may lot or pass on an item through
	// an actor request instead of the text front end. The pool itself
	// (server/loot) stays the authority.
	ActionLoot Action = "loot"
	ActionPass Action = "pass"

	// Quests are an NPC's side of the contract. ActionTalk asks a quest giver
	// what it says and which of its quests the caller can take; the answer is
	// per caller (Result.Said, Result.Quests), because a quest's standing is
	// the caller's own. ActionQuestAccept and ActionQuestTurnIn take and hand in
	// the quest Request.Quest names, which must be one this NPC gives. Actor is
	// the NPC; By is the caller.
	ActionTalk        Action = "talk"
	ActionQuestAccept Action = "quest_accept"
	ActionQuestTurnIn Action = "quest_turn_in"
)

// Reason is the machine-readable answer for a refused request. Empty means the
// request was accepted.
type Reason string

const (
	ReasonNone              Reason = ""
	ReasonUnknownActor      Reason = "unknown_actor"
	ReasonActorDead         Reason = "actor_dead"
	ReasonActorUntargetable Reason = "actor_untargetable" // alive but underground, etc.
	ReasonUnsupported       Reason = "unsupported"
	ReasonWrongActor        Reason = "wrong_actor"   // the request names a different caller
	ReasonNotTargeting      Reason = "not_targeting" // the caller has not targeted this actor
	ReasonOutOfRange        Reason = "out_of_range"
	ReasonNotReady          Reason = "not_ready" // swing timer has not come round
	ReasonNoTarget          Reason = "no_target"

	// Party membership refusals. They mirror server/party's own errors; the
	// party manager, not this package, decides when each applies.
	ReasonNotInParty     Reason = "not_in_party"
	ReasonNotLeader      Reason = "not_leader"
	ReasonPartyFull      Reason = "party_full"
	ReasonAlreadyInParty Reason = "already_in_party"
	ReasonNoInvite       Reason = "no_invite"

	// Shared loot refusals. They mirror server/loot's own errors and the
	// zone-eligibility rule the pool commands apply.
	ReasonNoLootPool   Reason = "no_loot_pool"
	ReasonNotEligible  Reason = "not_eligible"
	ReasonBadItem      Reason = "bad_item"
	ReasonLootResolved Reason = "loot_resolved"

	// Quest refusals. They mirror server/quest's own errors, plus the giver
	// and reputation checks the MUD's talk command applies.
	ReasonUnknownQuest    Reason = "unknown_quest"    // no such quest, or this NPC does not give it
	ReasonQuestLocked     Reason = "quest_locked"     // an earlier quest in its chain is not done
	ReasonQuestActive     Reason = "quest_active"     // already accepted
	ReasonQuestDone       Reason = "quest_done"       // already completed
	ReasonQuestNotActive  Reason = "quest_not_active" // turn in a quest never accepted
	ReasonQuestIncomplete Reason = "quest_incomplete" // turn in before every requirement is met
	ReasonFameTooLow      Reason = "fame_too_low"     // the NPC won't deal with the caller yet

	// Pacing refusals (server/quest/pacing.go, quests paced the FFXI way).
	ReasonQuestLevel  Reason = "quest_level"  // the caller's level is below the quest's
	ReasonQuestWait   Reason = "quest_wait"   // the chain is done but the game day has not turned yet
	ReasonQuestClosed Reason = "quest_closed" // the giver does not deal in this quest at this game hour
)

// Vec3 is a world position in GFD units.
type Vec3 struct{ X, Y, Z float64 }

// Facts is the actor's current server-owned state, as an observation returns it.
// Every field is read from the authority at observation time; nothing here is a
// cached second copy.
type Facts struct {
	ID      ID     // stable actor identity, e.g. "mob:worm-3" or "player:hero"
	Kind    Kind   // actor kind: mob, player or npc
	Name    string // player-facing label
	MobKind string // the mob's own kind ("worm", "skeleton", …), empty for non-mobs

	Zone  int  // scene ID the actor is in
	Pos   Vec3 // server position
	HP    int  // current health
	MaxHP int  // maximum health

	// State is the lifecycle/AI state. A mob reports its AI state (idle,
	// pursuing, returning, dead, burrowed); a player reports its lifecycle
	// (idle, casting, dead).
	State  string
	Target ID // current target, "" when none

	// Actions are the requests this actor currently accepts. Observe is always
	// present; a mob adds attack while it is alive and targetable; move is
	// never present, because a mob's AI owns its movement and a player's
	// position is reported by its client and clamped by the server.
	Actions []Action
}

// Request is one action addressed to one actor.
type Request struct {
	Actor  ID
	Action Action

	// By is the actor issuing the request (a player slot today). It is used by
	// the combat path to attribute the swing, the tag and the kill.
	By ID

	// Target optionally names another actor the request concerns, for actions
	// that are about the caller but reach someone else: a party invitation's
	// invitee. It is empty for observe, move, attack and the other party actions.
	Target ID

	// Item is the shared loot pool item an ActionLoot or ActionPass request
	// concerns, 1-based as the pool commands count. Item 0 means every item for
	// ActionPass ("pass all") and is invalid for ActionLoot. Ignored by every
	// other action.
	Item int

	// Pos is the requested destination for ActionMove. Ignored for every other
	// action; a mob refuses move regardless.
	Pos *Vec3

	// Quest is the quest ID an ActionQuestAccept or ActionQuestTurnIn concerns.
	// Ignored by every other action.
	Quest string
}

// QuestOffer is one of a quest giver's quests as one caller stands with it.
type QuestOffer struct {
	ID     string
	Title  string
	Desc   string
	Status string // locked, level, waiting, closed, available, active, ready (turn it in), done
	Note   string // what it waits on, in the player's words ("come back at level 4", "talk to Meat-Hook"); "" for none
}

// Result is the answer to a request. An accepted request carries the refreshed
// facts for observe, and the combat outcome for attack.
type Result struct {
	Accepted bool
	Reason   Reason
	Facts    *Facts // set for observe, and refreshed after an accepted attack
	Dealt    int    // damage applied by an attack
	Died     bool   // the attack killed the actor

	// Said and Quests answer ActionTalk: what the NPC says, and its quests as
	// the caller stands with each. A quest accept or turn-in returns the
	// refreshed Quests too.
	Said   string
	Quests []QuestOffer
}

// Reject builds a refused result.
func Reject(reason Reason) Result { return Result{Reason: reason} }

// AcceptFacts builds an accepted observation.
func AcceptFacts(f Facts) Result { return Result{Accepted: true, Facts: &f} }
