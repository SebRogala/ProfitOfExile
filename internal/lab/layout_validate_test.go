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

func TestSetSecretPassage_keep_regression_pairs_exactly_two_marks(t *testing.T) {
	for _, tc := range []struct {
		name    string
		marks   []string
		initial []string
		want    []string
		paired  bool
	}{
		{"zero marks", []string{""}, []string{"", "", ""}, []string{"", "", ""}, false},
		{"one mark", []string{"Well"}, []string{"", "", ""}, []string{"Well", "", ""}, false},
		{"mark 9 then 8 with different names", []string{"Well", "Fountain"}, []string{"", "", ""}, []string{"Well", "Fountain", ""}, true},
		{"resave old marks", []string{"Well"}, []string{"Well", "Fountain", ""}, []string{"Well", "Fountain", ""}, true},
		{"three old marks", []string{"Well"}, []string{"Well", "Fountain", "Hidden Switch"}, []string{"Well", "Fountain", "Hidden Switch"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			layout := LabLayout{Rooms: []LabRoom{
				{ID: "9", SecretPassage: tc.initial[0], Exits: map[string]string{"NE": "10"}},
				{ID: "8", SecretPassage: tc.initial[1]},
				{ID: "6", SecretPassage: tc.initial[2], Exits: map[string]string{"NW": "8", "NE": "9"}},
			}}
			for i, name := range tc.marks {
				SetSecretPassage(&layout, &layout.Rooms[i], name)
			}
			for i, room := range layout.Rooms {
				if room.SecretPassage != tc.want[i] {
					t.Errorf("room %s name = %q, want %q", room.ID, room.SecretPassage, tc.want[i])
				}
				want := []map[string]string{{"NE": "10"}, nil, {"NW": "8", "NE": "9"}}[i]
				if tc.paired && i < 2 {
					want = maps.Clone(want)
					if want == nil {
						want = make(map[string]string)
					}
					want["C"] = layout.Rooms[1-i].ID
				}
				if !maps.Equal(room.Exits, want) {
					t.Errorf("room %s exits = %v, want %v", room.ID, room.Exits, want)
				}
			}
		})
	}
}

// keep:critical — a third C would silently reroute every planner.
func TestSetSecretPassage_keep_critical_third_mark_preserves_the_pair(t *testing.T) {
	layout := LabLayout{Rooms: []LabRoom{
		{ID: "9", SecretPassage: "Well", Exits: map[string]string{"C": "8", "NE": "10"}},
		{ID: "8", SecretPassage: "Fountain", Exits: map[string]string{"C": "9"}},
		{ID: "6", Exits: map[string]string{"NW": "8", "NE": "9"}},
	}}
	SetSecretPassage(&layout, &layout.Rooms[2], "Hidden Switch")
	if got := layout.Rooms[2].SecretPassage; got != "Hidden Switch" {
		t.Errorf("third mark = %q, want Hidden Switch", got)
	}
	for i, want := range []map[string]string{{"C": "8", "NE": "10"}, {"C": "9"}, {"NW": "8", "NE": "9"}} {
		if !maps.Equal(layout.Rooms[i].Exits, want) {
			t.Errorf("room %s exits = %v, want %v", layout.Rooms[i].ID, layout.Rooms[i].Exits, want)
		}
	}
}

// keep:critical — stale C edges silently route through nonexistent passages.
func TestSetSecretPassage_keep_critical_clear_removes_every_edge_to_the_room(t *testing.T) {
	for _, order := range []string{"clear only", "clear before replacement", "replacement before clear"} {
		t.Run(order, func(t *testing.T) {
			layout := LabLayout{Rooms: []LabRoom{
				{ID: "9", SecretPassage: "Well", Exits: map[string]string{"C": "8", "NE": "10"}},
				{ID: "8", SecretPassage: "Fountain", Exits: map[string]string{"C": "9"}},
				{ID: "6", Exits: map[string]string{"NW": "8", "NE": "9"}},
				{ID: "7", Exits: map[string]string{"C": "8", "N": "6"}},
			}}
			if order == "replacement before clear" {
				SetSecretPassage(&layout, &layout.Rooms[2], "Hidden Switch")
			}
			SetSecretPassage(&layout, &layout.Rooms[1], "")
			if order == "clear before replacement" {
				SetSecretPassage(&layout, &layout.Rooms[2], "Hidden Switch")
			}
			if layout.Rooms[1].SecretPassage != "" || layout.Rooms[0].SecretPassage != "Well" {
				t.Errorf("clear changed wrong names: cleared=%q partner=%q", layout.Rooms[1].SecretPassage, layout.Rooms[0].SecretPassage)
			}
			want := []map[string]string{{"NE": "10"}, {}, {"NW": "8", "NE": "9"}, {"N": "6"}}
			if order != "clear only" {
				want[0]["C"] = "6"
				want[2]["C"] = "9"
				if layout.Rooms[2].SecretPassage != "Hidden Switch" {
					t.Errorf("replacement name = %q, want Hidden Switch", layout.Rooms[2].SecretPassage)
				}
			}
			for i, room := range layout.Rooms {
				if !maps.Equal(room.Exits, want[i]) {
					t.Errorf("room %s exits = %v, want %v", room.ID, room.Exits, want[i])
				}
			}
		})
	}
}

// keep:critical — replacing imported connectivity silently changes trusted routes.
func TestSetSecretPassage_keep_critical_imported_passage_changes_only_on_explicit_clear(t *testing.T) {
	for _, tc := range []struct {
		name, stored, next string
		room               int
		clear              bool
	}{
		{"mark imported end", "", "Well", 0, false},
		{"resave imported end", "Well", "Well", 0, false},
		{"unnamed end saved empty", "", "", 0, false},
		{"mark another room", "", "Hidden Switch", 2, false},
		{"explicit named clear", "Well", "", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			layout := LabLayout{Rooms: []LabRoom{
				{ID: "9", SecretPassage: tc.stored, Exits: map[string]string{"C": "8", "NE": "10"}},
				{ID: "8", SecretPassage: "Fountain", Exits: map[string]string{"C": "9"}},
				{ID: "6", Exits: map[string]string{"NW": "8", "NE": "9"}},
			}}
			SetSecretPassage(&layout, &layout.Rooms[tc.room], tc.next)
			if err := RelabelExits(&layout.Rooms[0], map[string]string{"N": "10"}); err != nil {
				t.Fatal(err)
			}
			want := []map[string]string{{"N": "10", "C": "8"}, {"C": "9"}, {"NW": "8", "NE": "9"}}
			if tc.clear {
				delete(want[0], "C")
				delete(want[1], "C")
			}
			for i, room := range layout.Rooms {
				if !maps.Equal(room.Exits, want[i]) {
					t.Errorf("room %s exits = %v, want %v", room.ID, room.Exits, want[i])
				}
			}
		})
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
