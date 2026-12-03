package main

// party_actor.go -- party membership through the same actor action path.
//
// Parties already have one authority: the *party.Party values in gw.parties,
// keyed by slot through gw.playerParty, with pending invites in
// gw.pendingInvites, and the `invite`/`accept`/`leave` commands as their text
// front end. This file does not add a second one. An actor party request calls
// the same implementations the commands use (partyInvite, cmdAccept,
// cmdLeaveParty), which return the party manager's own error, and reports that
// error as a typed actor Reason. Nothing here mutates party state itself.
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

	default:
		return actor.Reject(actor.ReasonUnsupported)
	}

	// The refreshed facts are the caller's: the party actions change the
	// caller's membership, and the party itself remains party.Party's state.
	return actor.AcceptFacts(p.ActorFacts(now))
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
	}
	return actor.ReasonUnsupported
}
