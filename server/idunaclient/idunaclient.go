// Package idunaclient is a thin HTTP client for IDUNA MMO API calls from GFD server-go.
//
// Reads IDUNA_BASE_URL (default http://localhost:8080) and authenticates with
// IDUNA_AGENT_SECRET (Bearer token) set by server operator.
// All calls block; callers should run them in goroutines if needed.
package idunaclient

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sync"
	"time"
)

var (
	ErrNotFound         = errors.New("idunaclient: not found")
	ErrInsufficientGold = errors.New("idunaclient: insufficient gold balance")
	ErrConflict         = errors.New("idunaclient: conflict")
	ErrServer           = errors.New("idunaclient: server error")
)

// Character is the IDUNA character record returned by GET /api/v1/characters/:id.
type Character struct {
	CharacterID string  `json:"character_id"`
	PlayerID    string  `json:"player_id"`
	Name        string  `json:"name"`
	SceneID     int     `json:"scene_id"`
	PosX        float64 `json:"pos_x"`
	PosY        float64 `json:"pos_y"`
	PosZ        float64 `json:"pos_z"`
	GoldBalance int     `json:"gold_balance"`
	Level       int     `json:"level"`
	CurrentXP   int     `json:"current_xp"`
	JobMain     string  `json:"job_main"`
	JobSub      string  `json:"job_sub"`
	HomeSceneID int     `json:"home_scene_id"`
	HomePosX    float64 `json:"home_pos_x"`
	HomePosY    float64 `json:"home_pos_y"`
	HomePosZ    float64 `json:"home_pos_z"`
}

// Client calls the IDUNA MMO API.
type Client struct {
	baseURL     string
	agentName   string
	agentSecret string
	http        *http.Client

	// jwt/jwtExpiry cache the real signed JWT obtained from POST /api/v1/auth/agent -- see
	// ensureToken's own doc comment for why this exists (a real, previously-undiscovered bug:
	// every call this package makes used to send agentSecret itself as the Bearer token, which
	// IDUNA's RequireAuth middleware rejects outright since it isn't a signed JWT).
	mu        sync.Mutex
	jwt       string
	jwtExpiry time.Time
}

// New returns a Client reading IDUNA_BASE_URL, IDUNA_AGENT_NAME, and IDUNA_AGENT_SECRET from env.
func New() *Client {
	base := os.Getenv("IDUNA_BASE_URL")
	if base == "" {
		base = "http://localhost:8080"
	}
	return &Client{
		baseURL:     base,
		agentName:   os.Getenv("IDUNA_AGENT_NAME"),
		agentSecret: os.Getenv("IDUNA_AGENT_SECRET"),
		http:        &http.Client{Timeout: 5 * time.Second},
	}
}

// jwtRefreshMargin is how far ahead of a cached JWT's real expiry (1 hour, IDUNA's own
// AgentAuthHandler) ensureToken treats it as due for renewal -- avoids a request racing an
// expiry that lands mid-flight.
const jwtRefreshMargin = 60 * time.Second

// ensureToken performs the real POST /api/v1/auth/agent login exchange and caches the resulting
// JWT, refreshing it once it's within jwtRefreshMargin of its real 1-hour expiry. This was
// missing entirely before (2026-07-31, found while wiring REDGARDEN_GUI_NORTHSTAR.md Milestone
// 3): do() used to send agentSecret directly as the Bearer token, which IDUNA's real
// jwt.Verify-based RequireAuth middleware has always rejected with 401 -- every call this
// package has ever made (GetCharacter/CreateCharacter/CreditGold/etc., from both apps2/mud and
// apps2/server-go, which share this package) has been silently failing, masked by "best-effort,
// non-blocking" error handling at every call site. Confirmed live against the running IDUNA
// service, not just theorized from reading the code.
func (c *Client) ensureToken() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.jwt != "" && time.Now().Before(c.jwtExpiry.Add(-jwtRefreshMargin)) { // wallclock: IDUNA's JWT expiry is real time
		return nil
	}
	if c.agentName == "" || c.agentSecret == "" {
		return fmt.Errorf("idunaclient: IDUNA_AGENT_NAME/IDUNA_AGENT_SECRET not set")
	}
	body, _ := json.Marshal(map[string]string{"agent_name": c.agentName, "agent_secret": c.agentSecret})
	req, _ := http.NewRequest(http.MethodPost, c.baseURL+"/api/v1/auth/agent", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("idunaclient: agent login: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("idunaclient: agent login: status %d", resp.StatusCode)
	}
	var res struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return fmt.Errorf("idunaclient: agent login decode: %w", err)
	}
	c.jwt = res.AccessToken
	c.jwtExpiry = time.Now().Add(time.Duration(res.ExpiresIn) * time.Second) // wallclock: IDUNA's JWT expiry is real time
	return nil
}

func (c *Client) do(req *http.Request) (*http.Response, error) {
	if c.agentSecret != "" {
		if err := c.ensureToken(); err != nil {
			return nil, err
		}
		c.mu.Lock()
		token := c.jwt
		c.mu.Unlock()
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	return c.http.Do(req)
}

// GetCharacter fetches the character record by character_id.
func (c *Client) GetCharacter(characterID string) (*Character, error) {
	req, _ := http.NewRequest(http.MethodGet, c.baseURL+"/api/v1/characters/"+characterID, nil)
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("idunaclient: GetCharacter: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	var ch Character
	if err := json.NewDecoder(resp.Body).Decode(&ch); err != nil {
		return nil, fmt.Errorf("idunaclient: GetCharacter decode: %w", err)
	}
	return &ch, nil
}

// GetCharacterByPlayer resolves a WOTAN/IDUNA player_id to the character that account owns, if
// any (GET /api/v1/characters/by-player/:player_id -- the same lookup the WOTAN hat store uses).
// Returns ErrNotFound when the account has no character yet. 2026-10-16: added for the browser
// transport (apps2/mud/ws_listener.go), which must find a pre-existing character for an IDUNA
// account before offering to create one.
func (c *Client) GetCharacterByPlayer(playerID string) (*Character, error) {
	req, _ := http.NewRequest(http.MethodGet, c.baseURL+"/api/v1/characters/by-player/"+url.PathEscape(playerID), nil)
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("idunaclient: GetCharacterByPlayer: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	var ch Character
	if err := json.NewDecoder(resp.Body).Decode(&ch); err != nil {
		return nil, fmt.Errorf("idunaclient: GetCharacterByPlayer decode: %w", err)
	}
	return &ch, nil
}

// GetCharacterByName resolves name to its character record via IDUNA's real, case-INSENSITIVE
// lookup (SSH_TRANSPORT_IDENTITY_SPEC.md's own real name-collision gap, founder real-time
// 2026-09-12: "it should not allow the guest to login as EMILY thats my character on the ssh
// also Emily should be taken too"). Returns ErrNotFound for an unclaimed name -- callers treat
// that as "this name is free," the real, common case a guest picking any ordinary name hits.
// url.PathEscape (not QueryEscape, which encodes a space as "+" -- correct for a query string,
// wrong for a path segment) -- defensive regardless of caller, even though this codebase's own
// real name charset (validateSSHClaimName/normalizePlayerName, letters and digits only) is
// already URL-safe by construction and would never actually need escaping in practice.
func (c *Client) GetCharacterByName(name string) (*Character, error) {
	req, _ := http.NewRequest(http.MethodGet,
		c.baseURL+"/api/v1/characters/by-name/"+url.PathEscape(name), nil)
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("idunaclient: GetCharacterByName: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	var ch Character
	if err := json.NewDecoder(resp.Body).Decode(&ch); err != nil {
		return nil, fmt.Errorf("idunaclient: GetCharacterByName decode: %w", err)
	}
	return &ch, nil
}

// UpdateHome patches the character's real, persisted Home Point (2026-08-04, founder: "iterate" --
// real gap found live earlier the same day: sethome only ever mutated apps2/mud's own in-memory
// homePoint struct, never IDUNA, so a custom Home Point silently reverted to unset on every fresh
// session. Same shape as UpdatePosition.
func (c *Client) UpdateHome(characterID string, sceneID int, x, y, z float64) error {
	body, _ := json.Marshal(map[string]interface{}{
		"scene_id": sceneID, "pos_x": x, "pos_y": y, "pos_z": z,
	})
	req, _ := http.NewRequest(http.MethodPatch,
		c.baseURL+"/api/v1/characters/"+characterID+"/home",
		bytes.NewReader(body))
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("idunaclient: UpdateHome: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	return nil
}

// UpdateJob patches the character's real, persisted job_main/job_sub (2026-08-05, real gap found
// diagnosing "1/2/3 ability hotkeys don't match my real spells in Meadow"): cmdSetJob only ever
// mutated apps2/mud's own in-memory p.jobID, never IDUNA, so any fresh session (relaunch,
// reconnect) silently reverted the ability bar to whatever job the character was created with.
// Same shape as UpdateHome. jobSub may be empty to clear it, matching cmdSetSubJob's own "NONE".
func (c *Client) UpdateJob(characterID, jobMain, jobSub string) error {
	body, _ := json.Marshal(map[string]interface{}{
		"job_main": jobMain, "job_sub": jobSub,
	})
	req, _ := http.NewRequest(http.MethodPatch,
		c.baseURL+"/api/v1/characters/"+characterID+"/job",
		bytes.NewReader(body))
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("idunaclient: UpdateJob: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	return nil
}

// UpdatePosition patches the character's scene_id and position.
func (c *Client) UpdatePosition(characterID string, sceneID int, x, y, z float64) error {
	body, _ := json.Marshal(map[string]interface{}{
		"scene_id": sceneID, "pos_x": x, "pos_y": y, "pos_z": z,
	})
	req, _ := http.NewRequest(http.MethodPatch,
		c.baseURL+"/api/v1/characters/"+characterID+"/position",
		bytes.NewReader(body))
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("idunaclient: UpdatePosition: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	return nil
}

// DeductGold atomically deducts amount from character's gold balance.
// Returns ErrInsufficientGold if the character doesn't have enough gold.
// Calls PATCH /api/v1/characters/:id/gold.
func (c *Client) DeductGold(characterID string, amount int) error {
	body, _ := json.Marshal(map[string]interface{}{"deduct": amount})
	req, _ := http.NewRequest(http.MethodPatch,
		c.baseURL+"/api/v1/characters/"+characterID+"/gold",
		bytes.NewReader(body))
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("idunaclient: DeductGold: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusOK:
		return nil
	case http.StatusConflict:
		return ErrInsufficientGold
	case http.StatusNotFound:
		return ErrNotFound
	default:
		return fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
}

// CreditGold adds gold to a character's balance -- the symmetric counterpart DeductGold never
// had (IDUNA/internal/http/handlers/mmo.go's own new handleCreditGold, 2026-07-31, EMILY/
// BACKLOG.md "unify the backends" follow-up). IDUNA bounds a single credit call (currently
// 10,000) as a sanity cap against unbounded minting; ErrServer wraps that rejection same as any
// other non-2xx/404 response, callers don't need a distinct case for it.
func (c *Client) CreditGold(characterID string, amount int) error {
	body, _ := json.Marshal(map[string]interface{}{"credit": amount})
	req, _ := http.NewRequest(http.MethodPatch,
		c.baseURL+"/api/v1/characters/"+characterID+"/gold/credit",
		bytes.NewReader(body))
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("idunaclient: CreditGold: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusOK:
		return nil
	case http.StatusNotFound:
		return ErrNotFound
	default:
		return fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
}

// BattlegroundsTicket is the response from POST /api/v1/redgarden/player-ticket.
type BattlegroundsTicket struct {
	Ticket    string `json:"ticket"`     // hex-encoded, hand to the REDGARDEN client's --ticket flag
	ExpiresAt int64  `json:"expires_at"` // unix seconds
	PlayerID  string `json:"player_id"`
}

// MintBattlegroundsTicket mints a real REDGARDEN connect ticket for a real DragonsNShit
// character's own player_id -- REDGARDEN_GUI_NORTHSTAR.md Milestone 3, the Battlegrounds entry
// point (`battlegrounds`/`bg` command in apps2/mud). Requires the DRAGONSNSHIT-MUD agent's
// redgarden.player-ticket.mint permission (IDUNA_AGENT_NAME/IDUNA_AGENT_SECRET env), a
// deliberately separate grant from REDGARDEN-BOTS' own redgarden.ticket.mint -- see
// IDUNA/internal/http/handlers/redgarden_player_ticket.go's own doc comment for the trust model.
func (c *Client) MintBattlegroundsTicket(playerID string) (*BattlegroundsTicket, error) {
	body, _ := json.Marshal(map[string]string{"player_id": playerID})
	req, _ := http.NewRequest(http.MethodPost, c.baseURL+"/api/v1/redgarden/player-ticket", bytes.NewReader(body))
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("idunaclient: MintBattlegroundsTicket: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	var t BattlegroundsTicket
	if err := json.NewDecoder(resp.Body).Decode(&t); err != nil {
		return nil, fmt.Errorf("idunaclient: MintBattlegroundsTicket decode: %w", err)
	}
	return &t, nil
}

// Item is one row from GET /api/v1/characters/:id/items.
type Item struct {
	ItemID   string `json:"item_id"`
	ItemType string `json:"item_type"`
	Name     string `json:"name"`
	IL       int    `json:"item_level"`
	Quantity int    `json:"quantity"`
}

// ListItems returns all non-destroyed items owned by characterID.
func (c *Client) ListItems(characterID string) ([]Item, error) {
	req, _ := http.NewRequest(http.MethodGet,
		c.baseURL+"/api/v1/characters/"+characterID+"/items", nil)
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("idunaclient: ListItems: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	var body struct {
		Items []Item `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("idunaclient: ListItems decode: %w", err)
	}
	return body.Items, nil
}

// CreateItem calls POST /api/v1/items to record a newly crafted item.
// Returns the new item_id.
func (c *Client) CreateItem(ownerID, crafterID, itemType, name string, il int) (string, error) {
	body, _ := json.Marshal(map[string]interface{}{
		"owner_character_id": ownerID,
		"crafter_id":         crafterID,
		"item_type":          itemType,
		"name":               name,
		"item_level":         il,
		"quantity":           1,
	})
	req, _ := http.NewRequest(http.MethodPost, c.baseURL+"/api/v1/items", bytes.NewReader(body))
	resp, err := c.do(req)
	if err != nil {
		return "", fmt.Errorf("idunaclient: CreateItem: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	var result struct {
		ItemID string `json:"item_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("idunaclient: CreateItem decode: %w", err)
	}
	return result.ItemID, nil
}

// DestroyItem calls DELETE /api/v1/items/:id (soft-delete).
func (c *Client) DestroyItem(itemID string) error {
	req, _ := http.NewRequest(http.MethodDelete, c.baseURL+"/api/v1/items/"+itemID, nil)
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("idunaclient: DestroyItem: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusOK:
		return nil
	case http.StatusNotFound:
		return ErrNotFound
	default:
		return fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
}

// GetInventory returns a character's flat stackable-material inventory
// (S252-00/GFD-AH-93944 -- real fix for the Auction House "no items shown"
// bug: p.inventory was never persisted anywhere). Calls IDUNA's
// GET /api/v1/characters/:id/materials, deliberately NOT the existing
// /inventory route (that one is a different, slot-based bag/equipment
// system -- see IDUNA's own gfd_stackable_items migration comment for the
// real, checked structural mismatch). A character with nothing stored yet
// returns an empty, non-nil map, not an error.
func (c *Client) GetInventory(characterID string) (map[string]int, error) {
	req, _ := http.NewRequest(http.MethodGet,
		c.baseURL+"/api/v1/characters/"+characterID+"/materials", nil)
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("idunaclient: GetInventory: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	var body struct {
		Materials map[string]int `json:"materials"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("idunaclient: GetInventory decode: %w", err)
	}
	if body.Materials == nil {
		body.Materials = map[string]int{}
	}
	return body.Materials, nil
}

// SetInventory replaces a character's ENTIRE stackable-material inventory
// with inv (a real, whole-map upsert -- the caller always sends its full,
// current in-memory map.inventory, not a delta). Calls IDUNA's
// PUT /api/v1/characters/:id/materials.
func (c *Client) SetInventory(characterID string, inv map[string]int) error {
	body, _ := json.Marshal(map[string]any{"materials": inv})
	req, _ := http.NewRequest(http.MethodPut,
		c.baseURL+"/api/v1/characters/"+characterID+"/materials", bytes.NewReader(body))
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("idunaclient: SetInventory: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	return nil
}

// GetSkills returns every persisted skill_name -> value for a character (e.g. "mining",
// "fishing") -- the read half of IncrementSkill below. Founder real-time, 2026-09-12: "can we
// make sure fishing skill persists too?" (part of the same real production data-loss incident as
// level/XP/Flow -- IDUNA's own character_skills table and the GET/PATCH endpoints backing it
// already existed, but apps2/mud never called either one for p.miningSkill/p.fishingSkill).
// Returns an empty, non-nil map (never an error) for a character with no skills rows yet -- a
// brand-new or pre-this-feature character has genuinely never trained anything, not a fetch
// failure.
func (c *Client) GetSkills(characterID string) (map[string]float64, error) {
	req, _ := http.NewRequest(http.MethodGet,
		c.baseURL+"/api/v1/characters/"+characterID+"/skills", nil)
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("idunaclient: GetSkills: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	var body struct {
		Skills []struct {
			SkillName string  `json:"skill_name"`
			Value     float64 `json:"value"`
		} `json:"skills"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("idunaclient: GetSkills decode: %w", err)
	}
	out := make(map[string]float64, len(body.Skills))
	for _, s := range body.Skills {
		out[s.SkillName] = s.Value
	}
	return out, nil
}

// GetEquipment returns every persisted equipment slot -> item_id for a character (an empty
// item_id means the slot exists but is empty). Real production data-loss fix (2026-09-12,
// founder real-time: "gear needs to persist what the fuck why was that deferred") -- the read
// half of UpdateEquipmentSlot below. Returns an empty, non-nil map (never an error) for a
// character with nothing equipped yet.
func (c *Client) GetEquipment(characterID string) (map[string]string, error) {
	req, _ := http.NewRequest(http.MethodGet,
		c.baseURL+"/api/v1/characters/"+characterID+"/equipment", nil)
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("idunaclient: GetEquipment: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	var body struct {
		Equipment []struct {
			Slot   string  `json:"slot"`
			ItemID *string `json:"item_id"`
		} `json:"equipment"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("idunaclient: GetEquipment decode: %w", err)
	}
	out := make(map[string]string, len(body.Equipment))
	for _, s := range body.Equipment {
		if s.ItemID != nil && *s.ItemID != "" {
			out[s.Slot] = *s.ItemID
		}
	}
	return out, nil
}

// UpdateEquipmentSlot persists (or clears, if itemID is "") one equipped slot -- the real, direct
// write path p.equip never had before this fix (checked directly: GET was the only real
// equipment endpoint, ComputeStats was computed purely for a cosmetic display line, and nothing
// ever wrote back to IDUNA). itemID is apps2/mud's own itemdef.Registry lookup key (e.g.
// "sword"), the same string gear.ItemEntry.ItemID already holds -- not necessarily a real
// item-instance UUID (character_equipment's schema has no foreign key on item_id).
func (c *Client) UpdateEquipmentSlot(characterID, slot, itemID string) error {
	body, _ := json.Marshal(map[string]string{
		"slot":    slot,
		"item_id": itemID,
	})
	req, _ := http.NewRequest(http.MethodPatch,
		c.baseURL+"/api/v1/characters/"+characterID+"/equipment",
		bytes.NewReader(body))
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("idunaclient: UpdateEquipmentSlot: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	return nil
}

// IncrementSkill adds delta to character's skill_name, capped at 110.0.
func (c *Client) IncrementSkill(characterID, skillName string, delta float64) error {
	body, _ := json.Marshal(map[string]interface{}{
		"skill_name": skillName,
		"delta":      delta,
	})
	req, _ := http.NewRequest(http.MethodPatch,
		c.baseURL+"/api/v1/characters/"+characterID+"/skills",
		bytes.NewReader(body))
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("idunaclient: IncrementSkill: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusOK:
		return nil
	case http.StatusNotFound:
		return ErrNotFound
	default:
		return fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
}

// PatchWorldEvent patches a world event's phase and ley_integrity in IDUNA.
func (c *Client) PatchWorldEvent(eventID, phase string, leyIntegrity int) error {
	body, _ := json.Marshal(map[string]interface{}{
		"phase":         phase,
		"ley_integrity": leyIntegrity,
	})
	req, _ := http.NewRequest(http.MethodPatch,
		c.baseURL+"/api/v1/world-events/"+eventID,
		bytes.NewReader(body))
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("idunaclient: PatchWorldEvent: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusOK:
		return nil
	case http.StatusNotFound:
		return ErrNotFound
	default:
		return fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
}

// CreateCharacter creates a new character record in IDUNA. Returns the new character_id.
func (c *Client) CreateCharacter(playerID, name, jobMain string) (string, error) {
	body, _ := json.Marshal(map[string]string{
		"player_id": playerID,
		"name":      name,
		"job_main":  jobMain,
	})
	req, _ := http.NewRequest(http.MethodPost, c.baseURL+"/api/v1/characters", bytes.NewReader(body))
	resp, err := c.do(req)
	if err != nil {
		return "", fmt.Errorf("idunaclient: CreateCharacter: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusConflict {
		return "", ErrConflict
	}
	if resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	var res struct {
		CharacterID string `json:"character_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return "", fmt.Errorf("idunaclient: CreateCharacter decode: %w", err)
	}
	return res.CharacterID, nil
}

// UpdateCharacterLevel patches a character's level and current_xp.
//
// Real bug found live 2026-08-02 (GoblinFoxDragon's Town headless-combat work): this called
// plain PATCH /api/v1/characters/:id for its entire history -- a route IDUNA has never had (only
// /position, /gold, /gold/credit, /skills exist). Every caller (this package is shared by
// apps2/mud and apps2/server-go) has had every level/XP persist silently fail, masked by
// "best-effort" error handling everywhere it's called from. Fixed to hit the real new
// /api/v1/characters/:id/level route (IDUNA's own mmo.go handleUpdateLevel).
func (c *Client) UpdateCharacterLevel(characterID string, level, currentXP int) error {
	body, _ := json.Marshal(map[string]any{
		"level":      level,
		"current_xp": currentXP,
	})
	req, _ := http.NewRequest(http.MethodPatch, c.baseURL+"/api/v1/characters/"+characterID+"/level", bytes.NewReader(body))
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("idunaclient: UpdateCharacterLevel: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	return nil
}

// JobLevel is one job's own real, independently-earned level/XP (GFD-124433: "when you are a
// lvl 10 warrior in gfd and you switch to RDM for the first time you go back to lvl 1... separate
// lvls/job").
type JobLevel struct {
	Job       string `json:"job"`
	Level     int    `json:"level"`
	CurrentXP int    `json:"current_xp"`
}

// GetJobLevels returns every job this character has ever played, keyed by job ID. A character
// with no per-job history yet (either brand new, or one that predates this feature) returns an
// empty, non-nil map, not an error -- the caller (main.go's own loadJobXP) treats an absent job
// the same way either way: a fresh level-1 start.
func (c *Client) GetJobLevels(characterID string) (map[string]JobLevel, error) {
	req, _ := http.NewRequest(http.MethodGet,
		c.baseURL+"/api/v1/characters/"+characterID+"/job-levels", nil)
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("idunaclient: GetJobLevels: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	var entries []JobLevel
	if err := json.NewDecoder(resp.Body).Decode(&entries); err != nil {
		return nil, fmt.Errorf("idunaclient: GetJobLevels decode: %w", err)
	}
	out := make(map[string]JobLevel, len(entries))
	for _, e := range entries {
		out[e.Job] = e
	}
	return out, nil
}

// UpdateJobLevel persists one job's own level/current_xp (GFD-124433) -- a real upsert, same
// real "same shape as UpdateCharacterLevel, one extra path segment" convention that function's
// own doc comment already established for this route family.
func (c *Client) UpdateJobLevel(characterID, jobID string, level, currentXP int) error {
	body, _ := json.Marshal(map[string]any{
		"level":      level,
		"current_xp": currentXP,
	})
	req, _ := http.NewRequest(http.MethodPatch, c.baseURL+"/api/v1/characters/"+characterID+"/job-levels/"+jobID, bytes.NewReader(body))
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("idunaclient: UpdateJobLevel: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	return nil
}

// SSHKey is one of a character's own bound (non-revoked) SSH keys (SSH_TRANSPORT_IDENTITY_SPEC.md
// §3.2, Stage 5).
type SSHKey struct {
	Fingerprint string `json:"fingerprint"`
	PublicKey   string `json:"public_key"`
	CreatedAt   string `json:"created_at"`
}

// ResolveSSHFingerprint looks up which character (if any) a real SSH public key fingerprint is
// permanently bound to (SSH_TRANSPORT_IDENTITY_SPEC.md §3.1). Returns ErrNotFound for an unbound
// (or revoked) fingerprint -- callers treat that as "this connection needs the claim flow," not
// as an error to surface to the player. The fingerprint is sent as a query parameter, never a
// path segment: ssh.FingerprintSHA256's own real output is unpadded standard base64, which can
// legitimately contain a literal "/" that a path segment would mangle.
func (c *Client) ResolveSSHFingerprint(fingerprint string) (string, error) {
	req, _ := http.NewRequest(http.MethodGet,
		c.baseURL+"/api/v1/ssh-keys?fingerprint="+url.QueryEscape(fingerprint), nil)
	resp, err := c.do(req)
	if err != nil {
		return "", fmt.Errorf("idunaclient: ResolveSSHFingerprint: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	var out struct {
		CharacterID string `json:"character_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", fmt.Errorf("idunaclient: ResolveSSHFingerprint decode: %w", err)
	}
	return out.CharacterID, nil
}

// BindSSHKey permanently binds fingerprint to characterID (§3.1), or reactivates it if this exact
// character previously revoked this exact key (IDUNA's own handleBindSSHKey doc comment has the
// full reactivation-vs-conflict logic). Returns ErrConflict if the fingerprint already belongs to
// a DIFFERENT character -- a real, permanent binding never silently moves.
func (c *Client) BindSSHKey(characterID, fingerprint, publicKey string) error {
	body, _ := json.Marshal(map[string]string{"fingerprint": fingerprint, "public_key": publicKey})
	req, _ := http.NewRequest(http.MethodPost, c.baseURL+"/api/v1/characters/"+characterID+"/ssh-keys", bytes.NewReader(body))
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("idunaclient: BindSSHKey: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusOK:
		return nil
	case http.StatusConflict:
		return ErrConflict
	case http.StatusNotFound:
		return ErrNotFound
	default:
		return fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
}

// ListSSHKeys returns every active (non-revoked) key bound to characterID (§3.2 "list bound
// keys"). An empty, non-nil slice for a character with none, not an error.
func (c *Client) ListSSHKeys(characterID string) ([]SSHKey, error) {
	req, _ := http.NewRequest(http.MethodGet, c.baseURL+"/api/v1/characters/"+characterID+"/ssh-keys", nil)
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("idunaclient: ListSSHKeys: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	var keys []SSHKey
	if err := json.NewDecoder(resp.Body).Decode(&keys); err != nil {
		return nil, fmt.Errorf("idunaclient: ListSSHKeys decode: %w", err)
	}
	return keys, nil
}

// RevokeSSHKey revokes fingerprint for characterID (§3.2 "revoke a key other than the one in
// use"). The "other than the one in use" half is the CALLER's job (the MUD server knows which
// fingerprint authenticated the current session and must refuse to call this for it) -- this
// method has no concept of "the session currently using this key." Idempotent: revoking an
// already-revoked or never-bound fingerprint is not an error.
func (c *Client) RevokeSSHKey(characterID, fingerprint string) error {
	req, _ := http.NewRequest(http.MethodDelete,
		c.baseURL+"/api/v1/characters/"+characterID+"/ssh-keys?fingerprint="+url.QueryEscape(fingerprint), nil)
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("idunaclient: RevokeSSHKey: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	return nil
}

// TravelTelecrystal validates gold, deducts cost, and moves character to target scene/pos.
// This is an idempotent compound operation: GetCharacter → DeductGold → UpdatePosition.
func (c *Client) TravelTelecrystal(characterID string, castCost, targetScene int, tx, ty, tz float64) error {
	ch, err := c.GetCharacter(characterID)
	if err != nil {
		return err
	}
	if ch.GoldBalance < castCost {
		return ErrInsufficientGold
	}
	if err := c.DeductGold(characterID, castCost); err != nil {
		return err
	}
	return c.UpdatePosition(characterID, targetScene, tx, ty, tz)
}

// ChatMessage is one row from GET /api/v1/chat/messages.
type ChatMessage struct {
	ID           int64  `json:"id"`
	Channel      string `json:"channel"`
	SenderName   string `json:"sender_name"`
	SenderSource string `json:"sender_source"`
	Body         string `json:"body"`
	CreatedAt    string `json:"created_at"`
}

// PostChatMessage relays one chat line to IDUNA's chat_messages relay (2026-08-02,
// REDGARDEN_GUI_NORTHSTAR.md's in-match MUD chat) so REDGARDEN's Battlegrounds GUI client can
// pick it up. channel is "say"|"yell"|"guild"|"battlegrounds"; senderSource here is always
// "mud" -- the Battlegrounds client posts its own messages with senderSource "battlegrounds"
// directly. Thin wrapper over PostChatMessageAs kept for apps2/mud's existing call site.
func (c *Client) PostChatMessage(channel, senderName, body string) error {
	return c.PostChatMessageAs(channel, senderName, "mud", body)
}

// PostChatMessageAs is PostChatMessage with an explicit senderSource -- added for S171-04
// (apps2/server-go posting as "gfd_server" to the GFD<->EINHORN_SURVIVAL bridge, which reuses
// this same real endpoint rather than a parallel one; see GoblinFoxDragon/docs2/
// CHAT_BRIDGE_TO_EINHORN_SURVIVAL_SPEC.md). IDUNA's own validChatSources gates which values are
// actually accepted -- passing an unregistered source fails server-side, not silently.
func (c *Client) PostChatMessageAs(channel, senderName, senderSource, body string) error {
	reqBody, _ := json.Marshal(map[string]string{
		"channel": channel, "sender_name": senderName, "sender_source": senderSource, "body": body,
	})
	req, _ := http.NewRequest(http.MethodPost, c.baseURL+"/api/v1/chat/messages", bytes.NewReader(reqBody))
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("idunaclient: PostChatMessageAs: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	return nil
}

// GetChatMessages polls for chat messages with id > sinceID, oldest first, capped at limit.
func (c *Client) GetChatMessages(sinceID int64, limit int) ([]ChatMessage, error) {
	url := fmt.Sprintf("%s/api/v1/chat/messages?since_id=%d&limit=%d", c.baseURL, sinceID, limit)
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("idunaclient: GetChatMessages: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	var msgs []ChatMessage
	if err := json.NewDecoder(resp.Body).Decode(&msgs); err != nil {
		return nil, fmt.Errorf("idunaclient: GetChatMessages decode: %w", err)
	}
	return msgs, nil
}

// Hat is one catalog entry from GET /api/v1/hats (WOTAN_HAT_STORE_NORTHSTAR.md Phase 1, IDUNA
// commit 5bf170c). image_asset is a plain placeholder string today (an emoji codepoint, see
// that migration's own seed data) -- no real image asset pipeline exists yet.
type Hat struct {
	HatID       string `json:"hat_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	FlowCost    int    `json:"flow_cost"`
	ImageAsset  string `json:"image_asset"`
}

// ListHats fetches the real BRAWLPIT hat catalog (kanban WTHS-012010: "there is already a hat
// shop in town that could be a proxy to the BrawlPit hat shop allowing you to purchase brawlpit
// hats with GFD flow"). Ordered by flow_cost ascending, matching IDUNA's own handler.
func (c *Client) ListHats() ([]Hat, error) {
	req, _ := http.NewRequest(http.MethodGet, c.baseURL+"/api/v1/hats", nil)
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("idunaclient: ListHats: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	var hats []Hat
	if err := json.NewDecoder(resp.Body).Decode(&hats); err != nil {
		return nil, fmt.Errorf("idunaclient: ListHats decode: %w", err)
	}
	return hats, nil
}

// BuyHat purchases a real BRAWLPIT hat for a real DragonsNShit character, spending Flow
// atomically on IDUNA's own side (POST /api/v1/characters/:id/hats/buy -- one real DB
// transaction: deduct + grant ownership together, IDUNA commit 5bf170c). ErrInsufficientGold is
// the same real sentinel DeductGold already uses -- hats spend the SAME real Flow balance
// (IDUNA's characters.gold_balance column), not a separate currency. ErrConflict means the
// character already owns this hat.
func (c *Client) BuyHat(characterID, hatID string) error {
	body, _ := json.Marshal(map[string]string{"hat_id": hatID})
	req, _ := http.NewRequest(http.MethodPost,
		c.baseURL+"/api/v1/characters/"+characterID+"/hats/buy",
		bytes.NewReader(body))
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("idunaclient: BuyHat: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusOK:
		return nil
	case http.StatusConflict:
		// IDUNA's own handler returns 409 for BOTH "insufficient Flow" and "hat already owned"
		// -- real, honest ambiguity this client can't resolve without re-reading the response
		// body, which every other sentinel-error method in this file already declines to do
		// (see DeductGold's own identical 409 handling). ErrInsufficientGold is the more common
		// real case (a shop flow always checks the catalog price against the player's own real
		// balance before offering to buy), callers needing to distinguish the rarer
		// already-owned case should check ListCharacterHats first.
		return ErrInsufficientGold
	case http.StatusNotFound:
		return ErrNotFound
	default:
		return fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
}

// OwnedHat is one entry from GET /api/v1/characters/:id/hats.
type OwnedHat struct {
	HatID       string `json:"hat_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	ImageAsset  string `json:"image_asset"`
	AcquiredAt  string `json:"acquired_at"`
	Equipped    bool   `json:"equipped"`
}

// ListCharacterHats fetches a real character's own owned hats.
func (c *Client) ListCharacterHats(characterID string) ([]OwnedHat, error) {
	req, _ := http.NewRequest(http.MethodGet,
		c.baseURL+"/api/v1/characters/"+characterID+"/hats", nil)
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("idunaclient: ListCharacterHats: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrServer, resp.StatusCode)
	}
	var hats []OwnedHat
	if err := json.NewDecoder(resp.Body).Decode(&hats); err != nil {
		return nil, fmt.Errorf("idunaclient: ListCharacterHats decode: %w", err)
	}
	return hats, nil
}
