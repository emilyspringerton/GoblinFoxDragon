package main

// party_actor.go -- party membership and shared loot through the same actor
// action path.
//
// Parties already have one authority: the *party.Party values in gw.parties,
// keyed by slot through gw.playerParty, with pending invites in
// gw.pendingInvites, and the `invite`/`accept`/`leave` commands as their text
// front end. This file does not add a second one. An actor party request calls
// the same implementations the commands use (partyInvite, cmdAccept,
// cmdLeaveParty), which return the party manager's own error, and reports that
// error as a typed actor Reason. Nothing here mutates party state itself.
//
// Shared loot uses the same seam: a treasure pool is already the party's (or a
// solo killer's) shared behavior, and the `lot`/`pass` commands front it. The
// loot/pass actions call lotItem/passItem/passAllItems, the very functions those
// commands call, so a pool cannot be rolled by a second implementation and an
// actor can never be paid an item it is not eligible for.
//
// All three actions act on the caller: Actor and By are the caller's actor ID.
// A party invitation names the invitee in Target, because the invitation is a
// decision the caller makes about its own party, not an action taken on the
// invitee's actor. Party membership is not spatial -- the `invite` command
// already reaches every online player -- so an invite crosses zones, while
// observe/attack remain limited to the caller's zone.

import (
	"errors"
	"time"

	"dragonsnshit/server/actor"
	"dragonsnshit/server/loot"
	"dragonsnshit/server/party"
)

// The party commands' own refusals that server/party does not name.
var (
	errPartyPlayerGone = errors.New("no such player online")
	errPartyInviteSelf = errors.New("cannot invite yourself")
	errPartyGone       = errors.New("party no longer exists")
	errPartyNoInvite   = errors.New("no pending party invitation")
)

// playerActorByID resolves a namespaced player identity against the online
// players, without a zone restriction. Only party membership uses the
// unrestricted lookup; observe/attack go through playerActorInZone.
func playerActorByID(id actor.ID) (*player, bool) {
	const prefix = "player:"
	s := string(id)
	if len(s) <= len(prefix) || s[:len(prefix)] != prefix {
		return nil, false
	}
	o, ok := gw.players[s[len(prefix):]]
	if !ok || o == nil {
		return nil, false
	}
	return o, true
}

// applyPartyActor performs one typed party action for the caller.
func applyPartyActor(p *player, req actor.Request, now time.Time) actor.Result {
	if req.By != p.ActorID() {
		return actor.Reject(actor.ReasonWrongActor)
	}
	if req.Actor != p.ActorID() {
		return actor.Reject(actor.ReasonWrongActor)
	}

	switch req.Action {
	case actor.ActionPartyInvite:
		target, ok := playerActorByID(req.Target)
		if !ok {
			return actor.Reject(actor.ReasonUnknownActor)
		}
		if err := partyInvite(p, target); err != nil {
			return actor.Reject(partyReason(err))
		}

	case actor.ActionPartyAccept:
		if err := cmdAccept(p); err != nil {
			return actor.Reject(partyReason(err))
		}

	case actor.ActionPartyLeave:
		if err := cmdLeaveParty(p); err != nil {
			return actor.Reject(partyReason(err))
		}

	case actor.ActionLoot:
		if req.Item < 1 {
			return actor.Reject(actor.ReasonBadItem)
		}
		if _, err := lotItem(p, req.Item); err != nil {
			return rejectLoot(p, err)
		}

	case actor.ActionPass:
		// Item 0 is "pass all", the same shorthand `pass all` takes.
		var err error
		if req.Item == 0 {
			err = passAllItems(p)
		} else {
			err = passItem(p, req.Item)
		}
		if err != nil {
			return rejectLoot(p, err)
		}

	default:
		return actor.Reject(actor.ReasonUnsupported)
	}

	// The refreshed facts are the caller's: the party actions change the
	// caller's membership, and the party itself remains party.Party's state.
	return actor.AcceptFacts(p.ActorFacts(now))
}

// rejectLoot turns a pool refusal into the typed answer. An empty result from
// findActivePool means either no pool at all or one the caller is not in; the
// two are different answers to the caller, so the second is named separately.
func rejectLoot(p *player, err error) actor.Result {
	if errors.Is(err, errNoLootPool) && lootPoolInZone(p.zoneID) {
		return actor.Reject(actor.ReasonNotEligible)
	}
	return actor.Reject(partyReason(err))
}

// partyReason maps the party commands' errors onto the actor contract's typed
// refusals. An error the contract has no reason for is unsupported rather than
// being silently accepted.
func partyReason(err error) actor.Reason {
	switch {
	case errors.Is(err, errPartyInviteSelf):
		return actor.ReasonWrongActor
	case errors.Is(err, errPartyPlayerGone):
		return actor.ReasonUnknownActor
	case errors.Is(err, party.ErrAlreadyInParty):
		return actor.ReasonAlreadyInParty
	case errors.Is(err, party.ErrNotLeader):
		return actor.ReasonNotLeader
	case errors.Is(err, party.ErrPartyFull):
		return actor.ReasonPartyFull
	case errors.Is(err, errPartyGone), errors.Is(err, errPartyNoInvite):
		return actor.ReasonNoInvite
	case errors.Is(err, party.ErrNotInParty), errors.Is(err, party.ErrPartyEmpty):
		return actor.ReasonNotInParty
	case errors.Is(err, errNoLootPool):
		return actor.ReasonNoLootPool
	case errors.Is(err, errBadLootItem), errors.Is(err, loot.ErrItemNotFound):
		return actor.ReasonBadItem
	case errors.Is(err, loot.ErrNotEligible):
		return actor.ReasonNotEligible
	case errors.Is(err, loot.ErrPoolResolved):
		return actor.ReasonLootResolved
	}
	return actor.ReasonUnsupported
}
