package actor

import "sort"

// View is one read-only snapshot of the actors in a scene, in the shape a Hamr
// World client draws. It holds no AI, no clock and no state of its own: every
// field came from an authority's Facts, nothing survives between frames, and
// nothing in the view can change an actor. The client draws it; the server
// still owns every position, health, target and action.
type View struct {
	Zone   int     // the scene this view describes
	Actors []Facts // the actors in that scene, sorted by ID
}

// BuildView assembles a view over the facts that belong to one zone. Facts from
// another zone are left out (a client draws only its own scene), and the facts
// and their action lists are copied, so the view stays a snapshot even though
// each actor's owner keeps that state live.
func BuildView(zone int, facts []Facts) View {
	v := View{Zone: zone}
	for _, f := range facts {
		if f.Zone != zone {
			continue
		}
		c := f
		if f.Actions != nil {
			c.Actions = append([]Action(nil), f.Actions...)
		}
		v.Actors = append(v.Actors, c)
	}
	sort.SliceStable(v.Actors, func(i, j int) bool {
		return v.Actors[i].ID < v.Actors[j].ID
	})
	return v
}

// Actor returns the facts of one actor in the view.
func (v View) Actor(id ID) (Facts, bool) {
	for _, f := range v.Actors {
		if f.ID == id {
			return f, true
		}
	}
	return Facts{}, false
}
