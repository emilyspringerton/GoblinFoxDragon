// Package lineage is VS13, Source Material Lineage: no material exists without a source.
//
// Founder 2026-11-28: "No artifact exists without origin. No material exists without source."
//
// Every unit of material a player gains is a lot: a quantity of one item, created by exactly one
// event (HARVEST, DROP, CRAFT, ISSUE, VENDOR). Consuming material (a synthesis, a failed synthesis,
// a sale) eats lots oldest-first and records which lots it ate, so a crafted lot names the real
// lots it was made from and the recipe that made it. The event log is append-only JSONL; the lot
// table is a projection rebuilt by replaying it (Replay), so a restart can't change any history.
//
// Inventory itself is still the player's map[string]int. Units the player holds that no lot
// covers are UNTRACKED: material obtained before VS13, or through a path that doesn't emit events
// yet (quest rewards, trades, the auction house). Consuming them is recorded honestly as an
// UNTRACKED parent instead of being invented. Untracked reports the gap per item.
package lineage

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"dragonsnshit/server/gameclock"
)

// Source is how a lot came into the world.
type Source string

const (
	Harvest   Source = "HARVEST"   // mined, fished, gathered: tied to a world location
	Drop      Source = "DROP"      // a kill: tied to the emitter mob and its zone
	Crafted   Source = "CRAFT"     // a synthesis: tied to the consumed lots and the recipe
	Issued    Source = "ISSUE"     // a governance/system grant: always audited, always shown
	Vendor    Source = "VENDOR"    // bought from an NPC: the economy's coin sink
	Reward    Source = "REWARD"    // a quest or world-event payout: tied to the quest/event id
	Transfer  Source = "TRANSFER"  // changed hands (trade, bazaar, auction house): parents are the seller's lots
	Untracked Source = "UNTRACKED" // a parent with no lot (pre-VS13 stock); never a lot's own source
)

// Event kinds in the log.
const (
	EvCreated  = "MaterialCreated"  // a lot was born (harvest, drop, craft, issue, vendor)
	EvConsumed = "MaterialConsumed" // units were spent (a synthesis input, a sale, a use)
)

// Parent is one slice of an input: Qty units taken from lot LotID (or from untracked stock).
type Parent struct {
	LotID string `json:"lot,omitempty"`
	Item  string `json:"item"`
	Qty   int    `json:"qty"`
	Src   Source `json:"src"`
}

// Event is one line of the log. A Created event's ID is the lot it created.
type Event struct {
	ID      string    `json:"id"`
	Seq     int64     `json:"seq"`
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Owner   string    `json:"owner"`
	Item    string    `json:"item"`
	Qty     int       `json:"qty"`
	Source  Source    `json:"source,omitempty"`
	Zone    int       `json:"zone,omitempty"`
	Emitter string    `json:"emitter,omitempty"` // mob kind, mining point, vendor, admin
	Context string    `json:"ctx,omitempty"`     // recipe id, quest id, "pool:<id>", reason
	Parents []Parent  `json:"parents,omitempty"` // Created(CRAFT): the inputs; Consumed: the lots eaten
	Cause   string    `json:"cause,omitempty"`   // Consumed: the event that spent it (e.g. the craft's id)
}

// Lot is the projection of one Created event: what's left of it and whose it is.
type Lot struct {
	ID     string
	Owner  string
	Item   string
	Qty    int // remaining
	Orig   int
	Source Source
	At     time.Time
}

// Ledger holds the log (optionally on disk) and the lot projection.
type Ledger struct {
	mu     sync.Mutex
	path   string
	f      *os.File
	seq    int64
	events map[string]*Event
	lots   map[string]*Lot
	held   map[string][]*Lot // owner|item -> live lots, oldest first
	now    func() time.Time
}

// New returns an in-memory ledger (tests, or when the log can't be opened).
func New() *Ledger {
	return &Ledger{events: map[string]*Event{}, lots: map[string]*Lot{}, held: map[string][]*Lot{}, now: gameclock.Now}
}

// Open replays the log at path (creating it if absent) and appends to it from then on.
func Open(path string) (*Ledger, error) {
	l := New()
	l.path = path
	if f, err := os.Open(path); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for sc.Scan() {
			var e Event
			if json.Unmarshal(sc.Bytes(), &e) == nil {
				l.apply(&e)
			}
		}
		f.Close()
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return l, err
	}
	l.f = f
	return l, nil
}

// Replay rebuilds a ledger from events alone: the projection is never a source of truth.
func Replay(events []Event) *Ledger {
	l := New()
	for i := range events {
		e := events[i]
		l.apply(&e)
	}
	return l
}

func key(owner, item string) string { return strings.ToLower(owner) + "|" + item }

// apply folds one event into the projection. It never fails: the log is the truth.
func (l *Ledger) apply(e *Event) {
	if e.Seq > l.seq {
		l.seq = e.Seq
	}
	l.events[e.ID] = e
	switch e.Kind {
	case EvCreated:
		lot := &Lot{ID: e.ID, Owner: e.Owner, Item: e.Item, Qty: e.Qty, Orig: e.Qty, Source: e.Source, At: e.At}
		l.lots[e.ID] = lot
		k := key(e.Owner, e.Item)
		l.held[k] = append(l.held[k], lot)
	case EvConsumed:
		for _, p := range e.Parents {
			if lot, ok := l.lots[p.LotID]; ok {
				lot.Qty -= p.Qty
			}
		}
		l.compact(key(e.Owner, e.Item))
	}
}

func (l *Ledger) compact(k string) {
	live := l.held[k][:0]
	for _, lot := range l.held[k] {
		if lot.Qty > 0 {
			live = append(live, lot)
		}
	}
	if len(live) == 0 {
		delete(l.held, k)
	} else {
		l.held[k] = live
	}
}

func (l *Ledger) emit(e *Event) {
	l.seq++
	e.Seq = l.seq
	if e.At.IsZero() {
		e.At = l.now().UTC()
	}
	if e.ID == "" {
		e.ID = fmt.Sprintf("m%d", e.Seq)
		if e.Kind == EvConsumed {
			e.ID = fmt.Sprintf("c%d", e.Seq)
		}
	}
	l.apply(e)
	if l.f != nil {
		if b, err := json.Marshal(e); err == nil {
			_, _ = l.f.Write(append(b, '\n'))
		}
	}
}

// Origin describes where new material came from.
type Origin struct {
	Source  Source
	Zone    int
	Emitter string
	Context string
	Parents []Parent // CRAFT only: what Consume returned for the recipe's inputs
}

// Create records qty units of item born for owner, and returns the new lot's id. A CRAFT with
// no parents, or an UNTRACKED source, is refused: no spontaneous creation.
func (l *Ledger) Create(owner, item string, qty int, o Origin) (string, error) {
	if qty <= 0 || item == "" || owner == "" {
		return "", fmt.Errorf("lineage: bad create %q x%d for %q", item, qty, owner)
	}
	switch o.Source {
	case Harvest, Drop, Issued, Vendor, Reward:
	case Crafted, Transfer:
		if len(o.Parents) == 0 {
			return "", fmt.Errorf("lineage: %s of %s with no inputs", o.Source, item)
		}
	default:
		return "", fmt.Errorf("lineage: %q is not a source", o.Source)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	e := &Event{Kind: EvCreated, Owner: owner, Item: item, Qty: qty, Source: o.Source, Zone: o.Zone,
		Emitter: o.Emitter, Context: o.Context, Parents: o.Parents}
	l.emit(e)
	return e.ID, nil
}

// Consume spends qty units of item from owner's lots, oldest first, and returns what it ate.
// held is how many the player's inventory really has (before the spend): any part of qty
// beyond the tracked lots is taken from untracked stock and recorded as such.
func (l *Ledger) Consume(owner, item string, qty int, cause string) []Parent {
	if qty <= 0 {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	var ps []Parent
	left := qty
	for _, lot := range l.held[key(owner, item)] {
		if left == 0 {
			break
		}
		take := lot.Qty
		if take > left {
			take = left
		}
		ps = append(ps, Parent{LotID: lot.ID, Item: item, Qty: take, Src: lot.Source})
		left -= take
	}
	if left > 0 {
		ps = append(ps, Parent{Item: item, Qty: left, Src: Untracked})
	}
	l.emit(&Event{Kind: EvConsumed, Owner: owner, Item: item, Qty: qty, Parents: ps, Cause: cause})
	return ps
}

// Move hands qty units of item from one owner to another: the sender's lots are consumed
// (oldest first, untracked stock recorded as such) and the receiver gets one TRANSFER lot whose
// parents are exactly those slices, so a trace walks straight through the sale to the origin.
func (l *Ledger) Move(from, to, item string, qty int, ctx string) string {
	ps := l.Consume(from, item, qty, "transfer:"+to)
	id, _ := l.Create(to, item, qty, Origin{Source: Transfer, Emitter: from, Context: ctx, Parents: ps})
	return id
}

// Lots are owner's live lots of item, oldest first.
func (l *Ledger) Lots(owner, item string) []Lot {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Lot
	for _, lot := range l.held[key(owner, item)] {
		out = append(out, *lot)
	}
	return out
}

// Tracked is how many units of item owner's lots account for.
func (l *Ledger) Tracked(owner, item string) int {
	n := 0
	for _, lot := range l.Lots(owner, item) {
		n += lot.Qty
	}
	return n
}

// Gap is one item where the inventory and the ledger disagree.
type Gap struct {
	Item      string
	Held      int // in the inventory
	Tracked   int // covered by lots
	Untracked int // Held - Tracked when positive: no known origin
	Phantom   int // Tracked - Held when positive: lots for units the player no longer has
}

// Reconcile compares an inventory against owner's lots. A phantom means units left the
// inventory through a path that doesn't record consumption yet; Untracked means units arrived
// through a path that doesn't record creation yet. Both are listed, never hidden.
func (l *Ledger) Reconcile(owner string, inv map[string]int) []Gap {
	l.mu.Lock()
	tracked := map[string]int{}
	prefix := strings.ToLower(owner) + "|"
	for k, lots := range l.held {
		if strings.HasPrefix(k, prefix) {
			for _, lot := range lots {
				tracked[lot.Item] += lot.Qty
			}
		}
	}
	l.mu.Unlock()
	items := map[string]bool{}
	for it := range inv {
		items[it] = true
	}
	for it := range tracked {
		items[it] = true
	}
	var out []Gap
	for it := range items {
		h, t := inv[it], tracked[it]
		if h == t {
			continue
		}
		g := Gap{Item: it, Held: h, Tracked: t}
		if h > t {
			g.Untracked = h - t
		} else {
			g.Phantom = t - h
		}
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Item < out[j].Item })
	return out
}

// Settle retires phantom lots (units that left the inventory by an untracked path) so the
// ledger matches the inventory again. It's recorded as a consumption with cause "reconcile".
func (l *Ledger) Settle(owner string, inv map[string]int) {
	for _, g := range l.Reconcile(owner, inv) {
		if g.Phantom > 0 {
			l.Consume(owner, g.Item, g.Phantom, "reconcile")
		}
	}
}

// Event returns the event with id (a lot id is its Created event's id).
func (l *Ledger) Event(id string) (Event, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.events[id]
	if !ok {
		return Event{}, false
	}
	return *e, true
}

// Node is one step in a lineage tree.
type Node struct {
	Event    Event
	Qty      int // how much of this lot fed the child (the lot's own qty at the root)
	Children []Node
	Untraced []Parent // inputs with no lot
}

// Trace walks a lot back to its raw origins (depth-limited; the log is acyclic by construction).
func (l *Ledger) Trace(lotID string) (Node, bool) {
	e, ok := l.Event(lotID)
	if !ok {
		return Node{}, false
	}
	return l.trace(e, e.Qty, 0), true
}

func (l *Ledger) trace(e Event, qty, depth int) Node {
	n := Node{Event: e, Qty: qty}
	if depth >= 12 {
		return n
	}
	for _, p := range e.Parents {
		if p.LotID == "" {
			n.Untraced = append(n.Untraced, p)
			continue
		}
		if pe, ok := l.Event(p.LotID); ok {
			n.Children = append(n.Children, l.trace(pe, p.Qty, depth+1))
		}
	}
	return n
}

// Stats counts created units by source (scoreboards, economy flow, audits).
func (l *Ledger) Stats() map[Source]int {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := map[Source]int{}
	for _, e := range l.events {
		if e.Kind == EvCreated {
			out[e.Source] += e.Qty
		}
	}
	return out
}

// Issues lists every governance-issued lot, newest first: issuing is an anomaly class on purpose.
func (l *Ledger) Issues(limit int) []Event {
	l.mu.Lock()
	var out []Event
	for _, e := range l.events {
		if e.Kind == EvCreated && e.Source == Issued {
			out = append(out, *e)
		}
	}
	l.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Seq > out[j].Seq })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// Close flushes and closes the log.
func (l *Ledger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}
