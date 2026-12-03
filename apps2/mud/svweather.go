package main

// svweather.go -- the weather GoblinFoxDragon owns, told to SURVIVAL (Hamr World).
//
// Founder 2026-12-03: "GoblinFoxDragon is the server it will own the weather events ... just to pass the data to
// the weather guy from the server". The MUD already owns two different, both real, weather sources:
//
//   the phase engine   server/weather/weather.go, Clear -> Overcast -> Rain -> Storm, one phase for the whole
//                      world, with gameplay modifiers and a real end time
//   the elemental sky  server/weather/zone.go ZoneSky, per zone and 20-minute slot, a pure function of the zone
//                      and the clock (FFXI's crafting weather: Heat Wave, Blizzards, Gloom)
//
// They are not one enum and this protocol does not force them into one: SVWEATHER carries the phase AND the
// zone's elemental sky as separate fields. The page hands both to Hamr World's atmosphere
// (PARENA stdlib/shankpit_survival/sv_sky.prn), which follows the phase for the light/rain/fog and uses the
// element only as the horizon's own lean.
//
//   server -> client   SVWEATHER <phase> <zone> <element> <power>
//                        phase   0 clear 1 overcast 2 rain 3 storm -- PARENA's sky_rules.prn vocabulary
//                        element 0 fire 1 earth 2 water 3 wind 4 ice 5 lightning 6 light 7 dark, -1 none
//                        power   0 none, 1 the single sky, 2 its strong variety
//
// Sent by svBroadcastMobs (once a second) when it differs from what this connection was last told, the same shape
// SVPEERS/SVROSTER use: a reconnecting page gets the weather with its first snapshot, a zone change re-sends (the
// element is per zone), and a phase change goes out on the next tick. It is also re-sent once a minute even when
// nothing changed, so a page that was still loading its wasm when the line first went out still gets it. The clock
// is NOT sent: both ends derive the minute of day from unix seconds by one formula (sv_sky.prn svk-clock), so it
// cannot drift.
// The page dispatches REFLUX_ACTION_WEATHER_CHANGED (102) inside the wasm when the phase it renders changes;
// the wire only carries the fact.

import (
	"fmt"
	"time"

	"dragonsnshit/server/weather"
)

// svWeatherHeartbeat: SVWEATHER is repeated at most this often when it has not changed (see the header).
const svWeatherHeartbeat = time.Minute

// svElementList is the wire's element numbering; it is server/weather's own AllElements order (Firesday first).
var svElementList = []weather.Element{
	weather.Fire, weather.Earth, weather.Water, weather.Wind,
	weather.Ice, weather.Lightning, weather.Light, weather.Dark,
}

// svWeatherCode maps the MUD's four-phase engine onto the sky vocabulary sky_rules.prn uses. The MUD has no fog
// phase: fog reaches Hamr World through the elemental sky (a Dust Storm, a Blizzard), which is why the two are
// separate fields rather than one enum.
func svWeatherCode(p weather.Phase) int {
	switch p {
	case weather.PhaseOvercast:
		return 1
	case weather.PhaseRain:
		return 2
	case weather.PhaseStorm:
		return 3
	}
	return 0
}

// svSkyCodes turns a zone's elemental sky into (element, power), -1 for a plain Clear.
func svSkyCodes(sky weather.Sky) (int, int) {
	if sky.Element == weather.None {
		return -1, 0
	}
	for i, e := range svElementList {
		if e == sky.Element {
			return i, sky.Power
		}
	}
	return -1, 0
}

// svWeatherLine is this connection's line. gw.mu held. A world with no engine yet (a test, the first tick)
// is Clear, which is what the engine itself starts as.
func svWeatherLine(p *player, now time.Time) string {
	phase := weather.PhaseClear
	if gw != nil && gw.weatherEngine != nil {
		phase = gw.weatherEngine.Phase()
	}
	el, power := svSkyCodes(skyAt(p.zoneID, now))
	return fmt.Sprintf("SVWEATHER %d %d %d %d", svWeatherCode(phase), p.zoneID, el, power)
}
