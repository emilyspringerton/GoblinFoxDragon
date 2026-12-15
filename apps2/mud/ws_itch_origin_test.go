package main

import "testing"

// WOTAN's GFD clients published on itch.io connect from itch's iframe origins (2026-12-15).
func TestWsOriginAllowed_ItchIO(t *testing.T) {
	t.Setenv("GFD_WS_ORIGINS", "")
	t.Setenv("GFD_WS_ITCH", "")
	for _, o := range []string{"https://wotan.okemily.com", "https://html-classic.itch.zone", "https://html.itch.zone"} {
		if !wsOriginAllowed(o) {
			t.Errorf("%s refused by default", o)
		}
	}
	for _, o := range []string{"https://evil.example", "https://itch.zone", "http://html-classic.itch.zone"} {
		if wsOriginAllowed(o) {
			t.Errorf("%s allowed", o)
		}
	}
	t.Setenv("GFD_WS_ITCH", "off")
	if wsOriginAllowed("https://html-classic.itch.zone") || !wsOriginAllowed("https://wotan.okemily.com") {
		t.Error("GFD_WS_ITCH=off should drop only the itch origins")
	}
	t.Setenv("GFD_WS_ITCH", "")
	t.Setenv("GFD_WS_ORIGINS", "http://localhost:1234")
	if !wsOriginAllowed("http://localhost:1234") || !wsOriginAllowed("https://html.itch.zone") || wsOriginAllowed("https://wotan.okemily.com") {
		t.Error("GFD_WS_ORIGINS should replace the WOTAN default and keep the itch origins")
	}
}
