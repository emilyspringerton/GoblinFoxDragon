package actor

// This file gives View a wire form, so a Hamr World client can receive one
// zone's snapshot without importing the server's game packages. The encoding is
// deliberately plain text, like the rest of the server's SV* lines:
//
//	<zone> <entry>;<entry>;...
//
// Each entry has twelve comma-separated fields:
//
//	id,kind,name,mobkind,x,y,z,hp,maxhp,state,target,actions
//
// actions is '+'-joined, and an empty list is an empty field. Every string
// field is percent-escaped (net/url's query escaping), so a label containing a
// comma, semicolon or plus cannot change the shape of the line. Numbers are
// printed at full precision, so a decode returns exactly the value that was
// encoded.
//
// The wire form carries no zone per actor: every actor in a View is in
// v.Zone by construction, and DecodeView restores that field. It also carries
// nothing that is not in Facts: no AI state, no clock, no hidden handle.

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// wireFields is the number of comma-separated fields in one entry.
const wireFields = 12

// EncodeView encodes a whole view as "<zone> <entries>". A view with no actors
// is "<zone> ".
func EncodeView(v View) string {
	parts := make([]string, 0, len(v.Actors))
	for _, f := range v.Actors {
		parts = append(parts, EncodeFacts(f))
	}
	return strconv.Itoa(v.Zone) + " " + strings.Join(parts, ";")
}

// DecodeView decodes EncodeView's output. Every decoded fact is in the view's
// zone, because the wire form does not repeat it per actor.
func DecodeView(s string) (View, error) {
	sp := strings.IndexByte(s, ' ')
	if sp < 0 {
		return View{}, fmt.Errorf("actor view: missing zone")
	}
	zone, err := strconv.Atoi(s[:sp])
	if err != nil {
		return View{}, fmt.Errorf("actor view: zone %q: %w", s[:sp], err)
	}
	v := View{Zone: zone}
	entries := strings.TrimSpace(s[sp+1:])
	if entries == "" {
		return v, nil
	}
	for _, entry := range strings.Split(entries, ";") {
		f, err := DecodeFacts(zone, entry)
		if err != nil {
			return View{}, err
		}
		v.Actors = append(v.Actors, f)
	}
	return v, nil
}

// EncodeFacts encodes one actor's facts as a single entry.
func EncodeFacts(f Facts) string {
	fields := []string{
		wireString(string(f.ID)),
		wireString(string(f.Kind)),
		wireString(f.Name),
		wireString(f.MobKind),
		strconv.FormatFloat(f.Pos.X, 'g', -1, 64),
		strconv.FormatFloat(f.Pos.Y, 'g', -1, 64),
		strconv.FormatFloat(f.Pos.Z, 'g', -1, 64),
		strconv.Itoa(f.HP),
		strconv.Itoa(f.MaxHP),
		wireString(f.State),
		wireString(string(f.Target)),
		wireActions(f.Actions),
	}
	return strings.Join(fields, ",")
}

// DecodeFacts decodes one entry into facts in the given zone.
func DecodeFacts(zone int, entry string) (Facts, error) {
	fields := strings.Split(entry, ",")
	if len(fields) != wireFields {
		return Facts{}, fmt.Errorf("actor: entry has %d fields, want %d", len(fields), wireFields)
	}
	var (
		f   Facts
		err error
	)
	f.Zone = zone
	if f.ID, err = wireID(fields[0]); err != nil {
		return Facts{}, fmt.Errorf("actor id: %w", err)
	}
	if f.Kind, err = wireKind(fields[1]); err != nil {
		return Facts{}, fmt.Errorf("actor kind: %w", err)
	}
	if f.Name, err = wireUnescape(fields[2]); err != nil {
		return Facts{}, fmt.Errorf("actor name: %w", err)
	}
	if f.MobKind, err = wireUnescape(fields[3]); err != nil {
		return Facts{}, fmt.Errorf("actor mob kind: %w", err)
	}
	if f.Pos.X, err = wireFloat(fields[4]); err != nil {
		return Facts{}, fmt.Errorf("actor x: %w", err)
	}
	if f.Pos.Y, err = wireFloat(fields[5]); err != nil {
		return Facts{}, fmt.Errorf("actor y: %w", err)
	}
	if f.Pos.Z, err = wireFloat(fields[6]); err != nil {
		return Facts{}, fmt.Errorf("actor z: %w", err)
	}
	if f.HP, err = wireInt(fields[7]); err != nil {
		return Facts{}, fmt.Errorf("actor hp: %w", err)
	}
	if f.MaxHP, err = wireInt(fields[8]); err != nil {
		return Facts{}, fmt.Errorf("actor max hp: %w", err)
	}
	if f.State, err = wireUnescape(fields[9]); err != nil {
		return Facts{}, fmt.Errorf("actor state: %w", err)
	}
	if f.Target, err = wireID(fields[10]); err != nil {
		return Facts{}, fmt.Errorf("actor target: %w", err)
	}
	if f.Actions, err = wireUnactions(fields[11]); err != nil {
		return Facts{}, fmt.Errorf("actor actions: %w", err)
	}
	return f, nil
}

func wireString(s string) string { return url.QueryEscape(s) }

func wireUnescape(s string) (string, error) { return url.QueryUnescape(s) }

func wireID(s string) (ID, error) {
	u, err := url.QueryUnescape(s)
	if err != nil {
		return "", err
	}
	return ID(u), nil
}

func wireKind(s string) (Kind, error) {
	u, err := url.QueryUnescape(s)
	if err != nil {
		return "", err
	}
	return Kind(u), nil
}

func wireActions(actions []Action) string {
	if len(actions) == 0 {
		return ""
	}
	parts := make([]string, len(actions))
	for i, a := range actions {
		parts[i] = wireString(string(a))
	}
	return strings.Join(parts, "+")
}

func wireUnactions(s string) ([]Action, error) {
	if s == "" {
		return nil, nil
	}
	parts := strings.Split(s, "+")
	out := make([]Action, len(parts))
	for i, p := range parts {
		u, err := url.QueryUnescape(p)
		if err != nil {
			return nil, err
		}
		out[i] = Action(u)
	}
	return out, nil
}

func wireInt(s string) (int, error) { return strconv.Atoi(s) }

func wireFloat(s string) (float64, error) { return strconv.ParseFloat(s, 64) }
