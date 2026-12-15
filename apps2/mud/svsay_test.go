package main

import (
	"net/url"
	"strings"
	"testing"

	"dragonsnshit/server/quest"
)

// svSays is every SVSAY line in out, decoded: [npc, name, text, reply...] ("label=cmd").
func svSays(t *testing.T, out string) [][]string {
	t.Helper()
	var says [][]string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if i := strings.Index(line, "SVSAY "); i >= 0 {
			var f []string
			for _, raw := range strings.Fields(line[i+len("SVSAY "):]) {
				s, err := url.QueryUnescape(raw)
				if err != nil {
					t.Fatalf("SVSAY field %q is not query-escaped: %v", raw, err)
				}
				f = append(f, s)
			}
			if len(f) < 3 {
				t.Fatalf("short SVSAY line %q", line)
			}
			says = append(says, f)
		}
	}
	return says
}

func svReplyCmd(say []string, label string) (string, bool) {
	for _, r := range say[3:] {
		if l, cmd, ok := strings.Cut(r, "="); ok && strings.HasPrefix(l, label) {
			return cmd, true
		}
	}
	return "", false
}

// A SURVIVAL hero talks to Rust-Link through the dialogue box, FFXI style: the greeting with "Ask about" / "Goodbye", the quest told
// with "Take it on", the accept and the hand-in as Rust-Link's pages. A text-MUD connection gets none of it.
func TestSvSay_AQuestThroughTheDialogueBox(t *testing.T) {
	p, out := svZoneWorld(t)
	p.zoneID = zoneDocks
	p.questJournal = quest.NewJournal()
	p.charXP.Level = 20
	docksClock(t)
	finishPapers(t, p)

	cmdTalk(p, "rust-link")
	if says := svSays(t, svFlush(p, out)); len(says) != 0 {
		t.Fatalf("a text-MUD connection got SVSAY: %v", says)
	}

	p.svSync = true
	cmdTalk(p, "rust-link")
	text := svFlush(p, out)
	if !strings.Contains(text, "Rust-Link says:") {
		t.Fatal("the chat log lost the talk text")
	}
	says := svSays(t, text)
	if len(says) == 0 || says[0][0] != "rust-link" || says[0][1] != "Rust-Link" || says[0][2] != npcByID("rust-link").Greeting {
		t.Fatalf("the first page is not Rust-Link's greeting: %v", says)
	}
	last := says[len(says)-1]
	ask, ok := svReplyCmd(last, "Ask about: Cut It When")
	if !ok || ask != "svtalk rust-link docks-rust-link-shackle" {
		t.Fatalf("the last page offers no Ask about for the shackle: %v", last)
	}
	if bye, ok := svReplyCmd(last, "Goodbye"); !ok || bye != "" {
		t.Fatalf("no Goodbye that just closes the box: %v", last)
	}
	if _, ok := svReplyCmd(last, "Ask about: Light the Long Pier"); ok {
		t.Fatal("a locked quest is offered")
	}

	handle(p, ask)
	says = svSays(t, svFlush(p, out))
	if len(says) != 1 || !strings.HasPrefix(says[0][2], quest.DocksQuests[0].Desc) ||
		!strings.Contains(says[0][2], "Bring 3 Shell Fragments") || !strings.Contains(says[0][2], "Reward: 250 flow") {
		t.Fatalf("Ask about does not tell the quest: %v", says)
	}
	take, ok := svReplyCmd(says[0], "Take it on")
	if !ok || take != "quest-accept docks-rust-link-shackle" {
		t.Fatalf("no Take it on: %v", says[0])
	}

	handle(p, take)
	says = svSays(t, svFlush(p, out))
	if len(says) != 1 || says[0][1] != "Rust-Link" || !strings.HasPrefix(says[0][2], "Quest accepted: Cut It When You're Ready.") {
		t.Fatalf("taking it on is not Rust-Link's page: %v", says)
	}

	handle(p, "quest-turn-in docks-rust-link-shackle")
	says = svSays(t, svFlush(p, out))
	if len(says) != 1 || !strings.Contains(says[0][2], "Cannot turn in quest") || !strings.Contains(says[0][2], "bring 3 Shell Fragments") {
		t.Fatalf("handing in short says nothing useful: %v", says)
	}
	p.inventory["shell-fragment"] = 3
	cmdTalk(p, "rust-link")
	says = svSays(t, svFlush(p, out))
	hand, ok := svReplyCmd(says[len(says)-1], "Hand in: Cut It When")
	if !ok || hand != "quest-turn-in docks-rust-link-shackle" {
		t.Fatalf("with the fragments, no Hand in: %v", says)
	}
	handle(p, hand)
	says = svSays(t, svFlush(p, out))
	if len(says) != 1 || !strings.HasPrefix(says[0][2], "Quest complete: Cut It When You're Ready! +250 flow.") || !strings.Contains(says[0][2], "Convict") {
		t.Fatalf("the hand-in is not Rust-Link's thanks: %v", says)
	}
}

// What holds a quest back (FFXI pacing) is said in the box, and someone a quest sends the hero to speaks their line there.
func TestSvSay_PacingAndVisitsInTheBox(t *testing.T) {
	p, out := svZoneWorld(t)
	p.zoneID = zoneDocks
	p.questJournal = quest.NewJournal()
	p.charXP.Level = 2
	p.svSync = true
	docksClock(t)
	finishPapers(t, p)
	svFlush(p, out)

	cmdTalk(p, "rust-link")
	says := svSays(t, svFlush(p, out))
	found := false
	for _, s := range says {
		if strings.Contains(s[2], "Cut It When You're Ready: not yet. Come back at level 3.") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the level gate is not said: %v", says)
	}

	handle(p, "quest-accept ship-skiff-hull")
	svFlush(p, out)
	cmdTalk(p, "meat-hook")
	says = svSays(t, svFlush(p, out))
	if len(says) < 2 || !strings.Contains(says[1][2], "chalks your name on the slip") || !strings.Contains(says[1][2], "go back to Shipwright Garrow") {
		t.Fatalf("Meat-Hook's visit line is not in the box: %v", says)
	}
}
