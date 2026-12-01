package main

import (
	"bufio"
	"bytes"
	"strings"
	"testing"

	"dragonsnshit/server/job"
)

// `magic` lists the spells the job can cast at its level (founder 2026-12-01), not the ones out of reach.
func TestCmdMagic_ListsOnlyWhatTheJobCastsAtItsLevel(t *testing.T) {
	var out bytes.Buffer
	p := newTestPlayer()
	p.w = bufio.NewWriter(&out)
	p.jobID = job.RDM
	p.charXP.Level = 1
	p.mp = 100

	// an RDM kit spell needing more than level 1, and one RDM has at level 1 (if any)
	var high, low *kitEntry
	for _, e := range kitOrdered {
		if e.Kind != kitSpell {
			continue
		}
		if lv, ok := e.Jobs[job.RDM]; ok {
			if lv > 1 && high == nil {
				high = e
			}
			if lv <= 1 && low == nil {
				low = e
			}
		}
	}
	cmdMagic(p)
	p.w.Flush()
	got := out.String()

	if !strings.Contains(got, "=== Magic [RDM] (Lv1") {
		t.Fatalf("header missing:\n%s", got)
	}
	if !strings.Contains(got, "cure ") || !strings.Contains(got, "50MP") {
		t.Errorf("RDM should list Cure (a hand-written spell) with its MP:\n%s", got)
	}
	if high != nil && strings.Contains(got, "  "+high.ID+" ") {
		t.Errorf("%s needs RDM Lv%d and must not be listed at Lv1:\n%s", high.ID, high.Jobs[job.RDM], got)
	}
	if high != nil && !strings.Contains(got, "more at higher levels") {
		t.Errorf("the spells out of reach should be counted:\n%s", got)
	}
	if low != nil && !strings.Contains(got, "  "+low.ID+" ") {
		t.Errorf("%s is RDM Lv1 and should be listed:\n%s", low.ID, got)
	}

	// MP short: the spell is listed as low MP, not ready
	out.Reset()
	p.mp = 10
	cmdMagic(p)
	p.w.Flush()
	if !strings.Contains(out.String(), "low MP") {
		t.Errorf("with 10 MP, Cure (50) should read low MP:\n%s", out.String())
	}

	// a job with no magic says so
	out.Reset()
	p.jobID = job.WAR
	cmdMagic(p)
	p.w.Flush()
	if !strings.Contains(out.String(), "casts no magic") {
		t.Errorf("WAR at Lv1 should cast no magic:\n%s", out.String())
	}
}
