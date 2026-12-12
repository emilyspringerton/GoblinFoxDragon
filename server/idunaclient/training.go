package idunaclient

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// NewTraining returns a Client for the training server (--training). It never leaves the process
// and needs no IDUNA credentials: an in-memory stand-in answers the calls a headless bot's
// session makes, so each training run starts from an empty world and cannot read or write a live
// character (SHANKPIT Dec 9 plan, section 14: "no IDUNA persistence and no live data").
//
// Any character id it has not seen is a fresh character, as IDUNA creates one: level 1, scene 1,
// no job (the mud starts it as a Warrior). Level, XP, job, position, home, gold and materials are
// kept in memory for the life of the process, so an idle-evicted bot that comes back keeps its
// progress within the run. Every other read answers 404 and every other write is accepted and
// dropped; the mud treats IDUNA calls as best-effort, so both are safe.
func NewTraining() *Client {
	return &Client{
		baseURL: "http://iduna.training.invalid",
		http:    &http.Client{Transport: newTrainingBackend(), Timeout: 5 * time.Second},
	}
}

// IsTraining reports whether c is the in-memory training stand-in.
func (c *Client) IsTraining() bool {
	_, ok := c.http.Transport.(*trainingBackend)
	return ok
}

type trainingBackend struct {
	mu        sync.Mutex
	chars     map[string]*Character
	materials map[string]map[string]int
}

func newTrainingBackend() *trainingBackend {
	return &trainingBackend{chars: map[string]*Character{}, materials: map[string]map[string]int{}}
}

func (b *trainingBackend) char(id string) *Character {
	ch, ok := b.chars[id]
	if !ok {
		ch = &Character{CharacterID: id, PlayerID: "training:" + id, Name: id, SceneID: 1, Level: 1}
		b.chars[id] = ch
	}
	return ch
}

func (b *trainingBackend) RoundTrip(req *http.Request) (*http.Response, error) {
	var in map[string]any
	if req.Body != nil {
		raw, _ := io.ReadAll(req.Body)
		req.Body.Close()
		_ = json.Unmarshal(raw, &in)
	}
	num := func(k string) float64 { f, _ := in[k].(float64); return f }
	str := func(k string) string { s, _ := in[k].(string); return s }

	// POST /api/v1/characters and GET /api/v1/characters/by-name/<name>: named characters (the live server's league bots,
	// apps2/mud/league_bots.go, are made and found by name). The id is derived from the name, so making one twice is one character.
	if req.Method == http.MethodPost && strings.TrimSuffix(req.URL.Path, "/") == "/api/v1/characters" && str("name") != "" {
		b.mu.Lock()
		defer b.mu.Unlock()
		id := "named:" + strings.ToLower(str("name"))
		ch := b.char(id)
		ch.Name, ch.PlayerID, ch.JobMain = str("name"), str("player_id"), str("job_main")
		return reply(req, http.StatusCreated, map[string]any{"character_id": id})
	}
	if name, ok := strings.CutPrefix(req.URL.Path, "/api/v1/characters/by-name/"); ok && req.Method == http.MethodGet {
		b.mu.Lock()
		defer b.mu.Unlock()
		if ch, found := b.chars["named:"+strings.ToLower(name)]; found {
			return reply(req, http.StatusOK, ch)
		}
		return reply(req, http.StatusNotFound, nil)
	}

	path := strings.TrimPrefix(req.URL.Path, "/api/v1/characters/")
	if path == req.URL.Path || path == "" || strings.HasPrefix(path, "by-") {
		return b.fallback(req)
	}
	id, sub, _ := strings.Cut(path, "/")

	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case req.Method == http.MethodGet && sub == "":
		return reply(req, http.StatusOK, b.char(id))
	case req.Method == http.MethodPatch && sub == "level":
		ch := b.char(id)
		ch.Level, ch.CurrentXP = int(num("level")), int(num("current_xp"))
	case req.Method == http.MethodPatch && sub == "job":
		ch := b.char(id)
		ch.JobMain, ch.JobSub = str("job_main"), str("job_sub")
	case req.Method == http.MethodPatch && sub == "position":
		ch := b.char(id)
		ch.SceneID, ch.PosX, ch.PosY, ch.PosZ = int(num("scene_id")), num("pos_x"), num("pos_y"), num("pos_z")
	case req.Method == http.MethodPatch && sub == "home":
		ch := b.char(id)
		ch.HomeSceneID, ch.HomePosX, ch.HomePosY, ch.HomePosZ = int(num("scene_id")), num("pos_x"), num("pos_y"), num("pos_z")
	case req.Method == http.MethodPatch && sub == "gold/credit":
		b.char(id).GoldBalance += int(num("credit"))
	case req.Method == http.MethodPatch && sub == "gold":
		ch := b.char(id)
		if amt := int(num("deduct")); ch.GoldBalance < amt {
			return reply(req, http.StatusConflict, nil)
		} else {
			ch.GoldBalance -= amt
		}
	case req.Method == http.MethodGet && sub == "materials":
		mats := map[string]int{}
		for k, v := range b.materials[id] {
			mats[k] = v
		}
		return reply(req, http.StatusOK, map[string]any{"materials": mats})
	case req.Method == http.MethodPut && sub == "materials":
		mats := map[string]int{}
		if m, ok := in["materials"].(map[string]any); ok {
			for k, v := range m {
				if f, ok := v.(float64); ok {
					mats[k] = int(f)
				}
			}
		}
		b.materials[id] = mats
		return reply(req, http.StatusOK, map[string]any{"ok": true})
	default:
		return b.fallback(req)
	}
	return reply(req, http.StatusNoContent, nil)
}

// fallback: unknown reads are not found; unknown writes are accepted and dropped.
func (b *trainingBackend) fallback(req *http.Request) (*http.Response, error) {
	switch req.Method {
	case http.MethodGet:
		return reply(req, http.StatusNotFound, nil)
	case http.MethodPost:
		return reply(req, http.StatusCreated, map[string]any{})
	}
	return reply(req, http.StatusNoContent, nil)
}

func reply(req *http.Request, status int, body any) (*http.Response, error) {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	return &http.Response{
		StatusCode: status, Status: http.StatusText(status), Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(raw)),
		ContentLength: int64(len(raw)), Request: req,
	}, nil
}
