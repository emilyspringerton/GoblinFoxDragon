package actor

// chunks.go -- the framed form of a View for links that are not the MUD's own
// session.
//
// actor_view.go already sent a zone's view to a Hamr World client as
// "SVACTORS <zone> <i>/<n> <entries>": one view split over n lines when its
// entry text would not fit the client's line buffer, the chunks reassembled in
// order and decoded with DecodeView. This file moves that framing here, so the
// MUD session, an out-of-process reader (server/actortransport) and a second
// server all share one encoder and one reassembler instead of each growing its
// own copy. The lines are unchanged: the tag, the zone, the chunk counter and
// the entries are the same fields EncodeView produces.
//
// Nothing here reads a server's state. A caller encodes a View it already has
// and a reader only ever builds a View from the bytes it was sent.

import (
	"fmt"
	"strconv"
	"strings"
)

// ChunkLimit is the most entry text one line carries. It leaves room for the
// tag, zone, chunk counter and separators inside a 1023-byte client line
// buffer.
const ChunkLimit = 900

// EncodeViewLines renders v as "<tag> <zone> <i>/<n> <entries>" lines. Chunk
// boundaries always fall between entries, so a reader that concatenates the
// chunks' entry text in order has exactly the string DecodeView expects. A view
// with no actors is one line with no entries.
func EncodeViewLines(tag string, v View) []string {
	var groups [][]string
	cur, size := []string{}, 0
	for _, f := range v.Actors {
		part := EncodeFacts(f)
		if size > 0 && size+1+len(part) > ChunkLimit {
			groups = append(groups, cur)
			cur, size = []string{}, 0
		}
		if size > 0 {
			size++
		}
		cur = append(cur, part)
		size += len(part)
	}
	groups = append(groups, cur)
	out := make([]string, len(groups))
	for i, g := range groups {
		out[i] = fmt.Sprintf("%s %d %d/%d %s", tag, v.Zone, i, len(groups), strings.Join(g, ";"))
	}
	return out
}

// ViewAssembler reassembles the chunks EncodeViewLines produced. The sender
// writes a view's chunks in order, and chunk 0 starts a new snapshot: a line that
// is out of order, or belongs to another tag or zone, is refused instead of
// being spliced into the view being read.
type ViewAssembler struct {
	tag     string
	zone    int
	total   int
	entries []string
}

// NewViewAssembler returns an assembler for lines tagged tag.
func NewViewAssembler(tag string) *ViewAssembler {
	return &ViewAssembler{tag: tag, zone: -1}
}

// Feed adds one line. It returns the completed View and true when this line was
// the last chunk. Chunk 0 starts a new view.
func (a *ViewAssembler) Feed(line string) (View, bool, error) {
	// "<tag> <zone> <i>/<n> <entries>"
	rest, ok := strings.CutPrefix(line, a.tag+" ")
	if !ok {
		return View{}, false, fmt.Errorf("actor: %q is not a %s line", line, a.tag)
	}
	sp := strings.IndexByte(rest, ' ')
	if sp < 0 {
		return View{}, false, fmt.Errorf("actor: %q has no zone", line)
	}
	zone, err := strconv.Atoi(rest[:sp])
	if err != nil {
		return View{}, false, fmt.Errorf("actor: zone %q: %w", rest[:sp], err)
	}
	rest = rest[sp+1:]
	sp = strings.IndexByte(rest, ' ')
	if sp < 0 {
		return View{}, false, fmt.Errorf("actor: %q has no chunk counter", line)
	}
	counter, entries := rest[:sp], strings.TrimPrefix(rest[sp+1:], " ")
	i, n, ok := parseCounter(counter)
	if !ok {
		return View{}, false, fmt.Errorf("actor: chunk counter %q", counter)
	}

	if i == 0 {
		a.zone, a.total, a.entries = zone, n, nil
	}
	if a.zone != zone || a.total != n {
		return View{}, false, fmt.Errorf("actor: chunk %d/%d of zone %d, reading zone %d/%d", i, n, zone, a.zone, a.total)
	}
	if i != len(a.entries) {
		return View{}, false, fmt.Errorf("actor: chunk %d/%d arrived, want chunk %d", i, n, len(a.entries))
	}
	a.entries = append(a.entries, entries)
	if len(a.entries) != a.total {
		return View{}, false, nil
	}

	parts := a.entries
	a.zone, a.total, a.entries = -1, 0, nil
	v, err := DecodeView(strconv.Itoa(zone) + " " + strings.Join(parts, ";"))
	if err != nil {
		return View{}, false, err
	}
	return v, true, nil
}

// parseCounter decodes "<i>/<n>" with 0 <= i < n.
func parseCounter(s string) (i, n int, ok bool) {
	before, after, found := strings.Cut(s, "/")
	if !found {
		return 0, 0, false
	}
	i, err1 := strconv.Atoi(before)
	n, err2 := strconv.Atoi(after)
	if err1 != nil || err2 != nil || n < 1 || i < 0 || i >= n {
		return 0, 0, false
	}
	return i, n, true
}

// DecodeViewLines reassembles and decodes lines that EncodeViewLines produced.
func DecodeViewLines(tag string, lines []string) (View, error) {
	a := NewViewAssembler(tag)
	for _, line := range lines {
		v, done, err := a.Feed(line)
		if err != nil {
			return View{}, err
		}
		if done {
			return v, nil
		}
	}
	return View{}, fmt.Errorf("actor: %d of the view's chunks arrived", len(lines))
}
