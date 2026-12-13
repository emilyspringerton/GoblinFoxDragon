package main

import (
	"bytes"
	"testing"
	"time"

	"dragonsnshit/server/mob"
	"dragonsnshit/server/nm"
	"dragonsnshit/server/quest"
)

// nmWorld is the whole real world (every zone's mobs, placeholders and NM definitions) with one
// level-10 warrior in it.
func nmWorld(t *testing.T, zoneID int) (*player, *bytes.Buffer) {
	t.Helper()
	p, _, buf := kitWorld(t, WAR, 10)
	full := initWorld()
	full.players = gw.players
	gw = full
	p.zoneID = zoneID
	p.questJournal = quest.NewJournal()
	return p, buf
}

func nmSpawnDef(t *testing.T, zoneID int, id string) *nm.NMSpawn {
	t.Helper()
	for _, s := range gw.nmSpawns[zoneID] {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no NM %s in zone %d", id, zoneID)
	return nil
}

// nmKill puts the NM up (if it is not) and kills it through the real kill path.
func nmKill(t *testing.T, p *player, zoneID int, id string, now time.Time) *mob.Mob {
	t.Helper()
	nmPop(zoneID, id, nmPlaceholderOf(zoneID, id))
	reg := gw.mobRegs[zoneID]
	m, ok := reg.Get(id)
	if !ok {
		t.Fatalf("%s did not pop", id)
	}
	m.HP, m.State, m.DiedAt = 0, mob.StateDead, now
	resolveKill(p, m, reg, now)
	return m
}

func inDeadQueue(id string) bool {
	for _, d := range gw.deadQueue {
		if d.m.ID == id {
			return true
		}
	}
	return false
}

func TestNM_NotInTheSixtySecondRespawnQueue(t *testing.T) {
	p, _ := nmWorld(t, 2)
	now := time.Now()
	nmKill(t, p, 2, "nm-bone-knight", now)
	if inDeadQueue("nm-bone-knight") {
		t.Fatal("a killed NM went into the 60-second corpse queue")
	}
	if !gw.nmSched.Pending("nm-bone-knight") {
		t.Fatal("the Bone Knight's 75-minute timer was not started")
	}
	// An ordinary mob still uses the queue.
	reg := gw.mobRegs[2]
	sk, _ := reg.Get("skeleton-caves-0")
	sk.HP, sk.State = 0, mob.StateDead
	resolveKill(p, sk, reg, now)
	if !inDeadQueue("skeleton-caves-0") {
		t.Fatal("an ordinary mob should still come back on the short timer")
	}
}

func TestNMRespawn_UsesRevive(t *testing.T) {
	p, _ := nmWorld(t, 2)
	now := time.Now()
	nmKill(t, p, 2, "nm-bone-knight", now)
	nmTick(now.Add(74 * time.Minute))
	if nmAlive(2, "nm-bone-knight") {
		t.Fatal("the Bone Knight came back before its 75 minutes")
	}
	nmTick(now.Add(75*time.Minute + time.Second))
	m, _ := gw.mobRegs[2].Get("nm-bone-knight")
	if !nmAlive(2, "nm-bone-knight") || m.HP != m.MaxHP {
		t.Fatalf("the Bone Knight is not back at full health after its timer: state=%v hp=%d/%d", m.State, m.HP, m.MaxHP)
	}
	if m.SceneID != 2 || m.Pos == (mob.Pos{}) || m.Pos != m.HomePos {
		t.Fatalf("revived in the wrong place: scene %d pos %+v home %+v", m.SceneID, m.Pos, m.HomePos)
	}
}

func TestNM_APlaceholderCannotPopAnNMStillOnItsTimer(t *testing.T) {
	p, _ := nmWorld(t, 2)
	now := time.Now()
	nmKill(t, p, 2, "nm-bone-knight", now)
	s := nmSpawnDef(t, 2, "nm-bone-knight")
	s.SpawnChance = 1
	s.OpenWindow(now, now.Add(time.Hour))
	nmTick(now.Add(time.Minute))
	if nmAlive(2, "nm-bone-knight") {
		t.Fatal("the placeholder's window popped an NM still on its respawn timer")
	}
}

func TestNM_ATimerlessNMComesBackThroughItsPlaceholder(t *testing.T) {
	p, buf := nmWorld(t, 0)
	now := time.Now()
	nmKill(t, p, 0, "nm-king-worm", now)
	if inDeadQueue("nm-king-worm") || gw.nmSched.Pending("nm-king-worm") {
		t.Fatal("the Worm King has no timer: it must wait for its placeholder, not a queue")
	}
	nmTick(now.Add(3 * time.Hour))
	if nmAlive(0, "nm-king-worm") {
		t.Fatal("the Worm King came back with no placeholder kill")
	}
	s := nmSpawnDef(t, 0, "nm-king-worm")
	s.SpawnChance = 1
	s.OnPlaceholderKilled(now)
	buf.Reset()
	nmTick(now.Add(s.WindowOpen + time.Second))
	if !nmAlive(0, "nm-king-worm") {
		t.Fatal("the placeholder's window did not bring the Worm King back")
	}
	p.w.Flush()
	if !bytes.Contains(buf.Bytes(), []byte("has appeared")) {
		t.Fatalf("no pop announcement: %q", buf.String())
	}
	// A second window while it is up neither doubles it nor announces it again.
	s.OnPlaceholderKilled(now)
	buf.Reset()
	nmTick(now.Add(s.WindowOpen + 2*time.Second))
	p.w.Flush()
	if bytes.Contains(buf.Bytes(), []byte("has appeared")) {
		t.Fatalf("announced an NM that was already up: %q", buf.String())
	}
}

func TestNM_TheWindowOnlyWolfOpensItsOwnWindow(t *testing.T) {
	p, _ := nmWorld(t, 1)
	now := time.Now()
	nmTick(now)
	if !nmAlive(1, "nm-ancient-wolf") {
		t.Fatal("the Ancient Wolf has no placeholder; it should be up once nothing holds it back")
	}
	m, _ := gw.mobRegs[1].Get("nm-ancient-wolf")
	if m.Pos != nmFixedAnchors["nm-ancient-wolf"] {
		t.Fatalf("the wolf stands at %+v, want its own spot %+v", m.Pos, nmFixedAnchors["nm-ancient-wolf"])
	}
	nmKill(t, p, 1, "nm-ancient-wolf", now)
	nmTick(now.Add(30 * time.Minute))
	if nmAlive(1, "nm-ancient-wolf") {
		t.Fatal("the wolf reopened its own window while on its 90-minute timer")
	}
	nmTick(now.Add(90*time.Minute + time.Second))
	if !nmAlive(1, "nm-ancient-wolf") {
		t.Fatal("the wolf is not back after 90 minutes")
	}
}

func TestNM_APoisonKillWithNobodyLeftStartsTheTimer(t *testing.T) {
	_, _ = nmWorld(t, 2)
	now := time.Now()
	nmPop(2, "nm-bone-knight", nmPlaceholderOf(2, "nm-bone-knight"))
	reg := gw.mobRegs[2]
	m, _ := reg.Get("nm-bone-knight")
	m.HP, m.State = 0, mob.StateDead
	resolveDotKill(2, reg, mob.Event{MobID: m.ID, Slot: "gone"}, now)
	if inDeadQueue(m.ID) || !gw.nmSched.Pending(m.ID) {
		t.Fatalf("queued=%v pending=%v, want the NM's own timer only", inDeadQueue(m.ID), gw.nmSched.Pending(m.ID))
	}
}
