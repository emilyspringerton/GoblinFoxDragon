package main

import (
	"strings"
	"testing"
)

// svitem_test.go: founder 2026-11-30 -- a tooltip saying what the item is.

func TestSVItem_EveryIdSaysSomething(t *testing.T) {
	for _, id := range []string{"earth-crystal", "worm-sinew", "no-such-thing"} {
		got := svItemText(id)
		if !strings.Contains(got, " -- ") || len(got) < 10 || strings.ContainsAny(got, "\r\n") {
			t.Errorf("%s: %q", id, got)
		}
	}
	if got := svItemText("earth-crystal"); !strings.HasPrefix(got, "Earth Crystal -- ") {
		t.Errorf("named by its display name: %q", got)
	}
}

func TestSVItem_TheWireLine(t *testing.T) {
	p, out, _ := svWorld(t)
	handle(p, "svitem earth-crystal")
	p.w.Flush()
	if !strings.HasPrefix(strings.TrimSpace(out.String()), "SVITEM earth-crystal Earth Crystal -- ") {
		t.Fatalf("%q", out.String())
	}
}
