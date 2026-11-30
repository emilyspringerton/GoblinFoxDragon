package main

import (
	"strings"
	"testing"
)

// slash_test.go: founder 2026-11-30 -- "/cast and other slash-prefixed MUD commands work exactly like the plain versions".

func TestSlash_ALeadingSlashIsTheSameCommand(t *testing.T) {
	p, out, _ := svWorld(t)
	handle(p, "/svroster on")
	p.w.Flush()
	if !strings.Contains(out.String(), "SVROSTER 0 worm-1,40,50,0,worm") {
		t.Fatalf("/svroster on did not run svroster: %q", out.String())
	}
}

func TestSlash_PartyChatKeepsItsSlash(t *testing.T) {
	p, out, _ := svWorld(t)
	handle(p, "/p hello")
	p.w.Flush()
	if !strings.Contains(out.String(), "You are not in a party.") {
		t.Fatalf("/p must stay party chat: %q", out.String())
	}
}
