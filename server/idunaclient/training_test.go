package idunaclient

import (
	"errors"
	"testing"
)

func TestTrainingClientMintsFreshCharactersAndKeepsProgress(t *testing.T) {
	c := NewTraining()
	if !c.IsTraining() || New().IsTraining() {
		t.Fatalf("IsTraining wrong")
	}
	ch, err := c.GetCharacter("bot-1")
	if err != nil {
		t.Fatal(err)
	}
	if ch.Level != 1 || ch.SceneID != 1 || ch.JobMain != "" || ch.GoldBalance != 0 {
		t.Fatalf("fresh character = %+v, want level 1, scene 1, no job, no gold", ch)
	}
	if err := c.UpdateCharacterLevel("bot-1", 4, 120); err != nil {
		t.Fatal(err)
	}
	if err := c.UpdateJob("bot-1", "BLM", "WHM"); err != nil {
		t.Fatal(err)
	}
	if err := c.UpdatePosition("bot-1", 3, 1, 2, 3); err != nil {
		t.Fatal(err)
	}
	if err := c.CreditGold("bot-1", 50); err != nil {
		t.Fatal(err)
	}
	if err := c.DeductGold("bot-1", 80); !errors.Is(err, ErrInsufficientGold) {
		t.Fatalf("overdraw err = %v", err)
	}
	if err := c.DeductGold("bot-1", 20); err != nil {
		t.Fatal(err)
	}
	if err := c.SetInventory("bot-1", map[string]int{"copper-ore": 3}); err != nil {
		t.Fatal(err)
	}
	ch, _ = c.GetCharacter("bot-1")
	if ch.Level != 4 || ch.CurrentXP != 120 || ch.JobMain != "BLM" || ch.JobSub != "WHM" || ch.SceneID != 3 || ch.PosZ != 3 || ch.GoldBalance != 30 {
		t.Fatalf("progress lost: %+v", ch)
	}
	inv, err := c.GetInventory("bot-1")
	if err != nil || inv["copper-ore"] != 3 {
		t.Fatalf("inventory = %v, %v", inv, err)
	}
	if other, _ := c.GetCharacter("bot-2"); other.Level != 1 {
		t.Fatalf("bots share state: %+v", other)
	}
	// Anything else is best-effort: reads miss, writes are dropped, nothing errors at the transport.
	if _, err := c.GetCharacterByName("bot-1"); err == nil {
		t.Fatalf("by-name lookup should miss in training")
	}
	if err := c.PostChatMessage("shankpit", "bot-1", "hi"); err != nil {
		t.Fatalf("chat post should be dropped quietly: %v", err)
	}
}
