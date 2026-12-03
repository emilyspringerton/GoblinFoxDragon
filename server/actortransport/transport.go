// Package actortransport carries one server's actor view to another server.
//
// Hamr World's own client reads SVACTORS on the live MUD session (apps2/mud's
// actor_view.go). A second server -- SHANKPIT -- has no MUD session to read,
// so it polls this endpoint instead: one zone's read-only view, framed exactly
// as the session frames it (server/actor's EncodeViewLines), over HTTP.
//
//	GET /actors?zone=<n>
//	200 text/plain, body: the zone's SVACTORS lines, one per line
//	headers: X-Actor-Zone, X-Actor-Count, ETag
//	304 Not Modified when the caller's If-None-Match matches
//	404 when the zone is unknown to this server
//
// Polling is the transport, not a second feed: the endpoint only reads a View
// the source already built, and writes the same bytes a client would decode.
// Nothing here holds state, and nothing here can change an actor.
package actortransport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"dragonsnshit/server/actor"
)

// Tag is the line tag the MUD session and this transport share.
const Tag = "SVACTORS"

// Source returns the current view of a zone. A false ok means the zone is
// unknown to the serving process.
type Source interface {
	ActorView(zone int) (actor.View, bool)
}

// SourceFunc adapts a function to Source.
type SourceFunc func(zone int) (actor.View, bool)

// ActorView calls f.
func (f SourceFunc) ActorView(zone int) (actor.View, bool) { return f(zone) }

// Handler serves snapshots of one zone's actor view. The snapshot is the
// authority's live state; the handler only encodes it.
func Handler(src Source) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		zone, err := strconv.Atoi(r.URL.Query().Get("zone"))
		if err != nil {
			http.Error(w, "zone required", http.StatusBadRequest)
			return
		}
		v, ok := src.ActorView(zone)
		if !ok {
			http.Error(w, "unknown zone", http.StatusNotFound)
			return
		}

		body := strings.Join(actor.EncodeViewLines(Tag, v), "\n") + "\n"
		etag := `"` + etagOf(body) + `"`
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "no-cache")
		if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Actor-Zone", strconv.Itoa(v.Zone))
		w.Header().Set("X-Actor-Count", strconv.Itoa(len(v.Actors)))
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, body)
	})
}

// Fetch reads one zone's view from a server serving Handler. The caller keeps
// the snapshot it gets; nothing here is a second authority.
func Fetch(ctx context.Context, c *http.Client, baseURL string, zone int) (actor.View, error) {
	if c == nil {
		c = http.DefaultClient
	}
	url := strings.TrimSuffix(baseURL, "/") + "/actors?zone=" + strconv.Itoa(zone)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return actor.View{}, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return actor.View{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return actor.View{}, fmt.Errorf("actortransport: zone %d is unknown to %s", zone, baseURL)
	}
	if resp.StatusCode != http.StatusOK {
		return actor.View{}, fmt.Errorf("actortransport: %s answered %s", url, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return actor.View{}, err
	}
	lines := strings.Split(strings.TrimSuffix(string(body), "\n"), "\n")
	v, err := actor.DecodeViewLines(Tag, lines)
	if err != nil {
		return actor.View{}, err
	}
	if v.Zone != zone {
		return actor.View{}, fmt.Errorf("actortransport: asked for zone %d, got %d", zone, v.Zone)
	}
	return v, nil
}

// etagOf is the body's own checksum: the same facts always produce the same
// tag, so an unchanged zone answers 304.
func etagOf(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:8])
}
