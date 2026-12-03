package main

import (
	"strings"
	"testing"
	"time"

	"dragonsnshit/server/weather"
)

// svweather_test.go: GoblinFoxDragon owns the weather; Hamr World is told (svweather.go).

func TestSVWeatherCodes_MatchSkyRulesVocabulary(t *testing.T) {
	for _, c := range []struct {
		phase weather.Phase
		want  int
	}{
		{weather.PhaseNone, 0}, // the engine's state before its first tick is a clear sky, not a missing one
		{weather.PhaseClear, 0},
		{weather.PhaseOvercast, 1},
		{weather.PhaseRain, 2},
		{weather.PhaseStorm, 3},
	} {
		if got := svWeatherCode(c.phase); got != c.want {
			t.Errorf("svWeatherCode(%q) = %d, want %d (PARENA stdlib/shankpit/sky_rules.prn)", c.phase, got, c.want)
		}
	}
}

func TestSVSkyCodes_TheZonesElementalSky(t *testing.T) {
	if el, power := svSkyCodes(weather.Sky{Name: "Clear"}); el != -1 || power != 0 {
		t.Fatalf("a Clear sky carries no element: got %d/%d", el, power)
	}
	// server/weather/zone.go: skies[Ice] = {"Snow", "Blizzards"}; the strong variety is power 2
	if el, power := svSkyCodes(weather.Sky{Name: "Blizzards", Element: weather.Ice, Power: 2}); el != 4 || power != 2 {
		t.Fatalf("Blizzards: got element %d power %d, want 4/2 (0 fire .. 7 dark)", el, power)
	}
}

func TestSVWeather_TheServerSendsItsPhaseAndTheZonesSkyOnce(t *testing.T) {
	p, out, _ := svWorld(t)
	p.svSync = true
	gw.weatherEngine = weather.New()
	gw.weatherEngine.ForcePhase(weather.PhaseStorm, time.Now())

	svBroadcastMobs()
	got := out.String()
	if !strings.Contains(got, "SVWEATHER 3 0 ") {
		t.Fatalf("a storm must reach Hamr World: %q", got)
	}
	// the element/power fields are the zone's own sky, -1 for none (zone 0 is the Meadow)
	line := svWeatherLine(p, time.Now())
	fields := strings.Fields(line)
	if len(fields) != 5 {
		t.Fatalf("SVWEATHER is <phase> <zone> <element> <power>: %q", line)
	}
	if fields[3] != "-1" && fields[3] != "0" && fields[3] != "1" && fields[3] != "2" && fields[3] != "3" &&
		fields[3] != "4" && fields[3] != "5" && fields[3] != "6" && fields[3] != "7" {
		t.Fatalf("element out of range: %q", line)
	}

	// unchanged: not resent every tick
	out.Reset()
	svBroadcastMobs()
	if strings.Contains(out.String(), "SVWEATHER") {
		t.Fatalf("an unchanged weather is resent: %q", out.String())
	}

	// a real change goes out on the next tick
	gw.weatherEngine.ForcePhase(weather.PhaseRain, time.Now())
	out.Reset()
	svBroadcastMobs()
	if !strings.Contains(out.String(), "SVWEATHER 2 0 ") {
		t.Fatalf("the change must go out at once: %q", out.String())
	}
}

func TestSVWeather_AWorldWithNoEngineIsClear(t *testing.T) {
	p, _, _ := svWorld(t)
	if line := svWeatherLine(p, time.Now()); !strings.HasPrefix(line, "SVWEATHER 0 ") {
		t.Fatalf("no engine yet is a clear sky: %q", line)
	}
}

func TestSVWeather_TextPlayersNeverSeeTheStream(t *testing.T) {
	_, out, _ := svWorld(t) // not a SURVIVAL connection
	svBroadcastMobs()
	if strings.Contains(out.String(), "SVWEATHER") {
		t.Fatalf("a telnet player got the weather wire: %q", out.String())
	}
}
