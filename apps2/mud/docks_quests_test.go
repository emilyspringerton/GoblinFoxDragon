package main

// docks_quests_test.go: the Untouchables' chain at Handington Docks, played through the NPC actors (talk, quest_accept,
// quest_turn_in) the way Hamr World, SHANKPIT or a league bot would, with the quest journal as the only authority.

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/actor"
	"dragonsnshit/server/gameclock"
	"dragonsnshit/server/quest"
)

// atGameHour is a game time on some game day at hour hr (a game hour is 150 real seconds of the one-hour game day).
func atGameHour(day int64, hr int) time.Time { return time.Unix(day*3600+int64(hr)*150, 0).UTC() }

// docksClock pins the game clock at 20:00 game time (night: every giver deals) and returns it to move.
func docksClock(t *testing.T) *gameclock.Manual {
	t.Helper()
	c := gameclock.NewManual(atGameHour(500000, 20))
	t.Cleanup(gameclock.Set(c))
	return c
}

// docksWorld is the live world with p standing on the docks, a fresh quest journal, an empty bag, a hero of level 20 (past
// every level gate) and the game clock at night.
func docksWorld(t *testing.T) *player {
	t.Helper()
	p, _ := svZoneWorld(t)
	p.zoneID = zoneDocks
	p.questJournal = quest.NewJournal()
	p.charXP.Level = 20
	docksClock(t)
	return p
}

func npcReq(p *player, npc string, a actor.Action, questID string) actor.Request {
	return actor.Request{Actor: actor.NPCID(npc), By: p.ActorID(), Action: a, Quest: questID}
}

func offerStatus(t *testing.T, r actor.Result, questID string) string {
	t.Helper()
	for _, o := range r.Quests {
		if o.ID == questID {
			return o.Status
		}
	}
	t.Fatalf("%s is not among the offers %+v", questID, r.Quests)
	return ""
}

// finishPapers registers p in Ysolde's ledger through her actor.
func finishPapers(t *testing.T, p *player) {
	t.Helper()
	now := time.Now()
	if r := applyActor(p, npcReq(p, "harbourmaster-ysolde", actor.ActionQuestAccept, "ship-harbour-papers"), now); !r.Accepted {
		t.Fatalf("accept Harbour Papers = %+v", r)
	}
	for i := 0; i < 6; i++ {
		p.questJournal.RecordKill("harbour-crab")
	}
	if r := applyActor(p, npcReq(p, "harbourmaster-ysolde", actor.ActionQuestTurnIn, "ship-harbour-papers"), now); !r.Accepted {
		t.Fatalf("turn in Harbour Papers = %+v", r)
	}
}

func TestDocksQuests_TheChainThroughTheNPCActors(t *testing.T) {
	p := docksWorld(t)
	now := time.Now()

	// Before Ysolde's ledger, Rust-Link talks but the shackle quest is locked, and taking it is refused untouched.
	talk := applyActor(p, npcReq(p, "rust-link", actor.ActionTalk, ""), now)
	if !talk.Accepted || talk.Said != npcByID("rust-link").Greeting {
		t.Fatalf("talk to Rust-Link = %+v", talk)
	}
	if got := offerStatus(t, talk, "docks-rust-link-shackle"); got != "locked" {
		t.Fatalf("shackle before papers = %s, want locked", got)
	}
	if got := offerStatus(t, talk, "docks-rust-link-beacon"); got != "locked" {
		t.Fatalf("beacon = %s, want locked", got)
	}
	if r := applyActor(p, npcReq(p, "rust-link", actor.ActionQuestAccept, "docks-rust-link-shackle"), now); r.Reason != actor.ReasonQuestLocked {
		t.Fatalf("accept shackle before papers = %+v, want quest_locked", r)
	}
	if len(p.questJournal.Active) != 0 {
		t.Fatalf("a refused accept changed the journal: %v", p.questJournal.Active)
	}

	finishPapers(t, p)
	flow := p.flow

	// The shackle opens; handing it in early is refused, with the shell fragments it's ready.
	if r := applyActor(p, npcReq(p, "rust-link", actor.ActionQuestAccept, "docks-rust-link-shackle"), now); !r.Accepted ||
		offerStatus(t, r, "docks-rust-link-shackle") != "active" {
		t.Fatalf("accept shackle = %+v", r)
	}
	if r := applyActor(p, npcReq(p, "rust-link", actor.ActionQuestAccept, "docks-rust-link-shackle"), now); r.Reason != actor.ReasonQuestActive {
		t.Fatalf("accept shackle twice = %+v, want quest_active", r)
	}
	if r := applyActor(p, npcReq(p, "rust-link", actor.ActionQuestTurnIn, "docks-rust-link-shackle"), now); r.Reason != actor.ReasonQuestIncomplete {
		t.Fatalf("turn in with no fragments = %+v, want quest_incomplete", r)
	}
	p.inventory["shell-fragment"] = 4
	if got := offerStatus(t, applyActor(p, npcReq(p, "rust-link", actor.ActionTalk, ""), now), "docks-rust-link-shackle"); got != "ready" {
		t.Fatalf("shackle with the fragments = %s, want ready", got)
	}
	if r := applyActor(p, npcReq(p, "rust-link", actor.ActionQuestTurnIn, "docks-rust-link-shackle"), now); !r.Accepted {
		t.Fatalf("turn in shackle = %+v", r)
	}
	if p.inventory["shell-fragment"] != 1 || p.inventory["convict-jumpsuit"] != 1 || p.flow != flow+250 {
		t.Fatalf("shackle hand-in: bag %v, flow %d (was %d)", p.inventory, p.flow, flow)
	}
	if r := applyActor(p, npcReq(p, "rust-link", actor.ActionQuestTurnIn, "docks-rust-link-shackle"), now); r.Reason != actor.ReasonQuestNotActive {
		t.Fatalf("turn in shackle again = %+v, want quest_not_active", r)
	}
	if r := applyActor(p, npcReq(p, "rust-link", actor.ActionQuestAccept, "docks-rust-link-shackle"), now); r.Reason != actor.ReasonQuestDone {
		t.Fatalf("accept shackle again = %+v, want quest_done", r)
	}

	// Splinter and Brine-Gargler open now; Prop-Wash waits for a skiff, and the beacon for all three.
	for npc, id := range map[string]string{"splinter": "docks-splinter-tide-line", "brine-gargler": "docks-brine-gargler-hulk"} {
		if got := offerStatus(t, applyActor(p, npcReq(p, npc, actor.ActionTalk, ""), now), id); got != "available" {
			t.Fatalf("%s after the shackle = %s, want available", id, got)
		}
	}
	if got := offerStatus(t, applyActor(p, npcReq(p, "prop-wash", actor.ActionTalk, ""), now), "docks-prop-wash-turn"); got != "locked" {
		t.Fatalf("Prop-Wash without a skiff = %s, want locked", got)
	}
	if got := offerStatus(t, applyActor(p, npcReq(p, "rust-link", actor.ActionTalk, ""), now), "docks-rust-link-beacon"); got != "locked" {
		t.Fatalf("beacon with the crew not together = %s, want locked", got)
	}
}

// Quest requests are only for the addressed NPC's own quests, from its zone, by the caller itself, and nothing changes on a
// refusal.
func TestDocksQuests_RefusalsChangeNothing(t *testing.T) {
	p := docksWorld(t)
	now := time.Now()
	cases := []struct {
		name string
		req  actor.Request
		want actor.Reason
	}{
		{"another giver's quest", npcReq(p, "rust-link", actor.ActionQuestAccept, "ship-harbour-papers"), actor.ReasonUnknownQuest},
		{"no such quest", npcReq(p, "harbourmaster-ysolde", actor.ActionQuestAccept, "no-such-quest"), actor.ReasonUnknownQuest},
		{"a quest for an NPC with none", npcReq(p, "cupcake", actor.ActionQuestAccept, "ship-harbour-papers"), actor.ReasonUnknownQuest},
		{"someone else's request", actor.Request{Actor: actor.NPCID("harbourmaster-ysolde"), By: "player:other",
			Action: actor.ActionQuestAccept, Quest: "ship-harbour-papers"}, actor.ReasonWrongActor},
		{"attack an NPC", npcReq(p, "rust-link", actor.ActionAttack, ""), actor.ReasonUnsupported},
	}
	for _, c := range cases {
		if r := applyActor(p, c.req, now); r.Accepted || r.Reason != c.want {
			t.Errorf("%s = %+v, want %s", c.name, r, c.want)
		}
	}
	p.zoneID = 0
	if r := applyActor(p, npcReq(p, "harbourmaster-ysolde", actor.ActionQuestAccept, "ship-harbour-papers"), now); r.Reason != actor.ReasonUnknownActor {
		t.Errorf("Ysolde from the Meadow = %+v, want unknown_actor", r)
	}
	if len(p.questJournal.Active) != 0 || len(p.questJournal.Completed) != 0 {
		t.Fatalf("refusals changed the journal: %+v", p.questJournal)
	}
}

// The text commands and the actor path are one implementation: the chain's order holds for quest-accept too, and the giver's
// talk shows a locked step with what it waits on.
func TestDocksQuests_TextCommandsKeepTheSameOrder(t *testing.T) {
	p, out := svZoneWorld(t)
	p.zoneID = zoneDocks
	p.questJournal = quest.NewJournal()
	p.charXP.Level = 20
	docksClock(t)

	cmdQuestAccept(p, "ship-skiff-hull")
	if _, ok := p.questJournal.Active["ship-skiff-hull"]; ok {
		t.Fatal("quest-accept took the hull before Harbour Papers")
	}
	cmdTalk(p, "rust-link")
	p.w.Flush()
	text := out.String()
	if !strings.Contains(text, "an earlier quest in the chain is not done (first finish: Harbour Papers)") {
		t.Errorf("quest-accept on a locked step does not say what it waits on:\n%s", text)
	}
	if !strings.Contains(text, "[locked] Cut It When You're Ready — first finish: Harbour Papers") {
		t.Errorf("Rust-Link's talk does not show the locked step:\n%s", text)
	}

	cmdQuestAccept(p, "ship-harbour-papers") // the text path takes it, and the actor path sees it
	r := applyActor(p, npcReq(p, "harbourmaster-ysolde", actor.ActionTalk, ""), time.Now())
	if got := offerStatus(t, r, "ship-harbour-papers"); got != "active" {
		t.Fatalf("papers taken by command, seen through the actor = %s", got)
	}
}

// A quest giver says so in the view everyone reads; an NPC with no quests only observes and talks.
func TestDocksQuests_GiversAdvertiseQuestActions(t *testing.T) {
	p := docksWorld(t)
	v := p.ActorView(time.Now())
	for _, id := range []string{"rust-link", "prop-wash", "splinter", "brine-gargler", "harbourmaster-ysolde", "shipwright-garrow"} {
		f, ok := v.Actor(actor.NPCID(id))
		if !ok || !hasAction(f.Actions, actor.ActionTalk) || !hasAction(f.Actions, actor.ActionQuestAccept) ||
			!hasAction(f.Actions, actor.ActionQuestTurnIn) {
			t.Errorf("%s facts = %+v, want talk and the quest actions", id, f)
		}
	}
	f, _ := v.Actor(actor.NPCID("cupcake"))
	if len(f.Actions) != 2 || f.Actions[0] != actor.ActionObserve || f.Actions[1] != actor.ActionTalk {
		t.Errorf("Cupcake facts = %+v, want observe and talk only", f)
	}
	back, err := actor.DecodeView(actor.EncodeView(v))
	if err != nil {
		t.Fatal(err)
	}
	if g, _ := back.Actor(actor.NPCID("rust-link")); !hasAction(g.Actions, actor.ActionQuestTurnIn) {
		t.Fatalf("the wire lost Rust-Link's quest actions: %+v", g)
	}
}

// Everything the Untouchables ask for is had at the docks: harbour crabs to fight, and what they drop, worked at the bench.
func TestDocksQuests_DoableAtTheDocks(t *testing.T) {
	var drops []struct {
		Kind  string `json:"kind"`
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	raw, err := os.ReadFile("../../data/mob_drops.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &drops); err != nil {
		t.Fatal(err)
	}
	crabDrops := map[string]bool{}
	for _, d := range drops {
		if d.Kind == "harbour-crab" {
			for _, it := range d.Items {
				crabDrops[it.ID] = true
			}
		}
	}
	var recipes []struct {
		ID          string         `json:"id"`
		Ingredients map[string]int `json:"ingredients"`
	}
	if raw, err = os.ReadFile("../../data/recipes.json"); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &recipes); err != nil {
		t.Fatal(err)
	}
	fromCrabs := func(item string) bool {
		if crabDrops[item] {
			return true
		}
		for _, r := range recipes {
			if r.ID != item {
				continue
			}
			for in := range r.Ingredients {
				if !crabDrops[in] {
					return false
				}
			}
			return true
		}
		return false
	}
	for _, q := range quest.DocksQuests {
		if n := npcByID(q.GiverNPCID); n == nil || n.ZoneID != zoneDocks {
			t.Errorf("%s: giver %q is not on the docks", q.ID, q.GiverNPCID)
		}
		for kind := range q.RequireKills {
			if kind != "harbour-crab" {
				t.Errorf("%s asks for %q, which is not the docks' mob", q.ID, kind)
			}
		}
		for item := range q.RequireItems {
			if !fromCrabs(item) {
				t.Errorf("%s asks for %q, which neither a harbour crab drops nor a recipe makes from what one drops", q.ID, item)
			}
		}
	}
}

// A league bot on the docks takes the first quest it can from the NPC actors, hands it in when it's met, and stops taking
// more at leagueBotQuestMax.
func TestLeagueBots_TakeAndHandInDocksQuests(t *testing.T) {
	p := docksWorld(t)
	bot := spawnPlayerActor(t, p, "headless:moss", "MossBot", zoneDocks)
	bot.questJournal = quest.NewJournal()
	bot.charXP.Level = 20
	now := time.Now()

	if got := leagueBotQuests(bot, now); got != "accept ship-harbour-papers" {
		t.Fatalf("a new bot on the docks did %q, want to take Harbour Papers (the only open quest)", got)
	}
	if got := leagueBotQuests(bot, now); got != "" {
		t.Fatalf("with every open quest taken or locked the bot did %q", got)
	}
	for i := 0; i < 6; i++ {
		bot.questJournal.RecordKill("harbour-crab")
	}
	if got := leagueBotQuests(bot, now); got != "turn in ship-harbour-papers" {
		t.Fatalf("with the crabs cleared the bot did %q, want to hand in Harbour Papers", got)
	}
	if got := leagueBotQuests(bot, now); got != "accept ship-skiff-hull" && got != "accept docks-rust-link-shackle" {
		t.Fatalf("after the papers the bot did %q, want a step the papers opened", got)
	}
	_ = leagueBotQuests(bot, now) // takes the other one
	if len(bot.questJournal.Active) != leagueBotQuestMax {
		t.Fatalf("bot holds %d quests, want %d", len(bot.questJournal.Active), leagueBotQuestMax)
	}
	if got := leagueBotQuests(bot, now); got != "" {
		t.Fatalf("a bot at its limit did %q", got)
	}
}

// ---- FFXI pacing (server/quest/pacing.go) ----

// A giver won't hand a quest to a hero below its level, and says at which level to come back.
func TestQuestPacing_LevelGate(t *testing.T) {
	p := docksWorld(t)
	finishPapers(t, p)
	p.charXP.Level = 2
	now := gameclock.Now()
	talk := applyActor(p, npcReq(p, "rust-link", actor.ActionTalk, ""), now)
	for _, o := range talk.Quests {
		if o.ID == "docks-rust-link-shackle" && (o.Status != "level" || o.Note != "come back at level 3") {
			t.Fatalf("the shackle at level 2 = %+v, want level / come back at level 3", o)
		}
	}
	if r := applyActor(p, npcReq(p, "rust-link", actor.ActionQuestAccept, "docks-rust-link-shackle"), now); r.Reason != actor.ReasonQuestLevel {
		t.Fatalf("accept at level 2 = %+v, want quest_level", r)
	}
	if len(p.questJournal.Active) != 0 {
		t.Fatal("a refused accept took the quest")
	}
	p.charXP.Level = 3
	if r := applyActor(p, npcReq(p, "rust-link", actor.ActionQuestAccept, "docks-rust-link-shackle"), now); !r.Accepted {
		t.Fatalf("accept at level 3 = %+v", r)
	}
}

// A quest that sends the hero to someone can't be handed in until the hero has talked to them; the talk shows the visit's
// line and counts it, through the actor path or the talk command alike.
func TestQuestPacing_GoTalkToSomeone(t *testing.T) {
	p, out := svZoneWorld(t)
	p.zoneID = zoneDocks
	p.questJournal = quest.NewJournal()
	p.charXP.Level = 20
	docksClock(t)
	finishPapers(t, p)
	now := gameclock.Now()
	if r := applyActor(p, npcReq(p, "shipwright-garrow", actor.ActionQuestAccept, "ship-skiff-hull"), now); !r.Accepted {
		t.Fatalf("accept the hull = %+v", r)
	}
	p.inventory["driftwood-planks"], p.inventory["pitch"] = 8, 2
	r := applyActor(p, npcReq(p, "shipwright-garrow", actor.ActionQuestTurnIn, "ship-skiff-hull"), now)
	if r.Reason != actor.ReasonQuestIncomplete {
		t.Fatalf("hand in the hull before seeing Meat-Hook = %+v, want quest_incomplete", r)
	}
	talk := applyActor(p, npcReq(p, "shipwright-garrow", actor.ActionTalk, ""), now)
	for _, o := range talk.Quests {
		if o.ID == "ship-skiff-hull" && (o.Status != "active" || o.Note != "talk to Meat-Hook") {
			t.Fatalf("the hull before the visit = %+v, want active / talk to Meat-Hook", o)
		}
	}
	cmdTalk(p, "meat-hook") // the text command counts the visit too
	p.w.Flush()
	if !strings.Contains(out.String(), "chalks your name on the slip") || !strings.Contains(out.String(), "go back to Shipwright Garrow") {
		t.Fatalf("Meat-Hook's visit line is missing:\n%s", out.String())
	}
	if r := applyActor(p, npcReq(p, "shipwright-garrow", actor.ActionQuestTurnIn, "ship-skiff-hull"), now); !r.Accepted {
		t.Fatalf("hand in the hull after the visit = %+v", r)
	}
}

// "Come back tomorrow": the rigging opens only once the game day has turned after the hull was done.
func TestQuestPacing_ComeBackTomorrow(t *testing.T) {
	p := docksWorld(t)
	clock := docksClock(t) // 20:00
	finishPapers(t, p)
	applyActor(p, npcReq(p, "shipwright-garrow", actor.ActionQuestAccept, "ship-skiff-hull"), clock.Now())
	p.inventory["driftwood-planks"], p.inventory["pitch"] = 8, 2
	questVisit(p, "meat-hook")
	if r := applyActor(p, npcReq(p, "shipwright-garrow", actor.ActionQuestTurnIn, "ship-skiff-hull"), clock.Now()); !r.Accepted {
		t.Fatalf("hand in the hull = %+v", r)
	}
	talk := applyActor(p, npcReq(p, "shipwright-garrow", actor.ActionTalk, ""), clock.Now())
	for _, o := range talk.Quests {
		if o.ID == "ship-skiff-rigging" && (o.Status != "waiting" || !strings.HasPrefix(o.Note, "come back after the day turns")) {
			t.Fatalf("the rigging the same day = %+v, want waiting", o)
		}
	}
	if r := applyActor(p, npcReq(p, "shipwright-garrow", actor.ActionQuestAccept, "ship-skiff-rigging"), clock.Now()); r.Reason != actor.ReasonQuestWait {
		t.Fatalf("accept the rigging the same day = %+v, want quest_wait", r)
	}
	clock.Advance(9 * time.Minute) // 23:36, still the same game day
	if r := applyActor(p, npcReq(p, "shipwright-garrow", actor.ActionQuestAccept, "ship-skiff-rigging"), clock.Now()); r.Reason != actor.ReasonQuestWait {
		t.Fatalf("accept the rigging at 23:36 = %+v, want quest_wait", r)
	}
	clock.Advance(2 * time.Minute) // past midnight: the day has turned
	if r := applyActor(p, npcReq(p, "shipwright-garrow", actor.ActionQuestAccept, "ship-skiff-rigging"), clock.Now()); !r.Accepted {
		t.Fatalf("accept the rigging the next day = %+v", r)
	}
}

// Splinter keeps the night watch: the quest is only taken and handed in between 18:00 and 6:00 game time.
func TestQuestPacing_OnlyAtNight(t *testing.T) {
	p := docksWorld(t)
	clock := docksClock(t)
	finishPapers(t, p)
	p.questJournal.Completed["docks-rust-link-shackle"] = true
	clock.SetTime(atGameHour(500001, 10)) // 10:00, daytime
	if r := applyActor(p, npcReq(p, "splinter", actor.ActionQuestAccept, "docks-splinter-tide-line"), clock.Now()); r.Reason != actor.ReasonQuestClosed {
		t.Fatalf("Splinter at 10:00 = %+v, want quest_closed", r)
	}
	clock.SetTime(atGameHour(500001, 2)) // 02:00, the small hours
	if r := applyActor(p, npcReq(p, "splinter", actor.ActionQuestAccept, "docks-splinter-tide-line"), clock.Now()); !r.Accepted {
		t.Fatalf("Splinter at 02:00 = %+v", r)
	}
	for i := 0; i < 8; i++ {
		p.questJournal.RecordKill("harbour-crab")
	}
	clock.SetTime(atGameHour(500001, 12))
	if r := applyActor(p, npcReq(p, "splinter", actor.ActionQuestTurnIn, "docks-splinter-tide-line"), clock.Now()); r.Reason != actor.ReasonQuestClosed {
		t.Fatalf("hand in to Splinter at noon = %+v, want quest_closed", r)
	}
	if _, still := p.questJournal.Active["docks-splinter-tide-line"]; !still {
		t.Fatal("a refused hand-in finished the quest")
	}
	clock.SetTime(atGameHour(500001, 19))
	if r := applyActor(p, npcReq(p, "splinter", actor.ActionQuestTurnIn, "docks-splinter-tide-line"), clock.Now()); !r.Accepted {
		t.Fatalf("hand in to Splinter at 19:00 = %+v", r)
	}
}

// A level-1 league bot on the docks takes Harbour Papers, but not a step above its level, and comes back for it later.
func TestLeagueBots_RespectQuestPacing(t *testing.T) {
	p := docksWorld(t)
	bot := spawnPlayerActor(t, p, "headless:moss", "MossBot", zoneDocks)
	bot.questJournal = quest.NewJournal()
	bot.charXP.Level = 1
	now := gameclock.Now()
	if got := leagueBotQuests(bot, now); got != "accept ship-harbour-papers" {
		t.Fatalf("level-1 bot did %q", got)
	}
	for i := 0; i < 6; i++ {
		bot.questJournal.RecordKill("harbour-crab")
	}
	_ = leagueBotQuests(bot, now) // hands the papers in
	if got := leagueBotQuests(bot, now); got != "accept ship-skiff-hull" {
		t.Fatalf("after the papers the level-1 bot did %q, want the hull (the shackle is level 3)", got)
	}
	if got := leagueBotQuests(bot, now); got != "" {
		t.Fatalf("a level-1 bot took %q", got)
	}
	bot.charXP.Level = 3
	if got := leagueBotQuests(bot, now); got != "accept docks-rust-link-shackle" {
		t.Fatalf("at level 3 the bot did %q, want the shackle", got)
	}
}
