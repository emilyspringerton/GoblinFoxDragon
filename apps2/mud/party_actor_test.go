package main

import (
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/actor"
	"dragonsnshit/server/homepoint"
)

func hasAction(actions []actor.Action, want actor.Action) bool {
	for _, a := range actions {
		if a == want {
			return true
		}
	}
	return false
}

func partyActorRequest(p *player, action actor.Action, target actor.ID) actor.Request {
	return actor.Request{Actor: p.ActorID(), Action: action, By: p.ActorID(), Target: target}
}

func TestPartyActor_InviteAcceptLeaveThroughTheActorPath(t *testing.T) {
	p, _ := svZoneWorld(t)
	peer := spawnPlayerActor(t, p, "peer", "Emily", p.zoneID)

	got := applyActor(p, partyActorRequest(p, actor.ActionPartyInvite, peer.ActorID()), time.Now())
	if !got.Accepted {
		t.Fatalf("invite rejected: %+v", got)
	}
	if gw.playerParty[p.slot] != p.slot || gw.parties[p.slot] == nil {
		t.Fatalf("invite did not create the leader's party: parties=%v playerParty=%v", gw.parties, gw.playerParty)
	}
	if gw.pendingInvites[peer.slot] != p.slot {
		t.Fatalf("pending invite = %q, want %q", gw.pendingInvites[peer.slot], p.slot)
	}

	got = applyActor(peer, partyActorRequest(peer, actor.ActionPartyAccept, ""), time.Now())
	if !got.Accepted {
		t.Fatalf("accept rejected: %+v", got)
	}
	if gw.playerParty[peer.slot] != p.slot {
		t.Fatalf("accepted member is in %q, want %q", gw.playerParty[peer.slot], p.slot)
	}
	if pt := gw.parties[p.slot]; pt == nil || pt.Size() != 2 || !pt.Has(peer.slot) {
		t.Fatalf("party after accept = %+v", pt)
	}
	if _, still := gw.pendingInvites[peer.slot]; still {
		t.Fatal("the accepted invitation is still pending")
	}

	got = applyActor(peer, partyActorRequest(peer, actor.ActionPartyLeave, ""), time.Now())
	if !got.Accepted {
		t.Fatalf("leave rejected: %+v", got)
	}
	if _, in := gw.playerParty[peer.slot]; in {
		t.Fatal("the member is still mapped to a party after leaving")
	}
	if pt := gw.parties[p.slot]; pt == nil || pt.Size() != 1 {
		t.Fatalf("party after the member left = %+v", pt)
	}

	got = applyActor(p, partyActorRequest(p, actor.ActionPartyLeave, ""), time.Now())
	if !got.Accepted {
		t.Fatalf("leader leave rejected: %+v", got)
	}
	if _, ok := gw.parties[p.slot]; ok {
		t.Fatal("the last member leaving did not disband the party")
	}
	if _, ok := gw.playerParty[p.slot]; ok {
		t.Fatal("the last member is still mapped to the disbanded party")
	}
}

func TestPartyActor_InvitationsCrossZonesBecauseMembershipIsNotSpatial(t *testing.T) {
	p, _ := svZoneWorld(t)
	far := spawnPlayerActor(t, p, "far", "Far", p.zoneID+1)

	got := applyActor(p, partyActorRequest(p, actor.ActionPartyInvite, far.ActorID()), time.Now())
	if !got.Accepted {
		t.Fatalf("cross-zone invite rejected: %+v", got)
	}
	if gw.pendingInvites[far.slot] != p.slot {
		t.Fatalf("cross-zone pending invite = %q, want %q", gw.pendingInvites[far.slot], p.slot)
	}
}

func TestPartyActor_RefusalsAreExplicitAndDoNotMutate(t *testing.T) {
	p, _ := svZoneWorld(t)
	a := spawnPlayerActor(t, p, "a", "Alice", p.zoneID)
	b := spawnPlayerActor(t, p, "b", "Bob", p.zoneID)
	now := time.Now()

	cases := []struct {
		name string
		by   *player
		req  actor.Request
		want actor.Reason
	}{
		{"accept without an invitation", a, partyActorRequest(a, actor.ActionPartyAccept, ""), actor.ReasonNoInvite},
		{"leave when not in a party", a, partyActorRequest(a, actor.ActionPartyLeave, ""), actor.ReasonNotInParty},
		{"invite an unknown actor", p, partyActorRequest(p, actor.ActionPartyInvite, "player:nobody"), actor.ReasonUnknownActor},
		{"invite self", p, partyActorRequest(p, actor.ActionPartyInvite, p.ActorID()), actor.ReasonWrongActor},
		{"a different caller", p, actor.Request{Actor: p.ActorID(), Action: actor.ActionPartyInvite, By: a.ActorID(), Target: b.ActorID()}, actor.ReasonWrongActor},
		{"a party action addressed to someone else", p, actor.Request{Actor: a.ActorID(), Action: actor.ActionPartyAccept, By: p.ActorID()}, actor.ReasonWrongActor},
	}
	for _, c := range cases {
		got := applyActor(c.by, c.req, now)
		if got.Accepted || got.Reason != c.want {
			t.Errorf("%s: accepted=%v reason=%q, want %q", c.name, got.Accepted, got.Reason, c.want)
		}
	}
	if len(gw.parties) != 0 || len(gw.pendingInvites) != 0 {
		t.Fatalf("a refused party action built state: parties=%v invites=%v", gw.parties, gw.pendingInvites)
	}

	// p leads a party containing Alice.
	if err := cmdInvite(p, "Alice"); err != nil {
		t.Fatalf("cmdInvite: %v", err)
	}
	if err := cmdAccept(a); err != nil {
		t.Fatalf("cmdAccept: %v", err)
	}

	if got := applyActor(p, partyActorRequest(p, actor.ActionPartyInvite, a.ActorID()), now); got.Accepted || got.Reason != actor.ReasonAlreadyInParty {
		t.Errorf("inviting a member of the party: accepted=%v reason=%q, want already_in_party", got.Accepted, got.Reason)
	}
	// Only the leader invites; Alice is a member.
	if got := applyActor(a, partyActorRequest(a, actor.ActionPartyInvite, b.ActorID()), now); got.Accepted || got.Reason != actor.ReasonNotLeader {
		t.Errorf("member invite: accepted=%v reason=%q, want not_leader", got.Accepted, got.Reason)
	}
	if _, invited := gw.pendingInvites[b.slot]; invited {
		t.Fatal("a refused invitation became pending")
	}

	// Fill the party to its cap: p, Alice, and four more.
	for i := 2; i <= 5; i++ {
		slot := "m" + string(rune('0'+i))
		name := "Member" + string(rune('0'+i))
		m := spawnPlayerActor(t, p, slot, name, p.zoneID)
		if err := cmdInvite(p, name); err != nil {
			t.Fatalf("fill invite %s: %v", name, err)
		}
		if err := cmdAccept(m); err != nil {
			t.Fatalf("fill accept %s: %v", name, err)
		}
	}
	if pt := gw.parties[p.slot]; pt == nil || !pt.Full() {
		t.Fatalf("party is not full: %+v", pt)
	}
	if got := applyActor(p, partyActorRequest(p, actor.ActionPartyInvite, b.ActorID()), now); got.Accepted || got.Reason != actor.ReasonPartyFull {
		t.Errorf("invite to a full party: accepted=%v reason=%q, want party_full", got.Accepted, got.Reason)
	}
}

func TestPartyCommands_StillWorkTheSameAfterTheAdapter(t *testing.T) {
	p, out := svZoneWorld(t)
	peer := spawnPlayerActor(t, p, "peer", "Emily", p.zoneID)
	peer.homePoint = homepoint.NewState(0)

	if err := cmdInvite(p, "Emily"); err != nil {
		t.Fatalf("cmdInvite: %v", err)
	}
	if got := svFlush(p, out); !strings.Contains(got, "Party invite sent to Emily") {
		t.Fatalf("the invite command lost its message: %q", got)
	}
	if err := cmdAccept(peer); err != nil {
		t.Fatalf("cmdAccept: %v", err)
	}

	cmdParty(p)
	if got := svFlush(p, out); !strings.Contains(got, "Emily") || !strings.Contains(got, "[Leader]") {
		t.Fatalf("cmdParty output = %q", got)
	}

	if err := cmdLeaveParty(p); err != nil {
		t.Fatalf("cmdLeaveParty: %v", err)
	}
	if gw.playerParty[peer.slot] != p.slot {
		t.Fatalf("leadership did not stay with the party: playerParty=%v", gw.playerParty)
	}
	if err := cmdLeaveParty(peer); err != nil {
		t.Fatalf("cmdLeaveParty (last member): %v", err)
	}
	if _, ok := gw.parties[p.slot]; ok {
		t.Fatal("the last member leaving did not disband the party")
	}
}
