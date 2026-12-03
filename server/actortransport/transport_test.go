package actortransport

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"dragonsnshit/server/actor"
)

// liveSource is a zone registry a test can change between requests, standing in
// for the MUD's live state.
type liveSource struct {
	views map[int]actor.View
}

func (s *liveSource) ActorView(zone int) (actor.View, bool) {
	v, ok := s.views[zone]
	return v, ok
}

func zoneView(zone, n int, label string) actor.View {
	v := actor.View{Zone: zone}
	for i := 0; i < n; i++ {
		v.Actors = append(v.Actors, actor.Facts{
			ID:   actor.MobID("worm-" + strconv.Itoa(i)),
			Kind: actor.KindMob,
			Name: label + strings.Repeat("x", 12),
			Pos:  actor.Vec3{X: float64(i), Z: float64(-i)},
			HP:   10, MaxHP: 20, State: "idle",
			Actions: []actor.Action{actor.ActionObserve, actor.ActionAttack},
		})
	}
	return v
}

func TestTransport_FetchReadsTheLiveZoneAcrossChunks(t *testing.T) {
	src := &liveSource{views: map[int]actor.View{12: zoneView(12, 40, "worm ")}}
	srv := httptest.NewServer(Handler(src))
	defer srv.Close()

	got, err := Fetch(context.Background(), srv.Client(), srv.URL, 12)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if got.Zone != 12 || len(got.Actors) != 40 {
		t.Fatalf("fetched zone %d with %d actors, want zone 12 with 40", got.Zone, len(got.Actors))
	}
	if got.Actors[0].ID != "mob:worm-0" || got.Actors[39].HP != 10 {
		t.Fatalf("first/last actor = %+v / %+v", got.Actors[0], got.Actors[39])
	}
	if len(actor.EncodeViewLines(Tag, got)) < 2 {
		t.Fatal("the fixture did not exercise chunk reassembly")
	}

	// The next poll sees the server's changed facts, not the first snapshot.
	src.views[12] = zoneView(12, 41, "worm ")
	got, err = Fetch(context.Background(), srv.Client(), srv.URL, 12)
	if err != nil {
		t.Fatalf("second Fetch: %v", err)
	}
	if len(got.Actors) != 41 {
		t.Fatalf("second poll saw %d actors, want the live 41", len(got.Actors))
	}
}

func TestTransport_UnchangedZoneAnswers304(t *testing.T) {
	src := &liveSource{views: map[int]actor.View{3: zoneView(3, 2, "worm ")}}
	srv := httptest.NewServer(Handler(src))
	defer srv.Close()

	resp, err := srv.Client().Get(srv.URL + "/actors?zone=3")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(body) == 0 {
		t.Fatalf("GET = %s, %d bytes", resp.Status, len(body))
	}
	if resp.Header.Get("X-Actor-Zone") != "3" || resp.Header.Get("X-Actor-Count") != "2" {
		t.Fatalf("headers = %v", resp.Header)
	}
	etag := resp.Header.Get("ETag")
	if etag == "" {
		t.Fatal("no ETag on the snapshot")
	}

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/actors?zone=3", nil)
	req.Header.Set("If-None-Match", etag)
	resp, err = srv.Client().Do(req)
	if err != nil {
		t.Fatalf("conditional GET: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotModified {
		t.Fatalf("unchanged zone = %s, want 304", resp.Status)
	}

	src.views[3] = zoneView(3, 3, "worm ")
	req, _ = http.NewRequest(http.MethodGet, srv.URL+"/actors?zone=3", nil)
	req.Header.Set("If-None-Match", etag)
	resp, err = srv.Client().Do(req)
	if err != nil {
		t.Fatalf("changed GET: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("changed zone = %s, want 200", resp.Status)
	}
}

func TestTransport_Refusals(t *testing.T) {
	srv := httptest.NewServer(Handler(&liveSource{views: map[int]actor.View{}}))
	defer srv.Close()

	for _, path := range []string{"/actors", "/actors?zone=x"} {
		resp, err := srv.Client().Get(srv.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("GET %s = %s, want 400", path, resp.Status)
		}
	}

	resp, err := srv.Client().Get(srv.URL + "/actors?zone=99")
	if err != nil {
		t.Fatalf("GET unknown zone: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown zone = %s, want 404", resp.Status)
	}
	if _, err := Fetch(context.Background(), srv.Client(), srv.URL, 99); err == nil {
		t.Error("Fetch accepted an unknown zone")
	}

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/actors?zone=1", nil)
	resp, err = srv.Client().Do(req)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST = %s, want 405", resp.Status)
	}
}
