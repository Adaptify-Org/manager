package tests

import (
	"maps"
	"reflect"
	"slices"
	"testing"

	"manager/agent"
)

// An explicit selection replaces the defaults in first-requested order.
// Unknown names reject the entire selection. All inputs stay unchanged.
// Verifies: F2.1.
func TestSelectionModel(t *testing.T) {
	actors := map[string]agent.Actor{"alice": {}, "bob": {}, "charlie": {}}
	defaults := []string{"bob", "alice"}
	for _, tc := range []struct {
		name      string
		start     []string
		requested []string
		want      []string
		reject    bool
	}{
		{"empty team start", nil, nil, nil, false},
		{"default order", defaults, nil, defaults, false},
		{"empty request", defaults, []string{}, defaults, false},
		{"idle actor", defaults, []string{"charlie"}, []string{"charlie"}, false},
		{"explicit order", defaults, []string{"alice", "bob"}, []string{"alice", "bob"}, false},
		{"duplicates", defaults, []string{"charlie", "alice", "charlie", "alice"}, []string{"charlie", "alice"}, false},
		{"unknown actor", defaults, []string{"missing"}, nil, true},
		{"mixed request", defaults, []string{"alice", "missing", "bob"}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := agent.Compose{Team: agent.NewTeam(), Start: slices.Clone(tc.start)}
			c.Actors = maps.Clone(actors)
			request := slices.Clone(tc.requested)
			got, err := c.Select(request)
			if (err != nil) != tc.reject || !slices.Equal(got, tc.want) {
				t.Errorf("Select(%q) = %q, %v, want %q, reject %v", tc.requested, got, err, tc.want, tc.reject)
			}
			if !slices.Equal(c.Start, tc.start) || !slices.Equal(request, tc.requested) || !reflect.DeepEqual(c.Actors, actors) {
				t.Error("selection modified its inputs")
			}
		})
	}
}
