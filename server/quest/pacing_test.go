package quest

import (
	"encoding/json"
	"testing"
	"time"
)

func TestHours_OpenWrapsPastMidnight(t *testing.T) {
	for hr, want := range map[int]bool{17: false, 18: true, 23: true, 0: true, 5: true, 6: false, 12: false} {
		if Night.Open(hr) != want {
			t.Errorf("Night.Open(%d) = %v", hr, !want)
		}
	}
	if !(Hours{}).Open(12) || !(Hours{From: 8, To: 8}).Open(3) {
		t.Error("an empty span should be open at every hour")
	}
	if (Hours{From: 8, To: 17}).Open(17) || !(Hours{From: 8, To: 17}).Open(8) {
		t.Error("a day span is [From, To)")
	}
}

func TestGameClock_DayAndHour(t *testing.T) {
	t0 := time.Unix(3600*7, 0)
	if GameDay(t0) != 7 || GameHour(t0) != 0 || GameHour(t0.Add(149*time.Second)) != 0 || GameHour(t0.Add(150*time.Second)) != 1 ||
		GameHour(t0.Add(3599*time.Second)) != 23 || !NextGameDay(t0.Add(time.Second)).Equal(time.Unix(3600*8, 0).UTC()) {
		t.Fatal("a game day is one real hour of 24 game hours")
	}
}

// What pacing records -- when each quest was done, who has been visited -- survives the save file (apps2/mud quest_persist.go
// round-trips the journal through JSON), and a journal saved before pacing loads with nothing waiting.
func TestPacing_SurvivesTheSaveFile(t *testing.T) {
	a := &Quest{ID: "a", RequireKills: map[string]int{"crab": 1}}
	b := &Quest{ID: "b", RequireKills: map[string]int{"crab": 1}, Requires: []string{"a"}, WaitDays: 1,
		Visits: []Visit{{NPC: "meat-hook"}}}
	bank := NewBank([]*Quest{a, b})
	now := time.Unix(3600*100+600, 0)
	j := NewJournal()
	_ = j.Accept(a)
	j.RecordKill("crab")
	if _, err := j.TurnInAt(bank, "a", nil, now); err != nil {
		t.Fatal(err)
	}
	if err := j.AcceptAt(b, Ctx{Level: 1, Now: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	j.RecordVisit("meat-hook")
	raw, _ := json.Marshal(j)
	got := NewJournal()
	if err := json.Unmarshal(raw, got); err != nil {
		t.Fatal(err)
	}
	if !got.CompletedAt["a"].Equal(now) || len(got.VisitsLeft("b")) != 0 || got.Active["b"].Visits[0] != "meat-hook" {
		t.Fatalf("pacing lost in the save file: %s", raw)
	}
	old := NewJournal()
	if err := json.Unmarshal([]byte(`{"Active":{},"Completed":{"a":true}}`), old); err != nil {
		t.Fatal(err)
	}
	if err := old.Gate(b, Ctx{Level: 1, Now: now}); err != nil {
		t.Fatalf("a quest done before pacing was recorded should count as done long ago: %v", err)
	}
}
