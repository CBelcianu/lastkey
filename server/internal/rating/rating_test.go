package rating

import (
	"strings"
	"testing"
)

// fakeModel is the smallest possible model: a state of "0", never changed.
type fakeModel struct{}

func (fakeModel) Initial() State { return State("0") }
func (fakeModel) Update(s []Standing) ([]State, error) {
	out := make([]State, len(s))
	for i := range out {
		out[i] = State("0")
	}
	return out, nil
}
func (fakeModel) Score(State) float64            { return 0 }
func (fakeModel) Display(State, int) (int, bool) { return 0, false }

func TestRegisterLookupAndAll(t *testing.T) {
	Register(Mode{ID: "test-b", Name: "B", Model: fakeModel{}, MinRatedPlayers: 2})
	Register(Mode{ID: "test-a", Name: "A", Model: fakeModel{}, MinRatedPlayers: 3})

	m, ok := Lookup("test-a")
	if !ok || m.Name != "A" || m.MinRatedPlayers != 3 {
		t.Fatalf("Lookup(test-a) = %+v, %v", m, ok)
	}
	if _, ok := Lookup("missing"); ok {
		t.Fatal("found a mode that was never registered")
	}
	var ids []string
	for _, m := range All() {
		if strings.HasPrefix(m.ID, "test-") {
			ids = append(ids, m.ID)
		}
	}
	if strings.Join(ids, ",") != "test-a,test-b" {
		t.Fatalf("All() test modes = %v, want sorted by ID", ids)
	}
}

func TestRegisterRejectsProgrammingErrors(t *testing.T) {
	Register(Mode{ID: "test-dup", Model: fakeModel{}, MinRatedPlayers: 2})
	for name, m := range map[string]Mode{
		"duplicate ID":     {ID: "test-dup", Model: fakeModel{}, MinRatedPlayers: 2},
		"empty ID":         {ID: "", Model: fakeModel{}, MinRatedPlayers: 2},
		"uppercase ID":     {ID: "Royale", Model: fakeModel{}, MinRatedPlayers: 2},
		"long ID":          {ID: strings.Repeat("a", 17), Model: fakeModel{}, MinRatedPlayers: 2},
		"no model":         {ID: "test-nomodel", MinRatedPlayers: 2},
		"one rated player": {ID: "test-solo", Model: fakeModel{}, MinRatedPlayers: 1},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: Register did not panic", name)
				}
			}()
			Register(m)
		}()
	}
}
