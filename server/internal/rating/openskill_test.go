package rating

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"testing"
)

type referenceFile struct {
	OpenSkill string `json:"openskill"`
	Cases     []struct {
		Name    string           `json:"name"`
		Players []openSkillState `json:"players"`
		Ranks   []int            `json:"ranks"`
		Want    []openSkillState `json:"want"`
	} `json:"cases"`
}

// The expected values come from the reference Python package; see
// testdata/gen_openskill.py.
func TestOpenSkillMatchesTheReferencePackage(t *testing.T) {
	raw, err := os.ReadFile("testdata/openskill_reference.json")
	if err != nil {
		t.Fatal(err)
	}
	var ref referenceFile
	if err := json.Unmarshal(raw, &ref); err != nil {
		t.Fatal(err)
	}
	m := DefaultOpenSkill()
	for _, c := range ref.Cases {
		standings := make([]Standing, len(c.Players))
		for i, p := range c.Players {
			standings[i] = Standing{State: m.encode(p), Rank: c.Ranks[i]}
		}
		got, err := m.Update(standings)
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		for i, s := range got {
			g := m.read(s)
			w := c.Want[i]
			if !near(g.Mu, w.Mu) || !near(g.Sigma, w.Sigma) {
				t.Errorf("%s, player %d: got mu=%.12f sigma=%.12f, openskill %s gives mu=%.12f sigma=%.12f",
					c.Name, i, g.Mu, g.Sigma, ref.OpenSkill, w.Mu, w.Sigma)
			}
		}
	}
	if len(ref.Cases) < 30 {
		t.Fatalf("only %d reference cases", len(ref.Cases))
	}
}

func near(a, b float64) bool { return math.Abs(a-b) <= 1e-9*max(1, math.Abs(b)) }

func TestOpenSkillWinnersGainAndLosersLose(t *testing.T) {
	m := DefaultOpenSkill()
	got, err := m.Update([]Standing{{m.Initial(), 2}, {m.Initial(), 1}, {m.Initial(), 3}})
	if err != nil {
		t.Fatal(err)
	}
	second, first, third := m.Score(got[0]), m.Score(got[1]), m.Score(got[2])
	if !(first > second && second > third) {
		t.Fatalf("scores after a game: 1st %.2f, 2nd %.2f, 3rd %.2f", first, second, third)
	}
}

func TestOpenSkillDisplay(t *testing.T) {
	m := DefaultOpenSkill()
	if v, prov := m.Display(m.Initial(), 0); v != 1500 || !prov {
		t.Fatalf("new player displays %d provisional=%v, want 1500 provisional", v, prov)
	}
	strong := m.encode(openSkillState{Mu: 30, Sigma: 2.5})
	if v, prov := m.Display(strong, 4); v != 1800 || prov {
		t.Fatalf("mu 30, sigma 2.5 displays %d provisional=%v, want 1800 settled", v, prov)
	}
	unsure := m.encode(openSkillState{Mu: 20, Sigma: 5})
	if _, prov := m.Display(unsure, 9); !prov {
		t.Fatal("sigma 5 after 9 games should still be provisional")
	}
	if v, prov := m.Display(unsure, 10); v != 1200 || prov {
		t.Fatalf("after 10 games displays %d provisional=%v, want 1200 settled", v, prov)
	}
	if got := m.Score(strong); got != 30-3*2.5 {
		t.Fatalf("score = %v, want mu - 3 sigma", got)
	}
}

func TestOpenSkillRejectsCorruptState(t *testing.T) {
	m := DefaultOpenSkill()
	for _, bad := range []string{`not json`, `{"mu":25,"sigma":0}`, `{"mu":25,"sigma":-1}`, `{}`} {
		_, err := m.Update([]Standing{{m.Initial(), 1}, {State(bad), 2}})
		if !errors.Is(err, errBadState) {
			t.Errorf("state %s: err = %v, want errBadState", bad, err)
		}
	}
	// Score and Display never fail: a bad state reads as a new player.
	if v, _ := m.Display(State(`garbage`), 0); v != 1500 {
		t.Errorf("bad state displays %d, want 1500", v)
	}
}

func TestOpenSkillStateRoundTripsThroughJSON(t *testing.T) {
	m := DefaultOpenSkill()
	type row struct{ State State }
	b, err := json.Marshal(row{m.Initial()})
	if err != nil {
		t.Fatal(err)
	}
	var back row
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if string(back.State) != string(m.Initial()) {
		t.Fatalf("state %s came back as %s (JSON: %s)", m.Initial(), back.State, b)
	}
}

func BenchmarkOpenSkillUpdate16(b *testing.B) {
	m := DefaultOpenSkill()
	standings := make([]Standing, 16)
	for i := range standings {
		standings[i] = Standing{m.Initial(), i + 1}
	}
	for b.Loop() {
		m.Update(standings)
	}
}
