package main

// actor_http_test.go -- the live half of the out-of-process transport: the
// world API's /actors answers with the zone's view as it is now, built from the
// same gw.players and gw.mobRegs the MUD session's SVACTORS reads.

import (
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"dragonsnshit/server/actor"
)

func fetchActorBody(t *testing.T, path string) (*httptest.ResponseRecorder, actor.View) {
	t.Helper()
	rec := httptest.NewRecorder()
	actorTransportHandler().ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	if rec.Code != 200 {
		return rec, actor.View{}
	}
	body := strings.TrimSuffix(rec.Body.String(), "\n")
	v, err := actor.DecodeViewLines("SVACTORS", strings.Split(body, "\n"))
	if err != nil {
		t.Fatalf("the endpoint's own body does not decode: %v\n%s", err, body)
	}
	return rec, v
}

func TestActorHTTP_ServesTheLiveZoneView(t *testing.T) {
	p, _ := svZoneWorld(t)
	peer := spawnPlayerActor(t, p, "peer", "Emily", p.zoneID)
	m := spawnActorTestMob(t, p, "http-worm", 50)

	rec, v := fetchActorBody(t, "/actors?zone="+strconv.Itoa(p.zoneID))
	if rec.Code != 200 {
		t.Fatalf("GET /actors = %d %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("Content-Type = %q", ct)
	}
	if v.Zone != p.zoneID || len(v.Actors) != 2+len(gw.mobRegs[p.zoneID].All())+len(zoneNPCFacts(p.zoneID)) {
		t.Fatalf("view = zone %d with %d actors", v.Zone, len(v.Actors))
	}
	for _, want := range []actor.ID{p.ActorID(), peer.ActorID(), actor.MobID(m.ID)} {
		if _, ok := v.Actor(want); !ok {
			t.Fatalf("the live view is missing %s: %+v", want, v.Actors)
		}
	}
	if got := rec.Header().Get("X-Actor-Count"); got != strconv.Itoa(len(v.Actors)) {
		t.Fatalf("X-Actor-Count = %q, view has %d actors", got, len(v.Actors))
	}

	// The next poll is the live state, not a snapshot held by the transport.
	m.HP = 7
	_, v = fetchActorBody(t, "/actors?zone="+strconv.Itoa(p.zoneID))
	f, ok := v.Actor(actor.MobID(m.ID))
	if !ok || f.HP != 7 {
		t.Fatalf("the second poll saw HP %d, want the mob's live 7", f.HP)
	}

	// A text player is in the view too: the view is not the SURVIVAL stream.
	if f, ok := v.Actor(peer.ActorID()); !ok || f.Kind != actor.KindPlayer || f.Name != "Emily" {
		t.Fatalf("peer facts = %+v", f)
	}

	rec, _ = fetchActorBody(t, "/actors?zone=999999")
	if rec.Code != 404 {
		t.Fatalf("unknown zone = %d, want 404", rec.Code)
	}
}
