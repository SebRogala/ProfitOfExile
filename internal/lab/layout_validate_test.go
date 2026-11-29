package lab

import (
	"maps"
	"strings"
	"testing"
)

// basilicaAtrium is uber room 7 of the 2026-11-29 layout as poelab gave it:
// rt_quad with exits N>9, W>8, NW>10, plus a secret passage to 12.
func basilicaAtrium() LabRoom {
	return LabRoom{
		ID: "7", Name: "Basilica Atrium", AreaCode: "rt_quad",
		Exits: map[string]string{"N": "9", "W": "8", "NW": "10", "C": "12"},
	}
}

func TestRelabelExits_keep_happy_moves_the_trial_exit_to_another_door(t *testing.T) {
	room := basilicaAtrium()
	if err := RelabelExits(&room, map[string]string{"N": "9", "W": "8", "SE": "10"}); err != nil {
		t.Fatalf("RelabelExits: %v", err)
	}
	want := map[string]string{"N": "9", "W": "8", "SE": "10", "C": "12"}
	if !maps.Equal(room.Exits, want) {
		t.Fatalf("exits = %v, want %v", room.Exits, want)
	}
}

// keep:critical — a patch that adds, drops or redirects a connection would be
// persisted for every user of today's layout and silently reroute them.
func TestRelabelExits_keep_critical_rejects_anything_but_a_relabel(t *testing.T) {
	for _, tc := range []struct {
		name    string
		exits   map[string]string
		wantErr string
	}{
		{"unknown direction", map[string]string{"N": "9", "W": "8", "UP": "10"}, `invalid direction "UP"`},
		{"secret passage direction", map[string]string{"N": "9", "W": "8", "C": "10"}, `invalid direction "C"`},
		{"target the room does not exit to", map[string]string{"N": "9", "W": "8", "NW": "11"}, `no exit to room "11"`},
		{"connection dropped", map[string]string{"N": "9", "W": "8"}, "each of its 3 exits once"},
		{"connection duplicated", map[string]string{"N": "9", "W": "8", "NW": "10", "SE": "10"}, "each of its 3 exits once"},
		{"secret passage target relabelled as a door", map[string]string{"N": "9", "W": "8", "NW": "10", "SE": "12"}, `no exit to room "12"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			room := basilicaAtrium()
			before := maps.Clone(room.Exits)
			err := RelabelExits(&room, tc.exits)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want one containing %q", err, tc.wantErr)
			}
			if !maps.Equal(room.Exits, before) {
				t.Fatalf("rejected relabel changed exits to %v", room.Exits)
			}
		})
	}
}
