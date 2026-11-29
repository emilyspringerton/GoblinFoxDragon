package main

import (
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/idunaclient"
	"dragonsnshit/server/job"
)

// Founder 2026-11-29: "the current job should be persisted when i log in it always defaults back to warrior".
func TestRestoreJobFromCharacter_SavedJobAndSubComeBack(t *testing.T) {
	p := newTestPlayer()
	p.jobID = job.WAR
	restoreJobFromCharacter(p, &idunaclient.Character{JobMain: job.BLM, JobSub: job.WHM})
	if p.jobID != job.BLM {
		t.Fatalf("job = %s, want the saved BLM", p.jobID)
	}
	if p.charJob == nil || p.charJob.Main != job.BLM || p.charJob.Sub != job.WHM {
		t.Fatalf("charJob = %+v, want BLM/WHM", p.charJob)
	}
	if p.recastTracker == nil {
		t.Fatal("the BLM's abilities need a recast tracker")
	}
	// the menu (svkit) now lists the BLM's spells, not the WAR's abilities
	if l := svKitLine(p, nowForTest()); !contains(l, "s,fire,Fire,") || contains(l, "a,provoke,") {
		t.Fatalf("kit after restore: %q", l)
	}
}

func TestRestoreJobFromCharacter_BadOrEmptySavedJobKeepsWarrior(t *testing.T) {
	for _, c := range []idunaclient.Character{{}, {JobMain: "NOPE"}} {
		p := newTestPlayer()
		p.jobID = job.WAR
		restoreJobFromCharacter(p, &c)
		if p.jobID != job.WAR {
			t.Fatalf("saved %q: job = %s, want WAR", c.JobMain, p.jobID)
		}
	}
	p := newTestPlayer()
	restoreJobFromCharacter(p, &idunaclient.Character{JobMain: job.RDM, JobSub: job.RDM})
	if p.jobID != job.RDM || p.charJob == nil || p.charJob.Sub != "" {
		t.Fatalf("RDM/RDM: job %s charJob %+v, want RDM with no sub", p.jobID, p.charJob)
	}
}

func nowForTest() time.Time       { return time.Now() }
func contains(s, sub string) bool { return strings.Contains(s, sub) }
