package actor

import (
	"strings"
	"testing"
)

// longFacts builds n actors whose entry text is long enough to need several
// chunks (a 31-character label survives percent escaping).
const voiceTag = "SVACTORS"

func longFacts(n int) View {
	v := View{Zone: 7}
	for i := 0; i < n; i++ {
		v.Actors = append(v.Actors, Facts{
			ID:   ID("mob:chunk-" + string(rune('a'+i%26)) + strings.Repeat("x", 8)),
			Kind: KindMob, Name: strings.Repeat("N", 31), MobKind: "worm",
			Zone: 7, Pos: Vec3{X: float64(i), Y: 0, Z: float64(-i)},
			HP: 10, MaxHP: 20, State: "idle", Actions: []Action{ActionObserve},
		})
	}
	return v
}

func TestChunks_RoundTripAcrossSeveralLines(t *testing.T) {
	want := longFacts(40)
	lines := EncodeViewLines(voiceTag, want)
	if len(lines) < 2 {
		t.Fatalf("the view did not need chunks: %v", lines)
	}
	for _, line := range lines {
		if len(line) > 1023 {
			t.Fatalf("a line is %d bytes, past the client's 1023-byte buffer", len(line))
		}
		if !strings.HasPrefix(line, voiceTag+" 7 ") {
			t.Fatalf("line %q lost its tag and zone", line[:min(40, len(line))])
		}
	}

	got, err := DecodeViewLines(voiceTag, lines)
	if err != nil {
		t.Fatalf("DecodeViewLines: %v", err)
	}
	if got.Zone != want.Zone || len(got.Actors) != len(want.Actors) {
		t.Fatalf("decoded %d actors in zone %d, want %d in %d", len(got.Actors), got.Zone, len(want.Actors), want.Zone)
	}
	for i := range want.Actors {
		if got.Actors[i].ID != want.Actors[i].ID || got.Actors[i].Name != want.Actors[i].Name ||
			got.Actors[i].Pos != want.Actors[i].Pos || got.Actors[i].HP != want.Actors[i].HP {
			t.Fatalf("actor %d = %+v, want %+v", i, got.Actors[i], want.Actors[i])
		}
	}
}

func TestChunks_OutOfOrderIsRefused(t *testing.T) {
	lines := EncodeViewLines(voiceTag, longFacts(25))
	if len(lines) < 2 {
		t.Fatalf("the fixture needs several chunks: %d", len(lines))
	}
	a := NewViewAssembler(voiceTag)
	if _, done, err := a.Feed(lines[0]); err != nil || done {
		t.Fatalf("chunk 0: done=%v err=%v", done, err)
	}
	if _, _, err := a.Feed(lines[2]); err == nil {
		t.Fatal("chunk 2 after chunk 0 was accepted (a line was skipped)")
	}
	if _, done, err := a.Feed(lines[1]); err != nil || done != (len(lines) == 2) {
		t.Fatalf("the next chunk was not accepted after the refusal: done=%v err=%v", done, err)
	}
}

func TestChunks_AStaleChunkCannotJoinTheNextView(t *testing.T) {
	first := EncodeViewLines(voiceTag, longFacts(25))
	next := longFacts(30)
	next.Zone = 8
	second := EncodeViewLines(voiceTag, next)
	if len(first) < 2 || len(second) < 2 || len(second) == len(first) {
		t.Fatalf("fixtures need different, multi-chunk views: %d and %d", len(first), len(second))
	}

	a := NewViewAssembler(voiceTag)
	if _, _, err := a.Feed(first[0]); err != nil {
		t.Fatalf("first chunk: %v", err)
	}
	// Chunk 0 of the next snapshot starts over; the stale chunk 1 of the old
	// one is then not the chunk the reader is waiting for.
	if _, done, err := a.Feed(second[0]); err != nil || done {
		t.Fatalf("a new chunk 0: done=%v err=%v", done, err)
	}
	if _, _, err := a.Feed(first[1]); err == nil {
		t.Fatal("a chunk of the previous view was spliced into the new one")
	}
	var (
		v    View
		done bool
		err  error
	)
	for _, line := range second[1:] {
		if v, done, err = a.Feed(line); err != nil {
			t.Fatalf("the new view's remaining chunks: %v", err)
		}
	}
	if !done || v.Zone != 8 || len(v.Actors) != 30 {
		t.Fatalf("assembled view: done=%v zone=%d actors=%d", done, v.Zone, len(v.Actors))
	}
}

func TestChunks_EmptyAndMalformed(t *testing.T) {
	lines := EncodeViewLines(voiceTag, View{Zone: 3})
	if len(lines) != 1 || lines[0] != voiceTag+" 3 0/1 " {
		t.Fatalf("empty view lines = %q", lines)
	}
	if v, err := DecodeViewLines(voiceTag, lines); err != nil || v.Zone != 3 || len(v.Actors) != 0 {
		t.Fatalf("empty view = %+v, %v", v, err)
	}

	for _, line := range []string{
		"SVACTORS",                // no zone
		"SVACTORS x 0/1 ",         // zone is not a number
		"SVACTORS 3 0 ",           // no chunk counter
		"SVACTORS 3 1/1 ",         // chunk index past the count
		"SVACTORS 3 0/0 ",         // no chunks
		"OTHER 3 0/1 id,kind,a,b", // wrong tag
	} {
		if _, _, err := NewViewAssembler(voiceTag).Feed(line); err == nil {
			t.Errorf("%q was accepted", line)
		}
	}
}
