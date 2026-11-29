package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"dragonsnshit/server/idunaclient"
)

// job_gear_persist_test.go: founder 2026-11-29, "when the gear is auto removed it needs to go back
// into inventory currently it is just lost". The slot was cleared in IDUNA at once but the bag
// only reached IDUNA on a clean disconnect, so a live connection that never said goodbye (server
// restart, phone dropped) came back with the gear in neither place.

// fakeGearIduna stores equipment slots and the materials bag the way IDUNA's mmo.go does.
type fakeGearIduna struct {
	mu    sync.Mutex
	equip map[string]string
	bag   map[string]int
}

func (f *fakeGearIduna) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case strings.HasSuffix(r.URL.Path, "/equipment") && r.Method == http.MethodPatch:
		var raw map[string]string
		_ = json.NewDecoder(r.Body).Decode(&raw)
		if raw["item_id"] == "" {
			delete(f.equip, raw["slot"])
		} else {
			f.equip[raw["slot"]] = raw["item_id"]
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	case strings.HasSuffix(r.URL.Path, "/materials") && r.Method == http.MethodPut:
		var b struct {
			Materials map[string]int `json:"materials"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		f.bag = map[string]int{}
		for k, v := range b.Materials {
			if v > 0 {
				f.bag[k] = v
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	case strings.HasSuffix(r.URL.Path, "/materials"):
		_ = json.NewEncoder(w).Encode(map[string]any{"materials": f.bag})
	default:
		http.NotFound(w, r)
	}
}

func gearIduna(t *testing.T) *fakeGearIduna {
	t.Helper()
	fake := &fakeGearIduna{equip: map[string]string{"main": "big-axe", "ring-l": "small-ring"}, bag: map[string]int{"herb": 2}}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	t.Setenv("IDUNA_BASE_URL", srv.URL)
	t.Setenv("IDUNA_AGENT_SECRET", "")
	oldGW := gw
	gw = &world{iduna: idunaclient.New(), charIDBySlot: map[string]string{"s1": "char-1"}}
	t.Cleanup(func() { gw = oldGW })
	return fake
}

// The job switch takes the Lv.30 axe off a Lv.1 job: IDUNA has it in the bag straight away, so a
// login after a connection that never closed cleanly still finds it.
func TestAutoUnequip_GearReachesTheBagInIDUNA(t *testing.T) {
	fake := gearIduna(t)
	p := gatePlayer(t)
	p.inventory = map[string]int{"herb": 2}
	p.charXP.Level = 1

	if got := unequipOverLevel(p); len(got) != 1 {
		t.Fatalf("removed %v, want just the axe", got)
	}
	// no disconnect: the connection just dies here
	if _, worn := fake.equip["main"]; worn {
		t.Error("IDUNA still has the axe in the main slot")
	}
	if fake.bag["big-axe"] != 1 || fake.bag["herb"] != 2 {
		t.Fatalf("IDUNA bag after the job switch = %v, want the axe back in it beside the herbs", fake.bag)
	}
	if fake.equip["ring-l"] != "small-ring" {
		t.Error("the Lv.1 ring should stay worn")
	}
	// the next login reads the bag the way every connect path does
	inv, err := gw.iduna.GetInventory("char-1")
	if err != nil || inv["big-axe"] != 1 {
		t.Fatalf("a fresh login's bag = %v (%v), want the axe", inv, err)
	}
	if p.headlessSyncedInventory["big-axe"] != 1 {
		t.Error("the headless delta-sync baseline should already include the saved axe")
	}
}

// Plain unequip and equip save the bag together with the slot too, so the bag never disagrees
// with what is worn (no lost item, no duplicate).
func TestUnequipAndEquip_SaveTheBagWithTheSlot(t *testing.T) {
	fake := gearIduna(t)
	p := gatePlayer(t)
	p.inventory = map[string]int{}

	cmdUnequip(p, "ring-l")
	if fake.bag["small-ring"] != 1 {
		t.Fatalf("after unequip IDUNA bag = %v, want the ring", fake.bag)
	}
	cmdEquip(p, "ring-l", "small-ring")
	if fake.bag["small-ring"] != 0 || fake.equip["ring-l"] != "small-ring" {
		t.Fatalf("after equip IDUNA bag = %v, slot = %q: want the ring worn and out of the bag", fake.bag, fake.equip["ring-l"])
	}
}
